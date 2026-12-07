<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  Archive,
  ArrowUp,
  Check,
  ChevronRight,
  File,
  FileAudio,
  FileImage,
  FileText,
  FileVideo,
  Folder,
  HardDrive,
  Home,
  Play,
  RefreshCw,
  Search,
  Send,
  X
} from 'lucide-vue-next'
import {
  api,
  type BrowserBreadcrumbItem,
  type BrowserMediaCategory,
  type LocalFSRootItem
} from '../api/client'

export interface BrowserSelectedResult {
  source: 'vfs' | 'local'
  mode: 'dir' | 'multi'
  currentPath: string
  paths: string[]
  accountId: string
}

interface UnifiedBrowserRow {
  name: string
  path: string
  size: number
  modTime: number
  isDir: boolean
  category: BrowserMediaCategory
  accountId?: string
  mountLabel?: string
}

const props = withDefaults(
  defineProps<{
    open: boolean
    source: 'vfs' | 'local'
    mode: 'dir' | 'multi'
    initialPath?: string
    title?: string
    confirmLabel?: string
  }>(),
  {
    initialPath: '',
    title: '',
    confirmLabel: ''
  }
)

const emit = defineEmits<{
  close: []
  confirm: [result: BrowserSelectedResult]
}>()

const currentPath = ref('')
const parentPath = ref('')
const isRootList = ref(false)
const resolvedAccountId = ref('')
const breadcrumbs = ref<BrowserBreadcrumbItem[]>([])
const localRoots = ref<LocalFSRootItem[]>([])
const rows = ref<UnifiedBrowserRow[]>([])

const loading = ref(false)
const errorMsg = ref('')
const keyword = ref('')
const selectedSet = ref<Set<string>>(new Set())
const selectedAccountMap = ref<Record<string, string>>({})
const bridgeBusy = ref(false)
const bridgeBanner = ref<{ tone: 'info' | 'success' | 'error'; text: string } | null>(null)

let fetchSeq = 0

const computedTitle = computed(() => {
  if (props.title) return props.title
  if (props.source === 'vfs') {
    return props.mode === 'dir' ? '选择云端网盘目录' : '浏览并勾选云端文件'
  }
  return props.mode === 'dir' ? '选择本地文件夹' : '浏览并勾选本地文件'
})

const filteredRows = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return rows.value
  return rows.value.filter(
    (item) =>
      item.name.toLowerCase().includes(kw) ||
      (item.mountLabel && item.mountLabel.toLowerCase().includes(kw))
  )
})

const canGoUp = computed(() => {
  if (props.source === 'vfs') {
    return currentPath.value !== '' && currentPath.value !== '/'
  }
  return !isRootList.value && currentPath.value !== ''
})

const canSelectCurrentDir = computed(() => {
  if (props.mode !== 'dir') return false
  if (props.source === 'vfs') {
    return currentPath.value !== '' && currentPath.value !== '/'
  }
  return !isRootList.value && currentPath.value !== ''
})

const selectedCount = computed(() => selectedSet.value.size)

const canConfirm = computed(() => {
  if (loading.value) return false
  if (props.mode === 'dir') {
    return canSelectCurrentDir.value
  }
  return selectedCount.value > 0
})

const computedConfirmText = computed(() => {
  if (props.confirmLabel) {
    return props.mode === 'multi' && selectedCount.value > 0
      ? `${props.confirmLabel} (${selectedCount.value})`
      : props.confirmLabel
  }
  if (props.mode === 'dir') {
    return '选择当前目录'
  }
  return selectedCount.value > 0 ? `确认选择 (${selectedCount.value} 项)` : '请勾选文件或目录'
})

function isRowSelectableInMulti(_row: UnifiedBrowserRow): boolean {
  if (props.mode !== 'multi') return false
  if (props.source === 'vfs' && currentPath.value === '/') {
    // 虚拟根下的顶层挂载盘符需先点击进入，避免误勾选整盘根。
    return false
  }
  if (props.source === 'local' && isRootList.value) {
    return false
  }
  return true
}

const selectableRowsInView = computed(() =>
  filteredRows.value.filter((row) => isRowSelectableInMulti(row))
)

const allInViewSelected = computed(() => {
  if (selectableRowsInView.value.length === 0) return false
  return selectableRowsInView.value.every((r) => selectedSet.value.has(r.path))
})

