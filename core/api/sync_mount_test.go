package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/syncmount"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	_ "modernc.org/sqlite"
)

func TestSyncMountOfflineSingleMultiFrameLANAndSecurity(t *testing.T) {
	lightKDF := syncmount.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	prevKDF := syncMountTestKDF
	syncMountTestKDF = &lightKDF
	defer func() { syncMountTestKDF = prevKDF }()

	ctx := context.Background()
	srcSealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatalf("src sealer: %v", err)
	}
	dstSealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatalf("dst sealer: %v", err)
	}
	srcSrv, srcStore, srcVault := newTestDeviceServer(t, srcSealer, "src-master-pass-1234")
	dstSrv, dstStore, dstVault := newTestDeviceServer(t, dstSealer, "dst-master-pass-5678")
	defer func() { _ = srcSrv.Close(context.Background()) }()
	defer func() { _ = dstSrv.Close(context.Background()) }()

	// Seed plain drive + crypt drive with large credential (forces multi-frame QR).
	rndCookie := make([]byte, 2400)
	_, _ = rand.Read(rndCookie)
	plainCredJSON := `{"address":"http://127.0.0.1:9999/","username":"u","note":"` + strings.Repeat("A", 200) + `"}`
	bigCredJSON := `{"cookie":"` + base64.StdEncoding.EncodeToString(rndCookie) + `"}`

	c1, n1, _ := srcVault.SealCredential("acc-plain", []byte(plainCredJSON))
	if err := srcStore.SaveAccountWithCredential(ctx, store.Account{ID: "acc-plain", Driver: "WebDAV", Label: "HomeNAS", Status: "ok"}, store.Credential{AccountID: "acc-plain", Cipher: c1, Nonce: n1}); err != nil {
		t.Fatalf("save acc-plain: %v", err)
	}
	if err := srcStore.SaveMount(ctx, store.Mount{ID: "mnt-plain", AccountID: "acc-plain", VFSPath: "/nas", Letter: "Z:", VolumeName: "HomeNAS", Profile: "docs", AutoMount: true}); err != nil {
		t.Fatalf("save mnt-plain: %v", err)
	}

	c2, n2, _ := srcVault.SealCredential("acc-crypt", []byte(bigCredJSON))
	if err := srcStore.SaveAccountWithCredential(ctx, store.Account{ID: "acc-crypt", Driver: "BaiduNetdisk", Label: "SecretBaidu", Status: "ok"}, store.Credential{AccountID: "acc-crypt", Cipher: c2, Nonce: n2}); err != nil {
		t.Fatalf("save acc-crypt: %v", err)
	}
	if err := srcStore.SaveMount(ctx, store.Mount{ID: "mnt-crypt", AccountID: "acc-crypt", VFSPath: "/secret", Letter: "Y:", VolumeName: "SecretBaidu"}); err != nil {
		t.Fatalf("save mnt-crypt: %v", err)
	}
	cp, cn, _ := srcVault.SealCredential("crypt:mnt-crypt", []byte("vault-pass-99"))
	cryptEnv, _ := json.Marshal(cryptMountEnvelope{
		Enabled:      true,
		EncryptNames: true,
		ScopePrefix:  "",
		SaltB64:      base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef")),
		CipherB64:    base64.RawStdEncoding.EncodeToString(cp),
		NonceB64:     base64.RawStdEncoding.EncodeToString(cn),
	})
	_ = srcStore.SetPref(ctx, prefCryptMountPrefix+"mnt-crypt", string(cryptEnv))

	// 1. Crypt drive rejected unless include_crypt=true
	stCode, _, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/sessions", map[string]any{
		"drive_ids":     []string{"acc-crypt"},
		"mode":          "offline",
		"include_crypt": false,
	}, srcSrv.handleCreateSyncMountSession)
	if stCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when crypt drive selected without include_crypt, got %d", stCode)
	}

	// 2. Offline single-QR + PIN flow (plain drive)
	stCode, raw, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/sessions", map[string]any{
		"drive_ids": []string{"acc-plain"},
		"mode":      "offline",
	}, srcSrv.handleCreateSyncMountSession)
	if stCode != http.StatusOK {
		t.Fatalf("create offline session failed: %d %s", stCode, string(raw))
	}
	var sess SyncMountSessionCreateDTO
	_ = json.Unmarshal(raw, &sess)
	if sess.Mode != "offline" || len(sess.PIN) != 6 || sess.FrameCount != 1 {
		t.Fatalf("unexpected offline session: %+v", sess)
	}

	// Preview without PIN asks for PIN
	stCode, prevRaw, _ := dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": sess.QRURI,
	}, dstSrv.handlePreviewSyncMount)
	var prevNeedsPIN SyncMountPreviewResponseDTO
	_ = json.Unmarshal(prevRaw, &prevNeedsPIN)
	if stCode != http.StatusOK || !prevNeedsPIN.NeedsPIN {
		t.Fatalf("expected needs_pin=true, got %d %+v", stCode, prevNeedsPIN)
	}

	// Preview with wrong PIN returns 401
	wrongPIN := "111111"
	if sess.PIN == wrongPIN {
		wrongPIN = "222222"
	}
	stCode, _, _ = dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": sess.QRURI,
		"pin":    wrongPIN,
	}, dstSrv.handlePreviewSyncMount)
	if stCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong PIN, got %d", stCode)
	}

	// Preview with correct PIN returns desensitized list (zero credential JSON!)
	stCode, prevOKRaw, _ := dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": sess.QRURI,
		"pin":    sess.PIN,
	}, dstSrv.handlePreviewSyncMount)
	if stCode != http.StatusOK || strings.Contains(string(prevOKRaw), "127.0.0.1:9999") {
		t.Fatalf("preview leaked cred or failed: %d %s", stCode, string(prevOKRaw))
	}
	var prevOK SyncMountPreviewResponseDTO
	_ = json.Unmarshal(prevOKRaw, &prevOK)
	if prevOK.StagingID == "" || len(prevOK.Drives) != 1 {
		t.Fatalf("unexpected previewOK: %+v", prevOK)
	}

	// Apply without auto-mount (mock address unreachable) -> seals under dstVault, clears desktop Letter "Z:"
	stCode, applyRaw, _ := dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/apply", map[string]any{
		"staging_id":      prevOK.StagingID,
		"conflict_policy": "skip",
		"auto_mount":      false,
	}, dstSrv.handleApplySyncMount)
	if stCode != http.StatusOK {
		t.Fatalf("apply offline failed: %d %s", stCode, string(applyRaw))
	}
	dstMnt, err := dstStore.GetMountByPath(ctx, "/nas")
	if err != nil || dstMnt.Letter != "" {
		t.Fatalf("expected synced mount with empty desktop letter, got mnt=%+v err=%v", dstMnt, err)
	}
	dstCred, err := dstStore.GetCredential(ctx, "acc-plain")
	if err != nil {
		t.Fatalf("dst cred missing: %v", err)
	}
	plainOpened, err := dstVault.OpenCredential("acc-plain", dstCred.Cipher, dstCred.Nonce)
	if err != nil || string(plainOpened) != plainCredJSON {
		t.Fatalf("re-sealed credential mismatch: err=%v", err)
	}

	// Replay on same mobile rejected with 410 Gone
	stCode, _, _ = dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": sess.QRURI,
		"pin":    sess.PIN,
	}, dstSrv.handlePreviewSyncMount)
	if stCode != http.StatusGone {
		t.Fatalf("expected 410 replay rejection, got %d", stCode)
	}

	// 3. Offline multi-frame QR with Crypt opt-in
	stCode, bigRaw, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/sessions", map[string]any{
		"drive_ids":     []string{"acc-crypt"},
		"mode":          "offline",
		"include_crypt": true,
	}, srcSrv.handleCreateSyncMountSession)
	if stCode != http.StatusOK {
		t.Fatalf("create crypt offline session failed: %d %s", stCode, string(bigRaw))
	}
	var bigSess SyncMountSessionCreateDTO
	_ = json.Unmarshal(bigRaw, &bigSess)
	if bigSess.FrameCount < 2 {
		t.Fatalf("expected multi-frame QR for large cookie, got %d", bigSess.FrameCount)
	}
	rawFrames := make([]string, len(bigSess.Frames))
	for i, f := range bigSess.Frames {
		rawFrames[i] = f.RawText
	}
	stCode, bigPrevRaw, _ := dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"frames": rawFrames,
		"pin":    bigSess.PIN,
	}, dstSrv.handlePreviewSyncMount)
	if stCode != http.StatusOK {
		t.Fatalf("multi-frame preview failed: %d %s", stCode, string(bigPrevRaw))
	}
	var bigPrev SyncMountPreviewResponseDTO
	_ = json.Unmarshal(bigPrevRaw, &bigPrev)
	if !bigPrev.Drives[0].HasCrypt {
		t.Fatalf("expected HasCrypt=true in preview: %+v", bigPrev.Drives[0])
	}
	stCode, _, _ = dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/apply", map[string]any{
		"staging_id": bigPrev.StagingID,
		"auto_mount": false,
	}, dstSrv.handleApplySyncMount)
	if stCode != http.StatusOK {
		t.Fatalf("multi-frame apply failed: %d", stCode)
	}

	// 4. LAN backup mode end-to-end (preview -> apply -> desktop status consumed)
	stCode, lanRaw, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/sessions", map[string]any{
		"drive_ids": []string{"acc-plain"},
		"mode":      "lan",
		"bind_ips":  []string{"127.0.0.1"},
	}, srcSrv.handleCreateSyncMountSession)
	if stCode != http.StatusOK {
		t.Fatalf("create LAN session failed: %d %s", stCode, string(lanRaw))
	}
	var lanSess SyncMountSessionCreateDTO
	_ = json.Unmarshal(lanRaw, &lanSess)
	stCode, lanPrevRaw, _ := dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": lanSess.QRURI,
	}, dstSrv.handlePreviewSyncMount)
	if stCode != http.StatusOK {
		t.Fatalf("LAN preview failed: %d %s", stCode, string(lanPrevRaw))
	}
	var lanPrev SyncMountPreviewResponseDTO
	_ = json.Unmarshal(lanPrevRaw, &lanPrev)
	stCode, _, _ = dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/apply", map[string]any{
		"staging_id":      lanPrev.StagingID,
		"conflict_policy": "keep_new",
		"auto_mount":      false,
	}, dstSrv.handleApplySyncMount)
	if stCode != http.StatusOK {
		t.Fatalf("LAN apply failed: %d", stCode)
	}
	// Wait briefly for async ack to burn session
	deadline := time.Now().Add(3 * time.Second)
	consumed := false
	for time.Now().Before(deadline) {
		if snap, ok := srcSrv.syncMountMgr.GetStatus(lanSess.SessionID); ok && snap.Status == syncmount.StatusConsumed {
			consumed = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !consumed {
		t.Fatal("expected desktop LAN session transitioned to consumed after ack")
	}

	// Vault locked rejects create/apply
	srcVault.Lock()
	stCode, _, _ = srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/sessions", map[string]any{
		"drive_ids": []string{"acc-plain"},
	}, srcSrv.handleCreateSyncMountSession)
	if stCode != http.StatusLocked {
		t.Fatalf("expected 423 when vault locked, got %d", stCode)
	}
}

