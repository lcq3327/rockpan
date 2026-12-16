package vfs

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	stdpath "path"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
)

const (
	// TrashDirName 为全 13 盘通用软删除隐藏目录名（Track A）。
	TrashDirName = ".rockpan_trash"
	// DefaultTrashRetentionDays 为回收站条目默认保留天数。
	DefaultTrashRetentionDays = 30
	// TrashVaultAADPrefix 为加密区回收站元数据在 Vault 中的 AAD 域前缀（D-020）。
	TrashVaultAADPrefix = "trash:"

	nativeTrashIDPrefix      = "native:"
	trashRedactedDisplayName = "已加密项目（需解锁保险箱查看）"
)

// TrashConfig 保存双轨回收站开关与保留天数策略。
type TrashConfig struct {
	Enabled       bool `json:"enabled"`
	RetentionDays int  `json:"retention_days"`
}

// DefaultTrashConfig 返回默认启用的回收站配置（30 天保留）。
func DefaultTrashConfig() TrashConfig {
	return TrashConfig{
		Enabled:       true,
		RetentionDays: DefaultTrashRetentionDays,
	}
}

// LoadTrashConfig 从持久化 prefs 读取回收站配置；缺省或解析失败时回退默认值。
func LoadTrashConfig(ctx context.Context, st *store.Store) TrashConfig {
	cfg := DefaultTrashConfig()
	if st == nil {
		return cfg
	}
	raw, err := st.GetPref(ctx, store.PrefTrashConfig)
	if err != nil || strings.TrimSpace(raw) == "" {
		return cfg
	}
	var parsed TrashConfig
	if json.Unmarshal([]byte(raw), &parsed) != nil {
		return cfg
	}
	if parsed.RetentionDays <= 0 {
		parsed.RetentionDays = DefaultTrashRetentionDays
	}
	return parsed
}

// SaveTrashConfig 校验并持久化回收站配置。
func SaveTrashConfig(ctx context.Context, st *store.Store, cfg TrashConfig) (TrashConfig, error) {
	if cfg.RetentionDays <= 0 {
		cfg.RetentionDays = DefaultTrashRetentionDays
	}
	if st == nil {
		return cfg, nil
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return TrashConfig{}, err
	}
	if err := st.SetPref(ctx, store.PrefTrashConfig, string(raw)); err != nil {
		return TrashConfig{}, err
	}
	return cfg, nil
}

// TrashItemView 表示双轨回收站条目的内存视图（加密条目在 Vault 解锁时仅在内存解封还原明文）。
type TrashItemView struct {
	store.TrashItem
	Locked bool `json:"locked"`
}

// TrashManager 协调轨道 A（同盘 .rockpan_trash 软删除 + Crypt 零明文封存）与轨道 B（可选 driver.TrashBin）。
type TrashManager struct {
	VFS   *VFS
	Store *store.Store
	Vault *vault.Vault
	Now   func() time.Time
}

type sealedTrashMeta struct {
	DisplayName  string `json:"display_name"`
	OrigVFSPath  string `json:"orig_vfs_path"`
	TrashVFSPath string `json:"trash_vfs_path"`
}

type sealedTrashEnvelope struct {
	Nonce  []byte `json:"nonce"`
	Cipher []byte `json:"cipher"`
}

func (m *TrashManager) now() time.Time {
	if m != nil && m.Now != nil {
		return m.Now()
	}
	if m != nil && m.VFS != nil && m.VFS.nowFn != nil {
		return m.VFS.nowFn()
	}
	return time.Now()
}

func newTrashItemID() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "tr-" + hex.EncodeToString(b[:]), nil
}

func encodeNativeTrashID(accountID, nativeID string) string {
	return nativeTrashIDPrefix + url.PathEscape(accountID) + ":" + nativeID
}

