import { computed, ref, type Ref } from 'vue'
import type { DriveEntityDTO } from '../api/client'
import {
  isSameLocation,
  normalizeRelPath,
  parentRelPath,
  type WorkspaceLocation
} from './useWorkspaceNavigation'

export type PaneSide = 'left' | 'right'

export const MAX_WORKSPACE_TABS = 12

export interface WorkspaceTab {
  id: string
  location: WorkspaceLocation
  historyStack: WorkspaceLocation[]
  historyIndex: number
  sortBy: 'name' | 'size' | 'mtime'
  sortOrder: 'asc' | 'desc'
  viewMode: 'list' | 'grid'
  filterQuery: string
}

export interface TabDisplayMeta {
  label: string
  tooltip: string
  isRoot: boolean
  driveUnavailable: boolean
}

function cloneLocation(loc: WorkspaceLocation): WorkspaceLocation {
  if (loc.kind === 'root') {
    return { kind: 'root' }
  }
  return {
    kind: 'drive',
    driveId: loc.driveId,
    path: normalizeRelPath(loc.path)
  }
}

function readDefaultViewMode(): 'list' | 'grid' {
  if (typeof window === 'undefined') return 'list'
  return localStorage.getItem('rockpan_file_view') === 'grid' ? 'grid' : 'list'
}

function isDriveUnavailable(drv: DriveEntityDTO | undefined): boolean {
  if (!drv) return true
  const st = (drv.status || '').toLowerCase()
  const disconnected =
    st === 'need_relogin' ||
    st === 'error' ||
    st === 'disabled' ||
    st === 'offline' ||
    st === 'disconnected'
  return !drv.mounted || disconnected
}

export function getTabDisplayMeta(tab: WorkspaceTab, drives: DriveEntityDTO[]): TabDisplayMeta {
  const loc = tab.location
  if (loc.kind === 'root') {
    return {
      label: '全部网盘',
      tooltip: '全部网盘 · 聚合总览',
      isRoot: true,
      driveUnavailable: false
    }
  }

  const drv = drives.find((d) => d.id === loc.driveId)
  const driveName = drv?.name || drv?.driver_title || drv?.driver || '网盘'
  const normPath = normalizeRelPath(loc.path)
  const leaf = normPath === '/' ? '' : normPath.split('/').filter(Boolean).pop() || ''
  const label = leaf ? `${leaf} · ${driveName}` : driveName
  const tooltip =
    normPath === '/'
      ? `${driveName}${drv?.mounted && drv?.letter ? ` (${drv.letter})` : ''}`
      : `${driveName} · ${normPath}`

  return {
    label,
    tooltip,
    isRoot: false,
    driveUnavailable: isDriveUnavailable(drv)
  }
}

/**
 * 管理工作区多标签页、历史导航状态以及左右双栏分屏聚焦状态。
 */