func TestSyncMountPushToTVQRAndManualPINAndSecurity(t *testing.T) {
	lightKDF := syncmount.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	prevKDF := syncMountTestKDF
	syncMountTestKDF = &lightKDF
	defer func() { syncMountTestKDF = prevKDF }()

	ctx := context.Background()
	srcSealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatalf("src sealer: %v", err)
	}
	tvSealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatalf("tv sealer: %v", err)
	}
	srcSrv, srcStore, srcVault := newTestDeviceServer(t, srcSealer, "src-master-pass-1234")
	tvSrv, tvStore, tvVault := newTestDeviceServer(t, tvSealer, "tv-master-pass-5678")
	defer func() { _ = srcSrv.Close(context.Background()) }()
	defer func() { _ = tvSrv.Close(context.Background()) }()

	plainCredJSON := `{"address":"http://127.0.0.1:9998/","username":"tvuser"}`
	c1, n1, _ := srcVault.SealCredential("acc-plain-tv", []byte(plainCredJSON))
	if err := srcStore.SaveAccountWithCredential(ctx, store.Account{ID: "acc-plain-tv", Driver: "WebDAV", Label: "CinemaNAS", Status: "ok"}, store.Credential{AccountID: "acc-plain-tv", Cipher: c1, Nonce: n1}); err != nil {
		t.Fatalf("save acc-plain-tv: %v", err)
	}
	_ = srcStore.SaveMount(ctx, store.Mount{ID: "mnt-plain-tv", AccountID: "acc-plain-tv", VFSPath: "/cinema", Letter: "Z:", VolumeName: "CinemaNAS"})

	c2, n2, _ := srcVault.SealCredential("acc-crypt-tv", []byte(`{"cookie":"secret-val"}`))
	_ = srcStore.SaveAccountWithCredential(ctx, store.Account{ID: "acc-crypt-tv", Driver: "Quark", Label: "SecretTV", Status: "ok"}, store.Credential{AccountID: "acc-crypt-tv", Cipher: c2, Nonce: n2})
	_ = srcStore.SaveMount(ctx, store.Mount{ID: "mnt-crypt-tv", AccountID: "acc-crypt-tv", VFSPath: "/secret-tv", VolumeName: "SecretTV"})
	cp, cn, _ := srcVault.SealCredential("crypt:mnt-crypt-tv", []byte("vault-pass-99"))
	cryptEnv, _ := json.Marshal(cryptMountEnvelope{
		Enabled:      true,
		EncryptNames: true,
		SaltB64:      base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef")),
		CipherB64:    base64.RawStdEncoding.EncodeToString(cp),
		NonceB64:     base64.RawStdEncoding.EncodeToString(cn),
	})
	_ = srcStore.SetPref(ctx, prefCryptMountPrefix+"mnt-crypt-tv", string(cryptEnv))

	createReceive := func() map[string]any {
		st, raw, _ := tvSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/receive-sessions", map[string]any{
			"allow_crypt":   false,
			"bind_ips":      []string{"127.0.0.1"},
			"target_device": "RockPan TV Test",
		}, tvSrv.handleCreateSyncMountReceiveSession)
		if st != http.StatusOK {
			t.Fatalf("create receive session failed: %d %s", st, string(raw))
		}
		var out map[string]any
		_ = json.Unmarshal(raw, &out)
		return out
	}

	// 1. SSRF rejection on public IP and domain names
	for _, badEP := range []string{"8.8.8.8:8080", "example.com:80"} {
		st, _, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/push-probe", map[string]any{
			"endpoint": badEP,
		}, srcSrv.handleProbeSyncMountPush)
		if st != http.StatusBadRequest {
			t.Fatalf("expected SSRF 400 for %s, got %d", badEP, st)
		}
	}

	// 2. Create TV receive session & probe via both QR URI and manual endpoint
	r1 := createReceive()
	qrURI1, _ := r1["qr_uri"].(string)
	pin1, _ := r1["pin"].(string)
	sid1, _ := r1["session_id"].(string)
	ep1 := r1["endpoints"].([]any)[0].(string)

	for _, body := range []map[string]any{{"qr_uri": qrURI1}, {"endpoint": ep1}} {
		st, raw, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/push-probe", body, srcSrv.handleProbeSyncMountPush)
		if st != http.StatusOK || !strings.Contains(string(raw), `"allow_crypt":false`) {
			t.Fatalf("probe failed for %v: %d %s", body, st, string(raw))
		}
	}

	// 3. Reject pushing crypt drive to TV
	st, _, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/push", map[string]any{
		"qr_uri":        qrURI1,
		"pin":           pin1,
		"drive_ids":     []string{"acc-crypt-tv"},
		"include_crypt": true,
	}, srcSrv.handlePushSyncMountToPeer)
	if st != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting crypt push to TV, got %d", st)
	}

	// 4. Wrong PIN 4x -> 401, 5th -> 429 & revoked
	wrongPIN := "111111"
	if pin1 == wrongPIN {
		wrongPIN = "222222"
	}
	for i := 0; i < syncmount.MaxAuthFailures; i++ {
		st, _, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/push", map[string]any{
			"qr_uri":    qrURI1,
			"pin":       wrongPIN,
			"drive_ids": []string{"acc-plain-tv"},
		}, srcSrv.handlePushSyncMountToPeer)
		if i < syncmount.MaxAuthFailures-1 && st != http.StatusUnauthorized {
			t.Fatalf("wrong PIN attempt %d expected 401, got %d", i+1, st)
		}
		if i == syncmount.MaxAuthFailures-1 && st != http.StatusTooManyRequests {
			t.Fatalf("wrong PIN attempt %d expected 429, got %d", i+1, st)
		}
	}
	if snap, ok := tvSrv.syncMountMgr.GetStatus(sid1); !ok || snap.Status != syncmount.StatusRevoked {
		t.Fatalf("expected revoked status after 5 bad PINs, got %+v", snap)
	}

	// 5. QR + PIN push succeeds end-to-end & seals under TV vault
	r2 := createReceive()
	qrURI2, _ := r2["qr_uri"].(string)
	pin2, _ := r2["pin"].(string)
	sid2, _ := r2["session_id"].(string)
	st, pushRaw2, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/push", map[string]any{
		"qr_uri":    qrURI2,
		"pin":       pin2,
		"drive_ids": []string{"acc-plain-tv"},
	}, srcSrv.handlePushSyncMountToPeer)
	if st != http.StatusOK || !strings.Contains(string(pushRaw2), `"synced_count":1`) {
		t.Fatalf("qr_pin push failed: %d %s", st, string(pushRaw2))
	}
	tvCred, err := tvStore.GetCredential(ctx, "acc-plain-tv")
	if err != nil {
		t.Fatalf("TV cred missing: %v", err)
	}
	opened, err := tvVault.OpenCredential("acc-plain-tv", tvCred.Cipher, tvCred.Nonce)
	if err != nil || string(opened) != plainCredJSON {
		t.Fatalf("TV re-sealed credential mismatch: err=%v", err)
	}
	if snap, ok := tvSrv.syncMountMgr.GetStatus(sid2); !ok || snap.Status != syncmount.StatusConsumed {
		t.Fatalf("expected consumed status after push, got %+v", snap)
	}

	// 6. Manual endpoint + PIN push (no QR URI) succeeds
	r3 := createReceive()
	ep3 := r3["endpoints"].([]any)[0].(string)
	pin3, _ := r3["pin"].(string)
	st, pushRaw3, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/push", map[string]any{
		"endpoint":  ep3,
		"pin":       pin3,
		"drive_ids": []string{"acc-plain-tv"},
	}, srcSrv.handlePushSyncMountToPeer)
	if st != http.StatusOK || !strings.Contains(string(pushRaw3), `"skipped_count":1`) {
		t.Fatalf("manual endpoint push failed: %d %s", st, string(pushRaw3))
	}

	// 7. Defense-in-depth: receiver with allowCrypt=false skips crypt drive AND sensitive proxy/oauth extras even if embedded in bundle
	sum := tvSrv.applySyncMountBundle(ctx, syncmount.SyncMountBundle{
		Drives: []syncmount.DriveSyncItem{{
			AccountID:          "rogue-crypt",
			Driver:             "Quark",
			Label:              "RogueCrypt",
			VFSPath:            "/rogue",
			CredentialPlainB64: base64.StdEncoding.EncodeToString([]byte(`{}`)),
			Crypt:              &syncmount.DriveCryptSyncPayload{Enabled: true},
		}},
		Extras: &syncmount.SyncExtrasBundle{
			GlobalProxy: &syncmount.SyncProxyConfig{
				Enabled:       true,
				Type:          "http",
				Host:          "127.0.0.1",
				Port:          7890,
				AuthPassPlain: "tv-should-not-import-pass",
			},
			OAuthApps: []syncmount.SyncOAuthAppItem{{
				Driver:       "BaiduNetdisk",
				ClientID:     "tv-cid",
				ClientSecret: "tv-csec",
			}},
			MediaPrefs: json.RawMessage(`{"playback_rate":1.25}`),
		},
	}, nil, "overwrite", false, false, nil)
	if sum.SkippedCount != 1 || sum.SyncedCount != 0 {
		t.Fatalf("expected crypt drive skipped when allowCrypt=false, got %+v", sum)
	}
	if _, err := tvStore.GetAccount(ctx, "rogue-crypt"); err == nil {
		t.Fatal("rogue crypt account must not be stored on TV")
	}
	if _, ok := tvSrv.loadOAuthAppEnvelope(ctx, "BaiduNetdisk"); ok {
		t.Fatal("TV receiver (allowCrypt=false) must not import sensitive OAuth app credentials")
	}
	if rawProxy, _ := tvStore.GetPref(ctx, PrefNetworkProxy); strings.TrimSpace(rawProxy) != "" {
		t.Fatalf("TV receiver (allowCrypt=false) must not import sensitive global proxy config, got %s", rawProxy)
	}
	if rawMP, _ := tvStore.GetPref(ctx, store.PrefMediaPrefs); !strings.Contains(rawMP, "1.25") {
		t.Fatalf("TV receiver should still accept non-sensitive media_prefs, got %q", rawMP)
	}
}

func TestDiscoverPrivateLANInterfaceRanking(t *testing.T) {
	ranked := rankPrivateLANInterfaces([]rawLANInterface{
		{Name: "docker0", IP: netip.MustParseAddr("172.17.0.1")},
		{Name: "vEthernet (WSL)", IP: netip.MustParseAddr("172.24.80.1")},
		{Name: "VMware Network Adapter VMnet8", IP: netip.MustParseAddr("192.168.180.1")},
		{Name: "tailscale0", IP: netip.MustParseAddr("100.64.0.9")},
		{Name: "eth0", IP: netip.MustParseAddr("169.254.12.34")},
		{Name: "eth0", IP: netip.MustParseAddr("8.8.8.8")},
		{Name: "Ethernet", IP: netip.MustParseAddr("10.0.0.8")},
		{Name: "Wi-Fi", IP: netip.MustParseAddr("192.168.1.50")},
	})

	if len(ranked) != 6 {
		t.Fatalf("expected 6 private/cgnat interfaces (filtering link-local & public), got %d: %+v", len(ranked), ranked)
	}
	if ranked[0].IP != "192.168.1.50" || ranked[0].Kind != "lan" || !ranked[0].Preferred {
		t.Fatalf("expected Wi-Fi 192.168.1.50 first, got %+v", ranked[0])
	}
	if ranked[1].IP != "10.0.0.8" || ranked[1].Kind != "lan" {
		t.Fatalf("expected Ethernet 10.0.0.8 second, got %+v", ranked[1])
	}
	if ranked[2].IP != "100.64.0.9" || ranked[2].Kind != "cgnat" {
		t.Fatalf("expected Tailscale 100.64.0.9 third, got %+v", ranked[2])
	}
	for _, v := range ranked[3:] {
		if v.Kind != "virtual" || v.Preferred {
			t.Fatalf("expected virtual NICs ranked last and non-preferred, got %+v", v)
		}
	}

	// P2-1: within tier 0, named physical NIC (10.x Ethernet) must beat unrecognized adapter (192.168.137.1);
	// common TUN/hotspot/Clash names must classify as virtual without false-matching utun3 or Local Area Connection.
	ranked2 := rankPrivateLANInterfaces([]rawLANInterface{
		{Name: "CustomAdapter", IP: netip.MustParseAddr("192.168.137.1")},
		{Name: "Ethernet", IP: netip.MustParseAddr("10.0.0.8")},
		{Name: "Local Area Connection", IP: netip.MustParseAddr("192.168.1.20")},
		{Name: "utun3", IP: netip.MustParseAddr("100.64.0.12")},
		{Name: "wintun", IP: netip.MustParseAddr("198.18.0.1")},
		{Name: "Clash", IP: netip.MustParseAddr("172.20.10.2")},
		{Name: "mihomo", IP: netip.MustParseAddr("172.20.10.3")},
		{Name: "sing-tun", IP: netip.MustParseAddr("172.19.0.1")},
		{Name: "Local Area Connection* 10", IP: netip.MustParseAddr("192.168.137.2")},
		{Name: "tun0", IP: netip.MustParseAddr("10.8.0.2")},
		{Name: "tap0", IP: netip.MustParseAddr("10.9.0.2")},
		{Name: "TAP-Windows Adapter V9", IP: netip.MustParseAddr("10.10.0.2")},
	})
	if len(ranked2) < 2 || ranked2[0].IP != "10.0.0.8" || ranked2[0].Name != "Ethernet" {
		t.Fatalf("expected physical Ethernet 10.0.0.8 first ahead of unrecognized 192.168.137.1, got %+v", ranked2)
	}
	byName := make(map[string]LANInterfaceInfoDTO, len(ranked2))
	for _, item := range ranked2 {
		byName[item.Name] = item
	}
	if got, ok := byName["Local Area Connection"]; !ok || got.Kind != "lan" {
		t.Fatalf("expected Local Area Connection to stay lan, got ok=%v item=%+v", ok, got)
	}
	if got, ok := byName["utun3"]; !ok || got.Kind != "cgnat" {
		t.Fatalf("expected utun3 to stay cgnat, got ok=%v item=%+v", ok, got)
	}
	for _, vName := range []string{"Clash", "mihomo", "sing-tun", "Local Area Connection* 10", "tun0", "tap0", "TAP-Windows Adapter V9"} {
		got, ok := byName[vName]
		if !ok || got.Kind != "virtual" || got.Preferred {
			t.Fatalf("expected %s to classify as virtual (preferred=false), got ok=%v item=%+v", vName, ok, got)
		}
	}
	if _, leaked := byName["wintun"]; leaked {
		t.Fatalf("expected non-private wintun 198.18.0.1 filtered out, got %+v", byName["wintun"])
	}
	if !isVirtualInterfaceName("wintun") || !isVirtualInterfaceName("Meta TUN") {
		t.Fatal("expected wintun and Meta TUN to match isVirtualInterfaceName")
	}
	if isVirtualInterfaceName("utun3") || isVirtualInterfaceName("Local Area Connection") || isVirtualInterfaceName("Ethernet") {
		t.Fatal("isVirtualInterfaceName false-matched physical or utun interface")
	}
}

