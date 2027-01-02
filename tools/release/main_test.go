package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/lcq3327/rockpan/internal/brandicon"
)

var (
	sharedMiniOnce sync.Once
	sharedMiniDir  string
	sharedMiniBin  string
	sharedMiniErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if sharedMiniDir != "" {
		_ = os.RemoveAll(sharedMiniDir)
	}
	os.Exit(code)
}

func sharedMiniBinaryPath(t *testing.T) string {
	t.Helper()
	sharedMiniOnce.Do(func() {
		sharedMiniDir, sharedMiniErr = os.MkdirTemp("", "rockpan-release-minibin-*")
		if sharedMiniErr != nil {
			return
		}
		srcDir := filepath.Join(sharedMiniDir, "src")
		if err := os.MkdirAll(srcDir, 0o755); err != nil {
			sharedMiniErr = err
			return
		}
		if err := os.WriteFile(filepath.Join(srcDir, "go.mod"), []byte("module github.com/lcq3327/rockpan\n\ngo 1.26.4\n"), 0o644); err != nil {
			sharedMiniErr = err
			return
		}
		if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
			sharedMiniErr = err
			return
		}
		binName := "rockpan-core"
		if runtime.GOOS == "windows" {
			binName = "RockPan.exe"
		}
		sharedMiniBin = filepath.Join(sharedMiniDir, binName)
		if out, err := runCmd(srcDir, nil, resolveGoBinary(), "build", "-o", sharedMiniBin, "."); err != nil {
			sharedMiniErr = &miniBuildError{err: err, out: out}
		}
	})
	if sharedMiniErr != nil {
		t.Fatalf("编译测试用微型二进制失败: %v", sharedMiniErr)
	}
	return sharedMiniBin
}

type miniBuildError struct {
	err error
	out string
}

func (e *miniBuildError) Error() string {
	return e.err.Error() + "\n" + e.out
}

