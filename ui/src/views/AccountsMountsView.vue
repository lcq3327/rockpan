<script setup lang="ts">
import { computed, onUnmounted, reactive, ref } from 'vue'
import {
  Activity,
  Check,
  Copy,
  Download,
  ExternalLink,
  FolderOpen,
  FolderSearch,
  KeyRound,
  Link2,
  MessageSquareCode,
  Plus,
  QrCode,
  RefreshCw,
  SlidersHorizontal,
  Smartphone,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  type AccountItem,
  type MountItem,
  type OAuthLinkSession,
  type ProbeAccountSnapshot,
  type ProbesSummaryResponse,
  type ScanLoginStatus
} from '../api/client'
import RpFileBrowserSheet, {
  type BrowserSelectedResult
} from '../components/RpFileBrowserSheet.vue'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSegmented, { type SegmentedOption } from '../components/RpSegmented.vue'
import RpSheet from '../components/RpSheet.vue'
import RpSwitch from '../components/RpSwitch.vue'

const props = defineProps<{
  accounts: AccountItem[]
  mounts: MountItem[]
  freeLetters: string[]
  loading: boolean
  selectedMountId?: string | null
  probes?: ProbeAccountSnapshot[]
}>()

const emit = defineEmits<{
  reload: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  selectMount: [mount: MountItem]
  probesUpdated: [summary: ProbesSummaryResponse]
}>()

type LoginTab = 'scan' | 'sms' | 'link' | 'token'

interface DriveCardSpec {
  driver: string
  shortName: string
  scanModeLabel: string
  experimental?: boolean
  supportsSms: boolean
  desc: string
  scanTip: string
  smsTip: string
  linkTip: string
}

const driveCards: DriveCardSpec[] = [
  {
    driver: '189CloudPC',
    shortName: '天翼云盘',
    scanModeLabel: '页内直扫 + 短信',
    supportsSms: true,
    desc: '页内直接出二维码 · 支持手机短信二次校验与备驱动降级',
    scanTip: '打开手机「天翼云盘 App」右上角扫一扫即可完成绑定并自动挂载盘符',
    smsTip: '输入天翼云盘手机号与密码，若触发设备保护将自动下发短信验证码完成绑定',
    linkTip: '可复制官方网页地址在浏览器打开，或粘贴 JSON 凭据直接挂盘'
  },
  {
    driver: '139Yun',
    shortName: '中国移动云盘',
    scanModeLabel: '弹窗扫码 + 短信',
    supportsSms: true,
    desc: '独立官方扫码窗 · 支持手机号验证码直登 · 302 直链流播',
    scanTip: '点击下方按钮弹出独立官方扫码窗，手机「中国移动云盘 App」扫完自动关窗挂盘',
    smsTip: '输入移动手机号与同号 139 邮箱密码，首次验证下发 6 位短信码并自动换取长效客户端令牌',
    linkTip: '可一键复制官方网页链接到系统浏览器登录，抓取 Authorization（自动兼容有无 Basic 前缀）粘贴挂盘'
  },
  {
    driver: 'WoPan',
    shortName: '中国联通云盘',
    scanModeLabel: '弹窗扫码 + 短信',
    supportsSms: true,
    desc: '独立官方扫码窗 · 原生支持手机短信验证码一键直登',
    scanTip: '点击下方按钮弹出独立官方扫码窗，手机「联通云盘 / 中国联通 App」扫完自动关窗挂盘',
    smsTip: '输入中国联通手机号与联通云盘密码，点击获取短信验证码即可免抓包直登挂盘',
    linkTip: '可复制官方网页链接到浏览器打开，或粘贴获取到的令牌挂盘'
  },
  {
    driver: 'BaiduNetdisk',
    shortName: '百度网盘',
    scanModeLabel: '扫码 + 复制链接',
    supportsSms: false,
    desc: '支持弹窗扫码、复制认证链接、自建设备码 · 硬锁官方下载接口',
    scanTip: '点击打开独立授权窗选择 BaiduNetdisk 扫码，出结果后自动导入令牌并挂盘（也可点击窗口右下角一键回传）',
    smsTip: '',
    linkTip: '复制下方认证链接到任意系统浏览器（或手机扫码）完成百度授权，粘贴回调链接或 refresh_token 即可挂盘'
  },
  {
    driver: 'GoogleDrive',
    shortName: '谷歌云盘',
    scanModeLabel: '浏览器链接 + 扫码',
    supportsSms: false,
    desc: '推荐系统浏览器复制链接授权 · 账号级独立代理不干扰国内盘',
    scanTip: '点击打开挂载独立代理的授权窗完成授权；若 Google 拦截内嵌窗口，请切换到「复制认证链接」在系统浏览器完成',
    smsTip: '',
    linkTip: '强烈推荐：复制下方认证链接或在系统浏览器打开完成 Google 登录，将回调地址或 refresh_token 粘贴到下方即可挂盘'
  },
  {
    driver: 'Quark',
    shortName: '夸克网盘',
    scanModeLabel: '页内直接扫码',
    supportsSms: false,
    desc: '页内直出客户端二维码 · 自动捕获并续期 __puus · 本机安全中继',
    scanTip: '打开手机「夸克 App」扫一扫上方二维码，确认后自动保存加密会话并挂载盘符',
    smsTip: '',
    linkTip: '可在浏览器打开 pan.quark.cn 登录后，复制包含 __pus 与 __puus 的 Cookie 粘贴挂盘'
  },
  {
    driver: 'UC',
    shortName: 'UC 网盘',
    scanModeLabel: '页内直接扫码',
    supportsSms: false,
    desc: '页内直出客户端二维码 · 自动刷新会话 · 原画高速中继',
    scanTip: '打开手机「UC 浏览器 App」扫一扫上方二维码，确认后自动保存加密会话并挂载盘符',
    smsTip: '',
    linkTip: '可在浏览器打开 drive.uc.cn 登录后，复制包含 __pus 与 __puus 的 Cookie 粘贴挂盘'
  },
  {
    driver: 'AliyundriveOpen',
    shortName: '阿里云盘',
    scanModeLabel: '实验性 · 扫码授权',
    experimental: true,
    supportsSms: false,
    desc: '实验性开放接口 · 按账号显式同意在线续期 · 并发受控流播',
    scanTip: '点击打开授权窗选择 Aliyundrive 用手机「阿里云盘 App」扫码，出结果后自动导入令牌并挂盘',
    smsTip: '',
    linkTip: '复制下方链接到系统浏览器完成阿里云盘扫码授权，将生成的 refresh_token 粘贴到下方即可挂盘'
  },
  {
    driver: 'Thunder',
    shortName: '迅雷云盘',
    scanModeLabel: '弹窗扫码 + 账密',
    supportsSms: false,
    desc: '独立官方网页扫码自动捕获 · 同时支持账号密码与令牌模式',
    scanTip: '点击弹出官方扫码窗（pan.xunlei.com），手机「迅雷 App」扫完自动提取令牌关窗并挂盘',
    smsTip: '',
    linkTip: '可在浏览器登录 pan.xunlei.com，或切换到「手动填凭据」输入迅雷账号密码 / Refresh Token'
  }
]

interface ProfileOptionSpec {
  value: 'stream' | 'docs' | 'obsidian' | 'backup' | 'transfer'
  title: string
  shortLabel: string
  description: string
}

