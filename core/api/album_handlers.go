package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	stdpath "path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/vfs"
)

const (
	albumTimelineMaxDepth      = 4
	albumTimelineMaxImages     = 2000
	albumTimelineMaxDirs       = 500
	albumTimelineMaxExifProbes = 48
	albumTimelineExifBudget    = 3 * time.Second
)

// AlbumTimelineItemDTO 描述时间轴相册中的单张明文图片条目。
type AlbumTimelineItemDTO struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	MTime   int64  `json:"mtime"`
	TakenAt int64  `json:"taken_at,omitempty"`
}

// AlbumTimelineGroupDTO 描述按天倒序聚合的相册时间轴分组。
type AlbumTimelineGroupDTO struct {
	DateKey string                 `json:"date_key"`
	Label   string                 `json:"label"`
	Items   []AlbumTimelineItemDTO `json:"items"`
}

func isAlbumSupportedImageExt(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".jpg", ".jpeg", ".jpe", ".png", ".gif", ".webp", ".bmp", ".heic", ".avif", ".tiff":
		return true
	default:
		return false
	}
}

func isJPEGExtension(ext string) bool {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".jpg", ".jpeg", ".jpe":
		return true
	default:
		return false
	}
}

func (s *Server) detectCryptMountScope(ctx context.Context, binding vfs.MountBinding, scopePrefix string) (cryptEnabled bool, effScope string) {
	if env, ok := s.loadCryptMountEnvelope(ctx, binding.Mount.ID); ok && env.Enabled {
		cryptEnabled = true
		if scopePrefix == "" {
			scopePrefix = env.ScopePrefix
		}
	}
	if scopePrefix != "" {
		cryptEnabled = true
	}
	if cd, ok := binding.Driver.(*vfs.CryptDriver); ok && cd != nil {
		cryptEnabled = true
		if scopePrefix == "" {
			scopePrefix = cd.ScopePrefix()
		}
	}
	return cryptEnabled, scopePrefix
}

func (s *Server) readJPEGExifInMemory(ctx context.Context, binding vfs.MountBinding, fullVFSPath string) (PhotoExifDTO, bool, error) {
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
		return PhotoExifDTO{}, false, err
	}
	opener := vfs.NewHTTPRangeOpener(s.archiveRoundTripper(), lk)
	if opener == nil {
		return PhotoExifDTO{}, false, nil
	}

	streamCtx, streamCancel := context.WithTimeout(routeCtx, 15*time.Second)
	defer streamCancel()

	rc, err := opener(streamCtx, 0, exifMaxReadBytes)
	if err != nil {
		return PhotoExifDTO{}, false, err
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, streamCancel, "drive_exif", 15*time.Second)
	defer idleRC.Close()

	head, err := io.ReadAll(io.LimitReader(idleRC, exifMaxReadBytes))
	if err != nil {
		return PhotoExifDTO{}, false, err
	}
	dto, ok := ParseJPEGExif(head)
	return dto, ok, nil
}

func (s *Server) handleDrivePhotoEXIF(w http.ResponseWriter, r *http.Request, driveID string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")

	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统未初始化")
		return
	}
	relPath, errCode, errMsg := validateDriveFileQueryPath(r.URL.Query().Get("path"), "请指定图片文件路径")
	if errMsg != "" {
		writeJSONError(w, errCode, errMsg)
		return
	}

	metaCtx, metaCancel := context.WithTimeout(r.Context(), vfsMetaOpTimeout)
	defer metaCancel()

	binding, _, scopePrefix, err := s.ensureDriveVFSBinding(metaCtx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	// D-020 加密隔离：无论明文或 Crypt 路径，EXIF 提取严禁写入本地磁盘缓存或元数据索引；
	// 仅对请求的文件流前 64 KiB 做纯内存解析。
	_, _ = s.detectCryptMountScope(metaCtx, binding, scopePrefix)
	fullVFSPath := joinDriveVFSPath(binding.Mount.VFSPath, relPath)

	ent, err := s.cfg.VFS.Stat(metaCtx, fullVFSPath)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if ent.IsDir {
		writeJSONError(w, http.StatusBadRequest, "不能读取文件夹的 EXIF 信息")
		return
	}

	ext := strings.ToLower(stdpath.Ext(relPath))
	if ent.Size == 0 || (ext != "" && !isJPEGExtension(ext)) {
		writeJSON(w, http.StatusOK, map[string]any{
			"exif":      PhotoExifDTO{},
			"supported": false,
		})
		return
	}

	dto, ok, err := s.readJPEGExifInMemory(metaCtx, binding, fullVFSPath)
	if err != nil {
		writeJSONError(w, errs.HTTPStatus(err), err.Error())
		return
	}
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"exif":      PhotoExifDTO{},
			"supported": false,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"exif":      dto,
		"supported": true,
	})
}