func decodeNativeTrashID(itemID string) (accountID, nativeID string, ok bool) {
	if !strings.HasPrefix(itemID, nativeTrashIDPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(itemID, nativeTrashIDPrefix)
	encAcc, natID, found := strings.Cut(rest, ":")
	if !found || encAcc == "" || natID == "" {
		return "", "", false
	}
	acc, err := url.PathUnescape(encAcc)
	if err != nil || acc == "" {
		return "", "", false
	}
	return acc, natID, true
}

func isInsideTrashVFSPath(cleanP string) bool {
	trimmed := strings.TrimPrefix(cleanP, "/")
	if trimmed == "" {
		return false
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == TrashDirName {
			return true
		}
	}
	return false
}

func resolveTrashRootVFS(binding MountBinding, isEncrypted bool) string {
	mountRoot := binding.Mount.VFSPath
	if !isEncrypted {
		return stdpath.Join(mountRoot, TrashDirName)
	}
	cd, ok := binding.Driver.(*CryptDriver)
	if !ok || cd == nil || cd.ScopePrefix() == "" {
		return stdpath.Join(mountRoot, TrashDirName)
	}
	scopeCloud := cd.ScopePrefix()
	rootPrefix := strings.TrimSpace(binding.Mount.RootID)
	scopeRel := strings.TrimPrefix(scopeCloud, "/")
	if strings.HasPrefix(rootPrefix, "/") && rootPrefix != "/" {
		cleanRoot := stdpath.Clean(rootPrefix)
		if scopeCloud == cleanRoot {
			scopeRel = ""
		} else if strings.HasPrefix(scopeCloud, cleanRoot+"/") {
			scopeRel = strings.TrimPrefix(scopeCloud, cleanRoot+"/")
		}
	}
	if scopeRel == "" {
		return stdpath.Join(mountRoot, TrashDirName)
	}
	segs := strings.Split(scopeRel, "/")
	for i, seg := range segs {
		segs[i] = ToWindowsName(seg)
	}
	scopeVFS := stdpath.Join(mountRoot, stdpath.Join(segs...))
	return stdpath.Join(scopeVFS, TrashDirName)
}

func (m *TrashManager) sealMeta(itemID string, meta sealedTrashMeta) (string, error) {
	if m.Vault == nil || !m.Vault.IsUnlocked() {
		return "", errs.WrapWithDetail(errs.ErrPermission, "vfs", "trash_seal", "vault_locked", "保险箱处于锁定状态，无法封存加密回收站元数据", vault.ErrVaultLocked)
	}
	plainJSON, err := json.Marshal(meta)
	if err != nil {
		return "", err
	}
	defer vault.WipeBytes(plainJSON)

	cipherBlob, nonce, err := m.Vault.SealCredential(TrashVaultAADPrefix+itemID, plainJSON)
	vault.WipeBytes(plainJSON)
	if err != nil {
		return "", err
	}
	envBytes, err := json.Marshal(sealedTrashEnvelope{
		Nonce:  nonce,
		Cipher: cipherBlob,
	})
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(envBytes), nil
}

func (m *TrashManager) openMeta(itemID, sealedMetaB64 string) (sealedTrashMeta, error) {
	if m.Vault == nil || !m.Vault.IsUnlocked() {
		return sealedTrashMeta{}, vault.ErrVaultLocked
	}
	envBytes, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(strings.TrimSpace(sealedMetaB64), "="))
	if err != nil {
		envBytes, err = base64.StdEncoding.DecodeString(strings.TrimSpace(sealedMetaB64))
		if err != nil {
			return sealedTrashMeta{}, err
		}
	}
	var env sealedTrashEnvelope
	if err := json.Unmarshal(envBytes, &env); err != nil {
		return sealedTrashMeta{}, err
	}
	plainJSON, err := m.Vault.OpenCredential(TrashVaultAADPrefix+itemID, env.Cipher, env.Nonce)
	if err != nil {
		return sealedTrashMeta{}, err
	}
	defer vault.WipeBytes(plainJSON)

	var meta sealedTrashMeta
	if err := json.Unmarshal(plainJSON, &meta); err != nil {
		return sealedTrashMeta{}, err
	}
	return meta, nil
}

