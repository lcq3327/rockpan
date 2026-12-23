package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	stdpath "path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	storageQuotaAccountTimeout = 5 * time.Second
	unionListTimeout           = 60 * time.Second
	unionUploadCopyBufBytes    = 256 * 1024
)

type unionRRKey struct {
	srv    *Server
	poolID string
}

var unionRRCounters sync.Map // key: unionRRKey, value: *atomic.Uint64

func (s *Server) unionRRCounter(poolID string) *atomic.Uint64 {
	k := unionRRKey{srv: s, poolID: poolID}
	if v, ok := unionRRCounters.Load(k); ok {
		return v.(*atomic.Uint64)
	}
	fresh := new(atomic.Uint64)
	actual, _ := unionRRCounters.LoadOrStore(k, fresh)
	return actual.(*atomic.Uint64)
}

func (s *Server) deleteUnionRRCounter(poolID string) {
	unionRRCounters.Delete(unionRRKey{srv: s, poolID: poolID})
}

// StorageQuotaItemDTO 对齐前端 ui/src/api/p5.ts 中的 StorageQuotaItemDTO 契约。
type StorageQuotaItemDTO struct {
	AccountID      string `json:"account_id"`
	Driver         string `json:"driver"`
	Label          string `json:"label"`
	QuotaSupported bool   `json:"quota_supported"`
	TotalBytes     int64  `json:"total_bytes"`
	UsedBytes      int64  `json:"used_bytes"`
	FreeBytes      int64  `json:"free_bytes"`
	IndexedBytes   int64  `json:"indexed_bytes"`
	ErrMsg         string `json:"err_msg,omitempty"`
}

// UnionPoolDTO 对齐前端 ui/src/api/p5.ts 中的 UnionPoolDTO 契约。
type UnionPoolDTO struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Members     []store.UnionMember `json:"members"`
	WritePolicy string              `json:"write_policy"`
	ReadPolicy  string              `json:"read_policy"`
	Enabled     bool                `json:"enabled"`
	CreatedAt   int64               `json:"created_at"`
	UpdatedAt   int64               `json:"updated_at"`
}

func toUnionPoolDTO(pool store.UnionPool) (UnionPoolDTO, error) {
	members, err := store.ParseUnionMembers(pool.MembersJSON)
	if err != nil {
		return UnionPoolDTO{}, err
	}
	return UnionPoolDTO{
		ID:          pool.ID,
		Name:        pool.Name,
		Members:     members,
		WritePolicy: pool.WritePolicy,
		ReadPolicy:  pool.ReadPolicy,
		Enabled:     pool.Enabled,
		CreatedAt:   pool.CreatedAt,
		UpdatedAt:   pool.UpdatedAt,
	}, nil
}

