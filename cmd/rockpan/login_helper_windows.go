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

// runLoginHelperWindow 以独立子进程运行纯净隔离的 WebView2 官方扫码登录抓码器：
// 1. 父进程通过同卷硬链接 `.rockpan-scan-<id>.exe` 启动本函数，使 WebView2 使用独立缓存目录，退出后自动清理；
// 2. 仅当存在独立代理时附加 `--proxy-server=`，保持原生浏览器兼容态；
// 3. 当 HeadlessQR=true 时仅使用不可见离屏工具窗口抽取活体二维码并回传应用内面板，绝不弹出独立窗口。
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

	// D-018 / S8-03：启动 WebView2 原生 COM CookieManager + 响应拦截引擎；HeadlessQR 模式下绝不回退可见弹窗。
	if err := runNativeWebView2Capture(spec); err == nil {
		return nil
	} else if spec.HeadlessQR {
		return err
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

	w.Init(buildCaptureScript(spec.Provider, false))
	w.Navigate(spec.TargetURL)
	w.Run()
	return nil
}

func buildCaptureScript(provider string, headlessQR bool) string {
	provJSON, _ := json.Marshal(provider)
	headlessStr := "false"
	if headlessQR {
		headlessStr = "true"
	}
	return `(function() {
  const PROVIDER = ` + string(provJSON) + `;
  const HEADLESS_QR = ` + headlessStr + `;
  let delivered = false;
  let lastQR = '';
  let lastScanState = '';
  let lastTabSwitchAt = 0;
  let lastRefreshAt = 0;
  const clickedTabs = typeof WeakSet === 'function' ? new WeakSet() : null;

  function postToHost(obj) {
    try {
      if (window.chrome && window.chrome.webview && typeof window.chrome.webview.postMessage === 'function') {
        window.chrome.webview.postMessage(JSON.stringify(obj));
        return true;
      }
      if (window.top && window.top !== window && typeof window.top.postMessage === 'function') {
        window.top.postMessage({ __rp_bridge: 1, payload: obj }, '*');
        return true;
      }
      if (window.__rockpanDeliverCred) {
        window.__rockpanDeliverCred(JSON.stringify(obj));
        return true;
      }
    } catch (_) {}
    return false;
  }

  function deliver(obj) {
    if (delivered) return;
    delivered = true;
    if (!postToHost(obj)) {
      delivered = false;
    }
  }

  if (window === window.top) {
    window.addEventListener('message', function(ev) {
      if (!ev || !ev.data || ev.data.__rp_bridge !== 1 || !ev.data.payload) return;
      const p = ev.data.payload;
      if (p.event === 'qr_update') {
        if (!delivered) postToHost(p);
        return;
      }
      deliver(p);
    });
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

  // HeadlessQR：后台离屏自动切换官方扫码标签并提取活体二维码 DataURL
  function collectDocs() {
    const docs = [document];
    try {
      const frames = document.querySelectorAll('iframe');
      for (const f of frames) {
        try {
          if (f.contentDocument && f.contentDocument.body) {
            docs.push(f.contentDocument);
          }
        } catch (_) {}
      }
    } catch (_) {}
    return docs;
  }

  function isElementVisible(el, doc) {
    try {
      const win = doc.defaultView || window;
      const st = win.getComputedStyle(el);
      if (!st || st.display === 'none' || st.visibility === 'hidden' || parseFloat(st.opacity || '1') <= 0.08) {
        return false;
      }
      const rc = el.getBoundingClientRect();
      return rc.width >= 88 && rc.height >= 88 && rc.width <= 480 && rc.height <= 480;
    } catch (_) {
      return false;
    }
  }

  function isSquareQRBox(rc) {
    const maxSide = Math.max(rc.width, rc.height);
    if (maxSide < 88 || maxSide > 480) return false;
    return Math.abs(rc.width - rc.height) / maxSide <= 0.25;
  }

  function canvasHasInk(canvas) {
    try {
      const w = canvas.width;
      const h = canvas.height;
      if (w < 60 || h < 60) return false;
      const ctx = canvas.getContext('2d', { willReadFrequently: true });
      if (!ctx) return true;
      const data = ctx.getImageData(0, 0, Math.min(w, 64), Math.min(h, 64)).data;
      let dark = 0;
      let light = 0;
      for (let i = 0; i < data.length; i += 16) {
        const a = data[i + 3];
        if (a < 20) continue;
        const lum = (data[i] * 3 + data[i + 1] * 6 + data[i + 2]) / 10;
        if (lum < 120) dark++;
        if (lum > 180) light++;
        if (dark >= 2 && light >= 2) return true;
      }
      return dark >= 2;
    } catch (_) {
      return true;
    }
  }

  function scoreQRElement(el) {
    const parts = [
      el.id || '',
      typeof el.className === 'string' ? el.className : '',
      el.getAttribute('alt') || '',
      el.getAttribute('src') || ''
    ];
    let cur = el.parentElement;
    for (let depth = 0; cur && depth < 3; depth++) {
      parts.push(cur.id || '');
      parts.push(typeof cur.className === 'string' ? cur.className : '');
      cur = cur.parentElement;
    }
    const meta = parts.join(' ').toLowerCase();
    let score = 1;
    if (/qrcode|qr-code|qr_code|login-qr|scan-qr/.test(meta)) score += 6;
    else if (/\bqr\b|scan|code|erweima/.test(meta)) score += 3;
    if (/avatar|logo|banner|background|\bbg\b|ad-|poster/.test(meta)) score -= 6;
    return score;
  }

  function imgToDataURL(img) {
    const src = (img.currentSrc || img.src || '').trim();
    if (!src) return '';
    if (src.startsWith('data:image/')) {
      return src.length <= 380000 ? src : '';
    }
    try {
      const size = Math.max(128, Math.min(320, Math.max(img.naturalWidth || 240, img.naturalHeight || 240)));
      const c = document.createElement('canvas');
      c.width = size;
      c.height = size;
      const ctx = c.getContext('2d');
      if (!ctx) return '';
      ctx.fillStyle = '#ffffff';
      ctx.fillRect(0, 0, size, size);
      ctx.drawImage(img, 0, 0, size, size);
      const out = c.toDataURL('image/png');
      return out.length <= 380000 ? out : '';
    } catch (_) {
      return '';
    }
  }

  function extractQRFromDocs(docs) {
    let bestDataURL = '';
    let bestScore = -99;
    let foundScanned = false;

    for (const doc of docs) {
      const bodyText = (doc.body && (doc.body.innerText || doc.body.textContent)) || '';
      if (/扫描成功|已扫码|请在手机(上)?确认|确认登录/.test(bodyText)) {
        foundScanned = true;
      }

      const canvases = doc.querySelectorAll('canvas');
      for (const cv of canvases) {
        if (!isElementVisible(cv, doc)) continue;
        const rc = cv.getBoundingClientRect();
        if (!isSquareQRBox(rc) || !canvasHasInk(cv)) continue;
        const sc = scoreQRElement(cv) + 4;
        if (sc <= bestScore) continue;
        try {
          const url = cv.toDataURL('image/png');
          if (url && url.startsWith('data:image/') && url.length <= 380000) {
            bestDataURL = url;
            bestScore = sc;
          }
        } catch (_) {}
      }

      const imgs = doc.querySelectorAll('img');
      for (const im of imgs) {
        if (!im.complete || (im.naturalWidth || 0) < 60 || (im.naturalHeight || 0) < 60) continue;
        if (!isElementVisible(im, doc)) continue;
        const rc = im.getBoundingClientRect();
        if (!isSquareQRBox(rc)) continue;
        const sc = scoreQRElement(im);
        if (sc <= bestScore || sc <= 0) continue;
        const url = imgToDataURL(im);
        if (url) {
          bestDataURL = url;
          bestScore = sc;
        }
      }
    }

    return {
      qrDataURL: bestDataURL,
      scanState: foundScanned ? 'scanned' : 'waiting'
    };
  }

  function trySwitchOrRefreshQRTab(docs) {
    const now = Date.now();
    for (const doc of docs) {
      const bodyText = (doc.body && (doc.body.innerText || doc.body.textContent)) || '';
      const expired = /二维码已失效|二维码已过期|已过期，请刷新|点击刷新二维码/.test(bodyText);
      if (expired && now - lastRefreshAt >= 3000) {
        const btns = doc.querySelectorAll('button, a, [role="button"], span, div');
        for (const el of btns) {
          const txt = (el.textContent || '').trim();
          const aria = (el.getAttribute('aria-label') || '') + ' ' + (el.getAttribute('title') || '');
          const cls = typeof el.className === 'string' ? el.className : '';
          if ((txt.length <= 16 && /刷新|重新获取|重试/.test(txt)) || /refresh|reload/i.test(aria + ' ' + cls)) {
            const rc = el.getBoundingClientRect();
            if (rc.width > 0 && rc.height > 0 && rc.width <= 260) {
              lastRefreshAt = now;
              el.click();
              return;
            }
          }
        }
      }
    }

    if (now - lastTabSwitchAt < 1500) return;
    for (const doc of docs) {
      const candidates = doc.querySelectorAll('button, a, [role="tab"], [role="button"], li, span, div, i');
      for (const el of candidates) {
        if (clickedTabs && clickedTabs.has(el)) continue;
        if (el.querySelector && el.querySelector('canvas, img')) continue;
        const rc = el.getBoundingClientRect();
        if (rc.width <= 0 || rc.height <= 0 || rc.width > 260 || rc.height > 90) continue;
        const txt = (el.textContent || '').trim();
        const meta = ((el.getAttribute('aria-label') || '') + ' ' + (el.getAttribute('title') || '') + ' ' + (typeof el.className === 'string' ? el.className : '')).toLowerCase();
        const textMatch = txt.length > 0 && txt.length <= 20 && /扫码登录|二维码登录|app扫码|扫码/.test(txt) && !/下载|协议|隐私|帮助|关闭/.test(txt);
        const iconMatch = /qr[-_]?tab|scan[-_]?tab|to[-_]?qr|qrcode[-_]?switch|login[-_]?qr|switch[-_]?qr/.test(meta) && !/refresh|reload|close|back/.test(meta);
        if (textMatch || iconMatch) {
          if (clickedTabs) clickedTabs.add(el);
          lastTabSwitchAt = now;
          el.click();
          return;
        }
      }
    }
  }

  // 定时轮询 Storage 与 HeadlessQR 活体二维码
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
          const devId = ls.getItem('deviceid') || '';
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
      if (HEADLESS_QR) {
        const docs = collectDocs();
        const res = extractQRFromDocs(docs);
        if (!res.qrDataURL) {
          trySwitchOrRefreshQRTab(docs);
        } else {
          if (res.qrDataURL !== lastQR || res.scanState !== lastScanState) {
            lastQR = res.qrDataURL;
            lastScanState = res.scanState;
            postToHost({
              event: 'qr_update',
              qr_data_url: res.qrDataURL,
              scan_state: res.scanState
            });
          }
        }
      }
    } catch (_) {}
  }, 700);
})();`
}
