package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/fakedriver"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/vfs"
)

type p504ExifBuildOpts struct {
	makeStr          string
	modelStr         string
	orientation      uint16
	ifd0DateTime     string
	dateTimeOriginal string
	fNumberNum       uint32
	fNumberDen       uint32
	iso              uint16
	focalNum         uint32
	focalDen         uint32
	includeXMPBefore bool
	omitSubIFD       bool
}

func p504BuildTIFFExifPayload(bo binary.ByteOrder, opts p504ExifBuildOpts) []byte {
	var buf bytes.Buffer
	if bo == binary.LittleEndian {
		buf.WriteString("II")
	} else {
		buf.WriteString("MM")
	}
	var tmp2 [2]byte
	var tmp4 [4]byte
	bo.PutUint16(tmp2[:], 42)
	buf.Write(tmp2[:])
	bo.PutUint32(tmp4[:], 8) // IFD0 offset
	buf.Write(tmp4[:])

	type ifdEntry struct {
		tag   uint16
		typ   uint16
		count uint32
		val   [4]byte
		extra []byte
	}

	makeASCII := func(tag uint16, s string) ifdEntry {
		raw := append([]byte(s), 0)
		var v [4]byte
		if len(raw) <= 4 {
			copy(v[:], raw)
			return ifdEntry{tag: tag, typ: tiffTypeASCII, count: uint32(len(raw)), val: v}
		}
		return ifdEntry{tag: tag, typ: tiffTypeASCII, count: uint32(len(raw)), extra: raw}
	}
	makeShort := func(tag uint16, val uint16) ifdEntry {
		var v [4]byte
		bo.PutUint16(v[0:2], val)
		return ifdEntry{tag: tag, typ: tiffTypeShort, count: 1, val: v}
	}
	makeRational := func(tag uint16, num, den uint32) ifdEntry {
		raw := make([]byte, 8)
		bo.PutUint32(raw[0:4], num)
		bo.PutUint32(raw[4:8], den)
		return ifdEntry{tag: tag, typ: tiffTypeRational, count: 1, extra: raw}
	}

	var subEntries []ifdEntry
	if !opts.omitSubIFD {
		if opts.fNumberDen > 0 {
			subEntries = append(subEntries, makeRational(exifTagFNumber, opts.fNumberNum, opts.fNumberDen))
		}
		if opts.iso > 0 {
			subEntries = append(subEntries, makeShort(exifTagISOSpeed, opts.iso))
		}
		if opts.dateTimeOriginal != "" {
			subEntries = append(subEntries, makeASCII(exifTagDateTimeOrig, opts.dateTimeOriginal))
		}
		if opts.focalDen > 0 {
			subEntries = append(subEntries, makeRational(exifTagFocalLength, opts.focalNum, opts.focalDen))
		}
	}

	var ifd0 []ifdEntry
	if opts.makeStr != "" {
		ifd0 = append(ifd0, makeASCII(exifTagMake, opts.makeStr))
	}
	if opts.modelStr != "" {
		ifd0 = append(ifd0, makeASCII(exifTagModel, opts.modelStr))
	}
	if opts.orientation > 0 {
		ifd0 = append(ifd0, makeShort(exifTagOrientation, opts.orientation))
	}
	if opts.ifd0DateTime != "" {
		ifd0 = append(ifd0, makeASCII(exifTagDateTime, opts.ifd0DateTime))
	}
	var subIFDPtrIdx = -1
	if len(subEntries) > 0 {
		subIFDPtrIdx = len(ifd0)
		ifd0 = append(ifd0, ifdEntry{tag: exifTagExifIFDPointer, typ: tiffTypeLong, count: 1})
	}

	ifd0Size := 2 + len(ifd0)*12 + 4
	curExtraOff := uint32(8 + ifd0Size)
	var ifd0Extras bytes.Buffer
	for i := range ifd0 {
		if len(ifd0[i].extra) > 0 {
			bo.PutUint32(ifd0[i].val[:], curExtraOff)
			ifd0Extras.Write(ifd0[i].extra)
			curExtraOff += uint32(len(ifd0[i].extra))
		}
	}

	subIFDOff := curExtraOff
	if subIFDPtrIdx >= 0 {
		bo.PutUint32(ifd0[subIFDPtrIdx].val[:], subIFDOff)
	}

	var subExtras bytes.Buffer
	if len(subEntries) > 0 {
		subSize := 2 + len(subEntries)*12 + 4
		curSubExtraOff := subIFDOff + uint32(subSize)
		for i := range subEntries {
			if len(subEntries[i].extra) > 0 {
				bo.PutUint32(subEntries[i].val[:], curSubExtraOff)
				subExtras.Write(subEntries[i].extra)
				curSubExtraOff += uint32(len(subEntries[i].extra))
			}
		}
	}

	writeIFD := func(entries []ifdEntry) {
		bo.PutUint16(tmp2[:], uint16(len(entries)))
		buf.Write(tmp2[:])
		for _, ent := range entries {
			bo.PutUint16(tmp2[:], ent.tag)
			buf.Write(tmp2[:])
			bo.PutUint16(tmp2[:], ent.typ)
			buf.Write(tmp2[:])
			bo.PutUint32(tmp4[:], ent.count)
			buf.Write(tmp4[:])
			buf.Write(ent.val[:])
		}
		bo.PutUint32(tmp4[:], 0) // next IFD = 0
		buf.Write(tmp4[:])
	}

	writeIFD(ifd0)
	buf.Write(ifd0Extras.Bytes())
	if len(subEntries) > 0 {
		writeIFD(subEntries)
		buf.Write(subExtras.Bytes())
	}

	return buf.Bytes()
}

