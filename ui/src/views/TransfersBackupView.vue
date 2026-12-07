<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import {
  ArrowDownToLine,
  ArrowUpFromLine,
  FolderOpen,
  FolderSync,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Send,
  Trash2,
  X
} from 'lucide-vue-next'
import {
  api,
  type AccountItem,
  type BackupJobItem,
  type MountItem,
  type XferTaskItem
} from '../api/client'
import RpFileBrowserSheet, {
  type BrowserSelectedResult
} from '../components/RpFileBrowserSheet.vue'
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
  direction: 'download' as 'upload' | 'download',
  localPath: '',
  vfsPath: '',
  sequentialPlay: false
})

const taskBatchPaths = ref<string[]>([])
const taskPickedDirMode = ref(false)

type PickerTarget =
  | 'backup-local-dir'
  | 'backup-remote-dir'
  | 'task-dl-vfs-multi'
  | 'task-dl-local-dir'
  | 'task-up-local-multi'
  | 'task-up-vfs-dir'

const pickerState = reactive<{
  open: boolean
  target: PickerTarget
  source: 'vfs' | 'local'
  mode: 'dir' | 'multi'
  initialPath: string
  title: string
  confirmLabel: string
}>({
  open: false,
  target: 'backup-local-dir',
  source: 'local',
  mode: 'dir',
  initialPath: '',
  title: '',
  confirmLabel: ''
})

let pollTimer: number | null = null

const runningOrQueuedCount = computed(
  () => tasks.value.filter((t) => t.status === 'running' || t.status === 'queued').length
)

const hasDoneTasks = computed(() => tasks.value.some((t) => t.status === 'done'))

function mountRootForAccount(accId: string): string {
  const m = props.mounts.find((item) => item.account_id === accId && item.active)
  if (m) return m.vfs_path
  const anyM = props.mounts.find((item) => item.account_id === accId)
  return anyM ? anyM.vfs_path : '/'
}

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
  const rootVFS = mountRootForAccount(firstAcc)
  taskForm.accountId = firstAcc
  taskForm.direction = 'download'
  taskForm.localPath = localStorage.getItem('rockpan_last_dl_dir') || ''
  taskForm.vfsPath = rootVFS !== '/' ? rootVFS : '/'
  taskForm.sequentialPlay = false
  taskBatchPaths.value = []
  taskPickedDirMode.value = Boolean(taskForm.localPath)
  showTaskSheet.value = true
}

function handleTaskDirectionChange() {
  taskBatchPaths.value = []
  taskForm.sequentialPlay = false
  if (taskForm.direction === 'download') {
    taskForm.localPath = localStorage.getItem('rockpan_last_dl_dir') || ''
    taskForm.vfsPath = mountRootForAccount(taskForm.accountId)
    taskPickedDirMode.value = Boolean(taskForm.localPath)
  } else {
    taskForm.localPath = ''
    taskForm.vfsPath = mountRootForAccount(taskForm.accountId)
    taskPickedDirMode.value = taskForm.vfsPath !== '/'
  }
}

function clearTaskBatchSelection() {
  taskBatchPaths.value = []
}

