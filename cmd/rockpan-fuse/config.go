package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultWriteCacheMB    = 1024
	defaultSyncThresholdMB = 16
	defaultAttrTTLSec      = 2
	maxConfigFileBytes     = 64 * 1024
)

// DaemonConfig 定义纯 Go Root FUSE 守护进程的启动参数（通过 0600 临时配置文件传入，严禁把口令拼入命令行）。
type DaemonConfig struct {
	Endpoint        string `json:"endpoint"`
	AuthUser        string `json:"auth_user"`
	AuthKey         string `json:"auth_key"`
	APIBaseURL      string `json:"api_base_url"`
	APIAuthKey      string `json:"api_auth_key"`
	MountPoint      string `json:"mount_point"`
	StagingDir      string `json:"staging_dir"`
	NoMedia         bool   `json:"nomedia"`
	WriteCacheMB    int    `json:"write_cache_mb"`
	SyncThresholdMB int    `json:"sync_threshold_mb"`
	UID             uint32 `json:"uid"`
	GID             uint32 `json:"gid"`
	AttrTTLSec      int    `json:"attr_ttl_sec"`
}

func (c *DaemonConfig) normalizeAndValidate() error {
	c.Endpoint = strings.TrimRight(strings.TrimSpace(c.Endpoint), "/")
	c.APIBaseURL = strings.TrimRight(strings.TrimSpace(c.APIBaseURL), "/")
	c.MountPoint = strings.TrimSpace(c.MountPoint)
	c.StagingDir = strings.TrimSpace(c.StagingDir)
	if c.AuthUser == "" {
		c.AuthUser = "rockpan"
	}
	if c.WriteCacheMB <= 0 {
		c.WriteCacheMB = defaultWriteCacheMB
	}
	if c.SyncThresholdMB <= 0 {
		c.SyncThresholdMB = defaultSyncThresholdMB
	}
	if c.AttrTTLSec <= 0 {
		c.AttrTTLSec = defaultAttrTTLSec
	}
	if err := validateLoopbackHTTPURL(c.Endpoint, "endpoint"); err != nil {
		return err
	}
	if c.APIBaseURL != "" {
		if err := validateLoopbackHTTPURL(c.APIBaseURL, "api_base_url"); err != nil {
			return err
		}
	}
	if c.MountPoint == "" || !strings.HasPrefix(c.MountPoint, "/") {
		return errors.New("mount_point 必须为绝对路径")
	}
	cleanMP := filepath.Clean(c.MountPoint)
	if cleanMP == "/" || strings.Contains(c.MountPoint, "..") {
		return fmt.Errorf("非法的 mount_point: %q", c.MountPoint)
	}
	c.MountPoint = cleanMP
	if c.StagingDir == "" {
		return errors.New("staging_dir 不能为空")
	}
	if !filepath.IsAbs(c.StagingDir) {
		return errors.New("staging_dir 必须为绝对路径")
	}
	c.StagingDir = filepath.Clean(c.StagingDir)
	return nil
}

func validateLoopbackHTTPURL(raw, field string) error {
	if raw == "" {
		return fmt.Errorf("%s 不能为空", field)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s URL 格式非法: %w", field, err)
	}
	if !strings.EqualFold(u.Scheme, "http") {
		return fmt.Errorf("%s 仅允许本机回环 http:// 协议", field)
	}
	host := strings.TrimSpace(u.Hostname())
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("安全拦截：%s 必须指向本机回环地址 (127.0.0.1 / ::1 / localhost)", field)
	}
	return nil
}

// LoadConfigFromFile 读取私有配置文件并按需立即删除，避免凭据残留磁盘。
func LoadConfigFromFile(path string, removeAfterRead bool) (DaemonConfig, error) {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return DaemonConfig{}, errors.New("配置文件路径不能为空")
	}
	f, err := os.Open(clean)
	if err != nil {
		return DaemonConfig{}, err
	}
	data := make([]byte, maxConfigFileBytes+1)
	n, rErr := f.Read(data)
	_ = f.Close()
	if removeAfterRead {
		_ = os.Remove(clean)
	}
	if rErr != nil && n == 0 {
		return DaemonConfig{}, rErr
	}
	if n > maxConfigFileBytes {
		return DaemonConfig{}, errors.New("配置文件体积超出上限")
	}
	var cfg DaemonConfig
	if err := json.Unmarshal(data[:n], &cfg); err != nil {
		return DaemonConfig{}, fmt.Errorf("解析配置 JSON 失败: %w", err)
	}
	if err := cfg.normalizeAndValidate(); err != nil {
		return DaemonConfig{}, err
	}
	return cfg, nil
}
