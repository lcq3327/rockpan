package platform

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/errs"
)

func TestValidateVolumeNameBoundaries(t *testing.T) {
	validCases := []string{
		"天翼云盘 - 0D96",
		"我的工作盘（主）",
		"프로젝트 드라이브",
		"项目盘_📁",
		"  去首尾空格  ",
		"\uFEFF带首部BOM中文盘",
		strings.Repeat("汉", 64),
	}
	for _, tc := range validCases {
		got, err := ValidateVolumeName(tc)
		if err != nil {
			t.Fatalf("ValidateVolumeName(%q) unexpected error: %v", tc, err)
		}
		if got == "" {
			t.Fatalf("ValidateVolumeName(%q) returned empty string", tc)
		}
	}

	invalidCases := []struct {
		name   string
		in     string
		detail string
	}{
		{"empty", "", "empty_label"},
		{"whitespace_only", "   \t\r\n  ", "empty_label"},
		{"too_long_65_runes", strings.Repeat("云", 65), "label_too_long"},
		{"slash", "盘/名", "invalid_label_char"},
		{"backslash", `盘\名`, "invalid_label_char"},
		{"colon", "盘:名", "invalid_label_char"},
		{"asterisk", "盘*名", "invalid_label_char"},
		{"question", "盘?名", "invalid_label_char"},
		{"quote", `盘"名`, "invalid_label_char"},
		{"lt", "盘<名", "invalid_label_char"},
		{"gt", "盘>名", "invalid_label_char"},
		{"pipe", "盘|名", "invalid_label_char"},
		{"control_nul", "盘\x00名", "invalid_label_char"},
		{"zero_width_space", "中文\u200B盘", "invalid_label_char"},
		{"bidi_override", "中文\u202E盘", "invalid_label_char"},
		{"inner_bom", "中文\uFEFF盘", "invalid_label_char"},
		{"replacement_char", "乱码\uFFFD盘", "invalid_label_char"},
		{"invalid_utf8_bytes", string([]byte{0xB0, 0xD9, 0xB6, 0xC8}), "invalid_label_encoding"},
	}
	for _, tc := range invalidCases {
		_, err := ValidateVolumeName(tc.in)
		if err == nil {
			t.Fatalf("%s: expected error for %q", tc.name, tc.in)
		}
		var re *errs.RockError
		if !errors.As(err, &re) || re.Code != tc.detail {
			t.Fatalf("%s: expected code=%q, got err=%v", tc.name, tc.detail, err)
		}
	}
}

func TestSanitizeMountVolumeName(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		fallback string
		want     string
	}{
		{"normal_chinese", "天翼云盘 - 0D96", "RockPan", "天翼云盘 - 0D96"},
		{"fullwidth_parens_and_emoji", "我的工作盘（主）_📁", "RockPan", "我的工作盘（主）_📁"},
		{"empty_uses_fallback", "  \t\u3000  ", "百度网盘 - A1B2", "百度网盘 - A1B2"},
		{"both_empty_uses_default", "", "///:::", DefaultFallbackVolumeName},
		{"strip_invisible_and_controls", "\uFEFF百度\u200B网盘\x00\u202E - A1B2", "RockPan", "百度网盘 - A1B2"},
		{"replace_forbidden_symbols_and_collapse", `盘:A/B*C?"D<E>|F` + "\n\t  G", "RockPan", "盘 A B C D E F G"},
		{"strip_replacement_rune", "中文\uFFFD盘", "RockPan", "中文盘"},
		{"truncate_64_runes", strings.Repeat("盘", 80), "RockPan", strings.Repeat("盘", 64)},
	}
	for _, tc := range cases {
		if got := SanitizeMountVolumeName(tc.raw, tc.fallback); got != tc.want {
			t.Fatalf("%s: SanitizeMountVolumeName(%q, %q) = %q, want %q", tc.name, tc.raw, tc.fallback, got, tc.want)
		}
	}
}

func TestFormatWinFspVolumeLabelAndUTF16Boundary(t *testing.T) {
	// 1. 英文逗号必须转为全角逗号，避免 fuse_opt_parse 将 -o volname=... 拆成多个选项。
	gotComma := FormatWinFspVolumeLabel("工作盘,备份盘,2026", "RockPan")
	if strings.Contains(gotComma, ",") {
		t.Fatalf("WinFsp volname 不得包含英文逗号: %q", gotComma)
	}
	if gotComma != "工作盘，备份盘，2026" {
		t.Fatalf("unexpected comma conversion: %q", gotComma)
	}

	// 2. Emoji / 扩展汉字（UTF-16 占 2 码元）跨 31-32 边界时绝不能切碎代理对。
	strWithSurrogateAt31 := strings.Repeat("A", 31) + "📁尾"
	gotEmoji := FormatWinFspVolumeLabel(strWithSurrogateAt31, "RockPan")
	if !utf8.ValidString(gotEmoji) {
		t.Fatalf("truncated string must remain valid UTF-8: %q", gotEmoji)
	}
	if len(utf16.Encode([]rune(gotEmoji))) > MaxKernelVolumeLabelUTF16 {
		t.Fatalf("UTF-16 length exceeds %d: %d (%q)", MaxKernelVolumeLabelUTF16, len(utf16.Encode([]rune(gotEmoji))), gotEmoji)
	}
	if gotEmoji != strings.Repeat("A", 31) {
		t.Fatalf("surrogate pair at boundary 31-32 should be dropped cleanly, got %q", gotEmoji)
	}

	// 3. 扩展汉字（SIP 平面 𠀀）位于边界 30-31 时应完整保留。
	strWithExtHan := strings.Repeat("B", 30) + "𠀀尾"
	gotExtHan := FormatWinFspVolumeLabel(strWithExtHan, "RockPan")
	if gotExtHan != strings.Repeat("B", 30)+"𠀀" {
		t.Fatalf("expected surrogate pair within 32 units to be preserved, got %q", gotExtHan)
	}

	// 4. 空串与非法符号全部被清空时安全回退默认值。
	if got := FormatWinFspVolumeLabel(`\/:*?"<>|`, ""); got != DefaultFallbackVolumeName {
		t.Fatalf("expected fallback %q, got %q", DefaultFallbackVolumeName, got)
	}
}