const profileOptions: ProfileOptionSpec[] = [
  {
    value: 'stream',
    title: '影视音乐流播',
    shortLabel: '影视音乐流播 (stream)',
    description: '优先签发 302 直链与大块流式缓冲，看片拖动零等待（60 秒目录缓存）'
  },
  {
    value: 'docs',
    title: '办公文档直开',
    shortLabel: '办公文档直开 (docs)',
    description: '10 分钟目录缓存配合写后立即失效，WPS / Office / IDE 打开更快'
  },
  {
    value: 'obsidian',
    title: 'Obsidian 笔记同步',
    shortLabel: 'Obsidian 笔记同步 (obsidian)',
    description: '强制本机中继确保稳定携带 ETag 与 If-Match 冲突保护，专供 Remotely Save'
  },
  {
    value: 'backup',
    title: '照片与资料备份',
    shortLabel: '照片与资料备份 (backup)',
    description: '8 路小文件并发队列与失败自动重试，适合手机相册和工程目录增量备份'
  },
  {
    value: 'transfer',
    title: '搬运分享资源',
    shortLabel: '搬运分享资源 (transfer)',
    description: '关闭目录缓存、16MB 大分片直连吞吐，适合免转存下载与大体积归档搬运'
  }
]

function profileTitleFor(val: string): string {
  return profileOptions.find((p) => p.value === val)?.title || val
}

const showLoginSheet = ref(false)
const showSmsSheet = ref(false)
const showMountSheet = ref(false)
const showProfileSheet = ref(false)
const profileTargetMount = ref<MountItem | null>(null)

const mountBrowser = reactive<{
  open: boolean
  step: 'pick-cloud' | 'pick-local'
  mount: MountItem | null
  source: 'vfs' | 'local'
  mode: 'dir' | 'multi'
  initialPath: string
  title: string
  confirmLabel: string
  selectedVFSPaths: string[]
}>({
  open: false,
  step: 'pick-cloud',
  mount: null,
  source: 'vfs',
  mode: 'multi',
  initialPath: '/',
  title: '',
  confirmLabel: '',
  selectedVFSPaths: []
})
const activeTab = ref<LoginTab>('scan')
const busy = ref(false)
const exportingDiag = ref(false)
const proxyProbeText = ref('')

const scanState = ref<ScanLoginStatus | null>(null)
const oauthLinkState = ref<OAuthLinkSession | null>(null)
const pastedAuthInput = ref('')

const smsSessionId = ref('')
const smsStep = ref<'idle' | 'need_sms'>('idle')
const smsStatusMsg = ref('')

let pollTimer: number | null = null

const smsTargetAccount = ref<AccountItem | null>(null)
const smsCodeInput = ref('')

const loginForm = reactive({
  driver: '189CloudPC',
  label: '',
  proxy: localStorage.getItem('rockpan_last_proxy') || 'http://127.0.0.1:7890',
  agreePublicChannel: true,
  enable189Backup: true,
  autoMount: true,
  letter: '',
  profile: 'stream',
  yun139Type: 'personal_new',
  // 手机短信登录字段
  smsPhone: '',
  smsPassword: '',
  smsCode: '',
  // 手动填 Token / 自建应用密钥字段
  yun139Token: '',
  wopanAccess: '',
  wopanRefresh: '',
  c189User: '',
  c189Pass: '',
  quarkCookie: '',
  thunderUser: '',
  thunderPass: '',
  thunderRefresh: '',
  oauthClientId: '',
  oauthClientSec: '',
  oauthRefresh: ''
})

const mountForm = reactive({
  accountId: '',
  letter: '',
  profile: 'stream',
  readOnly: false,
  autoMount: true
})

const selectableLetters = computed(() => {
  if (props.freeLetters.length > 0) return props.freeLetters
  return ['Z:', 'Y:', 'X:', 'W:', 'V:', 'U:', 'T:']
})

const currentCardSpec = computed(
  () => driveCards.find((c) => c.driver === loginForm.driver) ?? driveCards[0]
)

function isPublicChannelDriver(driverName: string): boolean {
  return (
    driverName === 'BaiduNetdisk' ||
    driverName === 'GoogleDrive' ||
    driverName === 'AliyundriveOpen'
  )
}

function hasNativeInPanelQR(driverName: string): boolean {
  return driverName === '189CloudPC' || driverName === 'Quark' || driverName === 'UC'
}

const availableTabs = computed(() => {
  const tabs: Array<{ key: LoginTab; label: string }> = [
    {
      key: 'scan',
      label: hasNativeInPanelQR(loginForm.driver) ? '页内二维码' : '弹窗扫码'
    }
  ]
  if (currentCardSpec.value.supportsSms) {
    tabs.push({ key: 'sms', label: '手机验证码' })
  }
  tabs.push({ key: 'link', label: '复制认证链接' })
  tabs.push({ key: 'token', label: '手动填凭据' })
  return tabs
})

const loginSegmentedOptions = computed<SegmentedOption[]>(() =>
  availableTabs.value.map((t) => ({ value: t.key, label: t.label }))
)

function stopPolling() {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
}

onUnmounted(() => stopPolling())

function closeLoginSheet() {
  stopPolling()
  showLoginSheet.value = false
}

async function openLoginWithTab(driverName: string, tab: LoginTab = 'scan') {
  stopPolling()
  loginForm.driver = driverName
  loginForm.label = ''
  loginForm.letter = selectableLetters.value[0] || 'Z:'
  loginForm.profile = 'stream'
  loginForm.autoMount = true
  loginForm.smsCode = ''
  smsSessionId.value = ''
  smsStep.value = 'idle'
  smsStatusMsg.value = ''
  pastedAuthInput.value = ''
  proxyProbeText.value = ''
  scanState.value = null
  oauthLinkState.value = null
  activeTab.value = tab
  showLoginSheet.value = true

  if (tab === 'scan' && hasNativeInPanelQR(driverName)) {
    await triggerScanFlow('native_qr')
  } else if (tab === 'link') {
    await prepareOAuthLink(false)
  }
}

async function switchLoginTab(tab: LoginTab) {
  stopPolling()
  activeTab.value = tab
  if (tab === 'scan' && hasNativeInPanelQR(loginForm.driver) && !scanState.value?.qr_data_url) {
    await triggerScanFlow('native_qr')
  } else if (tab === 'link' && !oauthLinkState.value) {
    await prepareOAuthLink(false)
  }
}

function ensureGoogleProxySaved(): boolean {
  if (loginForm.driver !== 'GoogleDrive') return true
  if (!loginForm.proxy.trim()) {
    emit('notify', 'warn', '请先填写 Google Drive 使用的本机 HTTP/SOCKS5 代理地址')
    return false
  }
  localStorage.setItem('rockpan_last_proxy', loginForm.proxy.trim())
  return true
}

async function triggerScanFlow(customMode?: 'native_qr' | 'webview_scan' | 'device_qr') {
  if (!ensureGoogleProxySaved()) return
  stopPolling()
  busy.value = true
  try {
    const mode =
      customMode || (hasNativeInPanelQR(loginForm.driver) ? 'native_qr' : 'webview_scan')
    const st = await api.startScanLogin({
      driver: loginForm.driver,
      mode,
      label: loginForm.label.trim(),
      proxy: loginForm.driver === 'GoogleDrive' ? loginForm.proxy.trim() : '',
      use_online_api:
        isPublicChannelDriver(loginForm.driver) && mode === 'webview_scan'
          ? loginForm.agreePublicChannel
          : false,
      enable_backup: loginForm.enable189Backup,
      auto_mount: loginForm.autoMount,
      letter: loginForm.letter,
      profile: loginForm.profile,
      yun139_type: loginForm.yun139Type,
      client_id: loginForm.oauthClientId.trim(),
      client_secret: loginForm.oauthClientSec.trim()
    })
    scanState.value = st
    startScanStatusPolling(st.session_id)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '发起扫码登录失败')
  } finally {
    busy.value = false
  }
}

function startScanStatusPolling(sessionId: string) {
  stopPolling()
  pollTimer = window.setInterval(async () => {
    try {
      const latest = await api.pollScanLogin(sessionId)
      scanState.value = latest
      if (latest.state === 'confirmed') {
        stopPolling()
        showLoginSheet.value = false
        emit('notify', 'success', latest.message || '扫码登录成功！')
        emit('reload')
      } else if (latest.state === 'expired' || latest.state === 'error') {
        stopPolling()
      }
    } catch {
      stopPolling()
    }
  }, 2000)
}

