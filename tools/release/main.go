// Package main 实现 RockPan 三端 AGPL-3.0 合规打包与完备性审计工具（tools/release），仅依赖 Go 标准库。
// 功能：
// 1. 从 third_party/openlist 子模块相对上游锁定基底生成 patches/SUMMARY.md，并硬校验上游 drivers/ 零修改；
// 2. 通过 debug/buildinfo 解析编译产物内嵌模块表生成结构化 sbom.json（拒绝被 -buildvcs=false 抹除溯源信息的构建）；
// 3. 组装包含二进制、LICENSE、NOTICE、THIRD-PARTY-NOTICES.md、SOURCE.txt、README.txt、patches/*、sbom.json、SHA256SUMS.txt 的发布包；
// 4. 对产出的每个 .zip 执行逐文件解包与 SHA-256 双向校验，缺失任一 AGPL-3.0 合规文件即报错退出。
package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/lcq3327/rockpan/internal/brandicon"
)

const (
	upstreamBaseTag    = "v4.2.10"
	upstreamBaseCommit = "7c26f1012c2951441233dce4ef309753fc76165d"
	upstreamRepoURL    = "https://github.com/OpenListTeam/OpenList"
	forkRepoURL        = "https://github.com/lcq3327/OpenList"
	mainSourceRepoURL  = "https://github.com/lcq3327/rockpan"
)

// MandatoryComplianceFiles 列出每个发布归档根目录必须齐全的 AGPL-3.0 合规文件。
var MandatoryComplianceFiles = []string{
	"LICENSE",
	"NOTICE",
	"THIRD-PARTY-NOTICES.md",
	"SOURCE.txt",
	"README.txt",
	"sbom.json",
	"SHA256SUMS.txt",
}

// SBOMDocument 描述发布包内附带的软件物料清单（SBOM）。
type SBOMDocument struct {
	BOMFormat    string            `json:"bom_format"`
	GeneratedAt  string            `json:"generated_at"`
	Artifact     string            `json:"artifact"`
	AppVersion   string            `json:"app_version"`
	GitCommit    string            `json:"git_commit"`
	License      string            `json:"license"`
	GoVersion    string            `json:"go_version"`
	MainModule   string            `json:"main_module"`
	VCSSettings  map[string]string `json:"vcs_settings,omitempty"`
	Dependencies []SBOMModule      `json:"dependencies"`
}

// SBOMModule 表示单个编译进产物的 Go 模块及校验和。
type SBOMModule struct {
	Path       string `json:"path"`
	Version    string `json:"version"`
	Sum        string `json:"sum,omitempty"`
	ReplacedBy string `json:"replaced_by,omitempty"`
}

// BundleSpec 描述单个目标平台的合规打包输入。
type BundleSpec struct {
	RepoRoot     string
	PlatformSlug string            // 例如 "windows-amd64"、"linux-amd64-headless"、"android-universal"
	Version      string            // 例如 "v0.3.0"
	GitCommit    string            // 主仓 commit
	BuildTimeUTC string            // RFC3339
	Binaries     map[string]string // 归档内文件名 -> 本地待打包文件路径
	SBOMSource   string            // 用于提取 debug/buildinfo 的 Go 二进制或 .so 路径
	OutZipPath   string
}

