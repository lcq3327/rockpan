//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/lcq3327/rockpan/core/api"
	"github.com/lcq3327/rockpan/core/vault"
	webview "github.com/webview/webview_go"
)

const desktopEdgeUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0"

// runLoginHelperWindow 以独立子进程运行纯净隔离的 WebView2 官方扫码登录窗口：
// 1. 每次登录使用独立临时用户数据目录（登录完自动彻底清除磁盘浏览缓存），避免旧网页 Cookie 干扰或换号冲突；
// 2. 支持为 Google Drive 单独挂载 --proxy-server 参数，不影响主窗口与国内网盘；
// 3. 在页面创建前注入 XHR / fetch / Storage / DOM 钩子，手机扫码成功瞬间自动捕获令牌经 127.0.0.1 回传主进程并自动关窗。
func runLoginHelperWindow() error {
	rawIn, err := io.ReadAll(io.LimitReader(os.Stdin, 32*1024))
	if err != nil {
		return err
	}
	defer vault.WipeBytes(rawIn)

	var spec api.LoginHelperSpec
	if err := json.Unmarshal(rawIn, &spec); err != nil {
		return err
	}
	if spec.TargetURL == "" || spec.DeliverURL == "" || spec.IPCKey == "" {
		return errors.New("login-helper: incomplete spec")
	}

	wvProfileDir, err := os.MkdirTemp("", "rockpan-scan-wv-*")
	if err == nil {
		_ = os.Setenv("WEBVIEW2_USER_DATA_FOLDER", wvProfileDir)
		defer os.RemoveAll(wvProfileDir)
	}

	args := []string{`--user-agent="` + desktopEdgeUA + `"`}
	if strings.TrimSpace(spec.ProxyURL) != "" {
		args = append(args, "--proxy-server="+strings.TrimSpace(spec.ProxyURL))
	}
	_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", strings.Join(args, " "))

	w := webview.New(false)
	if w == nil {
		return errors.New("无法初始化扫码登录 WebView2 窗口")
	}
	defer w.Destroy()

	w.SetTitle(spec.Title)
	w.SetSize(520, 680, webview.HintNone)

	var once sync.Once
	_ = w.Bind("__rockpanDeliverCred", func(payloadJSON string) {
		once.Do(func() {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				raw := []byte(payloadJSON)
				defer vault.WipeBytes(raw)

				req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, spec.DeliverURL, bytes.NewReader(raw))
				if reqErr == nil {
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("X-RockPan-IPC", spec.IPCKey)
					resp, doErr := (&http.Client{Timeout: 12 * time.Second}).Do(req)
					if doErr == nil {
						_ = resp.Body.Close()
					}
				}
				w.Dispatch(func() {
					w.Terminate()
				})
			}()
		})
	})

	w.Init(buildCaptureScript(spec.Provider))
	w.Navigate(spec.TargetURL)
	w.Run()
	return nil
}

