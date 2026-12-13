package xfer

import (
	"context"
	"io/fs"
	"os"
	stdpath "path"
	"path/filepath"
	"strings"

	"github.com/lcq3327/rockpan/core/errs"
)

const (
	defaultIgnorePreviewSampleLimit = 50
	maxIgnorePreviewSampleLimit     = 500
)

// DefaultBackupIgnoreRules 定义单向备份 2.0 内置默认垃圾与临时文件忽略模板。
var DefaultBackupIgnoreRules = []string{
	".DS_Store",
	"Thumbs.db",
	"desktop.ini",
	"node_modules/",
	".git/",
	"*.part",
	"*.tmp",
	"~$*",
}

type ignoreRule struct {
	baseDir         string
	patSegs         []string
	negated         bool
	dirOnly         bool
	anchored        bool
	caseInsensitive bool
}

// BackupIgnoreMatcher 整合默认模板、目录内 .gitignore 与任务自定义 IgnoreRules 实现层级路径过滤。
type BackupIgnoreMatcher struct {
	defaultRules []ignoreRule
	dirRules     []ignoreRule
	customRules  []ignoreRule
	loadedDirs   map[string]bool
}

// BackupIgnorePreview 描述干跑预览忽略规则后的纳入数、忽略数与抽样路径列表。
type BackupIgnorePreview struct {
	IncludedCount int      `json:"included_count"`
	IgnoredCount  int      `json:"ignored_count"`
	IgnoredSample []string `json:"ignored_sample"`
}

// NewBackupIgnoreMatcher 构造仅包含默认垃圾模板与任务自定义 IgnoreRules 的匹配器。
func NewBackupIgnoreMatcher(ignoreRules string) *BackupIgnoreMatcher {
	m := &BackupIgnoreMatcher{
		loadedDirs: make(map[string]bool),
	}
	for _, line := range DefaultBackupIgnoreRules {
		if r, ok := parseIgnoreLine(line, "", true); ok {
			m.defaultRules = append(m.defaultRules, r)
		}
	}
	m.customRules = parseIgnoreText(ignoreRules, "", false)
	return m
}

// NewBackupIgnoreMatcherForDir 构造匹配器并自动加载本地备份根目录下的 .gitignore（若存在）。
func NewBackupIgnoreMatcherForDir(localRoot, ignoreRules string) *BackupIgnoreMatcher {
	m := NewBackupIgnoreMatcher(ignoreRules)
	m.LoadDirGitignore(localRoot, "")
	return m
}

// LoadDirGitignore 按目录层级按需加载 <localRoot>/<relDir>/.gitignore（同目录仅加载一次）。
func (m *BackupIgnoreMatcher) LoadDirGitignore(localRoot, relDir string) {
	if m == nil || strings.TrimSpace(localRoot) == "" {
		return
	}
	normDir := normalizeIgnoreRelPath(relDir)
	if m.loadedDirs[normDir] {
		return
	}
	m.loadedDirs[normDir] = true

	giPath := filepath.Join(localRoot, ".gitignore")
	if normDir != "" {
		giPath = filepath.Join(localRoot, filepath.FromSlash(normDir), ".gitignore")
	}
	raw, err := os.ReadFile(giPath)
	if err != nil {
		return
	}
	m.dirRules = append(m.dirRules, parseIgnoreText(string(raw), normDir, false)...)
}

// IsIgnored 判断相对于备份根目录的 path 是否应被忽略（包含祖先目录短路判定）。
func (m *BackupIgnoreMatcher) IsIgnored(relPath string, isDir bool) bool {
	if m == nil {
		return false
	}
	cleanRel := normalizeIgnoreRelPath(relPath)
	if cleanRel == "" {
		return false
	}

	parts := strings.Split(cleanRel, "/")
	for i := 1; i < len(parts); i++ {
		ancestor := strings.Join(parts[:i], "/")
		if m.evalPath(ancestor, true) {
			return true
		}
	}
	return m.evalPath(cleanRel, isDir)
}

