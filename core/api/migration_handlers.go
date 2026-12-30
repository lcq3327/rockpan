package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
	"github.com/lcq3327/rockpan/core/xfer"
)

func decodeMigrationB64(raw string) ([]byte, error) {
	if b, err := base64.RawStdEncoding.DecodeString(raw); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(raw)
}

const (
	maxMigrationUploadBytes = 32 * 1024 * 1024
	migrationPolicySkip     = "skip"
	migrationPolicyOver     = "overwrite"
)

// 单测专用 KDF 降配钩子（仅允许包内测试临时替换以加速 -race 验证；生产路径恒为 Argon2id m=64MiB,t=3,p=4）。
var migrationTestKDF *vault.KDFParams

func currentMigrationKDFParams() vault.KDFParams {
	if migrationTestKDF != nil {
		return *migrationTestKDF
	}
	return vault.DefaultKDFParams()
}

// MigrationExportRequest 定义导出主密码加密迁移包（.rpbak）请求参数。
type MigrationExportRequest struct {
	Passphrase string `json:"passphrase"`
}

// MigrationImportSummaryDTO 描述新设备导入 .rpbak 并重封入库后的恢复结果汇总。
type MigrationImportSummaryDTO struct {
	ConflictPolicy            string   `json:"conflict_policy"` // skip | overwrite
	AccountsRestored          int      `json:"accounts_restored"`
	AccountsSkipped           int      `json:"accounts_skipped"`
	MountsRestored            int      `json:"mounts_restored"`
	BackupsRestored           int      `json:"backups_restored"`
	UnionPoolsRestored        int      `json:"union_pools_restored,omitempty"`
	AutoRulesRestored         int      `json:"auto_rules_restored,omitempty"`
	TrashItemsRestored        int      `json:"trash_items_restored,omitempty"`
	SyncPairsRestored         int      `json:"sync_pairs_restored,omitempty"`
	MobilePhotoBackupRestored bool     `json:"mobile_photo_backup_restored,omitempty"`
	ConsoleSharesRestored     int      `json:"console_shares_restored,omitempty"`
	PrefsRestored             int      `json:"prefs_restored"`
	VaultDomainsSealed        []string `json:"vault_domains_sealed"`
}

type migrationSealedTrashEnvelope struct {
	Nonce  []byte `json:"nonce"`
	Cipher []byte `json:"cipher"`
}

// migrationConsoleShareRecord 专用于 .rpbak 密文载体内往返序列化无头只读分享元数据（含哈希校验字段）。
type migrationConsoleShareRecord struct {
	ID            string `json:"id"`
	ShareKeyHash  string `json:"share_key_hash"`
	AccountID     string `json:"account_id"`
	VFSPath       string `json:"vfs_path"`
	Title         string `json:"title"`
	IsDir         bool   `json:"is_dir"`
	HasPass       bool   `json:"has_pass"`
	PassHash      string `json:"pass_hash,omitempty"`
	ExpiresAt     int64  `json:"expires_at"`
	MaxDownloads  int    `json:"max_downloads"`
	DownloadCount int    `json:"download_count"`
	Enabled       bool   `json:"enabled"`
	CreatedAt     int64  `json:"created_at"`
}

func (s *Server) handleMigrationExport(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.Vault == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或凭据保险箱尚未初始化")
		return
	}
	if !s.cfg.Vault.IsUnlocked() {
		writeJSONError(w, http.StatusForbidden, "保险箱处于锁定状态，请先解锁后再导出 .rpbak 迁移包")
		return
	}

	rawBody, err := io.ReadAll(io.LimitReader(r.Body, 8*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取导出请求失败")
		return
	}
	defer vault.WipeBytes(rawBody)

	var req MigrationExportRequest
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "导出参数 JSON 格式非法")
		return
	}
	passBytes := []byte(req.Passphrase)
	defer vault.WipeBytes(passBytes)

	if err := vault.ValidateMigrationPassphrase(req.Passphrase); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	payload, err := s.buildMigrationExportPayload(ctx)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	bundle, err := vault.SealMigrationBundle(payload, req.Passphrase, currentMigrationKDFParams())
	// 导出载荷中包含 Base64 明文凭据，使用后尽快清空引用并由下一次 GC 回收。
	payload = vault.MigrationPayload{}
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, vault.ErrWeakMigrationPassphrase) || errors.Is(err, vault.ErrInvalidMigrationFormat) {
			status = http.StatusBadRequest
		}
		writeJSONError(w, status, err.Error())
		return
	}

	filename := fmt.Sprintf("rockpan-backup-%s.rpbak", time.Now().Format("20060102"))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(bundle)
	s.RecordAuditEvent("", "vault", "migration_export", "/", 0, nil, fmt.Sprintf("bytes=%d", len(bundle)))
}