func TestSyncMountLANClaimGraceReuseAndExtrasRoundTrip(t *testing.T) {
	lightKDF := syncmount.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	prevKDF := syncMountTestKDF
	syncMountTestKDF = &lightKDF
	defer func() { syncMountTestKDF = prevKDF }()

	ctx := context.Background()
	srcSealer, _ := vault.NewMemorySealer()
	dstSealer, _ := vault.NewMemorySealer()
	otherSealer, _ := vault.NewMemorySealer()
	srcSrv, srcStore, srcVault := newTestDeviceServer(t, srcSealer, "src-pass-123456")
	dstSrv, dstStore, dstVault := newTestDeviceServer(t, dstSealer, "dst-pass-654321")
	otherSrv, _, _ := newTestDeviceServer(t, otherSealer, "oth-pass-999999")
	defer func() { _ = srcSrv.Close(ctx) }()
	defer func() { _ = dstSrv.Close(ctx) }()
	defer func() { _ = otherSrv.Close(ctx) }()

	// Seed drive + all 5 extras on srcSrv
	c1, n1, _ := srcVault.SealCredential("acc-ex", []byte(`{"address":"http://127.0.0.1:9191/","username":"u1"}`))
	_ = srcStore.SaveAccountWithCredential(ctx, store.Account{ID: "acc-ex", Driver: "BaiduNetdisk", Label: "WorkBaidu", Status: "ok"}, store.Credential{AccountID: "acc-ex", Cipher: c1, Nonce: n1})
	_ = srcStore.SaveMount(ctx, store.Mount{ID: "mnt-ex", AccountID: "acc-ex", VFSPath: "/work", VolumeName: "WorkBaidu"})

	// 1. GlobalProxy with Vault-sealed password
	pC, pN, _ := srcVault.SealCredential(VaultProxyGlobalAAD, []byte("super-proxy-pass-99"))
	_ = srcSrv.saveProxyEnvelope(ctx, driver.NetworkProxyEnvelope{
		Enabled:           true,
		Type:              "socks5",
		Host:              "192.168.1.2",
		Port:              1080,
		Username:          "alice",
		AuthPassCipherB64: base64.RawStdEncoding.EncodeToString(pC),
		AuthPassNonceB64:  base64.RawStdEncoding.EncodeToString(pN),
		DriveModes:        map[string]string{"acc-ex": ProxyModeGlobal},
		ProxiedDriveIDs:   []string{"acc-ex"},
	})

	// 2. OAuthApp with Vault-sealed secret
	oPayload, _ := json.Marshal(oauthAppSealedPayload{ClientID: "baidu-client-id-1234", ClientSecret: "baidu-super-secret-5678"})
	oC, oN, _ := srcVault.SealCredential(VaultOAuthAppAADPrefix+"BaiduNetdisk", oPayload)
	oPref, _ := json.Marshal(oauthAppPrefEnvelope{
		Driver:       "BaiduNetdisk",
		ClientIDMask: maskOAuthClientID("baidu-client-id-1234"),
		CipherB64:    base64.RawStdEncoding.EncodeToString(oC),
		NonceB64:     base64.RawStdEncoding.EncodeToString(oN),
	})
	_ = srcStore.SetPref(ctx, PrefOAuthAppPrefix+"BaiduNetdisk", string(oPref))

	// 3. UnionPool
	_, _ = srcStore.CreateUnionPool(ctx, store.UnionPool{
		ID:          "pool-1",
		Name:        "MergedPool",
		WritePolicy: "most_free",
		ReadPolicy:  "all_merge",
		Enabled:     true,
		MembersJSON: `[{"account_id":"acc-ex","root_path":"/","priority":1}]`,
	})

	// 4. Favorites
	_ = srcSrv.saveQuickAccessList(ctx, PrefQuickAccessFavorites, []QuickAccessItem{
		{DriveID: "acc-ex", Path: "/docs", Name: "Docs"},
	})

	// 5. MediaPrefs
	_ = srcStore.SetPref(ctx, store.PrefMediaPrefs, `{"playback_rate":1.5,"auto_play_next":true}`)

	// Check GET /api/sync-mount/lan-ips returns desensitized extras_summary
	st, ipsRaw, _ := srcSrv.invokeInternalHandler(ctx, http.MethodGet, "/api/sync-mount/lan-ips", nil, srcSrv.handleListSyncMountLANIPs)
	if st != http.StatusOK {
		t.Fatalf("lan-ips expected 200, got %d %s", st, string(ipsRaw))
	}
	if strings.Contains(string(ipsRaw), "super-proxy-pass-99") || strings.Contains(string(ipsRaw), "baidu-super-secret-5678") {
		t.Fatalf("lan-ips leaked secret: %s", string(ipsRaw))
	}
	var ipsDTO SyncMountLANIPsResponseDTO
	_ = json.Unmarshal(ipsRaw, &ipsDTO)
	if !ipsDTO.ExtrasSummary.GlobalProxyActive || len(ipsDTO.ExtrasSummary.OAuthAppDrivers) != 1 ||
		ipsDTO.ExtrasSummary.UnionPoolCount != 1 || ipsDTO.ExtrasSummary.FavoriteCount != 1 || !ipsDTO.ExtrasSummary.HasMediaPrefs {
		t.Fatalf("unexpected extras_summary: %+v", ipsDTO.ExtrasSummary)
	}

	// Create LAN session with all 5 extras
	st, lanRaw, _ := srcSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/sessions", map[string]any{
		"drive_ids": []string{"acc-ex"},
		"mode":      "lan",
		"bind_ips":  []string{"127.0.0.1"},
		"extras": map[string]bool{
			"global_proxy": true,
			"oauth_apps":   true,
			"union_pools":  true,
			"favorites":    true,
			"media_prefs":  true,
		},
	}, srcSrv.handleCreateSyncMountSession)
	if st != http.StatusOK {
		t.Fatalf("create LAN session with extras failed: %d %s", st, string(lanRaw))
	}
	var lanSess SyncMountSessionCreateDTO
	_ = json.Unmarshal(lanRaw, &lanSess)
	if len(lanSess.ExtrasIncluded) != 5 {
		t.Fatalf("expected 5 extras_included, got %v", lanSess.ExtrasIncluded)
	}

	// First preview on dstSrv succeeds & leaks zero secrets
	st, prev1Raw, _ := dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": lanSess.QRURI,
	}, dstSrv.handlePreviewSyncMount)
	if st != http.StatusOK {
		t.Fatalf("first LAN preview failed: %d %s", st, string(prev1Raw))
	}
	if strings.Contains(string(prev1Raw), "super-proxy-pass-99") || strings.Contains(string(prev1Raw), "baidu-super-secret-5678") {
		t.Fatalf("preview leaked sensitive extras secret: %s", string(prev1Raw))
	}
	var prev1 SyncMountPreviewResponseDTO
	_ = json.Unmarshal(prev1Raw, &prev1)
	if prev1.Extras == nil || !prev1.Extras.HasGlobalProxy || len(prev1.Extras.OAuthAppDrivers) != 1 || prev1.Extras.UnionPoolCount != 1 || prev1.Extras.FavoriteCount != 1 || !prev1.Extras.HasMediaPrefs {
		t.Fatalf("unexpected preview extras: %+v", prev1.Extras)
	}

	// Re-scan same LAN QR while staging active -> reuses staging without 410!
	st, prev2Raw, _ := dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": lanSess.QRURI,
	}, dstSrv.handlePreviewSyncMount)
	if st != http.StatusOK {
		t.Fatalf("second LAN preview (active staging reuse) failed: %d %s", st, string(prev2Raw))
	}

	// Expire staging entry artificially (simulating user stayed > TTL on preview then re-scanned) -> re-pulls with stable clientNonce without 410!
	dstSrv.syncMountStage.mu.Lock()
	for k, e := range dstSrv.syncMountStage.entries {
		e.wipe()
		delete(dstSrv.syncMountStage.entries, k)
	}
	dstSrv.syncMountStage.mu.Unlock()

	st, prev3Raw, _ := dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": lanSess.QRURI,
	}, dstSrv.handlePreviewSyncMount)
	if st != http.StatusOK {
		t.Fatalf("third LAN preview (stable clientNonce re-pull after staging expiry) failed: %d %s", st, string(prev3Raw))
	}
	var prev3 SyncMountPreviewResponseDTO
	_ = json.Unmarshal(prev3Raw, &prev3)

	// Different device (otherSrv) attempting to pull same claimed LAN QR MUST still get 410 Gone!
	st, _, _ = otherSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": lanSess.QRURI,
	}, otherSrv.handlePreviewSyncMount)
	if st != http.StatusGone {
		t.Fatalf("expected 410 Gone for second device trying to claim LAN session, got %d", st)
	}

	// Apply on dstSrv with Favorites unchecked (4 of 5 extras applied)
	st, applyRaw, _ := dstSrv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/apply", map[string]any{
		"staging_id":      prev3.StagingID,
		"conflict_policy": "overwrite",
		"auto_mount":      false,
		"selected_extras": map[string]bool{
			"global_proxy": true,
			"oauth_apps":   true,
			"union_pools":  true,
			"favorites":    false,
			"media_prefs":  true,
		},
	}, dstSrv.handleApplySyncMount)
	if st != http.StatusOK {
		t.Fatalf("apply with extras failed: %d %s", st, string(applyRaw))
	}

	// Verify Vault re-sealing on dstSrv for GlobalProxy and OAuthApp
	dstProxyEnv, err := dstSrv.loadProxyEnvelope(ctx)
	if err != nil || !dstProxyEnv.Enabled || dstProxyEnv.Host != "192.168.1.2" {
		t.Fatalf("dst global proxy mismatch: %+v err=%v", dstProxyEnv, err)
	}
	proxyC, _ := decodeMigrationB64(dstProxyEnv.AuthPassCipherB64)
	proxyN, _ := decodeMigrationB64(dstProxyEnv.AuthPassNonceB64)
	proxyPassPlain, err := dstVault.OpenCredential(VaultProxyGlobalAAD, proxyC, proxyN)
	if err != nil || string(proxyPassPlain) != "super-proxy-pass-99" {
		t.Fatalf("dst proxy password Vault reseal failed: %q err=%v", string(proxyPassPlain), err)
	}

	dstOAuthEnv, ok := dstSrv.loadOAuthAppEnvelope(ctx, "BaiduNetdisk")
	if !ok {
		t.Fatal("dst BaiduNetdisk OAuth app missing")
	}
	oaC, _ := decodeMigrationB64(dstOAuthEnv.CipherB64)
	oaN, _ := decodeMigrationB64(dstOAuthEnv.NonceB64)
	oaPlain, err := dstVault.OpenCredential(VaultOAuthAppAADPrefix+"BaiduNetdisk", oaC, oaN)
	if err != nil || !strings.Contains(string(oaPlain), "baidu-super-secret-5678") {
		t.Fatalf("dst OAuth secret Vault reseal failed: %q err=%v", string(oaPlain), err)
	}

	if pools, err := dstStore.ListUnionPools(ctx); err != nil || len(pools) != 1 || pools[0].Name != "MergedPool" {
		t.Fatalf("dst union pools mismatch: %+v err=%v", pools, err)
	}
	if favs, _ := dstSrv.loadQuickAccessList(ctx, PrefQuickAccessFavorites); len(favs) != 0 {
		t.Fatalf("expected favorites skipped when unchecked, got %+v", favs)
	}
	if rawMP, _ := dstStore.GetPref(ctx, store.PrefMediaPrefs); !strings.Contains(rawMP, "1.5") {
		t.Fatalf("dst media prefs mismatch: %q", rawMP)
	}
}

// raceDetectMountPlatform 模拟高延迟挂载注册窗口，用于 -race 校验并发自动挂载绝不重复分配同一盘符或 Linux 目录。
type raceDetectMountPlatform struct {
	mu           sync.Mutex
	linuxMode    bool
	mountDelay   time.Duration
	active       map[string]platform.ActiveMount
	mountHistory []string
	duplicateErr string
}

func (p *raceDetectMountPlatform) PreflightCheck(context.Context) (platform.PreflightReport, error) {
	return platform.PreflightReport{Ready: true, Backend: platform.BackendWebDAV}, nil
}

