<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import {
  ArrowLeft,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Cloud,
  ExternalLink,
  FolderCheck,
  Globe,
  HardDrive,
  Loader2,
  QrCode,
  RefreshCw,
  ShieldCheck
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
import RpSheet from './RpSheet.vue'
import RpSwitch from './RpSwitch.vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    initialDriver?: string
    developerMode?: boolean
  }>(),
  {
    initialDriver: '',
    developerMode: false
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
const loadingCatalog = ref(false)
const showExtended = ref(false)
const showOptionalConfig = ref(false)
const showOAuthFallbackBox = ref(false)

const selectedProvider = ref<DriveConnectProviderDTO | null>(null)
const activeMethod = ref<DriveConnectMethodKey>('native_qr')
const session = ref<DriveConnectSessionDTO | null>(null)
const busy = ref(false)
const statusError = ref('')

const proxyDetecting = ref(false)
const proxyInfo = ref<ProxyDetectResponse | null>(null)
const dirCheckHint = ref('')
const dirCheckValid = ref<boolean | null>(null)

const form = reactive({
  label: '',
  rootDir: '/',
  proxy: '',
  agreeOnlineOptIn: true,
  enableBackup: true,
  phoneOrUser: '',
  password: '',
  smsCode: '',
  pastedCallback: '',
  rawDevPayload: ''
})

let pollTimer: number | null = null

const isDevMode = computed(
  () => Boolean(props.developerMode || catalog.value?.developer_mode)
)

const visibleFallbackMethods = computed(() => {
  const prov = selectedProvider.value
  if (!prov) return []
  return prov.fallback_methods.filter(
    (opt) => opt.method !== activeMethod.value && (isDevMode.value || opt.method !== 'manual_token')
  )
})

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

function resetProviderState() {
  stopPolling()
  session.value = null
  busy.value = false
  statusError.value = ''
  showOptionalConfig.value = false
  showOAuthFallbackBox.value = false
  dirCheckHint.value = ''
  dirCheckValid.value = null
  form.label = ''
  form.rootDir = '/'
  form.phoneOrUser = ''
  form.password = ''
  form.smsCode = ''
  form.pastedCallback = ''
  form.rawDevPayload = ''
}

function resetAll() {
  resetProviderState()
  selectedProvider.value = null
  showExtended.value = false
  proxyInfo.value = null
}

async function loadCatalogAndMaybeSelect() {
  loadingCatalog.value = true
  statusError.value = ''
  try {
    const res = await api.getDriveConnectCatalog()
    catalog.value = res
    if (props.initialDriver) {
      const target =
        res.primary.find((p) => p.driver === props.initialDriver) ||
        res.extended.find((p) => p.driver === props.initialDriver) ||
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
    // 探测失败允许用户下方手动补充代理地址
  } finally {
    proxyDetecting.value = false
  }
}

async function selectProvider(prov: DriveConnectProviderDTO) {
  resetProviderState()
  selectedProvider.value = prov
  activeMethod.value = prov.primary_method
  form.agreeOnlineOptIn = prov.requires_online_opt_in

  if (prov.needs_proxy) {
    await detectProxyForProvider(prov)
  }
  if (prov.primary_method === 'native_qr') {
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
  activeMethod.value = method
  form.smsCode = ''
  form.pastedCallback = ''
  if (method === 'native_qr') {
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
  }, 1500)
}

async function startPrimaryFlow(openBrowser = false) {
  const prov = selectedProvider.value
  if (!prov || busy.value) return
  if (prov.requires_online_opt_in && activeMethod.value !== 'password' && activeMethod.value !== 'sms' && !form.agreeOnlineOptIn) {
    statusError.value = '请先确认开启官方安全续期通道后再继续'
    return
  }

  busy.value = true
  statusError.value = ''
  try {
    const res = await api.startDriveConnect({
      driver: prov.driver,
      method: activeMethod.value,
      label: form.label.trim() || undefined,
      root_dir: form.rootDir.trim() || '/',
      proxy: form.proxy.trim() || undefined,
      use_online_api: prov.requires_online_opt_in ? form.agreeOnlineOptIn : false,
      use_web_fallback: prov.driver === 'AliyundriveOpen' && activeMethod.value === 'webview_scan',
      enable_backup: prov.supports_backup_driver ? form.enableBackup : undefined,
      auto_mount: true,
      profile: 'stream',
      open_browser: openBrowser
    })
    session.value = res
    if (res.proxy_url && !form.proxy.trim()) {
      form.proxy = res.proxy_url
    }
    if (res.state === 'confirmed') {
      handleConfirmedSession(res)
      return
    }
    if (res.connect_id && (res.state === 'waiting' || res.state === 'scanned')) {
      startPolling(res.connect_id)
    }
  } catch (err) {
    statusError.value = err instanceof APIError ? err.message : '发起连接失败，请重试'
  } finally {
    busy.value = false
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
    const res = await api.startDriveConnect({
      driver: prov.driver,
      method: 'password',
      username: form.phoneOrUser.trim(),
      password: form.password,
      label: form.label.trim() || undefined,
      root_dir: form.rootDir.trim() || '/',
      proxy: form.proxy.trim() || undefined,
      enable_backup: prov.supports_backup_driver ? form.enableBackup : undefined,
      auto_mount: true,
      profile: 'stream'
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

async function submitOAuthPasted() {
  if (!session.value?.connect_id || busy.value) return
  if (!form.pastedCallback.trim()) {
    statusError.value = '请先粘贴浏览器跳转后的回调地址'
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
  if (!prov || busy.value || !isDevMode.value) return
  const raw = form.rawDevPayload.trim()
  if (!raw) {
    statusError.value = '请输入有效的结构化连接参数'
    return
  }
  let parsed: Record<string, unknown>
  try {
    parsed = JSON.parse(raw)
  } catch {
    statusError.value = '格式无法解析，请确认花括号与字段引号完整'
    return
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
      use_online_api: Boolean(parsed.use_online_api) || form.agreeOnlineOptIn,
      auto_mount: true,
      profile: 'stream',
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

onUnmounted(() => {
  stopPolling()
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
        选择要连接的网盘，扫码或授权后将自动加密保存并分配本地盘符。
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
        <span>更多网盘（夸克 · UC · 阿里云盘 · 迅雷）</span>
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

    <!-- 视图二：单步直达主登录面板（仅展示 1 个当前流程） -->
    <div v-else-if="selectedProvider" class="add-drive__flow">
      <div class="add-drive__flow-top">
        <button
          type="button"
          class="add-drive__back-btn"
          aria-label="返回选择网盘"
          @click="backToPicker"
        >
          <ArrowLeft :size="16" :stroke-width="1.5" />
          <span>全部网盘</span>
        </button>
        <div class="add-drive__flow-badges">
          <span v-if="selectedProvider.experimental" class="rp-badge rp-badge--warn">实验性</span>
          <span v-if="session?.used_private_oauth" class="rp-badge rp-badge--ok">官方通道就绪</span>
        </div>
      </div>

      <div v-if="statusError" class="add-drive__alert add-drive__alert--err" role="alert">
        {{ statusError }}
      </div>

      <!-- 主方式 A：页内直扫二维码 -->
      <div v-if="activeMethod === 'native_qr'" class="add-drive__panel">
        <div class="add-drive__qr-box">
          <img
            v-if="session?.qr_data_url"
            :src="session.qr_data_url"
            :alt="`${selectedProvider.name} 登录二维码`"
            class="add-drive__qr-img"
          />
          <div v-else class="add-drive__qr-placeholder">
            <Loader2 v-if="busy" :size="28" :stroke-width="1.5" class="add-drive__spin" />
            <QrCode v-else :size="28" :stroke-width="1.5" />
          </div>
        </div>
        <p class="add-drive__status-text">
          {{ session?.message || selectedProvider.primary_hint }}
        </p>
        <div class="add-drive__actions-center">
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="startPrimaryFlow(false)"
          >
            <RefreshCw :size="16" :stroke-width="1.5" />
            <span>刷新二维码</span>
          </button>
        </div>
      </div>

      <!-- 主方式 B：独立隔离 WebView2 原生捕获扫码窗口 -->
      <div v-else-if="activeMethod === 'webview_scan'" class="add-drive__panel">
        <div class="add-drive__hero-icon">
          <ShieldCheck :size="28" :stroke-width="1.5" />
        </div>
        <p class="add-drive__status-text">
          {{ session?.message || selectedProvider.primary_hint }}
        </p>

        <div v-if="selectedProvider.requires_online_opt_in" class="add-drive__optin-row">
          <div class="add-drive__optin-text">
            <div class="add-drive__optin-title">使用官方安全续期通道</div>
            <div class="rp-hint">启用后由本机安全存储续期凭据；若关闭需在后续切换至自建应用方式。</div>
          </div>
          <RpSwitch v-model="form.agreeOnlineOptIn" label="使用官方安全续期通道" />
        </div>

        <button
          type="button"
          class="rp-btn rp-btn--primary add-drive__primary-cta"
          :disabled="busy"
          @click="startPrimaryFlow(false)"
        >
          <Loader2 v-if="busy" :size="18" :stroke-width="1.5" class="add-drive__spin" />
          <QrCode v-else :size="18" :stroke-width="1.5" />
          <span>{{ session?.state === 'waiting' ? '重新打开官方扫码窗口' : '打开官方扫码窗口' }}</span>
        </button>
      </div>

      <!-- 主方式 C：一键浏览器授权登录（支持代理自动侦测与回跳关窗） -->
      <div v-else-if="activeMethod === 'oauth_browser'" class="add-drive__panel">
        <div class="add-drive__hero-icon">
          <Globe :size="28" :stroke-width="1.5" />
        </div>
        <p class="add-drive__status-text">
          {{ session?.message || selectedProvider.primary_hint }}
        </p>

        <div v-if="selectedProvider.needs_proxy" class="add-drive__proxy-card">
          <div class="add-drive__proxy-header">
            <span class="rp-label">访问网络通道</span>
            <span v-if="proxyDetecting" class="rp-badge rp-badge--neutral">正在探测本机代理…</span>
            <span v-else-if="proxyInfo?.found" class="rp-badge rp-badge--ok">
              已就绪 ({{ proxyInfo.latency_ms }}ms)
            </span>
            <span v-else class="rp-badge rp-badge--warn">未探测到本机代理</span>
          </div>
          <input
            v-if="!proxyInfo?.found || form.proxy"
            v-model="form.proxy"
            type="text"
            class="rp-input"
            placeholder="例如 http://127.0.0.1:7897 或 socks5://127.0.0.1:10808"
            aria-label="代理地址"
          />
        </div>

        <div v-if="selectedProvider.requires_online_opt_in" class="add-drive__optin-row">
          <div class="add-drive__optin-text">
            <div class="add-drive__optin-title">授权本机自动续期</div>
            <div class="rp-hint">完成授权后自动加密托管登录状态并分配盘符。</div>
          </div>
          <RpSwitch v-model="form.agreeOnlineOptIn" label="授权本机自动续期" />
        </div>

        <button
          type="button"
          class="rp-btn rp-btn--primary add-drive__primary-cta"
          :disabled="busy"
          @click="startPrimaryFlow(true)"
        >
          <Loader2 v-if="busy" :size="18" :stroke-width="1.5" class="add-drive__spin" />
          <ExternalLink v-else :size="18" :stroke-width="1.5" />
          <span>一键前往官方授权</span>
        </button>

        <div v-if="session?.auth_url" class="add-drive__oauth-fallback">
          <button
            type="button"
            class="add-drive__text-link"
            @click="showOAuthFallbackBox = !showOAuthFallbackBox"
          >
            {{ showOAuthFallbackBox ? '收起回调粘贴框' : '浏览器未能自动返回？手动粘贴跳转地址' }}
          </button>
          <div v-if="showOAuthFallbackBox" class="add-drive__inline-form">
            <input
              v-model="form.pastedCallback"
              type="text"
              class="rp-input"
              placeholder="粘贴浏览器跳转后的完整 http://127.0.0.1:... 地址"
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

      <!-- 备选方式 D：手机号 + 短信验证码 -->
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

      <!-- 备选方式 E：账号密码直登 -->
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
        <button
          type="button"
          class="rp-btn rp-btn--primary add-drive__primary-cta"
          :disabled="busy"
          @click="submitPasswordLogin"
        >
          立即登录并挂载
        </button>
      </div>

      <!-- 开发者模式专属方式 F：仅当 设置 -> 开发者模式 启用时才渲染 -->
      <div v-else-if="activeMethod === 'manual_token' && isDevMode" class="add-drive__panel add-drive__panel--left">
        <p class="rp-hint">仅开发者模式可用：导入结构化网盘凭据对象并立即加密落盘。</p>
        <textarea
          v-model="form.rawDevPayload"
          rows="4"
          class="rp-input add-drive__textarea"
          placeholder='{"refresh_token": "..."}'
          aria-label="开发者凭据参数"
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

      <!-- 底部单行小字：备选登录通道切换 -->
      <div
        v-if="visibleFallbackMethods.length > 0 || activeMethod !== selectedProvider.primary_method"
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
  color: var(--color-label-secondary);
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
  color: var(--color-accent);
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
  color: var(--color-accent);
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
  color: var(--color-label-tertiary);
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
  color: var(--color-accent);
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
  color: var(--color-red);
  font-size: var(--text-subheadline);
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

.add-drive__hero-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 3.5rem;
  height: 3.5rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
}

.add-drive__qr-box {
  width: 11.5rem;
  height: 11.5rem;
  padding: var(--space-2);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-base);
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
  color: var(--color-label-secondary);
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

.add-drive__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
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
  color: var(--color-label-secondary);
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
  color: var(--color-green);
}

.add-drive__hint--err {
  color: var(--color-red);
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
  color: var(--color-accent);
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
</style>
