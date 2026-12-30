<script setup lang="ts">
import { computed, defineAsyncComponent, onBeforeUnmount, onMounted, ref } from 'vue'
import {
  Activity,
  Bell,
  Check,
  Copy,
  ExternalLink,
  FileArchive,
  FolderOpen,
  HardDrive,
  RefreshCw,
  Smartphone
} from 'lucide-vue-next'
import {
  APP_RELEASE_VERSION,
  api,
  type DiagnosticsSummaryDTO,
  type PreflightItem,
  type PreflightResponse,
  type ProbesSummaryResponse,
  type ROMGuideItem
} from '../../api/client'
import RpInsetList from '../RpInsetList.vue'
import RpRow from '../RpRow.vue'

const WinFspWizardSheet = defineAsyncComponent(() => import('./WinFspWizardSheet.vue'))

const props = defineProps<{
  preflight?: PreflightResponse | null
  preflightLoading?: boolean
  probeSummary?: ProbesSummaryResponse | null
  probeRunning?: boolean
  appVersion?: string
  appCommit?: string
}>()

const emit = defineEmits<{
  refreshPreflight: []
  runProbes: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

interface AndroidRuntimeHintsView {
  manufacturer?: string
  brand?: string
  sdk_int?: number
  battery_unrestricted?: boolean
  foreground_service?: boolean
  notifications_granted?: boolean
  storage_all_files_granted?: boolean
}

const localPreflight = ref<PreflightResponse | null>(null)
const effectivePreflight = computed(() => props.preflight ?? localPreflight.value)
const copiedKey = ref('')
const romGuides = ref<ROMGuideItem[]>([])
const activeVendorKey = ref('xiaomi')
const hasAndroidHost = computed(() => Boolean(window.RockPanAndroid))
const androidHints = ref<AndroidRuntimeHintsView>({})
const selectedGuide = computed(
  () => romGuides.value.find((g) => g.vendor_key === activeVendorKey.value) ?? romGuides.value[0]
)
const localProbeSummary = ref<ProbesSummaryResponse | null>(null)
const effectiveProbeSummary = computed(() => props.probeSummary ?? localProbeSummary.value)
const diagExportBusy = ref(false)
const localProbeBusy = ref(false)
const localHealBusy = ref(false)
const winfspWizardOpen = ref(false)
const diagSummaryOpen = ref(false)
const diagSummaryLoading = ref(false)
const diagSummary = ref<DiagnosticsSummaryDTO | null>(null)
const diagSummaryCopied = ref(false)

async function loadDiagSummary() {
  diagSummaryLoading.value = true
  try {
    diagSummary.value = await api.getDiagnosticsSummary()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '加载脱敏诊断摘要失败')
  } finally {
    diagSummaryLoading.value = false
  }
}

async function toggleDiagSummary() {
  diagSummaryOpen.value = !diagSummaryOpen.value
  if (diagSummaryOpen.value && !diagSummary.value) {
    await loadDiagSummary()
  }
}

async function copyDiagSummary() {
  if (!diagSummary.value) {
    await loadDiagSummary()
  }
  const text = diagSummary.value?.summary_text
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    diagSummaryCopied.value = true
    emit('notify', 'success', '脱敏诊断摘要已复制到剪贴板，可直接粘贴反馈')
    setTimeout(() => {
      diagSummaryCopied.value = false
    }, 2000)
  } catch {
    emit('notify', 'warn', '当前剪贴板受限，请展开摘要预览后手动复制')
  }
}

const fixableScript = computed(() => {
  const rep = effectivePreflight.value
  if (!rep) return ''
  const seen = new Set<string>()
  const clauses: string[] = []
  let needsWebClientRestart = false
  for (const item of rep.items) {
    if ((item.status !== 'error' && item.status !== 'warn') || !item.fix_powershell) continue
    for (const raw of item.fix_powershell.split(/[;\r\n]+/)) {
      const clause = raw.trim()
      if (!clause) continue
      const lower = clause.toLowerCase()
      if (lower.includes('webclient') || lower.includes('mrxdav')) {
        needsWebClientRestart = true
      }
      if (lower.includes('restart-service') && lower.includes('webclient')) {
        continue
      }
      if (seen.has(lower)) continue
      seen.add(lower)
      clauses.push(clause)
    }
  }
  if (needsWebClientRestart) {
    clauses.push('Restart-Service -Name WebClient -Force')
  }
  return clauses.join('; ')
})

