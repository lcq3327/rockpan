package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	stdpath "path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/vfs"
)

const archiveExtractBatchMaxEntries = 2000

type archiveExtractRequest struct {
	ArchivePath   string   `json:"archive_path"`
	Entries       []string `json:"entries"`
	TargetKind    string   `json:"target_kind"`
	TargetDriveID string   `json:"target_drive_id"`
	TargetDir     string   `json:"target_dir"`
	OnConflict    string   `json:"on_conflict"`
}

type archiveResolvedSource struct {
	Binding   vfs.MountBinding
	RelPath   string
	FullVFS   string
	FileName  string
	Format    vfs.ArchiveFormat
	Size      int64
	ModTime   time.Time
	Opener    vfs.RangeOpener
}

func (s *Server) archiveRoundTripper() http.RoundTripper {
	if s != nil && s.cfg.DriverMgr != nil && s.cfg.DriverMgr.Transport() != nil {
		return s.cfg.DriverMgr.Transport()
	}
	if s != nil && s.cfg.OAuthHTTPClient != nil && s.cfg.OAuthHTTPClient.Transport != nil {
		return s.cfg.OAuthHTTPClient.Transport
	}
	return nil
}

func writeArchiveError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, vfs.ErrArchiveSlip):
		writeJSONErrorWithCode(w, http.StatusBadRequest, "archive_slip", err.Error())
	case errors.Is(err, vfs.ErrArchiveBomb):
		writeJSONErrorWithCode(w, http.StatusUnprocessableEntity, "archive_bomb", err.Error())
	case errors.Is(err, vfs.ErrArchiveUnsupported):
		writeJSONErrorWithCode(w, http.StatusUnsupportedMediaType, "archive_unsupported", err.Error())
	case errors.Is(err, vfs.ErrArchiveEntryNotFound):
		writeJSONErrorWithCode(w, http.StatusNotFound, "archive_entry_not_found", err.Error())
	case errors.Is(err, errs.ErrIsDir):
		writeJSONErrorWithCode(w, http.StatusBadRequest, "entry_is_dir", "不能直接打开或预览归档内的文件夹")
	default:
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
	}
}

func (s *Server) resolveArchiveSource(ctx context.Context, driveID, rawPath string) (archiveResolvedSource, int, string, string, error) {
	if s.cfg.VFS == nil {
		return archiveResolvedSource{}, http.StatusServiceUnavailable, "", "虚拟文件系统未初始化", nil
	}
	relPath, errCode, errMsg := validateDriveFileQueryPath(rawPath, "请指定归档文件路径")
	if errMsg != "" {
		return archiveResolvedSource{}, errCode, "", errMsg, nil
	}

	fileName := stdpath.Base(relPath)
	format, ok := vfs.DetectArchiveFormat(fileName)
	if !ok {
		return archiveResolvedSource{}, http.StatusUnsupportedMediaType, "archive_unsupported", "仅支持在线浏览或按需解压 .zip / .tar / .tar.gz / .tgz 归档文件", nil
	}

	binding, _, _, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		return archiveResolvedSource{}, 0, "", "", err
	}
	fullVFSPath := joinDriveVFSPath(binding.Mount.VFSPath, relPath)

	ent, err := s.cfg.VFS.Stat(ctx, fullVFSPath)
	if err != nil {
		return archiveResolvedSource{}, errs.HTTPStatus(err), "", err.Error(), nil
	}
	if ent.IsDir {
		return archiveResolvedSource{}, http.StatusBadRequest, "entry_is_dir", "归档路径不能是文件夹", nil
	}

	drvName := ""
	if binding.Driver != nil {
		drvName = binding.Driver.DriverName()
	}
	route := driver.AccountRoute{
		AccountID:  binding.Mount.AccountID,
		DriverName: drvName,
	}
	routeCtx := driver.WithAccountRoute(ctx, route)
	lk, _, err := s.cfg.VFS.ResolveLink(routeCtx, fullVFSPath, make(http.Header))
	if err != nil {
		return archiveResolvedSource{}, errs.HTTPStatus(err), "", err.Error(), nil
	}

	size := ent.Size
	if size <= 0 && lk != nil {
		size = lk.ContentLength
	}
	rawOpener := vfs.NewHTTPRangeOpener(s.archiveRoundTripper(), lk)
	if rawOpener == nil {
		return archiveResolvedSource{}, http.StatusUnsupportedMediaType, "archive_unsupported", "当前网盘驱动不支持分片范围读取归档文件", nil
	}
	opener := func(opCtx context.Context, start, length int64) (io.ReadCloser, error) {
		return rawOpener(driver.WithAccountRoute(opCtx, route), start, length)
	}

	return archiveResolvedSource{
		Binding:  binding,
		RelPath:  relPath,
		FullVFS:  fullVFSPath,
		FileName: fileName,
		Format:   format,
		Size:     size,
		ModTime:  ent.ModTime,
		Opener:   opener,
	}, 0, "", "", nil
}