export function useWorkspaceTabs(options: {
  drives: Ref<DriveEntityDTO[]>
  layoutMode: Ref<'desktop' | 'tablet' | 'phone'>
  onNotify?: (tone: 'info' | 'success' | 'warn' | 'error', msg: string) => void
}) {
  let tabSeq = 0

  function createTab(initialLoc: WorkspaceLocation = { kind: 'root' }): WorkspaceTab {
    const norm = cloneLocation(initialLoc)
    return {
      id: `ws-tab-${++tabSeq}`,
      location: norm,
      historyStack: [cloneLocation(norm)],
      historyIndex: 0,
      sortBy: 'name',
      sortOrder: 'asc',
      viewMode: readDefaultViewMode(),
      filterQuery: ''
    }
  }

  const initialTab = createTab({ kind: 'root' })
  const tabs = ref<WorkspaceTab[]>([initialTab])
  const leftTabId = ref<string>(initialTab.id)
  const rightTabId = ref<string>('')
  const lastRightTabId = ref<string>('')
  const splitWanted = ref(false)
  const focusedPane = ref<PaneSide>('left')

  const canSplit = computed(() => options.layoutMode.value === 'desktop')

  const leftTab = computed<WorkspaceTab>(
    () => tabs.value.find((t) => t.id === leftTabId.value) ?? tabs.value[0]
  )

  const rightTab = computed<WorkspaceTab | null>(() => {
    if (!rightTabId.value) return null
    const hit = tabs.value.find((t) => t.id === rightTabId.value)
    return hit && hit.id !== leftTab.value.id ? hit : null
  })

  const splitEnabled = computed(() => canSplit.value && splitWanted.value && Boolean(rightTab.value))

  const effectiveFocusedPane = computed<PaneSide>(() =>
    splitEnabled.value ? focusedPane.value : 'left'
  )

  const focusedTab = computed<WorkspaceTab>(() =>
    effectiveFocusedPane.value === 'right' && rightTab.value ? rightTab.value : leftTab.value
  )

  const focusedLocation = computed<WorkspaceLocation>(() => focusedTab.value.location)

  const hasVisibleDrivePane = computed<boolean>(
    () =>
      leftTab.value.location.kind === 'drive' ||
      (splitEnabled.value && rightTab.value?.location.kind === 'drive')
  )

  function findTab(tabId: string): WorkspaceTab | undefined {
    return tabs.value.find((t) => t.id === tabId)
  }

  function canGoBack(tabId: string): boolean {
    const tab = findTab(tabId)
    return Boolean(tab && tab.historyIndex > 0)
  }

  function canGoForward(tabId: string): boolean {
    const tab = findTab(tabId)
    return Boolean(tab && tab.historyIndex < tab.historyStack.length - 1)
  }

  function canGoUp(tabId: string): boolean {
    const tab = findTab(tabId)
    return Boolean(tab && tab.location.kind === 'drive')
  }

  function setFocusedPane(pane: PaneSide) {
    focusedPane.value = pane === 'right' && splitEnabled.value ? 'right' : 'left'
  }

  function toggleFocusedPane() {
    if (!splitEnabled.value) return
    focusedPane.value = focusedPane.value === 'left' ? 'right' : 'left'
  }

  function navigateTab(tabId: string, nextLoc: WorkspaceLocation) {
    const tab = findTab(tabId)
    if (!tab) return
    const normalized = cloneLocation(nextLoc)
    if (isSameLocation(tab.location, normalized)) return

    const prevDriveId = tab.location.kind === 'drive' ? tab.location.driveId : ''
    const nextDriveId = normalized.kind === 'drive' ? normalized.driveId : ''
    if (prevDriveId !== nextDriveId) {
      tab.filterQuery = ''
    }

    const nextStack = tab.historyStack.slice(0, tab.historyIndex + 1)
    nextStack.push(cloneLocation(normalized))
    if (nextStack.length > 60) {
      nextStack.shift()
    }
    tab.historyStack = nextStack
    tab.historyIndex = nextStack.length - 1
    tab.location = normalized
  }

  function navigatePane(pane: PaneSide, nextLoc: WorkspaceLocation) {
    const target = pane === 'right' && rightTab.value ? rightTab.value : leftTab.value
    navigateTab(target.id, nextLoc)
  }

  function navigateFocused(nextLoc: WorkspaceLocation) {
    navigateTab(focusedTab.value.id, nextLoc)
  }

  function goBackTab(tabId: string) {
    const tab = findTab(tabId)
    if (!tab || tab.historyIndex <= 0) return
    const prevDriveId = tab.location.kind === 'drive' ? tab.location.driveId : ''
    tab.historyIndex -= 1
    const next = cloneLocation(tab.historyStack[tab.historyIndex])
    const nextDriveId = next.kind === 'drive' ? next.driveId : ''
    if (prevDriveId !== nextDriveId) {
      tab.filterQuery = ''
    }
    tab.location = next
  }

  function goForwardTab(tabId: string) {
    const tab = findTab(tabId)
    if (!tab || tab.historyIndex >= tab.historyStack.length - 1) return
    const prevDriveId = tab.location.kind === 'drive' ? tab.location.driveId : ''
    tab.historyIndex += 1
    const next = cloneLocation(tab.historyStack[tab.historyIndex])
    const nextDriveId = next.kind === 'drive' ? next.driveId : ''
    if (prevDriveId !== nextDriveId) {
      tab.filterQuery = ''
    }
    tab.location = next
  }

  function goUpTab(tabId: string) {
    const tab = findTab(tabId)
    if (!tab || tab.location.kind !== 'drive') return
    const norm = normalizeRelPath(tab.location.path)
    if (norm === '/') {
      navigateTab(tabId, { kind: 'root' })
      return
    }
    navigateTab(tabId, {
      kind: 'drive',
      driveId: tab.location.driveId,
      path: parentRelPath(norm)
    })
  }

  function updateTabSort(tabId: string, sortBy: 'name' | 'size' | 'mtime') {
    const tab = findTab(tabId)
    if (!tab) return
    tab.sortBy = sortBy
  }

  function toggleTabSortOrder(tabId: string) {
    const tab = findTab(tabId)
    if (!tab) return
    tab.sortOrder = tab.sortOrder === 'asc' ? 'desc' : 'asc'
  }

  function updateTabViewMode(tabId: string, viewMode: 'list' | 'grid') {
    const tab = findTab(tabId)
    if (!tab) return
    tab.viewMode = viewMode
    if (typeof window !== 'undefined') {
      localStorage.setItem('rockpan_file_view', viewMode)
    }
  }

  function updateTabFilter(tabId: string, query: string) {
    const tab = findTab(tabId)
    if (!tab) return
    tab.filterQuery = query
  }

  function openNewTab(
    initialLoc: WorkspaceLocation = { kind: 'root' },
    targetPane?: PaneSide
  ): WorkspaceTab | null {
    if (tabs.value.length >= MAX_WORKSPACE_TABS) {
      options.onNotify?.('info', `最多同时打开 ${MAX_WORKSPACE_TABS} 个工作区标签页`)
      return null
    }
    const tab = createTab(initialLoc)
    tabs.value.push(tab)
    const pane = targetPane ?? effectiveFocusedPane.value
    if (pane === 'right' && splitEnabled.value) {
      rightTabId.value = tab.id
      lastRightTabId.value = tab.id
      focusedPane.value = 'right'
    } else {
      leftTabId.value = tab.id
      focusedPane.value = 'left'
    }
    return tab
  }

  function selectTab(tabId: string) {
    const target = findTab(tabId)
    if (!target) return
    if (splitEnabled.value) {
      if (tabId === leftTab.value.id) {
        focusedPane.value = 'left'
        return
      }
      if (tabId === rightTab.value?.id) {
        focusedPane.value = 'right'
        return
      }
      if (focusedPane.value === 'right') {
        rightTabId.value = tabId
        lastRightTabId.value = tabId
      } else {
        leftTabId.value = tabId
      }
    } else {
      leftTabId.value = tabId
      focusedPane.value = 'left'
    }
  }

  function closeTab(tabId: string) {
    if (tabs.value.length <= 1) {
      if (tabs.value[0] && tabs.value[0].location.kind !== 'root') {
        navigateTab(tabs.value[0].id, { kind: 'root' })
      }
      return
    }

    const idx = tabs.value.findIndex((t) => t.id === tabId)
    if (idx < 0) return

    tabs.value = tabs.value.filter((t) => t.id !== tabId)

    if (leftTabId.value === tabId) {
      const preferred = tabs.value[Math.max(0, idx - 1)]
      const fallback =
        preferred && preferred.id !== rightTabId.value
          ? preferred
          : tabs.value.find((t) => t.id !== rightTabId.value)
      if (fallback) {
        leftTabId.value = fallback.id
      } else {
        splitWanted.value = false
        leftTabId.value = tabs.value[0].id
        rightTabId.value = ''
        lastRightTabId.value = ''
        focusedPane.value = 'left'
      }
    } else if (rightTabId.value === tabId) {
      const preferred = tabs.value[Math.max(0, idx - 1)]
      const fallback =
        preferred && preferred.id !== leftTabId.value
          ? preferred
          : tabs.value.find((t) => t.id !== leftTabId.value)
      if (fallback) {
        rightTabId.value = fallback.id
        lastRightTabId.value = fallback.id
      } else {
        splitWanted.value = false
        rightTabId.value = ''
        lastRightTabId.value = ''
        focusedPane.value = 'left'
      }
    }

    if (lastRightTabId.value === tabId) {
      lastRightTabId.value = ''
    }
  }

  function closeFocusedTab() {
    closeTab(focusedTab.value.id)
  }

  function cycleTab(delta: 1 | -1) {
    const len = tabs.value.length
    if (len <= 1) return
    const idx = tabs.value.findIndex((t) => t.id === focusedTab.value.id)
    const baseIdx = idx >= 0 ? idx : 0
    const nextIdx = (baseIdx + delta + len) % len
    selectTab(tabs.value[nextIdx].id)
  }

  function pickDefaultRightLocation(): WorkspaceLocation {
    if (leftTab.value.location.kind === 'drive') {
      const currentId = leftTab.value.location.driveId
      const another = options.drives.value.find((d) => d.id !== currentId)
      if (another) {
        return { kind: 'drive', driveId: another.id, path: '/' }
      }
      return { kind: 'root' }
    }
    if (options.drives.value.length > 0) {
      return { kind: 'drive', driveId: options.drives.value[0].id, path: '/' }
    }
    return { kind: 'root' }
  }

  function toggleSplit(force?: boolean) {
    const next = typeof force === 'boolean' ? force : !splitEnabled.value
    if (next) {
      if (!canSplit.value) {
        options.onNotify?.('info', '窗口宽度不足，请放宽桌面窗口后再开启双栏分屏')
        return
      }
      let chosen =
        tabs.value.find((t) => t.id === lastRightTabId.value && t.id !== leftTab.value.id) ??
        tabs.value.find((t) => t.id !== leftTab.value.id)
      if (!chosen) {
        if (tabs.value.length >= MAX_WORKSPACE_TABS) {
          options.onNotify?.('info', `已达标签页上限 (${MAX_WORKSPACE_TABS})，无法自动新建右侧标签页`)
          return
        }
        const created = createTab(pickDefaultRightLocation())
        tabs.value.push(created)
        chosen = created
      }
      rightTabId.value = chosen.id
      lastRightTabId.value = chosen.id
      splitWanted.value = true
      return
    }

    if (focusedPane.value === 'right' && rightTab.value) {
      const prevLeft = leftTab.value.id
      leftTabId.value = rightTab.value.id
      lastRightTabId.value = prevLeft
    } else if (rightTab.value) {
      lastRightTabId.value = rightTab.value.id
    }
    splitWanted.value = false
    focusedPane.value = 'left'
  }

  function swapPanes() {
    if (!splitEnabled.value || !rightTab.value) return
    const prevLeft = leftTab.value.id
    leftTabId.value = rightTab.value.id
    rightTabId.value = prevLeft
    lastRightTabId.value = prevLeft
  }

  function reconcileDrives(drivesList: DriveEntityDTO[]) {
    const validIds = new Set(drivesList.map((d) => d.id))
    for (const tab of tabs.value) {
      if (tab.location.kind === 'drive' && !validIds.has(tab.location.driveId)) {
        tab.location = { kind: 'root' }
        tab.filterQuery = ''
      }
      tab.historyStack = tab.historyStack.map((loc) =>
        loc.kind === 'drive' && !validIds.has(loc.driveId) ? { kind: 'root' } : loc
      )
      if (tab.historyIndex >= tab.historyStack.length) {
        tab.historyIndex = Math.max(0, tab.historyStack.length - 1)
      }
    }
  }

  function resetAll() {
    const fresh = createTab({ kind: 'root' })
    tabs.value = [fresh]
    leftTabId.value = fresh.id
    rightTabId.value = ''
    lastRightTabId.value = ''
    splitWanted.value = false
    focusedPane.value = 'left'
  }

  function setInitialLocation(loc: WorkspaceLocation) {
    const target = focusedTab.value
    if (!target) return
    const norm = cloneLocation(loc)
    target.location = norm
    target.historyStack = [cloneLocation(norm)]
    target.historyIndex = 0
    target.filterQuery = ''
  }

  return {
    tabs,
    leftTabId,
    rightTabId,
    splitEnabled,
    canSplit,
    leftTab,
    rightTab,
    focusedPane,
    effectiveFocusedPane,
    focusedTab,
    focusedLocation,
    hasVisibleDrivePane,
    canGoBack,
    canGoForward,
    canGoUp,
    setFocusedPane,
    toggleFocusedPane,
    navigateTab,
    navigatePane,
    navigateFocused,
    goBackTab,
    goForwardTab,
    goUpTab,
    updateTabSort,
    toggleTabSortOrder,
    updateTabViewMode,
    updateTabFilter,
    openNewTab,
    selectTab,
    closeTab,
    closeFocusedTab,
    cycleTab,
    toggleSplit,
    swapPanes,
    reconcileDrives,
    resetAll,
    setInitialLocation
  }
}

export type WorkspaceTabsController = ReturnType<typeof useWorkspaceTabs>