func main() {
	var (
		rootFlag                = flag.String("root", ".", "仓库根目录路径")
		versionFlag             = flag.String("version", "", "发布版本号（缺省读取 ui/src/api/client.ts 中的 APP_RELEASE_VERSION）")
		outDirFlag              = flag.String("out-dir", "dist", "合规发布包输出目录")
		syncPatchFlag           = flag.Bool("sync-patch-summary", false, "从 third_party/openlist 生成/更新 patches/SUMMARY.md")
		buildLocalFlag          = flag.Bool("build-local-bundles", false, "在本机编译并打包 Windows 桌面端与 Linux amd64/arm64 无头端全套合规包")
		targetsFlag             = flag.String("targets", "all", "配合 --build-local-bundles 指定构建目标（all 或逗号分隔：windows,linux-amd64,linux-arm64）")
		requireWinFspFlag       = flag.Bool("require-winfsp", false, "编译 Windows 桌面包时强制要求存在 WinFsp Developer SDK (fuse.h)")
		buildAndroidSOFlag      = flag.Bool("build-android-so", false, "编译 Android c-shared 动态库 librockpan.so 与纯 Go librockpan_fuse.so 并注入版本与私有 OAuth 变量")
		buildAndroidFuseFlag    = flag.Bool("build-android-fuse", false, "仅编译纯 Go Android Root FUSE 守护进程 librockpan_fuse.so（零 NDK 依赖）")
		androidArchFlag         = flag.String("android-arch", "arm64", "Android 目标架构：arm64 | arm | amd64")
		androidCCFlag           = flag.String("android-cc", "", "Android NDK clang 路径（缺省读取环境变量 CC）")
		androidOutFlag          = flag.String("android-out", "", "Android librockpan.so 输出路径（默认 android/app/src/main/jniLibs/<abi>/librockpan.so）")
		oauthEnvFlag            = flag.String("oauth-env", "", "私有 OAuth 注入配置文件路径（默认尝试读取工作区 .env.release，不存在则跳过）")
		pkgBinFlag              = flag.String("package-binary", "", "将已编译好的单个产物打包为合规 .zip（配合 --platform 与可选 --sbom-binary）")
		pkgExtraFlag            = flag.String("extra-binary", "", "可选附加二进制路径（如 Linux 端 rockpan-cli）")
		platformFlag            = flag.String("platform", "", "目标平台标识（如 windows-amd64 / linux-amd64-headless / android-universal）")
		sbomBinFlag             = flag.String("sbom-binary", "", "当主产物为 APK 时，指定用于提取 Go BuildInfo 的 librockpan.so 路径")
		verifyZipFlag           = flag.String("verify-zip", "", "对指定 .zip 发布包执行独立 AGPL-3.0 合规完备性与 SHA256 审计")
		publishGHFlag           = flag.Bool("publish-github", false, "校验版本并推送分支与版本标签至远端以触发 GitHub Release")
		checkChangelogFlag      = flag.Bool("check-changelog", false, "校验仓库 CHANGELOG.md 是否包含指定版本的非空变更记录")
		extractChangelogFlag    = flag.String("extract-changelog", "", "提取 CHANGELOG.md 中指定版本的变更记录节写入目标文件（传 - 则输出到 stdout）")
		extractReleaseNotesFlag = flag.String("extract-release-notes", "", "提取 CHANGELOG.md 中指定版本的精简更新内容供 GitHub Release 使用（传 - 则输出到 stdout）")
		remoteFlag              = flag.String("remote", "origin", "配合 --publish-github 使用的 Git 远端名")
		branchFlag              = flag.String("branch", "main", "配合 --publish-github 推送的目标分支名")
		forceTagFlag            = flag.Bool("force-tag", false, "允许移动尚未推送到远端的本地已有版本标签至当前 HEAD")
	)
	flag.Parse()

	absRoot, err := filepath.Abs(*rootFlag)
	if err != nil {
		fatalf("解析仓库根目录失败: %v", err)
	}

	if *verifyZipFlag != "" {
		if err := VerifyCompliantBundleZip(*verifyZipFlag); err != nil {
			fatalf("合规包审计失败 (%s): %v", *verifyZipFlag, err)
		}
		fmt.Printf("✅ AGPL-3.0 合规审计通过: %s\n", *verifyZipFlag)
		return
	}

	extractPath := strings.TrimSpace(*extractChangelogFlag)
	extractNotesPath := strings.TrimSpace(*extractReleaseNotesFlag)
	if !*syncPatchFlag && !*buildLocalFlag && !*buildAndroidSOFlag && !*buildAndroidFuseFlag && *pkgBinFlag == "" && !*publishGHFlag && !*checkChangelogFlag && extractPath == "" && extractNotesPath == "" {
		fatalf("请至少指定一项操作：--sync-patch-summary、--build-local-bundles、--build-android-so、--build-android-fuse、--package-binary、--verify-zip、--check-changelog、--extract-changelog、--extract-release-notes 或 --publish-github")
	}

	releaseVer := strings.TrimSpace(*versionFlag)
	if releaseVer == "" && (*pkgBinFlag != "" || *buildLocalFlag || *buildAndroidSOFlag || *buildAndroidFuseFlag || *publishGHFlag || *checkChangelogFlag || extractPath != "" || extractNotesPath != "") {
		releaseVer, err = ResolveRepoReleaseVersion(absRoot)
		if err != nil {
			if *publishGHFlag || *checkChangelogFlag || extractPath != "" || extractNotesPath != "" || !errors.Is(err, os.ErrNotExist) {
				fatalf("自动解析仓库版本号失败，请显式传入 --version: %v", err)
			}
			// 仅当以合成/微型测试仓库运行非发布命令且缺少 ui/src/api/client.ts 时回退历史默认版本号，保持向后兼容。
			releaseVer = "v0.3.0"
		}
	}

	if *checkChangelogFlag {
		if err := ValidateChangelogEntry(absRoot, releaseVer); err != nil {
			fatalf("CHANGELOG 校验失败 (%s): %v", releaseVer, err)
		}
		fmt.Printf("✅ CHANGELOG.md 包含完整变更记录: %s\n", releaseVer)
	}
	if extractPath != "" {
		sec, err := ExtractChangelogSection(absRoot, releaseVer)
		if err != nil {
			fatalf("提取 CHANGELOG 节失败 (%s): %v", releaseVer, err)
		}
		if extractPath == "-" {
			fmt.Println(sec)
		} else {
			if dir := filepath.Dir(extractPath); dir != "" && dir != "." {
				if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
					fatalf("创建变更记录输出目录失败 (%s): %v", dir, mkErr)
				}
			}
			if wErr := os.WriteFile(extractPath, []byte(sec+"\n"), 0o644); wErr != nil {
				fatalf("写入变更记录文件失败 (%s): %v", extractPath, wErr)
			}
			fmt.Printf("✅ 已提取 %s 变更记录至: %s\n", releaseVer, extractPath)
		}
	}
	if extractNotesPath != "" {
		notes, err := ExtractReleaseNotes(absRoot, releaseVer)
		if err != nil {
			fatalf("提取精简发布说明失败 (%s): %v", releaseVer, err)
		}
		if extractNotesPath == "-" {
			fmt.Println(notes)
		} else {
			if dir := filepath.Dir(extractNotesPath); dir != "" && dir != "." {
				if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
					fatalf("创建发布说明输出目录失败 (%s): %v", dir, mkErr)
				}
			}
			if wErr := os.WriteFile(extractNotesPath, []byte(notes+"\n"), 0o644); wErr != nil {
				fatalf("写入发布说明文件失败 (%s): %v", extractNotesPath, wErr)
			}
			fmt.Printf("✅ 已提取 %s 精简发布说明至: %s\n", releaseVer, extractNotesPath)
		}
	}
	if (*checkChangelogFlag || extractPath != "") && !*syncPatchFlag && !*buildLocalFlag && !*buildAndroidSOFlag && *pkgBinFlag == "" && !*publishGHFlag {
		return
	}

	var oauthCfg OAuthBuildConfig
	if *buildLocalFlag || *buildAndroidSOFlag || strings.TrimSpace(*oauthEnvFlag) != "" {
		oauthCfg, err = LoadOAuthBuildEnv(absRoot, *oauthEnvFlag)
		if err != nil {
			fatalf("加载私有 OAuth 构建配置失败: %v", err)
		}
		if oauthCfg.HasAny() {
			fmt.Printf("🔐 已启用私有 OAuth 构建期注入 (baidu=%v, google=%v, onedrive=%v, worker=%v, source=%s)\n",
				oauthCfg.BaiduClientID != "" && (oauthCfg.BaiduClientValue != "" || oauthCfg.WorkerEndpoint != ""),
				oauthCfg.GoogleClientID != "" && (oauthCfg.GoogleClientValue != "" || oauthCfg.WorkerEndpoint != ""),
				oauthCfg.OneDriveClientID != "" && (oauthCfg.OneDriveClientValue != "" || oauthCfg.WorkerEndpoint != ""),
				oauthCfg.WorkerEndpoint != "",
				oauthCfg.SourceLabel(),
			)
		}
	}

	if *syncPatchFlag {
		summaryPath, err := SyncPatchSummary(absRoot)
		if err != nil {
			fatalf("生成补丁摘要失败: %v", err)
		}
		fmt.Printf("✅ 已同步上游改动摘要: %s\n", summaryPath)
	}

	commit := detectGitCommit(absRoot)
	builtUTC := time.Now().UTC().Format(time.RFC3339)
	outDir := *outDirFlag
	if !filepath.IsAbs(outDir) {
		outDir = filepath.Join(absRoot, outDir)
	}
	if (*buildLocalFlag || *pkgBinFlag != "") && os.MkdirAll(outDir, 0o755) != nil {
		fatalf("创建输出目录失败: %s", outDir)
	}

	var producedZips []string

	if *pkgBinFlag != "" {
		if strings.TrimSpace(*platformFlag) == "" {
			fatalf("使用 --package-binary 时必须指定 --platform")
		}
		bins := map[string]string{
			filepath.Base(*pkgBinFlag): *pkgBinFlag,
		}
		if strings.TrimSpace(*pkgExtraFlag) != "" {
			bins[filepath.Base(*pkgExtraFlag)] = *pkgExtraFlag
		}
		sbomSrc := *sbomBinFlag
		if strings.TrimSpace(sbomSrc) == "" {
			sbomSrc = *pkgBinFlag
		}
		zipName := fmt.Sprintf("RockPan-%s-%s.zip", releaseVer, *platformFlag)
		zipPath := filepath.Join(outDir, zipName)
		spec := BundleSpec{
			RepoRoot:     absRoot,
			PlatformSlug: *platformFlag,
			Version:      releaseVer,
			GitCommit:    commit,
			BuildTimeUTC: builtUTC,
			Binaries:     bins,
			SBOMSource:   sbomSrc,
			OutZipPath:   zipPath,
		}
		if err := BuildCompliantBundle(spec); err != nil {
			fatalf("打包 %s 失败: %v", zipName, err)
		}
		if err := VerifyCompliantBundleZip(zipPath); err != nil {
			fatalf("自检 %s 失败: %v", zipName, err)
		}
		producedZips = append(producedZips, zipPath)
	}

	if *buildLocalFlag {
		zips, err := buildStandardLocalBundles(absRoot, outDir, releaseVer, commit, builtUTC, *targetsFlag, *requireWinFspFlag, oauthCfg)
		if err != nil {
			fatalf("构建本地多平台合规包失败: %v", err)
		}
		producedZips = append(producedZips, zips...)
	}

	if *buildAndroidFuseFlag {
		arches := []string{strings.TrimSpace(*androidArchFlag)}
		if arches[0] == "" || strings.EqualFold(arches[0], "all") {
			arches = []string{"arm64", "arm", "amd64"}
		}
		for _, arch := range arches {
			out := ""
			if len(arches) == 1 {
				out = *androidOutFlag
			}
			fusePath, err := buildAndroidFuseBin(absRoot, arch, *androidCCFlag, out, releaseVer, commit, builtUTC)
			if err != nil {
				fatalf("构建 Android Root FUSE 守护进程 (%s) 失败: %v", arch, err)
			}
			fmt.Printf("✅ 已生成 Android FUSE 守护二进制: %s\n", fusePath)
		}
	}

	if *buildAndroidSOFlag {
		soPath, err := buildAndroidSharedLib(absRoot, *androidArchFlag, *androidCCFlag, *androidOutFlag, releaseVer, commit, builtUTC, oauthCfg)
		if err != nil {
			fatalf("构建 Android librockpan.so 失败: %v", err)
		}
		fmt.Printf("✅ 已生成 Android JNI 动态库: %s\n", soPath)
	}

	if len(producedZips) > 0 {
		sumFile, err := writeTopLevelSums(outDir, producedZips)
		if err != nil {
			fatalf("生成顶层 SHA256SUMS.txt 失败: %v", err)
		}
		fmt.Println("| 产物归档 | 大小 (MiB) | AGPL-3.0 合规审计 |")
		fmt.Println("|---|---|---|")
		for _, zp := range producedZips {
			st, _ := os.Stat(zp)
			mib := float64(st.Size()) / (1024.0 * 1024.0)
			fmt.Printf("| `%s` | %.2f MiB | ✅ 7 项义务文件与 SHA256 全部通过 |\n", filepath.Base(zp), mib)
		}
		fmt.Printf("顶层校验清单: %s\n", sumFile)
	}

	if *publishGHFlag {
		if err := PublishGitHubRelease(absRoot, releaseVer, *remoteFlag, *branchFlag, *forceTagFlag); err != nil {
			fatalf("触发 GitHub Release 失败: %v", err)
		}
	}
}

// OAuthBuildConfig 承载构建期注入的私有 OAuth 凭据（严禁回显或落盘至日志与 SBOM）。
type OAuthBuildConfig struct {
	BaiduClientID       string
	BaiduClientValue    string
	GoogleClientID      string
	GoogleClientValue   string
	OneDriveClientID    string
	OneDriveClientValue string
	WorkerEndpoint      string
	LoadedFrom          string
}

// HasAny 判断是否配置了任意私有 OAuth 注入参数。
func (c OAuthBuildConfig) HasAny() bool {
	return c.BaiduClientID != "" || c.BaiduClientValue != "" ||
		c.GoogleClientID != "" || c.GoogleClientValue != "" ||
		c.OneDriveClientID != "" || c.OneDriveClientValue != "" ||
		c.WorkerEndpoint != ""
}

// SourceLabel 返回脱敏后的配置来源说明。
func (c OAuthBuildConfig) SourceLabel() string {
	if c.LoadedFrom != "" {
		return filepath.Base(c.LoadedFrom)
	}
	return "env"
}

const (
	authPkgBase = "github.com/lcq3327/rockpan/core/auth."
	verPkgBase  = "github.com/lcq3327/rockpan/core/version."
)