func (s *Server) handleArchiveList(w http.ResponseWriter, r *http.Request, driveID string) {
	start := time.Now()
	metaCtx, cancel := context.WithTimeout(r.Context(), vfs.ArchiveListTimeout)
	defer cancel()

	src, errStatus, errCode, errMsg, apiErr := s.resolveArchiveSource(metaCtx, driveID, r.URL.Query().Get("path"))
	if apiErr != nil {
		writeAPIStatusError(w, apiErr)
		return
	}
	if errStatus != 0 {
		if errCode != "" {
			writeJSONErrorWithCode(w, errStatus, errCode, errMsg)
		} else {
			writeJSONError(w, errStatus, errMsg)
		}
		return
	}

	res, err := vfs.ListArchive(metaCtx, src.FileName, src.Size, src.Opener)
	s.RecordAuditEvent(src.Binding.Mount.AccountID, "drives", "archive_ls", src.RelPath, time.Since(start), err, "")
	if err != nil {
		writeArchiveError(w, err)
		return
	}
	if res.Entries == nil {
		res.Entries = []vfs.ArchiveEntry{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"drive_id":     driveID,
		"archive_path": src.RelPath,
		"format":       res.Format,
		"truncated":    res.Truncated,
		"entries":      res.Entries,
		"bytes_read":   res.BytesRead,
		"range_calls":  res.RangeCalls,
	})
}

func isForbiddenArchivePreviewExt(name string) bool {
	switch strings.ToLower(stdpath.Ext(strings.TrimSpace(name))) {
	case ".html", ".htm", ".xhtml", ".svg":
		return true
	default:
		return false
	}
}

