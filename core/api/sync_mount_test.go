package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/syncmount"
	"github.com/lcq3327/rockpan/core/vault"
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

	// 7. Defense-in-depth: receiver with allowCrypt=false skips crypt drive even if embedded in bundle
	sum := tvSrv.applySyncMountBundle(ctx, syncmount.SyncMountBundle{
		Drives: []syncmount.DriveSyncItem{{
			AccountID:          "rogue-crypt",
			Driver:             "Quark",
			Label:              "RogueCrypt",
			VFSPath:            "/rogue",
			CredentialPlainB64: base64.StdEncoding.EncodeToString([]byte(`{}`)),
			Crypt:              &syncmount.DriveCryptSyncPayload{Enabled: true},
		}},
	}, nil, "overwrite", false, false)
	if sum.SkippedCount != 1 || sum.SyncedCount != 0 {
		t.Fatalf("expected crypt drive skipped when allowCrypt=false, got %+v", sum)
	}
	if _, err := tvStore.GetAccount(ctx, "rogue-crypt"); err == nil {
		t.Fatal("rogue crypt account must not be stored on TV")
	}
}