func (m *TrashManager) ensureTrashDir(ctx context.Context, trashRootVFS string) error {
	if err := m.VFS.MakeDir(ctx, trashRootVFS); err != nil && !errors.Is(err, errs.ErrAlreadyExists) {
		if stEnt, stErr := m.VFS.Stat(ctx, trashRootVFS); stErr == nil && stEnt.IsDir {
			return nil
		}
		return err
	}
	return nil
}

func ensureVFSParentDirChain(ctx context.Context, v *VFS, mountRoot, targetDirVFS string) error {
	cleanTarget := cleanVFSPath(targetDirVFS)
	if cleanTarget == "/" || cleanTarget == mountRoot {
		return nil
	}
	rel := strings.TrimPrefix(cleanTarget, mountRoot)
	rel = strings.TrimPrefix(rel, "/")
	if rel == "" {
		return nil
	}
	cur := mountRoot
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" {
			continue
		}
		cur = stdpath.Join(cur, seg)
		ent, err := v.Stat(ctx, cur)
		if err == nil {
			if !ent.IsDir {
				return errs.WrapWithDetail(errs.ErrNotDir, "vfs", "trash_restore", "parent_is_file", "原路径父目录已被同名文件占用", nil)
			}
			continue
		}
		if !errors.Is(err, errs.ErrNotFound) {
			return err
		}
		if mkErr := v.MakeDir(ctx, cur); mkErr != nil && !errors.Is(mkErr, errs.ErrAlreadyExists) {
			return mkErr
		}
	}
	return nil
}

