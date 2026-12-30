package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	stdpath "path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/gw"
	"github.com/lcq3327/rockpan/core/platform"
	"github.com/lcq3327/rockpan/core/share"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	driveUploadConcurrencyPerDrive = 4
	previewMaxImageBytes           = 10 * 1024 * 1024 // 10 MiB
	previewMaxTextBytes            = 512 * 1024       // 512 KiB
	previewMaxPDFBytes             = 25 * 1024 * 1024 // 25 MiB
	previewCopyBufBytes            = 32 * 1024
	uploadCopyBufBytes             = 256 * 1024
)

// DriveQuotaDTO 描述单盘空间容量（单位字节）。
type DriveQuotaDTO struct {
	Total int64 `json:"total"`
	Used  int64 `json:"used"`
}

// DriveCryptDTO 描述单盘「私密保险箱」加密配置与作用域（绝不包含明文口令或密文信封）。
type DriveCryptDTO struct {
	Enabled       bool   `json:"enabled"`
	EncryptNames  bool   `json:"encrypt_names"`
	ScopePrefix   string `json:"scope_prefix"`
	HasPassphrase bool   `json:"has_passphrase"`
}

// DriveProbeDTO 描述单盘最近一次后台探针健康摘要与凭据到期预警。
type DriveProbeDTO struct {
	LastProbeTS         int64              `json:"last_probe_ts"`
	LastOK              bool               `json:"last_ok"`
	LastLatencyMs       int64              `json:"last_latency_ms"`
	LastErrCode         string             `json:"last_err_code"`
	AlertActive         bool               `json:"alert_active"`
	BackupActive        bool               `json:"backup_active"`
	CredentialHealth    string             `json:"credential_health,omitempty"`
	CredentialMode      string             `json:"credential_mode,omitempty"`
	CredentialUpdatedAt int64              `json:"credential_updated_at,omitempty"`
	CredentialExpiresAt int64              `json:"credential_expires_at,omitempty"`
	CredentialAgeDays   int                `json:"credential_age_days,omitempty"`
	CredentialWarning   string             `json:"credential_warning,omitempty"`
	Advice              driver.ProbeAdvice `json:"advice"`
}

// MountIssueHintDTO 仅在本机缺 WinFsp 且 WebClient 注册表异常时返回一步式引导，平时为 nil 保持静默。
type MountIssueHintDTO struct {
	NeedFix       bool                     `json:"need_fix"`
	Title         string                   `json:"title"`
	Summary       string                   `json:"summary"`
	FixPowerShell string                   `json:"fix_powershell,omitempty"`
	Items         []platform.PreflightItem `json:"items,omitempty"`
}

// DrivePermissionsDTO 描述单盘运行期操作能力与实时权限约束（前后端按钮禁用/明确原因提示均以本契约为准）。
type DrivePermissionsDTO struct {
	CanMkdir          bool   `json:"can_mkdir"`
	CanCreateFile     bool   `json:"can_create_file"`
	CanRename         bool   `json:"can_rename"`
	CanMove           bool   `json:"can_move"`
	CanCopy           bool   `json:"can_copy"`
	CanDelete         bool   `json:"can_delete"`
	CanUpload         bool   `json:"can_upload"`
	DeleteGateEnabled bool   `json:"delete_gate_enabled"`
	ReadOnlyReason    string `json:"read_only_reason,omitempty"`
}

// DriveEntityDTO 为「一盘一实体」统一前端展示模型（彻底屏蔽 vfs_path 与分离 ID，严禁包含任何凭据）。
type DriveEntityDTO struct {
	ID                string              `json:"id"`
	Name              string              `json:"name"`
	VolumeName        string              `json:"volume_name"`
	Driver            string              `json:"driver"`
	DriverTitle       string              `json:"driver_title"`
	Status            string              `json:"status"`
	StatusMsg         string              `json:"status_msg,omitempty"`
	IsTempShare       bool                `json:"is_temp_share"`
	IsUnionPool       bool                `json:"is_union_pool,omitempty"`
	UnionMemberCount  int                 `json:"union_member_count,omitempty"`
	UnionWritePolicy  string              `json:"union_write_policy,omitempty"`
	UnionReadPolicy   string              `json:"union_read_policy,omitempty"`
	ExpiresAt         int64               `json:"expires_at,omitempty"`
	Letter            string              `json:"letter"`
	Mounted           bool                `json:"mounted"`
	AutoMount         bool                `json:"auto_mount"`
	ReadOnly          bool                `json:"read_only"`
	Profile           string              `json:"profile"`
	LinkMode          string              `json:"link_mode"`
	EffectiveLinkMode string              `json:"effective_link_mode"`
	Proxy             string              `json:"proxy"`
	ProxyMode         string              `json:"proxy_mode"`
	EffectiveProxy    string              `json:"effective_proxy,omitempty"`
	Quota             DriveQuotaDTO       `json:"quota"`
	Crypt             DriveCryptDTO       `json:"crypt"`
	Permissions       DrivePermissionsDTO `json:"permissions"`
	Probe             *DriveProbeDTO      `json:"probe,omitempty"`
	MountIssueHint    *MountIssueHintDTO  `json:"mount_issue_hint,omitempty"`
	UpdatedAt         int64               `json:"updated_at"`
}

// DriveFileEntryDTO 表示单盘文件列表项（路径严格为盘内相对路径，不含内部 vfs_path）。
type DriveFileEntryDTO struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	Size         int64  `json:"size"`
	ModTime      int64  `json:"mod_time"`
	IsDir        bool   `json:"is_dir"`
	Category     string `json:"category"`
	Hash          string `json:"hash,omitempty"`
	InCryptScope  bool   `json:"in_crypt_scope"`
	SourceDriveID string `json:"source_drive_id,omitempty"`
	SourcePath    string `json:"source_path,omitempty"`
	SourceCount   int    `json:"source_count,omitempty"`
}

