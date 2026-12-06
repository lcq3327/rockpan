<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import {
  ArrowDownToLine,
  ArrowUpFromLine,
  FolderSync,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Trash2
} from 'lucide-vue-next'
import {
  api,
  type AccountItem,
  type BackupJobItem,
  type MountItem,
  type XferTaskItem
} from '../api/client'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSheet from '../components/RpSheet.vue'
import RpSwitch from '../components/RpSwitch.vue'

const props = defineProps<{
  accounts: AccountItem[]
  mounts: MountItem[]
}>()

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  activeCount: [count: number]
}>()

const tasks = ref<XferTaskItem[]>([])
const backupJobs = ref<BackupJobItem[]>([])
const loading = ref(false)
const busy = ref(false)

const showBackupSheet = ref(false)
const showTaskSheet = ref(false)

const backupForm = reactive({
  accountId: '',
  label: '',
  localDir: '',
  remoteVFSDir: '',
  runNow: true
})

const taskForm = reactive({
  accountId: '',
  direction: 'upload' as 'upload' | 'download',
  localPath: '',
  vfsPath: ''
})

let pollTimer: number | null = null

const runningOrQueuedCount = computed(
  () => tasks.value.filter((t) => t.status === 'running' || t.status === 'queued').length
)

const hasDoneTasks = computed(() => tasks.value.some((t) => t.status === 'done'))

function defaultMountPrefixForAccount(accId: string): string {
  const m = props.mounts.find((item) => item.account_id === accId)
  if (m) return `${m.vfs_path}/Backup`
  return '/backup'
}

async function loadData(silent = false) {
  if (!silent) loading.value = true
  try {
    const [tRes, bRes] = await Promise.all([api.listXferTasks(), api.listBackupJobs()])
    tasks.value = tRes.tasks
    backupJobs.value = bRes.jobs
    emit('activeCount', runningOrQueuedCount.value)
  } catch (err) {
    if (!silent) {
      emit('notify', 'error', err instanceof Error ? err.message : '读取传输队列失败')
    }
  } finally {
    if (!silent) loading.value = false
  }
}

onMounted(() => {
  loadData()
  pollTimer = window.setInterval(() => {
    if (runningOrQueuedCount.value > 0) {
      loadData(true)
    }
  }, 1500)
})

onUnmounted(() => {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
})

function openNewBackup() {
  const firstAcc = props.mounts[0]?.account_id || props.accounts[0]?.id || ''
  backupForm.accountId = firstAcc
  backupForm.label = ''
  backupForm.localDir = ''
  backupForm.remoteVFSDir = defaultMountPrefixForAccount(firstAcc)
  backupForm.runNow = true
  showBackupSheet.value = true
}

function openNewTask() {
  const firstAcc = props.mounts[0]?.account_id || props.accounts[0]?.id || ''
  const firstMount = props.mounts.find((m) => m.account_id === firstAcc)
  taskForm.accountId = firstAcc
  taskForm.direction = 'upload'
  taskForm.localPath = ''
  taskForm.vfsPath = firstMount ? `${firstMount.vfs_path}/` : '/'
  showTaskSheet.value = true
}

async function handleSaveBackup() {
  if (!backupForm.accountId || !backupForm.localDir.trim() || !backupForm.remoteVFSDir.trim()) {
    emit('notify', 'warn', '请选择网盘账号并填写本地源文件夹与网盘挂载目标目录')
    return
  }
  busy.value = true
  try {
    const res = await api.saveBackupJob({
      account_id: backupForm.accountId,
      label: backupForm.label.trim(),
      local_dir: backupForm.localDir.trim(),
      remote_vfs_dir: backupForm.remoteVFSDir.trim(),
      enabled: true,
      run_now: backupForm.runNow
    })
    showBackupSheet.value = false
    emit(
      'notify',
      'success',
      res.summary ? `单向备份已启动：${res.summary.message}` : '单向备份规则已保存'
    )
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存备份规则失败')
  } finally {
    busy.value = false
  }
}