func p504BuildEXIFJPEG(bo binary.ByteOrder, opts p504ExifBuildOpts, totalMinBytes int) []byte {
	var out bytes.Buffer
	out.Write([]byte{0xFF, 0xD8}) // SOI

	// 写入标准 APP0 JFIF 段测试跳段扫描
	app0Payload := []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00")
	out.Write([]byte{0xFF, 0xE0})
	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(2+len(app0Payload)))
	out.Write(lenBuf[:])
	out.Write(app0Payload)

	if opts.includeXMPBefore {
		xmpPayload := []byte("http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta/>")
		out.Write([]byte{0xFF, 0xE1})
		binary.BigEndian.PutUint16(lenBuf[:], uint16(2+len(xmpPayload)))
		out.Write(lenBuf[:])
		out.Write(xmpPayload)
	}

	tiff := p504BuildTIFFExifPayload(bo, opts)
	app1PayloadLen := 6 + len(tiff)
	out.Write([]byte{0xFF, 0xE1})
	binary.BigEndian.PutUint16(lenBuf[:], uint16(2+app1PayloadLen))
	out.Write(lenBuf[:])
	out.WriteString("Exif\x00\x00")
	out.Write(tiff)

	// 补齐 SOS + 虚拟图像熵流 + EOI
	out.Write([]byte{0xFF, 0xDA, 0x00, 0x08, 0x01, 0x01, 0x00, 0x00, 0x3F, 0x00})
	for out.Len()+2 < totalMinBytes {
		out.WriteByte(0xAA)
	}
	out.Write([]byte{0xFF, 0xD9})
	return out.Bytes()
}

