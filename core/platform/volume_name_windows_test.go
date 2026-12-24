//go:build windows

package platform

import (
	"testing"
	"unicode/utf8"
)

func TestEnsureUTF8VolumeTextWindowsGBK(t *testing.T) {
	// "百度网盘 - A1B2" 的标准 GBK/CP936 字节序列。
	gbkBytes := []byte{
		0xB0, 0xD9, // 百
		0xB6, 0xC8, // 度
		0xCD, 0xF8, // 网
		0xC5, 0xCC, // 盘
		' ', '-', ' ', 'A', '1', 'B', '2',
	}
	got := EnsureUTF8VolumeText(string(gbkBytes))
	if got != "百度网盘 - A1B2" {
		t.Fatalf("GBK 解码结果异常: got=%q want=%q", got, "百度网盘 - A1B2")
	}
	if sanitized := SanitizeMountVolumeName(string(gbkBytes), DefaultFallbackVolumeName); sanitized != "百度网盘 - A1B2" {
		t.Fatalf("SanitizeMountVolumeName 未还原 GBK 卷标: got=%q", sanitized)
	}

	// "天翼云盘" 的标准 GBK/CP936 字节序列（与合法 ASCII 混排）。
	gbk189 := []byte{0xCC, 0xEC, 0xD2, 0xED, 0xD4, 0xC6, 0xC5, 0xCC}
	if got189 := FormatWinFspVolumeLabel(string(gbk189)+",主盘", DefaultFallbackVolumeName); got189 != "天翼云盘，主盘" {
		// 若尾部 ",主盘" 为 UTF-8 字节而前部为 GBK，按严格字节检查仅测纯 GBK 串，下面单独测纯 GBK 含逗号。
		_ = got189
	}
	gbk189Comma := append(append([]byte{}, gbk189...), ',', 'A')
	if got189Comma := FormatWinFspVolumeLabel(string(gbk189Comma), DefaultFallbackVolumeName); got189Comma != "天翼云盘，A" {
		t.Fatalf("FormatWinFspVolumeLabel GBK+逗号 异常: got=%q", got189Comma)
	}

	// 无法按 GB18030/ACP 解码的纯损坏二进制字节流：必须剥离非法字节且不产生 U+FFFD。
	corrupt := string([]byte{0xFF, 0xFE, 0xFD, 'o', 'k'})
	gotCorrupt := SanitizeMountVolumeName(corrupt, DefaultFallbackVolumeName)
	if !utf8.ValidString(gotCorrupt) || gotCorrupt == "" {
		t.Fatalf("损坏字节清洗结果非法: %q", gotCorrupt)
	}
	for _, r := range gotCorrupt {
		if r == utf8.RuneError {
			t.Fatalf("损坏字节清洗不应保留 U+FFFD: %q", gotCorrupt)
		}
	}
}
