package medialib

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// LibrarySource 描述一个由用户加入影视库的非加密网盘目录。
type LibrarySource struct {
	ID         string `json:"id"`
	DriveID    string `json:"drive_id"`
	DriveLabel string `json:"drive_label,omitempty"`
	Path       string `json:"path"`
	Name       string `json:"name"`
	Kind       string `json:"kind"` // auto | movie | series
	CreatedAt  int64  `json:"created_at"`
}

// LibraryEpisode 描述剧集单集条目及其播放进度状态。
type LibraryEpisode struct {
	DriveID         string   `json:"drive_id"`
	DriveLabel      string   `json:"drive_label,omitempty"`
	Path            string   `json:"path"`
	FileName        string   `json:"file_name"`
	Title           string   `json:"title"`
	Season          int      `json:"season"`
	Episode         int      `json:"episode"`
	Size            int64    `json:"size"`
	ModTime         int64    `json:"mod_time"`
	PosterPath      string   `json:"poster_path,omitempty"`
	PosterDriveID   string   `json:"poster_drive_id,omitempty"`
	BackdropPath    string   `json:"backdrop_path,omitempty"`
	BackdropDriveID string   `json:"backdrop_drive_id,omitempty"`
	Plot            string   `json:"plot,omitempty"`
	Rating          float64  `json:"rating,omitempty"`
	QualityTags     []string `json:"quality_tags,omitempty"`
	AudioTags       []string `json:"audio_tags,omitempty"`
	PositionSec     float64  `json:"position_sec"`
	DurationSec     float64  `json:"duration_sec"`
	Completed       bool     `json:"completed"`
	UpdatedAt       int64    `json:"updated_at"`
}

// LibrarySeason 描述剧集按季聚合的视图。
type LibrarySeason struct {
	Season        int              `json:"season"`
	Label         string           `json:"label"`
	PosterPath    string           `json:"poster_path,omitempty"`
	PosterDriveID string           `json:"poster_drive_id,omitempty"`
	Episodes      []LibraryEpisode `json:"episodes"`
}

// LibraryItem 描述电影或跨网盘聚合后的剧集主卡片。
type LibraryItem struct {
	ID              string          `json:"id"`
	Kind            string          `json:"kind"` // movie | series
	GroupKey        string          `json:"group_key"`
	Title           string          `json:"title"`
	OriginalTitle   string          `json:"original_title,omitempty"`
	Year            int             `json:"year,omitempty"`
	Rating          float64         `json:"rating,omitempty"`
	Plot            string          `json:"plot,omitempty"`
	Genres          []string        `json:"genres,omitempty"`
	Actors          []string        `json:"actors,omitempty"`
	QualityTags     []string        `json:"quality_tags,omitempty"`
	AudioTags       []string        `json:"audio_tags,omitempty"`
	PosterPath      string          `json:"poster_path,omitempty"`
	PosterDriveID   string          `json:"poster_drive_id,omitempty"`
	BackdropPath    string          `json:"backdrop_path,omitempty"`
	BackdropDriveID string          `json:"backdrop_drive_id,omitempty"`
	DriveID         string          `json:"drive_id"`
	DriveLabel      string          `json:"drive_label,omitempty"`
	DriveIDs        []string        `json:"drive_ids,omitempty"`
	DirPath         string          `json:"dir_path"`
	VideoPath       string          `json:"video_path,omitempty"`
	FileName        string          `json:"file_name,omitempty"`
	Size            int64           `json:"size,omitempty"`
	ModTime         int64           `json:"mod_time,omitempty"`
	PositionSec     float64         `json:"position_sec"`
	DurationSec     float64         `json:"duration_sec"`
	Completed       bool            `json:"completed"`
	TotalEpisodes   int             `json:"total_episodes,omitempty"`
	WatchedEpisodes int             `json:"watched_episodes,omitempty"`
	Seasons         []LibrarySeason `json:"seasons,omitempty"`
	SourceIDs       []string        `json:"source_ids,omitempty"`
	UpdatedAt       int64           `json:"updated_at"`
}

