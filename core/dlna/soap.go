package dlna

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defaultSOAPTimeout = 10 * time.Second
	maxSOAPRespBytes   = 512 * 1024
)

// Client 实现纯 Go 标准库 AVTransport:1 SOAP 遥控与媒体投屏客户端。
type Client struct {
	HTTPClient           *http.Client
	AllowLoopbackForTest bool
}

// PositionInfo 表示电视/渲染器返回的当前媒体总时长与已播放位置。
type PositionInfo struct {
	TrackDuration    string `json:"track_duration"`
	RelTime          string `json:"rel_time"`
	TrackDurationSec int    `json:"track_duration_sec"`
	RelTimeSec       int    `json:"rel_time_sec"`
}

func (c *Client) httpClient() *http.Client {
	if c != nil && c.HTTPClient != nil {
		return c.HTTPClient
	}
	allowLB := c != nil && c.AllowLoopbackForTest
	return newSafeHTTPClient(defaultSOAPTimeout, allowLB)
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

func formatRelTime(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

func parseUPnPDurationSec(raw string) int {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "NOT_IMPLEMENTED") {
		return 0
	}
	if dot := strings.IndexByte(trimmed, '.'); dot >= 0 {
		trimmed = trimmed[:dot]
	}
	parts := strings.Split(trimmed, ":")
	switch len(parts) {
	case 3:
		h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		s, err3 := strconv.Atoi(strings.TrimSpace(parts[2]))
		if err1 != nil || err2 != nil || err3 != nil || h < 0 || m < 0 || s < 0 {
			return 0
		}
		return h*3600 + m*60 + s
	case 2:
		m, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		s, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 != nil || err2 != nil || m < 0 || s < 0 {
			return 0
		}
		return m*60 + s
	default:
		return 0
	}
}

func buildDIDLLiteMetadata(mediaURL, title, mimeType, subtitleURL string) string {
	cleanMime := strings.TrimSpace(mimeType)
	if cleanMime == "" {
		cleanMime = "video/mp4"
	}
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		cleanTitle = "RockPan Media"
	}
	upnpClass := "object.item.videoItem.movie"
	if strings.HasPrefix(strings.ToLower(cleanMime), "audio/") {
		upnpClass = "object.item.audioItem.musicTrack"
	}

	var b strings.Builder
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:sec="http://www.sec.co.kr/">`)
	b.WriteString(`<item id="0" parentID="-1" restricted="1">`)
	b.WriteString(`<dc:title>`)
	b.WriteString(xmlEscape(cleanTitle))
	b.WriteString(`</dc:title>`)
	b.WriteString(`<upnp:class>`)
	b.WriteString(upnpClass)
	b.WriteString(`</upnp:class>`)
	b.WriteString(`<res protocolInfo="http-get:*:`)
	b.WriteString(xmlEscape(cleanMime))
	b.WriteString(`:*">`)
	b.WriteString(xmlEscape(mediaURL))
	b.WriteString(`</res>`)
	if cleanSub := strings.TrimSpace(subtitleURL); cleanSub != "" {
		escapedSub := xmlEscape(cleanSub)
		b.WriteString(`<res protocolInfo="http-get:*:text/vtt:*">`)
		b.WriteString(escapedSub)
		b.WriteString(`</res>`)
		b.WriteString(`<sec:CaptionInfoEx sec:type="vtt">`)
		b.WriteString(escapedSub)
		b.WriteString(`</sec:CaptionInfoEx>`)
	}
	b.WriteString(`</item></DIDL-Lite>`)
	return b.String()
}

func wrapSOAPEnvelope(actionBody string) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	b.WriteString(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">`)
	b.WriteString(`<s:Body>`)
	b.WriteString(actionBody)
	b.WriteString(`</s:Body></s:Envelope>`)
	return []byte(b.String())
}

func (c *Client) doSOAP(ctx context.Context, controlURL, action, bodyXML string) ([]byte, error) {
	allowLB := c != nil && c.AllowLoopbackForTest
	validatedURL, _, err := ValidateControlURL(controlURL, allowLB)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	payload := wrapSOAPEnvelope(bodyXML)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, validatedURL.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPACTION", fmt.Sprintf(`"%s#%s"`, avTransportURN, action))

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("dlna: %s 请求失败: %w", action, err)
	}
	respBody, rdErr := io.ReadAll(io.LimitReader(resp.Body, maxSOAPRespBytes))
	_ = resp.Body.Close()
	if rdErr != nil {
		return nil, fmt.Errorf("dlna: 读取 %s 响应失败: %w", action, rdErr)
	}

	faultDesc := extractSOAPFault(respBody)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if faultDesc != "" {
			return nil, fmt.Errorf("dlna: %s 返回 %d (%s)", action, resp.StatusCode, faultDesc)
		}
		return nil, fmt.Errorf("dlna: %s 返回异常状态 %d", action, resp.StatusCode)
	}
	if faultDesc != "" {
		return nil, fmt.Errorf("dlna: %s 设备报错: %s", action, faultDesc)
	}
	return respBody, nil
}