async function handleTriggerBackup(job: BackupJobItem) {
  busy.value = true
  try {
    const sum = await api.runBackupJob(job.id)
    emit('notify', 'success', sum.message)
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '执行增量扫描失败')
  } finally {
    busy.value = false
  }
}

async function handleDeleteBackup(job: BackupJobItem) {
  busy.value = true
  try {
    await api.deleteBackupJob(job.id)
    emit('notify', 'info', `已移除备份规则「${job.label}」`)
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '删除备份规则失败')
  } finally {
    busy.value = false
  }
}

async function handleCreateTask() {
  if (!taskForm.accountId || !taskForm.localPath.trim() || !taskForm.vfsPath.trim()) {
    emit('notify', 'warn', '请填写完整的本地文件路径与网盘虚拟路径')
    return
  }
  busy.value = true
  try {
    await api.createXferTask({
      account_id: taskForm.accountId,
      direction: taskForm.direction,
      local_path: taskForm.localPath.trim(),
      vfs_path: taskForm.vfsPath.trim()
    })
    showTaskSheet.value = false
    emit('notify', 'success', '传输任务已加入队列')
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '创建传输任务失败')
  } finally {
    busy.value = false
  }
}

async function handlePauseTask(t: XferTaskItem) {
  try {
    await api.pauseXferTask(t.id)
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '暂停任务失败')
  }
}

async function handleResumeTask(t: XferTaskItem) {
  try {
    await api.resumeXferTask(t.id)
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '恢复续传失败')
  }
}

async function handleDeleteTask(t: XferTaskItem) {
  try {
    await api.deleteXferTask(t.id)
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '删除任务失败')
  }
}

async function handleClearDone() {
  busy.value = true
  try {
    await api.clearDoneXferTasks()
    await loadData(true)
  } finally {
    busy.value = false
  }
}

function formatBytes(bytes: number): string {
  if (bytes <= 0) return '0 B'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let idx = 0
  let val = bytes
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024
    idx++
  }
  return `${val.toFixed(idx === 0 ? 0 : 1)} ${units[idx]}`
}

function progressPercent(t: XferTaskItem): number {
  if (t.status === 'done') return 100
  if (t.total_bytes <= 0) return 0
  return Math.min(100, Math.round((t.done_bytes / t.total_bytes) * 100))
}

function statusDotForTask(status: XferTaskItem['status']): 'ok' | 'degraded' | 'error' | 'idle' {
  if (status === 'done') return 'ok'
  if (status === 'running') return 'degraded'
  if (status === 'failed') return 'error'
  return 'idle'
}

