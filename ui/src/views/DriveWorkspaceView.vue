<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  ChevronDown,
  ChevronUp,
  Cloud,
  CloudDownload,
  Database,
  FileEdit,
  GitCompareArrows,
  HardDrive,
  Plus,
  QrCode,
  Trash2
} from 'lucide-vue-next'
import {
  api,
  APP_RELEASE_VERSION,
  type DriveConnectCatalogResponse,
  type DriveEntityDTO,
  type DriveFileEntryDTO,
  type MountIssueHintDTO,
  type MountItem,
  type QuickAccessItemDTO,
  type TempShareMountItem
} from '../api/client'
import type { UnionPoolDTO } from '../api/p5'
import type { DriveTreeController } from '../composables/useDriveTree'
import type { CloudClipboardState } from '../composables/useFileOperations'
import type { QuickAccessController } from '../composables/useQuickAccess'
import type {
  PaneSide,
  WorkspaceTab,
  WorkspaceTabsController
} from '../composables/useWorkspaceTabs'
import RpSheet from '../components/RpSheet.vue'
import type { InternalDragPayload } from '../components/RpVirtualFileList.vue'
import DrivePane from '../components/workspace/DrivePane.vue'
import WorkspaceTabBar from '../components/workspace/WorkspaceTabBar.vue'

const BatchRenameModal = defineAsyncComponent(() => import('../components/BatchRenameModal.vue'))
const FolderDiffModal = defineAsyncComponent(() => import('../components/FolderDiffModal.vue'))
const OfflineDownloadSheet = defineAsyncComponent(
  () => import('../components/OfflineDownloadSheet.vue')
)
const TrashCenterSheet = defineAsyncComponent(() => import('../components/TrashCenterSheet.vue'))
const StoragePoolsView = defineAsyncComponent(() => import('./StoragePoolsView.vue'))

interface FallbackProviderCard {
  driver: string
  name: string
  tagline: string
  badge: string
}

const FALLBACK_PRIMARY_DRIVES: FallbackProviderCard[] = [
  { driver: 'Quark', name: '夸克网盘', tagline: '扫码极速接入，高清原画大空间', badge: '扫码直连' },
  { driver: 'UC', name: 'UC 网盘', tagline: '扫码登录，大文件高速稳态传输', badge: '扫码直连' },
  { driver: 'Aliyun', name: '阿里云盘', tagline: '官方认证授权，低延迟流畅观影', badge: '扫码 / 授权' },
  { driver: 'Baidu', name: '百度网盘', tagline: '一键登录挂载，兼容个人盘与加密区', badge: '一键授权' },
  { driver: 'GoogleDrive', name: 'Google Drive', tagline: '自动适配本机代理，安全只读/读写挂载', badge: '安全授权' }
]

const FALLBACK_EXTENDED_DRIVES: FallbackProviderCard[] = [
  { driver: 'PikPak', name: 'PikPak', tagline: '轻量云端存储，支持专属代理与加密', badge: '账号授权' },
  { driver: '123Pan', name: '123 云盘', tagline: '全速传输与免登录分享解析', badge: '密码 / 授权' },
  { driver: 'Yun139', name: '移动云盘', tagline: '运营商高稳接口与家庭云兼容', badge: '短信验证' },
  { driver: 'TianYi', name: '天翼云盘', tagline: '电信高带宽直连挂载与增量备份', badge: '扫码 / 密码' }
]

const props = withDefaults(
  defineProps<{
    drives: DriveEntityDTO[]
    tabs: WorkspaceTabsController
    tree: DriveTreeController
    quickAccess: QuickAccessController
    mounts: MountItem[]
    tempMounts: TempShareMountItem[]
    mountIssueHint?: MountIssueHintDTO | null
    gatewayAddr: string
    layoutMode: 'desktop' | 'tablet' | 'phone'
    loadingDrives?: boolean
    appVersion?: string
    clipboard: CloudClipboardState | null
    internalDrag: InternalDragPayload | null
  }>(),
  {
    mountIssueHint: null,
    loadingDrives: false,
    appVersion: APP_RELEASE_VERSION
  }
)