function mapDot(s: PreflightItem['status']): 'ok' | 'degraded' | 'error' | 'idle' {
  if (s === 'ok') return 'ok'
  if (s === 'warn') return 'degraded'
  if (s === 'error') return 'error'
  return 'idle'
}

async function copyDiagText(key: string, text: string, label = '修复命令') {
  try {
    await navigator.clipboard.writeText(text)
    copiedKey.value = key
    emit('notify', 'success', `${label}已复制到剪贴板，请在管理员 PowerShell 中粘贴运行`)
    setTimeout(() => {
      if (copiedKey.value === key) copiedKey.value = ''
    }, 2000)
  } catch {
    emit('notify', 'warn', '当前环境剪贴板受限，请手动选中复制命令')
  }
}

function readAndroidRuntimeHints(): AndroidRuntimeHintsView {
  try {
    const rawDev = window.RockPanAndroid?.getDeviceInfo?.()
    if (!rawDev) return {}
    const parsed = JSON.parse(rawDev) as AndroidRuntimeHintsView
    androidHints.value = parsed
    return parsed
  } catch {
    return {}
  }
}

async function loadDiagnosticsAndGuides() {
  try {
    const [pfRes, pbRes] = await Promise.all([
      props.preflight ? Promise.resolve(props.preflight) : api.getPreflight().catch(() => null),
      props.probeSummary
        ? Promise.resolve(props.probeSummary)
        : api.getProbesSummary().catch(() => null)
    ])
    if (pfRes) localPreflight.value = pfRes
    if (pbRes) localProbeSummary.value = pbRes

    const parsed = readAndroidRuntimeHints()
    const mfr = parsed.manufacturer || ''
    const brand = parsed.brand || ''
    const romRes = await api.getROMGuides({ manufacturer: mfr, brand })
    romGuides.value = romRes.guides
    if (romRes.matched?.vendor_key) {
      activeVendorKey.value = romRes.matched.vendor_key
    }
  } catch {
    // 忽略加载异常
  }
}

async function handleRefreshDiagnostics() {
  emit('refreshPreflight')
  try {
    localPreflight.value = await api.getPreflight()
  } catch {
    // 交由主界面通知
  }
}

async function handleTriggerProbeRun() {
  emit('runProbes')
  localProbeBusy.value = true
  try {
    localProbeSummary.value = await api.runProbes()
  } catch {
    // 主视图已有提示
  } finally {
    localProbeBusy.value = false
  }
}

async function handleTriggerHealAll() {
  localHealBusy.value = true
  try {
    const res = await api.healAllDrives()
    localProbeSummary.value = res
    emit('refreshPreflight')
    const soon = res.expiring_soon_count ?? 0
    if (res.alert_count === 0 && soon === 0) {
      emit('notify', 'success', '全盘连接池与直链缓存已刷新，全部账号连通正常')
    } else {
      emit('notify', 'warn', `已完成断线自愈：${res.alert_count} 个异常，${soon} 个即将到期`)
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '全盘断线自愈失败')
  } finally {
    localHealBusy.value = false
  }
}