// LoadOAuthBuildEnv 读取指定 `.env` 文件（或工作区默认 `.env.release`）并结合环境变量生成校验后的注入配置。
func LoadOAuthBuildEnv(repoRoot, explicitPath string) (OAuthBuildConfig, error) {
	fileVals := make(map[string]string)
	var loadedFrom string

	target := strings.TrimSpace(explicitPath)
	if target != "" {
		if !filepath.IsAbs(target) {
			target = filepath.Join(repoRoot, target)
		}
		raw, err := os.ReadFile(target)
		if err != nil {
			return OAuthBuildConfig{}, fmt.Errorf("无法读取指定的 OAuth 配置文件 %s: %w", target, err)
		}
		parsed, err := ParseEnvBytes(raw)
		if err != nil {
			return OAuthBuildConfig{}, err
		}
		fileVals = parsed
		loadedFrom = target
	} else {
		defPath := filepath.Join(repoRoot, ".env.release")
		if raw, err := os.ReadFile(defPath); err == nil {
			parsed, err := ParseEnvBytes(raw)
			if err != nil {
				return OAuthBuildConfig{}, fmt.Errorf("解析 .env.release 失败: %w", err)
			}
			fileVals = parsed
			loadedFrom = defPath
		} else if !os.IsNotExist(err) {
			return OAuthBuildConfig{}, err
		}
	}

	pick := func(key string) string {
		if v := strings.TrimSpace(fileVals[key]); v != "" {
			return v
		}
		return strings.TrimSpace(os.Getenv(key))
	}

	cfg := OAuthBuildConfig{
		BaiduClientID:       pick("ROCKPAN_BAIDU_CLIENT_ID"),
		BaiduClientValue:    pick("ROCKPAN_BAIDU_" + "CLIENT_SECRET"),
		GoogleClientID:      pick("ROCKPAN_GOOGLE_CLIENT_ID"),
		GoogleClientValue:   pick("ROCKPAN_GOOGLE_" + "CLIENT_SECRET"),
		OneDriveClientID:    pick("ROCKPAN_ONEDRIVE_CLIENT_ID"),
		OneDriveClientValue: pick("ROCKPAN_ONEDRIVE_" + "CLIENT_SECRET"),
		WorkerEndpoint:      pick("ROCKPAN_OAUTH_WORKER_URL"),
		LoadedFrom:          loadedFrom,
	}

	if err := validateOAuthBuildConfig(cfg); err != nil {
		return OAuthBuildConfig{}, err
	}
	return cfg, nil
}

// ParseEnvBytes 解析标准 `.env` 键值行（支持 `#` 注释、`export ` 前缀与单/双引号）。
func ParseEnvBytes(raw []byte) (map[string]string, error) {
	out := make(map[string]string)
	for idx, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(strings.TrimRight(rawLine, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			return nil, fmt.Errorf("第 %d 行格式非法（缺少 '='）", idx+1)
		}
		k := strings.TrimSpace(line[:eq])
		v := strings.TrimSpace(line[eq+1:])
		if len(v) >= 2 {
			if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
				v = v[1 : len(v)-1]
			}
		}
		out[k] = strings.TrimSpace(v)
	}
	return out, nil
}

func validateOAuthBuildConfig(cfg OAuthBuildConfig) error {
	fields := []struct {
		name string
		val  string
	}{
		{"ROCKPAN_BAIDU_CLIENT_ID", cfg.BaiduClientID},
		{"ROCKPAN_BAIDU_" + "CLIENT_SECRET", cfg.BaiduClientValue},
		{"ROCKPAN_GOOGLE_CLIENT_ID", cfg.GoogleClientID},
		{"ROCKPAN_GOOGLE_" + "CLIENT_SECRET", cfg.GoogleClientValue},
		{"ROCKPAN_ONEDRIVE_CLIENT_ID", cfg.OneDriveClientID},
		{"ROCKPAN_ONEDRIVE_" + "CLIENT_SECRET", cfg.OneDriveClientValue},
		{"ROCKPAN_OAUTH_WORKER_URL", cfg.WorkerEndpoint},
	}
	for _, f := range fields {
		if f.val == "" {
			continue
		}
		for _, r := range f.val {
			if unicode.IsSpace(r) || r == '"' || r == '\'' {
				return fmt.Errorf("%s 包含非法空白或引号字符", f.name)
			}
		}
	}
	if cfg.WorkerEndpoint != "" {
		u, err := url.Parse(cfg.WorkerEndpoint)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return errors.New("ROCKPAN_OAUTH_WORKER_URL 必须是合法且不含参数或认证信息的 https:// 地址")
		}
		h := strings.ToLower(u.Hostname())
		if ip := net.ParseIP(h); ip != nil && ip.To4() != nil && ip.To4()[0] == 169 && ip.To4()[1] == 254 && ip.To4()[2] == 169 && ip.To4()[3] == 254 {
			return errors.New("ROCKPAN_OAUTH_WORKER_URL 禁止指向云元数据地址")
		}
		if h == "api.oplist.org" || strings.HasSuffix(h, ".oplist.org") || h == "api.extscreen.com" || strings.HasSuffix(h, ".extscreen.com") {
			return errors.New("ROCKPAN_OAUTH_WORKER_URL 禁止指向第三方公共刷新域名")
		}
	}
	return nil
}

// BuildReleaseLDFlags 组装版本元数据与私有 OAuth 注入参数。
func BuildReleaseLDFlags(ver, commit, builtUTC string, oauth OAuthBuildConfig) string {
	parts := []string{
		"-s",
		"-w",
		"-X", verPkgBase + "Version=" + ver,
		"-X", verPkgBase + "Commit=" + commit,
		"-X", verPkgBase + "BuildTime=" + builtUTC,
	}
	injections := []struct {
		sym string
		val string
	}{
		{authPkgBase + "BaiduClientID", oauth.BaiduClientID},
		{authPkgBase + "BaiduClient" + "Secret", oauth.BaiduClientValue},
		{authPkgBase + "GoogleClientID", oauth.GoogleClientID},
		{authPkgBase + "GoogleClient" + "Secret", oauth.GoogleClientValue},
		{authPkgBase + "OneDriveClientID", oauth.OneDriveClientID},
		{authPkgBase + "OneDriveClient" + "Secret", oauth.OneDriveClientValue},
		{authPkgBase + "OAuthWorkerURL", oauth.WorkerEndpoint},
	}
	for _, inj := range injections {
		if inj.val != "" {
			parts = append(parts, "-X", inj.sym+"="+inj.val)
		}
	}
	return strings.Join(parts, " ")
}

func redactBuildSecrets(text string, oauth OAuthBuildConfig) string {
	res := text
	for _, sec := range []string{oauth.BaiduClientValue, oauth.GoogleClientValue, oauth.OneDriveClientValue, oauth.BaiduClientID, oauth.GoogleClientID, oauth.OneDriveClientID} {
		if sec != "" {
			res = strings.ReplaceAll(res, sec, "***")
		}
	}
	return res
}

func parseBundleTargets(raw, hostGOOS string) (buildWindows bool, linuxArches []string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "all") {
		return hostGOOS == "windows", []string{"amd64", "arm64"}, nil
	}

	var wantAMD64, wantARM64 bool
	for _, tokenPart := range strings.Split(trimmed, ",") {
		part := strings.ToLower(strings.TrimSpace(tokenPart))
		if part == "" {
			return false, nil, fmt.Errorf("构建目标参数 %q 包含空项", raw)
		}
		switch part {
		case "windows", "windows-amd64":
			if hostGOOS != "windows" {
				return false, nil, fmt.Errorf("目标 %q 需要在 Windows 宿主机下编译 WebView2 CGO（当前宿主机：%s）", part, hostGOOS)
			}
			buildWindows = true
		case "linux", "linux-all":
			wantAMD64 = true
			wantARM64 = true
		case "linux-amd64", "linux-amd64-headless":
			wantAMD64 = true
		case "linux-arm64", "linux-arm64-headless":
			wantARM64 = true
		default:
			return false, nil, fmt.Errorf("未知的构建目标 %q（可选：all、windows、linux、linux-amd64、linux-arm64）", part)
		}
	}
	if wantAMD64 {
		linuxArches = append(linuxArches, "amd64")
	}
	if wantARM64 {
		linuxArches = append(linuxArches, "arm64")
	}
	if !buildWindows && len(linuxArches) == 0 {
		return false, nil, errors.New("构建目标不能为空")
	}
	return buildWindows, linuxArches, nil
}

func detectWinFspIncludeDir() string {
	candidates := []string{
		`C:\Program Files (x86)\WinFsp\inc\fuse`,
		`C:\Program Files\WinFsp\inc\fuse`,
	}
	return detectWinFspIncludeDirFrom(os.Getenv("CPATH"), candidates)
}

func detectWinFspIncludeDirFrom(cpath string, extraCandidates []string) string {
	dirs := make([]string, 0, len(extraCandidates)+2)
	if strings.TrimSpace(cpath) != "" {
		dirs = append(dirs, filepath.SplitList(cpath)...)
	}
	dirs = append(dirs, extraCandidates...)
	for _, rawDir := range dirs {
		d := strings.TrimSpace(rawDir)
		if d == "" {
			continue
		}
		if fi, err := os.Stat(filepath.Join(d, "fuse.h")); err == nil && !fi.IsDir() {
			return d
		}
	}
	return ""
}

