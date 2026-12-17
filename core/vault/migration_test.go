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

func TestSealAndOpenMigrationBundleV25EightDomainsAndLegacyCompat(t *testing.T) {
	pass := "Migrate-V25-Passphrase-2026"
	testKDF := KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}

	trashPlain := `{"display_name":"绝密合同.pdf","orig_vfs_path":"/work/vault/绝密合同.pdf","trash_vfs_path":"/work/vault/.rockpan_trash/item-1"}`
	payload := MigrationPayload{
		Accounts: []MigrationAccount{
			{ID: "acc-1", Driver: "BaiduNetdisk", Label: "主力盘"},
		},
		MountsJSON:     `[{"id":"m-1","account_id":"acc-1","vfs_path":"/work"}]`,
		UnionPoolsJSON: `[{"id":"u-1","name":"全盘媒体聚合","members_json":"[{\"account_id\":\"acc-1\",\"root_path\":\"/\"}]","write_policy":"most_free","read_policy":"all_merge","enabled":true}]`,
		AutoRulesJSON:  `[{"id":"ar-1","name":"文档自动归档","source_kind":"local","source_dir":"D:\\Inbox","target_account_id":"acc-1","target_dir":"/work/Archive","action":"copy_to"}]`,
		TrashItemsJSON: `[{"id":"tr-enc-1","account_id":"acc-1","track":"vfs_soft","is_encrypted":true,"size_bytes":2048}]`,
		Prefs: map[string]string{
			"media.prefs.v1":  `{"playback_rate":1.5,"auto_play_next":true,"subtitle_lang":"zh","volume":0.8}`,
			"trash.config.v1": `{"enabled":true,"retention_days":30}`,
		},
		VaultEntries: []MigrationVaultEntry{
			{Domain: MigrationDomainAccount, KeyID: "acc-1", ValueB64: base64.StdEncoding.EncodeToString([]byte("acc_tok"))},
			{Domain: MigrationDomainCrypt, KeyID: "m-1", ValueB64: base64.StdEncoding.EncodeToString([]byte("crypt_pwd"))},
			{Domain: MigrationDomainExternalRPC, KeyID: "external:rpc_auth", ValueB64: base64.StdEncoding.EncodeToString([]byte("rpc_sec"))},
			{Domain: MigrationDomainLANGateway, KeyID: "gateway:lan", ValueB64: base64.StdEncoding.EncodeToString([]byte("lan_sec"))},
			{Domain: MigrationDomainPairedPeer, KeyID: "peer:p1", ValueB64: base64.StdEncoding.EncodeToString([]byte("peer_sec"))},
			{Domain: MigrationDomainProxy, KeyID: "proxy:global", ValueB64: base64.StdEncoding.EncodeToString([]byte("proxy_sec"))},
			{Domain: MigrationDomainOAuthApp, KeyID: "oauth_app:BaiduNetdisk", ValueB64: base64.StdEncoding.EncodeToString([]byte("oauth_sec"))},
			{Domain: MigrationDomainTrash, KeyID: "tr-enc-1", ValueB64: base64.StdEncoding.EncodeToString([]byte(trashPlain))},
		},
	}

	bundle, err := SealMigrationBundle(payload, pass, testKDF)
	if err != nil {
		t.Fatalf("SealMigrationBundle V2.5 failed: %v", err)
	}
	if bytes.Contains(bundle, []byte("绝密合同.pdf")) || bytes.Contains(bundle, []byte("全盘媒体聚合")) {
		t.Fatalf("V2.5 .rpbak 不得泄漏任何明文回收站文件名或合并池配置")
	}

	gotPayload, gotHdr, err := OpenMigrationBundle(bundle, pass)
	if err != nil {
		t.Fatalf("OpenMigrationBundle V2.5 failed: %v", err)
	}
	if len(gotHdr.VaultDomains) != 8 || len(gotPayload.VaultEntries) != 8 {
		t.Fatalf("期望 8 个 Vault 域，实际 domains=%v entries=%d", gotHdr.VaultDomains, len(gotPayload.VaultEntries))
	}
	if !strings.Contains(gotPayload.UnionPoolsJSON, "全盘媒体聚合") ||
		!strings.Contains(gotPayload.AutoRulesJSON, "文档自动归档") ||
		!strings.Contains(gotPayload.TrashItemsJSON, "tr-enc-1") {
		t.Fatalf("P5 扩展载荷字段未完整还原: %+v", gotPayload)
	}

	// 验证 V2.1 (无新增字段的旧 JSON) 载荷依旧可由当前 OpenMigrationBundle 兼容打开
	v21Minimal := MigrationPayload{
		Accounts: []MigrationAccount{{ID: "acc-old", Driver: "Quark", Label: "旧盘"}},
	}
	v21Bundle, err := SealMigrationBundle(v21Minimal, pass, testKDF)
	if err != nil {
		t.Fatal(err)
	}
	gotLegacy, _, err := OpenMigrationBundle(v21Bundle, pass)
	if err != nil {
		t.Fatalf("旧版载荷解包失败: %v", err)
	}
	if gotLegacy.UnionPoolsJSON != "" || gotLegacy.AutoRulesJSON != "" || gotLegacy.TrashItemsJSON != "" || len(gotLegacy.Accounts) != 1 {
		t.Fatalf("旧版载荷反序列化字段异常: %+v", gotLegacy)
	}
}

