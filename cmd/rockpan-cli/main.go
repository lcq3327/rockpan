// Package main 实现 cmd/rockpan-cli 命令行调试工具：支持加密建号、账号列表、列目录与直链 Header 探针。
// 凭据一律通过标准输入（--from-json-stdin）传入并立即经 core/vault 加密落盘，禁止出现在命令行参数中。
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lcq3327/rockpan/core/driver"
	"github.com/lcq3327/rockpan/core/driver/aliyundrive"
	"github.com/lcq3327/rockpan/core/driver/baidu"
	"github.com/lcq3327/rockpan/core/driver/cloud189"
	"github.com/lcq3327/rockpan/core/driver/gdrive"
	"github.com/lcq3327/rockpan/core/driver/onedrive"
	"github.com/lcq3327/rockpan/core/driver/pikpak"
	"github.com/lcq3327/rockpan/core/driver/quarkuc"
	"github.com/lcq3327/rockpan/core/driver/s3"
	"github.com/lcq3327/rockpan/core/driver/thunder"
	"github.com/lcq3327/rockpan/core/driver/webdav"
	"github.com/lcq3327/rockpan/core/driver/wopan"
	"github.com/lcq3327/rockpan/core/driver/yun139"
	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/mcp"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vault"
	"github.com/lcq3327/rockpan/core/version"
)

func registerAdapters() {
	yun139.Register()
	wopan.Register()
	cloud189.Register()
	baidu.Register()
	gdrive.Register()
	quarkuc.Register()
	aliyundrive.Register()
	thunder.Register()
	webdav.Register()
	s3.Register()
	onedrive.Register()
	pikpak.Register()
	driver.MarkSlice1Initialized()
}

func openCore(ctx context.Context, dataDir, masterPwd string) (*store.Store, *vault.Vault, *driver.Manager, error) {
	registerAdapters()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, nil, nil, err
	}
	st, err := store.Open(ctx, filepath.Join(dataDir, "rockpan.db"))
	if err != nil {
		return nil, nil, nil, err
	}
	v := vault.New(nil)
	vm, err := st.GetVaultMeta(ctx)
	if errors.Is(err, errs.ErrNotFound) {
		env, initErr := v.InitNew(masterPwd)
		if initErr != nil {
			_ = st.Close()
			return nil, nil, nil, initErr
		}
		if saveErr := st.SaveVaultMeta(ctx, store.VaultMeta{
			HasMasterPwd: env.HasMasterPwd,
			WrappedDEK:   env.WrappedDEK,
			Nonce:        env.Nonce,
			Salt:         env.Salt,
		}); saveErr != nil {
			_ = st.Close()
			return nil, nil, nil, saveErr
		}
	} else if err != nil {
		_ = st.Close()
		return nil, nil, nil, err
	} else {
		if unlockErr := v.Unlock(vault.Envelope{
			HasMasterPwd: vm.HasMasterPwd,
			WrappedDEK:   vm.WrappedDEK,
			Nonce:        vm.Nonce,
			Salt:         vm.Salt,
		}, masterPwd); unlockErr != nil {
			_ = st.Close()
			return nil, nil, nil, unlockErr
		}
	}

	mgr, err := driver.NewManager(driver.ManagerConfig{
		DataDir: dataDir,
		Store:   st,
		Vault:   v,
	})
	if err != nil {
		_ = st.Close()
		return nil, nil, nil, err
	}
	return st, v, mgr, nil
}

func newID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "-" + hex.EncodeToString(b)
}

func printUsage() {
	fmt.Print(`RockPan CLI (Slice 1 调试入口)

用法:
  rockpan-cli [--data-dir <dir>] <command> [args]

命令:
  account add     --driver <139Yun|WoPan|189CloudPC|BaiduNetdisk|GoogleDrive|Quark|UC|AliyundriveOpen|Thunder|ThunderExpert> --label <名称> [--backup-driver 189Cloud] [--proxy <url>] --from-json-stdin
  account update  <account_id> --merge-json-stdin   增量合并二次短信码(sms_code)/验证码并重加密保存
  account list    列出全部已加密保存的账号、主备驱动及降级状态
  oauth           <baidu|gdrive> [--label <名称>] [--proxy <url>] [--port 0] --from-json-stdin   本机 127.0.0.1 回环 OAuth 授权并直接加密入库
  proxy-check     <proxy_url>                       探测账号代理连通性与往返延迟（5s 超时）
  ls              [--limit 20] <account_id> [path]
  link-probe      <account_id> <file_path>          探测直链策略、所需 Header 与裸 302 Range 兼容性
  mcp             [--url http://127.0.0.1:8732/mcp] [--token-file <path>]   以 MCP stdio 桥接模式连接运行中的 RockPan
`)
}

