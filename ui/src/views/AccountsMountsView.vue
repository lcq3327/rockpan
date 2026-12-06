<script setup lang="ts">
import { computed, onUnmounted, reactive, ref } from 'vue'
import {
  ChevronDown,
  ChevronRight,
  FolderOpen,
  KeyRound,
  Plus,
  QrCode,
  RefreshCw,
  Wifi
} from 'lucide-vue-next'
import { api, type AccountItem, type MountItem, type ScanLoginStatus } from '../api/client'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSheet from '../components/RpSheet.vue'
import RpSwitch from '../components/RpSwitch.vue'

const props = defineProps<{
  accounts: AccountItem[]
  mounts: MountItem[]
  freeLetters: string[]
  loading: boolean
}>()

const emit = defineEmits<{
  reload: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

interface DriveCardSpec {
  driver: string
  shortName: string
  scanModeLabel: string
  desc: string
  scanTip: string
}

const driveCards: DriveCardSpec[] = [
  {
    driver: '189CloudPC',
    shortName: '天翼云盘',
    scanModeLabel: '页内直接扫码',
    desc: '免输密码 · 自动保存设备指纹与备驱动降级',
    scanTip: '打开手机「天翼云盘 App」右上角扫一扫即可完成绑定并挂载盘符'
  },
  {
    driver: '139Yun',
    shortName: '中国移动云盘',
    scanModeLabel: '弹窗扫码登录',
    desc: '官方网页扫码 · 302 直链流播',
    scanTip: '点击下方按钮弹出官方扫码窗口，手机「中国移动云盘 App」扫完即自动关窗挂盘'
  },
  {
    driver: 'WoPan',
    shortName: '中国联通云盘',
    scanModeLabel: '弹窗扫码登录',
    desc: '官方网页扫码 · 自动提取令牌续期',
    scanTip: '点击下方按钮弹出官方扫码窗口，手机「联通云盘 / 中国联通 App」扫完自动关窗挂盘'
  },
  {
    driver: 'BaiduNetdisk',
    shortName: '百度网盘',
    scanModeLabel: '扫码一键授权',
    desc: '硬锁官方下载接口 · 本机自动补齐 UA',
    scanTip: '在授权窗口中选择百度云盘并用手机「百度网盘 App」扫码，完成后自动导入令牌并挂盘'
  },
  {
    driver: 'GoogleDrive',
    shortName: '谷歌云盘',
    scanModeLabel: '代理一键授权',
    desc: '账号级独立代理 · 不干扰国内网盘直连',
    scanTip: '填入本机代理后一键打开授权窗口，登录授权完成后自动提取令牌并挂盘'
  }
]

const profileOptions = [
  { value: 'stream', name: '影视流播 (stream · 60s 缓存)' },
  { value: 'docs', name: '办公文档 (docs · 10min 强一致)' },
  { value: 'obsidian', name: '笔记同步 (obsidian · ETag 校验)' },
  { value: 'backup', name: '资料备份 (backup · 10min 缓存)' }
]

const showLoginSheet = ref(false)
const showSmsSheet = ref(false)
const showMountSheet = ref(false)
const showManualFallback = ref(false)
const busy = ref(false)
const proxyProbeText = ref('')

const scanState = ref<ScanLoginStatus | null>(null)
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
  yun139Type: 'personal',
  // 以下为折叠备选（手动填写 Token / 自建应用密钥）字段
  yun139Token: '',
  wopanAccess: '',
  wopanRefresh: '',
  c189User: '',
  c189Pass: '',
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

async function openQuickScan(driverName: string) {
  stopPolling()
  loginForm.driver = driverName
  loginForm.label = ''
  loginForm.letter = selectableLetters.value[0] || 'Z:'
  loginForm.profile = 'stream'
  loginForm.autoMount = true
  showManualFallback.value = false
  proxyProbeText.value = ''
  scanState.value = null
  showLoginSheet.value = true

  // 天翼云盘具备纯后端客户端扫码接口，打开面板立即自动生成二维码图片，无需二次点击
  if (driverName === '189CloudPC') {
    await triggerScanFlow('native_qr')
  }
}

async function triggerScanFlow(customMode?: 'native_qr' | 'webview_scan' | 'device_qr') {
  if (loginForm.driver === 'GoogleDrive') {
    if (!loginForm.proxy.trim()) {
      emit('notify', 'warn', '请先填写 Google Drive 使用的本机 HTTP/SOCKS5 代理地址')
      return
    }
    localStorage.setItem('rockpan_last_proxy', loginForm.proxy.trim())
  }
  stopPolling()
  busy.value = true
  try {
    const mode =
      customMode || (loginForm.driver === '189CloudPC' ? 'native_qr' : 'webview_scan')
    const st = await api.startScanLogin({
      driver: loginForm.driver,
      mode,
      label: loginForm.label.trim(),
      proxy: loginForm.driver === 'GoogleDrive' ? loginForm.proxy.trim() : '',
      use_online_api:
        (loginForm.driver === 'BaiduNetdisk' || loginForm.driver === 'GoogleDrive') &&
        mode === 'webview_scan'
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
    startStatusPolling(st.session_id)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '发起扫码登录失败')
  } finally {
    busy.value = false
  }
}

function startStatusPolling(sessionId: string) {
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
  busy.value = true
  try {
    const addition: Record<string, unknown> = {}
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
      case 'BaiduNetdisk':
      case 'GoogleDrive':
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
      driver: loginForm.driver,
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
    emit('notify', 'error', err instanceof Error ? err.message : '保存备选凭据失败')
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
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">一键扫码登录与盘符挂载</h1>
        <p class="rp-view__subtitle">
          点击任意网盘卡片即可手机扫码登录并自动挂载为 Windows 本地盘符，无需手工抓包填 Token
        </p>
      </div>
      <div v-if="accounts.length > 0" class="rp-view__actions">
        <button type="button" class="rp-btn rp-btn--secondary" @click="openCreateMount()">
          <Plus :size="16" :stroke-width="1.5" />
          <span>新增盘符映射</span>
        </button>
      </div>
    </header>

    <!-- 鸽子式五盘快捷扫码卡片网格 -->
    <section class="rp-drive-grid" aria-label="快速扫码添加网盘">
      <div v-for="card in driveCards" :key="card.driver" class="rp-drive-card">
        <div class="rp-drive-card__top">
          <span class="rp-drive-card__name">{{ card.shortName }}</span>
          <span class="rp-badge rp-badge--neutral">{{ card.scanModeLabel }}</span>
        </div>
        <p class="rp-drive-card__desc">{{ card.desc }}</p>
        <button
          type="button"
          class="rp-btn rp-btn--primary rp-drive-card__btn"
          @click="openQuickScan(card.driver)"
        >
          <QrCode :size="16" :stroke-width="1.5" />
          <span>扫码登录并挂盘</span>
        </button>
      </div>
    </section>

    <!-- 本地盘符挂载管理 -->
    <RpInsetList
      title="Windows 本地盘符挂载"
      :loading="loading && mounts.length === 0"
      :empty="mounts.length === 0"
      empty-text="尚未挂载盘符 — 点击上方任一网盘卡片扫码即可自动挂载到 Z: 等空闲盘符"
    >
      <RpRow
        v-for="m in mounts"
        :key="m.id"
        :title="`${m.letter}  ${m.account_label || m.driver}`"
        :subtitle="`场景档 ${m.profile} · VFS ${m.vfs_path}${m.read_only ? ' · 只读保护' : ''}${m.active ? ' · 已映射至资源管理器' : ' · 未挂载'}`"
        :status-dot="m.active ? 'ok' : 'idle'"
      >
        <template #trailing>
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
        </template>
      </RpRow>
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
        :subtitle="`${acc.primary_driver}${acc.backup_driver ? ' → 备 ' + acc.backup_driver : ''}${acc.proxy ? ' · 独立代理 ' + acc.proxy : ' · 本机直连'}${acc.status_msg ? ' · ' + acc.status_msg : ''}`"
        :status-dot="statusDotForAccount(acc.status)"
      >
        <template #trailing>
          <button
            v-if="acc.driver === '189CloudPC' || acc.driver === '139Yun'"
            type="button"
            class="rp-btn rp-btn--ghost"
            :aria-label="`为 ${acc.label} 补填短信验证码`"
            @click="openSmsPatch(acc)"
          >
            <KeyRound :size="15" :stroke-width="1.5" />
            <span>短信验证</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            @click="openQuickScan(acc.driver)"
          >
            <span>重新扫码</span>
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

    <!-- 核心扫码登录向导 Sheet（主推扫码，底部折叠手动备选） -->
    <RpSheet
      :open="showLoginSheet"
      :title="`扫码登录 — ${currentCardSpec.shortName}`"
      @close="closeLoginSheet"
    >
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

      <!-- 百度/谷歌免注册开发者账号知情开关 -->
      <div
        v-if="loginForm.driver === 'BaiduNetdisk' || loginForm.driver === 'GoogleDrive'"
        class="rp-consent-box"
      >
        <div class="rp-inline-toggle">
          <div>
            <div class="rp-label">使用 OpenList 官方公共授权通道（免申请开发者密钥）</div>
            <div class="rp-hint">
              开启后无需注册开放平台应用即可直接扫码/授权，后续令牌续期将经 api.oplist.org 完成
            </div>
          </div>
          <RpSwitch
            v-model="loginForm.agreePublicChannel"
            label="同意使用 OpenList 官方公共授权通道"
          />
        </div>
      </div>

      <!-- 主扫码交互区 -->
      <div class="rp-qr-stage">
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
                  ? '扫码窗口已打开，等待手机扫码确认...'
                  : `打开「${currentCardSpec.shortName}」扫码窗口`
              }}
            </span>
          </button>
          <p v-if="scanState?.message" class="rp-hint">{{ scanState.message }}</p>
        </template>
      </div>

      <!-- 扫码成功后一步到位自动挂载设置 -->
      <div class="rp-automount-bar">
        <div class="rp-inline-toggle">
          <div>
            <div class="rp-label">扫码成功后立即自动挂载为本地盘符</div>
            <div class="rp-hint">省去二次创建挂载步骤，扫完即可在资源管理器打开</div>
          </div>
          <RpSwitch v-model="loginForm.autoMount" label="扫码成功后自动挂载盘符" />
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
                {{ p.name }}
              </option>
            </select>
          </div>
        </div>
      </div>

      <!-- 折叠备选方案：手动填写 Token / 自建应用密钥 -->
      <div class="rp-fallback">
        <button
          type="button"
          class="rp-fallback__toggle"
          :aria-expanded="showManualFallback"
          @click="showManualFallback = !showManualFallback"
        >
          <ChevronDown v-if="showManualFallback" :size="16" :stroke-width="1.5" />
          <ChevronRight v-else :size="16" :stroke-width="1.5" />
          <span>手动填写 Token / 自建开发者密钥（备选方案）</span>
        </button>

        <div v-if="showManualFallback" class="rp-fallback__body">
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
              <label class="rp-label" for="fb-139-auth">Authorization 字段</label>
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

          <template v-else>
            <div>
              <label class="rp-label" for="fb-oa-rt">手动粘贴 Refresh Token</label>
              <input
                id="fb-oa-rt"
                v-model="loginForm.oauthRefresh"
                type="password"
                class="rp-input"
                placeholder="直接粘贴已获取的 refresh_token"
              />
            </div>
            <div>
              <label class="rp-label" for="fb-oa-cid">自建应用 Client ID（可选）</label>
              <input id="fb-oa-cid" v-model="loginForm.oauthClientId" class="rp-input" />
            </div>
            <div>
              <label class="rp-label" for="fb-oa-sec">自建应用 Client Secret（可选）</label>
              <input
                id="fb-oa-sec"
                v-model="loginForm.oauthClientSec"
                type="password"
                class="rp-input"
              />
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
              @click="triggerScanFlow('device_qr')"
            >
              <QrCode :size="16" :stroke-width="1.5" />
              <span>使用自建应用生成页内设备二维码</span>
            </button>
          </template>

          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handleManualFallbackSave"
          >
            保存手动填写的凭据
          </button>
        </div>
      </div>
    </RpSheet>

    <!-- 短信二次验证码补填 Sheet -->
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
      <div>
        <label class="rp-label" for="mnt-prof">使用场景档</label>
        <select id="mnt-prof" v-model="mountForm.profile" class="rp-select">
          <option v-for="p in profileOptions" :key="p.value" :value="p.value">{{ p.name }}</option>
        </select>
      </div>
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
  grid-template-columns: repeat(auto-fill, minmax(14.5rem, 1fr));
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

.rp-drive-card__btn {
  width: 100%;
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

.rp-fallback {
  border-top: 1px solid var(--color-separator);
  padding-top: var(--space-2);
}

.rp-fallback__toggle {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  min-height: 2.75rem;
  padding: 0 var(--space-1);
  border: none;
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-subheadline);
  font-weight: 600;
  cursor: pointer;
}

.rp-fallback__body {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding-top: var(--space-2);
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
</style>