func (s *Server) handleArchivePreview(w http.ResponseWriter, r *http.Request, driveID string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("Cache-Control", "private, no-store")

	start := time.Now()
	rawEntry := strings.TrimSpace(r.URL.Query().Get("entry"))
	if rawEntry == "" {
		writeJSONError(w, http.StatusBadRequest, "请指定压缩包内的成员文件路径")
		return
	}
	cleanEntry, slipErr := vfs.SanitizeArchiveMemberPath(rawEntry)
	if slipErr != nil {
		writeArchiveError(w, slipErr)
		return
	}

	entryBase := stdpath.Base(cleanEntry)
	if isForbiddenArchivePreviewExt(entryBase) {
		writeJSONErrorWithCode(w, http.StatusUnsupportedMediaType, "archive_preview_blocked", "出于安全考虑，禁止在线预览 HTML 或 SVG 脚本型文件")
		return
	}
	spec, allowed := classifyPreviewFile(entryBase)
	if !allowed {
		writeJSONErrorWithCode(w, http.StatusUnsupportedMediaType, "archive_preview_unsupported", "该压缩包成员文件格式暂不支持在线预览，请按需解压后查看")
		return
	}

	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfs.ArchiveListTimeout)
	defer metaCancel()

	src, errStatus, errCode, errMsg, apiErr := s.resolveArchiveSource(metaCtx, driveID, r.URL.Query().Get("path"))
	if apiErr != nil {
		writeAPIStatusError(w, apiErr)
		return
	}
	if errStatus != 0 {
		if errCode != "" {
			writeJSONErrorWithCode(w, errStatus, errCode, errMsg)
		} else {
			writeJSONError(w, errStatus, errMsg)
		}
		return
	}

	streamCtx, streamCancel := context.WithCancel(r.Context())
	defer streamCancel()

	rc, entMeta, err := vfs.OpenArchiveEntry(streamCtx, src.FileName, src.Size, src.Opener, cleanEntry, vfs.ArchiveMaxExtractBytes)
	s.RecordAuditEvent(src.Binding.Mount.AccountID, "drives", "archive_preview", src.RelPath+"#"+cleanEntry, time.Since(start), err, "")
	if err != nil {
		writeArchiveError(w, err)
		return
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "archive_preview", vfs.ArchiveListTimeout)
	defer idleRC.Close()

	if entMeta.Size > spec.maxBytes {
		writeJSONErrorWithCode(w, http.StatusRequestEntityTooLarge, "archive_preview_too_large", fmt.Sprintf("压缩包成员体积超过在线预览安全上限 (%d MiB)", spec.maxBytes/(1024*1024)))
		return
	}

	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", spec.mimeType)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": entryBase}))
		if entMeta.Size >= 0 {
			w.Header().Set("Content-Length", strconv.FormatInt(entMeta.Size, 10))
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	sniffBuf := make([]byte, 512)
	sniffN, sniffErr := io.ReadFull(idleRC, sniffBuf)
	if sniffErr != nil && !errors.Is(sniffErr, io.EOF) && !errors.Is(sniffErr, io.ErrUnexpectedEOF) {
		writeArchiveError(w, sniffErr)
		return
	}
	sniff := sniffBuf[:sniffN]
	if spec.kind != "markdown" && looksLikeScriptableMarkup(sniff) {
		writeJSONErrorWithCode(w, http.StatusUnsupportedMediaType, "archive_preview_blocked", "安全拦截：压缩包成员内容疑似脚本或 HTML/SVG 标记")
		return
	}

	// 文本类预览先在受控 512 KiB 上限内读完，确保任何中途解压膨胀或截断错误都能在写回 200 前精准返回错误状态码。
	if spec.kind == "text" || spec.kind == "markdown" || spec.kind == "json" {
		rest, rdErr := io.ReadAll(io.LimitReader(idleRC, spec.maxBytes-int64(len(sniff))+1))
		if rdErr != nil {
			writeArchiveError(w, rdErr)
			return
		}
		if int64(len(sniff))+int64(len(rest)) > spec.maxBytes {
			writeJSONErrorWithCode(w, http.StatusRequestEntityTooLarge, "archive_preview_too_large", "文本内容超出在线预览上限")
			return
		}
		w.Header().Set("Content-Type", spec.mimeType)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": entryBase}))
		w.Header().Set("Content-Length", strconv.Itoa(len(sniff)+len(rest)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(sniff)
		if len(rest) > 0 {
			_, _ = w.Write(rest)
		}
		return
	}

	w.Header().Set("Content-Type", spec.mimeType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": entryBase}))
	if entMeta.Size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(entMeta.Size, 10))
	}
	w.WriteHeader(http.StatusOK)
	if len(sniff) > 0 {
		_, _ = w.Write(sniff)
	}
	if !errors.Is(sniffErr, io.EOF) && !errors.Is(sniffErr, io.ErrUnexpectedEOF) {
		copyBuf := make([]byte, previewCopyBufBytes)
		_, _ = io.CopyBuffer(w, idleRC, copyBuf)
	}
}

func expandArchiveExtractEntries(ctx context.Context, src archiveResolvedSource, rawEntries []string) ([]string, int, string, error) {
	reqSet := make([]string, 0, len(rawEntries))
	seenReq := make(map[string]struct{}, len(rawEntries))
	for _, raw := range rawEntries {
		clean, err := vfs.SanitizeArchiveMemberPath(raw)
		if err != nil {
			return nil, 0, "", err
		}
		if _, dup := seenReq[clean]; dup {
			continue
		}
		seenReq[clean] = struct{}{}
		reqSet = append(reqSet, clean)
	}
	if len(reqSet) == 0 {
		return nil, http.StatusBadRequest, "请至少选择一个要解压的归档成员文件", nil
	}

	// 单文件 ZIP 快速探测：若只请求单个常规文件可直接打开检验，仅在遇到目录或未命中时回退枚举归档目录树。
	if len(reqSet) == 1 && src.Format == vfs.ArchiveFormatZip {
		testCtx, testCancel := context.WithTimeout(ctx, vfs.ArchiveListTimeout)
		rc, _, openErr := vfs.OpenArchiveEntry(testCtx, src.FileName, src.Size, src.Opener, reqSet[0], vfs.ArchiveMaxExtractBytes)
		if openErr == nil {
			_ = rc.Close()
			testCancel()
			return reqSet, 0, "", nil
		}
		testCancel()
		if !errors.Is(openErr, errs.ErrIsDir) && !errors.Is(openErr, vfs.ErrArchiveEntryNotFound) {
			return nil, 0, "", openErr
		}
	}

	listRes, err := vfs.ListArchive(ctx, src.FileName, src.Size, src.Opener)
	if err != nil {
		return nil, 0, "", err
	}
	fileSet := make(map[string]struct{}, len(listRes.Entries))
	dirSet := make(map[string]struct{}, 16)
	allFiles := make([]string, 0, len(listRes.Entries))
	for _, ent := range listRes.Entries {
		if ent.IsDir {
			dirSet[ent.Path] = struct{}{}
		} else {
			fileSet[ent.Path] = struct{}{}
			allFiles = append(allFiles, ent.Path)
		}
	}

	expanded := make([]string, 0, len(reqSet))
	seenOut := make(map[string]struct{}, len(reqSet))
	addOut := func(p string) error {
		if _, exists := seenOut[p]; exists {
			return nil
		}
		if len(expanded) >= archiveExtractBatchMaxEntries {
			return fmt.Errorf("单次按需解压最多支持 %d 个文件", archiveExtractBatchMaxEntries)
		}
		seenOut[p] = struct{}{}
		expanded = append(expanded, p)
		return nil
	}

	for _, target := range reqSet {
		if _, isFile := fileSet[target]; isFile {
			if err := addOut(target); err != nil {
				return nil, http.StatusBadRequest, err.Error(), nil
			}
			continue
		}
		prefix := target + "/"
		matchedAny := false
		for _, f := range allFiles {
			if strings.HasPrefix(f, prefix) {
				matchedAny = true
				if err := addOut(f); err != nil {
					return nil, http.StatusBadRequest, err.Error(), nil
				}
			}
		}
		if matchedAny {
			continue
		}
		if _, isEmptyDir := dirSet[target]; isEmptyDir {
			continue
		}
		return nil, 0, "", vfs.ErrArchiveEntryNotFound
	}
	return expanded, 0, "", nil
}

func stageArchiveEntryToTemp(ctx context.Context, src archiveResolvedSource, memberPath, tempDir, pattern string) (*os.File, int64, time.Time, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	rc, entMeta, err := vfs.OpenArchiveEntry(streamCtx, src.FileName, src.Size, src.Opener, memberPath, vfs.ArchiveMaxExtractBytes)
	if err != nil {
		return nil, 0, time.Time{}, err
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, cancel, "archive_extract", vfs.ArchiveListTimeout)
	defer idleRC.Close()

	tmpFile, err := os.CreateTemp(tempDir, pattern)
	if err != nil {
		return nil, 0, time.Time{}, err
	}

	buf := make([]byte, previewCopyBufBytes)
	written, copyErr := io.CopyBuffer(tmpFile, io.LimitReader(idleRC, vfs.ArchiveMaxExtractBytes+1), buf)
	if copyErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpFile.Name())
		return nil, 0, time.Time{}, copyErr
	}
	if written > vfs.ArchiveMaxExtractBytes {
		_ = tmpFile.Close()
		_ = os.Remove(tmpFile.Name())
		return nil, 0, time.Time{}, vfs.ErrArchiveBomb
	}
	if _, seekErr := tmpFile.Seek(0, io.SeekStart); seekErr != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpFile.Name())
		return nil, 0, time.Time{}, seekErr
	}

	modTime := time.Now()
	if entMeta.ModTime > 0 {
		modTime = time.Unix(entMeta.ModTime, 0)
	}
	return tmpFile, written, modTime, nil
}