func (s *Server) routeDrivesAPI(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == "/api/drives" {
		if r.Method == http.MethodGet {
			s.handleListDrives(w, r)
			return
		}
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	if p == "/api/drives/mount-batch" {
		if r.Method == http.MethodPost {
			s.handleBatchMountDrives(w, r)
			return
		}
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	if !strings.HasPrefix(p, "/api/drives/") {
		writeJSONError(w, http.StatusNotFound, "未知网盘接口路径")
		return
	}
	rest := strings.TrimPrefix(p, "/api/drives/")
	parts := strings.Split(rest, "/")
	driveID := strings.TrimSpace(parts[0])
	if driveID == "" || driveID == "." || driveID == ".." {
		writeJSONError(w, http.StatusBadRequest, "非法的网盘标识")
		return
	}
	if len(parts) == 1 {
		if r.Method == http.MethodDelete {
			s.handleDeleteDrive(w, r, driveID)
			return
		}
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	if len(parts) != 2 {
		writeJSONError(w, http.StatusNotFound, "未知网盘子接口路径")
		return
	}

	switch parts[1] {
	case "mount":
		if r.Method == http.MethodPost {
			s.handleMountDrive(w, r, driveID)
			return
		}
	case "settings":
		if r.Method == http.MethodPatch {
			s.handlePatchDriveSettings(w, r, driveID)
			return
		}
	case "files":
		if r.Method == http.MethodGet {
			s.handleListDriveFiles(w, r, driveID)
			return
		}
	case "mkdir":
		if r.Method == http.MethodPost {
			s.handleDriveMkdir(w, r, driveID)
			return
		}
	case "create-file":
		if r.Method == http.MethodPost {
			s.handleDriveCreateFile(w, r, driveID)
			return
		}
	case "write-target":
		if r.Method == http.MethodGet {
			s.handleDriveWriteTarget(w, r, driveID)
			return
		}
	case "upload":
		if r.Method == http.MethodPost {
			s.handleUploadDriveFile(w, r, driveID)
			return
		}
	case "preview":
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			s.handlePreviewDriveFile(w, r, driveID)
			return
		}
	case "stream-url":
		if r.Method == http.MethodGet {
			s.handleDriveStreamURL(w, r, driveID)
			return
		}
	case "subtitles":
		if r.Method == http.MethodGet {
			s.handleListDriveSubtitles(w, r, driveID)
			return
		}
	case "subtitle":
		if r.Method == http.MethodGet {
			s.handleServeDriveSubtitle(w, r, driveID)
			return
		}
	case "save-text":
		if r.Method == http.MethodPost {
			s.handleSaveDriveTextFile(w, r, driveID)
			return
		}
	case "thumb":
		if r.Method == http.MethodGet {
			s.handleDriveThumbnail(w, r, driveID)
			return
		}
	case "stat":
		if r.Method == http.MethodGet {
			s.handleStatDriveEntry(w, r, driveID)
			return
		}
	case "rename-volume":
		if r.Method == http.MethodPost {
			s.handleRenameDriveVolume(w, r, driveID)
			return
		}
	case "heal":
		if r.Method == http.MethodPost {
			s.handleHealDrive(w, r, driveID)
			return
		}
	default:
		writeJSONError(w, http.StatusNotFound, "未知网盘子接口路径")
		return
	}
	writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
}

func (s *Server) resolveDriveTarget(ctx context.Context, driveID string) (*store.Account, *share.TempShareMountMeta, error) {
	if s.cfg.Store == nil {
		return nil, nil, &apiStatusError{http.StatusServiceUnavailable, "存储服务未初始化"}
	}
	if acc, err := s.cfg.Store.GetAccount(ctx, driveID); err == nil {
		return &acc, nil, nil
	} else if !errors.Is(err, errs.ErrNotFound) {
		return nil, nil, err
	}

	tempShares, _ := s.loadAndSweepTempShareMounts(ctx)
	for i := range tempShares {
		if tempShares[i].ID == driveID {
			cp := tempShares[i]
			return nil, &cp, nil
		}
	}

	if m, err := s.cfg.Store.GetMount(ctx, driveID); err == nil {
		if acc, aErr := s.cfg.Store.GetAccount(ctx, m.AccountID); aErr == nil {
			return &acc, nil, nil
		}
	}
	return nil, nil, errs.Wrap(errs.ErrNotFound, "drives", "resolve", nil)
}

func (s *Server) findAccountPrimaryMount(mounts []store.Mount, accountID string) (store.Mount, bool) {
	var matched []store.Mount
	for _, m := range mounts {
		if m.AccountID == accountID {
			matched = append(matched, m)
		}
	}
	if len(matched) == 0 {
		return store.Mount{}, false
	}
	sort.Slice(matched, func(i, j int) bool {
		miMounted, miLetter := s.resolveActiveMountState(matched[i])
		mjMounted, mjLetter := s.resolveActiveMountState(matched[j])
		if miMounted != mjMounted {
			return miMounted
		}
		hasLi := strings.TrimSpace(miLetter) != ""
		hasLj := strings.TrimSpace(mjLetter) != ""
		if hasLi != hasLj {
			return hasLi
		}
		if matched[i].CreatedAt != matched[j].CreatedAt {
			return matched[i].CreatedAt < matched[j].CreatedAt
		}
		return matched[i].ID < matched[j].ID
	})
	return matched[0], true
}

func defaultDriveVFSPath(accountID string) string {
	slug := sanitizeMountSlug(accountID)
	var tail strings.Builder
	for _, ch := range strings.ToLower(strings.TrimSpace(accountID)) {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			tail.WriteRune(ch)
		}
	}
	raw := tail.String()
	if len(raw) > 12 {
		raw = raw[len(raw)-12:]
	}
	if raw == "" {
		raw = slug
	}
	return "/drive-" + raw
}

func (s *Server) ensureDrivePrimaryMount(ctx context.Context, acc store.Account) (store.Mount, error) {
	mounts, err := s.cfg.Store.ListMounts(ctx)
	if err != nil {
		return store.Mount{}, err
	}
	if m, ok := s.findAccountPrimaryMount(mounts, acc.ID); ok {
		return m, nil
	}
	suf, err := randomHex(4)
	if err != nil {
		return store.Mount{}, err
	}
	m := store.Mount{
		ID:         "mnt-" + suf,
		AccountID:  acc.ID,
		VFSPath:    defaultDriveVFSPath(acc.ID),
		Profile:    vfs.ProfileStream,
		LinkMode:   "auto",
		VolumeName: DefaultMountVolumeName(acc.Driver),
		CreatedAt:  time.Now().Unix(),
	}
	if err := s.cfg.Store.SaveMount(ctx, m); err != nil {
		return store.Mount{}, err
	}
	return m, nil
}

func (s *Server) activateVFSOnly(ctx context.Context, m store.Mount) error {
	if s.cfg.Store == nil || s.cfg.DriverMgr == nil || s.cfg.VFS == nil {
		return &apiStatusError{http.StatusServiceUnavailable, "核心驱动或虚拟文件系统尚未就绪"}
	}
	acc, err := s.cfg.Store.GetAccount(ctx, m.AccountID)
	if err != nil {
		return err
	}
	drv, err := s.openAccountWithFallback(ctx, acc)
	if err != nil {
		status := "error"
		if errors.Is(err, errs.ErrNeedRelogin) {
			status = "need_relogin"
		}
		s.statusNotes.Store(acc.ID, err.Error())
		_ = s.cfg.Store.UpdateAccountStatus(ctx, acc.ID, status)
		return err
	}
	s.statusNotes.Delete(acc.ID)
	_ = s.cfg.Store.UpdateAccountStatus(ctx, acc.ID, "ok")

	drv, err = s.maybeWrapCryptDriver(ctx, m.ID, drv)
	if err != nil {
		return err
	}
	return s.cfg.VFS.Mount(m, drv)
}

func (s *Server) ensureDriveVFSBinding(ctx context.Context, driveID string) (binding vfs.MountBinding, isTempShare bool, scopePrefix string, err error) {
	if s.cfg.VFS == nil {
		return vfs.MountBinding{}, false, "", &apiStatusError{http.StatusServiceUnavailable, "虚拟文件系统尚未初始化"}
	}
	acc, tempMeta, err := s.resolveDriveTarget(ctx, driveID)
	if err != nil {
		return vfs.MountBinding{}, false, "", err
	}
	if tempMeta != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			if b.Mount.VFSPath == tempMeta.VFSPath {
				return b, true, "", nil
			}
		}
		// 仅挂载至内存 VFS（若已有盘符不强行重复占盘符）。
		noLetterMeta := *tempMeta
		noLetterMeta.Letter = ""
		if err := s.activateTempShareMount(ctx, noLetterMeta); err != nil {
			return vfs.MountBinding{}, true, "", err
		}
		for _, b := range s.cfg.VFS.ListMounts() {
			if b.Mount.VFSPath == tempMeta.VFSPath {
				return b, true, "", nil
			}
		}
		return vfs.MountBinding{}, true, "", errs.Wrap(errs.ErrNotFound, "drives", "vfs_bind", nil)
	}

	m, err := s.ensureDrivePrimaryMount(ctx, *acc)
	if err != nil {
		return vfs.MountBinding{}, false, "", err
	}
	env, _ := s.loadCryptMountEnvelope(ctx, m.ID)
	if env.Enabled {
		scopePrefix = env.ScopePrefix
	}
	for _, b := range s.cfg.VFS.ListMounts() {
		if b.Mount.VFSPath == m.VFSPath {
			return b, false, scopePrefix, nil
		}
	}
	if err := s.activateVFSOnly(ctx, m); err != nil {
		return vfs.MountBinding{}, false, scopePrefix, err
	}
	for _, b := range s.cfg.VFS.ListMounts() {
		if b.Mount.VFSPath == m.VFSPath {
			return b, false, scopePrefix, nil
		}
	}
	return vfs.MountBinding{}, false, scopePrefix, errs.Wrap(errs.ErrNotFound, "drives", "vfs_bind", nil)
}

// resolveActiveMountState 查询指定挂载在当前运行期（Platform / VFS）的真实激活状态与盘符。
func (s *Server) resolveActiveMountState(m store.Mount) (bool, string) {
	if s.cfg.Platform != nil {
		for _, am := range s.cfg.Platform.ListActiveMounts() {
			if (m.ID != "" && am.MountID == m.ID) ||
				(m.VFSPath != "" && am.VFSPath == m.VFSPath) ||
				(m.Letter != "" && strings.EqualFold(am.Letter, m.Letter)) {
				effLetter := strings.TrimSpace(am.Letter)
				if effLetter == "" {
					effLetter = m.Letter
				}
				return true, effLetter
			}
		}
		return false, m.Letter
	}
	return s.isMountActiveInVFS(m.VFSPath), m.Letter
}

func (s *Server) isDriveMounted(m store.Mount) bool {
	mounted, _ := s.resolveActiveMountState(m)
	return mounted
}

func (s *Server) inspectMountIssueHint(ctx context.Context) *MountIssueHintDTO {
	if s.cfg.Platform == nil {
		return nil
	}
	rep, err := s.cfg.Platform.PreflightCheck(ctx)
	if err != nil {
		return nil
	}
	return buildMountIssueHint(rep)
}

func mergePowerShellFixClauses(rawList []string) string {
	seen := make(map[string]bool)
	clauses := make([]string, 0, len(rawList)+1)
	needsWebClientRestart := false
	hasServiceRestart := false

	const restartClause = "Restart-Service -Name WebClient -Force"

	for _, raw := range rawList {
		for _, part := range strings.Split(raw, ";") {
			c := strings.TrimSpace(part)
			if c == "" {
				continue
			}
			lower := strings.ToLower(c)
			if strings.Contains(lower, "restart-service") && strings.Contains(lower, "webclient") {
				hasServiceRestart = true
				continue
			}
			if strings.Contains(lower, "webclient") || strings.Contains(lower, "mrxdav") {
				needsWebClientRestart = true
			}
			if !seen[lower] {
				seen[lower] = true
				clauses = append(clauses, c)
			}
		}
	}
	if needsWebClientRestart || hasServiceRestart {
		clauses = append(clauses, restartClause)
	}
	return strings.Join(clauses, "; ")
}

func buildMountIssueHint(rep platform.PreflightReport) *MountIssueHintDTO {
	if rep.WinFspInstalled || rep.Ready {
		return nil
	}
	var errItems []platform.PreflightItem
	var cmds []string
	for _, it := range rep.Items {
		if it.Status == platform.StatusErr {
			errItems = append(errItems, it)
			if strings.TrimSpace(it.FixPowerShell) != "" {
				cmds = append(cmds, strings.TrimSpace(it.FixPowerShell))
			}
		}
	}
	return &MountIssueHintDTO{
		NeedFix:       true,
		Title:         "本机盘符挂载环境需要一次性修复",
		Summary:       "未检测到 WinFsp 且系统 WebClient 注册表或服务存在拦截项，请在管理员 PowerShell 运行修复命令或安装 WinFsp 后重试。",
		FixPowerShell: mergePowerShellFixClauses(cmds),
		Items:         errItems,
	}
}

func redactProxyURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return vault.Redact(trimmed)
	}
	return u.Redacted()
}

