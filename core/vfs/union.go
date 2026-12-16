package vfs

import (
	"context"
	"errors"
	"fmt"
	stdpath "path"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

const maxUnionQuotaTimeout = 5 * time.Second

// UnionEntry 表示合并池虚拟目录中的一个文件或融合目录条目，并保留来源账号与底层 VFS 路径标注。
type UnionEntry struct {
	Name            string    `json:"name"`
	Path            string    `json:"path"`
	Size            int64     `json:"size"`
	ModTime         time.Time `json:"mod_time"`
	IsDir           bool      `json:"is_dir"`
	Hash            string    `json:"hash,omitempty"`
	SourceAccountID string    `json:"source_account_id"`
	SourceVFSPath   string    `json:"source_vfs_path"`
	SourceCount     int       `json:"source_count"`
}

// UnionMemberBinding 描述已绑定到运行期 VFS 挂载与驱动的合并池成员。
type UnionMemberBinding struct {
	AccountID     string
	MountVFSPath  string
	RootPath      string
	Priority      int
	ReadOnly      bool
	MountReadOnly bool
	Driver        driver.FSDriver
}

// UnionMemberError 描述并发读取合并池目录时单个成员发生的非 ErrNotFound 错误。
type UnionMemberError struct {
	AccountID string `json:"account_id"`
	Error     string `json:"error"`
}

// UnionWriteTarget 描述一次写入选盘路由选出的目标成员与剩余空间探测结果。
type UnionWriteTarget struct {
	Binding       UnionMemberBinding
	TargetRootVFS string
	FreeBytes     int64
	QuotaKnown    bool
}

func hasUnionDotDot(raw string) bool {
	s := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// JoinUnionMemberVFSPath 将成员挂载根路径、成员盘内作用域根路径与池内相对路径安全拼接为完整 VFS 路径。
func JoinUnionMemberVFSPath(mountVFSPath, rootPath, relPath string) (string, error) {
	if strings.ContainsRune(rootPath, 0) || strings.ContainsRune(relPath, 0) {
		return "", errs.WrapWithDetail(errs.ErrPermission, "vfs", "union_path", "invalid_path", "合并池路径包含非法空字符", nil)
	}
	if hasUnionDotDot(rootPath) || hasUnionDotDot(relPath) {
		return "", errs.WrapWithDetail(errs.ErrPermission, "vfs", "union_path", "invalid_path", "合并池路径禁止包含越界段 (..)", nil)
	}
	cleanMount := cleanVFSPath(mountVFSPath)
	if cleanMount == "" || cleanMount == "/" {
		return "", errs.WrapWithDetail(errs.ErrNotFound, "vfs", "union_path", "invalid_mount", "成员挂载路径无效", nil)
	}
	cleanRoot := cleanVFSPath(rootPath)
	base := cleanMount
	if cleanRoot != "/" {
		base = stdpath.Join(cleanMount, strings.TrimPrefix(cleanRoot, "/"))
	}
	cleanRel := cleanVFSPath(relPath)
	if cleanRel == "/" {
		return base, nil
	}
	return stdpath.Join(base, strings.TrimPrefix(cleanRel, "/")), nil
}

// ListUnion 并发列出合并池下全部成员在 relDir 的目录内容，并按 readPolicy 执行合并或优先级短路。
func ListUnion(
	ctx context.Context,
	v *VFS,
	members []UnionMemberBinding,
	readPolicy string,
	relDir string,
) ([]UnionEntry, []UnionMemberError, error) {
	if v == nil {
		return nil, nil, errs.Wrap(errs.ErrNotSupported, "vfs", "union_list", nil)
	}
	if strings.ContainsRune(relDir, 0) || hasUnionDotDot(relDir) {
		return nil, nil, errs.WrapWithDetail(errs.ErrPermission, "vfs", "union_list", "invalid_path", "合并池目录路径禁止包含越界段 (..)", nil)
	}
	cleanRelDir := cleanVFSPath(relDir)

	policy := strings.ToLower(strings.TrimSpace(readPolicy))
	if policy == "" {
		policy = store.UnionReadAllMerge
	}
	if policy != store.UnionReadAllMerge && policy != store.UnionReadFirstFound {
		return nil, nil, fmt.Errorf("vfs: 不支持的合并池读取策略 %q", readPolicy)
	}

	if len(members) == 0 {
		return []UnionEntry{}, []UnionMemberError{}, nil
	}

	sorted := make([]UnionMemberBinding, len(members))
	copy(sorted, members)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Priority < sorted[j].Priority
	})

	type memberListResult struct {
		entries []driver.Entry
		err     error
		missing bool
	}
	results := make([]memberListResult, len(sorted))

	var wg sync.WaitGroup
	for i := range sorted {
		idx := i
		m := sorted[idx]
		wg.Add(1)
		go func() {
			defer wg.Done()
			targetVFS, pathErr := JoinUnionMemberVFSPath(m.MountVFSPath, m.RootPath, cleanRelDir)
			if pathErr != nil {
				results[idx] = memberListResult{err: pathErr}
				return
			}
			ents, listErr := v.List(ctx, targetVFS)
			if listErr != nil {
				if errors.Is(listErr, errs.ErrNotFound) {
					results[idx] = memberListResult{missing: true}
					return
				}
				results[idx] = memberListResult{err: listErr}
				return
			}
			results[idx] = memberListResult{entries: ents}
		}()
	}
	wg.Wait()

	memberErrors := make([]UnionMemberError, 0)
	for i, res := range results {
		if res.err != nil {
			memberErrors = append(memberErrors, UnionMemberError{
				AccountID: sorted[i].AccountID,
				Error:     res.err.Error(),
			})
		}
	}

	var out []UnionEntry
	switch policy {
	case store.UnionReadFirstFound:
		out = make([]UnionEntry, 0)
		for i, res := range results {
			if res.err != nil || res.missing {
				continue
			}
			m := sorted[i]
			seen := make(map[string]bool, len(res.entries))
			for _, ent := range res.entries {
				if seen[ent.Name] {
					continue
				}
				seen[ent.Name] = true
				out = append(out, UnionEntry{
					Name:            ent.Name,
					Path:            stdpath.Join(cleanRelDir, ent.Name),
					Size:            ent.Size,
					ModTime:         ent.ModTime,
					IsDir:           ent.IsDir,
					Hash:            ent.Hash,
					SourceAccountID: m.AccountID,
					SourceVFSPath:   ent.Path,
					SourceCount:     1,
				})
			}
			break
		}

	case store.UnionReadAllMerge:
		merged := make(map[string]*UnionEntry)
		for i, res := range results {
			if res.err != nil || res.missing {
				continue
			}
			m := sorted[i]
			seenInMember := make(map[string]bool, len(res.entries))
			for _, ent := range res.entries {
				if seenInMember[ent.Name] {
					continue
				}
				seenInMember[ent.Name] = true

				if existing, ok := merged[ent.Name]; ok {
					if existing.IsDir && ent.IsDir {
						existing.SourceCount++
						if ent.ModTime.After(existing.ModTime) {
							existing.ModTime = ent.ModTime
						}
					}
					// 同名文件（或目录/文件冲突）按优先级保留先命中的最高优先级成员。
					continue
				}

				merged[ent.Name] = &UnionEntry{
					Name:            ent.Name,
					Path:            stdpath.Join(cleanRelDir, ent.Name),
					Size:            ent.Size,
					ModTime:         ent.ModTime,
					IsDir:           ent.IsDir,
					Hash:            ent.Hash,
					SourceAccountID: m.AccountID,
					SourceVFSPath:   ent.Path,
					SourceCount:     1,
				}
			}
		}
		out = make([]UnionEntry, 0, len(merged))
		for _, item := range merged {
			out = append(out, *item)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		li := strings.ToLower(out[i].Name)
		lj := strings.ToLower(out[j].Name)
		if li != lj {
			return li < lj
		}
		return out[i].Name < out[j].Name
	})

	return out, memberErrors, nil
}