func main() {
	defaultData := filepath.Join(os.TempDir(), "rockpan-cli-data")
	if appData := os.Getenv("LOCALAPPDATA"); appData != "" {
		defaultData = filepath.Join(appData, "RockPan")
	}

	var dataDir string
	var showVer bool
	flag.StringVar(&dataDir, "data-dir", defaultData, "本地加密数据库与运行目录")
	flag.BoolVar(&showVer, "version", false, "打印版本与源码提交信息后退出")
	flag.Usage = printUsage
	flag.Parse()

	if showVer {
		fmt.Println(version.String())
		return
	}

	args := flag.Args()
	if len(args) == 0 {
		printUsage()
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	masterPwd := os.Getenv("ROCKPAN_MASTER_PASSWORD")

	switch args[0] {
	case "version":
		fmt.Println(version.String())
	case "account":
		if err := handleAccountCmd(ctx, dataDir, masterPwd, args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "错误 [%s]: %v\n", errs.Class(err), err)
			os.Exit(1)
		}
	case "ls", "list":
		if err := handleListCmd(ctx, dataDir, masterPwd, args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "错误 [%s]: %v\n", errs.Class(err), err)
			os.Exit(1)
		}
	case "link-probe":
		if err := handleLinkProbeCmd(ctx, dataDir, masterPwd, args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "错误 [%s]: %v\n", errs.Class(err), err)
			os.Exit(1)
		}
	case "proxy-check":
		if err := handleProxyCheckCmd(ctx, args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "错误 [%s]: %v\n", errs.Class(err), err)
			os.Exit(1)
		}
	case "oauth":
		oauthCtx, oauthCancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer oauthCancel()
		if err := handleOAuthCmd(oauthCtx, dataDir, masterPwd, args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "错误 [%s]: %v\n", errs.Class(err), err)
			os.Exit(1)
		}
	case "mcp":
		if err := handleMCPCmd(args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "MCP stdio 桥接退出: %v\n", err)
			os.Exit(1)
		}
	default:
		printUsage()
		os.Exit(2)
	}
}