func TestSealAndOpenMigrationBundleV26P6FieldsAndZeroLeak(t *testing.T) {
	pass := "Migrate-V26-Passphrase-2026!"
	testKDF := KDFParams{Time: 1, Memory: 8 * 1024, Threads: 1}

	payload := MigrationPayload{
		Accounts: []MigrationAccount{
			{ID: "acc-p6", Driver: "BaiduNetdisk", Label: "P6主盘"},
		},
		SyncPairsJSON:         `[{"id":"sp-1","name":"工作双向同步","local_dir":"D:\\SyncWork","account_id":"acc-p6","remote_dir":"/work/SyncWork","device_id":"desktop-a","conflict_policy":"keep_both","delete_policy":"trash_only","enabled":true}]`,
		MobilePhotoBackupJSON: `{"id":"mobile-photo-default","account_id":"acc-p6","target_dir":"/work/相册备份","source_dirs_json":"[\"/storage/emulated/0/DCIM/Camera\"]","wifi_only":true,"charging_only":false,"battery_min_pct":25,"interval_min":30,"enabled":true}`,
		ConsoleSharesJSON:     `[{"id":"csl-1","share_key_hash":"abcdef0123456789","account_id":"acc-p6","vfs_path":"/work/公开文档.pdf","title":"对外只读文档","has_pass":true,"pass_hash":"argon2id$salt$hash","enabled":true}]`,
		Prefs: map[string]string{
			"offline.cache.v1": `{"cap_bytes":536870912}`,
		},
		VaultEntries: []MigrationVaultEntry{
			{Domain: MigrationDomainAccount, KeyID: "acc-p6", ValueB64: base64.StdEncoding.EncodeToString([]byte("acc_tok_p6"))},
		},
	}

	bundle, err := SealMigrationBundle(payload, pass, testKDF)
	if err != nil {
		t.Fatalf("SealMigrationBundle V2.6 failed: %v", err)
	}
	if bytes.Contains(bundle, []byte("工作双向同步")) ||
		bytes.Contains(bundle, []byte("SyncWork")) ||
		bytes.Contains(bundle, []byte("对外只读文档")) ||
		bytes.Contains(bundle, []byte("abcdef0123456789")) {
		t.Fatalf("V2.6 .rpbak 不得泄漏任何同步对、相册配置或只读分享明文")
	}

	gotPayload, gotHdr, err := OpenMigrationBundle(bundle, pass)
	if err != nil {
		t.Fatalf("OpenMigrationBundle V2.6 failed: %v", err)
	}
	if gotHdr.AccountCnt != 1 || len(gotHdr.VaultDomains) != 1 {
		t.Fatalf("unexpected V2.6 header: %+v", gotHdr)
	}
	if !strings.Contains(gotPayload.SyncPairsJSON, "工作双向同步") ||
		!strings.Contains(gotPayload.MobilePhotoBackupJSON, "/storage/emulated/0/DCIM/Camera") ||
		!strings.Contains(gotPayload.ConsoleSharesJSON, "abcdef0123456789") ||
		!strings.Contains(gotPayload.Prefs["offline.cache.v1"], "536870912") {
		t.Fatalf("V2.6 扩展载荷字段未完整还原: %+v", gotPayload)
	}
}
