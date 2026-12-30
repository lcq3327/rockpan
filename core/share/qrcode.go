package share

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"strings"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

const (
	// MaxQRImageBytes 限制二维码图片输入流最大为 10 MiB，阻断超大请求体耗尽本机内存。
	MaxQRImageBytes = 10 * 1024 * 1024
	// MaxQRImageDimension 限制单边最大像素为 4096，防止伪造超大宽高的恶意压缩图片（解压炸弹）导致 OOM。
	MaxQRImageDimension = 4096
)

// DecodedShareQR 封装本机纯内存解码出的二维码原始文本、图片元信息及九盘分享能力匹配结果。
type DecodedShareQR struct {
	RawText  string        `json:"raw_text"`
	Format   string        `json:"format"`
	Width    int           `json:"width"`
	Height   int           `json:"height"`
	Detected DetectedShare `json:"detected"`
}

// DecodeQRText 在本机纯内存中安全解码 PNG / JPEG / GIF 二维码图像并返回原始文本与尺寸元数据。
func DecodeQRText(r io.Reader) (qrText, format string, width, height int, err error) {
	if r == nil {
		return "", "", 0, 0, errs.WrapWithDetail(errs.ErrNotSupported, "share", "decode_qr", "empty_image", "未提供二维码图片数据", nil)
	}

	raw, err := io.ReadAll(io.LimitReader(r, MaxQRImageBytes+1))
	if err != nil {
		return "", "", 0, 0, errs.WrapWithDetail(errs.ErrNotSupported, "share", "decode_qr", "read_failed", "读取二维码图片流失败", err)
	}
	if len(raw) == 0 {
		return "", "", 0, 0, errs.WrapWithDetail(errs.ErrNotSupported, "share", "decode_qr", "empty_image", "二维码图片内容为空", nil)
	}
	if int64(len(raw)) > MaxQRImageBytes {
		return "", "", 0, 0, errs.WrapWithDetail(errs.ErrNotSupported, "share", "decode_qr", "image_too_large", "二维码图片大小超过 10 MiB 安全上限", nil)
	}

	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", "", 0, 0, errs.WrapWithDetail(errs.ErrNotSupported, "share", "decode_qr", "invalid_image", "不支持的图片格式或图片已损坏（仅支持 PNG / JPEG / GIF）", err)
	}
	formatLower := strings.ToLower(strings.TrimSpace(fmtName))
	if formatLower != "png" && formatLower != "jpeg" && formatLower != "gif" {
		return "", "", 0, 0, errs.WrapWithDetail(errs.ErrNotSupported, "share", "decode_qr", "unsupported_format", fmt.Sprintf("不支持的图片编码格式 %s（仅支持 PNG / JPEG / GIF）", fmtName), nil)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxQRImageDimension || cfg.Height > MaxQRImageDimension {
		return "", "", 0, 0, errs.WrapWithDetail(
			errs.ErrNotSupported,
			"share",
			"decode_qr",
			"dimensions_exceeded",
			fmt.Sprintf("图片尺寸 %dx%d 超出安全上限（最大允许 %dx%d）", cfg.Width, cfg.Height, MaxQRImageDimension, MaxQRImageDimension),
			nil,
		)
	}

	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", "", 0, 0, errs.WrapWithDetail(errs.ErrNotSupported, "share", "decode_qr", "decode_pixels_failed", "解码图片像素失败", err)
	}

	text, err := extractQRTextFromImage(img)
	if err != nil {
		return "", "", 0, 0, errs.WrapWithDetail(errs.ErrNotFound, "share", "decode_qr", "qr_not_found", "未在图片中识别到有效的二维码", err)
	}
	return text, formatLower, cfg.Width, cfg.Height, nil
}

// DecodeShareQR 在本机纯内存中安全解码 PNG / JPEG / GIF 二维码截图并提取网盘分享链接与提取码。
// 严守设计方案 §21.8 零遥测红线：全流程零外部网络请求，图片与解码结果绝不离开本机内存。
func DecodeShareQR(r io.Reader, explicitPasscode string) (DecodedShareQR, error) {
	qrText, formatLower, width, height, err := DecodeQRText(r)
	if err != nil {
		return DecodedShareQR{}, err
	}

	out := DecodedShareQR{
		RawText: qrText,
		Format:  formatLower,
		Width:   width,
		Height:  height,
	}
	det, err := DetectShareLink(qrText, explicitPasscode)
	if err != nil {
		return out, err
	}
	out.Detected = det
	return out, nil
}

func extractQRTextFromImage(img image.Image) (string, error) {
	if txt, err := tryDecodeLuminance(gozxing.NewLuminanceSourceFromImage(img)); err == nil && txt != "" {
		return txt, nil
	}

	// 用户使用系统截图工具（如 Win+Shift+S / Snipaste）框选二维码时常紧贴黑边裁掉静区（Quiet Zone），
	// 补充一圈白色静区边框后再尝试一次，大幅提升贴边截图的识别成功率。
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	const pad = 24
	if w > 0 && h > 0 && w+pad*2 <= MaxQRImageDimension && h+pad*2 <= MaxQRImageDimension {
		padded := image.NewRGBA(image.Rect(0, 0, w+pad*2, h+pad*2))
		for i := range padded.Pix {
			padded.Pix[i] = 0xFF
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				padded.Set(x+pad, y+pad, img.At(b.Min.X+x, b.Min.Y+y))
			}
		}
		if txt, err := tryDecodeLuminance(gozxing.NewLuminanceSourceFromImage(padded)); err == nil && txt != "" {
			return txt, nil
		}
	}

	return "", errs.ErrNotFound
}

func tryDecodeLuminance(src gozxing.LuminanceSource) (string, error) {
	reader := qrcode.NewQRCodeReader()
	stdHints := map[gozxing.DecodeHintType]any{
		gozxing.DecodeHintType_TRY_HARDER:    true,
		gozxing.DecodeHintType_CHARACTER_SET: "UTF-8",
	}
	pureHints := map[gozxing.DecodeHintType]any{
		gozxing.DecodeHintType_TRY_HARDER:    true,
		gozxing.DecodeHintType_PURE_BARCODE:  true,
		gozxing.DecodeHintType_CHARACTER_SET: "UTF-8",
	}

	type attempt struct {
		binarizer gozxing.Binarizer
		hints     map[gozxing.DecodeHintType]any
	}
	invSrc := src.Invert()
	attempts := []attempt{
		{gozxing.NewHybridBinarizer(src), stdHints},
		{gozxing.NewGlobalHistgramBinarizer(src), stdHints},
		{gozxing.NewGlobalHistgramBinarizer(src), pureHints},
		{gozxing.NewHybridBinarizer(invSrc), stdHints},
		{gozxing.NewGlobalHistgramBinarizer(invSrc), stdHints},
		{gozxing.NewGlobalHistgramBinarizer(invSrc), pureHints},
	}

	var lastErr error
	for _, att := range attempts {
		bmp, err := gozxing.NewBinaryBitmap(att.binarizer)
		if err != nil {
			lastErr = err
			continue
		}
		reader.Reset()
		res, err := reader.Decode(bmp, att.hints)
		if err != nil {
			lastErr = err
			continue
		}
		if res != nil {
			if txt := strings.TrimSpace(res.GetText()); txt != "" {
				return txt, nil
			}
		}
	}
	if lastErr != nil {
		return "", lastErr
	}
	return "", errs.ErrNotFound
}