const emit = defineEmits<{
  openAddDrive: [driver?: string]
  openDriveSettings: [driveId: string]
  openDedupe: []
  openDrawer: []
  reload: []
  poolCreated: [pool: UnionPoolDTO]
  selectFile: [payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO } | null]
  openProperties: [payload: { drive: DriveEntityDTO; entry: DriveFileEntryDTO }]
  'update:clipboard': [payload: CloudClipboardState | null]
  internalDragChange: [payload: InternalDragPayload | null]
  navigateTransfers: []
  cloudEnqueued: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

// 欢迎页目录与导入状态
const catalog = ref<DriveConnectCatalogResponse | null>(null)
const showExtendedWelcome = ref(false)
const showImportPairSheet = ref(false)
const pairURIInput = ref('')
const pairReadOnly = ref(true)
const pairBusy = ref(false)

const leftPaneRef = ref<InstanceType<typeof DrivePane> | null>(null)
const rightPaneRef = ref<InstanceType<typeof DrivePane> | null>(null)

const tabList = computed(() => props.tabs.tabs.value)
const leftTab = computed(() => props.tabs.leftTab.value)
const rightTab = computed(() => props.tabs.rightTab.value)
const leftTabId = computed(() => props.tabs.leftTabId.value)
const rightTabId = computed(() => props.tabs.rightTabId.value)
const splitEnabled = computed(() => props.tabs.splitEnabled.value)
const canSplit = computed(() => props.tabs.canSplit.value)
const effectiveFocusedPane = computed(() => props.tabs.effectiveFocusedPane.value)
const focusedLocation = computed(() => props.tabs.focusedLocation.value)
const activeDriveIdInFocused = computed(() =>
  focusedLocation.value.kind === 'drive' ? focusedLocation.value.driveId : ''
)

const welcomePrimaryCards = computed<FallbackProviderCard[]>(() => {
  if (catalog.value?.primary?.length) {
    return catalog.value.primary.map((p) => ({
      driver: p.driver,
      name: p.name,
      tagline: p.tagline,
      badge: p.primary_label
    }))
  }
  return FALLBACK_PRIMARY_DRIVES
})

const welcomeExtendedCards = computed<FallbackProviderCard[]>(() => {
  if (catalog.value?.extended?.length) {
    return catalog.value.extended.map((p) => ({
      driver: p.driver,
      name: p.name,
      tagline: p.tagline,
      badge: p.primary_label
    }))
  }
  return FALLBACK_EXTENDED_DRIVES
})

function isDriveUnavailable(d: DriveEntityDTO): boolean {
  const st = (d.status || '').toLowerCase()
  const disconnected =
    st === 'need_relogin' ||
    st === 'error' ||
    st === 'disabled' ||
    st === 'offline' ||
    st === 'disconnected'
  return !d.mounted || disconnected
}

async function loadWelcomeCatalog() {
  if (catalog.value) return
  try {
    catalog.value = await api.getDriveConnectCatalog()
  } catch {
    // fallback cards already provided
  }
}

watch(
  () => props.drives.length,
  (len) => {
    if (len === 0) void loadWelcomeCatalog()
  },
  { immediate: true }
)

async function handleImportPairSubmit() {
  const raw = pairURIInput.value.trim()
  if (!raw || pairBusy.value) return
  pairBusy.value = true
  try {
    const res = await api.importPairQR(raw, pairReadOnly.value)
    showImportPairSheet.value = false
    pairURIInput.value = ''
    emit('notify', 'success', `已导入设备配对「${res.peer.label}」`)
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导入设备配对失败')
  } finally {
    pairBusy.value = false
  }
}

function oppositePaneRef(pane: PaneSide) {
  return pane === 'left' ? rightPaneRef.value : leftPaneRef.value
}

function focusedPaneRef() {
  return effectiveFocusedPane.value === 'right' && rightPaneRef.value
    ? rightPaneRef.value
    : leftPaneRef.value
}

function handlePaneTransferCompleted(
  fromPane: PaneSide,
  info: {
    sourceDriveId: string
    targetDriveId: string
    targetRelDir: string
    mode: 'move' | 'copy'
    asyncCloud: boolean
  }
) {
  oppositePaneRef(fromPane)?.refreshIfShowingDrives([info.sourceDriveId, info.targetDriveId])
}

