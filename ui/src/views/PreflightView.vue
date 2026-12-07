<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Check, Copy, ExternalLink, RefreshCw, Smartphone } from 'lucide-vue-next'
import {
  api,
  type PreflightItem,
  type PreflightResponse,
  type ROMGuideItem
} from '../api/client'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'

const props = defineProps<{
  report: PreflightResponse | null
  loading: boolean
}>()

const emit = defineEmits<{
  refresh: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const copiedKey = ref<string>('')
const romGuides = ref<ROMGuideItem[]>([])
const activeVendorKey = ref<string>('xiaomi')
const hasAndroidHost = computed(() => Boolean(window.RockPanAndroid))

const selectedGuide = computed(
  () => romGuides.value.find((g) => g.vendor_key === activeVendorKey.value) ?? romGuides.value[0]
)

const preflightSubtitle = computed(() => {
  if (props.report?.os === 'android') {
    return '检查 Android SAF 系统级存储入口、Keystore 硬件加密与国产机型后台保活策略'
  }
  if (props.report?.os === 'linux') {
    return '只读检查 Linux 原生 FUSE 挂载权限与无头网关隔离状态'
  }
  return '纯只读检查 Windows 盘符挂载环境，绝不静默提权修改系统注册表'
})

async function loadROMGuides() {
  try {
    let mfr = ''
    let brand = ''
    const rawDev = window.RockPanAndroid?.getDeviceInfo?.()
    if (rawDev) {
      const parsed = JSON.parse(rawDev) as { manufacturer?: string; brand?: string }
      mfr = parsed.manufacturer || ''
      brand = parsed.brand || ''
    }
    const res = await api.getROMGuides({ manufacturer: mfr, brand })
    romGuides.value = res.guides
    if (res.matched?.vendor_key) {
      activeVendorKey.value = res.matched.vendor_key
    }
  } catch {
    // 忽略加载失败，保留页面主流程可用
  }
}

function openAndroidKeepAliveSettings() {
  const g = selectedGuide.value
  if (!g || !window.RockPanAndroid?.openKeepAliveSettings) return
  window.RockPanAndroid.hapticTick?.()
  const ok = window.RockPanAndroid.openKeepAliveSettings(g.primary_intent, g.vendor_component)
  if (!ok) {
    emit('notify', 'info', '已打开系统应用设置页，请按下方分步指引调整省电策略')
  }
}

onMounted(() => {
  loadROMGuides()
})

const fixableScript = computed(() => {
  if (!props.report) return ''
  return props.report.items
    .filter((i) => (i.status === 'error' || i.status === 'warn') && i.fix_powershell)
    .map((i) => i.fix_powershell)
    .join('\n')
})

function mapDot(s: PreflightItem['status']): 'ok' | 'degraded' | 'error' | 'idle' {
  if (s === 'ok') return 'ok'
  if (s === 'warn') return 'degraded'
  if (s === 'error') return 'error'
  return 'idle'
}

async function copyText(key: string, text: string) {
  try {
    await navigator.clipboard.writeText(text)
    copiedKey.value = key
    emit('notify', 'success', '修复命令已复制到剪贴板，请在管理员 PowerShell 中粘贴运行')
    setTimeout(() => {
      if (copiedKey.value === key) copiedKey.value = ''
    }, 2000)
  } catch {
    emit('notify', 'warn', '当前环境剪贴板受限，请手动选中复制命令')
  }
}
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">概览与环境体检</h1>
        <p class="rp-view__subtitle">
          {{ preflightSubtitle }}
        </p>
      </div>
      <div class="rp-view__actions">
        <button
          v-if="fixableScript"
          type="button"
          class="rp-btn rp-btn--secondary"
          @click="copyText('all', fixableScript)"
        >
          <Copy :size="16" :stroke-width="1.5" />
          <span>一键复制全部修复脚本</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="loading"
          @click="emit('refresh')"
        >
          <RefreshCw :size="16" :stroke-width="1.5" />
          <span>重新体检</span>
        </button>
      </div>
    </header>

    <RpInsetList title="运行摘要" :loading="loading && !report">
      <template v-if="report">
        <RpRow
          title="本机鉴权网关"
          :subtitle="`监听于 ${report.gateway_addr}（仅本机回环访问，随机 BasicAuth 保护）`"
          status-dot="ok"
        >
          <template #trailing>
            <span class="rp-badge rp-badge--ok">运行中</span>
          </template>
        </RpRow>
        <RpRow
          title="账号与活动盘符"
          :subtitle="`已加密托管 ${report.accounts_count} 个网盘账号 · 当前活动挂载 ${report.active_mounts_count} 个盘符`"
          :status-dot="report.active_mounts_count > 0 ? 'ok' : 'idle'"
        />
      </template>
    </RpInsetList>

    <RpInsetList
      :title="report?.os === 'android' ? 'Android 挂载与保活前置检查' : '挂载前置项检查'"
      footer="提示：超过 4GB 的原盘视频可直接通过网关内置的 HMAC 签名直连流在外部播放器流畅拖动。"
      :loading="loading && !report"
      :empty="!report || report.items.length === 0"
      empty-text="尚未获取系统环境检查报告"
    >
      <template v-if="report">
        <RpRow
          v-for="item in report.items"
          :key="item.key"
          :title="item.title"
          :subtitle="`${item.message}（当前：${item.current}｜建议：${item.recommended}）`"
          :status-dot="mapDot(item.status)"
        >
          <template #trailing>
            <button
              v-if="(item.status === 'error' || item.status === 'warn') && item.fix_powershell"
              type="button"
              class="rp-btn rp-btn--ghost"
              :aria-label="`复制 ${item.title} 的修复命令`"
              @click="copyText(item.key, item.fix_powershell)"
            >
              <Check v-if="copiedKey === item.key" :size="16" :stroke-width="1.5" />
              <Copy v-else :size="16" :stroke-width="1.5" />
              <span>{{ copiedKey === item.key ? '已复制' : '复制命令' }}</span>
            </button>
            <span
              v-else
              class="rp-badge"
              :class="item.status === 'ok' ? 'rp-badge--ok' : 'rp-badge--neutral'"
            >
              {{ item.status === 'ok' ? '就绪' : '正常' }}
            </span>
          </template>
        </RpRow>
      </template>
    </RpInsetList>

    <!-- 设计方案 §11.3：小米/华为/荣耀/OPPO/vivo/三星 分机型后台保活分步向导 -->
    <RpInsetList
      v-if="romGuides.length > 0"
      title="Android 分机型后台存活向导（微信 / WPS / 系统文件选择器不断流）"
      :footer="selectedGuide?.summary"
    >
      <div class="rp-vendor-bar" role="tablist" aria-label="选择手机厂商查看保活步骤">
        <button
          v-for="g in romGuides"
          :key="g.vendor_key"
          type="button"
          role="tab"
          class="rp-vendor-pill"
          :class="{ 'rp-vendor-pill--active': activeVendorKey === g.vendor_key }"
          :aria-selected="activeVendorKey === g.vendor_key"
          @click="activeVendorKey = g.vendor_key"
        >
          <Smartphone :size="14" :stroke-width="1.6" />
          <span>{{ g.display_name.split('（')[0] }}</span>
        </button>
      </div>

      <template v-if="selectedGuide">
        <RpRow
          v-for="(stepText, idx) in selectedGuide.steps"
          :key="`${selectedGuide.vendor_key}-${idx}`"
          :title="`第 ${idx + 1} 步`"
          :subtitle="stepText"
          status-dot="ok"
        />
        <RpRow
          v-if="hasAndroidHost"
          title="快捷跳转系统省电与自启动设置"
          :subtitle="selectedGuide.display_name"
        >
          <template #trailing>
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              aria-label="打开当前手机系统省电策略设置"
              @click="openAndroidKeepAliveSettings"
            >
              <ExternalLink :size="15" :stroke-width="1.5" />
              <span>去设置</span>
            </button>
          </template>
        </RpRow>
      </template>
    </RpInsetList>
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
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-vendor-bar {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-vendor-pill {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2.25rem;
  padding: 0 var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-vendor-pill--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
}
</style>
