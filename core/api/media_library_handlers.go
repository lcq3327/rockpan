package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	stdpath "path"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/guard"
	"github.com/lcq3327/rockpan/core/medialib"
	"github.com/lcq3327/rockpan/core/store"
)

const (
	prefMediaLibrarySources = "media.library.sources.v1"
	prefMediaLibraryIndex   = "media.library.index.v1"

	maxLibrarySources         = 32
	maxLibraryScanDepth       = 4
	maxLibraryVideosPerScan   = 2000
	maxLibraryNFOReadsPerScan = 150
	maxLibraryItemsStored     = 600
	libraryNFOTimeout         = 6 * time.Second
)

func (s *Server) loadMediaLibrarySourcesLocked(ctx context.Context) ([]medialib.LibrarySource, error) {
	if s.cfg.Store == nil {
		return nil, nil
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefMediaLibrarySources)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var out []medialib.LibrarySource
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil, nil
	}
	return out, nil
}

func (s *Server) saveMediaLibrarySourcesLocked(ctx context.Context, list []medialib.LibrarySource) error {
	if s.cfg.Store == nil {
		return nil
	}
	if list == nil {
		list = []medialib.LibrarySource{}
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefMediaLibrarySources, string(data))
}

func (s *Server) loadMediaLibraryIndexLocked(ctx context.Context) (medialib.LibraryIndex, error) {
	if s.cfg.Store == nil {
		return medialib.LibraryIndex{}, nil
	}
	raw, err := s.cfg.Store.GetPref(ctx, prefMediaLibraryIndex)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return medialib.LibraryIndex{}, nil
		}
		return medialib.LibraryIndex{}, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return medialib.LibraryIndex{}, nil
	}
	var idx medialib.LibraryIndex
	if json.Unmarshal([]byte(raw), &idx) != nil {
		return medialib.LibraryIndex{}, nil
	}
	return idx, nil
}

func (s *Server) saveMediaLibraryIndexLocked(ctx context.Context, idx medialib.LibraryIndex) error {
	if s.cfg.Store == nil {
		return nil
	}
	if len(idx.Items) > maxLibraryItemsStored {
		idx.Items = idx.Items[:maxLibraryItemsStored]
	}
	data, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	return s.cfg.Store.SetPref(ctx, prefMediaLibraryIndex, string(data))
}