function handlePaneDriveMutated(fromPane: PaneSide, driveId: string) {
  oppositePaneRef(fromPane)?.refreshIfShowingDrives([driveId])
}

async function handleExternalDropToDrive(payload: {
  targetDrive: DriveEntityDTO
  targetRelDir?: string
  sourceDriveId: string
  paths: string[]
  copy: boolean
}) {
  const pane = focusedPaneRef()
  if (pane) {
    await pane.handleExternalDropToDrive(payload)
  }
}

async function jumpToQuickAccess(item: QuickAccessItemDTO) {
  const pane = focusedPaneRef()
  if (pane) {
    await pane.jumpToQuickAccess(item)
    return
  }
  props.tabs.navigateFocused({
    kind: 'drive',
    driveId: item.drive_id,
    path: item.path || '/'
  })
}

async function handleTabDrop(payload: {
  tab: WorkspaceTab
  sourceDriveId: string
  paths: string[]
  copy: boolean
}) {
  if (payload.tab.location.kind !== 'drive') return
  const targetDriveId = payload.tab.location.driveId
  const targetDrive = props.drives.find((d) => d.id === targetDriveId)
  if (!targetDrive) return
  const pane = focusedPaneRef()
  if (pane) {
    await pane.handleExternalDropToDrive({
      targetDrive,
      targetRelDir: payload.tab.location.path,
      sourceDriveId: payload.sourceDriveId,
      paths: payload.paths,
      copy: payload.copy
    })
  }
  if (leftTab.value.id === payload.tab.id) {
    leftPaneRef.value?.refreshIfShowingDrives([targetDrive.id, payload.sourceDriveId])
  } else if (rightTab.value?.id === payload.tab.id) {
    rightPaneRef.value?.refreshIfShowingDrives([targetDrive.id, payload.sourceDriveId])
  }
}

function isEditableInputEl(target: EventTarget | null): boolean {
  const active = (target instanceof HTMLElement ? target : document.activeElement) as HTMLElement | null
  if (!active) return false
  const tag = active.tagName
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || Boolean(active.isContentEditable)
}

const showBatchRename = ref(false)
const batchRenameDriveId = ref('')
const batchRenamePaths = ref<string[]>([])
const batchRenameLoading = ref(false)
const showFolderDiff = ref(false)
const folderDiffLeftPath = ref('')
const showOfflineSheet = ref(false)
const offlineInitAccountId = ref('')
const offlineInitTargetDir = ref('/')
const showTrashSheet = ref(false)
const showPoolsSheet = ref(false)

async function openBatchRenameTool() {
  const loc = focusedLocation.value
  if (loc.kind !== 'drive' || !loc.driveId) {
    emit('notify', 'info', '请先打开具体网盘目录后再执行批量重命名')
    return
  }
  if (batchRenameLoading.value) return
  batchRenameLoading.value = true
  try {
    const res = await api.listDriveFiles(loc.driveId, { path: loc.path || '/' })
    const paths = (res.entries ?? [])
      .filter((it) => it.name !== '.rockpan_trash')
      .map((it) => it.path)
    if (paths.length === 0) {
      emit('notify', 'info', '当前目录暂无可批量重命名的条目')
      return
    }
    batchRenameDriveId.value = loc.driveId
    batchRenamePaths.value = paths
    showBatchRename.value = true
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '读取当前目录文件列表失败')
  } finally {
    batchRenameLoading.value = false
  }
}

function openFolderDiffTool() {
  let leftVfsPath = ''
  const loc = focusedLocation.value
  if (loc.kind === 'drive' && loc.driveId) {
    const m = props.mounts.find((item) => item.account_id === loc.driveId)
    if (m) {
      const mountBase = m.vfs_path.replace(/\/+$/, '') || ''
      const rel = (loc.path || '/').replace(/^\/+/, '')
      leftVfsPath = rel ? `${mountBase}/${rel}` : m.vfs_path
    }
  }
  folderDiffLeftPath.value = leftVfsPath
  showFolderDiff.value = true
}

