package medialib

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// ParsedVideoFile 描述从文件名与上级目录提取的结构化影视解析结果。
type ParsedVideoFile struct {
	Title         string
	NormalizedKey string
	IsSeries      bool
	Season        int
	Episode       int
	Year          int
	QualityTags   []string
	AudioTags     []string
	EpisodeBadge  string
}

var (
	videoExts = map[string]bool{
		".mp4": true, ".mkv": true, ".avi": true, ".mov": true, ".m4v": true,
		".ts": true, ".m2ts": true, ".webm": true, ".flv": true, ".wmv": true,
		".rmvb": true, ".mpg": true, ".mpeg": true,
	}
	imageExts = map[string]bool{
		".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".bmp": true,
	}

	reSeasonDir   = regexp.MustCompile(`(?i)^(?:season[._\s-]*(\d{1,2})|s(\d{1,2})|第\s*(\d{1,2})\s*季)$`)
	reSpecialsDir = regexp.MustCompile(`(?i)^(?:specials?|sp|特别篇|花絮|ova)$`)

	reSE          = regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])S(\d{1,2})[._\s-]?E(\d{1,3})(?:$|[._\s\-\]\)])`)
	reCNSeasonEp  = regexp.MustCompile(`第\s*(\d{1,2})\s*季[^\d]{0,4}第\s*(\d{1,4})\s*[集话期]`)
	reCNEp        = regexp.MustCompile(`第\s*(\d{1,4})\s*[集话期]`)
	reEpOnly      = regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])EP?(\d{1,3})(?:$|[._\s\-\]\)])`)
	reYear        = regexp.MustCompile(`(?:^|[._\s\-\[\(\/])((?:19|20)\d{2})(?:$|[._\s\-\]\)\/])`)
	reEmptyParens = regexp.MustCompile(`\[\s*\]|\(\s*\)|【\s*】`)
	reMultiSpace  = regexp.MustCompile(`\s+`)

	qualityTagRules = []struct {
		label string
		re    *regexp.Regexp
	}{
		{"4K", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(4K|2160p|UHD)(?:$|[._\s\-\]\)])`)},
		{"1080p", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(1080p|1080i|FHD)(?:$|[._\s\-\]\)])`)},
		{"720p", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(720p|HD)(?:$|[._\s\-\]\)])`)},
		{"DV", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(DV|DoVi|Dolby\.?Vision)(?:$|[._\s\-\]\)])|杜比视界`)},
		{"HDR", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(HDR10\+?|HDR|HLG)(?:$|[._\s\-\]\)])`)},
		{"HEVC", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(HEVC|H\.?265|x265)(?:$|[._\s\-\]\)])`)},
		{"AV1", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(AV1)(?:$|[._\s\-\]\)])`)},
		{"60fps", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(60fps|60帧)(?:$|[._\s\-\]\)])`)},
	}

	audioTagRules = []struct {
		label string
		re    *regexp.Regexp
	}{
		{"Atmos", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(Atmos)(?:$|[._\s\-\]\)])|杜比全景声`)},
		{"TrueHD", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(TrueHD)(?:$|[._\s\-\]\)])`)},
		{"DTS-HD", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(DTS[._-]?HD(?:\.?MA)?)(?:$|[._\s\-\]\)])`)},
		{"DTS", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(DTS(?:\.?X)?)(?:$|[._\s\-\]\)])`)},
		{"DDP", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(DDP(?:\.?5\.?1|\.?7\.?1)?|EAC3|E-AC-3|DD5\.?1)(?:$|[._\s\-\]\)])`)},
		{"AAC", regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(AAC(?:\.?2\.?0)?)(?:$|[._\s\-\]\)])`)},
	}

	releaseNoiseRE = regexp.MustCompile(`(?i)(?:^|[._\s\-\[\(])(?:BluRay|BDRip|BRRip|WEB-?DL|WEBRip|HDTV|REMUX|DVDRip|10bit|8bit|x264|x265|H\.?264|H\.?265|HEVC|AVC|AV1|AAC(?:\.?2\.?0)?|AC3|EAC3|DDP(?:\.?5\.?1|\.?7\.?1)?|DD5\.?1|TrueHD|DTS(?:[._-]?HD(?:\.?MA)?)?|Atmos|FLAC|HDR10\+?|HDR|HLG|DoVi|DV|2160p|1080p|1080i|720p|480p|4K|UHD|FHD|60fps|PROPER|REPACK|IMAX|EXTENDED|UNRATED|CHS|CHT|GB|BIG5|国语|粤语|中字|双语)(?:$|[._\s\-\]\)])`)
)

