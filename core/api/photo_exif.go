package api

import (
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const exifMaxReadBytes = 64 * 1024

// PhotoExifDTO 描述纯 Go 解析的 JPEG APP1 EXIF 拍摄元数据。
type PhotoExifDTO struct {
	Make             string `json:"make,omitempty"`
	Model            string `json:"model,omitempty"`
	DateTimeOriginal string `json:"date_time_original,omitempty"`
	Orientation      int    `json:"orientation,omitempty"`
	FocalLength      string `json:"focal_length,omitempty"`
	FNumber          string `json:"f_number,omitempty"`
	ISO              int    `json:"iso,omitempty"`
}

const (
	exifTagMake           uint16 = 0x010F
	exifTagModel          uint16 = 0x0110
	exifTagOrientation    uint16 = 0x0112
	exifTagDateTime       uint16 = 0x0132
	exifTagExifIFDPointer uint16 = 0x8769
	exifTagFNumber        uint16 = 0x829D
	exifTagISOSpeed       uint16 = 0x8827
	exifTagDateTimeOrig   uint16 = 0x9003
	exifTagFocalLength    uint16 = 0x920A

	tiffTypeByte      uint16 = 1
	tiffTypeASCII     uint16 = 2
	tiffTypeShort     uint16 = 3
	tiffTypeLong      uint16 = 4
	tiffTypeRational  uint16 = 5
	tiffTypeUndefined uint16 = 7
	tiffTypeSLong     uint16 = 9
	tiffTypeSRational uint16 = 10

	exifMaxIFDEntries = 512
)

// ParseJPEGExif 仅检查图片前 64 KiB 字节中的 JPEG SOI 与 APP1(Exif) TIFF IFD0/ExifSubIFD；
// 对截断流、越界偏移、循环 IFD 或非 JPEG 数据严格防越界，绝不 panic。
func ParseJPEGExif(head []byte) (PhotoExifDTO, bool) {
	if len(head) > exifMaxReadBytes {
		head = head[:exifMaxReadBytes]
	}
	if len(head) < 4 || head[0] != 0xFF || head[1] != 0xD8 {
		return PhotoExifDTO{}, false
	}

	pos := 2
	for pos < len(head) {
		if head[pos] != 0xFF {
			return PhotoExifDTO{}, false
		}
		for pos < len(head) && head[pos] == 0xFF {
			pos++
		}
		if pos >= len(head) {
			break
		}
		marker := head[pos]
		pos++

		if marker == 0x00 {
			return PhotoExifDTO{}, false
		}
		// SOI / EOI / RSTn / TEM 无长度字段；SOS(0xDA) 之后为图像压缩熵流，停止扫描。
		if marker == 0xD9 || marker == 0xDA {
			break
		}
		if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}

		if pos+2 > len(head) {
			return PhotoExifDTO{}, false
		}
		segLen := int(binary.BigEndian.Uint16(head[pos : pos+2]))
		if segLen < 2 {
			return PhotoExifDTO{}, false
		}
		segStart := pos + 2
		segEnd := pos + segLen

		if marker == 0xE1 {
			if segStart+6 <= len(head) && string(head[segStart:segStart+6]) == "Exif\x00\x00" {
				tiffEnd := segEnd
				if tiffEnd > len(head) {
					tiffEnd = len(head)
				}
				return parseTIFFExif(head[segStart+6 : tiffEnd])
			}
		}

		if segEnd > len(head) {
			break
		}
		pos = segEnd
	}

	return PhotoExifDTO{}, false
}

// ParseExifTimeUnix 将常见 EXIF 时间字符串（如 "2006:01:02 15:04:05"）解析为 Unix 秒。
func ParseExifTimeUnix(raw string) (int64, bool) {
	cleaned := strings.TrimSpace(strings.TrimRight(raw, "\x00"))
	if idx := strings.IndexByte(cleaned, 0); idx >= 0 {
		cleaned = strings.TrimSpace(cleaned[:idx])
	}
	if cleaned == "" || strings.HasPrefix(cleaned, "0000:00:00") {
		return 0, false
	}
	for _, layout := range []string{"2006:01:02 15:04:05", "2006-01-02 15:04:05", "2006:01:02 15:04:05.000"} {
		if tm, err := time.ParseInLocation(layout, cleaned, time.Local); err == nil {
			if tm.Year() < 1970 || tm.Unix() <= 0 {
				return 0, false
			}
			return tm.Unix(), true
		}
	}
	return 0, false
}

