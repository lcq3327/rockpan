// Package brandicon 提供无外部依赖的 RockPan 品牌图标栅格化、Windows ICO 编码、
// 以及 Windows PE 清单/资源脚本生成能力。
package brandicon

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strconv"
	"strings"
)

const (
	defaultIconSize = 64
	minIconSize     = 16
	maxIconSize     = 512
	supersampleGrid = 4
)

type point2D struct {
	x float64
	y float64
}

func clampIconSize(size int) int {
	if size <= 0 {
		return defaultIconSize
	}
	if size < minIconSize {
		return minIconSize
	}
	if size > maxIconSize {
		return maxIconSize
	}
	return size
}

func inCircle(px, py, cx, cy, r float64) bool {
	dx := px - cx
	dy := py - cy
	return dx*dx+dy*dy <= r*r
}

func roundedRectSignedDist(px, py, minX, minY, maxX, maxY, radius float64) float64 {
	cx := (minX + maxX) * 0.5
	cy := (minY + maxY) * 0.5
	halfW := (maxX-minX)*0.5 - radius
	halfH := (maxY-minY)*0.5 - radius
	dx := math.Abs(px-cx) - halfW
	dy := math.Abs(py-cy) - halfH
	outX := math.Max(dx, 0)
	outY := math.Max(dy, 0)
	outside := math.Hypot(outX, outY)
	inside := math.Min(math.Max(dx, dy), 0)
	return outside + inside - radius
}

func inCloud(px, py float64) bool {
	if inCircle(px, py, 0.50, 0.44, 0.185) {
		return true
	}
	if inCircle(px, py, 0.34, 0.55, 0.135) {
		return true
	}
	if inCircle(px, py, 0.66, 0.56, 0.125) {
		return true
	}
	return px >= 0.34 && px <= 0.66 && py >= 0.55 && py <= 0.685
}

func signTriangle(p1, p2, p3 point2D) float64 {
	return (p1.x-p3.x)*(p2.y-p3.y) - (p2.x-p3.x)*(p1.y-p3.y)
}

func inTriangle(p, a, b, c point2D) bool {
	d1 := signTriangle(p, a, b)
	d2 := signTriangle(p, b, c)
	d3 := signTriangle(p, c, a)
	hasNeg := d1 < 0 || d2 < 0 || d3 < 0
	hasPos := d1 > 0 || d2 > 0 || d3 > 0
	return !(hasNeg && hasPos)
}

func inTwinPeaks(px, py float64) bool {
	p := point2D{x: px, y: py}
	leftPeak := inTriangle(p,
		point2D{x: 0.35, y: 0.645},
		point2D{x: 0.465, y: 0.475},
		point2D{x: 0.565, y: 0.645},
	)
	if leftPeak {
		return true
	}
	return inTriangle(p,
		point2D{x: 0.505, y: 0.645},
		point2D{x: 0.60, y: 0.52},
		point2D{x: 0.685, y: 0.645},
	)
}

func sampleColor(px, py float64) (r, g, b, a float64) {
	if roundedRectSignedDist(px, py, 0.05, 0.05, 0.95, 0.95, 0.22) > 0 {
		return 0, 0, 0, 0
	}

	if inCloud(px, py) && !inTwinPeaks(px, py) {
		return 255, 255, 255, 255
	}

	// 品牌圆角矩形垂直渐变 #0D77E5 → #0052B4；云内双峰使用标准品牌色 #005EC4。
	if inCloud(px, py) && inTwinPeaks(px, py) {
		return 0x00, 0x5E, 0xC4, 255
	}

	t := (py - 0.05) / 0.90
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	r = 0x0D + (0x00-0x0D)*t
	g = 0x77 + (0x52-0x77)*t
	b = 0xE5 + (0xB4-0xE5)*t
	return r, g, b, 255
}

// RenderRGBA 生成抗锯齿（4x4 超采样）的 RockPan 品牌云岩图标（非预乘 RGBA）。
func RenderRGBA(size int) *image.RGBA {
	sz := clampIconSize(size)
	img := image.NewRGBA(image.Rect(0, 0, sz, sz))
	inv := 1.0 / float64(sz)
	invSub := 1.0 / float64(supersampleGrid)
	total := float64(supersampleGrid * supersampleGrid)

	for y := 0; y < sz; y++ {
		for x := 0; x < sz; x++ {
			var sumR, sumG, sumB, sumA float64
			for sy := 0; sy < supersampleGrid; sy++ {
				py := (float64(y) + (float64(sy)+0.5)*invSub) * inv
				for sx := 0; sx < supersampleGrid; sx++ {
					px := (float64(x) + (float64(sx)+0.5)*invSub) * inv
					cr, cg, cb, ca := sampleColor(px, py)
					if ca > 0 {
						w := ca / 255.0
						sumR += cr * w
						sumG += cg * w
						sumB += cb * w
						sumA += ca
					}
				}
			}
			avgA := sumA / total
			if avgA <= 0.5 {
				img.SetRGBA(x, y, color.RGBA{R: 0, G: 0, B: 0, A: 0})
				continue
			}
			weightSum := sumA / 255.0
			rr := uint8(math.Round(clampByte(sumR / weightSum)))
			gg := uint8(math.Round(clampByte(sumG / weightSum)))
			bb := uint8(math.Round(clampByte(sumB / weightSum)))
			aa := uint8(math.Round(clampByte(avgA)))
			img.SetRGBA(x, y, color.RGBA{R: rr, G: gg, B: bb, A: aa})
		}
	}
	return img
}