func (s *Server) handleStorageQuotas(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx := r.Context()

	accs, err := s.cfg.Store.ListAccounts(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	mounts, _ := s.cfg.Store.ListMounts(ctx)

	indexedByAccount := make(map[string]int64, len(accs))
	_, excludeFn := s.buildStorageAnalyticsIsolation(ctx)
	if report, aErr := s.cfg.Store.ComputeStorageAnalytics(ctx, store.StorageAnalyticsOptions{
		TopLimit:      1,
		ColdLimit:     1,
		EmptyDirLimit: 1,
		TopDirLimit:   1,
		ExcludePathFn: excludeFn,
	}); aErr == nil {
		for _, st := range report.ByAccount {
			indexedByAccount[st.AccountID] = st.TotalBytes
		}
	}

	vfsMountsByPath := make(map[string]driver.FSDriver)
	vfsDriverByAcc := make(map[string]driver.FSDriver)
	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			if b.Driver == nil {
				continue
			}
			vfsMountsByPath[b.Mount.VFSPath] = b.Driver
			if accID := strings.TrimSpace(b.Mount.AccountID); accID != "" {
				if _, ok := vfsDriverByAcc[accID]; !ok {
					vfsDriverByAcc[accID] = b.Driver
				}
			}
		}
	}

	items := make([]StorageQuotaItemDTO, len(accs))
	var wg sync.WaitGroup
	for i := range accs {
		idx := i
		acc := accs[idx]
		wg.Add(1)
		go func() {
			defer wg.Done()
			lbl := strings.TrimSpace(acc.Label)
			if lbl == "" {
				lbl = friendlyDriverTitle(acc.Driver)
			}
			item := StorageQuotaItemDTO{
				AccountID:    acc.ID,
				Driver:       acc.Driver,
				Label:        lbl,
				IndexedBytes: indexedByAccount[acc.ID],
			}

			var drv driver.FSDriver
			if m, ok := s.findAccountPrimaryMount(mounts, acc.ID); ok {
				drv = vfsMountsByPath[m.VFSPath]
			}
			if drv == nil {
				drv = vfsDriverByAcc[acc.ID]
			}

			qCtx, cancel := context.WithTimeout(ctx, storageQuotaAccountTimeout)
			defer cancel()

			if drv == nil && s.cfg.DriverMgr != nil {
				opened, openErr := s.openAccountWithFallback(qCtx, acc)
				if openErr != nil {
					item.ErrMsg = openErr.Error()
					items[idx] = item
					return
				}
				drv = opened
			}

			if drv == nil {
				if acc.QuotaTotal > 0 {
					used := acc.QuotaUsed
					if used < 0 {
						used = 0
					}
					free := acc.QuotaTotal - used
					if free < 0 {
						free = 0
					}
					item.QuotaSupported = true
					item.TotalBytes = acc.QuotaTotal
					item.UsedBytes = used
					item.FreeBytes = free
				}
				items[idx] = item
				return
			}

			qi, qErr := drv.Quota(qCtx)
			if qErr == nil {
				if qi.Total > 0 {
					used := qi.Used
					if used < 0 {
						used = 0
					}
					free := qi.Total - used
					if free < 0 {
						free = 0
					}
					item.QuotaSupported = true
					item.TotalBytes = qi.Total
					item.UsedBytes = used
					item.FreeBytes = free
				}
				items[idx] = item
				return
			}
			if errors.Is(qErr, errs.ErrNotSupported) {
				items[idx] = item
				return
			}
			item.ErrMsg = qErr.Error()
			items[idx] = item
		}()
	}
	wg.Wait()

	writeJSON(w, http.StatusOK, map[string]any{
		"items": items,
	})
}

