<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import {
  Cloud,
  CloudDownload,
  ExternalLink,
  HardDrive,
  Loader2,
  RefreshCw,
  XCircle
} from 'lucide-vue-next'
import {
  formatByteSize,
  formatTimestampSec,
  requestJSON,
  type DriveEntityDTO
} from '../api/client'
import { p5Api, type OfflineTaskDTO } from '../api/p5'
import RpSheet from './RpSheet.vue'

interface OfflineTasksPayload {
  tasks: OfflineTaskDTO[]
  capabilities?: Record<string, string>
  aria2_endpoint?: string
}

const props = withDefaults(
  defineProps<{
    open: boolean
    drives?: DriveEntityDTO[]
    initialAccountId?: string
    initialTargetDir?: string
  }>(),
  {
    drives: () => [],
    initialAccountId: '',
    initialTargetDir: '/'
  }
)

const emit = defineEmits<{
  close: []
  submitted: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const sourceUrl = ref('')
const targetAccountId = ref('')
const targetVfsDir = ref('/')
const taskName = ref('')

const tasks = ref<OfflineTaskDTO[]>([])
const capabilities = ref<Record<string, string>>({})
const aria2Endpoint = ref('')
const loading = ref(false)
const submitting = ref(false)
const cancelingId = ref('')
const errorMsg = ref('')

let pollTimer: number | null = null

const writableDrives = computed(() =>
  (props.drives ?? []).filter((d) => !d.is_temp_share && !d.is_union_pool && !d.read_only)
)

const selectedDrive = computed<DriveEntityDTO | null>(
  () => writableDrives.value.find((d) => d.id === targetAccountId.value) ?? null
)

const selectedMode = computed<'native_cloud' | 'aria2_relay'>(() => {
  const id = targetAccountId.value
  const srvCap = capabilities.value[id]
  if (srvCap === 'native_cloud' || srvCap === 'aria2_relay') {
    return srvCap
  }
  const drv = selectedDrive.value
  if (!drv) return 'aria2_relay'
  const isWholeEncrypted = Boolean(drv.crypt?.enabled && !drv.crypt.scope_prefix)
  if (isWholeEncrypted) return 'aria2_relay'
  if (drv.driver.toLowerCase() === 'pikpak') {
    return 'native_cloud'
  }
  return 'aria2_relay'
})

const hasActiveTasks = computed(() =>
  tasks.value.some(
    (t) => t.status === 'queued' || t.status === 'running' || t.status === 'uploading'
  )
)

function stopPollTimer() {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
}

function syncPollTimer() {
  stopPollTimer()
  if (props.open && hasActiveTasks.value) {
    pollTimer = window.setInterval(() => {
      void loadTasks(true)
    }, 4000)
  }
}

onUnmounted(() => {
  stopPollTimer()
})

function pickDefaultAccountId(): string {
  const pref = (props.initialAccountId || '').trim()
  if (pref && writableDrives.value.some((d) => d.id === pref)) {
    return pref
  }
  return writableDrives.value[0]?.id ?? ''
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      errorMsg.value = ''
      targetAccountId.value = pickDefaultAccountId()
      targetVfsDir.value = (props.initialTargetDir || '/').trim() || '/'
      void loadTasks()
    } else {
      stopPollTimer()
    }
  },
  { immediate: true }
)

watch(hasActiveTasks, () => {
  syncPollTimer()
})

async function loadTasks(silent = false) {
  if (!silent) loading.value = true
  errorMsg.value = ''
  try {
    const res = await requestJSON<OfflineTasksPayload>('/api/offline-tasks')
    tasks.value = Array.isArray(res?.tasks) ? res.tasks : []
    if (res?.capabilities && typeof res.capabilities === 'object') {
      capabilities.value = res.capabilities
    }
    if (typeof res?.aria2_endpoint === 'string') {
      aria2Endpoint.value = res.aria2_endpoint
    }
  } catch (err) {
    if (!silent) {
      errorMsg.value = err instanceof Error ? err.message : '加载离线任务队列失败'
    }
  } finally {
    if (!silent) loading.value = false
  }
}

