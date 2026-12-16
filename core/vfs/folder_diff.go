package vfs

import (
	"context"
	"os"
	stdpath "path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const (
	// FolderDiffDefaultDepth 默认目录对比最大递归深度。
	FolderDiffDefaultDepth = 12
	// FolderDiffMaxDepth 目录对比允许的最大递归深度上限（D-022 / P5-02）。
	FolderDiffMaxDepth = 32
	// FolderDiffMaxSideEntries 单边目录对比最多扫描条目上限。
	FolderDiffMaxSideEntries = 50_000
	// FolderDiffModTimeTolerance 无哈希对比时允许的修改时间误差容限（±2 秒）。
	FolderDiffModTimeTolerance = 2 * time.Second
)

// 目录对比条目差异分类，对齐前端 FolderDiffItemDTO.category 契约。
const (
	DiffCategoryOnlyLeft       = "only_left"
	DiffCategoryOnlyRight      = "only_right"
	DiffCategorySizeOrTimeDiff = "size_or_time_diff"
	DiffCategoryIdentical      = "identical"
)

// DiffNode 表示参与目录树对比的单个文件或子目录节点元数据。
type DiffNode struct {
	RelPath string
	IsDir   bool
	Size    int64
	ModTime time.Time
	Hash    string
}

// FolderDiffItem 表示左右目录对比后单个相对路径的差异摘要，对齐前端 FolderDiffItemDTO。
type FolderDiffItem struct {
	RelPath    string `json:"rel_path"`
	IsDir      bool   `json:"is_dir"`
	Category   string `json:"category"`
	LeftSize   int64  `json:"left_size"`
	RightSize  int64  `json:"right_size"`
	LeftMTime  int64  `json:"left_mtime"`
	RightMTime int64  `json:"right_mtime"`
}

// CleanDiffRelPath 将目录树内的相对路径规范化为不含前导斜杠的正斜杠路径。
func CleanDiffRelPath(raw string) string {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	s = strings.TrimPrefix(s, "/")
	if s == "" || s == "." {
		return ""
	}
	cleaned := stdpath.Clean(s)
	if cleaned == "." || cleaned == "/" {
		return ""
	}
	return strings.TrimPrefix(cleaned, "/")
}

// NormalizeFolderDiffDepth 校验并归一递归深度（<=0 时采用默认值 12，超过 32 截断为 32）。
func NormalizeFolderDiffDepth(depth int) int {
	if depth <= 0 {
		return FolderDiffDefaultDepth
	}
	if depth > FolderDiffMaxDepth {
		return FolderDiffMaxDepth
	}
	return depth
}

// DiffTreeMaps 对比左右两侧目录节点映射表：优先比对同算法内容摘要 Hash，其次回退 Size + ModTime(±2s)。
func DiffTreeMaps(left, right map[string]DiffNode) []FolderDiffItem {
	normLeft := normalizeDiffNodeMap(left)
	normRight := normalizeDiffNodeMap(right)

	keysMap := make(map[string]struct{}, len(normLeft)+len(normRight))
	for k := range normLeft {
		keysMap[k] = struct{}{}
	}
	for k := range normRight {
		keysMap[k] = struct{}{}
	}

	keys := make([]string, 0, len(keysMap))
	for k := range keysMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	items := make([]FolderDiffItem, 0, len(keys))
	for _, rel := range keys {
		ln, inL := normLeft[rel]
		rn, inR := normRight[rel]

		switch {
		case inL && !inR:
			items = append(items, FolderDiffItem{
				RelPath:   rel,
				IsDir:     ln.IsDir,
				Category:  DiffCategoryOnlyLeft,
				LeftSize:  ln.Size,
				LeftMTime: unixSecondsOrZero(ln.ModTime),
			})
		case !inL && inR:
			items = append(items, FolderDiffItem{
				RelPath:    rel,
				IsDir:      rn.IsDir,
				Category:   DiffCategoryOnlyRight,
				RightSize:  rn.Size,
				RightMTime: unixSecondsOrZero(rn.ModTime),
			})
		default:
			cat := classifyMatchedDiffNodes(ln, rn)
			items = append(items, FolderDiffItem{
				RelPath:    rel,
				IsDir:      ln.IsDir && rn.IsDir,
				Category:   cat,
				LeftSize:   ln.Size,
				RightSize:  rn.Size,
				LeftMTime:  unixSecondsOrZero(ln.ModTime),
				RightMTime: unixSecondsOrZero(rn.ModTime),
			})
		}
	}
	return items
}