function openPicker(target: PickerTarget) {
  pickerState.target = target
  switch (target) {
    case 'backup-local-dir':
      pickerState.source = 'local'
      pickerState.mode = 'dir'
      pickerState.initialPath = backupForm.localDir.trim()
      pickerState.title = '选择本地待备份源文件夹'
      pickerState.confirmLabel = '使用此本地目录'
      break
    case 'backup-remote-dir':
      pickerState.source = 'vfs'
      pickerState.mode = 'dir'
      pickerState.initialPath =
        backupForm.remoteVFSDir.trim() || mountRootForAccount(backupForm.accountId)
      pickerState.title = '选择云端备份目标目录'
      pickerState.confirmLabel = '使用此云端目录'
      break
    case 'task-dl-vfs-multi':
      pickerState.source = 'vfs'
      pickerState.mode = 'multi'
      pickerState.initialPath = mountRootForAccount(taskForm.accountId)
      pickerState.title = '勾选待下载的云端文件或单层目录'
      pickerState.confirmLabel = '确认加入待下载列表'
      break
    case 'task-dl-local-dir':
      pickerState.source = 'local'
      pickerState.mode = 'dir'
      pickerState.initialPath =
        taskForm.localPath.trim() || localStorage.getItem('rockpan_last_dl_dir') || ''
      pickerState.title = '选择本地下载保存目录'
      pickerState.confirmLabel = '保存到此目录'
      break
    case 'task-up-local-multi':
      pickerState.source = 'local'
      pickerState.mode = 'multi'
      pickerState.initialPath = localStorage.getItem('rockpan_last_up_dir') || ''
      pickerState.title = '勾选待上传的本地文件或单层目录'
      pickerState.confirmLabel = '确认加入待上传列表'
      break
    case 'task-up-vfs-dir':
      pickerState.source = 'vfs'
      pickerState.mode = 'dir'
      pickerState.initialPath =
        taskForm.vfsPath.trim() || mountRootForAccount(taskForm.accountId)
      pickerState.title = '选择云端上传目标目录'
      pickerState.confirmLabel = '上传到此云端目录'
      break
  }
  pickerState.open = true
}

function handlePickerConfirm(res: BrowserSelectedResult) {
  pickerState.open = false
  switch (pickerState.target) {
    case 'backup-local-dir':
      backupForm.localDir = res.currentPath
      break
    case 'backup-remote-dir':
      backupForm.remoteVFSDir = res.currentPath
      if (res.accountId) {
        backupForm.accountId = res.accountId
      }
      break
    case 'task-dl-vfs-multi':
      taskBatchPaths.value = res.paths
      if (res.paths.length === 1) {
        taskForm.vfsPath = res.paths[0]
      }
      if (res.accountId) {
        taskForm.accountId = res.accountId
      }
      break
    case 'task-dl-local-dir':
      taskForm.localPath = res.currentPath
      taskPickedDirMode.value = true
      localStorage.setItem('rockpan_last_dl_dir', res.currentPath)
      break
    case 'task-up-local-multi':
      taskBatchPaths.value = res.paths
      if (res.paths.length === 1) {
        taskForm.localPath = res.paths[0]
      }
      if (res.currentPath) {
        localStorage.setItem('rockpan_last_up_dir', res.currentPath)
      }
      break
    case 'task-up-vfs-dir':
      taskForm.vfsPath = res.currentPath
      taskPickedDirMode.value = true
      if (res.accountId) {
        taskForm.accountId = res.accountId
      }
      break
  }
}

