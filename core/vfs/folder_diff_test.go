package vfs

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
)

func TestFolderDiffTreeMapsHashPriorityAndModTimeTolerance(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	left := map[string]DiffNode{
		"only_left.txt":       {RelPath: "only_left.txt", Size: 10, ModTime: base},
		"hash_same.bin":       {RelPath: "hash_same.bin", Size: 100, ModTime: base, Hash: "sha256:abc123"},
		"hash_diff.bin":       {RelPath: "hash_diff.bin", Size: 100, ModTime: base, Hash: "sha256:aaa"},
		"incompat_hash.bin":   {RelPath: "incompat_hash.bin", Size: 200, ModTime: base, Hash: "sha256:111"},
		"time_within_2s.txt":  {RelPath: "time_within_2s.txt", Size: 50, ModTime: base},
		"time_outside_2s.txt": {RelPath: "time_outside_2s.txt", Size: 50, ModTime: base},
		"size_diff.txt":       {RelPath: "size_diff.txt", Size: 50, ModTime: base},
		"sub":                 {RelPath: "sub", IsDir: true, ModTime: base},
		"dir_vs_file":         {RelPath: "dir_vs_file", IsDir: true, ModTime: base},
	}

	right := map[string]DiffNode{
		"only_right.txt":      {RelPath: "only_right.txt", Size: 20, ModTime: base},
		"hash_same.bin":       {RelPath: "hash_same.bin", Size: 100, ModTime: base.Add(2 * time.Hour), Hash: "SHA256:ABC123"},
		"hash_diff.bin":       {RelPath: "hash_diff.bin", Size: 100, ModTime: base, Hash: "sha256:bbb"},
		"incompat_hash.bin":   {RelPath: "incompat_hash.bin", Size: 200, ModTime: base.Add(time.Second), Hash: "md5:222"},
		"time_within_2s.txt":  {RelPath: "time_within_2s.txt", Size: 50, ModTime: base.Add(2 * time.Second)},
		"time_outside_2s.txt": {RelPath: "time_outside_2s.txt", Size: 50, ModTime: base.Add(3 * time.Second)},
		"size_diff.txt":       {RelPath: "size_diff.txt", Size: 51, ModTime: base},
		"sub":                 {RelPath: "sub", IsDir: true, ModTime: base.Add(time.Hour)},
		"dir_vs_file":         {RelPath: "dir_vs_file", IsDir: false, Size: 5, ModTime: base},
	}

	items := DiffTreeMaps(left, right)
	got := map[string]string{}
	for _, it := range items {
		got[it.RelPath] = it.Category
	}

	want := map[string]string{
		"only_left.txt":       DiffCategoryOnlyLeft,
		"only_right.txt":      DiffCategoryOnlyRight,
		"hash_same.bin":       DiffCategoryIdentical,
		"hash_diff.bin":       DiffCategorySizeOrTimeDiff,
		"incompat_hash.bin":   DiffCategoryIdentical,
		"time_within_2s.txt":  DiffCategoryIdentical,
		"time_outside_2s.txt": DiffCategorySizeOrTimeDiff,
		"size_diff.txt":       DiffCategorySizeOrTimeDiff,
		"sub":                 DiffCategoryIdentical,
		"dir_vs_file":         DiffCategorySizeOrTimeDiff,
	}

	for path, wCat := range want {
		if got[path] != wCat {
			t.Errorf("path %s: got=%s want=%s", path, got[path], wCat)
		}
	}
}

func TestFolderDiffWalkVFSAndLocalCaps(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	// 1. VFS 深度与条目数截断测试
	v := New(Config{StagingDir: filepath.Join(tmp, "staging")})
	drv := fakedriver.New("acc-1", "Quark", nil)
	_ = drv.MakeDir(ctx, "/", "d1")
	_ = drv.MakeDir(ctx, "/d1", "d2")
	_ = drv.Put(ctx, "/d1/d2", "deep.txt", bytes.NewReader([]byte("deep")), 4, time.Now())
	_ = drv.Put(ctx, "/", "top1.txt", bytes.NewReader([]byte("1")), 1, time.Now())
	_ = drv.Put(ctx, "/", "top2.txt", bytes.NewReader([]byte("2")), 1, time.Now())
	if err := v.Mount(store.Mount{ID: "m1", AccountID: "acc-1", VFSPath: "/cloud", Profile: ProfileDocs}, drv); err != nil {
		t.Fatal(err)
	}

	// maxDepth=1 应截断 d1 子树并标记 truncated=true
	nodesDepth, truncDepth, err := WalkVFSDiffTree(ctx, v, "/cloud", 1, FolderDiffMaxSideEntries)
	if err != nil {
		t.Fatal(err)
	}
	if !truncDepth {
		t.Fatal("maxDepth=1 存在未展开子目录，期望 truncated=true")
	}
	if _, hasDeep := nodesDepth["d1/d2/deep.txt"]; hasDeep {
		t.Fatal("maxDepth=1 不应包含深层条目")
	}

	// 条目上限截断测试
	nodesCap, truncCap, err := WalkVFSDiffTree(ctx, v, "/cloud", 12, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !truncCap || len(nodesCap) != 2 {
		t.Fatalf("期望条目数截断为 2 且 truncated=true: len=%d trunc=%v", len(nodesCap), truncCap)
	}

	// 2. 本地目录遍历与敏感文件过滤
	localRoot := filepath.Join(tmp, "local")
	if err := os.MkdirAll(filepath.Join(localRoot, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if err := os.WriteFile(filepath.Join(localRoot, fmt.Sprintf("f%d.txt", i)), []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(localRoot, "vault.key"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localRoot, "sub", "nested.txt"), []byte("nested"), 0o644); err != nil {
		t.Fatal(err)
	}

	localNodes, localTrunc, err := WalkLocalDiffTree(ctx, localRoot, 12, FolderDiffMaxSideEntries, func(name, _ string) bool {
		return strings.EqualFold(name, "vault.key")
	})
	if err != nil {
		t.Fatal(err)
	}
	if localTrunc {
		t.Fatalf("正常本地扫描不应 truncated: %+v", localNodes)
	}
	if _, leaked := localNodes["vault.key"]; leaked {
		t.Fatal("本地扫描不得包含 vault.key")
	}
	if _, ok := localNodes["sub/nested.txt"]; !ok {
		t.Fatalf("缺少深层本地文件 sub/nested.txt: %+v", localNodes)
	}
}