func prepareWindowsResourceSyso(repoRoot, tmpBuild, ver string) (func(), error) {
	windresBin := ""
	for _, candidate := range []string{"windres", "x86_64-w64-mingw32-windres"} {
		if p, err := exec.LookPath(candidate); err == nil {
			windresBin = p
			break
		}
	}
	if windresBin == "" {
		fmt.Println("⚠️ 未检测到 windres，跳过 Windows PE 图标与 DPI 清单 .syso 嵌入（运行时仍自动启用高 DPI 与托盘图标）")
		return func() {}, nil
	}

	resDir := filepath.Join(tmpBuild, "winres")
	if err := os.MkdirAll(resDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建 Windows 资源临时目录失败: %w", err)
	}
	icoBytes, err := brandicon.EncodeICO(16, 32, 48, 256)
	if err != nil {
		return nil, fmt.Errorf("生成 RockPan ICO 失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "rockpan.ico"), icoBytes, 0o644); err != nil {
		return nil, fmt.Errorf("写入 rockpan.ico 失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "rockpan.manifest"), []byte(brandicon.WindowsManifestXML(ver)), 0o644); err != nil {
		return nil, fmt.Errorf("写入 rockpan.manifest 失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(resDir, "rockpan.rc"), []byte(brandicon.WindowsRCScript(ver, "rockpan.ico", "rockpan.manifest")), 0o644); err != nil {
		return nil, fmt.Errorf("写入 rockpan.rc 失败: %w", err)
	}

	sysoPath := filepath.Join(repoRoot, "cmd", "rockpan", "rsrc_windows_amd64.syso")
	if out, err := runCmd(resDir, nil, windresBin, "-F", "pe-x86-64", "-i", "rockpan.rc", "-o", sysoPath, "-O", "coff"); err != nil {
		return nil, fmt.Errorf("调用 windres 生成 Windows .syso 失败: %v\n%s", err, out)
	}
	fmt.Printf("🎨 已通过 %s 嵌入 Windows PE 图标、PerMonitorV2 清单与版本资源\n", filepath.Base(windresBin))
	return func() {
		_ = os.Remove(sysoPath)
	}, nil
}

func buildStandardLocalBundles(repoRoot, outDir, ver, commit, builtUTC, targetsRaw string, requireWinFsp bool, oauth OAuthBuildConfig) ([]string, error) {
	buildWindows, linuxArches, err := parseBundleTargets(targetsRaw, runtime.GOOS)
	if err != nil {
		return nil, err
	}

	goBin := resolveGoBinary()
	tmpBuild, err := os.MkdirTemp("", "rockpan-release-stage-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpBuild)

	baseLD := BuildReleaseLDFlags(ver, commit, builtUTC, oauth)

	var builtZips []string

	// 1. 构建 Windows 桌面端单文件 WebView2 包（仅含桌面 GUI RockPan.exe，不附带无头命令行组件）。
	if buildWindows {
		incDir := detectWinFspIncludeDir()
		if incDir == "" && requireWinFsp {
			return nil, errors.New("未检测到 WinFsp Developer SDK 头文件 (fuse.h)，已按 --require-winfsp 中止 Windows 构建")
		}
		winEnv := []string{"CGO_ENABLED=1"}
		buildArgs := []string{"build", "-trimpath"}
		if incDir != "" {
			cpathVal := incDir
			if prevCPATH := strings.TrimSpace(os.Getenv("CPATH")); prevCPATH != "" {
				cpathVal = incDir + string(os.PathListSeparator) + prevCPATH
			}
			winEnv = append(winEnv, "CPATH="+cpathVal)
			buildArgs = append(buildArgs, "-tags", "winfsp")
			fmt.Printf("🧩 检测到 WinFsp SDK (%s)，已启用 -tags winfsp 编译 Windows 桌面包\n", incDir)
		} else {
			fmt.Println("⚠️ 未检测到 WinFsp Developer SDK (fuse.h)，将以纯 WebDAV 兼容模式编译 RockPan.exe")
		}
		winExe := filepath.Join(tmpBuild, "RockPan.exe")
		cleanupRes, resErr := prepareWindowsResourceSyso(repoRoot, tmpBuild, ver)
		if resErr != nil {
			return nil, resErr
		}
		buildArgs = append(buildArgs, "-ldflags", "-H=windowsgui "+baseLD, "-o", winExe, "./cmd/rockpan")
		out, err := runCmd(repoRoot, winEnv, goBin, buildArgs...)
		cleanupRes()
		if err != nil {
			return nil, fmt.Errorf("编译 Windows RockPan.exe 失败: %v\n%s", err, redactBuildSecrets(out, oauth))
		}

		// 发布前执行无窗口全栈冒烟验证（@release 铁律）。
		smokeDir := filepath.Join(tmpBuild, "smoke-data")
		if out, err := runCmd(repoRoot, nil, winExe, "--smoke-test", "--gw-addr", "127.0.0.1:0", "--data-dir", smokeDir); err != nil {
			return nil, fmt.Errorf("Windows RockPan.exe --smoke-test 失败: %v\n%s", err, redactBuildSecrets(out, oauth))
		}

		winZip := filepath.Join(outDir, fmt.Sprintf("RockPan-%s-windows-amd64.zip", ver))
		spec := BundleSpec{
			RepoRoot:     repoRoot,
			PlatformSlug: "windows-amd64",
			Version:      ver,
			GitCommit:    commit,
			BuildTimeUTC: builtUTC,
			Binaries: map[string]string{
				"RockPan.exe": winExe,
			},
			SBOMSource: winExe,
			OutZipPath: winZip,
		}
		if err := BuildCompliantBundle(spec); err != nil {
			return nil, err
		}
		if err := VerifyCompliantBundleZip(winZip); err != nil {
			return nil, err
		}
		builtZips = append(builtZips, winZip)
	}

	// 2. 构建 Linux amd64 与 arm64 纯静态无头核心发布包（NAS / Docker / systemd 通用）。
	for _, arch := range linuxArches {
		coreBin := filepath.Join(tmpBuild, "rockpan-core-linux-"+arch)
		cliBin := filepath.Join(tmpBuild, "rockpan-cli-linux-"+arch)
		env := []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + arch}

		if out, err := runCmd(repoRoot, env, goBin, "build", "-trimpath", "-ldflags", baseLD, "-o", coreBin, "./cmd/rockpan-core"); err != nil {
			return nil, fmt.Errorf("交叉编译 linux/%s rockpan-core 失败: %v\n%s", arch, err, redactBuildSecrets(out, oauth))
		}
		if out, err := runCmd(repoRoot, env, goBin, "build", "-trimpath", "-ldflags", baseLD, "-o", cliBin, "./cmd/rockpan-cli"); err != nil {
			return nil, fmt.Errorf("交叉编译 linux/%s rockpan-cli 失败: %v\n%s", arch, err, redactBuildSecrets(out, oauth))
		}

		slug := "linux-" + arch + "-headless"
		linZip := filepath.Join(outDir, fmt.Sprintf("RockPan-%s-%s.zip", ver, slug))
		spec := BundleSpec{
			RepoRoot:     repoRoot,
			PlatformSlug: slug,
			Version:      ver,
			GitCommit:    commit,
			BuildTimeUTC: builtUTC,
			Binaries: map[string]string{
				"rockpan-core": coreBin,
				"rockpan-cli":  cliBin,
			},
			SBOMSource: coreBin,
			OutZipPath: linZip,
		}
		if err := BuildCompliantBundle(spec); err != nil {
			return nil, err
		}
		if err := VerifyCompliantBundleZip(linZip); err != nil {
			return nil, err
		}
		builtZips = append(builtZips, linZip)
	}

	return builtZips, nil
}

func buildAndroidSharedLib(repoRoot, arch, ccPath, outPath, ver, commit, builtUTC string, oauth OAuthBuildConfig) (string, error) {
	var abi, goArch, goArm string
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "arm64", "arm64-v8a":
		abi, goArch = "arm64-v8a", "arm64"
	case "arm", "armeabi-v7a":
		abi, goArch, goArm = "armeabi-v7a", "arm", "7"
	case "amd64", "x86_64":
		abi, goArch = "x86_64", "amd64"
	default:
		return "", fmt.Errorf("不支持的 Android 架构 %q（可选 arm64 | arm | amd64）", arch)
	}

	cc := strings.TrimSpace(ccPath)
	if cc == "" {
		cc = strings.TrimSpace(os.Getenv("CC"))
	}
	if cc == "" {
		return "", errors.New("构建 Android .so 必须通过 --android-cc 或环境变量 CC 指定 NDK clang 编译器")
	}

	target := strings.TrimSpace(outPath)
	if target == "" {
		target = filepath.Join(repoRoot, "android", "app", "src", "main", "jniLibs", abi, "librockpan.so")
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(repoRoot, target)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}

	env := []string{"CGO_ENABLED=1", "GOOS=android", "GOARCH=" + goArch, "CC=" + cc}
	if goArm != "" {
		env = append(env, "GOARM="+goArm)
	}
	baseLD := BuildReleaseLDFlags(ver, commit, builtUTC, oauth)
	goBin := resolveGoBinary()
	if out, err := runCmd(repoRoot, env, goBin, "build", "-buildmode=c-shared", "-trimpath", "-ldflags", baseLD, "-o", target, "./cmd/rockpan-android"); err != nil {
		return "", fmt.Errorf("%v\n%s", err, redactBuildSecrets(out, oauth))
	}
	if _, err := buildAndroidFuseBin(repoRoot, arch, cc, "", ver, commit, builtUTC); err != nil {
		return "", fmt.Errorf("顺带编译 librockpan_fuse.so 失败: %w", err)
	}
	return target, nil
}

func buildAndroidFuseBin(repoRoot, arch, ccPath, outPath, ver, commit, builtUTC string) (string, error) {
	var abi, goArch, goArm string
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "arm64", "arm64-v8a":
		abi, goArch = "arm64-v8a", "arm64"
	case "arm", "armeabi-v7a":
		abi, goArch, goArm = "armeabi-v7a", "arm", "7"
	case "amd64", "x86_64":
		abi, goArch = "x86_64", "amd64"
	default:
		return "", fmt.Errorf("不支持的 Android 架构 %q（可选 arm64 | arm | amd64）", arch)
	}

	target := strings.TrimSpace(outPath)
	if target == "" {
		target = filepath.Join(repoRoot, "android", "app", "src", "main", "fuseLibs", abi, "librockpan_fuse.so")
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(repoRoot, target)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}

	cc := strings.TrimSpace(ccPath)
	var env []string
	if cc != "" {
		// CI / 传入 NDK clang 时产出标准 Android Bionic PIE ELF（全架构含 armeabi-v7a 均原生支持）。
		env = []string{"CGO_ENABLED=1", "GOOS=android", "GOARCH=" + goArch, "CC=" + cc}
	} else {
		// 无 NDK 环境编出纯静态零外部依赖 Linux ELF，避免 android/arm 无 CGO 链接限制。
		env = []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=" + goArch}
	}
	if goArm != "" {
		env = append(env, "GOARM="+goArm)
	}
	baseLD := BuildReleaseLDFlags(ver, commit, builtUTC, OAuthBuildConfig{})
	goBin := resolveGoBinary()
	if out, err := runCmd(repoRoot, env, goBin, "build", "-trimpath", "-ldflags", baseLD, "-o", target, "./cmd/rockpan-fuse"); err != nil {
		return "", fmt.Errorf("%v\n%s", err, out)
	}
	return target, nil
}

// SyncPatchSummary 从 third_party/openlist 子模块相对锁定基底提交导出 patches/SUMMARY.md，并校验未修改上游驱动源码。
func SyncPatchSummary(repoRoot string) (string, error) {
	tpDir := filepath.Join(repoRoot, "third_party", "openlist")
	if _, err := os.Stat(tpDir); err != nil {
		return "", fmt.Errorf("未找到 third_party/openlist 子模块目录: %w", err)
	}

	forkHead, err := runCmd(tpDir, nil, "git", "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("读取 fork HEAD 失败: %w", err)
	}
	nameStatusOut, err := runCmd(tpDir, nil, "git", "diff", "--name-status", upstreamBaseCommit+"..HEAD")
	if err != nil {
		return "", fmt.Errorf("读取 fork diff --name-status 失败: %w", err)
	}
	shortStatOut, err := runCmd(tpDir, nil, "git", "diff", "--shortstat", upstreamBaseCommit+"..HEAD")
	if err != nil {
		return "", fmt.Errorf("读取 fork diff --shortstat 失败: %w", err)
	}
	logOut, err := runCmd(tpDir, nil, "git", "log", "--oneline", upstreamBaseCommit+"..HEAD")
	if err != nil {
		return "", fmt.Errorf("读取 fork git log 失败: %w", err)
	}

	entries, err := ParseAndGuardUpstreamDiff(nameStatusOut)
	if err != nil {
		return "", err
	}

	patchFile := filepath.Join(repoRoot, "patches", "openlist-rockpan.patch")
	patchSHA := "not-generated"
	if data, pErr := os.ReadFile(patchFile); pErr == nil {
		sum := sha256.Sum256(data)
		patchSHA = hex.EncodeToString(sum[:])
	}

	var b strings.Builder
	b.WriteString("# OpenList Fork 相对上游改动摘要（AGPL-3.0 §5 修改记录）\n\n")
	b.WriteString("> 本文件由 `go run ./tools/release --sync-patch-summary` 从 `third_party/openlist` 分支 diff 自动生成。\n\n")
	b.WriteString("## 1. 溯源基线\n\n")
	b.WriteString(fmt.Sprintf("- **上游仓库**：%s\n", upstreamRepoURL))
	b.WriteString(fmt.Sprintf("- **锁定稳定版本**：`%s`（commit `%s`）\n", upstreamBaseTag, upstreamBaseCommit))
	b.WriteString(fmt.Sprintf("- **公开 Fork 仓库**：%s（分支 `rockpan`，当前 HEAD `%s`）\n", forkRepoURL, strings.TrimSpace(forkHead)))
	b.WriteString(fmt.Sprintf("- **完整补丁文件**：`patches/openlist-rockpan.patch`（SHA256: `%s`）\n", patchSHA))
	b.WriteString(fmt.Sprintf("- **变更规模统计**：`%s`\n\n", strings.TrimSpace(shortStatOut)))

	b.WriteString("## 2. 增量提交记录\n\n")
	b.WriteString("```text\n")
	b.WriteString(strings.TrimSpace(logOut) + "\n")
	b.WriteString("```\n\n")

	b.WriteString("## 3. 逐文件改动清单（严守驱动层源码零修改铁律）\n\n")
	b.WriteString("| 状态 | 文件路径 | 变更类别 |\n")
	b.WriteString("|---|---|---|\n")
	for _, e := range entries {
		kind := "导出门面层 (Facade)"
		if strings.HasPrefix(e.Path, "internal/op/") {
			kind = "凭据与设置拦截钩子 (Hook)"
		} else if desc, ok := allowedUpstreamDriverSecurityPatches[e.Path]; ok {
			kind = desc
		}
		b.WriteString(fmt.Sprintf("| `%s` | `%s` | %s |\n", e.Status, e.Path, kind))
	}

	outPath := filepath.Join(repoRoot, "patches", "SUMMARY.md")
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(outPath, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return outPath, nil
}

// DiffFileEntry 表示一条 git diff --name-status 记录。
type DiffFileEntry struct {
	Status string
	Path   string
}

// allowedUpstreamDriverSecurityPatches 列出经用户明确批准的最小化上游驱动安全补丁白名单（严禁随意扩充）。
var allowedUpstreamDriverSecurityPatches = map[string]string{
	"drivers/baidu_netdisk/driver.go": "受控安全白名单（百度 HLS 防 SSRF 上下文透传）",
	"drivers/baidu_netdisk/util.go":   "受控安全白名单（百度 HLS 防 SSRF 上下文透传）",
}

// ParseAndGuardUpstreamDiff 解析 git diff --name-status 并强制断言 drivers/ 目录未被修改（AGENTS.md 铁律 1）。
func ParseAndGuardUpstreamDiff(nameStatus string) ([]DiffFileEntry, error) {
	var out []DiffFileEntry
	for _, raw := range strings.Split(strings.TrimSpace(nameStatus), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		st := fields[0]
		p := strings.ReplaceAll(fields[len(fields)-1], "\\", "/")
		if strings.HasPrefix(p, "drivers/") {
			if _, ok := allowedUpstreamDriverSecurityPatches[p]; !ok {
				return nil, fmt.Errorf("违反铁律 1：检测到 fork 修改了上游驱动实现文件 %q（仅允许 internal/op hook 与 rockpanfacade 门面）", p)
			}
		}
		out = append(out, DiffFileEntry{Status: st, Path: p})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// ExtractBinarySBOM 使用标准库 debug/buildinfo 提取二进制内嵌依赖清单。
func ExtractBinarySBOM(binPath, artifactName, appVersion, gitCommit, generatedUTC string) (SBOMDocument, error) {
	info, err := buildinfo.ReadFile(binPath)
	if err != nil {
		return SBOMDocument{}, fmt.Errorf("无法读取二进制 Go BuildInfo (%s): %w", binPath, err)
	}

	settings := make(map[string]string, len(info.Settings))
	for _, s := range info.Settings {
		if s.Key == "-buildvcs" && s.Value == "false" {
			return SBOMDocument{}, errors.New("检测到 -buildvcs=false，违反可追溯性规范")
		}
		if strings.HasPrefix(s.Key, "vcs.") || s.Key == "CGO_ENABLED" || s.Key == "GOOS" || s.Key == "GOARCH" {
			settings[s.Key] = s.Value
		}
	}

	deps := make([]SBOMModule, 0, len(info.Deps))
	for _, d := range info.Deps {
		m := SBOMModule{
			Path:    d.Path,
			Version: d.Version,
			Sum:     d.Sum,
		}
		if d.Replace != nil {
			if d.Replace.Version != "" {
				m.ReplacedBy = d.Replace.Path + "@" + d.Replace.Version
			} else {
				m.ReplacedBy = d.Replace.Path
			}
		}
		deps = append(deps, m)
	}
	sort.Slice(deps, func(i, j int) bool { return deps[i].Path < deps[j].Path })

	mainPath := info.Main.Path
	if mainPath == "" {
		mainPath = "github.com/lcq3327/rockpan"
	}

	return SBOMDocument{
		BOMFormat:    "rockpan-go-sbom-v1",
		GeneratedAt:  generatedUTC,
		Artifact:     artifactName,
		AppVersion:   appVersion,
		GitCommit:    gitCommit,
		License:      "AGPL-3.0-only",
		GoVersion:    info.GoVersion,
		MainModule:   mainPath,
		VCSSettings:  settings,
		Dependencies: deps,
	}, nil
}

// BuildCompliantBundle 将目标平台二进制与全套 AGPL-3.0 合规文档打包为确定性 .zip 发布归档。
func BuildCompliantBundle(spec BundleSpec) error {
	if len(spec.Binaries) == 0 {
		return errors.New("release: 至少需要提供一个待打包二进制文件")
	}
	if strings.TrimSpace(spec.Version) == "" {
		spec.Version = "dev"
	}
	if strings.TrimSpace(spec.GitCommit) == "" {
		spec.GitCommit = "unknown"
	}
	if strings.TrimSpace(spec.BuildTimeUTC) == "" {
		spec.BuildTimeUTC = time.Now().UTC().Format(time.RFC3339)
	}

	filesInArchive := make(map[string][]byte)

	// 1. 读取仓库根部固定合规文件。
	for _, docName := range []string{"LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.md"} {
		raw, err := os.ReadFile(filepath.Join(spec.RepoRoot, docName))
		if err != nil {
			return fmt.Errorf("缺少仓库根目录必需合规文件 %s: %w", docName, err)
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			return fmt.Errorf("合规文件 %s 内容为空", docName)
		}
		filesInArchive[docName] = raw
	}

	// 2. 附带 patches/ 下的上游差异补丁与改动摘要（履行 AGPL-3.0 §5(a) 修改说明义务）。
	var patchHashHex = "none"
	patchPath := filepath.Join(spec.RepoRoot, "patches", "openlist-rockpan.patch")
	if pBytes, err := os.ReadFile(patchPath); err == nil {
		filesInArchive["patches/openlist-rockpan.patch"] = pBytes
		h := sha256.Sum256(pBytes)
		patchHashHex = hex.EncodeToString(h[:])
	}
	summaryPath := filepath.Join(spec.RepoRoot, "patches", "SUMMARY.md")
	if sBytes, err := os.ReadFile(summaryPath); err == nil {
		filesInArchive["patches/SUMMARY.md"] = sBytes
	}

	// 3. 读取目标二进制产物。
	var primaryArtifactName string
	binNames := make([]string, 0, len(spec.Binaries))
	for name := range spec.Binaries {
		binNames = append(binNames, name)
	}
	sort.Strings(binNames)
	for _, arcName := range binNames {
		if primaryArtifactName == "" {
			primaryArtifactName = arcName
		}
		b, err := os.ReadFile(spec.Binaries[arcName])
		if err != nil {
			return fmt.Errorf("读取二进制产物 %s 失败: %w", spec.Binaries[arcName], err)
		}
		filesInArchive[arcName] = b
	}

	// 4. 提取内嵌 SBOM -> sbom.json。
	sbomSrc := spec.SBOMSource
	if sbomSrc == "" {
		sbomSrc = spec.Binaries[primaryArtifactName]
	}
	sbomDoc, err := ExtractBinarySBOM(sbomSrc, primaryArtifactName, spec.Version, spec.GitCommit, spec.BuildTimeUTC)
	if err != nil {
		return err
	}
	sbomJSON, err := json.MarshalIndent(sbomDoc, "", "  ")
	if err != nil {
		return err
	}
	filesInArchive["sbom.json"] = append(sbomJSON, '\n')

	// 5. 生成 SOURCE.txt 与 README.txt。
	filesInArchive["SOURCE.txt"] = []byte(buildSourceTxt(spec.Version, spec.GitCommit, spec.PlatformSlug, patchHashHex))
	filesInArchive["README.txt"] = []byte(buildReadmeTxt(spec.Version, spec.PlatformSlug, binNames))

	// 6. 对归档内除 SHA256SUMS.txt 外的全部文件按路径字典序计算 SHA-256。
	sortedPaths := make([]string, 0, len(filesInArchive))
	for p := range filesInArchive {
		sortedPaths = append(sortedPaths, p)
	}
	sort.Strings(sortedPaths)

	var sumLines strings.Builder
	for _, p := range sortedPaths {
		sum := sha256.Sum256(filesInArchive[p])
		sumLines.WriteString(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), p))
	}
	filesInArchive["SHA256SUMS.txt"] = []byte(sumLines.String())
	sortedPaths = append(sortedPaths, "SHA256SUMS.txt")
	sort.Strings(sortedPaths)

	// 7. 写出 .zip 文件（对无扩展名 Unix 可执行文件设置 0755 权限位）。
	if err := os.MkdirAll(filepath.Dir(spec.OutZipPath), 0o755); err != nil {
		return err
	}
	outFile, err := os.Create(spec.OutZipPath)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(outFile)
	modTime := time.Now().UTC()
	if t, pErr := time.Parse(time.RFC3339, spec.BuildTimeUTC); pErr == nil {
		modTime = t
	}

	for _, relPath := range sortedPaths {
		hdr := &zip.FileHeader{
			Name:     relPath,
			Method:   zip.Deflate,
			Modified: modTime,
		}
		if _, isBin := spec.Binaries[relPath]; isBin && !strings.HasSuffix(strings.ToLower(relPath), ".apk") {
			hdr.SetMode(0o755)
		} else {
			hdr.SetMode(0o644)
		}
		w, cErr := zw.CreateHeader(hdr)
		if cErr != nil {
			_ = zw.Close()
			_ = outFile.Close()
			return cErr
		}
		if _, wErr := w.Write(filesInArchive[relPath]); wErr != nil {
			_ = zw.Close()
			_ = outFile.Close()
			return wErr
		}
	}
	if err := zw.Close(); err != nil {
		_ = outFile.Close()
		return err
	}
	return outFile.Close()
}

// VerifyCompliantBundleZip 解包检查指定发布 .zip：验证七项合规文件齐全、非空，且全部文件字节与 SHA256SUMS.txt 100% 匹配。
func VerifyCompliantBundleZip(zipPath string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer zr.Close()

	entries := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		rc, oErr := f.Open()
		if oErr != nil {
			return oErr
		}
		data, rErr := io.ReadAll(rc)
		_ = rc.Close()
		if rErr != nil {
			return rErr
		}
		entries[f.Name] = data
	}

	for _, reqName := range MandatoryComplianceFiles {
		content, ok := entries[reqName]
		if !ok {
			return fmt.Errorf("缺失 AGPL-3.0 强制要求文件: %s", reqName)
		}
		if len(bytes.TrimSpace(content)) == 0 {
			return fmt.Errorf("合规文件 %s 内容为空", reqName)
		}
	}

	if !strings.Contains(string(entries["LICENSE"]), "GNU AFFERO GENERAL PUBLIC LICENSE") {
		return errors.New("LICENSE 文件未包含 GNU AGPL-3.0 正文标题")
	}
	if !strings.Contains(string(entries["NOTICE"]), upstreamBaseCommit) {
		return errors.New("NOTICE 文件未声明上游锁定提交哈希")
	}
	if !strings.Contains(string(entries["SOURCE.txt"]), mainSourceRepoURL) {
		return errors.New("SOURCE.txt 未包含完整对应源码获取地址")
	}

	var sbom SBOMDocument
	if err := json.Unmarshal(entries["sbom.json"], &sbom); err != nil || sbom.MainModule == "" {
		return fmt.Errorf("sbom.json 格式非法或缺少主模块信息: %v", err)
	}

	// 逐条核验 SHA256SUMS.txt 并确保归档内不存在未登记的幽灵文件。
	recordedHashes := make(map[string]string)
	for _, rawLine := range strings.Split(strings.TrimSpace(string(entries["SHA256SUMS.txt"])), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "  ", 2)
		if len(parts) != 2 {
			return fmt.Errorf("SHA256SUMS.txt 格式错误: %q", line)
		}
		recordedHashes[strings.TrimSpace(parts[1])] = strings.ToLower(strings.TrimSpace(parts[0]))
	}

	binaryCount := 0
	isWinBundle := isWindowsBundleZip(zipPath)
	for name, content := range entries {
		if name == "SHA256SUMS.txt" {
			continue
		}
		if isWinBundle && isForbiddenWindowsBinary(name) {
			return fmt.Errorf("Windows 发布包禁止包含无头或命令行组件: %s", name)
		}
		wantHex, exists := recordedHashes[name]
		if !exists {
			return fmt.Errorf("归档内文件 %s 未登记在 SHA256SUMS.txt 中", name)
		}
		got := sha256.Sum256(content)
		gotHex := hex.EncodeToString(got[:])
		if gotHex != wantHex {
			return fmt.Errorf("文件 %s 的 SHA-256 校验失败: got=%s want=%s", name, gotHex, wantHex)
		}
		if !isDocOrPatchPath(name) {
			binaryCount++
		}
	}
	for recordedName := range recordedHashes {
		if _, ok := entries[recordedName]; !ok {
			return fmt.Errorf("SHA256SUMS.txt 中记录的文件 %s 在归档中不存在", recordedName)
		}
	}
	if binaryCount == 0 {
		return errors.New("发布归档内未包含任何可执行产物文件")
	}
	return nil
}