async function fetchDirectory(targetPath: string) {
  const seq = ++fetchSeq
  loading.value = true
  errorMsg.value = ''
  keyword.value = ''

  try {
    if (props.source === 'vfs') {
      const norm = targetPath.trim() || '/'
      const res = await api.listVFSDir(norm)
      if (seq !== fetchSeq) return
      currentPath.value = res.path
      parentPath.value = res.parent_path
      isRootList.value = res.path === '/'
      resolvedAccountId.value = res.account_id || ''
      breadcrumbs.value = res.breadcrumbs
      rows.value = res.entries.map((e) => ({
        name: e.name,
        path: e.vfs_path,
        size: e.size,
        modTime: e.mod_time,
        isDir: e.is_dir,
        category: e.category,
        accountId: e.account_id,
        mountLabel: e.mount_label
      }))
    } else {
      const res = await api.listLocalFS({
        path: targetPath.trim(),
        include_files: props.mode === 'multi'
      })
      if (seq !== fetchSeq) return
      currentPath.value = res.path
      parentPath.value = res.parent_path
      isRootList.value = res.is_root_list
      resolvedAccountId.value = ''
      breadcrumbs.value = res.breadcrumbs
      localRoots.value = res.roots
      rows.value = res.entries.map((e) => ({
        name: e.name,
        path: e.path,
        size: e.size,
        modTime: e.mod_time,
        isDir: e.is_dir,
        category: e.category
      }))
    }
  } catch (err) {
    if (seq !== fetchSeq) return
    // 若传入的预设初始路径尚未创建（如默认 /z-xxxx/Backup），自动退回上级或根目录便于用户点选。
    if (targetPath && targetPath !== '/' && rows.value.length === 0 && currentPath.value === '') {
      const fallback = props.source === 'vfs' ? fallbackVFSParent(targetPath) : ''
      if (fallback !== targetPath) {
        await fetchDirectory(fallback)
        return
      }
    }
    errorMsg.value = err instanceof Error ? err.message : '读取目录列表失败'
  } finally {
    if (seq === fetchSeq) {
      loading.value = false
    }
  }
}

function fallbackVFSParent(p: string): string {
  const clean = p.replace(/\\/g, '/').replace(/\/+$/, '')
  const idx = clean.indexOf('/', 1)
  if (idx > 1) {
    return clean.slice(0, idx)
  }
  return '/'
}

function navigateTo(path: string) {
  fetchDirectory(path)
}

function goUp() {
  if (!canGoUp.value) return
  fetchDirectory(parentPath.value)
}

function toggleSelectRow(row: UnifiedBrowserRow) {
  if (!isRowSelectableInMulti(row)) return
  const next = new Set(selectedSet.value)
  if (next.has(row.path)) {
    next.delete(row.path)
  } else {
    next.add(row.path)
    if (row.accountId || resolvedAccountId.value) {
      selectedAccountMap.value[row.path] = row.accountId || resolvedAccountId.value
    }
  }
  selectedSet.value = next
}

function handleRowActivate(row: UnifiedBrowserRow) {
  if (row.isDir) {
    navigateTo(row.path)
    return
  }
  if (props.mode === 'multi') {
    toggleSelectRow(row)
  }
}

function toggleSelectAllInView() {
  const next = new Set(selectedSet.value)
  if (allInViewSelected.value) {
    for (const r of selectableRowsInView.value) {
      next.delete(r.path)
    }
  } else {
    for (const r of selectableRowsInView.value) {
      next.add(r.path)
      if (r.accountId || resolvedAccountId.value) {
        selectedAccountMap.value[r.path] = r.accountId || resolvedAccountId.value
      }
    }
  }
  selectedSet.value = next
}

function clearSelection() {
  selectedSet.value = new Set()
}

const showVFSExternalActions = computed(
  () => props.source === 'vfs' && currentPath.value !== '' && currentPath.value !== '/'
)

const selectedVFSFilePaths = computed(() => {
  const byPath = new Map(rows.value.map((r) => [r.path, r]))
  const out: string[] = []
  for (const p of selectedSet.value) {
    const row = byPath.get(p)
    if (!row || !row.isDir) {
      out.push(p)
    }
  }
  return out
})