func handleMCPCmd(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	endpoint := fs.String("url", "http://127.0.0.1:8732/mcp", "RockPan MCP Streamable HTTP 端点 URL")
	authFile := fs.String("token-file", "", "可选：包含 MCP Bearer 密钥的文件路径（默认读取 ROCKPAN_MCP_TOKEN）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	authKey := strings.TrimSpace(os.Getenv("ROCKPAN_MCP_TOKEN"))
	if authKey == "" && strings.TrimSpace(*authFile) != "" {
		raw, err := os.ReadFile(strings.TrimSpace(*authFile))
		if err != nil {
			return fmt.Errorf("读取密钥文件失败: %w", err)
		}
		authKey = strings.TrimSpace(string(raw))
	}
	return mcp.RunStdioBridge(context.Background(), mcp.StdioBridgeConfig{
		EndpointURL: *endpoint,
		AuthKey:     authKey,
	})
}

func handleAccountCmd(ctx context.Context, dataDir, masterPwd string, args []string) error {
	if len(args) == 0 {
		return errors.New("缺少子命令（add 或 list）")
	}
	st, v, _, err := openCore(ctx, dataDir, masterPwd)
	if err != nil {
		return err
	}
	defer st.Close()

	switch args[0] {
	case "list":
		accs, err := st.ListAccounts(ctx)
		if err != nil {
			return err
		}
		fmt.Printf("%-18s %-14s %-22s %-12s %-22s %s\n", "ID", "DRIVER", "PRIMARY->BACKUP", "STATUS", "PROXY", "LABEL")
		for _, a := range accs {
			pair := a.PrimaryDriver
			if pair == "" {
				pair = a.Driver
			}
			if a.BackupDriver != "" {
				pair = pair + "->" + a.BackupDriver
			}
			fmt.Printf("%-18s %-14s %-22s %-12s %-22s %s\n", a.ID, a.Driver, pair, a.Status, a.Proxy, a.Label)
		}
		return nil

	case "update":
		if len(args) < 2 {
			return errors.New("用法: rockpan-cli account update <account_id> --merge-json-stdin")
		}
		accID := args[1]
		fs := flag.NewFlagSet("account update", flag.ContinueOnError)
		mergeStdin := fs.Bool("merge-json-stdin", false, "从标准输入读取增量 JSON（如 {\"sms_code\":\"123456\"}）")
		if err := fs.Parse(args[2:]); err != nil {
			return err
		}
		if !*mergeStdin {
			return errors.New("必须指定 --merge-json-stdin 从标准输入传入增量 JSON")
		}
		acc, err := st.GetAccount(ctx, accID)
		if err != nil {
			return err
		}
		cred, err := st.GetCredential(ctx, accID)
		if err != nil {
			return err
		}
		plain, err := v.OpenCredential(accID, cred.Cipher, cred.Nonce)
		if err != nil {
			return err
		}
		defer vault.WipeBytes(plain)

		baseMap := make(map[string]any)
		if len(plain) > 0 {
			if err := json.Unmarshal(plain, &baseMap); err != nil {
				return err
			}
		}
		patchBytes, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		defer vault.WipeBytes(patchBytes)
		patchMap := make(map[string]any)
		if err := json.Unmarshal(patchBytes, &patchMap); err != nil {
			return err
		}
		for k, val := range patchMap {
			baseMap[k] = val
		}
		mergedBytes, err := json.Marshal(baseMap)
		if err != nil {
			return err
		}
		defer vault.WipeBytes(mergedBytes)
		cleanJSON := string(mergedBytes)
		if spec, ok := driver.LookupAdapter(acc.Driver); ok && spec.SanitizeAddition != nil {
			cleanJSON, err = spec.SanitizeAddition(cleanJSON, false)
			if err != nil {
				return err
			}
		}
		cipherBlob, nonce, err := v.SealCredential(accID, []byte(cleanJSON))
		if err != nil {
			return err
		}
		acc.Status = "ok"
		if err := st.SaveAccountWithCredential(ctx, acc, store.Credential{
			AccountID: accID,
			Cipher:    cipherBlob,
			Nonce:     nonce,
		}); err != nil {
			return err
		}
		fmt.Printf("已合并更新并重加密账号: id=%s driver=%s\n", accID, acc.Driver)
		return nil

	case "add":
		fs := flag.NewFlagSet("account add", flag.ContinueOnError)
		drv := fs.String("driver", "", "驱动注册名")
		label := fs.String("label", "", "显示名称")
		id := fs.String("id", "", "可选指定账号 ID")
		proxyURL := fs.String("proxy", "", "账号独立代理 URL（如 http://127.0.0.1:7890）")
		backupDrv := fs.String("backup-driver", "", "可选备用驱动名（如 189Cloud）")
		fromStdin := fs.Bool("from-json-stdin", false, "从标准输入读取凭据 JSON")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if *drv == "" || !*fromStdin {
			return errors.New("必须指定 --driver 并附带 --from-json-stdin 从标准输入传入凭据 JSON")
		}
		rawBytes, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		defer vault.WipeBytes(rawBytes)

		cleanJSON := strings.TrimSpace(string(rawBytes))
		if spec, ok := driver.LookupAdapter(*drv); ok && spec.SanitizeAddition != nil {
			cleanJSON, err = spec.SanitizeAddition(cleanJSON, false)
			if err != nil {
				return err
			}
		}

		accID := *id
		if accID == "" {
			accID = newID("acc")
		}
		lbl := *label
		if lbl == "" {
			lbl = *drv + "-" + accID[len(accID)-4:]
		}
		cipherBlob, nonce, err := v.SealCredential(accID, []byte(cleanJSON))
		if err != nil {
			return err
		}
		err = st.SaveAccountWithCredential(ctx, store.Account{
			ID:            accID,
			Driver:        *drv,
			Label:         lbl,
			Proxy:         strings.TrimSpace(*proxyURL),
			PrimaryDriver: *drv,
			BackupDriver:  strings.TrimSpace(*backupDrv),
			Status:        "ok",
		}, store.Credential{
			AccountID: accID,
			Cipher:    cipherBlob,
			Nonce:     nonce,
		})
		if err != nil {
			return err
		}
		fmt.Printf("已加密保存账号: id=%s driver=%s label=%s\n", accID, *drv, lbl)
		return nil
	default:
		return fmt.Errorf("未知 account 子命令: %s", args[0])
	}
}

func handleListCmd(ctx context.Context, dataDir, masterPwd string, args []string) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	limit := fs.Int("limit", 20, "最大打印条数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) < 1 {
		return errors.New("用法: rockpan-cli ls [--limit 20] <account_id> [path]")
	}
	accID := rest[0]
	dirPath := "/"
	if len(rest) >= 2 {
		dirPath = rest[1]
	}

	st, _, mgr, err := openCore(ctx, dataDir, masterPwd)
	if err != nil {
		return err
	}
	defer st.Close()

	drv, err := mgr.OpenAccount(ctx, accID)
	if err != nil {
		return err
	}
	defer drv.Close(ctx)

	entries, err := drv.List(ctx, dirPath)
	if err != nil {
		return err
	}
	maxN := len(entries)
	if *limit > 0 && maxN > *limit {
		maxN = *limit
	}
	for i := 0; i < maxN; i++ {
		e := entries[i]
		kind := "FILE"
		if e.IsDir {
			kind = "DIR "
		}
		fmt.Printf("%s  %12d  %s  %s\n", kind, e.Size, e.ModTime.Format("2006-01-02 15:04"), e.Name)
	}
	fmt.Printf("共 %d 项（显示前 %d 项）\n", len(entries), maxN)
	return nil
}

