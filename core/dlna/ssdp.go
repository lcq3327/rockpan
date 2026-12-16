// Package dlna 实现基于 Go 标准库的局域网 DLNA/UPnP 设备发现（SSDP）与播放控制（AVTransport SOAP），
// 并对全部描述拉取与控制端 URL 施加私网边界与抗 DNS Rebinding SSRF 守卫。
package dlna

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ssdpMulticastAddr   = "239.255.255.250:1900"
	defaultDiscoverWait = 2500 * time.Millisecond
	maxDescXMLBytes     = 1024 * 1024
	avTransportURN      = "urn:schemas-upnp-org:service:AVTransport:1"
	mediaRendererURN    = "urn:schemas-upnp-org:device:MediaRenderer:1"
)

var (
	prefixRFC1918_10  = netip.MustParsePrefix("10.0.0.0/8")
	prefixRFC1918_172 = netip.MustParsePrefix("172.16.0.0/12")
	prefixRFC1918_192 = netip.MustParsePrefix("192.168.0.0/16")
	prefixCGNAT100    = netip.MustParsePrefix("100.64.0.0/10")
)

// Device 描述已通过私网安全校验且支持 AVTransport:1 控制的局域网 DLNA 渲染器。
type Device struct {
	UDN          string `json:"udn"`
	FriendlyName string `json:"friendly_name"`
	ControlURL   string `json:"control_url"`
	HostIP       string `json:"host_ip"`
}

func isAllowedDLNAIP(ip netip.Addr, allowLoopbackForTest bool) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if ip.IsLoopback() {
		return allowLoopbackForTest
	}
	if !ip.Is4() {
		return false
	}
	return prefixRFC1918_10.Contains(ip) ||
		prefixRFC1918_172.Contains(ip) ||
		prefixRFC1918_192.Contains(ip) ||
		prefixCGNAT100.Contains(ip)
}

// ValidateControlURL 严格校验 DLNA 描述/控制 URL，仅放行 http 协议及 RFC1918 私网 / Tailscale CGNAT 地址，
// 拦截公网 IP、云元数据（169.254.0.0/16）、未指定地址与生产环境回环地址。
func ValidateControlURL(rawURL string, allowLoopbackForTest bool) (*url.URL, string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, "", errors.New("dlna: 控制地址不能为空")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, "", fmt.Errorf("dlna: 控制地址格式非法: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "http") {
		return nil, "", fmt.Errorf("dlna: 仅允许 http 协议（拒绝 %q）", u.Scheme)
	}
	u.Scheme = "http"
	if u.User != nil {
		return nil, "", errors.New("dlna: 控制地址禁止携带用户信息")
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return nil, "", errors.New("dlna: 控制地址缺少主机名")
	}
	if portStr := strings.TrimSpace(u.Port()); portStr != "" {
		p, pErr := strconv.Atoi(portStr)
		if pErr != nil || p < 1 || p > 65535 {
			return nil, "", fmt.Errorf("dlna: 非法端口 %q", portStr)
		}
	}

	if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
		unmapped := ip.Unmap()
		if !isAllowedDLNAIP(unmapped, allowLoopbackForTest) {
			return nil, "", fmt.Errorf("dlna: 安全拦截，目标 IP %s 不在允许的局域网私网范围内", unmapped.String())
		}
		return u, unmapped.String(), nil
	}

	lowerHost := strings.ToLower(host)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") {
		if !allowLoopbackForTest {
			return nil, "", errors.New("dlna: 安全拦截，生产环境禁止访问回环地址")
		}
		return u, "127.0.0.1", nil
	}

	resCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ips, lookupErr := net.DefaultResolver.LookupNetIP(resCtx, "ip", host)
	if lookupErr != nil || len(ips) == 0 {
		return nil, "", fmt.Errorf("dlna: 无法解析设备主机名 %q", host)
	}
	var chosen string
	for _, resolved := range ips {
		unmapped := resolved.Unmap()
		if !isAllowedDLNAIP(unmapped, allowLoopbackForTest) {
			return nil, "", fmt.Errorf("dlna: 安全拦截，主机名 %q 解析到非私网地址 %s", host, unmapped.String())
		}
		if chosen == "" || (unmapped.Is4() && !strings.Contains(chosen, ".")) {
			chosen = unmapped.String()
		}
	}
	if chosen == "" {
		return nil, "", fmt.Errorf("dlna: 主机名 %q 未解析出可用私网地址", host)
	}
	return u, chosen, nil
}