async function handleSubmit() {
  const url = sourceUrl.value.trim()
  if (!url) {
    errorMsg.value = '请先输入 HTTP(S)、Magnet 或 ED2K 离线下载链接'
    return
  }
  if (!targetAccountId.value) {
    errorMsg.value = '请先选择一个可写的目标网盘'
    return
  }

  submitting.value = true
  errorMsg.value = ''
  try {
    const created = await p5Api.createOfflineTask({
      account_id: targetAccountId.value,
      source_url: url,
      target_vfs_dir: targetVfsDir.value.trim() || '/',
      task_name: taskName.value.trim() || undefined
    })
    sourceUrl.value = ''
    taskName.value = ''
    emit(
      'notify',
      'success',
      created.mode === 'native_cloud'
        ? `已提交云端原生离线任务「${created.task_name || '新任务'}」`
        : `已通过本地 Aria2/Motrix 提交中继离线任务「${created.task_name || '新任务'}」`
    )
    emit('submitted')
    await loadTasks(true)
  } catch (err) {
    const msg = err instanceof Error ? err.message : '提交离线任务失败'
    errorMsg.value = msg
    emit('notify', 'error', msg)
  } finally {
    submitting.value = false
  }
}

async function handleCancel(t: OfflineTaskDTO) {
  if (cancelingId.value) return
  cancelingId.value = t.id
  errorMsg.value = ''
  try {
    await p5Api.cancelOfflineTask(t.id)
    emit('notify', 'info', `已取消离线任务「${t.task_name || t.id}」`)
    await loadTasks(true)
  } catch (err) {
    const msg = err instanceof Error ? err.message : '取消离线任务失败'
    errorMsg.value = msg
    emit('notify', 'error', msg)
  } finally {
    cancelingId.value = ''
  }
}

function driveLabel(accountId: string): string {
  const d = (props.drives ?? []).find((item) => item.id === accountId)
  return d ? d.name || d.driver_title || d.driver : accountId || '未知网盘'
}

function modeLabel(mode: OfflineTaskDTO['mode']): string {
  return mode === 'native_cloud' ? '云端原生' : 'Aria2 中继回传'
}

function statusLabel(status: OfflineTaskDTO['status']): string {
  switch (status) {
    case 'queued':
      return '排队中'
    case 'running':
      return '下载中'
    case 'uploading':
      return '回传网盘中'
    case 'done':
      return '已完成'
    case 'failed':
      return '失败'
    case 'canceled':
      return '已取消'
    default:
      return status
  }
}

function statusBadgeClass(status: OfflineTaskDTO['status']): string {
  switch (status) {
    case 'done':
      return 'rp-badge--ok'
    case 'failed':
      return 'rp-badge--err'
    case 'uploading':
      return 'rp-badge--warn'
    case 'canceled':
      return 'rp-badge--muted'
    default:
      return 'rp-badge--neutral'
  }
}

function effectiveProgress(t: OfflineTaskDTO): number {
  if (t.status === 'done') return 100
  const raw = Number(t.progress_pct ?? 0)
  if (!Number.isFinite(raw) || raw < 0) return 0
  return Math.min(100, Math.round(raw))
}

function isTerminal(status: OfflineTaskDTO['status']): boolean {
  return status === 'done' || status === 'failed' || status === 'canceled'
}
</script>

