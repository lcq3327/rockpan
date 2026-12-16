package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	stdpath "path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/pikpak"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	offlineMaxBodyBytes      = 32 * 1024
	offlineMaxURLLen         = 4096
	offlineDefaultPollPeriod = 2 * time.Second
	offlineRemoteSyncTimeout = 5 * time.Second
	offlineRelayUploadTimeout = 30 * time.Minute
)

// OfflineTaskDTO 为前端统一离线下载中心暴露任务结构（对齐 ui/src/api/p5.ts）。
type OfflineTaskDTO struct {
	ID           string `json:"id"`
	AccountID    string `json:"account_id"`
	Mode         string `json:"mode"`
	SourceURL    string `json:"source_url"`
	TargetVFSDir string `json:"target_vfs_dir"`
	TaskName     string `json:"task_name"`
	RemoteTaskID string `json:"remote_task_id"`
	XferTaskID   string `json:"xfer_task_id"`
	Status       string `json:"status"`
	ProgressPct  int    `json:"progress_pct"`
	TotalBytes   int64  `json:"total_bytes"`
	ErrMsg       string `json:"err_msg"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

// OfflineTasksListResponse 返回离线任务队列与各账号诚实能力映射。
type OfflineTasksListResponse struct {
	Tasks         []OfflineTaskDTO  `json:"tasks"`
	Capabilities  map[string]string `json:"capabilities"`
	Aria2Endpoint string            `json:"aria2_endpoint"`
}

type offlineHooks struct {
	pikpakDriveAPIBase string
	pikpakUserAPIBase  string
	pikpakHTTPClient   *http.Client
	relayBaseDir       string
	relayPollInterval  time.Duration
}

type offlineRuntimeState struct {
	mu      sync.Mutex
	closed  bool
	workers map[string]context.CancelFunc
	wg      sync.WaitGroup
}

var (
	offlineRuntimeMap sync.Map // *Server -> *offlineRuntimeState
	offlineHooksMap   sync.Map // *Server -> offlineHooks
)

func getOfflineRuntime(s *Server) *offlineRuntimeState {
	if s == nil {
		return &offlineRuntimeState{workers: make(map[string]context.CancelFunc)}
	}
	if v, ok := offlineRuntimeMap.Load(s); ok {
		return v.(*offlineRuntimeState)
	}
	created := &offlineRuntimeState{workers: make(map[string]context.CancelFunc)}
	actual, _ := offlineRuntimeMap.LoadOrStore(s, created)
	return actual.(*offlineRuntimeState)
}

func getOfflineHooks(s *Server) offlineHooks {
	if s == nil {
		return offlineHooks{}
	}
	if v, ok := offlineHooksMap.Load(s); ok {
		return v.(offlineHooks)
	}
	return offlineHooks{}
}

func setOfflineHooks(s *Server, h offlineHooks) {
	if s != nil {
		offlineHooksMap.Store(s, h)
	}
}

func (s *Server) cancelOfflineWorker(taskID string) {
	rt := getOfflineRuntime(s)
	rt.mu.Lock()
	cancel, ok := rt.workers[taskID]
	if ok {
		delete(rt.workers, taskID)
	}
	rt.mu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
}

func (s *Server) stopAndWaitOfflineWorkers() {
	rt := getOfflineRuntime(s)
	rt.mu.Lock()
	rt.closed = true
	cancels := make([]context.CancelFunc, 0, len(rt.workers))
	for id, fn := range rt.workers {
		cancels = append(cancels, fn)
		delete(rt.workers, id)
	}
	rt.mu.Unlock()
	for _, fn := range cancels {
		if fn != nil {
			fn()
		}
	}
	rt.wg.Wait()
	offlineHooksMap.Delete(s)
	offlineRuntimeMap.Delete(s)
}

func toOfflineTaskDTO(t store.OfflineTask) OfflineTaskDTO {
	return OfflineTaskDTO{
		ID:           t.ID,
		AccountID:    t.AccountID,
		Mode:         t.Mode,
		SourceURL:    t.SourceURL,
		TargetVFSDir: t.TargetVFSDir,
		TaskName:     t.TaskName,
		RemoteTaskID: t.RemoteTaskID,
		XferTaskID:   t.XferTaskID,
		Status:       t.Status,
		ProgressPct:  t.ProgressPct,
		TotalBytes:   t.TotalBytes,
		ErrMsg:       t.ErrMsg,
		CreatedAt:    t.CreatedAt,
		UpdatedAt:    t.UpdatedAt,
	}
}

func newOfflineTaskID() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "off-" + hex.EncodeToString(b[:]), nil
}

func inferOfflineTaskName(rawURL, requestedName string) string {
	if name := strings.TrimSpace(requestedName); name != "" {
		return name
	}
	trimmed := strings.TrimSpace(rawURL)
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "magnet:?") {
		if u, err := url.Parse(trimmed); err == nil {
			if dn := strings.TrimSpace(u.Query().Get("dn")); dn != "" {
				return dn
			}
		}
		return "磁力离线任务"
	}
	if strings.HasPrefix(lower, "ed2k://") {
		parts := strings.Split(trimmed, "|")
		if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
			return strings.TrimSpace(parts[2])
		}
		return "ED2K 离线任务"
	}
	if u, err := url.Parse(trimmed); err == nil {
		base := stdpath.Base(u.Path)
		if base != "" && base != "." && base != "/" {
			if unesc, uErr := url.PathUnescape(base); uErr == nil && strings.TrimSpace(unesc) != "" {
				return strings.TrimSpace(unesc)
			}
			return base
		}
	}
	return "离线下载任务"
}

func unwrapOfflineDownloader(drv driver.FSDriver) (driver.OfflineDownloader, bool) {
	inner := vfs.UnwrapDriver(drv)
	if inner == nil {
		return nil, false
	}
	od, ok := inner.(driver.OfflineDownloader)
	return od, ok
}

func isPikPakAccount(acc store.Account) bool {
	return strings.EqualFold(strings.TrimSpace(acc.Driver), pikpak.DriverName) ||
		strings.EqualFold(strings.TrimSpace(acc.PrimaryDriver), pikpak.DriverName)
}

func (s *Server) buildAccountRouteForOffline(ctx context.Context, acc store.Account) driver.AccountRoute {
	route := driver.AccountRoute{
		AccountID:      acc.ID,
		DriverName:     pikpak.DriverName,
		ProxyURL:       strings.TrimSpace(acc.Proxy),
		AllowOnlineAPI: acc.UseOnlineAPI,
	}
	if s.cfg.Store == nil {
		return route
	}
	if env, err := driver.LoadNetworkProxyEnvelope(ctx, s.cfg.Store); err == nil {
		globalRaw, _, _ := driver.UnsealGlobalProxyURL(env, s.cfg.Vault)
		effProxy, direct, _ := driver.ResolveAccountEffectiveProxy(env, globalRaw, acc)
		route.ProxyURL = effProxy
		route.Direct = direct
	}
	return route
}

func (s *Server) resolveOfflineDownloaderForAccount(
	ctx context.Context,
	acc store.Account,
	binding vfs.MountBinding,
	relDir string,
	targetVFSDir string,
) (driver.OfflineDownloader, string, error) {
	// 安全边界：若目标路径处于客户端 Crypt 加密区内，禁止走无加密云端原生离线，诚实改走本地下载后再经 VFS 加密回传。
	cryptEnv, hasCrypt := s.loadCryptMountEnvelope(ctx, binding.Mount.ID)
	inCrypt := hasCrypt && cryptEnv.Enabled && isPathInCryptScope(true, cryptEnv.ScopePrefix, relDir)
	if !inCrypt && s.cfg.VFS != nil && targetVFSDir != "" {
		inCrypt = s.cfg.VFS.IsEncryptedPath(targetVFSDir)
	}
	if inCrypt {
		return nil, store.OfflineModeAria2Relay, nil
	}

	if od, ok := unwrapOfflineDownloader(binding.Driver); ok {
		return od, store.OfflineModeNativeCloud, nil
	}

	if !isPikPakAccount(acc) {
		return nil, store.OfflineModeAria2Relay, nil
	}

	if s.cfg.Store == nil || s.cfg.Vault == nil {
		return nil, "", errs.WrapWithDetail(errs.ErrPermission, pikpak.DriverName, "offline_auth", "vault_unavailable", "凭据保险箱未初始化，无法发起 PikPak 原生离线下载", nil)
	}
	cred, err := s.cfg.Store.GetCredential(ctx, acc.ID)
	if err != nil {
		return nil, "", errs.WrapWithDetail(errs.ErrNeedRelogin, pikpak.DriverName, "offline_auth", "missing_credential", "未找到 PikPak 登录凭据，请重新绑定账号", err)
	}
	plain, err := s.cfg.Vault.OpenCredential(acc.ID, cred.Cipher, cred.Nonce)
	if err != nil {
		return nil, "", errs.WrapWithDetail(errs.ErrNeedRelogin, pikpak.DriverName, "offline_auth", "decrypt_failed", "解封 PikPak 凭据失败，请先解锁保险箱或重新登录", err)
	}
	rawJSON := string(plain)
	vault.WipeBytes(plain)

	hooks := getOfflineHooks(s)
	httpCli := hooks.pikpakHTTPClient
	if httpCli == nil && s.cfg.DriverMgr != nil && s.cfg.DriverMgr.Transport() != nil {
		httpCli = &http.Client{
			Transport: s.cfg.DriverMgr.Transport(),
			Timeout:   30 * time.Second,
		}
	}

	rawDrv := vfs.UnwrapDriver(binding.Driver)

	client, err := pikpak.NewOfflineClient(pikpak.OfflineConfig{
		AccountID:       acc.ID,
		RawAdditionJSON: rawJSON,
		HTTPClient:      httpCli,
		Route:           s.buildAccountRouteForOffline(ctx, acc),
		DriveAPIBase:    hooks.pikpakDriveAPIBase,
		UserAPIBase:     hooks.pikpakUserAPIBase,
		OnPersistAddition: func(saveCtx context.Context, updatedJSON string) error {
			if s.cfg.Store == nil || s.cfg.Vault == nil || !s.cfg.Vault.IsUnlocked() {
				return nil
			}
			buf := []byte(updatedJSON)
			defer vault.WipeBytes(buf)
			cBlob, nonce, sErr := s.cfg.Vault.SealCredential(acc.ID, buf)
			if sErr != nil {
				return sErr
			}
			return s.cfg.Store.UpdateCredential(saveCtx, acc.ID, cBlob, nonce)
		},
		ResolveParentID: func(callCtx context.Context, targetDir string) (string, error) {
			if targetDir == "" || targetDir == "/" || rawDrv == nil {
				return "", nil
			}
			ent, stErr := rawDrv.Stat(callCtx, targetDir)
			if stErr != nil {
				return "", stErr
			}
			if !ent.IsDir {
				return "", errs.WrapWithDetail(errs.ErrNotDir, pikpak.DriverName, "offline_parent", "not_dir", "目标保存路径不是文件夹", nil)
			}
			return ent.ID, nil
		},
	})
	if err != nil {
		return nil, "", err
	}
	return client, store.OfflineModeNativeCloud, nil
}

func (s *Server) computeOfflineCapabilities(ctx context.Context) map[string]string {
	caps := make(map[string]string)
	if s.cfg.Store == nil {
		return caps
	}
	accs, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		return caps
	}
	mounts, _ := s.cfg.Store.ListMounts(ctx)
	mountByAcc := make(map[string]store.Mount, len(mounts))
	for _, m := range mounts {
		if _, ok := mountByAcc[m.AccountID]; !ok {
			mountByAcc[m.AccountID] = m
		}
	}
	vfsDriverByAcc := make(map[string]driver.FSDriver)
	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			if b.Mount.AccountID != "" {
				vfsDriverByAcc[b.Mount.AccountID] = b.Driver
			}
		}
	}
	for _, acc := range accs {
		mode := store.OfflineModeAria2Relay
		wholeCrypt := false
		if m, ok := mountByAcc[acc.ID]; ok {
			if env, hasCrypt := s.loadCryptMountEnvelope(ctx, m.ID); hasCrypt && env.Enabled && strings.TrimSpace(env.ScopePrefix) == "" {
				wholeCrypt = true
			}
		}
		if !wholeCrypt {
			if _, ok := unwrapOfflineDownloader(vfsDriverByAcc[acc.ID]); ok || isPikPakAccount(acc) {
				mode = store.OfflineModeNativeCloud
			}
		}
		caps[acc.ID] = mode
	}
	return caps
}

func resolveOfflineTargetDir(v *vfs.VFS, mountRoot, accountID, rawTarget string) (targetVFSDir, relDir string, status int, msg string) {
	if strings.ContainsRune(rawTarget, 0) {
		return "", "", http.StatusBadRequest, "目标目录包含非法空字符"
	}
	if hasDotDotSegment(rawTarget) {
		return "", "", http.StatusBadRequest, "禁止目标目录路径越界 (..)"
	}
	cleanRaw := normalizeBrowserVFSPath(rawTarget)
	cleanMount := normalizeBrowserVFSPath(mountRoot)
	if cleanRaw == "/" || cleanRaw == cleanMount {
		return cleanMount, "/", 0, ""
	}
	if strings.HasPrefix(cleanRaw, cleanMount+"/") {
		rel := normalizeBrowserVFSPath(strings.TrimPrefix(cleanRaw, cleanMount))
		return cleanRaw, rel, 0, ""
	}
	if v != nil {
		if otherBind, _, err := v.Resolve(cleanRaw); err == nil && otherBind.Mount.AccountID != "" && otherBind.Mount.AccountID != accountID {
			return "", "", http.StatusBadRequest, "目标目录不属于所选网盘账号"
		}
	}
	joined := stdpath.Join(cleanMount, strings.TrimPrefix(cleanRaw, "/"))
	return joined, cleanRaw, 0, ""
}

func (s *Server) syncActiveNativeOfflineTasks(ctx context.Context, tasks []store.OfflineTask) {
	byAccount := make(map[string][]store.OfflineTask)
	for _, t := range tasks {
		if t.Mode != store.OfflineModeNativeCloud || strings.TrimSpace(t.RemoteTaskID) == "" {
			continue
		}
		if t.Status == store.OfflineStatusQueued || t.Status == store.OfflineStatusRunning || t.Status == store.OfflineStatusUploading {
			byAccount[t.AccountID] = append(byAccount[t.AccountID], t)
		}
	}
	if len(byAccount) == 0 {
		return
	}

	syncCtx, cancel := context.WithTimeout(ctx, offlineRemoteSyncTimeout)
	defer cancel()

	for accID, list := range byAccount {
		acc, err := s.cfg.Store.GetAccount(syncCtx, accID)
		if err != nil {
			continue
		}
		binding, isTemp, _, bErr := s.ensureDriveVFSBinding(syncCtx, accID)
		if bErr != nil || isTemp {
			continue
		}
		od, mode, dErr := s.resolveOfflineDownloaderForAccount(syncCtx, acc, binding, "/", binding.Mount.VFSPath)
		if dErr != nil || mode != store.OfflineModeNativeCloud || od == nil {
			continue
		}
		jobs, lErr := od.ListOfflineTasks(syncCtx, "")
		if lErr != nil {
			continue
		}
		jobMap := make(map[string]driver.OfflineJob, len(jobs))
		for _, j := range jobs {
			if j.RemoteID != "" {
				jobMap[j.RemoteID] = j
			}
		}
		for _, t := range list {
			job, ok := jobMap[t.RemoteTaskID]
			if !ok {
				continue
			}
			_, _ = s.cfg.Store.UpdateOfflineTaskProgress(
				syncCtx,
				t.ID,
				job.Status,
				job.ProgressPct,
				job.TotalBytes,
				job.RemoteID,
				"",
				job.Name,
				vault.Redact(job.ErrMsg),
			)
		}
	}
}

func (s *Server) handleListOfflineTasks(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "离线任务存储尚未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	accountID := strings.TrimSpace(r.URL.Query().Get("account_id"))
	tasks, err := s.cfg.Store.ListOfflineTasks(ctx, accountID, 200)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	s.syncActiveNativeOfflineTasks(ctx, tasks)

	tasks, err = s.cfg.Store.ListOfflineTasks(ctx, accountID, 200)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	dtos := make([]OfflineTaskDTO, 0, len(tasks))
	for _, t := range tasks {
		dtos = append(dtos, toOfflineTaskDTO(t))
	}

	aria2Ep := defaultMotrixRPCEndpoint
	if ep, _, _, rpcErr := s.resolveEffectiveRPCAuth(ctx, "", ""); rpcErr == nil && ep != "" {
		aria2Ep = ep
	}

	writeJSON(w, http.StatusOK, OfflineTasksListResponse{
		Tasks:         dtos,
		Capabilities:  s.computeOfflineCapabilities(ctx),
		Aria2Endpoint: aria2Ep,
	})
}

func (s *Server) handleCreateOfflineTask(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "离线下载服务或虚拟文件系统尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	var req struct {
		AccountID    string `json:"account_id"`
		SourceURL    string `json:"source_url"`
		TargetVFSDir string `json:"target_vfs_dir"`
		TaskName     string `json:"task_name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, offlineMaxBodyBytes)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "提交离线任务参数格式非法")
		return
	}

	req.AccountID = strings.TrimSpace(req.AccountID)
	if req.AccountID == "" {
		writeJSONError(w, http.StatusBadRequest, "请先选择目标网盘账号")
		return
	}
	if len(req.SourceURL) > offlineMaxURLLen {
		writeJSONError(w, http.StatusBadRequest, "离线链接长度超过 4096 字符限制")
		return
	}
	cleanURL, urlErr := pikpak.ValidateOfflineURL(req.SourceURL)
	if urlErr != nil {
		writeJSONError(w, http.StatusBadRequest, urlErr.Error())
		return
	}

	acc, err := s.cfg.Store.GetAccount(ctx, req.AccountID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), "目标网盘账号不存在")
		return
	}
	binding, isTempShare, _, err := s.ensureDriveVFSBinding(ctx, req.AccountID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if isTempShare || binding.Mount.ReadOnly {
		writeJSONError(w, http.StatusForbidden, "目标网盘为只读挂载或临时分享，禁止提交离线写入任务")
		return
	}

	targetVFSDir, relDir, dirStatus, dirMsg := resolveOfflineTargetDir(s.cfg.VFS, binding.Mount.VFSPath, req.AccountID, req.TargetVFSDir)
	if dirMsg != "" {
		writeJSONError(w, dirStatus, dirMsg)
		return
	}

	od, mode, modeErr := s.resolveOfflineDownloaderForAccount(ctx, acc, binding, relDir, targetVFSDir)
	if modeErr != nil {
		s.RecordAuditEvent(req.AccountID, "offline", "create_offline", targetVFSDir, time.Since(start), modeErr, "")
		writeJSONError(w, errs.HTTPStatus(modeErr), vault.Redact(modeErr.Error()))
		return
	}

	taskID, idErr := newOfflineTaskID()
	if idErr != nil {
		writeJSONError(w, http.StatusInternalServerError, idErr.Error())
		return
	}
	taskName := inferOfflineTaskName(cleanURL, req.TaskName)

	// 分支 A：原生云端离线（目前仅 PikPak / 实现 driver.OfflineDownloader 且非加密区）
	if mode == store.OfflineModeNativeCloud && od != nil {
		job, subErr := od.SubmitOfflineTask(ctx, relDir, cleanURL, strings.TrimSpace(req.TaskName))
		if subErr != nil {
			s.RecordAuditEvent(req.AccountID, "offline", "create_native", targetVFSDir, time.Since(start), subErr, "")
			writeJSONError(w, errs.HTTPStatus(subErr), vault.Redact(subErr.Error()))
			return
		}
		finalName := strings.TrimSpace(job.Name)
		if finalName == "" {
			finalName = taskName
		}
		status := job.Status
		if status == "" {
			status = store.OfflineStatusQueued
		}
		created, cErr := s.cfg.Store.CreateOfflineTask(ctx, store.OfflineTask{
			ID:           taskID,
			AccountID:    req.AccountID,
			Mode:         store.OfflineModeNativeCloud,
			SourceURL:    cleanURL,
			TargetVFSDir: targetVFSDir,
			TaskName:     finalName,
			RemoteTaskID: job.RemoteID,
			Status:       status,
			ProgressPct:  job.ProgressPct,
			TotalBytes:   job.TotalBytes,
			ErrMsg:       vault.Redact(job.ErrMsg),
		})
		if cErr != nil {
			writeJSONError(w, http.StatusInternalServerError, cErr.Error())
			return
		}
		s.RecordAuditEvent(req.AccountID, "offline", "create_native", targetVFSDir, time.Since(start), nil, created.ID)
		writeJSON(w, http.StatusCreated, toOfflineTaskDTO(created))
		return
	}

	// 分支 B：无原生离线接口网盘（或加密区），诚实标记并经本地 Aria2/Motrix 下载后自动回传目标 VFS 目录
	ep, sec, defaultDir, rpcAuthErr := s.resolveEffectiveRPCAuth(ctx, "", "")
	if rpcAuthErr != nil {
		s.RecordAuditEvent(req.AccountID, "offline", "create_aria2_relay", targetVFSDir, time.Since(start), rpcAuthErr, "")
		writeJSONError(w, errs.HTTPStatus(rpcAuthErr), sanitizeRPCMessage(rpcAuthErr.Error(), sec))
		return
	}

	relayDir, dirErr := s.prepareOfflineRelayDir(taskID, defaultDir)
	if dirErr != nil {
		writeJSONError(w, http.StatusForbidden, dirErr.Error())
		return
	}

	rawGID, rpcErr := callAria2RPC(ctx, ep, sec, "aria2.addUri", []any{
		[]string{cleanURL},
		map[string]any{"dir": relayDir},
	})
	if rpcErr != nil {
		_ = os.Remove(relayDir)
		s.RecordAuditEvent(req.AccountID, "offline", "create_aria2_relay", targetVFSDir, time.Since(start), rpcErr, ep)
		msg := fmt.Sprintf("目标网盘暂无官方云端离线接口，已尝试回落至本地 Aria2/Motrix 中继 (%s) 失败：%s", ep, sanitizeRPCMessage(rpcErr.Error(), sec))
		writeJSONError(w, errs.HTTPStatus(rpcErr), msg)
		return
	}

	var gid string
	if uErr := json.Unmarshal(rawGID, &gid); uErr != nil || strings.TrimSpace(gid) == "" {
		_ = os.Remove(relayDir)
		writeJSONError(w, http.StatusBadGateway, "Aria2/Motrix 未返回有效任务 GID，请检查下载器状态")
		return
	}
	gid = strings.TrimSpace(gid)

	created, cErr := s.cfg.Store.CreateOfflineTask(ctx, store.OfflineTask{
		ID:           taskID,
		AccountID:    req.AccountID,
		Mode:         store.OfflineModeAria2Relay,
		SourceURL:    cleanURL,
		TargetVFSDir: targetVFSDir,
		TaskName:     taskName,
		RemoteTaskID: gid,
		Status:       store.OfflineStatusRunning,
		ProgressPct:  0,
	})
	if cErr != nil {
		writeJSONError(w, http.StatusInternalServerError, cErr.Error())
		return
	}

	s.startAria2RelayWorker(created, ep, sec, relayDir)
	s.RecordAuditEvent(req.AccountID, "offline", "create_aria2_relay", targetVFSDir, time.Since(start), nil, created.ID)
	writeJSON(w, http.StatusCreated, toOfflineTaskDTO(created))
}

