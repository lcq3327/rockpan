<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, ref, watch, type Component } from 'vue'
import {
  Bot,
  ChevronLeft,
  ChevronRight,
  Code2,
  Download,
  ExternalLink,
  Globe,
  Info,
  Palette,
  RefreshCw,
  ShieldCheck,
  Stethoscope,
  Trash2,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  APP_RELEASE_VERSION,
  formatByteSize,
  formatTimestampSec,
  type DriveEntityDTO,
  type MediaBufferProfile,
  type PerfTuningDTO,
  type PerfTuningUpdatePayload,
  type PreflightResponse,
  type ProbesSummaryResponse,
  type SelfUpdateStateDTO,
  type StagedUpdateDTO,
  type UpdateCheckResultDTO,
  type UpdateSettingsDTO,
  type VaultStatusResponse
} from '../api/client'
import { p5Api, type MediaPrefsDTO } from '../api/p5'
import { triggerHaptic } from '../utils/haptics'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSwitch from '../components/RpSwitch.vue'
import type SettingsLanPanelType from '../components/settings/SettingsLanPanel.vue'

const TrashCenterSheet = defineAsyncComponent(() => import('../components/TrashCenterSheet.vue'))

const SettingsDiagnosticsPanel = defineAsyncComponent(
  () => import('../components/settings/SettingsDiagnosticsPanel.vue')
)
const SettingsExternalPanel = defineAsyncComponent(
  () => import('../components/settings/SettingsExternalPanel.vue')
)
const SettingsLanPanel = defineAsyncComponent(
  () => import('../components/settings/SettingsLanPanel.vue')
)
const SettingsMcpPanel = defineAsyncComponent(
  () => import('../components/settings/SettingsMcpPanel.vue')
)
const SettingsNetworkPanel = defineAsyncComponent(
  () => import('../components/settings/SettingsNetworkPanel.vue')
)
const SettingsSecurityPanel = defineAsyncComponent(
  () => import('../components/settings/SettingsSecurityPanel.vue')
)
const MobileOfflinePanel = defineAsyncComponent(
  () => import('../components/MobileOfflinePanel.vue')
)
const ConsoleSharesPanel = defineAsyncComponent(
  () => import('../components/ConsoleSharesPanel.vue')
)

export type ThemeMode = 'system' | 'light' | 'dark'
export type DensityMode = 'comfortable' | 'compact'
export type SettingsGroupKey =
  | 'general'
  | 'security'
  | 'network'
  | 'lan'
  | 'mcp'
  | 'external'
  | 'diagnostics'
  | 'advanced'

interface SettingsGroupSpec {
  key: SettingsGroupKey
  label: string
  desc: string
  icon: Component
}

const SETTINGS_GROUPS: SettingsGroupSpec[] = [
  { key: 'general', label: '外观与通用', desc: '主题色阶、托盘常驻与开源许可', icon: Palette },
  { key: 'security', label: '安全与保险箱', desc: '主密码双因子与云端防误删护栏', icon: ShieldCheck },
  { key: 'network', label: '网络与代理', desc: '全局代理与按网盘路由策略', icon: Globe },
  { key: 'lan', label: '跨端与局域网', desc: '私网共享、设备配对、离线缓存、相册备份与无头外链', icon: Wifi },
  { key: 'mcp', label: 'AI / MCP 接入', desc: 'Streamable HTTP、stdio 桥接与 Agent 安全护栏', icon: Bot },
  { key: 'external', label: '下载与播放', desc: '下载路径、限速、Aria2 / Motrix 与外部播放器', icon: Download },
  { key: 'diagnostics', label: '系统体检与诊断', desc: '挂载自检、探针巡检与诊断包', icon: Stethoscope },
  { key: 'advanced', label: '高级（开发者）', desc: '开发者模式与原始调试凭据入口', icon: Code2 }
]

const props = withDefaults(
  defineProps<{
    theme: ThemeMode
    gatewayAddr: string
    vaultStatus?: VaultStatusResponse | null
    preflight?: PreflightResponse | null
    preflightLoading?: boolean
    probeSummary?: ProbesSummaryResponse | null
    probeRunning?: boolean
    desktopBridgeReady?: boolean
    minimizeToTray?: boolean
    autoStart?: boolean
    alwaysOnTop?: boolean
    explorerContextMenu?: boolean
    density?: DensityMode
    developerMode?: boolean
    initialGroup?: SettingsGroupKey
    initialGroupTick?: number
    appVersion?: string
    appCommit?: string
    layoutMode?: 'desktop' | 'tablet' | 'phone'
  }>(),
  {
    layoutMode: 'desktop',
    density: 'comfortable'
  }
)

const emit = defineEmits<{
  'update:theme': [mode: ThemeMode]
  'update:density': [mode: DensityMode]
  'update:developerMode': [enabled: boolean]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  vaultChanged: [status: VaultStatusResponse]
  toggleMinimizeToTray: []
  toggleAutoStart: []
  toggleAlwaysOnTop: []
  toggleExplorerContextMenu: []
  openDataDir: []
  refreshPreflight: []
  runProbes: []
  perfTuningChanged: [tuning: PerfTuningDTO]
}>()

type MobileSettingsSection = SettingsGroupKey | 'about'

const activeGroup = ref<SettingsGroupKey>(props.initialGroup ?? 'general')
const mobileSubpage = ref<MobileSettingsSection | null>(null)
const mobileRootScrolled = ref(false)
const lanPanelRef = ref<InstanceType<typeof SettingsLanPanelType> | null>(null)
const pendingPairURI = ref('')

const mobileSubpageTitle = computed(() => {
  if (mobileSubpage.value === 'about') return '关于 RockPan'
  return SETTINGS_GROUPS.find((g) => g.key === mobileSubpage.value)?.label || '设置'
})

const mobileThemeSummary = computed(() => {
  if (props.theme === 'light') return '浅色'
  if (props.theme === 'dark') return '暗色'
  return '跟随系统'
})

const mobileSecuritySummary = computed(() =>
  props.vaultStatus?.has_master_password ? '主密码已启用' : '未设主密码'
)

const mobileDiagSummary = computed(() =>
  props.probeSummary?.alert_count ? `${props.probeSummary.alert_count} 项预警` : '状态正常'
)

function openMobileSection(section: MobileSettingsSection) {
  triggerHaptic('light')
  if (section !== 'about') {
    activeGroup.value = section
  }
  mobileSubpage.value = section
}

function closeMobileSection() {
  triggerHaptic('light')
  mobileSubpage.value = null
}

function handleMobileRootScroll(ev: Event) {
  const el = ev.target as HTMLElement | null
  mobileRootScrolled.value = (el?.scrollTop ?? 0) > 32
}

function handleSettingsAndroidBack(ev: Event) {
  if (trashSheetOpen.value) {
    trashSheetOpen.value = false
    ev.preventDefault()
    return
  }
  if (props.layoutMode === 'phone' && mobileSubpage.value !== null) {
    mobileSubpage.value = null
    triggerHaptic('light')
    ev.preventDefault()
  }
}

watch(
  () => props.layoutMode,
  (mode) => {
    if (mode !== 'phone') {
      mobileSubpage.value = null
    }
  }
)

const updateInfo = ref<UpdateSettingsDTO | null>(null)
const updateResult = ref<UpdateCheckResultDTO | null>(null)
const updateLoading = ref(false)
const updateChecking = ref(false)
const updateSavingConfig = ref(false)
const showUpdateConfig = ref(false)
const draftReleaseURL = ref('')
const draftUseProxy = ref(false)
const stagedUpdate = ref<StagedUpdateDTO | null>(null)
const selfUpdateTask = ref<SelfUpdateStateDTO | null>(null)
const selfUpdateStarting = ref(false)
const selfUpdateApplying = ref(false)
let selfUpdatePollTimer: number | null = null

const canTriggerSelfUpdate = computed(() => {
  if (!updateInfo.value?.self_update_supported) return false
  if (stagedUpdate.value?.verified) return true
  return Boolean(updateResult.value?.can_self_update && updateResult.value?.asset_url)
})