// IsVideoFileName 判断文件名是否为受支持的视频扩展名。
func IsVideoFileName(name string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	return videoExts[ext]
}

// IsImageFileName 判断文件名是否为受支持的本地海报/背景图扩展名。
func IsImageFileName(name string) bool {
	ext := strings.ToLower(path.Ext(strings.TrimSpace(name)))
	return imageExts[ext]
}

// DetectSeasonFromDirName 从目录名识别季号（Specials 返回 0）。
func DetectSeasonFromDirName(dirName string) (int, bool) {
	clean := strings.TrimSpace(dirName)
	if clean == "" || clean == "/" || clean == "." {
		return 0, false
	}
	if reSpecialsDir.MatchString(clean) {
		return 0, true
	}
	m := reSeasonDir.FindStringSubmatch(clean)
	if len(m) == 0 {
		return 0, false
	}
	for _, g := range m[1:] {
		if g != "" {
			if n, err := strconv.Atoi(g); err == nil && n >= 0 && n <= 99 {
				return n, true
			}
		}
	}
	return 0, false
}

func extractTags(norm string, rules []struct {
	label string
	re    *regexp.Regexp
}, maxCount int) []string {
	var tags []string
	seen := make(map[string]bool)
	for _, r := range rules {
		if r.re.MatchString(norm) && !seen[r.label] {
			seen[r.label] = true
			tags = append(tags, r.label)
			if len(tags) >= maxCount {
				break
			}
		}
	}
	return tags
}

func extractYear(candidates ...string) int {
	for _, c := range candidates {
		if m := reYear.FindStringSubmatch(c); len(m) >= 2 {
			if y, err := strconv.Atoi(m[1]); err == nil && y >= 1900 && y <= 2099 {
				return y
			}
		}
	}
	return 0
}

func stripNoiseTokens(s string) string {
	out := s
	// 若存在 S01E05 / 第N季第M集 / 第M集 / EP01，优先截取其之前的片名部分
	for _, re := range []*regexp.Regexp{reSE, reCNSeasonEp, reCNEp, reEpOnly} {
		if loc := re.FindStringIndex(out); loc != nil && loc[0] > 0 {
			prefix := strings.TrimSpace(out[:loc[0]])
			if prefix != "" {
				out = prefix
			}
		}
	}
	// 去除年份及之后的发布组信息（仅在前面已有标题时截断）
	if loc := reYear.FindStringIndex(out); loc != nil && loc[0] >= 2 {
		prefix := strings.TrimSpace(out[:loc[0]])
		if prefix != "" {
			out = prefix
		}
	}
	out = strings.ReplaceAll(out, ".", " ")
	out = strings.ReplaceAll(out, "_", " ")
	for i := 0; i < 4; i++ {
		next := releaseNoiseRE.ReplaceAllString(out, " ")
		if next == out {
			break
		}
		out = next
	}
	out = reEmptyParens.ReplaceAllString(out, " ")
	out = reMultiSpace.ReplaceAllString(out, " ")
	out = strings.Trim(out, " -_.·:：[]()【】")
	return out
}