<template>
  <RpSheet :open="open" title="统一离线下载中心" @close="emit('close')">
    <form class="rp-offline__form" @submit.prevent="handleSubmit">
      <div class="rp-offline__field">
        <label class="rp-label" for="offline-source-url">下载链接（HTTP / HTTPS / Magnet / ED2K）</label>
        <textarea
          id="offline-source-url"
          v-model="sourceUrl"
          rows="2"
          class="rp-input rp-offline__textarea"
          placeholder="粘贴 https://...、magnet:?xt=... 或 ed2k://... 链接"
          :disabled="submitting"
        />
      </div>

      <div class="rp-offline__row">
        <div class="rp-offline__field">
          <label class="rp-label" for="offline-target-drive">目标保存网盘</label>
          <select
            id="offline-target-drive"
            v-model="targetAccountId"
            class="rp-select"
            :disabled="submitting || writableDrives.length === 0"
          >
            <option v-if="writableDrives.length === 0" value="">暂无可写网盘</option>
            <option v-for="drv in writableDrives" :key="drv.id" :value="drv.id">
              {{ drv.name || drv.driver_title }} ({{ drv.driver_title || drv.driver }})
            </option>
          </select>
        </div>

        <div class="rp-offline__field">
          <label class="rp-label" for="offline-target-dir">目标盘内目录</label>
          <input
            id="offline-target-dir"
            v-model="targetVfsDir"
            type="text"
            class="rp-input"
            placeholder="例如 / 或 /Downloads"
            :disabled="submitting"
          />
        </div>
      </div>

      <div class="rp-offline__field">
        <label class="rp-label" for="offline-task-name">任务名称（可选，默认自动从链接识别）</label>
        <input
          id="offline-task-name"
          v-model="taskName"
          type="text"
          class="rp-input"
          placeholder="例如 Ubuntu-24.04.iso"
          :disabled="submitting"
        />
      </div>

      <!-- 诚实模式提示：绝不伪造无官方离线接口网盘的“云端离线” -->
      <div
        v-if="selectedDrive"
        class="rp-offline__mode-box"
        :class="
          selectedMode === 'native_cloud'
            ? 'rp-offline__mode-box--native'
            : 'rp-offline__mode-box--relay'
        "
        role="status"
      >
        <div class="rp-offline__mode-head">
          <Cloud v-if="selectedMode === 'native_cloud'" :size="15" :stroke-width="1.7" />
          <ExternalLink v-else :size="15" :stroke-width="1.7" />
          <span
            class="rp-badge"
            :class="selectedMode === 'native_cloud' ? 'rp-badge--ok' : 'rp-badge--warn'"
          >
            {{
              selectedMode === 'native_cloud'
                ? '云端原生离线 · 免占本机带宽'
                : 'Aria2 / Motrix 中继回传'
            }}
          </span>
        </div>
        <p class="rp-offline__mode-desc">
          <template v-if="selectedMode === 'native_cloud'">
            「{{ selectedDrive.name || selectedDrive.driver_title }}」支持官方云端离线下载，任务将直接在云端节点拉取。
          </template>
          <template v-else>
            「{{ selectedDrive.name || selectedDrive.driver_title }}」暂无官方云端离线接口（或处于端到端加密区），将诚实通过本地
            {{ aria2Endpoint ? `Aria2/Motrix (${aria2Endpoint})` : 'Aria2 / Motrix RPC' }}
            下载后自动上传回目标网盘目录。
          </template>
        </p>
      </div>

      <p v-if="errorMsg" class="rp-offline__error" role="alert">
        {{ errorMsg }}
      </p>

      <div class="rp-offline__submit-row">
        <button
          type="submit"
          class="rp-btn rp-btn--primary"
          :disabled="submitting || writableDrives.length === 0"
        >
          <Loader2 v-if="submitting" :size="15" :stroke-width="1.7" class="rp-offline__spin" />
          <CloudDownload v-else :size="15" :stroke-width="1.7" />
          <span>{{ submitting ? '正在提交…' : '提交离线任务' }}</span>
        </button>

        <button
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="loading"
          @click="loadTasks()"
        >
          <RefreshCw :size="15" :stroke-width="1.6" />
          <span>刷新队列</span>
        </button>
      </div>
    </form>

    <section class="rp-offline__list-wrap" aria-label="离线任务队列">
      <div class="rp-offline__list-head">
        <h4 class="rp-offline__list-title">离线任务队列</h4>
        <span class="rp-offline__list-count rp-tabular">{{ tasks.length }} 项</span>
      </div>

      <div v-if="loading && tasks.length === 0" class="rp-offline__empty">
        正在加载离线任务…
      </div>

      <div v-else-if="tasks.length === 0" class="rp-offline__empty">
        暂无离线下载任务。上方输入 HTTP / Magnet / ED2K 链接即可开始。
      </div>

      <ul v-else class="rp-offline__list">
        <li v-for="t in tasks" :key="t.id" class="rp-offline__item">
          <div class="rp-offline__item-top">
            <div class="rp-offline__item-title-wrap">
              <HardDrive :size="15" :stroke-width="1.6" class="rp-offline__item-icon" />
              <span class="rp-offline__item-name">{{ t.task_name || t.source_url }}</span>
            </div>
            <div class="rp-offline__item-badges">
              <span
                class="rp-badge"
                :class="t.mode === 'native_cloud' ? 'rp-badge--neutral' : 'rp-badge--warn'"
              >
                {{ modeLabel(t.mode) }}
              </span>
              <span class="rp-badge" :class="statusBadgeClass(t.status)">
                {{ statusLabel(t.status) }}
              </span>
            </div>
          </div>

          <div class="rp-offline__item-meta rp-tabular">
            <span>{{ driveLabel(t.account_id) }} → {{ t.target_vfs_dir }}</span>
            <span v-if="t.total_bytes > 0">{{ formatByteSize(t.total_bytes) }}</span>
            <span>{{ effectiveProgress(t) }}%</span>
            <span v-if="t.created_at > 0">{{ formatTimestampSec(t.created_at) }}</span>
          </div>

          <div
            class="rp-offline__progress-track"
            role="progressbar"
            :aria-label="`离线任务 ${t.task_name || t.id} 进度`"
            :aria-valuenow="effectiveProgress(t)"
            aria-valuemin="0"
            aria-valuemax="100"
          >
            <div
              class="rp-offline__progress-fill"
              :class="{
                'rp-offline__progress-fill--done': t.status === 'done',
                'rp-offline__progress-fill--failed': t.status === 'failed'
              }"
              :style="{ width: `${effectiveProgress(t)}%` }"
            />
          </div>

          <p v-if="t.err_msg" class="rp-offline__item-err">
            {{ t.err_msg }}
          </p>

          <div v-if="!isTerminal(t.status)" class="rp-offline__item-actions">
            <button
              type="button"
              class="rp-btn rp-btn--danger-text rp-btn--sm"
              :disabled="cancelingId === t.id"
              @click="handleCancel(t)"
            >
              <XCircle :size="14" :stroke-width="1.6" />
              <span>{{ cancelingId === t.id ? '取消中…' : '取消任务' }}</span>
            </button>
          </div>
        </li>
      </ul>
    </section>

    <template #footer>
      <button type="button" class="rp-btn rp-btn--ghost" @click="emit('close')">
        关闭
      </button>
    </template>
  </RpSheet>
