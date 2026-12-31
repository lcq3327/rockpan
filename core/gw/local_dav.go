package gw

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
)

const (
	// DefaultLocalDAVPort 为免 Root 本机固定回环 WebDAV 服务的默认监听端口（仅绑定 127.0.0.1）。
	DefaultLocalDAVPort = 8730
	minLocalDAVPort     = 1024
	maxLocalDAVPort     = 65535
)

// LocalDAVStatus 描述本机固定回环 WebDAV 子网关的实时运行状态。
type LocalDAVStatus struct {
	Enabled    bool   `json:"enabled"`
	ListenAddr string `json:"listen_addr"`
	Port       int    `json:"port"`
	BaseURL    string `json:"base_url"`
	BasicUser  string `json:"basic_user"`
	DAVRootURL string `json:"dav_root_url"`
}

// EnableLocalDAV 动态启停或热更新仅绑定 127.0.0.1 的固定端口 WebDAV 服务（复用主 VFS 挂载树，供第三方管理器与本机 FUSE 守护进程稳定接入）。
func (s *Server) EnableLocalDAV(ctx context.Context, port int, basicUser, basicKey string) (LocalDAVStatus, error) {
	if port == 0 {
		port = DefaultLocalDAVPort
	}
	if port < minLocalDAVPort || port > maxLocalDAVPort {
		return LocalDAVStatus{}, errs.WrapWithDetail(
			errs.ErrNotSupported,
			"gw",
			"enable_local_dav",
			"invalid_port",
			fmt.Sprintf("本机 WebDAV 端口必须在 %d～%d 之间", minLocalDAVPort, maxLocalDAVPort),
			nil,
		)
	}
	trimmedKey := strings.TrimSpace(basicKey)
	if len(trimmedKey) < 8 {
		return LocalDAVStatus{}, errs.WrapWithDetail(
			errs.ErrPermission,
			"gw",
			"enable_local_dav",
			"weak_local_cred",
			"本机 WebDAV 固定口令长度至少需要 8 位",
			nil,
		)
	}
	trimmedUser := strings.TrimSpace(basicUser)
	if trimmedUser == "" {
		trimmedUser = s.basicUser
	}

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))

	s.localDAVMu.Lock()
	defer s.localDAVMu.Unlock()

	if s.localDAVSrv != nil {
		if s.localDAVSrv.httpSrv != nil {
			s.localDAVSrv.httpSrv.SetKeepAlivesEnabled(false)
		}
		shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if cErr := s.localDAVSrv.Close(shutCtx); errors.Is(cErr, context.DeadlineExceeded) && ctx.Err() == nil && s.localDAVSrv.httpSrv != nil {
			_ = s.localDAVSrv.httpSrv.Close()
		}
		cancel()
		s.localDAVSrv = nil
	}

	subSrv, err := NewServer(Config{
		ListenAddr:             addr,
		AllowLAN:               false,
		BasicUser:              trimmedUser,
		BasicKey:               trimmedKey,
		VFS:                    s.cfg.VFS,
		AllowTestRedirectHTTP:  s.cfg.AllowTestRedirectHTTP,
		PropfindRetryBaseDelay: s.cfg.PropfindRetryBaseDelay,
	})
	if err != nil {
		return LocalDAVStatus{}, err
	}
	if err := subSrv.Start(); err != nil {
		return LocalDAVStatus{}, errs.WrapWithDetail(
			errs.ErrNetwork,
			"gw",
			"enable_local_dav",
			"port_busy",
			fmt.Sprintf("本机端口 %d 已被占用或无法监听，请更换其他端口", port),
			err,
		)
	}
	s.localDAVSrv = subSrv
	return subSrv.ownLocalDAVStatus(), nil
}

// DisableLocalDAV 优雅停止本机固定端口 WebDAV 子网关（不影响主回环网关）。
func (s *Server) DisableLocalDAV(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.localDAVMu.Lock()
	sub := s.localDAVSrv
	s.localDAVSrv = nil
	s.localDAVMu.Unlock()
	if sub == nil {
		return nil
	}
	if sub.httpSrv != nil {
		sub.httpSrv.SetKeepAlivesEnabled(false)
	}
	shutCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := sub.Close(shutCtx)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil && sub.httpSrv != nil {
		_ = sub.httpSrv.Close()
		return nil
	}
	return err
}

// LocalDAVStatus 返回当前本机固定回环 WebDAV 子网关状态快照。
func (s *Server) LocalDAVStatus() LocalDAVStatus {
	if s == nil {
		return LocalDAVStatus{}
	}
	s.localDAVMu.RLock()
	sub := s.localDAVSrv
	s.localDAVMu.RUnlock()
	if sub == nil {
		return LocalDAVStatus{Enabled: false}
	}
	return sub.ownLocalDAVStatus()
}

// LocalDAVCredentials 返回本机固定 WebDAV 子网关当前生效的鉴权账密（仅供进程内控制器使用，严禁写入日志）。
func (s *Server) LocalDAVCredentials() (user string, key string, ok bool) {
	if s == nil {
		return "", "", false
	}
	s.localDAVMu.RLock()
	sub := s.localDAVSrv
	s.localDAVMu.RUnlock()
	if sub == nil {
		return "", "", false
	}
	return sub.basicUser, sub.basicKey, true
}

func (s *Server) ownLocalDAVStatus() LocalDAVStatus {
	actual := s.Addr()
	_, portStr, _ := net.SplitHostPort(actual)
	port, _ := strconv.Atoi(portStr)
	base := s.BaseURL()
	return LocalDAVStatus{
		Enabled:    true,
		ListenAddr: actual,
		Port:       port,
		BaseURL:    base,
		BasicUser:  s.basicUser,
		DAVRootURL: base + "/",
	}
}
