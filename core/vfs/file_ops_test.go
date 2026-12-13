package vfs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	stdpath "path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

type nativeCopyTestDriver struct {
	*fakedriver.FakeDriver
	copyCalls atomic.Int32
	copyErr   error
}

func (n *nativeCopyTestDriver) Copy(ctx context.Context, srcPath, dstDirPath string) error {
	n.copyCalls.Add(1)
	if n.copyErr != nil {
		return n.copyErr
	}
	return copyNodeTreeInFake(ctx, n.FakeDriver, srcPath, dstDirPath)
}

func copyNodeTreeInFake(ctx context.Context, f *fakedriver.FakeDriver, srcPath, dstDirPath string) error {
	ent, err := f.Stat(ctx, srcPath)
	if err != nil {
		return err
	}
	dstPath := stdpath.Join(dstDirPath, ent.Name)
	if !ent.IsDir {
		lk, err := f.ResolveLink(ctx, srcPath, nil)
		if err != nil {
			return err
		}
		rc, err := lk.OpenRange(ctx, 0, -1)
		if err != nil {
			return err
		}
		data, rErr := io.ReadAll(rc)
		_ = rc.Close()
		if rErr != nil {
			return rErr
		}
		return f.Put(ctx, dstDirPath, ent.Name, bytes.NewReader(data), int64(len(data)), ent.ModTime)
	}
	if err := f.MakeDir(ctx, dstDirPath, ent.Name); err != nil && !errors.Is(err, errs.ErrAlreadyExists) {
		return err
	}
	children, err := f.List(ctx, srcPath)
	if err != nil {
		return err
	}
	for _, ch := range children {
		if err := copyNodeTreeInFake(ctx, f, ch.Path, dstPath); err != nil {
			return err
		}
	}
	return nil
}

type badSizeVerifyDriver struct {
	*fakedriver.FakeDriver
	corruptPath string
}

func (b *badSizeVerifyDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	ent, err := b.FakeDriver.Stat(ctx, relPath)
	if err == nil && relPath == b.corruptPath {
		ent.Size += 17
	}
	return ent, err
}

func readAllFromVFS(t *testing.T, v *VFS, vfsPath string) []byte {
	t.Helper()
	ctx := context.Background()
	lk, _, err := v.ResolveLink(ctx, vfsPath, make(http.Header))
	if err != nil {
		t.Fatalf("ResolveLink(%s) 失败: %v", vfsPath, err)
	}
	rc, err := lk.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatalf("OpenRange(%s) 失败: %v", vfsPath, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", vfsPath, err)
	}
	return data
}