async function handlePushRowToRPC(row: UnifiedBrowserRow) {
  if (row.isDir || bridgeBusy.value) return
  bridgeBusy.value = true
  bridgeBanner.value = null
  try {
    const res = await api.pushExternalRPC({ vfs_path: row.path, out: row.name })
    bridgeBanner.value = {
      tone: 'success',
      text: `已推送「${row.name}」至 Aria2 / Motrix (${res.endpoint})`
    }
  } catch (err) {
    bridgeBanner.value = {
      tone: 'error',
      text: err instanceof Error ? err.message : '推送 Aria2 / Motrix RPC 失败'
    }
  } finally {
    bridgeBusy.value = false
  }
}

async function handlePushSelectedToRPC() {
  if (selectedVFSFilePaths.value.length === 0 || bridgeBusy.value) return
  bridgeBusy.value = true
  bridgeBanner.value = null
  try {
    const res = await api.pushExternalRPC({ vfs_paths: selectedVFSFilePaths.value })
    bridgeBanner.value = {
      tone: 'success',
      text: `已将 ${res.pushed_count} 个云端文件通过本机 HMAC 流推送至 Aria2 / Motrix`
    }
  } catch (err) {
    bridgeBanner.value = {
      tone: 'error',
      text: err instanceof Error ? err.message : '批量推送 Aria2 / Motrix 失败'
    }
  } finally {
    bridgeBusy.value = false
  }
}

async function handleOpenRowInPlayer(row: UnifiedBrowserRow) {
  if (row.isDir || bridgeBusy.value) return
  bridgeBusy.value = true
  bridgeBanner.value = null
  try {
    const res = await api.openExternalPlayer({ vfs_path: row.path })
    if (!res.launched && res.stream_url) {
      try {
        await navigator.clipboard.writeText(res.stream_url)
        bridgeBanner.value = {
          tone: 'info',
          text: `${res.message}（已复制 6 小时 HMAC 流地址到剪贴板）`
        }
      } catch {
        bridgeBanner.value = {
          tone: 'info',
          text: `${res.message}：${res.stream_url}`
        }
      }
    } else {
      bridgeBanner.value = {
        tone: 'success',
        text: res.message
      }
    }
  } catch (err) {
    bridgeBanner.value = {
      tone: 'error',
      text: err instanceof Error ? err.message : '唤起外部播放器失败'
    }
  } finally {
    bridgeBusy.value = false
  }
}

