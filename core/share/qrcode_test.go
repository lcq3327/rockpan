package share

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/lcq3327/rockpan/core/errs"
	qrcodegen "github.com/skip2/go-qrcode"
)

func TestDecodeShareQRNineProvidersAndImageFormats(t *testing.T) {
	cases := []struct {
		name         string
		payload      string
		wantProvider string
		wantShareID  string
		wantPasscode string
	}{
		{
			name:         "夸克网盘带中文口令文案",
			payload:      "夸克网盘分享 https://pan.quark.cn/s/qk99887766 提取码：k7m9",
			wantProvider: "Quark",
			wantShareID:  "qk99887766",
			wantPasscode: "k7m9",
		},
		{
			name:         "UC网盘查询参数口令",
			payload:      "https://drive.uc.cn/s/uc55443322?pwd=uc88",
			wantProvider: "UC",
			wantShareID:  "uc55443322",
			wantPasscode: "uc88",
		},
		{
			name:         "阿里云盘",
			payload:      "https://www.alipan.com/s/ali776655 提取码: a1b2",
			wantProvider: "AliyundriveOpen",
			wantShareID:  "ali776655",
			wantPasscode: "a1b2",
		},
		{
			name:         "迅雷云盘",
			payload:      "https://pan.xunlei.com/s/xl123987?pwd=xl55",
			wantProvider: "Thunder",
			wantShareID:  "xl123987",
			wantPasscode: "xl55",
		},
		{
			name:         "百度网盘",
			payload:      "链接: https://pan.baidu.com/s/1BaiduQRTest2026 提取码: bd66",
			wantProvider: "BaiduNetdisk",
			wantShareID:  "1BaiduQRTest2026",
			wantPasscode: "bd66",
		},
		{
			name:         "天翼云盘",
			payload:      "https://cloud.189.cn/t/tyCloud2026 访问码：c189",
			wantProvider: "189CloudPC",
			wantShareID:  "tyCloud2026",
			wantPasscode: "c189",
		},
		{
			name:         "中国移动云盘",
			payload:      "https://caiyun.139.com/w/i/139YunShare88 口令: m139",
			wantProvider: "139Yun",
			wantShareID:  "139YunShare88",
			wantPasscode: "m139",
		},
		{
			name:         "中国联通云盘",
			payload:      "https://pan.wo.cn/s/woShare6677?code=wo99",
			wantProvider: "WoPan",
			wantShareID:  "woShare6677",
			wantPasscode: "wo99",
		},
		{
			name:         "GoogleDrive",
			payload:      "https://drive.google.com/drive/folders/1GoogleFolderID2026",
			wantProvider: "GoogleDrive",
			wantShareID:  "1GoogleFolderID2026",
			wantPasscode: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pngBytes, err := qrcodegen.Encode(tc.payload, qrcodegen.Medium, 320)
			if err != nil {
				t.Fatalf("生成测试二维码 PNG 失败: %v", err)
			}
			got, err := DecodeShareQR(bytes.NewReader(pngBytes), "")
			if err != nil {
				t.Fatalf("DecodeShareQR 失败: %v", err)
			}
			if got.Format != "png" || got.Width != 320 || got.Height != 320 {
				t.Fatalf("图片元信息不符: %+v", got)
			}
			if got.Detected.Provider != tc.wantProvider || got.Detected.ShareID != tc.wantShareID || got.Detected.Passcode != tc.wantPasscode {
				t.Fatalf("九盘分享识别不符: got=%+v want=(%s,%s,%s)", got.Detected, tc.wantProvider, tc.wantShareID, tc.wantPasscode)
			}
		})
	}

	// 验证 JPEG / GIF 编码以及暗色反色二维码截图均能准确解码。
	qrObj, err := qrcodegen.New("https://pan.quark.cn/s/formatCheck01?pwd=fmt1", qrcodegen.Medium)
	if err != nil {
		t.Fatal(err)
	}
	baseImg := qrObj.Image(300)

	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, baseImg, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatal(err)
	}
	gotJPG, err := DecodeShareQR(&jpgBuf, "")
	if err != nil || gotJPG.Format != "jpeg" || gotJPG.Detected.ShareID != "formatCheck01" || gotJPG.Detected.Passcode != "fmt1" {
		t.Fatalf("JPEG 二维码解码失败: got=%+v err=%v", gotJPG, err)
	}

	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, baseImg, nil); err != nil {
		t.Fatal(err)
	}
	gotGIF, err := DecodeShareQR(&gifBuf, "")
	if err != nil || gotGIF.Format != "gif" || gotGIF.Detected.ShareID != "formatCheck01" {
		t.Fatalf("GIF 二维码解码失败: got=%+v err=%v", gotGIF, err)
	}

	// 构造暗色反色二维码图片（白码黑底）。
	b := baseImg.Bounds()
	invImg := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := baseImg.At(x, y).RGBA()
			invImg.SetRGBA(x, y, color.RGBA{
				R: uint8(255 - r>>8),
				G: uint8(255 - g>>8),
				B: uint8(255 - bl>>8),
				A: 255,
			})
		}
	}
	var invBuf bytes.Buffer
	if err := png.Encode(&invBuf, invImg); err != nil {
		t.Fatal(err)
	}
	gotInv, err := DecodeShareQR(&invBuf, "")
	if err != nil || gotInv.Detected.ShareID != "formatCheck01" {
		t.Fatalf("反色暗黑二维码解码失败: got=%+v err=%v", gotInv, err)
	}

	// 验证贴边无白边截图（DisableBorder=true）与 280px 非整倍模块尺寸同样 100% 识别。
	tightQR, err := qrcodegen.New("夸克分享 https://pan.quark.cn/s/tightCrop99 提取码：tc88", qrcodegen.Medium)
	if err != nil {
		t.Fatal(err)
	}
	tightQR.DisableBorder = true
	tightPNG, err := tightQR.PNG(280)
	if err != nil {
		t.Fatal(err)
	}
	gotTight, err := DecodeShareQR(bytes.NewReader(tightPNG), "")
	if err != nil || gotTight.Detected.ShareID != "tightCrop99" || gotTight.Detected.Passcode != "tc88" {
		t.Fatalf("无静区贴边截图二维码解码失败: got=%+v err=%v", gotTight, err)
	}
}