function openOfflineDownloadTool() {
  const loc = focusedLocation.value
  if (loc.kind === 'drive' && loc.driveId) {
    offlineInitAccountId.value = loc.driveId
    offlineInitTargetDir.value = loc.path || '/'
  } else {
    const firstWritable = props.drives.find((d) => !d.is_temp_share && !d.is_union_pool && !d.read_only)
    offlineInitAccountId.value = firstWritable?.id ?? ''
    offlineInitTargetDir.value = '/'
  }
  showOfflineSheet.value = true
}

function handleBatchRenameMutated() {
  if (batchRenameDriveId.value) {
    leftPaneRef.value?.refreshIfShowingDrives([batchRenameDriveId.value])
    rightPaneRef.value?.refreshIfShowingDrives([batchRenameDriveId.value])
  }
}

function handleTrashRestored() {
  emit('reload')
  const ids = props.drives.map((d) => d.id)
  leftPaneRef.value?.refreshIfShowingDrives(ids)
  rightPaneRef.value?.refreshIfShowingDrives(ids)
}

function anyModalOpen(): boolean {
  return Boolean(
    showImportPairSheet.value ||
      showBatchRename.value ||
      showFolderDiff.value ||
      showOfflineSheet.value ||
      showTrashSheet.value ||
      showPoolsSheet.value ||
      leftPaneRef.value?.hasBlockingModalOpen() ||
      rightPaneRef.value?.hasBlockingModalOpen()
  )
}

function handleWorkspaceKeydown(ev: KeyboardEvent) {
  if (props.drives.length === 0 || anyModalOpen()) return
  const key = ev.key.toLowerCase()
  const ctrlOrMeta = ev.ctrlKey || ev.metaKey
  const inInput = isEditableInputEl(ev.target)

  if ((ctrlOrMeta || ev.altKey) && !ev.shiftKey && (ev.key === '\\' || ev.code === 'Backslash')) {
    ev.preventDefault()
    props.tabs.toggleSplit()
    return
  }
  if (ev.ctrlKey && !ev.altKey && ev.key === 'Tab') {
    ev.preventDefault()
    props.tabs.cycleTab(ev.shiftKey ? -1 : 1)
    return
  }
  if (inInput) return

  if (ctrlOrMeta && !ev.shiftKey && !ev.altKey && key === 't') {
    ev.preventDefault()
    props.tabs.openNewTab()
    return
  }
  if (ctrlOrMeta && !ev.shiftKey && !ev.altKey && key === 'w') {
    ev.preventDefault()
    props.tabs.closeFocusedTab()
    return
  }
  if (!ctrlOrMeta && !ev.altKey && !ev.shiftKey && ev.key === 'F6' && splitEnabled.value) {
    ev.preventDefault()
    props.tabs.toggleFocusedPane()
  }
}

defineExpose({ handleExternalDropToDrive, jumpToQuickAccess })

onMounted(() => window.addEventListener('keydown', handleWorkspaceKeydown))
onUnmounted(() => window.removeEventListener('keydown', handleWorkspaceKeydown))
</script>