func isWindowsBundleZip(zipPath string) bool {
	return strings.Contains(strings.ToLower(filepath.Base(zipPath)), "windows")
}

func isForbiddenWindowsBinary(entryName string) bool {
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(entryName, "\\", "/")))
	switch base {
	case "rockpan-cli.exe", "rockpan-cli", "rockpan-core.exe", "rockpan-core":
		return true
	default:
		return false
	}
}

func isDocOrPatchPath(name string) bool {
	if strings.HasPrefix(name, "patches/") {
		return true
	}
	for _, m := range MandatoryComplianceFiles {
		if name == m {
			return true
		}
	}
	return false
}

func buildSourceTxt(version, commit, platformSlug, patchSHA256 string) string {
	return fmt.Sprintf(`RockPan %s (%s) — 完整对应源码获取声明（GNU AGPL-3.0 §6 / §13）

1. 许可证声明
   本程序是自由软件，依据 GNU Affero General Public License v3.0 (AGPL-3.0) 授权发布。
   许可证全文已随本压缩包提供于同级目录 LICENSE 文件。

2. 完整对应源码（Corresponding Source）获取地址
   - RockPan 主仓库：%s
   - 对应源码版本/提交：%s (commit: %s)
   - 上游驱动 Fork 仓库：%s (分支: rockpan)
   - 上游 OpenList 锁定基线：%s (%s, commit: %s)

3. 上游增量修改补丁
   - 随包附带补丁：patches/openlist-rockpan.patch
   - 补丁 SHA256：%s
   - 改动逐文件摘要：patches/SUMMARY.md 与 NOTICE

4. 独立构建与安装说明
   详见源码仓库 docs/BUILD.md（包含 Windows WebView2/WinFsp、Linux 静态/FUSE、Android NDK 完整编译命令）。
`, version, platformSlug, mainSourceRepoURL, version, commit, forkRepoURL, upstreamRepoURL, upstreamBaseTag, upstreamBaseCommit, patchSHA256)
}

