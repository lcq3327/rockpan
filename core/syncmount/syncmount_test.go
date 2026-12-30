package syncmount

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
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