async function handleSmsStart() {
  if (!loginForm.smsPhone.trim() || !loginForm.smsPassword.trim()) {
    emit('notify', 'warn', '请填写手机号码与登录密码')
    return
  }
  busy.value = true
  try {
    const res = await api.startSmsLogin({
      driver: loginForm.driver,
      phone: loginForm.smsPhone.trim(),
      password: loginForm.smsPassword,
      label: loginForm.label.trim(),
      proxy: loginForm.driver === 'GoogleDrive' ? loginForm.proxy.trim() : '',
      enable_backup: loginForm.enable189Backup,
      auto_mount: loginForm.autoMount,
      letter: loginForm.letter,
      profile: loginForm.profile,
      yun139_type: loginForm.yun139Type
    })
    if (res.state === 'confirmed') {
      closeLoginSheet()
      emit('notify', 'success', res.message || '登录成功！')
      emit('reload')
      return
    }
    smsSessionId.value = res.session_id || ''
    smsStep.value = 'need_sms'
    smsStatusMsg.value = res.message
    emit('notify', 'info', res.message)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '发送短信验证码失败')
  } finally {
    busy.value = false
  }
}

async function handleSmsVerify() {
  if (!smsSessionId.value || !loginForm.smsCode.trim()) {
    emit('notify', 'warn', '请输入收到的手机短信验证码')
    return
  }
  busy.value = true
  try {
    const res = await api.verifySmsLogin({
      session_id: smsSessionId.value,
      sms_code: loginForm.smsCode.trim()
    })
    closeLoginSheet()
    emit('notify', 'success', res.message || '短信验证登录成功！')
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '短信验证码校验失败')
  } finally {
    busy.value = false
  }
}

async function prepareOAuthLink(openInBrowser: boolean) {
  if (!ensureGoogleProxySaved()) return
  stopPolling()
  busy.value = true
  try {
    const hasCustomApp =
      Boolean(loginForm.oauthClientId.trim()) && Boolean(loginForm.oauthClientSec.trim())
    const sess = await api.startOAuthLink({
      driver: loginForm.driver,
      label: loginForm.label.trim(),
      proxy: loginForm.driver === 'GoogleDrive' ? loginForm.proxy.trim() : '',
      use_online_api:
        isPublicChannelDriver(loginForm.driver) && !hasCustomApp
          ? loginForm.agreePublicChannel
          : false,
      enable_backup: loginForm.enable189Backup,
      auto_mount: loginForm.autoMount,
      letter: loginForm.letter,
      profile: loginForm.profile,
      yun139_type: loginForm.yun139Type,
      client_id: loginForm.oauthClientId.trim(),
      client_secret: loginForm.oauthClientSec.trim(),
      open_browser: openInBrowser
    })
    oauthLinkState.value = sess
    if (sess.mode === 'local_oauth') {
      startOAuthLinkPolling(sess.session_id)
    }
    if (openInBrowser) {
      emit('notify', 'info', '已在默认系统浏览器打开认证页面')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '生成认证链接失败')
  } finally {
    busy.value = false
  }
}

function startOAuthLinkPolling(sessionId: string) {
  stopPolling()
  pollTimer = window.setInterval(async () => {
    try {
      const latest = await api.pollOAuthLink(sessionId)
      oauthLinkState.value = latest
      if (latest.state === 'confirmed') {
        stopPolling()
        showLoginSheet.value = false
        emit('notify', 'success', latest.message || '浏览器授权完成并已挂盘！')
        emit('reload')
      } else if (latest.state === 'expired' || latest.state === 'error') {
        stopPolling()
      }
    } catch {
      stopPolling()
    }
  }, 2000)
}

async function handleCopyAuthURL(urlText?: string) {
  const target = (urlText || oauthLinkState.value?.auth_url || '').trim()
  if (!target) return
  try {
    await navigator.clipboard.writeText(target)
    emit('notify', 'success', '已复制认证链接，可粘贴到任意浏览器打开')
  } catch {
    const ta = document.createElement('textarea')
    ta.value = target
    document.body.appendChild(ta)
    ta.select()
    document.execCommand('copy')
    document.body.removeChild(ta)
    emit('notify', 'success', '已复制认证链接')
  }
}

async function handleOpenSystemBrowser(urlText?: string) {
  const target = (urlText || oauthLinkState.value?.auth_url || '').trim()
  if (!target) {
    await prepareOAuthLink(true)
    return
  }
  try {
    await api.openExternalURL(target)
    emit('notify', 'info', '已调用系统默认浏览器打开认证链接')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '打开系统浏览器失败')
  }
}

async function handleOAuthLinkExchange() {
  if (!pastedAuthInput.value.trim()) {
    emit('notify', 'warn', '请先粘贴浏览器回调地址、授权码或获取到的令牌')
    return
  }
  if (!oauthLinkState.value) {
    await prepareOAuthLink(false)
  }
  if (!oauthLinkState.value) return

  busy.value = true
  try {
    const res = await api.exchangeOAuthLink({
      session_id: oauthLinkState.value.session_id,
      pasted_input: pastedAuthInput.value.trim()
    })
    closeLoginSheet()
    emit('notify', 'success', res.message || '认证完成并已加密挂盘！')
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '解析或换取令牌失败')
  } finally {
    busy.value = false
  }
}

async function handleProbeProxy() {
  if (!loginForm.proxy.trim()) {
    emit('notify', 'warn', '请先填写代理地址，例如 http://127.0.0.1:7890')
    return
  }
  localStorage.setItem('rockpan_last_proxy', loginForm.proxy.trim())
  busy.value = true
  proxyProbeText.value = '正在测试代理连通性...'
  try {
    const res = await api.checkProxy(loginForm.proxy.trim())
    proxyProbeText.value = `代理连通成功 · 状态码 ${res.status_code} · 延迟 ${res.latency_ms} ms`
  } catch (err) {
    proxyProbeText.value = ''
    emit('notify', 'error', err instanceof Error ? err.message : '代理连通性测试失败')
  } finally {
    busy.value = false
  }
}

async function handleManualFallbackSave() {
  if (!ensureGoogleProxySaved()) return
  busy.value = true
  try {
    const addition: Record<string, unknown> = {}
    let targetDriver = loginForm.driver
    let backupDriver = ''
    let useOnline = false

    switch (loginForm.driver) {
      case '139Yun':
        addition.authorization = loginForm.yun139Token.trim()
        addition.type = loginForm.yun139Type
        break
      case 'WoPan':
        addition.access_token = loginForm.wopanAccess.trim()
        addition.refresh_token = loginForm.wopanRefresh.trim()
        break
      case '189CloudPC':
        addition.login_type = 'password'
        addition.username = loginForm.c189User.trim()
        addition.password = loginForm.c189Pass
        if (loginForm.enable189Backup) backupDriver = '189Cloud'
        break
      case 'Quark':
      case 'UC':
        addition.cookie = loginForm.quarkCookie.trim()
        break
      case 'Thunder':
        if (loginForm.thunderRefresh.trim()) {
          targetDriver = 'ThunderExpert'
          addition.login_type = 'refresh_token'
          addition.refresh_token = loginForm.thunderRefresh.trim()
        } else {
          addition.username = loginForm.thunderUser.trim()
          addition.password = loginForm.thunderPass
        }
        break
      case 'BaiduNetdisk':
      case 'GoogleDrive':
      case 'AliyundriveOpen':
        addition.refresh_token = loginForm.oauthRefresh.trim()
        if (loginForm.oauthClientId.trim() && loginForm.oauthClientSec.trim()) {
          addition.client_id = loginForm.oauthClientId.trim()
          addition.client_secret = loginForm.oauthClientSec.trim()
        } else {
          useOnline = loginForm.agreePublicChannel
        }
        break
    }

    const res = await api.createAccount({
      driver: targetDriver,
      label: loginForm.label.trim(),
      proxy: loginForm.driver === 'GoogleDrive' ? loginForm.proxy.trim() : '',
      use_online_api: useOnline,
      backup_driver: backupDriver,
      auto_mount: loginForm.autoMount,
      letter: loginForm.letter,
      profile: loginForm.profile,
      addition
    })
    closeLoginSheet()
    emit(
      'notify',
      'success',
      res.mounted_letter
        ? `凭据已加密入库并自动挂载至 ${res.mounted_letter}`
        : '凭据已通过 AES-256-GCM(AAD) 加密入库'
    )
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存凭据失败')
  } finally {
    busy.value = false
  }
}