func TestPhotoEXIFParsingEndianAndBounds(t *testing.T) {
	// 1. 小端 (II) 解析验证
	leJPEG := p504BuildEXIFJPEG(binary.LittleEndian, p504ExifBuildOpts{
		makeStr:          "Canon",
		modelStr:         "EOS R5",
		orientation:      6,
		ifd0DateTime:     "2026:12:15 08:00:00",
		dateTimeOriginal: "2026:12:16 14:30:45",
		fNumberNum:       18,
		fNumberDen:       10,
		iso:              400,
		focalNum:         35,
		focalDen:         1,
	}, 256)

	dtoLE, okLE := ParseJPEGExif(leJPEG)
	if !okLE {
		t.Fatalf("小端 JPEG EXIF 解析失败")
	}
	if dtoLE.Make != "Canon" || dtoLE.Model != "EOS R5" || dtoLE.Orientation != 6 ||
		dtoLE.DateTimeOriginal != "2026:12:16 14:30:45" || dtoLE.FNumber != "f/1.8" ||
		dtoLE.ISO != 400 || dtoLE.FocalLength != "35mm" {
		t.Fatalf("小端 EXIF 字段不匹配: %+v", dtoLE)
	}

	// 2. 大端 (MM) + 前置 XMP APP1 解析验证
	beJPEG := p504BuildEXIFJPEG(binary.BigEndian, p504ExifBuildOpts{
		makeStr:          "NIKON CORPORATION",
		modelStr:         "NIKON Z 8",
		orientation:      3,
		dateTimeOriginal: "2026:11:02 09:15:30",
		fNumberNum:       28,
		fNumberDen:       10,
		iso:              800,
		focalNum:         50,
		focalDen:         1,
		includeXMPBefore: true,
	}, 256)

	dtoBE, okBE := ParseJPEGExif(beJPEG)
	if !okBE {
		t.Fatalf("大端 JPEG EXIF 解析失败")
	}
	if dtoBE.Make != "NIKON CORPORATION" || dtoBE.Model != "NIKON Z 8" || dtoBE.Orientation != 3 ||
		dtoBE.DateTimeOriginal != "2026:11:02 09:15:30" || dtoBE.FNumber != "f/2.8" ||
		dtoBE.ISO != 800 || dtoBE.FocalLength != "50mm" {
		t.Fatalf("大端 EXIF 字段不匹配: %+v", dtoBE)
	}

	// 3. IFD0 DateTime 兜底 + 时间解析
	dtFallback := p504BuildEXIFJPEG(binary.LittleEndian, p504ExifBuildOpts{
		makeStr:      "Sony",
		ifd0DateTime: "2026:10:01 12:00:00",
		omitSubIFD:   true,
	}, 128)
	dtoFB, okFB := ParseJPEGExif(dtFallback)
	if !okFB || dtoFB.DateTimeOriginal != "2026:10:01 12:00:00" {
		t.Fatalf("IFD0 DateTime 兜底失败: ok=%v dto=%+v", okFB, dtoFB)
	}
	if ts, ok := ParseExifTimeUnix(dtoLE.DateTimeOriginal); !ok || time.Unix(ts, 0).Format("2006-01-02") != "2026-12-16" {
		t.Fatalf("ParseExifTimeUnix 解析失败: ok=%v ts=%d", ok, ts)
	}
	if _, ok := ParseExifTimeUnix("0000:00:00 00:00:00"); ok {
		t.Fatalf("全零占位时间不应解析为有效时间")
	}

	// 4. 非 JPEG / 逐字节截断 / 循环 IFD / 越界偏移 -> 0 panic 且安全返回 false
	nonJPEGs := [][]byte{
		nil,
		{},
		{0xFF},
		[]byte("\x89PNG\r\n\x1a\nfake-png"),
		{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x02},
		{0xFF, 0xD8, 0xFF, 0xE1, 0x00, 0x10, 'E', 'x', 'i', 'f', 0, 0, 'X', 'X', 0, 42, 0, 0, 0, 8},
	}
	for i, raw := range nonJPEGs {
		if _, ok := ParseJPEGExif(raw); ok {
			t.Fatalf("非法输入 #%d 应返回 false", i)
		}
	}

	// 对小端帧 APP1 结束前做逐字节截断压测，确保零 panic
	sosIdx := bytes.Index(leJPEG, []byte{0xFF, 0xDA})
	for n := 0; n <= sosIdx; n++ {
		_, _ = ParseJPEGExif(leJPEG[:n])
	}

	// 构造循环 IFD (ExifIFDPointer = 8 指向 IFD0 自身) 与 OOB 偏移 / 巨型 valCount
	cyclicTIFF := []byte{
		'I', 'I', 42, 0, 8, 0, 0, 0,
		2, 0, // count = 2
		0x69, 0x87, 4, 0, 1, 0, 0, 0, 8, 0, 0, 0, // ExifIFDPointer -> 8 (cycle)
		0x0F, 0x01, 2, 0, 0xFF, 0xFF, 0xFF, 0x7F, 0xFF, 0xFF, 0, 0, // Make with giant count & OOB offset
		0, 0, 0, 0,
	}
	var cyclicJPEG bytes.Buffer
	cyclicJPEG.Write([]byte{0xFF, 0xD8, 0xFF, 0xE1})
	var cl [2]byte
	binary.BigEndian.PutUint16(cl[:], uint16(2+6+len(cyclicTIFF)))
	cyclicJPEG.Write(cl[:])
	cyclicJPEG.WriteString("Exif\x00\x00")
	cyclicJPEG.Write(cyclicTIFF)
	if _, ok := ParseJPEGExif(cyclicJPEG.Bytes()); ok {
		t.Fatalf("无有效字段的循环/越界 IFD 应返回 false")
	}
}