const selfUpdateProgressPercent = computed(() => {
  const t = selfUpdateTask.value
  if (!t || !t.total_bytes || t.total_bytes <= 0) return 0
  return Math.min(100, Math.round((t.downloaded_bytes / t.total_bytes) * 100))
})

function stopSelfUpdatePoll() {
  if (selfUpdatePollTimer !== null) {
    window.clearInterval(selfUpdatePollTimer)
    selfUpdatePollTimer = null
  }
}

async function pollSelfUpdateStatusOnce() {
  try {
    const res = await api.getSelfUpdateStatus()
    selfUpdateTask.value = res.update_task
    stagedUpdate.value = res.staged_update ?? null
    const st = res.update_task?.status
    if (st === 'ready') {
      stopSelfUpdatePoll()
      emit('notify', 'success', res.update_task?.message || '更新包已校验完成，可点击「立即重启并应用更新」')
    } else if (st === 'error') {
      stopSelfUpdatePoll()
      emit('notify', 'error', res.update_task?.error || res.update_task?.message || '下载或校验更新包失败')
    } else if (st === 'idle') {
      stopSelfUpdatePoll()
    }
  } catch {
    // 忽略瞬时轮询错误，下一周期重试
  }
}

function startSelfUpdatePoll() {
  stopSelfUpdatePoll()
  selfUpdatePollTimer = window.setInterval(() => {
    void pollSelfUpdateStatusOnce()
  }, 600)
}

async function handleDownloadSelfUpdate() {
  if (selfUpdateStarting.value) return
  selfUpdateStarting.value = true
  try {
    const task = await api.downloadSelfUpdate({
      target_version: updateResult.value?.latest_version,
      asset_name: updateResult.value?.asset_name,
      asset_url: updateResult.value?.asset_url,
      asset_sha256: updateResult.value?.asset_sha256,
      checksums_url: updateResult.value?.checksums_url,
      use_proxy: draftUseProxy.value
    })
    selfUpdateTask.value = task
    stagedUpdate.value = null
    startSelfUpdatePoll()
    emit('notify', 'info', task.message || '已开始下载更新包并自动校验 SHA-256')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '启动更新下载失败')
  } finally {
    selfUpdateStarting.value = false
  }
}

async function handleApplySelfUpdate() {
  if (selfUpdateApplying.value) return
  selfUpdateApplying.value = true
  try {
    const res = await api.applySelfUpdate()
    selfUpdateTask.value = {
      status: 'applying',
      target_version: res.target_version,
      downloaded_bytes: selfUpdateTask.value?.downloaded_bytes ?? 0,
      total_bytes: selfUpdateTask.value?.total_bytes ?? 0,
      message: res.message
    }
    emit('notify', 'success', res.message || '即将退出并替换新版本重启')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '应用更新失败')
    selfUpdateApplying.value = false
  }
}

watch(
  [() => lanPanelRef.value, pendingPairURI],
  ([panel, uri]) => {
    if (!panel || !uri) return
    pendingPairURI.value = ''
    void panel.importPairURI(uri)
  },
  { flush: 'post' }
)

const effectiveUpdateStatus = computed(
  () => updateResult.value?.status || updateInfo.value?.last_status || ''
)

const effectiveReleaseURL = computed(() => {
  const raw = updateResult.value?.release_url || updateInfo.value?.last_release_url || ''
  const trimmed = raw.trim()
  if (trimmed.startsWith('https://') || trimmed.startsWith('http://')) {
    return trimmed
  }
  return ''
})

const updateStatusHeadline = computed(() => {
  const st = effectiveUpdateStatus.value
  const latest = updateResult.value?.latest_version || updateInfo.value?.last_latest_version || ''
  if (st === 'update_available') {
    return latest ? `发现新版本 ${latest}` : '发现可用更新'
  }
  if (st === 'up_to_date') {
    return '当前已是最新版本'
  }
  if (st === 'unreachable_private') {
    return '默认官方仓库不可达或为私有库'
  }
  if (st === 'error') {
    return '检查更新失败'
  }
  return '手动版本更新检测（默认关闭后台联网）'
})

const updateStatusSubtitle = computed(() => {
  const backendVer = (updateInfo.value?.current_version || '').trim()
  const ver =
    backendVer && backendVer !== 'dev'
      ? backendVer
      : props.appVersion || APP_RELEASE_VERSION
  const checkedAt = updateResult.value?.checked_at || updateInfo.value?.last_checked_at || 0
  const msg = updateResult.value?.message || updateInfo.value?.last_message || ''
  const parts = [`当前版本：${ver}`]
  if (checkedAt > 0) {
    parts.push(`上次检查：${formatTimestampSec(checkedAt)}`)
  } else {
    parts.push('尚未执行手动检查')
  }
  if (msg) {
    parts.push(msg)
  }
  return parts.join(' · ')
})

async function loadUpdateSettings() {
  updateLoading.value = true
  try {
    const info = await api.getUpdateSettings()
    updateInfo.value = info
    draftReleaseURL.value = info.release_api_url || ''
    draftUseProxy.value = Boolean(info.use_proxy)
    stagedUpdate.value = info.staged_update ?? null
    selfUpdateTask.value = info.update_task ?? null
    if (info.update_task?.status === 'downloading' || info.update_task?.status === 'verifying') {
      startSelfUpdatePoll()
    }
  } catch {
    // 非阻断，界面仍可手动点击检查
  } finally {
    updateLoading.value = false
  }
}

async function handleCheckUpdate() {
  updateChecking.value = true
  try {
    const res = await api.checkForUpdates({
      release_api_url: draftReleaseURL.value.trim(),
      use_proxy: draftUseProxy.value
    })
    updateResult.value = res
    if (updateInfo.value) {
      updateInfo.value = {
        ...updateInfo.value,
        current_version: res.current_version || updateInfo.value.current_version,
        effective_url: res.effective_url || updateInfo.value.effective_url,
        last_checked_at: res.checked_at,
        last_status: res.status,
        last_latest_version: res.latest_version,
        last_release_url: res.release_url,
        last_message: res.message
      }
    }
    if (res.status === 'update_available') {
      emit('notify', 'success', res.message || `发现新版本 ${res.latest_version || ''}`)
    } else if (res.status === 'up_to_date') {
      emit('notify', 'info', res.message || '当前已是最新版本')
    } else if (res.status === 'unreachable_private') {
      showUpdateConfig.value = true
      emit('notify', 'info', res.message || '默认更新源不可达，可在「更新源配置」中指定公网镜像或开启代理')
    } else {
      emit('notify', 'error', res.message || '检查更新失败')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '检查更新请求失败')
  } finally {
    updateChecking.value = false
  }
}

async function handleSaveUpdateConfig() {
  updateSavingConfig.value = true
  try {
    const saved = await api.saveUpdateConfig({
      release_api_url: draftReleaseURL.value.trim(),
      use_proxy: draftUseProxy.value
    })
    updateInfo.value = saved
    draftReleaseURL.value = saved.release_api_url || ''
    draftUseProxy.value = Boolean(saved.use_proxy)
    emit('notify', 'success', '已保存更新源与代理路由配置')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存更新源配置失败')
  } finally {
    updateSavingConfig.value = false
  }
}

watch(
  [() => props.initialGroup, () => props.initialGroupTick],
  ([nextGroup, tick]) => {
    if (nextGroup) {
      activeGroup.value = nextGroup
      if (props.layoutMode === 'phone' && typeof tick === 'number' && tick > 0) {
        mobileSubpage.value = nextGroup
      }
    }
  }
)

const localDevMode = ref(Boolean(props.developerMode))
const devModeBusy = ref(false)
const trashSheetOpen = ref(false)
const drivesList = ref<DriveEntityDTO[]>([])
const mediaPrefs = ref<MediaPrefsDTO>({
  playback_rate: 1,
  auto_play_next: true,
  subtitle_lang: 'zh',
  volume: 1
})
const mediaPrefsSaving = ref(false)
const perfTuning = ref<PerfTuningDTO | null>(null)
const perfSaving = ref(false)
const perfClearing = ref(false)