func (s *Server) buildMigrationExportPayload(ctx context.Context) (vault.MigrationPayload, error) {
	payload := vault.MigrationPayload{
		FormatVersion: vault.MigrationFormatVersion,
		Prefs:         make(map[string]string),
	}

	// 1. 域 1：网盘账号与主凭据（account）
	accs, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		return vault.MigrationPayload{}, err
	}
	for _, acc := range accs {
		payload.Accounts = append(payload.Accounts, vault.MigrationAccount{
			ID:            acc.ID,
			Driver:        acc.Driver,
			Label:         acc.Label,
			Proxy:         acc.Proxy,
			UseOnlineAPI:  acc.UseOnlineAPI,
			ExtraJSON:     acc.ExtraJSON,
			PrimaryDriver: acc.PrimaryDriver,
			BackupDriver:  acc.BackupDriver,
		})
		cred, cErr := s.cfg.Store.GetCredential(ctx, acc.ID)
		if cErr != nil {
			if errors.Is(cErr, errs.ErrNotFound) {
				continue
			}
			return vault.MigrationPayload{}, cErr
		}
		plain, oErr := s.cfg.Vault.OpenCredential(acc.ID, cred.Cipher, cred.Nonce)
		if oErr != nil {
			return vault.MigrationPayload{}, fmt.Errorf("解封账号凭据 (%s) 失败: %w", acc.ID, oErr)
		}
		payload.VaultEntries = append(payload.VaultEntries, vault.MigrationVaultEntry{
			Domain:   vault.MigrationDomainAccount,
			KeyID:    acc.ID,
			ValueB64: base64.StdEncoding.EncodeToString(plain),
		})
		vault.WipeBytes(plain)
	}

	// 2. 域 2：挂载表与透明加密保险箱口令（crypt:<mountID>）
	mounts, err := s.cfg.Store.ListMounts(ctx)
	if err != nil {
		return vault.MigrationPayload{}, err
	}
	if len(mounts) > 0 {
		rawMounts, mErr := json.Marshal(mounts)
		if mErr != nil {
			return vault.MigrationPayload{}, mErr
		}
		payload.MountsJSON = string(rawMounts)
	}
	for _, m := range mounts {
		env, ok := s.loadCryptMountEnvelope(ctx, m.ID)
		if !ok {
			continue
		}
		if env.CipherB64 != "" && env.NonceB64 != "" {
			cBlob, cErr := base64.RawStdEncoding.DecodeString(env.CipherB64)
			if cErr != nil {
				return vault.MigrationPayload{}, cErr
			}
			nonce, nErr := base64.RawStdEncoding.DecodeString(env.NonceB64)
			if nErr != nil {
				return vault.MigrationPayload{}, nErr
			}
			plain, oErr := s.cfg.Vault.OpenCredential("crypt:"+m.ID, cBlob, nonce)
			if oErr != nil {
				return vault.MigrationPayload{}, fmt.Errorf("解封加密挂载口令 (%s) 失败: %w", m.ID, oErr)
			}
			payload.VaultEntries = append(payload.VaultEntries, vault.MigrationVaultEntry{
				Domain:   vault.MigrationDomainCrypt,
				KeyID:    m.ID,
				ValueB64: base64.StdEncoding.EncodeToString(plain),
			})
			vault.WipeBytes(plain)
		}
		strippedEnv := env
		strippedEnv.CipherB64 = ""
		strippedEnv.NonceB64 = ""
		rawEnv, eErr := json.Marshal(strippedEnv)
		if eErr != nil {
			return vault.MigrationPayload{}, eErr
		}
		payload.Prefs[prefCryptMountPrefix+m.ID] = string(rawEnv)
	}

	// 3. 备份规则快照（V2 完整字段）
	jobs, err := s.cfg.Store.ListBackupJobs(ctx)
	if err != nil {
		return vault.MigrationPayload{}, err
	}
	if len(jobs) > 0 {
		rawJobs, jErr := json.Marshal(jobs)
		if jErr != nil {
			return vault.MigrationPayload{}, jErr
		}
		payload.BackupsJSON = string(rawJobs)
	}

	// 4. 域 3：外部下载器/播放器联动配置（external:rpc_auth）
	if rawExt, err := s.cfg.Store.GetPref(ctx, prefExternalBridgeSettings); err == nil && strings.TrimSpace(rawExt) != "" {
		var extEnv externalBridgeEnvelope
		if uErr := json.Unmarshal([]byte(rawExt), &extEnv); uErr == nil {
			if extEnv.SecretCipherB64 != "" && extEnv.SecretNonceB64 != "" {
				secretStr, oErr := s.unsealExternalRPCSecret(extEnv)
				if oErr != nil {
					return vault.MigrationPayload{}, oErr
				}
				secretBytes := []byte(secretStr)
				payload.VaultEntries = append(payload.VaultEntries, vault.MigrationVaultEntry{
					Domain:   vault.MigrationDomainExternalRPC,
					KeyID:    vaultExternalRPCAAD,
					ValueB64: base64.StdEncoding.EncodeToString(secretBytes),
				})
				vault.WipeBytes(secretBytes)
			}
			strippedExt := extEnv
			strippedExt.SecretCipherB64 = ""
			strippedExt.SecretNonceB64 = ""
			if rawStripped, mErr := json.Marshal(strippedExt); mErr == nil {
				payload.Prefs[prefExternalBridgeSettings] = string(rawStripped)
			}
		}
	}

	// 5. 域 4：局域网 WebDAV 共享凭据（gateway:lan）
	if lanPref, ok := s.loadLANGatewayPref(ctx); ok {
		if lanPref.CipherB64 != "" && lanPref.NonceB64 != "" {
			cBlob, cErr := base64.StdEncoding.DecodeString(lanPref.CipherB64)
			if cErr != nil {
				return vault.MigrationPayload{}, cErr
			}
			nonce, nErr := base64.StdEncoding.DecodeString(lanPref.NonceB64)
			if nErr != nil {
				return vault.MigrationPayload{}, nErr
			}
			plain, oErr := s.cfg.Vault.OpenCredential(lanGatewayCredAAD, cBlob, nonce)
			if oErr != nil {
				return vault.MigrationPayload{}, fmt.Errorf("解封局域网共享凭据失败: %w", oErr)
			}
			payload.VaultEntries = append(payload.VaultEntries, vault.MigrationVaultEntry{
				Domain:   vault.MigrationDomainLANGateway,
				KeyID:    lanGatewayCredAAD,
				ValueB64: base64.StdEncoding.EncodeToString(plain),
			})
			vault.WipeBytes(plain)
		}
		strippedLAN := lanPref
		strippedLAN.CipherB64 = ""
		strippedLAN.NonceB64 = ""
		if rawLAN, mErr := json.Marshal(strippedLAN); mErr == nil {
			payload.Prefs[prefGatewayLANState] = string(rawLAN)
		}
	}

	// 5b. 域 9：MCP 服务配置与独立 Bearer 密钥（mcp:auth）
	if mcpEnv, ok := s.loadMCPSettingsEnvelope(ctx); ok {
		if mcpEnv.AuthCipherB64 != "" && mcpEnv.AuthNonceB64 != "" {
			plain, oErr := s.unsealMCPAuthBytes(mcpEnv)
			if oErr != nil {
				return vault.MigrationPayload{}, fmt.Errorf("解封 MCP 接入密钥失败: %w", oErr)
			}
			payload.VaultEntries = append(payload.VaultEntries, vault.MigrationVaultEntry{
				Domain:   vault.MigrationDomainMCP,
				KeyID:    vaultMCPCredAAD,
				ValueB64: base64.StdEncoding.EncodeToString(plain),
			})
			vault.WipeBytes(plain)
		}
		strippedMCP := mcpEnv
		strippedMCP.AuthCipherB64 = ""
		strippedMCP.AuthNonceB64 = ""
		if rawMCP, mErr := json.Marshal(strippedMCP); mErr == nil {
			payload.Prefs[prefMCPSettings] = string(rawMCP)
		}
	}

	// 6. 域 5：已配对设备凭据列表（pair:<peerID>）
	peers := s.loadPairedPeers(ctx)
	if len(peers) > 0 {
		strippedPeers := make([]PairedPeerRecord, 0, len(peers))
		for _, peer := range peers {
			if peer.CipherB64 != "" && peer.NonceB64 != "" {
				cBlob, cErr := base64.StdEncoding.DecodeString(peer.CipherB64)
				if cErr != nil {
					return vault.MigrationPayload{}, cErr
				}
				nonce, nErr := base64.StdEncoding.DecodeString(peer.NonceB64)
				if nErr != nil {
					return vault.MigrationPayload{}, nErr
				}
				plain, oErr := s.cfg.Vault.OpenCredential(pairCredAADPrefix+peer.ID, cBlob, nonce)
				if oErr != nil {
					return vault.MigrationPayload{}, fmt.Errorf("解封配对设备凭据 (%s) 失败: %w", peer.ID, oErr)
				}
				payload.VaultEntries = append(payload.VaultEntries, vault.MigrationVaultEntry{
					Domain:   vault.MigrationDomainPairedPeer,
					KeyID:    pairCredAADPrefix + peer.ID,
					ValueB64: base64.StdEncoding.EncodeToString(plain),
				})
				vault.WipeBytes(plain)
			}
			pCopy := peer
			pCopy.CipherB64 = ""
			pCopy.NonceB64 = ""
			strippedPeers = append(strippedPeers, pCopy)
		}
		if rawPeers, mErr := json.Marshal(strippedPeers); mErr == nil {
			payload.Prefs[prefMobilePairedPeers] = string(rawPeers)
		}
	}

	// 7. 域 6：全局代理设置与可选认证口令（proxy:global）
	if rawProxy, pErr := s.cfg.Store.GetPref(ctx, PrefNetworkProxy); pErr == nil && strings.TrimSpace(rawProxy) != "" {
		var proxyEnv driver.NetworkProxyEnvelope
		if uErr := json.Unmarshal([]byte(rawProxy), &proxyEnv); uErr == nil {
			if proxyEnv.AuthPassCipherB64 != "" && proxyEnv.AuthPassNonceB64 != "" {
				cBlob, cErr := decodeMigrationB64(proxyEnv.AuthPassCipherB64)
				if cErr != nil {
					return vault.MigrationPayload{}, cErr
				}
				nonce, nErr := decodeMigrationB64(proxyEnv.AuthPassNonceB64)
				if nErr != nil {
					return vault.MigrationPayload{}, nErr
				}
				plain, oErr := s.cfg.Vault.OpenCredential(VaultProxyGlobalAAD, cBlob, nonce)
				if oErr != nil {
					return vault.MigrationPayload{}, fmt.Errorf("解封全局代理认证口令失败: %w", oErr)
				}
				payload.VaultEntries = append(payload.VaultEntries, vault.MigrationVaultEntry{
					Domain:   vault.MigrationDomainProxy,
					KeyID:    VaultProxyGlobalAAD,
					ValueB64: base64.StdEncoding.EncodeToString(plain),
				})
				vault.WipeBytes(plain)
			}
			strippedProxy := proxyEnv
			strippedProxy.AuthPassCipherB64 = ""
			strippedProxy.AuthPassNonceB64 = ""
			if rawStripped, mErr := json.Marshal(strippedProxy); mErr == nil {
				payload.Prefs[PrefNetworkProxy] = string(rawStripped)
			}
		}
	}

	// 8. 域 7：应用内自建 OAuth 开放平台凭据（oauth_app:<driver>）
	for _, drvName := range supportedOAuthAppDrivers {
		appEnv, ok := s.loadOAuthAppEnvelope(ctx, drvName)
		if !ok {
			continue
		}
		if appEnv.CipherB64 != "" && appEnv.NonceB64 != "" {
			cBlob, cErr := decodeMigrationB64(appEnv.CipherB64)
			if cErr != nil {
				return vault.MigrationPayload{}, cErr
			}
			nonce, nErr := decodeMigrationB64(appEnv.NonceB64)
			if nErr != nil {
				return vault.MigrationPayload{}, nErr
			}
			aad := VaultOAuthAppAADPrefix + drvName
			plain, oErr := s.cfg.Vault.OpenCredential(aad, cBlob, nonce)
			if oErr != nil {
				return vault.MigrationPayload{}, fmt.Errorf("解封自建 OAuth 凭据 (%s) 失败: %w", drvName, oErr)
			}
			payload.VaultEntries = append(payload.VaultEntries, vault.MigrationVaultEntry{
				Domain:   vault.MigrationDomainOAuthApp,
				KeyID:    aad,
				ValueB64: base64.StdEncoding.EncodeToString(plain),
			})
			vault.WipeBytes(plain)
		}
		strippedApp := appEnv
		strippedApp.CipherB64 = ""
		strippedApp.NonceB64 = ""
		if rawApp, mErr := json.Marshal(strippedApp); mErr == nil {
			payload.Prefs[PrefOAuthAppPrefix+drvName] = string(rawApp)
		}
	}

	// 9. P5 协同设定：多盘合并池、自动化整理规则与双轨回收站元数据（含域 8 encrypted trash 重封）
	unionPools, err := s.cfg.Store.ListUnionPools(ctx)
	if err != nil {
		return vault.MigrationPayload{}, err
	}
	if len(unionPools) > 0 {
		rawPools, pErr := json.Marshal(unionPools)
		if pErr != nil {
			return vault.MigrationPayload{}, pErr
		}
		payload.UnionPoolsJSON = string(rawPools)
	}

	autoRules, err := s.cfg.Store.ListAutoRules(ctx)
	if err != nil {
		return vault.MigrationPayload{}, err
	}
	if len(autoRules) > 0 {
		rawRules, rErr := json.Marshal(autoRules)
		if rErr != nil {
			return vault.MigrationPayload{}, rErr
		}
		payload.AutoRulesJSON = string(rawRules)
	}

	trashItems, err := s.cfg.Store.ListTrashItems(ctx, "")
	if err != nil {
		return vault.MigrationPayload{}, err
	}
	if len(trashItems) > 0 {
		exportedTrash := make([]store.TrashItem, 0, len(trashItems))
		for _, item := range trashItems {
			cp := item
			if item.IsEncrypted && strings.TrimSpace(item.SealedMetaB64) != "" {
				envBytes, dErr := decodeMigrationB64(strings.TrimSpace(item.SealedMetaB64))
				if dErr != nil {
					return vault.MigrationPayload{}, fmt.Errorf("解码加密回收站信封 (%s) 失败: %w", item.ID, dErr)
				}
				var env migrationSealedTrashEnvelope
				if uErr := json.Unmarshal(envBytes, &env); uErr != nil {
					return vault.MigrationPayload{}, fmt.Errorf("解析加密回收站信封 (%s) 失败: %w", item.ID, uErr)
				}
				plain, oErr := s.cfg.Vault.OpenCredential(vfs.TrashVaultAADPrefix+item.ID, env.Cipher, env.Nonce)
				if oErr != nil {
					return vault.MigrationPayload{}, fmt.Errorf("解封加密回收站元数据 (%s) 失败: %w", item.ID, oErr)
				}
				payload.VaultEntries = append(payload.VaultEntries, vault.MigrationVaultEntry{
					Domain:   vault.MigrationDomainTrash,
					KeyID:    item.ID,
					ValueB64: base64.StdEncoding.EncodeToString(plain),
				})
				vault.WipeBytes(plain)
				// 加密回收站条目严禁携带旧设备密文或明文列名出境
				cp.SealedMetaB64 = ""
				cp.DisplayName = ""
				cp.OrigVFSPath = ""
				cp.TrashVFSPath = ""
			}
			exportedTrash = append(exportedTrash, cp)
		}
		rawTrash, tErr := json.Marshal(exportedTrash)
		if tErr != nil {
			return vault.MigrationPayload{}, tErr
		}
		payload.TrashItemsJSON = string(rawTrash)
	}

	// 10. P6 扩展设定：受控双向同步对、Android 自动相册备份策略与 NAS 无头只读外链元数据
	syncPairs, err := s.cfg.Store.ListSyncPairs(ctx)
	if err != nil {
		return vault.MigrationPayload{}, err
	}
	if len(syncPairs) > 0 {
		rawPairs, spErr := json.Marshal(syncPairs)
		if spErr != nil {
			return vault.MigrationPayload{}, spErr
		}
		payload.SyncPairsJSON = string(rawPairs)
	}

	photoCfg, err := s.cfg.Store.GetMobilePhotoBackup(ctx)
	if err != nil {
		if !errors.Is(err, errs.ErrNotFound) {
			return vault.MigrationPayload{}, err
		}
	} else {
		rawPhoto, mpErr := json.Marshal(photoCfg)
		if mpErr != nil {
			return vault.MigrationPayload{}, mpErr
		}
		payload.MobilePhotoBackupJSON = string(rawPhoto)
	}

	consoleShares, err := s.cfg.Store.ListConsoleShareLinks(ctx)
	if err != nil {
		return vault.MigrationPayload{}, err
	}
	if len(consoleShares) > 0 {
		recs := make([]migrationConsoleShareRecord, 0, len(consoleShares))
		for _, cs := range consoleShares {
			recs = append(recs, migrationConsoleShareRecord{
				ID:            cs.ID,
				ShareKeyHash:  cs.ShareKeyHash,
				AccountID:     cs.AccountID,
				VFSPath:       cs.VFSPath,
				Title:         cs.Title,
				IsDir:         cs.IsDir,
				HasPass:       cs.HasPass,
				PassHash:      cs.PassHash,
				ExpiresAt:     cs.ExpiresAt,
				MaxDownloads:  cs.MaxDownloads,
				DownloadCount: cs.DownloadCount,
				Enabled:       cs.Enabled,
				CreatedAt:     cs.CreatedAt,
			})
		}
		rawShares, csErr := json.Marshal(recs)
		if csErr != nil {
			return vault.MigrationPayload{}, csErr
		}
		payload.ConsoleSharesJSON = string(rawShares)
	}

	// 11. 其余非敏运行偏好（限速/仅 Wi-Fi/速率档/删保护/分享策略/开发者模式/P5 媒体与回收站/P6 离线缓存配额）
	scalarPrefKeys := []string{
		xfer.PrefXferSpeedTier,
		xfer.PrefXferLimits,
		xfer.PrefXferWifiOnly,
		PrefDownloadPathSettings,
		PrefWorkspaceDefaultLocation,
		prefVFSAllowDelete,
		prefShareDirectOptIn,
		prefDeveloperMode,
		PrefQuickAccessFavorites,
		prefUpdateCheckConfig,
		store.PrefMediaPrefs,
		store.PrefTrashConfig,
		store.PrefOfflineCacheConfig,
	}
	for _, k := range scalarPrefKeys {
		if val, pErr := s.cfg.Store.GetPref(ctx, k); pErr == nil && val != "" {
			payload.Prefs[k] = val
		}
	}

	return payload, nil
}

