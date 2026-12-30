<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import {
  ArrowLeft,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Cloud,
  Copy,
  Download,
  ExternalLink,
  FolderCheck,
  HardDrive,
  KeyRound,
  Loader2,
  QrCode,
  RefreshCw,
  Smartphone,
  Trash2,
  Upload
} from 'lucide-vue-next'
import {
  api,
  APIError,
  type DriveConnectCatalogResponse,
  type DriveConnectMethodKey,
  type DriveConnectProviderDTO,
  type DriveConnectSessionDTO,
  type ProxyDetectResponse
} from '../api/client'
import { deleteOAuthApp, listOAuthApps, saveOAuthApp, type OAuthAppStatusDTO } from '../api/oauthApps'
import { triggerHaptic } from '../utils/haptics'
import RpSegmented, { type SegmentedOption } from './RpSegmented.vue'
import RpSheet from './RpSheet.vue'
import RpSwitch from './RpSwitch.vue'

const OAUTH_APP_DRIVERS = new Set(['BaiduNetdisk', 'AliyundriveOpen', 'GoogleDrive', 'Onedrive'])

const props = withDefaults(
  defineProps<{
    open: boolean
    initialDriver?: string
    developerMode?: boolean
    layoutMode?: 'desktop' | 'tablet' | 'phone'
  }>(),
  {
    initialDriver: '',
    developerMode: false,
    layoutMode: 'desktop'
  }
)