// SoftDelete 执行轨道 A（同盘 .rockpan_trash）原子软删除；
// 处于 Crypt 加密边界内的条目保留在加密作用域子目录，并将路径与文件名经 Vault 封存、明文列严格置空（D-020）。
func (m *TrashManager) SoftDelete(ctx context.Context, vfsPath string, retentionDays int) (TrashItemView, error) {
	if m == nil || m.VFS == nil || m.Store == nil {
		return TrashItemView{}, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "soft_delete", "manager_unready", "回收站服务尚未初始化", nil)
	}
	cleanP := cleanVFSPath(vfsPath)
	if cleanP == "/" {
		return TrashItemView{}, errs.WrapWithDetail(errs.ErrPermission, "vfs", "soft_delete", "root_forbidden", "不能删除虚拟根目录", nil)
	}
	if isInsideTrashVFSPath(cleanP) {
		return TrashItemView{}, errs.WrapWithDetail(errs.ErrPermission, "vfs", "soft_delete", "already_in_trash", "已在回收站中的条目请使用彻底清空", nil)
	}

	binding, cloudPath, err := m.VFS.Resolve(cleanP)
	if err != nil {
		return TrashItemView{}, err
	}
	if cleanP == binding.Mount.VFSPath {
		return TrashItemView{}, errs.WrapWithDetail(errs.ErrPermission, "vfs", "soft_delete", "mount_root_forbidden", "不能删除顶层网盘挂载点", nil)
	}
	if binding.Mount.ReadOnly {
		return TrashItemView{}, errs.WrapWithDetail(errs.ErrPermission, binding.Driver.DriverName(), "soft_delete", "read_only_mount", "该网盘挂载点为只读模式，禁止删除", nil)
	}
	if cd, ok := binding.Driver.(*CryptDriver); ok && cd != nil && cd.ScopePrefix() != "" {
		if cd.isScopeRoot(cloudPath) || cd.isScopeAncestor(cloudPath) {
			return TrashItemView{}, errs.WrapWithDetail(errs.ErrPermission, cd.DriverName(), "soft_delete", "crypt_scope_protected", "不能软删除私密保险箱根目录", nil)
		}
	}

	ent, err := m.VFS.Stat(ctx, cleanP)
	if err != nil {
		return TrashItemView{}, err
	}

	isEncrypted := m.VFS.IsEncryptedPath(cleanP)
	if isEncrypted && (m.Vault == nil || !m.Vault.IsUnlocked()) {
		return TrashItemView{}, errs.WrapWithDetail(errs.ErrPermission, "vfs", "soft_delete", "vault_locked", "保险箱处于锁定状态，请先解锁后再操作加密区回收站", vault.ErrVaultLocked)
	}

	trashID, err := newTrashItemID()
	if err != nil {
		return TrashItemView{}, err
	}

	displayName := strings.TrimSpace(ent.Name)
	if displayName == "" {
		displayName = stdpath.Base(cleanP)
	}
	leaf := stdpath.Base(cleanP)
	trashRootVFS := resolveTrashRootVFS(binding, isEncrypted)
	if err := m.ensureTrashDir(ctx, trashRootVFS); err != nil {
		return TrashItemView{}, err
	}
	trashTargetVFS := stdpath.Join(trashRootVFS, trashID+"__"+leaf)

	if err := m.VFS.MoveOrRename(ctx, cleanP, trashTargetVFS); err != nil {
		return TrashItemView{}, err
	}

	if retentionDays <= 0 {
		retentionDays = DefaultTrashRetentionDays
	}
	nowTime := m.now()
	deletedAt := nowTime.Unix()
	expiresAt := nowTime.Add(time.Duration(retentionDays) * 24 * time.Hour).Unix()

	dbItem := store.TrashItem{
		ID:          trashID,
		AccountID:   binding.Mount.AccountID,
		Track:       store.TrashTrackVFSSoft,
		IsEncrypted: isEncrypted,
		SizeBytes:   ent.Size,
		IsDir:       ent.IsDir,
		DeletedAt:   deletedAt,
		ExpiresAt:   expiresAt,
	}

	if isEncrypted {
		sealed, sealErr := m.sealMeta(trashID, sealedTrashMeta{
			DisplayName:  displayName,
			OrigVFSPath:  cleanP,
			TrashVFSPath: trashTargetVFS,
		})
		if sealErr != nil {
			_ = m.VFS.MoveOrRename(ctx, trashTargetVFS, cleanP)
			return TrashItemView{}, sealErr
		}
		dbItem.SealedMetaB64 = sealed
		// D-020 零明文落盘：明确清空全部明文名称与路径列
		dbItem.DisplayName = ""
		dbItem.OrigVFSPath = ""
		dbItem.TrashVFSPath = ""
	} else {
		dbItem.DisplayName = displayName
		dbItem.OrigVFSPath = cleanP
		dbItem.TrashVFSPath = trashTargetVFS
	}

	saved, err := m.Store.InsertTrashItem(ctx, dbItem)
	if err != nil {
		_ = m.VFS.MoveOrRename(ctx, trashTargetVFS, cleanP)
		return TrashItemView{}, err
	}

	if isEncrypted {
		_, _ = m.VFS.PurgeEncryptedIndex(ctx, m.Store)
	} else {
		_, _ = m.Store.DeleteFileIndexByPrefix(ctx, cleanP)
	}

	return TrashItemView{
		TrashItem: store.TrashItem{
			ID:           saved.ID,
			AccountID:    saved.AccountID,
			Track:        saved.Track,
			IsEncrypted:  saved.IsEncrypted,
			DisplayName:  displayName,
			OrigVFSPath:  cleanP,
			TrashVFSPath: trashTargetVFS,
			SizeBytes:    saved.SizeBytes,
			IsDir:        saved.IsDir,
			DeletedAt:    saved.DeletedAt,
			ExpiresAt:    saved.ExpiresAt,
		},
		Locked: false,
	}, nil
}