function statusLabelForTask(t: XferTaskItem): string {
  switch (t.status) {
    case 'running':
      return '传输中'
    case 'queued':
      return '排队中'
    case 'paused':
      return '已暂停（保留断点）'
    case 'done':
      return '已完成'
    case 'failed':
      return `失败：${t.err_msg || '网络中断，可点击续传重试'}`
  }
}
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">断点续传与单向增量备份</h1>
        <p class="rp-view__subtitle">
          数据流采用 30s 空闲超时保护（不断大文件）· 下载保留 .part 断点 · 本地目录单向增量上传至网盘
        </p>
      </div>
      <div class="rp-view__actions">
        <button type="button" class="rp-btn rp-btn--secondary" @click="openNewTask">
          <Plus :size="16" :stroke-width="1.5" />
          <span>新建传输</span>
        </button>
        <button type="button" class="rp-btn rp-btn--primary" @click="openNewBackup">
          <FolderSync :size="16" :stroke-width="1.5" />
          <span>新建单向备份</span>
        </button>
      </div>
    </header>

    <!-- 本地 -> 网盘单向增量备份规则（D-003） -->
    <RpInsetList
      title="本地 → 网盘单向增量备份（D-003）"
      :loading="loading && backupJobs.length === 0"
      :empty="backupJobs.length === 0"
      empty-text="尚未配置备份规则 — 点击右上角「新建单向备份」可将本地文件夹增量备份到任意已挂载网盘"
      footer="单向增量规则仅上传新增或修改过的文件，未变文件自动秒跳过，绝不覆盖本地或删除云端独有文件。"
    >
      <RpRow
        v-for="job in backupJobs"
        :key="job.id"
        :title="job.label"
        :subtitle="`${job.local_dir}  →  ${job.remote_vfs_dir}${job.last_status ? ' · ' + job.last_status : ''}`"
        status-dot="ok"
      >
        <template #trailing>
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="busy"
            @click="handleTriggerBackup(job)"
          >
            <RefreshCw :size="15" :stroke-width="1.5" />
            <span>立即增量备份</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-text"
            :disabled="busy"
            @click="handleDeleteBackup(job)"
          >
            <span>移除</span>
          </button>
        </template>
      </RpRow>
    </RpInsetList>

    <!-- 分片断点传输队列 -->
    <div class="rp-section-bar">
      <span class="rp-section-bar__title">分片断点传输队列</span>
      <div class="rp-section-bar__btns">
        <button type="button" class="rp-btn rp-btn--ghost" @click="loadData()">
          <RefreshCw :size="15" :stroke-width="1.5" />
          <span>刷新</span>
        </button>
        <button
          v-if="hasDoneTasks"
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="busy"
          @click="handleClearDone"
        >
          <span>清理已完成</span>
        </button>
      </div>
    </div>

    <RpInsetList
      :loading="loading && tasks.length === 0"
      :empty="tasks.length === 0"
      empty-text="当前没有传输任务"
    >
      <div v-for="t in tasks" :key="t.id" class="rp-task-item">
        <div class="rp-task-item__row">
          <div class="rp-task-item__info">
            <div class="rp-task-item__title-line">
              <ArrowUpFromLine
                v-if="t.direction === 'upload'"
                :size="16"
                :stroke-width="1.6"
                class="rp-task-item__icon"
              />
              <ArrowDownToLine
                v-else
                :size="16"
                :stroke-width="1.6"
                class="rp-task-item__icon"
              />
              <span
                class="rp-status-dot"
                :class="`rp-status-dot--${statusDotForTask(t.status)}`"
              />
              <span class="rp-task-item__name">
                {{ t.direction === 'upload' ? t.local_path : t.vfs_path }}
              </span>
            </div>
            <div class="rp-task-item__meta">
              {{ formatBytes(t.done_bytes) }} / {{ formatBytes(t.total_bytes) }}
              ({{ progressPercent(t) }}%) · {{ statusLabelForTask(t) }}
            </div>
          </div>

          <div class="rp-task-item__actions">
            <button
              v-if="t.status === 'running' || t.status === 'queued'"
              type="button"
              class="rp-btn rp-btn--secondary"
              @click="handlePauseTask(t)"
            >
              <Pause :size="14" :stroke-width="1.6" />
              <span>暂停</span>
            </button>
            <button
              v-else-if="t.status === 'paused' || t.status === 'failed'"
              type="button"
              class="rp-btn rp-btn--primary"
              @click="handleResumeTask(t)"
            >
              <Play :size="14" :stroke-width="1.6" />
              <span>续传</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--ghost"
              :aria-label="`删除任务 ${t.id}`"
              @click="handleDeleteTask(t)"
            >
              <Trash2 :size="15" :stroke-width="1.5" />
            </button>
          </div>
        </div>

        <div class="rp-progress">
          <div
            class="rp-progress__fill"
            :class="{ 'rp-progress__fill--done': t.status === 'done' }"
            :style="{ width: `${progressPercent(t)}%` }"
          />
        </div>
      </div>
    </RpInsetList>

    <!-- 新建单向备份规则 Sheet -->
    <RpSheet
      :open="showBackupSheet"
      title="新建本地 → 网盘单向增量备份"
      @close="showBackupSheet = false"
    >
      <div>
        <label class="rp-label" for="bk-acc">目标已挂载网盘账号</label>
        <select
          id="bk-acc"
          v-model="backupForm.accountId"
          class="rp-select"
          @change="backupForm.remoteVFSDir = defaultMountPrefixForAccount(backupForm.accountId)"
        >
          <option v-for="acc in accounts" :key="acc.id" :value="acc.id">
            {{ acc.label }} ({{ acc.driver }})
          </option>
        </select>
      </div>

      <div>
        <label class="rp-label" for="bk-label">规则名称（可选）</label>
        <input
          id="bk-label"
          v-model="backupForm.label"
          class="rp-input"
          placeholder="例如：工作文档每日备份"
        />
      </div>

      <div>
        <label class="rp-label" for="bk-local">本地源文件夹绝对路径</label>
        <input
          id="bk-local"
          v-model="backupForm.localDir"
          class="rp-input"
          placeholder="例如：D:\Projects\Notes"
        />
      </div>

      <div>
        <label class="rp-label" for="bk-remote">网盘挂载目标路径（需对应已开启挂载的 VFS 路径）</label>
        <input
          id="bk-remote"
          v-model="backupForm.remoteVFSDir"
          class="rp-input"
          placeholder="例如：/z-a1b2/BackupNotes"
        />
      </div>

      <div class="rp-inline-toggle">
        <div>
          <div class="rp-label">保存后立即执行首次增量扫描</div>
          <div class="rp-hint">自动对比大小与修改时间，仅将新文件与变更文件加入上传队列</div>
        </div>
        <RpSwitch v-model="backupForm.runNow" label="保存后立即开始扫描备份" />
      </div>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showBackupSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleSaveBackup"
        >
          保存备份规则
        </button>
      </template>
    </RpSheet>

    <!-- 新建单文件上传/断点下载 Sheet -->
    <RpSheet :open="showTaskSheet" title="新建大文件断点传输任务" @close="showTaskSheet = false">
      <div>
        <label class="rp-label" for="tk-dir">传输方向</label>
        <select id="tk-dir" v-model="taskForm.direction" class="rp-select">
          <option value="upload">上传（本地文件 → 网盘挂载路径）</option>
          <option value="download">断点下载（网盘挂载路径 → 本地文件 .part 续传）</option>
        </select>
      </div>

      <div>
        <label class="rp-label" for="tk-acc">所属网盘账号</label>
        <select id="tk-acc" v-model="taskForm.accountId" class="rp-select">
          <option v-for="acc in accounts" :key="acc.id" :value="acc.id">
            {{ acc.label }} ({{ acc.driver }})
          </option>
        </select>
      </div>

      <div>
        <label class="rp-label" for="tk-local">本地文件完整路径</label>
        <input
          id="tk-local"
          v-model="taskForm.localPath"
          class="rp-input"
          placeholder="例如：D:\Downloads\movie_4k.mkv"
        />
      </div>

      <div>
        <label class="rp-label" for="tk-vfs">网盘虚拟文件路径（VFS Path）</label>
        <input
          id="tk-vfs"
          v-model="taskForm.vfsPath"
          class="rp-input"
          placeholder="例如：/z-a1b2/Movies/movie_4k.mkv"
        />
      </div>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showTaskSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleCreateTask"
        >
          加入传输队列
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

