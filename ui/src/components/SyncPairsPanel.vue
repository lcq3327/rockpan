<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import {
  ArrowLeft,
  ArrowRight,
  Check,
  CheckCircle2,
  Cloud,
  FolderOpen,
  HardDrive,
  Loader2,
  Play,
  Plus,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  Trash2,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  formatByteSize,
  formatTimestampSec,
  type DriveEntityDTO
} from '../api/client'
import {
  createSyncPair,
  deleteSyncPair,
  dryRunSyncPair,
  listSyncConflicts,
  listSyncPairs,
  patchSyncPair,
  resolveSyncConflict,
  runSyncPair,
  type SyncConflictDTO,
  type SyncConflictPolicy,
  type SyncDeletePolicy,
  type SyncPairDTO,
  type SyncPairUpsertRequest,
  type SyncPlanActionDTO,
  type SyncRunReportDTO
} from '../api/p6'
import RpBanner from './RpBanner.vue'
import RpFileBrowserSheet, { type BrowserSelectedResult } from './RpFileBrowserSheet.vue'
import RpInsetList from './RpInsetList.vue'
import RpRow from './RpRow.vue'
import RpSheet from './RpSheet.vue'
import RpSwitch from './RpSwitch.vue'

type ExtendedSyncReport = SyncRunReportDTO & {
  skipped_network?: boolean
  status?: string
  summary?: string
}

interface PairFormState {
  name: string
  local_dir: string
  account_id: string
  remote_dir: string
  device_id: string
  conflict_policy: SyncConflictPolicy
  delete_policy: SyncDeletePolicy
  ignore_rules: string
  schedule_cron: string
  wifi_only: boolean
  enabled: boolean
}

const loading = ref(false)
const pairs = ref<SyncPairDTO[]>([])
const drives = ref<DriveEntityDTO[]>([])
const allowDeleteGate = ref(false)
const bannerTone = ref<'info' | 'success' | 'warn' | 'error'>('info')
const bannerMessage = ref('')

const busyPairId = ref('')
const deletingPairId = ref('')
const confirmDeletePairId = ref('')

const editorOpen = ref(false)
const editingPairId = ref('')
const editorSaving = ref(false)
const editorError = ref('')
const form = reactive<PairFormState>({
  name: '',
  local_dir: '',
  account_id: '',
  remote_dir: '',
  device_id: 'desktop',
  conflict_policy: 'keep_both',
  delete_policy: 'trash_only',
  ignore_rules: '*.tmp\n*.part',
  schedule_cron: '*/15 * * * *',
  wifi_only: false,
  enabled: true
})

const pickerOpen = ref(false)
const pickerSource = ref<'local' | 'vfs'>('local')

const reportPair = ref<SyncPairDTO | null>(null)
const reportData = ref<ExtendedSyncReport | null>(null)
const reportLoading = ref(false)

const conflictSheetOpen = ref(false)
const conflictPair = ref<SyncPairDTO | null>(null)
const conflictLoading = ref(false)
const conflicts = ref<SyncConflictDTO[]>([])
const showResolvedConflicts = ref(false)
const resolvingConflictId = ref('')

const selectableDrives = computed(() =>
  drives.value.filter((d) => !d.is_temp_share && !d.is_union_pool)
)

const selectedDrive = computed(() =>
  selectableDrives.value.find((d) => d.id === form.account_id) || null
)

const visibleConflicts = computed(() =>
  showResolvedConflicts.value
    ? conflicts.value
    : conflicts.value.filter((c) => !c.resolved)
)

const pendingConflictCount = computed(
  () => conflicts.value.filter((c) => !c.resolved).length
)

function extractErrorMessage(err: unknown): string {
  if (err instanceof Error && err.message) {
    return err.message
  }
  return String(err || '操作失败，请稍后重试')
}

function setBanner(tone: 'info' | 'success' | 'warn' | 'error', msg: string) {
  bannerTone.value = tone
  bannerMessage.value = msg
}

function driveLabel(accountId: string): string {
  const found = drives.value.find((d) => d.id === accountId)
  if (!found) return accountId || '未知网盘'
  return found.name || found.driver_title || found.id
}

function conflictPolicyLabel(policy: SyncConflictPolicy): string {
  switch (policy) {
    case 'local_wins':
      return '本地优先覆盖'
    case 'remote_wins':
      return '云端优先覆盖'
    default:
      return '保留双方副本'
  }
}

function deletePolicyLabel(policy: SyncDeletePolicy): string {
  switch (policy) {
    case 'propagate_delete':
      return '传播物理删除'
    case 'never_delete':
      return '永不删除补齐'
    default:
      return '仅移入回收站'
  }
}

