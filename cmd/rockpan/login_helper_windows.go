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

// runLoginHelperWindow 以独立子进程运行纯净隔离的 WebView2 官方扫码登录窗口：
// 1. 父进程通过同卷硬链接 `.rockpan-scan-<id>.exe` 启动本函数，使 webview_go 自动使用独立的 `%APPDATA%\.rockpan-scan-<id>.exe`
//    数据目录，彻底消除与主窗口 `%APPDATA%\RockPan.exe` 的实例参数冲突（ERROR_INVALID_STATE），并在退出后由父进程自动清理；
// 2. 仅当存在独立代理时附加 `--proxy-server=`，不再拼接带引号的 `--user-agent` 参数，保持原生 Edge Chromium 兼容态；
// 3. 在页面创建前注入 XHR / fetch / Storage / DOM 钩子与辅助回传条，扫码或授权成功后自动将令牌经 127.0.0.1 回传主进程并关窗。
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

	if proxy := strings.TrimSpace(spec.ProxyURL); proxy != "" {
		_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--proxy-server="+proxy)
	} else {
		_ = os.Unsetenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS")
	}

	// D-018：优先启动 WebView2 原生 COM CookieManager + 响应拦截引擎，脱离页面 JS 权限捕获 HttpOnly 会话。
	if err := runNativeWebView2Capture(spec); err == nil {
		return nil
	}

	w := webview.New(false)
	if w == nil || w.Window() == nil {
		return errors.New("无法初始化扫码登录 WebView2 窗口")
	}
	defer w.Destroy()

	w.SetTitle(spec.Title)
	w.SetSize(980, 720, webview.HintNone)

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
    if (delivered) return;
    delivered = true;
    try {
      if (window.chrome && window.chrome.webview && typeof window.chrome.webview.postMessage === 'function') {
        window.chrome.webview.postMessage(JSON.stringify(obj));
        return;
      }
      if (window.__rockpanDeliverCred) {
        window.__rockpanDeliverCred(JSON.stringify(obj));
        return;
      }
      delivered = false;
    } catch (_) {
      delivered = false;
    }
  }

  // 1. 中国移动云盘 (139Yun): 手机扫码或网页登录成功后首个 API 请求携带 Authorization: Basic <base64>
  function tryCheck139Auth(val) {
    if (PROVIDER !== '139Yun' || typeof val !== 'string') return;
    const trimmed = val.trim();
    if (!trimmed.toLowerCase().startsWith('basic ') || trimmed.length < 28) return;
    const b64 = trimmed.slice(6).trim();
    try {
      const dec = atob(b64);
      if (dec.indexOf(':') > 0) {
        deliver({ authorization: b64 });
      }
    } catch (_) {}
  }

  // 2. 中国联通云盘 (WoPan): 扫码或短信登录成功后响应或 Storage 出现 access_token (>=16位) + refresh_token
  function findWoPanPair(obj, depth) {
    if (!obj || typeof obj !== 'object' || depth > 6) return null;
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
    if (txt.toLowerCase().indexOf('token') < 0) return;
    try {
      const parsed = JSON.parse(txt);
      const pair = findWoPanPair(parsed, 0);
      if (pair) deliver(pair);
    } catch (_) {}
  }

  // 3. 百度网盘 / 谷歌云盘 / 阿里云盘 (OpenList 公共授权页回调提取 refresh_token，并渲染一键回传辅助条)
  function isOplistProvider() {
    return PROVIDER === 'BaiduNetdisk' || PROVIDER === 'GoogleDrive' || PROVIDER === 'AliyundriveOpen';
  }

  function isLikelyRefresh(val) {
    if (typeof val !== 'string') return false;
    const s = val.trim();
    if (PROVIDER === 'GoogleDrive') {
      return s.startsWith('1//') && s.length >= 24;
    }
    if (PROVIDER === 'AliyundriveOpen') {
      return (s.startsWith('eyJ') && s.length >= 40) || (s.length >= 32 && !s.includes(' ') && !s.includes('http'));
    }
    if (PROVIDER === 'BaiduNetdisk') {
      return /^\d{2}\.[0-9a-fA-F]{16,}\.\d+\.\d+/.test(s) || (s.length >= 36 && !s.includes(' ') && !s.includes('http'));
    }
    return false;
  }

  function findRefreshInDocument(forceLoose) {
    const els = document.querySelectorAll('input, textarea, code, pre');
    for (const el of els) {
      const idAndName = ((el.id || '') + ' ' + (el.getAttribute('name') || '') + ' ' + (el.getAttribute('placeholder') || '')).toLowerCase();
      const rawVal = ('value' in el ? el.value : el.textContent) || '';
      const v = rawVal.trim();
      if (!v) continue;
      if (v.startsWith('{') && v.includes('refresh_token')) {
        try {
          const j = JSON.parse(v);
          if (typeof j.refresh_token === 'string' && j.refresh_token.length >= 16) {
            return j.refresh_token.trim();
          }
        } catch (_) {}
      }
      if (idAndName.includes('refresh') && v.length >= 20 && !v.includes(' ')) {
        return v;
      }
      if ((forceLoose || (location.pathname || '').toLowerCase().includes('callback')) && isLikelyRefresh(v)) {
        const parentTxt = (el.parentElement ? el.parentElement.textContent : '') || '';
        if (forceLoose || parentTxt.toLowerCase().includes('refresh') || PROVIDER === 'GoogleDrive') {
          return v;
        }
      }
    }
    return '';
  }

  function mountOplistHelperBar() {
    if (!isOplistProvider()) return;
    if (!document.body || document.getElementById('__rp_helper_bar')) return;
    const host = (location.hostname || '').toLowerCase();
    if (!host.includes('oplist.org') && !host.includes('alipan.com') && !host.includes('aliyundrive.com')) return;

    const bar = document.createElement('div');
    bar.id = '__rp_helper_bar';
    bar.style.cssText = 'position:fixed;bottom:14px;right:14px;z-index:2147483647;display:flex;align-items:center;gap:8px;padding:10px 14px;border-radius:10px;background:#1c1c1e;color:#fff;font:13px/1.4 system-ui,sans-serif;box-shadow:0 8px 24px rgba(0,0,0,0.28);';
    const label = document.createElement('span');
    label.textContent = PROVIDER === 'BaiduNetdisk'
      ? 'RockPan 提示：请选择 BaiduNetdisk 扫码授权，出结果后自动导入'
      : (PROVIDER === 'AliyundriveOpen'
          ? 'RockPan 提示：请选择 Aliyundrive 扫码授权，出结果后自动导入'
          : 'RockPan 提示：请选择 GoogleDrive 授权，出结果后自动导入');
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.textContent = '一键导入当前页令牌';
    btn.style.cssText = 'padding:5px 10px;border:none;border-radius:6px;background:#0a84ff;color:#fff;font-weight:600;cursor:pointer;';
    btn.onclick = function() {
      const rt = findRefreshInDocument(true);
      if (rt) {
        deliver({ refresh_token: rt });
      } else {
        const manual = window.prompt('未在当前页面检测到 refresh_token，可直接在此粘贴 refresh_token：');
        if (manual && manual.trim().length >= 16) {
          deliver({ refresh_token: manual.trim() });
        }
      }
    };
    bar.appendChild(label);
    bar.appendChild(btn);
    document.body.appendChild(bar);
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
        const checkHdrContainer = function(hdrs) {
          if (!hdrs) return;
          if (typeof hdrs.get === 'function') {
            const auth = hdrs.get('Authorization') || hdrs.get('authorization');
            if (auth) tryCheck139Auth(auth);
          } else if (Array.isArray(hdrs)) {
            for (const pair of hdrs) {
              if (Array.isArray(pair) && String(pair[0]).toLowerCase() === 'authorization') {
                tryCheck139Auth(String(pair[1]));
              }
            }
          } else if (typeof hdrs === 'object') {
            for (const k of Object.keys(hdrs)) {
              if (k.toLowerCase() === 'authorization') tryCheck139Auth(String(hdrs[k]));
            }
          }
        };
        if (init && init.headers) checkHdrContainer(init.headers);
        if (input && typeof input === 'object' && input.headers) checkHdrContainer(input.headers);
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
      if (PROVIDER === 'Thunder' || PROVIDER === 'ThunderExpert') {
        const ls = window.localStorage;
        if (ls) {
          let devId = ls.getItem('deviceid') || '';
          for (let i = 0; i < ls.length; i++) {
            const k = ls.key(i) || '';
            if (k.startsWith('credentials_')) {
              const cid = k.slice('credentials_'.length);
              const credObj = JSON.parse(ls.getItem(k) || '{}');
              if (credObj && typeof credObj.refresh_token === 'string' && credObj.refresh_token.length >= 16) {
                let capTok = '';
                try {
                  const capObj = JSON.parse(ls.getItem('captcha_' + cid) || '{}');
                  if (capObj && typeof capObj.token === 'string') capTok = capObj.token;
                } catch (_) {}
                deliver({
                  login_type: 'refresh_token',
                  refresh_token: credObj.refresh_token,
                  client_id: cid,
                  captcha_token: capTok,
                  device_id: devId
                });
                return;
              }
            }
          }
        }
      }
      if (isOplistProvider()) {
        mountOplistHelperBar();
        const rt = findRefreshInDocument(false);
        if (rt) deliver({ refresh_token: rt });
      }
    } catch (_) {}
  }, 650);
})();`
}