const emit = defineEmits<{
  close: []
  connected: [
    payload: {
      accountId: string
      driver: string
      mountedLetter?: string
    }
  ]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const catalog = ref<DriveConnectCatalogResponse | null>(null)
const oauthApps = ref<OAuthAppStatusDTO[]>([])
const loadingCatalog = ref(false)
const showExtended = ref(false)
const showOptionalConfig = ref(false)
const showOAuthAppConfig = ref(false)
const showOAuthFallbackBox = ref(false)

const selectedProvider = ref<DriveConnectProviderDTO | null>(null)
const activeMethod = ref<DriveConnectMethodKey>('native_qr')
const session = ref<DriveConnectSessionDTO | null>(null)
const busy = ref(false)
const openingBrowser = ref(false)
const oauthSaving = ref(false)
const statusError = ref('')
const copiedAuthLink = ref(false)

const proxyDetecting = ref(false)
const proxyInfo = ref<ProxyDetectResponse | null>(null)
const dirCheckHint = ref('')
const dirCheckValid = ref<boolean | null>(null)

const form = reactive({
  label: '',
  rootDir: '/',
  proxy: '',
  useProxy: false,
  enableBackup: true,
  phoneOrUser: '',
  password: '',
  smsCode: '',
  pastedCallback: '',
  rawDevPayload: ''
})

const oauthForm = reactive({
  clientId: '',
  clientSecret: ''
})

const s3Form = reactive({
  endpoint: '',
  bucket: '',
  region: 'us-east-1',
  accessKeyId: '',
  secretAccessKey: '',
  sessionToken: '',
  customHost: '',
  listVersion: 'v2',
  forcePathStyle: false
})

const odForm = reactive({
  region: 'global',
  clientId: '',
  clientSecret: '',
  refreshToken: '',
  redirectUri: 'http://localhost',
  isSharepoint: false,
  siteId: ''
})

const pkPlatform = ref<'android' | 'web' | 'pc'>('android')

let pollTimer: number | null = null
let copyResetTimer: number | null = null

const isAndroidHost = computed(
  () => typeof window !== 'undefined' && Boolean(window.RockPanAndroid)
)
const isGoogleProvider = computed(() => selectedProvider.value?.driver === 'GoogleDrive')
const isOneDriveProvider = computed(() => selectedProvider.value?.driver === 'Onedrive')
const googleJsonInputRef = ref<HTMLInputElement | null>(null)
const launchedInAppUrl = ref('')

const isOAuthCapable = computed(() =>
  Boolean(selectedProvider.value && OAUTH_APP_DRIVERS.has(selectedProvider.value.driver))
)

const currentOAuthApp = computed<OAuthAppStatusDTO | null>(() => {
  const drv = selectedProvider.value?.driver
  if (!drv) return null
  return oauthApps.value.find((item) => item.driver === drv) ?? null
})

const hasAnyOAuthReady = computed(() =>
  Boolean(currentOAuthApp.value?.configured || currentOAuthApp.value?.built_in)
)

const needsOAuthBeforeConnect = computed(() => {
  if (!isOAuthCapable.value || hasAnyOAuthReady.value) return false
  if (
    selectedProvider.value?.driver === 'BaiduNetdisk' &&
    (activeMethod.value === 'native_qr' || activeMethod.value === 'android_webview_login')
  ) {
    return false
  }
  return (
    activeMethod.value === 'native_qr' ||
    activeMethod.value === 'webview_scan' ||
    activeMethod.value === 'android_webview_login' ||
    activeMethod.value === 'oauth_browser'
  )
})

const isInAppQRMethod = computed(
  () => activeMethod.value === 'native_qr' || activeMethod.value === 'webview_scan'
)

const visibleFallbackMethods = computed(() => {
  const prov = selectedProvider.value
  if (!prov) return []
  return (prov.fallback_methods ?? []).filter((opt) => opt.method !== activeMethod.value)
})

const allConnectMethods = computed(() => {
  const prov = selectedProvider.value
  if (!prov) return []
  const seen = new Set<DriveConnectMethodKey>()
  const list: Array<{ method: DriveConnectMethodKey; label: string; hint: string }> = []
  seen.add(prov.primary_method)
  list.push({
    method: prov.primary_method,
    label: prov.primary_label,
    hint: prov.primary_hint
  })
  for (const opt of prov.fallback_methods ?? []) {
    if (seen.has(opt.method)) continue
    seen.add(opt.method)
    list.push(opt)
  }
  return list
})

const methodSegmentOptions = computed<SegmentedOption[]>(() =>
  allConnectMethods.value.map((m) => ({
    value: m.method,
    label: m.label
  }))
)

const sheetTitle = computed(() => {
  if (!selectedProvider.value) {
    return '添加云端网盘'
  }
  return `连接 ${selectedProvider.value.name}`
})

function stopPolling() {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
}

function clearCopyTimer() {
  if (copyResetTimer !== null) {
    window.clearTimeout(copyResetTimer)
    copyResetTimer = null
  }
}

function resetProviderState() {
  stopPolling()
  clearCopyTimer()
  session.value = null
  busy.value = false
  openingBrowser.value = false
  oauthSaving.value = false
  statusError.value = ''
  copiedAuthLink.value = false
  showOptionalConfig.value = false
  showOAuthAppConfig.value = false
  showOAuthFallbackBox.value = false
  dirCheckHint.value = ''
  dirCheckValid.value = null
  form.label = ''
  form.rootDir = '/'
  form.proxy = ''
  form.useProxy = false
  form.phoneOrUser = ''
  form.password = ''
  form.smsCode = ''
  form.pastedCallback = ''
  form.rawDevPayload = ''
  launchedInAppUrl.value = ''
  oauthForm.clientId = ''
  oauthForm.clientSecret = ''
  s3Form.endpoint = ''
  s3Form.bucket = ''
  s3Form.region = 'us-east-1'
  s3Form.accessKeyId = ''
  s3Form.secretAccessKey = ''
  s3Form.sessionToken = ''
  s3Form.customHost = ''
  s3Form.listVersion = 'v2'
  s3Form.forcePathStyle = false
  odForm.region = 'global'
  odForm.clientId = ''
  odForm.clientSecret = ''
  odForm.refreshToken = ''
  odForm.redirectUri = 'http://localhost'
  odForm.isSharepoint = false
  odForm.siteId = ''
  pkPlatform.value = 'android'
}

function resetAll() {
  resetProviderState()
  selectedProvider.value = null
  showExtended.value = false
  proxyInfo.value = null
}

function upsertOAuthAppItem(next: OAuthAppStatusDTO) {
  const idx = oauthApps.value.findIndex((item) => item.driver === next.driver)
  if (idx >= 0) {
    const copy = [...oauthApps.value]
    copy[idx] = next
    oauthApps.value = copy
  } else {
    oauthApps.value = [...oauthApps.value, next]
  }
}

async function loadCatalogAndMaybeSelect() {
  loadingCatalog.value = true
  statusError.value = ''
  try {
    const [res, appsRes] = await Promise.all([
      api.getDriveConnectCatalog(),
      listOAuthApps().catch(() => ({ apps: [] as OAuthAppStatusDTO[] }))
    ])
    catalog.value = res
    oauthApps.value = Array.isArray(appsRes?.apps) ? appsRes.apps : []
    if (props.initialDriver) {
      const target =
        res.primary?.find((p) => p.driver === props.initialDriver) ||
        res.extended?.find((p) => p.driver === props.initialDriver) ||
        null
      if (target) {
        if (target.tier === 'extended') {
          showExtended.value = true
        }
        await selectProvider(target)
      }
    }
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '加载网盘清单失败'
  } finally {
    loadingCatalog.value = false
  }
}

async function detectProxyForProvider(prov: DriveConnectProviderDTO) {
  if (!prov.needs_proxy) return
  proxyDetecting.value = true
  try {
    const det = await api.detectLocalProxies()
    proxyInfo.value = det
    if (det.found && det.recommended && !form.proxy.trim()) {
      form.proxy = det.recommended
    }
  } catch {
    // 探测失败允许用户手动补充代理地址
  } finally {
    proxyDetecting.value = false
  }
}

async function selectProvider(prov: DriveConnectProviderDTO) {
  triggerHaptic('light')
  resetProviderState()
  selectedProvider.value = prov
  activeMethod.value = prov.primary_method

  if (needsOAuthBeforeConnect.value) {
    showOAuthAppConfig.value = true
    return
  }

  if (
    prov.primary_method === 'native_qr' ||
    prov.primary_method === 'webview_scan' ||
    prov.primary_method === 'android_webview_login' ||
    prov.primary_method === 'oauth_browser'
  ) {
    await startPrimaryFlow()
  }
}

function backToPicker() {
  resetProviderState()
  selectedProvider.value = null
}

async function switchMethod(method: DriveConnectMethodKey) {
  stopPolling()
  session.value = null
  statusError.value = ''
  copiedAuthLink.value = false
  launchedInAppUrl.value = ''
  activeMethod.value = method
  form.smsCode = ''
  form.pastedCallback = ''
  if (needsOAuthBeforeConnect.value) {
    showOAuthAppConfig.value = true
    return
  }
  if (
    method === 'native_qr' ||
    method === 'webview_scan' ||
    method === 'android_webview_login' ||
    method === 'oauth_browser'
  ) {
    await startPrimaryFlow()
  }
}

async function validatePresetDirectory() {
  const dir = form.rootDir.trim()
  if (!dir || dir === '/') {
    dirCheckHint.value = '将挂载整个网盘根目录'
    dirCheckValid.value = true
    return
  }
  try {
    const res = await api.validatePresetDir({
      driver: selectedProvider.value?.driver,
      root_dir: dir
    })
    form.rootDir = res.normalized_path
    dirCheckValid.value = res.valid
    dirCheckHint.value = res.message
  } catch (err) {
    dirCheckValid.value = false
    dirCheckHint.value = err instanceof Error ? err.message : '目录格式校验失败'
  }
}

function handleConfirmedSession(res: DriveConnectSessionDTO) {
  stopPolling()
  session.value = res
  const drvName = res.driver || selectedProvider.value?.driver || ''
  const msg = res.mounted_letter
    ? `${selectedProvider.value?.name || '网盘'}已连接并自动挂载至 ${res.mounted_letter}`
    : `${selectedProvider.value?.name || '网盘'}已安全连接`
  emit('notify', 'success', msg)
  emit('connected', {
    accountId: res.account_id || '',
    driver: drvName,
    mountedLetter: res.mounted_letter
  })
  emit('close')
}

function startPolling(connectId: string) {
  stopPolling()
  pollTimer = window.setInterval(async () => {
    try {
      const next = await api.pollDriveConnect(connectId)
      session.value = next
      if (next.state === 'confirmed') {
        handleConfirmedSession(next)
      } else if (next.state === 'expired' || next.state === 'error') {
        stopPolling()
      }
    } catch {
      // 单次网络抖动保持轮询直到会话超时
    }
  }, 1200)
}

async function startPrimaryFlow() {
  const prov = selectedProvider.value
  if (!prov || busy.value) return
  if (needsOAuthBeforeConnect.value) {
    showOAuthAppConfig.value = true
    statusError.value = '请先在下方填写并保存自建 OAuth 应用 Client ID 与 Client Secret'
    return
  }

  busy.value = true
  statusError.value = ''
  copiedAuthLink.value = false
  try {
    const effectiveProxy = prov.needs_proxy
      ? (form.useProxy ? form.proxy.trim() || undefined : undefined)
      : (form.proxy.trim() || undefined)

    const res = await api.startDriveConnect({
      driver: prov.driver,
      method: activeMethod.value,
      label: form.label.trim() || undefined,
      root_dir: form.rootDir.trim() || '/',
      proxy: effectiveProxy,
      use_proxy: prov.needs_proxy ? form.useProxy : undefined,
      use_online_api: false,
      use_web_fallback: false,
      headless_qr: activeMethod.value === 'webview_scan' ? true : undefined,
      enable_backup: prov.supports_backup_driver ? form.enableBackup : undefined,
      auto_mount: true,
      profile: 'stream',
      region: isOneDriveProvider.value ? odForm.region : undefined,
      open_browser: false
    })
    session.value = res
    if (prov.needs_proxy && form.useProxy && res.proxy_url && !form.proxy.trim()) {
      form.proxy = res.proxy_url
    }
    if (res.state === 'confirmed') {
      handleConfirmedSession(res)
      return
    }
    if (res.connect_id && (res.state === 'waiting' || res.state === 'scanned')) {
      startPolling(res.connect_id)
      if (
        activeMethod.value === 'android_webview_login' &&
        res.auth_url &&
        res.deliver_url &&
        res.ipc_key &&
        launchedInAppUrl.value !== res.connect_id
      ) {
        launchedInAppUrl.value = res.connect_id
        launchInAppWebViewFromSession(res)
      }
    }
  } catch (err) {
    statusError.value = err instanceof APIError ? err.message : '发起连接失败，请重试'
  } finally {
    busy.value = false
  }
}

async function saveOAuthConfig() {
  const prov = selectedProvider.value
  if (!prov || oauthSaving.value) return
  const cid = oauthForm.clientId.trim()
  const csec = oauthForm.clientSecret.trim()
  if (!cid || !csec) {
    statusError.value = '请完整填写开放平台应用的 Client ID 与 Client Secret'
    return
  }

  oauthSaving.value = true
  statusError.value = ''
  try {
    const res = await saveOAuthApp({
      driver: prov.driver,
      client_id: cid,
      client_secret: csec
    })
    upsertOAuthAppItem(res.app)
    oauthForm.clientId = ''
    oauthForm.clientSecret = ''
    showOAuthAppConfig.value = false
    emit('notify', 'success', `${prov.name} OAuth 凭据已加密保存`)
    if (
      activeMethod.value === 'native_qr' ||
      activeMethod.value === 'webview_scan' ||
      activeMethod.value === 'android_webview_login' ||
      activeMethod.value === 'oauth_browser'
    ) {
      await startPrimaryFlow()
    }
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '保存 OAuth 应用凭据失败'
  } finally {
    oauthSaving.value = false
  }
}

async function removeOAuthConfig() {
  const prov = selectedProvider.value
  if (!prov || oauthSaving.value) return
  oauthSaving.value = true
  statusError.value = ''
  try {
    const res = await deleteOAuthApp(prov.driver)
    upsertOAuthAppItem(res.app)
    emit('notify', 'info', `已移除 ${prov.name} 自定义 OAuth 凭据`)
    if (!res.app.built_in) {
      stopPolling()
      session.value = null
      showOAuthAppConfig.value = true
    } else if (
      activeMethod.value === 'native_qr' ||
      activeMethod.value === 'webview_scan' ||
      activeMethod.value === 'oauth_browser'
    ) {
      await startPrimaryFlow()
    }
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '移除 OAuth 应用凭据失败'
  } finally {
    oauthSaving.value = false
  }
}

async function copyAuthURL() {
  const url = session.value?.auth_url?.trim()
  if (!url) return
  try {
    await navigator.clipboard.writeText(url)
    copiedAuthLink.value = true
    clearCopyTimer()
    copyResetTimer = window.setTimeout(() => {
      copiedAuthLink.value = false
    }, 2400)
    emit('notify', 'success', '已复制官方授权链接')
  } catch {
    showOAuthFallbackBox.value = true
    emit('notify', 'info', '请长按或手动选中下方授权链接复制')
  }
}

async function openExternalAuthURL(rawURL: string, successToast: string) {
  const clean = rawURL.trim()
  if (!clean.startsWith('https://')) {
    statusError.value = '仅支持跳转合法的 https:// 官方授权页面'
    return
  }
  openingBrowser.value = true
  statusError.value = ''
  try {
    const androidBridge = typeof window !== 'undefined' ? window.RockPanAndroid : undefined
    if (typeof androidBridge?.openExternalUrl === 'function') {
      if (androidBridge.openExternalUrl(clean)) {
        emit('notify', 'info', successToast)
        return
      }
    }
    await api.openExternalURL(clean)
    emit('notify', 'info', successToast)
  } catch (err) {
    statusError.value =
      err instanceof Error ? err.message : '拉起系统浏览器失败，请点击下方「复制授权链接」手动在浏览器打开'
  } finally {
    openingBrowser.value = false
  }
}

async function openAuthInBrowser() {
  if (
    !session.value?.auth_url ||
    session.value.state === 'error' ||
    session.value.state === 'expired'
  ) {
    await startPrimaryFlow()
  }
  const authUrl = session.value?.auth_url?.trim() || ''
  if (!authUrl) return
  const toastMsg = isAndroidHost.value
    ? '已在系统浏览器打开授权页面（可复用已登录 Google 账号），完成后自动返回'
    : '已在系统浏览器打开官方授权页，完成后将自动回环挂盘'
  await openExternalAuthURL(authUrl, toastMsg)
}

async function pollNowIfWaiting() {
  if (
    !props.open ||
    (activeMethod.value !== 'oauth_browser' && activeMethod.value !== 'android_webview_login')
  ) {
    return
  }
  const cid = session.value?.connect_id
  const st = session.value?.state
  if (!cid || (st !== 'waiting' && st !== 'scanned')) return
  try {
    const next = await api.pollDriveConnect(cid)
    session.value = next
    if (next.state === 'confirmed') {
      handleConfirmedSession(next)
    } else if (next.state === 'expired' || next.state === 'error') {
      stopPolling()
    }
  } catch {
    // 返回前台首拍网络抖动时保留定时器继续兜底
  }
}

function launchInAppWebViewFromSession(s: DriveConnectSessionDTO | null = session.value) {
  if (!s || !s.auth_url || !s.deliver_url || !s.ipc_key) return
  const androidBridge = typeof window !== 'undefined' ? window.RockPanAndroid : undefined
  if (typeof androidBridge?.openInAppLogin === 'function') {
    const originsJson = JSON.stringify(s.capture_origins ?? [])
    const ok = androidBridge.openInAppLogin(
      s.driver,
      `官方网页登录 — ${selectedProvider.value?.name || s.driver}`,
      s.auth_url,
      s.deliver_url,
      s.ipc_key,
      originsJson
    )
    if (ok) {
      emit('notify', 'info', '已打开官方网页登录页面，完成后将自动返回并绑定')
      return
    }
  }
  statusError.value = '当前端不支持内置移动端网页容器，请切换其他连接方式或使用桌面端'
}

function handleSaveQRToGallery() {
  const qr = session.value?.qr_data_url?.trim()
  const drv = selectedProvider.value?.driver || 'drive'
  if (!qr) return
  const androidBridge = typeof window !== 'undefined' ? window.RockPanAndroid : undefined
  if (typeof androidBridge?.saveQRImageToGallery !== 'function') {
    emit('notify', 'info', '请长按上方二维码图片保存至相册')
    return
  }
  try {
    const raw = androidBridge.saveQRImageToGallery(qr, `rockpan-${drv}-qr.png`)
    const parsed = JSON.parse(raw) as { ok?: boolean; display_path?: string; error?: string }
    if (parsed.ok) {
      emit('notify', 'success', `二维码已保存至 ${parsed.display_path || '相册'}，可打开官方 App 扫一扫`)
    } else {
      emit('notify', 'error', parsed.error || '保存二维码失败')
    }
  } catch {
    emit('notify', 'error', '保存二维码失败，请长按图片保存')
  }
}

function handleLaunchCloudApp() {
  const drv = selectedProvider.value?.driver || ''
  const androidBridge = typeof window !== 'undefined' ? window.RockPanAndroid : undefined
  if (!drv || typeof androidBridge?.launchCloudApp !== 'function') return
  const ok = androidBridge.launchCloudApp(drv)
  if (!ok) {
    emit('notify', 'info', `未检测到已安装的 ${selectedProvider.value?.name || '对应'} App，请手动打开并扫描相册二维码`)
  }
}

function triggerGoogleJsonPicker() {
  googleJsonInputRef.value?.click()
}

async function handleGoogleClientJsonPicked(ev: Event) {
  const input = ev.target as HTMLInputElement | null
  const file = input?.files?.[0]
  if (!file) return
  try {
    const text = await file.text()
    const raw = JSON.parse(text) as {
      installed?: { client_id?: string; client_secret?: string }
      web?: { client_id?: string; client_secret?: string }
      client_id?: string
      client_secret?: string
    }
    const block = raw.installed || raw.web || raw
    const cid = (block.client_id || '').trim()
    const csec = (block.client_secret || '').trim()
    if (!cid || !csec) {
      statusError.value = '该 JSON 文件缺少 client_id 或 client_secret，请确认下载的是 Google OAuth 客户端 JSON'
      return
    }
    oauthForm.clientId = cid
    oauthForm.clientSecret = csec
    await saveOAuthConfig()
  } catch {
    statusError.value = '解析 Google OAuth JSON 文件失败，请检查文件是否完整'
  } finally {
    if (input) input.value = ''
  }
}

async function submitSmsStart() {
  const prov = selectedProvider.value
  if (!prov || busy.value) return
  if (!form.phoneOrUser.trim() || !form.password.trim()) {
    statusError.value = '请输入绑定的手机号与密码以获取短信验证码'
    return
  }
  busy.value = true
  statusError.value = ''
  try {
    const res = await api.startDriveConnect({
      driver: prov.driver,
      method: 'sms',
      phone: form.phoneOrUser.trim(),
      password: form.password,
      label: form.label.trim() || undefined,
      root_dir: form.rootDir.trim() || '/',
      proxy: form.proxy.trim() || undefined,
      enable_backup: prov.supports_backup_driver ? form.enableBackup : undefined,
      auto_mount: true,
      profile: 'stream'
    })
    session.value = res
    if (res.state === 'confirmed') {
      handleConfirmedSession(res)
    }
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '发送短信验证码失败'
  } finally {
    busy.value = false
  }
}

async function submitSmsVerify() {
  if (!session.value?.connect_id || busy.value) return
  if (!form.smsCode.trim()) {
    statusError.value = '请输入收到的短信验证码'
    return
  }
  busy.value = true
  statusError.value = ''
  try {
    const res = await api.verifyDriveConnect(session.value.connect_id, {
      sms_code: form.smsCode.trim()
    })
    if (res.state === 'confirmed') {
      handleConfirmedSession(res)
    } else {
      session.value = res
    }
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '验证码校验失败'
  } finally {
    busy.value = false
  }
}

async function submitPasswordLogin() {
  const prov = selectedProvider.value
  if (!prov || busy.value) return
  if (!form.phoneOrUser.trim() || !form.password.trim()) {
    statusError.value = '请输入账号与密码'
    return
  }
  busy.value = true
  statusError.value = ''
  try {
    const effectiveProxy = prov.needs_proxy
      ? (form.useProxy ? form.proxy.trim() || undefined : undefined)
      : (form.proxy.trim() || undefined)

    const res = await api.startDriveConnect({
      driver: prov.driver,
      method: 'password',
      username: form.phoneOrUser.trim(),
      password: form.password,
      label: form.label.trim() || undefined,
      root_dir: form.rootDir.trim() || '/',
      proxy: effectiveProxy,
      use_proxy: prov.needs_proxy ? form.useProxy : undefined,
      enable_backup: prov.supports_backup_driver ? form.enableBackup : undefined,
      auto_mount: true,
      profile: 'stream',
      addition: prov.driver === 'PikPak' ? { platform: pkPlatform.value } : undefined
    })
    if (res.state === 'confirmed') {
      handleConfirmedSession(res)
    }
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '账号密码登录失败'
  } finally {
    busy.value = false
  }
}

async function submitS3Config() {
  const prov = selectedProvider.value
  if (!prov || busy.value) return
  if (
    !s3Form.endpoint.trim() ||
    !s3Form.bucket.trim() ||
    !s3Form.accessKeyId.trim() ||
    !s3Form.secretAccessKey.trim()
  ) {
    statusError.value = '请完整填写 S3 Endpoint、存储桶 Bucket、AccessKey ID 与 SecretAccessKey'
    return
  }
  busy.value = true
  statusError.value = ''
  try {
    const res = await api.startDriveConnect({
      driver: prov.driver,
      method: 's3_config',
      label: form.label.trim() || undefined,
      root_dir: form.rootDir.trim() || '/',
      proxy: form.proxy.trim() || undefined,
      auto_mount: true,
      profile: 'stream',
      addition: {
        endpoint: s3Form.endpoint.trim(),
        bucket: s3Form.bucket.trim(),
        region: s3Form.region.trim() || 'us-east-1',
        access_key_id: s3Form.accessKeyId.trim(),
        secret_access_key: s3Form.secretAccessKey.trim(),
        session_token: s3Form.sessionToken.trim() || undefined,
        custom_host: s3Form.customHost.trim() || undefined,
        list_object_version: s3Form.listVersion,
        force_path_style: s3Form.forcePathStyle
      }
    })
    if (res.state === 'confirmed') {
      handleConfirmedSession(res)
    }
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '接入 S3 对象存储失败'
  } finally {
    busy.value = false
  }
}

async function submitOneDriveConfig() {
  const prov = selectedProvider.value
  if (!prov || busy.value) return
  if (!odForm.clientId.trim() || !odForm.clientSecret.trim() || !odForm.refreshToken.trim()) {
    statusError.value = '请完整填写 Client ID、Client Secret 与 Refresh Token'
    return
  }
  busy.value = true
  statusError.value = ''
  try {
    const res = await api.startDriveConnect({
      driver: prov.driver,
      method: 'onedrive_token',
      label: form.label.trim() || undefined,
      root_dir: form.rootDir.trim() || '/',
      proxy: form.useProxy ? form.proxy.trim() || undefined : undefined,
      use_proxy: form.useProxy,
      auto_mount: true,
      profile: 'stream',
      addition: {
        region: odForm.region,
        client_id: odForm.clientId.trim(),
        client_secret: odForm.clientSecret.trim(),
        refresh_token: odForm.refreshToken.trim(),
        redirect_uri: odForm.redirectUri.trim() || 'http://localhost',
        is_sharepoint: odForm.isSharepoint,
        site_id: odForm.isSharepoint ? odForm.siteId.trim() || undefined : undefined
      }
    })
    if (res.state === 'confirmed') {
      handleConfirmedSession(res)
    }
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '接入 OneDrive 失败'
  } finally {
    busy.value = false
  }
}

async function submitOAuthPasted() {
  if (!session.value?.connect_id || busy.value) return
  if (!form.pastedCallback.trim()) {
    statusError.value = '请先粘贴授权跳转后的完整回调地址'
    return
  }
  busy.value = true
  statusError.value = ''
  try {
    const res = await api.verifyDriveConnect(session.value.connect_id, {
      pasted_input: form.pastedCallback.trim()
    })
    if (res.state === 'confirmed') {
      handleConfirmedSession(res)
    }
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '授权回调验证失败'
  } finally {
    busy.value = false
  }
}

async function submitDeveloperImport() {
  const prov = selectedProvider.value
  if (!prov || busy.value) return
  const raw = form.rawDevPayload.trim()
  if (!raw) {
    statusError.value = '请输入网盘 Token、Cookie 或结构化 JSON 凭据'
    return
  }
  let parsed: Record<string, unknown> | undefined
  let pastedInput: string | undefined
  if (raw.startsWith('{')) {
    try {
      parsed = JSON.parse(raw) as Record<string, unknown>
    } catch {
      statusError.value = 'JSON 格式无法解析，请确认花括号与字段引号完整，或直接粘贴纯 Token 文本'
      return
    }
  } else {
    pastedInput = raw
  }
  busy.value = true
  statusError.value = ''
  try {
    const res = await api.startDriveConnect({
      driver: prov.driver,
      method: 'manual_token',
      label: form.label.trim() || undefined,
      root_dir: form.rootDir.trim() || '/',
      proxy: form.proxy.trim() || undefined,
      use_online_api: Boolean(parsed?.use_online_api),
      auto_mount: true,
      profile: 'stream',
      pasted_input: pastedInput,
      addition: parsed
    })
    if (res.state === 'confirmed') {
      handleConfirmedSession(res)
    }
  } catch (err) {
    statusError.value = err instanceof Error ? err.message : '导入连接失败'
  } finally {
    busy.value = false
  }
}

watch(
  () => form.useProxy,
  async (enabled) => {
    const prov = selectedProvider.value
    if (!prov || !prov.needs_proxy) return
    if (enabled) {
      await detectProxyForProvider(prov)
    }
    if (activeMethod.value === 'oauth_browser' && hasAnyOAuthReady.value && !busy.value) {
      await startPrimaryFlow()
    }
  }
)

watch(
  () => props.open,
  (val) => {
    if (val) {
      resetAll()
      void loadCatalogAndMaybeSelect()
    } else {
      resetAll()
    }
  },
  { immediate: true }
)

function handleWindowOAuthReturn() {
  void pollNowIfWaiting()
}

function handleVisibilityReturn() {
  if (typeof document !== 'undefined' && document.visibilityState === 'visible') {
    void pollNowIfWaiting()
  }
}

onMounted(() => {
  window.addEventListener('rockpan:oauth-return', handleWindowOAuthReturn)
  document.addEventListener('visibilitychange', handleVisibilityReturn)
})

onUnmounted(() => {
  window.removeEventListener('rockpan:oauth-return', handleWindowOAuthReturn)
  document.removeEventListener('visibilitychange', handleVisibilityReturn)
  stopPolling()
  clearCopyTimer()
})
</script>

<template>
  <RpSheet :open="open" :title="sheetTitle" @close="emit('close')">
    <div v-if="loadingCatalog" class="add-drive__loading">
      <Loader2 :size="20" :stroke-width="1.5" class="add-drive__spin" />
      <span>正在读取网盘支持列表…</span>
    </div>

    <!-- 视图一：首屏五大主力网盘 + 折叠更多网盘 -->
    <div v-else-if="!selectedProvider && catalog" class="add-drive__picker">
      <p class="add-drive__intro">
        选择要连接的网盘，全部扫码与授权均在应用内直接完成并自动加密挂载。
      </p>

      <div class="add-drive__section-label">主力网盘</div>
      <div class="add-drive__grid">
        <button
          v-for="item in catalog.primary"
          :key="item.driver"
          type="button"
          class="add-drive__card"
          @click="selectProvider(item)"
        >
          <div class="add-drive__card-icon">
            <Cloud :size="20" :stroke-width="1.5" />
          </div>
          <div class="add-drive__card-main">
            <div class="add-drive__card-title-row">
              <span class="add-drive__card-title">{{ item.name }}</span>
              <span class="add-drive__card-chip">{{ item.primary_label }}</span>
            </div>
            <div class="add-drive__card-desc">{{ item.tagline }}</div>
          </div>
          <ChevronRight :size="18" :stroke-width="1.5" class="add-drive__chevron" />
        </button>
      </div>

      <button
        type="button"
        class="add-drive__expand-btn"
        :aria-expanded="showExtended"
        @click="showExtended = !showExtended"
      >
        <span>更多网盘与对象存储（夸克 · UC · 阿里云盘 · 迅雷 · OneDrive · PikPak · S3）</span>
        <ChevronUp v-if="showExtended" :size="16" :stroke-width="1.5" />
        <ChevronDown v-else :size="16" :stroke-width="1.5" />
      </button>

      <div v-if="showExtended" class="add-drive__grid add-drive__grid--extended">
        <button
          v-for="item in catalog.extended"
          :key="item.driver"
          type="button"
          class="add-drive__card"
          @click="selectProvider(item)"
        >
          <div class="add-drive__card-icon add-drive__card-icon--muted">
            <HardDrive :size="20" :stroke-width="1.5" />
          </div>
          <div class="add-drive__card-main">
            <div class="add-drive__card-title-row">
              <span class="add-drive__card-title">{{ item.name }}</span>
              <span v-if="item.experimental" class="rp-badge rp-badge--warn">实验性</span>
              <span v-else class="add-drive__card-chip">{{ item.primary_label }}</span>
            </div>
            <div class="add-drive__card-desc">{{ item.tagline }}</div>
          </div>
          <ChevronRight :size="18" :stroke-width="1.5" class="add-drive__chevron" />
        </button>
      </div>
    </div>

    <!-- 视图二：应用内闭环登录面板 -->
    <div v-else-if="selectedProvider" class="add-drive__flow">
      <div class="add-drive__flow-top">
        <button
          type="button"
          class="add-drive__back-btn"
          @click="backToPicker"
        >
          <ChevronLeft v-if="layoutMode === 'phone'" :size="19" :stroke-width="2.1" aria-hidden="true" />
          <ArrowLeft v-else :size="16" :stroke-width="1.5" aria-hidden="true" />
          <span>全部网盘</span>
        </button>
        <div class="add-drive__flow-badges">
          <span v-if="selectedProvider.experimental" class="rp-badge rp-badge--warn">实验性</span>
          <span v-if="currentOAuthApp?.configured" class="rp-badge rp-badge--ok">
            自建应用 {{ currentOAuthApp.client_id_mask }}
          </span>
          <span v-else-if="currentOAuthApp?.built_in || session?.used_private_oauth" class="rp-badge rp-badge--ok">
            内置通道就绪
          </span>
        </div>
      </div>

      <RpSegmented
        v-if="layoutMode === 'phone' && methodSegmentOptions.length > 1"
        :model-value="activeMethod"
        :options="methodSegmentOptions"
        :full-width="true"
        aria-label="切换登录连接方式"
        @update:model-value="(v) => switchMethod(v as DriveConnectMethodKey)"
      />

      <div v-if="statusError" class="add-drive__alert add-drive__alert--err" role="alert">
        {{ statusError }}
      </div>

      <p v-if="selectedProvider.credential_tip" class="add-drive__cred-tip">
        {{ selectedProvider.credential_tip }}
      </p>

      <!-- 主方式 A：应用内闭环扫码面板（含纯 Go 原生二维码与 HeadlessQR 后台官方页提取） -->
      <div v-if="isInAppQRMethod" class="add-drive__panel">
        <div class="add-drive__qr-box">
          <img
            v-if="session?.qr_data_url"
            :src="session.qr_data_url"
            :alt="`${selectedProvider.name} 登录二维码`"
            class="add-drive__qr-img"
          />
          <div v-else class="add-drive__qr-placeholder">
            <KeyRound v-if="needsOAuthBeforeConnect" :size="28" :stroke-width="1.5" />
            <Loader2
              v-else-if="busy || session?.state === 'waiting'"
              :size="28"
              :stroke-width="1.5"
              class="add-drive__spin"
            />
            <QrCode v-else :size="28" :stroke-width="1.5" />
          </div>
        </div>

        <span v-if="session?.state === 'scanned'" class="rp-badge rp-badge--ok">
          已扫码，请在手机确认登录
        </span>

        <p class="add-drive__status-text">
          <template v-if="needsOAuthBeforeConnect">
            请先在下方填写并保存 {{ selectedProvider.name }} 自建应用凭据后自动生成二维码
          </template>
          <template v-else>
            {{ session?.message || selectedProvider.primary_hint }}
          </template>
        </p>

        <div v-if="!needsOAuthBeforeConnect" class="add-drive__actions-center add-drive__actions-wrap">
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="startPrimaryFlow"
          >
            <RefreshCw :size="16" :stroke-width="1.5" />
            <span>刷新二维码</span>
          </button>
          <button
            v-if="isAndroidHost && session?.qr_data_url"
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handleSaveQRToGallery"
          >
            <Download :size="15" :stroke-width="1.5" />
            <span>保存二维码到相册</span>
          </button>
          <button
            v-if="isAndroidHost && session?.qr_data_url"
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handleLaunchCloudApp"
          >
            <Smartphone :size="15" :stroke-width="1.5" />
            <span>打开 {{ selectedProvider.name }} App</span>
          </button>
        </div>
      </div>

      <!-- 主方式 A2：安卓应用内隔离官方 HTTPS 网页登录 -->
      <div v-else-if="activeMethod === 'android_webview_login'" class="add-drive__panel">
        <div v-if="needsOAuthBeforeConnect" class="add-drive__hint-card">
          <p class="rp-hint">
            请先在下方完成 {{ selectedProvider.name }} 授权凭据配置，再发起官方网页登录。
          </p>
        </div>
        <div v-else class="add-drive__hint-card">
          <p class="rp-hint">
            {{ session ? '已准备应用内官方 HTTPS 安全登录页，点击下方按钮完成账号授权后将自动回传凭据。' : '正在准备官方安全登录会话，请稍候…' }}
          </p>
        </div>
        <div v-if="!needsOAuthBeforeConnect" class="add-drive__actions-center add-drive__actions-wrap">
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="busy || !session"
            @click="session && launchInAppWebViewFromSession(session)"
          >
            <ExternalLink :size="15" :stroke-width="1.5" />
            <span>打开官方网页登录</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="startPrimaryFlow"
          >
            <RefreshCw :size="16" :stroke-width="1.5" />
            <span>重新发起会话</span>
          </button>
        </div>
      </div>

      <!-- 主方式 B：应用内直连官方授权二维码与链接（官方 OAuth 可选代理独立开关） -->
      <div v-else-if="activeMethod === 'oauth_browser'" class="add-drive__panel">
        <div v-if="!isAndroidHost" class="add-drive__qr-box">
          <img
            v-if="session?.qr_data_url"
            :src="session.qr_data_url"
            :alt="`${selectedProvider.name} 官方授权二维码`"
            class="add-drive__qr-img"
          />
          <div v-else class="add-drive__qr-placeholder">
            <KeyRound v-if="needsOAuthBeforeConnect" :size="28" :stroke-width="1.5" />
            <Loader2 v-else-if="busy" :size="28" :stroke-width="1.5" class="add-drive__spin" />
            <QrCode v-else :size="28" :stroke-width="1.5" />
          </div>
        </div>

        <p class="add-drive__status-text">
          <template v-if="needsOAuthBeforeConnect">
            <template v-if="isGoogleProvider">
              首次连接需配置一次 Google Cloud 桌面应用凭据（非手动填 Token），保存后即可直接跳转浏览器完成 Google 登录
            </template>
            <template v-else>
              请先在下方填写并保存 {{ selectedProvider.name }} 自建 OAuth 应用凭据后生成官方授权码
            </template>
          </template>
          <template v-else>
            {{ session?.message || selectedProvider.primary_hint }}
          </template>
        </p>

        <!-- 需求 4：Google 登录代理独立可选开关（默认直连，不强制代理） -->
        <div v-if="isOneDriveProvider" class="add-drive__region-row">
          <label class="rp-hint" for="add-drive-onedrive-region">OneDrive 版本 / 区域</label>
          <select
            id="add-drive-onedrive-region"
            v-model="odForm.region"
            class="rp-input"
            @change="hasAnyOAuthReady && startPrimaryFlow()"
          >
            <option value="global">国际版 / 个人与微软账号（Global）</option>
            <option value="cn">世纪互联中国版（China / 21Vianet）</option>
            <option value="us">美国政府版（US Government）</option>
            <option value="de">德国版（Germany）</option>
          </select>
        </div>
        <div v-if="selectedProvider.needs_proxy" class="add-drive__proxy-card">
          <div class="add-drive__optin-row add-drive__optin-row--compact">
            <div class="add-drive__optin-text">
              <div class="add-drive__optin-title">使用代理登录 {{ selectedProvider.name }}</div>
              <div class="rp-hint">
                {{ form.useProxy ? '已开启代理通道，将通过指定代理完成授权与读写' : `默认直连模式；仅当前网络无法直连 ${selectedProvider.name} 时开启` }}
              </div>
            </div>
            <RpSwitch v-model="form.useProxy" :label="`使用代理登录 ${selectedProvider.name}`" />
          </div>

          <div v-if="form.useProxy" class="add-drive__proxy-inputs">
            <div class="add-drive__proxy-header">
              <span class="rp-label">代理地址</span>
              <span v-if="proxyDetecting" class="rp-badge rp-badge--neutral">正在探测本机代理…</span>
              <span v-else-if="proxyInfo?.found" class="rp-badge rp-badge--ok">
                已探测 ({{ proxyInfo.latency_ms }}ms)
              </span>
              <span v-else class="rp-badge rp-badge--neutral">可手动填写代理地址</span>
            </div>
            <div class="add-drive__inline-form">
              <input
                v-model="form.proxy"
                type="text"
                class="rp-input"
                placeholder="例如 http://127.0.0.1:7897 或 socks5://127.0.0.1:10808"
                aria-label="Google 代理地址"
              />
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="busy || needsOAuthBeforeConnect"
                @click="startPrimaryFlow"
              >
                <span>应用</span>
              </button>
            </div>
          </div>
        </div>

        <div v-if="!needsOAuthBeforeConnect" class="add-drive__actions-col">
          <button
            type="button"
            class="rp-btn rp-btn--primary add-drive__primary-browser-btn"
            :disabled="busy || openingBrowser"
            @click="openAuthInBrowser"
          >
            <Loader2 v-if="openingBrowser" :size="16" :stroke-width="1.5" class="add-drive__spin" />
            <ExternalLink v-else :size="16" :stroke-width="1.5" />
            <span>在浏览器中打开 {{ selectedProvider.name }} 授权</span>
          </button>
          <div class="add-drive__actions-row">
            <button
              v-if="session?.auth_url"
              type="button"
              class="rp-btn rp-btn--secondary"
              @click="copyAuthURL"
            >
              <Check v-if="copiedAuthLink" :size="16" :stroke-width="1.5" />
              <Copy v-else :size="16" :stroke-width="1.5" />
              <span>{{ copiedAuthLink ? '已复制链接' : '复制授权链接' }}</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--secondary"
              :disabled="busy"
              @click="startPrimaryFlow"
            >
              <RefreshCw :size="16" :stroke-width="1.5" />
              <span>{{ session?.auth_url ? '刷新授权码' : '生成授权二维码' }}</span>
            </button>
          </div>
        </div>

        <div v-if="session?.auth_url" class="add-drive__oauth-fallback">
          <input
            :value="session.auth_url"
            type="text"
            readonly
            class="rp-input add-drive__mono-input"
            aria-label="官方授权链接"
            @focus="($event.target as HTMLInputElement)?.select()"
          />
          <button
            type="button"
            class="add-drive__text-link"
            @click="showOAuthFallbackBox = !showOAuthFallbackBox"
          >
            {{ showOAuthFallbackBox ? '收起回调粘贴框' : '授权后未能自动完成？手动粘贴跳转回调地址' }}
          </button>
          <div v-if="showOAuthFallbackBox" class="add-drive__inline-form">
            <input
              v-model="form.pastedCallback"
              type="text"
              class="rp-input"
              placeholder="粘贴跳转后的完整 http://127.0.0.1:... 地址"
              aria-label="授权回调地址"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary"
              :disabled="busy"
              @click="submitOAuthPasted"
            >
              完成验证
            </button>
          </div>
        </div>
      </div>

      <!-- 备选方式 C：手机号 + 短信验证码 -->
      <div v-else-if="activeMethod === 'sms'" class="add-drive__panel add-drive__panel--left">
        <div class="add-drive__field">
          <label class="rp-label" for="add-sms-phone">手机号</label>
          <input
            id="add-sms-phone"
            v-model="form.phoneOrUser"
            type="tel"
            class="rp-input"
            placeholder="请输入绑定网盘的手机号"
          />
        </div>
        <div class="add-drive__field">
          <label class="rp-label" for="add-sms-pwd">账号密码</label>
          <input
            id="add-sms-pwd"
            v-model="form.password"
            type="password"
            class="rp-input"
            placeholder="请输入网盘或邮箱密码"
          />
        </div>
        <div v-if="session?.state === 'need_sms'" class="add-drive__field">
          <label class="rp-label" for="add-sms-code">短信验证码</label>
          <div class="add-drive__inline-form">
            <input
              id="add-sms-code"
              v-model="form.smsCode"
              type="text"
              class="rp-input"
              placeholder="输入收到的短信验证码"
            />
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="busy"
              @click="submitSmsVerify"
            >
              完成登录
            </button>
          </div>
        </div>
        <button
          v-else
          type="button"
          class="rp-btn rp-btn--primary add-drive__primary-cta"
          :disabled="busy"
          @click="submitSmsStart"
        >
          发送短信验证码
        </button>
      </div>

      <!-- 备选方式 D：账号密码直登 -->
      <div v-else-if="activeMethod === 'password'" class="add-drive__panel add-drive__panel--left">
        <div class="add-drive__field">
          <label class="rp-label" for="add-pwd-user">账号 / 手机号</label>
          <input
            id="add-pwd-user"
            v-model="form.phoneOrUser"
            type="text"
            class="rp-input"
            placeholder="请输入登录账号或手机号"
          />
        </div>
        <div class="add-drive__field">
          <label class="rp-label" for="add-pwd-pass">密码</label>
          <input
            id="add-pwd-pass"
            v-model="form.password"
            type="password"
            class="rp-input"
            placeholder="请输入登录密码"
          />
        </div>
        <div v-if="selectedProvider.driver === 'PikPak'" class="add-drive__field">
          <label class="rp-label" for="add-pk-platform">客户端平台标识</label>
          <select id="add-pk-platform" v-model="pkPlatform" class="rp-select">
            <option value="android">Android (推荐)</option>
            <option value="web">Web 网页端</option>
            <option value="pc">PC 客户端</option>
          </select>
        </div>
        <div v-if="selectedProvider.needs_proxy" class="add-drive__proxy-card">
          <div class="add-drive__optin-row add-drive__optin-row--compact">
            <div class="add-drive__optin-text">
              <div class="add-drive__optin-title">使用代理连接 {{ selectedProvider.name }}</div>
              <div class="rp-hint">
                {{ form.useProxy ? '已开启代理通道，授权与读写均经代理出站' : '默认直连；若当前网络受限可开启' }}
              </div>
            </div>
            <RpSwitch v-model="form.useProxy" :label="`使用代理连接 ${selectedProvider.name}`" />
          </div>
          <div v-if="form.useProxy" class="add-drive__proxy-inputs">
            <div class="add-drive__proxy-header">
              <span class="rp-label">代理地址</span>
              <span v-if="proxyDetecting" class="rp-badge rp-badge--neutral">正在探测本机代理…</span>
              <span v-else-if="proxyInfo?.found" class="rp-badge rp-badge--ok">
                已探测 ({{ proxyInfo.latency_ms }}ms)
              </span>
            </div>
            <input
              v-model="form.proxy"
              type="text"
              class="rp-input"
              placeholder="例如 http://127.0.0.1:7897 或 socks5://127.0.0.1:10808"
              :aria-label="`${selectedProvider.name} 代理地址`"
            />
          </div>
        </div>
        <button
          type="button"
          class="rp-btn rp-btn--primary add-drive__primary-cta"
          :disabled="busy"
          @click="submitPasswordLogin"
        >
          立即登录并挂载
        </button>
      </div>

      <!-- 方式 F：S3 兼容对象存储密钥接入 -->
      <div v-else-if="activeMethod === 's3_config'" class="add-drive__panel add-drive__panel--left">
        <div class="add-drive__field">
          <label class="rp-label" for="add-s3-endpoint">服务端点 Endpoint URL</label>
          <input
            id="add-s3-endpoint"
            v-model="s3Form.endpoint"
            type="text"
            class="rp-input add-drive__mono-input"
            placeholder="https://xxx.r2.cloudflarestorage.com 或 http://127.0.0.1:9000"
          />
        </div>
        <div class="add-drive__inline-form">
          <div class="add-drive__field add-drive__field--grow">
            <label class="rp-label" for="add-s3-bucket">存储桶 Bucket</label>
            <input
              id="add-s3-bucket"
              v-model="s3Form.bucket"
              type="text"
              class="rp-input"
              placeholder="例如 my-media-bucket"
            />
          </div>
          <div class="add-drive__field add-drive__field--region">
            <label class="rp-label" for="add-s3-region">Region</label>
            <input
              id="add-s3-region"
              v-model="s3Form.region"
              type="text"
              class="rp-input"
              placeholder="us-east-1 或 auto"
            />
          </div>
        </div>
        <div class="add-drive__field">
          <label class="rp-label" for="add-s3-ak">AccessKey ID</label>
          <input
            id="add-s3-ak"
            v-model="s3Form.accessKeyId"
            type="text"
            class="rp-input add-drive__mono-input"
            placeholder="输入 AccessKey ID"
            autocomplete="off"
          />
        </div>
        <div class="add-drive__field">
          <label class="rp-label" for="add-s3-sk">SecretAccessKey</label>
          <input
            id="add-s3-sk"
            v-model="s3Form.secretAccessKey"
            type="password"
            class="rp-input add-drive__mono-input"
            placeholder="输入 SecretAccessKey（加密存入保险箱）"
            autocomplete="new-password"
          />
        </div>
        <div class="add-drive__inline-form">
          <div class="add-drive__field add-drive__field--grow">
            <label class="rp-label" for="add-s3-listver">列举分页版本</label>
            <select id="add-s3-listver" v-model="s3Form.listVersion" class="rp-select">
              <option value="v2">ListObjects V2（推荐）</option>
              <option value="v1">ListObjects V1（旧兼容网关）</option>
            </select>
          </div>
        </div>
        <div class="add-drive__optin-row">
          <div class="add-drive__optin-text">
            <div class="add-drive__optin-title">启用 Path-Style 访问路径</div>
            <div class="rp-hint">MinIO、内网网关或自定义域建议开启</div>
          </div>
          <RpSwitch v-model="s3Form.forcePathStyle" label="启用 Path-Style 访问路径" />
        </div>
        <button
          type="button"
          class="rp-btn rp-btn--primary add-drive__primary-cta"
          :disabled="busy"
          @click="submitS3Config"
        >
          加密保存并挂载 S3
        </button>
      </div>

      <!-- 方式 G：Microsoft OneDrive OAuth 凭据接入 -->
      <div v-else-if="activeMethod === 'onedrive_token'" class="add-drive__panel add-drive__panel--left">
        <div class="add-drive__field">
          <label class="rp-label" for="add-od-region">服务区域</label>
          <select id="add-od-region" v-model="odForm.region" class="rp-select">
            <option value="global">Global 国际版（个人 / Microsoft 365）</option>
            <option value="cn">China 世纪互联</option>
            <option value="us">US Government</option>
            <option value="de">Germany</option>
          </select>
        </div>
        <div class="add-drive__field">
          <label class="rp-label" for="add-od-cid">应用 Client ID</label>
          <input
            id="add-od-cid"
            v-model="odForm.clientId"
            type="text"
            class="rp-input add-drive__mono-input"
            placeholder="输入自建 Entra ID 应用 Client ID"
            autocomplete="off"
          />
        </div>
        <div class="add-drive__field">
          <label class="rp-label" for="add-od-csec">应用 Client Secret</label>
          <input
            id="add-od-csec"
            v-model="odForm.clientSecret"
            type="password"
            class="rp-input add-drive__mono-input"
            placeholder="输入应用 Client Secret（加密保存）"
            autocomplete="new-password"
          />
        </div>
        <div class="add-drive__field">
          <label class="rp-label" for="add-od-rt">Refresh Token</label>
          <textarea
            id="add-od-rt"
            v-model="odForm.refreshToken"
            rows="3"
            class="rp-input add-drive__textarea"
            placeholder="粘贴有效的 OneDrive refresh_token"
          />
        </div>
        <div class="add-drive__optin-row">
          <div class="add-drive__optin-text">
            <div class="add-drive__optin-title">连接 SharePoint 文档库</div>
            <div class="rp-hint">仅访问 SharePoint 站点时开启并填写 Site ID</div>
          </div>
          <RpSwitch v-model="odForm.isSharepoint" label="连接 SharePoint 文档库" />
        </div>
        <div v-if="odForm.isSharepoint" class="add-drive__field">
          <label class="rp-label" for="add-od-site">SharePoint Site ID</label>
          <input
            id="add-od-site"
            v-model="odForm.siteId"
            type="text"
            class="rp-input add-drive__mono-input"
            placeholder="输入 SharePoint Site ID"
          />
        </div>
        <div class="add-drive__proxy-card">
          <div class="add-drive__optin-row add-drive__optin-row--compact">
            <div class="add-drive__optin-text">
              <div class="add-drive__optin-title">使用代理连接 OneDrive</div>
              <div class="rp-hint">
                {{ form.useProxy ? '已开启代理通道，将通过指定代理访问 Graph API' : '默认直连；若国际版连接受限可开启' }}
              </div>
            </div>
            <RpSwitch v-model="form.useProxy" label="使用代理连接 OneDrive" />
          </div>
          <div v-if="form.useProxy" class="add-drive__proxy-inputs">
            <input
              v-model="form.proxy"
              type="text"
              class="rp-input"
              placeholder="例如 http://127.0.0.1:7897"
              aria-label="OneDrive 代理地址"
            />
          </div>
        </div>
        <button
          type="button"
          class="rp-btn rp-btn--primary add-drive__primary-cta"
          :disabled="busy"
          @click="submitOneDriveConfig"
        >
          验证并挂载 OneDrive
        </button>
      </div>

      <!-- 开发者模式专属方式 E：仅当 设置 -> 开发者模式 启用时才渲染 -->
      <div v-else-if="activeMethod === 'manual_token'" class="add-drive__panel add-drive__panel--left">
        <p class="rp-hint">
          手动凭据兜底：可直接粘贴网盘 Token / Cookie 字符串，或完整凭据 JSON 对象（如 {"refresh_token": "..."}），保存后将立即加密存入本地保险库。
        </p>
        <textarea
          v-model="form.rawDevPayload"
          rows="4"
          class="rp-input add-drive__textarea"
          placeholder='请粘贴 Token、Cookie 字符串或 JSON 对象（例如 {"refresh_token": "..."} 或 BDUSS=...）'
          aria-label="手动凭据 / Token 或 Cookie"
        />
        <button
          type="button"
          class="rp-btn rp-btn--primary add-drive__primary-cta"
          :disabled="busy"
          @click="submitDeveloperImport"
        >
          验证并加密保存
        </button>
      </div>

      <!-- 应用内自建 OAuth 应用凭据配置面板（Vault 加密一次保存，支持百度/阿里/Google） -->
      <div v-if="isOAuthCapable" class="add-drive__optional">
        <button
          type="button"
          class="add-drive__optional-toggle"
          :aria-expanded="showOAuthAppConfig"
          @click="showOAuthAppConfig = !showOAuthAppConfig"
        >
          <span>
            自建 OAuth 应用凭据（{{
              currentOAuthApp?.configured
                ? '已加密保存'
                : currentOAuthApp?.built_in
                  ? '已内置默认'
                  : '待配置'
            }}）
          </span>
          <ChevronUp v-if="showOAuthAppConfig" :size="16" :stroke-width="1.5" />
          <ChevronDown v-else :size="16" :stroke-width="1.5" />
        </button>

        <div v-if="showOAuthAppConfig" class="add-drive__optional-body">
          <div class="rp-hint">
            <template v-if="currentOAuthApp?.configured">
              已保存自建应用（{{ currentOAuthApp.client_id_mask }}），秘钥已由本地保险箱 AES-GCM 加密保管。
            </template>
            <template v-else-if="currentOAuthApp?.built_in">
              当前已内置默认凭据（{{ currentOAuthApp.client_id_mask }}）；如需更换个人开放平台应用可在下方覆盖保存。
            </template>
            <template v-else>
              一次录入自建开放平台应用的 Client ID 与 Client Secret 后将加密存入本地保险箱，后续添加同盘无需重复填写。
            </template>
          </div>
          <div v-if="isGoogleProvider" class="add-drive__oauth-guide">
            <div class="add-drive__oauth-guide-title">
              {{ isAndroidHost ? '安卓/桌面通用 Google Cloud 配置（仅需 1 次）' : 'Google Cloud 配置指南（仅需 1 次）' }}
            </div>
            <ol class="add-drive__oauth-guide-list">
              <li>启用 <strong>Google Drive API</strong>，并将 OAuth 同意屏幕设为 <strong>Production</strong>（避免 7 天过期）。</li>
              <li>创建 <strong>Desktop app（桌面应用）</strong> 类型的 OAuth 2.0 客户端，天然放行本机回环回调。</li>
              <li>将生成的 Client ID 与 Client Secret 填入下方，之后直接点击「在浏览器中打开」选号登录即可。</li>
            </ol>
            <input
              ref="googleJsonInputRef"
              type="file"
              accept="application/json,.json"
              class="add-drive__hidden-input"
              @change="handleGoogleClientJsonPicked"
            />
            <div class="add-drive__actions-wrap">
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="busy"
                @click="triggerGoogleJsonPicker"
              >
                <Upload :size="15" :stroke-width="1.5" />
                <span>导入 client_secret_*.json 文件</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="openingBrowser"
                @click="openExternalAuthURL('https://console.cloud.google.com/apis/credentials', '已在浏览器打开 Google Cloud 凭据控制台')"
              >
                <ExternalLink :size="15" :stroke-width="1.5" />
                <span>前往 Google Cloud 凭据控制台</span>
              </button>
            </div>
            <p class="rp-hint">
              若已在电脑端配置并登录 Google 网盘，也可在手机端通过「跨端安全备份 (.rpbak) / 设备配对同步」一键迁移凭据与账号，无需在手机重复操作。
            </p>
          </div>
          <div class="add-drive__field">
            <label class="rp-label" for="add-oauth-client-id">Client ID</label>
            <input
              id="add-oauth-client-id"
              v-model="oauthForm.clientId"
              type="text"
              class="rp-input"
              placeholder="输入开放平台应用 Client ID"
              autocomplete="off"
            />
          </div>
          <div class="add-drive__field">
            <label class="rp-label" for="add-oauth-client-secret">Client Secret</label>
            <input
              id="add-oauth-client-secret"
              v-model="oauthForm.clientSecret"
              type="password"
              class="rp-input"
              placeholder="输入开放平台应用 Client Secret（加密保存）"
              autocomplete="off"
            />
          </div>
          <div class="add-drive__actions-row">
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="oauthSaving"
              @click="saveOAuthConfig"
            >
              <Loader2 v-if="oauthSaving" :size="16" :stroke-width="1.5" class="add-drive__spin" />
              <KeyRound v-else :size="16" :stroke-width="1.5" />
              <span>加密保存并开始登录</span>
            </button>
            <button
              v-if="currentOAuthApp?.configured"
              type="button"
              class="rp-btn rp-btn--ghost"
              :disabled="oauthSaving"
              @click="removeOAuthConfig"
            >
              <Trash2 :size="16" :stroke-width="1.5" />
              <span>移除自建凭据</span>
            </button>
          </div>
        </div>
      </div>

      <!-- 折叠的附加设置：自定义网盘名称与预设目录（默认收起） -->
      <div class="add-drive__optional">
        <button
          type="button"
          class="add-drive__optional-toggle"
          :aria-expanded="showOptionalConfig"
          @click="showOptionalConfig = !showOptionalConfig"
        >
          <span>可选：自定义网盘名称与挂载起始目录</span>
          <ChevronUp v-if="showOptionalConfig" :size="16" :stroke-width="1.5" />
          <ChevronDown v-else :size="16" :stroke-width="1.5" />
        </button>

        <div v-if="showOptionalConfig" class="add-drive__optional-body">
          <div class="add-drive__field">
            <label class="rp-label" for="add-opt-label">显示名称</label>
            <input
              id="add-opt-label"
              v-model="form.label"
              type="text"
              class="rp-input"
              :placeholder="`默认：${selectedProvider.name}`"
            />
          </div>
          <div v-if="selectedProvider.supports_root_dir" class="add-drive__field">
            <label class="rp-label" for="add-opt-dir">网盘起始目录</label>
            <div class="add-drive__inline-form">
              <input
                id="add-opt-dir"
                v-model="form.rootDir"
                type="text"
                class="rp-input"
                placeholder="默认 / （整盘根目录）"
              />
              <button
                type="button"
                class="rp-btn rp-btn--ghost"
                @click="validatePresetDirectory"
              >
                <FolderCheck :size="16" :stroke-width="1.5" />
                <span>校验</span>
              </button>
            </div>
            <div v-if="dirCheckHint" class="rp-hint" :class="{ 'add-drive__hint--ok': dirCheckValid === true, 'add-drive__hint--err': dirCheckValid === false }">
              <CheckCircle2 v-if="dirCheckValid === true" :size="13" :stroke-width="1.5" />
              <span>{{ dirCheckHint }}</span>
            </div>
          </div>
          <div v-if="selectedProvider.supports_backup_driver" class="add-drive__optin-row">
            <div class="add-drive__optin-text">
              <div class="add-drive__optin-title">开启高可用备用线路</div>
              <div class="rp-hint">主线路异常时自动降级保护读写连续性</div>
            </div>
            <RpSwitch v-model="form.enableBackup" label="开启高可用备用线路" />
          </div>
        </div>
      </div>

      <!-- 底部单行小字：备选登录通道切换（桌面/平板） -->
      <div
        v-if="layoutMode !== 'phone' && (visibleFallbackMethods.length > 0 || activeMethod !== selectedProvider.primary_method)"
        class="add-drive__switcher"
      >
        <span class="add-drive__switcher-label">切换其他方式：</span>
        <button
          v-if="activeMethod !== selectedProvider.primary_method"
          type="button"
          class="add-drive__text-link"
          @click="switchMethod(selectedProvider.primary_method)"
        >
          {{ selectedProvider.primary_label }}
        </button>
        <button
          v-for="opt in visibleFallbackMethods"
          :key="opt.method"
          type="button"
          class="add-drive__text-link"
          :title="opt.hint"
          @click="switchMethod(opt.method)"
        >
          {{ opt.label }}
        </button>
      </div>
    </div>
  </RpSheet>
</template>

<style scoped>
.add-drive__loading {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  padding: var(--space-8) var(--space-4);
  color: var(--color-label-secondary);
}

.add-drive__intro {
  margin: 0;
  color: var(--color-label-secondary);
  font-size: var(--text-subheadline);
}

.add-drive__section-label {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-group);
}

