package medialib

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

// MaxNFOBytes 为单份本地 NFO 文件读取与解析安全上限。
const MaxNFOBytes = 128 * 1024

// NFOMetadata 表示从 Kodi/Emby 风格本地 .nfo 提取的脱敏影视元数据。
type NFOMetadata struct {
	Kind          string   `json:"kind,omitempty"` // movie | tvshow | episode
	Title         string   `json:"title,omitempty"`
	OriginalTitle string   `json:"original_title,omitempty"`
	Year          int      `json:"year,omitempty"`
	Rating        float64  `json:"rating,omitempty"`
	Plot          string   `json:"plot,omitempty"`
	Tagline       string   `json:"tagline,omitempty"`
	RuntimeMin    int      `json:"runtime_min,omitempty"`
	Season        int      `json:"season,omitempty"`
	Episode       int      `json:"episode,omitempty"`
	Genres        []string `json:"genres,omitempty"`
	Directors     []string `json:"directors,omitempty"`
	Actors        []string `json:"actors,omitempty"`
}

// DirEntryRef 描述目录中用于海报/背景图匹配的轻量非加密条目引用。
type DirEntryRef struct {
	Name  string
	Path  string
	IsDir bool
}

type nfoXMLRating struct {
	Default bool    `xml:"default,attr"`
	Value   float64 `xml:"value"`
}

type nfoXMLActor struct {
	Name string `xml:"name"`
}

type nfoXMLDoc struct {
	Title         string         `xml:"title"`
	OriginalTitle string         `xml:"originaltitle"`
	Year          string         `xml:"year"`
	Premiered     string         `xml:"premiered"`
	Aired         string         `xml:"aired"`
	Rating        string         `xml:"rating"`
	Ratings       []nfoXMLRating `xml:"ratings>rating"`
	Plot          string         `xml:"plot"`
	Outline       string         `xml:"outline"`
	Tagline       string         `xml:"tagline"`
	Runtime       string         `xml:"runtime"`
	Season        string         `xml:"season"`
	Episode       string         `xml:"episode"`
	Genres        []string       `xml:"genre"`
	Directors     []string       `xml:"director"`
	Actors        []nfoXMLActor  `xml:"actor"`
}

// ParseNFO 安全解析 Kodi/Emby 格式 .nfo（自动剥离 BOM、非法控制字符及尾部刮削链接）。
func ParseNFO(raw []byte) (NFOMetadata, bool) {
	if len(raw) == 0 || len(raw) > MaxNFOBytes {
		return NFOMetadata{}, false
	}
	cleaned := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	filtered := make([]byte, 0, len(cleaned))
	for _, b := range cleaned {
		if b < 0x20 && b != '\t' && b != '\r' && b != '\n' {
			continue
		}
		filtered = append(filtered, b)
	}

	s := string(filtered)
	lower := strings.ToLower(s)
	var kind, openTag, closeTag string
	for _, spec := range []struct {
		kind     string
		openTag  string
		closeTag string
	}{
		{"movie", "<movie", "</movie>"},
		{"tvshow", "<tvshow", "</tvshow>"},
		{"episode", "<episodedetails", "</episodedetails>"},
	} {
		if idx := strings.Index(lower, spec.openTag); idx >= 0 {
			endIdx := strings.Index(lower[idx:], spec.closeTag)
			if endIdx >= 0 {
				kind = spec.kind
				openTag = spec.openTag
				closeTag = spec.closeTag
				s = s[idx : idx+endIdx+len(closeTag)]
				break
			}
		}
	}
	if openTag == "" {
		return NFOMetadata{}, false
	}

	dec := xml.NewDecoder(strings.NewReader(s))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	var doc nfoXMLDoc
	if err := dec.Decode(&doc); err != nil && err != io.EOF {
		return NFOMetadata{}, false
	}

	meta := NFOMetadata{
		Kind:          kind,
		Title:         strings.TrimSpace(doc.Title),
		OriginalTitle: strings.TrimSpace(doc.OriginalTitle),
		Tagline:       truncateRunes(strings.TrimSpace(doc.Tagline), 120),
	}

	plot := strings.TrimSpace(doc.Plot)
	if plot == "" {
		plot = strings.TrimSpace(doc.Outline)
	}
	meta.Plot = truncateRunes(reMultiSpace.ReplaceAllString(plot, " "), 600)

	meta.Year = parseNFOYear(doc.Year, doc.Premiered, doc.Aired)
	if rt, err := strconv.Atoi(strings.TrimSpace(doc.Runtime)); err == nil && rt > 0 && rt < 2000 {
		meta.RuntimeMin = rt
	}
	if sn, err := strconv.Atoi(strings.TrimSpace(doc.Season)); err == nil && sn >= 0 && sn <= 99 {
		meta.Season = sn
	}
	if ep, err := strconv.Atoi(strings.TrimSpace(doc.Episode)); err == nil && ep >= 0 && ep <= 9999 {
		meta.Episode = ep
	}

	if r, err := strconv.ParseFloat(strings.TrimSpace(doc.Rating), 64); err == nil && r > 0 {
		meta.Rating = clampRating(r)
	}
	if meta.Rating == 0 && len(doc.Ratings) > 0 {
		var fallback float64
		for _, item := range doc.Ratings {
			if item.Value > 0 {
				if item.Default {
					meta.Rating = clampRating(item.Value)
					break
				}
				if fallback == 0 {
					fallback = item.Value
				}
			}
		}
		if meta.Rating == 0 && fallback > 0 {
			meta.Rating = clampRating(fallback)
		}
	}

	meta.Genres = compactCleanList(doc.Genres, 6)
	meta.Directors = compactCleanList(doc.Directors, 4)
	actorNames := make([]string, 0, len(doc.Actors))
	for _, a := range doc.Actors {
		actorNames = append(actorNames, a.Name)
	}
	meta.Actors = compactCleanList(actorNames, 6)

	if meta.Title == "" && meta.Plot == "" && meta.Rating == 0 && meta.Year == 0 {
		return NFOMetadata{}, false
	}
	return meta, true
}

