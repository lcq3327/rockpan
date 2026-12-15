<script setup lang="ts">
import { nextTick, onMounted, ref, watch, type Component } from 'vue'
import {
  Code2,
  Download,
  Globe,
  Palette,
  ShieldCheck,
  Stethoscope,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  type PreflightResponse,
  type ProbesSummaryResponse,
  type VaultStatusResponse
} from '../api/client'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSwitch from '../components/RpSwitch.vue'
import SettingsDiagnosticsPanel from '../components/settings/SettingsDiagnosticsPanel.vue'
import SettingsExternalPanel from '../components/settings/SettingsExternalPanel.vue'
import SettingsLanPanel from '../components/settings/SettingsLanPanel.vue'
import SettingsNetworkPanel from '../components/settings/SettingsNetworkPanel.vue'
import SettingsSecurityPanel from '../components/settings/SettingsSecurityPanel.vue'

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
  { key: 'lan', label: '跨端与局域网', desc: '私网共享开关与设备扫码配对', icon: Wifi },
  { key: 'external', label: '下载与播放', desc: 'Aria2 / Motrix 与外部播放器', icon: Download },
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
const lanPanelRef = ref<InstanceType<typeof SettingsLanPanel> | null>(null)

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
  await loadDeveloperMode()
  const params = new URLSearchParams(window.location.search)
  const incomingPair = params.get('pair_uri')
  if (incomingPair) {
    activeGroup.value = 'lan'
    await nextTick()
    await lanPanelRef.value?.importPairURI(incomingPair)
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

          <RpInsetList title="关于与开源合规">
            <RpRow
              :title="`RockPan 统一网盘挂载客户端 · ${appVersion || 'v2.3.1'} (Windows / Linux / Android)`"
              :subtitle="
                appCommit && appCommit !== 'unknown'
                  ? `构建提交：${appCommit} · 许可证：GNU AGPL-3.0 · 底层驱动基于 OpenList v4.2.10 公开派生分支`
                  : '许可证：GNU AGPL-3.0 · 底层驱动基于 OpenList v4.2.10 公开派生分支'
              "
            >
              <template #trailing>
                <span class="rp-settings-ver-pill rp-tabular" aria-label="当前版本">
                  {{ appVersion || 'v2.3.1' }}
                </span>
              </template>
            </RpRow>
          </RpInsetList>
        </template>

        <SettingsSecurityPanel
          v-else-if="activeGroup === 'security'"
          :vault-status="vaultStatus"
          :gateway-addr="gatewayAddr"
          @vault-changed="emit('vaultChanged', $event)"
          @notify="(t, m) => emit('notify', t, m)"
        />

        <SettingsNetworkPanel
          v-else-if="activeGroup === 'network'"
          @notify="(t, m) => emit('notify', t, m)"
        />

        <SettingsLanPanel
          v-else-if="activeGroup === 'lan'"
          ref="lanPanelRef"
          :gateway-addr="gatewayAddr"
          @notify="(t, m) => emit('notify', t, m)"
        />

        <SettingsExternalPanel
          v-else-if="activeGroup === 'external'"
          @notify="(t, m) => emit('notify', t, m)"
        />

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

@media (max-width: 859px) {
  .rp-settings-layout {
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-4);
  }

  .rp-settings-nav {
    position: static;
    flex-direction: row;
    overflow-x: auto;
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

.rp-theme-select {
  width: 11rem;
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
</style>