async function loadMediaPrefsAndDrives() {
  const [mpRes, drvRes, perfRes] = await Promise.all([
    p5Api.getMediaPrefs().catch(() => null),
    api.listDrives().catch(() => null),
    api.getPerfTuning().catch(() => null)
  ])
  if (mpRes) {
    mediaPrefs.value = {
      playback_rate: Number(mpRes.playback_rate ?? 1),
      auto_play_next: Boolean(mpRes.auto_play_next ?? true),
      subtitle_lang: String(mpRes.subtitle_lang ?? 'zh'),
      volume: Number(mpRes.volume ?? 1)
    }
  }
  if (drvRes && Array.isArray(drvRes.drives)) {
    drivesList.value = drvRes.drives
  }
  if (perfRes) {
    perfTuning.value = perfRes
    emit('perfTuningChanged', perfRes)
  }
}

async function applyPerfPatch(patch: PerfTuningUpdatePayload, okMsg: string) {
  if (perfSaving.value) return
  perfSaving.value = true
  try {
    const saved = await api.updatePerfTuning(patch)
    perfTuning.value = saved
    emit('perfTuningChanged', saved)
    emit('notify', 'success', okMsg)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新缓存与播放加速设置失败')
  } finally {
    perfSaving.value = false
  }
}

async function handleClearPerfCache() {
  if (perfClearing.value) return
  perfClearing.value = true
  try {
    const res = await api.clearPerfCache()
    const fresh = await api.getPerfTuning().catch(() => null)
    if (fresh) {
      perfTuning.value = fresh
      emit('perfTuningChanged', fresh)
    }
    emit('notify', 'success', `已释放 ${formatByteSize(res.cleared_bytes)} 内存分块与 HLS 缓存`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '释放内存缓存失败')
  } finally {
    perfClearing.value = false
  }
}

async function handleSaveMediaPrefs() {
  if (mediaPrefsSaving.value) return
  mediaPrefsSaving.value = true
  try {
    const saved = await p5Api.saveMediaPrefs(mediaPrefs.value)
    mediaPrefs.value = saved
    emit('notify', 'success', '已保存媒体播放默认偏好设置')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存媒体播放偏好失败')
  } finally {
    mediaPrefsSaving.value = false
  }
}

watch(
  () => props.developerMode,
  (val) => {
    if (typeof val === 'boolean') {
      localDevMode.value = val
    }
  }
)

async function loadDeveloperMode() {
  if (typeof props.developerMode === 'boolean') {
    localDevMode.value = props.developerMode
    return
  }
  try {
    const res = await api.getDeveloperMode()
    localDevMode.value = Boolean(res.enabled)
  } catch {
    // 默认关闭
  }
}

async function handleToggleDeveloperMode(nextVal: boolean) {
  if (devModeBusy.value) return
  devModeBusy.value = true
  try {
    const res = await api.setDeveloperMode(nextVal)
    localDevMode.value = Boolean(res.enabled)
    emit('update:developerMode', localDevMode.value)
    if (localDevMode.value) {
      emit('notify', 'info', '已开启开发者模式，「添加网盘」现已允许使用手动填入 Token / JSON 入口')
    } else {
      emit('notify', 'info', '已恢复消费级简洁模式，已隐藏手动填入 Token 调试入口')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '切换开发者模式失败')
  } finally {
    devModeBusy.value = false
  }
}

onMounted(async () => {
  window.addEventListener('rockpan:back', handleSettingsAndroidBack)
  void loadUpdateSettings()
  void loadMediaPrefsAndDrives()
  await loadDeveloperMode()
  const params = new URLSearchParams(window.location.search)
  const incomingPair = params.get('pair_uri')
  if (incomingPair) {
    pendingPairURI.value = incomingPair
    activeGroup.value = 'lan'
    if (props.layoutMode === 'phone') {
      mobileSubpage.value = 'lan'
    }
  }
})

onUnmounted(() => {
  stopSelfUpdatePoll()
  window.removeEventListener('rockpan:back', handleSettingsAndroidBack)
})
</script>