func (p *raceDetectMountPlatform) AvailableDriveLetters() ([]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.linuxMode {
		cands := []string{"/home/test/RockPan", "/mnt/rockpan"}
		var out []string
		for _, c := range cands {
			if _, used := p.active[c]; !used {
				out = append(out, c)
			}
		}
		return out, nil
	}
	var out []string
	for ch := byte('Z'); ch >= 'D'; ch-- {
		l := string(ch) + ":"
		if _, used := p.active[l]; !used {
			out = append(out, l)
		}
	}
	return out, nil
}

func (p *raceDetectMountPlatform) Mount(ctx context.Context, req platform.MountRequest) (platform.ActiveMount, error) {
	if p.mountDelay > 0 {
		select {
		case <-time.After(p.mountDelay):
		case <-ctx.Done():
			return platform.ActiveMount{}, ctx.Err()
		}
	}
	slot := strings.TrimSpace(req.Letter)
	if !p.linuxMode {
		norm, err := platform.NormalizeDriveLetter(slot)
		if err != nil {
			return platform.ActiveMount{}, err
		}
		slot = norm
	} else {
		slot = canonicalMountSlot(slot)
		if slot == "" || !strings.HasPrefix(slot, "/") {
			return platform.ActiveMount{}, fmt.Errorf("invalid linux mount target: %q", req.Letter)
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if prev, dup := p.active[slot]; dup {
		p.duplicateErr = fmt.Sprintf("duplicate mount slot %s: existing=%s incoming=%s", slot, prev.MountID, req.MountID)
		return platform.ActiveMount{}, fmt.Errorf("%s", p.duplicateErr)
	}
	am := platform.ActiveMount{
		MountID:    req.MountID,
		Letter:     slot,
		MountPoint: slot,
		Backend:    platform.BackendWebDAV,
		VFSPath:    req.VFSPath,
		MountedAt:  time.Now().Unix(),
	}
	p.active[slot] = am
	p.mountHistory = append(p.mountHistory, slot)
	return am, nil
}

func (p *raceDetectMountPlatform) Unmount(_ context.Context, letter string) error {
	p.mu.Lock()
	delete(p.active, canonicalMountSlot(letter))
	p.mu.Unlock()
	return nil
}

func (p *raceDetectMountPlatform) UnmountAll(context.Context) error {
	p.mu.Lock()
	clear(p.active)
	p.mu.Unlock()
	return nil
}

func (p *raceDetectMountPlatform) ListActiveMounts() []platform.ActiveMount {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]platform.ActiveMount, 0, len(p.active))
	for _, am := range p.active {
		out = append(out, am)
	}
	return out
}

func TestApplySyncMountBundleConcurrentUniqueSlotsAndContextCancel(t *testing.T) {
	runCase := func(t *testing.T, linuxMode bool) {
		ctx := context.Background()
		tmp := t.TempDir()
		st, err := store.Open(ctx, filepath.Join(tmp, "sync_race.db"))
		if err != nil {
			t.Fatalf("store.Open: %v", err)
		}
		defer func() { _ = st.Close() }()

		sealer, err := vault.NewMemorySealer()
		if err != nil {
			t.Fatalf("NewMemorySealer: %v", err)
		}
		vl := vault.New(sealer)
		env, err := vl.InitNew("")
		if err != nil {
			t.Fatalf("vault.InitNew: %v", err)
		}
		if err := st.SaveVaultMeta(ctx, store.VaultMeta{
			HasMasterPwd: env.HasMasterPwd,
			WrappedDEK:   env.WrappedDEK,
			Nonce:        env.Nonce,
			Salt:         env.Salt,
		}); err != nil {
			t.Fatalf("SaveVaultMeta: %v", err)
		}

		drvMgr, err := driver.NewManager(driver.ManagerConfig{
			DataDir: tmp,
			TempDir: tmp,
			Store:   st,
			Vault:   vl,
		})
		if err != nil {
			t.Fatalf("driver.NewManager: %v", err)
		}
		for i := 1; i <= 6; i++ {
			id := fmt.Sprintf("acc-conc-%d", i)
			drvMgr.RegisterCustomDriver(id, fakedriver.New(id, id, nil))
		}

		vfsInst := vfs.New(vfs.Config{StagingDir: tmp})
		gwSrv, err := gw.NewServer(gw.Config{VFS: vfsInst, ListenAddr: "127.0.0.1:0"})
		if err != nil {
			t.Fatalf("gw.NewServer: %v", err)
		}
		if err := gwSrv.Start(); err != nil {
			t.Fatalf("gw.Start: %v", err)
		}
		defer func() { _ = gwSrv.Close(context.Background()) }()

		plat := &raceDetectMountPlatform{
			linuxMode:  linuxMode,
			mountDelay: 15 * time.Millisecond,
			active:     make(map[string]platform.ActiveMount),
		}

		srv, err := NewServer(Config{
			ListenAddr: "127.0.0.1:0",
			Store:      st,
			Vault:      vl,
			DriverMgr:  drvMgr,
			VFS:        vfsInst,
			Gateway:    gwSrv,
			Platform:   plat,
		})
		if err != nil {
			t.Fatalf("NewServer: %v", err)
		}
		defer func() { _ = srv.Close(context.Background()) }()

		items := make([]syncmount.DriveSyncItem, 0, 6)
		for i := 1; i <= 6; i++ {
			items = append(items, syncmount.DriveSyncItem{
				AccountID:       fmt.Sprintf("acc-conc-%d", i),
				Driver:          "WebDAV",
				Label:           fmt.Sprintf("Drive-%d", i),
				VFSPath:         fmt.Sprintf("/drive-%d", i),
				AutoMount:       true,
				CredentialPlain: `{"address":"http://127.0.0.1:9999/"}`,
			})
		}

		summary := srv.applySyncMountBundle(ctx, syncmount.SyncMountBundle{
			SchemaVersion: syncmount.FormatVersion,
			SessionID:     "sid-conc-test",
			Drives:        items,
		}, nil, "overwrite", true, false, nil)

		if summary.SyncedCount != 6 || summary.MountedCount != 6 || summary.FailedMountCount != 0 {
			t.Fatalf("expected 6 synced & 6 mounted, got %+v", summary)
		}
		if plat.duplicateErr != "" {
			t.Fatalf("detected duplicate mount slot collision: %s", plat.duplicateErr)
		}
		active := plat.ListActiveMounts()
		if len(active) != 6 {
			t.Fatalf("expected 6 unique active mounts, got %d: %+v", len(active), active)
		}
		seenSlots := make(map[string]bool, len(active))
		for _, am := range active {
			slot := canonicalMountSlot(am.Letter)
			if slot == "" || seenSlots[slot] {
				t.Fatalf("empty or duplicate slot %q in %+v", slot, active)
			}
			if linuxMode && !strings.HasPrefix(slot, "/") {
				t.Fatalf("expected linux mount directory, got %q", slot)
			}
			seenSlots[slot] = true
		}

		// 验证：当 ctx 在阶段 2 等待并发信号量期间超时，排队任务必须立即经 select(<-ctx.Done()) 退出且不再启动新挂载。
		timeoutPlat := &raceDetectMountPlatform{
			linuxMode:  linuxMode,
			mountDelay: 80 * time.Millisecond,
			active:     make(map[string]platform.ActiveMount),
		}
		timeoutSrv, err := NewServer(Config{
			ListenAddr: "127.0.0.1:0",
			Store:      st,
			Vault:      vl,
			DriverMgr:  drvMgr,
			VFS:        vfsInst,
			Gateway:    gwSrv,
			Platform:   timeoutPlat,
		})
		if err != nil {
			t.Fatalf("NewServer(timeout): %v", err)
		}
		defer func() { _ = timeoutSrv.Close(context.Background()) }()

		timeoutItems := make([]syncmount.DriveSyncItem, 0, 8)
		for i := 1; i <= 8; i++ {
			id := fmt.Sprintf("acc-sem-to-%d", i)
			drvMgr.RegisterCustomDriver(id, fakedriver.New(id, id, nil))
			timeoutItems = append(timeoutItems, syncmount.DriveSyncItem{
				AccountID:       id,
				Driver:          "WebDAV",
				Label:           fmt.Sprintf("TimeoutDrive-%d", i),
				VFSPath:         fmt.Sprintf("/timeout-drive-%d", i),
				AutoMount:       true,
				CredentialPlain: `{"address":"http://127.0.0.1:9999/"}`,
			})
		}
		// 给予充足时间完成阶段 1 SQLite 写入，但在首批 4 个挂载（各 80ms）完成前触发总超时，拦截后续 4 个排队任务。
		shortCtx, shortCancel := context.WithTimeout(ctx, 40*time.Millisecond)
		defer shortCancel()
		toSum := timeoutSrv.applySyncMountBundle(shortCtx, syncmount.SyncMountBundle{
			SchemaVersion: syncmount.FormatVersion,
			SessionID:     "sid-sem-timeout",
			Drives:        timeoutItems,
		}, nil, "overwrite", true, false, nil)
		if toSum.MountedCount != 0 {
			t.Fatalf("expected 0 completed mounts when overall ctx times out mid-flight, got %+v", toSum)
		}
		if toSum.FailedMountCount == 0 {
			t.Fatalf("expected failed mount records on timeout, got %+v", toSum)
		}
		timeoutPlat.mu.Lock()
		histLen := len(timeoutPlat.mountHistory)
		timeoutPlat.mu.Unlock()
		if histLen > syncMountApplyMaxConcurrency {
			t.Fatalf("expected at most %d mounts started before ctx timeout, got %d", syncMountApplyMaxConcurrency, histLen)
		}
	}

	t.Run("windows_drive_letters", func(t *testing.T) { runCase(t, false) })
	t.Run("linux_mount_directories", func(t *testing.T) { runCase(t, true) })
}

func TestBuildSyncMountBundleWipesPlaintextOnError(t *testing.T) {
	ctx := context.Background()
	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatalf("NewMemorySealer: %v", err)
	}
	srv, st, vl := newTestDeviceServer(t, sealer, "wipe-test-master-pass")
	defer func() { _ = srv.Close(ctx) }()

	// Drive 1: 普通网盘（成功解封）
	c1, n1, _ := vl.SealCredential("acc-w1", []byte(`{"cookie":"top-secret-plain-1"}`))
	_ = st.SaveAccountWithCredential(ctx, store.Account{ID: "acc-w1", Driver: "WebDAV", Label: "Plain1", Status: "ok"}, store.Credential{AccountID: "acc-w1", Cipher: c1, Nonce: n1})
	_ = st.SaveMount(ctx, store.Mount{ID: "mnt-w1", AccountID: "acc-w1", VFSPath: "/w1"})

	// Drive 2: 加密网盘（未勾选 includeCrypt 时触发错误返回）
	c2, n2, _ := vl.SealCredential("acc-w2", []byte(`{"cookie":"top-secret-plain-2"}`))
	_ = st.SaveAccountWithCredential(ctx, store.Account{ID: "acc-w2", Driver: "BaiduNetdisk", Label: "Crypt2", Status: "ok"}, store.Credential{AccountID: "acc-w2", Cipher: c2, Nonce: n2})
	_ = st.SaveMount(ctx, store.Mount{ID: "mnt-w2", AccountID: "acc-w2", VFSPath: "/w2"})
	cp, cn, _ := vl.SealCredential("crypt:mnt-w2", []byte("crypt-pass-2"))
	cEnv, _ := json.Marshal(cryptMountEnvelope{
		Enabled:   true,
		CipherB64: base64.RawStdEncoding.EncodeToString(cp),
		NonceB64:  base64.RawStdEncoding.EncodeToString(cn),
	})
	_ = st.SetPref(ctx, prefCryptMountPrefix+"mnt-w2", string(cEnv))

	// 同时写入损坏的 OAuth 密文以测试 extras 解封报错路径擦除
	pC, pN, _ := vl.SealCredential(VaultProxyGlobalAAD, []byte("proxy-secret-pass"))
	_ = srv.saveProxyEnvelope(ctx, driver.NetworkProxyEnvelope{
		Enabled:           true,
		Type:              "http",
		Host:              "127.0.0.1",
		Port:              7890,
		AuthPassCipherB64: base64.RawStdEncoding.EncodeToString(pC),
		AuthPassNonceB64:  base64.RawStdEncoding.EncodeToString(pN),
	})
	badOAuth, _ := json.Marshal(oauthAppPrefEnvelope{
		Driver:    "BaiduNetdisk",
		CipherB64: base64.RawStdEncoding.EncodeToString([]byte("corrupted-cipher")),
		NonceB64:  base64.RawStdEncoding.EncodeToString([]byte("123456789012")),
	})
	_ = st.SetPref(ctx, PrefOAuthAppPrefix+"BaiduNetdisk", string(badOAuth))

	// 场景 A：Drive 1 已解封后 Drive 2 触发错误 -> 返回空 bundle 且不泄露任何明文
	b1, err := srv.buildSyncMountBundle(ctx, []string{"acc-w1", "acc-w2"}, false, "sid-err-1", nil)
	if err == nil {
		t.Fatal("expected error when crypt drive included without includeCrypt")
	}
	if len(b1.Drives) != 0 || b1.Extras != nil || b1.SessionID != "" {
		t.Fatalf("expected wiped empty bundle on drive error, got %+v", b1)
	}

	// 场景 B：Drive 1 与 GlobalProxy 已解封后 OAuthApps 解封报错 -> 返回空 bundle 且全部已解封明文被擦除
	b2, err := srv.buildSyncMountBundle(ctx, []string{"acc-w1"}, false, "sid-err-2", &SyncMountExtrasSelection{
		GlobalProxy: true,
		OAuthApps:   true,
	})
	if err == nil {
		t.Fatal("expected error when OAuth ciphertext is corrupted")
	}
	if len(b2.Drives) != 0 || b2.Extras != nil || b2.SessionID != "" {
		t.Fatalf("expected wiped empty bundle on extras error, got %+v", b2)
	}
}