func newSafeHTTPClient(timeout time.Duration, allowLoopbackForTest bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   3 * time.Second,
		KeepAlive: 15 * time.Second,
	}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			cleanHost := strings.Trim(strings.TrimSpace(host), "[]")
			if ip, parseErr := netip.ParseAddr(cleanHost); parseErr == nil {
				unmapped := ip.Unmap()
				if !isAllowedDLNAIP(unmapped, allowLoopbackForTest) {
					return nil, fmt.Errorf("dlna: 拨号拦截，禁止连接非私网地址 %s", unmapped.String())
				}
				return dialer.DialContext(ctx, network, net.JoinHostPort(unmapped.String(), port))
			}

			ips, lookupErr := net.DefaultResolver.LookupNetIP(ctx, "ip", cleanHost)
			if lookupErr != nil {
				return nil, lookupErr
			}
			allowed := make([]string, 0, len(ips))
			for _, resolved := range ips {
				unmapped := resolved.Unmap()
				if !isAllowedDLNAIP(unmapped, allowLoopbackForTest) {
					return nil, fmt.Errorf("dlna: DNS Rebinding 防护拦截非私网地址 %s", unmapped.String())
				}
				allowed = append(allowed, unmapped.String())
			}
			if len(allowed) == 0 {
				return nil, errors.New("dlna: 未解析到允许的私网目标地址")
			}
			var lastErr error
			for _, ipStr := range allowed {
				conn, dErr := dialer.DialContext(ctx, network, net.JoinHostPort(ipStr, port))
				if dErr == nil {
					return conn, nil
				}
				lastErr = dErr
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("dlna: 重定向次数过多")
			}
			_, _, err := ValidateControlURL(req.URL.String(), allowLoopbackForTest)
			return err
		},
	}
}

type upnpRootXML struct {
	URLBase string        `xml:"URLBase"`
	Device  upnpDeviceXML `xml:"device"`
}

type upnpDeviceXML struct {
	DeviceType   string          `xml:"deviceType"`
	FriendlyName string          `xml:"friendlyName"`
	UDN          string          `xml:"UDN"`
	Services     []upnpService   `xml:"serviceList>service"`
	Devices      []upnpDeviceXML `xml:"deviceList>device"`
}

type upnpService struct {
	ServiceType string `xml:"serviceType"`
	ServiceID   string `xml:"serviceId"`
	ControlURL  string `xml:"controlURL"`
}

func findAVTransportDevice(dev upnpDeviceXML, parentName, parentUDN string) (name, udn, controlRel string, ok bool) {
	curName := strings.TrimSpace(dev.FriendlyName)
	if curName == "" {
		curName = parentName
	}
	curUDN := strings.TrimSpace(dev.UDN)
	if curUDN == "" {
		curUDN = parentUDN
	}
	for _, svc := range dev.Services {
		st := strings.TrimSpace(svc.ServiceType)
		if strings.EqualFold(st, avTransportURN) || strings.HasPrefix(strings.ToLower(st), "urn:schemas-upnp-org:service:avtransport:") {
			ctl := strings.TrimSpace(svc.ControlURL)
			if ctl != "" {
				return curName, curUDN, ctl, true
			}
		}
	}
	for _, sub := range dev.Devices {
		if n, u, c, found := findAVTransportDevice(sub, curName, curUDN); found {
			return n, u, c, true
		}
	}
	return "", "", "", false
}