function handleConfirm() {
  if (!canConfirm.value) return
  if (props.mode === 'dir') {
    emit('confirm', {
      source: props.source,
      mode: 'dir',
      currentPath: currentPath.value,
      paths: [currentPath.value],
      accountId: resolvedAccountId.value
    })
    return
  }
  const paths = Array.from(selectedSet.value)
  let accId = resolvedAccountId.value
  if (!accId && paths.length > 0) {
    accId = selectedAccountMap.value[paths[0]] || ''
  }
  emit('confirm', {
    source: props.source,
    mode: 'multi',
    currentPath: currentPath.value,
    paths,
    accountId: accId
  })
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

function formatModTime(unixSec: number): string {
  if (!unixSec || unixSec <= 0) return ''
  const d = new Date(unixSec * 1000)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function onKeydownCapture(e: KeyboardEvent) {
  if (props.open && e.key === 'Escape') {
    e.stopImmediatePropagation()
    emit('close')
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      currentPath.value = ''
      parentPath.value = ''
      rows.value = []
      selectedSet.value = new Set()
      selectedAccountMap.value = {}
      bridgeBanner.value = null
      const startPath = props.source === 'vfs' ? props.initialPath || '/' : props.initialPath || ''
      fetchDirectory(startPath)
    }
  },
  { immediate: true }
)

onMounted(() => window.addEventListener('keydown', onKeydownCapture, true))
onUnmounted(() => window.removeEventListener('keydown', onKeydownCapture, true))
</script>

<template>
  <div v-if="open" class="rp-fb-backdrop" @click.self="emit('close')">
    <div class="rp-fb-sheet" role="dialog" aria-modal="true" :aria-label="computedTitle">
      <!-- 顶部标题栏 -->
      <header class="rp-fb-header">
        <div class="rp-fb-header__titles">
          <h3 class="rp-fb-header__title">{{ computedTitle }}</h3>
          <span class="rp-fb-header__badge">
            {{ source === 'vfs' ? '只读云端视图' : '受保护本地选择器' }}
          </span>
        </div>
        <button
          type="button"
          class="rp-fb-icon-btn"
          aria-label="关闭文件浏览抽屉"
          @click="emit('close')"
        >
          <X :size="18" :stroke-width="1.5" />
        </button>
      </header>

      <!-- 面包屑导航与返回上级栏 -->
      <div class="rp-fb-nav">
        <button
          type="button"
          class="rp-fb-icon-btn"
          :disabled="!canGoUp || loading"
          aria-label="返回上级目录"
          @click="goUp"
        >
          <ArrowUp :size="16" :stroke-width="1.6" />
        </button>

        <nav class="rp-fb-crumbs" aria-label="目录层级路径">
          <template v-for="(crumb, idx) in breadcrumbs" :key="`${crumb.path}-${idx}`">
            <ChevronRight
              v-if="idx > 0"
              :size="14"
              :stroke-width="1.5"
              class="rp-fb-crumbs__sep"
            />
            <button
              type="button"
              class="rp-fb-crumbs__btn"
              :class="{ 'rp-fb-crumbs__btn--active': idx === breadcrumbs.length - 1 }"
              @click="navigateTo(crumb.path)"
            >
              {{ crumb.label }}
            </button>
          </template>
        </nav>

        <button
          type="button"
          class="rp-fb-icon-btn"
          :disabled="loading"
          aria-label="刷新当前目录"
          @click="fetchDirectory(currentPath)"
        >
          <RefreshCw :size="15" :stroke-width="1.5" />
        </button>
      </div>

      <!-- 本地快捷位置胶囊栏（仅本地模式展示） -->
      <div v-if="source === 'local' && localRoots.length > 0" class="rp-fb-roots">
        <button
          v-for="rt in localRoots"
          :key="rt.path"
          type="button"
          class="rp-fb-root-chip"
          :class="{ 'rp-fb-root-chip--active': currentPath === rt.path }"
          @click="navigateTo(rt.path)"
        >
          <Home v-if="rt.category === 'home'" :size="13" :stroke-width="1.6" />
          <HardDrive v-else-if="rt.category === 'drive'" :size="13" :stroke-width="1.6" />
          <Folder v-else :size="13" :stroke-width="1.6" />
          <span>{{ rt.label }}</span>
        </button>
      </div>

      <!-- 搜索过滤与多选快捷操作栏 -->
      <div class="rp-fb-toolbar">
        <div class="rp-fb-search">
          <Search :size="15" :stroke-width="1.5" class="rp-fb-search__icon" />
          <input
            v-model="keyword"
            type="search"
            class="rp-fb-search__input"
            placeholder="过滤当前页文件或文件夹名称…"
            aria-label="按关键字过滤当前目录条目"
          />
        </div>

        <div v-if="mode === 'multi' && selectableRowsInView.length > 0" class="rp-fb-multi-tools">
          <button type="button" class="rp-fb-mini-btn" @click="toggleSelectAllInView">
            {{ allInViewSelected ? '取消本页' : '全选本页' }}
          </button>
          <button
            v-if="selectedCount > 0"
            type="button"
            class="rp-fb-mini-btn"
            @click="clearSelection"
          >
            清空 ({{ selectedCount }})
          </button>
        </div>
      </div>

      <!-- 主列表区：覆盖 Skeleton 加载态 / 错误态 / 空目录态 / 条目列表 -->
      <div
        v-if="bridgeBanner"
        class="rp-fb-banner"
        :class="`rp-fb-banner--${bridgeBanner.tone}`"
      >
        <span>{{ bridgeBanner.text }}</span>
        <button
          type="button"
          class="rp-fb-banner__close"
          aria-label="关闭外部联动提示"
          @click="bridgeBanner = null"
        >
          <X :size="14" :stroke-width="1.5" />
        </button>
      </div>

      <div class="rp-fb-list" role="listbox" :aria-multiselectable="mode === 'multi'">
        <!-- 1. Skeleton 加载态 -->
        <div v-if="loading" class="rp-fb-skeleton" aria-busy="true" aria-label="正在加载目录">
          <div v-for="n in 5" :key="n" class="rp-fb-skeleton__row">
            <div class="rp-fb-skeleton__icon" />
            <div class="rp-fb-skeleton__lines">
              <div class="rp-fb-skeleton__title" />
              <div class="rp-fb-skeleton__sub" />
            </div>
          </div>
        </div>

        <!-- 2. 错误态 -->
        <div v-else-if="errorMsg" class="rp-fb-state">
          <p class="rp-fb-state__err">{{ errorMsg }}</p>
          <div class="rp-fb-state__actions">
            <button
              type="button"
              class="rp-btn rp-btn--secondary"
              @click="fetchDirectory(currentPath)"
            >
              <span>重试加载</span>
            </button>
            <button
              v-if="source === 'vfs' && currentPath !== '/'"
              type="button"
              class="rp-btn rp-btn--ghost"
              @click="navigateTo('/')"
            >
              <span>返回全部挂载根</span>
            </button>
          </div>
        </div>

        <!-- 3. 空态 -->
        <div v-else-if="filteredRows.length === 0" class="rp-fb-state">
          <p class="rp-fb-state__text">
            {{
              keyword.trim()
                ? '没有匹配当前过滤关键字的条目'
                : source === 'vfs' && currentPath === '/'
                  ? '当前尚无激活的网盘挂载点 — 请先开启任一网盘挂载'
                  : mode === 'dir'
                    ? '当前文件夹下没有子目录，可直接点击右下角「选择当前目录」'
                    : '此目录为空'
            }}
          </p>
        </div>

        <!-- 4. 正常条目列表（每行触控热区 >= 44px） -->
        <template v-else>
          <div
            v-for="row in filteredRows"
            :key="row.path"
            class="rp-fb-row"
            :class="{ 'rp-fb-row--selected': selectedSet.has(row.path) }"
            role="option"
            :aria-selected="selectedSet.has(row.path)"
          >
            <!-- 多选勾选热区（>= 44x44px），支持勾选文件与单层文件夹 -->
            <button
              v-if="isRowSelectableInMulti(row)"
              type="button"
              class="rp-fb-check"
              :class="{ 'rp-fb-check--on': selectedSet.has(row.path) }"
              :aria-label="`${selectedSet.has(row.path) ? '取消勾选' : '勾选'} ${row.name}`"
              @click.stop="toggleSelectRow(row)"
            >
              <Check v-if="selectedSet.has(row.path)" :size="14" :stroke-width="2" />
            </button>

            <!-- 主行点击热区：文件夹点击进入下钻，文件点击切换勾选 -->
            <button
              type="button"
              class="rp-fb-row__main"
              :disabled="mode === 'dir' && !row.isDir"
              @click="handleRowActivate(row)"
            >
              <span class="rp-fb-row__icon" :class="{ 'rp-fb-row__icon--dir': row.isDir }">
                <HardDrive v-if="row.category === 'drive'" :size="18" :stroke-width="1.5" />
                <Home v-else-if="row.category === 'home'" :size="18" :stroke-width="1.5" />
                <Folder v-else-if="row.isDir" :size="18" :stroke-width="1.5" />
                <FileVideo v-else-if="row.category === 'video'" :size="18" :stroke-width="1.5" />
                <FileAudio v-else-if="row.category === 'audio'" :size="18" :stroke-width="1.5" />
                <FileImage v-else-if="row.category === 'image'" :size="18" :stroke-width="1.5" />
                <FileText v-else-if="row.category === 'doc'" :size="18" :stroke-width="1.5" />
                <Archive v-else-if="row.category === 'archive'" :size="18" :stroke-width="1.5" />
                <File v-else :size="18" :stroke-width="1.5" />
              </span>

              <span class="rp-fb-row__text">
                <span class="rp-fb-row__name">
                  {{ row.mountLabel || row.name }}
                </span>
                <span class="rp-fb-row__meta">
                  <template v-if="row.mountLabel">{{ row.path }}</template>
                  <template v-else-if="row.isDir">
                    文件夹{{ row.modTime ? ' · ' + formatModTime(row.modTime) : '' }}
                  </template>
                  <template v-else>
                    {{ formatBytes(row.size) }}{{ row.modTime ? ' · ' + formatModTime(row.modTime) : '' }}
                  </template>
                </span>
              </span>

              <ChevronRight
                v-if="row.isDir"
                :size="16"
                :stroke-width="1.5"
                class="rp-fb-row__chevron"
              />
            </button>

            <div v-if="showVFSExternalActions && !row.isDir" class="rp-fb-row__actions">
              <button
                type="button"
                class="rp-fb-icon-btn"
                :disabled="bridgeBusy"
                :aria-label="`用外部播放器播放 ${row.name}`"
                title="外部播放器播放 (HMAC 流)"
                @click.stop="handleOpenRowInPlayer(row)"
              >
                <Play :size="15" :stroke-width="1.5" />
              </button>
              <button
                type="button"
                class="rp-fb-icon-btn"
                :disabled="bridgeBusy"
                :aria-label="`推送 ${row.name} 至 Aria2 / Motrix`"
                title="推送至 Aria2 / Motrix"
                @click.stop="handlePushRowToRPC(row)"
              >
                <Send :size="15" :stroke-width="1.5" />
              </button>
            </div>
          </div>
        </template>
      </div>

      <!-- 底部状态提示与确认栏 -->
      <footer class="rp-fb-footer">
        <div class="rp-fb-footer__current">
          <span class="rp-fb-footer__label">
            {{ mode === 'dir' ? '当前位置：' : '当前浏览：' }}
          </span>
          <code class="rp-fb-footer__path">
            {{ currentPath || (source === 'local' ? '本机磁盘与快捷目录' : '/') }}
          </code>
        </div>
        <div class="rp-fb-footer__btns">
          <button
            v-if="showVFSExternalActions && mode === 'multi' && selectedVFSFilePaths.length > 0"
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="bridgeBusy || loading"
            @click="handlePushSelectedToRPC"
          >
            <Send :size="14" :stroke-width="1.5" />
            <span>推送至 Aria2 ({{ selectedVFSFilePaths.length }})</span>
          </button>
          <button type="button" class="rp-btn rp-btn--ghost" @click="emit('close')">
            <span>取消</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="!canConfirm"
            @click="handleConfirm"
          >
            <span>{{ computedConfirmText }}</span>
          </button>
        </div>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.rp-fb-backdrop {
  position: fixed;
  inset: 0;
  z-index: 60;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-4);
  background-color: var(--color-overlay-backdrop);
}

