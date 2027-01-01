package syncmount

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

func testArgon(pwd, salt []byte, p KDFParams) []byte {
	return argon2.IDKey(pwd, salt, p.Time, p.Memory, p.Threads, 32)
}

func TestBase45RoundTrip(t *testing.T) {
	samples := [][]byte{
		{},
		{0x00},
		[]byte("Hello!!"),
		[]byte("RPSM1 binary payload test 0123456789 \xff\xfe\x00\x01"),
	}
	for _, s := range samples {
		enc := EncodeBase45(s)
		dec, err := DecodeBase45(enc)
		if err != nil {
			t.Fatalf("DecodeBase45 failed for %q: %v", enc, err)
		}
		if !bytes.Equal(s, dec) {
			t.Fatalf("roundtrip mismatch: want=%x got=%x", s, dec)
		}
	}
	if _, err := DecodeBase45("!!!!"); err == nil {
		t.Fatal("expected invalid base45 error")
	}
}

func TestOfflineSingleAndMultiFrameRoundTripAndSecurity(t *testing.T) {
	now := time.Now()
	lightKDF := KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	pin, err := GeneratePIN6()
	if err != nil || len(pin) != 6 {
		t.Fatalf("GeneratePIN6 failed: pin=%q err=%v", pin, err)
	}

	// Small bundle -> single static QR
	smallBundle := SyncMountBundle{
		SourceDevice: "Win-Dev",
		Drives: []DriveSyncItem{
			{
				AccountID:          "acc-1",
				Driver:             "WebDAV",
				Label:              "NAS",
				VFSPath:            "/nas",
				CredentialPlainB64: base64.StdEncoding.EncodeToString([]byte(`{"user":"u"}`)),
			},
		},
	}
	rawSmall, hdrSmall, err := SealOfflineEnvelope(smallBundle, pin, now.Unix()+180, lightKDF, testArgon)
	if err != nil {
		t.Fatalf("SealOfflineEnvelope small: %v", err)
	}
	framesSmall := EncodeOfflineQRFrames(rawSmall, hdrSmall.JTI)
	if len(framesSmall) != 1 || !strings.HasPrefix(framesSmall[0], "rockpan://sync-mount?") {
		t.Fatalf("expected single URI frame, got %d: %v", len(framesSmall), framesSmall)
	}
	reassembledSmall, err := ReassembleFrames(framesSmall)
	if err != nil {
		t.Fatalf("ReassembleFrames small: %v", err)
	}
	if _, err := ParseOfflineEnvelopeHeader(reassembledSmall, now); err != nil {
		t.Fatalf("ParseOfflineEnvelopeHeader: %v", err)
	}
	openedSmall, _, err := OpenOfflineEnvelope(reassembledSmall, pin, now, testArgon)
	if err != nil || len(openedSmall.Drives) != 1 || openedSmall.Drives[0].AccountID != "acc-1" {
		t.Fatalf("OpenOfflineEnvelope small failed: err=%v bundle=%+v", err, openedSmall)
	}

	// Wrong PIN rejected
	wrongPIN := "000000"
	if pin == wrongPIN {
		wrongPIN = "999999"
	}
	if _, _, err := OpenOfflineEnvelope(reassembledSmall, wrongPIN, now, testArgon); err == nil {
		t.Fatal("expected wrong PIN rejection")
	}

	// Tampered ciphertext rejected
	tampered := append([]byte(nil), reassembledSmall...)
	tampered[len(tampered)-1] ^= 0xFF
	if _, _, err := OpenOfflineEnvelope(tampered, pin, now, testArgon); err == nil {
		t.Fatal("expected tampered ciphertext rejection")
	}

	// Expired ticket rejected
	if _, err := ParseOfflineEnvelopeHeader(reassembledSmall, now.Add(5*time.Minute)); err == nil {
		t.Fatal("expected expired ticket rejection")
	}

	// Large bundle with high-entropy cookie -> multi-frame Base45 QR chunks (reassembled out of order!)
	bigCred, err := randBytes(2400)
	if err != nil {
		t.Fatalf("randBytes: %v", err)
	}
	bigBundle := SyncMountBundle{
		SourceDevice: "Win-Work",
		Drives: []DriveSyncItem{
			{
				AccountID:          "acc-baidu",
				Driver:             "BaiduNetdisk",
				Label:              "Baidu",
				VFSPath:            "/baidu",
				CredentialPlainB64: base64.StdEncoding.EncodeToString(bigCred),
			},
		},
	}
	rawBig, hdrBig, err := SealOfflineEnvelope(bigBundle, pin, now.Unix()+180, lightKDF, testArgon)
	if err != nil {
		t.Fatalf("SealOfflineEnvelope big: %v", err)
	}
	framesBig := EncodeOfflineQRFrames(rawBig, hdrBig.JTI)
	if len(framesBig) < 2 {
		t.Fatalf("expected multi-frame QR chunks for large credential, got %d", len(framesBig))
	}
	reversed := make([]string, len(framesBig))
	for i := range framesBig {
		reversed[i] = framesBig[len(framesBig)-1-i]
	}
	rebuiltBig, err := ReassembleFrames(reversed)
	if err != nil {
		t.Fatalf("ReassembleFrames reversed: %v", err)
	}
	openedBig, _, err := OpenOfflineEnvelope(rebuiltBig, pin, now, testArgon)
	if err != nil || openedBig.Drives[0].AccountID != "acc-baidu" {
		t.Fatalf("OpenOfflineEnvelope big failed: err=%v", err)
	}
}

