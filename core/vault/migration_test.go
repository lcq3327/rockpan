package vault

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestSealAndOpenMigrationBundleFiveDomainsAndTamperGuards(t *testing.T) {
	pass := "Migrate-Passphrase-2026!"
	testKDF := KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}

	secretToken := "super_secret_oauth_refresh_token_xyz"
	secretCrypt := "crypt_drive_passphrase_888"

	payload := MigrationPayload{
		Accounts: []MigrationAccount{
			{
				ID:     "acc-1",
				Driver: "BaiduNetdisk",
				Label:  "主力工作盘",
			},
		},
		MountsJSON:  `[{"id":"m-1","account_id":"acc-1","vfs_path":"/work"}]`,
		BackupsJSON: `[{"id":"bk-1","label":"DailyBackup"}]`,
		Prefs: map[string]string{
			"xfer.speed_tier": "turbo",
		},
		VaultEntries: []MigrationVaultEntry{
			{Domain: MigrationDomainAccount, KeyID: "acc-1", ValueB64: base64.StdEncoding.EncodeToString([]byte(secretToken))},
			{Domain: MigrationDomainCrypt, KeyID: "m-1", ValueB64: base64.StdEncoding.EncodeToString([]byte(secretCrypt))},
			{Domain: MigrationDomainExternalRPC, KeyID: "external:rpc_auth", ValueB64: base64.StdEncoding.EncodeToString([]byte("rpc_tok_999"))},
			{Domain: MigrationDomainLANGateway, KeyID: "gateway:lan", ValueB64: base64.StdEncoding.EncodeToString([]byte("LanPassphrase1234"))},
			{Domain: MigrationDomainPairedPeer, KeyID: "peer:p1", ValueB64: base64.StdEncoding.EncodeToString([]byte("PeerAuthSecret123"))},
		},
	}

	// 1. 弱口令拒绝（< 12 字符）
	if _, err := SealMigrationBundle(payload, "short123", testKDF); !errors.Is(err, ErrWeakMigrationPassphrase) {
		t.Fatalf("expected ErrWeakMigrationPassphrase, got %v", err)
	}

	// 2. 正常封装与零明文泄漏校验
	bundle, err := SealMigrationBundle(payload, pass, testKDF)
	if err != nil {
		t.Fatalf("SealMigrationBundle failed: %v", err)
	}
	if !bytes.HasPrefix(bundle, []byte(MigrationMagic)) {
		t.Fatalf("missing RPBAK001 magic prefix")
	}
	if bytes.Contains(bundle, []byte(pass)) ||
		bytes.Contains(bundle, []byte(secretToken)) ||
		bytes.Contains(bundle, []byte(secretCrypt)) ||
		bytes.Contains(bundle, []byte("主力工作盘")) {
		t.Fatalf("bundle must not contain plaintext passphrase, tokens, or account labels")
	}

	// 3. 正确口令解封并验证头摘要与五域载荷一致
	gotPayload, gotHdr, err := OpenMigrationBundle(bundle, pass)
	if err != nil {
		t.Fatalf("OpenMigrationBundle failed: %v", err)
	}
	if gotHdr.Magic != MigrationMagic || gotHdr.AccountCnt != 1 || len(gotHdr.VaultDomains) != 5 {
		t.Fatalf("unexpected header: %+v", gotHdr)
	}
	if len(gotPayload.Accounts) != 1 || len(gotPayload.VaultEntries) != 5 {
		t.Fatalf("unexpected payload counts: accounts=%d entries=%d", len(gotPayload.Accounts), len(gotPayload.VaultEntries))
	}

	// 4. 错误口令拒绝
	if _, _, err := OpenMigrationBundle(bundle, "Wrong-Passphrase-9999"); !errors.Is(err, ErrMigrationDecryptFailed) {
		t.Fatalf("expected ErrMigrationDecryptFailed on wrong pass, got %v", err)
	}

	// 5. 篡改包头 JSON（AAD 绑定）必须触发认证失败
	headerLen := int(binary.BigEndian.Uint32(bundle[len(MigrationMagic) : len(MigrationMagic)+4]))
	rawHdr := bundle[len(MigrationMagic)+4 : len(MigrationMagic)+4+headerLen]
	var tamperedHdr MigrationHeader
	if err := json.Unmarshal(rawHdr, &tamperedHdr); err != nil {
		t.Fatal(err)
	}
	tamperedHdr.AccountCnt = 99
	tamperedHdrBytes, _ := json.Marshal(tamperedHdr)
	var tamperBundle []byte
	tamperBundle = append(tamperBundle, MigrationMagic...)
	var lb [4]byte
	binary.BigEndian.PutUint32(lb[:], uint32(len(tamperedHdrBytes)))
	tamperBundle = append(tamperBundle, lb[:]...)
	tamperBundle = append(tamperBundle, tamperedHdrBytes...)
	tamperBundle = append(tamperBundle, bundle[len(MigrationMagic)+4+headerLen:]...)
	if _, _, err := OpenMigrationBundle(tamperBundle, pass); !errors.Is(err, ErrMigrationDecryptFailed) {
		t.Fatalf("expected ErrMigrationDecryptFailed on header AAD tamper, got %v", err)
	}

	// 6. 篡改密文最后一个字节必须拒绝解密
	flippedCipher := append([]byte(nil), bundle...)
	flippedCipher[len(flippedCipher)-1] ^= 0xff
	if _, _, err := OpenMigrationBundle(flippedCipher, pass); !errors.Is(err, ErrMigrationDecryptFailed) {
		t.Fatalf("expected ErrMigrationDecryptFailed on ciphertext bitflip, got %v", err)
	}

	// 7. 非法魔数/截断拒绝
	badMagic := append([]byte("WRONGMAG"), bundle[8:]...)
	if _, _, err := OpenMigrationBundle(badMagic, pass); !errors.Is(err, ErrInvalidMigrationFormat) {
		t.Fatalf("expected ErrInvalidMigrationFormat on wrong magic, got %v", err)
	}
	if _, _, err := OpenMigrationBundle(bundle[:15], pass); !errors.Is(err, ErrInvalidMigrationFormat) {
		t.Fatalf("expected ErrInvalidMigrationFormat on truncated bundle, got %v", err)
	}
	if err := ValidateMigrationPassphrase(strings.Repeat("a", MinMigrationPassphraseLen)); err != nil {
		t.Fatalf("exact min len passphrase should pass: %v", err)
	}
}