func resolveSafeLocalExtractRoot(rawDir string) (string, int, string) {
	cleanBaseDir, errCode, errMsg := validateAndCleanLocalPath(rawDir)
	if errMsg != "" {
		return "", errCode, errMsg
	}

	customKey := cleanCustomVaultKeyPath()
	protectedDirs := protectedRockPanDataDirs()
	if isForbiddenRockPanLocalPathFast(cleanBaseDir, customKey, protectedDirs) {
		return "", http.StatusForbidden, "出于安全与防自锁考虑，禁止解压到 RockPan 核心数据或系统受保护目录"
	}

	// 在创建目录前先解析最深已存在祖先的真实符号链接路径，防止通过软链接跳入系统敏感区。
	probe := cleanBaseDir
	for {
		if _, statErr := os.Lstat(probe); statErr == nil {
			if realProbe, evalErr := filepath.EvalSymlinks(probe); evalErr == nil {
				if isForbiddenRockPanLocalPathFast(realProbe, customKey, protectedDirs) {
					return "", http.StatusForbidden, "目标路径解析后命中系统或核心受保护目录，已拦截解压"
				}
			}
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}

	if mkErr := os.MkdirAll(cleanBaseDir, 0o755); mkErr != nil {
		return "", http.StatusBadRequest, "无法创建本地解压目标目录: " + mkErr.Error()
	}

	realBaseDir, evalErr := filepath.EvalSymlinks(cleanBaseDir)
	if evalErr != nil {
		return "", http.StatusBadRequest, "无法解析本地解压目标目录: " + evalErr.Error()
	}
	if isForbiddenRockPanLocalPathFast(realBaseDir, customKey, protectedDirs) {
		return "", http.StatusForbidden, "目标路径解析后命中系统或核心受保护目录，已拦截解压"
	}
	info, statErr := os.Stat(realBaseDir)
	if statErr != nil || !info.IsDir() {
		return "", http.StatusBadRequest, "本地解压目标路径必须是一个有效文件夹"
	}
	return realBaseDir, 0, ""
}

func nextUniqueLocalFilePath(dirPath, leafName string) (string, string, error) {
	ext := filepath.Ext(leafName)
	stem := strings.TrimSuffix(leafName, ext)
	if stem == "" {
		stem = "file"
	}
	for idx := 1; idx <= 9999; idx++ {
		candName := fmt.Sprintf("%s (%d)%s", stem, idx, ext)
		candPath := filepath.Join(dirPath, candName)
		if _, err := os.Lstat(candPath); errors.Is(err, os.ErrNotExist) {
			return candName, candPath, nil
		}
	}
	return "", "", fmt.Errorf("本地同名文件序号已达上限: %s", leafName)
}

func sanitizeLocalMemberSegments(memberRel string) ([]string, error) {
	parts := strings.Split(memberRel, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		cleanSeg := strings.TrimSpace(vfs.ToWindowsName(seg))
		cleanSeg = strings.TrimRight(cleanSeg, ". ")
		if cleanSeg == "" || cleanSeg == "." || cleanSeg == ".." {
			cleanSeg = "_"
		}
		out = append(out, cleanSeg)
	}
	if len(out) == 0 {
		return nil, vfs.ErrArchiveSlip
	}
	return out, nil
}

func (s *Server) handleArchiveExtract(w http.ResponseWriter, r *http.Request, driveID string) {
	start := time.Now()
	var req archiveExtractRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "按需解压请求参数格式非法")
		return
	}

	targetKind := strings.ToLower(strings.TrimSpace(req.TargetKind))
	if targetKind != "cloud" && targetKind != "local" {
		writeJSONError(w, http.StatusBadRequest, "target_kind 仅支持 cloud 或 local")
		return
	}
	policy, policyErr := normalizeConflictPolicy(req.OnConflict, conflictRename)
	if policyErr != nil {
		writeJSONError(w, http.StatusBadRequest, policyErr.Error())
		return
	}
	if len(req.Entries) == 0 {
		writeJSONError(w, http.StatusBadRequest, "请至少选择一个要解压的归档成员")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()

	src, errStatus, errCode, errMsg, apiErr := s.resolveArchiveSource(ctx, driveID, req.ArchivePath)
	if apiErr != nil {
		writeAPIStatusError(w, apiErr)
		return
	}
	if errStatus != 0 {
		if errCode != "" {
			writeJSONErrorWithCode(w, errStatus, errCode, errMsg)
		} else {
			writeJSONError(w, errStatus, errMsg)
		}
		return
	}

	entries, expStatus, expMsg, expErr := expandArchiveExtractEntries(ctx, src, req.Entries)
	if expErr != nil {
		writeArchiveError(w, expErr)
		return
	}
	if expStatus != 0 {
		writeJSONError(w, expStatus, expMsg)
		return
	}

	batchSuffix, _ := randomHex(6)
	batchID := "arx-" + batchSuffix
	if batchSuffix == "" {
		batchID = fmt.Sprintf("arx-%d", time.Now().UnixNano())
	}

	switch targetKind {
	case "cloud":
		s.extractArchiveToCloud(w, ctx, src, req, entries, policy, batchID, start)
	case "local":
		s.extractArchiveToLocal(w, ctx, src, req, entries, policy, batchID, start)
	}
}