func TestLANTicketSignatureOneTimeClaimGraceAckAndRevoke(t *testing.T) {
	var nowUnix atomic.Int64
	nowUnix.Store(time.Now().Unix())
	nowFn := func() time.Time { return time.Unix(nowUnix.Load(), 0) }

	masterKey, _ := randBytes(32)
	sid, _ := GenerateRandomID()
	exp := nowUnix.Load() + 180
	dfp := DeriveDeviceFingerprint("DESKTOP")

	uri, err := EncodeLANTicketURI(LANTicket{
		V:         FormatVersion,
		SID:       sid,
		Endpoints: []string{"192.168.1.10:55000"},
		Key:       masterKey,
		Exp:       exp,
		Cnt:       1,
		DeviceFP:  dfp,
	})
	if err != nil {
		t.Fatalf("EncodeLANTicketURI: %v", err)
	}
	ticket, err := ParseAndVerifyLANTicketURI(uri, nowFn())
	if err != nil {
		t.Fatalf("ParseAndVerifyLANTicketURI: %v", err)
	}

	// Tampered URI signature fails offline
	tamperedURI := strings.Replace(uri, "cnt=1", "cnt=2", 1)
	if _, err := ParseAndVerifyLANTicketURI(tamperedURI, nowFn()); err == nil {
		t.Fatal("expected tampered LAN URI HMAC rejection")
	}

	bundle := SyncMountBundle{
		SourceDevice: "DESKTOP",
		Drives: []DriveSyncItem{{
			AccountID:          "acc-lan",
			Driver:             "Quark",
			Label:              "Quark",
			VFSPath:            "/quark",
			CredentialPlainB64: base64.StdEncoding.EncodeToString([]byte(`{"cookie":"abc"}`)),
		}},
	}
	envBytes, err := SealLANPayload(bundle, ticket.Key, ticket.SID, ticket.Exp, ticket.DeviceFP)
	if err != nil {
		t.Fatalf("SealLANPayload: %v", err)
	}

	mgr := NewSessionManager(nowFn)
	defer mgr.CloseAll()
	if _, err := mgr.CreateLANSession(ticket.SID, 1, ticket.Exp, ticket.Key, envBytes, ticket.Endpoints, nil, nil); err != nil {
		t.Fatalf("CreateLANSession: %v", err)
	}
	keys, _ := DeriveLANSubkeys(ticket.Key)
	defer keys.Wipe()

	tsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mgr.ServeLANHTTP(ticket.SID, w, r)
	}))
	defer tsSrv.Close()

	sendSigned := func(method, path, nonce string, body []byte) *http.Response {
		tsStr := strings.TrimSpace(time.Unix(nowUnix.Load(), 0).Format("2006"))
		_ = tsStr
		tsVal := formatInt(nowUnix.Load())
		req, _ := http.NewRequest(method, tsSrv.URL+path, bytes.NewReader(body))
		req.Header.Set(HeaderSID, ticket.SID)
		req.Header.Set(HeaderNonce, nonce)
		req.Header.Set(HeaderTS, tsVal)
		req.Header.Set(HeaderProof, SignLANRequest(keys.Auth, method, path, ticket.SID, nonce, tsVal, body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("http %s %s: %v", method, path, err)
		}
		return resp
	}

	// Ping OK
	pResp := sendSigned(http.MethodGet, "/sync/v1/ping", "client-a", nil)
	_ = pResp.Body.Close()
	if pResp.StatusCode != http.StatusOK {
		t.Fatalf("ping expected 200, got %d", pResp.StatusCode)
	}

	// First pull by client-a succeeds & claims
	pull1 := sendSigned(http.MethodPost, "/sync/v1/pull", "client-a", nil)
	var buf1 bytes.Buffer
	_, _ = buf1.ReadFrom(pull1.Body)
	_ = pull1.Body.Close()
	if pull1.StatusCode != http.StatusOK {
		t.Fatalf("pull1 expected 200, got %d", pull1.StatusCode)
	}
	opened, err := OpenLANPayload(buf1.Bytes(), ticket.Key, ticket.SID, ticket.Exp, ticket.DeviceFP)
	if err != nil || opened.Drives[0].AccountID != "acc-lan" {
		t.Fatalf("OpenLANPayload failed: %v", err)
	}

	// Same client retry within 30s grace succeeds
	pullRetry := sendSigned(http.MethodPost, "/sync/v1/pull", "client-a", nil)
	_ = pullRetry.Body.Close()
	if pullRetry.StatusCode != http.StatusOK {
		t.Fatalf("same-client grace retry expected 200, got %d", pullRetry.StatusCode)
	}

	// Second client rejected with 410 Gone
	pullOther := sendSigned(http.MethodPost, "/sync/v1/pull", "client-b", nil)
	_ = pullOther.Body.Close()
	if pullOther.StatusCode != http.StatusGone {
		t.Fatalf("second client pull expected 410, got %d", pullOther.StatusCode)
	}

	// Ack burns session immediately
	ackResp := sendSigned(http.MethodPost, "/sync/v1/ack", "client-a", []byte(`{"synced_count":1}`))
	_ = ackResp.Body.Close()
	if ackResp.StatusCode != http.StatusOK {
		t.Fatalf("ack expected 200, got %d", ackResp.StatusCode)
	}
	snap, ok := mgr.GetStatus(ticket.SID)
	if !ok || snap.Status != StatusConsumed || snap.SyncedCount != 1 {
		t.Fatalf("expected consumed status with count 1, got %+v", snap)
	}

	// Pull after ack returns 410 Gone
	pullAfter := sendSigned(http.MethodPost, "/sync/v1/pull", "client-a", nil)
	_ = pullAfter.Body.Close()
	if pullAfter.StatusCode != http.StatusGone {
		t.Fatalf("post-ack pull expected 410, got %d", pullAfter.StatusCode)
	}

	// 5 bad signatures auto-revoke a fresh session
	sid2, _ := GenerateRandomID()
	mgr.CreateLANSession(sid2, 1, exp, ticket.Key, envBytes, ticket.Endpoints, nil, nil)
	for i := 0; i < MaxAuthFailures; i++ {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/sync/v1/ping", nil)
		r.Header.Set(HeaderSID, sid2)
		r.Header.Set(HeaderNonce, "evil")
		r.Header.Set(HeaderTS, formatInt(nowUnix.Load()))
		r.Header.Set(HeaderProof, "bad-proof")
		mgr.ServeLANHTTP(sid2, w, r)
		if i == MaxAuthFailures-1 && w.Code != http.StatusTooManyRequests {
			t.Fatalf("expected 429 auto-revoke on attempt %d, got %d", i+1, w.Code)
		}
	}
	if s2, _ := mgr.GetStatus(sid2); s2.Status != StatusRevoked {
		t.Fatalf("expected revoked after %d failures, got %s", MaxAuthFailures, s2.Status)
	}
}