func unionPathsOverlap(a, b string) bool {
	if a == "/" || b == "/" {
		return true
	}
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func unionMemberOverlapsCryptScope(memberRoot, mountRootID, rawCryptScope string) bool {
	cleanScope, err := vfs.NormalizeCryptScopePrefix(rawCryptScope)
	if err != nil || cleanScope == "" {
		return true
	}
	cleanMember := normalizeBrowserVFSPath(memberRoot)
	if unionPathsOverlap(cleanMember, cleanScope) {
		return true
	}
	if strings.TrimSpace(mountRootID) != "" {
		eff := joinDriveVFSPath(normalizeBrowserVFSPath(mountRootID), cleanMember)
		if unionPathsOverlap(eff, cleanScope) {
			return true
		}
	}
	return false
}

func (s *Server) validateUnionMembers(ctx context.Context, members []store.UnionMember) (int, string, string) {
	mounts, err := s.cfg.Store.ListMounts(ctx)
	if err != nil {
		return http.StatusInternalServerError, "", err.Error()
	}

	tempShares, _ := s.loadAndSweepTempShareMounts(ctx)
	tempShareSet := make(map[string]bool, len(tempShares))
	for _, ts := range tempShares {
		tempShareSet[ts.ID] = true
	}

	var vfsBindings []vfs.MountBinding
	if s.cfg.VFS != nil {
		vfsBindings = s.cfg.VFS.ListMounts()
	}

	for _, mem := range members {
		accID := strings.TrimSpace(mem.AccountID)
		if tempShareSet[accID] || strings.HasPrefix(accID, "shmnt-") {
			return http.StatusBadRequest, "union_temp_share_forbidden", "临时分享挂载仅支持只读浏览，禁止加入多盘合并池"
		}
		if _, gErr := s.cfg.Store.GetAccount(ctx, accID); gErr != nil {
			if errors.Is(gErr, errs.ErrNotFound) {
				return http.StatusBadRequest, "union_member_not_found", "合并池成员网盘不存在: " + accID
			}
			return http.StatusInternalServerError, "", gErr.Error()
		}

		cleanRoot := normalizeBrowserVFSPath(mem.RootPath)
		if hasCryptArtifactVFSPath(cleanRoot) {
			return http.StatusBadRequest, "union_crypt_forbidden", "私密保险箱加密目录禁止加入多盘合并池"
		}

		for _, mnt := range mounts {
			if mnt.AccountID != accID {
				continue
			}
			if env, ok := s.loadCryptMountEnvelope(ctx, mnt.ID); ok && env.Enabled {
				if unionMemberOverlapsCryptScope(cleanRoot, mnt.RootID, env.ScopePrefix) {
					return http.StatusBadRequest, "union_crypt_forbidden", "私密保险箱加密网盘或重叠加密子目录禁止加入多盘合并池"
				}
			}
		}

		for _, b := range vfsBindings {
			if b.Mount.AccountID != accID {
				continue
			}
			fullRootVFS := joinDriveVFSPath(b.Mount.VFSPath, cleanRoot)
			if s.cfg.VFS != nil && s.cfg.VFS.IsEncryptedPath(fullRootVFS) {
				return http.StatusBadRequest, "union_crypt_forbidden", "私密保险箱加密网盘或重叠加密子目录禁止加入多盘合并池"
			}
			if cd, ok := b.Driver.(*vfs.CryptDriver); ok && cd != nil {
				if unionMemberOverlapsCryptScope(cleanRoot, b.Mount.RootID, cd.ScopePrefix()) {
					return http.StatusBadRequest, "union_crypt_forbidden", "私密保险箱加密网盘或重叠加密子目录禁止加入多盘合并池"
				}
			}
		}
	}
	return 0, "", ""
}

func (s *Server) resolveUnionMemberBindings(
	ctx context.Context,
	members []store.UnionMember,
) ([]vfs.UnionMemberBinding, []vfs.UnionMemberError, int, string, string) {
	if stCode, errCode, errMsg := s.validateUnionMembers(ctx, members); stCode != 0 {
		return nil, nil, stCode, errCode, errMsg
	}

	bindings := make([]vfs.UnionMemberBinding, 0, len(members))
	bindErrs := make([]vfs.UnionMemberError, 0)

	for _, mem := range members {
		binding, isTempShare, scopePrefix, err := s.ensureDriveVFSBinding(ctx, mem.AccountID)
		if err != nil {
			bindErrs = append(bindErrs, vfs.UnionMemberError{
				AccountID: mem.AccountID,
				Error:     err.Error(),
			})
			continue
		}
		if isTempShare {
			return nil, nil, http.StatusBadRequest, "union_temp_share_forbidden", "临时分享挂载禁止加入多盘合并池"
		}

		cleanRoot := normalizeBrowserVFSPath(mem.RootPath)
		fullRootVFS := joinDriveVFSPath(binding.Mount.VFSPath, cleanRoot)
		if s.cfg.VFS != nil && s.cfg.VFS.IsEncryptedPath(fullRootVFS) {
			return nil, nil, http.StatusBadRequest, "union_crypt_forbidden", "私密保险箱加密网盘或重叠加密子目录禁止加入多盘合并池"
		}
		if env, ok := s.loadCryptMountEnvelope(ctx, binding.Mount.ID); ok && env.Enabled {
			if unionMemberOverlapsCryptScope(cleanRoot, binding.Mount.RootID, env.ScopePrefix) {
				return nil, nil, http.StatusBadRequest, "union_crypt_forbidden", "私密保险箱加密网盘或重叠加密子目录禁止加入多盘合并池"
			}
		}
		if scopePrefix != "" && unionMemberOverlapsCryptScope(cleanRoot, binding.Mount.RootID, scopePrefix) {
			return nil, nil, http.StatusBadRequest, "union_crypt_forbidden", "私密保险箱加密网盘或重叠加密子目录禁止加入多盘合并池"
		}

		bindings = append(bindings, vfs.UnionMemberBinding{
			AccountID:     mem.AccountID,
			MountVFSPath:  binding.Mount.VFSPath,
			RootPath:      cleanRoot,
			Priority:      mem.Priority,
			ReadOnly:      mem.ReadOnly,
			MountReadOnly: binding.Mount.ReadOnly,
			Driver:        binding.Driver,
		})
	}
	return bindings, bindErrs, 0, "", ""
}

func (s *Server) handleListUnionPools(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	pools, err := s.cfg.Store.ListUnionPools(ctx)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	dtos := make([]UnionPoolDTO, 0, len(pools))
	for _, p := range pools {
		dto, convErr := toUnionPoolDTO(p)
		if convErr != nil {
			writeJSONError(w, http.StatusInternalServerError, convErr.Error())
			return
		}
		dtos = append(dtos, dto)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pools": dtos,
	})
}

