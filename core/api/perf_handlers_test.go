package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

func TestPerfTuningAndCacheClearAPI(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "perf.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	memSeal, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	v := vault.New(memSeal)
	env, err := v.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	}); err != nil {
		t.Fatal(err)
	}

	vfsInst := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "vfs")})
	xferEng := xfer.NewEngine(xfer.Config{Store: st, VFS: vfsInst})
	gwSrv, err := gw.NewServer(gw.Config{ListenAddr: "127.0.0.1:0", VFS: vfsInst})
	if err != nil {
		t.Fatal(err)
	}
	if err := gwSrv.Start(); err != nil {
		t.Fatal(err)
	}
	defer gwSrv.Close(ctx)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		VFS:        vfsInst,
		Xfer:       xferEng,
		Gateway:    gwSrv,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close(ctx)

	cli := &http.Client{Timeout: 5 * time.Second}
	doJSON := func(method, path string, body any) (int, []byte) {
		var r io.Reader
		if body != nil {
			b, mErr := json.Marshal(body)
			if mErr != nil {
				t.Fatal(mErr)
			}
			r = bytes.NewReader(b)
		}
		req, nErr := http.NewRequest(method, srv.BaseURL()+path, r)
		if nErr != nil {
			t.Fatal(nErr)
		}
		req.Header.Set("Authorization", "Bearer "+srv.AuthKey())
		req.Header.Set("X-RockPan-Client", "android-native")
		req.Header.Set("Content-Type", "application/json")
		resp, dErr := cli.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}

	// GET defaults
	code, raw := doJSON(http.MethodGet, "/api/perf/tuning", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/perf/tuning expected 200, got %d: %s", code, string(raw))
	}
	var def perfTuningResponseDTO
	if err := json.Unmarshal(raw, &def); err != nil {
		t.Fatal(err)
	}
	if !def.AdaptiveEnabled || !def.MediaYieldEnabled || def.MediaBufferProfile != "balanced" || def.ReadCacheMaxMB != 64 || def.ReadCachePrefetchAhead != 3 {
		t.Fatalf("unexpected default perf tuning: %+v", def)
	}

	// Method/validation guards
	if c, _ := doJSON(http.MethodDelete, "/api/perf/tuning", nil); c != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE /api/perf/tuning expected 405, got %d", c)
	}
	if c, _ := doJSON(http.MethodGet, "/api/perf/cache/clear", nil); c != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/perf/cache/clear expected 405, got %d", c)
	}
	if c, _ := doJSON(http.MethodPost, "/api/perf/tuning", map[string]any{"preset": "ultra"}); c != http.StatusBadRequest {
		t.Fatalf("invalid preset expected 400, got %d", c)
	}

	// Apply cinema preset -> updates VFS cache (192 MiB / 6) & HLS cache (96 MiB)
	code, raw = doJSON(http.MethodPost, "/api/perf/tuning", map[string]any{"preset": "cinema"})
	if code != http.StatusOK {
		t.Fatalf("POST cinema preset expected 200, got %d: %s", code, string(raw))
	}
	if st := vfsInst.ReadCache().Stats(); st.MaxBytes != 192*1024*1024 || st.PrefetchAhead != 6 {
		t.Fatalf("unexpected VFS cache after cinema preset: %+v", st)
	}
	if st := gwSrv.HLSCacheStats(); st.MaxBytes != 96*1024*1024 {
		t.Fatalf("unexpected HLS cache after cinema preset: %+v", st)
	}

	// Partial update -> disables adaptive & changes yield cap
	code, raw = doJSON(http.MethodPost, "/api/perf/tuning", map[string]any{
		"adaptive_enabled": false,
		"media_yield_bps":  1024 * 1024,
	})
	if code != http.StatusOK {
		t.Fatalf("POST partial update expected 200, got %d: %s", code, string(raw))
	}
	if xferEng.IsAdaptiveEnabled() {
		t.Fatalf("expected adaptive disabled")
	}
	if _, bps, _ := xferEng.GetMediaYield(); bps != 1024*1024 {
		t.Fatalf("expected media yield 1 MiB/s, got %d", bps)
	}

	// Verify persistence on reload
	vfsInst2 := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "vfs2")})
	xferEng2 := xfer.NewEngine(xfer.Config{Store: st, VFS: vfsInst2})
	srv2, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      v,
		VFS:        vfsInst2,
		Xfer:       xferEng2,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = srv2
	if xferEng2.IsAdaptiveEnabled() {
		t.Fatalf("expected adaptive=false restored on startup")
	}
	if st2 := vfsInst2.ReadCache().Stats(); st2.MaxBytes != 192*1024*1024 || st2.PrefetchAhead != 6 {
		t.Fatalf("expected cinema cache restored on startup, got %+v", st2)
	}

	// Verify media activity hook connects Gateway -> Xfer
	gwSrv.MarkMediaStreamActive()
	if _, _, act := xferEng.GetMediaYield(); !act {
		t.Fatalf("expected media yield active after gwSrv.MarkMediaStreamActive()")
	}

	// Cache clear endpoint
	code, raw = doJSON(http.MethodPost, "/api/perf/cache/clear", nil)
	if code != http.StatusOK {
		t.Fatalf("POST /api/perf/cache/clear expected 200, got %d: %s", code, string(raw))
	}
}