.rp-section-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin: var(--space-6) 0 var(--space-2);
  padding: 0 var(--space-2);
}

.rp-section-bar__title {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-section-bar__btns {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-task-item {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-task-item:last-child {
  border-bottom: none;
}

.rp-task-item__row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-task-item__info {
  flex: 1;
  min-width: 0;
}

.rp-task-item__title-line {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-task-item__icon {
  color: var(--color-accent);
  flex-shrink: 0;
}

.rp-task-item__name {
  font-size: var(--text-body);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-task-item__meta {
  margin-top: var(--space-1);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-task-item__actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-progress {
  width: 100%;
  height: 0.375rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-secondary);
  overflow: hidden;
}

.rp-progress__fill {
  height: 100%;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  transition: width var(--dur-normal) var(--ease-press);
}

.rp-progress__fill--done {
  background-color: var(--color-green);
}

.rp-status-dot {
  width: 0.5rem;
  height: 0.5rem;
  border-radius: var(--radius-pill);
  flex-shrink: 0;
}

.rp-status-dot--ok {
  background-color: var(--color-green);
}

.rp-status-dot--degraded {
  background-color: var(--color-accent);
}

.rp-status-dot--error {
  background-color: var(--color-red);
}

.rp-status-dot--idle {
  background-color: var(--color-gray);
}

.rp-inline-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
}
</style>