function deletePolicyBadgeClass(policy: SyncDeletePolicy): string {
  if (policy === 'propagate_delete') return 'rp-badge rp-badge--err'
  if (policy === 'never_delete') return 'rp-badge rp-badge--ok'
  return 'rp-badge rp-badge--neutral'
}

function pairStatusDot(pair: SyncPairDTO): 'ok' | 'degraded' | 'error' | 'idle' {
  if (!pair.enabled) return 'idle'
  if (pair.last_status === 'error') return 'error'
  if (pair.last_status === 'skipped_network' || pair.last_status === 'conflicts') {
    return 'degraded'
  }
  return 'ok'
}

function formatRunStatusText(pair: SyncPairDTO): string {
  if (!pair.last_run_at) return '尚未运行'
  const ts = formatTimestampSec(pair.last_run_at)
  const prefix =
    pair.last_status === 'skipped_network'
      ? '网络策略跳过'
      : pair.last_status === 'error'
        ? '执行异常'
        : '上次执行'
  return pair.last_summary
    ? `${prefix} (${ts}): ${pair.last_summary}`
    : `${prefix} (${ts})`
}

function actionLabel(action: SyncPlanActionDTO['action']): string {
  switch (action) {
    case 'push':
      return '推送上传'
    case 'pull':
      return '拉取下载'
    case 'mkdir_local':
      return '新建本地目录'
    case 'mkdir_remote':
      return '新建云端目录'
    case 'trash_local':
      return '本地移入回收站'
    case 'trash_remote':
      return '云端移入回收站'
    case 'delete_local':
      return '本地物理删除'
    case 'delete_remote':
      return '云端物理删除'
    case 'conflict_copy':
      return '双端冲突保留副本'
    default:
      return '跳过'
  }
}

function actionBadgeClass(action: SyncPlanActionDTO['action']): string {
  switch (action) {
    case 'push':
    case 'pull':
    case 'mkdir_local':
    case 'mkdir_remote':
      return 'rp-badge rp-badge--ok'
    case 'conflict_copy':
    case 'trash_local':
    case 'trash_remote':
      return 'rp-badge rp-badge--warn'
    case 'delete_local':
    case 'delete_remote':
      return 'rp-badge rp-badge--err'
    default:
      return 'rp-badge rp-badge--neutral'
  }
}

function conflictSideLabel(side: SyncConflictDTO['side']): string {
  switch (side) {
    case 'local':
      return '本地侧副本'
    case 'remote':
      return '云端侧副本'
    default:
      return '双端同时变更'
  }
}

async function loadOverview() {
  loading.value = true
  try {
    const [pairRes, driveRes, settingsRes] = await Promise.all([
      listSyncPairs(),
      api.listDrives(),
      api.getVFSSettings().catch(() => ({ allow_delete: false }))
    ])
    pairs.value = Array.isArray(pairRes.pairs) ? pairRes.pairs : []
    drives.value = Array.isArray(driveRes.drives) ? driveRes.drives : []
    allowDeleteGate.value = Boolean(settingsRes.allow_delete)
  } catch (err) {
    setBanner('error', `加载双向同步配置失败：${extractErrorMessage(err)}`)
  } finally {
    loading.value = false
  }
}

function resetFormDefaults() {
  form.name = ''
  form.local_dir = ''
  form.account_id = selectableDrives.value[0]?.id || ''
  form.remote_dir = ''
  form.device_id = 'desktop'
  form.conflict_policy = 'keep_both'
  form.delete_policy = 'trash_only'
  form.ignore_rules = '*.tmp\n*.part'
  form.schedule_cron = '*/15 * * * *'
  form.wifi_only = false
  form.enabled = true
  editorError.value = ''
}

function openCreateEditor() {
  editingPairId.value = ''
  resetFormDefaults()
  editorOpen.value = true
}

function openEditEditor(pair: SyncPairDTO) {
  editingPairId.value = pair.id
  form.name = pair.name
  form.local_dir = pair.local_dir
  form.account_id = pair.account_id
  form.remote_dir = pair.remote_dir
  form.device_id = pair.device_id || 'desktop'
  form.conflict_policy = pair.conflict_policy || 'keep_both'
  form.delete_policy = pair.delete_policy || 'trash_only'
  form.ignore_rules = pair.ignore_rules || ''
  form.schedule_cron = pair.schedule_cron || '*/15 * * * *'
  form.wifi_only = Boolean(pair.wifi_only)
  form.enabled = Boolean(pair.enabled)
  editorError.value = ''
  editorOpen.value = true
}

function openDirectoryPicker(src: 'local' | 'vfs') {
  pickerSource.value = src
  pickerOpen.value = true
}