func TestPushTicketAndReceiveSessionBothModesAndAutoRevoke(t *testing.T) {
	var nowUnix atomic.Int64
	nowUnix.Store(time.Now().Unix())
	nowFn := func() time.Time { return time.Unix(nowUnix.Load(), 0) }
	lightKDF := KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}

	masterKey, _ := randBytes(32)
	salt, _ := randBytes(saltBytes)
	sid, _ := GenerateRandomID()
	exp := nowUnix.Load() + 180
	pin := "482917"
	dfp := DeriveDeviceFingerprint("RockPan TV")
	pinKey := testArgon([]byte(pin), salt, lightKDF)

	// 1. Push ticket encode/verify + tamper + expiry
	uri, err := EncodePushTicketURI(PushTicket{
		V:          FormatVersion,
		SID:        sid,
		Endpoints:  []string{"192.168.1.50:54321"},
		Key:        masterKey,
		Exp:        exp,
		DeviceFP:   dfp,
		AllowCrypt: false,
	})
	if err != nil {
		t.Fatalf("EncodePushTicketURI: %v", err)
	}
	ticket, err := ParseAndVerifyPushTicketURI(uri, nowFn())
	if err != nil || ticket.AllowCrypt || ticket.SID != sid {
		t.Fatalf("ParseAndVerifyPushTicketURI failed: ticket=%+v err=%v", ticket, err)
	}
	if _, err := ParseAndVerifyPushTicketURI(strings.Replace(uri, "crypt=0", "crypt=1", 1), nowFn()); err == nil {
		t.Fatal("expected tampered crypt flag rejection")
	}
	if _, err := ParseAndVerifyPushTicketURI(uri, nowFn().Add(5*time.Minute)); err == nil {
		t.Fatal("expected expired push ticket rejection")
	}

	// 2. Seal/Open mode separation + wrong PIN failure
	bundle := SyncMountBundle{
		SourceDevice: "Phone-A",
		Drives: []DriveSyncItem{{
			AccountID:          "acc-tv",
			Driver:             "Quark",
			Label:              "QuarkTV",
			VFSPath:            "/quark",
			CredentialPlainB64: base64.StdEncoding.EncodeToString([]byte(`{"cookie":"ok"}`)),
		}},
	}
	qrKeys, err := DerivePushSessionKeys(pinKey, salt, masterKey, AuthModeQRPIN)
	if err != nil {
		t.Fatalf("DerivePushSessionKeys qr_pin: %v", err)
	}
	pinKeys, err := DerivePushSessionKeys(pinKey, salt, nil, AuthModePIN)
	if err != nil {
		t.Fatalf("DerivePushSessionKeys pin: %v", err)
	}
	sealedQR, err := SealPushPayload(bundle, qrKeys.Enc, sid, exp, dfp, AuthModeQRPIN)
	if err != nil {
		t.Fatalf("SealPushPayload qr_pin: %v", err)
	}
	if _, err := OpenPushPayload(sealedQR, pinKeys.Enc, sid, exp, dfp, AuthModePIN); err == nil {
		t.Fatal("expected cross-mode open failure")
	}
	openedQR, err := OpenPushPayload(sealedQR, qrKeys.Enc, sid, exp, dfp, AuthModeQRPIN)
	if err != nil || openedQR.Drives[0].AccountID != "acc-tv" {
		t.Fatalf("OpenPushPayload qr_pin failed: %v", err)
	}

	// 3. Receive session HTTP flow (qr_pin mode + replay 410)
	mgr := NewSessionManager(nowFn)
	defer mgr.CloseAll()
	var received atomic.Int32
	if _, err := mgr.CreateReceiveSession(sid, exp, false, "RockPan TV", dfp, lightKDF, salt, masterKey, pinKey, ticket.Endpoints, nil, nil,
		func(_ context.Context, b SyncMountBundle) (ReceiveApplyResult, error) {
			received.Store(int32(len(b.Drives)))
			return ReceiveApplyResult{SyncedCount: len(b.Drives), MountedCount: len(b.Drives)}, nil
		}); err != nil {
		t.Fatalf("CreateReceiveSession: %v", err)
	}
	infoRec := httptest.NewRecorder()
	mgr.ServeReceiveHTTP(sid, infoRec, httptest.NewRequest(http.MethodGet, "/sync/v1/receive-info", nil))
	if infoRec.Code != http.StatusOK {
		t.Fatalf("receive-info expected 200, got %d %s", infoRec.Code, infoRec.Body.String())
	}
	var infoJSON map[string]any
	_ = json.Unmarshal(infoRec.Body.Bytes(), &infoJSON)
	if infoJSON["allow_crypt"] != false {
		t.Fatalf("expected allow_crypt=false, got %v", infoJSON["allow_crypt"])
	}

	sendPush := func(targetSID, mode string, kAuth, payload []byte) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		tsVal := formatInt(nowUnix.Load())
		r := httptest.NewRequest(http.MethodPost, "/sync/v1/push", bytes.NewReader(payload))
		r.Header.Set(HeaderSID, targetSID)
		r.Header.Set(HeaderNonce, "n-1")
		r.Header.Set(HeaderTS, tsVal)
		r.Header.Set(HeaderAuthMode, mode)
		r.Header.Set(HeaderProof, SignLANRequest(kAuth, http.MethodPost, "/sync/v1/push", targetSID, "n-1", tsVal, payload))
		mgr.ServeReceiveHTTP(targetSID, w, r)
		return w
	}

	res1 := sendPush(sid, AuthModeQRPIN, qrKeys.Auth, sealedQR)
	if res1.Code != http.StatusOK || received.Load() != 1 {
		t.Fatalf("push qr_pin expected 200 synced=1, got %d %s", res1.Code, res1.Body.String())
	}
	if snap, _ := mgr.GetStatus(sid); snap.Status != StatusConsumed || snap.MountedCount != 1 {
		t.Fatalf("expected consumed snapshot, got %+v", snap)
	}
	// Replay rejected with 410
	if res2 := sendPush(sid, AuthModeQRPIN, qrKeys.Auth, sealedQR); res2.Code != http.StatusGone {
		t.Fatalf("duplicate push expected 410, got %d", res2.Code)
	}

	// 4. Manual PIN-only mode succeeds, and wrong PIN 5x auto-revokes
	sidPin, _ := GenerateRandomID()
	sealedPIN, err := SealPushPayload(bundle, pinKeys.Enc, sidPin, exp, dfp, AuthModePIN)
	if err != nil {
		t.Fatalf("SealPushPayload pin: %v", err)
	}
	_, _ = mgr.CreateReceiveSession(sidPin, exp, false, "RockPan TV", dfp, lightKDF, salt, masterKey, pinKey, ticket.Endpoints, nil, nil,
		func(_ context.Context, b SyncMountBundle) (ReceiveApplyResult, error) {
			return ReceiveApplyResult{SyncedCount: len(b.Drives), MountedCount: len(b.Drives)}, nil
		})
	if resPin := sendPush(sidPin, AuthModePIN, pinKeys.Auth, sealedPIN); resPin.Code != http.StatusOK {
		t.Fatalf("push pin mode expected 200, got %d %s", resPin.Code, resPin.Body.String())
	}

	sidFail, _ := GenerateRandomID()
	_, _ = mgr.CreateReceiveSession(sidFail, exp, false, "RockPan TV", dfp, lightKDF, salt, masterKey, pinKey, ticket.Endpoints, nil, nil, nil)
	badKey := make([]byte, 32)
	for i := 0; i < MaxAuthFailures; i++ {
		w := sendPush(sidFail, AuthModePIN, badKey, sealedPIN)
		if i < MaxAuthFailures-1 && w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d expected 401, got %d", i+1, w.Code)
		}
		if i == MaxAuthFailures-1 && w.Code != http.StatusTooManyRequests {
			t.Fatalf("attempt %d expected 429, got %d", i+1, w.Code)
		}
	}
	if sf, _ := mgr.GetStatus(sidFail); sf.Status != StatusRevoked {
		t.Fatalf("expected revoked after %d wrong PINs, got %s", MaxAuthFailures, sf.Status)
	}
}