func (s *Server) handleCreateUnionPool(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	var req struct {
		Name        string              `json:"name"`
		Members     []store.UnionMember `json:"members"`
		WritePolicy string              `json:"write_policy"`
		ReadPolicy  string              `json:"read_policy"`
		Enabled     *bool               `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "合并池配置参数格式非法")
		return
	}

	membersJSON, err := store.MarshalUnionMembers(req.Members)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	parsedMembers, err := store.ParseUnionMembers(membersJSON)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	if stCode, errCode, errMsg := s.validateUnionMembers(ctx, parsedMembers); stCode != 0 {
		writeJSONErrorWithCode(w, stCode, errCode, errMsg)
		return
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	created, err := s.cfg.Store.CreateUnionPool(ctx, store.UnionPool{
		Name:        req.Name,
		MembersJSON: membersJSON,
		WritePolicy: req.WritePolicy,
		ReadPolicy:  req.ReadPolicy,
		Enabled:     enabled,
	})
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	if created.Enabled {
		_, _ = s.saveWorkspaceDefaultLocation(ctx, WorkspaceDefaultLocationDTO{
			Kind:    "drive",
			DriveID: created.ID,
			Path:    "/",
		})
	}

	dto, err := toUnionPoolDTO(created)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.RecordAuditEvent("", "unions", "union_create", created.ID, 0, nil, created.Name)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handlePatchUnionPool(w http.ResponseWriter, r *http.Request, poolID string) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	existing, err := s.cfg.Store.GetUnionPool(ctx, poolID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	var req struct {
		Name        *string              `json:"name"`
		Members     *[]store.UnionMember `json:"members"`
		WritePolicy *string              `json:"write_policy"`
		ReadPolicy  *string              `json:"read_policy"`
		Enabled     *bool                `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "合并池更新参数格式非法")
		return
	}

	if req.Name != nil {
		existing.Name = *req.Name
	}
	if req.WritePolicy != nil {
		existing.WritePolicy = *req.WritePolicy
	}
	if req.ReadPolicy != nil {
		existing.ReadPolicy = *req.ReadPolicy
	}
	if req.Enabled != nil {
		existing.Enabled = *req.Enabled
	}
	if req.Members != nil {
		mJSON, mErr := store.MarshalUnionMembers(*req.Members)
		if mErr != nil {
			writeJSONError(w, http.StatusBadRequest, mErr.Error())
			return
		}
		existing.MembersJSON = mJSON
	}

	parsedMembers, err := store.ParseUnionMembers(existing.MembersJSON)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}
	if stCode, errCode, errMsg := s.validateUnionMembers(ctx, parsedMembers); stCode != 0 {
		writeJSONErrorWithCode(w, stCode, errCode, errMsg)
		return
	}

	updated, err := s.cfg.Store.UpdateUnionPool(ctx, existing)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errs.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeJSONError(w, status, err.Error())
		return
	}

	if !updated.Enabled {
		s.clearWorkspaceDefaultLocationIfDrive(ctx, updated.ID)
	}

	dto, err := toUnionPoolDTO(updated)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.RecordAuditEvent("", "unions", "union_update", updated.ID, 0, nil, updated.Name)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleDeleteUnionPool(w http.ResponseWriter, r *http.Request, poolID string) {
	if s.cfg.Store == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储服务未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	if err := s.cfg.Store.DeleteUnionPool(ctx, poolID); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	s.clearWorkspaceDefaultLocationIfDrive(ctx, poolID)
	s.deleteUnionRRCounter(poolID)
	s.RecordAuditEvent("", "unions", "union_delete", poolID, 0, nil, "")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"id": poolID,
	})
}