func (s *Server) handleDriveAlbumTimeline(w http.ResponseWriter, r *http.Request, driveID string) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")

	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统未初始化")
		return
	}

	rawDir := strings.TrimSpace(r.URL.Query().Get("dir"))
	if hasDotDotSegment(rawDir) {
		writeJSONError(w, http.StatusBadRequest, "禁止云端路径越界访问 (..)")
		return
	}
	relDir := normalizeBrowserVFSPath(rawDir)

	ctx, cancel := context.WithTimeout(r.Context(), vfsBrowserListTimeout)
	defer cancel()

	binding, _, scopePrefix, err := s.ensureDriveVFSBinding(ctx, driveID)
	if err != nil {
		writeAPIStatusError(w, err)
		return
	}

	cryptEnabled, effScope := s.detectCryptMountScope(ctx, binding, scopePrefix)
	encryptedIsolated := cryptEnabled

	startFullVFS := joinDriveVFSPath(binding.Mount.VFSPath, relDir)
	if s.cfg.VFS.IsEncryptedPath(startFullVFS) || isPathInCryptScope(cryptEnabled, effScope, relDir) {
		writeJSON(w, http.StatusOK, map[string]any{
			"groups":             []AlbumTimelineGroupDTO{},
			"encrypted_isolated": true,
		})
		return
	}

	type dirNode struct {
		relDir string
		depth  int
	}
	queue := []dirNode{{relDir: relDir, depth: 0}}
	visited := map[string]bool{relDir: true}
	collected := make([]AlbumTimelineItemDTO, 0, 64)

	for len(queue) > 0 {
		if ctx.Err() != nil || len(collected) >= albumTimelineMaxImages {
			break
		}
		cur := queue[0]
		queue = queue[1:]

		curFullVFS := joinDriveVFSPath(binding.Mount.VFSPath, cur.relDir)
		if s.cfg.VFS.IsEncryptedPath(curFullVFS) || isPathInCryptScope(cryptEnabled, effScope, cur.relDir) {
			encryptedIsolated = true
			continue
		}

		listCtx, listCancel := context.WithTimeout(ctx, vfsMetaOpTimeout)
		entries, lErr := s.cfg.VFS.List(listCtx, curFullVFS)
		listCancel()
		if lErr != nil {
			if cur.depth == 0 {
				writeJSONError(w, errs.HTTPStatus(lErr), lErr.Error())
				return
			}
			continue
		}

		for _, ent := range entries {
			if ent.Name == "." || ent.Name == ".." {
				continue
			}
			entRel := normalizeBrowserVFSPath(driveRelPathFromVFS(binding.Mount.VFSPath, ent.Path))
			entFullVFS := joinDriveVFSPath(binding.Mount.VFSPath, entRel)

			// D-020: 严格排除任意加密路径及系统软回收站隐藏目录。
			if s.cfg.VFS.IsEncryptedPath(ent.Path) ||
				s.cfg.VFS.IsEncryptedPath(entFullVFS) ||
				isPathInCryptScope(cryptEnabled, effScope, entRel) {
				encryptedIsolated = true
				continue
			}
			if ent.Name == ".rockpan_trash" || strings.HasPrefix(entRel, "/.rockpan_trash/") || entRel == "/.rockpan_trash" {
				continue
			}

			if ent.IsDir {
				if cur.depth+1 <= albumTimelineMaxDepth && len(visited) < albumTimelineMaxDirs && !visited[entRel] {
					visited[entRel] = true
					queue = append(queue, dirNode{relDir: entRel, depth: cur.depth + 1})
				}
				continue
			}

			if !isAlbumSupportedImageExt(stdpath.Ext(ent.Name)) {
				continue
			}

			var mtime int64
			if !ent.ModTime.IsZero() {
				mtime = ent.ModTime.Unix()
			}
			collected = append(collected, AlbumTimelineItemDTO{
				Path:  entRel,
				Name:  ent.Name,
				Size:  ent.Size,
				MTime: mtime,
			})
			if len(collected) >= albumTimelineMaxImages {
				break
			}
		}
	}

	// 对明文 JPEG 图片在有界时间和并发预算内尝试纯内存读取 EXIF 拍摄时间，超时或无 EXIF 自动回退 ModTime。
	s.enrichTimelineJPEGExif(ctx, binding, collected)

	groups := buildAlbumTimelineGroups(collected)
	writeJSON(w, http.StatusOK, map[string]any{
		"groups":             groups,
		"encrypted_isolated": encryptedIsolated,
	})
}