func (s *Server) prepareOfflineRelayDir(taskID, defaultDir string) (string, error) {
	hooks := getOfflineHooks(s)
	var baseDir string
	if strings.TrimSpace(hooks.relayBaseDir) != "" {
		baseDir = filepath.Clean(hooks.relayBaseDir)
	} else if trimmed := strings.TrimSpace(defaultDir); trimmed != "" {
		cleanDefault, _, errMsg := validateAutoRuleLocalSafePath(trimmed)
		if errMsg != "" {
			return "", errors.New(errMsg)
		}
		baseDir = cleanDefault
	} else {
		baseDir = filepath.Join(os.TempDir(), "rockpan-offline")
	}
	taskDir := filepath.Join(baseDir, "rp-"+taskID)
	if err := os.MkdirAll(taskDir, 0o750); err != nil {
		return "", fmt.Errorf("创建本地中继下载目录失败: %w", err)
	}
	return taskDir, nil
}

type aria2TellStatusResult struct {
	Status          string `json:"status"`
	TotalLength     string `json:"totalLength"`
	CompletedLength string `json:"completedLength"`
	ErrorMessage    string `json:"errorMessage"`
	Files           []struct {
		Path string `json:"path"`
	} `json:"files"`
}

func (s *Server) startAria2RelayWorker(task store.OfflineTask, endpoint, secret, relayDir string) {
	rt := getOfflineRuntime(s)
	rt.mu.Lock()
	if rt.closed {
		rt.mu.Unlock()
		return
	}
	workerCtx, cancel := context.WithCancel(context.Background())
	rt.workers[task.ID] = cancel
	rt.wg.Add(1)
	rt.mu.Unlock()

	pollPeriod := getOfflineHooks(s).relayPollInterval
	if pollPeriod <= 0 {
		pollPeriod = offlineDefaultPollPeriod
	}

	go func() {
		defer rt.wg.Done()
		defer func() {
			rt.mu.Lock()
			delete(rt.workers, task.ID)
			rt.mu.Unlock()
			cancel()
		}()

		ticker := time.NewTicker(pollPeriod)
		defer ticker.Stop()

		consecutiveRPCErrs := 0
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
			}

			raw, err := callAria2RPC(workerCtx, endpoint, secret, "aria2.tellStatus", []any{
				task.RemoteTaskID,
				[]string{"status", "totalLength", "completedLength", "errorMessage", "files"},
			})
			if workerCtx.Err() != nil {
				return
			}
			if err != nil {
				consecutiveRPCErrs++
				if consecutiveRPCErrs >= 5 && s.cfg.Store != nil {
					_, _ = s.cfg.Store.UpdateOfflineTaskProgress(
						workerCtx, task.ID, store.OfflineStatusFailed, task.ProgressPct, task.TotalBytes,
						"", "", "", "本地 Aria2/Motrix 连接中断："+sanitizeRPCMessage(err.Error(), secret),
					)
					return
				}
				continue
			}
			consecutiveRPCErrs = 0

			var st aria2TellStatusResult
			if uErr := json.Unmarshal(raw, &st); uErr != nil {
				continue
			}
			totalLen, _ := strconv.ParseInt(strings.TrimSpace(st.TotalLength), 10, 64)
			doneLen, _ := strconv.ParseInt(strings.TrimSpace(st.CompletedLength), 10, 64)
			pct := 0
			if totalLen > 0 && doneLen > 0 {
				pct = int(doneLen * 98 / totalLen)
				if pct > 98 {
					pct = 98
				}
			}

			detectedName := ""
			for _, f := range st.Files {
				p := strings.TrimSpace(f.Path)
				if p != "" && !strings.HasSuffix(strings.ToLower(p), ".aria2") {
					detectedName = filepath.Base(p)
					break
				}
			}

			switch strings.ToLower(strings.TrimSpace(st.Status)) {
			case "complete":
				if s.cfg.Store != nil {
					_, _ = s.cfg.Store.UpdateOfflineTaskProgress(
						workerCtx, task.ID, store.OfflineStatusUploading, 99, totalLen, "", "", detectedName, "",
					)
				}
				uploadedCount, upErr := s.uploadAria2RelayResult(workerCtx, task, relayDir, st.Files)
				_ = os.RemoveAll(relayDir)
				if workerCtx.Err() != nil {
					return
				}
				if upErr != nil {
					if s.cfg.Store != nil {
						_, _ = s.cfg.Store.UpdateOfflineTaskProgress(
							workerCtx, task.ID, store.OfflineStatusFailed, 99, totalLen, "", "", detectedName,
							"下载完成但回传网盘失败："+vault.Redact(upErr.Error()),
						)
					}
					return
				}
				if uploadedCount == 0 {
					if s.cfg.Store != nil {
						_, _ = s.cfg.Store.UpdateOfflineTaskProgress(
							workerCtx, task.ID, store.OfflineStatusFailed, 99, totalLen, "", "", detectedName,
							"Aria2 报告下载完成，但未找到可上传的本地输出文件",
						)
					}
					return
				}
				if s.cfg.Store != nil {
					_, _ = s.cfg.Store.UpdateOfflineTaskProgress(
						workerCtx, task.ID, store.OfflineStatusDone, 100, totalLen, "", "", detectedName, "",
					)
				}
				return

			case "error":
				errMsg := strings.TrimSpace(st.ErrorMessage)
				if errMsg == "" {
					errMsg = "Aria2/Motrix 下载失败"
				}
				_ = os.RemoveAll(relayDir)
				if s.cfg.Store != nil {
					_, _ = s.cfg.Store.UpdateOfflineTaskProgress(
						workerCtx, task.ID, store.OfflineStatusFailed, pct, totalLen, "", "", detectedName, sanitizeRPCMessage(errMsg, secret),
					)
				}
				return

			case "removed":
				_ = os.RemoveAll(relayDir)
				if s.cfg.Store != nil {
					_, _ = s.cfg.Store.UpdateOfflineTaskProgress(
						workerCtx, task.ID, store.OfflineStatusCanceled, pct, totalLen, "", "", detectedName, "",
					)
				}
				return

			default:
				if s.cfg.Store != nil {
					_, _ = s.cfg.Store.UpdateOfflineTaskProgress(
						workerCtx, task.ID, store.OfflineStatusRunning, pct, totalLen, "", "", detectedName, "",
					)
				}
			}
		}
	}()
}