func TestSyncMountLANStagingReuseConcurrentRace(t *testing.T) {
	st := newSyncMountStagingStore()
	makeEntry := func(id, ticketID, mode string) *syncMountStagingEntry {
		return &syncMountStagingEntry{
			id:        id,
			ticketID:  ticketID,
			mode:      mode,
			expiresAt: time.Now().Unix() + 180,
			bundle: syncmount.SyncMountBundle{
				SourceDevice: "Race-Desktop",
				Drives: []syncmount.DriveSyncItem{{
					AccountID:       "acc-race",
					Driver:          "WebDAV",
					Label:           "RaceNAS",
					VFSPath:         "/race",
					CredentialPlain: `{"user":"secret-user"}`,
				}},
				Extras: &syncmount.SyncExtrasBundle{
					GlobalProxy: &syncmount.SyncProxyConfig{
						Enabled:       true,
						Type:          "http",
						Host:          "192.168.1.9",
						Port:          7890,
						AuthPassPlain: "race-proxy-val",
					},
					MediaPrefs: json.RawMessage(`{"playback_rate":1.25}`),
				},
			},
			lanKAuth:  []byte("0123456789abcdef0123456789abcdef"),
			createdAt: time.Now(),
		}
	}

	st.put(makeEntry("init-1", "lan-race-sid", "lan"))

	var wg sync.WaitGroup
	for r := 0; r < 8; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 150; i++ {
				snap, ok := st.findActiveLANPreviewSnapshot("lan-race-sid")
				if !ok {
					continue
				}
				if snap.TicketID != "lan-race-sid" || snap.Mode != "lan" || len(snap.Drives) != 1 || snap.Drives[0].AccountID == "" {
					t.Errorf("invalid snapshot: %+v", snap)
					return
				}
				if snap.ExtrasPreview == nil || !snap.ExtrasPreview.HasGlobalProxy {
					t.Errorf("expected extras preview in snapshot, got %+v", snap.ExtrasPreview)
					return
				}
			}
		}()
	}

	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 80; i++ {
				st.put(makeEntry(fmt.Sprintf("lan-%d-%d", worker, i), "lan-race-sid", "lan"))
				for ev := 0; ev < syncMountMaxStaging+1; ev++ {
					st.put(makeEntry(fmt.Sprintf("ev-%d-%d-%d", worker, i, ev), fmt.Sprintf("other-%d-%d-%d", worker, i, ev), "lan"))
				}
			}
		}(w)
	}

	for tk := 0; tk < 2; tk++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 80; i++ {
				if e, ok := st.take(fmt.Sprintf("lan-%d-%d", worker, i)); ok {
					e.wipe()
				}
				if i%10 == 0 {
					st.deleteByTicketID("lan-race-sid")
				}
			}
		}(tk)
	}
	wg.Wait()
	st.closeAll()
}