func (s *Server) enrichTimelineJPEGExif(ctx context.Context, binding vfs.MountBinding, items []AlbumTimelineItemDTO) {
	var jpegIndices []int
	for i := range items {
		if items[i].Size > 0 && isJPEGExtension(stdpath.Ext(items[i].Name)) {
			jpegIndices = append(jpegIndices, i)
			if len(jpegIndices) >= albumTimelineMaxExifProbes {
				break
			}
		}
	}
	if len(jpegIndices) == 0 {
		return
	}

	probeCtx, cancel := context.WithTimeout(ctx, albumTimelineExifBudget)
	defer cancel()

	jobs := make(chan int, len(jpegIndices))
	for _, idx := range jpegIndices {
		jobs <- idx
	}
	close(jobs)

	workers := 4
	if len(jpegIndices) < workers {
		workers = len(jpegIndices)
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if probeCtx.Err() != nil {
					return
				}
				fullVFS := joinDriveVFSPath(binding.Mount.VFSPath, items[idx].Path)
				dto, ok, err := s.readJPEGExifInMemory(probeCtx, binding, fullVFS)
				if err != nil || !ok || dto.DateTimeOriginal == "" {
					continue
				}
				if ts, tsOK := ParseExifTimeUnix(dto.DateTimeOriginal); tsOK {
					items[idx].TakenAt = ts
				}
			}
		}()
	}
	wg.Wait()
}

func albumDateKeyAndLabel(ts int64) (string, string) {
	if ts <= 0 {
		return "unknown", "未知日期"
	}
	tm := time.Unix(ts, 0).In(time.Local)
	return tm.Format("2006-01-02"), fmt.Sprintf("%d年%d月%d日", tm.Year(), int(tm.Month()), tm.Day())
}

func albumEffectiveTimestamp(it AlbumTimelineItemDTO) int64 {
	if it.TakenAt > 0 {
		return it.TakenAt
	}
	return it.MTime
}

func buildAlbumTimelineGroups(items []AlbumTimelineItemDTO) []AlbumTimelineGroupDTO {
	if len(items) == 0 {
		return []AlbumTimelineGroupDTO{}
	}

	groupMap := make(map[string]*AlbumTimelineGroupDTO, 16)
	for _, it := range items {
		ts := albumEffectiveTimestamp(it)
		dateKey, label := albumDateKeyAndLabel(ts)
		grp, exists := groupMap[dateKey]
		if !exists {
			grp = &AlbumTimelineGroupDTO{
				DateKey: dateKey,
				Label:   label,
				Items:   make([]AlbumTimelineItemDTO, 0, 8),
			}
			groupMap[dateKey] = grp
		}
		grp.Items = append(grp.Items, it)
	}

	groups := make([]AlbumTimelineGroupDTO, 0, len(groupMap))
	for _, grp := range groupMap {
		sort.Slice(grp.Items, func(i, j int) bool {
			ti := albumEffectiveTimestamp(grp.Items[i])
			tj := albumEffectiveTimestamp(grp.Items[j])
			if ti != tj {
				return ti > tj
			}
			ni := strings.ToLower(grp.Items[i].Name)
			nj := strings.ToLower(grp.Items[j].Name)
			if ni != nj {
				return ni < nj
			}
			return grp.Items[i].Path < grp.Items[j].Path
		})
		groups = append(groups, *grp)
	}

	sort.Slice(groups, func(i, j int) bool {
		ki, kj := groups[i].DateKey, groups[j].DateKey
		if ki == "unknown" {
			return false
		}
		if kj == "unknown" {
			return true
		}
		return ki > kj
	})

	return groups
}