func (m *BackupIgnoreMatcher) evalPath(cleanRel string, isDir bool) bool {
	ignored := false
	for _, set := range [][]ignoreRule{m.defaultRules, m.dirRules, m.customRules} {
		for _, r := range set {
			if r.matches(cleanRel, isDir) {
				ignored = !r.negated
			}
		}
	}
	return ignored
}

func parseIgnoreText(text, baseDir string, caseInsensitive bool) []ignoreRule {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	out := make([]ignoreRule, 0, len(lines))
	for _, line := range lines {
		if r, ok := parseIgnoreLine(line, baseDir, caseInsensitive); ok {
			out = append(out, r)
		}
	}
	return out
}

func parseIgnoreLine(rawLine, baseDir string, caseInsensitive bool) (ignoreRule, bool) {
	line := trimUnescapedTrailingSpaces(rawLine)
	if line == "" {
		return ignoreRule{}, false
	}
	if strings.HasPrefix(line, "#") {
		return ignoreRule{}, false
	}

	negated := false
	if strings.HasPrefix(line, "!") {
		negated = true
		line = line[1:]
	} else if strings.HasPrefix(line, `\#`) || strings.HasPrefix(line, `\!`) {
		line = line[1:]
	}
	line = strings.ReplaceAll(line, `\ `, " ")
	line = strings.ReplaceAll(line, "\\", "/")
	if line == "" {
		return ignoreRule{}, false
	}

	dirOnly := false
	if strings.HasSuffix(line, "/") {
		dirOnly = true
		line = strings.TrimRight(line, "/")
		if line == "" {
			return ignoreRule{}, false
		}
	}

	anchored := false
	if strings.HasPrefix(line, "/") {
		anchored = true
		line = strings.TrimLeft(line, "/")
	} else if strings.Contains(line, "/") {
		anchored = true
	}
	if line == "" {
		return ignoreRule{}, false
	}

	rawSegs := strings.Split(line, "/")
	patSegs := make([]string, 0, len(rawSegs))
	for _, seg := range rawSegs {
		if seg == "" {
			continue
		}
		if seg == "**" && len(patSegs) > 0 && patSegs[len(patSegs)-1] == "**" {
			continue
		}
		patSegs = append(patSegs, seg)
	}
	if len(patSegs) == 0 {
		return ignoreRule{}, false
	}

	return ignoreRule{
		baseDir:         normalizeIgnoreRelPath(baseDir),
		patSegs:         patSegs,
		negated:         negated,
		dirOnly:         dirOnly,
		anchored:        anchored,
		caseInsensitive: caseInsensitive,
	}, true
}

func trimUnescapedTrailingSpaces(s string) string {
	end := len(s)
	for end > 0 {
		ch := s[end-1]
		if ch != ' ' && ch != '\t' {
			break
		}
		if ch == ' ' && end >= 2 && s[end-2] == '\\' {
			break
		}
		end--
	}
	return strings.TrimLeft(s[:end], " \t")
}

func (r ignoreRule) matches(cleanRel string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	subRel := cleanRel
	if r.baseDir != "" {
		prefix := r.baseDir + "/"
		if !strings.HasPrefix(cleanRel, prefix) {
			return false
		}
		subRel = strings.TrimPrefix(cleanRel, prefix)
	}
	if subRel == "" {
		return false
	}

	pathSegs := strings.Split(subRel, "/")
	if !r.anchored && len(r.patSegs) == 1 && r.patSegs[0] != "**" {
		return matchSingleSegment(r.patSegs[0], pathSegs[len(pathSegs)-1], r.caseInsensitive)
	}
	return matchPathSegments(r.patSegs, pathSegs, r.caseInsensitive)
}

func matchPathSegments(patSegs, pathSegs []string, caseInsensitive bool) bool {
	if len(patSegs) == 0 {
		return len(pathSegs) == 0
	}
	if patSegs[0] == "**" {
		if matchPathSegments(patSegs[1:], pathSegs, caseInsensitive) {
			return true
		}
		return len(pathSegs) > 0 && matchPathSegments(patSegs, pathSegs[1:], caseInsensitive)
	}
	if len(pathSegs) == 0 {
		return false
	}
	if !matchSingleSegment(patSegs[0], pathSegs[0], caseInsensitive) {
		return false
	}
	return matchPathSegments(patSegs[1:], pathSegs[1:], caseInsensitive)
}