func (s *Server) buildDriveProbeMap(ctx context.Context) map[string]DriveProbeDTO {
	out := make(map[string]DriveProbeDTO)
	sched := s.probeSched
	if sched == nil && s.cfg.Store != nil {
		sched = driver.NewProbeScheduler(driver.ProbeSchedulerConfig{
			Store:             s.cfg.Store,
			Vault:             s.cfg.Vault,
			Manager:           s.cfg.DriverMgr,
			DisableStagger:    true,
			AuthFailThreshold: 1,
		})
	}
	if sched == nil {
		return out
	}
	snaps, err := sched.Snapshot(ctx)
	if err != nil {
		return out
	}
	for _, sn := range snaps {
		hasCredAlert := sn.CredentialHealth == driver.CredentialHealthExpiringSoon || sn.CredentialHealth == driver.CredentialHealthExpired
		if sn.LastProbeTS == 0 && !sn.AlertActive && sn.LastErrCode == "" && !hasCredAlert {
			continue
		}
		out[sn.AccountID] = DriveProbeDTO{
			LastProbeTS:         sn.LastProbeTS,
			LastOK:              sn.LastOK,
			LastLatencyMs:       sn.LastLatencyMs,
			LastErrCode:         sn.LastErrCode,
			AlertActive:         sn.AlertActive,
			BackupActive:        sn.BackupActive,
			CredentialHealth:    sn.CredentialHealth,
			CredentialMode:      sn.CredentialMode,
			CredentialUpdatedAt: sn.CredentialUpdatedAt,
			CredentialExpiresAt: sn.CredentialExpiresAt,
			CredentialAgeDays:   sn.CredentialAgeDays,
			CredentialWarning:   sn.CredentialWarning,
			Advice:              sn.Advice,
		}
	}
	return out
}

func (s *Server) resolveDriveQuota(ctx context.Context, acc store.Account, vfsPath string) DriveQuotaDTO {
	q := DriveQuotaDTO{
		Total: acc.QuotaTotal,
		Used:  acc.QuotaUsed,
	}
	if s.cfg.VFS == nil || vfsPath == "" || q.Total > 0 {
		return q
	}
	for _, b := range s.cfg.VFS.ListMounts() {
		if b.Mount.VFSPath == vfsPath && b.Driver != nil {
			qCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			qi, err := b.Driver.Quota(qCtx)
			cancel()
			if err == nil && (qi.Total > 0 || qi.Used > 0) {
				q.Total = qi.Total
				q.Used = qi.Used
			}
			break
		}
	}
	return q
}

func (s *Server) buildAccountDriveDTO(ctx context.Context, acc store.Account, mounts []store.Mount, probeMap map[string]DriveProbeDTO, hint *MountIssueHintDTO) DriveEntityDTO {
	m, hasMount := s.findAccountPrimaryMount(mounts, acc.ID)
	if !hasMount {
		m = store.Mount{
			AccountID: acc.ID,
			Profile:   vfs.ProfileStream,
			LinkMode:  "auto",
		}
	}
	spec := vfs.LookupProfile(m.Profile)
	var cryptEnv cryptMountEnvelope
	if m.ID != "" {
		cryptEnv, _ = s.loadCryptMountEnvelope(ctx, m.ID)
	}
	var statusMsg string
	if v, ok := s.statusNotes.Load(acc.ID); ok {
		statusMsg, _ = v.(string)
	}
	var probePtr *DriveProbeDTO
	if p, ok := probeMap[acc.ID]; ok {
		cp := p
		probePtr = &cp
	}
	mounted, effLetter := false, m.Letter
	if hasMount {
		mounted, effLetter = s.resolveActiveMountState(m)
		m.Letter = effLetter
	}
	dto := DriveEntityDTO{
		ID:                acc.ID,
		Name:              acc.Label,
		Driver:            acc.Driver,
		DriverTitle:       friendlyDriverTitle(acc.Driver),
		Status:            acc.Status,
		StatusMsg:         statusMsg,
		IsTempShare:       false,
		Letter:            effLetter,
		Mounted:           hasMount && mounted,
		AutoMount:         m.AutoMount,
		ReadOnly:          m.ReadOnly,
		Profile:           spec.Name,
		LinkMode:          m.LinkMode,
		EffectiveLinkMode: vfs.EffectiveLinkMode(spec.Name, m.LinkMode),
		Proxy:             redactProxyURL(acc.Proxy),
		Quota:             s.resolveDriveQuota(ctx, acc, m.VFSPath),
		Crypt: DriveCryptDTO{
			Enabled:       cryptEnv.Enabled,
			EncryptNames:  cryptEnv.EncryptNames,
			ScopePrefix:   cryptEnv.ScopePrefix,
			HasPassphrase: cryptEnv.CipherB64 != "",
		},
		Probe:          probePtr,
		MountIssueHint: hint,
		UpdatedAt:      acc.UpdatedAt,
	}
	s.fillDrivePermissionsAndVolume(ctx, acc, m, &dto)
	s.fillDriveProxyInfo(ctx, acc, &dto)
	return dto
}

func (s *Server) handleListDrives(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	accs, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	mounts, err := s.cfg.Store.ListMounts(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	probeMap := s.buildDriveProbeMap(ctx)
	hint := s.inspectMountIssueHint(ctx)

	regularDrives := make([]DriveEntityDTO, 0, len(accs))
	accDriveMap := make(map[string]DriveEntityDTO, len(accs))
	for _, acc := range accs {
		dto := s.buildAccountDriveDTO(ctx, acc, mounts, probeMap, hint)
		regularDrives = append(regularDrives, dto)
		accDriveMap[acc.ID] = dto
	}

	pools, _ := s.cfg.Store.ListUnionPools(ctx)
	unionDrives := make([]DriveEntityDTO, 0, len(pools))
	for _, p := range pools {
		if !p.Enabled {
			continue
		}
		unionDrives = append(unionDrives, s.buildUnionPoolDriveDTO(ctx, p, accDriveMap))
	}

	tempShares, _ := s.loadAndSweepTempShareMounts(ctx)
	tempDrives := make([]DriveEntityDTO, 0, len(tempShares))
	for _, ts := range tempShares {
		title := strings.TrimSpace(ts.Title)
		if title == "" {
			title = friendlyDriverTitle(ts.Provider) + " 临时分享"
		}
		pseudoMount := store.Mount{
			ID:      ts.ID,
			VFSPath: ts.VFSPath,
			Letter:  ts.Letter,
		}
		tsMounted, tsLetter := s.resolveActiveMountState(pseudoMount)
		tempDrives = append(tempDrives, DriveEntityDTO{
			ID:                ts.ID,
			Name:              title,
			VolumeName:        title,
			Driver:            ts.Provider,
			DriverTitle:       friendlyDriverTitle(ts.Provider),
			Status:            "ok",
			IsTempShare:       true,
			ExpiresAt:         ts.ExpiresAt,
			Letter:            tsLetter,
			Mounted:           tsMounted,
			AutoMount:         false,
			ReadOnly:          true,
			Profile:           vfs.ProfileTransfer,
			LinkMode:          "proxy",
			EffectiveLinkMode: "proxy",
			ProxyMode:         ProxyModeDirect,
			Permissions:       readOnlyDrivePermissions("临时分享挂载仅支持只读浏览"),
			MountIssueHint:    hint,
			UpdatedAt:         ts.CreatedAt,
		})
	}

	drives := make([]DriveEntityDTO, 0, len(unionDrives)+len(regularDrives)+len(tempDrives))
	drives = append(drives, unionDrives...)
	drives = append(drives, regularDrives...)
	drives = append(drives, tempDrives...)

	defaultLoc := s.resolveValidWorkspaceDefaultLocation(ctx, drives)

	var freeLetters []string
	if s.cfg.Platform != nil {
		freeLetters, _ = s.cfg.Platform.AvailableDriveLetters()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"drives":                 drives,
		"default_location":       defaultLoc,
		"free_letters":           freeLetters,
		"profiles":               vfs.AllProfiles(),
		"mount_issue_hint":       hint,
		"auto_mount_in_progress": s.IsAutoMountInProgress(),
	})
}

func (s *Server) pickDriveLetterForMount(ctx context.Context, requested, configured string) (string, error) {
	if s := strings.TrimSpace(requested); s != "" {
		return platform.NormalizeDriveLetter(s)
	}
	if s := strings.TrimSpace(configured); s != "" {
		if norm, err := platform.NormalizeDriveLetter(s); err == nil {
			return norm, nil
		}
	}
	if s.cfg.Platform == nil {
		return "", nil
	}
	free, err := s.cfg.Platform.AvailableDriveLetters()
	if err != nil {
		return "", err
	}
	if len(free) == 0 {
		return "", &apiStatusError{http.StatusConflict, "本机 D:～Z: 盘符已全部占用，请先释放一个盘符"}
	}
	return free[0], nil
}

// BatchMountResult 描述一键全部挂载/断开的统计结果。
type BatchMountResult struct {
	Action         string             `json:"action"`
	Succeeded      int                `json:"succeeded"`
	Skipped        int                `json:"skipped"`
	Failed         int                `json:"failed"`
	Errors         []string           `json:"errors,omitempty"`
	MountIssueHint *MountIssueHintDTO `json:"mount_issue_hint,omitempty"`
}