// ParseDeviceDescription 解析 UPnP 设备描述 XML，结合 LOCATION/URLBase 计算绝对 controlURL 并施加私网 SSRF 校验。
func ParseDeviceDescription(locationURL string, xmlBody []byte, allowLoopbackForTest bool) (*Device, error) {
	locParsed, locHostIP, err := ValidateControlURL(locationURL, allowLoopbackForTest)
	if err != nil {
		return nil, err
	}

	var root upnpRootXML
	if err := xml.Unmarshal(xmlBody, &root); err != nil {
		return nil, fmt.Errorf("dlna: 解析设备描述 XML 失败: %w", err)
	}

	friendlyName, udn, rawControl, found := findAVTransportDevice(root.Device, "", "")
	if !found {
		return nil, errors.New("dlna: 设备未提供 AVTransport:1 服务")
	}

	baseURL := locParsed
	if ub := strings.TrimSpace(root.URLBase); ub != "" {
		if ubParsed, _, ubErr := ValidateControlURL(ub, allowLoopbackForTest); ubErr == nil {
			baseURL = ubParsed
		}
	}

	relRef, err := url.Parse(rawControl)
	if err != nil {
		return nil, fmt.Errorf("dlna: 非法的 controlURL %q: %w", rawControl, err)
	}
	resolved := baseURL.ResolveReference(relRef)
	validatedCtl, ctlHostIP, err := ValidateControlURL(resolved.String(), allowLoopbackForTest)
	if err != nil {
		return nil, err
	}

	if friendlyName == "" {
		friendlyName = "DLNA 媒体设备 (" + ctlHostIP + ")"
	}
	if udn == "" {
		udn = "dlna:" + ctlHostIP + ":" + validatedCtl.Port()
	}
	if ctlHostIP == "" {
		ctlHostIP = locHostIP
	}

	return &Device{
		UDN:          udn,
		FriendlyName: friendlyName,
		ControlURL:   validatedCtl.String(),
		HostIP:       ctlHostIP,
	}, nil
}

func buildMSearchPacket(searchTarget string) []byte {
	var b strings.Builder
	b.WriteString("M-SEARCH * HTTP/1.1\r\n")
	b.WriteString("HOST: ")
	b.WriteString(ssdpMulticastAddr)
	b.WriteString("\r\n")
	b.WriteString(`MAN: "ssdp:discover"`)
	b.WriteString("\r\n")
	b.WriteString("MX: 2\r\n")
	b.WriteString("ST: ")
	b.WriteString(searchTarget)
	b.WriteString("\r\n")
	b.WriteString("USER-AGENT: RockPan/1.0 UPnP/1.1\r\n\r\n")
	return []byte(b.String())
}

func parseSSDPLocation(pkt []byte) string {
	scanner := bufio.NewScanner(bytes.NewReader(pkt))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(parts[0]), "LOCATION") {
			return strings.TrimSpace(parts[1])
		}
	}
	return ""
}

func localPrivateSSDPIPs() []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []net.IP
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, aErr := ifc.Addrs()
		if aErr != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil {
				continue
			}
			v4 := ip.To4()
			if v4 == nil {
				continue
			}
			na, ok := netip.AddrFromSlice(v4)
			if !ok || !isAllowedDLNAIP(na, false) {
				continue
			}
			s := na.String()
			if !seen[s] {
				seen[s] = true
				out = append(out, v4)
			}
		}
	}
	return out
}