.rp-fb-sheet {
  width: 100%;
  max-width: 42rem;
  max-height: 86vh;
  display: flex;
  flex-direction: column;
  border-radius: var(--radius-lg);
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  box-shadow: var(--shadow-sheet);
  border: 1px solid var(--color-separator);
  overflow: hidden;
}

.rp-fb-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-fb-header__titles {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-fb-header__title {
  margin: 0;
  font-size: var(--text-title-3);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-fb-header__badge {
  flex-shrink: 0;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-fb-icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  min-height: 2.75rem;
  border: none;
  border-radius: var(--radius-xs);
  background-color: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-fb-icon-btn:hover:not(:disabled) {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-fb-icon-btn:disabled {
  opacity: 0.38;
  cursor: not-allowed;
}

.rp-fb-nav {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-1) var(--space-3);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-fb-crumbs {
  flex: 1;
  min-width: 0;
  display: flex;
  align-items: center;
  gap: var(--space-1);
  overflow-x: auto;
  scrollbar-width: thin;
}

.rp-fb-crumbs__sep {
  color: var(--color-label-tertiary);
  flex-shrink: 0;
}

.rp-fb-crumbs__btn {
  min-height: 2.25rem;
  padding: 0 var(--space-2);
  border: none;
  border-radius: var(--radius-xs);
  background-color: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-subheadline);
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
}

.rp-fb-crumbs__btn:hover {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-fb-crumbs__btn--active {
  color: var(--color-accent);
  font-weight: 600;
}

.rp-fb-roots {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-4);
  overflow-x: auto;
  border-bottom: 1px solid var(--color-separator);
}

.rp-fb-root-chip {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2.75rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 500;
  white-space: nowrap;
  cursor: pointer;
  flex-shrink: 0;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press);
}

.rp-fb-root-chip--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
  font-weight: 600;
}

.rp-fb-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-fb-search {
  flex: 1;
  min-width: 0;
  position: relative;
  display: flex;
  align-items: center;
}

.rp-fb-search__icon {
  position: absolute;
  left: var(--space-3);
  color: var(--color-label-tertiary);
  pointer-events: none;
}

.rp-fb-search__input {
  width: 100%;
  min-height: 2.75rem;
  padding: 0 var(--space-3) 0 var(--space-8);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-subheadline);
}