<template>
  <div :class="layoutMode === 'phone' ? 'rp-set-ios' : 'rp-view'">
    <!-- 手机端一级设置分组首页 -->
    <template v-if="layoutMode === 'phone' && mobileSubpage === null">
      <header
        class="rp-set-ios__nav"
        :class="{ 'rp-set-ios__nav--scrolled': mobileRootScrolled }"
      >
        <div class="rp-set-ios__nav-left" aria-hidden="true" />
        <span class="rp-set-ios__nav-title">设置</span>
        <div class="rp-set-ios__nav-right" aria-hidden="true" />
      </header>

      <div class="rp-set-ios__scroll" @scroll.passive="handleMobileRootScroll">
        <h1 class="rp-set-ios__large-title">设置</h1>

        <section class="rp-set-ios__section" aria-label="核心配置">
          <div class="rp-set-ios__section-label">核心配置</div>
          <div class="rp-set-ios__card">
            <button
              id="settings-mobile-row-general"
              type="button"
              class="rp-set-ios__row"
              @click="openMobileSection('general')"
            >
              <span class="rp-set-ios__badge rp-set-ios__badge--blue" aria-hidden="true">
                <Palette :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-set-ios__row-label">外观与通用</span>
              <span class="rp-set-ios__row-val">{{ mobileThemeSummary }}</span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-set-ios__chev" aria-hidden="true" />
            </button>
            <button
              id="settings-mobile-row-security"
              type="button"
              class="rp-set-ios__row"
              @click="openMobileSection('security')"
            >
              <span class="rp-set-ios__badge rp-set-ios__badge--green" aria-hidden="true">
                <ShieldCheck :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-set-ios__row-label">安全与保险箱</span>
              <span class="rp-set-ios__row-val">{{ mobileSecuritySummary }}</span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-set-ios__chev" aria-hidden="true" />
            </button>
            <button
              id="settings-mobile-row-network"
              type="button"
              class="rp-set-ios__row rp-set-ios__row--last"
              @click="openMobileSection('network')"
            >
              <span class="rp-set-ios__badge rp-set-ios__badge--indigo" aria-hidden="true">
                <Globe :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-set-ios__row-label">网络与代理</span>
              <span class="rp-set-ios__row-val">全局与路由</span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-set-ios__chev" aria-hidden="true" />
            </button>
          </div>
        </section>

        <section class="rp-set-ios__section" aria-label="互联与工具">
          <div class="rp-set-ios__section-label">互联与工具</div>
          <div class="rp-set-ios__card">
            <button
              id="settings-mobile-row-lan"
              type="button"
              class="rp-set-ios__row"
              @click="openMobileSection('lan')"
            >
              <span class="rp-set-ios__badge rp-set-ios__badge--blue" aria-hidden="true">
                <Wifi :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-set-ios__row-label">跨端与局域网</span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-set-ios__chev" aria-hidden="true" />
            </button>
            <button
              id="settings-mobile-row-mcp"
              type="button"
              class="rp-set-ios__row"
              @click="openMobileSection('mcp')"
            >
              <span class="rp-set-ios__badge rp-set-ios__badge--indigo" aria-hidden="true">
                <Bot :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-set-ios__row-label">AI / MCP 接入</span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-set-ios__chev" aria-hidden="true" />
            </button>
            <button
              id="settings-mobile-row-external"
              type="button"
              class="rp-set-ios__row"
              @click="openMobileSection('external')"
            >
              <span class="rp-set-ios__badge rp-set-ios__badge--orange" aria-hidden="true">
                <Download :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-set-ios__row-label">下载与播放</span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-set-ios__chev" aria-hidden="true" />
            </button>
            <button
              id="settings-mobile-row-diagnostics"
              type="button"
              class="rp-set-ios__row"
              @click="openMobileSection('diagnostics')"
            >
              <span class="rp-set-ios__badge rp-set-ios__badge--red" aria-hidden="true">
                <Stethoscope :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-set-ios__row-label">系统体检与诊断</span>
              <span class="rp-set-ios__row-val">{{ mobileDiagSummary }}</span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-set-ios__chev" aria-hidden="true" />
            </button>
            <button
              id="settings-mobile-row-advanced"
              type="button"
              class="rp-set-ios__row rp-set-ios__row--last"
              @click="openMobileSection('advanced')"
            >
              <span class="rp-set-ios__badge rp-set-ios__badge--gray" aria-hidden="true">
                <Code2 :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-set-ios__row-label">高级选项</span>
              <span class="rp-set-ios__row-val">{{ localDevMode ? '开发者已开' : '标准模式' }}</span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-set-ios__chev" aria-hidden="true" />
            </button>
          </div>
        </section>

        <section class="rp-set-ios__section" aria-label="关于">
          <div class="rp-set-ios__section-label">关于</div>
          <div class="rp-set-ios__card">
            <button
              id="settings-mobile-row-about"
              type="button"
              class="rp-set-ios__row rp-set-ios__row--last"
              @click="openMobileSection('about')"
            >
              <span class="rp-set-ios__badge rp-set-ios__badge--gray" aria-hidden="true">
                <Info :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-set-ios__row-label">关于 RockPan</span>
              <span class="rp-set-ios__row-val rp-tabular">{{ appVersion || APP_RELEASE_VERSION }}</span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-set-ios__chev" aria-hidden="true" />
            </button>
          </div>
        </section>

        <p class="rp-set-ios__footer rp-tabular">
          RockPan {{ appVersion || APP_RELEASE_VERSION }}
        </p>
      </div>
    </template>

    <!-- 桌面/平板双栏视图 与 手机端二级推入详情页 -->
    <template v-else>
      <header v-if="layoutMode === 'phone'" class="rp-set-ios__nav rp-set-ios__nav--scrolled">
        <button type="button" class="rp-set-ios__back" @click="closeMobileSection">
          <ChevronLeft :size="20" :stroke-width="2.2" aria-hidden="true" />
          <span>设置</span>
        </button>
        <span class="rp-set-ios__nav-title rp-set-ios__nav-title--visible">
          {{ mobileSubpageTitle }}
        </span>
        <div class="rp-set-ios__nav-right" aria-hidden="true" />
      </header>

      <header v-else class="rp-view__header">
        <div>
          <h1 class="rp-view__title">系统设置与安全</h1>
          <p class="rp-view__subtitle">
            分组管理外观主题、保险箱安全护栏、网络与代理路由、局域网协同、外部下载播放、系统体检及开发者模式
          </p>
        </div>
      </header>

      <div :class="layoutMode === 'phone' ? 'rp-set-ios__detail-scroll' : 'rp-settings-layout'">
        <!-- 左侧分组导航（仅桌面/平板渲染，保持原有选择器不变） -->
        <nav
          v-if="layoutMode !== 'phone'"
          class="rp-settings-nav"
          role="tablist"
          aria-label="设置分组导航"
        >
          <button
            v-for="g in SETTINGS_GROUPS"
            :id="`settings-tab-${g.key}`"
            :key="g.key"
            type="button"
            role="tab"
            class="rp-settings-tab"
            :class="{ 'rp-settings-tab--active': activeGroup === g.key }"
            :aria-selected="activeGroup === g.key"
            :aria-controls="activeGroup === g.key ? 'settings-active-panel' : undefined"
            @click="activeGroup = g.key"
          >
            <component :is="g.icon" :size="17" :stroke-width="1.6" class="rp-settings-tab__icon" />
            <span class="rp-settings-tab__text">
              <span class="rp-settings-tab__label">{{ g.label }}</span>
              <span class="rp-settings-tab__desc">{{ g.desc }}</span>
            </span>
          </button>
        </nav>

        <!-- 当前分组内容面板 -->
        <div
          id="settings-active-panel"
          :class="layoutMode === 'phone' ? 'rp-set-ios__detail-body' : 'rp-settings-panel'"
          :role="layoutMode !== 'phone' ? 'tabpanel' : undefined"
          :aria-labelledby="layoutMode !== 'phone' ? `settings-tab-${activeGroup}` : undefined"
        >
          <!-- 手机端二级独立「关于 RockPan」页（版本信息 + 版本更新检测） -->
          <template v-if="layoutMode === 'phone' && mobileSubpage === 'about'">
            <RpInsetList title="关于与开源合规">
              <RpRow
                :title="`RockPan 统一网盘挂载客户端 · ${appVersion || APP_RELEASE_VERSION}`"
                :subtitle="
                  appCommit && appCommit !== 'unknown'
                    ? `构建提交：${appCommit} · 许可证：GNU AGPL-3.0 · 底层驱动基于 OpenList v4.2.10 公开派生分支`
                    : '许可证：GNU AGPL-3.0 · 底层驱动基于 OpenList v4.2.10 公开派生分支'
                "
              >
                <template #trailing>
                  <span class="rp-settings-ver-pill rp-tabular" aria-label="当前版本">
                    {{ appVersion || APP_RELEASE_VERSION }}
                  </span>
                </template>
              </RpRow>
            </RpInsetList>

            <RpInsetList
              title="版本更新检测"
              footer="仅在主动点击「检查更新」时发起一次只读版本号比对，不在后台静默联网。"
            >
              <RpRow
                :title="updateChecking ? '正在检查远程版本…' : updateStatusHeadline"
                :subtitle="updateStatusSubtitle"
                :status-dot="
                  effectiveUpdateStatus === 'update_available' || effectiveUpdateStatus === 'up_to_date'
                    ? 'ok'
                    : effectiveUpdateStatus === 'unreachable_private'
                      ? 'degraded'
                      : effectiveUpdateStatus === 'error'
                        ? 'error'
                        : 'idle'
                "
              >
                <template #icon>
                  <RefreshCw :size="18" :stroke-width="1.6" />
                </template>
                <template #trailing>
                  <div class="rp-update-actions">
                    <button
                      type="button"
                      class="rp-btn rp-btn--secondary rp-btn--sm"
                      :aria-expanded="showUpdateConfig"
                      @click="showUpdateConfig = !showUpdateConfig"
                    >
                      {{ showUpdateConfig ? '收起配置' : '更新源配置' }}
                    </button>
                    <button
                      type="button"
                      class="rp-btn rp-btn--primary rp-btn--sm"
                      :disabled="updateChecking"
                      @click="handleCheckUpdate"
                    >
                      {{ updateChecking ? '检查中…' : '检查更新' }}
                    </button>
                  </div>
                </template>
              </RpRow>

              <div
                v-if="updateResult"
                class="rp-update-banner"
                :class="`rp-update-banner--${updateResult.status}`"
                :role="updateResult.status === 'error' ? 'alert' : 'status'"
              >
                <div class="rp-update-banner__head">
                  <strong>{{ updateStatusHeadline }}</strong>
                  <a
                    v-if="effectiveReleaseURL"
                    :href="effectiveReleaseURL"
                    target="_blank"
                    rel="noopener noreferrer"
                    class="rp-btn rp-btn--secondary rp-btn--sm"
                  >
                    <ExternalLink :size="14" :stroke-width="1.6" />
                    <span>打开发布页</span>
                  </a>
                </div>
                <p class="rp-update-banner__msg">{{ updateResult.message }}</p>
                <p v-if="updateResult.release_notes" class="rp-update-banner__notes">
                  {{ updateResult.release_notes }}
                </p>
              </div>

              <div v-if="showUpdateConfig" class="rp-update-config">
                <div class="rp-update-field">
                  <label class="rp-update-label" for="rp-update-release-url-mobile">
                    自定义更新源 URL（HTTPS / Releases API 或 latest.json）
                  </label>
                  <input
                    id="rp-update-release-url-mobile"
                    v-model="draftReleaseURL"
                    type="url"
                    class="rp-input"
                    placeholder="留空使用默认官方 GitHub Releases，或填写自建 HTTPS latest.json"
                  />
                </div>
                <div class="rp-update-proxy-row">
                  <span class="rp-update-label">检查更新时经由当前全局代理通道访问</span>
                  <RpSwitch
                    v-model="draftUseProxy"
                    label="检查更新时启用全局代理路由"
                  />
                </div>
                <div class="rp-update-config__btns">
                  <button
                    type="button"
                    class="rp-btn rp-btn--primary rp-btn--sm"
                    :disabled="updateSavingConfig"
                    @click="handleSaveUpdateConfig"
                  >
                    {{ updateSavingConfig ? '保存中…' : '保存配置' }}
                  </button>
                  <button
                    type="button"
                    class="rp-btn rp-btn--secondary rp-btn--sm"
                    :disabled="updateSavingConfig"
                    @click="draftReleaseURL = ''; draftUseProxy = false"
                  >
                    恢复默认源
                  </button>
                </div>
              </div>
            </RpInsetList>
          </template>

          <template v-else-if="activeGroup === 'general'">
          <RpInsetList title="外观显示与窗口行为">
            <RpRow title="界面主题模式" subtitle="遵循原生级语义浅色与暗色对比色阶，200ms 平滑过渡">
              <template #trailing>
                <select
                  class="rp-select rp-theme-select"
                  aria-label="选择界面主题模式"
                  :value="theme"
                  @change="emit('update:theme', ($event.target as HTMLSelectElement).value as ThemeMode)"
                >
                  <option value="system">跟随系统（自动）</option>
                  <option value="light">始终浅色</option>
                  <option value="dark">始终暗色</option>
                </select>
              </template>
            </RpRow>

            <RpRow
              v-if="layoutMode !== 'phone'"
              title="界面信息密度"
              subtitle="紧凑模式可收紧桌面列表行高、侧栏与卡片间距，同屏展示更多条目"
            >
              <template #trailing>
                <select
                  class="rp-select rp-theme-select"
                  aria-label="选择界面信息密度"
                  :value="density"
                  @change="emit('update:density', ($event.target as HTMLSelectElement).value as DensityMode)"
                >
                  <option value="comfortable">标准舒适（默认）</option>
                  <option value="compact">紧凑高密度</option>
                </select>
              </template>
            </RpRow>

            <RpRow
              v-if="desktopBridgeReady"
              title="点击关闭按钮时收进系统托盘"
              subtitle="开启后关闭主窗口将最小化到右下角托盘继续维持盘符挂载与断点传输"
              :status-dot="minimizeToTray ? 'ok' : 'idle'"
            >
              <template #trailing>
                <RpSwitch
                  :model-value="Boolean(minimizeToTray)"
                  label="切换关闭按钮最小化到系统托盘"
                  @update:model-value="emit('toggleMinimizeToTray')"
                />
              </template>
            </RpRow>

            <RpRow
              v-if="desktopBridgeReady"
              title="主窗口始终置顶"
              subtitle="保持主窗口悬浮在其余应用最前，便于边对照文件边操作（快捷键 Alt+T）"
              :status-dot="alwaysOnTop ? 'ok' : 'idle'"
            >
              <template #trailing>
                <RpSwitch
                  :model-value="Boolean(alwaysOnTop)"
                  label="切换主窗口始终置顶"
                  @update:model-value="emit('toggleAlwaysOnTop')"
                />
              </template>
            </RpRow>

            <RpRow
              v-if="desktopBridgeReady"
              title="Windows 资源管理器右键「使用 RockPan 上传」"
              subtitle="仅写入当前用户注册表（HKCU），无需管理员权限即可右键极速上传文件或文件夹"
              :status-dot="explorerContextMenu ? 'ok' : 'idle'"
            >
              <template #trailing>
                <RpSwitch
                  :model-value="Boolean(explorerContextMenu)"
                  label="切换资源管理器右键上传菜单"
                  @update:model-value="emit('toggleExplorerContextMenu')"
                />
              </template>
            </RpRow>

            <RpRow
              v-if="desktopBridgeReady"
              title="开机自动启动并静默驻留托盘"
              subtitle="登录 Windows 后在后台自动启动并恢复已设为自动挂载的网盘盘符"
              :status-dot="autoStart ? 'ok' : 'idle'"
            >
              <template #trailing>
                <RpSwitch
                  :model-value="Boolean(autoStart)"
                  label="切换开机自动启动"
                  @update:model-value="emit('toggleAutoStart')"
                />
              </template>
            </RpRow>

            <RpRow
              v-if="desktopBridgeReady"
              title="本地数据目录"
              subtitle="查看本机加密数据库、WebView2 用户数据与日志所在文件夹"
            >
              <template #trailing>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  @click="emit('openDataDir')"
                >
                  打开目录
                </button>
              </template>
            </RpRow>
          </RpInsetList>

          <RpInsetList v-if="layoutMode === 'phone'" title="版本与许可">
            <button
              type="button"
              class="rp-set-ios__row rp-set-ios__row--last"
              @click="openMobileSection('about')"
            >
              <span class="rp-set-ios__badge rp-set-ios__badge--gray" aria-hidden="true">
                <Info :size="16" :stroke-width="1.9" />
              </span>
              <span class="rp-set-ios__row-label">关于 RockPan 与版本更新</span>
              <span class="rp-set-ios__row-val rp-tabular">{{ appVersion || APP_RELEASE_VERSION }}</span>
              <ChevronRight :size="17" :stroke-width="2" class="rp-set-ios__chev" aria-hidden="true" />
            </button>
          </RpInsetList>

          <template v-else>
          <RpInsetList
            title="版本更新检测"
            footer="仅在主动点击「检查更新」时发起一次只读版本号比对，不在后台静默联网。"
          >
            <RpRow
              :title="updateChecking ? '正在检查远程版本…' : updateStatusHeadline"
              :subtitle="updateStatusSubtitle"
              :status-dot="
                effectiveUpdateStatus === 'update_available' || effectiveUpdateStatus === 'up_to_date'
                  ? 'ok'
                  : effectiveUpdateStatus === 'unreachable_private'
                    ? 'degraded'
                    : effectiveUpdateStatus === 'error'
                      ? 'error'
                      : 'idle'
              "
            >
              <template #icon>
                <RefreshCw :size="18" :stroke-width="1.6" />
              </template>
              <template #trailing>
                <div class="rp-update-actions">
                  <button
                    type="button"
                    class="rp-btn rp-btn--secondary rp-btn--sm"
                    :aria-expanded="showUpdateConfig"
                    @click="showUpdateConfig = !showUpdateConfig"
                  >
                    {{ showUpdateConfig ? '收起配置' : '更新源配置' }}
                  </button>
                  <button
                    type="button"
                    class="rp-btn rp-btn--primary rp-btn--sm"
                    :disabled="updateChecking"
                    @click="handleCheckUpdate"
                  >
                    {{ updateChecking ? '检查中…' : '检查更新' }}
                  </button>
                </div>
              </template>
            </RpRow>

            <div
              v-if="updateResult"
              class="rp-update-banner"
              :class="`rp-update-banner--${updateResult.status}`"
              :role="updateResult.status === 'error' ? 'alert' : 'status'"
            >
              <div class="rp-update-banner__head">
                <strong>{{ updateStatusHeadline }}</strong>
                <div class="rp-update-actions">
                  <button
                    v-if="canTriggerSelfUpdate && selfUpdateTask?.status !== 'ready' && selfUpdateTask?.status !== 'applying'"
                    type="button"
                    class="rp-btn rp-btn--primary rp-btn--sm"
                    :disabled="selfUpdateStarting || selfUpdateTask?.status === 'downloading' || selfUpdateTask?.status === 'verifying'"
                    @click="handleDownloadSelfUpdate"
                  >
                    {{
                      selfUpdateTask?.status === 'downloading' || selfUpdateTask?.status === 'verifying'
                        ? '准备更新中…'
                        : '下载并校验更新包'
                    }}
                  </button>
                  <button
                    v-if="stagedUpdate?.verified"
                    type="button"
                    class="rp-btn rp-btn--primary rp-btn--sm"
                    :disabled="selfUpdateApplying || selfUpdateTask?.status === 'applying'"
                    @click="handleApplySelfUpdate"
                  >
                    {{ selfUpdateTask?.status === 'applying' ? '正在重启升级…' : '立即重启并应用更新' }}
                  </button>
                  <a
                    v-if="effectiveReleaseURL"
                    :href="effectiveReleaseURL"
                    target="_blank"
                    rel="noopener noreferrer"
                    class="rp-btn rp-btn--secondary rp-btn--sm"
                  >
                    <ExternalLink :size="14" :stroke-width="1.6" />
                    <span>打开发布页</span>
                  </a>
                </div>
              </div>
              <p class="rp-update-banner__msg">{{ updateResult.message }}</p>
              <p v-if="updateResult.release_notes" class="rp-update-banner__notes">
                {{ updateResult.release_notes }}
              </p>

              <div
                v-if="selfUpdateTask && selfUpdateTask.status !== 'idle'"
                class="rp-update-self"
                :role="selfUpdateTask.status === 'error' ? 'alert' : 'status'"
              >
                <div class="rp-update-self__row">
                  <span class="rp-update-self__status">{{ selfUpdateTask.message || selfUpdateTask.error }}</span>
                  <span
                    v-if="selfUpdateTask.status === 'downloading' && selfUpdateTask.downloaded_bytes > 0"
                    class="rp-tabular rp-update-self__bytes"
                  >
                    {{ formatByteSize(selfUpdateTask.downloaded_bytes) }}
                    <template v-if="selfUpdateTask.total_bytes > 0">
                      / {{ formatByteSize(selfUpdateTask.total_bytes) }} ({{ selfUpdateProgressPercent }}%)
                    </template>
                  </span>
                </div>
                <div
                  v-if="selfUpdateTask.status === 'downloading' || selfUpdateTask.status === 'verifying'"
                  class="rp-update-progress"
                  aria-hidden="true"
                >
                  <div
                    class="rp-update-progress__fill"
                    :style="{ width: selfUpdateTask.status === 'verifying' ? '100%' : `${Math.max(6, selfUpdateProgressPercent)}%` }"
                  />
                </div>
                <p v-if="stagedUpdate?.verified" class="rp-update-self__note rp-tabular">
                  SHA-256 已校验（{{ stagedUpdate.exe_sha256.slice(0, 12) }}…）；重启时将自动卸载已挂载盘符、替换可执行文件并重新启动，异常时自动回滚旧版。
                </p>
              </div>
            </div>

            <div v-if="showUpdateConfig" class="rp-update-config">
              <div class="rp-update-field">
                <label class="rp-update-label" for="rp-update-release-url">
                  自定义更新源 URL（HTTPS / Releases API 或 latest.json）
                </label>
                <input
                  id="rp-update-release-url"
                  v-model="draftReleaseURL"
                  type="url"
                  class="rp-input"
                  placeholder="留空使用默认官方 GitHub Releases，或填写自建 HTTPS latest.json"
                />
              </div>
              <div class="rp-update-proxy-row">
                <span class="rp-update-label">检查更新时经由当前全局代理通道访问</span>
                <RpSwitch
                  v-model="draftUseProxy"
                  label="检查更新时启用全局代理路由"
                />
              </div>
              <div class="rp-update-config__btns">
                <button
                  type="button"
                  class="rp-btn rp-btn--primary rp-btn--sm"
                  :disabled="updateSavingConfig"
                  @click="handleSaveUpdateConfig"
                >
                  {{ updateSavingConfig ? '保存中…' : '保存配置' }}
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  :disabled="updateSavingConfig"
                  @click="draftReleaseURL = ''; draftUseProxy = false"
                >
                  恢复默认源
                </button>
              </div>
            </div>
          </RpInsetList>

          <RpInsetList title="关于与开源合规">
            <RpRow
              :title="`RockPan 统一网盘挂载客户端 · ${appVersion || APP_RELEASE_VERSION} (Windows / Linux / Android)`"
              :subtitle="
                appCommit && appCommit !== 'unknown'
                  ? `构建提交：${appCommit} · 许可证：GNU AGPL-3.0 · 底层驱动基于 OpenList v4.2.10 公开派生分支`
                  : '许可证：GNU AGPL-3.0 · 底层驱动基于 OpenList v4.2.10 公开派生分支'
              "
            >
              <template #trailing>
                <span class="rp-settings-ver-pill rp-tabular" aria-label="当前版本">
                  {{ appVersion || APP_RELEASE_VERSION }}
                </span>
              </template>
            </RpRow>
          </RpInsetList>
          </template>
        </template>

        <template v-else-if="activeGroup === 'security'">
          <SettingsSecurityPanel
            :vault-status="vaultStatus"
            :gateway-addr="gatewayAddr"
            @vault-changed="emit('vaultChanged', $event)"
            @notify="(t, m) => emit('notify', t, m)"
          />

          <RpInsetList
            title="双轨防误删回收站"
            footer="加密区回收站条目元数据经本机 Vault 零明文加密存储，彻底清空仍受云端删除保护开关约束。"
          >
            <RpRow
              title="云端软删除与原生回收站管理"
              subtitle="按网盘查看并一键还原或彻底清理双轨回收站项目"
            >
              <template #icon>
                <Trash2 :size="18" :stroke-width="1.6" />
              </template>
              <template #trailing>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  @click="trashSheetOpen = true"
                >
                  打开回收站管理
                </button>
              </template>
            </RpRow>
          </RpInsetList>
        </template>

        <SettingsNetworkPanel
          v-else-if="activeGroup === 'network'"
          @notify="(t, m) => emit('notify', t, m)"
        />

        <div v-else-if="activeGroup === 'lan'" class="rp-settings-stack">
          <SettingsLanPanel
            ref="lanPanelRef"
            :gateway-addr="gatewayAddr"
            :drives="drivesList"
            @synced="emit('refreshPreflight')"
            @notify="(t, m) => emit('notify', t, m)"
          />
          <MobileOfflinePanel
            :drives="drivesList"
            @notify="(t, m) => emit('notify', t, m)"
          />
          <ConsoleSharesPanel
            :drives="drivesList"
            @notify="(t, m) => emit('notify', t, m)"
          />
        </div>

        <SettingsMcpPanel
          v-else-if="activeGroup === 'mcp'"
          :drives="drivesList"
          @notify="(t, m) => emit('notify', t, m)"
        />

        <template v-else-if="activeGroup === 'external'">
          <SettingsExternalPanel @notify="(t, m) => emit('notify', t, m)" />

          <RpInsetList
            title="内置媒体播放默认偏好"
            footer="应用于剧集连播、音视频内置播放器与默认字幕轨道匹配。"
          >
            <RpRow title="默认播放倍速" subtitle="内置音视频播放器初始播放速率">
              <template #trailing>
                <select
                  id="media-pref-rate"
                  v-model.number="mediaPrefs.playback_rate"
                  class="rp-select rp-media-select"
                  aria-label="默认播放倍速"
                >
                  <option :value="0.5">0.5x</option>
                  <option :value="0.75">0.75x</option>
                  <option :value="1">1.0x（正常）</option>
                  <option :value="1.25">1.25x</option>
                  <option :value="1.5">1.5x</option>
                  <option :value="2">2.0x</option>
                  <option :value="3">3.0x</option>
                </select>
              </template>
            </RpRow>

            <RpRow title="自动连播下一集" subtitle="当前视频或音频播放完毕后自动连续播放同目录下一项">
              <template #trailing>
                <RpSwitch
                  v-model="mediaPrefs.auto_play_next"
                  label="切换自动连播下一集"
                />
              </template>
            </RpRow>

            <RpRow title="默认字幕偏好" subtitle="优先匹配同名或语言后缀的外挂 .srt / .vtt 字幕">
              <template #trailing>
                <select
                  id="media-pref-sub"
                  v-model="mediaPrefs.subtitle_lang"
                  class="rp-select rp-media-select"
                  aria-label="默认字幕偏好"
                >
                  <option value="zh">简体中文 (zh)</option>
                  <option value="en">英文 (en)</option>
                  <option value="ja">日文 (ja)</option>
                  <option value="">关闭默认加载</option>
                </select>
              </template>
            </RpRow>

            <RpRow title="默认播放音量" subtitle="桌面端与移动端内置播放器初始音量比例">
              <template #trailing>
                <select
                  id="media-pref-vol"
                  v-model.number="mediaPrefs.volume"
                  class="rp-select rp-media-select"
                  aria-label="默认播放音量"
                >
                  <option :value="1">100%</option>
                  <option :value="0.8">80%</option>
                  <option :value="0.5">50%</option>
                  <option :value="0.2">20%</option>
                  <option :value="0">静音 (0%)</option>
                </select>
              </template>
            </RpRow>

            <div class="rp-media-prefs__footer">
              <button
                type="button"
                class="rp-btn rp-btn--primary rp-btn--sm"
                :disabled="mediaPrefsSaving"
                @click="handleSaveMediaPrefs"
              >
                {{ mediaPrefsSaving ? '保存中…' : '保存播放偏好' }}
              </button>
            </div>
          </RpInsetList>

          <RpInsetList
            v-if="perfTuning"
            title="缓存与媒体播放加速"
            footer="动态调整本机 VFS 分块读缓存、HLS 下一片预取与内置播放器缓冲上限，无需重启即可生效。"
          >
            <RpRow
              title="缓存与播放缓冲预设"
              subtitle="按本机内存与画质需求一键联动 VFS 读缓存、HLS 分片缓存与播放器缓冲长度"
            >
              <template #trailing>
                <select
                  id="perf-buffer-preset"
                  class="rp-select rp-media-select"
                  aria-label="选择缓存与媒体播放缓冲档位"
                  :value="perfTuning.media_buffer_profile"
                  :disabled="perfSaving"
                  @change="
                    applyPerfPatch(
                      { preset: ($event.target as HTMLSelectElement).value as MediaBufferProfile },
                      '已切换缓存与媒体播放缓冲预设'
                    )
                  "
                >
                  <option value="low_mem">低内存省流 (32 MB)</option>
                  <option value="balanced">均衡推荐 (64 MB)</option>
                  <option value="cinema">4K 影院高缓冲 (192 MB)</option>
                </select>
              </template>
            </RpRow>

            <RpRow
              title="VFS 分块读缓存上限"
              subtitle="服务盘符挂载与本机流代理的跨句柄共享 LRU 内存上限"
            >
              <template #trailing>
                <select
                  id="perf-read-cache-mb"
                  class="rp-select rp-media-select"
                  aria-label="选择 VFS 分块读缓存上限"
                  :value="perfTuning.read_cache_max_mb"
                  :disabled="perfSaving"
                  @change="
                    applyPerfPatch(
                      { read_cache_max_mb: Number(($event.target as HTMLSelectElement).value) },
                      '已更新 VFS 分块读缓存上限'
                    )
                  "
                >
                  <option :value="32">32 MB</option>
                  <option :value="64">64 MB</option>
                  <option :value="128">128 MB</option>
                  <option :value="256">256 MB</option>
                  <option :value="512">512 MB</option>
                </select>
              </template>
            </RpRow>

            <RpRow
              title="顺序预读深度"
              subtitle="连续播放或大文件读取时提前异步预取的后续分块数量（每块 2 MiB）"
            >
              <template #trailing>
                <select
                  id="perf-prefetch-ahead"
                  class="rp-select rp-media-select"
                  aria-label="选择顺序预读分块深度"
                  :value="perfTuning.read_cache_prefetch_ahead"
                  :disabled="perfSaving"
                  @change="
                    applyPerfPatch(
                      { read_cache_prefetch_ahead: Number(($event.target as HTMLSelectElement).value) },
                      '已更新顺序预读深度'
                    )
                  "
                >
                  <option :value="1">1 块（2 MiB）</option>
                  <option :value="2">2 块（4 MiB）</option>
                  <option :value="3">3 块（6 MiB）</option>
                  <option :value="4">4 块（8 MiB）</option>
                  <option :value="6">6 块（12 MiB）</option>
                </select>
              </template>
            </RpRow>

            <RpRow
              title="实时缓存占用与命中率"
              :subtitle="`VFS 分块：${formatByteSize(perfTuning.read_cache_stats.used_bytes)} / ${formatByteSize(perfTuning.read_cache_stats.max_bytes)}（命中率 ${(perfTuning.read_cache_stats.hit_rate * 100).toFixed(1)}%） · HLS 分片：${formatByteSize(perfTuning.hls_cache_stats.used_bytes)} / ${formatByteSize(perfTuning.hls_cache_stats.max_bytes)}（命中率 ${(perfTuning.hls_cache_stats.hit_rate * 100).toFixed(1)}%）`"
            >
              <template #trailing>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary rp-btn--sm"
                  :disabled="perfClearing"
                  @click="handleClearPerfCache"
                >
                  {{ perfClearing ? '清理中…' : '释放内存缓存' }}
                </button>
              </template>
            </RpRow>
          </RpInsetList>
        </template>

        <SettingsDiagnosticsPanel
          v-else-if="activeGroup === 'diagnostics'"
          :preflight="preflight"
          :preflight-loading="preflightLoading"
          :probe-summary="probeSummary"
          :probe-running="probeRunning"
          :app-version="appVersion"
          :app-commit="appCommit"
          @refresh-preflight="emit('refreshPreflight')"
          @run-probes="emit('runProbes')"
          @notify="(t, m) => emit('notify', t, m)"
        />

        <template v-else>
          <RpInsetList
            title="开发者模式（高阶调试开关）"
            footer="日常使用保持关闭即可，通过官方网页直登、扫码或内嵌网页自动抓取会话完成连接。"
          >
            <RpRow
              title="启用开发者模式"
              :subtitle="
                localDevMode
                  ? '已开启：在「添加网盘」窗口中显示“手动填 Token / Cookie / Raw JSON”兜底入口'
                  : '默认关闭：隐藏手动抓取 Cookie、Refresh Token 与原始 JSON 调试表单'
              "
              :status-dot="localDevMode ? 'degraded' : 'idle'"
            >
              <template #icon>
                <Code2 :size="18" :stroke-width="1.6" />
              </template>
              <template #trailing>
                <RpSwitch
                  :model-value="localDevMode"
                  :disabled="devModeBusy"
                  label="切换高级开发者模式开关"
                  @update:model-value="handleToggleDeveloperMode"
                />
              </template>
            </RpRow>
          </RpInsetList>
        </template>
      </div>
    </div>
    </template>

    <TrashCenterSheet
      v-if="trashSheetOpen"
      :open="trashSheetOpen"
      :drives="drivesList"
      @close="trashSheetOpen = false"
      @notify="(t, m) => emit('notify', t, m)"
    />
  </div>
