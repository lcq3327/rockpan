<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  AlertCircle,
  ArrowUpLeft,
  Cloud,
  Folder,
  FolderOpen,
  HardDrive,
  Loader2
} from 'lucide-vue-next'
import {
  api,
  type CloudConflictPolicy,
  type DriveEntityDTO,
  type LocalFSEntryItem,
  type LocalFSRootItem
} from '../api/client'
import { p5Api } from '../api/p5'
import RpSheet from './RpSheet.vue'

const props = defineProps<{
  open: boolean
  driveId: string
  archivePath: string
  archiveName: string
  selectedEntries: string[]
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (
    e: 'extracted',
    payload: {
      extracted: number
      skipped: number
      targetKind: 'cloud' | 'local'
      targetDir: string
    }
  ): void
}>()

const targetKind = ref<'cloud' | 'local'>('cloud')
const drives = ref<DriveEntityDTO[]>([])
const drivesLoading = ref(false)
const targetDriveId = ref('')
const targetCloudDir = ref('/')

const localRoots = ref<LocalFSRootItem[]>([])
const localDirs = ref<LocalFSEntryItem[]>([])
const localParentPath = ref('')
const localIsRootList = ref(true)
const localLoading = ref(false)
const targetLocalDir = ref('')

const onConflict = ref<CloudConflictPolicy>('rename')
const submitting = ref(false)
const errMsg = ref('')

const writableDrives = computed(() =>
  drives.value.filter((d) => !d.read_only && !d.is_temp_share && !d.is_union_pool)
)

const archiveStem = computed(() => {
  const name = (props.archiveName || 'archive').trim()
  const lower = name.toLowerCase()
  if (lower.endsWith('.tar.gz')) return name.slice(0, -7) || 'archive'
  if (lower.endsWith('.tgz')) return name.slice(0, -4) || 'archive'
  if (lower.endsWith('.tar')) return name.slice(0, -4) || 'archive'
  if (lower.endsWith('.zip')) return name.slice(0, -4) || 'archive'
  return name || 'archive'
})

const canSubmit = computed(() => {
  if (submitting.value || props.selectedEntries.length === 0) return false
  if (targetKind.value === 'cloud') {
    return Boolean(targetDriveId.value) && targetCloudDir.value.trim().length > 0
  }
  return targetLocalDir.value.trim().length > 0
})

async function loadCloudDrives() {
  drivesLoading.value = true
  try {
    const res = await api.listDrives()
    drives.value = Array.isArray(res.drives) ? res.drives : []
    const writable = writableDrives.value
    const preferred = writable.find((d) => d.id === props.driveId) ?? writable[0]
    targetDriveId.value = preferred ? preferred.id : ''
    if (!preferred && targetKind.value === 'cloud') {
      targetKind.value = 'local'
      void loadLocalDirectory('')
    }
  } catch (err) {
    errMsg.value = err instanceof Error ? err.message : '加载网盘列表失败'
  } finally {
    drivesLoading.value = false
  }
}

async function loadLocalDirectory(path: string) {
  localLoading.value = true
  try {
    const res = await api.listLocalFS({
      path: path || undefined,
      include_files: false,
      include_roots: true
    })
    localRoots.value = Array.isArray(res.roots) ? res.roots : []
    localDirs.value = (Array.isArray(res.entries) ? res.entries : []).filter((e) => e.is_dir)
    localParentPath.value = res.parent_path || ''
    localIsRootList.value = Boolean(res.is_root_list)
    if (res.path) {
      targetLocalDir.value = res.path
    } else if (!targetLocalDir.value && localRoots.value.length > 0) {
      const firstRoot = localRoots.value[0]
      if (firstRoot) {
        targetLocalDir.value = firstRoot.path
      }
    }
  } catch (err) {
    errMsg.value = err instanceof Error ? err.message : '浏览本机目录失败'
  } finally {
    localLoading.value = false
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (!isOpen) return
    errMsg.value = ''
    submitting.value = false
    onConflict.value = 'rename'
    targetCloudDir.value = `/${archiveStem.value}`
    targetKind.value = 'cloud'
    void loadCloudDrives()
  },
  { immediate: true }
)

function switchTargetKind(kind: 'cloud' | 'local') {
  errMsg.value = ''
  targetKind.value = kind
  if (kind === 'local' && localRoots.value.length === 0 && localDirs.value.length === 0) {
    void loadLocalDirectory('')
  }
}