// ListAll 聚合轨道 A（SQLite 软删除元数据，加密条目按保险箱状态内存解封或脱敏）与轨道 B（支持 driver.TrashBin 的实时条目）。
func (m *TrashManager) ListAll(ctx context.Context, accountID string) ([]TrashItemView, error) {
	if m == nil || m.Store == nil {
		return nil, errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "trash_list", "store_unready", "回收站存储尚未初始化", nil)
	}

	dbItems, err := m.Store.ListTrashItems(ctx, accountID)
	if err != nil {
		return nil, err
	}

	views := make([]TrashItemView, 0, len(dbItems))
	seenNative := make(map[string]struct{})
	for _, it := range dbItems {
		view := TrashItemView{TrashItem: it}
		if it.Track == store.TrashTrackDriverNative && it.TrashVFSPath != "" {
			seenNative[it.AccountID+"\x00"+it.TrashVFSPath] = struct{}{}
		}
		if it.IsEncrypted {
			meta, openErr := m.openMeta(it.ID, it.SealedMetaB64)
			if openErr != nil {
				view.Locked = true
				view.DisplayName = trashRedactedDisplayName
				view.OrigVFSPath = ""
				view.TrashVFSPath = ""
			} else {
				view.Locked = false
				view.DisplayName = meta.DisplayName
				view.OrigVFSPath = meta.OrigVFSPath
				view.TrashVFSPath = meta.TrashVFSPath
			}
			view.SealedMetaB64 = ""
		}
		views = append(views, view)
	}

	if m.VFS != nil {
		filterAcc := strings.TrimSpace(accountID)
		for _, b := range m.VFS.ListMounts() {
			if filterAcc != "" && b.Mount.AccountID != filterAcc {
				continue
			}
			tb, ok := UnwrapDriver(b.Driver).(driver.TrashBin)
			if !ok || tb == nil {
				continue
			}
			nativeEntries, nErr := tb.ListTrash(ctx)
			if nErr != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
			for _, ent := range nativeEntries {
				key := b.Mount.AccountID + "\x00" + ent.ID
				if _, exists := seenNative[key]; exists {
					continue
				}
				seenNative[key] = struct{}{}

				origVFS := ""
				if trimmedOrig := strings.TrimSpace(ent.OrigPath); trimmedOrig != "" {
					cleanOrig := cleanVFSPath(trimmedOrig)
					if cleanOrig == b.Mount.VFSPath || strings.HasPrefix(cleanOrig, b.Mount.VFSPath+"/") {
						origVFS = cleanOrig
					} else {
						origVFS = stdpath.Join(b.Mount.VFSPath, strings.TrimPrefix(cleanOrig, "/"))
					}
				}
				var delAt, expAt int64
				if !ent.DeletedAt.IsZero() {
					delAt = ent.DeletedAt.Unix()
				}
				if !ent.ExpiresAt.IsZero() {
					expAt = ent.ExpiresAt.Unix()
				}
				views = append(views, TrashItemView{
					TrashItem: store.TrashItem{
						ID:           encodeNativeTrashID(b.Mount.AccountID, ent.ID),
						AccountID:    b.Mount.AccountID,
						Track:        store.TrashTrackDriverNative,
						IsEncrypted:  false,
						DisplayName:  ent.Name,
						OrigVFSPath:  origVFS,
						TrashVFSPath: ent.ID,
						SizeBytes:    ent.Size,
						IsDir:        ent.IsDir,
						DeletedAt:    delAt,
						ExpiresAt:    expAt,
					},
					Locked: false,
				})
			}
		}
	}

	sort.Slice(views, func(i, j int) bool {
		if views[i].DeletedAt != views[j].DeletedAt {
			return views[i].DeletedAt > views[j].DeletedAt
		}
		return views[i].ID < views[j].ID
	})
	return views, nil
}

