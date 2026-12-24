<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { FolderOpen, X } from 'lucide-vue-next'
import { api, type AccountItem, type DriveEntityDTO, type MountItem } from '../../api/client'
import {
  downloadPathState,
  loadDownloadPathSettings,
  rememberLastDownloadDir,
  resolveEffectiveDownloadDir
} from '../../utils/downloadPath'
import RpFileBrowserSheet, { type BrowserSelectedResult } from '../RpFileBrowserSheet.vue'
import RpSheet from '../RpSheet.vue'
import RpSwitch from '../RpSwitch.vue'

const props = defineProps<{
  open: boolean
  drives?: DriveEntityDTO[]
  accounts: AccountItem[]
  mounts: MountItem[]
}>()

const emit = defineEmits<{
  close: []
  created: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const busy = ref(false)
const taskBatchPaths = ref<string[]>([])
const taskPickedDirMode = ref(false)

const taskForm = reactive({
  accountId: '',
  direction: 'download' as 'upload' | 'download',
  localPath: '',
  vfsPath: '',
  sequentialPlay: false
})

type TaskPickerTarget =
  | 'task-dl-vfs-multi'
  | 'task-dl-local-dir'
  | 'task-up-local-multi'
  | 'task-up-vfs-dir'

const pickerState = reactive<{
  open: boolean
  target: TaskPickerTarget
  source: 'vfs' | 'local'
  mode: 'dir' | 'multi'
  initialPath: string
  title: string
  confirmLabel: string
}>({
  open: false,
  target: 'task-dl-vfs-multi',
  source: 'vfs',
  mode: 'multi',
  initialPath: '',
  title: '',
  confirmLabel: ''
})

const cloudOptions = computed(() => {
  const seen = new Set<string>()
  const list: Array<{ accountId: string; displayName: string }> = []
  for (const d of props.drives ?? []) {
    if (d.is_temp_share || !d.id || seen.has(d.id)) continue
    seen.add(d.id)
    list.push({
      accountId: d.id,
      displayName: d.name || d.driver_title || d.driver
    })
  }
  for (const a of props.accounts) {
    if (seen.has(a.id)) continue
    seen.add(a.id)
    list.push({
      accountId: a.id,
      displayName: `${a.label} (${a.driver})`
    })
  }
  return list
})

function mountRootForAccount(accId: string): string {
  const m = props.mounts.find((item) => item.account_id === accId && item.active)
  if (m) return m.vfs_path
  const anyM = props.mounts.find((item) => item.account_id === accId)
  return anyM ? anyM.vfs_path : '/'
}

function readableDriveName(accId?: string, vfsPath?: string): string {
  let matchedAccId = accId || ''
  if (!matchedAccId && vfsPath) {
    const clean = vfsPath.replace(/\\/g, '/')
    const m = props.mounts.find(
      (item) => clean === item.vfs_path || clean.startsWith(item.vfs_path + '/')
    )
    if (m) matchedAccId = m.account_id
  }
  if (matchedAccId) {
    const drv = props.drives?.find((d) => !d.is_temp_share && d.id === matchedAccId)
    if (drv) return drv.name || drv.driver_title || '我的网盘'
    const acc = props.accounts.find((a) => a.id === matchedAccId)
    if (acc) return acc.label || acc.driver
  }
  return '我的网盘'
}

function formatCloudLocation(vfsPath: string, accId?: string): string {
  const raw = (vfsPath || '').replace(/\\/g, '/').trim()
  const driveName = readableDriveName(accId, raw)
  if (!raw || raw === '/') {
    return `${driveName} / 根目录`
  }
  const sortedMounts = [...props.mounts].sort((a, b) => b.vfs_path.length - a.vfs_path.length)
  for (const m of sortedMounts) {
    const base = m.vfs_path.replace(/\/+$/, '')
    if (!base) continue
    if (raw === base) {
      return `${readableDriveName(m.account_id || accId)} / 根目录`
    }
    if (raw.startsWith(base + '/')) {
      const rel = raw.slice(base.length + 1)
      return `${readableDriveName(m.account_id || accId)} / ${rel}`
    }
  }
  const stripped = raw.replace(/^\/+/, '')
  return stripped ? `${driveName} / ${stripped}` : `${driveName} / 根目录`
}

function shortLeafName(p: string): string {
  const norm = p.replace(/\\/g, '/').replace(/\/+$/, '')
  const idx = norm.lastIndexOf('/')
  return idx >= 0 ? norm.slice(idx + 1) : norm
}

watch(
  () => props.open,
  async (isOpen) => {
    if (!isOpen) return
    const firstAcc = props.mounts[0]?.account_id || props.accounts[0]?.id || ''
    const rootVFS = mountRootForAccount(firstAcc)
    taskForm.accountId = firstAcc
    taskForm.direction = 'download'
    taskForm.localPath = resolveEffectiveDownloadDir()
    taskForm.vfsPath = rootVFS !== '/' ? rootVFS : '/'
    taskForm.sequentialPlay = false
    taskBatchPaths.value = []
    taskPickedDirMode.value = Boolean(taskForm.localPath)
    await loadDownloadPathSettings()
    if (props.open && taskForm.direction === 'download' && !taskForm.localPath.trim()) {
      taskForm.localPath = resolveEffectiveDownloadDir()
      taskPickedDirMode.value = Boolean(taskForm.localPath)
    }
  }
)

async function handleTaskDirectionChange() {
  taskBatchPaths.value = []
  taskForm.sequentialPlay = false
  if (taskForm.direction === 'download') {
    await loadDownloadPathSettings()
    taskForm.localPath = resolveEffectiveDownloadDir()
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

function openPicker(target: TaskPickerTarget) {
  pickerState.target = target
  switch (target) {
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
        taskForm.localPath.trim() || resolveEffectiveDownloadDir() || downloadPathState.last_download_dir || ''
      pickerState.title = '选择本地下载保存目录'
      pickerState.confirmLabel = '保存到此目录'
      break
    case 'task-up-local-multi':
      pickerState.source = 'local'
      pickerState.mode = 'multi'
      pickerState.initialPath = localStorage.getItem('rockpan_last_up_dir') || ''
      pickerState.title = '勾选待上传的本地文件或文件夹'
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
      rememberLastDownloadDir(res.currentPath)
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
        rememberLastDownloadDir(res.target_local_dir || cleanLocal)
        emit('close')
        emit('notify', 'success', `已批量加入 ${res.enqueued_count} 条断点下载任务`)
      } else {
        await api.createXferTask({
          account_id: taskForm.accountId,
          direction: 'download',
          local_path: cleanLocal,
          vfs_path: cleanVFS,
          sequential_play: taskForm.sequentialPlay || undefined
        })
        emit('close')
        emit('notify', 'success', '断点下载任务已加入队列')
      }
      emit('created')
    } catch (err) {
      emit('notify', 'error', err instanceof Error ? err.message : '创建下载任务失败')
    } finally {
      busy.value = false
    }
    return
  }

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
      emit('close')
      if (res.enqueued_count === 0 && (res.created_dirs ?? 0) > 0) {
        emit('notify', 'success', `已创建 ${res.created_dirs} 个云端目录`)
      } else if ((res.created_dirs ?? 0) > 0) {
        emit(
          'notify',
          'success',
          `已创建 ${res.created_dirs} 个目录并将 ${res.enqueued_count} 条上传任务加入队列`
        )
      } else {
        emit('notify', 'success', `已批量加入 ${res.enqueued_count} 条分片上传任务`)
      }
    } else {
      await api.createXferTask({
        account_id: taskForm.accountId,
        direction: 'upload',
        local_path: cleanLocal,
        vfs_path: cleanVFS
      })
      emit('close')
      emit('notify', 'success', '分片上传任务已加入队列')
    }
    emit('created')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '创建上传任务失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <RpSheet :open="open" title="新建批量或大文件断点传输" @close="emit('close')">
    <div>
      <label class="rp-label" for="tk-dir">传输方向</label>
      <select
        id="tk-dir"
        v-model="taskForm.direction"
        class="rp-select"
        @change="handleTaskDirectionChange"
      >
        <option value="download">批量/断点下载（云端挂载文件 → 本地目录 .part 续传）</option>
        <option value="upload">批量/分片上传（本地文件或文件夹 → 云端挂载目录，支持多层子目录与空目录）</option>
      </select>
    </div>

    <div>
      <label class="rp-label" for="tk-acc">所属网盘</label>
      <select id="tk-acc" v-model="taskForm.accountId" class="rp-select">
        <option v-for="opt in cloudOptions" :key="opt.accountId" :value="opt.accountId">
          {{ opt.displayName }}
        </option>
      </select>
    </div>

    <template v-if="taskForm.direction === 'download'">
      <div>
        <label class="rp-label" for="tk-vfs-dl">待下载的云端文件或目录</label>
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
                aria-label="清空已选云端条目"
                @click="clearTaskBatchSelection"
              >
                <X :size="14" :stroke-width="1.5" />
              </button>
            </div>
          </div>
          <div class="rp-picked-summary__chips">
            <span v-for="p in taskBatchPaths.slice(0, 4)" :key="p" class="rp-picked-chip">
              {{ shortLeafName(p) }}
            </span>
            <span v-if="taskBatchPaths.length > 4" class="rp-picked-chip">
              +{{ taskBatchPaths.length - 4 }} 项
            </span>
          </div>
        </div>
        <div v-else class="rp-picker-field">
          <div id="tk-vfs-dl" class="rp-location-pill" role="status">
            {{ formatCloudLocation(taskForm.vfsPath, taskForm.accountId) }}
          </div>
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
        <label class="rp-label" for="tk-local-dl">本地保存目录</label>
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

      <div v-if="taskBatchPaths.length === 0 && !taskPickedDirMode" class="rp-inline-toggle">
        <div>
          <div class="rp-label">边下边播优先模式</div>
          <div class="rp-hint">优先顺序拉取文件首部并预取尾部 1 MiB 索引，就绪后可立即调用外部播放器</div>
        </div>
        <RpSwitch v-model="taskForm.sequentialPlay" label="开启边下边播优先模式" />
      </div>
    </template>

    <template v-else>
      <div>
        <label class="rp-label" for="tk-local-up">待上传的本地文件或文件夹（支持多层子目录与空目录）</label>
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
            <span v-for="p in taskBatchPaths.slice(0, 4)" :key="p" class="rp-picked-chip">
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
        <label class="rp-label" for="tk-vfs-up">网盘上传目标目录</label>
        <div class="rp-picker-field">
          <div id="tk-vfs-up" class="rp-location-pill" role="status">
            {{ formatCloudLocation(taskForm.vfsPath, taskForm.accountId) }}
          </div>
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
      <button type="button" class="rp-btn rp-btn--ghost" @click="emit('close')">取消</button>
      <button type="button" class="rp-btn rp-btn--primary" :disabled="busy" @click="handleCreateTask">
        {{
          taskBatchPaths.length > 1 ? `批量入队 (${taskBatchPaths.length} 项)` : '加入传输队列'
        }}
      </button>
    </template>
  </RpSheet>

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
</template>

<style scoped>
.rp-inline-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
}

.rp-hint {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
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
  color: var(--color-accent-text);
}

.rp-location-pill {
  flex: 1;
  min-width: 0;
  min-height: 2.75rem;
  display: flex;
  align-items: center;
  padding: 0 var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-size: var(--text-callout);
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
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
</style>