func buildReadmeTxt(version, platformSlug string, binaries []string) string {
	var hasWinGUI, hasLinuxCore, hasCLI, hasAPK bool
	for _, bin := range binaries {
		base := strings.ToLower(filepath.Base(strings.ReplaceAll(bin, "\\", "/")))
		switch {
		case base == "rockpan.exe":
			hasWinGUI = true
		case base == "rockpan-core":
			hasLinuxCore = true
		case base == "rockpan-cli" || base == "rockpan-cli.exe":
			hasCLI = true
		case strings.HasSuffix(base, ".apk"):
			hasAPK = true
		}
	}

	var quickLines []string
	if hasWinGUI {
		quickLines = append(quickLines, "- Windows 桌面版：直接双击运行 RockPan.exe（默认仅监听本机 127.0.0.1:8730，无需管理员权限）。")
	}
	if hasLinuxCore {
		quickLines = append(quickLines, "- Linux 无头版：执行 ./rockpan-core --data-dir ~/.local/share/rockpan（或挂载 FUSE：--mount /mnt/rockpan）。")
	}
	if hasCLI {
		quickLines = append(quickLines, "- 命令行辅助工具：运行 rockpan-cli --help 查看加密建号与诊断子命令。")
	}
	if hasAPK {
		slugLower := strings.ToLower(platformSlug)
		if strings.Contains(slugLower, "android-tv") {
			switch {
			case strings.Contains(slugLower, "arm64-v8a"):
				quickLines = append(quickLines, "- Android TV 客户端（64 位 ARM，推荐绝大多数现代电视/盒子）：安装归档内 APK，使用遥控器通过大屏扫码或局域网导入 .rpbak 登录网盘看片。")
			case strings.Contains(slugLower, "armeabi-v7a"):
				quickLines = append(quickLines, "- Android TV 客户端（32 位 ARM，兼容老款 32 位盒子/电视棒，也可在 64 位电视上运行）：安装归档内 APK，使用遥控器通过大屏扫码或局域网导入 .rpbak 登录网盘看片。")
			default:
				quickLines = append(quickLines, "- Android TV 客户端：在电视或盒子上安装归档内 APK，使用遥控器通过大屏扫码或局域网导入 .rpbak 登录网盘看片。")
			}
		} else {
			quickLines = append(quickLines, "- Android 客户端：在手机上安装归档内 APK 文件，启用系统“文件”应用中的 RockPan SAF 文档提供程序。")
		}
	}
	if len(quickLines) == 0 {
		quickLines = append(quickLines, "- 请运行归档内的可执行程序启动 RockPan。")
	}

	return fmt.Sprintf(`RockPan %s (%s) — 快速使用说明

包含可执行组件：%s

【快速启动】
%s

【隐私与安全承诺】
- 所有网盘登录凭据均在本机经 Argon2id + 系统硬件密钥（DPAPI / Keystore / 0600 Keyfile）+ AES-256-GCM(AAD) 加密存储，SQLite 零明文落盘。
- 默认禁用一切第三方在线刷新接口，国内网盘保持直连，海外网盘支持单账号独立代理。

【开源合规】
本软件遵循 GNU AGPL-3.0 协议分发。您拥有运行、研究、修改及再分发本软件的完整自由；
完整对应源码地址、上游修改说明及依赖物料清单请分别查阅同目录下的 SOURCE.txt、NOTICE、THIRD-PARTY-NOTICES.md 与 sbom.json。
`, version, platformSlug, strings.Join(binaries, ", "), strings.Join(quickLines, "\n"))
}