func (s *Server) uploadAria2RelayResult(
	ctx context.Context,
	task store.OfflineTask,
	relayDir string,
	files []struct {
		Path string `json:"path"`
	},
) (int, error) {
	if s.cfg.VFS == nil {
		return 0, errors.New("虚拟文件系统尚未初始化")
	}
	binding, _, _, bErr := s.ensureDriveVFSBinding(ctx, task.AccountID)
	if bErr != nil {
		return 0, bErr
	}

	upCtx, cancel := context.WithTimeout(ctx, offlineRelayUploadTimeout)
	defer cancel()

	cleanRelayRoot := filepath.Clean(relayDir)
	mountRoot := cleanVFSPathCompat(binding.Mount.VFSPath)
	uploaded := 0
	for _, fSpec := range files {
		rawLocal := strings.TrimSpace(fSpec.Path)
		if rawLocal == "" || strings.HasSuffix(strings.ToLower(rawLocal), ".aria2") {
			continue
		}
		cleanLocal := filepath.Clean(rawLocal)
		if hasDotDotSegment(cleanLocal) || !filepath.IsAbs(cleanLocal) {
			continue
		}
		fi, stErr := os.Stat(cleanLocal)
		if stErr != nil || fi.IsDir() {
			continue
		}

		relSlash := filepath.Base(cleanLocal)
		if rel, rErr := filepath.Rel(cleanRelayRoot, cleanLocal); rErr == nil && rel != "" && rel != "." && !strings.HasPrefix(rel, "..") {
			relSlash = filepath.ToSlash(rel)
		}
		targetFilePath := stdpath.Join(task.TargetVFSDir, strings.TrimPrefix(relSlash, "/"))
		parentVFSDir := stdpath.Dir(targetFilePath)
		relParent := "/"
		if strings.HasPrefix(parentVFSDir, mountRoot+"/") {
			relParent = normalizeBrowserVFSPath(strings.TrimPrefix(parentVFSDir, mountRoot))
		}
		if err := ensureVFSDirChain(upCtx, s.cfg.VFS, mountRoot, relParent); err != nil {
			return uploaded, err
		}

		f, oErr := os.Open(cleanLocal)
		if oErr != nil {
			return uploaded, oErr
		}
		putErr := s.cfg.VFS.PutStream(upCtx, targetFilePath, f, fi.Size(), fi.ModTime(), true)
		_ = f.Close()
		if putErr != nil {
			return uploaded, putErr
		}
		uploaded++
	}
	return uploaded, nil
}