func buildCaptureScript(provider string) string {
	provJSON, _ := json.Marshal(provider)
	return `(function() {
  const PROVIDER = ` + string(provJSON) + `;
  let delivered = false;
  function deliver(obj) {
    if (delivered || !window.__rockpanDeliverCred) return;
    delivered = true;
    try {
      window.__rockpanDeliverCred(JSON.stringify(obj));
    } catch (_) {
      delivered = false;
    }
  }

  // 1. 中国移动云盘 (139Yun): 手机扫码成功后网页发起首个 API 请求携带 Authorization: Basic <base64>
  function tryCheck139Auth(val) {
    if (PROVIDER !== '139Yun' || typeof val !== 'string') return;
    const trimmed = val.trim();
    if (!trimmed.startsWith('Basic ') || trimmed.length < 32) return;
    const b64 = trimmed.slice(6).trim();
    try {
      const dec = atob(b64);
      if (dec.indexOf(':') > 0 && dec.indexOf('|') > 0) {
        deliver({ authorization: b64 });
      }
    } catch (_) {}
  }

  // 2. 中国联通云盘 (WoPan): 扫码成功后响应或 Storage 出现 access_token (>=16位) + refresh_token
  function findWoPanPair(obj, depth) {
    if (!obj || typeof obj !== 'object' || depth > 5) return null;
    const at = obj.access_token || obj.accessToken || obj.ACCESS_TOKEN;
    const rt = obj.refresh_token || obj.refreshToken || obj.REFRESH_TOKEN;
    if (typeof at === 'string' && at.length >= 16 && typeof rt === 'string' && rt.length >= 8) {
      return { access_token: at, refresh_token: rt };
    }
    for (const k of Object.keys(obj)) {
      const sub = findWoPanPair(obj[k], depth + 1);
      if (sub) return sub;
    }
    return null;
  }

  function tryCheckWoPanText(txt) {
    if (PROVIDER !== 'WoPan' || typeof txt !== 'string' || txt.length < 20) return;
    if (txt.indexOf('token') < 0 && txt.indexOf('Token') < 0 && txt.indexOf('TOKEN') < 0) return;
    try {
      const parsed = JSON.parse(txt);
      const pair = findWoPanPair(parsed, 0);
      if (pair) deliver(pair);
    } catch (_) {}
  }

  // 3. 百度网盘 / 谷歌云盘 (OpenList 公共授权页回调提取 refresh_token)
  function isLikelyRefresh(val) {
    if (typeof val !== 'string') return false;
    const s = val.trim();
    if (PROVIDER === 'GoogleDrive') {
      return s.startsWith('1//') && s.length >= 28;
    }
    if (PROVIDER === 'BaiduNetdisk') {
      return /^\d{2}\.[0-9a-fA-F]{20,}\.\d+\.\d+/.test(s) || (s.length >= 36 && !s.includes(' ') && !s.includes('http'));
    }
    return false;
  }

  function scanOplistCallbackDOM() {
    if (PROVIDER !== 'BaiduNetdisk' && PROVIDER !== 'GoogleDrive') return;
    const host = (location.hostname || '').toLowerCase();
    const path = (location.pathname || '').toLowerCase();
    if (!host.includes('oplist.org')) return;

    // 优先查明确标注 refresh_token 的输入框、文本域或代码块
    const inputs = document.querySelectorAll('input, textarea, code, pre');
    for (const el of inputs) {
      const idAndName = ((el.id || '') + ' ' + (el.getAttribute('name') || '') + ' ' + (el.getAttribute('placeholder') || '')).toLowerCase();
      const rawVal = ('value' in el ? el.value : el.textContent) || '';
      const v = rawVal.trim();
      if (!v) continue;
      if (idAndName.includes('refresh') && v.length >= 20) {
        deliver({ refresh_token: v });
        return;
      }
      if (path.includes('callback') && isLikelyRefresh(v)) {
        // 若同页同时存在 access_token 与 refresh_token，优先检查紧邻标签文字
        const parentTxt = (el.parentElement ? el.parentElement.textContent : '') || '';
        if (parentTxt.toLowerCase().includes('refresh') || PROVIDER === 'GoogleDrive') {
          deliver({ refresh_token: v });
          return;
        }
      }
    }
  }

  // Hook XMLHttpRequest
  const origSetHeader = XMLHttpRequest.prototype.setRequestHeader;
  XMLHttpRequest.prototype.setRequestHeader = function(name, value) {
    try {
      if (String(name).toLowerCase() === 'authorization') {
        tryCheck139Auth(String(value));
      }
    } catch (_) {}
    return origSetHeader.apply(this, arguments);
  };

  const origOpen = XMLHttpRequest.prototype.open;
  XMLHttpRequest.prototype.open = function() {
    this.addEventListener('load', function() {
      try {
        if (typeof this.responseText === 'string') {
          tryCheckWoPanText(this.responseText);
        }
      } catch (_) {}
    });
    return origOpen.apply(this, arguments);
  };

  // Hook window.fetch
  const origFetch = window.fetch;
  if (origFetch) {
    window.fetch = function(input, init) {
      try {
        const hdrs = (init && init.headers) || (input && input.headers);
        if (hdrs) {
          if (typeof hdrs.get === 'function') {
            const auth = hdrs.get('Authorization') || hdrs.get('authorization');
            if (auth) tryCheck139Auth(auth);
          } else if (typeof hdrs === 'object') {
            for (const k of Object.keys(hdrs)) {
              if (k.toLowerCase() === 'authorization') tryCheck139Auth(String(hdrs[k]));
            }
          }
        }
      } catch (_) {}
      return origFetch.apply(this, arguments).then(function(resp) {
        try {
          if (PROVIDER === 'WoPan' && resp && typeof resp.clone === 'function') {
            resp.clone().text().then(tryCheckWoPanText).catch(function() {});
          }
        } catch (_) {}
        return resp;
      });
    };
  }

  // 定时轮询 Storage 与授权回调页 DOM
  setInterval(function() {
    if (delivered) return;
    try {
      if (PROVIDER === 'WoPan') {
        for (const store of [window.sessionStorage, window.localStorage]) {
          if (!store) continue;
          const directAT = store.getItem('access_token') || store.getItem('accessToken');
          const directRT = store.getItem('refresh_token') || store.getItem('refreshToken');
          if (directAT && directAT.length >= 16 && directRT) {
            deliver({ access_token: directAT, refresh_token: directRT });
            return;
          }
          for (let i = 0; i < store.length; i++) {
            const k = store.key(i);
            if (k) tryCheckWoPanText(store.getItem(k) || '');
          }
        }
      }
      scanOplistCallbackDOM();
    } catch (_) {}
  }, 700);
})();`
}