function openCreateMount(defaultAccId?: string) {
  mountForm.accountId = defaultAccId || (props.accounts[0]?.id ?? '')
  mountForm.letter = selectableLetters.value[0] || 'Z:'
  mountForm.profile = 'stream'
  mountForm.readOnly = false
  mountForm.autoMount = true
  showMountSheet.value = true
}

function openSmsPatch(acc: AccountItem) {
  smsTargetAccount.value = acc
  smsCodeInput.value = ''
  showSmsSheet.value = true
}

function statusDotForAccount(status: string): 'ok' | 'degraded' | 'error' | 'idle' {
  if (status === 'ok') return 'ok'
  if (status === 'degraded') return 'degraded'
  if (status === 'need_relogin' || status === 'error') return 'error'
  return 'idle'
}

const probeRunning = ref(false)
const probingAccountId = ref('')

const probeByAccount = computed(() => {
  const m = new Map<string, ProbeAccountSnapshot>()
  for (const p of props.probes ?? []) {
    m.set(p.account_id, p)
  }
  return m
})

function probeSubtitleSuffix(acc: AccountItem): string {
  const p = probeByAccount.value.get(acc.id)
  if (!p || p.last_probe_ts <= 0) return ''
  if (p.backup_active) return ' · 主驱动降级，备驱动运行中'
  if (p.last_ok) return ` · 最近探活健康 (${p.last_latency_ms}ms)`
  return ` · 最近探活异常 (连续 ${p.consecutive_failures} 次)`
}

async function handleRunProbes(accountId?: string) {
  probeRunning.value = true
  probingAccountId.value = accountId || ''
  try {
    const res = await api.runProbes(accountId)
    emit('probesUpdated', res)
    emit('reload')
    if (accountId) {
      const target = res.items.find((it) => it.account_id === accountId)
      if (target && !target.last_ok) {
        emit('notify', 'warn', `${target.label || target.driver} 探活异常：${target.advice?.title || target.last_err_code}`)
      } else if (target?.backup_active) {
        emit('notify', 'warn', `${target.label || target.driver} 当前处于备驱动降级运行`)
      } else {
        emit('notify', 'success', '单账号健康巡检通过')
      }
    } else if (res.alert_count > 0) {
      emit('notify', 'warn', `巡检完成：发现 ${res.alert_count} 个账号需要关注`)
    } else {
      emit('notify', 'success', `巡检完成：${res.total_accounts} 个账号全部健康`)
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '执行健康巡检失败')
  } finally {
    probeRunning.value = false
    probingAccountId.value = ''
  }
}

async function handleSubmitSmsPatch() {
  if (!smsTargetAccount.value || !smsCodeInput.value.trim()) return
  busy.value = true
  try {
    await api.patchAccount(smsTargetAccount.value.id, {
      sms_code: smsCodeInput.value.trim()
    })
    showSmsSheet.value = false
    emit('notify', 'success', '二次验证码已合并重加密，可开启挂载')
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新验证码失败')
  } finally {
    busy.value = false
  }
}

async function handleRemoveAccount(acc: AccountItem) {
  busy.value = true
  try {
    await api.deleteAccount(acc.id)
    emit('notify', 'info', `已移除账号 ${acc.label}`)
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '删除账号失败')
  } finally {
    busy.value = false
  }
}

async function handleCreateMount() {
  if (!mountForm.accountId) return
  busy.value = true
  try {
    const res = await api.saveMount({
      account_id: mountForm.accountId,
      letter: mountForm.letter,
      profile: mountForm.profile,
      link_mode: mountForm.profile === 'obsidian' ? 'proxy' : 'auto',
      read_only: mountForm.readOnly,
      auto_mount: mountForm.autoMount,
      mount_now: true
    })
    showMountSheet.value = false
    emit('notify', 'success', res.active ? `盘符 ${mountForm.letter} 已挂载` : '挂载已保存')
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '创建挂载失败')
  } finally {
    busy.value = false
  }
}

async function handleToggleMount(m: MountItem, enable: boolean) {
  busy.value = true
  try {
    await api.toggleMount(m.id, enable)
    emit('notify', 'success', enable ? `盘符 ${m.letter} 已挂载` : `盘符 ${m.letter} 已卸载`)
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '切换挂载失败')
    emit('reload')
  } finally {
    busy.value = false
  }
}

async function handleRevealMount(m: MountItem) {
  try {
    await api.revealMount(m.id)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '打开资源管理器失败')
  }
}

async function handleDeleteMount(m: MountItem) {
  busy.value = true
  try {
    await api.deleteMount(m.id)
    emit('notify', 'info', `已删除挂载项 ${m.letter}`)
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '删除挂载失败')
  } finally {
    busy.value = false
  }
}

function openProfileSwitcher(m: MountItem) {
  profileTargetMount.value = m
  showProfileSheet.value = true
}

function openMountCloudBrowser(m: MountItem) {
  if (!m.active) {
    emit('notify', 'warn', `请先开启盘符 ${m.letter} 右侧挂载开关以激活云端目录`)
    return
  }
  mountBrowser.mount = m
  mountBrowser.step = 'pick-cloud'
  mountBrowser.source = 'vfs'
  mountBrowser.mode = 'multi'
  mountBrowser.initialPath = m.vfs_path
  mountBrowser.title = `浏览云端文件 — ${m.letter} ${m.account_label || m.driver}`
  mountBrowser.confirmLabel = '下一步：选本地保存目录'
  mountBrowser.selectedVFSPaths = []
  mountBrowser.open = true
}

async function handleMountBrowserConfirm(res: BrowserSelectedResult) {
  if (mountBrowser.step === 'pick-cloud') {
    mountBrowser.selectedVFSPaths = res.paths
    mountBrowser.step = 'pick-local'
    mountBrowser.source = 'local'
    mountBrowser.mode = 'dir'
    mountBrowser.initialPath = localStorage.getItem('rockpan_last_dl_dir') || ''
    mountBrowser.title = `选择本地保存目录（将批量下载 ${res.paths.length} 项）`
    mountBrowser.confirmLabel = '立即批量下载'
    // 先关闭再下一帧重开以触发组件按本地目录源重新拉取列表
    mountBrowser.open = false
    window.setTimeout(() => {
      mountBrowser.open = true
    }, 0)
    return
  }

  const targetMount = mountBrowser.mount
  const vfsPaths = mountBrowser.selectedVFSPaths
  mountBrowser.open = false
  if (!targetMount || vfsPaths.length === 0 || !res.currentPath) {
    return
  }

  busy.value = true
  try {
    const batchRes = await api.createXferBatch({
      account_id: targetMount.account_id,
      direction: 'download',
      vfs_paths: vfsPaths,
      target_local_dir: res.currentPath
    })
    localStorage.setItem('rockpan_last_dl_dir', res.currentPath)
    emit(
      'notify',
      'success',
      `已将 ${batchRes.enqueued_count} 个云端文件加入断点下载队列（保存至 ${res.currentPath}）`
    )
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '批量下载入队失败')
  } finally {
    busy.value = false
  }
}

