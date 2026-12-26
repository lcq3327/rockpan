package brandicon

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

func TestRenderRGBA(t *testing.T) {
	for _, size := range []int{16, 32, 48, 256} {
		img := RenderRGBA(size)
		if img.Bounds().Dx() != size || img.Bounds().Dy() != size {
			t.Fatalf("size=%d: got %dx%d", size, img.Bounds().Dx(), img.Bounds().Dy())
		}
		if c := img.RGBAAt(0, 0); c.A != 0 {
			t.Fatalf("size=%d: expected transparent corner, got %+v", size, c)
		}
		// 顶部圆角矩形内部应为品牌蓝系。
		tile := img.RGBAAt(size/2, int(float64(size)*0.16))
		if tile.A != 255 || tile.B <= tile.R {
			t.Fatalf("size=%d: expected blue tile pixel, got %+v", size, tile)
		}
		// 云体中心上方偏白区域应为白色。
		cloud := img.RGBAAt(size/2, int(float64(size)*0.36))
		if cloud.A != 255 || cloud.R < 240 || cloud.G < 240 || cloud.B < 240 {
			t.Fatalf("size=%d: expected white cloud pixel, got %+v", size, cloud)
		}
		// 云内山峰像素应为品牌蓝。
		peak := img.RGBAAt(int(float64(size)*0.465), int(float64(size)*0.60))
		if peak.A != 255 || peak.B <= peak.R {
			t.Fatalf("size=%d: expected blue mountain peak pixel, got %+v", size, peak)
		}
	}
}

func TestEncodeICO(t *testing.T) {
	data, err := EncodeICO(16, 32, 48, 256)
	if err != nil {
		t.Fatalf("EncodeICO failed: %v", err)
	}
	if len(data) < 6+16*4 {
		t.Fatalf("ICO too small: %d", len(data))
	}
	reserved := binary.LittleEndian.Uint16(data[0:2])
	typ := binary.LittleEndian.Uint16(data[2:4])
	count := binary.LittleEndian.Uint16(data[4:6])
	if reserved != 0 || typ != 1 || count != 4 {
		t.Fatalf("unexpected ICONDIR: reserved=%d type=%d count=%d", reserved, typ, count)
	}
	pngMagic := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	expectedDims := []byte{16, 32, 48, 0}
	for i := 0; i < 4; i++ {
		entry := data[6+i*16 : 6+(i+1)*16]
		if entry[0] != expectedDims[i] || entry[1] != expectedDims[i] {
			t.Fatalf("entry %d: unexpected dims %dx%d", i, entry[0], entry[1])
		}
		size := binary.LittleEndian.Uint32(entry[8:12])
		offset := binary.LittleEndian.Uint32(entry[12:16])
		if int(offset+size) > len(data) {
			t.Fatalf("entry %d: payload out of range offset=%d size=%d total=%d", i, offset, size, len(data))
		}
		if !bytes.HasPrefix(data[offset:offset+size], pngMagic) {
			t.Fatalf("entry %d: payload missing PNG magic", i)
		}
	}
}

func TestParseVersionQuad(t *testing.T) {
	cases := []struct {
		in   string
		want [4]int
	}{
		{"v2.7.2", [4]int{2, 7, 2, 0}},
		{"v2.7.2-ci", [4]int{2, 7, 2, 0}},
		{"2.8.0.1", [4]int{2, 8, 0, 1}},
		{"dev", [4]int{0, 0, 0, 0}},
		{"bad.ver", [4]int{0, 0, 0, 0}},
		{"", [4]int{0, 0, 0, 0}},
	}
	for _, tc := range cases {
		if got := ParseVersionQuad(tc.in); got != tc.want {
			t.Fatalf("ParseVersionQuad(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestManifestAndRCScript(t *testing.T) {
	manifest := WindowsManifestXML("v2.7.2-ci")
	for _, sub := range []string{`version="2.7.2.0"`, `level="asInvoker"`, `PerMonitorV2`, `longPathAware`} {
		if !strings.Contains(manifest, sub) {
			t.Fatalf("manifest missing %q:\n%s", sub, manifest)
		}
	}
	rc := WindowsRCScript("v2.7.2-ci", "rockpan.ico", "rockpan.manifest")
	for _, sub := range []string{`1 ICON "rockpan.ico"`, `1 24 "rockpan.manifest"`, `FILEVERSION 2,7,2,0`, `"RockPan Desktop"`, `"AGPL-3.0"`} {
		if !strings.Contains(rc, sub) {
			t.Fatalf("rc script missing %q:\n%s", sub, rc)
		}
	}
}