func (s *Server) handleListUnionFiles(w http.ResponseWriter, r *http.Request, poolID string) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或虚拟文件系统服务尚未就绪")
		return
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), unionListTimeout)
	defer cancel()

	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if hasDotDotSegment(rawPath) {
		writeJSONError(w, http.StatusBadRequest, "禁止合并池路径越界访问 (..)")
		return
	}
	relDir := normalizeBrowserVFSPath(rawPath)

	pool, err := s.cfg.Store.GetUnionPool(ctx, poolID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	members, err := store.ParseUnionMembers(pool.MembersJSON)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	bindings, bindErrs, stCode, errCode, errMsg := s.resolveUnionMemberBindings(ctx, members)
	if stCode != 0 {
		writeJSONErrorWithCode(w, stCode, errCode, errMsg)
		return
	}

	entries, listErrs, err := vfs.ListUnion(ctx, s.cfg.VFS, bindings, pool.ReadPolicy, relDir)
	s.RecordAuditEvent("", "unions", "union_ls", pool.ID+":"+relDir, time.Since(start), err, "")
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	allErrs := make([]vfs.UnionMemberError, 0, len(bindErrs)+len(listErrs))
	allErrs = append(allErrs, bindErrs...)
	allErrs = append(allErrs, listErrs...)
	if entries == nil {
		entries = []vfs.UnionEntry{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"pool_id":       pool.ID,
		"path":          relDir,
		"entries":       entries,
		"member_errors": allErrs,
	})
}

func joinUnionRelPath(rootPath, relDir string) string {
	cleanRoot := normalizeBrowserVFSPath(rootPath)
	cleanRel := normalizeBrowserVFSPath(relDir)
	if cleanRoot == "/" {
		return cleanRel
	}
	if cleanRel == "/" {
		return cleanRoot
	}
	return stdpath.Join(cleanRoot, strings.TrimPrefix(cleanRel, "/"))
}

func (s *Server) stageMultipartUploadToTemp(r *http.Request, part io.ReadCloser) (*os.File, int64, error) {
	stageDir := ""
	if s.cfg.VFS != nil {
		stageDir = s.cfg.VFS.StagingDir()
	}
	if strings.TrimSpace(stageDir) != "" {
		if err := os.MkdirAll(stageDir, 0o700); err != nil {
			stageDir = ""
		}
	}
	tmp, err := os.CreateTemp(stageDir, "rp-union-*.part")
	if err != nil {
		_ = part.Close()
		return nil, 0, err
	}
	_ = os.Chmod(tmp.Name(), 0o600)

	partCtx, partCancel := context.WithCancel(r.Context())
	idlePart := guard.NewIdleTimeoutReadCloser(part, partCancel, "union_upload_read", 30*time.Second)

	buf := make([]byte, unionUploadCopyBufBytes)
	written, copyErr := io.CopyBuffer(tmp, idlePart, buf)
	readTimedOut := partCtx.Err() != nil && r.Context().Err() == nil
	_ = idlePart.Close()
	partCancel()

	if copyErr != nil || readTimedOut {
		tmpName := tmp.Name()
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		if copyErr == nil && readTimedOut {
			return nil, written, errs.Wrap(errs.ErrNetwork, "unions", "union_upload_read", partCtx.Err())
		}
		return nil, written, copyErr
	}

	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		tmpName := tmp.Name()
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return nil, written, err
	}
	return tmp, written, nil
}

