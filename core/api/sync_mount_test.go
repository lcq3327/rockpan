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