// SelectWriteTarget 根据写入策略（most_free / first_fit / round_robin）为合并池上传选择目标可写成员。
func SelectWriteTarget(
	ctx context.Context,
	members []UnionMemberBinding,
	policy string,
	rrCounter *atomic.Uint64,
	quotaTimeout time.Duration,
) (UnionWriteTarget, error) {
	if quotaTimeout <= 0 || quotaTimeout > maxUnionQuotaTimeout {
		quotaTimeout = maxUnionQuotaTimeout
	}

	p := strings.ToLower(strings.TrimSpace(policy))
	if p == "" {
		p = store.UnionWriteMostFree
	}

	writable := make([]UnionMemberBinding, 0, len(members))
	rootVFSList := make([]string, 0, len(members))
	for _, m := range members {
		if m.ReadOnly || m.MountReadOnly || m.Driver == nil {
			continue
		}
		rootVFS, err := JoinUnionMemberVFSPath(m.MountVFSPath, m.RootPath, "/")
		if err != nil {
			continue
		}
		writable = append(writable, m)
		rootVFSList = append(rootVFSList, rootVFS)
	}
	if len(writable) == 0 {
		return UnionWriteTarget{}, errs.WrapWithDetail(errs.ErrPermission, "vfs", "union_write_target", "no_writable_member", "合并池中没有可写入的成员网盘", nil)
	}

	// 按 Priority 升序稳定排序，保证各策略在优先级一致时行为确定。
	order := make([]int, len(writable))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		return writable[order[a]].Priority < writable[order[b]].Priority
	})
	sortedWritable := make([]UnionMemberBinding, len(writable))
	sortedRoots := make([]string, len(writable))
	for i, origIdx := range order {
		sortedWritable[i] = writable[origIdx]
		sortedRoots[i] = rootVFSList[origIdx]
	}

	switch p {
	case store.UnionWriteRoundRobin:
		var seq uint64
		if rrCounter != nil {
			seq = rrCounter.Add(1) - 1
		}
		idx := int(seq % uint64(len(sortedWritable)))
		return UnionWriteTarget{
			Binding:       sortedWritable[idx],
			TargetRootVFS: sortedRoots[idx],
		}, nil

	case store.UnionWriteFirstFit:
		var firstHardErr error
		for i, m := range sortedWritable {
			qCtx, cancel := context.WithTimeout(ctx, quotaTimeout)
			q, err := m.Driver.Quota(qCtx)
			cancel()

			if err == nil {
				quotaKnown := q.Total > 0
				var freeBytes int64
				if quotaKnown {
					freeBytes = q.Total - q.Used
					if freeBytes < 0 {
						freeBytes = 0
					}
				}
				return UnionWriteTarget{
					Binding:       m,
					TargetRootVFS: sortedRoots[i],
					FreeBytes:     freeBytes,
					QuotaKnown:    quotaKnown,
				}, nil
			}
			if errors.Is(err, errs.ErrNotSupported) {
				return UnionWriteTarget{
					Binding:       m,
					TargetRootVFS: sortedRoots[i],
					FreeBytes:     0,
					QuotaKnown:    false,
				}, nil
			}
			if firstHardErr == nil {
				firstHardErr = err
			}
		}
		if ctx.Err() != nil {
			return UnionWriteTarget{}, ctx.Err()
		}
		// 若全部可写成员均返回硬错误且调用方未取消上下文，回退至优先级最高的可写成员。
		_ = firstHardErr
		return UnionWriteTarget{
			Binding:       sortedWritable[0],
			TargetRootVFS: sortedRoots[0],
		}, nil

	case store.UnionWriteMostFree:
		type candidate struct {
			idx     int
			target  UnionWriteTarget
			tier    int // 0=已知剩余配额且健康, 1=ErrNotSupported 或 Total<=0 诚实兜底, 2=硬错误
			hardErr error
		}
		cands := make([]candidate, len(sortedWritable))
		var wg sync.WaitGroup
		for i := range sortedWritable {
			idx := i
			m := sortedWritable[idx]
			rootVFS := sortedRoots[idx]
			wg.Add(1)
			go func() {
				defer wg.Done()
				qCtx, cancel := context.WithTimeout(ctx, quotaTimeout)
				q, err := m.Driver.Quota(qCtx)
				cancel()

				if err == nil && q.Total > 0 {
					free := q.Total - q.Used
					if free < 0 {
						free = 0
					}
					cands[idx] = candidate{
						idx:  idx,
						tier: 0,
						target: UnionWriteTarget{
							Binding:       m,
							TargetRootVFS: rootVFS,
							FreeBytes:     free,
							QuotaKnown:    true,
						},
					}
					return
				}
				if errors.Is(err, errs.ErrNotSupported) || (err == nil && q.Total <= 0) {
					cands[idx] = candidate{
						idx:  idx,
						tier: 1,
						target: UnionWriteTarget{
							Binding:       m,
							TargetRootVFS: rootVFS,
							FreeBytes:     0,
							QuotaKnown:    false,
						},
					}
					return
				}
				cands[idx] = candidate{
					idx:     idx,
					tier:    2,
					hardErr: err,
					target: UnionWriteTarget{
						Binding:       m,
						TargetRootVFS: rootVFS,
						FreeBytes:     0,
						QuotaKnown:    false,
					},
				}
			}()
		}
		wg.Wait()

		hasHealthy := false
		for _, c := range cands {
			if c.tier < 2 {
				hasHealthy = true
				break
			}
		}

		filtered := make([]candidate, 0, len(cands))
		for _, c := range cands {
			if hasHealthy && c.tier == 2 {
				continue
			}
			filtered = append(filtered, c)
		}
		if !hasHealthy && ctx.Err() != nil {
			return UnionWriteTarget{}, ctx.Err()
		}

		sort.SliceStable(filtered, func(i, j int) bool {
			ci, cj := filtered[i], filtered[j]
			if ci.tier != cj.tier {
				return ci.tier < cj.tier
			}
			if ci.tier == 0 && ci.target.FreeBytes != cj.target.FreeBytes {
				return ci.target.FreeBytes > cj.target.FreeBytes
			}
			if ci.target.Binding.Priority != cj.target.Binding.Priority {
				return ci.target.Binding.Priority < cj.target.Binding.Priority
			}
			return ci.idx < cj.idx
		})

		return filtered[0].target, nil

	default:
		return UnionWriteTarget{}, fmt.Errorf("vfs: 不支持的合并池写入策略 %q", policy)
	}
}
