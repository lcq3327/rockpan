package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanSecurityContent(t *testing.T) {
	badCode := `package demo
import "crypto/tls"
var apiToken = "abcdefghijklmnop123456"
var cfg = &tls.Config{InsecureSkipVerify: true}
var addr = "0.0.0.0:8730"
`
	hits := scanSecurityContent("core/gw/server.go", badCode, true)
	if len(hits) != 3 {
		t.Fatalf("期望命中 3 条安全违规，实际命中 %d 条: %v", len(hits), hits)
	}

	patDoc := " leaked " + "ghp" + "_1234567890abcdefghijklmnop "
	patHits := scanSecurityContent("docs/note.md", patDoc, false)
	if len(patHits) != 1 {
		t.Fatalf("期望文档中检测出 1 条 GitHub PAT，实际 %d 条: %v", len(patHits), patHits)
	}

	cleanCode := `package demo
// password = "this_is_a_comment_example_not_code"
var shortKey = "empty"
var loopAddr = "127.0.0.1:8730"
`
	cleanHits := scanSecurityContent("core/gw/server.go", cleanCode, true)
	if len(cleanHits) != 0 {
		t.Fatalf("合法代码不应误报，实际命中: %v", cleanHits)
	}
}

func TestScanUITokensContent(t *testing.T) {
	badVue := `<template><div class="box">Hi</div></template>
<style scoped>
.box {
  background: var(--color-bg);
  color: #007AFF;
  border-color: rgba(0, 0, 0, 0.1);
  font-size: 14px;
}
</style>`
	hits := scanUITokensContent("ui/src/components/Box.vue", badVue)
	if len(hits) != 3 {
		t.Fatalf("期望抓出 #007AFF、rgba()、14px 共 3 处违规，实际 %d 处: %v", len(hits), hits)
	}

	goodVue := `<style scoped>
.box {
  background: var(--bg-base);
  color: var(--label-primary);
  font-size: var(--text-body);
}
</style>`
	if got := scanUITokensContent("ui/src/components/Box.vue", goodVue); len(got) != 0 {
		t.Fatalf("纯 tokens 样式不应误报，实际: %v", got)
	}

	tokensFile := `:root { --bg-base: #FFFFFF; --shadow: rgba(0,0,0,0.08); }`
	if got := scanUITokensContent("ui/src/styles/tokens.css", tokensFile); len(got) != 0 {
		t.Fatalf("tokens.css 自身定义色值不应报错，实际: %v", got)
	}
}

func TestWhitelistMatching(t *testing.T) {
	wl := parseCSVPaths(`go.mod, .agents/skills/verify/SKILL.md, tools\verify, docs/cards/S1-01.md, core/vault/**`)
	// 首行为未暂存修改（以空格开头 " M "），确保不因 TrimSpace 吞掉首字符导致路径截断。
	porcelain := " M .agents/skills/verify/SKILL.md\n M docs/cards/S1-01.md\n?? go.mod\n?? tools/verify/main.go\n?? core/vault/kdf.go"
	changed := parsePorcelainPaths(porcelain)
	if out := findOutsideWhitelist(changed, wl); len(out) != 0 {
		t.Fatalf("白名单内文件不应报越界，实际: %v", out)
	}

	changedWithExtra := append(changed, "core/store/db.go")
	out := findOutsideWhitelist(changedWithExtra, wl)
	if len(out) != 1 || out[0] != "core/store/db.go" {
		t.Fatalf("期望精准识别越界文件 core/store/db.go，实际: %v", out)
	}
}

func TestHasPackageScriptAndSkipA11y(t *testing.T) {
	tmp := t.TempDir()
	resNoUI := runUIA11yCheck(6, tmp, false)
	if resNoUI.Status != statusSkip {
		t.Fatalf("缺少 package.json 时应跳过，实际=%s", resNoUI.Status)
	}

	uiDir := filepath.Join(tmp, "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	pkgNoScript := filepath.Join(uiDir, "package.json")
	if err := os.WriteFile(pkgNoScript, []byte(`{"name":"demo","scripts":{"build":"vite build"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, err := hasPackageScript(pkgNoScript, "test:a11y")
	if err != nil || ok {
		t.Fatalf("未定义 test:a11y 时应返回 false，ok=%v err=%v", ok, err)
	}
	if r := runUIA11yCheck(6, tmp, false); r.Status != statusSkip {
		t.Fatalf("未配置 test:a11y 脚本时应跳过，实际=%s", r.Status)
	}

	if err := os.WriteFile(pkgNoScript, []byte(`{"name":"demo","scripts":{"test:a11y":"node ./scripts/a11y-check.mjs"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, err = hasPackageScript(pkgNoScript, "test:a11y")
	if err != nil || !ok {
		t.Fatalf("定义 test:a11y 后应返回 true，ok=%v err=%v", ok, err)
	}
	if r := runUIA11yCheck(6, tmp, true); r.Status != statusSkip {
		t.Fatalf("显式 skip=true 时应跳过，实际=%s", r.Status)
	}
}