func TestDecodeShareQRSecurityGuards(t *testing.T) {
	// 1. 伪造 50000x50000 超大宽高的 PNG 头部（解压炸弹前置拦截）。
	fakeBombPNG := craftFakePNGHeader(50000, 50000)
	_, err := DecodeShareQR(bytes.NewReader(fakeBombPNG), "")
	if err == nil || !errors.Is(err, errs.ErrNotSupported) {
		t.Fatalf("期望拦截超大尺寸伪造 PNG 头，实际 err=%v", err)
	}
	var re *errs.RockError
	if !errors.As(err, &re) || re.Code != "dimensions_exceeded" {
		t.Fatalf("期望错误码 dimensions_exceeded，实际 err=%v", err)
	}

	// 2. 超过 10 MiB 的超大输入流必须在 LimitReader 处直接阻断。
	oversized := bytes.Repeat([]byte{0x89}, MaxQRImageBytes+128)
	_, err = DecodeShareQR(bytes.NewReader(oversized), "")
	if !errors.As(err, &re) || re.Code != "image_too_large" {
		t.Fatalf("期望拦截 >10MiB 输入流并返回 image_too_large，实际 err=%v", err)
	}

	// 3. 不含二维码的普通纯色 PNG 应返回 ErrNotFound(qr_not_found)。
	plainImg := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			plainImg.Set(x, y, color.RGBA{R: 240, G: 242, B: 245, A: 255})
		}
	}
	var plainBuf bytes.Buffer
	_ = png.Encode(&plainBuf, plainImg)
	_, err = DecodeShareQR(&plainBuf, "")
	if !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("普通非二维码图片期望返回 ErrNotFound，实际 err=%v", err)
	}

	// 4. 二维码内容不是受支持的网盘分享链接时返回 ErrNotSupported 且保留 RawText。
	nonSharePNG, err := qrcodegen.Encode("https://example.org/not-a-cloud-drive", qrcodegen.Medium, 256)
	if err != nil {
		t.Fatal(err)
	}
	partial, err := DecodeShareQR(bytes.NewReader(nonSharePNG), "")
	if !errors.Is(err, errs.ErrNotSupported) || partial.RawText != "https://example.org/not-a-cloud-drive" {
		t.Fatalf("非网盘二维码期望返回 ErrNotSupported 并附带原始文本，实际 got=%+v err=%v", partial, err)
	}
}

// craftFakePNGHeader 构造仅含 PNG 魔数与合法 CRC32 的 IHDR 块（不分配任何像素数据），用于验证解压炸弹头部守卫。
func craftFakePNGHeader(width, height uint32) []byte {
	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})

	ihdrData := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdrData[0:4], width)
	binary.BigEndian.PutUint32(ihdrData[4:8], height)
	ihdrData[8] = 8 // bit depth
	ihdrData[9] = 6 // color type RGBA

	_ = binary.Write(&buf, binary.BigEndian, uint32(len(ihdrData)))
	buf.WriteString("IHDR")
	buf.Write(ihdrData)

	crc := crc32.NewIEEE()
	_, _ = crc.Write([]byte("IHDR"))
	_, _ = crc.Write(ihdrData)
	_ = binary.Write(&buf, binary.BigEndian, crc.Sum32())
	return buf.Bytes()
}
