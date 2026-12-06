// Package uiassets 将 Vite 构建产出的 ui/dist 静态资源内嵌进单文件桌面可执行程序。
package uiassets

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var rawDist embed.FS

// DistFS 返回剥离顶层 dist/ 目录前缀后的只读静态文件系统。
func DistFS() (fs.FS, error) {
	return fs.Sub(rawDist, "dist")
}