func TestSameMountNativeCopierAndFallbackRecursiveCopy(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	v := New(Config{StagingDir: t.TempDir(), Now: func() time.Time { return now }})

	nativeDrv := &nativeCopyTestDriver{FakeDriver: fakedriver.New("acc-139", "139Yun", nil)}
	_ = nativeDrv.MakeDir(ctx, "/", "docs")
	_ = nativeDrv.MakeDir(ctx, "/docs", "sub")
	_ = nativeDrv.MakeDir(ctx, "/docs/sub", "empty")
	_ = nativeDrv.MakeDir(ctx, "/", "backup")
	_ = nativeDrv.Put(ctx, "/docs", "a.txt", bytes.NewReader([]byte("alpha")), 5, now)
	_ = nativeDrv.Put(ctx, "/docs/sub", "b.bin", bytes.NewReader([]byte("beta-bytes")), 10, now)

	if err := v.Mount(store.Mount{ID: "m1", AccountID: "acc-139", VFSPath: "/yun139", Profile: ProfileDocs}, nativeDrv); err != nil {
		t.Fatal(err)
	}

	// 1. 同盘复制文件夹优先命中 driver.Copier。
	res, err := v.CopyEntry(ctx, ctx, "/yun139/docs", "/yun139/backup", FileOpOptions{OnConflict: ConflictAsk})
	if err != nil {
		t.Fatalf("同盘原生复制失败: %v", err)
	}
	if !res.UsedNativeCopy || nativeDrv.copyCalls.Load() != 1 || res.DstPath != "/yun139/backup/docs" {
		t.Fatalf("期望命中原生 Copier 1 次，实际 res=%+v calls=%d", res, nativeDrv.copyCalls.Load())
	}
	if got := string(readAllFromVFS(t, v, "/yun139/backup/docs/sub/b.bin")); got != "beta-bytes" {
		t.Fatalf("原生复制后子文件内容异常: %q", got)
	}

	// 2. 自复制死循环拦截。
	if _, selfErr := v.CopyEntry(ctx, ctx, "/yun139/docs", "/yun139/docs/sub", FileOpOptions{OnConflict: ConflictAsk}); !errors.Is(selfErr, errs.ErrNotSupported) {
		t.Fatalf("复制到自身子目录应拦截为 ErrNotSupported，实际=%v", selfErr)
	}

	// 3. 原生 Copier 返回 ErrNotSupported 时无缝降级递归流式复制（含空目录与 0B 文件）。
	nativeDrv.copyErr = errs.Wrap(errs.ErrNotSupported, "139Yun", "copy", nil)
	_ = nativeDrv.Put(ctx, "/docs", "zero.txt", bytes.NewReader(nil), 0, now)
	_ = nativeDrv.MakeDir(ctx, "/", "fallback_dst")

	fbRes, err := v.CopyEntry(ctx, ctx, "/yun139/docs", "/yun139/fallback_dst", FileOpOptions{OnConflict: ConflictAsk})
	if err != nil {
		t.Fatalf("回退递归复制失败: %v", err)
	}
	if fbRes.UsedNativeCopy || fbRes.FilesCopied != 3 || fbRes.DirsCreated != 3 {
		t.Fatalf("递归复制统计异常: %+v", fbRes)
	}
	if got := string(readAllFromVFS(t, v, "/yun139/fallback_dst/docs/a.txt")); got != "alpha" {
		t.Fatalf("递归复制文件内容不符: %q", got)
	}
	if _, err := v.Stat(ctx, "/yun139/fallback_dst/docs/sub/empty"); err != nil {
		t.Fatalf("空子目录未复制到目标: %v", err)
	}

	// 4. 同目录复制自动生成 "(副本)" 且支持 rename/skip/ask/overwrite。
	dupRes, err := v.CopyEntry(ctx, ctx, "/yun139/docs/a.txt", "/yun139/docs", FileOpOptions{OnConflict: ConflictAsk})
	if err != nil || dupRes.DstPath != "/yun139/docs/a (副本).txt" {
		t.Fatalf("同目录复制应自动生成副本名: res=%+v err=%v", dupRes, err)
	}
	if _, cErr := v.CopyEntry(ctx, ctx, "/yun139/docs/a.txt", "/yun139/docs/sub", FileOpOptions{OnConflict: ConflictAsk}); cErr != nil {
		t.Fatalf("无冲突复制到 sub 失败: %v", cErr)
	}
	if _, cErr := v.CopyEntry(ctx, ctx, "/yun139/docs/a.txt", "/yun139/docs/sub", FileOpOptions{OnConflict: ConflictAsk}); !errors.Is(cErr, errs.ErrConflict) {
		t.Fatalf("ConflictAsk 应返回 ErrConflict，实际=%v", cErr)
	}
	skipRes, err := v.CopyEntry(ctx, ctx, "/yun139/docs/a.txt", "/yun139/docs/sub", FileOpOptions{OnConflict: ConflictSkip})
	if err != nil || !skipRes.Skipped {
		t.Fatalf("ConflictSkip 异常: res=%+v err=%v", skipRes, err)
	}
	rnRes, err := v.CopyEntry(ctx, ctx, "/yun139/docs/a.txt", "/yun139/docs/sub", FileOpOptions{OnConflict: ConflictRename})
	if err != nil || rnRes.DstPath != "/yun139/docs/sub/a (1).txt" {
		t.Fatalf("ConflictRename 异常: res=%+v err=%v", rnRes, err)
	}
}