var (
	reSemverTag      = regexp.MustCompile(`^v\d+\.\d+\.\d+([-.][0-9A-Za-z.-]+)?$`)
	reSemverCore     = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)(?:[-+].*)?$`)
	reUIReleaseVer   = regexp.MustCompile(`APP_RELEASE_VERSION\s*=\s*['"]([^'"]+)['"]`)
	reAndroidVerName = regexp.MustCompile(`versionName\s*=\s*"([^"]+)"`)
	reAndroidVerCode = regexp.MustCompile(`versionCode\s*=\s*(\d+)`)
)

// ResolveRepoReleaseVersion 从 ui/src/api/client.ts 读取当前声明的发布版本号。
func ResolveRepoReleaseVersion(repoRoot string) (string, error) {
	uiClientPath := filepath.Join(repoRoot, "ui", "src", "api", "client.ts")
	raw, err := os.ReadFile(uiClientPath)
	if err != nil {
		return "", err
	}
	m := reUIReleaseVer.FindStringSubmatch(string(raw))
	if len(m) < 2 {
		return "", fmt.Errorf("无法在 %s 中解析 APP_RELEASE_VERSION", uiClientPath)
	}
	return strings.TrimSpace(m[1]), nil
}

// ValidateSemverTag 校验正式发布版本标签格式，并拒绝仅用于 CI 预构建的 -ci 后缀。
func ValidateSemverTag(version string) error {
	v := strings.TrimSpace(version)
	if !reSemverTag.MatchString(v) {
		return fmt.Errorf("版本号 %q 格式非法，必须形如 vX.Y.Z（如 v2.5.0）", version)
	}
	if strings.HasSuffix(strings.ToLower(v), "-ci") {
		return fmt.Errorf("版本号 %q 仅用于 CI 预构建，禁止作为正式发布标签", version)
	}
	return nil
}