func TestFountainCodesSystematicDroppedFramesAndBounds(t *testing.T) {
	// 1. Cross-language deterministic golden indices check (mirrored in SyncMountHelpersTest.kt).
	if got := FountainBlockIndices(6, 0); len(got) != 1 || got[0] != 0 {
		t.Fatalf("systematic seed=0 mismatch: %v", got)
	}
	if got := FountainBlockIndices(6, 5); len(got) != 1 || got[0] != 5 {
		t.Fatalf("systematic seed=5 mismatch: %v", got)
	}
	for seed := uint32(6); seed < 12; seed++ {
		idx := FountainBlockIndices(6, seed)
		if len(idx) < 2 || len(idx) > 6 {
			t.Fatalf("parity seed=%d invalid degree: %v", seed, idx)
		}
		for i := 1; i < len(idx); i++ {
			if idx[i] <= idx[i-1] || idx[i] >= 6 {
				t.Fatalf("parity seed=%d non-increasing or out-of-range indices: %v", seed, idx)
			}
		}
	}

	// 2. Encode payload into RPSF2 fountain frames (k >= 5)
	payload := make([]byte, 1650)
	for i := range payload {
		payload[i] = byte((i*31 + 17) & 0xFF)
	}
	frames, k, err := EncodeFountainFrames(payload, "jti-fountain-test-01")
	if err != nil {
		t.Fatalf("EncodeFountainFrames failed: %v", err)
	}
	if k < 5 || len(frames) != k+FountainRedundancyCount(k) {
		t.Fatalf("unexpected k=%d len(frames)=%d", k, len(frames))
	}
	if !strings.HasPrefix(frames[0], FountainMagic+":") {
		t.Fatalf("expected RPSF2 prefix, got %s", frames[0])
	}

	// 2a. Systematic-only (exact first K frames) decodes immediately
	rebuiltSys, err := ReassembleFrames(frames[:k])
	if err != nil {
		t.Fatalf("systematic reassemble failed: %v", err)
	}
	if !bytes.Equal(payload, rebuiltSys) {
		t.Fatal("systematic reassembled payload mismatch")
	}

	// 2b. Dropped frame recovery: drop frame 0 (and duplicate frame 2), feed remaining systematic + parity droplets
	dropped := make([]string, 0, len(frames))
	dropped = append(dropped, frames[2]) // duplicate
	for i := 1; i < len(frames); i++ {
		dropped = append(dropped, frames[i])
	}
	rebuiltDrop, err := ReassembleFrames(dropped)
	if err != nil {
		t.Fatalf("dropped-frame fountain recovery failed: %v", err)
	}
	if !bytes.Equal(payload, rebuiltDrop) {
		t.Fatal("dropped-frame recovered payload mismatch")
	}

	// 3. Enforce MaxFountainBlocks on BOTH encoder and decoder
	tooBig := make([]byte, (MaxFountainBlocks+2)*FountainBlockSize)
	if _, _, err := EncodeFountainFrames(tooBig, "jti-too-big"); err == nil {
		t.Fatal("expected encoder payload_too_large error above MaxFountainBlocks")
	}
	badFrame := "RPSF2:AABBCCDD:" + intToStr(MaxFountainBlocks+1) + ":0:" + EncodeBase45([]byte{1, 2, 3, 4})
	if _, err := ParseFountainFrame(badFrame); err == nil {
		t.Fatal("expected decoder rejection above MaxFountainBlocks")
	}
}