func TestCrossMountMoveVerificationAndAtomicSourceProtection(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	v := New(Config{StagingDir: t.TempDir(), Now: func() time.Time { return now }})

	srcDrv := fakedriver.New("acc-src", "139Yun", nil)
	dstDrv := fakedriver.New("acc-dst", "Quark", nil)

	_ = srcDrv.MakeDir(ctx, "/", "proj")
	_ = srcDrv.MakeDir(ctx, "/proj", "assets")
	_ = srcDrv.Put(ctx, "/proj", "readme.md", bytes.NewReader([]byte("# Project")), 9, now)
	_ = srcDrv.Put(ctx, "/proj/assets", "logo.bin", bytes.NewReader([]byte("LOGO-12345")), 10, now)

	_ = v.Mount(store.Mount{ID: "m-src", AccountID: "acc-src", VFSPath: "/src", Profile: ProfileDocs}, srcDrv)
	_ = v.Mount(store.Mount{ID: "m-dst", AccountID: "acc-dst", VFSPath: "/dst", Profile: ProfileStream}, dstDrv)

	// 1. 目标写入失败时绝不能删除源文件。
	dstDrv.SetFaultHook(func(op, p string) error {
		if op == "put" && strings.Contains(p, "logo.bin") {
			return errs.Wrap(errs.ErrNetwork, "Quark", "put", nil)
		}
		return nil
	})
	if _, err := v.MoveEntry(ctx, ctx, "/src/proj", "/dst", FileOpOptions{OnConflict: ConflictOverwrite}); err == nil {
		t.Fatalf("目标上传失败时 MoveEntry 应报错")
	}
	if _, err := srcDrv.Stat(ctx, "/proj/assets/logo.bin"); err != nil {
		t.Fatalf("目标写入失败后源文件必须完好保留，实际 err=%v", err)
	}
	dstDrv.SetFaultHook(nil)

	// 2. 失败后的重试（ConflictOverwrite 合并已存在的目标子目录）应顺利完成并删除源目录。
	_ = srcDrv.Put(ctx, "/", "single.txt", bytes.NewReader([]byte("single-payload")), 14, now)
	mvDirRes, err := v.MoveEntry(ctx, ctx, "/src/proj", "/dst", FileOpOptions{OnConflict: ConflictOverwrite})
	if err != nil {
		t.Fatalf("跨盘目录重试移动失败: %v", err)
	}
	if !mvDirRes.CrossMount || !mvDirRes.IsDir || mvDirRes.FilesMoved != 2 || mvDirRes.BytesMoved != 19 {
		t.Fatalf("跨盘目录移动结果异常: %+v", mvDirRes)
	}
	if _, err := srcDrv.Stat(ctx, "/proj"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("跨盘移动后源目录应已被删除，实际=%v", err)
	}
	if got := string(readAllFromVFS(t, v, "/dst/proj/assets/logo.bin")); got != "LOGO-12345" {
		t.Fatalf("跨盘移动后目标文件内容不一致: %q", got)
	}

	// 2b. 全新跨盘嵌套目录移动应准确统计 DirsCreated == 2 与 FilesMoved == 2。
	_ = srcDrv.MakeDir(ctx, "/", "fresh")
	_ = srcDrv.MakeDir(ctx, "/fresh", "nested")
	_ = srcDrv.Put(ctx, "/fresh", "one.txt", bytes.NewReader([]byte("111")), 3, now)
	_ = srcDrv.Put(ctx, "/fresh/nested", "two.txt", bytes.NewReader([]byte("2222")), 4, now)
	freshRes, err := v.MoveEntry(ctx, ctx, "/src/fresh", "/dst", FileOpOptions{OnConflict: ConflictAsk})
	if err != nil {
		t.Fatalf("全新跨盘目录移动失败: %v", err)
	}
	if !freshRes.CrossMount || !freshRes.IsDir || freshRes.DirsCreated != 2 || freshRes.FilesMoved != 2 || freshRes.BytesMoved != 7 {
		t.Fatalf("全新跨盘目录移动统计异常: %+v", freshRes)
	}
	if _, err := srcDrv.Stat(ctx, "/fresh"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("全新跨盘移动后源目录应已被删除，实际=%v", err)
	}

	// 3. 校验阶段发现字节数不匹配时绝不能删除源文件。
	badDrv := &badSizeVerifyDriver{
		FakeDriver:  fakedriver.New("acc-bad", "Thunder", nil),
		corruptPath: "/single.txt",
	}
	_ = v.Mount(store.Mount{ID: "m-bad", AccountID: "acc-bad", VFSPath: "/bad", Profile: ProfileStream}, badDrv)
	if _, err := v.MoveEntry(ctx, ctx, "/src/single.txt", "/bad", FileOpOptions{OnConflict: ConflictOverwrite}); err == nil {
		t.Fatalf("目标大小校验不匹配时 MoveEntry 应拒绝删源并报错")
	}
	if _, err := srcDrv.Stat(ctx, "/single.txt"); err != nil {
		t.Fatalf("校验失败后源文件 single.txt 必须保留，实际=%v", err)
	}
}