func normalizeDiffNodeMap(raw map[string]DiffNode) map[string]DiffNode {
	out := make(map[string]DiffNode, len(raw))
	for k, node := range raw {
		key := CleanDiffRelPath(k)
		if key == "" {
			key = CleanDiffRelPath(node.RelPath)
		}
		if key == "" {
			continue
		}
		node.RelPath = key
		out[key] = node
	}
	return out
}

func classifyMatchedDiffNodes(left, right DiffNode) string {
	if left.IsDir != right.IsDir {
		return DiffCategorySizeOrTimeDiff
	}
	if left.IsDir && right.IsDir {
		return DiffCategoryIdentical
	}

	if same, comparable := compareCompatibleHashes(left.Hash, right.Hash); comparable {
		if same {
			return DiffCategoryIdentical
		}
		return DiffCategorySizeOrTimeDiff
	}

	if left.Size != right.Size {
		return DiffCategorySizeOrTimeDiff
	}
	diff := left.ModTime.Sub(right.ModTime)
	if diff < 0 {
		diff = -diff
	}
	if diff <= FolderDiffModTimeTolerance {
		return DiffCategoryIdentical
	}
	return DiffCategorySizeOrTimeDiff
}

func compareCompatibleHashes(leftRaw, rightRaw string) (same bool, comparable bool) {
	lh := strings.ToLower(strings.TrimSpace(leftRaw))
	rh := strings.ToLower(strings.TrimSpace(rightRaw))
	if lh == "" || rh == "" {
		return false, false
	}
	lAlg, lVal, lHasAlg := strings.Cut(lh, ":")
	rAlg, rVal, rHasAlg := strings.Cut(rh, ":")
	if lHasAlg != rHasAlg {
		return false, false
	}
	if lHasAlg && strings.TrimSpace(lAlg) != strings.TrimSpace(rAlg) {
		return false, false
	}
	if lHasAlg {
		lVal = strings.TrimSpace(lVal)
		rVal = strings.TrimSpace(rVal)
		if lVal == "" || rVal == "" {
			return false, false
		}
		return lVal == rVal, true
	}
	return lh == rh, true
}

func unixSecondsOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// WalkVFSDiffTree 广度优先扫描云端 VFS 目录树，严格限制最大深度与单边最大条目数（50,000）。
func WalkVFSDiffTree(
	ctx context.Context,
	v *VFS,
	rootVFSPath string,
	maxDepth int,
	maxEntries int,
) (map[string]DiffNode, bool, error) {
	if v == nil {
		return nil, false, errs.Wrap(errs.ErrNotSupported, "vfs", "diff_walk", nil)
	}
	cleanRoot := cleanVFSPath(rootVFSPath)
	if cleanRoot == "/" {
		return nil, false, errs.WrapWithDetail(errs.ErrPermission, "vfs", "diff_walk", "root_forbidden", "不能直接对虚拟根目录 / 执行目录对比", nil)
	}
	rootEnt, err := v.Stat(ctx, cleanRoot)
	if err != nil {
		return nil, false, err
	}
	if !rootEnt.IsDir {
		return nil, false, errs.WrapWithDetail(errs.ErrNotDir, "vfs", "diff_walk", "not_dir", "云端对比路径必须是文件夹", nil)
	}

	depthLimit := NormalizeFolderDiffDepth(maxDepth)
	entryLimit := maxEntries
	if entryLimit <= 0 || entryLimit > FolderDiffMaxSideEntries {
		entryLimit = FolderDiffMaxSideEntries
	}

	type walkItem struct {
		vfsDir    string
		relPrefix string
		depth     int
	}
	nodes := make(map[string]DiffNode)
	queue := []walkItem{{vfsDir: cleanRoot, relPrefix: "", depth: 1}}
	truncated := false

	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, truncated, err
		}
		cur := queue[0]
		queue = queue[1:]

		entries, lsErr := v.List(ctx, cur.vfsDir)
		if lsErr != nil {
			return nil, truncated, lsErr
		}
		for _, ent := range entries {
			if len(nodes) >= entryLimit {
				truncated = true
				return nodes, true, nil
			}
			rel := ent.Name
			if cur.relPrefix != "" {
				rel = cur.relPrefix + "/" + ent.Name
			}
			rel = CleanDiffRelPath(rel)
			if rel == "" {
				continue
			}
			nodes[rel] = DiffNode{
				RelPath: rel,
				IsDir:   ent.IsDir,
				Size:    ent.Size,
				ModTime: ent.ModTime,
				Hash:    ent.Hash,
			}
			if ent.IsDir {
				if cur.depth < depthLimit {
					queue = append(queue, walkItem{
						vfsDir:    stdpath.Join(cur.vfsDir, ent.Name),
						relPrefix: rel,
						depth:     cur.depth + 1,
					})
				} else {
					truncated = true
				}
			}
		}
	}

	return nodes, truncated, nil
}