async function handleSwitchMountProfile(nextProfile: ProfileOptionSpec) {
  const target = profileTargetMount.value
  if (!target) return
  if (target.profile === nextProfile.value) {
    showProfileSheet.value = false
    return
  }
  busy.value = true
  try {
    const res = await api.updateMountProfile(target.id, {
      profile: nextProfile.value
    })
    showProfileSheet.value = false
    emit(
      'notify',
      'success',
      res.hot_applied
        ? `盘符 ${target.letter} 已免重挂切换至「${nextProfile.title}」，立即生效`
        : `盘符 ${target.letter} 已更新为「${nextProfile.title}」，下次挂载生效`
    )
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '切换场景档失败')
  } finally {
    busy.value = false
  }
}

async function handleExportDiagnostics() {
  exportingDiag.value = true
  try {
    const res = await api.exportDiagnosticsZip()
    emit('notify', 'success', `已导出零明文凭据脱敏诊断包：${res.filename}`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导出脱敏诊断包失败')
  } finally {
    exportingDiag.value = false
  }
}
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">九大网盘多通道登录与本地盘符挂载</h1>
        <p class="rp-view__subtitle">
          全面覆盖国内八大主流网盘与 Google Drive，支持页内二维码、弹窗扫码、短信验证码、复制认证链接与手动凭据
        </p>
      </div>
      <div class="rp-view__actions">
        <button
          v-if="accounts.length > 0"
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="probeRunning"
          aria-label="一键巡检全部已绑定网盘账号健康状态"
          @click="handleRunProbes()"
        >
          <Activity :size="16" :stroke-width="1.5" />
          <span>{{ probeRunning && !probingAccountId ? '正在巡检…' : '一键巡检' }}</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="exportingDiag"
          aria-label="一键导出零明文凭据脱敏诊断包"
          @click="handleExportDiagnostics"
        >
          <Download :size="16" :stroke-width="1.5" />
          <span>{{ exportingDiag ? '正在打包...' : '导出脱敏诊断包' }}</span>
        </button>
        <button
          v-if="accounts.length > 0"
          type="button"
          class="rp-btn rp-btn--secondary"
          @click="openCreateMount()"
        >
          <Plus :size="16" :stroke-width="1.5" />
          <span>新增盘符映射</span>
        </button>
      </div>
    </header>

    <!-- 五盘多通道快捷登录卡片网格 -->
    <section class="rp-drive-grid" aria-label="快速添加并挂载网盘">
      <div v-for="card in driveCards" :key="card.driver" class="rp-drive-card">
        <div class="rp-drive-card__top">
          <span class="rp-drive-card__name">{{ card.shortName }}</span>
          <span
            class="rp-badge"
            :class="card.experimental ? 'rp-badge--exp' : 'rp-badge--neutral'"
          >
            {{ card.scanModeLabel }}
          </span>
        </div>
        <p class="rp-drive-card__desc">{{ card.desc }}</p>
        <div class="rp-drive-card__actions">
          <button
            type="button"
            class="rp-btn rp-btn--primary rp-drive-card__btn"
            @click="
              openLoginWithTab(
                card.driver,
                card.driver === 'GoogleDrive' ? 'link' : 'scan'
              )
            "
          >
            <QrCode v-if="card.driver !== 'GoogleDrive'" :size="16" :stroke-width="1.5" />
            <Link2 v-else :size="16" :stroke-width="1.5" />
            <span>{{ card.driver === 'GoogleDrive' ? '浏览器授权并挂盘' : '扫码登录并挂盘' }}</span>
          </button>
          <div class="rp-drive-card__sub">
            <button
              v-if="card.supportsSms"
              type="button"
              class="rp-chip-btn"
              @click="openLoginWithTab(card.driver, 'sms')"
            >
              <Smartphone :size="13" :stroke-width="1.6" />
              <span>手机验证码</span>
            </button>
            <button
              type="button"
              class="rp-chip-btn"
              @click="openLoginWithTab(card.driver, 'link')"
            >
              <Link2 :size="13" :stroke-width="1.6" />
              <span>复制链接</span>
            </button>
            <button
              type="button"
              class="rp-chip-btn"
              @click="openLoginWithTab(card.driver, 'token')"
            >
              <KeyRound :size="13" :stroke-width="1.6" />
              <span>填 Token</span>
            </button>
          </div>
        </div>
      </div>
    </section>

    <!-- 本地盘符挂载管理 -->
    <RpInsetList
      title="Windows 本地盘符挂载"
      :loading="loading && mounts.length === 0"
      :empty="mounts.length === 0"
      empty-text="尚未挂载盘符 — 点击上方任一网盘卡片登录即可一步挂载到 Z: 等空闲盘符"
      footer="点击任意挂载行可在详情栏查看场景档参数、直链/中继模式、VFS 与本地路径详情。"
    >
      <div
        v-for="m in mounts"
        :key="m.id"
        class="rp-mount-row-wrap"
        :class="{ 'rp-mount-row-wrap--selected': selectedMountId === m.id }"
        role="button"
        tabindex="0"
        :aria-label="`查看挂载详情：${m.letter} ${m.account_label || m.driver}`"
        @click="emit('selectMount', m)"
        @keydown.enter="emit('selectMount', m)"
        @keydown.space.prevent="emit('selectMount', m)"
      >
        <RpRow
          :title="`${m.letter}  ${m.account_label || m.driver}`"
          :subtitle="`${profileTitleFor(m.profile)}${m.effective_link_mode === 'proxy' ? ' · 本机中继保 ETag' : ' · 智能直链'} · ${m.active ? '已挂载' : '未挂载'}`"
          :status-dot="m.active ? 'ok' : 'idle'"
        >
          <template #trailing>
            <div class="rp-mount-row-wrap__actions" @click.stop>
              <button
                v-if="m.active"
                type="button"
                class="rp-btn rp-btn--primary"
                :disabled="busy"
                :aria-label="`在应用内浏览 ${m.letter} 的云端文件并批量下载`"
                @click="openMountCloudBrowser(m)"
              >
                <FolderSearch :size="15" :stroke-width="1.5" />
                <span>浏览文件</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="busy"
                :aria-label="`切换盘符 ${m.letter} 的使用场景档`"
                @click="openProfileSwitcher(m)"
              >
                <SlidersHorizontal :size="15" :stroke-width="1.5" />
                <span>场景档</span>
              </button>
              <button
                v-if="m.active"
                type="button"
                class="rp-btn rp-btn--ghost"
                :aria-label="`在资源管理器打开 ${m.letter}`"
                @click="handleRevealMount(m)"
              >
                <FolderOpen :size="16" :stroke-width="1.5" />
                <span>打开盘符</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--danger-text"
                :aria-label="`删除挂载 ${m.letter}`"
                @click="handleDeleteMount(m)"
              >
                <span>删除</span>
              </button>
              <RpSwitch
                :model-value="m.active"
                :disabled="busy"
                :label="`切换盘符 ${m.letter} 挂载状态`"
                @update:model-value="(val) => handleToggleMount(m, val)"
              />
            </div>
          </template>
        </RpRow>
      </div>
    </RpInsetList>

    <!-- 已加密托管的网盘账号 -->
    <RpInsetList
      v-if="accounts.length > 0"
      title="已登录的网盘账号"
      footer="所有登录令牌均经 Windows DPAPI + AES-256-GCM(AAD) 加密保存在本机保险箱，不落明文。"
    >
      <RpRow
        v-for="acc in accounts"
        :key="acc.id"
        :title="acc.label"
        :subtitle="`${acc.primary_driver}${acc.backup_driver ? ' → 备 ' + acc.backup_driver : ''}${acc.proxy ? ' · 独立代理 ' + acc.proxy : ' · 本机直连'}${probeSubtitleSuffix(acc)}${acc.status_msg ? ' · ' + acc.status_msg : ''}`"
        :status-dot="statusDotForAccount(acc.status)"
      >
        <template #extra>
          <div
            v-if="probeByAccount.get(acc.id)?.alert_active && probeByAccount.get(acc.id)?.advice?.reasons?.length"
            class="rp-acc-advice"
          >
            <div class="rp-acc-advice__title">{{ probeByAccount.get(acc.id)?.advice.title }}</div>
            <ul class="rp-acc-advice__list">
              <li v-for="(r, idx) in probeByAccount.get(acc.id)?.advice.reasons" :key="idx">
                {{ r }}
              </li>
            </ul>
          </div>
        </template>
        <template #trailing>
          <button
            type="button"
            class="rp-btn rp-btn--ghost"
            :disabled="probeRunning"
            :aria-label="`立即巡检账号 ${acc.label}`"
            @click="handleRunProbes(acc.id)"
          >
            <Activity :size="15" :stroke-width="1.5" />
            <span>{{ probeRunning && probingAccountId === acc.id ? '巡检中…' : '巡检' }}</span>
          </button>
          <button
            v-if="acc.driver === '189CloudPC' || acc.driver === '139Yun'"
            type="button"
            class="rp-btn rp-btn--ghost"
            :aria-label="`为 ${acc.label} 补填短信验证码`"
            @click="openSmsPatch(acc)"
          >
            <KeyRound :size="15" :stroke-width="1.5" />
            <span>短信补填</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            @click="openLoginWithTab(acc.driver, 'scan')"
          >
            <span>重新登录</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-text"
            :aria-label="`移除账号 ${acc.label}`"
            @click="handleRemoveAccount(acc)"
          >
            <span>移除</span>
          </button>
        </template>
      </RpRow>
    </RpInsetList>

    <!-- 多通道登录向导 Sheet -->
    <RpSheet
      :open="showLoginSheet"
      :title="`登录并挂盘 — ${currentCardSpec.shortName}`"
      @close="closeLoginSheet"
    >
      <!-- Apple HIG Segmented 登录方式切换栏 -->
      <RpSegmented
        :model-value="activeTab"
        :options="loginSegmentedOptions"
        aria-label="选择登录方式"
        @update:model-value="(val) => switchLoginTab(val as LoginTab)"
      />

      <!-- Google 独立代理前置行（自动记忆上次端口） -->
      <div v-if="loginForm.driver === 'GoogleDrive'">
        <label class="rp-label" for="scan-gd-proxy">
          Google 账号独立代理（国内四盘保持本机直连不受影响）
        </label>
        <div class="rp-input-row">
          <input
            id="scan-gd-proxy"
            v-model="loginForm.proxy"
            class="rp-input"
            placeholder="http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
          />
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handleProbeProxy"
          >
            <Wifi :size="16" :stroke-width="1.5" />
            <span>测试连通</span>
          </button>
        </div>
        <p v-if="proxyProbeText" class="rp-hint">{{ proxyProbeText }}</p>
      </div>

      <!-- 百度/谷歌/阿里云盘免注册开发者账号知情开关 -->
      <div
        v-if="isPublicChannelDriver(loginForm.driver)"
        class="rp-consent-box"
      >
        <div class="rp-inline-toggle">
          <div>
            <div class="rp-label">使用 OpenList 官方公共授权通道（免申请开发者密钥）</div>
            <div class="rp-hint">
              开启后免填应用密钥即可授权；关闭后可使用您自建应用的 Client ID 启动本机 127.0.0.1 直连回调
            </div>
          </div>
          <RpSwitch
            v-model="loginForm.agreePublicChannel"
            label="同意使用 OpenList 官方公共授权通道"
          />
        </div>
      </div>

      <!-- 通道 1：扫码 / 独立弹窗扫码 -->
      <div v-if="activeTab === 'scan'" class="rp-qr-stage">
        <template v-if="scanState?.qr_data_url">
          <img
            :src="scanState.qr_data_url"
            alt="手机 App 登录二维码"
            class="rp-qr-stage__img"
          />
          <p class="rp-qr-stage__msg">{{ scanState.message }}</p>
          <button
            v-if="scanState.state === 'expired' || scanState.state === 'error'"
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="triggerScanFlow('native_qr')"
          >
            <RefreshCw :size="16" :stroke-width="1.5" />
            <span>刷新二维码</span>
          </button>
        </template>

        <template v-else>
          <p class="rp-qr-stage__tip">{{ currentCardSpec.scanTip }}</p>
          <button
            type="button"
            class="rp-btn rp-btn--primary rp-qr-stage__launch"
            :disabled="busy"
            @click="triggerScanFlow()"
          >
            <QrCode :size="18" :stroke-width="1.5" />
            <span>
              {{
                scanState?.state === 'waiting'
                  ? '独立扫码窗口已打开，等待手机扫码确认...'
                  : `弹出「${currentCardSpec.shortName}」独立扫码窗`
              }}
            </span>
          </button>
          <p v-if="scanState?.message" class="rp-hint">{{ scanState.message }}</p>

          <div class="rp-stage-alt-row">
            <button
              v-if="currentCardSpec.supportsSms"
              type="button"
              class="rp-btn rp-btn--ghost"
              @click="switchLoginTab('sms')"
            >
              <MessageSquareCode :size="15" :stroke-width="1.5" />
              <span>改用手机验证码登录</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--ghost"
              @click="switchLoginTab('link')"
            >
              <ExternalLink :size="15" :stroke-width="1.5" />
              <span>改用系统浏览器 / 复制链接</span>
            </button>
          </div>
        </template>
      </div>

      <!-- 通道 2：手机号 + 短信验证码直登 -->
      <div v-else-if="activeTab === 'sms'" class="rp-channel-box">
        <p class="rp-hint">{{ currentCardSpec.smsTip }}</p>

        <div>
          <label class="rp-label" for="sms-phone">手机号码</label>
          <input
            id="sms-phone"
            v-model="loginForm.smsPhone"
            class="rp-input"
            placeholder="输入绑定的 11 位手机号码"
          />
        </div>

        <div>
          <label class="rp-label" for="sms-pwd">
            {{ loginForm.driver === '139Yun' ? '139 邮箱登录密码' : '网盘登录密码' }}
          </label>
          <input
            id="sms-pwd"
            v-model="loginForm.smsPassword"
            type="password"
            class="rp-input"
            :placeholder="
              loginForm.driver === '139Yun'
                ? '输入同手机号 139 邮箱密码（用于触发官方短信并签发令牌）'
                : '输入网盘登录密码'
            "
          />
        </div>

        <template v-if="smsStep === 'need_sms'">
          <div>
            <label class="rp-label" for="sms-verify-code">手机短信验证码</label>
            <div class="rp-input-row">
              <input
                id="sms-verify-code"
                v-model="loginForm.smsCode"
                class="rp-input"
                placeholder="输入手机收到的短信验证码"
              />
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="busy"
                @click="handleSmsStart"
              >
                <span>重新发送</span>
              </button>
            </div>
            <p v-if="smsStatusMsg" class="rp-hint">{{ smsStatusMsg }}</p>
          </div>

          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="busy"
            @click="handleSmsVerify"
          >
            <Smartphone :size="16" :stroke-width="1.5" />
            <span>验证短信并立即挂盘</span>
          </button>
        </template>

        <template v-else>
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="busy"
            @click="handleSmsStart"
          >
            <MessageSquareCode :size="16" :stroke-width="1.5" />
            <span>发送短信验证码 / 登录</span>
          </button>
        </template>
      </div>

      <!-- 通道 3：复制认证链接 / 系统浏览器打开 / 扫码打开链接 + 粘贴回调换码 -->
      <div v-else-if="activeTab === 'link'" class="rp-channel-box">
        <p class="rp-hint">{{ currentCardSpec.linkTip }}</p>

        <!-- 当百度/谷歌关闭公共通道时，可填入自建应用密钥自动启动本机 127.0.0.1 回调 -->
        <template
          v-if="
            (loginForm.driver === 'BaiduNetdisk' || loginForm.driver === 'GoogleDrive') &&
            !loginForm.agreePublicChannel
          "
        >
          <div class="rp-two-col">
            <div>
              <label class="rp-label" for="lk-cid">自建应用 Client ID</label>
              <input id="lk-cid" v-model="loginForm.oauthClientId" class="rp-input" />
            </div>
            <div>
              <label class="rp-label" for="lk-sec">自建应用 Client Secret</label>
              <input
                id="lk-sec"
                v-model="loginForm.oauthClientSec"
                type="password"
                class="rp-input"
              />
            </div>
          </div>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="prepareOAuthLink(false)"
          >
            <RefreshCw :size="15" :stroke-width="1.5" />
            <span>生成本机 127.0.0.1 认证链接与二维码</span>
          </button>
        </template>

        <div v-if="oauthLinkState" class="rp-link-card">
          <div class="rp-link-card__main">
            <label class="rp-label" for="auth-url-readonly">认证链接（可复制到任意浏览器打开）</label>
            <input
              id="auth-url-readonly"
              :value="oauthLinkState.auth_url"
              readonly
              class="rp-input rp-input--mono"
            />
            <div class="rp-link-card__btns">
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                @click="handleCopyAuthURL()"
              >
                <Copy :size="15" :stroke-width="1.5" />
                <span>复制认证链接</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--primary"
                :disabled="busy"
                @click="handleOpenSystemBrowser()"
              >
                <ExternalLink :size="15" :stroke-width="1.5" />
                <span>系统浏览器打开</span>
              </button>
            </div>
            <p class="rp-hint">{{ oauthLinkState.message }}</p>
          </div>
          <img
            v-if="oauthLinkState.qr_data_url"
            :src="oauthLinkState.qr_data_url"
            alt="认证链接二维码"
            class="rp-link-card__qr"
          />
        </div>

        <div v-else>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="prepareOAuthLink(false)"
          >
            <Link2 :size="15" :stroke-width="1.5" />
            <span>生成认证链接</span>
          </button>
        </div>

        <div>
          <label class="rp-label" for="paste-cb">
            粘贴回调地址 / 授权码 / Refresh Token 完成挂盘
          </label>
          <input
            id="paste-cb"
            v-model="pastedAuthInput"
            class="rp-input"
            :placeholder="
              oauthLinkState?.mode === 'local_oauth'
                ? '若未自动跳回，粘贴浏览器跳转后的 http://127.0.0.1.../callback?code=... 或授权码'
                : '粘贴授权页生成的 refresh_token、Authorization 或整段 JSON'
            "
          />
        </div>

        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleOAuthLinkExchange"
        >
          <span>验证粘贴内容并立即挂盘</span>
        </button>
      </div>

      <!-- 通道 4：手动填原始 Token / 开发者密钥 -->
      <div v-else class="rp-channel-box">
        <div>
          <label class="rp-label" for="fb-label">自定义备注名称（可选）</label>
          <input
            id="fb-label"
            v-model="loginForm.label"
            class="rp-input"
            placeholder="留空则自动按网盘名称生成"
          />
        </div>

        <template v-if="loginForm.driver === '139Yun'">
          <div>
            <label class="rp-label" for="fb-139-auth">Authorization 令牌（有无 Basic 前缀均可）</label>
            <input
              id="fb-139-auth"
              v-model="loginForm.yun139Token"
              type="password"
              class="rp-input"
              placeholder="粘贴移动云盘 Authorization 字符串"
            />
          </div>
        </template>

        <template v-else-if="loginForm.driver === 'WoPan'">
          <div>
            <label class="rp-label" for="fb-wo-at">Access Token（≥16 位）</label>
            <input
              id="fb-wo-at"
              v-model="loginForm.wopanAccess"
              type="password"
              class="rp-input"
            />
          </div>
          <div>
            <label class="rp-label" for="fb-wo-rt">Refresh Token</label>
            <input
              id="fb-wo-rt"
              v-model="loginForm.wopanRefresh"
              type="password"
              class="rp-input"
            />
          </div>
        </template>

        <template v-else-if="loginForm.driver === '189CloudPC'">
          <div>
            <label class="rp-label" for="fb-189-u">天翼手机号 / 账号</label>
            <input id="fb-189-u" v-model="loginForm.c189User" class="rp-input" />
          </div>
          <div>
            <label class="rp-label" for="fb-189-p">登录密码</label>
            <input
              id="fb-189-p"
              v-model="loginForm.c189Pass"
              type="password"
              class="rp-input"
            />
          </div>
        </template>

        <template v-else-if="loginForm.driver === 'Quark' || loginForm.driver === 'UC'">
          <div>
            <label class="rp-label" for="fb-qk-ck">
              网页端会话 Cookie（含 __pus 与 __puus，有无 Cookie: 前缀均可）
            </label>
            <input
              id="fb-qk-ck"
              v-model="loginForm.quarkCookie"
              type="password"
              class="rp-input"
              placeholder="粘贴 __pus=...; __puus=..."
            />
          </div>
        </template>

        <template v-else-if="loginForm.driver === 'Thunder'">
          <div class="rp-two-col">
            <div>
              <label class="rp-label" for="fb-xl-u">迅雷手机号 / 账号</label>
              <input id="fb-xl-u" v-model="loginForm.thunderUser" class="rp-input" />
            </div>
            <div>
              <label class="rp-label" for="fb-xl-p">登录密码</label>
              <input
                id="fb-xl-p"
                v-model="loginForm.thunderPass"
                type="password"
                class="rp-input"
              />
            </div>
          </div>
          <div>
            <label class="rp-label" for="fb-xl-rt">
              或直接填写迅雷 Refresh Token（填写后优先使用令牌模式）
            </label>
            <input
              id="fb-xl-rt"
              v-model="loginForm.thunderRefresh"
              type="password"
              class="rp-input"
              placeholder="可选：粘贴已获取的 refresh_token"
            />
          </div>
        </template>

        <template v-else>
          <div>
            <label class="rp-label" for="fb-oa-rt">Refresh Token</label>
            <input
              id="fb-oa-rt"
              v-model="loginForm.oauthRefresh"
              type="password"
              class="rp-input"
              placeholder="直接粘贴已获取的 refresh_token"
            />
          </div>
          <div class="rp-two-col">
            <div>
              <label class="rp-label" for="fb-oa-cid">自建 Client ID（可选）</label>
              <input id="fb-oa-cid" v-model="loginForm.oauthClientId" class="rp-input" />
            </div>
            <div>
              <label class="rp-label" for="fb-oa-sec">自建 Client Secret（可选）</label>
              <input
                id="fb-oa-sec"
                v-model="loginForm.oauthClientSec"
                type="password"
                class="rp-input"
              />
            </div>
          </div>
          <button
            v-if="
              loginForm.driver === 'BaiduNetdisk' &&
              loginForm.oauthClientId &&
              loginForm.oauthClientSec
            "
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="
              () => {
                activeTab = 'scan'
                triggerScanFlow('device_qr')
              }
            "
          >
            <QrCode :size="16" :stroke-width="1.5" />
            <span>使用自建应用生成页内设备二维码</span>
          </button>
        </template>

        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleManualFallbackSave"
        >
          <span>加密保存凭据并挂盘</span>
        </button>
      </div>

      <!-- 通用：登录成功后一步自动挂载盘符设置 -->
      <div class="rp-automount-bar">
        <div class="rp-inline-toggle">
          <div>
            <div class="rp-label">登录成功后立即自动挂载为本地盘符</div>
            <div class="rp-hint">任意通道验证成功后一步映射盘符，可在资源管理器直接访问</div>
          </div>
          <RpSwitch v-model="loginForm.autoMount" label="登录成功后自动挂载盘符" />
        </div>

        <div v-if="loginForm.autoMount" class="rp-automount-bar__row">
          <div class="rp-automount-bar__col">
            <label class="rp-label" for="quick-letter">目标盘符</label>
            <select id="quick-letter" v-model="loginForm.letter" class="rp-select">
              <option v-for="l in selectableLetters" :key="l" :value="l">{{ l }}</option>
            </select>
          </div>
          <div class="rp-automount-bar__col rp-automount-bar__col--wide">
            <label class="rp-label" for="quick-prof">场景模式</label>
            <select id="quick-prof" v-model="loginForm.profile" class="rp-select">
              <option v-for="p in profileOptions" :key="p.value" :value="p.value">
                {{ p.shortLabel }}
              </option>
            </select>
          </div>
        </div>
      </div>
    </RpSheet>

    <!-- 存量账号短信二次验证码补填 Sheet -->
    <RpSheet
      :open="showSmsSheet"
      :title="`填入短信二次验证码 — ${smsTargetAccount?.label ?? ''}`"
      @close="showSmsSheet = false"
    >
      <div>
        <label class="rp-label" for="sms-code-in">手机短信验证码 (sms_code)</label>
        <input
          id="sms-code-in"
          v-model="smsCodeInput"
          class="rp-input"
          placeholder="输入收到的短信验证码"
        />
      </div>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showSmsSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleSubmitSmsPatch"
        >
          合并并重加密
        </button>
      </template>
    </RpSheet>

    <!-- 独立新增盘符映射 Sheet -->
    <RpSheet :open="showMountSheet" title="新增盘符映射" @close="showMountSheet = false">
      <div>
        <label class="rp-label" for="mnt-acc">选择已登录账号</label>
        <select id="mnt-acc" v-model="mountForm.accountId" class="rp-select">
          <option v-for="acc in accounts" :key="acc.id" :value="acc.id">
            {{ acc.label }} ({{ acc.driver }})
          </option>
        </select>
      </div>
      <div>
        <label class="rp-label" for="mnt-letter">空闲盘符</label>
        <select id="mnt-letter" v-model="mountForm.letter" class="rp-select">
          <option v-for="l in selectableLetters" :key="l" :value="l">{{ l }}</option>
        </select>
      </div>
      <RpInsetList
        title="这个盘拿来干什么"
        footer="创建后随时可在挂载列表点「场景档」免重挂即时切换。"
      >
        <RpRow
          v-for="p in profileOptions"
          :key="p.value"
          :title="p.title"
          :subtitle="p.description"
          :status-dot="mountForm.profile === p.value ? 'ok' : 'idle'"
        >
          <template #trailing>
            <button
              type="button"
              class="rp-btn"
              :class="mountForm.profile === p.value ? 'rp-btn--primary' : 'rp-btn--secondary'"
              :aria-label="`选择场景档 ${p.title}`"
              @click="mountForm.profile = p.value"
            >
              <Check v-if="mountForm.profile === p.value" :size="15" :stroke-width="1.8" />
              <span>{{ mountForm.profile === p.value ? '已选' : '选择' }}</span>
            </button>
          </template>
        </RpRow>
      </RpInsetList>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showMountSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleCreateMount"
        >
          立即挂载
        </button>
      </template>
    </RpSheet>

    <!-- 免重挂场景配置档即时热切换 Sheet（Apple HIG Inset Grouped） -->
    <RpSheet
      :open="showProfileSheet"
      :title="`切换使用场景档 — ${profileTargetMount?.letter ?? ''} ${profileTargetMount?.account_label || profileTargetMount?.driver || ''}`"
      @close="showProfileSheet = false"
    >
      <RpInsetList
        title="选择最贴合当前用途的场景档"
        footer="切换后立即在内核更新目录缓存策略、直链/中继模式与并发预算，无需断开或重新挂载盘符。"
      >
        <RpRow
          v-for="p in profileOptions"
          :key="p.value"
          :title="p.title"
          :subtitle="p.description"
          :status-dot="profileTargetMount?.profile === p.value ? 'ok' : 'idle'"
        >
          <template #trailing>
            <button
              type="button"
              class="rp-btn"
              :class="
                profileTargetMount?.profile === p.value ? 'rp-btn--ghost' : 'rp-btn--primary'
              "
              :disabled="busy"
              :aria-label="`切换至 ${p.title}`"
              @click="handleSwitchMountProfile(p)"
            >
              <Check
                v-if="profileTargetMount?.profile === p.value"
                :size="15"
                :stroke-width="1.8"
              />
              <span>{{ profileTargetMount?.profile === p.value ? '当前生效' : '立即切换' }}</span>
            </button>
          </template>
        </RpRow>
      </RpInsetList>
    </RpSheet>

    <!-- 应用内云端文件树浏览与一键批量下载 Sheet -->
    <RpFileBrowserSheet
      :open="mountBrowser.open"
      :source="mountBrowser.source"
      :mode="mountBrowser.mode"
      :initial-path="mountBrowser.initialPath"
      :title="mountBrowser.title"
      :confirm-label="mountBrowser.confirmLabel"
      @close="mountBrowser.open = false"
      @confirm="handleMountBrowserConfirm"
    />
  </div>
</template>

<style scoped>
.rp-view__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-4);
  margin-bottom: var(--space-6);
}

