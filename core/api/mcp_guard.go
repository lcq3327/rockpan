package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	stdpath "path"
	"path/filepath"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/mcp"
	"github.com/lcq3327/rockpan/core/vfs"
)

func mcpModeRank(mode string) int {
	switch mode {
	case mcpModeReadWrite:
		return 1
	case mcpModeFull:
		return 2
	default:
		return 0
	}
}

func (s *Server) mcpRequireMode(ctx context.Context, required, action string) error {
	if s.isVaultLocked() {
		return mcp.NewRPCError(mcp.CodeVaultLocked, "RockPan 保险箱已锁定，拒绝执行 MCP 操作", nil)
	}
	env := s.mcpEffectiveSettings(ctx)
	if mcpModeRank(env.Mode) < mcpModeRank(required) {
		return mcp.NewRPCError(
			mcp.CodePermissionDenied,
			"当前 MCP 权限档位 ("+env.Mode+") 不允许执行 "+action+"，需要至少 "+required+" 权限",
			nil,
		)
	}
	return nil
}

func (s *Server) mcpRequireDeleteGate(ctx context.Context, action string) error {
	if !s.isVFSDeleteAllowed(ctx) {
		return mcp.NewRPCError(
			mcp.CodePermissionDenied,
			"执行 "+action+" 需要先在 RockPan 设置中开启全局「云端删除保护开关」",
			nil,
		)
	}
	return nil
}

// mcpIsDriveCrypt 判断网盘账号是否启用了整盘透明加密（D-020）。
func (s *Server) mcpIsDriveCrypt(ctx context.Context, driveID string) bool {
	if s.cfg.Store == nil {
		return false
	}
	mounts, err := s.cfg.Store.ListMounts(ctx)
	if err != nil {
		return false
	}
	for _, m := range mounts {
		if m.AccountID != driveID {
			continue
		}
		if s.cfg.VFS != nil && s.cfg.VFS.IsEncryptedPath(m.VFSPath) {
			return true
		}
		if env, ok := s.loadCryptMountEnvelope(ctx, m.ID); ok && env.Enabled {
			scope, scErr := vfs.NormalizeCryptScopePrefix(env.ScopePrefix)
			if scErr != nil || scope == "" {
				return true
			}
		}
	}
	return false
}

// mcpIsVFSPathCrypt 统一判断给定 VFS 路径是否处于任何加密区、含密文构件或属于加密挂载。
func (s *Server) mcpIsVFSPathCrypt(ctx context.Context, vfsPath string) bool {
	clean := normalizeBrowserVFSPath(vfsPath)
	if hasCryptArtifactVFSPath(clean) {
		return true
	}
	if s.cfg.VFS != nil && s.cfg.VFS.IsEncryptedPath(clean) {
		return true
	}
	if s.isPathCryptConfiguredInStore(ctx, clean) {
		return true
	}
	return false
}

func (s *Server) mcpCheckDriveAllowed(ctx context.Context, driveID string) (vfs.MountBinding, error) {
	if s.isVaultLocked() {
		return vfs.MountBinding{}, mcp.NewRPCError(mcp.CodeVaultLocked, "RockPan 保险箱已锁定", nil)
	}
	cleanID := strings.TrimSpace(driveID)
	if cleanID == "" {
		return vfs.MountBinding{}, mcp.NewRPCError(mcp.CodeInvalidParams, "drive_id 不能为空", nil)
	}
	if s.mcpIsDriveCrypt(ctx, cleanID) {
		return vfs.MountBinding{}, mcp.NewRPCError(mcp.CodeCryptForbidden, "加密网盘（Crypt）永久禁止通过 MCP 访问", nil)
	}
	env := s.mcpEffectiveSettings(ctx)
	if env.RestrictDrives && !stringSliceContains(env.AllowedDriveIDs, cleanID) {
		return vfs.MountBinding{}, mcp.NewRPCError(mcp.CodeNotAllowed, "网盘不在 MCP 允许白名单内: "+cleanID, nil)
	}
	if s.cfg.VFS == nil {
		return vfs.MountBinding{}, errors.New("虚拟文件系统尚未初始化")
	}
	binding, _, _, err := s.ensureDriveVFSBinding(ctx, cleanID)
	if err != nil {
		return vfs.MountBinding{}, err
	}
	if s.mcpIsVFSPathCrypt(ctx, binding.Mount.VFSPath) {
		return vfs.MountBinding{}, mcp.NewRPCError(mcp.CodeCryptForbidden, "加密挂载点（Crypt）永久禁止通过 MCP 访问", nil)
	}
	return binding, nil
}