// WalkLocalDiffTree 广度优先扫描受控本地目录树，自动过滤敏感路径与符号链接循环，并限制深度与单边条目数。
func WalkLocalDiffTree(
	ctx context.Context,
	rootDir string,
	maxDepth int,
	maxEntries int,
	skipEntry func(name, fullPath string) bool,
) (map[string]DiffNode, bool, error) {
	realRoot, err := filepath.EvalSymlinks(filepath.Clean(rootDir))
	if err != nil {
		return nil, false, err
	}
	rootInfo, err := os.Stat(realRoot)
	if err != nil {
		return nil, false, err
	}
	if !rootInfo.IsDir() {
		return nil, false, errs.WrapWithDetail(errs.ErrNotDir, "local", "diff_walk", "not_dir", "本地对比路径必须是文件夹", nil)
	}

	depthLimit := NormalizeFolderDiffDepth(maxDepth)
	entryLimit := maxEntries
	if entryLimit <= 0 || entryLimit > FolderDiffMaxSideEntries {
		entryLimit = FolderDiffMaxSideEntries
	}

	type walkItem struct {
		absDir    string
		relPrefix string
		depth     int
	}
	nodes := make(map[string]DiffNode)
	visitedDirs := map[string]bool{
		canonicalLocalDirKey(realRoot): true,
	}
	queue := []walkItem{{absDir: realRoot, relPrefix: "", depth: 1}}
	truncated := false

	for len(queue) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, truncated, err
		}
		cur := queue[0]
		queue = queue[1:]

		dirEntries, rdErr := os.ReadDir(cur.absDir)
		if rdErr != nil {
			return nil, truncated, rdErr
		}
		for _, de := range dirEntries {
			name := de.Name()
			fullPath := filepath.Join(cur.absDir, name)
			if skipEntry != nil && skipEntry(name, fullPath) {
				continue
			}

			var isDir bool
			var size int64
			var modTime time.Time
			nextAbsDir := fullPath

			typ := de.Type()
			if typ&os.ModeSymlink != 0 {
				resolved, lErr := filepath.EvalSymlinks(fullPath)
				if lErr != nil {
					continue
				}
				if skipEntry != nil && skipEntry(filepath.Base(resolved), resolved) {
					continue
				}
				tfi, sErr := os.Stat(resolved)
				if sErr != nil {
					continue
				}
				isDir = tfi.IsDir()
				size = tfi.Size()
				modTime = tfi.ModTime()
				nextAbsDir = resolved
				if isDir {
					dk := canonicalLocalDirKey(resolved)
					if visitedDirs[dk] {
						continue
					}
					visitedDirs[dk] = true
				}
			} else {
				info, iErr := de.Info()
				if iErr != nil {
					continue
				}
				isDir = info.IsDir()
				size = info.Size()
				modTime = info.ModTime()
				if isDir {
					visitedDirs[canonicalLocalDirKey(fullPath)] = true
				}
			}

			if len(nodes) >= entryLimit {
				return nodes, true, nil
			}
			rel := name
			if cur.relPrefix != "" {
				rel = cur.relPrefix + "/" + name
			}
			rel = CleanDiffRelPath(rel)
			if rel == "" {
				continue
			}
			if isDir {
				size = 0
			}
			nodes[rel] = DiffNode{
				RelPath: rel,
				IsDir:   isDir,
				Size:    size,
				ModTime: modTime,
			}
			if isDir {
				if cur.depth < depthLimit {
					queue = append(queue, walkItem{
						absDir:    nextAbsDir,
						relPrefix: rel,
						depth:     cur.depth + 1,
					})
				} else {
					truncated = true
				}
			}
		}
	}

	return nodes, truncated, nil
}

func canonicalLocalDirKey(p string) string {
	clean := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}
