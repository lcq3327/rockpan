package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestParseAndGuardUpstreamDiffEnforcesDriverImmutability(t *testing.T) {
	validDiff := strings.Join([]string{
		"M\tinternal/op/setting.go",
		"M\tinternal/op/storage.go",
		"A\trockpanfacade/facade.go",
	}, "\n")
	entries, err := ParseAndGuardUpstreamDiff(validDiff)
	if err != nil {
		t.Fatalf("合法 hook + facade 改动不应报错: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("期望解析 3 条记录，实际=%d", len(entries))
	}

	forbiddenDiff := validDiff + "\nM\tdrivers/baidu_netdisk/driver.go"
	if _, err := ParseAndGuardUpstreamDiff(forbiddenDiff); err == nil {
		t.Fatalf("修改上游 drivers/ 实现文件必须被硬拦截报错")
	}
}

func TestAGPLCompliantBundleBuildAndTamperDetection(t *testing.T) {
	tmp := t.TempDir()
	fakeRepo := filepath.Join(tmp, "repo")
	if err := os.MkdirAll(filepath.Join(fakeRepo, "patches"), 0o755); err != nil {
		t.Fatal(err)
	}

	// 准备最小合规仓库文档。
	_ = os.WriteFile(filepath.Join(fakeRepo, "LICENSE"), []byte("GNU AFFERO GENERAL PUBLIC LICENSE\nVersion 3, 19 November 2007\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "NOTICE"), []byte("RockPan\nLocked Commit Hash: "+upstreamBaseCommit+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "THIRD-PARTY-NOTICES.md"), []byte("# Third-Party Notices\n- modernc.org/sqlite (BSD-3-Clause)\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "patches", "openlist-rockpan.patch"), []byte("diff --git a/internal/op/storage.go b/internal/op/storage.go\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "patches", "SUMMARY.md"), []byte("# Patch Summary\n"), 0o644)

	// 编译一个真实微型 Go 可执行产物，供 ExtractBinarySBOM 读取真实 Go BuildInfo。
	miniSrcDir := filepath.Join(tmp, "minibin")
	_ = os.MkdirAll(miniSrcDir, 0o755)
	_ = os.WriteFile(filepath.Join(miniSrcDir, "go.mod"), []byte("module github.com/lcq3327/rockpan\n\ngo 1.26.4\n"), 0o644)
	_ = os.WriteFile(filepath.Join(miniSrcDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644)

	binName := "rockpan-core"
	if runtime.GOOS == "windows" {
		binName = "RockPan.exe"
	}
	binPath := filepath.Join(tmp, binName)
	goBin := resolveGoBinary()
	if out, err := runCmd(miniSrcDir, nil, goBin, "build", "-o", binPath, "."); err != nil {
		t.Fatalf("编译测试用微型二进制失败: %v\n%s", err, out)
	}

	goodZip := filepath.Join(tmp, "out", "RockPan-v0.3.0-test.zip")
	err := BuildCompliantBundle(BundleSpec{
		RepoRoot:     fakeRepo,
		PlatformSlug: "test-amd64",
		Version:      "v0.3.0",
		GitCommit:    "abc123456789",
		BuildTimeUTC: "2026-12-07T00:00:00Z",
		Binaries: map[string]string{
			binName: binPath,
		},
		SBOMSource: binPath,
		OutZipPath: goodZip,
	})
	if err != nil {
		t.Fatalf("BuildCompliantBundle 失败: %v", err)
	}

	// 1. 完整合规包必须通过 VerifyCompliantBundleZip 双向校验。
	if err := VerifyCompliantBundleZip(goodZip); err != nil {
		t.Fatalf("完整合规包审计应通过，实际报错: %v", err)
	}

	// 2. 逐一缺失任一强制合规文件时必须拒绝通过。
	for _, dropFile := range []string{"LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.md", "SOURCE.txt", "README.txt", "sbom.json", "SHA256SUMS.txt"} {
		badZip := filepath.Join(tmp, "bad-missing-"+dropFile+".zip")
		cloneZipMutated(t, goodZip, badZip, dropFile, false)
		if err := VerifyCompliantBundleZip(badZip); err == nil {
			t.Fatalf("缺失强制合规文件 %s 时审计必须失败，但返回了 nil", dropFile)
		}
	}

	// 3. 篡改归档内二进制任意 1 个字节时，SHA256SUMS.txt 校验必须报错拦截。
	corruptZip := filepath.Join(tmp, "bad-corrupted-bin.zip")
	cloneZipMutated(t, goodZip, corruptZip, binName, true)
	if err := VerifyCompliantBundleZip(corruptZip); err == nil {
		t.Fatalf("篡改二进制字节后 SHA256 校验必须失败，但返回了 nil")
	}
}

func cloneZipMutated(t *testing.T, srcZip, dstZip, targetEntry string, flipByte bool) {
	t.Helper()
	zr, err := zip.OpenReader(srcZip)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()

	outF, err := os.Create(dstZip)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(outF)
	for _, f := range zr.File {
		if !flipByte && f.Name == targetEntry {
			continue
		}
		rc, _ := f.Open()
		data, _ := io.ReadAll(rc)
		_ = rc.Close()
		if flipByte && f.Name == targetEntry && len(data) > 0 {
			cp := bytes.Clone(data)
			cp[len(cp)-1] ^= 0xff
			data = cp
		}
		w, _ := zw.Create(f.Name)
		_, _ = w.Write(data)
	}
	_ = zw.Close()
	_ = outF.Close()
}