.rp-fb-multi-tools {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-shrink: 0;
}

.rp-fb-mini-btn {
  min-height: 2.75rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-accent);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
}

.rp-fb-list {
  flex: 1;
  min-height: 15rem;
  max-height: 24rem;
  overflow-y: auto;
  background-color: var(--color-bg-tertiary);
}

.rp-fb-row {
  display: flex;
  align-items: center;
  border-bottom: 1px solid var(--color-separator);
  transition: background-color var(--dur-fast) var(--ease-press);
}

.rp-fb-row:last-child {
  border-bottom: none;
}

.rp-fb-row--selected {
  background-color: var(--color-accent-tint);
}

.rp-fb-check {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.75rem;
  min-height: 2.75rem;
  margin-left: var(--space-2);
  border: none;
  background: transparent;
  cursor: pointer;
  flex-shrink: 0;
}

.rp-fb-check::before {
  content: '';
  position: absolute;
  width: 1.25rem;
  height: 1.25rem;
  border-radius: var(--radius-xs);
  border: 1.5px solid var(--color-gray);
  background-color: var(--color-bg-base);
}

.rp-fb-check {
  position: relative;
  color: var(--color-accent-contrast);
}

.rp-fb-check--on::before {
  border-color: var(--color-accent);
  background-color: var(--color-accent);
}