function onPickerConfirm(res: BrowserSelectedResult) {
  pickerOpen.value = false
  const chosen = (res.paths && res.paths.length > 0 ? res.paths[0] : res.currentPath) || ''
  if (!chosen) return
  if (res.source === 'local') {
    form.local_dir = chosen
    return
  }
  form.remote_dir = chosen
  if (res.accountId && selectableDrives.value.some((d) => d.id === res.accountId)) {
    form.account_id = res.accountId
  }
}

async function submitEditor() {
  editorError.value = ''
  const payload: SyncPairUpsertRequest = {
    name: form.name.trim(),
    local_dir: form.local_dir.trim(),
    account_id: form.account_id.trim(),
    remote_dir: form.remote_dir.trim(),
    device_id: form.device_id.trim() || 'desktop',
    conflict_policy: form.conflict_policy,
    delete_policy: form.delete_policy,
    ignore_rules: form.ignore_rules,
    schedule_cron: form.schedule_cron.trim() || '*/15 * * * *',
    wifi_only: form.wifi_only,
    enabled: form.enabled
  }
  if (!payload.name) {
    editorError.value = '请填写同步对名称'
    return
  }
  if (!payload.local_dir) {
    editorError.value = '请选择或填写非盘符根目录的本地同步目录'
    return
  }
  if (!payload.account_id) {
    editorError.value = '请选择目标云盘账号'
    return
  }
  if (!payload.remote_dir || payload.remote_dir === '/') {
    editorError.value = '请选择网盘内的具体远端同步文件夹（不可为挂载根 /）'
    return
  }

  editorSaving.value = true
  try {
    if (editingPairId.value) {
      await patchSyncPair(editingPairId.value, payload)
      setBanner('success', `已更新双向同步对「${payload.name}」`)
    } else {
      await createSyncPair(payload)
      setBanner('success', `已新建双向同步对「${payload.name}」（默认安全策略已启用）`)
    }
    editorOpen.value = false
    await loadOverview()
  } catch (err) {
    editorError.value = extractErrorMessage(err)
  } finally {
    editorSaving.value = false
  }
}

async function togglePairEnabled(pair: SyncPairDTO, nextEnabled: boolean) {
  busyPairId.value = pair.id
  try {
    const res = await patchSyncPair(pair.id, { enabled: nextEnabled })
    const idx = pairs.value.findIndex((p) => p.id === pair.id)
    if (idx >= 0) {
      pairs.value[idx] = res.pair
    }
    setBanner('success', `已${nextEnabled ? '启用' : '停用'}同步对「${pair.name}」`)
  } catch (err) {
    setBanner('error', `切换启停状态失败：${extractErrorMessage(err)}`)
  } finally {
    busyPairId.value = ''
  }
}

async function requestDeletePair(pair: SyncPairDTO) {
  if (confirmDeletePairId.value !== pair.id) {
    confirmDeletePairId.value = pair.id
    return
  }
  confirmDeletePairId.value = ''
  deletingPairId.value = pair.id
  try {
    await deleteSyncPair(pair.id)
    pairs.value = pairs.value.filter((p) => p.id !== pair.id)
    if (reportPair.value?.id === pair.id) {
      reportPair.value = null
      reportData.value = null
    }
    if (conflictPair.value?.id === pair.id) {
      conflictSheetOpen.value = false
      conflictPair.value = null
      conflicts.value = []
    }
    setBanner('success', `已删除同步对「${pair.name}」及其基线台账`)
  } catch (err) {
    setBanner('error', `删除同步对失败：${extractErrorMessage(err)}`)
  } finally {
    deletingPairId.value = ''
  }
}

async function handleDryRun(pair: SyncPairDTO) {
  busyPairId.value = pair.id
  reportLoading.value = true
  reportPair.value = pair
  try {
    const rep = (await dryRunSyncPair(pair.id)) as ExtendedSyncReport
    reportData.value = rep
    const totalActions = Array.isArray(rep.actions) ? rep.actions.length : 0
    setBanner(
      rep.skipped_network ? 'warn' : 'info',
      rep.skipped_network
        ? `「${pair.name}」当前处于非 Wi-Fi 网络，已按策略模拟跳过`
        : `「${pair.name}」Dry-Run 预览完成：共探测 ${totalActions} 条路径动作（未改动任何文件）`
    )
  } catch (err) {
    setBanner('error', `Dry-Run 预览失败：${extractErrorMessage(err)}`)
  } finally {
    busyPairId.value = ''
    reportLoading.value = false
  }
}