func handleLinkProbeCmd(ctx context.Context, dataDir, masterPwd string, args []string) error {
	if len(args) < 2 {
		return errors.New("用法: rockpan-cli link-probe <account_id> <file_path>")
	}
	st, _, mgr, err := openCore(ctx, dataDir, masterPwd)
	if err != nil {
		return err
	}
	defer st.Close()

	drv, err := mgr.OpenAccount(ctx, args[0])
	if err != nil {
		return err
	}
	defer drv.Close(ctx)

	lk, err := drv.ResolveLink(ctx, args[1], nil)
	if err != nil {
		return err
	}
	headerKeys := make([]string, 0, len(lk.Header))
	for k := range lk.Header {
		headerKeys = append(headerKeys, k)
	}
	fmt.Printf("Policy=%s ContentLength=%d RequiredHeaders=%v HasURL=%v\n",
		lk.Policy, lk.ContentLength, headerKeys, lk.URL != "")

	if lk.URL != "" && lk.Policy == driver.LinkAuto {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, lk.URL, nil)
		if reqErr == nil {
			req.Header.Set("Range", "bytes=0-15")
			resp, doErr := (&http.Client{Timeout: 10 * time.Second}).Do(req)
			if doErr == nil {
				_ = resp.Body.Close()
				fmt.Printf("Bare302RangeStatus=%d\n", resp.StatusCode)
			} else {
				fmt.Printf("Bare302RangeError=%v\n", doErr)
			}
		}
	}
	return nil
}

func handleProxyCheckCmd(ctx context.Context, args []string) error {
	if len(args) < 1 {
		return errors.New("用法: rockpan-cli proxy-check <proxy_url>")
	}
	res, err := gdrive.CheckProxy(ctx, args[0])
	if err != nil {
		return err
	}
	fmt.Printf("Reachable=%v StatusCode=%d LatencyMs=%d\n", res.Reachable, res.StatusCode, res.LatencyMs)
	return nil
}