func TestMediaPrefsGetPutValidation(t *testing.T) {
	ctx := context.Background()
	srv, st, _ := newS803TestServer(t, nil)

	// 1. 默认值校验
	resp, raw := callS803API(t, srv, http.MethodGet, "/api/media/prefs", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/media/prefs 期望 200，实际 %d: %s", resp.StatusCode, string(raw))
	}
	var def MediaPrefsDTO
	if err := json.Unmarshal(raw, &def); err != nil {
		t.Fatal(err)
	}
	if def.PlaybackRate != 1.0 || !def.AutoPlayNext || def.SubtitleLang != "zh" || def.Volume != 1.0 {
		t.Fatalf("默认媒体偏好不符合预期: %+v", def)
	}

	// 2. 合法保存并持久化读取
	resp, raw = callS803API(t, srv, http.MethodPut, "/api/media/prefs", map[string]any{
		"playback_rate":  1.5,
		"auto_play_next": false,
		"subtitle_lang":  "en",
		"volume":         0.65,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT /api/media/prefs 期望 200，实际 %d: %s", resp.StatusCode, string(raw))
	}
	var saved MediaPrefsDTO
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.PlaybackRate != 1.5 || saved.AutoPlayNext || saved.SubtitleLang != "en" || saved.Volume != 0.65 {
		t.Fatalf("保存结果不符合预期: %+v", saved)
	}

	resp, raw = callS803API(t, srv, http.MethodGet, "/api/media/prefs", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("再次 GET 期望 200，实际 %d", resp.StatusCode)
	}
	var reloaded MediaPrefsDTO
	_ = json.Unmarshal(raw, &reloaded)
	if reloaded != saved {
		t.Fatalf("重新读取结果不一致: got=%+v want=%+v", reloaded, saved)
	}

	// 3. 边界截断 / 夹紧校验（上下界 + 24 字符字幕语言）
	longLang := strings.Repeat("zh-Hant-", 6)
	resp, raw = callS803API(t, srv, http.MethodPut, "/api/media/prefs", map[string]any{
		"playback_rate":  9.5,
		"auto_play_next": true,
		"subtitle_lang":  longLang,
		"volume":         -0.4,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("上界夹紧 PUT 期望 200，实际 %d: %s", resp.StatusCode, string(raw))
	}
	var clampedHi MediaPrefsDTO
	_ = json.Unmarshal(raw, &clampedHi)
	if clampedHi.PlaybackRate != 3.0 || clampedHi.Volume != 0.0 || len([]rune(clampedHi.SubtitleLang)) != 24 {
		t.Fatalf("上界/下界夹紧异常: %+v", clampedHi)
	}

	resp, raw = callS803API(t, srv, http.MethodPut, "/api/media/prefs", map[string]any{
		"playback_rate": 0.1,
		"volume":        2.8,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("下界夹紧 PUT 期望 200，实际 %d: %s", resp.StatusCode, string(raw))
	}
	var clampedLo MediaPrefsDTO
	_ = json.Unmarshal(raw, &clampedLo)
	if clampedLo.PlaybackRate != 0.5 || clampedLo.Volume != 1.0 {
		t.Fatalf("下界/上界夹紧异常: %+v", clampedLo)
	}

	// 4. 非法 JSON 拒绝 400
	badReq, _ := http.NewRequest(http.MethodPut, srv.BaseURL()+"/api/media/prefs", strings.NewReader("{bad-json"))
	badReq.Header.Set("Authorization", "Bearer "+srv.AuthKey())
	badReq.Header.Set("X-RockPan-Client", "webview")
	badReq.Header.Set("Origin", srv.BaseURL())
	badResp, err := (&http.Client{}).Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法 JSON 期望 400，实际 %d", badResp.StatusCode)
	}

	// 5. 存储损坏 JSON 时 GET 仍平滑返回默认值 200
	if err := st.SetPref(ctx, store.PrefMediaPrefs, "corrupt-json{{{"); err != nil {
		t.Fatal(err)
	}
	resp, raw = callS803API(t, srv, http.MethodGet, "/api/media/prefs", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("损坏 pref 降级 GET 期望 200，实际 %d", resp.StatusCode)
	}
	var fallback MediaPrefsDTO
	_ = json.Unmarshal(raw, &fallback)
	if fallback != defaultMediaPrefs() {
		t.Fatalf("损坏 pref 应返回默认配置: got=%+v", fallback)
	}
}

// p504HTTPRangeDriver 通过 HTTP URL 暴露远端大图，使 /exif 走真实 HTTP Range 且可统计读取总字节。
type p504HTTPRangeDriver struct {
	*fakedriver.FakeDriver
	remoteURLs map[string]string
	sizes      map[string]int64
}

func (d *p504HTTPRangeDriver) ResolveLink(ctx context.Context, relPath string, hdr http.Header) (*driver.ResolvedLink, error) {
	if u, ok := d.remoteURLs[relPath]; ok {
		return &driver.ResolvedLink{
			Policy:        driver.LinkAuto,
			URL:           u,
			ContentLength: d.sizes[relPath],
			Header:        make(http.Header),
		}, nil
	}
	return d.FakeDriver.ResolveLink(ctx, relPath, hdr)
}

func (d *p504HTTPRangeDriver) Stat(ctx context.Context, relPath string) (driver.Entry, error) {
	if sz, ok := d.sizes[relPath]; ok {
		return driver.Entry{
			ID:      relPath,
			Path:    relPath,
			Name:    filepath.Base(relPath),
			Size:    sz,
			ModTime: time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local),
			IsDir:   false,
		}, nil
	}
	return d.FakeDriver.Stat(ctx, relPath)
}

func p504SnapshotNonDBFiles(t *testing.T, root string) map[string]int64 {
	t.Helper()
	files := make(map[string]int64)
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".db-wal") || strings.HasSuffix(name, ".db-shm") {
			return nil
		}
		info, iErr := d.Info()
		if iErr == nil {
			files[p] = info.Size()
		}
		return nil
	})
	return files
}

