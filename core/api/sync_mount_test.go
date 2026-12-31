package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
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
