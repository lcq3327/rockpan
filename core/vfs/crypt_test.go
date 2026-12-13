package vfs

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
)

func fastTestCryptKDF() CryptKDFParams {
	return CryptKDFParams{
		Time:      1,
		MemoryKiB: 8 * 1024,
		Threads:   1,
	}
}

func TestCryptSizeBijection(t *testing.T) {
	cases := []int64{
		0,
		1,
		15,
		65535,
		65536,
		65537,
		131071,
		131072,
		131073,
		5 * 1024 * 1024 * 1024, // 5 GiB 大文件
	}
	for _, p := range cases {
		enc := EncryptedSizeFromPlain(p)
		got, ok := PlainSizeFromEncrypted(enc)
		if !ok || got != p {
			t.Fatalf("长度双射不匹配: plain=%d -> enc=%d -> got=%d (ok=%v)", p, enc, got, ok)
		}
	}

	invalidSizes := []int64{
		-1,
		0,
		31,
		47,
		cryptHeaderSize + cryptFrameMaxSize + 1,  // 尾块仅 1 字节不足标签长度
		cryptHeaderSize + cryptFrameMaxSize + 16, // 尾块仅 16 字节（非空文件不允许 0B 尾块）
	}
	for _, bad := range invalidSizes {
		if _, ok := PlainSizeFromEncrypted(bad); ok {
			t.Fatalf("非法密文长度 %d 应返回 ok=false", bad)
		}
	}
}