func (s *Server) extractArchiveToCloud(w http.ResponseWriter, ctx context.Context, src archiveResolvedSource, req archiveExtractRequest, entries []string, policy, batchID string, start time.Time) {
	dstDriveID := strings.TrimSpace(req.TargetDriveID)
	if dstDriveID == "" {
		writeJSONError(w, http.StatusBadRequest, "解压到云端时必须指定目标网盘 target_drive_id")
		return
	}
	if hasDotDotSegment(req.TargetDir) {
		writeJSONError(w, http.StatusBadRequest, "云端目标目录路径包含非法越界段 (..)")
		return
	}
	targetDirRel := normalizeBrowserVFSPath(req.TargetDir)

	dstBind, _, _, err := s.ensureDriveVFSBinding(ctx, dstDriveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}
	if st, code, msg := s.checkVFSBindingPermission(ctx, dstBind, "upload"); st != 0 {
		writeJSONErrorWithCode(w, st, code, msg)
		return
	}
	if err := ensureVFSDirChain(ctx, s.cfg.VFS, dstBind.Mount.VFSPath, targetDirRel); err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}

	releaseSlot, slotErr := s.acquireDriveUploadSlot(ctx, dstBind.Mount.AccountID)
	if slotErr != nil {
		writeJSONError(w, http.StatusRequestTimeout, "请求已取消")
		return
	}
	defer releaseSlot()

	extracted := 0
	skipped := 0

	for _, memberRel := range entries {
		subDir := stdpath.Dir(memberRel)
		leafName := stdpath.Base(memberRel)
		entryDstRelDir := targetDirRel
		if subDir != "." && subDir != "" {
			entryDstRelDir = normalizeBrowserVFSPath(stdpath.Join(targetDirRel, subDir))
			if err := ensureVFSDirChain(ctx, s.cfg.VFS, dstBind.Mount.VFSPath, entryDstRelDir); err != nil {
				writeJSONError(w, errs.HTTPStatus(err), err.Error())
				return
			}
		}

		dstDirVFS := joinDriveVFSPath(dstBind.Mount.VFSPath, entryDstRelDir)
		_, finalVFSPath, skip, suggested, cErr := resolveVFSConflict(ctx, s.cfg.VFS, dstDirVFS, leafName, policy)
		if cErr != nil {
			if policy == conflictAsk && (errors.Is(cErr, errs.ErrConflict) || errors.Is(cErr, errs.ErrAlreadyExists)) {
				if strings.TrimSpace(suggested) == "" {
					ext := stdpath.Ext(leafName)
					stem := strings.TrimSuffix(leafName, ext)
					suggested = fmt.Sprintf("%s (1)%s", stem, ext)
				}
				if finalVFSPath == "" {
					finalVFSPath = stdpath.Join(dstDirVFS, leafName)
				}
				writeConflictJSON(w, finalVFSPath, suggested)
				return
			}
			writeJSONError(w, errs.HTTPStatus(cErr), cErr.Error())
			return
		}
		if skip {
			if policy == conflictAsk {
				writeConflictJSON(w, finalVFSPath, suggested)
				return
			}
			skipped++
			s.recordVFSOpLog(ctx, batchID, "archive_extract", src.FullVFS+"#"+memberRel, finalVFSPath, nil, true)
			continue
		}

		tmpFile, actualSize, modTime, stageErr := stageArchiveEntryToTemp(ctx, src, memberRel, "", "rp-arx-*")
		if stageErr != nil {
			s.recordVFSOpLog(ctx, batchID, "archive_extract", src.FullVFS+"#"+memberRel, finalVFSPath, stageErr, false)
			writeArchiveError(w, stageErr)
			return
		}

		putCtx, putCancel := context.WithTimeout(ctx, 5*time.Minute)
		putErr := s.cfg.VFS.PutStream(putCtx, finalVFSPath, tmpFile, actualSize, modTime, policy == conflictOverwrite)
		putCancel()
		tmpPath := tmpFile.Name()
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)

		s.recordVFSOpLog(ctx, batchID, "archive_extract", src.FullVFS+"#"+memberRel, finalVFSPath, putErr, false)
		if putErr != nil {
			writeJSONError(w, errs.HTTPStatus(putErr), putErr.Error())
			return
		}
		extracted++
	}

	s.RecordAuditEvent(src.Binding.Mount.AccountID, "drives", "archive_extract_cloud", src.RelPath, time.Since(start), nil, fmt.Sprintf("extracted=%d skipped=%d", extracted, skipped))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"batch_id":   batchID,
		"extracted":  extracted,
		"skipped":    skipped,
		"target_dir": targetDirRel,
	})
}