function shortLeafName(p: string): string {
  const norm = p.replace(/\\/g, '/').replace(/\/+$/, '')
  const idx = norm.lastIndexOf('/')
  return idx >= 0 ? norm.slice(idx + 1) : norm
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
  if (!taskForm.accountId) {
    emit('notify', 'warn', '请先选择所属网盘账号')
    return
  }
  const cleanLocal = taskForm.localPath.trim()
  const cleanVFS = taskForm.vfsPath.trim()

  if (taskForm.direction === 'download') {
    const sources = taskBatchPaths.value.length > 0 ? taskBatchPaths.value : cleanVFS ? [cleanVFS] : []
    if (sources.length === 0 || !cleanLocal) {
      emit('notify', 'warn', '请浏览勾选待下载的云端文件，并指定本地保存目录')
      return
    }
    busy.value = true
    try {
      if (taskBatchPaths.value.length > 0 || taskPickedDirMode.value) {
        const res = await api.createXferBatch({
          account_id: taskForm.accountId,
          direction: 'download',
          vfs_paths: sources,
          target_local_dir: cleanLocal
        })
        localStorage.setItem('rockpan_last_dl_dir', cleanLocal)
        showTaskSheet.value = false
        emit('notify', 'success', `已批量加入 ${res.enqueued_count} 条断点下载任务`)
      } else {
        await api.createXferTask({
          account_id: taskForm.accountId,
          direction: 'download',
          local_path: cleanLocal,
          vfs_path: cleanVFS,
          sequential_play: taskForm.sequentialPlay || undefined
        })
        showTaskSheet.value = false
        emit('notify', 'success', '断点下载任务已加入队列')
      }
      await loadData(true)
    } catch (err) {
      emit('notify', 'error', err instanceof Error ? err.message : '创建下载任务失败')
    } finally {
      busy.value = false
    }
    return
  }

  // 上传方向：支持多选本地文件/单层目录批量上传到目标云端目录，也保留单文件精确路径上传。
  const localSources =
    taskBatchPaths.value.length > 0 ? taskBatchPaths.value : cleanLocal ? [cleanLocal] : []
  if (localSources.length === 0 || !cleanVFS) {
    emit('notify', 'warn', '请浏览勾选待上传的本地文件，并指定网盘目标目录')
    return
  }
  busy.value = true
  try {
    if (taskBatchPaths.value.length > 0 || taskPickedDirMode.value || cleanVFS.endsWith('/')) {
      const res = await api.createXferBatch({
        account_id: taskForm.accountId,
        direction: 'upload',
        local_paths: localSources,
        target_vfs_dir: cleanVFS
      })
      showTaskSheet.value = false
      emit('notify', 'success', `已批量加入 ${res.enqueued_count} 条分片上传任务`)
    } else {
      await api.createXferTask({
        account_id: taskForm.accountId,
        direction: 'upload',
        local_path: cleanLocal,
        vfs_path: cleanVFS
      })
      showTaskSheet.value = false
      emit('notify', 'success', '分片上传任务已加入队列')
    }
    await loadData(true)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '创建上传任务失败')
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

async function handlePlayTask(t: XferTaskItem) {
  try {
    const res = await api.openExternalPlayer({ xfer_task_id: t.id })
    if (!res.launched && res.stream_url) {
      try {
        await navigator.clipboard.writeText(res.stream_url)
        emit('notify', 'info', `${res.message}（已复制 6 小时 HMAC 流地址到剪贴板）`)
      } catch {
        emit('notify', 'info', `${res.message}：${res.stream_url}`)
      }
    } else {
      emit('notify', 'success', res.message)
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '唤起外部播放器失败')
  }
}

async function handlePushTaskToRPC(t: XferTaskItem) {
  if (!t.vfs_path) return
  try {
    const res = await api.pushExternalRPC({ vfs_path: t.vfs_path })
    emit('notify', 'success', `已通过本机 HMAC 流推送至 ${res.endpoint}`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '推送 Aria2 / Motrix RPC 失败')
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
              <span
                v-if="t.direction === 'download' && t.playable && t.status !== 'done'"
                class="rp-playable-badge"
              >
                边下边播就绪
              </span>
            </div>
            <div class="rp-task-item__meta">
              {{ formatBytes(t.done_bytes) }} / {{ formatBytes(t.total_bytes) }}
              ({{ progressPercent(t) }}%)
              <template v-if="t.speed_bps && t.speed_bps > 0">
                · {{ formatBytes(t.speed_bps) }}/s
              </template>
              · {{ statusLabelForTask(t) }}
            </div>
          </div>

          <div class="rp-task-item__actions">
            <button
              v-if="t.direction === 'download' && (t.playable || t.status === 'done')"
              type="button"
              class="rp-btn rp-btn--secondary"
              :aria-label="`使用外部播放器播放 ${t.id}`"
              @click="handlePlayTask(t)"
            >
              <Play :size="14" :stroke-width="1.6" />
              <span>播放</span>
            </button>
            <button
              v-if="t.direction === 'download' && t.vfs_path"
              type="button"
              class="rp-btn rp-btn--ghost"
              :aria-label="`推送 ${t.id} 至 Aria2 / Motrix`"
              title="推送至 Aria2 / Motrix"
              @click="handlePushTaskToRPC(t)"
            >
              <Send :size="14" :stroke-width="1.5" />
            </button>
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
        <label class="rp-label" for="bk-local">本地源文件夹路径</label>
        <div class="rp-picker-field">
          <input
            id="bk-local"
            v-model="backupForm.localDir"
            class="rp-input"
            placeholder="点击右侧浏览选择，或手动输入本地绝对路径"
          />
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-picker-field__btn"
            @click="openPicker('backup-local-dir')"
          >
            <FolderOpen :size="15" :stroke-width="1.5" />
            <span>浏览选择…</span>
          </button>
        </div>
      </div>

      <div>
        <label class="rp-label" for="bk-remote">网盘挂载目标目录（可浏览选择后在末尾追加新子目录名）</label>
        <div class="rp-picker-field">
          <input
            id="bk-remote"
            v-model="backupForm.remoteVFSDir"
            class="rp-input"
            placeholder="例如：/z-a1b2/BackupNotes"
          />
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-picker-field__btn"
            @click="openPicker('backup-remote-dir')"
          >
            <FolderOpen :size="15" :stroke-width="1.5" />
            <span>浏览云端…</span>
          </button>
        </div>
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

    <!-- 新建批量/单文件上传与断点下载 Sheet -->
    <RpSheet :open="showTaskSheet" title="新建批量或大文件断点传输" @close="showTaskSheet = false">
      <div>
        <label class="rp-label" for="tk-dir">传输方向</label>
        <select
          id="tk-dir"
          v-model="taskForm.direction"
          class="rp-select"
          @change="handleTaskDirectionChange"
        >
          <option value="download">批量/断点下载（云端挂载文件 → 本地目录 .part 续传）</option>
          <option value="upload">批量/分片上传（本地文件或单层目录 → 云端挂载目录）</option>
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

      <template v-if="taskForm.direction === 'download'">
        <div>
          <label class="rp-label" for="tk-vfs-dl">待下载的云端文件或单层目录</label>
          <div v-if="taskBatchPaths.length > 0" class="rp-picked-summary">
            <div class="rp-picked-summary__top">
              <span class="rp-picked-summary__count">
                已勾选 {{ taskBatchPaths.length }} 项云端条目
              </span>
              <div class="rp-picked-summary__actions">
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary"
                  @click="openPicker('task-dl-vfs-multi')"
                >
                  <FolderOpen :size="14" :stroke-width="1.5" />
                  <span>重新勾选…</span>
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--ghost"
                  aria-label="清空已选云端条目并改回手动输入"
                  @click="clearTaskBatchSelection"
                >
                  <X :size="14" :stroke-width="1.5" />
                </button>
              </div>
            </div>
            <div class="rp-picked-summary__chips">
              <span
                v-for="p in taskBatchPaths.slice(0, 4)"
                :key="p"
                class="rp-picked-chip"
              >
                {{ shortLeafName(p) }}
              </span>
              <span v-if="taskBatchPaths.length > 4" class="rp-picked-chip">
                +{{ taskBatchPaths.length - 4 }} 项
              </span>
            </div>
          </div>
          <div v-else class="rp-picker-field">
            <input
              id="tk-vfs-dl"
              v-model="taskForm.vfsPath"
              class="rp-input"
              placeholder="点击右侧浏览多选云端文件，或手动输入 VFS 路径"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-picker-field__btn"
              @click="openPicker('task-dl-vfs-multi')"
            >
              <FolderOpen :size="15" :stroke-width="1.5" />
              <span>浏览勾选…</span>
            </button>
          </div>
        </div>

        <div>
          <label class="rp-label" for="tk-local-dl">本地保存目录（高级模式也可手动填完整目标文件路径）</label>
          <div class="rp-picker-field">
            <input
              id="tk-local-dl"
              v-model="taskForm.localPath"
              class="rp-input"
              placeholder="点击右侧选择本地保存文件夹"
              @input="taskPickedDirMode = false"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-picker-field__btn"
              @click="openPicker('task-dl-local-dir')"
            >
              <FolderOpen :size="15" :stroke-width="1.5" />
              <span>浏览选择…</span>
            </button>
          </div>
        </div>

        <div
          v-if="taskBatchPaths.length === 0 && !taskPickedDirMode"
          class="rp-inline-toggle"
        >
          <div>
            <div class="rp-label">边下边播优先模式</div>
            <div class="rp-hint">优先顺序拉取文件首部并预取尾部 1 MiB 索引，就绪后可立即调用外部播放器</div>
          </div>
          <RpSwitch v-model="taskForm.sequentialPlay" label="开启边下边播优先模式" />
        </div>
      </template>

      <template v-else>
        <div>
          <label class="rp-label" for="tk-local-up">待上传的本地文件或单层目录</label>
          <div v-if="taskBatchPaths.length > 0" class="rp-picked-summary">
            <div class="rp-picked-summary__top">
              <span class="rp-picked-summary__count">
                已勾选 {{ taskBatchPaths.length }} 项本地条目
              </span>
              <div class="rp-picked-summary__actions">
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary"
                  @click="openPicker('task-up-local-multi')"
                >
                  <FolderOpen :size="14" :stroke-width="1.5" />
                  <span>重新勾选…</span>
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--ghost"
                  aria-label="清空已选本地条目并改回手动输入"
                  @click="clearTaskBatchSelection"
                >
                  <X :size="14" :stroke-width="1.5" />
                </button>
              </div>
            </div>
            <div class="rp-picked-summary__chips">
              <span
                v-for="p in taskBatchPaths.slice(0, 4)"
                :key="p"
                class="rp-picked-chip"
              >
                {{ shortLeafName(p) }}
              </span>
              <span v-if="taskBatchPaths.length > 4" class="rp-picked-chip">
                +{{ taskBatchPaths.length - 4 }} 项
              </span>
            </div>
          </div>
          <div v-else class="rp-picker-field">
            <input
              id="tk-local-up"
              v-model="taskForm.localPath"
              class="rp-input"
              placeholder="点击右侧浏览多选本地文件，或手动输入绝对路径"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-picker-field__btn"
              @click="openPicker('task-up-local-multi')"
            >
              <FolderOpen :size="15" :stroke-width="1.5" />
              <span>浏览勾选…</span>
            </button>
          </div>
        </div>

        <div>
          <label class="rp-label" for="tk-vfs-up">网盘上传目标目录（VFS Path）</label>
          <div class="rp-picker-field">
            <input
              id="tk-vfs-up"
              v-model="taskForm.vfsPath"
              class="rp-input"
              placeholder="点击右侧选择云端目标目录"
              @input="taskPickedDirMode = false"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-picker-field__btn"
              @click="openPicker('task-up-vfs-dir')"
            >
              <FolderOpen :size="15" :stroke-width="1.5" />
              <span>浏览云端…</span>
            </button>
          </div>
        </div>
      </template>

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
          {{
            taskBatchPaths.length > 1
              ? `批量入队 (${taskBatchPaths.length} 项)`
              : '加入传输队列'
          }}
        </button>
      </template>
    </RpSheet>

    <!-- 可复用云端 / 本地安全目录与多文件选择器 Sheet -->
    <RpFileBrowserSheet
      :open="pickerState.open"
      :source="pickerState.source"
      :mode="pickerState.mode"
      :initial-path="pickerState.initialPath"
      :title="pickerState.title"
      :confirm-label="pickerState.confirmLabel"
      @close="pickerState.open = false"
      @confirm="handlePickerConfirm"
    />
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

.rp-picker-field {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-picker-field__btn {
  flex-shrink: 0;
  white-space: nowrap;
}

.rp-picked-summary {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-picked-summary__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-picked-summary__count {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-accent);
}

.rp-picked-summary__actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-picked-summary__chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-picked-chip {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  max-width: 14rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-playable-badge {
  flex-shrink: 0;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-green-tint);
  color: var(--color-green);
  font-size: var(--text-caption);
  font-weight: 600;
}
</style>