func TestNoOverwriteUploadPreDeleteAndBaiduZeroByteConsistency(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	v := New(Config{StagingDir: t.TempDir(), Now: func() time.Time { return now }})

	// 1. 模拟 AliyundriveOpen / WoPan 的 NoOverwriteUpload=true：若未先删直接 Put 同名文件即报 ErrAlreadyExists。
	for _, drvName := range []string{"AliyundriveOpen", "WoPan"} {
		drv := fakedriver.New("acc-"+drvName, drvName, nil)
		drv.SetFaultHook(func(op, p string) error {
			if op == "put" {
				if _, err := drv.Stat(ctx, p); err == nil {
					return errs.Wrap(errs.ErrAlreadyExists, drvName, "put", nil)
				}
			}
			return nil
		})
		vfsMount := "/" + strings.ToLower(drvName)
		_ = v.Mount(store.Mount{ID: "m-" + drvName, AccountID: "acc-" + drvName, VFSPath: vfsMount, Profile: ProfileStream}, drv)

		_ = drv.Put(ctx, "/", "doc.txt", bytes.NewReader([]byte("old-content")), 11, now)
		if !RequiresPreDeleteOnOverwrite(drv) {
			t.Fatalf("%s 应识别为 RequiresPreDeleteOnOverwrite", drvName)
		}

		// CreateEmptyFile overwrite 应自动先删旧文件再写入成功。
		fp, skipped, err := v.CreateEmptyFile(ctx, vfsMount+"/doc.txt", ConflictOverwrite)
		if err != nil || skipped || fp != vfsMount+"/doc.txt" {
			t.Fatalf("%s CreateEmptyFile overwrite 失败: fp=%s skipped=%v err=%v", drvName, fp, skipped, err)
		}
		if ent, err := v.Stat(ctx, vfsMount+"/doc.txt"); err != nil || ent.Size != 0 {
			t.Fatalf("%s 覆写空白文件后 Stat 应为 0B，实际=%+v err=%v", drvName, ent, err)
		}

		// 跨盘 CopyEntry overwrite 到 NoOverwriteUpload 目标应先删再写入成功。
		src := fakedriver.New("acc-src-"+drvName, "139Yun", nil)
		_ = src.Put(ctx, "/", "doc.txt", bytes.NewReader([]byte("new-from-139")), 12, now)
		_ = v.Mount(store.Mount{ID: "m-src-" + drvName, AccountID: "acc-src-" + drvName, VFSPath: "/src_" + drvName, Profile: ProfileStream}, src)
		cpRes, err := v.CopyEntry(ctx, ctx, "/src_"+drvName+"/doc.txt", vfsMount, FileOpOptions{OnConflict: ConflictOverwrite})
		if err != nil || cpRes.BytesCopied != 12 {
			t.Fatalf("%s CopyEntry overwrite 失败: res=%+v err=%v", drvName, cpRes, err)
		}
		if got := string(readAllFromVFS(t, v, vfsMount+"/doc.txt")); got != "new-from-139" {
			t.Fatalf("%s 覆写后内容不符: %q", drvName, got)
		}
	}

	// 2. BaiduNetdisk 0 字节写入占位全链路：新建空白文件 -> Stat/List -> 重命名 -> 移动 -> 跨盘复制 -> 覆写非空文件 -> 删除。
	bdDrv := fakedriver.New("acc-bd", "BaiduNetdisk", nil)
	bdDrv.SetFaultHook(func(op, _ string) error {
		if op == "put" {
			// 仅放行非空写入的检测在具体用例通过读取判断；这里专门模拟 0B 返回 ErrNotSupported。
			return nil
		}
		return nil
	})
	_ = bdDrv.MakeDir(ctx, "/", "notes")
	_ = bdDrv.Put(ctx, "/", "stale.txt", bytes.NewReader([]byte("stale")), 5, now)
	bdWrapper := &zeroByteRejectDriver{FakeDriver: bdDrv}
	_ = v.Mount(store.Mount{ID: "m-bd", AccountID: "acc-bd", VFSPath: "/baidu", Profile: ProfileDocs}, bdWrapper)

	fp, _, err := v.CreateEmptyFile(ctx, "/baidu/blank.md", ConflictAsk)
	if err != nil || fp != "/baidu/blank.md" {
		t.Fatalf("百度 0B 创建空白文件应兼容成功: fp=%s err=%v", fp, err)
	}
	if ent, err := v.Stat(ctx, "/baidu/blank.md"); err != nil || ent.Size != 0 {
		t.Fatalf("百度 0B 占位 Stat 异常: %+v err=%v", ent, err)
	}
	// 重命名与同盘移动 0B 占位。
	mv1, err := v.MoveEntry(ctx, ctx, "/baidu/blank.md", "/baidu/notes", FileOpOptions{NewName: "renamed.md", OnConflict: ConflictAsk})
	if err != nil || mv1.DstPath != "/baidu/notes/renamed.md" {
		t.Fatalf("百度 0B 占位移动重命名失败: res=%+v err=%v", mv1, err)
	}
	if _, err := v.Stat(ctx, "/baidu/blank.md"); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("0B 占位移动后原路径应不存在，实际=%v", err)
	}
	// 覆写远端非空文件为 0B 时，旧远端文件应被清理，List/Stat 均返回 0B。
	if _, _, err := v.CreateEmptyFile(ctx, "/baidu/stale.txt", ConflictOverwrite); err != nil {
		t.Fatalf("百度用 0B 覆盖旧远端文件失败: %v", err)
	}
	if ent, err := v.Stat(ctx, "/baidu/stale.txt"); err != nil || ent.Size != 0 {
		t.Fatalf("百度覆盖旧文件为 0B 后 Stat 应为 0，实际=%+v err=%v", ent, err)
	}
	// 跨盘复制 0B 占位到普通盘应成功创建 0B 文件。
	other := fakedriver.New("acc-other", "139Yun", nil)
	_ = v.Mount(store.Mount{ID: "m-other", AccountID: "acc-other", VFSPath: "/other", Profile: ProfileStream}, other)
	if cp0, err := v.CopyEntry(ctx, ctx, "/baidu/notes/renamed.md", "/other", FileOpOptions{OnConflict: ConflictAsk}); err != nil || cp0.BytesCopied != 0 {
		t.Fatalf("跨盘复制 0B 占位失败: res=%+v err=%v", cp0, err)
	}
	if ent, err := other.Stat(ctx, "/renamed.md"); err != nil || ent.Size != 0 {
		t.Fatalf("普通盘应收到真实 0B 文件: %+v err=%v", ent, err)
	}
}