func extractSOAPFault(xmlBytes []byte) string {
	if len(xmlBytes) == 0 {
		return ""
	}
	dec := xml.NewDecoder(bytes.NewReader(xmlBytes))
	var faultStr, errDesc, errCode string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch strings.ToLower(se.Name.Local) {
		case "errordescription":
			var v string
			if dec.DecodeElement(&v, &se) == nil {
				errDesc = strings.TrimSpace(v)
			}
		case "errorcode":
			var v string
			if dec.DecodeElement(&v, &se) == nil {
				errCode = strings.TrimSpace(v)
			}
		case "faultstring":
			var v string
			if dec.DecodeElement(&v, &se) == nil {
				faultStr = strings.TrimSpace(v)
			}
		}
	}
	if errDesc != "" {
		if errCode != "" {
			return errCode + " " + errDesc
		}
		return errDesc
	}
	return faultStr
}

// SetAVTransportURI 向渲染器投送媒体流 URL、DIDL-Lite 元数据及可选外挂 WebVTT 字幕地址。
func (c *Client) SetAVTransportURI(ctx context.Context, controlURL, mediaURL, title, mimeType, subtitleURL string) error {
	allowLB := c != nil && c.AllowLoopbackForTest
	if _, _, err := ValidateControlURL(controlURL, allowLB); err != nil {
		return err
	}
	cleanMedia := strings.TrimSpace(mediaURL)
	if cleanMedia == "" {
		return errors.New("dlna: 媒体流地址不能为空")
	}
	didl := buildDIDLLiteMetadata(cleanMedia, title, mimeType, subtitleURL)
	actionBody := fmt.Sprintf(
		`<u:SetAVTransportURI xmlns:u="%s"><InstanceID>0</InstanceID><CurrentURI>%s</CurrentURI><CurrentURIMetaData>%s</CurrentURIMetaData></u:SetAVTransportURI>`,
		avTransportURN,
		xmlEscape(cleanMedia),
		xmlEscape(didl),
	)
	_, err := c.doSOAP(ctx, controlURL, "SetAVTransportURI", actionBody)
	return err
}

// Play 触发渲染器按 1x 正常倍速开始/恢复播放。
func (c *Client) Play(ctx context.Context, controlURL string) error {
	actionBody := fmt.Sprintf(
		`<u:Play xmlns:u="%s"><InstanceID>0</InstanceID><Speed>1</Speed></u:Play>`,
		avTransportURN,
	)
	_, err := c.doSOAP(ctx, controlURL, "Play", actionBody)
	return err
}

// Pause 暂停当前投屏播放。
func (c *Client) Pause(ctx context.Context, controlURL string) error {
	actionBody := fmt.Sprintf(
		`<u:Pause xmlns:u="%s"><InstanceID>0</InstanceID></u:Pause>`,
		avTransportURN,
	)
	_, err := c.doSOAP(ctx, controlURL, "Pause", actionBody)
	return err
}

// Stop 停止当前投屏播放会话。
func (c *Client) Stop(ctx context.Context, controlURL string) error {
	actionBody := fmt.Sprintf(
		`<u:Stop xmlns:u="%s"><InstanceID>0</InstanceID></u:Stop>`,
		avTransportURN,
	)
	_, err := c.doSOAP(ctx, controlURL, "Stop", actionBody)
	return err
}

// Seek 跳转至指定相对秒数位置（REL_TIME HH:MM:SS）。
func (c *Client) Seek(ctx context.Context, controlURL string, positionSec int) error {
	target := formatRelTime(positionSec)
	actionBody := fmt.Sprintf(
		`<u:Seek xmlns:u="%s"><InstanceID>0</InstanceID><Unit>REL_TIME</Unit><Target>%s</Target></u:Seek>`,
		avTransportURN,
		target,
	)
	_, err := c.doSOAP(ctx, controlURL, "Seek", actionBody)
	return err
}

// GetPositionInfo 查询渲染器当前媒体总时长与已播放时间位置。
func (c *Client) GetPositionInfo(ctx context.Context, controlURL string) (PositionInfo, error) {
	actionBody := fmt.Sprintf(
		`<u:GetPositionInfo xmlns:u="%s"><InstanceID>0</InstanceID></u:GetPositionInfo>`,
		avTransportURN,
	)
	respBody, err := c.doSOAP(ctx, controlURL, "GetPositionInfo", actionBody)
	if err != nil {
		return PositionInfo{}, err
	}

	var info PositionInfo
	dec := xml.NewDecoder(bytes.NewReader(respBody))
	for {
		tok, dErr := dec.Token()
		if dErr != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch strings.ToLower(se.Name.Local) {
		case "trackduration":
			var v string
			if dec.DecodeElement(&v, &se) == nil {
				info.TrackDuration = strings.TrimSpace(v)
				info.TrackDurationSec = parseUPnPDurationSec(info.TrackDuration)
			}
		case "reltime":
			var v string
			if dec.DecodeElement(&v, &se) == nil {
				info.RelTime = strings.TrimSpace(v)
				info.RelTimeSec = parseUPnPDurationSec(info.RelTime)
			}
		}
	}
	return info, nil
}