func TestSyncMountLANClientsDisableRedirects(t *testing.T) {
	lightKDF := syncmount.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	prevKDF := syncMountTestKDF
	syncMountTestKDF = &lightKDF
	defer func() { syncMountTestKDF = prevKDF }()

	ctx := context.Background()
	var canaryHits atomic.Int64
	canary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		canaryHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer canary.Close()

	var pingMode atomic.Int32
	var infoMode atomic.Int32
	var ackHits atomic.Int64
	redirectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sync/v1/ping":
			if pingMode.Load() == 1 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"ok":true}`))
				return
			}
		case "/sync/v1/receive-info":
			if infoMode.Load() == 1 {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				salt := base64.RawURLEncoding.EncodeToString([]byte("0123456789abcdef"))
				_, _ = fmt.Fprintf(w, `{"ok":true,"sid":"push-sid-redir","target_device":"TV","dfp":"dfp","allow_crypt":false,"expires_at":%d,"server_time":%d,"kdf":{"t":1,"m":8192,"p":1},"salt":"%s"}`,
					time.Now().Unix()+180, time.Now().Unix(), salt)
				return
			}
		case "/sync/v1/ack":
			ackHits.Add(1)
		}
		http.Redirect(w, r, canary.URL+"/canary", http.StatusFound)
	}))
	defer redirectSrv.Close()
	redirEP := redirectSrv.Listener.Addr().String()

	// 1. Direct helper check
	resp, err := newSyncMountLANHTTPClient(2 * time.Second).Get(redirectSrv.URL + "/sync/v1/ping")
	if err != nil {
		t.Fatalf("helper GET failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 ErrUseLastResponse, got %d", resp.StatusCode)
	}

	sealer, _ := vault.NewMemorySealer()
	srv, st, vl := newTestDeviceServer(t, sealer, "redir-master-pass")
	defer func() { _ = srv.Close(ctx) }()
	c1, n1, _ := vl.SealCredential("acc-r1", []byte(`{"address":"http://127.0.0.1:9100/"}`))
	_ = st.SaveAccountWithCredential(ctx, store.Account{ID: "acc-r1", Driver: "WebDAV", Label: "R1", Status: "ok"}, store.Credential{AccountID: "acc-r1", Cipher: c1, Nonce: n1})
	_ = st.SaveMount(ctx, store.Mount{ID: "mnt-r1", AccountID: "acc-r1", VFSPath: "/r1"})

	// 2. probePushReceiver receive-info 302
	code, _, _ := srv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/push-probe", map[string]any{
		"endpoint": redirEP,
	}, srv.handleProbeSyncMountPush)
	if code != http.StatusFound {
		t.Fatalf("expected probe 302, got %d", code)
	}

	// 3. handlePreviewLANSyncMount ping 302, then ping 200 + pull 302
	masterKey := make([]byte, 32)
	_, _ = rand.Read(masterKey)
	sid, _ := syncmount.GenerateRandomID()
	exp := time.Now().Unix() + 180
	lanURI, err := syncmount.EncodeLANTicketURI(syncmount.LANTicket{
		V: syncmount.FormatVersion, SID: sid, Endpoints: []string{redirEP},
		Key: masterKey, Exp: exp, Cnt: 1, DeviceFP: syncmount.DeriveDeviceFingerprint("R1"),
	})
	if err != nil {
		t.Fatalf("EncodeLANTicketURI: %v", err)
	}
	code, _, _ = srv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": lanURI,
	}, srv.handlePreviewSyncMount)
	if code != http.StatusFound {
		t.Fatalf("expected ping 302, got %d", code)
	}
	pingMode.Store(1)
	code, _, _ = srv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": lanURI,
	}, srv.handlePreviewSyncMount)
	if code != http.StatusFound {
		t.Fatalf("expected pull 302, got %d", code)
	}

	// 4. handlePushSyncMountToPeer receive-info 200 + push 302
	infoMode.Store(1)
	code, _, _ = srv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/push", map[string]any{
		"endpoint":  redirEP,
		"pin":       "123456",
		"drive_ids": []string{"acc-r1"},
	}, srv.handlePushSyncMountToPeer)
	if code != http.StatusFound {
		t.Fatalf("expected push 302, got %d", code)
	}

	// 5. handleApplySyncMount async ack 302
	srv.ensureSyncMountInfra()
	srv.syncMountStage.put(&syncMountStagingEntry{
		id:        "stg-ack-redir",
		ticketID:  "tid-ack-redir",
		mode:      "lan",
		expiresAt: exp,
		bundle: syncmount.SyncMountBundle{
			Drives: []syncmount.DriveSyncItem{{
				AccountID:       "acc-ack",
				Driver:          "WebDAV",
				Label:           "Ack",
				VFSPath:         "/ack",
				CredentialPlain: `{"address":"http://127.0.0.1:9101/"}`,
			}},
		},
		lanEndpoint: redirEP,
		lanNonce:    "n-ack",
		lanKAuth:    make([]byte, 32),
		createdAt:   time.Now(),
	})
	code, _, _ = srv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/apply", map[string]any{
		"staging_id": "stg-ack-redir",
		"auto_mount": false,
	}, srv.handleApplySyncMount)
	if code != http.StatusOK {
		t.Fatalf("expected apply 200, got %d", code)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && ackHits.Load() == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if ackHits.Load() == 0 {
		t.Fatal("expected async ack request to reach redirectSrv")
	}

	if canaryHits.Load() != 0 {
		t.Fatalf("expected zero redirect follows to canary, got %d", canaryHits.Load())
	}
}

func TestSyncMountKeepNewExtrasPreserveRemapAndProxyValidation(t *testing.T) {
	ctx := context.Background()

	// Case A: existing local drive + all 5 extras preserved under keep_new, favorites merged + remapped, new union pool remapped.
	sealerA, _ := vault.NewMemorySealer()
	srvA, stA, vlA := newTestDeviceServer(t, sealerA, "keepnew-pass-1")
	defer func() { _ = srvA.Close(ctx) }()

	c1, n1, _ := vlA.SealCredential("acc-1", []byte(`{"address":"http://127.0.0.1:1001/"}`))
	_ = stA.SaveAccountWithCredential(ctx, store.Account{ID: "acc-1", Driver: "WebDAV", Label: "Local1", Status: "ok"}, store.Credential{AccountID: "acc-1", Cipher: c1, Nonce: n1})
	_ = stA.SaveMount(ctx, store.Mount{ID: "mnt-local-1", AccountID: "acc-1", VFSPath: "/local1"})

	_ = srvA.saveProxyEnvelope(ctx, driver.NetworkProxyEnvelope{Enabled: true, Type: "http", Host: "10.1.1.1", Port: 8080})
	locOAuth, _ := json.Marshal(oauthAppSealedPayload{ClientID: "local-cid", ClientSecret: "local-csec"})
	loC, loN, _ := vlA.SealCredential(VaultOAuthAppAADPrefix+"BaiduNetdisk", locOAuth)
	loPref, _ := json.Marshal(oauthAppPrefEnvelope{
		Driver: "BaiduNetdisk", ClientIDMask: maskOAuthClientID("local-cid"),
		CipherB64: base64.RawStdEncoding.EncodeToString(loC),
		NonceB64:  base64.RawStdEncoding.EncodeToString(loN),
	})
	_ = stA.SetPref(ctx, PrefOAuthAppPrefix+"BaiduNetdisk", string(loPref))
	_, _ = stA.CreateUnionPool(ctx, store.UnionPool{
		ID: "pool-local", Name: "LocalPool", WritePolicy: "most_free", ReadPolicy: "all_merge",
		Enabled: true, MembersJSON: `[{"account_id":"acc-1","root_path":"/","priority":1}]`,
	})
	_ = srvA.saveQuickAccessList(ctx, PrefQuickAccessFavorites, []QuickAccessItem{{DriveID: "acc-1", Path: "/local", Name: "LocalFav"}})
	_ = stA.SetPref(ctx, store.PrefMediaPrefs, `{"playback_rate":1.0}`)

	incPools, _ := json.Marshal([]store.UnionPool{
		{
			ID: "pool-local", Name: "OverwriteAttempt", WritePolicy: "most_free", ReadPolicy: "all_merge",
			Enabled: true, MembersJSON: `[{"account_id":"acc-1","root_path":"/","priority":1}]`,
		},
		{
			ID: "pool-new", Name: "NewPool", WritePolicy: "most_free", ReadPolicy: "all_merge",
			Enabled: true, MembersJSON: `[{"account_id":"acc-1","root_path":"/","priority":1}]`,
		},
	})
	incFavs, _ := json.Marshal([]QuickAccessItem{{DriveID: "acc-1", Path: "/incoming", Name: "IncomingFav"}})

	sumA := srvA.applySyncMountBundle(ctx, syncmount.SyncMountBundle{
		Drives: []syncmount.DriveSyncItem{{
			AccountID: "acc-1", Driver: "WebDAV", Label: "Inc1", VFSPath: "/local1",
			CredentialPlain: `{"address":"http://127.0.0.1:2002/"}`,
		}},
		Extras: &syncmount.SyncExtrasBundle{
			GlobalProxy: &syncmount.SyncProxyConfig{Enabled: true, Type: "socks5", Host: "192.168.9.9", Port: 7890, AuthPassPlain: " inc-pass "},
			OAuthApps:   []syncmount.SyncOAuthAppItem{{Driver: "BaiduNetdisk", ClientID: "inc-cid", ClientSecret: "inc-csec"}},
			UnionPools:  incPools,
			Favorites:   incFavs,
			MediaPrefs:  json.RawMessage(`{"playback_rate":2.0}`),
		},
	}, nil, "keep_new", false, true, nil)

	if sumA.SyncedCount != 1 || len(sumA.Results) != 1 {
		t.Fatalf("expected 1 synced renamed drive, got %+v", sumA)
	}
	renamedID := sumA.Results[0].AccountID
	if renamedID == "acc-1" || !strings.HasPrefix(renamedID, "acc-1-") {
		t.Fatalf("expected keep_new renamed ID acc-1-<hex>, got %q", renamedID)
	}
	if gotProxy, err := srvA.loadProxyEnvelope(ctx); err != nil || gotProxy.Host != "10.1.1.1" || gotProxy.Port != 8080 {
		t.Fatalf("keep_new overwrote existing proxy: %+v err=%v", gotProxy, err)
	}
	oaEnv, ok := srvA.loadOAuthAppEnvelope(ctx, "BaiduNetdisk")
	if !ok {
		t.Fatal("missing local OAuth app")
	}
	oaC, _ := decodeMigrationB64(oaEnv.CipherB64)
	oaN, _ := decodeMigrationB64(oaEnv.NonceB64)
	oaPlain, _ := vlA.OpenCredential(VaultOAuthAppAADPrefix+"BaiduNetdisk", oaC, oaN)
	if !strings.Contains(string(oaPlain), "local-cid") {
		t.Fatalf("keep_new overwrote local OAuth app: %q", string(oaPlain))
	}
	if rawMP, _ := stA.GetPref(ctx, store.PrefMediaPrefs); !strings.Contains(rawMP, "1.0") {
		t.Fatalf("keep_new overwrote local media_prefs: %q", rawMP)
	}
	localPool, err := stA.GetUnionPool(ctx, "pool-local")
	if err != nil || localPool.Name != "LocalPool" {
		t.Fatalf("keep_new overwrote existing union pool: %+v err=%v", localPool, err)
	}
	newPool, err := stA.GetUnionPool(ctx, "pool-new")
	if err != nil || !strings.Contains(newPool.MembersJSON, renamedID) {
		t.Fatalf("expected new union pool remapped to %s, got %+v err=%v", renamedID, newPool, err)
	}
	favs, _ := srvA.loadQuickAccessList(ctx, PrefQuickAccessFavorites)
	if len(favs) != 2 {
		t.Fatalf("expected 2 merged favorites, got %+v", favs)
	}
	hasLocalFav, hasRemappedFav := false, false
	for _, f := range favs {
		if f.DriveID == "acc-1" && f.Path == "/local" {
			hasLocalFav = true
		}
		if f.DriveID == renamedID && f.Path == "/incoming" {
			hasRemappedFav = true
		}
	}
	if !hasLocalFav || !hasRemappedFav {
		t.Fatalf("expected local + remapped (%s) favorites, got %+v", renamedID, favs)
	}

	// Case B: no existing local proxy -> keep_new saves incoming proxy preserving leading/trailing spaces & remaps drive IDs.
	sealerB, _ := vault.NewMemorySealer()
	srvB, stB, vlB := newTestDeviceServer(t, sealerB, "keepnew-pass-2")
	defer func() { _ = srvB.Close(ctx) }()

	cb1, nb1, _ := vlB.SealCredential("acc-1", []byte(`{"address":"http://127.0.0.1:1001/"}`))
	_ = stB.SaveAccountWithCredential(ctx, store.Account{ID: "acc-1", Driver: "WebDAV", Label: "Local1", Status: "ok"}, store.Credential{AccountID: "acc-1", Cipher: cb1, Nonce: nb1})
	_ = stB.SaveMount(ctx, store.Mount{ID: "mnt-local-1", AccountID: "acc-1", VFSPath: "/local1"})

	sumB := srvB.applySyncMountBundle(ctx, syncmount.SyncMountBundle{
		Drives: []syncmount.DriveSyncItem{{
			AccountID: "acc-1", Driver: "WebDAV", Label: "Inc1", VFSPath: "/local1",
			CredentialPlain: `{"address":"http://127.0.0.1:2002/"}`,
		}},
		Extras: &syncmount.SyncExtrasBundle{
			GlobalProxy: &syncmount.SyncProxyConfig{
				Enabled:         true,
				Type:            "http",
				Host:            "192.168.2.2",
				Port:            1080,
				AuthPassPlain:   " lead-trail ",
				ProxiedDriveIDs: []string{"acc-1"},
				DriveModes:      map[string]string{"acc-1": ProxyModeGlobal},
			},
		},
	}, nil, "keep_new", false, true, nil)
	renamedB := sumB.Results[0].AccountID
	if renamedB == "acc-1" {
		t.Fatalf("expected renamed account in Case B, got %s", renamedB)
	}
	envB, err := srvB.loadProxyEnvelope(ctx)
	if err != nil {
		t.Fatalf("load proxy B failed: %v", err)
	}
	pcB, _ := decodeMigrationB64(envB.AuthPassCipherB64)
	pnB, _ := decodeMigrationB64(envB.AuthPassNonceB64)
	passB, err := vlB.OpenCredential(VaultProxyGlobalAAD, pcB, pnB)
	if err != nil || string(passB) != " lead-trail " {
		t.Fatalf("expected verbatim proxy password with spaces, got %q err=%v", string(passB), err)
	}
	if len(envB.ProxiedDriveIDs) != 1 || envB.ProxiedDriveIDs[0] != renamedB {
		t.Fatalf("expected ProxiedDriveIDs remapped to [%s], got %v", renamedB, envB.ProxiedDriveIDs)
	}
	if envB.DriveModes[renamedB] != ProxyModeGlobal {
		t.Fatalf("expected DriveModes[%s]=%s, got %v", renamedB, ProxyModeGlobal, envB.DriveModes)
	}
	if _, oldPresent := envB.DriveModes["acc-1"]; oldPresent {
		t.Fatalf("expected old key acc-1 removed from DriveModes, got %v", envB.DriveModes)
	}

	// Case C: reject port > 65535 and port <= 0; abort saving proxy when Vault locked (SealCredential fails).
	sealerC, _ := vault.NewMemorySealer()
	srvC, stC, vlC := newTestDeviceServer(t, sealerC, "keepnew-pass-3")
	defer func() { _ = srvC.Close(ctx) }()

	for _, badPort := range []int{0, 70000} {
		applied, changed := srvC.applySyncMountExtras(ctx, &syncmount.SyncExtrasBundle{
			GlobalProxy: &syncmount.SyncProxyConfig{Enabled: true, Type: "http", Host: "127.0.0.1", Port: badPort},
		}, nil, "overwrite", true, syncMountExtrasPrereq, nil)
		if len(applied) != 0 || changed {
			t.Fatalf("expected invalid port %d rejected, got applied=%v changed=%v", badPort, applied, changed)
		}
	}
	if rawProxy, _ := stC.GetPref(ctx, PrefNetworkProxy); strings.TrimSpace(rawProxy) != "" {
		t.Fatalf("invalid port proxy must not be saved, got %q", rawProxy)
	}

	vlC.Lock()
	applied, changed := srvC.applySyncMountExtras(ctx, &syncmount.SyncExtrasBundle{
		GlobalProxy: &syncmount.SyncProxyConfig{Enabled: true, Type: "http", Host: "127.0.0.1", Port: 7890, AuthPassPlain: "must-not-drop"},
	}, nil, "overwrite", true, syncMountExtrasPrereq, nil)
	if len(applied) != 0 || changed {
		t.Fatalf("expected proxy aborted when SealCredential fails (vault locked), got applied=%v changed=%v", applied, changed)
	}
	if rawProxy, _ := stC.GetPref(ctx, PrefNetworkProxy); strings.TrimSpace(rawProxy) != "" {
		t.Fatalf("proxy with failed password seal must not be persisted, got %q", rawProxy)
	}
}

func TestSyncMountStagingDedupAndClientNonceCap(t *testing.T) {
	st := newSyncMountStagingStore()
	makeEntry := func(id, ticketID string) *syncMountStagingEntry {
		return &syncMountStagingEntry{
			id:        id,
			ticketID:  ticketID,
			mode:      "lan",
			expiresAt: time.Now().Unix() + 180,
			bundle: syncmount.SyncMountBundle{
				Drives: []syncmount.DriveSyncItem{{AccountID: "a1", CredentialPlain: "secret"}},
			},
			createdAt: time.Now(),
		}
	}

	// Duplicate ticketID wipes & removes old entry before inserting new entry.
	e1 := makeEntry("stg-1", "t-dup")
	e2 := makeEntry("stg-2", "t-dup")
	st.put(e1)
	st.put(e2)
	if _, ok := st.take("stg-1"); ok {
		t.Fatal("expected superseded staging entry stg-1 removed")
	}
	if e1.bundle.Drives != nil {
		t.Fatal("expected superseded staging entry stg-1 wiped")
	}
	if len(st.entries) != 1 {
		t.Fatalf("expected exactly 1 entry for duplicate ticket, got %d", len(st.entries))
	}
	if got, ok := st.take("stg-2"); !ok || got.id != "stg-2" {
		t.Fatalf("expected stg-2 present, got ok=%v", ok)
	}

	// deleteByTicketID removes and wipes all matching residual entries.
	e3 := makeEntry("stg-3", "t-rem")
	e4 := makeEntry("stg-4", "t-rem")
	st.put(e3)
	st.put(e4)
	st.deleteByTicketID("t-rem")
	if e3.bundle.Drives != nil || e4.bundle.Drives != nil || len(st.entries) != 0 {
		t.Fatalf("expected all t-rem entries wiped and deleted, got len=%d", len(st.entries))
	}

	// getOrCreateClientNonce clamps far-future expUnix and caps map at syncMountMaxClientNonces.
	now := time.Now().Unix()
	_ = st.getOrCreateClientNonce("far-ticket", now+99999)
	maxAllowedExp := now + syncmount.MaxTTLSec + syncmount.ClockSkewToleranceSec + 2
	if gotExp := st.clientNonces["far-ticket"].expiresAt; gotExp > maxAllowedExp {
		t.Fatalf("expected far-future nonce exp clamped <= %d, got %d", maxAllowedExp, gotExp)
	}
	st.clearClientNonce("far-ticket")

	for i := 0; i < syncMountMaxClientNonces+5; i++ {
		st.getOrCreateClientNonce(fmt.Sprintf("tk-%03d", i), now+60+int64(i))
	}
	if len(st.clientNonces) != syncMountMaxClientNonces {
		t.Fatalf("expected clientNonces capped at %d, got %d", syncMountMaxClientNonces, len(st.clientNonces))
	}
	for i := 0; i < 5; i++ {
		if _, ok := st.clientNonces[fmt.Sprintf("tk-%03d", i)]; ok {
			t.Fatalf("expected earliest-expiring ticket tk-%03d evicted", i)
		}
	}
	newest := fmt.Sprintf("tk-%03d", syncMountMaxClientNonces+4)
	if _, ok := st.clientNonces[newest]; !ok {
		t.Fatalf("expected newest ticket %s retained", newest)
	}
}

func TestSyncMountPreviewPreservesTrailingBase45Space(t *testing.T) {
	ctx := context.Background()
	sealer, _ := vault.NewMemorySealer()
	srv, _, _ := newTestDeviceServer(t, sealer, "space-test-pass")
	defer func() { _ = srv.Close(ctx) }()

	// "00 " is valid 3-char Base45 ONLY if TrimSpace strips the trailing space (mutating it to []byte{0}).
	// Preserving trailing space ensures ParseFountainFrame rejects the corrupted Base45 payload instead of mutating it.
	code, raw, _ := srv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
		"qr_uri": "RPSF2:AABBCCDD:1:0:00 \r\n",
	}, srv.handlePreviewSyncMount)
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for trailing Base45 space frame, got %d %s", code, string(raw))
	}
	if !strings.Contains(string(raw), "Base45") {
		t.Fatalf("expected Base45 decode rejection proving trailing space was preserved (not TrimSpace'd), got %s", string(raw))
	}
}

func TestSyncMountKeepNewLongAccountIDMountCollision(t *testing.T) {
	ctx := context.Background()
	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatalf("NewMemorySealer: %v", err)
	}
	srv, st, vl := newTestDeviceServer(t, sealer, "long-id-collision-pass")
	defer func() { _ = srv.Close(ctx) }()

	// Shared 56-byte prefix so naive "mnt-sync-" + accID truncated to 64 bytes produces identical mount IDs.
	prefix56 := strings.Repeat("a", 56)
	longA := prefix56 + "aaaa"
	longB := prefix56 + "bbbb"
	longC := prefix56 + "cccc"

	// Pre-seed existing local account + mount for longA to trigger keep_new rename.
	ca, na, _ := vl.SealCredential(longA, []byte(`{"address":"http://127.0.0.1:7001/"}`))
	if err := st.SaveAccountWithCredential(ctx, store.Account{ID: longA, Driver: "WebDAV", Label: "LocalLongA", Status: "ok"}, store.Credential{AccountID: longA, Cipher: ca, Nonce: na}); err != nil {
		t.Fatalf("seed longA: %v", err)
	}
	if err := st.SaveMount(ctx, store.Mount{ID: buildSyncMountID(longA), AccountID: longA, VFSPath: "/long-a"}); err != nil {
		t.Fatalf("seed mount longA: %v", err)
	}

	// Pre-seed an unrelated mount occupying buildSyncMountID(longC) to verify GetMount collision random-suffix fallback.
	cx, nx, _ := vl.SealCredential("acc-unrelated", []byte(`{"address":"http://127.0.0.1:7009/"}`))
	_ = st.SaveAccountWithCredential(ctx, store.Account{ID: "acc-unrelated", Driver: "WebDAV", Label: "Unrelated", Status: "ok"}, store.Credential{AccountID: "acc-unrelated", Cipher: cx, Nonce: nx})
	occupiedID := buildSyncMountID(longC)
	if err := st.SaveMount(ctx, store.Mount{ID: occupiedID, AccountID: "acc-unrelated", VFSPath: "/unrelated"}); err != nil {
		t.Fatalf("seed occupied mount: %v", err)
	}

	sum := srv.applySyncMountBundle(ctx, syncmount.SyncMountBundle{
		Drives: []syncmount.DriveSyncItem{
			{AccountID: longA, Driver: "WebDAV", Label: "IncLongA", VFSPath: "/long-a", CredentialPlain: `{"address":"http://127.0.0.1:7002/"}`},
			{AccountID: longB, Driver: "WebDAV", Label: "IncLongB", VFSPath: "/long-b", CredentialPlain: `{"address":"http://127.0.0.1:7003/"}`},
			{AccountID: longC, Driver: "WebDAV", Label: "IncLongC", VFSPath: "/long-c", CredentialPlain: `{"address":"http://127.0.0.1:7004/"}`},
		},
	}, nil, "keep_new", false, true, nil)

	if sum.SyncedCount != 3 || sum.FailedMountCount != 0 {
		t.Fatalf("expected all 3 long-ID drives synced without mount collision, got %+v", sum)
	}

	mounts, err := st.ListMounts(ctx)
	if err != nil {
		t.Fatalf("ListMounts: %v", err)
	}
	if len(mounts) != 5 {
		t.Fatalf("expected 5 distinct mounts (LocalLongA + Unrelated + 3 imported), got %d: %+v", len(mounts), mounts)
	}
	seenIDs := make(map[string]string, len(mounts))
	byAcc := make(map[string]store.Mount, len(mounts))
	for _, m := range mounts {
		if len(m.ID) > 64 {
			t.Fatalf("mount ID exceeded 64 bytes: %q (len=%d)", m.ID, len(m.ID))
		}
		if prev, dup := seenIDs[m.ID]; dup {
			t.Fatalf("duplicate mount ID %q shared by %s and %s", m.ID, prev, m.AccountID)
		}
		seenIDs[m.ID] = m.AccountID
		byAcc[m.AccountID] = m
	}
	if mUnrel, ok := byAcc["acc-unrelated"]; !ok || mUnrel.ID != occupiedID {
		t.Fatalf("unrelated mount was overwritten or missing: %+v", mUnrel)
	}
	if mLocalA, ok := byAcc[longA]; !ok || mLocalA.VFSPath != "/long-a" {
		t.Fatalf("local longA mount was overwritten or missing: %+v", mLocalA)
	}
	if mLongC, ok := byAcc[longC]; !ok || mLongC.ID == occupiedID {
		t.Fatalf("expected longC to receive a fresh collision-free mount ID instead of %q, got %+v", occupiedID, mLongC)
	}
	if mLongB, ok := byAcc[longB]; !ok || mLongB.ID == byAcc[longA].ID {
		t.Fatalf("expected longB and longA to have distinct mount IDs, got longB=%+v longA=%+v", mLongB, byAcc[longA])
	}
}

func TestSyncMountTicketReplayTOCTOURace(t *testing.T) {
	ctx := context.Background()

	t.Run("slow_preview_after_apply_rejected_410", func(t *testing.T) {
		lightKDF := syncmount.KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
		prevKDF := syncMountTestKDF
		syncMountTestKDF = &lightKDF
		defer func() { syncMountTestKDF = prevKDF }()

		sealer, _ := vault.NewMemorySealer()
		srv, st, _ := newTestDeviceServer(t, sealer, "replay-slow-pass")
		defer func() { _ = srv.Close(ctx) }()

		srv.ensureSyncMountInfra()
		exp := time.Now().Unix() + 180
		const ticketID = "slow-ticket-1"

		makeEntry := func(stgID string) *syncMountStagingEntry {
			return &syncMountStagingEntry{
				id:        stgID,
				ticketID:  ticketID,
				mode:      "offline",
				expiresAt: exp,
				bundle: syncmount.SyncMountBundle{
					Drives: []syncmount.DriveSyncItem{{
						AccountID:       "acc-slow-1",
						Driver:          "WebDAV",
						Label:           "SlowDrive",
						VFSPath:         "/slow-1",
						CredentialPlain: `{"address":"http://127.0.0.1:8101/"}`,
					}},
				},
				createdAt: time.Now(),
			}
		}

		// Simulate Preview #1 finishing first and staging stg-fast.
		if !srv.syncMountStage.tryPut(makeEntry("stg-fast"), func() bool { return srv.isSyncMountTicketConsumed(ctx, ticketID) }) {
			t.Fatal("initial tryPut should succeed")
		}
		// Simulate Apply consuming ticketID.
		code, raw, _ := srv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/apply", map[string]any{
			"staging_id": "stg-fast",
			"auto_mount": false,
		}, srv.handleApplySyncMount)
		if code != http.StatusOK {
			t.Fatalf("expected apply 200, got %d %s", code, string(raw))
		}

		// Simulate slow Preview #2 finishing AFTER Apply: tryPut must reject & wipe, leaving zero staged entries.
		lateEntry := makeEntry("stg-late")
		if srv.syncMountStage.tryPut(lateEntry, func() bool { return srv.isSyncMountTicketConsumed(ctx, ticketID) }) {
			t.Fatal("late tryPut for already-consumed ticket must be rejected")
		}
		if lateEntry.bundle.Drives != nil {
			t.Fatal("rejected late entry must be wiped")
		}
		if srv.syncMountStage.tryPut(makeEntry("stg-late-inmem"), nil) {
			t.Fatal("late tryPut must also be rejected by in-memory consumedTickets even when dbConsumed is nil")
		}
		if _, errCode := srv.syncMountStage.takeAndReserveForApply("stg-fast"); errCode != syncmount.CodeTicketAlreadyUsed {
			t.Fatalf("re-apply of stg-fast expected %s, got %q", syncmount.CodeTicketAlreadyUsed, errCode)
		}
		// Also test while ticket is inflight (DB not yet marked consumed).
		srv.syncMountStage.mu.Lock()
		srv.syncMountStage.inflightTickets["inflight-tk"] = struct{}{}
		srv.syncMountStage.mu.Unlock()
		inflightLate := &syncMountStagingEntry{
			id:        "stg-inflight-late",
			ticketID:  "inflight-tk",
			mode:      "lan",
			expiresAt: exp,
			bundle:    syncmount.SyncMountBundle{Drives: []syncmount.DriveSyncItem{{AccountID: "a-in", CredentialPlain: "sec"}}},
			createdAt: time.Now(),
		}
		if srv.syncMountStage.tryPut(inflightLate, nil) {
			t.Fatal("tryPut must reject ticket currently inflight in apply")
		}
		if inflightLate.bundle.Drives != nil {
			t.Fatal("rejected inflight entry must be wiped")
		}
		srv.syncMountStage.releaseInflight("inflight-tk")

		// Verify real offline preview HTTP endpoint also rejects consumed ticket with 410 ticket_already_used.
		bundle := syncmount.SyncMountBundle{
			SchemaVersion: syncmount.FormatVersion,
			SessionID:     ticketID,
			ExportedAt:    time.Now().Unix(),
			SourceDevice:  "Src",
			Drives: []syncmount.DriveSyncItem{{
				AccountID:       "acc-slow-1",
				Driver:          "WebDAV",
				Label:           "SlowDrive",
				VFSPath:         "/slow-1",
				CredentialPlain: `{"address":"http://127.0.0.1:8101/"}`,
			}},
		}
		rawEnv, hdr, err := syncmount.SealOfflineEnvelope(bundle, "123456", exp, lightKDF, syncMountArgonDerive)
		if err != nil {
			t.Fatalf("SealOfflineEnvelope: %v", err)
		}
		srv.markSyncMountTicketConsumed(ctx, hdr.JTI, hdr.Exp)
		frames, _, err := syncmount.EncodeOfflineQRFramesChecked(rawEnv, hdr.JTI)
		if err != nil {
			t.Fatalf("EncodeOfflineQRFramesChecked: %v", err)
		}
		pCode, pRaw, _ := srv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/preview", map[string]any{
			"frames": frames,
			"pin":    "123456",
		}, srv.handlePreviewSyncMount)
		if pCode != http.StatusGone || !strings.Contains(string(pRaw), syncmount.CodeTicketAlreadyUsed) {
			t.Fatalf("expected HTTP 410 %s for consumed offline ticket preview, got %d %s", syncmount.CodeTicketAlreadyUsed, pCode, string(pRaw))
		}

		accs, _ := st.ListAccounts(ctx)
		if len(accs) != 1 {
			t.Fatalf("expected exactly 1 imported account, got %d", len(accs))
		}
	})

	t.Run("concurrent_apply_same_and_distinct_staging_ids", func(t *testing.T) {
		runRace := func(t *testing.T, distinctStagingIDs bool) {
			t.Helper()
			sealer, _ := vault.NewMemorySealer()
			srv, st, _ := newTestDeviceServer(t, sealer, "replay-conc-pass")
			defer func() { _ = srv.Close(ctx) }()
			srv.ensureSyncMountInfra()

			exp := time.Now().Unix() + 180
			ticketID := "conc-tk-same"
			if distinctStagingIDs {
				ticketID = "conc-tk-distinct"
			}
			const workers = 6
			stagingIDs := make([]string, workers)
			srv.syncMountStage.mu.Lock()
			for i := 0; i < workers; i++ {
				stgID := "stg-conc-shared"
				if distinctStagingIDs {
					stgID = fmt.Sprintf("stg-conc-%d", i)
				}
				stagingIDs[i] = stgID
				if i == 0 || distinctStagingIDs {
					srv.syncMountStage.entries[stgID] = &syncMountStagingEntry{
						id:        stgID,
						ticketID:  ticketID,
						mode:      "offline",
						expiresAt: exp,
						bundle: syncmount.SyncMountBundle{
							Drives: []syncmount.DriveSyncItem{{
								AccountID:       "acc-conc-1",
								Driver:          "WebDAV",
								Label:           "ConcDrive",
								VFSPath:         "/conc-1",
								CredentialPlain: `{"address":"http://127.0.0.1:8102/"}`,
							}},
						},
						createdAt: time.Now(),
					}
				}
			}
			srv.syncMountStage.mu.Unlock()

			type res struct {
				code int
				body string
			}
			out := make([]res, workers)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := 0; i < workers; i++ {
				idx := i
				wg.Add(1)
				go func() {
					defer wg.Done()
					<-start
					c, b, _ := srv.invokeInternalHandler(ctx, http.MethodPost, "/api/sync-mount/apply", map[string]any{
						"staging_id":      stagingIDs[idx],
						"conflict_policy": "keep_new",
						"auto_mount":      false,
					}, srv.handleApplySyncMount)
					out[idx] = res{code: c, body: string(b)}
				}()
			}
			close(start)
			wg.Wait()

			okCount := 0
			alreadyUsedCount := 0
			for i, r := range out {
				if r.code == http.StatusOK {
					okCount++
					continue
				}
				if r.code == http.StatusGone && strings.Contains(r.body, syncmount.CodeTicketAlreadyUsed) {
					alreadyUsedCount++
					continue
				}
				t.Fatalf("worker #%d unexpected response: status=%d body=%s", i, r.code, r.body)
			}
			if okCount != 1 || alreadyUsedCount != workers-1 {
				t.Fatalf("expected exactly 1 apply 200 and %d rejections 410 %s, got ok=%d rejected=%d",
					workers-1, syncmount.CodeTicketAlreadyUsed, okCount, alreadyUsedCount)
			}
			accs, _ := st.ListAccounts(ctx)
			if len(accs) != 1 {
				t.Fatalf("expected exactly 1 account imported despite concurrent applies, got %d", len(accs))
			}
		}

		t.Run("same_staging_id", func(t *testing.T) { runRace(t, false) })
		t.Run("distinct_staging_ids_same_ticket", func(t *testing.T) { runRace(t, true) })
	})
}

func TestSyncMountKeepNewPreservesLocalProxyAndMergesImportedRoutes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(dir, "proxy-merge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(sealer)
	env, err := vl.InitNew("proxy-merge-pass")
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
	drvMgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: dir,
		TempDir: filepath.Join(dir, "tmp"),
		Store:   st,
		Vault:   vl,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		DriverMgr:  drvMgr,
		VFS:        vfs.New(vfs.Config{StagingDir: filepath.Join(dir, "staging")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close(ctx) }()

	// Seed existing local accounts acc-1 and acc-local.
	for _, id := range []string{"acc-1", "acc-local"} {
		cb, nn, _ := vl.SealCredential(id, []byte(`{"address":"http://127.0.0.1:7100/"}`))
		_ = st.SaveAccountWithCredential(ctx, store.Account{ID: id, Driver: "WebDAV", Label: id, Status: "ok"}, store.Credential{AccountID: id, Cipher: cb, Nonce: nn})
		_ = st.SaveMount(ctx, store.Mount{ID: "mnt-" + id, AccountID: id, VFSPath: "/" + id})
	}

	// Local stub HTTP proxy so we can prove end-to-end that DriverMgr.RefreshProxyRouting routed merged drives via it.
	var proxyHits atomic.Int32
	var lastProxyAuth atomic.Value
	localProxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		lastProxyAuth.Store(r.Header.Get("Proxy-Authorization"))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("via-local-proxy"))
	}))
	defer localProxySrv.Close()
	directTargetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("via-direct"))
	}))
	defer directTargetSrv.Close()
	localProxyHost := localProxySrv.Listener.Addr().(*net.TCPAddr).IP.String()
	localProxyPort := localProxySrv.Listener.Addr().(*net.TCPAddr).Port

	// Seed local enabled proxy with auth password and local routes.
	locC, locN, _ := vl.SealCredential(VaultProxyGlobalAAD, []byte("localpass"))
	if err := srv.saveProxyEnvelope(ctx, driver.NetworkProxyEnvelope{
		Enabled:           true,
		Type:              "http",
		Host:              localProxyHost,
		Port:              localProxyPort,
		Username:          "localuser",
		AuthPassCipherB64: base64.RawStdEncoding.EncodeToString(locC),
		AuthPassNonceB64:  base64.RawStdEncoding.EncodeToString(locN),
		DriveModes:        map[string]string{"acc-1": ProxyModeDirect, "acc-local": ProxyModeGlobal},
		ProxiedDriveIDs:   []string{"acc-local"},
	}); err != nil {
		t.Fatal(err)
	}

	selected := map[string]bool{"acc-1": true, "acc-2": true}
	sum := srv.applySyncMountBundle(ctx, syncmount.SyncMountBundle{
		Drives: []syncmount.DriveSyncItem{
			{AccountID: "acc-1", Driver: "WebDAV", Label: "Inc1", VFSPath: "/acc-1", CredentialPlain: `{"address":"http://127.0.0.1:7201/"}`},
			{AccountID: "acc-2", Driver: "WebDAV", Label: "Inc2", VFSPath: "/acc-2", CredentialPlain: `{"address":"http://127.0.0.1:7202/"}`},
			{AccountID: "acc-unselected", Driver: "WebDAV", Label: "Skip", VFSPath: "/skip", CredentialPlain: `{"address":"http://127.0.0.1:7203/"}`},
		},
		Extras: &syncmount.SyncExtrasBundle{
			GlobalProxy: &syncmount.SyncProxyConfig{
				Enabled:         true,
				Type:            "socks5",
				Host:            "192.168.9.9",
				Port:            7890,
				Username:        "sender",
				AuthPassPlain:   "senderpass",
				ProxiedDriveIDs: []string{"acc-1", "acc-2", "acc-unselected"},
				DriveModes: map[string]string{
					"acc-1":          ProxyModeGlobal,
					"acc-2":          ProxyModeGlobal,
					"acc-unselected": ProxyModeGlobal,
					"acc-local":      ProxyModeDirect,
				},
			},
		},
	}, selected, "keep_new", false, true, nil)

	if sum.SyncedCount != 2 {
		t.Fatalf("expected 2 synced drives, got %+v", sum)
	}
	renamedAcc1 := sum.Results[0].AccountID
	if renamedAcc1 == "acc-1" || !strings.HasPrefix(renamedAcc1, "acc-1-") {
		t.Fatalf("expected acc-1 renamed under keep_new, got %q", renamedAcc1)
	}

	gotEnv, err := srv.loadProxyEnvelope(ctx)
	if err != nil {
		t.Fatalf("loadProxyEnvelope: %v", err)
	}
	if !gotEnv.Enabled || gotEnv.Type != "http" || gotEnv.Host != localProxyHost || gotEnv.Port != localProxyPort || gotEnv.Username != "localuser" {
		t.Fatalf("local proxy endpoint/auth metadata must stay untouched, got %+v", gotEnv)
	}
	pc, _ := decodeMigrationB64(gotEnv.AuthPassCipherB64)
	pn, _ := decodeMigrationB64(gotEnv.AuthPassNonceB64)
	gotPass, err := vl.OpenCredential(VaultProxyGlobalAAD, pc, pn)
	if err != nil || string(gotPass) != "localpass" {
		t.Fatalf("local proxy password must stay untouched, got %q err=%v", string(gotPass), err)
	}
	if gotEnv.DriveModes["acc-1"] != ProxyModeDirect || gotEnv.DriveModes["acc-local"] != ProxyModeGlobal {
		t.Fatalf("local routes must stay untouched, got %+v", gotEnv.DriveModes)
	}
	if gotEnv.DriveModes[renamedAcc1] != ProxyModeGlobal || gotEnv.DriveModes["acc-2"] != ProxyModeGlobal {
		t.Fatalf("newly imported drives must merge global route, got %+v", gotEnv.DriveModes)
	}
	if _, leaked := gotEnv.DriveModes["acc-unselected"]; leaked {
		t.Fatalf("unselected drive route must not be merged, got %+v", gotEnv.DriveModes)
	}
	proxiedSet := make(map[string]bool, len(gotEnv.ProxiedDriveIDs))
	for _, id := range gotEnv.ProxiedDriveIDs {
		proxiedSet[id] = true
	}
	if !proxiedSet["acc-local"] || !proxiedSet[renamedAcc1] || !proxiedSet["acc-2"] || proxiedSet["acc-1"] || proxiedSet["acc-unselected"] {
		t.Fatalf("unexpected ProxiedDriveIDs after merge: %v", gotEnv.ProxiedDriveIDs)
	}

	// Verify DriverMgr.RefreshProxyRouting actually activated the local proxy URL for merged drives.
	pt := drvMgr.Transport()
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("localuser:localpass"))
	for i, accID := range []string{renamedAcc1, "acc-2"} {
		rCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{AccountID: accID, DriverName: "WebDAV"})
		req, rErr := http.NewRequestWithContext(rCtx, http.MethodGet, "http://example.invalid/"+strconv.Itoa(i), nil)
		if rErr != nil {
			t.Fatal(rErr)
		}
		resp, dErr := pt.RoundTrip(req)
		if dErr != nil {
			t.Fatalf("RoundTrip via local proxy for %s failed: %v", accID, dErr)
		}
		_ = resp.Body.Close()
		if gotAuth, _ := lastProxyAuth.Load().(string); gotAuth != wantAuth {
			t.Fatalf("expected Proxy-Authorization %q for %s, got %q", wantAuth, accID, gotAuth)
		}
	}
	if got := proxyHits.Load(); got != 2 {
		t.Fatalf("expected both merged drives routed through local proxy (2 hits), got %d", got)
	}
	directCtx := driver.WithAccountRoute(ctx, driver.AccountRoute{AccountID: "acc-1", DriverName: "WebDAV"})
	directReq, err := http.NewRequestWithContext(directCtx, http.MethodGet, directTargetSrv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	directResp, err := pt.RoundTrip(directReq)
	if err != nil {
		t.Fatalf("direct RoundTrip for local acc-1 failed: %v", err)
	}
	_ = directResp.Body.Close()
	if got := proxyHits.Load(); got != 2 {
		t.Fatalf("expected local acc-1 to remain direct (still 2 proxy hits), got %d", got)
	}
}

func TestSyncMountKeepNewRecordsIDRemapBeforeMountFailure(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "p24.db")

	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	sealer, err := vault.NewMemorySealer()
	if err != nil {
		t.Fatal(err)
	}
	vl := vault.New(sealer)
	env, err := vl.InitNew("p24-remap-pass")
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
	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        vfs.New(vfs.Config{StagingDir: filepath.Join(t.TempDir(), "staging")}),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close(ctx) }()

	// Seed existing acc-p24 so keep_new renames incoming acc-p24 to acc-p24-<hex>.
	c1, n1, _ := vl.SealCredential("acc-p24", []byte(`{"address":"http://127.0.0.1:7300/"}`))
	_ = st.SaveAccountWithCredential(ctx, store.Account{ID: "acc-p24", Driver: "WebDAV", Label: "LocalP24", Status: "ok"}, store.Credential{AccountID: "acc-p24", Cipher: c1, Nonce: n1})
	_ = st.SaveMount(ctx, store.Mount{ID: "mnt-local-p24", AccountID: "acc-p24", VFSPath: "/p24"})

	// Attach a SQLite trigger via a separate handle to force SaveMount to fail ONLY for the renamed acc-p24-* row.
	trigDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = trigDB.Exec(`DROP TRIGGER IF EXISTS fail_mount_p24`)
		_ = trigDB.Close()
	})
	if _, err := trigDB.Exec(`
		CREATE TRIGGER fail_mount_p24
		BEFORE INSERT ON mount
		WHEN NEW.account_id LIKE 'acc-p24-%'
		BEGIN
			SELECT RAISE(ABORT, 'injected mount save failure');
		END;
	`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	incPools, _ := json.Marshal([]store.UnionPool{{
		ID: "pool-p24", Name: "P24Pool", WritePolicy: "most_free", ReadPolicy: "all_merge",
		Enabled: true, MembersJSON: `[{"account_id":"acc-p24","root_path":"/","priority":1}]`,
	}})
	incFavs, _ := json.Marshal([]QuickAccessItem{{DriveID: "acc-p24", Path: "/media", Name: "P24Fav"}})

	sum := srv.applySyncMountBundle(ctx, syncmount.SyncMountBundle{
		Drives: []syncmount.DriveSyncItem{{
			AccountID: "acc-p24", Driver: "WebDAV", Label: "IncP24", VFSPath: "/p24",
			CredentialPlain: `{"address":"http://127.0.0.1:7301/"}`,
		}},
		Extras: &syncmount.SyncExtrasBundle{
			GlobalProxy: &syncmount.SyncProxyConfig{
				Enabled:         true,
				Type:            "http",
				Host:            "192.168.5.5",
				Port:            7890,
				ProxiedDriveIDs: []string{"acc-p24"},
				DriveModes:      map[string]string{"acc-p24": ProxyModeGlobal},
			},
			UnionPools: incPools,
			Favorites:  incFavs,
		},
	}, nil, "keep_new", false, true, nil)

	if len(sum.Results) != 1 || sum.Results[0].Status != "failed" {
		t.Fatalf("expected SaveMount failure reported as failed, got %+v", sum.Results)
	}
	renamedID := sum.Results[0].AccountID
	if renamedID == "acc-p24" || !strings.HasPrefix(renamedID, "acc-p24-") {
		t.Fatalf("expected renamed acc-p24-<hex>, got %q", renamedID)
	}
	if _, err := st.GetAccount(ctx, renamedID); err != nil {
		t.Fatalf("expected account %s committed before mount failure, err=%v", renamedID, err)
	}

	// Verify idRemap was recorded immediately after account commit despite SaveMount failure.
	pool, err := st.GetUnionPool(ctx, "pool-p24")
	if err != nil || !strings.Contains(pool.MembersJSON, renamedID) {
		t.Fatalf("expected union pool remapped to %s despite mount failure, got %+v err=%v", renamedID, pool, err)
	}
	favs, _ := srv.loadQuickAccessList(ctx, PrefQuickAccessFavorites)
	if len(favs) != 1 || favs[0].DriveID != renamedID {
		t.Fatalf("expected favorite remapped to %s despite mount failure, got %+v", renamedID, favs)
	}
	proxyEnv, err := srv.loadProxyEnvelope(ctx)
	if err != nil || proxyEnv.DriveModes[renamedID] != ProxyModeGlobal || len(proxyEnv.ProxiedDriveIDs) != 1 || proxyEnv.ProxiedDriveIDs[0] != renamedID {
		t.Fatalf("expected proxy routes remapped to %s despite mount failure, got %+v err=%v", renamedID, proxyEnv, err)
	}
}