func TestOfflineV2CompactEnvelopeAndLegacyRPSM1Compatibility(t *testing.T) {
	now := time.Now()
	lightKDF := KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	pin := "482917"

	// 1. Raw UTF-8 CredentialPlain compresses significantly better than Base64
	cookieJSON := `{"cookie":"` + strings.Repeat("BDUSS=abcdef1234567890;STOKEN=xyz987654321;", 12) + `"}`
	bundleUTF8 := SyncMountBundle{
		SourceDevice: "Win-Desktop",
		Drives: []DriveSyncItem{{
			AccountID:       "acc-utf8",
			Driver:          "BaiduNetdisk",
			Label:           "Baidu",
			VFSPath:         "/baidu",
			CredentialPlain: cookieJSON,
		}},
	}
	rawV2, hdrV2, err := SealOfflineEnvelope(bundleUTF8, pin, now.Unix()+180, lightKDF, testArgon)
	if err != nil {
		t.Fatalf("SealOfflineEnvelope V2: %v", err)
	}
	if !bytes.HasPrefix(rawV2, []byte(MagicV2)) {
		t.Fatalf("expected RPSM2 magic prefix, got %q", string(rawV2[:5]))
	}
	opened, parsedHdr, err := OpenOfflineEnvelope(rawV2, pin, now, testArgon)
	if err != nil || parsedHdr.JTI != hdrV2.JTI {
		t.Fatalf("OpenOfflineEnvelope V2 failed: err=%v hdr=%+v", err, parsedHdr)
	}
	credBytes, err := opened.Drives[0].OpenCredentialBytes()
	if err != nil || string(credBytes) != cookieJSON {
		t.Fatalf("OpenCredentialBytes mismatch: %q err=%v", string(credBytes), err)
	}

	// 2. Legacy RPSM1 linear chunks + JSON header still decode cleanly
	salt, _ := randBytes(saltBytes)
	nonce, _ := randBytes(gcmNonceBytes)
	legacyBundle := SyncMountBundle{
		SchemaVersion: FormatVersion,
		SessionID:     "legacy-jti-0001",
		SourceDevice:  "OldDesktop",
		Drives: []DriveSyncItem{{
			AccountID:          "acc-old",
			Driver:             "WebDAV",
			Label:              "OldNAS",
			VFSPath:            "/old",
			CredentialPlainB64: base64.StdEncoding.EncodeToString([]byte(`{"user":"legacy"}`)),
		}},
	}
	plainJSON, _ := json.Marshal(legacyBundle)
	comp, _ := compressFlate(plainJSON)
	hdrOld := OfflineEnvelopeHeader{
		V: FormatVersion, Mode: "off", JTI: legacyBundle.SessionID,
		Exp: now.Unix() + 180, KDF: "argon2id", KDFParams: lightKDF,
		SaltB64:  base64.RawURLEncoding.EncodeToString(salt),
		NonceB64: base64.RawURLEncoding.EncodeToString(nonce),
		Cnt:      1,
	}
	hdrBytes, _ := json.Marshal(hdrOld)
	key := testArgon([]byte(pin), salt, lightKDF)
	gcm, _ := newGCM(key)
	ct := gcm.Seal(nil, nonce, comp, hdrBytes)
	rawLegacy, _ := packEnvelope(hdrBytes, ct)

	jti8 := ShortJTI(hdrOld.JTI)
	half := len(rawLegacy) / 2
	legacyFrames := []string{
		"RPSM1:2/2:" + jti8 + ":" + EncodeBase45(rawLegacy[half:]),
		"RPSM1:1/2:" + jti8 + ":" + EncodeBase45(rawLegacy[:half]),
	}
	rebuiltLegacy, err := ReassembleFrames(legacyFrames)
	if err != nil {
		t.Fatalf("legacy RPSM1 reassemble failed: %v", err)
	}
	openedLegacy, _, err := OpenOfflineEnvelope(rebuiltLegacy, pin, now, testArgon)
	if err != nil || openedLegacy.Drives[0].AccountID != "acc-old" {
		t.Fatalf("OpenOfflineEnvelope legacy RPSM1 failed: err=%v", err)
	}
	oldCred, err := openedLegacy.Drives[0].OpenCredentialBytes()
	if err != nil || string(oldCred) != `{"user":"legacy"}` {
		t.Fatalf("legacy OpenCredentialBytes mismatch: %q err=%v", string(oldCred), err)
	}
}