<template>
  <!-- 一、零网盘新手引导欢迎页 -->
  <section v-if="drives.length === 0" class="rp-welcome" aria-label="欢迎添加网盘">
    <div class="rp-welcome__inner">
      <div class="rp-welcome__hero">
        <div class="rp-welcome__logo">
          <Cloud :size="28" :stroke-width="1.6" />
        </div>
        <div class="rp-welcome__version">
          <span class="rp-welcome__version-pill rp-tabular" aria-label="当前版本">
            RockPan {{ appVersion }}
          </span>
        </div>
        <h1 class="rp-welcome__title">连接您的第一个云端网盘</h1>
        <p class="rp-welcome__sub">
          选择一个常用网盘扫码或浏览器一键授权，随后即可在「全部网盘」统一目录树中跨盘浏览、搜索与拖放整理。
        </p>
      </div>

      <div class="rp-welcome__grid">
        <button
          v-for="card in welcomePrimaryCards"
          :key="card.driver"
          type="button"
          class="rp-welcome__card"
          @click="emit('openAddDrive', card.driver)"
        >
          <div class="rp-welcome__card-top">
            <HardDrive :size="18" :stroke-width="1.6" class="rp-welcome__card-icon" />
            <span class="rp-welcome__card-badge">{{ card.badge }}</span>
          </div>
          <div class="rp-welcome__card-name">{{ card.name }}</div>
          <div class="rp-welcome__card-desc">{{ card.tagline }}</div>
        </button>
      </div>

      <div class="rp-welcome__extended">
        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-btn--sm rp-welcome__ext-toggle"
          @click="showExtendedWelcome = !showExtendedWelcome"
        >
          <span>更多扩展网盘</span>
          <ChevronUp v-if="showExtendedWelcome" :size="15" :stroke-width="1.6" />
          <ChevronDown v-else :size="15" :stroke-width="1.6" />
        </button>

        <div v-if="showExtendedWelcome" class="rp-welcome__grid rp-welcome__grid--ext">
          <button
            v-for="card in welcomeExtendedCards"
            :key="card.driver"
            type="button"
            class="rp-welcome__card"
            @click="emit('openAddDrive', card.driver)"
          >
            <div class="rp-welcome__card-top">
              <HardDrive :size="18" :stroke-width="1.6" class="rp-welcome__card-icon" />
              <span class="rp-welcome__card-badge">{{ card.badge }}</span>
            </div>
            <div class="rp-welcome__card-name">{{ card.name }}</div>
            <div class="rp-welcome__card-desc">{{ card.tagline }}</div>
          </button>
        </div>
      </div>

      <div class="rp-welcome__pair">
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          @click="showImportPairSheet = true"
        >
          <QrCode :size="16" :stroke-width="1.6" />
          <span>从电脑扫码导入配对</span>
        </button>
      </div>
    </div>

    <RpSheet :open="showImportPairSheet" title="从电脑导入配对" @close="showImportPairSheet = false">
      <p class="rp-dw__sheet-desc">
        在已配对的电脑端 RockPan「设置 → 移动端安全配对」生成二维码或配对链接后，粘贴到下方即可接入全部共享网盘。
      </p>
      <div class="rp-dw__field">
        <label class="rp-label" for="welcome-pair-uri">配对链接或 JSON 文本</label>
        <textarea
          id="welcome-pair-uri"
          v-model="pairURIInput"
          rows="3"
          class="rp-input rp-dw__textarea"
          placeholder="粘贴 rockpan://pair?... 或扫描二维码解析文本"
        />
      </div>
      <label class="rp-dw__check-row">
        <input v-model="pairReadOnly" type="checkbox" />
        <span>以只读模式安全挂载对端网盘（推荐）</span>
      </label>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showImportPairSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="pairBusy || !pairURIInput.trim()"
          @click="handleImportPairSubmit"
        >
          {{ pairBusy ? '导入中…' : '确认导入配对' }}
        </button>
      </template>
    </RpSheet>
  </section>

  <!-- 二、多标签页 + 可切换双栏分屏工作区 -->
  <section v-else class="rp-dw" aria-label="网盘聚合工作区">
    <!-- 手机端无侧边栏时的顶部快速切换条（包含全部网盘与各盘胶囊） -->
    <div v-if="layoutMode === 'phone'" class="rp-dw__phone-switcher">
      <div class="rp-dw__phone-pills">
        <button
          type="button"
          class="rp-dw__phone-pill"
          :class="{ 'rp-dw__phone-pill--active': focusedLocation.kind === 'root' }"
          @click="tabs.navigateFocused({ kind: 'root' })"
        >
          <span>全部网盘</span>
        </button>
        <button
          v-for="drv in drives"
          :key="drv.id"
          type="button"
          class="rp-dw__phone-pill"
          :class="{
            'rp-dw__phone-pill--active': focusedLocation.kind === 'drive' && activeDriveIdInFocused === drv.id,
            'rp-dw__phone-pill--unavailable': isDriveUnavailable(drv)
          }"
          @click="tabs.navigateFocused({ kind: 'drive', driveId: drv.id, path: '/' })"
        >
          <span>{{ drv.name || drv.driver_title }}</span>
          <span v-if="drv.mounted && drv.letter" class="rp-dw__phone-letter rp-tabular">
            {{ drv.letter }}
          </span>
        </button>
      </div>
      <button
        type="button"
        class="rp-dw__icon-btn"
        aria-label="添加网盘"
        @click="emit('openAddDrive')"
      >
        <Plus :size="17" :stroke-width="1.7" />
      </button>
    </div>

    <!-- 桌面 / 平板顶部多标签页与双栏切换栏 -->
    <WorkspaceTabBar
      v-if="layoutMode !== 'phone'"
      :tabs="tabList"
      :drives="drives"
      :left-tab-id="leftTabId"
      :right-tab-id="rightTabId"
      :focused-pane="effectiveFocusedPane"
      :split-enabled="splitEnabled"
      :can-split="canSplit"
      :internal-drag="internalDrag"
      @select-tab="tabs.selectTab"
      @new-tab="tabs.openNewTab()"
      @close-tab="tabs.closeTab"
      @toggle-split="tabs.toggleSplit()"
      @swap-panes="tabs.swapPanes()"
      @drop-on-tab="handleTabDrop"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <!-- P5 协同工具条：批重命名 / 目录差异对比 / 离线下载 / 防误删回收站 / 多盘合并池 -->
    <div class="rp-dw__tools-bar" role="toolbar" aria-label="P5 效率与协同工具">
      <button
        type="button"
        class="rp-btn rp-btn--subtle rp-btn--sm"
        :disabled="batchRenameLoading"
        @click="openBatchRenameTool"
      >
        <FileEdit :size="14" :stroke-width="1.6" />
        <span>批量重命名</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--subtle rp-btn--sm"
        @click="openFolderDiffTool"
      >
        <GitCompareArrows :size="14" :stroke-width="1.6" />
        <span>目录对比</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--subtle rp-btn--sm"
        @click="openOfflineDownloadTool"
      >
        <CloudDownload :size="14" :stroke-width="1.6" />
        <span>离线下载</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--subtle rp-btn--sm"
        @click="showTrashSheet = true"
      >
        <Trash2 :size="14" :stroke-width="1.6" />
        <span>回收站</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--subtle rp-btn--sm"
        @click="showPoolsSheet = true"
      >
        <Database :size="14" :stroke-width="1.6" />
        <span>合并池与配额</span>
      </button>
    </div>

    <!-- 主浏览区：单栏或左右双栏并排 -->
    <div class="rp-dw__panes" :class="{ 'rp-dw__panes--split': splitEnabled }">
      <DrivePane
        ref="leftPaneRef"
        pane-id="left"
        :tab="leftTab"
        :can-go-back="tabs.canGoBack(leftTab.id)"
        :can-go-forward="tabs.canGoForward(leftTab.id)"
        :can-go-up="tabs.canGoUp(leftTab.id)"
        :is-split="splitEnabled"
        :is-focused="effectiveFocusedPane === 'left'"
        :drives="drives"
        :tree="tree"
        :quick-access="quickAccess"
        :mounts="mounts"
        :temp-mounts="tempMounts"
        :mount-issue-hint="mountIssueHint"
        :gateway-addr="gatewayAddr"
        :layout-mode="layoutMode"
        :loading-drives="loadingDrives"
        :clipboard="clipboard"
        :internal-drag="internalDrag"
        @focus-pane="tabs.setFocusedPane('left')"
        @navigate="(loc) => tabs.navigateTab(leftTab.id, loc)"
        @go-back="tabs.goBackTab(leftTab.id)"
        @go-forward="tabs.goForwardTab(leftTab.id)"
        @go-up="tabs.goUpTab(leftTab.id)"
        @update-sort-by="(v) => tabs.updateTabSort(leftTab.id, v)"
        @toggle-sort-order="tabs.toggleTabSortOrder(leftTab.id)"
        @update-view-mode="(v) => tabs.updateTabViewMode(leftTab.id, v)"
        @update-filter-query="(v) => tabs.updateTabFilter(leftTab.id, v)"
        @open-add-drive="emit('openAddDrive', $event)"
        @open-drive-settings="emit('openDriveSettings', $event)"
        @open-dedupe="emit('openDedupe')"
        @open-drawer="emit('openDrawer')"
        @reload="emit('reload')"
        @select-file="emit('selectFile', $event)"
        @open-properties="emit('openProperties', $event)"
        @update:clipboard="emit('update:clipboard', $event)"
        @internal-drag-change="emit('internalDragChange', $event)"
        @transfer-completed="(info) => handlePaneTransferCompleted('left', info)"
        @drive-mutated="(id) => handlePaneDriveMutated('left', id)"
        @navigate-transfers="emit('navigateTransfers')"
        @cloud-enqueued="emit('cloudEnqueued')"
        @notify="(t, m) => emit('notify', t, m)"
      />

      <DrivePane
        v-if="splitEnabled && rightTab"
        ref="rightPaneRef"
        pane-id="right"
        :tab="rightTab"
        :can-go-back="tabs.canGoBack(rightTab.id)"
        :can-go-forward="tabs.canGoForward(rightTab.id)"
        :can-go-up="tabs.canGoUp(rightTab.id)"
        :is-split="true"
        :is-focused="effectiveFocusedPane === 'right'"
        :drives="drives"
        :tree="tree"
        :quick-access="quickAccess"
        :mounts="mounts"
        :temp-mounts="tempMounts"
        :mount-issue-hint="mountIssueHint"
        :gateway-addr="gatewayAddr"
        :layout-mode="layoutMode"
        :loading-drives="loadingDrives"
        :clipboard="clipboard"
        :internal-drag="internalDrag"
        @focus-pane="tabs.setFocusedPane('right')"
        @navigate="(loc) => rightTab && tabs.navigateTab(rightTab.id, loc)"
        @go-back="rightTab && tabs.goBackTab(rightTab.id)"
        @go-forward="rightTab && tabs.goForwardTab(rightTab.id)"
        @go-up="rightTab && tabs.goUpTab(rightTab.id)"
        @update-sort-by="(v) => rightTab && tabs.updateTabSort(rightTab.id, v)"
        @toggle-sort-order="rightTab && tabs.toggleTabSortOrder(rightTab.id)"
        @update-view-mode="(v) => rightTab && tabs.updateTabViewMode(rightTab.id, v)"
        @update-filter-query="(v) => rightTab && tabs.updateTabFilter(rightTab.id, v)"
        @open-add-drive="emit('openAddDrive', $event)"
        @open-drive-settings="emit('openDriveSettings', $event)"
        @open-dedupe="emit('openDedupe')"
        @open-drawer="emit('openDrawer')"
        @reload="emit('reload')"
        @select-file="emit('selectFile', $event)"
        @open-properties="emit('openProperties', $event)"
        @update:clipboard="emit('update:clipboard', $event)"
        @internal-drag-change="emit('internalDragChange', $event)"
        @transfer-completed="(info) => handlePaneTransferCompleted('right', info)"
        @drive-mutated="(id) => handlePaneDriveMutated('right', id)"
        @navigate-transfers="emit('navigateTransfers')"
        @cloud-enqueued="emit('cloudEnqueued')"
        @notify="(t, m) => emit('notify', t, m)"
      />
    </div>

    <BatchRenameModal
      v-if="showBatchRename"
      :open="showBatchRename"
      :drive-id="batchRenameDriveId"
      :paths="batchRenamePaths"
      @close="showBatchRename = false"
      @executed="handleBatchRenameMutated"
      @rolled-back="handleBatchRenameMutated"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <FolderDiffModal
      v-if="showFolderDiff"
      :open="showFolderDiff"
      initial-left-kind="cloud"
      :initial-left-path="folderDiffLeftPath"
      initial-right-kind="local"
      @close="showFolderDiff = false"
      @synced="emit('navigateTransfers')"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <OfflineDownloadSheet
      v-if="showOfflineSheet"
      :open="showOfflineSheet"
      :drives="drives"
      :initial-account-id="offlineInitAccountId"
      :initial-target-dir="offlineInitTargetDir"
      @close="showOfflineSheet = false"
      @submitted="emit('reload')"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <TrashCenterSheet
      v-if="showTrashSheet"
      :open="showTrashSheet"
      :drives="drives"
      @close="showTrashSheet = false"
      @restored="handleTrashRestored"
      @notify="(t, m) => emit('notify', t, m)"
    />

    <Teleport to="body">
      <RpSheet
        v-if="showPoolsSheet"
        :open="showPoolsSheet"
        title="多盘合并池与配额总览"
        @close="showPoolsSheet = false"
      >
        <StoragePoolsView
          :drives="drives"
          @pools-changed="emit('reload')"
          @pool-created="
            (p) => {
              showPoolsSheet = false
              emit('poolCreated', p)
            }
          "
          @notify="(t, m) => emit('notify', t, m)"
        />
      </RpSheet>
    </Teleport>
  </section>
