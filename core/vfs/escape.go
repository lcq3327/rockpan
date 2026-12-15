// Package vfs 实现虚拟文件系统挂载路由、目录 TTL 缓存、Windows 非法文件名无损转义与本地临时文件写入暂存。
package vfs

import (
	"strings"
)

// 采用“全角替代符 + U+2060 WORD JOINER”组合实现 Windows 非法字符双向无损映射：
// 1. 视觉上在资源管理器中显示为自然的全角标点，不出现乱码或方框；
// 2. 原本就包含普通中文全角标点（无 U+2060 尾标）的文件名不会被反向误转成半角非法字符；
// 3. 末尾空格与末尾句点经替换后不再以 0x20 / 0x2E 结尾，彻底避免 Win32 / WebClient 静默截断文件名。
const escapeMarker = "\u2060"

var illegalCharPairs = [][2]string{
	{":", "：" + escapeMarker},
	{"*", "＊" + escapeMarker},
	{"?", "？" + escapeMarker},
	{"\"", "＂" + escapeMarker},
	{"<", "＜" + escapeMarker},
	{">", "＞" + escapeMarker},
	{"|", "｜" + escapeMarker},
}

const (
	trailingSpaceEscaped = "\u00A0" + escapeMarker
	trailingDotEscaped   = "．" + escapeMarker
)

// ToWindowsName 将云端原始文件名无损编码为 Windows 文件系统合法名称。
func ToWindowsName(cloudName string) string {
	if cloudName == "" || cloudName == "." || cloudName == ".." {
		return cloudName
	}
	s := cloudName
	for _, pair := range illegalCharPairs {
		s = strings.ReplaceAll(s, pair[0], pair[1])
	}
	if strings.HasSuffix(s, " ") {
		s = s[:len(s)-1] + trailingSpaceEscaped
	} else if strings.HasSuffix(s, ".") {
		s = s[:len(s)-1] + trailingDotEscaped
	}
	return s
}

// FromWindowsName 将 Windows 侧文件名无损还原为云端原始名称。
func FromWindowsName(winName string) string {
	if winName == "" || winName == "." || winName == ".." {
		return winName
	}
	s := winName
	if strings.HasSuffix(s, trailingSpaceEscaped) {
		s = strings.TrimSuffix(s, trailingSpaceEscaped) + " "
	} else if strings.HasSuffix(s, trailingDotEscaped) {
		s = strings.TrimSuffix(s, trailingDotEscaped) + "."
	}
	for _, pair := range illegalCharPairs {
		s = strings.ReplaceAll(s, pair[1], pair[0])
	}
	return s
}
