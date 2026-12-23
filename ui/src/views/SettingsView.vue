<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref, watch, type Component } from 'vue'
import {
  Code2,
  Download,
  ExternalLink,
  Globe,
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
  formatTimestampSec,
  type DriveEntityDTO,
  type PreflightResponse,
  type ProbesSummaryResponse,
  type UpdateCheckResultDTO,
  type UpdateSettingsDTO,
  type VaultStatusResponse
} from '../api/client'
import { p5Api, type MediaPrefsDTO } from '../api/p5'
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
export type SettingsGroupKey =
  | 'general'
  | 'security'
  | 'network'
  | 'lan'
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
  { key: 'external', label: '下载与播放', desc: '下载路径、限速、Aria2 / Motrix 与外部播放器', icon: Download },
  { key: 'diagnostics', label: '系统体检与诊断', desc: '挂载自检、探针巡检与诊断包', icon: Stethoscope },
  { key: 'advanced', label: '高级（开发者）', desc: '开发者模式与原始调试凭据入口', icon: Code2 }
]

const props = defineProps<{
  theme: ThemeMode
  gatewayAddr: string
  vaultStatus?: VaultStatusResponse | null
  preflight?: PreflightResponse | null
  preflightLoading?: boolean
  probeSummary?: ProbesSummaryResponse | null
  probeRunning?: boolean
  desktopBridgeReady?: boolean
  minimizeToTray?: boolean
  developerMode?: boolean
  initialGroup?: SettingsGroupKey
  initialGroupTick?: number
  appVersion?: string
  appCommit?: string
}>()

const emit = defineEmits<{
  'update:theme': [mode: ThemeMode]
  'update:developerMode': [enabled: boolean]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  vaultChanged: [status: VaultStatusResponse]
  toggleMinimizeToTray: []
  refreshPreflight: []
  runProbes: []
}>()

const activeGroup = ref<SettingsGroupKey>(props.initialGroup ?? 'general')
const lanPanelRef = ref<InstanceType<typeof SettingsLanPanelType> | null>(null)
const pendingPairURI = ref('')

const updateInfo = ref<UpdateSettingsDTO | null>(null)
const updateResult = ref<UpdateCheckResultDTO | null>(null)
const updateLoading = ref(false)
const updateChecking = ref(false)
const updateSavingConfig = ref(false)
const showUpdateConfig = ref(false)
const draftReleaseURL = ref('')
const draftUseProxy = ref(false)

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
  ([nextGroup]) => {
    if (nextGroup) {
      activeGroup.value = nextGroup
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

async function loadMediaPrefsAndDrives() {
  const [mpRes, drvRes] = await Promise.all([
    p5Api.getMediaPrefs().catch(() => null),
    api.listDrives().catch(() => null)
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
  void loadUpdateSettings()
  void loadMediaPrefsAndDrives()
  await loadDeveloperMode()
  const params = new URLSearchParams(window.location.search)
  const incomingPair = params.get('pair_uri')
  if (incomingPair) {
    pendingPairURI.value = incomingPair
    activeGroup.value = 'lan'
  }
})
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">系统设置与安全</h1>
        <p class="rp-view__subtitle">
          分组管理外观主题、保险箱安全护栏、网络与代理路由、局域网协同、外部下载播放、系统体检及开发者模式
        </p>
      </div>
    </header>

    <div class="rp-settings-layout">
      <!-- 左侧分组导航（桌面双栏，窄屏自动折叠为横向分组条） -->
      <nav class="rp-settings-nav" role="tablist" aria-label="设置分组导航">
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

      <!-- 右侧当前分组内容面板 -->
      <div
        id="settings-active-panel"
        class="rp-settings-panel"
        role="tabpanel"
        :aria-labelledby="`settings-tab-${activeGroup}`"
      >
        <template v-if="activeGroup === 'general'">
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
</style>