</template>

<style scoped>
.rp-view__header {
  margin-bottom: var(--space-4);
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

.rp-settings-layout {
  display: grid;
  grid-template-columns: 14rem minmax(0, 1fr);
  gap: var(--space-6);
  align-items: start;
}

.rp-settings-nav {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-2);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  box-shadow: var(--shadow-card);
  position: sticky;
  top: 0;
}

.rp-settings-tab {
  display: flex;
  align-items: flex-start;
  gap: var(--space-3);
  width: 100%;
  min-height: 2.75rem;
  padding: var(--space-2) var(--space-3);
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-secondary);
  text-align: left;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-settings-tab:hover {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-settings-tab--active {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-settings-tab__icon {
  flex-shrink: 0;
  margin-top: 0.125rem;
}

.rp-settings-tab__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.rp-settings-tab__label {
  font-size: var(--text-subheadline);
  font-weight: 600;
}

.rp-settings-tab__desc {
  margin-top: 0.125rem;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-settings-tab--active .rp-settings-tab__desc {
  color: var(--color-accent-text);
}

.rp-settings-panel {
  min-width: 0;
}

.rp-settings-stack {
  display: flex;
  flex-direction: column;
  gap: var(--space-5);
  min-width: 0;
}

@media (max-width: 859px) {
  .rp-settings-layout {
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-4);
  }

  .rp-settings-nav {
    position: static;
    flex-direction: row;
    overflow-x: auto;
    max-width: 100%;
    min-width: 0;
    gap: var(--space-2);
  }

  .rp-settings-tab {
    width: auto;
    flex-shrink: 0;
    align-items: center;
  }

  .rp-settings-tab__desc {
    display: none;
  }
}

.rp-theme-select,
.rp-media-select {
  width: 11rem;
  max-width: 100%;
}

.rp-media-prefs__footer {
  padding: var(--space-3) var(--space-4);
  display: flex;
  justify-content: flex-end;
  border-top: 1px solid var(--color-separator);
}

.rp-settings-ver-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.4;
  white-space: nowrap;
}

.rp-update-actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-wrap: wrap;
}