func isEpisodeOnlyStem(stem string) bool {
	cleaned := stripNoiseTokens(stem)
	if cleaned == "" {
		return true
	}
	for _, re := range []*regexp.Regexp{reSE, reCNSeasonEp, reCNEp, reEpOnly} {
		if loc := re.FindStringIndex(stem); loc != nil {
			prefix := strings.Trim(strings.ReplaceAll(strings.ReplaceAll(stem[:loc[0]], ".", " "), "_", " "), " -_.·")
			if prefix == "" {
				return true
			}
		}
	}
	// 纯数字如 "01" / "12"
	allDigit := true
	for _, r := range cleaned {
		if !unicode.IsDigit(r) {
			allDigit = false
			break
		}
	}
	return allDigit
}

func isGenericMediaRootDir(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	switch low {
	case "", "/", ".", "movies", "movie", "tv", "tvshows", "series", "shows", "anime", "video", "videos", "media",
		"电影", "剧集", "电视剧", "追剧", "动漫", "动画", "番剧", "综艺", "纪录片", "影视", "影视库", "视频":
		return true
	default:
		return false
	}
}

// ParseVideoFile 综合文件名、父目录与祖父目录解析影视类型、片名、季集号、年份与音画质标签。
func ParseVideoFile(fileName, parentDir, grandParentDir, forceKind string) ParsedVideoFile {
	leaf := strings.TrimSpace(fileName)
	if idx := strings.LastIndexAny(leaf, `/\`); idx >= 0 {
		leaf = leaf[idx+1:]
	}
	ext := path.Ext(leaf)
	stem := strings.TrimSuffix(leaf, ext)
	normMatch := strings.ReplaceAll(stem, "_", ".")

	parent := strings.TrimSpace(parentDir)
	grand := strings.TrimSpace(grandParentDir)
	dirSeason, inSeasonDir := DetectSeasonFromDirName(parent)

	var isSeries bool
	var season, episode int
	var badge string

	switch {
	case reSE.MatchString(normMatch):
		m := reSE.FindStringSubmatch(normMatch)
		season, _ = strconv.Atoi(m[1])
		episode, _ = strconv.Atoi(m[2])
		isSeries = true
		badge = formatSeasonEp(season, episode)
	case reCNSeasonEp.MatchString(stem):
		m := reCNSeasonEp.FindStringSubmatch(stem)
		season, _ = strconv.Atoi(m[1])
		episode, _ = strconv.Atoi(m[2])
		isSeries = true
		badge = formatSeasonEp(season, episode)
	case reCNEp.MatchString(stem):
		m := reCNEp.FindStringSubmatch(stem)
		episode, _ = strconv.Atoi(m[1])
		season = 1
		if inSeasonDir {
			season = dirSeason
		}
		isSeries = true
		badge = formatSeasonEp(season, episode)
	case reEpOnly.MatchString(normMatch):
		m := reEpOnly.FindStringSubmatch(normMatch)
		episode, _ = strconv.Atoi(m[1])
		season = 1
		if inSeasonDir {
			season = dirSeason
		}
		isSeries = true
		badge = formatSeasonEp(season, episode)
	case inSeasonDir:
		isSeries = true
		season = dirSeason
		if digits := leadingNumber(stem); digits > 0 {
			episode = digits
			badge = formatSeasonEp(season, episode)
		}
	}

	fk := strings.ToLower(strings.TrimSpace(forceKind))
	if fk == "movie" {
		isSeries = false
		season = 0
		episode = 0
		badge = ""
	} else if fk == "series" {
		isSeries = true
		if season == 0 && !inSeasonDir {
			season = 1
		}
		if episode == 0 {
			if digits := leadingNumber(stem); digits > 0 {
				episode = digits
				badge = formatSeasonEp(season, episode)
			}
		}
	}

	// 决定主标题：剧集在 Season 目录下且文件名仅含集号时使用祖父目录作为剧名
	var rawTitle string
	if isSeries {
		switch {
		case inSeasonDir && !isGenericMediaRootDir(grand) && isEpisodeOnlyStem(stem):
			rawTitle = stripNoiseTokens(grand)
		case inSeasonDir && !isGenericMediaRootDir(grand):
			filePart := stripNoiseTokens(stem)
			grandPart := stripNoiseTokens(grand)
			if grandPart != "" && (len([]rune(filePart)) <= 2 || NormalizeTitleKey(filePart) == NormalizeTitleKey(grandPart)) {
				rawTitle = grandPart
			} else {
				rawTitle = filePart
			}
		case !isGenericMediaRootDir(parent) && isEpisodeOnlyStem(stem):
			rawTitle = stripNoiseTokens(parent)
		default:
			rawTitle = stripNoiseTokens(stem)
			if rawTitle == "" && !isGenericMediaRootDir(parent) {
				rawTitle = stripNoiseTokens(parent)
			}
		}
	} else {
		rawTitle = stripNoiseTokens(stem)
		if rawTitle == "" && !isGenericMediaRootDir(parent) {
			rawTitle = stripNoiseTokens(parent)
		}
	}
	if rawTitle == "" {
		rawTitle = strings.TrimSpace(stem)
	}

	year := extractYear(normMatch, parent, grand)
	qTags := extractTags(normMatch, qualityTagRules, 4)
	aTags := extractTags(normMatch, audioTagRules, 2)

	return ParsedVideoFile{
		Title:         rawTitle,
		NormalizedKey: NormalizeTitleKey(rawTitle),
		IsSeries:      isSeries,
		Season:        season,
		Episode:       episode,
		Year:          year,
		QualityTags:   qTags,
		AudioTags:     aTags,
		EpisodeBadge:  badge,
	}
}

func formatSeasonEp(season, episode int) string {
	s := strconv.Itoa(season)
	if len(s) < 2 {
		s = "0" + s
	}
	e := strconv.Itoa(episode)
	if len(e) < 2 {
		e = "0" + e
	}
	return "S" + s + "E" + e
}

func leadingNumber(stem string) int {
	trimmed := strings.TrimSpace(stem)
	start := 0
	for start < len(trimmed) && (trimmed[start] == '[' || trimmed[start] == '(' || trimmed[start] == ' ') {
		start++
	}
	end := start
	for end < len(trimmed) && trimmed[end] >= '0' && trimmed[end] <= '9' {
		end++
	}
	if end == start || end-start > 3 {
		return 0
	}
	n, err := strconv.Atoi(trimmed[start:end])
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// NormalizeTitleKey 归一化标题为跨网盘聚合键（保留中文与字母数字，剔除空白与标点）。
func NormalizeTitleKey(title string) string {
	s := strings.ToLower(strings.TrimSpace(title))
	// 移除结尾括号内年份如 "(2024)"
	if loc := reYear.FindStringIndex(s); loc != nil && loc[0] >= 1 {
		prefix := strings.TrimSpace(s[:loc[0]])
		if prefix != "" && loc[1] >= len(s)-2 {
			s = prefix
		}
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// NaturalCompare 执行忽略大小写的自然数字序比较（例如 第2集 < 第10集、S01E2 < S01E10）。
func NaturalCompare(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		ca, cb := ra[i], rb[j]
		if unicode.IsDigit(ca) && unicode.IsDigit(cb) {
			sa, sb := i, j
			for i < len(ra) && unicode.IsDigit(ra[i]) {
				i++
			}
			for j < len(rb) && unicode.IsDigit(rb[j]) {
				j++
			}
			na := strings.TrimLeft(string(ra[sa:i]), "0")
			nb := strings.TrimLeft(string(rb[sb:j]), "0")
			if len(na) != len(nb) {
				if len(na) < len(nb) {
					return -1
				}
				return 1
			}
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
		} else {
			la, lb := unicode.ToLower(ca), unicode.ToLower(cb)
			if la != lb {
				if la < lb {
					return -1
				}
				return 1
			}
			i++
			j++
		}
	}
	if len(ra) < len(rb) {
		return -1
	}
	if len(ra) > len(rb) {
		return 1
	}
	return strings.Compare(strings.ToLower(a), strings.ToLower(b))
}