func (s *Server) handleUploadUnionFile(w http.ResponseWriter, r *http.Request, poolID string) {
	if s.cfg.Store == nil || s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "存储或虚拟文件系统服务尚未就绪")
		return
	}
	start := time.Now()
	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	pool, err := s.cfg.Store.GetUnionPool(metaCtx, poolID)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	members, err := store.ParseUnionMembers(pool.MembersJSON)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	bindings, bindErrs, stCode, errCode, errMsg := s.resolveUnionMemberBindings(metaCtx, members)
	if stCode != 0 {
		writeJSONErrorWithCode(w, stCode, errCode, errMsg)
		return
	}

	mr, err := r.MultipartReader()
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "请使用 multipart/form-data 流式上传文件")
		return
	}

	rawDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	rawPolicy := strings.TrimSpace(r.URL.Query().Get("on_conflict"))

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
		case formName != "file" && part.FileName() == "":
			_ = part.Close()
			continue
		}

		if hasDotDotSegment(rawDir) {
			_ = part.Close()
			writeJSONError(w, http.StatusBadRequest, "禁止合并池目标目录越界访问 (..)")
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

		if len(bindings) == 0 && len(bindErrs) > 0 {
			_ = part.Close()
			writeJSONError(w, http.StatusBadGateway, "合并池成员不可用: "+bindErrs[0].Error)
			return
		}

		target, selErr := vfs.SelectWriteTarget(metaCtx, bindings, pool.WritePolicy, s.unionRRCounter(pool.ID), storageQuotaAccountTimeout)
		if selErr != nil {
			_ = part.Close()
			writeJSONError(w, errs.HTTPStatus(selErr), selErr.Error())
			return
		}
		if s.cfg.VFS.IsEncryptedPath(target.TargetRootVFS) {
			_ = part.Close()
			writeJSONErrorWithCode(w, http.StatusBadRequest, "union_crypt_forbidden", "目标路径位于私密保险箱加密作用域，禁止写入")
			return
		}

		release, gateErr := s.acquireDriveUploadSlot(r.Context(), target.Binding.AccountID)
		if gateErr != nil {
			_ = part.Close()
			writeJSONError(w, http.StatusRequestTimeout, "等待上传并发槽位超时")
			return
		}
		defer release()

		combinedRel := joinUnionRelPath(target.Binding.RootPath, relDir)
		if dirErr := ensureVFSDirChain(metaCtx, s.cfg.VFS, target.Binding.MountVFSPath, combinedRel); dirErr != nil {
			_ = part.Close()
			writeJSONError(w, errs.HTTPStatus(dirErr), dirErr.Error())
			return
		}

		fullTargetVFSDir := joinDriveVFSPath(target.TargetRootVFS, relDir)
		finalName, finalVFSPath, skip, suggested, cErr := resolveVFSConflict(metaCtx, s.cfg.VFS, fullTargetVFSDir, winLeaf, policy)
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
		if s.cfg.VFS.IsEncryptedPath(finalVFSPath) {
			_ = part.Close()
			writeJSONErrorWithCode(w, http.StatusBadRequest, "union_crypt_forbidden", "目标路径位于私密保险箱加密作用域，禁止写入")
			return
		}
		if skip {
			_ = part.Close()
			relDst := stdpath.Join(relDir, winLeaf)
			s.RecordAuditEvent(target.Binding.AccountID, "unions", "union_upload", relDst, time.Since(start), nil, "pool="+pool.ID+",conflict=skip")
			s.recordVFSOpLog(r.Context(), "", "union_upload", relDst, finalVFSPath, nil, true)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":                true,
				"skipped":           true,
				"conflict_action":   conflictSkip,
				"pool_id":           pool.ID,
				"target_account_id": target.Binding.AccountID,
				"path":              relDst,
				"name":              winLeaf,
				"size":              0,
			})
			return
		}

		tmpFile, written, stageErr := s.stageMultipartUploadToTemp(r, part)
		relFinal := stdpath.Join(relDir, finalName)
		if stageErr != nil {
			s.RecordAuditEvent(target.Binding.AccountID, "unions", "union_upload", relFinal, time.Since(start), stageErr, "pool="+pool.ID)
			s.recordVFSOpLog(r.Context(), "", "union_upload", relFinal, finalVFSPath, stageErr, false)
			writeJSONError(w, errs.HTTPStatus(stageErr), stageErr.Error())
			return
		}

		putCtx, putCancel := context.WithCancel(r.Context())
		putErr := s.cfg.VFS.PutStream(putCtx, finalVFSPath, tmpFile, written, time.Now(), policy == conflictOverwrite)
		putCancel()
		tmpPath := tmpFile.Name()
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)

		s.RecordAuditEvent(target.Binding.AccountID, "unions", "union_upload", relFinal, time.Since(start), putErr, "pool="+pool.ID)
		s.recordVFSOpLog(r.Context(), "", "union_upload", relFinal, finalVFSPath, putErr, false)
		if putErr != nil {
			writeJSONError(w, errs.HTTPStatus(putErr), putErr.Error())
			return
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"pool_id":           pool.ID,
			"target_account_id": target.Binding.AccountID,
			"path":              relFinal,
			"name":              finalName,
			"size":              written,
			"conflict_action":   policy,
		})
		return
	}

	writeJSONError(w, http.StatusBadRequest, "未在 multipart 请求中找到有效的上传文件字段 (file)")
}