func (s *Server) extractArchiveToLocal(w http.ResponseWriter, ctx context.Context, src archiveResolvedSource, req archiveExtractRequest, entries []string, policy, batchID string, start time.Time) {
	realBaseDir, errStatus, errMsg := resolveSafeLocalExtractRoot(req.TargetDir)
	if errStatus != 0 {
		writeJSONError(w, errStatus, errMsg)
		return
	}

	customKey := cleanCustomVaultKeyPath()
	protectedDirs := protectedRockPanDataDirs()
	extracted := 0
	skipped := 0

	for _, memberRel := range entries {
		segs, segErr := sanitizeLocalMemberSegments(memberRel)
		if segErr != nil {
			writeArchiveError(w, segErr)
			return
		}
		leafName := segs[len(segs)-1]
		subSegs := segs[:len(segs)-1]

		targetParent := realBaseDir
		if len(subSegs) > 0 {
			targetParent = filepath.Join(append([]string{realBaseDir}, subSegs...)...)
			if !isSameOrSubLocalPath(targetParent, realBaseDir) {
				writeArchiveError(w, vfs.ErrArchiveSlip)
				return
			}
			if mkErr := os.MkdirAll(targetParent, 0o755); mkErr != nil {
				writeJSONError(w, http.StatusInternalServerError, "创建本地子目录失败: "+mkErr.Error())
				return
			}
		}

		realParent, evalErr := filepath.EvalSymlinks(targetParent)
		if evalErr != nil || !isSameOrSubLocalPath(realParent, realBaseDir) || isForbiddenRockPanLocalPathFast(realParent, customKey, protectedDirs) {
			writeArchiveError(w, vfs.ErrArchiveSlip)
			return
		}

		targetPath := filepath.Join(realParent, leafName)
		if info, statErr := os.Lstat(targetPath); statErr == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				writeJSONErrorWithCode(w, http.StatusBadRequest, "archive_slip", "目标路径为符号链接，已禁止解压覆盖: "+targetPath)
				return
			}
			if info.IsDir() {
				if policy == conflictAsk {
					_, suggestedPath, uErr := nextUniqueLocalFilePath(realParent, leafName)
					if uErr != nil {
						writeJSONError(w, http.StatusConflict, uErr.Error())
						return
					}
					writeConflictJSON(w, targetPath, filepath.Base(suggestedPath))
					return
				}
				if policy == conflictSkip || policy == conflictOverwrite {
					skipped++
					s.recordVFSOpLog(ctx, batchID, "archive_extract", src.FullVFS+"#"+memberRel, targetPath, nil, true)
					continue
				}
				_, targetPath, statErr = nextUniqueLocalFilePath(realParent, leafName)
				if statErr != nil {
					writeJSONError(w, http.StatusConflict, statErr.Error())
					return
				}
			} else {
				switch policy {
				case conflictAsk:
					suggestedName, _, uErr := nextUniqueLocalFilePath(realParent, leafName)
					if uErr != nil {
						writeJSONError(w, http.StatusConflict, uErr.Error())
						return
					}
					writeConflictJSON(w, targetPath, suggestedName)
					return
				case conflictSkip:
					skipped++
					s.recordVFSOpLog(ctx, batchID, "archive_extract", src.FullVFS+"#"+memberRel, targetPath, nil, true)
					continue
				case conflictRename:
					_, newPath, uErr := nextUniqueLocalFilePath(realParent, leafName)
					if uErr != nil {
						writeJSONError(w, http.StatusConflict, uErr.Error())
						return
					}
					targetPath = newPath
				}
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			writeJSONError(w, http.StatusInternalServerError, statErr.Error())
			return
		}

		localTmp, _, modTime, stageErr := stageArchiveEntryToTemp(ctx, src, memberRel, realParent, ".rp-arx-*")
		if stageErr != nil {
			s.recordVFSOpLog(ctx, batchID, "archive_extract", src.FullVFS+"#"+memberRel, targetPath, stageErr, false)
			writeArchiveError(w, stageErr)
			return
		}
		localTmpPath := localTmp.Name()
		syncErr := localTmp.Sync()
		_ = localTmp.Close()
		if syncErr != nil {
			_ = os.Remove(localTmpPath)
			writeJSONError(w, http.StatusInternalServerError, "写入本地解压文件失败: "+syncErr.Error())
			return
		}
		_ = os.Chtimes(localTmpPath, modTime, modTime)
		if renameErr := os.Rename(localTmpPath, targetPath); renameErr != nil {
			_ = os.Remove(localTmpPath)
			s.recordVFSOpLog(ctx, batchID, "archive_extract", src.FullVFS+"#"+memberRel, targetPath, renameErr, false)
			writeJSONError(w, http.StatusInternalServerError, "完成本地解压落地失败: "+renameErr.Error())
			return
		}

		s.recordVFSOpLog(ctx, batchID, "archive_extract", src.FullVFS+"#"+memberRel, targetPath, nil, false)
		extracted++
	}

	s.RecordAuditEvent(src.Binding.Mount.AccountID, "drives", "archive_extract_local", src.RelPath, time.Since(start), nil, fmt.Sprintf("extracted=%d skipped=%d", extracted, skipped))
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"batch_id":   batchID,
		"extracted":  extracted,
		"skipped":    skipped,
		"target_dir": realBaseDir,
	})
}