func cleanVFSPathCompat(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" || s == "/" {
		return "/"
	}
	return stdpath.Clean("/" + strings.TrimPrefix(s, "/"))
}

func (s *Server) handleCancelOfflineTask(w http.ResponseWriter, r *http.Request, taskID string) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "离线任务存储尚未初始化")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	task, err := s.cfg.Store.GetOfflineTask(ctx, taskID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), "未找到指定的离线下载任务")
		return
	}

	if task.Status == store.OfflineStatusDone || task.Status == store.OfflineStatusCanceled {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":   true,
			"task": toOfflineTaskDTO(task),
		})
		return
	}

	switch task.Mode {
	case store.OfflineModeNativeCloud:
		if strings.TrimSpace(task.RemoteTaskID) != "" {
			if acc, aErr := s.cfg.Store.GetAccount(ctx, task.AccountID); aErr == nil {
				if binding, isTemp, _, bErr := s.ensureDriveVFSBinding(ctx, task.AccountID); bErr == nil && !isTemp {
					if od, mode, dErr := s.resolveOfflineDownloaderForAccount(ctx, acc, binding, "/", binding.Mount.VFSPath); dErr == nil && mode == store.OfflineModeNativeCloud && od != nil {
						_ = od.CancelOfflineTask(ctx, task.RemoteTaskID)
					}
				}
			}
		}
	case store.OfflineModeAria2Relay:
		s.cancelOfflineWorker(task.ID)
		if strings.TrimSpace(task.RemoteTaskID) != "" {
			if ep, sec, _, rpcErr := s.resolveEffectiveRPCAuth(ctx, "", ""); rpcErr == nil {
				if _, remErr := callAria2RPC(ctx, ep, sec, "aria2.forceRemove", []any{task.RemoteTaskID}); remErr != nil {
					_, _ = callAria2RPC(ctx, ep, sec, "aria2.removeDownloadResult", []any{task.RemoteTaskID})
				}
			}
		}
	}

	updated, uErr := s.cfg.Store.UpdateOfflineTaskProgress(
		ctx,
		task.ID,
		store.OfflineStatusCanceled,
		task.ProgressPct,
		task.TotalBytes,
		"",
		"",
		"",
		"",
	)
	if uErr != nil {
		writeJSONError(w, http.StatusInternalServerError, uErr.Error())
		return
	}

	s.RecordAuditEvent(task.AccountID, "offline", "cancel_offline", task.TargetVFSDir, time.Since(start), nil, task.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"task": toOfflineTaskDTO(updated),
	})
}
