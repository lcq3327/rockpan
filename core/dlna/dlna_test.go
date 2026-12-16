package dlna

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestValidateControlURL(t *testing.T) {
	blockedProd := []string{
		"",
		"   ",
		"http://8.8.8.8:8200/ctl",
		"http://1.1.1.1/ctl",
		"http://169.254.169.254/latest/meta-data/",
		"http://169.254.10.20:8080/ctl",
		"http://127.0.0.1:8730/ctl",
		"http://127.0.0.2:9000/ctl",
		"http://localhost:8730/ctl",
		"http://[::1]:8730/ctl",
		"http://0.0.0.0:1900/ctl",
		"http://[::]:1900/ctl",
		"https://evil.com/ctl",
		"https://192.168.1.50/ctl",
		"ftp://192.168.1.50/ctl",
		"http://user:pass@192.168.1.50/ctl",
	}
	for _, raw := range blockedProd {
		if u, ip, err := ValidateControlURL(raw, false); err == nil {
			t.Fatalf("期望拦截 %q，实际放行 url=%v ip=%q", raw, u, ip)
		}
	}

	allowedProd := []struct {
		raw    string
		wantIP string
	}{
		{"http://192.168.1.50:49152/upnp/control/AVTransport1", "192.168.1.50"},
		{"http://10.0.0.5:8200/ctl", "10.0.0.5"},
		{"http://172.16.2.3:1400/MediaRenderer/AVTransport/Control", "172.16.2.3"},
		{"http://100.64.1.2:8200/ctl", "100.64.1.2"},
		{"HTTP://192.168.31.88/ctl", "192.168.31.88"},
	}
	for _, tc := range allowedProd {
		u, ip, err := ValidateControlURL(tc.raw, false)
		if err != nil {
			t.Fatalf("期望放行 %q，实际失败: %v", tc.raw, err)
		}
		if ip != tc.wantIP || u.Scheme != "http" {
			t.Fatalf("ValidateControlURL(%q) = (%v, %q), wantIP=%q", tc.raw, u, ip, tc.wantIP)
		}
	}

	// 仅在显式测试开关打开时允许 loopback
	if _, ip, err := ValidateControlURL("http://127.0.0.1:12345/ctl", true); err != nil || ip != "127.0.0.1" {
		t.Fatalf("allowLoopbackForTest=true 期望放行 127.0.0.1，实际 ip=%q err=%v", ip, err)
	}
	if _, _, err := ValidateControlURL("http://169.254.169.254/ctl", true); err == nil {
		t.Fatal("即使在测试模式下也必须拦截云元数据地址 169.254.169.254")
	}
}

func TestParseDeviceDescription(t *testing.T) {
	descXML := []byte(`<?xml version="1.0" encoding="utf-8"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <URLBase>http://192.168.1.50:49152</URLBase>
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>客厅智能电视</friendlyName>
    <UDN>uuid:tv-living-room-001</UDN>
    <deviceList>
      <device>
        <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
        <serviceList>
          <service>
            <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
            <serviceId>urn:upnp-org:serviceId:AVTransport</serviceId>
            <controlURL>/upnp/control/AVTransport1</controlURL>
          </service>
        </serviceList>
      </device>
    </deviceList>
  </device>
</root>`)

	dev, err := ParseDeviceDescription("http://192.168.1.50:49152/description.xml", descXML, false)
	if err != nil {
		t.Fatalf("ParseDeviceDescription 失败: %v", err)
	}
	if dev.UDN != "uuid:tv-living-room-001" {
		t.Fatalf("UDN=%q, want uuid:tv-living-room-001", dev.UDN)
	}
	if dev.FriendlyName != "客厅智能电视" {
		t.Fatalf("FriendlyName=%q, want 客厅智能电视", dev.FriendlyName)
	}
	if dev.ControlURL != "http://192.168.1.50:49152/upnp/control/AVTransport1" {
		t.Fatalf("ControlURL=%q", dev.ControlURL)
	}
	if dev.HostIP != "192.168.1.50" {
		t.Fatalf("HostIP=%q, want 192.168.1.50", dev.HostIP)
	}

	// 恶意设备描述 XML 试图把 controlURL 指向云元数据地址时必须被拦截
	evilXML := []byte(`<?xml version="1.0"?>
<root>
  <device>
    <friendlyName>EvilTV</friendlyName>
    <UDN>uuid:evil</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <controlURL>http://169.254.169.254/latest/meta-data/</controlURL>
      </service>
    </serviceList>
  </device>
</root>`)
	if _, err := ParseDeviceDescription("http://192.168.1.50:49152/description.xml", evilXML, false); err == nil {
		t.Fatal("恶意描述 XML 指向 169.254.169.254 必须被拦截")
	}
}

