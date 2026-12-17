// RockPan 私有 OAuth 换码与续期代理脚手架（Cloudflare Workers ES Module，零外部依赖）
// 环境变量请在 Cloudflare Dashboard / wrangler secret 中设置，切勿硬编码进代码：
//   BAIDU_CLIENT_ID, BAIDU_CLIENT_SECRET, GOOGLE_CLIENT_ID, GOOGLE_CLIENT_SECRET
//   可选（支持 OneDrive 一键登录）：ONEDRIVE_CLIENT_ID, ONEDRIVE_CLIENT_SECRET

const BAIDU_TOKEN_ENDPOINT = 'https://openapi.baidu.com/oauth/2.0/token';
const GOOGLE_TOKEN_ENDPOINT = 'https://oauth2.googleapis.com/token';
const ONEDRIVE_HOSTS = {
  global: 'https://login.microsoftonline.com',
  cn: 'https://login.chinacloudapi.cn',
  us: 'https://login.microsoftonline.us',
  de: 'https://login.microsoftonline.de',
};

function oneDriveTokenEndpoint(region) {
  const host = ONEDRIVE_HOSTS[(region || 'global').toLowerCase()] || ONEDRIVE_HOSTS.global;
  return `${host}/common/oauth2/v2.0/token`;
}

function jsonReply(data, status = 200) {
  return new Response(JSON.stringify(data), {
    status,
    headers: {
      'content-type': 'application/json; charset=utf-8',
      'cache-control': 'no-store',
    },
  });
}

async function exchangeBaidu(env, code, redirectUri) {
  const cid = (env.BAIDU_CLIENT_ID || '').trim();
  const csec = (env.BAIDU_CLIENT_SECRET || '').trim();
  if (!cid || !csec) return jsonReply({ error: 'baidu_not_configured' }, 503);
  const qs = new URLSearchParams({
    grant_type: 'authorization_code',
    code: String(code || '').trim(),
    client_id: cid,
    client_secret: csec,
    redirect_uri: String(redirectUri || '').trim(),
  });
  const upstream = await fetch(`${BAIDU_TOKEN_ENDPOINT}?${qs.toString()}`, { method: 'GET' });
  const body = await upstream.json();
  return jsonReply(body, upstream.status);
}

async function exchangeGoogle(env, code, redirectUri, codeVerifier) {
  const cid = (env.GOOGLE_CLIENT_ID || '').trim();
  const csec = (env.GOOGLE_CLIENT_SECRET || '').trim();
  if (!cid || !csec) return jsonReply({ error: 'google_not_configured' }, 503);
  const form = new URLSearchParams({
    grant_type: 'authorization_code',
    code: String(code || '').trim(),
    client_id: cid,
    client_secret: csec,
    redirect_uri: String(redirectUri || '').trim(),
  });
  if (codeVerifier) form.set('code_verifier', String(codeVerifier).trim());
  const upstream = await fetch(GOOGLE_TOKEN_ENDPOINT, {
    method: 'POST',
    headers: { 'content-type': 'application/x-www-form-urlencoded' },
    body: form.toString(),
  });
  const body = await upstream.json();
  return jsonReply(body, upstream.status);
}

async function exchangeOneDrive(env, code, redirectUri, codeVerifier, region) {
  const cid = (env.ONEDRIVE_CLIENT_ID || '').trim();
  const csec = (env.ONEDRIVE_CLIENT_SECRET || '').trim();
  if (!cid || !csec) return jsonReply({ error: 'onedrive_not_configured' }, 503);
  const form = new URLSearchParams({
    grant_type: 'authorization_code',
    code: String(code || '').trim(),
    client_id: cid,
    client_secret: csec,
    redirect_uri: String(redirectUri || '').trim(),
  });
  if (codeVerifier) form.set('code_verifier', String(codeVerifier).trim());
  const upstream = await fetch(oneDriveTokenEndpoint(region), {
    method: 'POST',
    headers: { 'content-type': 'application/x-www-form-urlencoded' },
    body: form.toString(),
  });
  const body = await upstream.json();
  return jsonReply(body, upstream.status);
}