func TestCryptDriverEndToEndRangeSeekAndMove(t *testing.T) {
	ctx := context.Background()
	rawCloud := fakedriver.New("acc-crypt", "Quark", nil)

	salt, err := GenerateCryptSalt()
	if err != nil {
		t.Fatal(err)
	}
	cd, err := NewCryptDriver(rawCloud, CryptOptions{
		Passphrase:   "correct-horse-battery-staple-2026",
		Salt:         salt,
		EncryptNames: true,
		KDF:          fastTestCryptKDF(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer cd.Close(ctx)

	v := New(Config{StagingDir: t.TempDir()})
	if err := v.Mount(store.Mount{
		ID:        "mnt-secret",
		AccountID: "acc-crypt",
		VFSPath:   "/secret",
		Profile:   "stream",
	}, cd); err != nil {
		t.Fatal(err)
	}

	// 1. 创建加密子目录与 0 字节文件、200KiB 多分块文件（含中文与 emoji 文件名）。
	if err := v.MakeDir(ctx, "/secret/财务档案"); err != nil {
		t.Fatal(err)
	}
	if err := v.MakeDir(ctx, "/secret/年度归档"); err != nil {
		t.Fatal(err)
	}

	whZero, err := v.OpenWrite(ctx, "/secret/财务档案/empty.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := whZero.Close(); err != nil {
		t.Fatal(err)
	}

	plainLen := 200*1024 + 321 // 跨越 4 个 64KiB 分块
	plainData := make([]byte, plainLen)
	if _, err := rand.Read(plainData); err != nil {
		t.Fatal(err)
	}
	copy(plainData[100:132], []byte("TOP_SECRET_CONTRACT_MARKER_2026!"))

	fileName := "2026机密合同🔒.pdf"
	wh, err := v.OpenWrite(ctx, "/secret/财务档案/"+fileName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wh.Write(plainData); err != nil {
		t.Fatal(err)
	}
	if err := wh.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. 检查底层云盘只存在 rp1_ 密文目录与密文载荷，零明文文件名与零明文标记泄漏。
	cloudRootEntries, err := rawCloud.List(ctx, "/")
	if err != nil {
		t.Fatal(err)
	}
	for _, ce := range cloudRootEntries {
		if !strings.HasPrefix(ce.Name, cryptNamePrefix) {
			t.Fatalf("云端根目录出现未加密文件名: %q", ce.Name)
		}
		if strings.Contains(ce.Name, "财务") || strings.Contains(ce.Name, "归档") {
			t.Fatalf("云端目录名泄漏明文: %q", ce.Name)
		}
	}
	encDirPath, _ := cd.encodeDirPath("/财务档案")
	encFileEntries, err := rawCloud.List(ctx, encDirPath)
	if err != nil || len(encFileEntries) != 2 {
		t.Fatalf("云端加密子目录枚举异常: %v err=%v", encFileEntries, err)
	}
	for _, fe := range encFileEntries {
		rawLk, err := rawCloud.ResolveLink(ctx, encDirPath+"/"+fe.Name, make(http.Header))
		if err != nil {
			t.Fatal(err)
		}
		rc, err := rawLk.OpenRange(ctx, 0, -1)
		if err != nil {
			t.Fatal(err)
		}
		cipherBlob, _ := io.ReadAll(rc)
		_ = rc.Close()
		if bytes.Contains(cipherBlob, []byte("TOP_SECRET_CONTRACT_MARKER_2026!")) {
			t.Fatal("严重安全事故：云端密文载荷中检出明文特征串！")
		}
	}

	// 3. 通过 VFS 透明枚举与 Stat，校验明文文件名与精确明文尺寸。
	vfsList, err := v.List(ctx, "/secret/财务档案")
	if err != nil || len(vfsList) != 2 {
		t.Fatalf("VFS List 解密失败: %+v err=%v", vfsList, err)
	}
	st, err := v.Stat(ctx, "/secret/财务档案/"+fileName)
	if err != nil {
		t.Fatalf("VFS Stat 解密失败: %v", err)
	}
	if st.Size != int64(plainLen) {
		t.Fatalf("期望解密后尺寸=%d，实际=%d", plainLen, st.Size)
	}

	stZero, err := v.Stat(ctx, "/secret/财务档案/empty.txt")
	if err != nil || stZero.Size != 0 {
		t.Fatalf("0 字节加密文件 Stat 异常: %+v err=%v", stZero, err)
	}
	lkZero, _, err := v.ResolveLink(ctx, "/secret/财务档案/empty.txt", make(http.Header))
	if err != nil {
		t.Fatal(err)
	}
	rcZero, err := lkZero.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	zeroOut, err := io.ReadAll(rcZero)
	_ = rcZero.Close()
	if err != nil || len(zeroOut) != 0 {
		t.Fatalf("0 字节解密读取异常: len=%d err=%v", len(zeroOut), err)
	}

	// 4. 验证全量读取与跨多个 64KiB 分块边界的随机 Range 寻址解密。
	lk, _, err := v.ResolveLink(ctx, "/secret/财务档案/"+fileName, make(http.Header))
	if err != nil {
		t.Fatal(err)
	}
	ranges := [][2]int64{
		{0, -1},              // 全量流式解密
		{0, 37},              // 块 0 头部小切片
		{65500, 70000},       // 跨越块 0 -> 块 1 -> 块 2
		{131072, 65536},      // 精确对齐块 2 起点
		{int64(plainLen - 99), -1}, // 尾块末尾切片
	}
	for _, rg := range ranges {
		start, length := rg[0], rg[1]
		rc, err := lk.OpenRange(ctx, start, length)
		if err != nil {
			t.Fatalf("OpenRange(%d,%d) 失败: %v", start, length, err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("ReadAll Range(%d,%d) 失败: %v", start, length, err)
		}
		end := int64(plainLen)
		if length >= 0 && start+length < end {
			end = start + length
		}
		want := plainData[start:end]
		if !bytes.Equal(got, want) {
			t.Fatalf("Range(%d,%d) 解密结果与原始明文不一致: got=%d want=%d", start, length, len(got), len(want))
		}
	}

	// 5. 跨加密目录移动并重命名后仍可正常解密读取。
	dstVFSPath := "/secret/年度归档/归档合同2026.pdf"
	if err := v.MoveOrRename(ctx, "/secret/财务档案/"+fileName, dstVFSPath); err != nil {
		t.Fatalf("跨加密目录移动重命名失败: %v", err)
	}
	movedLk, _, err := v.ResolveLink(ctx, dstVFSPath, make(http.Header))
	if err != nil {
		t.Fatal(err)
	}
	rcMoved, err := movedLk.OpenRange(ctx, 100, 32)
	if err != nil {
		t.Fatal(err)
	}
	marker, _ := io.ReadAll(rcMoved)
	_ = rcMoved.Close()
	if string(marker) != "TOP_SECRET_CONTRACT_MARKER_2026!" {
		t.Fatalf("移动后读取标记不匹配: %q", string(marker))
	}
}

func TestCryptDriverTamperAndTruncationDetection(t *testing.T) {
	ctx := context.Background()
	rawCloud := fakedriver.New("acc-tamper", "BaiduNetdisk", nil)
	salt, _ := GenerateCryptSalt()
	cd, err := NewCryptDriver(rawCloud, CryptOptions{
		Passphrase:   "tamper-check-passphrase",
		Salt:         salt,
		EncryptNames: false, // 同时覆盖仅内容加密（.rpcrypt 后缀）模式
		KDF:          fastTestCryptKDF(),
	})
	if err != nil {
		t.Fatal(err)
	}

	plain := bytes.Repeat([]byte("A"), cryptPlainChunkSize*2) // 精确 2 个分块（块0 isFinal=0, 块1 isFinal=1）
	if err := cd.Put(ctx, "/", "ledger.bin", bytes.NewReader(plain), int64(len(plain)), time.Now()); err != nil {
		t.Fatal(err)
	}

	// 读取底层原始密文。
	rawLk, err := rawCloud.ResolveLink(ctx, "/ledger.bin.rpcrypt", make(http.Header))
	if err != nil {
		t.Fatal(err)
	}
	rc, _ := rawLk.OpenRange(ctx, 0, -1)
	origCipher, _ := io.ReadAll(rc)
	_ = rc.Close()

	// 场景 A：攻击者截断尾块（只保留 32B 头 + 块 0），块 0 的 isFinal=0 与尾块期望 isFinal=1 冲突，应被 GCM AAD 拦截！
	truncated := origCipher[:cryptHeaderSize+cryptFrameMaxSize]
	_ = rawCloud.Put(ctx, "/", "ledger.bin.rpcrypt", bytes.NewReader(truncated), int64(len(truncated)), time.Now())

	lkTrunc, err := cd.ResolveLink(ctx, "/ledger.bin", make(http.Header))
	if err != nil {
		t.Fatal(err)
	}
	rcTrunc, err := lkTrunc.OpenRange(ctx, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	_, readErr := io.ReadAll(rcTrunc)
	_ = rcTrunc.Close()
	if !errors.Is(readErr, errs.ErrPermission) {
		t.Fatalf("截断尾块攻击必须触发 ErrPermission 认证拒绝，实际 err=%v", readErr)
	}

	// 场景 B：篡改块 1 中任意 1 个比特，应被 GCM 标签拦截。
	corrupted := append([]byte(nil), origCipher...)
	corrupted[len(corrupted)-25] ^= 0x01
	_ = rawCloud.Put(ctx, "/", "ledger.bin.rpcrypt", bytes.NewReader(corrupted), int64(len(corrupted)), time.Now())

	lkCorrupt, err := cd.ResolveLink(ctx, "/ledger.bin", make(http.Header))
	if err != nil {
		t.Fatal(err)
	}
	rcCorrupt, err := lkCorrupt.OpenRange(ctx, cryptPlainChunkSize, 128)
	if err != nil {
		t.Fatal(err)
	}
	_, corruptErr := io.ReadAll(rcCorrupt)
	_ = rcCorrupt.Close()
	if !errors.Is(corruptErr, errs.ErrPermission) {
		t.Fatalf("密文比特翻转攻击必须触发 ErrPermission 认证拒绝，实际 err=%v", corruptErr)
	}
}

func TestCryptDriverPartialScopePrefixMixedPlainAndSecret(t *testing.T) {
	ctx := context.Background()
	for _, encNames := range []bool{true, false} {
		rawCloud := fakedriver.New("acc-partial", "139Yun", nil)
		salt, err := GenerateCryptSalt()
		if err != nil {
			t.Fatal(err)
		}

		// 非法越界 ScopePrefix 必须被拒绝。
		if _, badErr := NewCryptDriver(rawCloud, CryptOptions{
			Passphrase:  "partial-scope-pass-2026",
			Salt:        salt,
			ScopePrefix: "/私密保险箱/../越界",
			KDF:         fastTestCryptKDF(),
		}); badErr == nil {
			t.Fatalf("期望拒绝包含 .. 的非法 ScopePrefix")
		}

		cd, err := NewCryptDriver(rawCloud, CryptOptions{
			Passphrase:   "partial-scope-pass-2026",
			Salt:         salt,
			EncryptNames: encNames,
			ScopePrefix:  "/私密保险箱",
			KDF:          fastTestCryptKDF(),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer cd.Close(ctx)

		if cd.ScopePrefix() != "/私密保险箱" {
			t.Fatalf("ScopePrefix 期望 /私密保险箱，实际=%q", cd.ScopePrefix())
		}
		if cd.InScope("/公开笔记.md") || !cd.InScope("/私密保险箱") || !cd.InScope("/私密保险箱/机密/合同.pdf") {
			t.Fatalf("InScope 范围判定异常")
		}

		// 1. 新建前根目录列表即自动可见「私密保险箱」，进入保险箱返回空切片无报错。
		rootEntries, err := cd.List(ctx, "/")
		if err != nil || len(rootEntries) != 1 || rootEntries[0].Name != "私密保险箱" || !rootEntries[0].IsDir {
			t.Fatalf("局部加密根目录应自动合成可见「私密保险箱」目录，实际=%+v err=%v", rootEntries, err)
		}
		vaultInitList, err := cd.List(ctx, "/私密保险箱")
		if err != nil || len(vaultInitList) != 0 {
			t.Fatalf("未落盘前的保险箱目录 List 期望空切片，实际=%+v err=%v", vaultInitList, err)
		}

		// 2. 明文区写入与列表直通底盘。
		plainNote := []byte("# 公开会议纪要 2026")
		if err := cd.Put(ctx, "/", "公开笔记.md", bytes.NewReader(plainNote), int64(len(plainNote)), time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := cd.MakeDir(ctx, "/", "工作"); err != nil {
			t.Fatal(err)
		}
		plainWork := []byte("plain-work-txt")
		if err := cd.Put(ctx, "/工作", "普通.txt", bytes.NewReader(plainWork), int64(len(plainWork)), time.Now()); err != nil {
			t.Fatal(err)
		}

		// 3. 保险箱内创建多级加密目录并写入跨多块（150KiB）机密文件。
		if err := cd.MakeDir(ctx, "/私密保险箱", "机密"); err != nil {
			t.Fatal(err)
		}
		secretLen := 150*1024 + 123
		secretData := make([]byte, secretLen)
		if _, err := rand.Read(secretData); err != nil {
			t.Fatal(err)
		}
		copy(secretData[70000:70024], []byte("VAULT_PARTIAL_MARKER_99!"))
		if err := cd.Put(ctx, "/私密保险箱/机密", "合同.pdf", bytes.NewReader(secretData), int64(secretLen), time.Now()); err != nil {
			t.Fatal(err)
		}

		// 4. 校验底层云盘：明文区零加密、保险箱外保持原名、保险箱内零明文文件名且零明文内容泄漏。
		rawRoot, err := rawCloud.List(ctx, "/")
		if err != nil || len(rawRoot) != 3 {
			t.Fatalf("底层云盘根目录期望 3 项（公开笔记.md、工作、私密保险箱），实际=%+v err=%v", rawRoot, err)
		}
		rawNoteLk, err := rawCloud.ResolveLink(ctx, "/公开笔记.md", make(http.Header))
		if err != nil {
			t.Fatal(err)
		}
		rcPlain, _ := rawNoteLk.OpenRange(ctx, 0, -1)
		gotRawPlain, _ := io.ReadAll(rcPlain)
		_ = rcPlain.Close()
		if !bytes.Equal(gotRawPlain, plainNote) {
			t.Fatalf("明文区文件在云端应为原始明文，实际=%q", string(gotRawPlain))
		}

		rawVaultEntries, err := rawCloud.List(ctx, "/私密保险箱")
		if err != nil || len(rawVaultEntries) != 1 {
			t.Fatalf("底层云盘保险箱目录下期望 1 项加密子目录，实际=%+v err=%v", rawVaultEntries, err)
		}
		if encNames && !strings.HasPrefix(rawVaultEntries[0].Name, cryptNamePrefix) {
			t.Fatalf("开启文件名加密时，保险箱子目录必须加密，实际=%q", rawVaultEntries[0].Name)
		}
		encSubDir := "/私密保险箱/" + rawVaultEntries[0].Name
		rawEncFiles, err := rawCloud.List(ctx, encSubDir)
		if err != nil || len(rawEncFiles) != 1 {
			t.Fatalf("底层保险箱子目录文件数量异常: %+v err=%v", rawEncFiles, err)
		}
		if encNames && strings.Contains(rawEncFiles[0].Name, "合同") {
			t.Fatalf("云端密文文件名泄漏明文: %q", rawEncFiles[0].Name)
		}
		if !encNames && rawEncFiles[0].Name != "合同.pdf"+cryptContentOnlySuffix {
			t.Fatalf("仅内容加密模式下期望带 .rpcrypt 后缀，实际=%q", rawEncFiles[0].Name)
		}
		rawEncLk, _ := rawCloud.ResolveLink(ctx, encSubDir+"/"+rawEncFiles[0].Name, make(http.Header))
		rcEnc, _ := rawEncLk.OpenRange(ctx, 0, -1)
		encBlob, _ := io.ReadAll(rcEnc)
		_ = rcEnc.Close()
		if bytes.Contains(encBlob, []byte("VAULT_PARTIAL_MARKER_99!")) {
			t.Fatal("严重安全事故：保险箱云端密文中检出明文标记！")
		}

		// 5. 保险箱内跨块 Range 解密读取 & 明文区读取。
		secretLk, err := cd.ResolveLink(ctx, "/私密保险箱/机密/合同.pdf", make(http.Header))
		if err != nil {
			t.Fatal(err)
		}
		rcRange, err := secretLk.OpenRange(ctx, 70000, 24)
		if err != nil {
			t.Fatal(err)
		}
		gotMarker, _ := io.ReadAll(rcRange)
		_ = rcRange.Close()
		if string(gotMarker) != "VAULT_PARTIAL_MARKER_99!" {
			t.Fatalf("保险箱 Range 解密不匹配: %q", string(gotMarker))
		}

		// 6. 禁止跨明/密区 Move 与保护保险箱根目录不被删改，同区移动正常。
		if mvErr := cd.Move(ctx, "/公开笔记.md", "/私密保险箱"); !errors.Is(mvErr, errs.ErrNotSupported) {
			t.Fatalf("明文区移入保险箱期望 ErrNotSupported，实际=%v", mvErr)
		}
		if mvErr := cd.Move(ctx, "/私密保险箱/机密/合同.pdf", "/工作"); !errors.Is(mvErr, errs.ErrNotSupported) {
			t.Fatalf("保险箱移出明文区期望 ErrNotSupported，实际=%v", mvErr)
		}
		if rmErr := cd.Remove(ctx, "/私密保险箱"); !errors.Is(rmErr, errs.ErrPermission) {
			t.Fatalf("删除保险箱根目录期望 ErrPermission，实际=%v", rmErr)
		}
		if rnErr := cd.Rename(ctx, "/私密保险箱", "其它名"); !errors.Is(rnErr, errs.ErrPermission) {
			t.Fatalf("重命名保险箱根目录期望 ErrPermission，实际=%v", rnErr)
		}
		if err := cd.Move(ctx, "/公开笔记.md", "/工作"); err != nil {
			t.Fatalf("明文区同区移动失败: %v", err)
		}
		if err := cd.Rename(ctx, "/私密保险箱/机密/合同.pdf", "归档合同.pdf"); err != nil {
			t.Fatalf("保险箱同区重命名失败: %v", err)
		}
		if st, err := cd.Stat(ctx, "/私密保险箱/机密/归档合同.pdf"); err != nil || st.Size != int64(secretLen) {
			t.Fatalf("保险箱重命名后 Stat 异常: %+v err=%v", st, err)
		}
	}
}