func parseTIFFExif(tiff []byte) (PhotoExifDTO, bool) {
	if len(tiff) < 8 {
		return PhotoExifDTO{}, false
	}

	var bo binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		bo = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		bo = binary.BigEndian
	default:
		return PhotoExifDTO{}, false
	}

	if bo.Uint16(tiff[2:4]) != 42 {
		return PhotoExifDTO{}, false
	}

	ifd0Off := bo.Uint32(tiff[4:8])
	if ifd0Off < 8 || uint64(ifd0Off)+2 > uint64(len(tiff)) {
		return PhotoExifDTO{}, false
	}

	visited := make(map[uint32]bool, 4)
	var dto PhotoExifDTO
	var fallbackDateTime string
	var exifSubIFDOff uint32

	if !parseTIFFIFD(tiff, bo, ifd0Off, visited, func(tag, typ uint16, count uint32, valOrOff []byte) {
		switch tag {
		case exifTagMake:
			if s, ok := readExifASCII(tiff, bo, typ, count, valOrOff); ok {
				dto.Make = s
			}
		case exifTagModel:
			if s, ok := readExifASCII(tiff, bo, typ, count, valOrOff); ok {
				dto.Model = s
			}
		case exifTagOrientation:
			if v, ok := readExifUint(tiff, bo, typ, count, valOrOff); ok && v >= 1 && v <= 8 {
				dto.Orientation = int(v)
			}
		case exifTagDateTime:
			if s, ok := readExifASCII(tiff, bo, typ, count, valOrOff); ok {
				fallbackDateTime = s
			}
		case exifTagExifIFDPointer:
			if v, ok := readExifUint(tiff, bo, typ, count, valOrOff); ok {
				exifSubIFDOff = v
			}
		}
	}) {
		return PhotoExifDTO{}, false
	}

	if exifSubIFDOff >= 8 && uint64(exifSubIFDOff)+2 <= uint64(len(tiff)) && !visited[exifSubIFDOff] {
		parseTIFFIFD(tiff, bo, exifSubIFDOff, visited, func(tag, typ uint16, count uint32, valOrOff []byte) {
			switch tag {
			case exifTagDateTimeOrig:
				if s, ok := readExifASCII(tiff, bo, typ, count, valOrOff); ok {
					dto.DateTimeOriginal = s
				}
			case exifTagFNumber:
				if f, ok := readExifRational(tiff, bo, typ, count, valOrOff); ok && f > 0 {
					dto.FNumber = formatExifFNumber(f)
				}
			case exifTagISOSpeed:
				if v, ok := readExifUint(tiff, bo, typ, count, valOrOff); ok && v > 0 {
					dto.ISO = int(v)
				}
			case exifTagFocalLength:
				if f, ok := readExifRational(tiff, bo, typ, count, valOrOff); ok && f > 0 {
					dto.FocalLength = formatExifFocalLength(f)
				}
			}
		})
	}

	if dto.DateTimeOriginal == "" && fallbackDateTime != "" {
		dto.DateTimeOriginal = fallbackDateTime
	}

	if dto == (PhotoExifDTO{}) {
		return PhotoExifDTO{}, false
	}
	return dto, true
}

func parseTIFFIFD(
	tiff []byte,
	bo binary.ByteOrder,
	ifdOff uint32,
	visited map[uint32]bool,
	onEntry func(tag, typ uint16, count uint32, valOrOff []byte),
) bool {
	if ifdOff < 8 || uint64(ifdOff)+2 > uint64(len(tiff)) || visited[ifdOff] {
		return false
	}
	visited[ifdOff] = true

	count := int(bo.Uint16(tiff[ifdOff : ifdOff+2]))
	if count <= 0 || count > exifMaxIFDEntries {
		return false
	}
	tableEnd := uint64(ifdOff) + 2 + uint64(count)*12
	if tableEnd > uint64(len(tiff)) {
		return false
	}

	for i := 0; i < count; i++ {
		off := int(ifdOff) + 2 + i*12
		tag := bo.Uint16(tiff[off : off+2])
		typ := bo.Uint16(tiff[off+2 : off+4])
		valCount := bo.Uint32(tiff[off+4 : off+8])
		valOrOff := tiff[off+8 : off+12]
		onEntry(tag, typ, valCount, valOrOff)
	}
	return true
}