async function handleRenew(env, url) {
  const rt = (url.searchParams.get('refresh_ui') || '').trim();
  const drv = (url.searchParams.get('driver_txt') || '').trim();
  if (!rt) return jsonReply({ text: 'missing refresh_ui' }, 400);

  if (drv === 'baiduyun_go') {
    const qs = new URLSearchParams({
      grant_type: 'refresh_token',
      refresh_token: rt,
      client_id: env.BAIDU_CLIENT_ID || '',
      client_secret: env.BAIDU_CLIENT_SECRET || '',
    });
    const res = await fetch(`${BAIDU_TOKEN_ENDPOINT}?${qs.toString()}`, { method: 'GET' });
    const data = await res.json();
    return jsonReply({ access_token: data.access_token || '', refresh_token: data.refresh_token || rt, text: data.error_description || data.error || '' }, res.status);
  }
  if (drv === 'googleui_go') {
    const form = new URLSearchParams({
      grant_type: 'refresh_token',
      refresh_token: rt,
      client_id: env.GOOGLE_CLIENT_ID || '',
      client_secret: env.GOOGLE_CLIENT_SECRET || '',
    });
    const res = await fetch(GOOGLE_TOKEN_ENDPOINT, {
      method: 'POST',
      headers: { 'content-type': 'application/x-www-form-urlencoded' },
      body: form.toString(),
    });
    const data = await res.json();
    return jsonReply({ access_token: data.access_token || '', refresh_token: data.refresh_token || rt, text: data.error_description || data.error || '' }, res.status);
  }
  if (drv === 'onedrive_pr' || drv === 'onedrive_go') {
    const form = new URLSearchParams({
      grant_type: 'refresh_token',
      refresh_token: rt,
      client_id: env.ONEDRIVE_CLIENT_ID || '',
      client_secret: env.ONEDRIVE_CLIENT_SECRET || '',
    });
    const res = await fetch(oneDriveTokenEndpoint(url.searchParams.get('region') || 'global'), {
      method: 'POST',
      headers: { 'content-type': 'application/x-www-form-urlencoded' },
      body: form.toString(),
    });
    const data = await res.json();
    return jsonReply({ access_token: data.access_token || '', refresh_token: data.refresh_token || rt, text: data.error_description || data.error || '' }, res.status);
  }
  return jsonReply({ text: 'unsupported driver_txt' }, 400);
}

export default {
  async fetch(request, env) {
    const url = new URL(request.url);
    if (request.method === 'GET' && url.pathname === '/health') {
      return jsonReply({
        ok: true,
        baidu: Boolean(env.BAIDU_CLIENT_ID && env.BAIDU_CLIENT_SECRET),
        google: Boolean(env.GOOGLE_CLIENT_ID && env.GOOGLE_CLIENT_SECRET),
        onedrive: Boolean(env.ONEDRIVE_CLIENT_ID && env.ONEDRIVE_CLIENT_SECRET),
      });
    }
    if (request.method === 'POST' && url.pathname === '/exchange') {
      const p = await request.json().catch(() => null);
      if (!p || !p.code) return jsonReply({ error: 'invalid_request' }, 400);
      if (p.provider === 'baidu' || p.provider === 'BaiduNetdisk') return exchangeBaidu(env, p.code, p.redirect_uri);
      if (p.provider === 'google' || p.provider === 'gdrive' || p.provider === 'GoogleDrive') return exchangeGoogle(env, p.code, p.redirect_uri, p.code_verifier);
      if (p.provider === 'onedrive' || p.provider === 'Onedrive' || String(p.provider || '').startsWith('onedrive:')) {
        const reg = p.region || (String(p.provider || '').includes(':') ? String(p.provider).split(':')[1] : 'global');
        return exchangeOneDrive(env, p.code, p.redirect_uri, p.code_verifier, reg);
      }
      return jsonReply({ error: 'unsupported_provider' }, 400);
    }
    if (request.method === 'GET' && url.pathname === '/renew') {
      return handleRenew(env, url);
    }
    return jsonReply({ error: 'not_found' }, 404);
  },
};
