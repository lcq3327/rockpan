package main

import (
	"path/filepath"
	"strings"
)

const defaultWebView2Args = "--disable-background-timer-throttling"

// resolveWebView2Env 治理 WebView2 用户数据目录与默认浏览器参数：
// 优先尊重用户已设置的环境变量，否则隔离至 <dataDir>/webview2 并禁用后台定时器节流。
func resolveWebView2Env(dataDir, existingUserDataDir, existingArgs string) (userDataDir, additionalArgs string) {
	userDataDir = strings.TrimSpace(existingUserDataDir)
	if userDataDir == "" && strings.TrimSpace(dataDir) != "" {
		userDataDir = filepath.Join(strings.TrimSpace(dataDir), "webview2")
	}
	additionalArgs = strings.TrimSpace(existingArgs)
	if additionalArgs == "" {
		additionalArgs = defaultWebView2Args
	}
	return userDataDir, additionalArgs
}