func TestSealAndOpenMigrationBundleSevenDomainsV22AndBackwardCompat(t *testing.T) {
	pass := "Migrate-V22-Passphrase-99"
	testKDF := KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}

	proxyAuthPass := "proxy_socks5_auth_secret_888"
	oauthSecret := "oauth_client_secret_value_v22"

	payload := MigrationPayload{
		Accounts: []MigrationAccount{
			{ID: "acc-1", Driver: "BaiduNetdisk", Label: "主力盘"},
		},
		MountsJSON: `[{"id":"m-1","account_id":"acc-1","vfs_path":"/work","volume_name":"自定义挂盘名称"}]`,
		Prefs: map[string]string{
			"network.proxy.v1":       `{"enabled":true,"type":"socks5h","host":"127.0.0.1","port":1080}`,
			"oauth.app.BaiduNetdisk": `{"driver":"BaiduNetdisk","client_id_mask":"ab****cd"}`,
		},
		VaultEntries: []MigrationVaultEntry{
			{Domain: MigrationDomainAccount, KeyID: "acc-1", ValueB64: base64.StdEncoding.EncodeToString([]byte("acc_tok_123"))},
			{Domain: MigrationDomainCrypt, KeyID: "m-1", ValueB64: base64.StdEncoding.EncodeToString([]byte("crypt_pwd_123"))},
			{Domain: MigrationDomainExternalRPC, KeyID: "external:rpc_auth", ValueB64: base64.StdEncoding.EncodeToString([]byte("rpc_123"))},
			{Domain: MigrationDomainLANGateway, KeyID: "gateway:lan", ValueB64: base64.StdEncoding.EncodeToString([]byte("lan_123"))},
			{Domain: MigrationDomainPairedPeer, KeyID: "peer:p1", ValueB64: base64.StdEncoding.EncodeToString([]byte("peer_123"))},
			{Domain: MigrationDomainProxy, KeyID: "proxy:global", ValueB64: base64.StdEncoding.EncodeToString([]byte(proxyAuthPass))},
			{Domain: MigrationDomainOAuthApp, KeyID: "oauth_app:BaiduNetdisk", ValueB64: base64.StdEncoding.EncodeToString([]byte(oauthSecret))},
		},
	}

	bundle, err := SealMigrationBundle(payload, pass, testKDF)
	if err != nil {
		t.Fatalf("SealMigrationBundle V2.2 failed: %v", err)
	}
	if bytes.Contains(bundle, []byte(proxyAuthPass)) ||
		bytes.Contains(bundle, []byte(oauthSecret)) ||
		bytes.Contains(bundle, []byte("自定义挂盘名称")) {
		t.Fatalf("V2.2 bundle must not contain plaintext proxy pass, oauth secret, or volume label")
	}

	gotPayload, gotHdr, err := OpenMigrationBundle(bundle, pass)
	if err != nil {
		t.Fatalf("OpenMigrationBundle V2.2 failed: %v", err)
	}
	if len(gotHdr.VaultDomains) != 7 || len(gotPayload.VaultEntries) != 7 {
		t.Fatalf("expected 7 vault domains and 7 entries, got domains=%v entries=%d", gotHdr.VaultDomains, len(gotPayload.VaultEntries))
	}
	if !strings.Contains(gotPayload.MountsJSON, "自定义挂盘名称") {
		t.Fatalf("expected volume_name preserved in MountsJSON, got %s", gotPayload.MountsJSON)
	}
}