func TestSOAPClientAVTransportLifecycle(t *testing.T) {
	type soapRecord struct {
		Action string
		Body   string
	}
	var (
		mu      sync.Mutex
		records []soapRecord
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		actionHdr := r.Header.Get("SOAPACTION")

		mu.Lock()
		records = append(records, soapRecord{Action: actionHdr, Body: string(raw)})
		mu.Unlock()

		w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
		switch {
		case strings.Contains(actionHdr, "#SetAVTransportURI"):
			_, _ = io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:SetAVTransportURIResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"></u:SetAVTransportURIResponse></s:Body></s:Envelope>`)
		case strings.Contains(actionHdr, "#Play"):
			_, _ = io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:PlayResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"></u:PlayResponse></s:Body></s:Envelope>`)
		case strings.Contains(actionHdr, "#Pause"):
			_, _ = io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:PauseResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"></u:PauseResponse></s:Body></s:Envelope>`)
		case strings.Contains(actionHdr, "#Seek"):
			_, _ = io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:SeekResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"></u:SeekResponse></s:Body></s:Envelope>`)
		case strings.Contains(actionHdr, "#Stop"):
			_, _ = io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:StopResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"></u:StopResponse></s:Body></s:Envelope>`)
		case strings.Contains(actionHdr, "#GetPositionInfo"):
			_, _ = io.WriteString(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetPositionInfoResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"><Track>1</Track><TrackDuration>01:02:03</TrackDuration><RelTime>00:05:12</RelTime></u:GetPositionInfoResponse></s:Body></s:Envelope>`)
		default:
			http.Error(w, "unknown soap action", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	controlURL := srv.URL + "/upnp/control/AVTransport1"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. 生产模式下客户端（AllowLoopbackForTest=false）不得向 loopback 发送 SOAP 请求
	prodClient := &Client{AllowLoopbackForTest: false}
	if err := prodClient.Play(ctx, controlURL); err == nil {
		t.Fatal("生产模式下 AllowLoopbackForTest=false 必须拦截回环 SOAP 请求")
	}

	// 2. 测试模式执行完整生命周期：SetAVTransportURI -> Play -> Pause -> Seek -> GetPositionInfo -> Stop
	testClient := &Client{AllowLoopbackForTest: true}
	mediaURL := "http://192.168.1.20:54321/s/1799999999/deadbeef/media/tok1"
	subURL := "http://192.168.1.20:54321/s/1799999999/cafebabe/sub/sub1.vtt"
	title := `测试电影 & <1080P>`

	if err := testClient.SetAVTransportURI(ctx, controlURL, mediaURL, title, "video/mp4", subURL); err != nil {
		t.Fatalf("SetAVTransportURI 失败: %v", err)
	}
	if err := testClient.Play(ctx, controlURL); err != nil {
		t.Fatalf("Play 失败: %v", err)
	}
	if err := testClient.Pause(ctx, controlURL); err != nil {
		t.Fatalf("Pause 失败: %v", err)
	}
	if err := testClient.Seek(ctx, controlURL, 312); err != nil {
		t.Fatalf("Seek 失败: %v", err)
	}
	pos, err := testClient.GetPositionInfo(ctx, controlURL)
	if err != nil {
		t.Fatalf("GetPositionInfo 失败: %v", err)
	}
	if pos.TrackDuration != "01:02:03" || pos.TrackDurationSec != 3723 {
		t.Fatalf("TrackDuration 解析错误: %+v", pos)
	}
	if pos.RelTime != "00:05:12" || pos.RelTimeSec != 312 {
		t.Fatalf("RelTime 解析错误: %+v", pos)
	}
	if err := testClient.Stop(ctx, controlURL); err != nil {
		t.Fatalf("Stop 失败: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(records) != 6 {
		t.Fatalf("收到 SOAP 请求数=%d, want 6", len(records))
	}

	setReq := records[0]
	if setReq.Action != fmt.Sprintf(`"%s#SetAVTransportURI"`, avTransportURN) {
		t.Fatalf("SetAVTransportURI SOAPACTION=%q", setReq.Action)
	}

	// 反序列化 SetAVTransportURI 请求并校验 DIDL-Lite 元数据与外挂 WebVTT 字幕声明
	var env struct {
		Body struct {
			Set struct {
				CurrentURI         string `xml:"CurrentURI"`
				CurrentURIMetaData string `xml:"CurrentURIMetaData"`
			} `xml:"SetAVTransportURI"`
		} `xml:"Body"`
	}
	if err := xml.Unmarshal([]byte(setReq.Body), &env); err != nil {
		t.Fatalf("解析 SetAVTransportURI SOAP XML 失败: %v\nbody=%s", err, setReq.Body)
	}
	if env.Body.Set.CurrentURI != mediaURL {
		t.Fatalf("CurrentURI=%q, want %q", env.Body.Set.CurrentURI, mediaURL)
	}
	didl := env.Body.Set.CurrentURIMetaData
	for _, mustContain := range []string{
		"DIDL-Lite",
		"测试电影 &amp; &lt;1080P&gt;",
		mediaURL,
		`protocolInfo="http-get:*:text/vtt:*"`,
		`sec:CaptionInfoEx`,
		subURL,
	} {
		if !strings.Contains(didl, mustContain) {
			t.Fatalf("DIDL-Lite 缺少 %q:\n%s", mustContain, didl)
		}
	}

	if !strings.Contains(records[1].Body, "<Speed>1</Speed>") {
		t.Fatalf("Play 缺少 Speed=1: %s", records[1].Body)
	}
	if !strings.Contains(records[3].Body, "<Unit>REL_TIME</Unit>") || !strings.Contains(records[3].Body, "<Target>00:05:12</Target>") {
		t.Fatalf("Seek 参数错误: %s", records[3].Body)
	}
}