</template>

<style scoped>
.rp-welcome {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  min-height: 100%;
  padding: var(--space-4) 0;
}

.rp-welcome__inner {
  width: 100%;
  max-width: 52rem;
  display: flex;
  flex-direction: column;
  gap: var(--space-6);
}

.rp-welcome__hero {
  text-align: center;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-2);
}

.rp-welcome__logo {
  width: 3.5rem;
  height: 3.5rem;
  border-radius: var(--radius-lg);
  background-color: var(--color-bg-active);
  color: var(--color-accent-text);
  border: 1px solid var(--color-accent-tint);
  display: flex;
  align-items: center;
  justify-content: center;
}

.rp-welcome__version {
  display: flex;
  justify-content: center;
}

.rp-welcome__version-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.125rem var(--space-3);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.4;
}

.rp-welcome__title {
  margin: 0;
  font-size: var(--text-title-1);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-welcome__sub {
  margin: 0;
  max-width: 34rem;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-welcome__grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(12.5rem, 1fr));
  gap: var(--space-3);
}

.rp-welcome__grid--ext {
  margin-top: var(--space-3);
}

.rp-welcome__card {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
  text-align: left;
  cursor: pointer;
  transition: transform var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press),
    box-shadow var(--dur-fast) var(--ease-press);
}