.rp-update-actions .rp-btn--primary:hover:not(:disabled),
.rp-update-config__btns .rp-btn--primary:hover:not(:disabled) {
  background-color: var(--color-accent);
  box-shadow: var(--shadow-card);
}

.rp-update-banner {
  margin: 0 var(--space-4) var(--space-3);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator-strong);
  border-left: 3px solid var(--color-accent);
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-update-banner--update_available,
.rp-update-banner--up_to_date {
  border-left-color: var(--color-green);
}

.rp-update-banner--unreachable_private {
  border-left-color: var(--color-orange);
}

.rp-update-banner--error {
  border-left-color: var(--color-red);
}

.rp-update-banner__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  flex-wrap: wrap;
  color: var(--color-label-primary);
  font-size: var(--text-subheadline);
}

.rp-update-banner__msg {
  margin: 0;
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
}

.rp-update-banner__notes {
  margin: var(--space-1) 0 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  white-space: pre-line;
}

.rp-update-self {
  margin-top: var(--space-2);
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-separator);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-update-self__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  flex-wrap: wrap;
  font-size: var(--text-caption);
  color: var(--color-label-primary);
}

.rp-update-self__bytes {
  color: var(--color-label-secondary);
}

.rp-update-self__note {
  margin: 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-update-progress {
  width: 100%;
  height: 0.375rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-fill-tertiary);
  overflow: hidden;
}

