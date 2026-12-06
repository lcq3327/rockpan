package share

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lcq3327/rockpan/core/errs"
	"github.com/lcq3327/rockpan/core/store"
	"github.com/lcq3327/rockpan/core/vfs"
)

func TestDetectShareLinkAndPasscodeExtraction(t *testing.T) {
	rawQuark := "我用夸克网盘分享了「2026开源工具集」，复制整段打开：https://pan.quark.cn/s/9f8e7d6c5b4a，提取码：k9p2"
	det, err := DetectShareLink(rawQuark, "")
	if err != nil {
		t.Fatal(err)
	}
	if det.Provider != "Quark" || det.ShareID != "9f8e7d6c5b4a" || det.Passcode != "k9p2" || !det.SupportsDirectLink {
		t.Fatalf("夸克分享识别异常: %+v", det)
	}

	rawUC := "链接: https://drive.uc.cn/s/uc123456?pwd=abcd 访问"
	detUC, err := DetectShareLink(rawUC, "zzzz")
	if err != nil {
		t.Fatal(err)
	}
	if detUC.Provider != "UC" || detUC.ShareID != "uc123456" || detUC.Passcode != "zzzz" || !detUC.SupportsTempMount {
		t.Fatalf("UC 分享识别及显式口令覆盖异常: %+v", detUC)
	}

	rawAli := "https://www.alipan.com/s/ali998877 提取码: 4321"
	detAli, err := DetectShareLink(rawAli, "")
	if err != nil {
		t.Fatal(err)
	}
	if detAli.Provider != "AliyundriveOpen" || detAli.SupportsDirectLink || detAli.Passcode != "4321" {
		t.Fatalf("阿里云盘能力矩阵应禁用免转存: %+v", detAli)
	}
}

