package vfs

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

type unionQuotaMockDriver struct {
	*fakedriver.FakeDriver
	quotaFn func(ctx context.Context) (driver.QuotaInfo, error)
}

func (d *unionQuotaMockDriver) Quota(ctx context.Context) (driver.QuotaInfo, error) {
	if d.quotaFn != nil {
		return d.quotaFn(ctx)
	}
	return d.FakeDriver.Quota(ctx)
}

func TestUnionVFSListAllMergeAndFirstFound(t *testing.T) {
	ctx := context.Background()
	v := New(Config{StagingDir: filepath.Join(t.TempDir(), "staging")})

	drvA := fakedriver.New("acc-a", "BaiduNetdisk", nil)
	drvB := fakedriver.New("acc-b", "Quark", nil)
	drvC := fakedriver.New("acc-c", "139Yun", nil)

	tOld := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	tNew := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	// drvA: /pool/docs, /pool/shared.txt (size 5), /pool/only-a.txt
	_ = drvA.MakeDir(ctx, "/", "pool")
	_ = drvA.MakeDir(ctx, "/pool", "docs")
	_ = drvA.Put(ctx, "/pool/docs", "a.md", bytes.NewReader([]byte("aa")), 2, tOld)
	_ = drvA.Put(ctx, "/pool", "shared.txt", bytes.NewReader([]byte("alpha")), 5, tOld)
	_ = drvA.Put(ctx, "/pool", "only-a.txt", bytes.NewReader([]byte("a")), 1, tOld)

	// drvB: /docs (merged dir with same name), /shared.txt (size 10, lower priority -> suppressed in all_merge), /only-b.txt, /sub-only-b/hello.txt
	_ = drvB.MakeDir(ctx, "/", "docs")
	_ = drvB.Put(ctx, "/docs", "b.md", bytes.NewReader([]byte("bbb")), 3, tNew)
	_ = drvB.Put(ctx, "/", "shared.txt", bytes.NewReader([]byte("beta-long!")), 10, tNew)
	_ = drvB.Put(ctx, "/", "only-b.txt", bytes.NewReader([]byte("b")), 1, tNew)
	_ = drvB.MakeDir(ctx, "/", "sub-only-b")
	_ = drvB.Put(ctx, "/sub-only-b", "hello.txt", bytes.NewReader([]byte("hi")), 2, tNew)

	// drvC: 模拟 List 时发生网络硬错误（需记入 member_errors 而不阻断其余健康成员）
	drvC.SetFaultHook(func(op, _ string) error {
		if op == "list" {
			return errs.Wrap(errs.ErrNetwork, "139Yun", "list", errors.New("dial timeout"))
		}
		return nil
	})

	if err := v.Mount(store.Mount{ID: "m-a", AccountID: "acc-a", VFSPath: "/drive-a", Profile: ProfileDocs}, drvA); err != nil {
		t.Fatal(err)
	}
	if err := v.Mount(store.Mount{ID: "m-b", AccountID: "acc-b", VFSPath: "/drive-b", Profile: ProfileDocs}, drvB); err != nil {
		t.Fatal(err)
	}
	if err := v.Mount(store.Mount{ID: "m-c", AccountID: "acc-c", VFSPath: "/drive-c", Profile: ProfileDocs}, drvC); err != nil {
		t.Fatal(err)
	}

	members := []UnionMemberBinding{
		{AccountID: "acc-b", MountVFSPath: "/drive-b", RootPath: "/", Priority: 2, Driver: drvB},
		{AccountID: "acc-a", MountVFSPath: "/drive-a", RootPath: "/pool", Priority: 1, Driver: drvA},
		{AccountID: "acc-c", MountVFSPath: "/drive-c", RootPath: "/", Priority: 3, Driver: drvC},
	}

	// 拒绝路径越界 (..)
	if _, _, err := ListUnion(ctx, v, members, store.UnionReadAllMerge, "/../etc"); err == nil {
		t.Fatal("expected error for .. segment in relDir")
	}

	// all_merge：融合同名目录 docs（SourceCount=2）、碰撞文件 shared.txt 保留 acc-a、保留 acc-c 报错
	entries, memErrs, err := ListUnion(ctx, v, members, store.UnionReadAllMerge, "/")
	if err != nil {
		t.Fatalf("ListUnion(all_merge) failed: %v", err)
	}
	if len(memErrs) != 1 || memErrs[0].AccountID != "acc-c" {
		t.Fatalf("expected 1 member error for acc-c, got %+v", memErrs)
	}

	byName := make(map[string]UnionEntry, len(entries))
	for _, ent := range entries {
		byName[ent.Name] = ent
	}
	docsEnt, ok := byName["docs"]
	if !ok || !docsEnt.IsDir || docsEnt.SourceCount != 2 || docsEnt.SourceAccountID != "acc-a" || docsEnt.SourceVFSPath != "/drive-a/pool/docs" {
		t.Fatalf("unexpected fused docs dir: %+v", docsEnt)
	}
	sharedEnt, ok := byName["shared.txt"]
	if !ok || sharedEnt.IsDir || sharedEnt.Size != 5 || sharedEnt.SourceAccountID != "acc-a" || sharedEnt.SourceVFSPath != "/drive-a/pool/shared.txt" {
		t.Fatalf("expected highest priority acc-a for shared.txt, got %+v", sharedEnt)
	}
	if _, ok := byName["only-a.txt"]; !ok {
		t.Fatalf("missing only-a.txt in merged entries: %+v", entries)
	}
	if _, ok := byName["only-b.txt"]; !ok {
		t.Fatalf("missing only-b.txt in merged entries: %+v", entries)
	}

	// 子目录仅在 acc-b 存在时，acc-a 的 ErrNotFound 被静默忽略且不产生 member_error
	subEntries, subErrs, err := ListUnion(ctx, v, members[:2], store.UnionReadAllMerge, "/sub-only-b")
	if err != nil {
		t.Fatalf("ListUnion(/sub-only-b) failed: %v", err)
	}
	if len(subErrs) != 0 {
		t.Fatalf("expected ErrNotFound to be ignored cleanly, got member_errors=%+v", subErrs)
	}
	if len(subEntries) != 1 || subEntries[0].Name != "hello.txt" || subEntries[0].SourceAccountID != "acc-b" {
		t.Fatalf("unexpected /sub-only-b entries: %+v", subEntries)
	}

	// first_found：仅返回按优先级第一个存在该目录的成员（docs 在 acc-a 存在，只含 a.md）
	ffRoot, _, err := ListUnion(ctx, v, members[:2], store.UnionReadFirstFound, "/docs")
	if err != nil {
		t.Fatalf("ListUnion(first_found /docs) failed: %v", err)
	}
	if len(ffRoot) != 1 || ffRoot[0].Name != "a.md" || ffRoot[0].SourceAccountID != "acc-a" {
		t.Fatalf("expected first_found /docs from acc-a only, got %+v", ffRoot)
	}

	// first_found：acc-a 没有 /sub-only-b，回退到 acc-b
	ffSub, _, err := ListUnion(ctx, v, members[:2], store.UnionReadFirstFound, "/sub-only-b")
	if err != nil {
		t.Fatalf("ListUnion(first_found /sub-only-b) failed: %v", err)
	}
	if len(ffSub) != 1 || ffSub[0].Name != "hello.txt" || ffSub[0].SourceAccountID != "acc-b" {
		t.Fatalf("expected first_found /sub-only-b fallback to acc-b, got %+v", ffSub)
	}
}