func (s *Server) mcpCheckCloudPathAllowed(ctx context.Context, driveID, relPath string) (vfs.MountBinding, string, error) {
	if hasDotDotSegment(relPath) {
		return vfs.MountBinding{}, "", mcp.NewRPCError(mcp.CodeNotAllowed, "禁止云端路径越界访问 (..)", nil)
	}
	binding, err := s.mcpCheckDriveAllowed(ctx, driveID)
	if err != nil {
		return vfs.MountBinding{}, "", err
	}
	cleanRel := normalizeBrowserVFSPath(relPath)
	var fullVFS string
	if cleanRel == "/" {
		fullVFS = binding.Mount.VFSPath
	} else {
		fullVFS = stdpath.Join(binding.Mount.VFSPath, strings.TrimPrefix(cleanRel, "/"))
	}
	if containsTrashPathSegment(fullVFS) {
		return vfs.MountBinding{}, "", mcp.NewRPCError(mcp.CodeNotAllowed, "禁止直接操作 .rockpan_trash 内部目录", nil)
	}
	if s.mcpIsVFSPathCrypt(ctx, fullVFS) {
		return vfs.MountBinding{}, "", mcp.NewRPCError(mcp.CodeCryptForbidden, "加密目录或文件（Crypt）永久禁止通过 MCP 访问", nil)
	}
	return binding, fullVFS, nil
}

func (s *Server) mcpCheckVFSPathAllowed(ctx context.Context, vfsPath string) (vfs.MountBinding, string, error) {
	if s.isVaultLocked() {
		return vfs.MountBinding{}, "", mcp.NewRPCError(mcp.CodeVaultLocked, "RockPan 保险箱已锁定", nil)
	}
	if hasDotDotSegment(vfsPath) {
		return vfs.MountBinding{}, "", mcp.NewRPCError(mcp.CodeNotAllowed, "禁止云端路径越界访问 (..)", nil)
	}
	clean := normalizeBrowserVFSPath(vfsPath)
	if clean == "/" {
		return vfs.MountBinding{}, "", mcp.NewRPCError(mcp.CodeNotAllowed, "不能直接操作虚拟根目录 /", nil)
	}
	if containsTrashPathSegment(clean) {
		return vfs.MountBinding{}, "", mcp.NewRPCError(mcp.CodeNotAllowed, "禁止直接操作 .rockpan_trash 内部目录", nil)
	}
	if s.mcpIsVFSPathCrypt(ctx, clean) {
		return vfs.MountBinding{}, "", mcp.NewRPCError(mcp.CodeCryptForbidden, "加密路径（Crypt）永久禁止通过 MCP 访问", nil)
	}
	if s.cfg.VFS == nil {
		return vfs.MountBinding{}, "", errors.New("虚拟文件系统尚未初始化")
	}
	binding, _, err := s.cfg.VFS.Resolve(clean)
	if err != nil {
		return vfs.MountBinding{}, "", err
	}
	if _, err := s.mcpCheckDriveAllowed(ctx, binding.Mount.AccountID); err != nil {
		return vfs.MountBinding{}, "", err
	}
	return binding, clean, nil
}

func (s *Server) mcpCheckLocalPathAllowed(ctx context.Context, rawPath string) (string, error) {
	env := s.mcpEffectiveSettings(ctx)
	if len(env.AllowedLocalDirs) == 0 {
		return "", mcp.NewRPCError(mcp.CodeNotAllowed, "MCP 本地目录白名单为空，默认禁止访问本机磁盘；请先在设置 → AI/MCP 接入中添加允许目录", nil)
	}
	cleanPath, stCode, errMsg := validateAutoRuleLocalSafePath(rawPath)
	if errMsg != "" {
		code := mcp.CodeNotAllowed
		if stCode == http.StatusBadRequest {
			code = mcp.CodeInvalidParams
		}
		return "", mcp.NewRPCError(code, errMsg, nil)
	}
	canonical, err := canonicalizeLocalWithAncestor(cleanPath)
	if err != nil {
		return "", mcp.NewRPCError(mcp.CodeInvalidParams, "无法规范化本地路径: "+rawPath, nil)
	}
	// 对解析软链接后的真实路径再次校验敏感目录红线。
	if _, _, errMsg := validateAutoRuleLocalSafePath(canonical); errMsg != "" {
		return "", mcp.NewRPCError(mcp.CodeNotAllowed, errMsg, nil)
	}
	for _, allowedRaw := range env.AllowedLocalDirs {
		allowedCanon, aErr := canonicalizeLocalWithAncestor(allowedRaw)
		if aErr != nil {
			continue
		}
		if isLocalSubpath(canonical, allowedCanon) {
			return canonical, nil
		}
	}
	return "", mcp.NewRPCError(mcp.CodeNotAllowed, "本地路径不在 MCP 允许目录白名单内: "+rawPath, nil)
}