async function handleExportDiagnostics() {
  diagExportBusy.value = true
  try {
    const res = await api.exportDiagnosticsZip()
    emit('notify', 'success', `已导出脱敏诊断包：${res.filename}（${res.size_bytes} 字节）`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导出脱敏诊断包失败')
  } finally {
    diagExportBusy.value = false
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

function handleRequestNotificationPermission() {
  window.RockPanAndroid?.hapticTick?.()
  const ok = window.RockPanAndroid?.requestNotificationPermission?.()
  if (ok) {
    readAndroidRuntimeHints()
    void handleRefreshDiagnostics()
  }
}

function handleOpenStoragePermissionSettings() {
  window.RockPanAndroid?.hapticTick?.()
  const ok = window.RockPanAndroid?.openStoragePermissionSettings?.()
  if (!ok) {
    emit('notify', 'info', '请在系统应用设置中授予存储访问权限')
  }
}

function handleOpenSystemFilesApp() {
  window.RockPanAndroid?.hapticTick?.()
  const ok = window.RockPanAndroid?.openSystemFilesApp?.()
  if (!ok) {
    emit('notify', 'warn', '未能直接跳转系统「文件」应用，可手动从桌面打开「文件」浏览 RockPan')
  }
}

function handleAndroidHintsUpdated() {
  readAndroidRuntimeHints()
  void handleRefreshDiagnostics()
}

onMounted(() => {
  void loadDiagnosticsAndGuides()
  window.addEventListener('rockpan:android-hints-updated', handleAndroidHintsUpdated)
})

onBeforeUnmount(() => {
  window.removeEventListener('rockpan:android-hints-updated', handleAndroidHintsUpdated)
})
</script>

<template>
  <RpInsetList
    title="运行体检与诊断导出"
    footer="诊断包 .zip 已对所有密钥、Cookie、OAuth 令牌和完整路径进行自动脱敏，可安全用于排查问题。"
  >
    <div class="rp-diag-actions">
      <button
        v-if="fixableScript"
        type="button"
        class="rp-btn rp-btn--secondary"
        @click="copyDiagText('all', fixableScript, '全部修复命令')"
      >
        <Copy :size="15" :stroke-width="1.5" />
        <span>一键复制管理员修复脚本</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--secondary"
        :disabled="preflightLoading"
        @click="handleRefreshDiagnostics"
      >
        <RefreshCw :size="15" :stroke-width="1.5" />
        <span>重新体检</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--secondary"
        :disabled="probeRunning || localProbeBusy || localHealBusy"
        @click="handleTriggerProbeRun"
      >
        <Activity :size="15" :stroke-width="1.5" />
        <span>{{ probeRunning || localProbeBusy ? '巡检中…' : '一键巡检探针' }}</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--secondary"
        :disabled="probeRunning || localProbeBusy || localHealBusy"
        @click="handleTriggerHealAll"
      >
        <RefreshCw :size="15" :stroke-width="1.5" />
        <span>{{ localHealBusy ? '自愈中…' : '全盘断线自愈' }}</span>
      </button>
      <button
        v-if="effectivePreflight?.os === 'windows'"
        type="button"
        class="rp-btn rp-btn--secondary"
        @click="winfspWizardOpen = true"
      >
        <HardDrive :size="15" :stroke-width="1.5" />
        <span>{{ effectivePreflight.winfsp_installed ? 'WinFsp 状态向导' : 'WinFsp 安装向导' }}</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--secondary"
        @click="copyDiagSummary"
      >
        <Check v-if="diagSummaryCopied" :size="15" :stroke-width="1.5" />
        <Copy v-else :size="15" :stroke-width="1.5" />
        <span>{{ diagSummaryCopied ? '已复制摘要' : '复制脱敏摘要' }}</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--secondary"
        :aria-expanded="diagSummaryOpen"
        @click="toggleDiagSummary"
      >
        <span>{{ diagSummaryOpen ? '收起摘要' : '预览摘要' }}</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="diagExportBusy"
        @click="handleExportDiagnostics"
      >
        <FileArchive :size="15" :stroke-width="1.5" />
        <span>{{ diagExportBusy ? '正在打包…' : '导出脱敏诊断包 (.zip)' }}</span>
      </button>
    </div>

    <div v-if="diagSummaryOpen" class="rp-diag-summary">
      <div class="rp-diag-summary__head">
        <strong>脱敏诊断摘要预览</strong>
        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-btn--sm"
          :disabled="diagSummaryLoading"
          @click="loadDiagSummary"
        >
          <RefreshCw :size="14" :stroke-width="1.5" />
          <span>{{ diagSummaryLoading ? '刷新中…' : '刷新' }}</span>
        </button>
      </div>
      <div v-if="diagSummaryLoading && !diagSummary" class="rp-diag-summary__muted">
        正在汇总运行态与脱敏日志…
      </div>
      <template v-else-if="diagSummary">
        <div class="rp-diag-summary__files">
          <span
            v-for="fname in diagSummary.included_files"
            :key="fname"
            class="rp-badge rp-badge--neutral rp-tabular"
          >
            {{ fname }}
          </span>
        </div>
        <pre class="rp-diag-summary__pre rp-tabular">{{ diagSummary.summary_text }}</pre>
      </template>
    </div>

    <RpRow
      title="客户端运行版本"
      :subtitle="
        appCommit && appCommit !== 'unknown'
          ? `当前内核与界面版本 ${appVersion || APP_RELEASE_VERSION}（提交 ${appCommit}）`
          : `当前内核与界面版本 ${appVersion || APP_RELEASE_VERSION}`
      "
      status-dot="ok"
    >
      <template #trailing>
        <span class="rp-settings-ver-pill rp-tabular" aria-label="当前版本">
          {{ appVersion || APP_RELEASE_VERSION }}
        </span>
      </template>
    </RpRow>

    <template v-if="effectivePreflight">
      <RpRow
        title="本机鉴权服务"
        :subtitle="`监听于 ${effectivePreflight.gateway_addr}（仅本机回环访问，随机会话保护）`"
        status-dot="ok"
      >
        <template #trailing>
          <span class="rp-badge rp-badge--ok">运行中</span>
        </template>
      </RpRow>
      <RpRow
        title="网盘与本地盘符状态"
        :subtitle="`已托管 ${effectivePreflight.accounts_count} 个网盘 · 当前已开启 ${effectivePreflight.active_mounts_count} 个本地盘符`"
        :status-dot="effectivePreflight.active_mounts_count > 0 ? 'ok' : 'idle'"
      />
    </template>

    <template v-if="effectiveProbeSummary">
      <RpRow
        title="后台健康探针摘要"
        :subtitle="
          effectiveProbeSummary.alert_count > 0 || (effectiveProbeSummary.expiring_soon_count ?? 0) > 0
            ? `共监测 ${effectiveProbeSummary.items.length} 个网盘，${effectiveProbeSummary.alert_count} 个连接异常，${effectiveProbeSummary.expiring_soon_count ?? 0} 个凭据即将到期`
            : `共监测 ${effectiveProbeSummary.items.length} 个网盘，全部授权与网络连通正常`
        "
        :status-dot="
          effectiveProbeSummary.alert_count > 0 || (effectiveProbeSummary.expiring_soon_count ?? 0) > 0
            ? 'degraded'
            : 'ok'
        "
      />
      <RpRow
        v-if="effectiveProbeSummary.stream_heal"
        title="直链与断线自愈统计"
        :subtitle="`传输重试 ${effectiveProbeSummary.stream_heal.transport_retries} 次 · 连接池重置 ${effectiveProbeSummary.stream_heal.idle_conn_resets} 次 · 直链重签 ${effectiveProbeSummary.stream_heal.link_refreshes} 次 · 分块续传 ${effectiveProbeSummary.stream_heal.partial_resumes} 次 · HLS 重试 ${effectiveProbeSummary.stream_heal.hls_retries} 次`"
        status-dot="ok"
      />
    </template>
  </RpInsetList>

  <RpInsetList
    :title="effectivePreflight?.os === 'android' ? 'Android 挂载与保活检查' : '本机挂载前置检查'"
    footer="超过 4GB 的原盘视频可直接点击工作区右侧「外部播放」，通过本机直连流流畅拖动无需等待下载完。"
    :loading="Boolean(preflightLoading && !effectivePreflight)"
    :empty="!effectivePreflight || effectivePreflight.items.length === 0"
    empty-text="尚未获取到系统环境体检项"
  >
    <template v-if="effectivePreflight">
      <RpRow
        v-for="item in effectivePreflight.items"
        :key="item.key"
        :title="item.title"
        :subtitle="`${item.message}（当前：${item.current}｜建议：${item.recommended}）`"
        :status-dot="mapDot(item.status)"
      >
        <template #trailing>
          <button
            v-if="
              effectivePreflight?.os === 'windows' &&
              (item.key === 'winfsp_optional' || item.key === 'winfsp_runtime') &&
              !effectivePreflight.winfsp_installed
            "
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            @click="winfspWizardOpen = true"
          >
            <span>打开安装向导</span>
          </button>
          <button
            v-else-if="(item.status === 'error' || item.status === 'warn') && item.fix_powershell"
            type="button"
            class="rp-btn rp-btn--ghost"
            :aria-label="copiedKey === item.key ? `已复制：${item.title}` : `复制命令：${item.title}`"
            @click="copyDiagText(item.key, item.fix_powershell)"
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

  <RpInsetList
    v-if="hasAndroidHost"
    title="Android 真机权限与系统文件入口"
    footer="仅在使用手机相册/本地目录自动备份时按需授权全部文件访问；通过系统「文件」读写网盘始终免此权限。"
  >
    <RpRow
      title="常驻保活与传输通知权限"
      :subtitle="
        androidHints.notifications_granted
          ? '已授予通知权限，息屏与后台大文件传输期间状态常驻可见'
          : 'Android 13+ 建议允许通知权限，否则系统状态栏无法显示挂载与传输进度'
      "
      :status-dot="androidHints.notifications_granted ? 'ok' : 'degraded'"
    >
      <template #icon>
        <Bell :size="18" :stroke-width="1.6" />
      </template>
      <template #trailing>
        <button
          v-if="!androidHints.notifications_granted"
          type="button"
          class="rp-btn rp-btn--secondary rp-btn--sm"
          @click="handleRequestNotificationPermission"
        >
          <span>允许通知</span>
        </button>
        <span v-else class="rp-badge rp-badge--ok">已授权</span>
      </template>
    </RpRow>

    <RpRow
      title="手机相册与本地目录自动备份权限"
      :subtitle="
        androidHints.storage_all_files_granted
          ? '已授权本地相册、下载与文档目录读写，可用于定时增量备份'
          : '未授权时仍可正常用系统「文件」挂载网盘；若需备份手机相册可点击授权'
      "
      :status-dot="androidHints.storage_all_files_granted ? 'ok' : 'idle'"
    >
      <template #icon>
        <FolderOpen :size="18" :stroke-width="1.6" />
      </template>
      <template #trailing>
        <button
          v-if="!androidHints.storage_all_files_granted"
          type="button"
          class="rp-btn rp-btn--secondary rp-btn--sm"
          @click="handleOpenStoragePermissionSettings"
        >
          <span>去授权</span>
        </button>
        <span v-else class="rp-badge rp-badge--ok">已授权</span>
      </template>
    </RpRow>

    <RpRow
      title="系统「文件」App（DocumentsProvider）"
      subtitle="在手机原生文件管理器中直接浏览、导入并直连流播已挂载云盘"
      status-dot="ok"
    >
      <template #icon>
        <Smartphone :size="18" :stroke-width="1.6" />
      </template>
      <template #trailing>
        <button
          type="button"
          class="rp-btn rp-btn--secondary rp-btn--sm"
          @click="handleOpenSystemFilesApp"
        >
          <ExternalLink :size="15" :stroke-width="1.5" />
          <span>打开系统文件</span>
        </button>
      </template>
    </RpRow>
  </RpInsetList>

  <RpInsetList
    v-if="romGuides.length > 0"
    title="Android 分机型后台保活向导（WPS / 微信文件选择不断流）"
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
            aria-label="打开当前手机系统省电策略设置：去设置"
            @click="openAndroidKeepAliveSettings"
          >
            <ExternalLink :size="15" :stroke-width="1.5" />
            <span>去设置</span>
          </button>
        </template>
      </RpRow>
    </template>
  </RpInsetList>

  <WinFspWizardSheet
    v-if="winfspWizardOpen"
    :open="winfspWizardOpen"
    @close="winfspWizardOpen = false"
    @refreshed="handleRefreshDiagnostics"
    @installed="handleRefreshDiagnostics"
    @notify="(t, m) => emit('notify', t, m)"
  />
</template>

<style scoped>
.rp-diag-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-diag-summary {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-diag-summary__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  color: var(--color-label-primary);
}

.rp-diag-summary__muted {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-diag-summary__files {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-diag-summary__pre {
  margin: 0;
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  line-height: 1.5;
  overflow-x: auto;
  white-space: pre-wrap;
  word-break: break-word;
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
}

.rp-vendor-pill--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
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