func formatInt(v int64) string {
	return time.Unix(v, 0).UTC().Format("") + intToStr(v)
}

func intToStr(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func TestExpiryUpperBoundRejectedAcrossFormats(t *testing.T) {
	now := time.Now()
	nowUnix := now.Unix()
	maxValidExp := nowUnix + MaxTTLSec + ClockSkewToleranceSec
	farFutureExp := maxValidExp + 10
	lightKDF := KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}
	pin := "482917"

	bundle := SyncMountBundle{
		SourceDevice: "Win-Dev",
		Drives: []DriveSyncItem{{
			AccountID:       "acc-exp",
			Driver:          "WebDAV",
			Label:           "NAS",
			VFSPath:         "/nas",
			CredentialPlain: `{"user":"u"}`,
		}},
	}

	assertInvalidQR := func(label string, err error) {
		t.Helper()
		var se *SyncError
		if !errors.As(err, &se) || se.Code != CodeInvalidQRFormat {
			t.Fatalf("%s expected SyncError(%s), got %v", label, CodeInvalidQRFormat, err)
		}
	}

	// Offline envelope: boundary accepted, far-future rejected by both header parse and open.
	rawValid, _, err := SealOfflineEnvelope(bundle, pin, maxValidExp, lightKDF, testArgon)
	if err != nil {
		t.Fatalf("SealOfflineEnvelope valid: %v", err)
	}
	if _, err := ParseOfflineEnvelopeHeader(rawValid, now); err != nil {
		t.Fatalf("expected boundary exp accepted in header, got %v", err)
	}
	if _, _, err := OpenOfflineEnvelope(rawValid, pin, now, testArgon); err != nil {
		t.Fatalf("expected boundary exp accepted in open, got %v", err)
	}
	rawFar, _, err := SealOfflineEnvelope(bundle, pin, farFutureExp, lightKDF, testArgon)
	if err != nil {
		t.Fatalf("SealOfflineEnvelope far: %v", err)
	}
	_, err = ParseOfflineEnvelopeHeader(rawFar, now)
	assertInvalidQR("ParseOfflineEnvelopeHeader(far)", err)
	_, _, err = OpenOfflineEnvelope(rawFar, pin, now, testArgon)
	assertInvalidQR("OpenOfflineEnvelope(far)", err)

	// LAN ticket URI: boundary accepted, far-future rejected.
	masterKey, _ := randBytes(32)
	sid, _ := GenerateRandomID()
	dfp := DeriveDeviceFingerprint("Win-Dev")
	lanValidURI, err := EncodeLANTicketURI(LANTicket{
		V: FormatVersion, SID: sid, Endpoints: []string{"192.168.1.10:50000"},
		Key: masterKey, Exp: maxValidExp, Cnt: 1, DeviceFP: dfp,
	})
	if err != nil {
		t.Fatalf("EncodeLANTicketURI valid: %v", err)
	}
	if _, err := ParseAndVerifyLANTicketURI(lanValidURI, now); err != nil {
		t.Fatalf("expected boundary LAN exp accepted, got %v", err)
	}
	lanFarURI, err := EncodeLANTicketURI(LANTicket{
		V: FormatVersion, SID: sid, Endpoints: []string{"192.168.1.10:50000"},
		Key: masterKey, Exp: farFutureExp, Cnt: 1, DeviceFP: dfp,
	})
	if err != nil {
		t.Fatalf("EncodeLANTicketURI far: %v", err)
	}
	_, err = ParseAndVerifyLANTicketURI(lanFarURI, now)
	assertInvalidQR("ParseAndVerifyLANTicketURI(far)", err)

	// Push ticket URI: boundary accepted, far-future rejected.
	pushValidURI, err := EncodePushTicketURI(PushTicket{
		V: FormatVersion, SID: sid, Endpoints: []string{"192.168.1.10:50001"},
		Key: masterKey, Exp: maxValidExp, DeviceFP: dfp, AllowCrypt: false,
	})
	if err != nil {
		t.Fatalf("EncodePushTicketURI valid: %v", err)
	}
	if _, err := ParseAndVerifyPushTicketURI(pushValidURI, now); err != nil {
		t.Fatalf("expected boundary push exp accepted, got %v", err)
	}
	pushFarURI, err := EncodePushTicketURI(PushTicket{
		V: FormatVersion, SID: sid, Endpoints: []string{"192.168.1.10:50001"},
		Key: masterKey, Exp: farFutureExp, DeviceFP: dfp, AllowCrypt: false,
	})
	if err != nil {
		t.Fatalf("EncodePushTicketURI far: %v", err)
	}
	_, err = ParseAndVerifyPushTicketURI(pushFarURI, now)
	assertInvalidQR("ParseAndVerifyPushTicketURI(far)", err)
}