func (m *TrashManager) findTrashBinForAccount(accountID string) (driver.TrashBin, string, error) {
	if m.VFS == nil {
		return nil, "", errs.Wrap(errs.ErrNotFound, "vfs", "trash_bin", nil)
	}
	cleanAcc := strings.TrimSpace(accountID)
	for _, b := range m.VFS.ListMounts() {
		if b.Mount.AccountID != cleanAcc {
			continue
		}
		if tb, ok := UnwrapDriver(b.Driver).(driver.TrashBin); ok && tb != nil {
			return tb, b.Mount.VFSPath, nil
		}
	}
	return nil, "", errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "trash_bin", "native_trash_unsupported", "该网盘未启用或不支持原生回收站接口", nil)
}

func (m *TrashManager) resolveItemPaths(item store.TrashItem, op string) (origPath, trashPath string, err error) {
	if !item.IsEncrypted {
		return item.OrigVFSPath, item.TrashVFSPath, nil
	}
	if m.Vault == nil || !m.Vault.IsUnlocked() {
		return "", "", errs.WrapWithDetail(errs.ErrPermission, "vfs", op, "vault_locked", "保险箱处于锁定状态，请先解锁后再操作加密回收站条目", vault.ErrVaultLocked)
	}
	meta, openErr := m.openMeta(item.ID, item.SealedMetaB64)
	if openErr != nil {
		return "", "", errs.WrapWithDetail(errs.ErrPermission, "vfs", op, "unseal_failed", "解封加密回收站元数据失败", openErr)
	}
	return meta.OrigVFSPath, meta.TrashVFSPath, nil
}

// Restore 将指定回收站条目原位还原（轨道 A 自动建父目录并处理同名冲突，轨道 B 透传 driver.TrashBin.RestoreTrash）。
func (m *TrashManager) Restore(ctx context.Context, itemID, onConflict string) (string, error) {
	if m == nil || m.VFS == nil || m.Store == nil {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "trash_restore", "manager_unready", "回收站服务尚未初始化", nil)
	}
	cleanID := strings.TrimSpace(itemID)
	if cleanID == "" {
		return "", errs.Wrap(errs.ErrNotFound, "vfs", "trash_restore", nil)
	}

	item, err := m.Store.GetTrashItem(ctx, cleanID)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			if accID, nativeID, ok := decodeNativeTrashID(cleanID); ok {
				tb, mountPath, tbErr := m.findTrashBinForAccount(accID)
				if tbErr != nil {
					return "", tbErr
				}
				if rErr := tb.RestoreTrash(ctx, nativeID); rErr != nil {
					return "", rErr
				}
				m.VFS.InvalidatePath(mountPath)
				return mountPath, nil
			}
		}
		return "", err
	}

	if item.Track == store.TrashTrackDriverNative {
		tb, mountPath, tbErr := m.findTrashBinForAccount(item.AccountID)
		if tbErr != nil {
			return "", tbErr
		}
		if rErr := tb.RestoreTrash(ctx, item.TrashVFSPath); rErr != nil {
			return "", rErr
		}
		m.VFS.InvalidatePath(mountPath)
		if dErr := m.Store.DeleteTrashItem(ctx, item.ID); dErr != nil {
			return "", dErr
		}
		if item.OrigVFSPath != "" {
			return item.OrigVFSPath, nil
		}
		return mountPath, nil
	}

	policy, polErr := NormalizeConflictPolicy(onConflict, ConflictRename)
	if polErr != nil {
		return "", errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "trash_restore", "invalid_policy", polErr.Error(), polErr)
	}

	origVFSPath, trashVFSPath, resErr := m.resolveItemPaths(item, "trash_restore")
	if resErr != nil {
		return "", resErr
	}
	cleanOrig := cleanVFSPath(origVFSPath)
	binding, _, err := m.VFS.Resolve(cleanOrig)
	if err != nil {
		return "", err
	}
	if binding.Mount.ReadOnly {
		return "", errs.WrapWithDetail(errs.ErrPermission, binding.Driver.DriverName(), "trash_restore", "read_only_mount", "目标挂载点为只读模式，禁止还原", nil)
	}

	origParent := stdpath.Dir(cleanOrig)
	if err := ensureVFSParentDirChain(ctx, m.VFS, binding.Mount.VFSPath, origParent); err != nil {
		return "", err
	}

	_, finalOrigPath, skip, _, cErr := m.VFS.ResolveConflict(ctx, origParent, stdpath.Base(cleanOrig), policy)
	if cErr != nil {
		return "", cErr
	}
	if skip {
		return "", nil
	}

	if err := m.VFS.MoveOrRename(ctx, trashVFSPath, finalOrigPath); err != nil {
		return "", err
	}
	if err := m.Store.DeleteTrashItem(ctx, item.ID); err != nil {
		return "", err
	}
	return finalOrigPath, nil
}

