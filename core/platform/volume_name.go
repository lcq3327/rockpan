package platform

import (
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/lcq3327/rockpan/core/errs"
)

const (
	// MaxDisplayVolumeLabelRunes 为应用与注册表 _LabelFromReg 允许的挂载盘显示名最大 Unicode 字符数。
	MaxDisplayVolumeLabelRunes = 64
	// MaxKernelVolumeLabelUTF16 为 Windows/WinFsp 内核卷标（FUSE -o volname=）的最大 UTF-16 码元数。
	MaxKernelVolumeLabelUTF16 = 32
	// DefaultFallbackVolumeName 在原始名称与候选回退名均为空或全部被剔除时使用。
	DefaultFallbackVolumeName = "RockPan"
)

// isForbiddenFormatOrInvisibleRune 识别零宽字符、BiDi 双向方向控制符、BOM 与非字符。
func isForbiddenFormatOrInvisibleRune(r rune) bool {
	if r >= 0x200B && r <= 0x200F {
		return true
	}
	if r >= 0x202A && r <= 0x202E {
		return true
	}
	if r == 0x2060 || (r >= 0x2066 && r <= 0x2069) {
		return true
	}
	if r == 0xFEFF || r == 0xFFFE || r == 0xFFFF {
		return true
	}
	return false
}

// isForbiddenVolumeSymbol 识别 Windows 文件系统与卷标禁止的保留符号。
func isForbiddenVolumeSymbol(r rune) bool {
	return strings.ContainsRune(`\/:*?"<>|`, r)
}

// EnsureUTF8VolumeText 将可能来自传统代码页（如 Windows CP936/GBK/GB18030）的非 UTF-8 字节序列转为标准 UTF-8，
// 若无法识别则剥离非法字节序列且不注入 U+FFFD 替换符。
func EnsureUTF8VolumeText(raw string) string {
	if utf8.ValidString(raw) {
		return raw
	}
	return decodeLegacyNonUTF8(raw)
}

// TruncateUTF16 按完整 Unicode 字符边界截断字符串，确保其 UTF-16 码元数不超过 maxUnits，
// 避免在 WinFsp 32 码元边界处切碎代理对（如 Emoji 或扩展汉字），并裁剪末尾空白。
func TruncateUTF16(s string, maxUnits int) string {
	if maxUnits <= 0 || s == "" {
		return ""
	}
	var (
		b     strings.Builder
		units int
	)
	for _, r := range s {
		n := utf16.RuneLen(r)
		if n <= 0 {
			continue
		}
		if units+n > maxUnits {
			break
		}
		b.WriteRune(r)
		units += n
	}
	return strings.TrimSpace(b.String())
}

// ValidateVolumeName 严格校验用户主动设置的挂载盘显示名称，拒绝无效 UTF-8、空串、超长、
// 控制字符、零宽/双向方向控制字符、替换符 U+FFFD 与 Windows 禁用卷标符号。
func ValidateVolumeName(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", errs.WrapWithDetail(
			errs.ErrNotSupported,
			"platform",
			"validate_volume_name",
			"invalid_label_encoding",
			"本地挂载盘名称包含无效的 UTF-8 编码字节",
			nil,
		)
	}
	cleaned := strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF"))
	if cleaned == "" {
		return "", errs.WrapWithDetail(
			errs.ErrNotSupported,
			"platform",
			"validate_volume_name",
			"empty_label",
			"本地挂载盘名称不能为空",
			nil,
		)
	}
	if utf8.RuneCountInString(cleaned) > MaxDisplayVolumeLabelRunes {
		return "", errs.WrapWithDetail(
			errs.ErrNotSupported,
			"platform",
			"validate_volume_name",
			"label_too_long",
			"本地挂载盘名称不能超过 64 个字符",
			nil,
		)
	}
	for _, r := range cleaned {
		if r == utf8.RuneError || unicode.IsControl(r) || isForbiddenFormatOrInvisibleRune(r) || isForbiddenVolumeSymbol(r) {
			return "", errs.WrapWithDetail(
				errs.ErrNotSupported,
				"platform",
				"validate_volume_name",
				"invalid_label_char",
				"本地挂载盘名称包含非法或不可见字符 "+quoteRuneForError(r),
				nil,
			)
		}
	}
	return cleaned, nil
}

func quoteRuneForError(r rune) string {
	switch r {
	case utf8.RuneError:
		return "(U+FFFD)"
	case '\u200B', '\u200C', '\u200D', '\u200E', '\u200F', '\u202A', '\u202B', '\u202C', '\u202D', '\u202E', '\u2060', '\u2066', '\u2067', '\u2068', '\u2069', '\uFEFF':
		return "(不可见格式符)"
	default:
		return "'" + string(r) + "'"
	}
}

func sanitizeSingleVolumeCandidate(raw string) string {
	s := EnsureUTF8VolumeText(raw)
	if s == "" {
		return ""
	}
	var (
		b         strings.Builder
		lastSpace = true
	)
	b.Grow(len(s))
	for _, r := range s {
		if r == utf8.RuneError || isForbiddenFormatOrInvisibleRune(r) {
			continue
		}
		if unicode.IsControl(r) {
			// 换行与制表视作分隔符规整为空格，其余控制字符直接剔除避免引入异常占位符。
			if r == '\n' || r == '\r' || r == '\t' {
				if !lastSpace {
					b.WriteByte(' ')
					lastSpace = true
				}
			}
			continue
		}
		if isForbiddenVolumeSymbol(r) || r == '\u3000' || unicode.IsSpace(r) {
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		b.WriteRune(r)
		lastSpace = false
	}

	cleaned := strings.TrimSpace(b.String())
	if cleaned == "" {
		return ""
	}
	if utf8.RuneCountInString(cleaned) > MaxDisplayVolumeLabelRunes {
		var tb strings.Builder
		count := 0
		for _, r := range cleaned {
			if count >= MaxDisplayVolumeLabelRunes {
				break
			}
			tb.WriteRune(r)
			count++
		}
		cleaned = strings.TrimSpace(tb.String())
	}
	return cleaned
}

// SanitizeMountVolumeName 对挂载期或回退路径的磁盘名称执行永不失败的编码还原与边界清洗。
// 合法中文、常见标点与 Emoji 原样保留；非法字符/空串/超长/传统编码均安全规整。
func SanitizeMountVolumeName(raw, fallback string) string {
	if s := sanitizeSingleVolumeCandidate(raw); s != "" {
		return s
	}
	if fallback != "" && fallback != raw {
		if s := sanitizeSingleVolumeCandidate(fallback); s != "" {
			return s
		}
	}
	return DefaultFallbackVolumeName
}

// FormatWinFspVolumeLabel 为 WinFsp FUSE 选项 "-o volname=" 生成安全卷标：
// 先执行通用 UTF-8 与非法字符清洗，再将英文逗号替换为全角逗号避免 fuse_opt_parse 误拆选项，
// 最后按完整 Unicode 边界截断至 <= 32 个 UTF-16 码元。
func FormatWinFspVolumeLabel(raw, fallback string) string {
	s := SanitizeMountVolumeName(raw, fallback)
	s = strings.ReplaceAll(s, ",", "，")
	s = TruncateUTF16(s, MaxKernelVolumeLabelUTF16)
	if s == "" {
		return DefaultFallbackVolumeName
	}
	return s
}