func matchSingleSegment(pattern, value string, caseInsensitive bool) bool {
	if caseInsensitive {
		pattern = strings.ToLower(pattern)
		value = strings.ToLower(value)
	}
	matched, err := stdpath.Match(pattern, value)
	if err != nil {
		return pattern == value
	}
	return matched
}

func normalizeIgnoreRelPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if s == "" {
		return ""
	}
	s = stdpath.Clean(s)
	s = strings.TrimPrefix(s, "/")
	if s == "." {
		return ""
	}
	return s
}

func clampSampleLimit(sampleLimit int) int {
	if sampleLimit <= 0 {
		return defaultIgnorePreviewSampleLimit
	}
	if sampleLimit > maxIgnorePreviewSampleLimit {
		return maxIgnorePreviewSampleLimit
	}
	return sampleLimit
}

// PreviewBackupIgnore 扫描本地目录并干跑评估默认规则、目录 .gitignore 与自定义规则的忽略结果。
func PreviewBackupIgnore(ctx context.Context, localDir, ignoreRules string, sampleLimit int) (BackupIgnorePreview, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	localRoot := filepath.Clean(strings.TrimSpace(localDir))
	if localRoot == "" || localRoot == "." {
		return BackupIgnorePreview{}, errs.WrapWithDetail(errs.ErrNotFound, "xfer", "preview_ignore", "invalid_local_dir", "请指定有效的本地预览目录", nil)
	}
	info, err := os.Stat(localRoot)
	if err != nil || !info.IsDir() {
		return BackupIgnorePreview{}, errs.WrapWithDetail(errs.ErrNotFound, "xfer", "preview_ignore", "invalid_local_dir", "本地预览目录不存在或不是目录", err)
	}

	limit := clampSampleLimit(sampleLimit)
	matcher := NewBackupIgnoreMatcherForDir(localRoot, ignoreRules)
	preview := BackupIgnorePreview{
		IgnoredSample: make([]string, 0),
	}

	walkErr := filepath.WalkDir(localRoot, func(currPath string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		rel, relErr := filepath.Rel(localRoot, currPath)
		if relErr != nil {
			return relErr
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == "." {
			return nil
		}

		if d.IsDir() {
			if matcher.IsIgnored(relSlash, true) {
				preview.IgnoredCount++
				if len(preview.IgnoredSample) < limit {
					preview.IgnoredSample = append(preview.IgnoredSample, relSlash+"/")
				}
				return filepath.SkipDir
			}
			matcher.LoadDirGitignore(localRoot, relSlash)
			return nil
		}

		if matcher.IsIgnored(relSlash, false) {
			preview.IgnoredCount++
			if len(preview.IgnoredSample) < limit {
				preview.IgnoredSample = append(preview.IgnoredSample, relSlash)
			}
			return nil
		}

		preview.IncludedCount++
		return nil
	})
	if walkErr != nil {
		return BackupIgnorePreview{}, walkErr
	}
	return preview, nil
}

// PreviewBackupIgnorePaths 对纯内存路径列表执行忽略规则干跑预览（目录路径请以 "/" 结尾）。
func PreviewBackupIgnorePaths(ignoreRules string, paths []string, sampleLimit int) BackupIgnorePreview {
	limit := clampSampleLimit(sampleLimit)
	matcher := NewBackupIgnoreMatcher(ignoreRules)
	preview := BackupIgnorePreview{
		IgnoredSample: make([]string, 0),
	}

	for _, raw := range paths {
		s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
		if s == "" {
			continue
		}
		isDir := strings.HasSuffix(s, "/")
		norm := normalizeIgnoreRelPath(s)
		if norm == "" {
			continue
		}
		if matcher.IsIgnored(norm, isDir) {
			preview.IgnoredCount++
			if len(preview.IgnoredSample) < limit {
				label := norm
				if isDir {
					label += "/"
				}
				preview.IgnoredSample = append(preview.IgnoredSample, label)
			}
			continue
		}
		if !isDir {
			preview.IncludedCount++
		}
	}
	return preview
}