func TestQuarkUCShareParseOptInGateAndReadOnlyTempMount(t *testing.T) {
	filePayload := []byte("0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ-SHARE-DIRECT-STREAM")

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/share/sharepage/token":
			var body struct {
				PwdID    string `json:"pwd_id"`
				Passcode string `json:"passcode"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Passcode != "x7k2" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":200,"code":41008,"message":"提取码错误"}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":200,"code":0,"data":{"stoken":"stok_ok_123","title":"测试资料包","author":{"nick_name":"Alice"}}}`))

		case "/share/sharepage/detail":
			if r.URL.Query().Get("stoken") != "stok_ok_123" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			pdir := r.URL.Query().Get("pdir_fid")
			if pdir == "0" {
				_, _ = w.Write([]byte(`{
					"status":200,"code":0,
					"data":{"list":[
						{"fid":"dir_docs","file_name":"文档目录","size":0,"file":false,"updated_at":1733500000000,"share_fid_token":"tok_dir"},
						{"fid":"file_readme","file_name":"README.md","size":56,"file":true,"updated_at":1733500000000,"share_fid_token":"tok_readme"}
					]},
					"metadata":{"_total":2}
				}`))
				return
			}
			if pdir == "dir_docs" {
				_, _ = w.Write([]byte(`{
					"status":200,"code":0,
					"data":{"list":[
						{"fid":"file_sub","file_name":"spec.txt","size":56,"file":true,"updated_at":1733500000000,"share_fid_token":"tok_sub"}
					]},
					"metadata":{"_total":1}
				}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":200,"code":0,"data":{"list":[]},"metadata":{"_total":0}}`))

		case "/share/sharepage/save":
			if !strings.Contains(r.Header.Get("Cookie"), "__puus=own_user_cookie") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"status":200,"code":0,"data":{"task_id":"task_save_001"}}`))

		case "/file/download":
			if !strings.Contains(r.Header.Get("Cookie"), "__puus=own_user_cookie") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			dlURL := srv.URL + "/cdn/file.bin"
			_, _ = fmt.Fprintf(w, `{"status":200,"code":0,"data":[{"fid":"file_sub","download_url":%q,"size":%d}]}`, dlURL, len(filePayload))

		case "/cdn/file.bin":
			if !strings.Contains(r.Header.Get("Cookie"), "__puus=own_user_cookie") {
				http.Error(w, "missing cookie", http.StatusForbidden)
				return
			}
			rng := r.Header.Get("Range")
			if strings.HasPrefix(rng, "bytes=10-19") {
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(filePayload[10:20])
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(filePayload)

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	cli := NewQuarkUCShareClient(Endpoints{
		QuarkAPIBase: srv.URL,
		HTTPClient:   srv.Client(),
	})

	// 1. 错误提取码应返回 ErrPermission。
	if _, err := cli.ParseRoot(ctx, "Quark", "", "https://pan.quark.cn/s/s1", "s1", "wrong"); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("错误提取码期望 ErrPermission，实际=%v", err)
	}

	// 2. 正确提取码解析根目录文件树。
	sess, err := cli.ParseRoot(ctx, "Quark", "__puus=own_user_cookie", "https://pan.quark.cn/s/s1", "s1", "x7k2")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Title != "测试资料包" || len(sess.Entries) != 2 {
		t.Fatalf("分享根目录解析异常: %+v", sess)
	}

	// 3. 转存至自有网盘无需开启免转存开关。
	taskID, err := cli.SaveToCloud(ctx, "Quark", "__puus=own_user_cookie", "s1", sess.SToken, "0", sess.Entries[:1])
	if err != nil || taskID != "task_save_001" {
		t.Fatalf("转存分享失败: taskID=%q err=%v", taskID, err)
	}

	// 4. 免转存红线门控：未显式勾选知情同意时必须拒绝！
	readmeNode := sess.Entries[1]
	if _, err := cli.ResolveDirectLink(ctx, "Quark", "__puus=own_user_cookie", "s1", sess.SToken, readmeNode, false); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("未勾选免转存知情同意时必须拒绝，实际=%v", err)
	}
	// 无自有账号凭据时同样必须拒绝（禁止匿名代持）。
	if _, err := cli.ResolveDirectLink(ctx, "Quark", "", "s1", sess.SToken, readmeNode, true); !errors.Is(err, errs.ErrNeedRelogin) {
		t.Fatalf("缺少自有登录账号时必须返回 ErrNeedRelogin，实际=%v", err)
	}

	// 5. 开启知情同意后导出 curl / aria2c 并挂为只读 VFS 临时挂载。
	optIn := true
	lk, err := cli.ResolveDirectLink(ctx, "Quark", "__puus=own_user_cookie", "s1", sess.SToken, readmeNode, optIn)
	if err != nil {
		t.Fatal(err)
	}
	exp := FormatExportCommands("README.md", lk)
	if !exp.ContainsAuthHeader || !strings.Contains(exp.CurlCommand, "curl -L -C -") || !strings.Contains(exp.Aria2cCommand, "aria2c -c") {
		t.Fatalf("导出命令格式不符合预期: %+v", exp)
	}

	shareDrv, err := NewShareFSDriver(ShareFSConfig{
		AccountID:   "acc-q1",
		Provider:    "Quark",
		ShareID:     "s1",
		Passcode:    "x7k2",
		InitialSTok: sess.SToken,
		Client:      cli,
		CookieFn: func(context.Context) (string, error) {
			return "__puus=own_user_cookie", nil
		},
		OptInGateFn: func(context.Context) bool {
			return optIn
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	v := vfs.New(vfs.Config{StagingDir: t.TempDir()})
	if err := v.Mount(store.Mount{
		ID:        "mnt-share-1",
		AccountID: "acc-q1",
		VFSPath:   "/share-s1",
		ReadOnly:  true,
		Profile:   "transfer",
	}, shareDrv); err != nil {
		t.Fatal(err)
	}

	subEnt, err := v.Stat(ctx, "/share-s1/文档目录/spec.txt")
	if err != nil || subEnt.Size != int64(len(filePayload)) {
		t.Fatalf("临时分享挂载子目录 Stat 失败: %+v err=%v", subEnt, err)
	}

	vfsLk, _, err := v.ResolveLink(ctx, "/share-s1/文档目录/spec.txt", make(http.Header))
	if err != nil {
		t.Fatal(err)
	}
	rc, err := vfsLk.OpenRange(ctx, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	part, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || string(part) != "ABCDEFGHIJ" {
		t.Fatalf("临时分享挂载 Range 读取异常: %q err=%v", string(part), err)
	}

	// 验证只读保护与 7 天过期判断。
	if _, err := v.OpenWrite(ctx, "/share-s1/illegal.txt"); !errors.Is(err, errs.ErrPermission) {
		t.Fatalf("临时分享挂载必须禁止写入，实际=%v", err)
	}
	meta := TempShareMountMeta{
		ID:        "mnt-share-1",
		CreatedAt: time.Now().Unix(),
		ExpiresAt: time.Now().Add(DefaultTempMountTTL).Unix(),
	}
	if meta.IsExpired(time.Now().Add(6 * 24 * time.Hour)) {
		t.Fatal("6 天时不应判定为已过期")
	}
	if !meta.IsExpired(time.Now().Add(7*24*time.Hour + time.Second)) {
		t.Fatal("满 7 天后必须判定为已过期以触发自动清理")
	}
}