func parseNFOYear(candidates ...string) int {
	for _, c := range candidates {
		t := strings.TrimSpace(c)
		if len(t) >= 4 {
			if y, err := strconv.Atoi(t[:4]); err == nil && y >= 1900 && y <= 2099 {
				return y
			}
		}
	}
	return 0
}

func clampRating(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 10 {
		v = 10
	}
	return float64(int(v*10+0.5)) / 10
}

func compactCleanList(items []string, maxCount int) []string {
	var out []string
	seen := make(map[string]bool)
	for _, raw := range items {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		low := strings.ToLower(t)
		if seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, t)
		if len(out) >= maxCount {
			break
		}
	}
	return out
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}

func entryStemLower(name string) string {
	leaf := strings.TrimSpace(name)
	if idx := strings.LastIndexAny(leaf, `/\`); idx >= 0 {
		leaf = leaf[idx+1:]
	}
	return strings.ToLower(strings.TrimSuffix(leaf, path.Ext(leaf)))
}

// MatchArtwork 按 Kodi/Emby 命名优先级为视频或剧集目录匹配本地海报与背景图。
func MatchArtwork(entries []DirEntryRef, videoStem string, seasonNum int) (posterPath string, backdropPath string) {
	byStem := make(map[string]string, len(entries))
	imageCount := 0
	soleImage := ""
	for _, e := range entries {
		if e.IsDir || !IsImageFileName(e.Name) {
			continue
		}
		stem := entryStemLower(e.Name)
		if stem != "" {
			if _, exists := byStem[stem]; !exists {
				byStem[stem] = e.Path
			}
		}
		imageCount++
		soleImage = e.Path
	}
	if imageCount == 0 {
		return "", ""
	}

	vStem := strings.ToLower(strings.TrimSpace(videoStem))
	posterCandidates := make([]string, 0, 10)
	if vStem != "" {
		posterCandidates = append(posterCandidates, vStem+"-poster", vStem+"_poster", vStem)
	}
	if seasonNum > 0 {
		posterCandidates = append(posterCandidates, fmt.Sprintf("season%02d-poster", seasonNum), fmt.Sprintf("season%d-poster", seasonNum))
	}
	posterCandidates = append(posterCandidates, "poster", "folder", "cover", "show", "season-all-poster")
	for _, c := range posterCandidates {
		if p, ok := byStem[c]; ok {
			posterPath = p
			break
		}
	}
	if posterPath == "" && imageCount == 1 {
		posterPath = soleImage
	}

	backdropCandidates := make([]string, 0, 8)
	if vStem != "" {
		backdropCandidates = append(backdropCandidates, vStem+"-fanart", vStem+"-backdrop")
	}
	backdropCandidates = append(backdropCandidates, "fanart", "backdrop", "landscape", "thumb")
	if vStem != "" {
		backdropCandidates = append(backdropCandidates, vStem+"-thumb")
	}
	for _, c := range backdropCandidates {
		if p, ok := byStem[c]; ok {
			backdropPath = p
			break
		}
	}
	return posterPath, backdropPath
}