.rp-fb-check :deep(svg) {
  position: relative;
  z-index: 1;
}

.rp-fb-row__main {
  flex: 1;
  min-width: 0;
  min-height: 2.875rem;
  display: flex;
  align-items: center;
  gap: var(--space-3);
  padding: var(--space-2) var(--space-4);
  border: none;
  background: transparent;
  text-align: left;
  cursor: pointer;
}

.rp-fb-row__main:hover:not(:disabled) {
  background-color: var(--color-bg-secondary);
}

.rp-fb-row__main:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.rp-fb-row__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-fb-row__icon--dir {
  color: var(--color-accent);
}

.rp-fb-row__text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
}

.rp-fb-row__name {
  font-size: var(--text-body);
  font-weight: 500;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-fb-row__meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-fb-row__chevron {
  color: var(--color-label-tertiary);
  flex-shrink: 0;
}

.rp-fb-row__actions {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  padding-right: var(--space-2);
  flex-shrink: 0;
}

.rp-fb-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-4);
  font-size: var(--text-footnote);
  border-bottom: 1px solid var(--color-separator);
}

.rp-fb-banner--success {
  background-color: var(--color-green-tint);
  color: var(--color-green);
}

.rp-fb-banner--info {
  background-color: var(--color-accent-tint);
  color: var(--color-accent);
}

.rp-fb-banner--error {
  background-color: var(--color-red-tint);
  color: var(--color-red);
}

.rp-fb-banner__close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2rem;
  min-height: 2rem;
  border: none;
  background: transparent;
  color: inherit;
  cursor: pointer;
}

.rp-fb-skeleton {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
}

.rp-fb-skeleton__row {
  display: flex;
  align-items: center;
  gap: var(--space-3);
}

.rp-fb-skeleton__icon {
  width: 2rem;
  height: 2rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
  flex-shrink: 0;
}

.rp-fb-skeleton__lines {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-fb-skeleton__title {
  width: 55%;
  height: 0.875rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
}

.rp-fb-skeleton__sub {
  width: 32%;
  height: 0.6875rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-secondary);
}

.rp-fb-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-3);
  min-height: 14rem;
  padding: var(--space-6) var(--space-4);
  text-align: center;
}

.rp-fb-state__text {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-label-secondary);
}

.rp-fb-state__err {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-red);
}

.rp-fb-state__actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-fb-footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-top: 1px solid var(--color-separator);
}

.rp-fb-footer__current {
  flex: 1;
  min-width: 12rem;
  display: flex;
  align-items: center;
  gap: var(--space-1);
  overflow: hidden;
}

.rp-fb-footer__label {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-fb-footer__path {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-fb-footer__btns {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin-left: auto;
}

@media (prefers-reduced-motion: reduce) {
  .rp-fb-icon-btn,
  .rp-fb-root-chip,
  .rp-fb-row {
    transition: none;
  }
}
</style>