func TestUnionVFSSelectWriteTargetMostFreeAndFallback(t *testing.T) {
	ctx := context.Background()
	const gib = int64(1 << 30)

	// 20GB 剩余 vs 80GB 剩余，另有 200GB 只读盘不应被选中
	drv20 := &unionQuotaMockDriver{
		FakeDriver: fakedriver.New("acc-20g", "BaiduNetdisk", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{Total: 100 * gib, Used: 80 * gib}, nil
		},
	}
	drv80 := &unionQuotaMockDriver{
		FakeDriver: fakedriver.New("acc-80g", "Quark", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{Total: 100 * gib, Used: 20 * gib}, nil
		},
	}
	drvRO := &unionQuotaMockDriver{
		FakeDriver: fakedriver.New("acc-ro", "AliyundriveOpen", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{Total: 200 * gib, Used: 0}, nil
		},
	}
	drvUnsupported := &unionQuotaMockDriver{
		FakeDriver: fakedriver.New("acc-nosup", "139Yun", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{}, errs.ErrNotSupported
		},
	}
	drvHardErr := &unionQuotaMockDriver{
		FakeDriver: fakedriver.New("acc-err", "PikPak", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{}, errs.Wrap(errs.ErrNetwork, "PikPak", "quota", errors.New("unreachable"))
		},
	}

	target, err := SelectWriteTarget(ctx, []UnionMemberBinding{
		{AccountID: "acc-ro", MountVFSPath: "/drive-ro", RootPath: "/", Priority: 0, ReadOnly: true, Driver: drvRO},
		{AccountID: "acc-nosup", MountVFSPath: "/drive-nosup", RootPath: "/", Priority: 1, Driver: drvUnsupported},
		{AccountID: "acc-20g", MountVFSPath: "/drive-20", RootPath: "/pool", Priority: 2, Driver: drv20},
		{AccountID: "acc-80g", MountVFSPath: "/drive-80", RootPath: "/sub", Priority: 3, Driver: drv80},
		{AccountID: "acc-err", MountVFSPath: "/drive-err", RootPath: "/", Priority: 4, Driver: drvHardErr},
	}, store.UnionWriteMostFree, nil, 2*time.Second)
	if err != nil {
		t.Fatalf("SelectWriteTarget(most_free) failed: %v", err)
	}
	if target.Binding.AccountID != "acc-80g" || !target.QuotaKnown || target.FreeBytes != 80*gib || target.TargetRootVFS != "/drive-80/sub" {
		t.Fatalf("expected acc-80g with 80GiB free, got %+v", target)
	}

	// 若所有已知容量盘缺席，仅剩 ErrNotSupported 与硬错误盘，则排除硬错误盘并诚实兜底到 ErrNotSupported（QuotaKnown=false）
	fallbackTarget, err := SelectWriteTarget(ctx, []UnionMemberBinding{
		{AccountID: "acc-err", MountVFSPath: "/drive-err", RootPath: "/", Priority: 1, Driver: drvHardErr},
		{AccountID: "acc-nosup", MountVFSPath: "/drive-nosup", RootPath: "/", Priority: 2, Driver: drvUnsupported},
	}, store.UnionWriteMostFree, nil, 2*time.Second)
	if err != nil {
		t.Fatalf("SelectWriteTarget(most_free fallback) failed: %v", err)
	}
	if fallbackTarget.Binding.AccountID != "acc-nosup" || fallbackTarget.QuotaKnown || fallbackTarget.FreeBytes != 0 {
		t.Fatalf("expected honest ErrNotSupported fallback with QuotaKnown=false, got %+v", fallbackTarget)
	}
}