async function handleRunNow(pair: SyncPairDTO) {
  busyPairId.value = pair.id
  reportLoading.value = true
  reportPair.value = pair
  try {
    const rep = (await runSyncPair(pair.id)) as ExtendedSyncReport
    reportData.value = rep
    await loadOverview()
    if (rep.skipped_network) {
      setBanner('warn', `「${pair.name}」已按仅 Wi-Fi 策略跳过本次运行`)
    } else if (rep.conflicts > 0) {
      setBanner(
        'warn',
        `「${pair.name}」同步完成但产生 ${rep.conflicts} 项双端冲突，已保留冲突副本等待裁决`
      )
      await openConflicts(pair)
    } else {
      setBanner(
        'success',
        `「${pair.name}」同步完成：推送 ${rep.pushed}，拉取 ${rep.pulled}，回收站 ${rep.trashed}，跳过 ${rep.skipped}`
      )
    }
  } catch (err) {
    setBanner('error', `执行同步失败：${extractErrorMessage(err)}`)
  } finally {
    busyPairId.value = ''
    reportLoading.value = false
  }
}

async function openConflicts(pair: SyncPairDTO) {
  conflictPair.value = pair
  conflictSheetOpen.value = true
  await reloadConflicts(pair.id)
}

async function reloadConflicts(pairId: string) {
  conflictLoading.value = true
  try {
    const res = await listSyncConflicts(pairId)
    conflicts.value = Array.isArray(res.conflicts) ? res.conflicts : []
  } catch (err) {
    setBanner('error', `加载冲突记录失败：${extractErrorMessage(err)}`)
  } finally {
    conflictLoading.value = false
  }
}

async function handleResolveConflict(
  item: SyncConflictDTO,
  choice: 'keep_both' | 'use_local' | 'use_remote'
) {
  if (!conflictPair.value) return
  resolvingConflictId.value = item.id
  try {
    const res = await resolveSyncConflict(conflictPair.value.id, item.id, choice)
    const idx = conflicts.value.findIndex((c) => c.id === item.id)
    if (idx >= 0) {
      conflicts.value[idx] = res.conflict
    }
    const labelMap: Record<typeof choice, string> = {
      keep_both: '保留双方副本',
      use_local: '采用本地并回写云端',
      use_remote: '采用云端并覆盖本地'
    }
    setBanner('success', `已裁决「${item.rel_path}」：${labelMap[choice]}`)
  } catch (err) {
    setBanner('error', `冲突裁决失败：${extractErrorMessage(err)}`)
  } finally {
    resolvingConflictId.value = ''
  }
}

onMounted(() => {
  void loadOverview()
})
</script>