func createFakeComplianceRepo(t *testing.T, root string) string {
	t.Helper()
	fakeRepo := filepath.Join(root, "repo")
	if err := os.MkdirAll(filepath.Join(fakeRepo, "patches"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 准备最小合规仓库文档。
	_ = os.WriteFile(filepath.Join(fakeRepo, "LICENSE"), []byte("GNU AFFERO GENERAL PUBLIC LICENSE\nVersion 3, 19 November 2007\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "NOTICE"), []byte("RockPan\nLocked Commit Hash: "+upstreamBaseCommit+"\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "THIRD-PARTY-NOTICES.md"), []byte("# Third-Party Notices\n- modernc.org/sqlite (BSD-3-Clause)\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "patches", "openlist-rockpan.patch"), []byte("diff --git a/internal/op/storage.go b/internal/op/storage.go\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "patches", "SUMMARY.md"), []byte("# Patch Summary\n"), 0o644)
	return fakeRepo
}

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

	whitelistedDiff := validDiff + "\nM\tdrivers/baidu_netdisk/driver.go\nM\tdrivers/baidu_netdisk/util.go"
	whitelistedEntries, err := ParseAndGuardUpstreamDiff(whitelistedDiff)
	if err != nil {
		t.Fatalf("显式安全白名单内的 baidu_netdisk 上下文透传文件应放行: %v", err)
	}
	if len(whitelistedEntries) != 5 {
		t.Fatalf("期望解析 5 条记录，实际=%d", len(whitelistedEntries))
	}

	for _, forbiddenPath := range []string{"drivers/aliyundrive/driver.go", "drivers/baidu_netdisk/meta.go"} {
		forbiddenDiff := whitelistedDiff + "\nM\t" + forbiddenPath
		if _, err := ParseAndGuardUpstreamDiff(forbiddenDiff); err == nil {
			t.Fatalf("未列入白名单的上游驱动文件 %s 必须被硬拦截报错", forbiddenPath)
		}
	}
}

func TestAGPLCompliantBundleBuildAndTamperDetection(t *testing.T) {
	tmp := t.TempDir()
	fakeRepo := createFakeComplianceRepo(t, tmp)
	binPath := sharedMiniBinaryPath(t)
	binName := filepath.Base(binPath)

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

func TestWindowsBundleExcludesHeadlessAndCLI(t *testing.T) {
	winReadme := buildReadmeTxt("v2.5.0", "windows-amd64", []string{"RockPan.exe"})
	if !strings.Contains(winReadme, "RockPan.exe") {
		t.Fatalf("Windows README 必须包含 RockPan.exe 说明，实际:\n%s", winReadme)
	}
	if strings.Contains(winReadme, "rockpan-cli") || strings.Contains(winReadme, "rockpan-core") {
		t.Fatalf("Windows README 不应包含命令行或无头说明，实际:\n%s", winReadme)
	}

	linuxReadme := buildReadmeTxt("v2.5.0", "linux-amd64-headless", []string{"rockpan-cli", "rockpan-core"})
	if !strings.Contains(linuxReadme, "rockpan-core") || !strings.Contains(linuxReadme, "rockpan-cli") {
		t.Fatalf("Linux 无头 README 应同时包含 rockpan-core 与 rockpan-cli 说明，实际:\n%s", linuxReadme)
	}

	tmp := t.TempDir()
	fakeRepo := createFakeComplianceRepo(t, tmp)
	binPath := sharedMiniBinaryPath(t)

	winOnlyZip := filepath.Join(tmp, "out", "RockPan-v2.5.0-windows-amd64.zip")
	if err := BuildCompliantBundle(BundleSpec{
		RepoRoot:     fakeRepo,
		PlatformSlug: "windows-amd64",
		Version:      "v2.5.0",
		GitCommit:    "abc123456789",
		BuildTimeUTC: "2026-12-16T00:00:00Z",
		Binaries:     map[string]string{"RockPan.exe": binPath},
		SBOMSource:   binPath,
		OutZipPath:   winOnlyZip,
	}); err != nil {
		t.Fatalf("BuildCompliantBundle(Windows GUI) 失败: %v", err)
	}
	if err := VerifyCompliantBundleZip(winOnlyZip); err != nil {
		t.Fatalf("仅含 RockPan.exe 的 Windows 合规包应通过校验，实际报错: %v", err)
	}

	for _, forbidden := range []string{"rockpan-cli.exe", "rockpan-core.exe"} {
		badWinZip := filepath.Join(tmp, "out-bad-"+forbidden, "RockPan-v2.5.0-windows-amd64.zip")
		if err := BuildCompliantBundle(BundleSpec{
			RepoRoot:     fakeRepo,
			PlatformSlug: "windows-amd64",
			Version:      "v2.5.0",
			GitCommit:    "abc123456789",
			BuildTimeUTC: "2026-12-16T00:00:00Z",
			Binaries: map[string]string{
				"RockPan.exe": binPath,
				forbidden:     binPath,
			},
			SBOMSource: binPath,
			OutZipPath: badWinZip,
		}); err != nil {
			t.Fatalf("构造违规包失败: %v", err)
		}
		if err := VerifyCompliantBundleZip(badWinZip); err == nil {
			t.Fatalf("Windows 包混入 %s 时必须被 VerifyCompliantBundleZip 拦截", forbidden)
		}
	}
}

func TestParseBundleTargets(t *testing.T) {
	win, arches, err := parseBundleTargets("all", "windows")
	if err != nil || !win || len(arches) != 2 || arches[0] != "amd64" || arches[1] != "arm64" {
		t.Fatalf("all@windows 解析异常: win=%v arches=%v err=%v", win, arches, err)
	}

	win, arches, err = parseBundleTargets("windows", "windows")
	if err != nil || !win || len(arches) != 0 {
		t.Fatalf("windows@windows 解析异常: win=%v arches=%v err=%v", win, arches, err)
	}
	if _, _, err := parseBundleTargets("windows", "linux"); err == nil {
		t.Fatalf("在 Linux 上请求 windows 目标必须报错")
	}

	win, arches, err = parseBundleTargets("linux-arm64", "windows")
	if err != nil || win || len(arches) != 1 || arches[0] != "arm64" {
		t.Fatalf("linux-arm64 解析异常: win=%v arches=%v err=%v", win, arches, err)
	}

	win, arches, err = parseBundleTargets("windows, linux-amd64", "windows")
	if err != nil || !win || len(arches) != 1 || arches[0] != "amd64" {
		t.Fatalf("windows,linux-amd64 解析异常: win=%v arches=%v err=%v", win, arches, err)
	}

	for _, bad := range []string{"unknown-target", "windows,", ","} {
		if _, _, err := parseBundleTargets(bad, "windows"); err == nil {
			t.Fatalf("非法目标 %q 应返回错误", bad)
		}
	}
}

func TestValidateSemverTagAndRepoVersion(t *testing.T) {
	for _, good := range []string{"v2.5.0", "v2.5.1-rc.1"} {
		if err := ValidateSemverTag(good); err != nil {
			t.Fatalf("合法版本 %s 不应报错: %v", good, err)
		}
	}
	for _, bad := range []string{"v2.5.0-ci", "2.5.0", "dev", ""} {
		if err := ValidateSemverTag(bad); err == nil {
			t.Fatalf("非法或 CI 版本 %q 应被拦截", bad)
		}
	}

	fakeRepo := t.TempDir()
	_ = os.MkdirAll(filepath.Join(fakeRepo, "ui", "src", "api"), 0o755)
	_ = os.MkdirAll(filepath.Join(fakeRepo, "android", "app"), 0o755)
	_ = os.WriteFile(filepath.Join(fakeRepo, "ui", "src", "api", "client.ts"), []byte("export const APP_RELEASE_VERSION = 'v2.5.0'\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "android", "app", "build.gradle.kts"), []byte("android {\n  defaultConfig {\n    versionCode = 250\n    versionName = \"2.5.0\"\n  }\n}\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fakeRepo, "CHANGELOG.md"), []byte("# Changelog\n\n## [v2.5.0] - 2026-12-16\n\n- 初始测试发布说明\n"), 0o644)

	if err := ValidateRepoReleaseVersion(fakeRepo, "v2.5.0"); err != nil {
		t.Fatalf("一致的版本号与完整 CHANGELOG 应通过校验: %v", err)
	}
	gotResolved, rErr := ResolveRepoReleaseVersion(fakeRepo)
	if rErr != nil || gotResolved != "v2.5.0" {
		t.Fatalf("ResolveRepoReleaseVersion 期望 v2.5.0，实际 got=%q err=%v", gotResolved, rErr)
	}
	if err := ValidateRepoReleaseVersion(fakeRepo, "v2.5.1"); err == nil {
		t.Fatalf("UI/Android 版本不一致时必须报错拦截")
	}

	// 缺少对应版本 CHANGELOG 条目时必须拦截
	_ = os.WriteFile(filepath.Join(fakeRepo, "CHANGELOG.md"), []byte("# Changelog\n\n## [v2.4.9] - 2026-12-10\n\n- 旧版本\n"), 0o644)
	if err := ValidateRepoReleaseVersion(fakeRepo, "v2.5.0"); err == nil {
		t.Fatalf("缺少 CHANGELOG 对应版本条目时必须报错拦截")
	}
	_ = os.WriteFile(filepath.Join(fakeRepo, "CHANGELOG.md"), []byte("# Changelog\n\n## [v2.5.0] - 2026-12-16\n\n- 初始测试发布说明\n"), 0o644)

	_ = os.WriteFile(filepath.Join(fakeRepo, "android", "app", "build.gradle.kts"), []byte("android {\n  defaultConfig {\n    versionCode = 251\n    versionName = \"2.5.0\"\n  }\n}\n"), 0o644)
	if err := ValidateRepoReleaseVersion(fakeRepo, "v2.5.0"); err == nil {
		t.Fatalf("Android versionCode 与 versionName 不匹配时必须报错拦截")
	}

	sdkDir := filepath.Join(t.TempDir(), "WinFsp", "inc", "fuse")
	_ = os.MkdirAll(sdkDir, 0o755)
	_ = os.WriteFile(filepath.Join(sdkDir, "fuse.h"), []byte("/* mock fuse.h */\n"), 0o644)
	if gotInc := detectWinFspIncludeDirFrom(sdkDir, nil); gotInc != sdkDir {
		t.Fatalf("CPATH 探测 fuse.h 失败: got=%q want=%q", gotInc, sdkDir)
	}
	if gotFallback := detectWinFspIncludeDirFrom(t.TempDir(), []string{sdkDir}); gotFallback != sdkDir {
		t.Fatalf("候选目录探测 fuse.h 失败: got=%q want=%q", gotFallback, sdkDir)
	}
	if gotMiss := detectWinFspIncludeDirFrom(t.TempDir(), []string{t.TempDir()}); gotMiss != "" {
		t.Fatalf("缺失 fuse.h 时应返回空串，实际=%q", gotMiss)
	}
}

func TestValidateAndExtractChangelog(t *testing.T) {
	dir := t.TempDir()
	if err := ValidateChangelogEntry(dir, "v2.6.2"); err == nil {
		t.Fatalf("缺失 CHANGELOG.md 时必须报错")
	}

	changelogBody := `# RockPan Changelog

## [v2.6.20] - 2026-12-18

- 更晚的未来补丁，不能被 v2.6.2 前缀误匹配

---

## [v2.6.2] - 2026-12-17

### Fixed
- 修复 Win11 WebClient 挂盘故障

### 回退指引
- 回退至 v2.6.1

---

## [v2.6.1] - 2026-12-17

- 修复并发删任务竞态

## [v2.6.0]

`
	if err := os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), []byte(changelogBody), 0o644); err != nil {
		t.Fatalf("写入测试 CHANGELOG.md 失败: %v", err)
	}

	sec, err := ExtractChangelogSection(dir, "v2.6.2")
	if err != nil {
		t.Fatalf("提取 v2.6.2 失败: %v", err)
	}
	if !strings.Contains(sec, "## [v2.6.2] - 2026-12-17") || !strings.Contains(sec, "修复 Win11 WebClient 挂盘故障") {
		t.Fatalf("提取内容缺少预期正文: %s", sec)
	}
	if strings.Contains(sec, "v2.6.20") || strings.Contains(sec, "## [v2.6.1]") || strings.Contains(sec, "修复并发删任务竞态") || strings.HasSuffix(sec, "---") {
		t.Fatalf("提取内容发生前缀误匹配或串节/残留分隔符: %s", sec)
	}

	if err := ValidateChangelogEntry(dir, "v2.6.3"); err == nil {
		t.Fatalf("缺失 v2.6.3 节时必须拦截")
	}
	if err := ValidateChangelogEntry(dir, "v2.6.0"); err == nil {
		t.Fatalf("仅有标题无正文内容的空节必须拦截")
	}
}

func TestBrandIconWindowsResourceIntegration(t *testing.T) {
	ico, err := brandicon.EncodeICO(16, 32, 48, 256)
	if err != nil {
		t.Fatalf("EncodeICO 失败: %v", err)
	}
	if len(ico) < 100 {
		t.Fatalf("ICO 字节数异常: %d", len(ico))
	}
	manifest := brandicon.WindowsManifestXML("v2.7.2-ci")
	if !strings.Contains(manifest, "PerMonitorV2") || !strings.Contains(manifest, `version="2.7.2.0"`) {
		t.Fatalf("manifest 内容不符合预期: %s", manifest)
	}
	rc := brandicon.WindowsRCScript("v2.7.2-ci", "rockpan.ico", "rockpan.manifest")
	if !strings.Contains(rc, `1 ICON "rockpan.ico"`) || !strings.Contains(rc, `1 24 "rockpan.manifest"`) {
		t.Fatalf("rc 脚本内容不符合预期: %s", rc)
	}
}

func TestExtractReleaseNotes(t *testing.T) {
	dir := t.TempDir()
	changelogBody := `# RockPan Changelog

## [v2.8.0] - 2026-12-26

- **关联提交**：` + "`abc1234`" + `
- **影响范围**：` + "`core/vfs/`" + `、
  ` + "`core/platform/windows/`" + `
- **回退锚点**：如需回退至 ` + "`v2.7.2`" + `，请检出对应标签。

### Added
- 支持 Windows 原生标题栏深浅色同步

### Fixed
- 修复读写模式打开文件误清空内容的问题

### 回退指引
- 回退至 v2.7.2

---

## [v2.7.9] - 2026-12-20

- 优化挂载速度
`
	if err := os.WriteFile(filepath.Join(dir, "CHANGELOG.md"), []byte(changelogBody), 0o644); err != nil {
		t.Fatalf("写入测试 CHANGELOG.md 失败: %v", err)
	}

	notes, err := ExtractReleaseNotes(dir, "v2.8.0")
	if err != nil {
		t.Fatalf("ExtractReleaseNotes(v2.8.0) 失败: %v", err)
	}
	for _, want := range []string{"### Added", "支持 Windows 原生标题栏深浅色同步", "### Fixed", "修复读写模式打开文件误清空内容的问题"} {
		if !strings.Contains(notes, want) {
			t.Fatalf("精简发布说明缺少预期内容 %q:\n%s", want, notes)
		}
	}
	for _, forbid := range []string{"## [v2.8.0]", "关联提交", "影响范围", "core/platform/windows", "回退锚点", "回退指引", "v2.7.2"} {
		if strings.Contains(notes, forbid) {
			t.Fatalf("精简发布说明仍残留多余信息 %q:\n%s", forbid, notes)
		}
	}

	simpleNotes, err := ExtractReleaseNotes(dir, "v2.7.9")
	if err != nil {
		t.Fatalf("ExtractReleaseNotes(v2.7.9) 失败: %v", err)
	}
	if simpleNotes != "- 优化挂载速度" {
		t.Fatalf("纯列表节清洗结果不符合预期: %q", simpleNotes)
	}
}

func TestBuildReadmeTxtAndroidTVABIGuidance(t *testing.T) {
	arm64Text := buildReadmeTxt("v2.12.0", "android-tv-arm64-v8a", []string{"RockPan-v2.12.0-android-tv-arm64-v8a.apk"})
	if !strings.Contains(arm64Text, "64 位 ARM") || !strings.Contains(arm64Text, "推荐绝大多数现代电视/盒子") {
		t.Fatalf("arm64 TV README 缺少预期指引:\n%s", arm64Text)
	}
	arm32Text := buildReadmeTxt("v2.12.0", "android-tv-armeabi-v7a", []string{"RockPan-v2.12.0-android-tv-armeabi-v7a.apk"})
	if !strings.Contains(arm32Text, "32 位 ARM") || !strings.Contains(arm32Text, "兼容老款 32 位盒子/电视棒") {
		t.Fatalf("armeabi-v7a TV README 缺少预期指引:\n%s", arm32Text)
	}
}