func TestUnionVFSSelectWriteTargetFirstFitAndRoundRobin(t *testing.T) {
	ctx := context.Background()

	drvErr := &unionQuotaMockDriver{
		FakeDriver: fakedriver.New("acc-err", "BaiduNetdisk", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{}, errs.Wrap(errs.ErrNetwork, "BaiduNetdisk", "quota", errors.New("timeout"))
		},
	}
	drvA := &unionQuotaMockDriver{
		FakeDriver: fakedriver.New("acc-a", "139Yun", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{}, errs.ErrNotSupported
		},
	}
	drvB := &unionQuotaMockDriver{
		FakeDriver: fakedriver.New("acc-b", "Quark", nil),
		quotaFn: func(context.Context) (driver.QuotaInfo, error) {
			return driver.QuotaInfo{Total: 50 << 30, Used: 10 << 30}, nil
		},
	}

	members := []UnionMemberBinding{
		{AccountID: "acc-b", MountVFSPath: "/drive-b", RootPath: "/", Priority: 3, Driver: drvB},
		{AccountID: "acc-err", MountVFSPath: "/drive-err", RootPath: "/", Priority: 1, Driver: drvErr},
		{AccountID: "acc-a", MountVFSPath: "/drive-a", RootPath: "/", Priority: 2, Driver: drvA},
	}

	// first_fit 跳过硬错误 Priority=1，选出健康的 Priority=2（即使其 Quota 返回 ErrNotSupported）
	ffTarget, err := SelectWriteTarget(ctx, members, store.UnionWriteFirstFit, nil, 2*time.Second)
	if err != nil {
		t.Fatalf("SelectWriteTarget(first_fit) failed: %v", err)
	}
	if ffTarget.Binding.AccountID != "acc-a" {
		t.Fatalf("expected first_fit to skip hard error and select acc-a (priority 2), got %+v", ffTarget)
	}

	// round_robin 按 Priority 升序原子轮询全部可写成员
	var rrCounter atomic.Uint64
	rrMembers := []UnionMemberBinding{
		{AccountID: "acc-b", MountVFSPath: "/drive-b", RootPath: "/", Priority: 2, Driver: drvB},
		{AccountID: "acc-a", MountVFSPath: "/drive-a", RootPath: "/", Priority: 1, Driver: drvA},
		{AccountID: "acc-ro", MountVFSPath: "/drive-ro", RootPath: "/", Priority: 0, MountReadOnly: true, Driver: drvB},
	}
	var gotSeq []string
	for i := 0; i < 4; i++ {
		tgt, err := SelectWriteTarget(ctx, rrMembers, store.UnionWriteRoundRobin, &rrCounter, 2*time.Second)
		if err != nil {
			t.Fatalf("round_robin step %d failed: %v", i, err)
		}
		gotSeq = append(gotSeq, tgt.Binding.AccountID)
	}
	wantSeq := []string{"acc-a", "acc-b", "acc-a", "acc-b"}
	for i := range wantSeq {
		if gotSeq[i] != wantSeq[i] {
			t.Fatalf("round_robin sequence mismatch: got=%v want=%v", gotSeq, wantSeq)
		}
	}

	// 全员只读应返回 ErrPermission
	if _, err := SelectWriteTarget(ctx, []UnionMemberBinding{
		{AccountID: "acc-ro", MountVFSPath: "/drive-ro", RootPath: "/", Priority: 1, ReadOnly: true, Driver: drvB},
	}, store.UnionWriteMostFree, nil, 2*time.Second); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("expected ErrPermission when all members read-only, got %v", err)
	}
}