func (s *Server) handleMigrationImport(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.Vault == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或凭据保险箱尚未初始化")
		return
	}
	if !s.cfg.Vault.IsUnlocked() {
		writeJSONError(w, http.StatusForbidden, "新设备保险箱尚未解锁，请先初始化/解锁后再导入 .rpbak")
		return
	}

	rawBundle, passphrase, conflictPolicy, parseStatus, parseErr := parseMigrationImportRequest(w, r)
	if parseErr != nil {
		writeJSONError(w, parseStatus, parseErr.Error())
		return
	}
	defer vault.WipeBytes(rawBundle)

	if err := vault.ValidateMigrationPassphrase(passphrase); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	payload, _, err := vault.OpenMigrationBundle(rawBundle, passphrase)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, vault.ErrMigrationDecryptFailed) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	summary, applyStatus, applyErr := s.applyMigrationImport(ctx, payload, conflictPolicy)
	if applyErr != nil {
		writeJSONError(w, applyStatus, applyErr.Error())
		return
	}

	s.RecordAuditEvent("", "vault", "migration_import", "/", 0, nil, fmt.Sprintf("accounts=%d,mounts=%d,backups=%d", summary.AccountsRestored, summary.MountsRestored, summary.BackupsRestored))
	writeJSON(w, http.StatusOK, summary)
}