<template>
  <div class="sync-panel">
    <RpBanner
      v-if="bannerMessage"
      :tone="bannerTone"
      :message="bannerMessage"
      @dismiss="bannerMessage = ''"
    />

    <div class="sync-panel__toolbar">
      <div class="sync-panel__meta">
        <span :class="allowDeleteGate ? 'rp-badge rp-badge--warn' : 'rp-badge rp-badge--ok'">
          <ShieldAlert v-if="allowDeleteGate" :size="12" :stroke-width="1.8" />
          <ShieldCheck v-else :size="12" :stroke-width="1.8" />
          {{ allowDeleteGate ? '全局物理删除门控：已开启' : '全局物理删除门控：已锁定安全模式' }}
        </span>
        <span class="rp-hint">默认三方比对保护：双端冲突自动保留副本，绝不静默丢稿</span>
      </div>

      <div class="sync-panel__toolbar-actions">
        <button
          type="button"
          class="rp-btn rp-btn--secondary rp-btn--sm"
          :disabled="loading"
          @click="loadOverview"
        >
          <RefreshCw :size="14" :stroke-width="1.7" />
          刷新
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary rp-btn--sm"
          @click="openCreateEditor"
        >
          <Plus :size="14" :stroke-width="1.9" />
          新建同步对
        </button>
      </div>
    </div>

    <RpInsetList
      title="受控三方双向同步对"
      :loading="loading"
      :empty="pairs.length === 0"
      empty-text="尚未配置本地目录与云盘的受控双向同步对"
      footer="建议先执行 Dry-Run 差异预览确认推送、拉取与冲突副本动作，再触发实际同步。"
    >
      <template #emptyAction>
        <button
          type="button"
          class="rp-btn rp-btn--primary rp-btn--sm sync-panel__empty-btn"
          @click="openCreateEditor"
        >
          <Plus :size="14" :stroke-width="1.9" />
          立即创建首条双向同步对
        </button>
      </template>

      <RpRow
        v-for="pair in pairs"
        :key="pair.id"
        :title="pair.name"
        :status-dot="pairStatusDot(pair)"
      >
        <template #extra>
          <div class="sync-row__paths">
            <span class="sync-row__path-chip">
              <HardDrive :size="13" :stroke-width="1.6" />
              <code>{{ pair.local_dir }}</code>
            </span>
            <ArrowRight :size="13" :stroke-width="1.6" class="sync-row__arrow" />
            <span class="sync-row__path-chip">
              <Cloud :size="13" :stroke-width="1.6" />
              <span>{{ driveLabel(pair.account_id) }}</span>
              <code>{{ pair.remote_dir }}</code>
            </span>
          </div>

          <div class="sync-row__badges">
            <span class="rp-badge rp-badge--ok">
              {{ conflictPolicyLabel(pair.conflict_policy) }}
            </span>
            <span :class="deletePolicyBadgeClass(pair.delete_policy)">
              {{ deletePolicyLabel(pair.delete_policy) }}
            </span>
            <span v-if="pair.wifi_only" class="rp-badge rp-badge--neutral">
              <Wifi :size="11" :stroke-width="1.7" />
              仅 Wi-Fi
            </span>
            <span v-if="pair.device_id" class="rp-badge rp-badge--neutral">
              设备 {{ pair.device_id }}
            </span>
            <span class="rp-badge rp-badge--neutral rp-tabular">
              {{ pair.schedule_cron }}
            </span>
          </div>

          <div class="sync-row__summary">
            {{ formatRunStatusText(pair) }}
          </div>
        </template>

        <template #trailing>
          <div class="sync-row__actions">
            <RpSwitch
              :model-value="pair.enabled"
              :disabled="busyPairId === pair.id"
              :label="`启停 ${pair.name}`"
              @update:model-value="togglePairEnabled(pair, $event)"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              :disabled="busyPairId === pair.id"
              @click="handleDryRun(pair)"
            >
              Dry-Run 预览
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--primary rp-btn--sm"
              :disabled="busyPairId === pair.id"
              @click="handleRunNow(pair)"
            >
              <Loader2 v-if="busyPairId === pair.id" :size="13" class="sync-spin" />
              <Play v-else :size="13" :stroke-width="1.8" />
              立即同步
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--subtle rp-btn--sm"
              @click="openConflicts(pair)"
            >
              冲突副本
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--ghost rp-btn--sm"
              @click="openEditEditor(pair)"
            >
              编辑
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--danger-text rp-btn--sm"
              :disabled="deletingPairId === pair.id"
              @click="requestDeletePair(pair)"
            >
              <Trash2 :size="13" :stroke-width="1.7" />
              {{ confirmDeletePairId === pair.id ? '确认删除' : '删除' }}
            </button>
          </div>
        </template>
      </RpRow>
    </RpInsetList>

    <!-- Dry-Run / 最近执行差异预览面板 -->
    <section v-if="reportPair && (reportLoading || reportData)" class="sync-report-card">
      <header class="sync-report-card__header">
        <div>
          <h3 class="sync-report-card__title">
            {{ reportData?.dry_run ? 'Dry-Run 三方差异预览' : '双向同步执行明细' }} — {{ reportPair.name }}
          </h3>
          <p v-if="reportData" class="sync-report-card__sub rp-tabular">
            完成时间：{{ formatTimestampSec(reportData.finished_at) }}
            <span v-if="reportData.summary"> · {{ reportData.summary }}</span>
          </p>
        </div>
        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-btn--sm"
          @click="reportData = null; reportPair = null"
        >
          收起预览
        </button>
      </header>

      <div v-if="reportLoading" class="sync-report-card__loading">
        <Loader2 :size="16" class="sync-spin" />
        <span>正在进行三方基线、本地文件与远端元信息比对…</span>
      </div>

      <template v-else-if="reportData">
        <RpBanner
          v-if="reportData.skipped_network"
          tone="warn"
          message="当前网络不满足「仅 Wi-Fi」策略，本次同步已安全跳过，未执行任何文件传输或删除。"
        />

        <div class="sync-report-stats rp-tabular">
          <div class="sync-stat">
            <span class="sync-stat__label">推送上传</span>
            <strong class="sync-stat__value">{{ reportData.pushed }}</strong>
          </div>
          <div class="sync-stat">
            <span class="sync-stat__label">拉取下载</span>
            <strong class="sync-stat__value">{{ reportData.pulled }}</strong>
          </div>
          <div class="sync-stat">
            <span class="sync-stat__label">移入回收站</span>
            <strong class="sync-stat__value">{{ reportData.trashed }}</strong>
          </div>
          <div class="sync-stat">
            <span class="sync-stat__label">物理删除</span>
            <strong class="sync-stat__value">{{ reportData.deleted }}</strong>
          </div>
          <div class="sync-stat">
            <span class="sync-stat__label">双端冲突</span>
            <strong class="sync-stat__value">{{ reportData.conflicts }}</strong>
          </div>
          <div class="sync-stat">
            <span class="sync-stat__label">跳过项目</span>
            <strong class="sync-stat__value">{{ reportData.skipped }}</strong>
          </div>
        </div>

        <div v-if="reportData.actions.length === 0" class="sync-report-empty">
          <CheckCircle2 :size="16" :stroke-width="1.7" />
          <span>本地与云端已完全一致，无待执行变更动作。</span>
        </div>

        <ul v-else class="sync-action-list">
          <li
            v-for="act in reportData.actions"
            :key="`${act.action}:${act.rel_path}`"
            class="sync-action-item"
          >
            <span :class="actionBadgeClass(act.action)">
              {{ actionLabel(act.action) }}
            </span>
            <code class="sync-action-item__path">{{ act.rel_path }}</code>
            <span v-if="act.reason" class="sync-action-item__reason">{{ act.reason }}</span>
            <span
              v-if="!act.is_dir && (act.local_size || act.remote_size)"
              class="sync-action-item__size rp-tabular"
            >
              本地 {{ formatByteSize(act.local_size) }} / 云端 {{ formatByteSize(act.remote_size) }}
            </span>
          </li>
        </ul>
      </template>
    </section>

    <!-- 新建 / 编辑双向同步规则抽屉 -->
    <RpSheet
      :open="editorOpen"
      :title="editingPairId ? '编辑双向同步对' : '新建受控双向同步对'"
      @close="editorOpen = false"
    >
      <div class="sync-form">
        <RpBanner
          v-if="editorError"
          tone="error"
          :message="editorError"
          @dismiss="editorError = ''"
        />

        <div class="sync-form__field">
          <label class="rp-label" for="sync-name">同步对名称</label>
          <input
            id="sync-name"
            v-model="form.name"
            type="text"
            class="rp-input"
            placeholder="例如：工作文档双向同步"
          />
        </div>

        <div class="sync-form__field">
          <label class="rp-label" for="sync-local-dir">本地目录</label>
          <div class="sync-form__input-row">
            <input
              id="sync-local-dir"
              v-model="form.local_dir"
              type="text"
              class="rp-input"
              placeholder="例如：D:\Workspace\Docs 或 /home/user/Docs"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              @click="openDirectoryPicker('local')"
            >
              <FolderOpen :size="14" :stroke-width="1.7" />
              浏览本地
            </button>
          </div>
          <p class="rp-hint">必须是非盘符根目录的绝对路径，且禁止绑定程序自身密钥或数据库目录。</p>
        </div>

        <div class="sync-form__grid">
          <div class="sync-form__field">
            <label class="rp-label" for="sync-account-id">目标网盘</label>
            <select id="sync-account-id" v-model="form.account_id" class="rp-select">
              <option value="" disabled>请选择网盘账号</option>
              <option v-for="d in selectableDrives" :key="d.id" :value="d.id">
                {{ d.name }}（{{ d.driver_title }}）{{ d.read_only ? ' [只读]' : '' }}
              </option>
            </select>
            <p v-if="selectedDrive?.read_only" class="rp-hint">
              注意：当前选中挂载为只读模式，仅可预览 Dry-Run，实际同步写入将被拒绝。
            </p>
          </div>

          <div class="sync-form__field">
            <label class="rp-label" for="sync-device-id">设备标识（冲突副本后缀）</label>
            <input
              id="sync-device-id"
              v-model="form.device_id"
              type="text"
              class="rp-input"
              placeholder="desktop / laptop"
            />
          </div>
        </div>

        <div class="sync-form__field">
          <label class="rp-label" for="sync-remote-dir">云端同步目录</label>
          <div class="sync-form__input-row">
            <input
              id="sync-remote-dir"
              v-model="form.remote_dir"
              type="text"
              class="rp-input"
              placeholder="例如：/我的网盘/工作同步（不可为 /）"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              @click="openDirectoryPicker('vfs')"
            >
              <Cloud :size="14" :stroke-width="1.7" />
              浏览云盘
            </button>
          </div>
          <p class="rp-hint">
            不支持虚拟根 /、回收站隐藏目录，且严格隔离私密保险箱加密路径以防双端误同步。
          </p>
        </div>

        <div class="sync-form__grid">
          <div class="sync-form__field">
            <label class="rp-label" for="sync-conflict-policy">冲突解决策略</label>
            <select id="sync-conflict-policy" v-model="form.conflict_policy" class="rp-select">
              <option value="keep_both">keep_both（默认：保留双方副本，绝不静默覆盖）</option>
              <option value="local_wins">local_wins（本地修改胜出并覆盖云端）</option>
              <option value="remote_wins">remote_wins（云端修改胜出并覆盖本地）</option>
            </select>
          </div>

          <div class="sync-form__field">
            <label class="rp-label" for="sync-delete-policy">单边删除传播策略</label>
            <select id="sync-delete-policy" v-model="form.delete_policy" class="rp-select">
              <option value="trash_only">trash_only（默认：仅移入 .rockpan_trash 回收站）</option>
              <option value="never_delete">never_delete（永不删除：从留存侧自动补齐）</option>
              <option value="propagate_delete">propagate_delete（高危：同步物理删除）</option>
            </select>
          </div>
        </div>

        <RpBanner
          v-if="form.conflict_policy === 'keep_both'"
          tone="info"
          message="安全默认已生效：双端同时编辑同一文件时，会将本地版本保留为 .conflict-<设备>-<时间> 副本并上传，同时保留云端内容并列入冲突面板由您人工裁决。"
        />
        <RpBanner
          v-else
          tone="warn"
          message="覆盖模式提示：发生双端并发修改时，将按所选胜出侧自动覆盖另一侧文件，建议优先使用 keep_both。"
        />

        <RpBanner
          v-if="form.delete_policy === 'propagate_delete'"
          tone="warn"
          :message="
            allowDeleteGate
              ? '高风险警告：已选择物理删除传播！一侧删除已同步文件时，另一侧将被永久删除（不可恢复）。'
              : '高风险警告：propagate_delete 仅在全局 VFS 删除保护门控开启时执行物理删除；当前门控处于关闭状态，同步将自动跳过物理删除并记录 delete_gate_disabled。'
          "
        />

        <div class="sync-form__grid">
          <div class="sync-form__field">
            <label class="rp-label" for="sync-cron">调度计划 (Cron)</label>
            <input
              id="sync-cron"
              v-model="form.schedule_cron"
              type="text"
              class="rp-input"
              placeholder="*/15 * * * *"
            />
          </div>

          <div class="sync-form__toggles">
            <div class="sync-form__toggle-item">
              <span class="rp-label">仅 Wi-Fi / 非计费网络同步</span>
              <RpSwitch v-model="form.wifi_only" label="仅 Wi-Fi 网络同步" />
            </div>
            <div class="sync-form__toggle-item">
              <span class="rp-label">启用该同步规则</span>
              <RpSwitch v-model="form.enabled" label="启用同步规则" />
            </div>
          </div>
        </div>

        <div class="sync-form__field">
          <label class="rp-label" for="sync-ignore">忽略规则（每行一条，支持通配符）</label>
          <textarea
            id="sync-ignore"
            v-model="form.ignore_rules"
            rows="3"
            class="rp-input sync-form__textarea"
            placeholder="*.tmp&#10;.DS_Store&#10;node_modules/"
          />
        </div>
      </div>

      <template #footer>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="editorSaving"
          @click="editorOpen = false"
        >
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="editorSaving"
          @click="submitEditor"
        >
          <Loader2 v-if="editorSaving" :size="14" class="sync-spin" />
          {{ editingPairId ? '保存修改' : '创建同步对' }}
        </button>
      </template>
    </RpSheet>

    <!-- 冲突副本记录与一键裁决抽屉 -->
    <RpSheet
      :open="conflictSheetOpen"
      :title="conflictPair ? `冲突副本裁决 — ${conflictPair.name}` : '冲突副本裁决'"
      @close="conflictSheetOpen = false"
    >
      <div class="sync-conflicts">
        <div class="sync-conflicts__bar">
          <span class="rp-hint">
            待裁决冲突 {{ pendingConflictCount }} 项（共 {{ conflicts.length }} 条记录）
          </span>
          <div class="sync-conflicts__bar-actions">
            <label class="sync-conflicts__filter">
              <input v-model="showResolvedConflicts" type="checkbox" />
              <span>显示已裁决</span>
            </label>
            <button
              v-if="conflictPair"
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              :disabled="conflictLoading"
              @click="reloadConflicts(conflictPair.id)"
            >
              <RefreshCw :size="13" :stroke-width="1.7" />
              刷新
            </button>
          </div>
        </div>

        <div v-if="conflictLoading" class="sync-report-card__loading">
          <Loader2 :size="16" class="sync-spin" />
          <span>正在加载冲突副本台账…</span>
        </div>

        <div v-else-if="visibleConflicts.length === 0" class="sync-conflicts__empty">
          <CheckCircle2 :size="18" :stroke-width="1.7" />
          <span>{{ conflicts.length === 0 ? '暂无冲突副本记录' : '当前无待裁决冲突项' }}</span>
        </div>

        <ul v-else class="sync-conflict-list">
          <li
            v-for="item in visibleConflicts"
            :key="item.id"
            class="sync-conflict-item"
          >
            <div class="sync-conflict-item__head">
              <code class="sync-conflict-item__rel">{{ item.rel_path }}</code>
              <span :class="item.resolved ? 'rp-badge rp-badge--ok' : 'rp-badge rp-badge--warn'">
                {{ item.resolved ? '已裁决' : '待裁决' }}
              </span>
            </div>

            <div class="sync-conflict-item__meta">
              <span>副本路径：<code>{{ item.conflict_path || '（同路径覆盖）' }}</code></span>
              <span>来源：{{ conflictSideLabel(item.side) }}</span>
              <span class="rp-tabular">记录时间：{{ formatTimestampSec(item.created_at) }}</span>
            </div>

            <div v-if="item.reason" class="sync-conflict-item__reason">
              说明：{{ item.reason }}
            </div>

            <div v-if="!item.resolved" class="sync-conflict-item__actions">
              <button
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                :disabled="resolvingConflictId === item.id"
                @click="handleResolveConflict(item, 'keep_both')"
              >
                <Check :size="13" :stroke-width="1.8" />
                保留双方
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--primary rp-btn--sm"
                :disabled="resolvingConflictId === item.id"
                @click="handleResolveConflict(item, 'use_local')"
              >
                <ArrowRight :size="13" :stroke-width="1.8" />
                采用本地
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--subtle rp-btn--sm"
                :disabled="resolvingConflictId === item.id"
                @click="handleResolveConflict(item, 'use_remote')"
              >
                <ArrowLeft :size="13" :stroke-width="1.8" />
                采用云端
              </button>
            </div>
          </li>
        </ul>
      </div>
    </RpSheet>

    <!-- 复用共享文件选择器浏览本地或 VFS 目录 -->
    <RpFileBrowserSheet
      :open="pickerOpen"
      :source="pickerSource"
      mode="dir"
      :initial-path="pickerSource === 'local' ? form.local_dir : form.remote_dir"
      :title="pickerSource === 'local' ? '选择本地同步目录' : '选择云端同步目录'"
      confirm-label="选定该文件夹"
      @close="pickerOpen = false"
      @confirm="onPickerConfirm"
    />
  </div>