.rp-view__title {
  margin: 0;
  font-size: var(--text-title-1);
  font-weight: 700;
}

.rp-view__subtitle {
  margin: var(--space-1) 0 0;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-view__actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-drive-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(15.5rem, 1fr));
  gap: var(--space-3);
  margin-bottom: var(--space-6);
}

.rp-drive-card {
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
}

.rp-drive-card__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-drive-card__name {
  font-size: var(--text-title-3);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-drive-card__desc {
  margin: 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  min-height: 2.2rem;
}

.rp-drive-card__actions {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-drive-card__btn {
  width: 100%;
}

.rp-drive-card__sub {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-chip-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2rem;
  padding: 0 var(--space-2);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-chip-btn:hover {
  color: var(--color-accent);
  background-color: var(--color-accent-tint);
}

.rp-mount-row-wrap {
  cursor: pointer;
  border-top: 1px solid var(--color-separator);
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-mount-row-wrap:first-child {
  border-top: none;
}

.rp-mount-row-wrap:hover {
  background-color: var(--color-bg-secondary);
}

.rp-mount-row-wrap--selected {
  background-color: var(--color-accent-tint);
}

.rp-mount-row-wrap:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: -2px;
}

.rp-mount-row-wrap__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-badge--exp {
  color: var(--color-orange);
  background-color: var(--color-orange-tint);
}

.rp-consent-box {
  padding: var(--space-3);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-secondary);
}

.rp-qr-stage {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-3);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  text-align: center;
}

.rp-qr-stage__img {
  width: 12.5rem;
  height: 12.5rem;
  border-radius: var(--radius-sm);
  background-color: var(--color-switch-knob);
  padding: var(--space-2);
}

.rp-qr-stage__msg {
  margin: 0;
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-qr-stage__tip {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-label-secondary);
}

.rp-qr-stage__launch {
  width: 100%;
  max-width: 22rem;
}

.rp-stage-alt-row {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: var(--space-2);
}

.rp-channel-box {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
}

.rp-link-card {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
}

.rp-link-card__main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-link-card__btns {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-link-card__qr {
  width: 6.75rem;
  height: 6.75rem;
  flex-shrink: 0;
  border-radius: var(--radius-xs);
  background-color: var(--color-switch-knob);
  padding: var(--space-1);
}

.rp-input--mono {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.rp-two-col {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--space-3);
}

.rp-automount-bar {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-3);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-secondary);
}

.rp-automount-bar__row {
  display: flex;
  gap: var(--space-3);
}

.rp-automount-bar__col {
  width: 7.5rem;
}

.rp-automount-bar__col--wide {
  flex: 1;
}

.rp-input-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-inline-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
}

.rp-acc-advice {
  margin-top: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-orange-tint);
}

.rp-acc-advice__title {
  font-size: var(--text-footnote);
  font-weight: 700;
  color: var(--color-label-primary);
  margin-bottom: var(--space-1);
}

.rp-acc-advice__list {
  margin: 0;
  padding-left: var(--space-4);
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}
</style>