// ContinueWatchingItem 描述跨盘续播或剧集下一集待看卡片。
type ContinueWatchingItem struct {
	Key             string   `json:"key"`
	Kind            string   `json:"kind"` // movie | series
	IsUpNext        bool     `json:"is_up_next"`
	LibraryItemID   string   `json:"library_item_id,omitempty"`
	Title           string   `json:"title"`
	Subtitle        string   `json:"subtitle,omitempty"`
	EpisodeBadge    string   `json:"episode_badge,omitempty"`
	DriveID         string   `json:"drive_id"`
	DriveLabel      string   `json:"drive_label,omitempty"`
	Path            string   `json:"path"`
	FileName        string   `json:"file_name"`
	PosterPath      string   `json:"poster_path,omitempty"`
	PosterDriveID   string   `json:"poster_drive_id,omitempty"`
	BackdropPath    string   `json:"backdrop_path,omitempty"`
	BackdropDriveID string   `json:"backdrop_drive_id,omitempty"`
	Season          int      `json:"season,omitempty"`
	Episode         int      `json:"episode,omitempty"`
	PositionSec     float64  `json:"position_sec"`
	DurationSec     float64  `json:"duration_sec"`
	QualityTags     []string `json:"quality_tags,omitempty"`
	UpdatedAt       int64    `json:"updated_at"`
}

// LibraryIndex 为持久化存储的影视库索引快照。
type LibraryIndex struct {
	ScannedAt     int64         `json:"scanned_at"`
	TotalMovies   int           `json:"total_movies"`
	TotalSeries   int           `json:"total_series"`
	TotalEpisodes int           `json:"total_episodes"`
	Items         []LibraryItem `json:"items"`
}

// ScannedVideoInput 描述扫描器采集的单个非加密视频文件及其匹配到的本地 NFO/海报信息。
type ScannedVideoInput struct {
	SourceID       string
	DriveID        string
	DriveLabel     string
	DirPath        string
	GrandParentDir string
	ParentDir      string
	VideoPath      string
	FileName       string
	Size           int64
	ModTime        int64
	ForceKind      string
	PosterPath     string
	BackdropPath   string
	SeasonPoster   string
	ShowPoster     string
	ShowBackdrop   string
	ShowNFO        *NFOMetadata
	VideoNFO       *NFOMetadata
}

// ResumeSnapshot 表示来自 media.resume.v1 的播放进度快照。
type ResumeSnapshot struct {
	DriveID     string
	DriveLabel  string
	Path        string
	PositionSec float64
	DurationSec float64
	PosterPath  string
	UpdatedAt   int64
}

// MetaSnapshot 表示来自 media.meta.v1 的完播与时长快照。
type MetaSnapshot struct {
	DriveID     string
	Path        string
	PositionSec float64
	DurationSec float64
	Completed   bool
	PosterPath  string
	UpdatedAt   int64
}

func stableID(prefix, raw string) string {
	sum := sha256.Sum256([]byte(prefix + ":" + raw))
	return prefix + "-" + hex.EncodeToString(sum[:8])
}

func mergeUniqueStrings(dst, src []string, maxCount int) []string {
	seen := make(map[string]bool, len(dst))
	out := make([]string, 0, len(dst)+len(src))
	for _, s := range dst {
		t := strings.TrimSpace(s)
		if t == "" {
			continue
		}
		low := strings.ToLower(t)
		if !seen[low] {
			seen[low] = true
			out = append(out, t)
		}
	}
	for _, s := range src {
		t := strings.TrimSpace(s)
		if t == "" {
			continue
		}
		low := strings.ToLower(t)
		if !seen[low] {
			seen[low] = true
			out = append(out, t)
		}
	}
	if maxCount > 0 && len(out) > maxCount {
		out = out[:maxCount]
	}
	return out
}

func seasonDisplayLabel(season int) string {
	if season == 0 {
		return "特别篇"
	}
	return fmt.Sprintf("第 %d 季", season)
}