.rp-welcome__card:hover {
  border-color: var(--color-accent);
  box-shadow: var(--shadow-elevated);
  transform: translateY(-1px);
}

.rp-welcome__card-top {
  width: 100%;
  display: flex;
  align-items: center;
  justify-content: space-between;
}

.rp-welcome__card-icon {
  color: var(--color-accent-text);
}

.rp-welcome__card-badge {
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-welcome__card-name {
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-welcome__card-desc {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-welcome__extended {
  display: flex;
  flex-direction: column;
  align-items: center;
}

.rp-welcome__ext-toggle {
  min-width: 11rem;
}

.rp-welcome__pair {
  display: flex;
  justify-content: center;
}

.rp-dw {
  position: relative;
  flex: 1;
  min-width: 0;
  min-height: 0;
  height: 100%;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-dw__tools-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-dw__panes {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  gap: var(--space-3);
}

.rp-dw__panes--split {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: var(--space-3);
}

.rp-dw__phone-switcher {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-dw__phone-pills {
  flex: 1;
  min-width: 0;
  display: flex;
  gap: var(--space-2);
  overflow-x: auto;
  padding: var(--space-1) 0;
}

.rp-dw__phone-pill {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2.125rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
}

.rp-dw__phone-pill--active {
  background-color: var(--color-accent);
  border-color: var(--color-accent);
  color: var(--color-accent-contrast);
}

.rp-dw__phone-pill--unavailable {
  color: var(--color-red-text);
  border-color: var(--color-red);
}

.rp-dw__phone-pill--unavailable.rp-dw__phone-pill--active {
  background-color: var(--color-red);
  border-color: var(--color-red);
  color: var(--color-accent-contrast);
}

.rp-dw__phone-letter {
  opacity: 0.9;
}

.rp-dw__icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2.125rem;
  height: 2.125rem;
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-dw__sheet-desc {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-label-secondary);
  line-height: 1.5;
}

.rp-dw__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-dw__textarea {
  padding: var(--space-2) var(--space-3);
  min-height: 5.5rem;
  resize: vertical;
}

.rp-dw__check-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  color: var(--color-label-primary);
  cursor: pointer;
}
</style>