func TestAlbumTimelineAndEXIFCryptIsolation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()

	st, err := store.Open(ctx, filepath.Join(tmp, "p504.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sealer, _ := vault.NewMemorySealer()
	vl := vault.New(sealer)
	env, err := vl.InitNew("")
	if err != nil {
		t.Fatal(err)
	}
	_ = st.SaveVaultMeta(ctx, store.VaultMeta{
		HasMasterPwd: env.HasMasterPwd,
		WrappedDEK:   env.WrappedDEK,
		Nonce:        env.Nonce,
		Salt:         env.Salt,
	})

	v := vfs.New(vfs.Config{StagingDir: filepath.Join(tmp, "vfs-staging")})

	// 1. 构造 1 MiB JPEG 与支持 HTTP Range 的本地测试服务端，校验仅读取 <= 64 KiB
	const oneMiB = 1024 * 1024
	bigJPEG := p504BuildEXIFJPEG(binary.LittleEndian, p504ExifBuildOpts{
		makeStr:          "Fujifilm",
		modelStr:         "X-T5",
		orientation:      1,
		dateTimeOriginal: "2026:12:16 11:22:33",
		fNumberNum:       14,
		fNumberDen:       10,
		iso:              160,
		focalNum:         23,
		focalDen:         1,
	}, oneMiB)

	var servedBytes atomic.Int64
	rangeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := r.Header.Get("Range")
		if !strings.HasPrefix(rng, "bytes=") {
			// 必须在 Write 之前累计字节数，建立严格的 happens-before，防止客户端读完响应后立即断言读到 got=0。
			servedBytes.Add(int64(len(bigJPEG)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bigJPEG)
			return
		}
		parts := strings.Split(strings.TrimPrefix(rng, "bytes="), "-")
		start, _ := strconv.ParseInt(parts[0], 10, 64)
		end := int64(len(bigJPEG) - 1)
		if len(parts) > 1 && parts[1] != "" {
			if parsedEnd, pErr := strconv.ParseInt(parts[1], 10, 64); pErr == nil && parsedEnd < end {
				end = parsedEnd
			}
		}
		if start < 0 || start > end || start >= int64(len(bigJPEG)) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		slice := bigJPEG[start : end+1]
		// 必须在 Write 之前累计字节数，避免回环响应先行抵达客户端导致 servedBytes.Load() 读到 0。
		servedBytes.Add(int64(len(slice)))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(bigJPEG)))
		w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(slice)
	}))
	defer rangeSrv.Close()

	// 2. 挂载局部加密盘（/私密保险箱 加密，其余目录明文）
	rawDrv := fakedriver.New("acc-p504-album", "Quark", nil)
	_ = rawDrv.MakeDir(ctx, "/", "photos")
	_ = rawDrv.MakeDir(ctx, "/photos", "sub")

	photo1 := p504BuildEXIFJPEG(binary.LittleEndian, p504ExifBuildOpts{
		makeStr:          "Sony",
		modelStr:         "A7M4",
		dateTimeOriginal: "2026:12:16 18:00:00",
	}, 256)
	photo2 := p504BuildEXIFJPEG(binary.LittleEndian, p504ExifBuildOpts{
		makeStr:          "Sony",
		modelStr:         "A7M4",
		dateTimeOriginal: "2026:12:16 09:00:00",
	}, 256)
	dayOld := time.Date(2026, 12, 14, 15, 30, 0, 0, time.Local)
	dayNew := time.Date(2026, 12, 16, 8, 0, 0, 0, time.Local)

	_ = rawDrv.Put(ctx, "/photos", "morning.jpg", bytes.NewReader(photo2), int64(len(photo2)), dayNew)
	_ = rawDrv.Put(ctx, "/photos/sub", "evening.jpg", bytes.NewReader(photo1), int64(len(photo1)), dayOld)
	_ = rawDrv.Put(ctx, "/photos", "older.png", bytes.NewReader([]byte("\x89PNG\r\n\x1a\npng")), 12, dayOld)
	_ = rawDrv.Put(ctx, "/photos", "notes.txt", bytes.NewReader([]byte("readme")), 6, dayNew)

	rangeDrv := &p504HTTPRangeDriver{
		FakeDriver: rawDrv,
		remoteURLs: map[string]string{"/big.jpg": rangeSrv.URL + "/big.jpg"},
		sizes:      map[string]int64{"/big.jpg": int64(len(bigJPEG))},
	}

	salt, _ := vfs.GenerateCryptSalt()
	cd, err := vfs.NewCryptDriver(rangeDrv, vfs.CryptOptions{
		Passphrase:   "pass-p504-vault",
		Salt:         salt,
		EncryptNames: true,
		ScopePrefix:  "/私密保险箱",
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	secretPhoto := p504BuildEXIFJPEG(binary.BigEndian, p504ExifBuildOpts{
		makeStr:          "Leica",
		modelStr:         "Q3",
		orientation:      1,
		dateTimeOriginal: "2026:12:17 20:00:00",
		fNumberNum:       17,
		fNumberDen:       10,
		iso:              200,
		focalNum:         28,
		focalDen:         1,
	}, 256)
	if err := cd.Put(ctx, "/私密保险箱", "secret_photo.jpg", bytes.NewReader(secretPhoto), int64(len(secretPhoto)), time.Now()); err != nil {
		t.Fatal(err)
	}

	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-p504-album", Driver: "Quark", Label: "相册盘", Status: "ok"},
		store.Mount{ID: "mnt-p504-album", AccountID: "acc-p504-album", VFSPath: "/album", Profile: vfs.ProfileDocs},
		cd,
	)
	_ = st.SetPref(ctx, prefCryptMountPrefix+"mnt-p504-album", `{"enabled":true,"encrypt_names":true,"scope_prefix":"/私密保险箱"}`)

	// 3. 整盘加密盘，验证时间轴 0 条输出且 encrypted_isolated: true
	wholeRaw := fakedriver.New("acc-p504-whole", "Quark", nil)
	wholeSalt, _ := vfs.GenerateCryptSalt()
	wholeCD, err := vfs.NewCryptDriver(wholeRaw, vfs.CryptOptions{
		Passphrase:   "pass-p504-whole",
		Salt:         wholeSalt,
		EncryptNames: true,
		ScopePrefix:  "",
		KDF:          vfs.CryptKDFParams{Time: 1, MemoryKiB: 1024, Threads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = wholeCD.Put(ctx, "/", "vault_pic.jpg", bytes.NewReader(secretPhoto), int64(len(secretPhoto)), time.Now())
	s801SeedAccountAndMount(t, st, vl, v,
		store.Account{ID: "acc-p504-whole", Driver: "Quark", Label: "全加密盘", Status: "ok"},
		store.Mount{ID: "mnt-p504-whole", AccountID: "acc-p504-whole", VFSPath: "/whole", Profile: vfs.ProfileDocs},
		wholeCD,
	)

	srv, err := NewServer(Config{
		ListenAddr: "127.0.0.1:0",
		Store:      st,
		Vault:      vl,
		VFS:        v,
		Platform:   newS801MockPlatform(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(ctx) })

	// A. 1 MiB JPEG HTTP Range 仅读取 <= 64 KiB
	resp, raw := callS803API(t, srv, http.MethodGet, "/api/drives/acc-p504-album/exif?path=/big.jpg", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /exif 失败 %d: %s", resp.StatusCode, string(raw))
	}
	var exifResp struct {
		Exif      PhotoExifDTO `json:"exif"`
		Supported bool         `json:"supported"`
	}
	if err := json.Unmarshal(raw, &exifResp); err != nil {
		t.Fatal(err)
	}
	if !exifResp.Supported || exifResp.Exif.Make != "Fujifilm" || exifResp.Exif.Model != "X-T5" ||
		exifResp.Exif.FNumber != "f/1.4" || exifResp.Exif.FocalLength != "23mm" || exifResp.Exif.ISO != 160 {
		t.Fatalf("1 MiB JPEG EXIF 响应不符: %+v", exifResp)
	}
	if gotBytes := servedBytes.Load(); gotBytes <= 0 || gotBytes > exifMaxReadBytes {
		t.Fatalf("1 MiB JPEG 读取字节超出 64 KiB 限制: got=%d max=%d", gotBytes, exifMaxReadBytes)
	}

	// B. 非 JPEG (.png) 返回 supported: false
	resp, raw = callS803API(t, srv, http.MethodGet, "/api/drives/acc-p504-album/exif?path=/photos/older.png", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PNG /exif 期望 200，实际 %d", resp.StatusCode)
	}
	var pngExif struct {
		Supported bool `json:"supported"`
	}
	_ = json.Unmarshal(raw, &pngExif)
	if pngExif.Supported {
		t.Fatalf("PNG 不应报告 supported: true")
	}

	// C. 加密保险箱图片 /exif 仅内存解密，0 本地磁盘文件落盘
	beforeFiles := p504SnapshotNonDBFiles(t, tmp)
	resp, raw = callS803API(t, srv, http.MethodGet, "/api/drives/acc-p504-album/exif?path=/私密保险箱/secret_photo.jpg", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("加密图 /exif 期望 200，实际 %d: %s", resp.StatusCode, string(raw))
	}
	var secExif struct {
		Exif      PhotoExifDTO `json:"exif"`
		Supported bool         `json:"supported"`
	}
	_ = json.Unmarshal(raw, &secExif)
	if !secExif.Supported || secExif.Exif.Make != "Leica" || secExif.Exif.Model != "Q3" {
		t.Fatalf("加密图内存解密 EXIF 失败: %+v", secExif)
	}
	afterFiles := p504SnapshotNonDBFiles(t, tmp)
	if len(afterFiles) != len(beforeFiles) {
		t.Fatalf("加密图片调用 /exif 不得向磁盘写入任何缓存文件: before=%v after=%v", beforeFiles, afterFiles)
	}
	for k, sz := range afterFiles {
		if prevSz, ok := beforeFiles[k]; !ok || prevSz != sz {
			t.Fatalf("加密图片调用 /exif 出现磁盘写入变更: path=%s before=%d after=%d", k, prevSz, sz)
		}
	}

	// D. 相册时间轴按日倒序聚合且严格隔离私密保险箱（0 条密文图 + encrypted_isolated: true）
	// 先扫描根目录 "/" 验证 BFS 显式跳过 "/私密保险箱" 目录及内部密文图片
	respRoot, rawRoot := callS803API(t, srv, http.MethodGet, "/api/drives/acc-p504-album/album-timeline?dir=/", nil)
	if respRoot.StatusCode != http.StatusOK {
		t.Fatalf("GET /album-timeline?dir=/ 失败 %d: %s", respRoot.StatusCode, string(rawRoot))
	}
	var tlRootResp struct {
		Groups            []AlbumTimelineGroupDTO `json:"groups"`
		EncryptedIsolated bool                    `json:"encrypted_isolated"`
	}
	if err := json.Unmarshal(rawRoot, &tlRootResp); err != nil {
		t.Fatal(err)
	}
	if !tlRootResp.EncryptedIsolated || len(tlRootResp.Groups) != 2 {
		t.Fatalf("根目录时间轴应含 2 个明文日期组且 encrypted_isolated=true: %+v", tlRootResp)
	}
	for _, g := range tlRootResp.Groups {
		for _, it := range g.Items {
			if strings.Contains(it.Path, "私密保险箱") || strings.Contains(it.Name, "secret") {
				t.Fatalf("根目录时间轴泄漏加密作用域路径: %+v", it)
			}
		}
	}

	resp, raw = callS803API(t, srv, http.MethodGet, "/api/drives/acc-p504-album/album-timeline?dir=/photos", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /album-timeline 失败 %d: %s", resp.StatusCode, string(raw))
	}
	var tlResp struct {
		Groups            []AlbumTimelineGroupDTO `json:"groups"`
		EncryptedIsolated bool                    `json:"encrypted_isolated"`
	}
	if err := json.Unmarshal(raw, &tlResp); err != nil {
		t.Fatal(err)
	}
	if !tlResp.EncryptedIsolated {
		t.Fatalf("存在加密保险箱时 encrypted_isolated 应为 true")
	}
	if len(tlResp.Groups) != 2 {
		t.Fatalf("期望 2 个日期分组 (2026-12-16, 2026-12-14)，实际 %d: %+v", len(tlResp.Groups), tlResp.Groups)
	}
	if tlResp.Groups[0].DateKey != "2026-12-16" || tlResp.Groups[0].Label != "2026年12月16日" {
		t.Fatalf("首组日期应为 2026-12-16 / 2026年12月16日，实际: %+v", tlResp.Groups[0])
	}
	if tlResp.Groups[1].DateKey != "2026-12-14" || tlResp.Groups[1].Label != "2026年12月14日" {
		t.Fatalf("次组日期应为 2026-12-14 / 2026年12月14日，实际: %+v", tlResp.Groups[1])
	}
	// 2026-12-16 组内按拍摄时间倒序：evening.jpg (18:00) 在 morning.jpg (09:00) 之前
	if len(tlResp.Groups[0].Items) != 2 ||
		tlResp.Groups[0].Items[0].Name != "evening.jpg" ||
		tlResp.Groups[0].Items[1].Name != "morning.jpg" {
		t.Fatalf("2026-12-16 组内排序不符合倒序预期: %+v", tlResp.Groups[0].Items)
	}
	for _, g := range tlResp.Groups {
		for _, it := range g.Items {
			if strings.Contains(it.Path, "私密保险箱") || strings.Contains(it.Name, "secret") {
				t.Fatalf("时间轴泄漏加密作用域路径: %+v", it)
			}
		}
	}

	// E. 直接请求加密子目录或整盘加密盘均返回空分组与 encrypted_isolated: true
	resp, raw = callS803API(t, srv, http.MethodGet, "/api/drives/acc-p504-album/album-timeline?dir=/私密保险箱", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("访问加密子目录时间轴期望 200 空结果，实际 %d", resp.StatusCode)
	}
	_ = json.Unmarshal(raw, &tlResp)
	if !tlResp.EncryptedIsolated || len(tlResp.Groups) != 0 {
		t.Fatalf("加密子目录应返回空时间轴且 encrypted_isolated=true: %+v", tlResp)
	}

	resp, raw = callS803API(t, srv, http.MethodGet, "/api/drives/acc-p504-whole/album-timeline?dir=/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("全加密盘时间轴期望 200 空结果，实际 %d", resp.StatusCode)
	}
	_ = json.Unmarshal(raw, &tlResp)
	if !tlResp.EncryptedIsolated || len(tlResp.Groups) != 0 {
		t.Fatalf("全加密盘应返回空时间轴且 encrypted_isolated=true: %+v", tlResp)
	}

	// F. 拒绝 .. 越界 dir
	resp, _ = callS803API(t, srv, http.MethodGet, "/api/drives/acc-p504-album/album-timeline?dir=/../etc", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("包含 .. 的 dir 期望 400，实际 %d", resp.StatusCode)
	}
}
