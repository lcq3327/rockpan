package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

func makeUnsignedTestJWT(expUnix int64) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	pl := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, expUnix)))
	return hdr + "." + pl + ".sig"
}

func TestStabilityProbesHealAndCatalogEndpoints(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "stability.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	vl := vault.New(sealer)
	env, _ := vl.InitNew("")
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	soonJWT := makeUnsignedTestJWT(time.Now().Add(2 * 24 * time.Hour).Unix())
	aliRaw, _ := json.Marshal(map[string]any{"refresh_token": soonJWT})
	aliC, aliN, _ := vl.SealCredential("acc-ali-soon", aliRaw)
	_ = st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-ali-soon",
		Driver:        "AliyundriveOpen",
		Label:         "即将过期阿里云盘",
		PrimaryDriver: "AliyundriveOpen",
		Status:        "ok",
	}, store.Credential{AccountID: "acc-ali-soon", Cipher: aliC, Nonce: aliN})

	qkC, qkN, _ := vl.SealCredential("acc-qk-heal", []byte(`{"cookie":"__puus=abc123"}`))
	_ = st.SaveAccountWithCredential(ctx, store.Account{
		ID:            "acc-qk-heal",
		Driver:        "Quark",
		Label:         "自愈测试夸克",
		PrimaryDriver: "Quark",
		Status:        "ok",
	}, store.Credential{AccountID: "acc-qk-heal", Cipher: qkC, Nonce: qkN})

	vObj := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	gwSrv, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: vObj})
	if err != nil {
		t.Fatal(err)
	}

	var qkMode atomic.Int32 // 0=ok, 1=network fail, 2=need_relogin
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        vObj,
		Gateway:    gwSrv,
	})
	if err != nil {
		t.Fatal(err)
	}
	sched := driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
		Store:             st,
		Vault:             vl,
		DisableStagger:    true,
		FailThreshold:     3,
		AuthFailThreshold: 1,
		ProbeFunc: func(_ context.Context, acc store.Account) (bool, error) {
			if acc.ID == "acc-qk-heal" {
				switch qkMode.Load() {
				case 1:
					return false, errs.Wrap(errs.ErrNetwork, "Quark", "list", nil)
				case 2:
					return false, errs.Wrap(errs.ErrNeedRelogin, "Quark", "list", nil)
				}
			}
			return false, nil
		},
		OnAccountEvent: srv.HandleProbeEvent,
	})
	srv.SetProbeScheduler(sched)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	cli := &http.Client{Timeout: 10 * time.Second}
	call := func(method, path string, body any) (int, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, srv.BaseURL()+path, rdr)
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "webview")
		req.Header.Set("Origin", srv.BaseURL())
		resp, reqErr := cli.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode, raw
	}

	// 1. /api/drives/connect/catalog exposes stability_tier & credential_tip
	catCode, catRaw := call(http.MethodGet, "/api/drives/connect/catalog?client=desktop", nil)
	if catCode != http.StatusOK {
		t.Fatalf("catalog failed: %d %s", catCode, string(catRaw))
	}
	var catResp DriveConnectCatalogResponse
	if err := json.Unmarshal(catRaw, &catResp); err != nil {
		t.Fatal(err)
	}
	var sawWoVolatile bool
	for _, p := range catResp.Primary {
		if p.StabilityTier == "" || p.CredentialTip == "" {
			t.Fatalf("primary provider missing stability metadata: %+v", p)
		}
		if p.Driver == "WoPan" && p.StabilityTier == "volatile" {
			sawWoVolatile = true
		}
	}
	if !sawWoVolatile {
		t.Fatalf("expected WoPan marked volatile in catalog")
	}

	// 2. /api/probes/summary includes expiring_soon warning with zero raw token leakage
	sumCode, sumRaw := call(http.MethodGet, "/api/probes/summary", nil)
	if sumCode != http.StatusOK {
		t.Fatalf("probes summary failed: %d %s", sumCode, string(sumRaw))
	}
	if strings.Contains(string(sumRaw), soonJWT) {
		t.Fatalf("probes summary leaked raw JWT!")
	}
	var sumDTO ProbesSummaryDTO
	if err := json.Unmarshal(sumRaw, &sumDTO); err != nil {
		t.Fatal(err)
	}
	if sumDTO.ExpiringSoonCount != 1 || len(sumDTO.Warnings) != 1 || sumDTO.Warnings[0].AccountID != "acc-ali-soon" {
		t.Fatalf("expected 1 expiring_soon warning for acc-ali-soon, got %+v", sumDTO)
	}

	// 3. Single-drive heal on recovered account succeeds
	qkMode.Store(0)
	hCode, hRaw := call(http.MethodPost, "/api/drives/acc-qk-heal/heal", map[string]any{})
	if hCode != http.StatusOK {
		t.Fatalf("heal drive failed: %d %s", hCode, string(hRaw))
	}
	var hDTO DriveHealResultDTO
	_ = json.Unmarshal(hRaw, &hDTO)
	if !hDTO.OK || hDTO.NeedRelogin || len(hDTO.ActionsTaken) < 2 {
		t.Fatalf("expected heal OK, got %+v", hDTO)
	}

	// 4. Single-drive heal on auth-expired account triggers instant need_relogin
	qkMode.Store(2)
	h2Code, h2Raw := call(http.MethodPost, "/api/drives/acc-qk-heal/heal", map[string]any{})
	if h2Code != http.StatusOK {
		t.Fatalf("heal auth-expired drive failed: %d %s", h2Code, string(h2Raw))
	}
	var h2DTO DriveHealResultDTO
	_ = json.Unmarshal(h2Raw, &h2DTO)
	if h2DTO.OK || !h2DTO.NeedRelogin || h2DTO.Probe.AccountStatus != "need_relogin" {
		t.Fatalf("expected instant need_relogin from heal, got %+v", h2DTO)
	}

	// 5. /api/probes/heal recovers after fixing mock and returns updated summary
	qkMode.Store(0)
	phCode, phRaw := call(http.MethodPost, "/api/probes/heal", map[string]any{})
	if phCode != http.StatusOK {
		t.Fatalf("probes/heal failed: %d %s", phCode, string(phRaw))
	}
	var phDTO ProbesSummaryDTO
	_ = json.Unmarshal(phRaw, &phDTO)
	if phDTO.AlertCount != 0 || phDTO.NeedReloginCount != 0 || phDTO.ExpiringSoonCount != 1 {
		t.Fatalf("unexpected summary after probes/heal: %+v", phDTO)
	}
}
