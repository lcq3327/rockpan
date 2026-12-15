// Package main 实现 RockPan 跨平台验收门禁（替代原 bash 版 /verify），仅依赖 Go 标准库。
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

type checkStatus string

const (
	statusPass checkStatus = "✅ PASS"
	statusFail checkStatus = "❌ FAIL"
	statusSkip checkStatus = "⏭️ SKIP"
)

type checkResult struct {
	Index  int
	Name   string
	Status checkStatus
	Note   string
	Detail string
}

type options struct {
	Root                   string
	Whitelist              []string
	AllowThirdPartyPointer bool
	SkipUI                 bool
	SkipA11y               bool
}

var (
	// 匹配疑似硬编码凭据赋值（支持 camelCase/snake_case 标识符，长度 >= 12 的非空白字面量），测试文件在扫描入口排除。
	reHardcodedSecret = regexp.MustCompile(`(?i)\b[A-Za-z0-9_]*(token|cookie|password|secret|api_key)[A-Za-z0-9_]*\s*[:=]\s*"[^"\s$]{12,}"`)
	// 匹配常见 GitHub Personal Access Token 前缀（拆分构造避免源码自命中）。
	reGitHubPAT = regexp.MustCompile(`\b(` + "ghp" + `_[A-Za-z0-9]{20,}|` + "github_pat" + `_[A-Za-z0-9_]{20,})\b`)
	// 匹配跳过 TLS 证书校验的危险配置。
	reInsecureTLS = regexp.MustCompile(`InsecureSkipVerify\s*:\s*true`)
	// 匹配核心服务监听全网卡 0.0.0.0。
	reListenAll = regexp.MustCompile(`"` + `0\.0\.0\.0` + `(?::\d+)?"`)

	// UI 字面颜色与字面 px 字号扫描（排除 tokens.css）。
	reLiteralColor    = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\brgba?\s*\(`)
	reLiteralFontSize = regexp.MustCompile(`font-size\s*:\s*[0-9]+(?:\.[0-9]+)?px\b`)
)

func main() {
	var (
		rootFlag      = flag.String("root", ".", "仓库根目录路径")
		whitelistFlag = flag.String("whitelist", "", "逗号分隔的允许改动文件或目录前缀列表")
		allowTPFlag   = flag.Bool("allow-third-party-pointer", false, "是否允许推进 third_party/openlist submodule 指针（仅限上游同步卡）")
		skipUIFlag    = flag.Bool("skip-ui", false, "跳过 ui 目录下的 pnpm build 与无障碍门禁")
		skipA11yFlag  = flag.Bool("skip-a11y", false, "跳过 ui 目录下的无障碍对比度门禁 (test:a11y)")
	)
	flag.Parse()

	absRoot, err := filepath.Abs(*rootFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法解析仓库根目录: %v\n", err)
		os.Exit(2)
	}

	opts := options{
		Root:                   absRoot,
		Whitelist:              parseCSVPaths(*whitelistFlag),
		AllowThirdPartyPointer: *allowTPFlag,
		SkipUI:                 *skipUIFlag,
		SkipA11y:               *skipA11yFlag,
	}

	goBin := resolveGoBinary()
	results := []checkResult{
		runBuildAndVet(1, opts.Root, goBin),
		runUnitTests(2, opts.Root, goBin),
		runUpstreamBoundary(3, opts.Root, opts.AllowThirdPartyPointer),
		runSecurityScan(4, opts.Root),
		runUIChecks(5, opts.Root, opts.SkipUI),
		runUIA11yCheck(6, opts.Root, opts.SkipUI || opts.SkipA11y),
		runWhitelistGate(7, opts.Root, opts.Whitelist),
	}

	printReport(results)

	for _, r := range results {
		if r.Status == statusFail {
			os.Exit(1)
		}
	}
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

func parseCSVPaths(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		clean := normalizeRelPath(p)
		if clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func normalizeRelPath(p string) string {
	s := strings.TrimSpace(p)
	s = strings.ReplaceAll(s, "\\", "/")
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimSuffix(s, "/")
	return s
}

func runCmd(dir string, envExtra []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	if len(envExtra) > 0 {
		cmd.Env = append(os.Environ(), envExtra...)
	}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return strings.TrimRight(buf.String(), "\r\n"), err
}

// 1. 编译与静态检查
func runBuildAndVet(idx int, root, goBin string) checkResult {
	if out, err := runCmd(root, nil, goBin, "build", "./..."); err != nil {
		return checkResult{idx, "go build & go vet", statusFail, "go build 失败", out}
	}
	if out, err := runCmd(root, nil, goBin, "vet", "./..."); err != nil {
		return checkResult{idx, "go build & go vet", statusFail, "go vet 失败", out}
	}
	return checkResult{idx, "go build & go vet", statusPass, "0 error", ""}
}

// 2. 单元测试（含 tools/... 与 core/...）
func runUnitTests(idx int, root, goBin string) checkResult {
	var targets []string
	if hasGoFiles(filepath.Join(root, "tools")) {
		targets = append(targets, "./tools/...")
	}
	hasCore := hasGoFiles(filepath.Join(root, "core"))
	if hasCore {
		targets = append(targets, "./core/...")
	}
	if len(targets) == 0 {
		return checkResult{idx, "go test", statusSkip, "尚无待测 Go 包", ""}
	}

	_, gccErr := exec.LookPath("gcc")
	useRace := gccErr == nil
	args := []string{"test"}
	var envExtra []string
	if useRace {
		args = append(args, "-race")
		envExtra = append(envExtra, "CGO_ENABLED=1")
	}
	args = append(args, "-count=1")
	args = append(args, targets...)

	out, err := runCmd(root, envExtra, goBin, args...)
	if err != nil {
		return checkResult{idx, "go test", statusFail, "存在失败用例", out}
	}
	note := fmt.Sprintf("通过 (%s)", strings.Join(targets, ", "))
	if !useRace {
		note += "；未检测到 gcc，已降级无 -race 执行"
	} else {
		note += " [-race]"
	}
	if !hasCore {
		note += "（core/ 尚未创建）"
	}
	return checkResult{idx, "go test", statusPass, note, ""}
}

func hasGoFiles(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".go") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// 3. 上游只读边界
func runUpstreamBoundary(idx int, root string, allowPointer bool) checkResult {
	tpDir := filepath.Join(root, "third_party", "openlist")
	if _, err := os.Stat(tpDir); os.IsNotExist(err) {
		return checkResult{idx, "上游边界 (third_party)", statusSkip, "third_party/openlist 不存在", ""}
	}
	innerOut, err := runCmd(tpDir, nil, "git", "-c", "core.quotepath=false", "status", "--porcelain")
	if err != nil {
		return checkResult{idx, "上游边界 (third_party)", statusFail, "无法读取 submodule git 状态", innerOut}
	}
	if innerOut != "" {
		return checkResult{idx, "上游边界 (third_party)", statusFail, "third_party/openlist 工作区存在未提交改动", innerOut}
	}

	outerOut, err := runCmd(root, nil, "git", "-c", "core.quotepath=false", "status", "--porcelain", "third_party/openlist")
	if err != nil {
		return checkResult{idx, "上游边界 (third_party)", statusFail, "无法检查主仓 gitlink 状态", outerOut}
	}
	if outerOut != "" && !allowPointer {
		return checkResult{idx, "上游边界 (third_party)", statusFail, "third_party/openlist 指针变更（非同步卡禁止修改）", outerOut}
	}
	if outerOut != "" && allowPointer {
		return checkResult{idx, "上游边界 (third_party)", statusPass, "submodule 工作区干净（已允许推进指针）", ""}
	}
	return checkResult{idx, "上游边界 (third_party)", statusPass, "无改动", ""}
}

// 4. 凭据泄漏与危险配置扫描
func runSecurityScan(idx int, root string) checkResult {
	findings, err := scanSecurityInDir(root)
	if err != nil {
		return checkResult{idx, "凭据与安全扫描", statusFail, "扫描出错", err.Error()}
	}
	if len(findings) > 0 {
		return checkResult{
			idx,
			"凭据与安全扫描",
			statusFail,
			fmt.Sprintf("命中 %d 处风险", len(findings)),
			strings.Join(findings, "\n"),
		}
	}
	return checkResult{idx, "凭据与安全扫描", statusPass, "0 命中（凭据/PAT/TLS/0.0.0.0）", ""}
}

func scanSecurityInDir(root string) ([]string, error) {
	var findings []string
	skipDirs := map[string]bool{
		".git":         true,
		"third_party":  true,
		"node_modules": true,
		"dist":         true,
		"build":        true,
		"patches":      true,
		"testdata":     true,
		"vendor":       true,
	}

	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		relSlash := normalizeRelPath(rel)
		if strings.HasSuffix(relSlash, "_test.go") {
			return nil
		}

		ext := strings.ToLower(filepath.Ext(d.Name()))
		isCode := ext == ".go" || ext == ".ts" || ext == ".vue" || ext == ".js"
		isText := isCode || ext == ".md" || ext == ".json" || ext == ".yaml" || ext == ".yml" || ext == ".ps1" || ext == ".sh"
		if !isText {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		findings = append(findings, scanSecurityContent(relSlash, string(data), isCode)...)
		return nil
	})
	return findings, err
}

func scanSecurityContent(relSlash, content string, isCode bool) []string {
	var hits []string
	isCoreOrCmdGo := strings.HasSuffix(relSlash, ".go") &&
		(strings.HasPrefix(relSlash, "core/") || strings.HasPrefix(relSlash, "cmd/"))

	lines := strings.Split(content, "\n")
	for i, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		lineNo := i + 1

		if reGitHubPAT.MatchString(line) {
			hits = append(hits, fmt.Sprintf("%s:%d [GitHub-PAT] 疑似明文 GitHub Token", relSlash, lineNo))
		}
		if !isCode {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		if reHardcodedSecret.MatchString(line) {
			hits = append(hits, fmt.Sprintf("%s:%d [Hardcoded-Secret] %s", relSlash, lineNo, trimmed))
		}
		if strings.HasSuffix(relSlash, ".go") && reInsecureTLS.MatchString(line) {
			hits = append(hits, fmt.Sprintf("%s:%d [InsecureSkipVerify] %s", relSlash, lineNo, trimmed))
		}
		if isCoreOrCmdGo && reListenAll.MatchString(line) {
			hits = append(hits, fmt.Sprintf("%s:%d [Listen-0.0.0.0] %s", relSlash, lineNo, trimmed))
		}
	}
	return hits
}

// 5. 前端构建与 UI 令牌规范扫描
func runUIChecks(idx int, root string, skipBuild bool) checkResult {
	uiDir := filepath.Join(root, "ui")
	if _, err := os.Stat(uiDir); os.IsNotExist(err) {
		return checkResult{idx, "前端构建与 UI 规范", statusSkip, "ui/ 尚未创建", ""}
	}

	uiSrc := filepath.Join(uiDir, "src")
	var violations []string
	if _, err := os.Stat(uiSrc); err == nil {
		_ = filepath.WalkDir(uiSrc, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if ext != ".vue" && ext != ".css" {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			relSlash := normalizeRelPath(rel)
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			violations = append(violations, scanUITokensContent(relSlash, string(data))...)
			return nil
		})
	}
	if len(violations) > 0 {
		return checkResult{
			idx,
			"前端构建与 UI 规范",
			statusFail,
			fmt.Sprintf("命中 %d 处绕过 tokens 的字面样式", len(violations)),
			strings.Join(violations, "\n"),
		}
	}

	pkgJSON := filepath.Join(uiDir, "package.json")
	if _, err := os.Stat(pkgJSON); err == nil && !skipBuild {
		pnpmBin := resolvePnpmBinary()
		if out, err := runCmd(uiDir, nil, pnpmBin, "build"); err != nil {
			return checkResult{idx, "前端构建与 UI 规范", statusFail, "pnpm build 失败", out}
		}
		return checkResult{idx, "前端构建与 UI 规范", statusPass, "pnpm build 通过，0 字面色值/字号", ""}
	}
	return checkResult{idx, "前端构建与 UI 规范", statusPass, "0 字面色值/字号（跳过 pnpm build）", ""}
}

func resolvePnpmBinary() string {
	if runtime.GOOS == "windows" {
		if p, err := exec.LookPath("pnpm.cmd"); err == nil {
			return p
		}
	}
	return "pnpm"
}

func hasPackageScript(pkgPath, scriptName string) (bool, error) {
	raw, err := os.ReadFile(pkgPath)
	if err != nil {
		return false, err
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return false, err
	}
	_, ok := pkg.Scripts[scriptName]
	return ok, nil
}

// 6. 无障碍对比度与 ARIA 自动化门禁 (axe-core)
func runUIA11yCheck(idx int, root string, skip bool) checkResult {
	uiDir := filepath.Join(root, "ui")
	pkgJSON := filepath.Join(uiDir, "package.json")
	if _, err := os.Stat(pkgJSON); os.IsNotExist(err) {
		return checkResult{idx, "无障碍对比度门禁", statusSkip, "ui/package.json 不存在", ""}
	}
	hasScript, err := hasPackageScript(pkgJSON, "test:a11y")
	if err != nil {
		return checkResult{idx, "无障碍对比度门禁", statusFail, "解析 package.json 失败", err.Error()}
	}
	if !hasScript {
		return checkResult{idx, "无障碍对比度门禁", statusSkip, "未配置 test:a11y 脚本", ""}
	}
	if skip {
		return checkResult{idx, "无障碍对比度门禁", statusSkip, "已跳过无障碍对比度检查", ""}
	}

	pnpmBin := resolvePnpmBinary()
	if out, err := runCmd(uiDir, nil, pnpmBin, "run", "test:a11y"); err != nil {
		return checkResult{idx, "无障碍对比度门禁", statusFail, "test:a11y 存在对比度/ARIA 违例或执行失败", out}
	}
	return checkResult{idx, "无障碍对比度门禁", statusPass, "Light/Dark 对比度与 ARIA 校验 0 serious/critical 违例", ""}
}

func scanUITokensContent(relSlash, content string) []string {
	base := filepath.Base(relSlash)
	if base == "tokens.css" {
		return nil
	}
	var hits []string
	lines := strings.Split(content, "\n")
	for i, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			continue
		}
		lineNo := i + 1
		if reLiteralColor.MatchString(line) {
			hits = append(hits, fmt.Sprintf("%s:%d [Literal-Color] %s", relSlash, lineNo, trimmed))
		}
		if reLiteralFontSize.MatchString(line) {
			hits = append(hits, fmt.Sprintf("%s:%d [Literal-FontSize] %s", relSlash, lineNo, trimmed))
		}
	}
	return hits
}

// 6. 白名单守门
func runWhitelistGate(idx int, root string, whitelist []string) checkResult {
	out, err := runCmd(root, nil, "git", "-c", "core.quotepath=false", "status", "--porcelain", "-uall")
	if err != nil {
		return checkResult{idx, "白名单守门", statusFail, "git status 执行失败", out}
	}
	changed := parsePorcelainPaths(out)
	if len(whitelist) == 0 {
		return checkResult{idx, "白名单守门", statusPass, fmt.Sprintf("未指定 --whitelist（当前改动 %d 个文件）", len(changed)), ""}
	}
	outside := findOutsideWhitelist(changed, whitelist)
	if len(outside) > 0 {
		return checkResult{
			idx,
			"白名单守门",
			statusFail,
			fmt.Sprintf("%d 个文件越出白名单", len(outside)),
			"越界文件:\n  - " + strings.Join(outside, "\n  - "),
		}
	}
	return checkResult{idx, "白名单守门", statusPass, fmt.Sprintf("%d 个改动文件全部在白名单内", len(changed)), ""}
}

func parsePorcelainPaths(porcelain string) []string {
	if strings.TrimSpace(porcelain) == "" {
		return nil
	}
	var paths []string
	for _, raw := range strings.Split(porcelain, "\n") {
		line := strings.TrimRight(raw, "\r")
		if len(line) < 4 {
			continue
		}
		pathPart := strings.TrimSpace(line[3:])
		if idx := strings.Index(pathPart, " -> "); idx >= 0 {
			pathPart = pathPart[idx+4:]
		}
		pathPart = strings.Trim(pathPart, `"`)
		clean := normalizeRelPath(pathPart)
		if clean != "" {
			paths = append(paths, clean)
		}
	}
	return paths
}

func findOutsideWhitelist(changed, whitelist []string) []string {
	var outside []string
	for _, f := range changed {
		if !matchesWhitelist(f, whitelist) {
			outside = append(outside, f)
		}
	}
	return outside
}

func matchesWhitelist(fileRel string, whitelist []string) bool {
	f := normalizeRelPath(fileRel)
	for _, w := range whitelist {
		normW := strings.TrimSuffix(normalizeRelPath(w), "/**")
		normW = strings.TrimSuffix(normW, "/*")
		if f == normW || strings.HasPrefix(f, normW+"/") {
			return true
		}
	}
	return false
}

func printReport(results []checkResult) {
	fmt.Println("| # | 检查项 | 结果 | 备注 |")
	fmt.Println("|---|---|---|---|")
	for _, r := range results {
		fmt.Printf("| %d | %s | %s | %s |\n", r.Index, r.Name, r.Status, r.Note)
	}
	for _, r := range results {
		if r.Detail != "" {
			fmt.Printf("\n### [%d] %s 详情\n```text\n%s\n```\n", r.Index, r.Name, r.Detail)
		}
	}
}