func clampByte(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

// EncodeICO 将多个尺寸的 PNG 帧编码为 Windows Vista+ 标准 PNG-in-ICO 容器。
func EncodeICO(sizes ...int) ([]byte, error) {
	if len(sizes) == 0 {
		sizes = []int{16, 32, 48, 256}
	}
	type frame struct {
		size int
		png  []byte
	}
	frames := make([]frame, 0, len(sizes))
	for _, rawSize := range sizes {
		sz := clampIconSize(rawSize)
		img := RenderRGBA(sz)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return nil, fmt.Errorf("encode icon png (%dpx): %w", sz, err)
		}
		frames = append(frames, frame{size: sz, png: buf.Bytes()})
	}

	var out bytes.Buffer
	// ICONDIR (6 bytes): reserved=0, type=1 (ICO), count=len(frames)
	if err := binary.Write(&out, binary.LittleEndian, uint16(0)); err != nil {
		return nil, err
	}
	if err := binary.Write(&out, binary.LittleEndian, uint16(1)); err != nil {
		return nil, err
	}
	if err := binary.Write(&out, binary.LittleEndian, uint16(len(frames))); err != nil {
		return nil, err
	}

	offset := uint32(6 + 16*len(frames))
	for _, f := range frames {
		dim := byte(f.size)
		if f.size >= 256 {
			dim = 0
		}
		entry := [16]byte{}
		entry[0] = dim // bWidth
		entry[1] = dim // bHeight
		entry[2] = 0   // bColorCount
		entry[3] = 0   // bReserved
		binary.LittleEndian.PutUint16(entry[4:6], 1)
		binary.LittleEndian.PutUint16(entry[6:8], 32)
		binary.LittleEndian.PutUint32(entry[8:12], uint32(len(f.png)))
		binary.LittleEndian.PutUint32(entry[12:16], offset)
		out.Write(entry[:])
		offset += uint32(len(f.png))
	}
	for _, f := range frames {
		out.Write(f.png)
	}
	return out.Bytes(), nil
}

// ParseVersionQuad 将语义版本（如 v2.7.2、v2.7.2-ci、2.8.0.1）解析为四段 uint16 范围整数。
func ParseVersionQuad(raw string) [4]int {
	var quad [4]int
	s := strings.TrimSpace(raw)
	s = strings.TrimLeft(s, "vV")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	if s == "" || strings.EqualFold(s, "dev") {
		return quad
	}
	parts := strings.Split(s, ".")
	for i := 0; i < len(parts) && i < 4; i++ {
		p := strings.TrimSpace(parts[i])
		if p == "" {
			return [4]int{}
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return [4]int{}
		}
		if n > 65535 {
			n = 65535
		}
		quad[i] = n
	}
	return quad
}

func formatManifestVersion(ver string) string {
	q := ParseVersionQuad(ver)
	if q == ([4]int{}) {
		return "1.0.0.0"
	}
	return fmt.Sprintf("%d.%d.%d.%d", q[0], q[1], q[2], q[3])
}

// WindowsManifestXML 返回声明 PerMonitorV2 DPI、长路径支持与 asInvoker 权限的 Win32 清单。
func WindowsManifestXML(ver string) string {
	mv := formatManifestVersion(ver)
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity version="%s" processorArchitecture="*" name="RockPan.Desktop" type="win32"/>
  <description>RockPan Desktop</description>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security>
      <requestedPrivileges>
        <requestedExecutionLevel level="asInvoker" uiAccess="false"/>
      </requestedPrivileges>
    </security>
  </trustInfo>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1">
    <application>
      <supportedOS Id="{35138b9a-5d96-4fbd-8e2d-a2440225f93a}"/>
      <supportedOS Id="{4a2f28e3-53b9-4441-ba9c-d69d4a4a6e38}"/>
      <supportedOS Id="{1f676c76-80e1-4239-95bb-83d0f6d0da78}"/>
      <supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/>
    </application>
  </compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3">
    <windowsSettings>
      <dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true/PM</dpiAware>
      <dpiAwareness xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">PerMonitorV2</dpiAwareness>
      <longPathAware xmlns="http://schemas.microsoft.com/SMI/2016/WindowsSettings">true</longPathAware>
    </windowsSettings>
  </application>
</assembly>
`, mv)
}

// WindowsRCScript 返回纯 ASCII 的 windres 资源脚本，嵌入图标、清单与 VERSIONINFO。
func WindowsRCScript(ver, icoFilename, manifestFilename string) string {
	q := ParseVersionQuad(ver)
	verComma := fmt.Sprintf("%d,%d,%d,%d", q[0], q[1], q[2], q[3])
	verDot := fmt.Sprintf("%d.%d.%d.%d", q[0], q[1], q[2], q[3])
	return fmt.Sprintf(`1 ICON "%s"
1 24 "%s"

1 VERSIONINFO
FILEVERSION %s
PRODUCTVERSION %s
FILEFLAGSMASK 0x3fL
FILEFLAGS 0x0L
FILEOS 0x40004L
FILETYPE 0x1L
FILESUBTYPE 0x0L
BEGIN
  BLOCK "StringFileInfo"
  BEGIN
    BLOCK "040904b0"
    BEGIN
      VALUE "CompanyName", "RockPan"
      VALUE "FileDescription", "RockPan Desktop"
      VALUE "FileVersion", "%s"
      VALUE "InternalName", "RockPan"
      VALUE "LegalCopyright", "AGPL-3.0"
      VALUE "OriginalFilename", "RockPan.exe"
      VALUE "ProductName", "RockPan"
      VALUE "ProductVersion", "%s"
    END
  END
  BLOCK "VarFileInfo"
  BEGIN
    VALUE "Translation", 0x0409, 1200
  END
END
`, icoFilename, manifestFilename, verComma, verComma, verDot, verDot)
}