func handleOAuthCmd(ctx context.Context, dataDir, masterPwd string, args []string) error {
	if len(args) < 1 {
		return errors.New("用法: rockpan-cli oauth <baidu|gdrive> [--label <名称>] [--proxy <url>] [--port 0] --from-json-stdin")
	}
	provider := strings.ToLower(strings.TrimSpace(args[0]))
	if provider != "baidu" && provider != "gdrive" {
		return fmt.Errorf("不支持的 OAuth 平台: %s（仅支持 baidu 或 gdrive）", provider)
	}

	fs := flag.NewFlagSet("oauth", flag.ContinueOnError)
	label := fs.String("label", "", "账号显示名称")
	proxyURL := fs.String("proxy", "", "账号独立代理 URL（Google 必填）")
	port := fs.Int("port", 0, "本机 127.0.0.1 回调端口（默认 0 随机空闲端口）")
	fromStdin := fs.Bool("from-json-stdin", false, "从标准输入读取包含 client_id 与应用密钥的 JSON")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if !*fromStdin {
		return errors.New("必须附带 --from-json-stdin 从标准输入传入自建应用的客户端凭据 JSON")
	}

	inBytes, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	defer vault.WipeBytes(inBytes)

	var appCfg map[string]string
	if err := json.Unmarshal(inBytes, &appCfg); err != nil {
		return err
	}
	clientID := strings.TrimSpace(appCfg["client_id"])
	clientSec := strings.TrimSpace(appCfg["client_secret"])
	if clientID == "" || clientSec == "" {
		return errors.New("输入 JSON 必须包含非空的 client_id 与应用密钥字段")
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", *port))
	if err != nil {
		return err
	}
	defer ln.Close()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", tcpAddr.Port)
	state := newID("st")

	var verifier, challenge string
	if provider == "gdrive" {
		verifier, challenge, err = gdrive.GeneratePKCE()
		if err != nil {
			return err
		}
	}

	var authURL, drvName string
	if provider == "baidu" {
		drvName = baidu.DriverName
		authURL = baidu.BuildAuthorizeURL(clientID, redirectURI, state)
	} else {
		drvName = gdrive.DriverName
		authURL = gdrive.BuildAuthorizeURL(clientID, redirectURI, state, challenge)
	}

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			select {
			case errCh <- errors.New("OAuth state 校验不匹配"):
			default:
			}
			return
		}
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		if code == "" {
			http.Error(w, "missing code", http.StatusBadRequest)
			select {
			case errCh <- errors.New("未收到授权码 code"):
			default:
			}
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("RockPan 本地授权已完成，可关闭此页面返回终端。"))
		select {
		case codeCh <- code:
		default:
		}
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = srv.Serve(ln)
	}()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	fmt.Printf("请在浏览器中打开以下地址完成登录授权（回调监听 %s）：\n%s\n", redirectURI, authURL)

	var authCode string
	select {
	case <-ctx.Done():
		return ctx.Err()
	case cbErr := <-errCh:
		return cbErr
	case authCode = <-codeCh:
	}

	st, v, _, err := openCore(ctx, dataDir, masterPwd)
	if err != nil {
		return err
	}
	defer st.Close()

	additionMap := map[string]any{
		"client_id":     clientID,
		"client_secret": clientSec,
	}
	if provider == "baidu" {
		res, exErr := baidu.ExchangeAuthCode(ctx, nil, clientID, clientSec, authCode, redirectURI)
		if exErr != nil {
			return exErr
		}
		additionMap["access_token"] = res.AccessToken
		additionMap["refresh_token"] = res.RefreshToken
	} else {
		res, exErr := gdrive.ExchangeAuthCode(ctx, *proxyURL, clientID, clientSec, authCode, redirectURI, verifier)
		if exErr != nil {
			return exErr
		}
		additionMap["access_token"] = res.AccessToken
		additionMap["refresh_token"] = res.RefreshToken
	}

	rawJSONBytes, err := json.Marshal(additionMap)
	if err != nil {
		return err
	}
	defer vault.WipeBytes(rawJSONBytes)

	cleanJSON := string(rawJSONBytes)
	if spec, ok := driver.LookupAdapter(drvName); ok && spec.SanitizeAddition != nil {
		cleanJSON, err = spec.SanitizeAddition(cleanJSON, false)
		if err != nil {
			return err
		}
	}

	accID := newID("acc")
	lbl := strings.TrimSpace(*label)
	if lbl == "" {
		lbl = drvName + "-" + accID[len(accID)-4:]
	}
	cleanBytes := []byte(cleanJSON)
	defer vault.WipeBytes(cleanBytes)

	cipherBlob, nonce, err := v.SealCredential(accID, cleanBytes)
	if err != nil {
		return err
	}
	if err := st.SaveAccountWithCredential(ctx, store.Account{
		ID:            accID,
		Driver:        drvName,
		Label:         lbl,
		Proxy:         strings.TrimSpace(*proxyURL),
		PrimaryDriver: drvName,
		Status:        "ok",
	}, store.Credential{
		AccountID: accID,
		Cipher:    cipherBlob,
		Nonce:     nonce,
	}); err != nil {
		return err
	}
	fmt.Printf("已完成本地 OAuth 授权并加密入库: id=%s driver=%s label=%s\n", accID, drvName, lbl)
	return nil
}