func parseMigrationImportRequest(w http.ResponseWriter, r *http.Request) (bundle []byte, passphrase, policy string, errStatus int, err error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxMigrationUploadBytes)
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))

	if strings.HasPrefix(ct, "multipart/form-data") {
		if mErr := r.ParseMultipartForm(4 << 20); mErr != nil {
			return nil, "", "", http.StatusBadRequest, fmt.Errorf("解析 .rpbak 上传表单失败: %w", mErr)
		}
		if r.MultipartForm != nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
		}
		passphrase = r.FormValue("passphrase")
		policy = r.FormValue("conflict_policy")
		file, _, fErr := r.FormFile("file")
		if fErr != nil {
			return nil, "", "", http.StatusBadRequest, errors.New("请选择要导入的 .rpbak 文件")
		}
		defer file.Close()
		raw, rErr := io.ReadAll(io.LimitReader(file, maxMigrationUploadBytes))
		if rErr != nil {
			return nil, "", "", http.StatusBadRequest, fmt.Errorf("读取 .rpbak 文件内容失败: %w", rErr)
		}
		bundle = raw
	} else {
		rawBody, rErr := io.ReadAll(io.LimitReader(r.Body, maxMigrationUploadBytes))
		if rErr != nil {
			return nil, "", "", http.StatusBadRequest, errors.New("读取导入请求体失败")
		}
		defer vault.WipeBytes(rawBody)

		var req struct {
			BundleB64      string `json:"bundle_b64"`
			Passphrase     string `json:"passphrase"`
			ConflictPolicy string `json:"conflict_policy"`
		}
		if uErr := json.Unmarshal(rawBody, &req); uErr != nil {
			return nil, "", "", http.StatusBadRequest, errors.New("导入参数 JSON 格式非法")
		}
		raw, dErr := base64.StdEncoding.DecodeString(strings.TrimSpace(req.BundleB64))
		if dErr != nil {
			return nil, "", "", http.StatusBadRequest, errors.New("bundle_b64 Base64 格式非法")
		}
		bundle = raw
		passphrase = req.Passphrase
		policy = req.ConflictPolicy
	}

	policy = strings.ToLower(strings.TrimSpace(policy))
	if policy == "" {
		policy = migrationPolicySkip
	}
	if policy != migrationPolicySkip && policy != migrationPolicyOver {
		return nil, "", "", http.StatusBadRequest, errors.New("conflict_policy 仅支持 skip 或 overwrite")
	}
	return bundle, passphrase, policy, 0, nil
}