async function handleSubmit() {
  if (!canSubmit.value) return
  errMsg.value = ''
  submitting.value = true
  const destDir =
    targetKind.value === 'cloud' ? targetCloudDir.value.trim() : targetLocalDir.value.trim()
  try {
    const res = await p5Api.extractArchiveEntries(props.driveId, {
      archive_path: props.archivePath,
      entries: props.selectedEntries,
      target_kind: targetKind.value,
      target_drive_id: targetKind.value === 'cloud' ? targetDriveId.value : undefined,
      target_dir: destDir,
      on_conflict: onConflict.value
    })
    emit('extracted', {
      extracted: res.extracted,
      skipped: res.skipped,
      targetKind: targetKind.value,
      targetDir: destDir
    })
    emit('close')
  } catch (err) {
    errMsg.value = err instanceof Error ? err.message : '按需解压失败，请检查目标目录与权限'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <RpSheet
    :open="open"
    title="按需解压压缩包"
    @close="!submitting && emit('close')"
  >
    <div class="rp-arx-sheet">
      <div class="rp-arx-sheet__summary">
        <div class="rp-label">
          已选择待解压条目（共 {{ selectedEntries.length }} 项）
        </div>
        <div class="rp-arx-sheet__chips">
          <span
            v-for="item in selectedEntries.slice(0, 5)"
            :key="item"
            class="rp-arx-sheet__chip"
            :title="item"
          >
            {{ item }}
          </span>
          <span v-if="selectedEntries.length > 5" class="rp-arx-sheet__chip">
            等共 {{ selectedEntries.length }} 项
          </span>
        </div>
      </div>

      <div class="rp-arx-sheet__field">
        <span class="rp-label">解压位置</span>
        <div class="rp-arx-sheet__seg" role="group" aria-label="选择解压目标位置">
          <button
            type="button"
            class="rp-arx-sheet__seg-btn"
            :class="{ 'is-active': targetKind === 'cloud' }"
            :aria-pressed="targetKind === 'cloud'"
            @click="switchTargetKind('cloud')"
          >
            <Cloud :size="15" :stroke-width="1.7" />
            <span>解压到网盘</span>
          </button>
          <button
            type="button"
            class="rp-arx-sheet__seg-btn"
            :class="{ 'is-active': targetKind === 'local' }"
            :aria-pressed="targetKind === 'local'"
            @click="switchTargetKind('local')"
          >
            <HardDrive :size="15" :stroke-width="1.7" />
            <span>解压到本地目录</span>
          </button>
        </div>
      </div>

      <template v-if="targetKind === 'cloud'">
        <div class="rp-arx-sheet__field">
          <label class="rp-label" for="rp-arx-cloud-drive">目标网盘</label>
          <div v-if="drivesLoading" class="rp-hint">正在加载可用网盘...</div>
          <select
            v-else
            id="rp-arx-cloud-drive"
            v-model="targetDriveId"
            class="rp-select"
            :disabled="writableDrives.length === 0"
          >
            <option v-if="writableDrives.length === 0" value="">
              暂无可写网盘（只读与临时分享已过滤）
            </option>
            <option v-for="d in writableDrives" :key="d.id" :value="d.id">
              {{ d.name }}（{{ d.driver_title || d.driver }}）
            </option>
          </select>
        </div>

        <div class="rp-arx-sheet__field">
          <label class="rp-label" for="rp-arx-cloud-dir">网盘目标目录</label>
          <input
            id="rp-arx-cloud-dir"
            v-model="targetCloudDir"
            type="text"
            class="rp-input rp-arx-sheet__mono"
            placeholder="/解压输出"
          />
          <p class="rp-hint">不存在的多级子目录会自动在目标网盘内创建。</p>
        </div>
      </template>

      <template v-else>
        <div class="rp-arx-sheet__field">
          <label class="rp-label" for="rp-arx-local-dir">本地目标文件夹</label>
          <input
            id="rp-arx-local-dir"
            v-model="targetLocalDir"
            type="text"
            class="rp-input rp-arx-sheet__mono"
            placeholder="选择下方目录或直接输入本地完整路径"
          />
        </div>

        <div v-if="localRoots.length > 0" class="rp-arx-sheet__roots">
          <button
            v-for="rt in localRoots"
            :key="rt.path"
            type="button"
            class="rp-btn rp-btn--subtle rp-btn--sm"
            @click="loadLocalDirectory(rt.path)"
          >
            <FolderOpen :size="14" :stroke-width="1.6" />
            <span>{{ rt.label }}</span>
          </button>
        </div>

        <div class="rp-arx-sheet__browser">
          <div class="rp-arx-sheet__browser-bar">
            <button
              type="button"
              class="rp-btn rp-btn--ghost rp-btn--sm"
              :disabled="localLoading || localIsRootList || !localParentPath"
              @click="loadLocalDirectory(localParentPath)"
            >
              <ArrowUpLeft :size="14" :stroke-width="1.7" />
              <span>上级目录</span>
            </button>
            <span class="rp-arx-sheet__browser-path">
              {{ localIsRootList ? '常用位置 / 磁盘根目录' : targetLocalDir }}
            </span>
          </div>

          <div v-if="localLoading" class="rp-arx-sheet__browser-empty">
            <Loader2 :size="16" class="rp-arx-sheet__spin" />
            <span>正在读取本地目录...</span>
          </div>
          <div v-else-if="localDirs.length === 0" class="rp-arx-sheet__browser-empty">
            当前目录下暂无子文件夹，将直接解压到此路径。
          </div>
          <div v-else class="rp-arx-sheet__dir-list">
            <button
              v-for="dir in localDirs"
              :key="dir.path"
              type="button"
              class="rp-arx-sheet__dir-row"
              @click="loadLocalDirectory(dir.path)"
            >
              <Folder :size="15" :stroke-width="1.7" />
              <span class="rp-arx-sheet__dir-name">{{ dir.name }}</span>
            </button>
          </div>
        </div>
      </template>

      <div class="rp-arx-sheet__field">
        <label class="rp-label" for="rp-arx-conflict">同名文件处理策略</label>
        <select id="rp-arx-conflict" v-model="onConflict" class="rp-select">
          <option value="rename">自动重命名保留双方（默认）</option>
          <option value="skip">跳过已存在文件</option>
          <option value="overwrite">覆盖同名文件</option>
        </select>
      </div>

      <div v-if="errMsg" class="rp-arx-sheet__err" role="alert">
        <AlertCircle :size="15" :stroke-width="1.7" />
        <span>{{ errMsg }}</span>
      </div>
    </div>

    <template #footer>
      <button
        type="button"
        class="rp-btn rp-btn--subtle"
        :disabled="submitting"
        @click="emit('close')"
      >
        取消
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="!canSubmit"
        @click="handleSubmit"
      >
        <Loader2 v-if="submitting" :size="15" class="rp-arx-sheet__spin" />
        <span>{{ submitting ? '正在按需解压...' : `开始解压 (${selectedEntries.length})` }}</span>
      </button>
    </template>
  </RpSheet>
</template>

<style scoped>
.rp-arx-sheet {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-arx-sheet__summary {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-arx-sheet__chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-arx-sheet__chip {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  font-family: var(--font-mono);
}

.rp-arx-sheet__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-arx-sheet__mono {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.rp-arx-sheet__seg {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-1);
  padding: var(--space-1);
  border-radius: var(--radius-sm);
  background-color: var(--color-segment-bg);
}

.rp-arx-sheet__seg-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  min-height: 2.25rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-subheadline);
  font-weight: 600;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-arx-sheet__seg-btn.is-active {
  background-color: var(--color-segment-active);
  color: var(--color-label-primary);
  box-shadow: var(--shadow-xs);
}

.rp-arx-sheet__roots {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-arx-sheet__browser {
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  overflow: hidden;
}

.rp-arx-sheet__browser-bar {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-arx-sheet__browser-path {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: var(--text-footnote);
  font-family: var(--font-mono);
  color: var(--color-label-secondary);
}

.rp-arx-sheet__dir-list {
  max-height: 11rem;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
}

.rp-arx-sheet__dir-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  width: 100%;
  padding: var(--space-2) var(--space-3);
  border: none;
  border-bottom: 1px solid var(--color-separator);
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-subheadline);
  text-align: left;
  cursor: pointer;
}

.rp-arx-sheet__dir-row:last-child {
  border-bottom: none;
}

.rp-arx-sheet__dir-row:hover {
  background-color: var(--color-bg-hover);
}

.rp-arx-sheet__dir-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-arx-sheet__browser-empty {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  padding: var(--space-4);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-arx-sheet__err {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
}

.rp-arx-sheet__spin {
  animation: rp-arx-spin 1s linear infinite;
}

@keyframes rp-arx-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
