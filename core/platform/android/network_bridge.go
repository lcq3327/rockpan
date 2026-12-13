package android

import (
	"strings"

	"github.com/lcq3327/rockpan/core/xfer"
)

// Android 宿主上报给 Go 核心的标准化网络类型枚举（S7-03 仅 Wi-Fi 守卫使用）。
const (
	NetworkTypeWiFi     = "wifi"
	NetworkTypeCellular = "cellular"
	NetworkTypeEthernet = "ethernet"
	NetworkTypeNone     = "none"
	NetworkTypeUnknown  = "unknown"
)

// NetworkStateSnapshot 描述经 JNI 同步后的当前网络类型与仅 Wi-Fi 策略结果。
type NetworkStateSnapshot struct {
	WifiOnly        bool   `json:"wifi_only"`
	NetworkType     string `json:"network_type"`
	Metered         bool   `json:"metered"`
	PausedByNetwork bool   `json:"paused_by_network"`
}

func normalizeAndroidNetType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case NetworkTypeWiFi, "wi-fi":
		return NetworkTypeWiFi
	case NetworkTypeCellular, "mobile", "4g", "5g":
		return NetworkTypeCellular
	case NetworkTypeEthernet, "eth":
		return NetworkTypeEthernet
	case NetworkTypeNone, "offline":
		return NetworkTypeNone
	default:
		return NetworkTypeUnknown
	}
}

func handleSetNetworkBridge(eng *xfer.Engine, req BridgeRequest) string {
	netType := normalizeAndroidNetType(req.NetworkType)
	metered := netType == NetworkTypeCellular
	if req.IsMetered != nil {
		metered = *req.IsMetered
	}
	if eng == nil {
		return marshalOK(NetworkStateSnapshot{
			NetworkType: netType,
			Metered:     metered,
		})
	}
	pol := eng.SetNetworkState(netType, metered)
	return marshalOK(NetworkStateSnapshot{
		WifiOnly:        pol.WifiOnly,
		NetworkType:     pol.NetworkType,
		Metered:         pol.Metered,
		PausedByNetwork: pol.PausedByNetwork,
	})
}