type zeroByteRejectDriver struct {
	*fakedriver.FakeDriver
}

func (z *zeroByteRejectDriver) Put(ctx context.Context, dstDirPath, name string, r io.Reader, size int64, modTime time.Time) error {
	if size == 0 {
		return errs.WrapWithDetail(errs.ErrNotSupported, "BaiduNetdisk", "put", "empty_file_not_allowed", "禁止上传 0 字节空文件", nil)
	}
	return z.FakeDriver.Put(ctx, dstDirPath, name, r, size, modTime)
}

func TestScopedCryptBoundaryAndStatDirSummaryConcurrency(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	v := New(Config{StagingDir: t.TempDir(), Now: func() time.Time { return now }})

	rawDrv := &nativeCopyTestDriver{FakeDriver: fakedriver.New("acc-crypt", "139Yun", nil)}
	salt, _ := GenerateCryptSalt()
	cd, err := NewCryptDriver(rawDrv, CryptOptions{
		Passphrase:   "secret-s801-pass",
		Salt:         salt,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		KDF:          CryptKDFParams{Time: 1, MemoryKiB: 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = rawDrv.MakeDir(ctx, "/", "公开")
	_ = rawDrv.Put(ctx, "/公开", "note.txt", bytes.NewReader([]byte("PUBLIC-TEXT")), 11, now)
	_ = v.Mount(store.Mount{ID: "m-crypt", AccountID: "acc-crypt", VFSPath: "/disk", Profile: ProfileDocs}, cd)

	// 明文区 -> /私密保险箱 复制必须走流式加密，云端底层不能出现明文或文件名。
	if _, err := v.CopyEntry(ctx, ctx, "/disk/公开/note.txt", "/disk/私密保险箱", FileOpOptions{OnConflict: ConflictAsk}); err != nil {
		t.Fatalf("跨加密边界复制到保险箱失败: %v", err)
	}
	encItems, err := rawDrv.List(ctx, "/私密保险箱")
	if err != nil || len(encItems) != 1 || strings.Contains(encItems[0].Name, "note.txt") {
		t.Fatalf("保险箱底层文件名应已加密，实际=%+v err=%v", encItems, err)
	}
	if got := string(readAllFromVFS(t, v, "/disk/私密保险箱/note.txt")); got != "PUBLIC-TEXT" {
		t.Fatalf("保险箱内文件透明解密内容异常: %q", got)
	}

	// 统计浅层与深层目录大小。
	_ = v.MakeDir(ctx, "/disk/公开/deep")
	_ = rawDrv.Put(ctx, "/公开/deep", "d.bin", bytes.NewReader([]byte("1234567890")), 10, now)
	shallow, err := v.StatDirSummary(ctx, "/disk/公开", false)
	if err != nil || shallow.DeepComputed || shallow.FolderCount != 1 || shallow.FileCount != 1 || shallow.TotalSize != 11 {
		t.Fatalf("浅层统计异常: %+v err=%v", shallow, err)
	}
	deep, err := v.StatDirSummary(ctx, "/disk/公开", true)
	if err != nil || !deep.DeepComputed || deep.FolderCount != 1 || deep.FileCount != 2 || deep.TotalSize != 21 {
		t.Fatalf("深层统计异常: %+v err=%v", deep, err)
	}

	// 并发创建空白文件与复制（验证 -race 下无数据竞态）。
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			name := "/disk/公开/concurrent_" + string(rune('a'+idx)) + ".txt"
			if _, _, cErr := v.CreateEmptyFile(ctx, name, ConflictOverwrite); cErr != nil {
				t.Errorf("并发创建 %s 失败: %v", name, cErr)
			}
			_, _ = v.StatDirSummary(ctx, "/disk/公开", true)
		}(i)
	}
	wg.Wait()
}