func tiffTypeSize(typ uint16) uint64 {
	switch typ {
	case tiffTypeByte, tiffTypeASCII, tiffTypeUndefined:
		return 1
	case tiffTypeShort:
		return 2
	case tiffTypeLong, tiffTypeSLong:
		return 4
	case tiffTypeRational, tiffTypeSRational:
		return 8
	default:
		return 0
	}
}

func resolveExifValueSlice(tiff []byte, bo binary.ByteOrder, typ uint16, count uint32, valOrOff []byte) ([]byte, bool) {
	if len(valOrOff) < 4 || count == 0 {
		return nil, false
	}
	elemSize := tiffTypeSize(typ)
	if elemSize == 0 {
		return nil, false
	}
	if uint64(count) > uint64(exifMaxReadBytes)/elemSize {
		return nil, false
	}
	totalBytes := uint64(count) * elemSize
	if totalBytes <= 4 {
		return valOrOff[:totalBytes], true
	}
	valOff := uint64(bo.Uint32(valOrOff))
	if valOff > uint64(len(tiff)) || totalBytes > uint64(len(tiff))-valOff {
		return nil, false
	}
	return tiff[valOff : valOff+totalBytes], true
}

func readExifASCII(tiff []byte, bo binary.ByteOrder, typ uint16, count uint32, valOrOff []byte) (string, bool) {
	if typ != tiffTypeASCII && typ != tiffTypeByte {
		return "", false
	}
	raw, ok := resolveExifValueSlice(tiff, bo, typ, count, valOrOff)
	if !ok {
		return "", false
	}
	s := string(raw)
	if idx := strings.IndexByte(s, 0); idx >= 0 {
		s = s[:idx]
	}
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if s == "" {
		return "", false
	}
	return s, true
}

func readExifUint(tiff []byte, bo binary.ByteOrder, typ uint16, count uint32, valOrOff []byte) (uint32, bool) {
	switch typ {
	case tiffTypeShort:
		raw, ok := resolveExifValueSlice(tiff, bo, typ, count, valOrOff)
		if !ok || len(raw) < 2 {
			return 0, false
		}
		return uint32(bo.Uint16(raw[:2])), true
	case tiffTypeLong:
		raw, ok := resolveExifValueSlice(tiff, bo, typ, count, valOrOff)
		if !ok || len(raw) < 4 {
			return 0, false
		}
		return bo.Uint32(raw[:4]), true
	default:
		return 0, false
	}
}

func readExifRational(tiff []byte, bo binary.ByteOrder, typ uint16, count uint32, valOrOff []byte) (float64, bool) {
	if count == 0 || (typ != tiffTypeRational && typ != tiffTypeSRational) {
		return 0, false
	}
	raw, ok := resolveExifValueSlice(tiff, bo, typ, count, valOrOff)
	if !ok || len(raw) < 8 {
		return 0, false
	}
	if typ == tiffTypeSRational {
		num := int32(bo.Uint32(raw[0:4]))
		den := int32(bo.Uint32(raw[4:8]))
		if den == 0 {
			return 0, false
		}
		v := float64(num) / float64(den)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return v, true
	}
	num := bo.Uint32(raw[0:4])
	den := bo.Uint32(raw[4:8])
	if den == 0 {
		return 0, false
	}
	v := float64(num) / float64(den)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func formatExifFNumber(v float64) string {
	rounded := math.Round(v*100) / 100
	return fmt.Sprintf("f/%s", strconv.FormatFloat(rounded, 'f', -1, 64))
}

func formatExifFocalLength(v float64) string {
	rounded := math.Round(v*100) / 100
	return fmt.Sprintf("%smm", strconv.FormatFloat(rounded, 'f', -1, 64))
}