.rp-update-progress__fill {
  height: 100%;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  transition: width var(--dur-fast) var(--ease-sheet);
}

.rp-update-config {
  margin: 0 var(--space-4) var(--space-4);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-update-field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-update-label {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-update-proxy-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-update-config__btns {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-set-ios {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
  background-color: var(--color-bg-secondary);
}

.rp-set-ios__nav {
  display: grid;
  grid-template-columns: 5.5rem 1fr 5.5rem;
  align-items: center;
  min-height: calc(2.75rem + var(--safe-top));
  padding: var(--safe-top) max(var(--space-2), var(--safe-right)) 0
    max(var(--space-1), var(--safe-left));
  background-color: transparent;
  border-bottom: 1px solid transparent;
  flex-shrink: 0;
  transition: background-color var(--dur-normal) var(--ease-sheet),
    border-color var(--dur-normal) var(--ease-sheet);
}

.rp-set-ios__nav--scrolled {
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  -webkit-backdrop-filter: blur(20px) saturate(180%);
  border-bottom-color: var(--color-separator);
}

.rp-set-ios__nav-title {
  text-align: center;
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
  opacity: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  transition: opacity var(--dur-fast) var(--ease-press);
}

.rp-set-ios__nav--scrolled .rp-set-ios__nav-title,
.rp-set-ios__nav-title--visible {
  opacity: 1;
}

.rp-set-ios__back {
  justify-self: start;
  min-height: 2.75rem;
  display: inline-flex;
  align-items: center;
  gap: 0.0625rem;
  padding: 0 var(--space-2) 0 var(--space-1);
  border: none;
  background: transparent;
  color: var(--color-accent-text);
  font-family: inherit;
  font-size: var(--text-callout);
  font-weight: 500;
  cursor: pointer;
}

.rp-set-ios__back:active {
  background-color: var(--color-bg-hover);
}

.rp-set-ios__scroll,
.rp-set-ios__detail-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  -webkit-overflow-scrolling: touch;
  padding: 0 max(var(--space-4), var(--safe-right)) var(--space-8)
    max(var(--space-4), var(--safe-left));
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-set-ios__detail-scroll {
  padding-top: var(--space-3);
}

.rp-set-ios__detail-body {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-set-ios__large-title {
  margin: 0;
  padding: var(--space-1) 0 0;
  font-size: var(--text-large-title);
  font-weight: 700;
  line-height: 1.15;
  letter-spacing: -0.02em;
  color: var(--color-label-primary);
}

.rp-set-ios__section {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-set-ios__section-label {
  padding: 0 var(--space-3);
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-group);
}

.rp-set-ios__card {
  border-radius: var(--radius-lg);
  background-color: var(--color-bg-tertiary);
  overflow: hidden;
  border: 1px solid var(--color-separator);
}

.rp-set-ios__row {
  position: relative;
  width: 100%;
  min-height: 3.25rem;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-2) var(--space-3) var(--space-2) var(--space-4);
  border: none;
  background: transparent;
  text-align: left;
  cursor: pointer;
}

.rp-set-ios__row::after {
  content: '';
  position: absolute;
  left: 3.5rem;
  right: 0;
  bottom: 0;
  height: 1px;
  background-color: var(--color-separator);
  pointer-events: none;
}

.rp-set-ios__row--last::after {
  display: none;
}

.rp-set-ios__row:active {
  background-color: var(--color-bg-hover);
}

.rp-set-ios__row:focus-visible {
  outline: 2px solid var(--color-focus);
  outline-offset: -2px;
}

.rp-set-ios__badge {
  width: 1.75rem;
  height: 1.75rem;
  border-radius: var(--radius-xs);
  color: var(--color-accent-contrast);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
}

.rp-set-ios__badge--blue {
  background-color: var(--color-badge-blue);
}

.rp-set-ios__badge--green {
  background-color: var(--color-badge-green);
}

.rp-set-ios__badge--orange {
  background-color: var(--color-badge-orange);
}

.rp-set-ios__badge--red {
  background-color: var(--color-badge-red);
}

.rp-set-ios__badge--indigo {
  background-color: var(--color-badge-indigo);
}

.rp-set-ios__badge--gray {
  background-color: var(--color-badge-gray);
}

.rp-set-ios__row-label {
  flex: 1;
  min-width: 0;
  font-size: var(--text-callout);
  font-weight: 500;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-set-ios__row-val {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  white-space: nowrap;
  flex-shrink: 0;
}

.rp-set-ios__chev {
  color: var(--color-label-tertiary);
  flex-shrink: 0;
}

.rp-set-ios__footer {
  margin: 0;
  padding: var(--space-1) var(--space-2) var(--space-4);
  text-align: center;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

@media (max-width: 767px) {
  .rp-theme-select,
  .rp-media-select {
    width: auto;
    min-width: 8.5rem;
    max-width: 100%;
  }

  .rp-set-ios__detail-body :deep(.rp-row) {
    flex-wrap: wrap;
  }

  .rp-set-ios__detail-body :deep(.rp-row__trailing) {
    margin-left: auto;
    flex-wrap: wrap;
    max-width: 100%;
  }

  .rp-update-actions {
    width: 100%;
    justify-content: flex-end;
  }
}

@media (prefers-reduced-transparency: reduce) {
  .rp-set-ios__nav--scrolled {
    background-color: var(--color-material-solid);
    backdrop-filter: none;
    -webkit-backdrop-filter: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .rp-set-ios__nav,
  .rp-set-ios__nav-title {
    transition: none;
  }
}
</style>