// Purge 彻底删除指定回收站条目（物理清除远端文件并移除数据库元数据）。
func (m *TrashManager) Purge(ctx context.Context, itemID string) error {
	if m == nil || m.VFS == nil || m.Store == nil {
		return errs.WrapWithDetail(errs.ErrNotSupported, "vfs", "trash_purge", "manager_unready", "回收站服务尚未初始化", nil)
	}
	cleanID := strings.TrimSpace(itemID)
	if cleanID == "" {
		return errs.Wrap(errs.ErrNotFound, "vfs", "trash_purge", nil)
	}

	item, err := m.Store.GetTrashItem(ctx, cleanID)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			if accID, nativeID, ok := decodeNativeTrashID(cleanID); ok {
				tb, mountPath, tbErr := m.findTrashBinForAccount(accID)
				if tbErr != nil {
					return tbErr
				}
				if pErr := tb.PurgeTrash(ctx, nativeID); pErr != nil {
					return pErr
				}
				m.VFS.InvalidatePath(mountPath)
				return nil
			}
		}
		return err
	}

	if item.Track == store.TrashTrackDriverNative {
		tb, mountPath, tbErr := m.findTrashBinForAccount(item.AccountID)
		if tbErr != nil {
			return tbErr
		}
		if pErr := tb.PurgeTrash(ctx, item.TrashVFSPath); pErr != nil && !errors.Is(pErr, errs.ErrNotFound) {
			return pErr
		}
		m.VFS.InvalidatePath(mountPath)
		return m.Store.DeleteTrashItem(ctx, item.ID)
	}

	_, trashVFSPath, resErr := m.resolveItemPaths(item, "trash_purge")
	if resErr != nil {
		return resErr
	}
	if _, _, mountErr := m.VFS.Resolve(trashVFSPath); mountErr != nil {
		return mountErr
	}
	if rmErr := m.VFS.Remove(ctx, trashVFSPath); rmErr != nil && !errors.Is(rmErr, errs.ErrNotFound) {
		return rmErr
	}
	return m.Store.DeleteTrashItem(ctx, item.ID)
}

// PurgeExpired 清理全部已过期的轨道 A 回收站条目；保险箱锁定或挂载未激活的条目安全跳过。
func (m *TrashManager) PurgeExpired(ctx context.Context, now time.Time) (int, error) {
	if m == nil || m.VFS == nil || m.Store == nil {
		return 0, nil
	}
	if now.IsZero() {
		now = m.now()
	}
	expired, err := m.Store.ListExpiredTrashItems(ctx, now.Unix())
	if err != nil {
		return 0, err
	}
	purged := 0
	for _, item := range expired {
		if ctx.Err() != nil {
			return purged, ctx.Err()
		}
		if item.IsEncrypted && (m.Vault == nil || !m.Vault.IsUnlocked()) {
			continue
		}
		if item.Track == store.TrashTrackVFSSoft {
			_, trashPath, resErr := m.resolveItemPaths(item, "trash_purge_expired")
			if resErr != nil {
				continue
			}
			if _, _, mountErr := m.VFS.Resolve(trashPath); mountErr != nil {
				continue
			}
		}
		if pErr := m.Purge(ctx, item.ID); pErr == nil {
			purged++
		}
	}
	return purged, nil
}