func TestFountainDecoderTotalBytesAndPendingCap(t *testing.T) {
	assertTooLarge := func(label string, err error) {
		t.Helper()
		var se *SyncError
		if !errors.As(err, &se) || se.Code != CodePayloadTooLarge {
			t.Fatalf("%s expected SyncError(%s), got %v", label, CodePayloadTooLarge, err)
		}
	}

	// 1. Oversized decoded block size rejected by both ParseFountainFrame and AddFrame.
	oversizedLen := int(maxFountainTotalBytes/MaxFountainBlocks) + 2
	oversizedData := make([]byte, oversizedLen)
	overRaw := "RPSF2:AABBCCDD:" + intToStr(MaxFountainBlocks) + ":0:" + EncodeBase45(oversizedData)
	_, err := ParseFountainFrame(overRaw)
	assertTooLarge("ParseFountainFrame(oversized)", err)

	decOver := NewFountainDecoder()
	_, _, err = decOver.AddFrame(FountainFrame{
		SID8: "AABBCCDD",
		K:    MaxFountainBlocks,
		Seed: 0,
		Data: oversizedData,
	})
	assertTooLarge("AddFrame(oversized)", err)

	// 2. Pending droplet queue capped at MaxFountainPending (256) using degree >= 3 parity droplets.
	dec := NewFountainDecoder()
	const k = MaxFountainBlocks
	added := 0
	hitLimit := false
	for seed := uint32(k); seed < uint32(k)+5000 && !hitLimit; seed++ {
		if len(FountainBlockIndices(k, seed)) < 3 {
			continue
		}
		_, complete, addErr := dec.AddFrame(FountainFrame{
			SID8: "DEADBEEF",
			K:    k,
			Seed: seed,
			Data: []byte{1, 2, 3, 4},
		})
		if addErr != nil {
			assertTooLarge("AddFrame(pending cap)", addErr)
			if added != MaxFountainPending {
				t.Fatalf("expected limit hit after exactly %d pending droplets, got %d", MaxFountainPending, added)
			}
			hitLimit = true
			break
		}
		if complete {
			t.Fatalf("unexpected completion with empty solved set at added=%d", added)
		}
		added++
	}
	if !hitLimit {
		t.Fatalf("expected to hit MaxFountainPending=%d, added=%d", MaxFountainPending, added)
	}
	if len(dec.pending) > MaxFountainPending {
		t.Fatalf("pending len %d exceeds MaxFountainPending %d", len(dec.pending), MaxFountainPending)
	}
}
