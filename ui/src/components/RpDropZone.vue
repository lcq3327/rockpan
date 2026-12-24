<script lang="ts">
const SUPPORTED_SHARE_DOMAIN_SUFFIXES = [
  'pan.quark.cn',
  'drive.uc.cn',
  'fast.uc.cn',
  'alipan.com',
  'aliyundrive.com',
  'pan.xunlei.com',
  'pan.baidu.com',
  'cloud.189.cn',
  '139.com',
  'wo.cn',
  'drive.google.com'
]

const URL_EXTRACT_RE = /https?:\/\/[A-Za-z0-9\-._~:/?#[\]@!$&'()*+,;=%]+/g

export interface ShareTriggerPayload {
  rawText: string
  passcode: string
  displayName?: string
  source: 'paste' | 'drop'
}

export function containsSupportedShareLink(rawText: string): boolean {
  const trimmed = rawText.trim()
  if (!trimmed) return false
  const matches = trimmed.match(URL_EXTRACT_RE)
  if (!matches) return false
  for (const raw of matches) {
    const cleaned = raw.replace(/[.,;，。；！!]+$/, '')
    try {
      const u = new URL(cleaned)
      const host = u.hostname.toLowerCase()
      if (
        SUPPORTED_SHARE_DOMAIN_SUFFIXES.some(
          (suffix) => host === suffix || host.endsWith(`.${suffix}`)
        )
      ) {
        return true
      }
    } catch {
      // 忽略格式不完整的 URL 片段
    }
  }
  return false
}

export function isSupportedQRImageFile(file: File): boolean {
  const mime = (file.type || '').toLowerCase()
  if (mime === 'image/png' || mime === 'image/jpeg' || mime === 'image/gif') {
    return true
  }
  return /\.(png|jpe?g|gif)$/i.test(file.name || '')
}
</script>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { ArrowUpFromLine, File as FileIcon, FolderOpen, QrCode } from 'lucide-vue-next'
import { api, type AccountItem, type DriveEntityDTO, type MountItem } from '../api/client'
import {
  captureDroppedItems,
  useLocalUploadQueue,
  type CapturedDropPayload
} from '../composables/useLocalUploadQueue'
import RpFileBrowserSheet, { type BrowserSelectedResult } from './RpFileBrowserSheet.vue'
import RpSheet from './RpSheet.vue'

interface PendingDropFile {
  name: string
  size: number
  nativePath: string
}

const MAX_QR_BYTES = 10 * 1024 * 1024

const props = withDefaults(
  defineProps<{
    accounts: AccountItem[]
    mounts: MountItem[]
    drives?: DriveEntityDTO[]
  }>(),
  {
    drives: () => []
  }
)

const localUploads = useLocalUploadQueue()
const pendingCaptured = ref<CapturedDropPayload | null>(null)

const emit = defineEmits<{
  shareDetected: [payload: ShareTriggerPayload]
  uploaded: [enqueuedCount: number]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const dragDepth = ref(0)
const isDragging = computed(() => dragDepth.value > 0)
const decodingQR = ref(false)

const showUploadSheet = ref(false)
const submittingUpload = ref(false)
const pendingFiles = ref<PendingDropFile[]>([])
const pickedOverridePaths = ref<string[]>([])

const uploadForm = reactive({
  accountId: '',
  targetVFSDir: '',
  localSourceDir: ''
})

const pickerState = reactive<{
  open: boolean
  target: 'vfs-dir' | 'local-dir' | 'local-multi'
  source: 'vfs' | 'local'
  mode: 'dir' | 'multi'
  initialPath: string
  title: string
  confirmLabel: string
}>({
  open: false,
  target: 'vfs-dir',
  source: 'vfs',
  mode: 'dir',
  initialPath: '/',
  title: '',
  confirmLabel: ''
})

const activeMounts = computed(() => props.mounts.filter((m) => m.active))
const activeWritableMounts = computed(() => activeMounts.value.filter((m) => !m.read_only))

const allHaveNativePaths = computed(
  () =>
    pendingFiles.value.length > 0 &&
    pendingFiles.value.every((item) => item.nativePath.trim().length > 0)
)

const resolvedUploadLocalPaths = computed<string[]>(() => {
  if (pickedOverridePaths.value.length > 0) {
    return pickedOverridePaths.value
  }
  if (allHaveNativePaths.value) {
    return pendingFiles.value.map((f) => f.nativePath.trim())
  }
  const dir = uploadForm.localSourceDir.trim()
  if (!dir) return []
  return pendingFiles.value.map((f) => joinLocalPath(dir, f.name))
})

function joinLocalPath(dir: string, leafName: string): string {
  const cleanDir = dir.replace(/[/\\]+$/, '')
  const sep = cleanDir.includes('\\') || /^[A-Za-z]:/.test(cleanDir) ? '\\' : '/'
  return `${cleanDir}${sep}${leafName}`
}

function hasSupportedDragPayload(dt: DataTransfer | null): boolean {
  if (!dt) return false
  const types = Array.from(dt.types || [])
  return types.includes('Files') || types.includes('text/plain') || types.includes('text/uri-list')
}

function isHandledByNestedDropTarget(ev: DragEvent): boolean {
  const target = ev.target as HTMLElement | null
  return Boolean(
    target?.closest(
      '.rp-root__card, .rp-root__list-row, .rp-sidebar__drive-row, .rp-tree-node__row, .rp-sidebar__fav-row'
    )
  )
}

function handleWindowDragEnter(ev: DragEvent) {
  if (ev.defaultPrevented || isHandledByNestedDropTarget(ev)) return
  if (!hasSupportedDragPayload(ev.dataTransfer)) return
  ev.preventDefault()
  dragDepth.value += 1
}

function handleWindowDragOver(ev: DragEvent) {
  if (ev.defaultPrevented || isHandledByNestedDropTarget(ev)) {
    dragDepth.value = 0
    return
  }
  if (!hasSupportedDragPayload(ev.dataTransfer)) return
  ev.preventDefault()
  if (ev.dataTransfer) {
    ev.dataTransfer.dropEffect = 'copy'
  }
  if (dragDepth.value === 0) {
    dragDepth.value = 1
  }
}

function handleWindowDragLeave(ev: DragEvent) {
  if (dragDepth.value <= 0) return
  ev.preventDefault()
  dragDepth.value = Math.max(0, dragDepth.value - 1)
}

function resetDragOverlay() {
  dragDepth.value = 0
}

async function handleWindowDrop(ev: DragEvent) {
  dragDepth.value = 0
  if (ev.defaultPrevented || isHandledByNestedDropTarget(ev)) return
  if (!hasSupportedDragPayload(ev.dataTransfer)) return
  ev.preventDefault()

  const dt = ev.dataTransfer
  if (!dt) return

  // 必须在任何 await 之前同步捕获 DataTransferItemList，防止浏览器回收导致文件夹读取为空。
  const captured = captureDroppedItems(dt)
  const files = Array.from(dt.files || [])
  if (!captured && files.length === 0) {
    const droppedText = (dt.getData('text/plain') || dt.getData('text/uri-list') || '').trim()
    if (!droppedText) return
    if (containsSupportedShareLink(droppedText)) {
      emit('shareDetected', {
        rawText: droppedText,
        passcode: '',
        source: 'drop'
      })
      return
    }
    emit('notify', 'warn', '拖入的文本中未识别到受支持的九大网盘分享链接')
    return
  }

  // 单张 PNG/JPEG/GIF 图片优先尝试作为网盘分享二维码本机纯内存解码
  if (!captured?.hasDirectory && files.length === 1 && isSupportedQRImageFile(files[0]) && files[0].size > 0) {
    if (files[0].size <= MAX_QR_BYTES) {
      decodingQR.value = true
      try {
        const qrRes = await api.decodeShareQR(files[0])
        emit('shareDetected', {
          rawText: qrRes.raw_text,
          passcode: qrRes.detected.passcode || '',
          displayName: qrRes.detected.display_name,
          source: 'drop'
        })
        return
      } catch (err) {
        const msg = err instanceof Error ? err.message : '未识别到分享二维码'
        // 若确实是二维码但非受支持网盘，或当前没有活跃可写挂载点，则直接提示识别结果
        if (msg.includes('暂不支持识别分享域名') || activeWritableMounts.value.length === 0) {
          emit('notify', 'warn', msg)
          return
        }
        // 否则（如普通照片未检出二维码且存在活跃可写挂载盘），继续分流到快速上传确认 Sheet
      } finally {
        decodingQR.value = false
      }
    } else if (activeWritableMounts.value.length === 0) {
      emit('notify', 'warn', '二维码图片大小超过 10 MiB 安全上限（如需上传大图请先激活挂载点）')
      return
    }
  }

  openQuickUploadForFiles(files, captured)
}

function openQuickUploadForFiles(files: File[], captured: CapturedDropPayload | null = null) {
  if (activeMounts.value.length === 0) {
    emit(
      'notify',
      'warn',
      '当前暂无活跃挂载点 — 请先在「账号与挂载」激活目标网盘后再拖入本地文件上传'
    )
    return
  }
  if (activeWritableMounts.value.length === 0) {
    emit('notify', 'warn', '当前活跃挂载点均为只读模式，无法拖入上传文件')
    return
  }

  const firstMount = activeWritableMounts.value[0]
  pendingCaptured.value = captured
  if (files.length > 0) {
    pendingFiles.value = files.map((f) => {
      const maybeNative = (f as File & { path?: string }).path
      return {
        name: f.name,
        size: f.size,
        nativePath: typeof maybeNative === 'string' ? maybeNative : ''
      }
    })
  } else if (captured) {
    pendingFiles.value = captured.sourceRoots.map((name) => ({
      name,
      size: 0,
      nativePath: ''
    }))
  } else {
    pendingFiles.value = []
  }
  pickedOverridePaths.value = []
  uploadForm.accountId = firstMount.account_id
  uploadForm.targetVFSDir = firstMount.vfs_path
  uploadForm.localSourceDir =
    localStorage.getItem('rockpan_last_drop_local_dir') ||
    localStorage.getItem('rockpan_last_dl_dir') ||
    ''
  showUploadSheet.value = true
}

function handleSelectActiveMount(mountId: string) {
  const matched = activeWritableMounts.value.find((m) => m.id === mountId)
  if (!matched) return
  uploadForm.accountId = matched.account_id
  uploadForm.targetVFSDir = matched.vfs_path
}

function openVFSTargetPicker() {
  pickerState.target = 'vfs-dir'
  pickerState.source = 'vfs'
  pickerState.mode = 'dir'
  pickerState.initialPath = uploadForm.targetVFSDir || '/'
  pickerState.title = '选择上传目标云端目录'
  pickerState.confirmLabel = '上传到此云端目录'
  pickerState.open = true
}

function openLocalDirPicker() {
  pickerState.target = 'local-dir'
  pickerState.source = 'local'
  pickerState.mode = 'dir'
  pickerState.initialPath = uploadForm.localSourceDir || ''
  pickerState.title = '定位拖入文件所在的本地文件夹'
  pickerState.confirmLabel = '确认该本地目录'
  pickerState.open = true
}

function openLocalMultiPicker() {
  pickerState.target = 'local-multi'
  pickerState.source = 'local'
  pickerState.mode = 'multi'
  pickerState.initialPath = uploadForm.localSourceDir || ''
  pickerState.title = '重新浏览并勾选待上传本地文件'
  pickerState.confirmLabel = '使用所选文件'
  pickerState.open = true
}

function handleBrowserConfirm(res: BrowserSelectedResult) {
  pickerState.open = false
  if (pickerState.target === 'vfs-dir') {
    uploadForm.targetVFSDir = res.currentPath
    if (res.accountId) {
      uploadForm.accountId = res.accountId
    }
    return
  }
  if (pickerState.target === 'local-dir') {
    uploadForm.localSourceDir = res.currentPath
    pickedOverridePaths.value = []
    localStorage.setItem('rockpan_last_drop_local_dir', res.currentPath)
    return
  }
  if (pickerState.target === 'local-multi' && res.paths.length > 0) {
    pickedOverridePaths.value = res.paths
    if (res.currentPath) {
      uploadForm.localSourceDir = res.currentPath
      localStorage.setItem('rockpan_last_drop_local_dir', res.currentPath)
    }
  }
}

async function handleConfirmQuickUpload() {
  if (!uploadForm.targetVFSDir || uploadForm.targetVFSDir === '/') {
    emit('notify', 'warn', '请选择具体的目标云端网盘目录')
    return
  }

  // 标准 WebView2 / 浏览器拖入已同步捕获 FileSystemEntry 时，直接走本地实时上传队列，无需手动输入本地目录。
  if (pendingCaptured.value && pickedOverridePaths.value.length === 0 && !allHaveNativePaths.value) {
    const targetVFS = uploadForm.targetVFSDir.replace(/\/+$/, '') || '/'
    const matchedMount = activeWritableMounts.value.find(
      (m) => targetVFS === m.vfs_path || targetVFS.startsWith(`${m.vfs_path}/`)
    )
    const targetAccountId = matchedMount?.account_id || uploadForm.accountId
    const targetDrive =
      props.drives.find((d) => d.id === targetAccountId) ??
      ({
        id: targetAccountId,
        name: matchedMount?.account_label || matchedMount?.driver || '目标网盘',
        driver: matchedMount?.driver || '',
        driver_title: matchedMount?.driver || '',
        status: 'ok',
        is_temp_share: false,
        read_only: Boolean(matchedMount?.read_only)
      } as DriveEntityDTO)
    let relDir = '/'
    if (matchedMount && targetVFS.length > matchedMount.vfs_path.length) {
      relDir = targetVFS.slice(matchedMount.vfs_path.length)
      if (!relDir.startsWith('/')) relDir = `/${relDir}`
    }
    const captured = pendingCaptured.value
    pendingCaptured.value = null
    showUploadSheet.value = false
    const task = localUploads.enqueueCapturedUpload({
      drive: targetDrive,
      targetDir: relDir,
      captured
    })
    if (task) {
      emit('uploaded', Math.max(1, task.totalFiles || task.totalDirs))
    }
    return
  }

  const localPaths = resolvedUploadLocalPaths.value
  if (localPaths.length === 0) {
    emit('notify', 'info', '请先选择拖入文件所在的本地文件夹以完成零拷贝路径绑定')
    openLocalDirPicker()
    return
  }

  submittingUpload.value = true
  try {
    if (uploadForm.localSourceDir.trim()) {
      localStorage.setItem('rockpan_last_drop_local_dir', uploadForm.localSourceDir.trim())
    }
    const res = await api.createXferBatch({
      account_id: uploadForm.accountId || undefined,
      direction: 'upload',
      local_paths: localPaths,
      target_vfs_dir: uploadForm.targetVFSDir
    })
    pendingCaptured.value = null
    showUploadSheet.value = false
    if (res.enqueued_count === 0 && (res.created_dirs ?? 0) > 0) {
      emit(
        'notify',
        'success',
        `已在云端创建 ${res.created_dirs} 个目录（目标：${uploadForm.targetVFSDir}）`
      )
    } else if ((res.created_dirs ?? 0) > 0) {
      emit(
        'notify',
        'success',
        `已创建 ${res.created_dirs} 个目录并将 ${res.enqueued_count} 个文件加入上传队列（目标：${uploadForm.targetVFSDir}）`
      )
    } else {
      emit(
        'notify',
        'success',
        `已将 ${res.enqueued_count} 个文件加入上传队列（目标：${uploadForm.targetVFSDir}）`
      )
    }
    emit('uploaded', res.enqueued_count)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '快速上传入队失败')
  } finally {
    submittingUpload.value = false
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

onMounted(() => {
  window.addEventListener('dragenter', handleWindowDragEnter)
  window.addEventListener('dragover', handleWindowDragOver)
  window.addEventListener('dragleave', handleWindowDragLeave)
  window.addEventListener('drop', handleWindowDrop)
  window.addEventListener('blur', resetDragOverlay)
})

onUnmounted(() => {
  window.removeEventListener('dragenter', handleWindowDragEnter)
  window.removeEventListener('dragover', handleWindowDragOver)
  window.removeEventListener('dragleave', handleWindowDragLeave)
  window.removeEventListener('drop', handleWindowDrop)
  window.removeEventListener('blur', resetDragOverlay)
})
</script>

<template>
  <!-- 全窗口高亮内缩拖拽投放引导层 -->
  <div
    v-if="isDragging || decodingQR"
    class="rp-dropzone-overlay"
    role="region"
    aria-label="全局拖拽投放识别区"
  >
    <div class="rp-dropzone-frame">
      <div class="rp-dropzone-icons">
        <span class="rp-dropzone-pill">
          <QrCode :size="22" :stroke-width="1.5" />
        </span>
        <span v-if="activeWritableMounts.length > 0" class="rp-dropzone-pill">
          <ArrowUpFromLine :size="22" :stroke-width="1.5" />
        </span>
      </div>
      <h2 class="rp-dropzone-title">
        {{ decodingQR ? '正在本机内存识别分享二维码…' : '松开以识别分享二维码或快速上传' }}
      </h2>
      <p class="rp-dropzone-desc">
        拖入分享二维码图片 / 网盘口令文本将自动跳转解析；
        <template v-if="activeWritableMounts.length > 0">
          拖入普通本地文件将弹出云端上传确认（当前活跃可写挂载 {{ activeWritableMounts.length }} 个）。
        </template>
        <template v-else>
          全程 100% 本机纯内存解码，零外部上传。
        </template>
      </p>
    </div>
  </div>

  <!-- 拖入普通本地文件后的快速上传确认 Sheet -->
  <RpSheet
    :open="showUploadSheet"
    :title="`快速上传至云端（共 ${
      pickedOverridePaths.length > 0 ? pickedOverridePaths.length : pendingFiles.length
    } 项）`"
    @close="showUploadSheet = false"
  >
    <div class="rp-drop-sheet-stack">
      <div>
        <span class="rp-label">待上传文件预览</span>
        <div class="rp-drop-filelist">
          <template v-if="pickedOverridePaths.length > 0">
            <div
              v-for="p in pickedOverridePaths.slice(0, 5)"
              :key="p"
              class="rp-drop-fileitem"
            >
              <FileIcon :size="15" :stroke-width="1.5" class="rp-drop-fileitem__icon" />
              <span class="rp-drop-fileitem__name">{{ p }}</span>
            </div>
            <div v-if="pickedOverridePaths.length > 5" class="rp-hint">
              以及其余 {{ pickedOverridePaths.length - 5 }} 个已选条目
            </div>
          </template>
          <template v-else>
            <div
              v-for="(f, idx) in pendingFiles.slice(0, 5)"
              :key="f.name + idx"
              class="rp-drop-fileitem"
            >
              <FileIcon :size="15" :stroke-width="1.5" class="rp-drop-fileitem__icon" />
              <span class="rp-drop-fileitem__name">{{ f.name }}</span>
              <span class="rp-drop-fileitem__size">{{ formatBytes(f.size) }}</span>
            </div>
            <div v-if="pendingFiles.length > 5" class="rp-hint">
              以及其余 {{ pendingFiles.length - 5 }} 个拖入文件
            </div>
          </template>
        </div>
      </div>

      <div v-if="!allHaveNativePaths && !pendingCaptured">
        <label class="rp-label" for="rp-drop-local-dir">
          源文件所在本地文件夹（WebView 安全沙箱需确认一次本地目录以启用零拷贝直传）
        </label>
        <div class="rp-drop-picker-row">
          <input
            id="rp-drop-local-dir"
            v-model="uploadForm.localSourceDir"
            class="rp-input"
            placeholder="例如：D:\Downloads（点击右侧浏览一键选定）"
          />
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            aria-label="浏览定位本地文件夹"
            @click="openLocalDirPicker"
          >
            <FolderOpen :size="15" :stroke-width="1.5" />
            <span>定位目录…</span>
          </button>
        </div>
        <div class="rp-drop-subactions">
          <button type="button" class="rp-link-inline" @click="openLocalMultiPicker">
            或直接从本地目录勾选多个源文件…
          </button>
        </div>
      </div>

      <div v-else-if="pendingCaptured && !allHaveNativePaths" class="rp-hint">
        {{
          pendingCaptured.hasDirectory
            ? `已捕获文件夹「${pendingCaptured.summaryName}」，确认后将立即创建传输任务并实时扫描上传全部子目录与文件。`
            : `已捕获 ${pendingFiles.length} 个本地文件，确认后将立即创建传输任务并实时展示上传进度。`
        }}
      </div>
      <div>
        <label class="rp-label" for="rp-drop-mount-quick">快捷切换活跃挂载盘</label>
        <select
          id="rp-drop-mount-quick"
          class="rp-select"
          :value="
            activeWritableMounts.find((m) => uploadForm.targetVFSDir.startsWith(m.vfs_path))?.id ||
            activeWritableMounts[0]?.id
          "
          @change="handleSelectActiveMount(($event.target as HTMLSelectElement).value)"
        >
          <option v-for="m in activeWritableMounts" :key="m.id" :value="m.id">
            {{ m.letter ? `${m.letter} ` : '' }}{{ m.account_label || m.driver }} ({{ m.vfs_path }})
          </option>
        </select>
      </div>

      <div>
        <label class="rp-label" for="rp-drop-vfs-dir">目标云端网盘路径</label>
        <div class="rp-drop-picker-row">
          <input
            id="rp-drop-vfs-dir"
            v-model="uploadForm.targetVFSDir"
            class="rp-input"
            placeholder="例如：/z-1a2b/Uploads"
          />
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            aria-label="浏览选择云端目标目录"
            @click="openVFSTargetPicker"
          >
            <FolderOpen :size="15" :stroke-width="1.5" />
            <span>浏览云端…</span>
          </button>
        </div>
      </div>
    </div>

    <template #footer>
      <button
        type="button"
        class="rp-btn rp-btn--ghost"
        :disabled="submittingUpload"
        @click="showUploadSheet = false"
      >
        取消
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="submittingUpload"
        @click="handleConfirmQuickUpload"
      >
        <ArrowUpFromLine :size="15" :stroke-width="1.5" />
        <span>确认一键入队</span>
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
    @confirm="handleBrowserConfirm"
  />
</template>

<style scoped>
.rp-dropzone-overlay {
  position: fixed;
  inset: 0;
  z-index: 80;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-6);
  background-color: var(--color-overlay-backdrop);
  pointer-events: none;
}

.rp-dropzone-frame {
  width: 100%;
  max-width: 34rem;
  padding: var(--space-8) var(--space-6);
  border-radius: var(--radius-lg);
  border: 2px dashed var(--color-accent);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-sheet);
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: var(--space-3);
}

.rp-dropzone-icons {
  display: flex;
  align-items: center;
  gap: var(--space-3);
}

.rp-dropzone-pill {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 3rem;
  height: 3rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
}

.rp-dropzone-title {
  margin: 0;
  font-size: var(--text-title-2);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-dropzone-desc {
  margin: 0;
  font-size: var(--text-callout);
  color: var(--color-label-secondary);
}

.rp-drop-sheet-stack {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-drop-filelist {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-drop-fileitem {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-drop-fileitem__icon {
  color: var(--color-accent);
  flex-shrink: 0;
}

.rp-drop-fileitem__name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-callout);
  color: var(--color-label-primary);
}

.rp-drop-fileitem__size {
  flex-shrink: 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-drop-picker-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-drop-picker-row .rp-btn {
  flex-shrink: 0;
}

.rp-drop-subactions {
  margin-top: var(--space-1);
}

.rp-link-inline {
  border: none;
  padding: var(--space-1) 0;
  background: transparent;
  color: var(--color-accent);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
}
</style>