func (s *Server) isWholeDriveEncryptedInStore(ctx context.Context, driveID string) bool {
	if s.cfg.Store == nil {
		return false
	}
	mounts, err := s.cfg.Store.ListMounts(ctx)
	if err != nil {
		return false
	}
	for _, m := range mounts {
		if m.AccountID == driveID || m.ID == driveID {
			if env, ok := s.loadCryptMountEnvelope(ctx, m.ID); ok && env.Enabled {
				scope := strings.TrimSpace(env.ScopePrefix)
				if scope == "" || scope == "/" {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) isDriveOrPathCryptIsolated(ctx context.Context, driveID, relPath string) bool {
	if s.isWholeDriveEncryptedInStore(ctx, driveID) {
		return true
	}
	cleanRel := normalizeBrowserVFSPath(relPath)
	if cleanRel == "/" {
		return false
	}
	if s.isDriveRelPathEncryptedLocal(ctx, driveID, cleanRel) {
		return true
	}
	if s.cfg.Store != nil {
		if mounts, err := s.cfg.Store.ListMounts(ctx); err == nil {
			for _, m := range mounts {
				if m.AccountID == driveID || m.ID == driveID {
					full := joinDriveVFSPath(m.VFSPath, cleanRel)
					if s.isPathCryptConfiguredInStore(ctx, full) {
						return true
					}
				}
			}
		}
	}
	return false
}

func (s *Server) buildVisibleLibrarySources(ctx context.Context, raw []medialib.LibrarySource, metaMap map[string]quickAccessDriveMeta) []medialib.LibrarySource {
	out := make([]medialib.LibrarySource, 0, len(raw))
	for _, src := range raw {
		dm, ok := metaMap[src.DriveID]
		if !ok {
			continue
		}
		if s.isDriveOrPathCryptIsolated(ctx, src.DriveID, src.Path) {
			continue
		}
		label := strings.TrimSpace(dm.Name)
		if label == "" {
			label = strings.TrimSpace(dm.Title)
		}
		if label == "" {
			label = src.DriveID
		}
		item := src
		item.DriveLabel = label
		out = append(out, item)
	}
	return out
}

func (s *Server) handleListMediaLibrarySources(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	s.mediaLibMu.Lock()
	raw, err := s.loadMediaLibrarySourcesLocked(ctx)
	s.mediaLibMu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	metaMap := s.buildQuickAccessDriveMetaMap(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"sources": s.buildVisibleLibrarySources(ctx, raw, metaMap),
	})
}

func (s *Server) handleAddMediaLibrarySource(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DriveID string `json:"drive_id"`
		Path    string `json:"path"`
		Name    string `json:"name"`
		Kind    string `json:"kind"` // auto | movie | series
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "添加影视库目录参数非法")
		return
	}
	driveID := strings.TrimSpace(req.DriveID)
	if driveID == "" {
		writeJSONError(w, http.StatusBadRequest, "drive_id 不能为空")
		return
	}
	if hasDotDotSegment(req.Path) {
		writeJSONError(w, http.StatusBadRequest, "禁止添加包含 .. 越界片段的目录")
		return
	}
	cleanPath := normalizeBrowserVFSPath(req.Path)
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = "auto"
	}
	if kind != "auto" && kind != "movie" && kind != "series" {
		writeJSONError(w, http.StatusBadRequest, "kind 仅支持 auto / movie / series")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	metaMap := s.buildQuickAccessDriveMetaMap(ctx)
	dm, exists := metaMap[driveID]
	if !exists {
		writeJSONError(w, http.StatusNotFound, "目标网盘不存在或不可用")
		return
	}
	if s.isDriveOrPathCryptIsolated(ctx, driveID, cleanPath) {
		writeJSONError(w, http.StatusBadRequest, "影视库仅支持非加密网盘目录，已拒绝添加加密目录")
		return
	}
	if s.cfg.VFS != nil {
		for _, b := range s.cfg.VFS.ListMounts() {
			if b.Mount.AccountID == driveID || b.Mount.ID == driveID {
				full := joinDriveVFSPath(b.Mount.VFSPath, cleanPath)
				if s.cfg.VFS.IsEncryptedPath(full) || s.isPathCryptConfiguredInStore(ctx, full) {
					writeJSONError(w, http.StatusBadRequest, "影视库仅支持非加密网盘目录，已拒绝添加加密目录")
					return
				}
			}
		}
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		if cleanPath == "/" {
			name = strings.TrimSpace(dm.Name)
		} else {
			name = stdpath.Base(cleanPath)
		}
	}
	if name == "" {
		name = "影视目录"
	}
	label := strings.TrimSpace(dm.Name)
	if label == "" {
		label = strings.TrimSpace(dm.Title)
	}
	if label == "" {
		label = driveID
	}

	sum := sha256.Sum256([]byte(driveID + "|" + cleanPath))
	srcID := "lib-" + hex.EncodeToString(sum[:6])
	newSrc := medialib.LibrarySource{
		ID:         srcID,
		DriveID:    driveID,
		DriveLabel: label,
		Path:       cleanPath,
		Name:       name,
		Kind:       kind,
		CreatedAt:  time.Now().Unix(),
	}

	s.mediaLibMu.Lock()
	existing, err := s.loadMediaLibrarySourcesLocked(ctx)
	if err != nil {
		s.mediaLibMu.Unlock()
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	replaced := false
	for i := range existing {
		if existing[i].ID == srcID || (existing[i].DriveID == driveID && normalizeBrowserVFSPath(existing[i].Path) == cleanPath) {
			newSrc.ID = existing[i].ID
			newSrc.CreatedAt = existing[i].CreatedAt
			existing[i] = newSrc
			replaced = true
			break
		}
	}
	if !replaced {
		if len(existing) >= maxLibrarySources {
			s.mediaLibMu.Unlock()
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("最多支持配置 %d 个影视库目录", maxLibrarySources))
			return
		}
		existing = append(existing, newSrc)
	}
	err = s.saveMediaLibrarySourcesLocked(ctx, existing)
	s.mediaLibMu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.RecordAuditEvent(driveID, "media_library", "add_source", cleanPath, 0, nil, "kind="+kind)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"source": newSrc,
	})
}