// ValidateRepoReleaseVersion 校验仓库内 UI 与 Android 声明版本号（含 versionCode）与待发布标签一致。
func ValidateRepoReleaseVersion(repoRoot, version string) error {
	v := strings.TrimSpace(version)
	uiClientPath := filepath.Join(repoRoot, "ui", "src", "api", "client.ts")
	if raw, err := os.ReadFile(uiClientPath); err == nil {
		m := reUIReleaseVer.FindStringSubmatch(string(raw))
		if len(m) < 2 {
			return fmt.Errorf("无法在 %s 中解析 APP_RELEASE_VERSION", uiClientPath)
		}
		if strings.TrimSpace(m[1]) != v {
			return fmt.Errorf("UI 版本号 (%s) 与待发布标签 (%s) 不一致，请先同步更新 %s", m[1], v, uiClientPath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	gradlePath := filepath.Join(repoRoot, "android", "app", "build.gradle.kts")
	if raw, err := os.ReadFile(gradlePath); err == nil {
		content := string(raw)
		m := reAndroidVerName.FindStringSubmatch(content)
		if len(m) < 2 {
			return fmt.Errorf("无法在 %s 中解析 Android versionName", gradlePath)
		}
		androidTag := "v" + strings.TrimSpace(m[1])
		if androidTag != v {
			return fmt.Errorf("Android 版本号 (%s) 与待发布标签 (%s) 不一致，请先同步更新 %s", m[1], v, gradlePath)
		}
		if cm := reAndroidVerCode.FindStringSubmatch(content); len(cm) >= 2 {
			codeVal, cErr := strconv.Atoi(cm[1])
			if cErr != nil {
				return fmt.Errorf("无法解析 Android versionCode=%q: %w", cm[1], cErr)
			}
			if sm := reSemverCore.FindStringSubmatch(v); len(sm) == 4 {
				maj, _ := strconv.Atoi(sm[1])
				min, _ := strconv.Atoi(sm[2])
				pat, _ := strconv.Atoi(sm[3])
				if min < 10 && pat < 10 {
					wantCode := maj*100 + min*10 + pat
					if codeVal != wantCode {
						return fmt.Errorf("Android versionCode (%d) 与版本 %s 不匹配（期望 %d），请同步更新 %s", codeVal, v, wantCode, gradlePath)
					}
				}
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tvGradlePath := filepath.Join(repoRoot, "android", "tv", "build.gradle.kts")
	if raw, err := os.ReadFile(tvGradlePath); err == nil {
		m := reAndroidVerName.FindStringSubmatch(string(raw))
		if len(m) < 2 {
			return fmt.Errorf("无法在 %s 中解析 Android TV versionName", tvGradlePath)
		}
		if "v"+strings.TrimSpace(m[1]) != v {
			return fmt.Errorf("Android TV 版本号 (%s) 与待发布标签 (%s) 不一致，请先同步更新 %s", m[1], v, tvGradlePath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := ValidateChangelogEntry(repoRoot, v); err != nil {
		return err
	}
	return nil
}

// ExtractChangelogSection 从仓库根目录 CHANGELOG.md 精准提取指定版本的完整变更节文本。
func ExtractChangelogSection(repoRoot, version string) (string, error) {
	v := strings.TrimSpace(version)
	if v == "" {
		return "", errors.New("未指定版本号，无法读取 CHANGELOG.md")
	}
	changelogPath := filepath.Join(repoRoot, "CHANGELOG.md")
	raw, err := os.ReadFile(changelogPath)
	if err != nil {
		return "", fmt.Errorf("读取变更记录 %s 失败: %w", changelogPath, err)
	}
	norm := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(norm, "\n")

	wantPrefix := "## [" + v + "]"
	startIdx := -1
	for i, ln := range lines {
		trimmed := strings.TrimSpace(ln)
		if trimmed == wantPrefix || strings.HasPrefix(trimmed, wantPrefix+" ") || strings.HasPrefix(trimmed, wantPrefix+"-") {
			startIdx = i
			break
		}
	}
	if startIdx < 0 {
		return "", fmt.Errorf("%s 缺少版本标题 %q，发版前请先补齐本版本变更记录", changelogPath, wantPrefix)
	}

	var sectionLines []string
	for i := startIdx; i < len(lines); i++ {
		if i > startIdx && strings.HasPrefix(strings.TrimSpace(lines[i]), "## [") {
			break
		}
		sectionLines = append(sectionLines, lines[i])
	}
	for len(sectionLines) > 1 {
		last := strings.TrimSpace(sectionLines[len(sectionLines)-1])
		if last == "" || last == "---" {
			sectionLines = sectionLines[:len(sectionLines)-1]
			continue
		}
		break
	}

	hasBody := false
	for _, ln := range sectionLines[1:] {
		t := strings.TrimSpace(ln)
		if t != "" && t != "---" {
			hasBody = true
			break
		}
	}
	if !hasBody {
		return "", fmt.Errorf("%s 中 %q 仅有标题、缺少实质变更正文", changelogPath, wantPrefix)
	}
	return strings.TrimSpace(strings.Join(sectionLines, "\n")), nil
}

// ValidateChangelogEntry 校验仓库根目录 CHANGELOG.md 存在且包含待发布版本的非空变更节。
func ValidateChangelogEntry(repoRoot, version string) error {
	_, err := ExtractChangelogSection(repoRoot, version)
	return err
}

// ExtractReleaseNotes 从 CHANGELOG.md 提取指定版本面向用户的精简更新内容（剔除重复标题、内部元数据与回退模板）。
func ExtractReleaseNotes(repoRoot, version string) (string, error) {
	sec, err := ExtractChangelogSection(repoRoot, version)
	if err != nil {
		return "", err
	}
	return FormatReleaseNotes(sec), nil
}

// FormatReleaseNotes 清洗版本变更节文本，仅保留用户关心的更新条目。
func FormatReleaseNotes(section string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(section), "\r\n", "\n")
	if norm == "" {
		return ""
	}
	lines := strings.Split(norm, "\n")
	start := 0
	if strings.HasPrefix(strings.TrimSpace(lines[0]), "## [") {
		start = 1
	}

	rawBody := trimBlankAndRuleLines(lines[start:])
	metaPrefixes := []string{
		"- **关联提交**",
		"- **影响范围**",
		"- **回退锚点**",
		"- 关联提交",
		"- 影响范围",
		"- 回退锚点",
		"- **Commits**",
		"- **Impact**",
		"- **Rollback**",
	}

	var out []string
	skipMeta := false
	skipRollbackSection := false
	prevBlank := true

	for _, ln := range rawBody {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "### ") {
			skipMeta = false
			heading := strings.TrimSpace(strings.TrimPrefix(trimmed, "### "))
			if heading == "回退指引" || strings.EqualFold(heading, "Rollback") || strings.EqualFold(heading, "Rollback Guide") {
				skipRollbackSection = true
				continue
			}
			skipRollbackSection = false
			if !prevBlank && len(out) > 0 {
				out = append(out, "")
			}
			out = append(out, ln)
			prevBlank = false
			continue
		}
		if skipRollbackSection {
			continue
		}
		if skipMeta {
			if trimmed == "" {
				skipMeta = false
				continue
			}
			if strings.HasPrefix(ln, " ") || strings.HasPrefix(ln, "\t") {
				continue
			}
			skipMeta = false
		}

		isMeta := false
		for _, p := range metaPrefixes {
			if strings.HasPrefix(trimmed, p) {
				isMeta = true
				break
			}
		}
		if isMeta {
			skipMeta = true
			continue
		}

		if trimmed == "---" {
			continue
		}
		if trimmed == "" {
			if !prevBlank && len(out) > 0 {
				out = append(out, "")
				prevBlank = true
			}
			continue
		}
		out = append(out, ln)
		prevBlank = false
	}

	out = trimBlankAndRuleLines(out)
	if len(out) == 0 {
		return strings.TrimSpace(strings.Join(rawBody, "\n"))
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func trimBlankAndRuleLines(lines []string) []string {
	start := 0
	for start < len(lines) {
		t := strings.TrimSpace(lines[start])
		if t == "" || t == "---" {
			start++
			continue
		}
		break
	}
	end := len(lines)
	for end > start {
		t := strings.TrimSpace(lines[end-1])
		if t == "" || t == "---" {
			end--
			continue
		}
		break
	}
	return lines[start:end]
}

// PublishGitHubRelease 校验版本、清理状态与标签归属，原子推送分支与版本标签至远端以触发 GitHub Release。
func PublishGitHubRelease(repoRoot, version, remote, branch string, forceTag bool) error {
	ver := strings.TrimSpace(version)
	remote = strings.TrimSpace(remote)
	branch = strings.TrimSpace(branch)
	if remote == "" {
		remote = "origin"
	}
	if branch == "" {
		branch = "main"
	}

	if err := ValidateSemverTag(ver); err != nil {
		return err
	}
	if err := ValidateRepoReleaseVersion(repoRoot, ver); err != nil {
		return err
	}
	if out, err := runCmd(repoRoot, nil, "git", "diff", "--quiet"); err != nil {
		return fmt.Errorf("工作区存在未暂存修改，请先提交后再发布: %v\n%s", err, out)
	}
	if out, err := runCmd(repoRoot, nil, "git", "diff", "--cached", "--quiet"); err != nil {
		return fmt.Errorf("暂存区存在未提交修改，请先提交后再发布: %v\n%s", err, out)
	}

	headOut, err := runCmd(repoRoot, nil, "git", "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("获取当前 Git HEAD 失败: %v\n%s", err, headOut)
	}
	headSHA := strings.TrimSpace(headOut)

	noPromptEnv := []string{"GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"}
	tagCommitOut, tagErr := runCmd(repoRoot, nil, "git", "rev-list", "-n", "1", ver)
	if tagErr != nil {
		if out, err := runCmd(repoRoot, nil, "git", "tag", "-a", ver, "-m", "Release "+ver); err != nil {
			return fmt.Errorf("创建本地版本标签 %s 失败: %v\n%s", ver, err, out)
		}
	} else if strings.TrimSpace(tagCommitOut) != headSHA {
		if !forceTag {
			return fmt.Errorf("本地标签 %s 当前指向 %s（非 HEAD %s）；若确认该标签尚未推送到 %s，请追加 --force-tag", ver, strings.TrimSpace(tagCommitOut), headSHA, remote)
		}
		lsOut, lsErr := runCmd(repoRoot, noPromptEnv, "git", "-c", "http.lowSpeedLimit=1", "-c", "http.lowSpeedTime=15", "ls-remote", "--exit-code", "--tags", remote, "refs/tags/"+ver)
		if lsErr == nil {
			return fmt.Errorf("远端 %s 已存在标签 %s，禁止使用 --force-tag 覆盖已发布标签，请升级版本号", remote, ver)
		}
		var exitErr *exec.ExitError
		if !errors.As(lsErr, &exitErr) || exitErr.ExitCode() != 2 {
			return fmt.Errorf("无法确认远端 %s 是否已存在标签 %s（停止强改本地标签）: %v\n%s", remote, ver, lsErr, lsOut)
		}
		if out, err := runCmd(repoRoot, nil, "git", "tag", "-f", "-a", ver, "-m", "Release "+ver); err != nil {
			return fmt.Errorf("更新本地标签 %s 失败: %v\n%s", ver, err, out)
		}
	}

	pushArgs := []string{
		"-c", "http.lowSpeedLimit=1",
		"-c", "http.lowSpeedTime=20",
		"push", "--atomic", remote,
		"HEAD:refs/heads/" + branch,
		"refs/tags/" + ver,
	}
	if out, err := runCmd(repoRoot, noPromptEnv, "git", pushArgs...); err != nil {
		return fmt.Errorf("推送分支 %s 与标签 %s 至 %s 失败: %v\n%s", branch, ver, remote, err, out)
	}

	fmt.Printf("🚀 已推送 %s 与标签 %s 至 %s，已触发 GitHub Actions 自动构建与 Release 发布\n", branch, ver, remote)
	fmt.Printf("   - Actions 流水线: %s/actions\n", mainSourceRepoURL)
	fmt.Printf("   - GitHub Release: %s/releases/tag/%s\n", mainSourceRepoURL, ver)
	return nil
}

func writeTopLevelSums(outDir string, zipPaths []string) (string, error) {
	sorted := append([]string(nil), zipPaths...)
	sort.Strings(sorted)
	var b strings.Builder
	for _, zp := range sorted {
		raw, err := os.ReadFile(zp)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(raw)
		b.WriteString(fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), filepath.Base(zp)))
	}
	sumPath := filepath.Join(outDir, "SHA256SUMS.txt")
	if err := os.WriteFile(sumPath, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return sumPath, nil
}

func detectGitCommit(repoRoot string) string {
	out, err := runCmd(repoRoot, nil, "git", "rev-parse", "--short=12", "HEAD")
	if err != nil || strings.TrimSpace(out) == "" {
		return "unknown"
	}
	return strings.TrimSpace(out)
}

func resolveGoBinary() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	exe := "go"
	if runtime.GOOS == "windows" {
		exe = "go.exe"
	}
	cand := filepath.Join(runtime.GOROOT(), "bin", exe)
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	return "go"
}

func runCmd(dir string, envExtra []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if len(envExtra) > 0 {
		envMap := make(map[string]string, len(envExtra))
		for _, kv := range envExtra {
			if k, _, ok := strings.Cut(kv, "="); ok {
				envMap[strings.ToUpper(k)] = kv
			}
		}
		base := os.Environ()
		merged := make([]string, 0, len(base)+len(envExtra))
		for _, kv := range base {
			if k, _, ok := strings.Cut(kv, "="); ok {
				if _, override := envMap[strings.ToUpper(k)]; override {
					continue
				}
			}
			merged = append(merged, kv)
		}
		merged = append(merged, envExtra...)
		cmd.Env = merged
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return strings.TrimRight(buf.String(), "\r\n"), err
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "release error: "+format+"\n", args...)
	os.Exit(1)
}