type resealedPair struct {
	Cipher []byte
	Nonce  []byte
}

func (s *Server) applyMigrationImport(ctx context.Context, payload vault.MigrationPayload, policy string) (MigrationImportSummaryDTO, int, error) {
	var mounts []store.Mount
	if strings.TrimSpace(payload.MountsJSON) != "" {
		if err := json.Unmarshal([]byte(payload.MountsJSON), &mounts); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("mounts_json 解析失败: %w", err)
		}
	}
	var jobs []store.BackupJob
	if strings.TrimSpace(payload.BackupsJSON) != "" {
		if err := json.Unmarshal([]byte(payload.BackupsJSON), &jobs); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("backups_json 解析失败: %w", err)
		}
	}
	var unionPools []store.UnionPool
	if strings.TrimSpace(payload.UnionPoolsJSON) != "" {
		if err := json.Unmarshal([]byte(payload.UnionPoolsJSON), &unionPools); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("union_pools_json 解析失败: %w", err)
		}
	}
	var autoRules []store.AutoRule
	if strings.TrimSpace(payload.AutoRulesJSON) != "" {
		if err := json.Unmarshal([]byte(payload.AutoRulesJSON), &autoRules); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("auto_rules_json 解析失败: %w", err)
		}
	}
	var trashItems []store.TrashItem
	if strings.TrimSpace(payload.TrashItemsJSON) != "" {
		if err := json.Unmarshal([]byte(payload.TrashItemsJSON), &trashItems); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("trash_items_json 解析失败: %w", err)
		}
	}
	var syncPairs []store.SyncPair
	if strings.TrimSpace(payload.SyncPairsJSON) != "" {
		if err := json.Unmarshal([]byte(payload.SyncPairsJSON), &syncPairs); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("sync_pairs_json 解析失败: %w", err)
		}
	}
	var photoBackupCfg *store.MobilePhotoBackupConfig
	if strings.TrimSpace(payload.MobilePhotoBackupJSON) != "" {
		var parsedPhoto store.MobilePhotoBackupConfig
		if err := json.Unmarshal([]byte(payload.MobilePhotoBackupJSON), &parsedPhoto); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("mobile_photo_backup_json 解析失败: %w", err)
		}
		photoBackupCfg = &parsedPhoto
	}
	var consoleShares []migrationConsoleShareRecord
	if strings.TrimSpace(payload.ConsoleSharesJSON) != "" {
		if err := json.Unmarshal([]byte(payload.ConsoleSharesJSON), &consoleShares); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("console_shares_json 解析失败: %w", err)
		}
	}

	// 阶段 1（无库副作用预校验与新设备 Vault 重封装）：确保全部密文在新设备上成功重封后再写数据库。
	sealedAccounts := make(map[string]resealedPair)
	sealedCrypts := make(map[string]resealedPair)
	sealedPeers := make(map[string]resealedPair)
	sealedOAuthApps := make(map[string]resealedPair)
	sealedTrash := make(map[string]resealedPair)
	var sealedExt *resealedPair
	var sealedLAN *resealedPair
	var sealedProxy *resealedPair
	var sealedMCP *resealedPair
	sealedDomainSet := make(map[string]bool)

	for _, entry := range payload.VaultEntries {
		plain, err := base64.StdEncoding.DecodeString(entry.ValueB64)
		if err != nil {
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("迁移载荷凭据 Base64 损坏 (%s)", entry.Domain)
		}
		var aad string
		var cleanTrashID string
		switch entry.Domain {
		case vault.MigrationDomainAccount:
			aad = entry.KeyID
		case vault.MigrationDomainCrypt:
			aad = "crypt:" + entry.KeyID
		case vault.MigrationDomainExternalRPC:
			aad = vaultExternalRPCAAD
		case vault.MigrationDomainLANGateway:
			aad = lanGatewayCredAAD
		case vault.MigrationDomainPairedPeer:
			if strings.HasPrefix(entry.KeyID, pairCredAADPrefix) {
				aad = entry.KeyID
			} else {
				aad = pairCredAADPrefix + entry.KeyID
			}
		case vault.MigrationDomainProxy:
			aad = VaultProxyGlobalAAD
		case vault.MigrationDomainOAuthApp:
			if strings.HasPrefix(entry.KeyID, VaultOAuthAppAADPrefix) {
				aad = entry.KeyID
			} else {
				aad = VaultOAuthAppAADPrefix + strings.TrimSpace(entry.KeyID)
			}
		case vault.MigrationDomainTrash:
			cleanTrashID = strings.TrimPrefix(strings.TrimSpace(entry.KeyID), vfs.TrashVaultAADPrefix)
			if cleanTrashID == "" {
				vault.WipeBytes(plain)
				return MigrationImportSummaryDTO{}, http.StatusBadRequest, errors.New("迁移载荷 trash 凭据缺少条目 ID")
			}
			aad = vfs.TrashVaultAADPrefix + cleanTrashID
		case vault.MigrationDomainMCP:
			aad = vaultMCPCredAAD
		default:
			vault.WipeBytes(plain)
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("未知凭据域: %s", entry.Domain)
		}

		cBlob, nonce, sErr := s.cfg.Vault.SealCredential(aad, plain)
		vault.WipeBytes(plain)
		if sErr != nil {
			return MigrationImportSummaryDTO{}, http.StatusInternalServerError, fmt.Errorf("使用本机 Vault 重封凭据 (%s) 失败: %w", entry.Domain, sErr)
		}

		sealedDomainSet[entry.Domain] = true
		switch entry.Domain {
		case vault.MigrationDomainAccount:
			sealedAccounts[entry.KeyID] = resealedPair{Cipher: cBlob, Nonce: nonce}
		case vault.MigrationDomainCrypt:
			sealedCrypts[entry.KeyID] = resealedPair{Cipher: cBlob, Nonce: nonce}
		case vault.MigrationDomainExternalRPC:
			sealedExt = &resealedPair{Cipher: cBlob, Nonce: nonce}
		case vault.MigrationDomainLANGateway:
			sealedLAN = &resealedPair{Cipher: cBlob, Nonce: nonce}
		case vault.MigrationDomainPairedPeer:
			sealedPeers[aad] = resealedPair{Cipher: cBlob, Nonce: nonce}
		case vault.MigrationDomainProxy:
			sealedProxy = &resealedPair{Cipher: cBlob, Nonce: nonce}
		case vault.MigrationDomainOAuthApp:
			sealedOAuthApps[aad] = resealedPair{Cipher: cBlob, Nonce: nonce}
		case vault.MigrationDomainTrash:
			sealedTrash[cleanTrashID] = resealedPair{Cipher: cBlob, Nonce: nonce}
		case vault.MigrationDomainMCP:
			sealedMCP = &resealedPair{Cipher: cBlob, Nonce: nonce}
		}
	}

	summary := MigrationImportSummaryDTO{
		ConflictPolicy:     policy,
		VaultDomainsSealed: []string{},
	}

	// 阶段 2：写入账号及域 1 主凭据
	restoredAccounts := make(map[string]bool)
	for _, acc := range payload.Accounts {
		_, getErr := s.cfg.Store.GetAccount(ctx, acc.ID)
		exists := getErr == nil
		if exists && policy == migrationPolicySkip {
			summary.AccountsSkipped++
			restoredAccounts[acc.ID] = true
			continue
		}
		sealed, ok := sealedAccounts[acc.ID]
		if !ok {
			if existingCred, cErr := s.cfg.Store.GetCredential(ctx, acc.ID); cErr == nil {
				sealed = resealedPair{Cipher: existingCred.Cipher, Nonce: existingCred.Nonce}
				ok = true
			}
		}
		if !ok {
			return MigrationImportSummaryDTO{}, http.StatusBadRequest, fmt.Errorf("账号 %s 缺少可重封凭据载荷", acc.ID)
		}
		if err := s.cfg.Store.SaveAccountWithCredential(ctx, store.Account{
			ID:            acc.ID,
			Driver:        acc.Driver,
			Label:         acc.Label,
			Proxy:         acc.Proxy,
			UseOnlineAPI:  acc.UseOnlineAPI,
			ExtraJSON:     acc.ExtraJSON,
			PrimaryDriver: acc.PrimaryDriver,
			BackupDriver:  acc.BackupDriver,
			Status:        "ok",
		}, store.Credential{
			AccountID: acc.ID,
			Cipher:    sealed.Cipher,
			Nonce:     sealed.Nonce,
		}); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
		}
		restoredAccounts[acc.ID] = true
		summary.AccountsRestored++
	}

	// 写入挂载表
	for _, m := range mounts {
		if !restoredAccounts[m.AccountID] {
			if _, err := s.cfg.Store.GetAccount(ctx, m.AccountID); err != nil {
				continue
			}
		}
		_, idErr := s.cfg.Store.GetMount(ctx, m.ID)
		byPath, pathErr := s.cfg.Store.GetMountByPath(ctx, m.VFSPath)
		if (idErr == nil || pathErr == nil) && policy == migrationPolicySkip {
			continue
		}
		if policy == migrationPolicyOver && pathErr == nil && byPath.ID != m.ID {
			_ = s.cfg.Store.DeleteMount(ctx, byPath.ID)
		}
		if err := s.cfg.Store.SaveMount(ctx, m); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
		}
		summary.MountsRestored++
	}

	// 写入备份任务规则
	for _, job := range jobs {
		if _, err := s.cfg.Store.GetAccount(ctx, job.AccountID); err != nil {
			continue
		}
		if strings.EqualFold(job.SourceKind, store.BackupSourceCloud) && strings.TrimSpace(job.SourceAccountID) != "" {
			if _, err := s.cfg.Store.GetAccount(ctx, job.SourceAccountID); err != nil {
				continue
			}
		}
		_, jErr := s.cfg.Store.GetBackupJob(ctx, job.ID)
		if jErr == nil && policy == migrationPolicySkip {
			continue
		}
		if err := s.cfg.Store.SaveBackupJob(ctx, job); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
		}
		summary.BackupsRestored++
	}

	// 写入 P5 多盘合并池（union_pool）
	for _, pool := range unionPools {
		_, pErr := s.cfg.Store.GetUnionPool(ctx, pool.ID)
		exists := pErr == nil
		if exists && policy == migrationPolicySkip {
			continue
		}
		if exists {
			if _, err := s.cfg.Store.UpdateUnionPool(ctx, pool); err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
		} else {
			if _, err := s.cfg.Store.CreateUnionPool(ctx, pool); err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
		}
		summary.UnionPoolsRestored++
	}

	// 写入 P5 自动化整理规则（auto_rule）
	for _, rule := range autoRules {
		if _, err := s.cfg.Store.GetAccount(ctx, rule.TargetAccountID); err != nil {
			continue
		}
		if strings.EqualFold(rule.SourceKind, store.AutoRuleSourceCloud) && strings.TrimSpace(rule.SourceAccountID) != "" {
			if _, err := s.cfg.Store.GetAccount(ctx, rule.SourceAccountID); err != nil {
				continue
			}
		}
		_, rErr := s.cfg.Store.GetAutoRule(ctx, rule.ID)
		exists := rErr == nil
		if exists && policy == migrationPolicySkip {
			continue
		}
		if exists {
			if _, err := s.cfg.Store.UpdateAutoRule(ctx, rule); err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
			if rule.LastRunAt > 0 {
				_ = s.cfg.Store.TouchAutoRuleLastRun(ctx, rule.ID, rule.LastRunAt)
			}
		} else {
			if _, err := s.cfg.Store.CreateAutoRule(ctx, rule); err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
		}
		summary.AutoRulesRestored++
	}

	// 写入 P5 双轨回收站条目（trash_item；加密条目强制回填本机 Vault 重封密文，零明文入库）
	for _, item := range trashItems {
		if _, err := s.cfg.Store.GetAccount(ctx, item.AccountID); err != nil {
			continue
		}
		if item.IsEncrypted {
			sp, ok := sealedTrash[item.ID]
			if !ok {
				continue
			}
			envBytes, mErr := json.Marshal(migrationSealedTrashEnvelope{
				Nonce:  sp.Nonce,
				Cipher: sp.Cipher,
			})
			if mErr != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, mErr
			}
			item.SealedMetaB64 = base64.StdEncoding.EncodeToString(envBytes)
			item.DisplayName = ""
			item.OrigVFSPath = ""
			item.TrashVFSPath = ""
		}
		_, tErr := s.cfg.Store.GetTrashItem(ctx, item.ID)
		exists := tErr == nil
		if exists && policy == migrationPolicySkip {
			continue
		}
		if exists {
			if err := s.cfg.Store.DeleteTrashItem(ctx, item.ID); err != nil && !errors.Is(err, errs.ErrNotFound) {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
		}
		if _, err := s.cfg.Store.InsertTrashItem(ctx, item); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
		}
		summary.TrashItemsRestored++
	}

	// 写入 P6 受控双向同步配置（sync_pair）
	for _, sp := range syncPairs {
		if !restoredAccounts[sp.AccountID] {
			if _, err := s.cfg.Store.GetAccount(ctx, sp.AccountID); err != nil {
				continue
			}
		}
		_, spErr := s.cfg.Store.GetSyncPair(ctx, sp.ID)
		if spErr == nil && policy == migrationPolicySkip {
			continue
		}
		if _, err := s.cfg.Store.SaveSyncPair(ctx, sp); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
		}
		summary.SyncPairsRestored++
	}

	// 写入 P6 Android 自动相册备份配置（mobile_photo_backup）
	if photoBackupCfg != nil && strings.TrimSpace(photoBackupCfg.AccountID) != "" {
		hasAccount := restoredAccounts[photoBackupCfg.AccountID]
		if !hasAccount {
			if _, err := s.cfg.Store.GetAccount(ctx, photoBackupCfg.AccountID); err == nil {
				hasAccount = true
			}
		}
		if hasAccount {
			existingPhoto, mpErr := s.cfg.Store.GetMobilePhotoBackup(ctx)
			if mpErr == nil && policy == migrationPolicySkip {
				// 跳过保留新设备已有相册备份策略
			} else {
				toSave := *photoBackupCfg
				if mpErr == nil && policy == migrationPolicyOver && strings.TrimSpace(existingPhoto.ID) != "" {
					toSave.ID = existingPhoto.ID
				}
				if _, err := s.cfg.Store.SaveMobilePhotoBackup(ctx, toSave); err != nil {
					return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
				}
				summary.MobilePhotoBackupRestored = true
			}
		}
	}

	// 写入 P6 NAS 无头只读外链元数据（console_share_link；仅包含哈希与限权约束）
	for _, rec := range consoleShares {
		if !restoredAccounts[rec.AccountID] {
			if _, err := s.cfg.Store.GetAccount(ctx, rec.AccountID); err != nil {
				continue
			}
		}
		_, idErr := s.cfg.Store.GetConsoleShareLinkByID(ctx, rec.ID)
		byKey, keyErr := s.cfg.Store.GetConsoleShareLinkByKeyHash(ctx, rec.ShareKeyHash)
		if (idErr == nil || keyErr == nil) && policy == migrationPolicySkip {
			continue
		}
		if policy == migrationPolicyOver && keyErr == nil && byKey.ID != rec.ID {
			if err := s.cfg.Store.DeleteConsoleShareLink(ctx, byKey.ID); err != nil && !errors.Is(err, errs.ErrNotFound) {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
		}
		link := store.ConsoleShareLink{
			ID:            rec.ID,
			ShareKeyHash:  rec.ShareKeyHash,
			AccountID:     rec.AccountID,
			VFSPath:       rec.VFSPath,
			Title:         rec.Title,
			IsDir:         rec.IsDir,
			HasPass:       rec.HasPass,
			PassHash:      rec.PassHash,
			ExpiresAt:     rec.ExpiresAt,
			MaxDownloads:  rec.MaxDownloads,
			DownloadCount: rec.DownloadCount,
			Enabled:       rec.Enabled,
			CreatedAt:     rec.CreatedAt,
		}
		if _, err := s.cfg.Store.SaveConsoleShareLink(ctx, link); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
		}
		summary.ConsoleSharesRestored++
	}

	// 写入 prefs 并回填域 2～5 的重封新密文
	prefKeys := make([]string, 0, len(payload.Prefs))
	for k := range payload.Prefs {
		prefKeys = append(prefKeys, k)
	}
	sort.Strings(prefKeys)

	for _, k := range prefKeys {
		rawVal := payload.Prefs[k]
		if policy == migrationPolicySkip {
			if existingVal, pErr := s.cfg.Store.GetPref(ctx, k); pErr == nil && strings.TrimSpace(existingVal) != "" {
				// paired_peer 与快捷收藏列表在 skip 模式下合并去重未冲突的新条目，避免覆盖丢失本地条目。
				if k != prefMobilePairedPeers && k != PrefQuickAccessFavorites {
					continue
				}
			}
		}

		finalVal := rawVal
		switch {
		case strings.HasPrefix(k, prefCryptMountPrefix):
			mountID := strings.TrimPrefix(k, prefCryptMountPrefix)
			var env cryptMountEnvelope
			if uErr := json.Unmarshal([]byte(rawVal), &env); uErr != nil {
				return MigrationImportSummaryDTO{}, http.StatusBadRequest, uErr
			}
			if sp, ok := sealedCrypts[mountID]; ok {
				env.CipherB64 = base64.RawStdEncoding.EncodeToString(sp.Cipher)
				env.NonceB64 = base64.RawStdEncoding.EncodeToString(sp.Nonce)
			}
			b, err := json.Marshal(env)
			if err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
			finalVal = string(b)

		case k == prefExternalBridgeSettings:
			var extEnv externalBridgeEnvelope
			if uErr := json.Unmarshal([]byte(rawVal), &extEnv); uErr != nil {
				return MigrationImportSummaryDTO{}, http.StatusBadRequest, uErr
			}
			if sealedExt != nil {
				extEnv.SecretCipherB64 = base64.RawStdEncoding.EncodeToString(sealedExt.Cipher)
				extEnv.SecretNonceB64 = base64.RawStdEncoding.EncodeToString(sealedExt.Nonce)
			}
			b, err := json.Marshal(extEnv)
			if err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
			finalVal = string(b)

		case k == prefGatewayLANState:
			var lanPref lanGatewayPref
			if uErr := json.Unmarshal([]byte(rawVal), &lanPref); uErr != nil {
				return MigrationImportSummaryDTO{}, http.StatusBadRequest, uErr
			}
			if sealedLAN != nil {
				lanPref.CipherB64 = base64.StdEncoding.EncodeToString(sealedLAN.Cipher)
				lanPref.NonceB64 = base64.StdEncoding.EncodeToString(sealedLAN.Nonce)
			}
			b, err := json.Marshal(lanPref)
			if err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
			finalVal = string(b)

		case k == prefMCPSettings:
			var mcpEnv mcpSettingsEnvelope
			if uErr := json.Unmarshal([]byte(rawVal), &mcpEnv); uErr != nil {
				return MigrationImportSummaryDTO{}, http.StatusBadRequest, uErr
			}
			if sealedMCP != nil {
				mcpEnv.AuthCipherB64 = base64.RawStdEncoding.EncodeToString(sealedMCP.Cipher)
				mcpEnv.AuthNonceB64 = base64.RawStdEncoding.EncodeToString(sealedMCP.Nonce)
			}
			b, err := json.Marshal(mcpEnv)
			if err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
			finalVal = string(b)

		case k == prefMobilePairedPeers:
			var incoming []PairedPeerRecord
			if uErr := json.Unmarshal([]byte(rawVal), &incoming); uErr != nil {
				return MigrationImportSummaryDTO{}, http.StatusBadRequest, uErr
			}
			for i := range incoming {
				if sp, ok := sealedPeers[pairCredAADPrefix+incoming[i].ID]; ok {
					incoming[i].CipherB64 = base64.StdEncoding.EncodeToString(sp.Cipher)
					incoming[i].NonceB64 = base64.StdEncoding.EncodeToString(sp.Nonce)
				}
			}
			if policy == migrationPolicySkip {
				existing := s.loadPairedPeers(ctx)
				seen := make(map[string]bool, len(existing))
				for _, e := range existing {
					seen[e.ID] = true
				}
				merged := append([]PairedPeerRecord(nil), existing...)
				for _, inc := range incoming {
					if !seen[inc.ID] {
						merged = append(merged, inc)
					}
				}
				incoming = merged
			}
			b, err := json.Marshal(incoming)
			if err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
			finalVal = string(b)

		case k == PrefNetworkProxy:
			var proxyEnv driver.NetworkProxyEnvelope
			if uErr := json.Unmarshal([]byte(rawVal), &proxyEnv); uErr != nil {
				return MigrationImportSummaryDTO{}, http.StatusBadRequest, uErr
			}
			if sealedProxy != nil {
				proxyEnv.AuthPassCipherB64 = base64.RawStdEncoding.EncodeToString(sealedProxy.Cipher)
				proxyEnv.AuthPassNonceB64 = base64.RawStdEncoding.EncodeToString(sealedProxy.Nonce)
			}
			b, err := json.Marshal(proxyEnv)
			if err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
			finalVal = string(b)

		case strings.HasPrefix(k, PrefOAuthAppPrefix):
			var appEnv oauthAppPrefEnvelope
			if uErr := json.Unmarshal([]byte(rawVal), &appEnv); uErr != nil {
				return MigrationImportSummaryDTO{}, http.StatusBadRequest, uErr
			}
			drvName := strings.TrimPrefix(k, PrefOAuthAppPrefix)
			sp, ok := sealedOAuthApps[VaultOAuthAppAADPrefix+drvName]
			if !ok && strings.TrimSpace(appEnv.Driver) != "" {
				sp, ok = sealedOAuthApps[VaultOAuthAppAADPrefix+strings.TrimSpace(appEnv.Driver)]
			}
			if ok {
				appEnv.CipherB64 = base64.RawStdEncoding.EncodeToString(sp.Cipher)
				appEnv.NonceB64 = base64.RawStdEncoding.EncodeToString(sp.Nonce)
			}
			b, err := json.Marshal(appEnv)
			if err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
			finalVal = string(b)

		case k == PrefQuickAccessFavorites:
			var incoming []QuickAccessItem
			if uErr := json.Unmarshal([]byte(rawVal), &incoming); uErr != nil {
				return MigrationImportSummaryDTO{}, http.StatusBadRequest, uErr
			}
			merged := make([]QuickAccessItem, 0, maxQuickAccessFavorites)
			seenFav := make(map[string]bool, maxQuickAccessFavorites)
			appendFav := func(item QuickAccessItem) {
				if len(merged) >= maxQuickAccessFavorites {
					return
				}
				cleanDrive := strings.TrimSpace(item.DriveID)
				cleanPath := normalizeBrowserVFSPath(item.Path)
				if cleanDrive == "" {
					return
				}
				key := cleanDrive + "\n" + cleanPath
				if seenFav[key] {
					return
				}
				seenFav[key] = true
				item.DriveID = cleanDrive
				item.Path = cleanPath
				merged = append(merged, item)
			}
			if policy == migrationPolicySkip {
				if existing, lErr := s.loadQuickAccessList(ctx, PrefQuickAccessFavorites); lErr == nil {
					for _, ex := range existing {
						appendFav(ex)
					}
				}
			}
			for _, inc := range incoming {
				appendFav(inc)
			}
			b, err := json.Marshal(merged)
			if err != nil {
				return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
			}
			finalVal = string(b)
		}

		if err := s.cfg.Store.SetPref(ctx, k, finalVal); err != nil {
			return MigrationImportSummaryDTO{}, http.StatusInternalServerError, err
		}
		summary.PrefsRestored++
	}

	// 若运行时传输引擎已挂载，按新落库偏好实时同步全局限速与仅 Wi-Fi 护栏。
	if s.cfg.Xfer != nil {
		if rawLim, err := s.cfg.Store.GetPref(ctx, xfer.PrefXferLimits); err == nil && strings.TrimSpace(rawLim) != "" {
			var lim struct {
				GlobalUploadBPS   int64 `json:"global_upload_bps"`
				GlobalDownloadBPS int64 `json:"global_download_bps"`
			}
			if json.Unmarshal([]byte(rawLim), &lim) == nil {
				_ = s.cfg.Xfer.SetGlobalRateLimits(ctx, lim.GlobalUploadBPS, lim.GlobalDownloadBPS)
			}
		}
		if rawWifi, err := s.cfg.Store.GetPref(ctx, xfer.PrefXferWifiOnly); err == nil {
			trimmed := strings.TrimSpace(rawWifi)
			_ = s.cfg.Xfer.SetWifiOnly(ctx, trimmed == "1" || strings.EqualFold(trimmed, "true"))
		}
	}
	if s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.RefreshProxyRouting(ctx)
	}
	s.applyMCPStateFromStore(ctx)

	domains := make([]string, 0, len(sealedDomainSet))
	for d := range sealedDomainSet {
		domains = append(domains, d)
	}
	sort.Strings(domains)
	summary.VaultDomainsSealed = domains
	return summary, http.StatusOK, nil
}