func (s *Server) handleDeleteMediaLibrarySource(w http.ResponseWriter, r *http.Request, id string) {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		writeJSONError(w, http.StatusBadRequest, "source id 不能为空")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	s.mediaLibMu.Lock()
	existing, err := s.loadMediaLibrarySourcesLocked(ctx)
	if err != nil {
		s.mediaLibMu.Unlock()
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	next := make([]medialib.LibrarySource, 0, len(existing))
	removed := false
	for _, src := range existing {
		if src.ID == cleanID {
			removed = true
			continue
		}
		next = append(next, src)
	}
	if err := s.saveMediaLibrarySourcesLocked(ctx, next); err != nil {
		s.mediaLibMu.Unlock()
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if removed {
		idx, _ := s.loadMediaLibraryIndexLocked(ctx)
		pruned := pruneIndexByRemovedSources(idx, map[string]bool{cleanID: true})
		_ = s.saveMediaLibraryIndexLocked(ctx, pruned)
	}
	s.mediaLibMu.Unlock()

	s.RecordAuditEvent("", "media_library", "delete_source", "/", 0, nil, "id="+cleanID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func pruneIndexByRemovedSources(idx medialib.LibraryIndex, removed map[string]bool) medialib.LibraryIndex {
	var items []medialib.LibraryItem
	totalMovies := 0
	totalSeries := 0
	totalEpisodes := 0
	for _, it := range idx.Items {
		keptSrcs := make([]string, 0, len(it.SourceIDs))
		for _, sid := range it.SourceIDs {
			if !removed[sid] {
				keptSrcs = append(keptSrcs, sid)
			}
		}
		if len(keptSrcs) == 0 {
			continue
		}
		it.SourceIDs = keptSrcs
		if it.Kind == "movie" {
			totalMovies++
		} else {
			totalSeries++
			totalEpisodes += it.TotalEpisodes
		}
		items = append(items, it)
	}
	idx.Items = items
	idx.TotalMovies = totalMovies
	idx.TotalSeries = totalSeries
	idx.TotalEpisodes = totalEpisodes
	return idx
}

func (s *Server) readSmallVFSFile(ctx context.Context, fullVFSPath string, maxBytes int64) ([]byte, error) {
	if s.cfg.VFS == nil {
		return nil, errors.New("vfs unavailable")
	}
	fCtx, cancel := context.WithTimeout(ctx, libraryNFOTimeout)
	defer cancel()

	lk, _, err := s.cfg.VFS.ResolveLink(fCtx, fullVFSPath, make(http.Header))
	if err != nil {
		return nil, err
	}
	if lk.OpenRange == nil {
		return nil, errors.New("driver does not support range read")
	}
	if lk.ContentLength > maxBytes {
		return nil, errors.New("file too large")
	}
	rc, err := lk.OpenRange(fCtx, 0, maxBytes+1)
	if err != nil {
		return nil, err
	}
	idleRC := guard.NewIdleTimeoutReadCloser(rc, cancel, "media_lib_nfo", libraryNFOTimeout)
	defer idleRC.Close()
	buf, err := io.ReadAll(io.LimitReader(idleRC, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(buf)) > maxBytes {
		return nil, errors.New("file exceeds cap")
	}
	return buf, nil
}

func dirBaseName(p string) string {
	clean := normalizeBrowserVFSPath(p)
	if clean == "/" {
		return ""
	}
	return stdpath.Base(clean)
}

func (s *Server) handleScanMediaLibrary(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SourceID string `json:"source_id"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 8*1024)).Decode(&req)
	}
	filterSourceID := strings.TrimSpace(req.SourceID)

	if s.cfg.VFS == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "虚拟文件系统未初始化")
		return
	}

	s.mediaLibScanMu.Lock()
	defer s.mediaLibScanMu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 150*time.Second)
	defer cancel()

	s.mediaLibMu.Lock()
	rawSources, err := s.loadMediaLibrarySourcesLocked(ctx)
	s.mediaLibMu.Unlock()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	metaMap := s.buildQuickAccessDriveMetaMap(ctx)
	visibleSources := s.buildVisibleLibrarySources(ctx, rawSources, metaMap)

	targets := visibleSources
	if filterSourceID != "" {
		targets = nil
		for _, src := range visibleSources {
			if src.ID == filterSourceID {
				targets = append(targets, src)
				break
			}
		}
		if len(targets) == 0 {
			writeJSONError(w, http.StatusNotFound, "未找到指定的可扫描影视库目录")
			return
		}
	}

	type dirInfo struct {
		driveID      string
		driveLabel   string
		sourceID     string
		mountVFS     string
		relDir       string
		forceKind    string
		images       []medialib.DirEntryRef
		tvShowNFO    string
		movieNFO     string
		nfoByStem    map[string]string
		posterPath   string
		backdropPath string
	}

	dirMetaByKey := make(map[string]*dirInfo)
	nfoQueue := make(map[string]string) // fullVFSPath -> cacheKey (driveID|relPath)
	rawVideos := make([]medialib.ScannedVideoInput, 0, 64)
	type pendingVideoRef struct {
		idx         int
		dirKey      string
		parentKey   string
		videoStem   string
		seasonNum   int
		videoNFOKey string
	}
	pendingVideos := make([]pendingVideoRef, 0, 64)

	for _, src := range targets {
		binding, _, _, bErr := s.ensureDriveVFSBinding(ctx, src.DriveID)
		if bErr != nil {
			continue
		}
		type queueItem struct {
			relPath string
			depth   int
		}
		q := []queueItem{{relPath: normalizeBrowserVFSPath(src.Path), depth: 0}}
		visited := make(map[string]bool)

		for len(q) > 0 && len(rawVideos) < maxLibraryVideosPerScan {
			cur := q[0]
			q = q[1:]
			if visited[cur.relPath] {
				continue
			}
			visited[cur.relPath] = true

			fullVFS := joinDriveVFSPath(binding.Mount.VFSPath, cur.relPath)
			if s.cfg.VFS.IsEncryptedPath(fullVFS) || s.isPathCryptConfiguredInStore(ctx, fullVFS) {
				continue
			}

			entries, lErr := s.cfg.VFS.List(ctx, fullVFS)
			if lErr != nil {
				continue
			}

			dKey := src.DriveID + "|" + cur.relPath
			di := &dirInfo{
				driveID:    src.DriveID,
				driveLabel: src.DriveLabel,
				sourceID:   src.ID,
				mountVFS:   binding.Mount.VFSPath,
				relDir:     cur.relPath,
				forceKind:  src.Kind,
				nfoByStem:  make(map[string]string),
			}
			var videoEntries []struct {
				name    string
				relPath string
				size    int64
				mtime   int64
			}

			for _, e := range entries {
				name := strings.TrimSpace(e.Name)
				if name == "" || strings.HasPrefix(name, ".") {
					continue
				}
				childRel := normalizeBrowserVFSPath(stdpath.Join(cur.relPath, name))
				childFullVFS := joinDriveVFSPath(binding.Mount.VFSPath, childRel)
				if s.cfg.VFS.IsEncryptedPath(childFullVFS) || s.isPathCryptConfiguredInStore(ctx, childFullVFS) {
					continue
				}
				if e.IsDir {
					if cur.depth < maxLibraryScanDepth {
						q = append(q, queueItem{relPath: childRel, depth: cur.depth + 1})
					}
					continue
				}
				lowName := strings.ToLower(name)
				switch {
				case medialib.IsImageFileName(name):
					di.images = append(di.images, medialib.DirEntryRef{Name: name, Path: childRel})
				case strings.HasSuffix(lowName, ".nfo"):
					nfoKey := src.DriveID + "|" + childRel
					if len(nfoQueue) < maxLibraryNFOReadsPerScan {
						nfoQueue[childFullVFS] = nfoKey
					}
					switch lowName {
					case "tvshow.nfo":
						di.tvShowNFO = nfoKey
					case "movie.nfo":
						di.movieNFO = nfoKey
					default:
						stem := strings.ToLower(strings.TrimSuffix(name, stdpath.Ext(name)))
						di.nfoByStem[stem] = nfoKey
					}
				case medialib.IsVideoFileName(name):
					videoEntries = append(videoEntries, struct {
						name    string
						relPath string
						size    int64
						mtime   int64
					}{name: name, relPath: childRel, size: e.Size, mtime: e.ModTime.Unix()})
				}
			}

			di.posterPath, di.backdropPath = medialib.MatchArtwork(di.images, "", 0)
			dirMetaByKey[dKey] = di

			parentRel := normalizeBrowserVFSPath(stdpath.Dir(cur.relPath))
			parentKey := src.DriveID + "|" + parentRel
			parentName := dirBaseName(cur.relPath)
			grandName := dirBaseName(parentRel)

			for _, ve := range videoEntries {
				if len(rawVideos) >= maxLibraryVideosPerScan {
					break
				}
				vStem := strings.ToLower(strings.TrimSuffix(ve.name, stdpath.Ext(ve.name)))
				parsed := medialib.ParseVideoFile(ve.name, parentName, grandName, src.Kind)
				vPoster, vBackdrop := medialib.MatchArtwork(di.images, vStem, parsed.Season)
				vNFOKey := di.nfoByStem[vStem]
				if vNFOKey == "" && !parsed.IsSeries && di.movieNFO != "" {
					vNFOKey = di.movieNFO
				}
				idx := len(rawVideos)
				rawVideos = append(rawVideos, medialib.ScannedVideoInput{
					SourceID:       src.ID,
					DriveID:        src.DriveID,
					DriveLabel:     src.DriveLabel,
					DirPath:        cur.relPath,
					GrandParentDir: grandName,
					ParentDir:      parentName,
					VideoPath:      ve.relPath,
					FileName:       ve.name,
					Size:           ve.size,
					ModTime:        ve.mtime,
					ForceKind:      src.Kind,
					PosterPath:     vPoster,
					BackdropPath:   vBackdrop,
					SeasonPoster:   di.posterPath,
				})
				pendingVideos = append(pendingVideos, pendingVideoRef{
					idx:         idx,
					dirKey:      dKey,
					parentKey:   parentKey,
					videoStem:   vStem,
					seasonNum:   parsed.Season,
					videoNFOKey: vNFOKey,
				})
			}
		}
	}

	// 有界并发（4 worker）读取并解析本地 .nfo 元数据
	type nfoJob struct {
		fullVFS string
		key     string
	}
	jobs := make([]nfoJob, 0, len(nfoQueue))
	for fullVFS, key := range nfoQueue {
		jobs = append(jobs, nfoJob{fullVFS: fullVFS, key: key})
	}
	parsedNFOs := make(map[string]medialib.NFOMetadata)
	var nfoMu sync.Mutex
	var wg sync.WaitGroup
	jobCh := make(chan nfoJob, len(jobs))
	for _, j := range jobs {
		jobCh <- j
	}
	close(jobCh)
	workers := 4
	if len(jobs) < workers {
		workers = len(jobs)
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobCh {
				raw, rErr := s.readSmallVFSFile(ctx, j.fullVFS, medialib.MaxNFOBytes)
				if rErr != nil {
					continue
				}
				if meta, ok := medialib.ParseNFO(raw); ok {
					nfoMu.Lock()
					parsedNFOs[j.key] = meta
					nfoMu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	// 回填上级目录的 tvshow.nfo / poster.jpg / fanart.jpg（支撑 Show/Season 1/S01E01 布局）
	for _, pv := range pendingVideos {
		rv := &rawVideos[pv.idx]
		curDir := dirMetaByKey[pv.dirKey]
		parDir := dirMetaByKey[pv.parentKey]
		if curDir != nil {
			if curDir.tvShowNFO != "" {
				if m, ok := parsedNFOs[curDir.tvShowNFO]; ok {
					mc := m
					rv.ShowNFO = &mc
				}
			}
			if rv.ShowPoster == "" {
				rv.ShowPoster = curDir.posterPath
			}
			if rv.ShowBackdrop == "" {
				rv.ShowBackdrop = curDir.backdropPath
			}
		}
		if parDir != nil {
			if rv.ShowNFO == nil && parDir.tvShowNFO != "" {
				if m, ok := parsedNFOs[parDir.tvShowNFO]; ok {
					mc := m
					rv.ShowNFO = &mc
				}
			}
			if sp, sb := medialib.MatchArtwork(parDir.images, "", pv.seasonNum); sp != "" || sb != "" {
				if rv.SeasonPoster == "" && pv.seasonNum > 0 {
					rv.SeasonPoster = sp
				}
				if rv.ShowPoster == "" {
					rv.ShowPoster = parDir.posterPath
				}
				if rv.ShowBackdrop == "" {
					rv.ShowBackdrop = firstStr(sb, parDir.backdropPath)
				}
			}
		}
		if pv.videoNFOKey != "" {
			if m, ok := parsedNFOs[pv.videoNFOKey]; ok {
				mc := m
				rv.VideoNFO = &mc
			}
		}
	}

	nowSec := time.Now().Unix()
	newIdx := medialib.BuildLibraryIndex(rawVideos, nowSec)

	s.mediaLibMu.Lock()
	if err := s.saveMediaLibraryIndexLocked(ctx, newIdx); err != nil {
		s.mediaLibMu.Unlock()
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mediaLibMu.Unlock()

	s.RecordAuditEvent("", "media_library", "scan", "/", 0, nil,
		fmt.Sprintf("sources=%d movies=%d series=%d eps=%d nfo=%d", len(targets), newIdx.TotalMovies, newIdx.TotalSeries, newIdx.TotalEpisodes, len(parsedNFOs)))
	s.writeEnrichedMediaLibrary(w, ctx, "", "", "")
}

func firstStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (s *Server) handleGetMediaLibrary(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	kind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
	driveID := strings.TrimSpace(r.URL.Query().Get("drive_id"))
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	s.writeEnrichedMediaLibrary(w, ctx, kind, driveID, query)
}

func (s *Server) writeEnrichedMediaLibrary(w http.ResponseWriter, ctx context.Context, kind, driveID, query string) {
	s.mediaLibMu.Lock()
	rawSources, _ := s.loadMediaLibrarySourcesLocked(ctx)
	idx, _ := s.loadMediaLibraryIndexLocked(ctx)
	s.mediaLibMu.Unlock()

	s.mediaProgressMu.Lock()
	rawResumes, _ := s.loadMediaResumeListLocked(ctx)
	rawMetas, _ := s.loadMediaMetaListLocked(ctx)
	s.mediaProgressMu.Unlock()

	metaMap := s.buildQuickAccessDriveMetaMap(ctx)
	visibleSources := s.buildVisibleLibrarySources(ctx, rawSources, metaMap)
	driveLabelByID := make(map[string]string, len(metaMap))
	for id, dm := range metaMap {
		if s.isWholeDriveEncryptedInStore(ctx, id) {
			continue
		}
		lbl := strings.TrimSpace(dm.Name)
		if lbl == "" {
			lbl = strings.TrimSpace(dm.Title)
		}
		if lbl == "" {
			lbl = id
		}
		driveLabelByID[id] = lbl
	}

	// 读取时再次严格剔除已删除或后续改为加密作用域的条目
	filteredItems := make([]medialib.LibraryItem, 0, len(idx.Items))
	isArtworkValid := func(artDriveID, artPath string) bool {
		if artPath == "" {
			return false
		}
		if artDriveID == "" {
			return false
		}
		if _, ok := driveLabelByID[artDriveID]; !ok {
			return false
		}
		return !s.isDriveOrPathCryptIsolated(ctx, artDriveID, artPath)
	}
	for _, it := range idx.Items {
		if it.Kind == "movie" {
			if _, ok := driveLabelByID[it.DriveID]; !ok {
				continue
			}
			if s.isDriveOrPathCryptIsolated(ctx, it.DriveID, it.VideoPath) {
				continue
			}
			posterDrive := firstStr(it.PosterDriveID, it.DriveID)
			if it.PosterPath != "" && !isArtworkValid(posterDrive, it.PosterPath) {
				it.PosterPath = ""
				it.PosterDriveID = ""
			}
			backdropDrive := firstStr(it.BackdropDriveID, it.DriveID)
			if it.BackdropPath != "" && !isArtworkValid(backdropDrive, it.BackdropPath) {
				it.BackdropPath = ""
				it.BackdropDriveID = ""
			}
			filteredItems = append(filteredItems, it)
			continue
		}
		var keptSeasons []medialib.LibrarySeason
		totalEps := 0
		var driveIDs []string
		seenDrive := make(map[string]bool)
		for _, sc := range it.Seasons {
			var keptEps []medialib.LibraryEpisode
			for _, ep := range sc.Episodes {
				if _, ok := driveLabelByID[ep.DriveID]; !ok {
					continue
				}
				if s.isDriveOrPathCryptIsolated(ctx, ep.DriveID, ep.Path) {
					continue
				}
				if ep.PosterPath != "" && ep.PosterDriveID != "" && !isArtworkValid(ep.PosterDriveID, ep.PosterPath) {
					ep.PosterPath = ""
					ep.PosterDriveID = ""
				}
				if ep.BackdropPath != "" && ep.BackdropDriveID != "" && !isArtworkValid(ep.BackdropDriveID, ep.BackdropPath) {
					ep.BackdropPath = ""
					ep.BackdropDriveID = ""
				}
				keptEps = append(keptEps, ep)
				totalEps++
				if !seenDrive[ep.DriveID] {
					seenDrive[ep.DriveID] = true
					driveIDs = append(driveIDs, ep.DriveID)
				}
			}
			if len(keptEps) > 0 {
				scCopy := sc
				if scCopy.PosterPath != "" && scCopy.PosterDriveID != "" && !isArtworkValid(scCopy.PosterDriveID, scCopy.PosterPath) {
					scCopy.PosterPath = ""
					scCopy.PosterDriveID = ""
				}
				scCopy.Episodes = keptEps
				keptSeasons = append(keptSeasons, scCopy)
			}
		}
		if totalEps == 0 {
			continue
		}
		it.Seasons = keptSeasons
		it.TotalEpisodes = totalEps
		it.DriveIDs = driveIDs
		if it.PosterPath != "" {
			pDrive := firstStr(it.PosterDriveID, it.DriveID)
			if !isArtworkValid(pDrive, it.PosterPath) {
				it.PosterPath = ""
				it.PosterDriveID = ""
			}
		}
		if it.BackdropPath != "" {
			bDrive := firstStr(it.BackdropDriveID, it.DriveID)
			if !isArtworkValid(bDrive, it.BackdropPath) {
				it.BackdropPath = ""
				it.BackdropDriveID = ""
			}
		}
		if _, ok := driveLabelByID[it.DriveID]; !ok {
			it.DriveID = driveIDs[0]
		}
		filteredItems = append(filteredItems, it)
	}
	idx.Items = filteredItems

	resumes := make([]medialib.ResumeSnapshot, 0, len(rawResumes))
	for _, r := range rawResumes {
		if _, ok := driveLabelByID[r.DriveID]; !ok || s.isDriveOrPathCryptIsolated(ctx, r.DriveID, r.Path) {
			continue
		}
		poster := r.PosterPath
		if poster != "" && s.isDriveOrPathCryptIsolated(ctx, r.DriveID, poster) {
			poster = ""
		}
		resumes = append(resumes, medialib.ResumeSnapshot{
			DriveID:     r.DriveID,
			DriveLabel:  driveLabelByID[r.DriveID],
			Path:        normalizeBrowserVFSPath(r.Path),
			PositionSec: r.PositionSec,
			DurationSec: r.DurationSec,
			PosterPath:  poster,
			UpdatedAt:   r.UpdatedAt,
		})
	}
	metas := make([]medialib.MetaSnapshot, 0, len(rawMetas))
	for _, m := range rawMetas {
		if _, ok := driveLabelByID[m.DriveID]; !ok || s.isDriveOrPathCryptIsolated(ctx, m.DriveID, m.Path) {
			continue
		}
		metas = append(metas, medialib.MetaSnapshot{
			DriveID:     m.DriveID,
			Path:        normalizeBrowserVFSPath(m.Path),
			PositionSec: m.PositionSec,
			DurationSec: m.DurationSec,
			Completed:   m.Completed,
			PosterPath:  m.PosterPath,
			UpdatedAt:   m.UpdatedAt,
		})
	}

	movies, series, cw := medialib.EnrichLibraryAndContinueWatching(idx, resumes, metas, driveLabelByID)

	filterItem := func(it medialib.LibraryItem) bool {
		if driveID != "" {
			matched := it.DriveID == driveID
			for _, id := range it.DriveIDs {
				if id == driveID {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		}
		if query != "" {
			hay := strings.ToLower(it.Title + " " + it.OriginalTitle + " " + strings.Join(it.Genres, " "))
			if !strings.Contains(hay, query) {
				return false
			}
		}
		return true
	}

	var outMovies []medialib.LibraryItem
	if kind == "" || kind == "all" || kind == "movie" {
		for _, m := range movies {
			if filterItem(m) {
				outMovies = append(outMovies, m)
			}
		}
	}
	var outSeries []medialib.LibraryItem
	if kind == "" || kind == "all" || kind == "series" {
		for _, se := range series {
			if filterItem(se) {
				outSeries = append(outSeries, se)
			}
		}
	}
	if outMovies == nil {
		outMovies = []medialib.LibraryItem{}
	}
	if outSeries == nil {
		outSeries = []medialib.LibraryItem{}
	}
	if cw == nil {
		cw = []medialib.ContinueWatchingItem{}
	}

	totalEps := 0
	for _, se := range series {
		totalEps += se.TotalEpisodes
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"scanned_at":        idx.ScannedAt,
		"total_movies":      len(movies),
		"total_series":      len(series),
		"total_episodes":    totalEps,
		"sources":           visibleSources,
		"continue_watching": cw,
		"movies":            outMovies,
		"series":            outSeries,
	})
}

var _ = store.Mount{}