.add-drive__picker {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.add-drive__grid {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.add-drive__card {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  width: 100%;
  min-height: 3.75rem;
  padding: var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  text-align: left;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    transform var(--dur-fast) var(--ease-press);
}

.add-drive__card:hover {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
}

.add-drive__card:active {
  transform: scale(0.99);
}

.add-drive__card-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.5rem;
  height: 2.5rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.add-drive__card-icon--muted {
  background-color: var(--color-segment-bg);
  color: var(--color-label-secondary);
}

.add-drive__card-main {
  flex: 1;
  min-width: 0;
}

.add-drive__card-title-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.add-drive__card-title {
  font-size: var(--text-headline);
  font-weight: 600;
}

.add-drive__card-chip {
  font-size: var(--text-caption);
  color: var(--color-accent-text);
  background-color: var(--color-accent-tint);
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  font-weight: 600;
}

.add-drive__card-desc {
  margin-top: 0.125rem;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.add-drive__chevron {
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.add-drive__expand-btn {
  display: inline-flex;
  align-items: center;
  justify-content: space-between;
  min-height: 2.75rem;
  padding: var(--space-2) var(--space-3);
  border: 1px dashed var(--color-separator);
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
}

.add-drive__flow {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.add-drive__flow-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.add-drive__back-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2.75rem;
  padding: 0 var(--space-2);
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-accent-text);
  font-size: var(--text-subheadline);
  font-weight: 600;
  cursor: pointer;
}

.add-drive__flow-badges {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.add-drive__alert--err {
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-subheadline);
}

.add-drive__cred-tip {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  line-height: 1.45;
}

.add-drive__panel {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.add-drive__panel--left {
  align-items: stretch;
}

.add-drive__qr-box {
  width: 11.5rem;
  height: 11.5rem;
  padding: var(--space-2);
  border-radius: var(--radius-md);
  background-color: var(--color-switch-knob);
  border: 1px solid var(--color-separator);
  display: flex;
  align-items: center;
  justify-content: center;
}

.add-drive__qr-img {
  width: 100%;
  height: 100%;
  object-fit: contain;
  display: block;
}

.add-drive__qr-placeholder {
  color: var(--color-gray);
}

.add-drive__status-text {
  margin: 0;
  text-align: center;
  font-size: var(--text-subheadline);
  color: var(--color-label-primary);
}

.add-drive__actions-center {
  display: flex;
  justify-content: center;
}

.add-drive__actions-row {
  width: 100%;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
}

.add-drive__actions-col {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: stretch;
  gap: var(--space-2);
}

.add-drive__primary-browser-btn {
  width: 100%;
  justify-content: center;
}

.add-drive__oauth-guide {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.add-drive__oauth-guide-title {
  font-size: var(--text-footnote);
  font-weight: 700;
  color: var(--color-label-primary);
}

.add-drive__oauth-guide-list {
  margin: 0;
  padding-left: var(--space-4);
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  line-height: 1.5;
}

.add-drive__primary-cta {
  width: 100%;
}

.add-drive__optin-row {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
}

.add-drive__optin-row--compact {
  padding: 0;
  background-color: transparent;
}

.add-drive__optin-text {
  flex: 1;
  min-width: 0;
}

.add-drive__optin-title {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.add-drive__proxy-card {
  width: 100%;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
}

.add-drive__proxy-inputs {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-separator);
}

.add-drive__proxy-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.add-drive__oauth-fallback {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-2);
}

.add-drive__mono-input {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.add-drive__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.add-drive__field--grow {
  flex: 1;
  min-width: 0;
}

.add-drive__field--region {
  width: 9rem;
  flex-shrink: 0;
}

.add-drive__inline-form {
  width: 100%;
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.add-drive__textarea {
  min-height: 5.5rem;
  padding: var(--space-2) var(--space-3);
  font-family: var(--font-mono);
  resize: vertical;
}

.add-drive__optional {
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  overflow: hidden;
}

.add-drive__optional-toggle {
  width: 100%;
  min-height: 2.75rem;
  padding: 0 var(--space-3);
  border: none;
  background-color: var(--color-bg-secondary);
  color: var(--color-label-group);
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
}

.add-drive__optional-body {
  padding: var(--space-3);
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  border-top: 1px solid var(--color-separator);
}

.add-drive__hint--ok {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  color: var(--color-green-text);
}

.add-drive__hint--err {
  color: var(--color-red-text);
}

.add-drive__switcher {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: var(--space-3);
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-separator);
  font-size: var(--text-footnote);
}

.add-drive__switcher-label {
  color: var(--color-label-secondary);
}

.add-drive__text-link {
  min-height: 2.75rem;
  padding: 0 var(--space-1);
  border: none;
  background: transparent;
  color: var(--color-accent-text);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
}

.add-drive__spin {
  animation: addDriveSpin 900ms linear infinite;
}

@keyframes addDriveSpin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
.add-drive__hidden-input {
  display: none;
}

.add-drive__actions-wrap {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: var(--space-2);
}

.add-drive__region-row {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  margin-bottom: var(--space-3);
  text-align: left;
}

@media (max-width: 767px) {
  .add-drive__grid {
    gap: 0;
    border-radius: var(--radius-lg);
    border: 1px solid var(--color-separator);
    background-color: var(--color-bg-tertiary);
    overflow: hidden;
  }

  .add-drive__card {
    position: relative;
    border: none;
    border-radius: 0;
    min-height: 3.625rem;
    padding: var(--space-3) var(--space-3) var(--space-3) var(--space-4);
  }

  .add-drive__card + .add-drive__card {
    border-top: 1px solid var(--color-separator);
  }

  .add-drive__card-icon {
    width: 2rem;
    height: 2rem;
    border-radius: var(--radius-xs);
    background-color: var(--color-badge-blue);
    color: var(--color-accent-contrast);
  }

  .add-drive__card-icon--muted {
    background-color: var(--color-badge-gray);
    color: var(--color-accent-contrast);
  }

  .add-drive__expand-btn {
    border-radius: var(--radius-lg);
    border-style: solid;
    background-color: var(--color-bg-tertiary);
    color: var(--color-label-primary);
  }

  .add-drive__panel,
  .add-drive__optional {
    border-radius: var(--radius-lg);
  }

  .add-drive__inline-form {
    flex-wrap: wrap;
  }

  .add-drive__field--region {
    width: auto;
    flex: 1 1 8rem;
  }

  .add-drive__card-title-row {
    flex-wrap: wrap;
  }
}
</style>