// BuildLibraryIndex 将扫描到的全部视频聚合成电影与跨盘剧集索引。
func BuildLibraryIndex(rawVideos []ScannedVideoInput, scannedAt int64) LibraryIndex {
	seriesMap := make(map[string]*LibraryItem)
	seriesSeasonMap := make(map[string]map[int]*LibrarySeason)
	movieList := make([]LibraryItem, 0)
	seenMovies := make(map[string]bool)

	for _, rv := range rawVideos {
		parsed := ParseVideoFile(rv.FileName, rv.ParentDir, rv.GrandParentDir, rv.ForceKind)
		if rv.VideoNFO != nil {
			if rv.VideoNFO.Kind == "tvshow" || rv.VideoNFO.Kind == "episode" {
				if rv.ForceKind != "movie" {
					parsed.IsSeries = true
				}
			}
			if rv.VideoNFO.Kind == "movie" && rv.ForceKind != "series" {
				parsed.IsSeries = false
			}
		}
		if rv.ShowNFO != nil && rv.ShowNFO.Kind == "tvshow" && rv.ForceKind != "movie" {
			parsed.IsSeries = true
		}

		if !parsed.IsSeries {
			mKey := rv.DriveID + "|" + rv.VideoPath
			if seenMovies[mKey] {
				continue
			}
			seenMovies[mKey] = true

			title := parsed.Title
			origTitle := ""
			year := parsed.Year
			rating := 0.0
			plot := ""
			var genres, actors []string
			if rv.VideoNFO != nil {
				if rv.VideoNFO.Title != "" {
					title = rv.VideoNFO.Title
				}
				origTitle = rv.VideoNFO.OriginalTitle
				if rv.VideoNFO.Year > 0 {
					year = rv.VideoNFO.Year
				}
				rating = rv.VideoNFO.Rating
				plot = rv.VideoNFO.Plot
				genres = rv.VideoNFO.Genres
				actors = rv.VideoNFO.Actors
			}
			poster := firstNonEmpty(rv.PosterPath, rv.ShowPoster)
			posterDriveID := ""
			if poster != "" {
				posterDriveID = rv.DriveID
			}
			backdrop := firstNonEmpty(rv.BackdropPath, rv.ShowBackdrop)
			backdropDriveID := ""
			if backdrop != "" {
				backdropDriveID = rv.DriveID
			}
			movieList = append(movieList, LibraryItem{
				ID:              stableID("mov", mKey),
				Kind:            "movie",
				GroupKey:        NormalizeTitleKey(title),
				Title:           title,
				OriginalTitle:   origTitle,
				Year:            year,
				Rating:          rating,
				Plot:            plot,
				Genres:          genres,
				Actors:          actors,
				QualityTags:     parsed.QualityTags,
				AudioTags:       parsed.AudioTags,
				PosterPath:      poster,
				PosterDriveID:   posterDriveID,
				BackdropPath:    backdrop,
				BackdropDriveID: backdropDriveID,
				DriveID:         rv.DriveID,
				DriveLabel:      rv.DriveLabel,
				DriveIDs:        []string{rv.DriveID},
				DirPath:         rv.DirPath,
				VideoPath:       rv.VideoPath,
				FileName:        rv.FileName,
				Size:            rv.Size,
				ModTime:         rv.ModTime,
				SourceIDs:       compactCleanList([]string{rv.SourceID}, 8),
				UpdatedAt:       rv.ModTime,
			})
			continue
		}

		// 剧集：优先采用 tvshow.nfo 标题以实现跨盘精准合并
		showTitle := parsed.Title
		if rv.ShowNFO != nil && rv.ShowNFO.Title != "" {
			showTitle = rv.ShowNFO.Title
		}
		groupKey := NormalizeTitleKey(showTitle)
		if groupKey == "" {
			groupKey = NormalizeTitleKey(rv.ParentDir)
		}
		if groupKey == "" {
			groupKey = stableID("sk", rv.DriveID+"|"+rv.DirPath)
		}

		item, exists := seriesMap[groupKey]
		if !exists {
			item = &LibraryItem{
				ID:         stableID("ser", groupKey),
				Kind:       "series",
				GroupKey:   groupKey,
				Title:      showTitle,
				DriveID:    rv.DriveID,
				DriveLabel: rv.DriveLabel,
				DirPath:    rv.DirPath,
			}
			seriesMap[groupKey] = item
			seriesSeasonMap[groupKey] = make(map[int]*LibrarySeason)
		}
		if rv.ModTime > item.UpdatedAt {
			item.UpdatedAt = rv.ModTime
		}
		if rv.ModTime > item.ModTime {
			item.ModTime = rv.ModTime
		}
		item.DriveIDs = mergeUniqueStrings(item.DriveIDs, []string{rv.DriveID}, 16)
		item.SourceIDs = mergeUniqueStrings(item.SourceIDs, []string{rv.SourceID}, 16)
		item.QualityTags = mergeUniqueStrings(item.QualityTags, parsed.QualityTags, 5)
		item.AudioTags = mergeUniqueStrings(item.AudioTags, parsed.AudioTags, 3)

		if rv.ShowNFO != nil {
			if rv.ShowNFO.Title != "" {
				item.Title = rv.ShowNFO.Title
			}
			if item.OriginalTitle == "" && rv.ShowNFO.OriginalTitle != "" {
				item.OriginalTitle = rv.ShowNFO.OriginalTitle
			}
			if item.Year == 0 && rv.ShowNFO.Year > 0 {
				item.Year = rv.ShowNFO.Year
			}
			if item.Rating == 0 && rv.ShowNFO.Rating > 0 {
				item.Rating = rv.ShowNFO.Rating
			}
			if item.Plot == "" && rv.ShowNFO.Plot != "" {
				item.Plot = rv.ShowNFO.Plot
			}
			item.Genres = mergeUniqueStrings(item.Genres, rv.ShowNFO.Genres, 6)
			item.Actors = mergeUniqueStrings(item.Actors, rv.ShowNFO.Actors, 6)
		}
		if item.Year == 0 && parsed.Year > 0 {
			item.Year = parsed.Year
		}
		if item.PosterPath == "" {
			if p := firstNonEmpty(rv.ShowPoster, rv.SeasonPoster, rv.PosterPath); p != "" {
				item.PosterPath = p
				item.PosterDriveID = rv.DriveID
				item.DriveID = rv.DriveID
				item.DriveLabel = rv.DriveLabel
			}
		}
		if item.BackdropPath == "" {
			if b := firstNonEmpty(rv.ShowBackdrop, rv.BackdropPath); b != "" {
				item.BackdropPath = b
				item.BackdropDriveID = rv.DriveID
			}
		}

		seasonNum := parsed.Season
		epNum := parsed.Episode
		epTitle := ""
		epPlot := ""
		epRating := 0.0
		if rv.VideoNFO != nil && rv.VideoNFO.Kind == "episode" {
			if rv.VideoNFO.Season >= 0 && rv.VideoNFO.Episode > 0 {
				seasonNum = rv.VideoNFO.Season
				epNum = rv.VideoNFO.Episode
			}
			epTitle = rv.VideoNFO.Title
			epPlot = rv.VideoNFO.Plot
			epRating = rv.VideoNFO.Rating
		}
		if epTitle == "" {
			if epNum > 0 {
				epTitle = fmt.Sprintf("第 %d 集", epNum)
			} else {
				epTitle = parsed.Title
			}
		}

		sMap := seriesSeasonMap[groupKey]
		sec, ok := sMap[seasonNum]
		if !ok {
			sp := firstNonEmpty(rv.SeasonPoster, rv.ShowPoster)
			spDrive := ""
			if sp != "" {
				spDrive = rv.DriveID
			}
			sec = &LibrarySeason{
				Season:        seasonNum,
				Label:         seasonDisplayLabel(seasonNum),
				PosterPath:    sp,
				PosterDriveID: spDrive,
			}
			sMap[seasonNum] = sec
		}
		if sec.PosterPath == "" {
			if sp := firstNonEmpty(rv.SeasonPoster, rv.ShowPoster, rv.PosterPath); sp != "" {
				sec.PosterPath = sp
				sec.PosterDriveID = rv.DriveID
			}
		}

		epPoster, epPosterDrive := "", ""
		switch {
		case strings.TrimSpace(rv.PosterPath) != "":
			epPoster, epPosterDrive = strings.TrimSpace(rv.PosterPath), rv.DriveID
		case sec.PosterPath != "" && sec.PosterDriveID != "":
			epPoster, epPosterDrive = sec.PosterPath, sec.PosterDriveID
		case item.PosterPath != "" && item.PosterDriveID != "":
			epPoster, epPosterDrive = item.PosterPath, item.PosterDriveID
		}
		epBackdrop, epBackdropDrive := "", ""
		switch {
		case strings.TrimSpace(rv.BackdropPath) != "":
			epBackdrop, epBackdropDrive = strings.TrimSpace(rv.BackdropPath), rv.DriveID
		case item.BackdropPath != "" && item.BackdropDriveID != "":
			epBackdrop, epBackdropDrive = item.BackdropPath, item.BackdropDriveID
		}

		sec.Episodes = append(sec.Episodes, LibraryEpisode{
			DriveID:         rv.DriveID,
			DriveLabel:      rv.DriveLabel,
			Path:            rv.VideoPath,
			FileName:        rv.FileName,
			Title:           epTitle,
			Season:          seasonNum,
			Episode:         epNum,
			Size:            rv.Size,
			ModTime:         rv.ModTime,
			PosterPath:      epPoster,
			PosterDriveID:   epPosterDrive,
			BackdropPath:    epBackdrop,
			BackdropDriveID: epBackdropDrive,
			Plot:            epPlot,
			Rating:          epRating,
			QualityTags:     parsed.QualityTags,
			AudioTags:       parsed.AudioTags,
		})
	}

	items := make([]LibraryItem, 0, len(movieList)+len(seriesMap))
	items = append(items, movieList...)
	totalEpisodes := 0
	for gKey, item := range seriesMap {
		sMap := seriesSeasonMap[gKey]
		seasons := make([]LibrarySeason, 0, len(sMap))
		for _, sec := range sMap {
			sort.SliceStable(sec.Episodes, func(i, j int) bool {
				if sec.Episodes[i].Episode != sec.Episodes[j].Episode {
					if sec.Episodes[i].Episode == 0 {
						return false
					}
					if sec.Episodes[j].Episode == 0 {
						return true
					}
					return sec.Episodes[i].Episode < sec.Episodes[j].Episode
				}
				return NaturalCompare(sec.Episodes[i].FileName, sec.Episodes[j].FileName) < 0
			})
			totalEpisodes += len(sec.Episodes)
			seasons = append(seasons, *sec)
		}
		sort.SliceStable(seasons, func(i, j int) bool {
			if seasons[i].Season == seasons[j].Season {
				return false
			}
			if seasons[i].Season == 0 {
				return false
			}
			if seasons[j].Season == 0 {
				return true
			}
			return seasons[i].Season < seasons[j].Season
		})
		item.Seasons = seasons
		epCount := 0
		for _, sc := range seasons {
			epCount += len(sc.Episodes)
		}
		item.TotalEpisodes = epCount
		items = append(items, *item)
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].UpdatedAt != items[j].UpdatedAt {
			return items[i].UpdatedAt > items[j].UpdatedAt
		}
		return NaturalCompare(items[i].Title, items[j].Title) < 0
	})

	return LibraryIndex{
		ScannedAt:     scannedAt,
		TotalMovies:   len(movieList),
		TotalSeries:   len(seriesMap),
		TotalEpisodes: totalEpisodes,
		Items:         items,
	}
}