// BatchMountDrives 串行分配空闲盘符并有界并发挂载全部符合条件的网盘，或一键卸载全部已挂载盘符。
func (s *Server) BatchMountDrives(ctx context.Context, action string, onlyAutoMount bool) (BatchMountResult, error) {
	act := strings.ToLower(strings.TrimSpace(action))
	res := BatchMountResult{Action: act}

	switch act {
	case "unmount_all":
		if s.cfg.Platform != nil {
			active := s.cfg.Platform.ListActiveMounts()
			if err := s.cfg.Platform.UnmountAll(ctx); err != nil {
				res.Failed = len(active)
				res.Errors = append(res.Errors, err.Error())
				return res, nil
			}
			if s.cfg.VFS != nil {
				for _, am := range active {
					if am.VFSPath != "" {
						s.cfg.VFS.Unmount(am.VFSPath)
					}
				}
			}
			res.Succeeded = len(active)
			return res, nil
		}
		if s.cfg.VFS != nil {
			mounts := s.cfg.VFS.ListMounts()
			for _, b := range mounts {
				s.cfg.VFS.Unmount(b.Mount.VFSPath)
				res.Succeeded++
			}
		}
		return res, nil

	case "mount_all":
		if s.cfg.Store == nil {
			return res, errors.New("存储服务未初始化")
		}
		accs, err := s.cfg.Store.ListAccounts(ctx)
		if err != nil {
			return res, err
		}

		usedLetters := make(map[string]bool)
		if s.cfg.Platform != nil {
			for _, am := range s.cfg.Platform.ListActiveMounts() {
				if norm, nErr := platform.NormalizeDriveLetter(am.Letter); nErr == nil && norm != "" {
					usedLetters[norm] = true
				}
			}
		}

		pickUniqueLetter := func(configured string) (string, error) {
			if s := strings.TrimSpace(configured); s != "" {
				if norm, nErr := platform.NormalizeDriveLetter(s); nErr == nil && norm != "" && !usedLetters[norm] {
					return norm, nil
				}
			}
			if s.cfg.Platform == nil {
				return "", nil
			}
			free, fErr := s.cfg.Platform.AvailableDriveLetters()
			if fErr != nil {
				return "", fErr
			}
			for _, cand := range free {
				norm, nErr := platform.NormalizeDriveLetter(cand)
				if nErr != nil || norm == "" {
					continue
				}
				if !usedLetters[norm] {
					return norm, nil
				}
			}
			return "", &apiStatusError{http.StatusConflict, "本机 D:～Z: 盘符已全部占用，请先释放一个盘符"}
		}

		pending := make([]store.Mount, 0, len(accs))
		for _, acc := range accs {
			if strings.EqualFold(acc.Status, "disabled") {
				res.Skipped++
				continue
			}
			m, mErr := s.ensureDrivePrimaryMount(ctx, acc)
			if mErr != nil {
				res.Failed++
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", acc.Label, mErr))
				continue
			}
			if onlyAutoMount && !m.AutoMount {
				res.Skipped++
				continue
			}
			if s.isDriveMounted(m) {
				res.Skipped++
				continue
			}
			chosen, lErr := pickUniqueLetter(m.Letter)
			if lErr != nil {
				res.Failed++
				res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", acc.Label, lErr))
				continue
			}
			if chosen != "" {
				usedLetters[chosen] = true
			}
			if m.Letter != chosen {
				m.Letter = chosen
				if saveErr := s.cfg.Store.SaveMount(ctx, m); saveErr != nil {
					res.Failed++
					res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", acc.Label, saveErr))
					continue
				}
			}
			pending = append(pending, m)
		}

		if len(pending) > 0 {
			var (
				wg  sync.WaitGroup
				mu  sync.Mutex
				sem = make(chan struct{}, 4)
			)
			for _, mnt := range pending {
				if ctx.Err() != nil {
					break
				}
				wg.Add(1)
				go func(m store.Mount) {
					defer wg.Done()
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-ctx.Done():
						mu.Lock()
						res.Failed++
						res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", m.VFSPath, ctx.Err()))
						mu.Unlock()
						return
					}
					mCtx, mCancel := context.WithTimeout(ctx, 25*time.Second)
					defer mCancel()
					if err := s.ActivateMount(mCtx, m); err != nil {
						mu.Lock()
						res.Failed++
						res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", m.VFSPath, err))
						mu.Unlock()
						return
					}
					mu.Lock()
					res.Succeeded++
					mu.Unlock()
				}(mnt)
			}
			wg.Wait()
		}

		res.MountIssueHint = s.inspectMountIssueHint(ctx)
		return res, nil

	default:
		return res, errs.Wrap(errs.ErrNotSupported, "drives", "batch_mount", fmt.Errorf("unsupported action %q", action))
	}
}