</template>

<style scoped>
.rp-offline__form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-offline__row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(11.5rem, 1fr));
  gap: var(--space-3);
}

.rp-offline__field {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.rp-offline__textarea {
  min-height: 4.25rem;
  padding: var(--space-2) var(--space-3);
  resize: vertical;
}

.rp-offline__mode-box {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-offline__mode-box--native {
  border-left: 3px solid var(--color-green);
}

.rp-offline__mode-box--relay {
  border-left: 3px solid var(--color-orange);
}

.rp-offline__mode-head {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  color: var(--color-label-primary);
}

.rp-offline__mode-desc {
  margin: 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  line-height: 1.45;
  word-break: break-word;
}

.rp-offline__error {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
  word-break: break-word;
}

.rp-offline__submit-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-offline__list-wrap {
  margin-top: var(--space-4);
  padding-top: var(--space-3);
  border-top: 1px solid var(--color-separator);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-offline__list-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.rp-offline__list-title {
  margin: 0;
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-offline__list-count {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-offline__empty {
  padding: var(--space-4);
  text-align: center;
  border-radius: var(--radius-sm);
  border: 1px dashed var(--color-separator-strong);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
}

.rp-offline__list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-offline__item {
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  min-width: 0;
}

.rp-offline__item-top {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-offline__item-title-wrap {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
  flex: 1;
}

.rp-offline__item-icon {
  flex-shrink: 0;
  color: var(--color-accent-text);
}

.rp-offline__item-name {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-offline__item-badges {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
}

.rp-offline__item-meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  word-break: break-word;
}

.rp-offline__progress-track {
  width: 100%;
  height: 0.375rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  overflow: hidden;
}

.rp-offline__progress-fill {
  height: 100%;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  transition: width var(--dur-normal) var(--ease-sheet);
}

.rp-offline__progress-fill--done {
  background-color: var(--color-green);
}

.rp-offline__progress-fill--failed {
  background-color: var(--color-red);
}

.rp-offline__item-err {
  margin: 0;
  font-size: var(--text-footnote);
  color: var(--color-red-text);
  word-break: break-word;
}

.rp-offline__item-actions {
  display: flex;
  justify-content: flex-end;
}

.rp-badge--muted {
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
}

.rp-offline__spin {
  animation: rp-offline-spin 1s linear infinite;
}

@keyframes rp-offline-spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