</template>

<style scoped>
.sync-panel {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.sync-panel__toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.sync-panel__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.sync-panel__toolbar-actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.sync-panel__empty-btn {
  margin-top: var(--space-3);
}

.sync-row__paths {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  margin-top: var(--space-1);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
}

.sync-row__path-chip {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-subtle);
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
}

.sync-row__path-chip code {
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  word-break: break-all;
}

.sync-row__arrow {
  color: var(--color-label-tertiary);
  flex-shrink: 0;
}

.sync-row__badges {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
  margin-top: var(--space-2);
}

.sync-row__summary {
  margin-top: var(--space-2);
  font-size: var(--text-caption);
  color: var(--color-label-tertiary);
}

.sync-row__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-2);
}

.sync-report-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
}

.sync-report-card__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-3);
}

.sync-report-card__title {
  margin: 0;
  font-size: var(--text-title-3);
  font-weight: 600;
  color: var(--color-label-primary);
}

.sync-report-card__sub {
  margin: var(--space-1) 0 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.sync-report-card__loading {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-4);
  font-size: var(--text-callout);
  color: var(--color-label-secondary);
}

.sync-report-stats {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(7rem, 1fr));
  gap: var(--space-2);
}

.sync-stat {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-subtle);
}

.sync-stat__label {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.sync-stat__value {
  font-size: var(--text-title-2);
  color: var(--color-label-primary);
}

.sync-report-empty {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
  font-size: var(--text-callout);
}

.sync-action-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  max-height: 18rem;
  overflow-y: auto;
}