func (s *Server) handleBatchMountDrives(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	var req struct {
		Action        string `json:"action"`
		OnlyAutoMount bool   `json:"only_auto_mount"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "批量挂载参数格式非法")
		return
	}
	act := strings.ToLower(strings.TrimSpace(req.Action))
	if act != "mount_all" && act != "unmount_all" {
		writeJSONError(w, http.StatusBadRequest, "action 仅支持 mount_all 或 unmount_all")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	res, err := s.BatchMountDrives(ctx, act, req.OnlyAutoMount)
	s.RecordAuditEvent("", "drives", "batch_"+act, "/", time.Since(start), err, fmt.Sprintf("ok=%d skip=%d fail=%d", res.Succeeded, res.Skipped, res.Failed))
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"action":           res.Action,
		"succeeded":        res.Succeeded,
		"skipped":          res.Skipped,
		"failed":           res.Failed,
		"errors":           res.Errors,
		"mount_issue_hint": res.MountIssueHint,
	})
}

func (s *Server) handleMountDrive(w http.ResponseWriter, r *http.Request, driveID string) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	var req struct {
		Enable *bool  `json:"enable"`
		Letter string `json:"letter"`
	}
	if r.Body != nil {
		body, err := io.ReadAll(io.LimitReader(r.Body, 4*1024))
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "读取请求失败")
			return
		}
		if len(bytes.TrimSpace(body)) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				writeJSONError(w, http.StatusBadRequest, "挂载参数格式非法")
				return
			}
		}
	}

	if _, isUnion, pErr := s.tryGetUnionPool(ctx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		writeJSONError(w, http.StatusBadRequest, "多盘合并池为软件内聚合虚拟网盘，无需单独挂载本地盘符")
		return
	}

	acc, tempMeta, err := s.resolveDriveTarget(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	if tempMeta != nil {
		pseudoMount := store.Mount{ID: tempMeta.ID, VFSPath: tempMeta.VFSPath, Letter: tempMeta.Letter}
		enable := !s.isDriveMounted(pseudoMount)
		if req.Enable != nil {
			enable = *req.Enable
		} else if strings.TrimSpace(req.Letter) != "" {
			enable = true
		}

		if !enable {
			if s.cfg.Platform != nil && tempMeta.Letter != "" {
				_ = s.cfg.Platform.Unmount(ctx, tempMeta.Letter)
			}
			if s.cfg.Platform == nil && s.cfg.VFS != nil {
				s.cfg.VFS.Unmount(tempMeta.VFSPath)
			}
			pseudoMount.Letter = tempMeta.Letter
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"id":      tempMeta.ID,
				"mounted": s.isDriveMounted(pseudoMount),
				"letter":  tempMeta.Letter,
			})
			return
		}

		chosen, lErr := s.pickDriveLetterForMount(ctx, req.Letter, tempMeta.Letter)
		if lErr != nil {
			writeAPIStatusError(w, lErr)
			return
		}
		if s.cfg.Platform != nil && tempMeta.Letter != "" && !strings.EqualFold(tempMeta.Letter, chosen) {
			_ = s.cfg.Platform.Unmount(ctx, tempMeta.Letter)
		}
		tempMeta.Letter = chosen
		if err := s.upsertTempShareMountMeta(ctx, *tempMeta); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		hint := s.inspectMountIssueHint(ctx)
		if err := s.activateTempShareMount(ctx, *tempMeta); err != nil {
			s.RecordAuditEvent(tempMeta.AccountID, tempMeta.Provider, "drive_mount", tempMeta.VFSPath, time.Since(start), err, "")
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error":            err.Error(),
				"mount_issue_hint": hint,
			})
			return
		}
		pseudoMount.Letter = chosen
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"id":               tempMeta.ID,
			"mounted":          s.isDriveMounted(pseudoMount),
			"letter":           chosen,
			"mount_issue_hint": hint,
		})
		return
	}

	m, err := s.ensureDrivePrimaryMount(ctx, *acc)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	enable := !s.isDriveMounted(m)
	if req.Enable != nil {
		enable = *req.Enable
	} else if strings.TrimSpace(req.Letter) != "" {
		enable = true
	}

	if !enable {
		if s.cfg.Platform != nil && m.Letter != "" {
			_ = s.cfg.Platform.Unmount(ctx, m.Letter)
		} else if s.cfg.Platform == nil && s.cfg.VFS != nil {
			s.cfg.VFS.Unmount(m.VFSPath)
		}
		s.RecordAuditEvent(acc.ID, acc.Driver, "drive_unmount", m.VFSPath, time.Since(start), nil, m.Letter)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"id":      acc.ID,
			"mounted": s.isDriveMounted(m),
			"letter":  m.Letter,
		})
		return
	}

	chosen, lErr := s.pickDriveLetterForMount(ctx, req.Letter, m.Letter)
	if lErr != nil {
		writeAPIStatusError(w, lErr)
		return
	}
	if s.cfg.Platform != nil && chosen == "" {
		writeJSONError(w, http.StatusConflict, "没有可用的挂载盘符")
		return
	}
	if s.cfg.Platform != nil && m.Letter != "" && !strings.EqualFold(m.Letter, chosen) {
		_ = s.cfg.Platform.Unmount(ctx, m.Letter)
	}
	if m.Letter != chosen {
		m.Letter = chosen
		if err := s.cfg.Store.SaveMount(ctx, m); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}

	hint := s.inspectMountIssueHint(ctx)
	if err := s.ActivateMount(ctx, m); err != nil {
		s.RecordAuditEvent(acc.ID, acc.Driver, "drive_mount", m.VFSPath, time.Since(start), err, chosen)
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":            err.Error(),
			"mount_issue_hint": hint,
		})
		return
	}

	s.RecordAuditEvent(acc.ID, acc.Driver, "drive_mount", m.VFSPath, time.Since(start), nil, chosen)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"id":               acc.ID,
		"mounted":          s.isDriveMounted(m),
		"letter":           m.Letter,
		"mount_issue_hint": hint,
	})
}

type driveCryptPatchReq struct {
	Enabled      *bool   `json:"enabled"`
	EncryptNames *bool   `json:"encrypt_names"`
	ScopePrefix  *string `json:"scope_prefix"`
	Passphrase   string  `json:"passphrase"`
}

func (s *Server) handlePatchDriveSettings(w http.ResponseWriter, r *http.Request, driveID string) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, 16*1024))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "读取请求失败")
		return
	}
	defer vault.WipeBytes(bodyBytes)

	var req struct {
		Name       *string             `json:"name"`
		VolumeName *string             `json:"volume_name"`
		Letter     *string             `json:"letter"`
		AutoMount  *bool               `json:"auto_mount"`
		ReadOnly   *bool               `json:"read_only"`
		Profile    *string             `json:"profile"`
		LinkMode   *string             `json:"link_mode"`
		Proxy      *string             `json:"proxy"`
		ProxyMode  *string             `json:"proxy_mode"`
		Crypt      *driveCryptPatchReq `json:"crypt"`
	}
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "网盘设置参数格式非法")
		return
	}

	accPtr, tempMeta, err := s.resolveDriveTarget(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if tempMeta != nil {
		writeJSONError(w, http.StatusForbidden, "临时分享盘为只读临时挂载，不支持修改网盘设置")
		return
	}

	acc := *accPtr
	m, err := s.ensureDrivePrimaryMount(ctx, acc)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	oldLetter := m.Letter

	accChanged := false
	proxyChanged := false
	letterChanged := false
	readOnlyChanged := false
	profileOrLinkChanged := false
	volumeNameChanged := false

	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" {
			writeJSONError(w, http.StatusBadRequest, "网盘名称不能为空")
			return
		}
		if trimmed != acc.Label {
			acc.Label = trimmed
			accChanged = true
		}
	}

	if req.VolumeName != nil {
		cleanedVol, vErr := ValidateVolumeName(*req.VolumeName)
		if vErr != nil {
			writeJSONError(w, http.StatusBadRequest, vErr.Error())
			return
		}
		if cleanedVol != m.VolumeName {
			m.VolumeName = cleanedVol
			volumeNameChanged = true
		}
	}

	if req.Proxy != nil {
		trimmedProxy := strings.TrimSpace(*req.Proxy)
		if trimmedProxy != "" {
			u, pErr := url.Parse(trimmedProxy)
			if pErr != nil || u.Host == "" {
				writeJSONError(w, http.StatusBadRequest, "代理地址格式非法")
				return
			}
			sch := strings.ToLower(u.Scheme)
			if sch != "http" && sch != "https" && sch != "socks5" && sch != "socks5h" {
				writeJSONError(w, http.StatusBadRequest, "仅支持 http / https / socks5 / socks5h 代理协议")
				return
			}
		}
		if trimmedProxy != acc.Proxy {
			acc.Proxy = trimmedProxy
			accChanged = true
			proxyChanged = true
		}
	}

	if req.ProxyMode != nil {
		modeChanged, pErr := s.applyDriveProxyPatch(ctx, &acc, req.ProxyMode)
		if pErr != nil {
			writeJSONError(w, http.StatusBadRequest, pErr.Error())
			return
		}
		if modeChanged {
			proxyChanged = true
		}
	}

	if req.Letter != nil {
		trimmedLetter := strings.TrimSpace(*req.Letter)
		if trimmedLetter == "" {
			if m.Letter != "" {
				m.Letter = ""
				letterChanged = true
			}
		} else {
			normL, lErr := platform.NormalizeDriveLetter(trimmedLetter)
			if lErr != nil {
				writeJSONError(w, http.StatusBadRequest, lErr.Error())
				return
			}
			if m.Letter != normL {
				m.Letter = normL
				letterChanged = true
			}
		}
	}

	if req.AutoMount != nil {
		m.AutoMount = *req.AutoMount
	}
	if req.ReadOnly != nil && m.ReadOnly != *req.ReadOnly {
		m.ReadOnly = *req.ReadOnly
		readOnlyChanged = true
	}

	if req.Profile != nil || req.LinkMode != nil {
		targetProf := m.Profile
		if req.Profile != nil {
			if strings.TrimSpace(*req.Profile) == "" {
				writeJSONError(w, http.StatusBadRequest, "场景优化预设不能为空")
				return
			}
			normProf, ok := vfs.NormalizeProfile(*req.Profile)
			if !ok {
				writeJSONError(w, http.StatusBadRequest, "不支持的场景优化预设: "+*req.Profile)
				return
			}
			targetProf = normProf
		}
		targetLM := m.LinkMode
		if req.LinkMode != nil {
			targetLM = *req.LinkMode
		}
		normLM, lmErr := vfs.NormalizeLinkModeForProfile(targetProf, targetLM)
		if lmErr != nil {
			writeJSONError(w, http.StatusBadRequest, lmErr.Error())
			return
		}
		if m.Profile != targetProf || m.LinkMode != normLM {
			m.Profile = targetProf
			m.LinkMode = normLM
			profileOrLinkChanged = true
		}
	}

	var (
		cryptEnabled  bool
		cryptEncNames bool
		cryptScope    *string
		cryptPass     string
	)
	if req.Crypt != nil {
		prevCrypt, hasPrevCrypt := s.loadCryptMountEnvelope(ctx, m.ID)
		cryptEnabled = prevCrypt.Enabled
		if req.Crypt.Enabled != nil {
			cryptEnabled = *req.Crypt.Enabled
		}
		cryptEncNames = prevCrypt.EncryptNames
		if req.Crypt.EncryptNames != nil {
			cryptEncNames = *req.Crypt.EncryptNames
		}
		cryptScope = req.Crypt.ScopePrefix
		cryptPass = strings.TrimSpace(req.Crypt.Passphrase)
		if cryptScope != nil {
			if _, sErr := vfs.NormalizeCryptScopePrefix(*cryptScope); sErr != nil {
				writeJSONError(w, http.StatusBadRequest, sErr.Error())
				return
			}
		}
		if cryptEnabled {
			if cryptPass == "" {
				if !hasPrevCrypt || prevCrypt.CipherB64 == "" || prevCrypt.NonceB64 == "" {
					writeJSONError(w, http.StatusBadRequest, "首次开启私密保险箱必须设置至少 6 位加密口令")
					return
				}
			} else if len(cryptPass) < 6 {
				writeJSONError(w, http.StatusBadRequest, "加密口令长度至少为 6 个字符")
				return
			}
		}
	}

	if accChanged {
		cred, gErr := s.cfg.Store.GetCredential(ctx, acc.ID)
		if gErr != nil {
			writeJSONError(w, errs.HTTPStatus(gErr), gErr.Error())
			return
		}
		if err := s.cfg.Store.SaveAccountWithCredential(ctx, acc, cred); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if proxyChanged && s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.CloseAccount(ctx, acc.ID)
	}

	if err := s.cfg.Store.SaveMount(ctx, m); err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if req.Crypt != nil {
		if _, err := s.applyMountCryptConfig(ctx, m, cryptEnabled, cryptEncNames, cryptScope, cryptPass, false); err != nil {
			writeAPIStatusError(w, err)
			return
		}
	}

	// 热重载运行态挂载与缓存，保证设置提交后立即生效。
	wasPlatform := s.isMountActiveInPlatform(store.Mount{ID: m.ID, Letter: oldLetter})
	wasVFS := s.isMountActiveInVFS(m.VFSPath)
	needsRebuild := proxyChanged || req.Crypt != nil || readOnlyChanged || letterChanged
	if needsRebuild && (wasPlatform || wasVFS) {
		if wasPlatform && s.cfg.Platform != nil && oldLetter != "" {
			_ = s.cfg.Platform.Unmount(ctx, oldLetter)
		}
		if wasVFS && s.cfg.VFS != nil {
			s.cfg.VFS.Unmount(m.VFSPath)
		}
		var actErr error
		if wasPlatform && m.Letter != "" {
			actErr = s.ActivateMount(ctx, m)
		} else {
			actErr = s.activateVFSOnly(ctx, m)
		}
		if actErr != nil {
			writeJSONError(w, http.StatusBadGateway, "设置已保存，但热重载挂载失败: "+actErr.Error())
			return
		}
	} else if profileOrLinkChanged && wasVFS && s.cfg.VFS != nil {
		if _, pErr := s.cfg.VFS.UpdateMountProfile(m.VFSPath, m.Profile, m.LinkMode); pErr != nil && !errors.Is(pErr, errs.ErrNotFound) {
			writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
			return
		}
	}
	if volumeNameChanged && wasPlatform && !needsRebuild {
		if rErr := s.applyLiveVolumeRename(ctx, m); rErr != nil {
			writeJSONError(w, http.StatusBadGateway, "挂载名称已保存，但实时刷新本地磁盘卷标失败: "+rErr.Error())
			return
		}
	}

	s.RecordAuditEvent(acc.ID, acc.Driver, "drive_settings", m.VFSPath, time.Since(start), nil, "profile="+m.Profile)
	mounts, _ := s.cfg.Store.ListMounts(ctx)
	probeMap := s.buildDriveProbeMap(ctx)
	hint := s.inspectMountIssueHint(ctx)
	dto := s.buildAccountDriveDTO(ctx, acc, mounts, probeMap, hint)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"drive": dto,
	})
}

func (s *Server) handleDeleteDrive(w http.ResponseWriter, r *http.Request, driveID string) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	if _, isUnion, pErr := s.tryGetUnionPool(ctx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		s.handleDeleteUnionPool(w, r, driveID)
		return
	}

	acc, tempMeta, err := s.resolveDriveTarget(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	if tempMeta != nil {
		if s.cfg.Platform != nil && tempMeta.Letter != "" {
			_ = s.cfg.Platform.Unmount(ctx, tempMeta.Letter)
		}
		if s.cfg.VFS != nil && tempMeta.VFSPath != "" {
			s.cfg.VFS.Unmount(tempMeta.VFSPath)
		}
		list, lErr := s.loadAndSweepTempShareMounts(ctx)
		if lErr != nil {
			writeJSONError(w, http.StatusInternalServerError, lErr.Error())
			return
		}
		kept := make([]share.TempShareMountMeta, 0, len(list))
		for _, it := range list {
			if it.ID != tempMeta.ID {
				kept = append(kept, it)
			}
		}
		if err := s.saveTempShareMountList(ctx, kept); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.clearWorkspaceDefaultLocationIfDrive(ctx, tempMeta.ID)
		s.RecordAuditEvent(tempMeta.AccountID, tempMeta.Provider, "drive_delete", tempMeta.VFSPath, time.Since(start), nil, "temp_share")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": tempMeta.ID, "is_temp_share": true})
		return
	}

	if mounts, mErr := s.cfg.Store.ListMounts(ctx); mErr == nil {
		for _, m := range mounts {
			if m.AccountID != acc.ID {
				continue
			}
			if s.cfg.Platform != nil && m.Letter != "" {
				_ = s.cfg.Platform.Unmount(ctx, m.Letter)
			}
			if s.cfg.VFS != nil && m.VFSPath != "" {
				s.cfg.VFS.Unmount(m.VFSPath)
			}
			_ = s.cfg.Store.SetPref(ctx, prefCryptMountPrefix+m.ID, "")
		}
	}
	if s.cfg.DriverMgr != nil {
		_ = s.cfg.DriverMgr.CloseAccount(ctx, acc.ID)
	}
	if err := s.cfg.Store.DeleteAccount(ctx, acc.ID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	s.clearWorkspaceDefaultLocationIfDrive(ctx, acc.ID)
	if s.probeSched != nil {
		s.probeSched.ResetAccount(acc.ID)
	}
	s.statusNotes.Delete(acc.ID)
	s.RecordAuditEvent(acc.ID, acc.Driver, "drive_delete", "/", time.Since(start), nil, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": acc.ID})
}

func joinDriveVFSPath(mountRoot, relPath string) string {
	if relPath == "/" || relPath == "" {
		return mountRoot
	}
	return stdpath.Join(mountRoot, strings.TrimPrefix(relPath, "/"))
}

func driveRelPathFromVFS(mountRoot, fullVFSPath string) string {
	if fullVFSPath == mountRoot {
		return "/"
	}
	rel := strings.TrimPrefix(fullVFSPath, mountRoot)
	return normalizeBrowserVFSPath(rel)
}

func isPathInCryptScope(cryptEnabled bool, scopePrefix, relPath string) bool {
	if !cryptEnabled {
		return false
	}
	cleanScope, err := vfs.NormalizeCryptScopePrefix(scopePrefix)
	if err != nil || cleanScope == "" {
		return true
	}
	cleanRel := normalizeBrowserVFSPath(relPath)
	return cleanRel == cleanScope || strings.HasPrefix(cleanRel, cleanScope+"/")
}

// driveBreadcrumbRootLabel 根据挂载状态与盘符/挂载点构造地址栏根面包屑文案，不暴露网盘显示名称。
func driveBreadcrumbRootLabel(mounted bool, letter string) string {
	if !mounted {
		return "/"
	}
	clean := strings.TrimRight(strings.TrimSpace(letter), "\\/")
	if len(clean) == 2 && clean[1] == ':' && ((clean[0] >= 'A' && clean[0] <= 'Z') || (clean[0] >= 'a' && clean[0] <= 'z')) {
		return strings.ToUpper(clean) + `\`
	}
	if strings.HasPrefix(clean, "/") {
		return clean
	}
	return "/"
}

func (s *Server) handleListDriveFiles(w http.ResponseWriter, r *http.Request, driveID string) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if hasDotDotSegment(rawPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	relDir := normalizeBrowserVFSPath(rawPath)

	sortBy := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort_by")))
	if sortBy == "" {
		sortBy = "name"
	}
	if sortBy != "name" && sortBy != "size" && sortBy != "mtime" {
		writeJSONError(w, http.StatusBadRequest, "sort_by 仅支持 name / size / mtime")
		return
	}
	order := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("order")))
	if order == "" {
		order = "asc"
	}
	if order != "asc" && order != "desc" {
		writeJSONError(w, http.StatusBadRequest, "order 仅支持 asc / desc")
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	lowerQ := strings.ToLower(query)

	if pool, isUnion, pErr := s.tryGetUnionPool(ctx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		s.handleListUnionDriveFiles(w, r, *pool, relDir, sortBy, order, query)
		return
	}

	binding, _, scopePrefix, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	fullVFSPath := joinDriveVFSPath(binding.Mount.VFSPath, relDir)
	entries, err := s.cfg.VFS.List(ctx, fullVFSPath)
	s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_ls", relDir, time.Since(start), err, "")
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	cryptEnv, _ := s.loadCryptMountEnvelope(ctx, binding.Mount.ID)
	cryptEnabled := cryptEnv.Enabled
	if lowerQ == "" && !isPathInCryptScope(cryptEnabled, scopePrefix, relDir) && s.cfg.Store != nil && s.cfg.VFS != nil && s.isAutoIndexEnabled(ctx) {
		idxCtx, idxCancel := context.WithTimeout(ctx, 500*time.Millisecond)
		_ = s.cfg.VFS.UpsertDirIndexIncremental(idxCtx, s.cfg.Store, fullVFSPath, entries)
		idxCancel()
	}

	items := make([]DriveFileEntryDTO, 0, len(entries))
	for _, ent := range entries {
		if lowerQ != "" && !strings.Contains(strings.ToLower(ent.Name), lowerQ) {
			continue
		}
		var modUnix int64
		if !ent.ModTime.IsZero() {
			modUnix = ent.ModTime.Unix()
		}
		entRel := driveRelPathFromVFS(binding.Mount.VFSPath, ent.Path)
		items = append(items, DriveFileEntryDTO{
			Name:         ent.Name,
			Path:         entRel,
			Size:         ent.Size,
			ModTime:      modUnix,
			IsDir:        ent.IsDir,
			Category:     inferMediaCategory(ent.Name, ent.IsDir),
			Hash:         ent.Hash,
			InCryptScope: isPathInCryptScope(cryptEnabled, scopePrefix, entRel),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		var cmp int
		switch sortBy {
		case "size":
			switch {
			case items[i].Size < items[j].Size:
				cmp = -1
			case items[i].Size > items[j].Size:
				cmp = 1
			default:
				cmp = strings.Compare(strings.ToLower(items[i].Name), strings.ToLower(items[j].Name))
			}
		case "mtime":
			switch {
			case items[i].ModTime < items[j].ModTime:
				cmp = -1
			case items[i].ModTime > items[j].ModTime:
				cmp = 1
			default:
				cmp = strings.Compare(strings.ToLower(items[i].Name), strings.ToLower(items[j].Name))
			}
		default:
			cmp = strings.Compare(strings.ToLower(items[i].Name), strings.ToLower(items[j].Name))
		}
		if order == "desc" {
			return cmp > 0
		}
		return cmp < 0
	})

	liveMounted, liveLetter := s.resolveActiveMountState(binding.Mount)
	rootLabel := driveBreadcrumbRootLabel(liveMounted, liveLetter)
	crumbs := []BrowserBreadcrumb{{Label: rootLabel, Path: "/"}}
	if relDir != "/" {
		cur := ""
		for _, seg := range strings.Split(strings.TrimPrefix(relDir, "/"), "/") {
			if seg == "" {
				continue
			}
			cur += "/" + seg
			crumbs = append(crumbs, BrowserBreadcrumb{Label: seg, Path: cur})
		}
	}

	parentPath := ""
	if relDir != "/" {
		parentPath = stdpath.Dir(relDir)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"drive_id":           driveID,
		"path":               relDir,
		"parent_path":        parentPath,
		"sort_by":            sortBy,
		"order":              order,
		"query":              query,
		"mounted":            liveMounted,
		"letter":             liveLetter,
		"read_only":          binding.Mount.ReadOnly,
		"allow_delete":       s.isVFSDeleteAllowed(ctx),
		"crypt_enabled":      cryptEnabled,
		"crypt_scope_prefix": scopePrefix,
		"breadcrumbs":        crumbs,
		"entries":            items,
	})
}

func (s *Server) acquireDriveUploadSlot(ctx context.Context, driveID string) (func(), error) {
	gateAny, _ := s.driveUploadGates.LoadOrStore(driveID, make(chan struct{}, driveUploadConcurrencyPerDrive))
	gate := gateAny.(chan struct{})
	select {
	case gate <- struct{}{}:
		return func() { <-gate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func sanitizeUploadLeafName(rawFilename string) (string, error) {
	s := strings.ReplaceAll(strings.TrimSpace(rawFilename), "\\", "/")
	if strings.ContainsRune(s, 0) {
		return "", errors.New("文件名包含非法空字符")
	}
	base := stdpath.Base(s)
	if !isValidSingleSegmentName(base) {
		return "", errors.New("上传文件名无效或缺失")
	}
	return base, nil
}

func (s *Server) handleUploadDriveFile(w http.ResponseWriter, r *http.Request, driveID string) {
	start := time.Now()
	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	if _, isUnion, pErr := s.tryGetUnionPool(metaCtx, driveID); pErr != nil {
		writeJSONError(w, errs.HTTPStatus(pErr), pErr.Error())
		return
	} else if isUnion {
		s.handleUploadUnionFile(w, r, driveID)
		return
	}

	binding, isTempShare, _, err := s.ensureDriveVFSBinding(metaCtx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if isTempShare || binding.Mount.ReadOnly {
		writeJSONError(w, http.StatusForbidden, "该网盘处于只读或临时分享模式，禁止上传文件")
		return
	}

	release, gateErr := s.acquireDriveUploadSlot(r.Context(), driveID)
	if gateErr != nil {
		writeJSONError(w, http.StatusRequestTimeout, "等待上传并发槽位超时")
		return
	}
	defer release()

	mr, err := r.MultipartReader()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "请使用 multipart/form-data 流式上传文件")
		return
	}

	rawDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	rawPolicy := strings.TrimSpace(r.URL.Query().Get("on_conflict"))
	rawEnsureDir := strings.TrimSpace(r.URL.Query().Get("ensure_dir"))

	for partCount := 0; partCount < 16; partCount++ {
		part, pErr := mr.NextPart()
		if errors.Is(pErr, io.EOF) {
			break
		}
		if pErr != nil {
			writeJSONError(w, http.StatusBadRequest, "读取 multipart 分段失败: "+pErr.Error())
			return
		}

		formName := strings.TrimSpace(part.FormName())
		switch {
		case formName == "dir":
			b, _ := io.ReadAll(io.LimitReader(part, 4096))
			_ = part.Close()
			if rawDir == "" {
				rawDir = strings.TrimSpace(string(b))
			}
			continue
		case formName == "on_conflict":
			b, _ := io.ReadAll(io.LimitReader(part, 64))
			_ = part.Close()
			if rawPolicy == "" {
				rawPolicy = strings.TrimSpace(string(b))
			}
			continue
		case formName == "ensure_dir":
			b, _ := io.ReadAll(io.LimitReader(part, 16))
			_ = part.Close()
			if rawEnsureDir == "" {
				rawEnsureDir = strings.TrimSpace(string(b))
			}
			continue
		case formName != "file" && part.FileName() == "":
			_ = part.Close()
			continue
		}

		if hasDotDotSegment(rawDir) {
			_ = part.Close()
			writeJSONError(w, http.StatusBadRequest, "禁止云端目标目录越界访问 (..)")
			return
		}
		relDir := normalizeBrowserVFSPath(rawDir)
		policy, polErr := normalizeConflictPolicy(rawPolicy, conflictAsk)
		if polErr != nil {
			_ = part.Close()
			writeJSONError(w, http.StatusBadRequest, polErr.Error())
			return
		}
		leaf, nameErr := sanitizeUploadLeafName(part.FileName())
		if nameErr != nil {
			_ = part.Close()
			writeJSONError(w, http.StatusBadRequest, nameErr.Error())
			return
		}
		winLeaf := vfs.ToWindowsName(leaf)

		fullVFSDir := joinDriveVFSPath(binding.Mount.VFSPath, relDir)
		ensureDir := rawEnsureDir == "1" || strings.EqualFold(rawEnsureDir, "true")
		if relDir != "/" {
			if ensureDir {
				if dirErr := ensureVFSDirChain(metaCtx, s.cfg.VFS, binding.Mount.VFSPath, relDir); dirErr != nil {
					_ = part.Close()
					writeJSONError(w, errs.HTTPStatus(dirErr), dirErr.Error())
					return
				}
			}
			dirEnt, stErr := s.cfg.VFS.Stat(metaCtx, fullVFSDir)
			if stErr != nil {
				_ = part.Close()
				writeJSONError(w, errs.HTTPStatus(stErr), stErr.Error())
				return
			}
			if !dirEnt.IsDir {
				_ = part.Close()
				writeJSONError(w, http.StatusBadRequest, "目标上传路径不是文件夹")
				return
			}
		}

		finalName, finalVFSPath, skip, suggested, cErr := resolveVFSConflict(metaCtx, s.cfg.VFS, fullVFSDir, winLeaf, policy)
		if errors.Is(cErr, errs.ErrConflict) {
			_ = part.Close()
			writeConflictJSON(w, stdpath.Join(relDir, winLeaf), suggested)
			return
		}
		if cErr != nil {
			_ = part.Close()
			writeJSONError(w, errs.HTTPStatus(cErr), cErr.Error())
			return
		}
		if skip {
			_ = part.Close()
			relDst := stdpath.Join(relDir, winLeaf)
			s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_upload", relDst, time.Since(start), nil, "conflict=skip")
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":              true,
				"skipped":         true,
				"conflict_action": conflictSkip,
				"name":            winLeaf,
				"path":            relDst,
			})
			return
		}

		// D-013：大文件上传数据流严格使用 30s 空闲超时，严禁短总超时掐断正常上传。
		// 将读入流 partCtx 与提交写入 putCtx 分离，避免读完 part 关闭 idlePart 时误取消后续 wh.Close() 的 Put 上下文。
		partCtx, partCancel := context.WithCancel(r.Context())
		idlePart := guard.NewIdleTimeoutReadCloser(part, partCancel, "drive_upload_read", 30*time.Second)

		putCtx, putCancel := context.WithCancel(r.Context())
		wh, wErr := s.cfg.VFS.OpenWrite(putCtx, finalVFSPath)
		if wErr != nil {
			_ = idlePart.Close()
			putCancel()
			writeJSONError(w, errs.HTTPStatus(wErr), wErr.Error())
			return
		}
		copyBuf := make([]byte, uploadCopyBufBytes)
		written, copyErr := io.CopyBuffer(wh, idlePart, copyBuf)
		readTimedOut := partCtx.Err() != nil && r.Context().Err() == nil
		_ = idlePart.Close()

		var closeErr error
		if copyErr != nil || readTimedOut {
			putCancel()
			_ = wh.Close()
			if copyErr == nil && readTimedOut {
				copyErr = errs.Wrap(errs.ErrNetwork, "drives", "drive_upload_read", partCtx.Err())
			}
		} else {
			closeErr = wh.Close()
			putCancel()
		}

		var finalErr error
		if copyErr != nil {
			finalErr = copyErr
		} else if closeErr != nil {
			finalErr = closeErr
		}

		relFinal := stdpath.Join(relDir, finalName)
		s.RecordAuditEvent(binding.Mount.AccountID, "drives", "drive_upload", relFinal, time.Since(start), finalErr, "")
		if finalErr != nil {
			writeJSONError(w, errs.HTTPStatus(finalErr), finalErr.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":              true,
			"name":            finalName,
			"path":            relFinal,
			"size":            written,
			"conflict_action": policy,
		})
		return
	}

	writeJSONError(w, http.StatusBadRequest, "未在 multipart 请求中找到有效的上传文件字段 (file)")
}

type previewSpec struct {
	kind     string // "image" | "text"
	mimeType string
	maxBytes int64
}

func classifyPreviewFile(filename string) (previewSpec, bool) {
	ext := strings.ToLower(stdpath.Ext(strings.TrimSpace(filename)))
	switch ext {
	// 严禁返回可主动执行脚本的 HTML / SVG / XML / SWF 格式。
	case ".html", ".htm", ".xhtml", ".svg", ".svgz", ".xml", ".xsl", ".xslt", ".js", ".mjs", ".cjs", ".swf", ".mht", ".mhtml":
		return previewSpec{}, false
	case ".png":
		return previewSpec{"image", "image/png", previewMaxImageBytes}, true
	case ".jpg", ".jpeg":
		return previewSpec{"image", "image/jpeg", previewMaxImageBytes}, true
	case ".gif":
		return previewSpec{"image", "image/gif", previewMaxImageBytes}, true
	case ".webp":
		return previewSpec{"image", "image/webp", previewMaxImageBytes}, true
	case ".bmp":
		return previewSpec{"image", "image/bmp", previewMaxImageBytes}, true
	case ".ico":
		return previewSpec{"image", "image/x-icon", previewMaxImageBytes}, true
	case ".avif":
		return previewSpec{"image", "image/avif", previewMaxImageBytes}, true
	case ".txt", ".md", ".markdown", ".json", ".yaml", ".yml", ".toml", ".csv", ".tsv", ".log", ".ini", ".conf", ".sql", ".sh", ".ps1", ".py", ".go", ".ts":
		return previewSpec{"text", "text/plain; charset=utf-8", previewMaxTextBytes}, true
	case ".pdf":
		return previewSpec{"pdf", "application/pdf", previewMaxPDFBytes}, true
	default:
		return previewSpec{}, false
	}
}

func looksLikeScriptableMarkup(sniff []byte) bool {
	trimmed := strings.ToLower(strings.TrimSpace(string(sniff)))
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "<?xml") ||
		strings.HasPrefix(trimmed, "<!doctype html") ||
		strings.HasPrefix(trimmed, "<html") ||
		strings.HasPrefix(trimmed, "<svg") ||
		strings.HasPrefix(trimmed, "<script") {
		return true
	}
	if strings.Contains(trimmed, "<svg") || strings.Contains(trimmed, "<script") {
		return true
	}
	ct := strings.ToLower(http.DetectContentType(sniff))
	return strings.Contains(ct, "text/html") || strings.Contains(ct, "text/xml")
}

func (s *Server) handlePreviewDriveFile(w http.ResponseWriter, r *http.Request, driveID string) {
	// 强制注入浏览器安全沙箱响应头，严防任何脚本执行或 MIME 嗅探绕过。
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, no-store")

	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if hasDotDotSegment(rawPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端预览路径越界访问 (..)")
		return
	}
	relPath := normalizeBrowserVFSPath(rawPath)
	if relPath == "/" {
		writeJSONError(w, http.StatusBadRequest, "请指定具体的文件路径进行预览")
		return
	}

	spec, allowed := classifyPreviewFile(stdpath.Base(relPath))
	if !allowed {
		writeJSONError(w, http.StatusUnsupportedMediaType, "该文件格式不支持或因安全策略禁止在线预览（如 HTML / SVG）")
		return
	}

	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	_, fullVFSPath, err := s.resolveDriveReadFileVFS(metaCtx, driveID, relPath)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	ent, err := s.cfg.VFS.Stat(metaCtx, fullVFSPath)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if ent.IsDir {
		writeJSONError(w, http.StatusBadRequest, "不能预览文件夹")
		return
	}
	if ent.Size > spec.maxBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("文件大小超出安全预览上限 (%d KiB)", spec.maxBytes/1024))
		return
	}

	lk, _, err := s.cfg.VFS.ResolveLink(metaCtx, fullVFSPath, make(http.Header))
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if lk.ContentLength > spec.maxBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("文件大小超出安全预览上限 (%d KiB)", spec.maxBytes/1024))
		return
	}
	if lk.OpenRange == nil {
		writeJSONError(w, http.StatusNotImplemented, "该文件链接不支持流式预览读取")
		return
	}

	if !ent.ModTime.IsZero() {
		w.Header().Set("X-RockPan-Mod-Time", strconv.FormatInt(ent.ModTime.Unix(), 10))
	}
	w.Header().Set("X-RockPan-Size", strconv.FormatInt(ent.Size, 10))

	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", spec.mimeType)
		w.WriteHeader(http.StatusOK)
		return
	}

	streamCtx, streamCancel := context.WithCancel(r.Context())
	defer streamCancel()

	rc, err := lk.OpenRange(streamCtx, 0, spec.maxBytes+1)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "drive_preview", 30*time.Second)
	defer idleRC.Close()

	// 仅预读前 512 字节嗅探内容特征（拦截伪装后缀的 HTML/SVG），随后以 32KiB 定长缓冲流式直写，禁止全文件进内存。
	sniffBuf := make([]byte, 512)
	n, rdErr := io.ReadFull(idleRC, sniffBuf)
	if rdErr != nil && !errors.Is(rdErr, io.EOF) && !errors.Is(rdErr, io.ErrUnexpectedEOF) {
		writeJSONError(w, errs.HTTPStatus(rdErr), rdErr.Error())
		return
	}
	sniff := sniffBuf[:n]
	if spec.kind == "image" && looksLikeScriptableMarkup(sniff) {
		writeJSONError(w, http.StatusUnsupportedMediaType, "安全拦截：文件内容为可疑脚本或矢量标记（HTML/SVG），禁止作为图片预览")
		return
	}
	if spec.kind == "pdf" && !bytes.HasPrefix(bytes.TrimSpace(sniff), []byte("%PDF-")) {
		writeJSONError(w, http.StatusUnsupportedMediaType, "安全拦截：文件内容非合法 PDF 头（%PDF-），禁止作为文档预览")
		return
	}

	w.Header().Set("Content-Type", spec.mimeType)
	w.WriteHeader(http.StatusOK)
	if len(sniff) > 0 {
		if _, wErr := w.Write(sniff); wErr != nil {
			return
		}
	}
	remain := spec.maxBytes - int64(len(sniff))
	if remain > 0 && rdErr == nil {
		copyBuf := make([]byte, previewCopyBufBytes)
		_, _ = io.CopyBuffer(w, io.LimitReader(idleRC, remain), copyBuf)
	}
}

func classifyStreamMedia(filename string) (mimeType string, mediaKind string, inlineSupported bool) {
	ext := strings.ToLower(stdpath.Ext(strings.TrimSpace(filename)))
	switch ext {
	case ".mp4", ".m4v":
		return "video/mp4", "video", true
	case ".webm":
		return "video/webm", "video", true
	case ".mov":
		return "video/quicktime", "video", true
	case ".ogv":
		return "video/ogg", "video", true
	case ".mkv":
		return "video/x-matroska", "video", false
	case ".avi":
		return "video/x-msvideo", "video", false
	case ".wmv":
		return "video/x-ms-wmv", "video", false
	case ".flv":
		return "video/x-flv", "video", false
	case ".ts", ".m2ts":
		return "video/mp2t", "video", false
	case ".mp3":
		return "audio/mpeg", "audio", true
	case ".m4a":
		return "audio/mp4", "audio", true
	case ".flac":
		return "audio/flac", "audio", true
	case ".ogg":
		return "audio/ogg", "audio", true
	case ".opus":
		return "audio/opus", "audio", true
	case ".wav":
		return "audio/wav", "audio", true
	case ".aac":
		return "audio/aac", "audio", true
	case ".wma":
		return "audio/x-ms-wma", "audio", false
	case ".ape":
		return "audio/x-ape", "audio", false
	default:
		return "application/octet-stream", "other", false
	}
}

func (s *Server) handleDriveStreamURL(w http.ResponseWriter, r *http.Request, driveID string) {
	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if hasDotDotSegment(rawPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止直连流路径越界访问 (..)")
		return
	}
	relPath := normalizeBrowserVFSPath(rawPath)
	if relPath == "/" {
		writeJSONError(w, http.StatusBadRequest, "请指定具体的文件路径")
		return
	}
	if s.cfg.StreamSigner == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "签名直连流服务尚未就绪")
		return
	}

	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	_, fullVFSPath, err := s.resolveDriveReadFileVFS(metaCtx, driveID, relPath)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	ent, err := s.cfg.VFS.Stat(metaCtx, fullVFSPath)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if ent.IsDir {
		writeJSONError(w, http.StatusBadRequest, "文件夹不支持直连流")
		return
	}

	streamURL := s.cfg.StreamSigner.SignStreamURL(fullVFSPath, 2*time.Hour)
	proxyStreamURL := streamURL + "?proxy=1"
	fileName := stdpath.Base(relPath)
	mimeType, mediaKind, inlineSupported := classifyStreamMedia(fileName)

	var drvName string
	if binding, _, resErr := s.cfg.VFS.Resolve(fullVFSPath); resErr == nil && binding.Driver != nil {
		if inner := vfs.UnwrapDriver(binding.Driver); inner != nil {
			drvName = inner.DriverName()
		}
	}

	type videoQualityOptionDTO struct {
		ID        string `json:"id"`
		Label     string `json:"label"`
		URL       string `json:"url"`
		Type      string `json:"type"`
		IsDefault bool   `json:"is_default,omitempty"`
	}

	var (
		hlsAutoURL      string
		remuxHLSURL     string
		ffmpegAvailable bool
		qualities       = make([]videoQualityOptionDTO, 0, 7)
	)
	if mediaKind == "video" {
		origOpt := videoQualityOptionDTO{
			ID:    "original",
			Label: "原画",
			URL:   proxyStreamURL,
			Type:  "native",
		}
		if vSigner, ok := s.cfg.StreamSigner.(VideoStreamURLSigner); ok {
			if s.cfg.VFS.SupportsCloudVideoStreams(fullVFSPath) {
				hlsAutoURL = vSigner.SignHLSURL(fullVFSPath, "auto", 2*time.Hour)
				qualities = append(qualities, videoQualityOptionDTO{
					ID:    "auto",
					Label: "云端自动",
					URL:   hlsAutoURL,
					Type:  "hls",
				})
				if drvName == "BaiduNetdisk" {
					for _, q := range []struct {
						id    string
						label string
					}{
						{id: "1080p", label: "1080P"},
						{id: "720p", label: "720P"},
						{id: "480p", label: "480P"},
					} {
						qualities = append(qualities, videoQualityOptionDTO{
							ID:    q.id,
							Label: q.label,
							URL:   vSigner.SignHLSURL(fullVFSPath, q.id, 2*time.Hour),
							Type:  "hls",
						})
					}
				}
			}
			if gw.DetectFFmpeg(s.currentFFmpegPath()) != "" {
				ffmpegAvailable = true
				remuxHLSURL = vSigner.SignRemuxURL(fullVFSPath, "copy", 2*time.Hour)
				qualities = append(qualities,
					videoQualityOptionDTO{
						ID:    "remux",
						Label: "兼容封装",
						URL:   remuxHLSURL,
						Type:  "hls",
					},
					videoQualityOptionDTO{
						ID:    "remux_h264",
						Label: "兼容转码",
						URL:   vSigner.SignRemuxURL(fullVFSPath, "h264", 2*time.Hour),
						Type:  "hls",
					},
				)
			}
		}
		qualities = append([]videoQualityOptionDTO{origOpt}, qualities...)

		defaultID := "original"
		if !inlineSupported {
			if hlsAutoURL != "" {
				defaultID = "auto"
			} else if remuxHLSURL != "" {
				defaultID = "remux"
			}
		}
		for i := range qualities {
			if qualities[i].ID == defaultID {
				qualities[i].IsDefault = true
				break
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"stream_url":       streamURL,
		"proxy_stream_url": proxyStreamURL,
		"driver":           drvName,
		"hls_auto_url":     hlsAutoURL,
		"remux_hls_url":    remuxHLSURL,
		"ffmpeg_available": ffmpegAvailable,
		"qualities":        qualities,
		"mime_type":        mimeType,
		"file_name":        fileName,
		"size":             ent.Size,
		"media_kind":       mediaKind,
		"inline_supported": inlineSupported,
	})
}
