// Package version 定义 RockPan 构建版本元数据（由 tools/release 或 CI 通过 -ldflags -X 注入，未注入时自动回退读取 Go BuildInfo VCS 信息）。
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
)

var (
	// Version 语义化版本号（如 v0.3.0），构建时经 -ldflags "-X github.com/lcq3327/rockpan/core/version.Version=..." 注入。
	Version = "dev"
	// Commit 对应源码 Git 短提交哈希。
	Commit = "unknown"
	// BuildTime UTC 构建时间（RFC3339）。
	BuildTime = "unknown"
)

// Info 汇总当前运行二进制的版本与工具链元数据。
type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"build_time"`
	GoVersion string `json:"go_version"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
}

// Current 返回合并了 ldflags 注入值与 Go 内置 VCS 信息后的版本摘要。
func Current() Info {
	ver := strings.TrimSpace(Version)
	if ver == "" {
		ver = "dev"
	}
	commit := strings.TrimSpace(Commit)
	built := strings.TrimSpace(BuildTime)

	if (commit == "" || commit == "unknown" || built == "" || built == "unknown") {
		if bi, ok := debug.ReadBuildInfo(); ok {
			var dirty bool
			for _, s := range bi.Settings {
				switch s.Key {
				case "vcs.revision":
					if (commit == "" || commit == "unknown") && s.Value != "" {
						commit = s.Value
						if len(commit) > 12 {
							commit = commit[:12]
						}
					}
				case "vcs.time":
					if (built == "" || built == "unknown") && s.Value != "" {
						built = s.Value
					}
				case "vcs.modified":
					dirty = s.Value == "true"
				}
			}
			if dirty && commit != "" && commit != "unknown" && !strings.HasSuffix(commit, "-dirty") {
				commit += "-dirty"
			}
		}
	}
	if commit == "" {
		commit = "unknown"
	}
	if built == "" {
		built = "unknown"
	}

	return Info{
		Version:   ver,
		Commit:    commit,
		BuildTime: built,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
	}
}

// String 返回单行可读版本字符串。
func String() string {
	cur := Current()
	return fmt.Sprintf("RockPan %s (commit=%s, built=%s, %s/%s, %s)",
		cur.Version, cur.Commit, cur.BuildTime, cur.OS, cur.Arch, cur.GoVersion)
}