.sync-action-item {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  font-size: var(--text-footnote);
}

.sync-action-item__path {
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  word-break: break-all;
}

.sync-action-item__reason {
  color: var(--color-label-secondary);
}

.sync-action-item__size {
  margin-left: auto;
  color: var(--color-label-tertiary);
  font-size: var(--text-caption);
}

.sync-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.sync-form__grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(14rem, 1fr));
  gap: var(--space-3);
}

.sync-form__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.sync-form__input-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.sync-form__input-row .rp-input {
  flex: 1;
}

.sync-form__textarea {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  resize: vertical;
}

.sync-form__toggles {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: var(--space-2);
}

.sync-form__toggle-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.sync-conflicts {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.sync-conflicts__bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.sync-conflicts__bar-actions {
  display: flex;
  align-items: center;
  gap: var(--space-3);
}

.sync-conflicts__filter {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  cursor: pointer;
}

.sync-conflicts__empty {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  padding: var(--space-6);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-callout);
}

.sync-conflict-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.sync-conflict-item {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-secondary);
  box-shadow: var(--shadow-xs);
}

.sync-conflict-item__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.sync-conflict-item__rel {
  font-family: var(--font-mono);
  font-size: var(--text-callout);
  color: var(--color-label-primary);
  word-break: break-all;
}

.sync-conflict-item__meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-3);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.sync-conflict-item__meta code {
  font-family: var(--font-mono);
  color: var(--color-label-primary);
}

.sync-conflict-item__reason {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.sync-conflict-item__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  padding-top: var(--space-1);
}

.sync-spin {
  animation: sync-rotate 1s linear infinite;
}

@keyframes sync-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