// Discover 通过局域网 UDP 组播 239.255.255.250:1900 发现支持 AVTransport:1 的媒体渲染器并并发拉取描述 XML。
func Discover(ctx context.Context, timeout time.Duration) ([]Device, error) {
	if timeout <= 0 {
		timeout = defaultDiscoverWait
	}
	if ctx == nil {
		ctx = context.Background()
	}
	discCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	mcastAddr, err := net.ResolveUDPAddr("udp4", ssdpMulticastAddr)
	if err != nil {
		return []Device{}, err
	}

	var conns []*net.UDPConn
	for _, ip := range localPrivateSSDPIPs() {
		c, lErr := net.ListenUDP("udp4", &net.UDPAddr{IP: ip, Port: 0})
		if lErr == nil {
			conns = append(conns, c)
		}
	}
	if len(conns) == 0 {
		c, lErr := net.ListenUDP("udp4", &net.UDPAddr{Port: 0})
		if lErr != nil {
			return []Device{}, lErr
		}
		conns = append(conns, c)
	}
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()

	searchTargets := []string{mediaRendererURN, avTransportURN}
	sentAny := false
	for _, c := range conns {
		for _, st := range searchTargets {
			if _, wErr := c.WriteToUDP(buildMSearchPacket(st), mcastAddr); wErr == nil {
				sentAny = true
			}
		}
	}
	if !sentAny {
		return []Device{}, nil
	}

	readWait := timeout - 400*time.Millisecond
	if readWait < 400*time.Millisecond {
		readWait = timeout
	}
	readDeadline := time.Now().Add(readWait)
	if ctxDeadline, hasDeadline := discCtx.Deadline(); hasDeadline && ctxDeadline.Before(readDeadline) {
		readDeadline = ctxDeadline
	}

	locCh := make(chan string, 32)
	var readWG sync.WaitGroup
	for _, c := range conns {
		readWG.Add(1)
		go func(conn *net.UDPConn) {
			defer readWG.Done()
			_ = conn.SetReadDeadline(readDeadline)
			buf := make([]byte, 8192)
			for {
				n, _, rErr := conn.ReadFromUDP(buf)
				if n > 0 {
					if loc := parseSSDPLocation(buf[:n]); loc != "" {
						select {
						case locCh <- loc:
						case <-discCtx.Done():
							return
						}
					}
				}
				if rErr != nil {
					return
				}
			}
		}(c)
	}
	go func() {
		readWG.Wait()
		close(locCh)
	}()

	httpClient := newSafeHTTPClient(1500*time.Millisecond, false)
	seenLocs := make(map[string]bool)
	var fetchWG sync.WaitGroup
	var devMu sync.Mutex
	byKey := make(map[string]Device)

	for loc := range locCh {
		if seenLocs[loc] {
			continue
		}
		seenLocs[loc] = true
		if _, _, vErr := ValidateControlURL(loc, false); vErr != nil {
			continue
		}
		fetchWG.Add(1)
		go func(targetLoc string) {
			defer fetchWG.Done()
			req, rErr := http.NewRequestWithContext(discCtx, http.MethodGet, targetLoc, nil)
			if rErr != nil {
				return
			}
			resp, dErr := httpClient.Do(req)
			if dErr != nil {
				return
			}
			body, rdErr := io.ReadAll(io.LimitReader(resp.Body, maxDescXMLBytes))
			_ = resp.Body.Close()
			if rdErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
				return
			}
			dev, pErr := ParseDeviceDescription(targetLoc, body, false)
			if pErr != nil || dev == nil {
				return
			}
			key := dev.UDN
			if key == "" {
				key = dev.ControlURL
			}
			devMu.Lock()
			byKey[key] = *dev
			devMu.Unlock()
		}(loc)
	}
	fetchWG.Wait()

	devices := make([]Device, 0, len(byKey))
	for _, d := range byKey {
		devices = append(devices, d)
	}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].FriendlyName != devices[j].FriendlyName {
			return devices[i].FriendlyName < devices[j].FriendlyName
		}
		if devices[i].HostIP != devices[j].HostIP {
			return devices[i].HostIP < devices[j].HostIP
		}
		return devices[i].ControlURL < devices[j].ControlURL
	})
	return devices, nil
}