func mediaKey(driveID, filePath string) string {
	return driveID + "|" + filePath
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		t := strings.TrimSpace(v)
		if t != "" {
			return t
		}
	}
	return ""
}

func isSingleDriveLibraryItem(it LibraryItem) bool {
	seen := make(map[string]bool)
	if id := strings.TrimSpace(it.DriveID); id != "" {
		seen[id] = true
	}
	for _, id := range it.DriveIDs {
		if t := strings.TrimSpace(id); t != "" {
			seen[t] = true
		}
	}
	for _, sc := range it.Seasons {
		for _, ep := range sc.Episodes {
			if t := strings.TrimSpace(ep.DriveID); t != "" {
				seen[t] = true
			}
		}
	}
	return len(seen) <= 1
}

// EnrichLibraryAndContinueWatching 将最新播放进度与完播状态叠加到索引上，并合成跨盘续播与下一集待看列表。
func EnrichLibraryAndContinueWatching(
	index LibraryIndex,
	resumeItems []ResumeSnapshot,
	metaItems []MetaSnapshot,
	driveLabelByID map[string]string,
) (movies []LibraryItem, series []LibraryItem, continueWatching []ContinueWatchingItem) {
	resumeByKey := make(map[string]ResumeSnapshot, len(resumeItems))
	for _, r := range resumeItems {
		resumeByKey[mediaKey(r.DriveID, r.Path)] = r
	}
	metaByKey := make(map[string]MetaSnapshot, len(metaItems))
	for _, m := range metaItems {
		metaByKey[mediaKey(m.DriveID, m.Path)] = m
	}

	type videoOwner struct {
		item          *LibraryItem
		season        int
		episode       int
		epTitle       string
		poster        string
		posterDriveID string
		backdr        string
		backdrDriveID string
		qTags         []string
	}
	ownerByKey := make(map[string]videoOwner)

	movies = make([]LibraryItem, 0, index.TotalMovies)
	series = make([]LibraryItem, 0, index.TotalSeries)

	for _, orig := range index.Items {
		it := orig
		if lbl := driveLabelByID[it.DriveID]; lbl != "" {
			it.DriveLabel = lbl
		}
		singleDrive := isSingleDriveLibraryItem(it)
		if it.Kind == "movie" {
			if it.PosterPath != "" && it.PosterDriveID == "" {
				it.PosterDriveID = it.DriveID
			}
			if it.BackdropPath != "" && it.BackdropDriveID == "" {
				it.BackdropDriveID = it.DriveID
			}
			k := mediaKey(it.DriveID, it.VideoPath)
			if m, ok := metaByKey[k]; ok {
				it.PositionSec = m.PositionSec
				it.DurationSec = m.DurationSec
				it.Completed = m.Completed
				if m.UpdatedAt > it.UpdatedAt {
					it.UpdatedAt = m.UpdatedAt
				}
			}
			if r, ok := resumeByKey[k]; ok {
				it.PositionSec = r.PositionSec
				if r.DurationSec > 0 {
					it.DurationSec = r.DurationSec
				}
				it.Completed = false
				if r.UpdatedAt > it.UpdatedAt {
					it.UpdatedAt = r.UpdatedAt
				}
			}
			movies = append(movies, it)
			ptr := &movies[len(movies)-1]
			ownerByKey[k] = videoOwner{
				item:          ptr,
				poster:        ptr.PosterPath,
				posterDriveID: ptr.PosterDriveID,
				backdr:        ptr.BackdropPath,
				backdrDriveID: ptr.BackdropDriveID,
				qTags:         ptr.QualityTags,
			}
			continue
		}

		// Series: 仅在可确认单盘旧索引时向后兼容补齐缺省来源盘 ID，跨盘绝不猜测
		if singleDrive {
			if it.PosterPath != "" && it.PosterDriveID == "" {
				it.PosterDriveID = it.DriveID
			}
			if it.BackdropPath != "" && it.BackdropDriveID == "" {
				it.BackdropDriveID = it.DriveID
			}
		}
		watched := 0
		seasonsCopy := make([]LibrarySeason, len(it.Seasons))
		for si, sc := range it.Seasons {
			seasonPosterDriveID := sc.PosterDriveID
			if singleDrive && sc.PosterPath != "" && seasonPosterDriveID == "" {
				seasonPosterDriveID = it.DriveID
			}
			epsCopy := make([]LibraryEpisode, len(sc.Episodes))
			for ei, ep := range sc.Episodes {
				if lbl := driveLabelByID[ep.DriveID]; lbl != "" {
					ep.DriveLabel = lbl
				}
				if singleDrive {
					if ep.PosterPath != "" && ep.PosterDriveID == "" {
						ep.PosterDriveID = ep.DriveID
					}
					if ep.BackdropPath != "" && ep.BackdropDriveID == "" {
						ep.BackdropDriveID = ep.DriveID
					}
				}
				k := mediaKey(ep.DriveID, ep.Path)
				if m, ok := metaByKey[k]; ok {
					ep.PositionSec = m.PositionSec
					ep.DurationSec = m.DurationSec
					ep.Completed = m.Completed
					ep.UpdatedAt = m.UpdatedAt
				}
				if r, ok := resumeByKey[k]; ok {
					ep.PositionSec = r.PositionSec
					if r.DurationSec > 0 {
						ep.DurationSec = r.DurationSec
					}
					ep.Completed = false
					if r.UpdatedAt > ep.UpdatedAt {
						ep.UpdatedAt = r.UpdatedAt
					}
				}
				if ep.Completed {
					watched++
				}
				epsCopy[ei] = ep
			}
			seasonsCopy[si] = LibrarySeason{
				Season:        sc.Season,
				Label:         sc.Label,
				PosterPath:    sc.PosterPath,
				PosterDriveID: seasonPosterDriveID,
				Episodes:      epsCopy,
			}
		}
		it.Seasons = seasonsCopy
		it.WatchedEpisodes = watched
		series = append(series, it)
		ptr := &series[len(series)-1]
		for si := range ptr.Seasons {
			for ei := range ptr.Seasons[si].Episodes {
				ep := ptr.Seasons[si].Episodes[ei]
				owPoster, owPosterDrive := "", ""
				if ep.PosterPath != "" && ep.PosterDriveID != "" {
					owPoster, owPosterDrive = ep.PosterPath, ep.PosterDriveID
				} else if ptr.PosterPath != "" && ptr.PosterDriveID != "" {
					owPoster, owPosterDrive = ptr.PosterPath, ptr.PosterDriveID
				}
				owBackdr, owBackdrDrive := "", ""
				if ep.BackdropPath != "" && ep.BackdropDriveID != "" {
					owBackdr, owBackdrDrive = ep.BackdropPath, ep.BackdropDriveID
				} else if ptr.BackdropPath != "" && ptr.BackdropDriveID != "" {
					owBackdr, owBackdrDrive = ptr.BackdropPath, ptr.BackdropDriveID
				}
				ownerByKey[mediaKey(ep.DriveID, ep.Path)] = videoOwner{
					item:          ptr,
					season:        ep.Season,
					episode:       ep.Episode,
					epTitle:       ep.Title,
					poster:        owPoster,
					posterDriveID: owPosterDrive,
					backdr:        owBackdr,
					backdrDriveID: owBackdrDrive,
					qTags:         ep.QualityTags,
				}
			}
		}
	}

	seenSeriesInCW := make(map[string]bool)
	seenKeys := make(map[string]bool)
	continueWatching = make([]ContinueWatchingItem, 0, len(resumeItems)+4)

	// 1. 优先加入正在播放的断点记录（结合影视库片名/海报增强）
	for _, r := range resumeItems {
		if r.PositionSec < 3 {
			continue
		}
		k := mediaKey(r.DriveID, r.Path)
		if seenKeys[k] {
			continue
		}
		seenKeys[k] = true
		lbl := firstNonEmpty(driveLabelByID[r.DriveID], r.DriveLabel, r.DriveID)
		fileName := r.Path
		if idx := strings.LastIndex(r.Path, "/"); idx >= 0 {
			fileName = r.Path[idx+1:]
		}
		rPosterDrive := ""
		if r.PosterPath != "" {
			rPosterDrive = r.DriveID
		}
		cw := ContinueWatchingItem{
			Key:           k,
			Kind:          "movie",
			IsUpNext:      false,
			Title:         fileName,
			DriveID:       r.DriveID,
			DriveLabel:    lbl,
			Path:          r.Path,
			FileName:      fileName,
			PosterPath:    r.PosterPath,
			PosterDriveID: rPosterDrive,
			PositionSec:   r.PositionSec,
			DurationSec:   r.DurationSec,
			UpdatedAt:     r.UpdatedAt,
		}
		if ow, ok := ownerByKey[k]; ok && ow.item != nil {
			cw.Kind = ow.item.Kind
			cw.LibraryItemID = ow.item.ID
			cw.Title = ow.item.Title
			if ow.poster != "" && ow.posterDriveID != "" {
				cw.PosterPath = ow.poster
				cw.PosterDriveID = ow.posterDriveID
			} else if r.PosterPath != "" {
				cw.PosterPath = r.PosterPath
				cw.PosterDriveID = r.DriveID
			}
			if ow.backdr != "" && ow.backdrDriveID != "" {
				cw.BackdropPath = ow.backdr
				cw.BackdropDriveID = ow.backdrDriveID
			}
			cw.QualityTags = ow.qTags
			if ow.item.Kind == "series" {
				if seenSeriesInCW[ow.item.ID] {
					continue
				}
				seenSeriesInCW[ow.item.ID] = true
				cw.Season = ow.season
				cw.Episode = ow.episode
				cw.EpisodeBadge = formatSeasonEp(ow.season, ow.episode)
				cw.Subtitle = ow.epTitle
			}
		}
		continueWatching = append(continueWatching, cw)
	}

	// 2. 为刚看完某集且尚无在看断点的剧集，合成跨盘「下一集待看」卡片
	for i := range series {
		sItem := &series[i]
		if seenSeriesInCW[sItem.ID] {
			continue
		}
		type flatEp struct {
			si, ei int
			ep     LibraryEpisode
		}
		var flat []flatEp
		latestCompletedIdx := -1
		latestCompletedAt := int64(-1)
		for si, sc := range sItem.Seasons {
			for ei, ep := range sc.Episodes {
				idx := len(flat)
				flat = append(flat, flatEp{si: si, ei: ei, ep: ep})
				if ep.Completed && ep.UpdatedAt >= latestCompletedAt {
					latestCompletedAt = ep.UpdatedAt
					latestCompletedIdx = idx
				}
			}
		}
		if latestCompletedIdx < 0 {
			continue
		}
		// 寻找紧接在后的下一集未看剧集（支持跨季、跨网盘）
		nextIdx := -1
		for j := latestCompletedIdx + 1; j < len(flat); j++ {
			if !flat[j].ep.Completed {
				nextIdx = j
				break
			}
		}
		if nextIdx < 0 {
			continue
		}
		nxt := flat[nextIdx].ep
		lbl := firstNonEmpty(driveLabelByID[nxt.DriveID], nxt.DriveLabel, nxt.DriveID)
		badge := formatSeasonEp(nxt.Season, nxt.Episode)
		cwPoster, cwPosterDrive := "", ""
		if nxt.PosterPath != "" && nxt.PosterDriveID != "" {
			cwPoster, cwPosterDrive = nxt.PosterPath, nxt.PosterDriveID
		} else if sItem.PosterPath != "" && sItem.PosterDriveID != "" {
			cwPoster, cwPosterDrive = sItem.PosterPath, sItem.PosterDriveID
		}
		cwBackdr, cwBackdrDrive := "", ""
		if nxt.BackdropPath != "" && nxt.BackdropDriveID != "" {
			cwBackdr, cwBackdrDrive = nxt.BackdropPath, nxt.BackdropDriveID
		} else if sItem.BackdropPath != "" && sItem.BackdropDriveID != "" {
			cwBackdr, cwBackdrDrive = sItem.BackdropPath, sItem.BackdropDriveID
		}
		continueWatching = append(continueWatching, ContinueWatchingItem{
			Key:             "upnext|" + sItem.ID,
			Kind:            "series",
			IsUpNext:        true,
			LibraryItemID:   sItem.ID,
			Title:           sItem.Title,
			Subtitle:        "下一集：" + nxt.Title,
			EpisodeBadge:    badge,
			DriveID:         nxt.DriveID,
			DriveLabel:      lbl,
			Path:            nxt.Path,
			FileName:        nxt.FileName,
			PosterPath:      cwPoster,
			PosterDriveID:   cwPosterDrive,
			BackdropPath:    cwBackdr,
			BackdropDriveID: cwBackdrDrive,
			Season:          nxt.Season,
			Episode:         nxt.Episode,
			DurationSec:     nxt.DurationSec,
			QualityTags:     nxt.QualityTags,
			UpdatedAt:       latestCompletedAt,
		})
	}

	sort.SliceStable(continueWatching, func(i, j int) bool {
		return continueWatching[i].UpdatedAt > continueWatching[j].UpdatedAt
	})
	if len(continueWatching) > 24 {
		continueWatching = continueWatching[:24]
	}

	// 维持确定性顺序：电影和剧集按标题自然序（或最近更新）
	_ = strconv.Itoa
	return movies, series, continueWatching
}