func canonicalizeLocalWithAncestor(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if resolved, eErr := filepath.EvalSymlinks(abs); eErr == nil {
		return filepath.Clean(resolved), nil
	}
	var tail []string
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if resolved, eErr := filepath.EvalSymlinks(cur); eErr == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Clean(filepath.Join(parts...)), nil
		}
	}
}

func isLocalSubpath(target, root string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

func stringSliceContains(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func (s *Server) mcpRecordOp(ctx context.Context, opType, src, dst string, err error) {
	batchHex, hErr := randomHex(4)
	if hErr != nil {
		batchHex = "op"
	}
	batchID := "mcp-" + batchHex
	s.recordVFSOpLog(ctx, batchID, "mcp-"+opType, src, dst, err, false)
	s.RecordAuditEvent("", "mcp", "mcp_"+opType, src, 0, err, dst)
}

// memResponseWriter 为进程内复用已有 API Handler 提供轻量 ResponseWriter（不引入 httptest）。
type memResponseWriter struct {
	hdr    http.Header
	body   bytes.Buffer
	status int
}

func newMemResponseWriter() *memResponseWriter {
	return &memResponseWriter{hdr: make(http.Header), status: http.StatusOK}
}

func (w *memResponseWriter) Header() http.Header         { return w.hdr }
func (w *memResponseWriter) WriteHeader(statusCode int)  { w.status = statusCode }
func (w *memResponseWriter) Write(p []byte) (int, error) { return w.body.Write(p) }

func (s *Server) invokeInternalHandler(
	ctx context.Context,
	method string,
	target string,
	bodyObj any,
	fn func(w http.ResponseWriter, r *http.Request),
) (status int, rawBody []byte, err error) {
	var reader io.Reader
	if bodyObj != nil {
		b, mErr := json.Marshal(bodyObj)
		if mErr != nil {
			return 0, nil, mErr
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1"+target, reader)
	if err != nil {
		return 0, nil, err
	}
	if bodyObj != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rw := newMemResponseWriter()
	fn(rw, req)
	return rw.status, rw.body.Bytes(), nil
}

func mcpToolFromHTTPResult(status int, raw []byte) (mcp.ToolResult, error) {
	if status >= 200 && status < 300 {
		var pretty bytes.Buffer
		if json.Indent(&pretty, bytes.TrimSpace(raw), "", "  ") == nil {
			return mcp.TextResult(pretty.String()), nil
		}
		return mcp.TextResult(string(bytes.TrimSpace(raw))), nil
	}
	var errPayload struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	msg := strings.TrimSpace(string(raw))
	if json.Unmarshal(raw, &errPayload) == nil && errPayload.Error != "" {
		msg = errPayload.Error
	}
	if status == http.StatusForbidden {
		return mcp.ToolResult{}, mcp.NewRPCError(mcp.CodePermissionDenied, msg, nil)
	}
	if msg == "" {
		msg = "操作失败"
	}
	return mcp.ToolError(msg), nil
}

func mcpDriveRelPathFromVFS(mountVFS, fullVFS string) string {
	cleanMount := normalizeBrowserVFSPath(mountVFS)
	cleanFull := normalizeBrowserVFSPath(fullVFS)
	if cleanFull == cleanMount {
		return "/"
	}
	if strings.HasPrefix(cleanFull, cleanMount+"/") {
		return strings.TrimPrefix(cleanFull, cleanMount)
	}
	return cleanFull
}

func mcpContainsAnyCryptWord(s string) bool {
	return hasCryptArtifactVFSPath(s)
}

func mcpTimeoutCtx(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, d)
}
