import { computed, ref, watch, type Ref } from 'vue'
import type { DriveEntityDTO } from '../api/client'

export type WorkspaceLocation =
  | { kind: 'root' }
  | { kind: 'drive'; driveId: string; path: string }

export interface UnifiedBreadcrumbItem {
  key: string
  kind: 'root' | 'drive' | 'dir'
  driveId: string
  path: string
  label: string
}

export interface ActiveMountRootInfo {
  label: string
  isWindowsDrive: boolean
  prefix: string
}

export function normalizeRelPath(p: string | undefined | null): string {
  const raw = (p || '/').trim().replace(/\\/g, '/')
  const segs = raw.split('/').filter((s) => s && s !== '.')
  return segs.length === 0 ? '/' : `/${segs.join('/')}`
}

export function parentRelPath(p: string): string {
  const norm = normalizeRelPath(p)
  if (norm === '/') return '/'
  const idx = norm.lastIndexOf('/')
  return idx > 0 ? norm.slice(0, idx) : '/'
}

export function isSameLocation(a: WorkspaceLocation, b: WorkspaceLocation): boolean {
  if (a.kind !== b.kind) return false
  if (a.kind === 'root' && b.kind === 'root') return true
  if (a.kind === 'drive' && b.kind === 'drive') {
    return a.driveId === b.driveId && normalizeRelPath(a.path) === normalizeRelPath(b.path)
  }
  return false
}

export type AddressParseResult =
  | { ok: true; location: WorkspaceLocation }
  | { ok: false; cancelOnly?: boolean; message?: string }

export function parseAddressInput(
  rawInput: string,
  ctx: {
    location: WorkspaceLocation
    drives: DriveEntityDTO[]
    activeDrive: DriveEntityDTO | null
    activeMountRoot: ActiveMountRootInfo
  }
): AddressParseResult {
  const raw = rawInput.trim().replace(/\\/g, '/')
  if (!raw) {
    return { ok: false, cancelOnly: true }
  }

  const lower = raw.toLowerCase()
  if (raw === '全部网盘' || lower === 'all' || lower === 'root') {
    return { ok: true, location: { kind: 'root' } }
  }

  if (raw.startsWith('全部网盘/')) {
    const rest = raw.slice('全部网盘/'.length)
    const segs = rest.split('/').filter(Boolean)
    if (segs.some((s) => s === '..')) {
      return { ok: false, message: '路径不能包含越界上级目录符号 (..)' }
    }
    const driveToken = segs[0] || ''
    const matched = ctx.drives.find((d) => {
      const display = d.volume_name || d.name || d.driver_title || d.driver
      const withLetter = d.mounted && d.letter ? `${display} (${d.letter})` : display
      return (
        driveToken === display ||
        driveToken === withLetter ||
        driveToken === d.name ||
        (d.letter && driveToken.toUpperCase() === d.letter.toUpperCase())
      )
    })
    if (!matched) {
      return { ok: false, message: `未找到名为「${driveToken}」的已添加网盘` }
    }
    const subSegs = segs.slice(1).filter((s) => s !== '.')
    return {
      ok: true,
      location: {
        kind: 'drive',
        driveId: matched.id,
        path: subSegs.length === 0 ? '/' : `/${subSegs.join('/')}`
      }
    }
  }

  const winDriveMatch = /^([A-Za-z]:)(\/.*)?$/.exec(raw)
  if (winDriveMatch) {
    const typedLetter = winDriveMatch[1].toUpperCase()
    const subRaw = winDriveMatch[2] || '/'
    const subSegs = subRaw.split('/').filter(Boolean)
    if (subSegs.some((s) => s === '..')) {
      return { ok: false, message: '路径不能包含越界上级目录符号 (..)' }
    }
    const cleanSub = subSegs.filter((s) => s !== '.')
    const targetPath = cleanSub.length === 0 ? '/' : `/${cleanSub.join('/')}`

    const matchedDrive = ctx.drives.find(
      (d) => d.mounted && d.letter && d.letter.replace(/[\\/]+$/, '').toUpperCase() === typedLetter
    )
    if (matchedDrive) {
      return {
        ok: true,
        location: { kind: 'drive', driveId: matchedDrive.id, path: targetPath }
      }
    }
    return {
      ok: false,
      message: ctx.activeMountRoot.isWindowsDrive
        ? `当前网盘挂载盘符为 ${ctx.activeMountRoot.label}，未检测到盘符 ${typedLetter}`
        : `未检测到已挂载的盘符 ${typedLetter}，请输入「全部网盘」或以 / 开头的目录路径`
    }
  }

  if (ctx.location.kind === 'root') {
    const directDrive = ctx.drives.find((d) => {
      const display = d.volume_name || d.name || d.driver_title || d.driver
      return raw === display || raw === d.name
    })
    if (directDrive) {
      return { ok: true, location: { kind: 'drive', driveId: directDrive.id, path: '/' } }
    }
    return {
      ok: false,
      message: '当前处于「全部网盘」根目录，请输入「全部网盘」、网盘名称或已挂载盘符（如 R:\\）'
    }
  }

  let normalizedInput = raw
  if (ctx.activeMountRoot.prefix && !ctx.activeMountRoot.isWindowsDrive) {
    if (normalizedInput === ctx.activeMountRoot.prefix) {
      normalizedInput = '/'
    } else if (normalizedInput.startsWith(`${ctx.activeMountRoot.prefix}/`)) {
      normalizedInput = normalizedInput.slice(ctx.activeMountRoot.prefix.length) || '/'
    }
  }

  const rawSegs = normalizedInput.split('/').filter(Boolean)
  if (rawSegs.some((s) => s === '..')) {
    return { ok: false, message: '路径不能包含越界上级目录符号 (..)' }
  }
  const cleanSegs = rawSegs.filter((s) => s !== '.')
  const targetPath = cleanSegs.length === 0 ? '/' : `/${cleanSegs.join('/')}`
  return {
    ok: true,
    location: {
      kind: 'drive',
      driveId: ctx.location.driveId,
      path: targetPath
    }
  }
}

export function buildUnifiedBreadcrumbs(
  location: WorkspaceLocation,
  activeDrive: DriveEntityDTO | null
): UnifiedBreadcrumbItem[] {
  const rootItem: UnifiedBreadcrumbItem = {
    key: 'root',
    kind: 'root',
    driveId: '',
    path: '/',
    label: '全部网盘'
  }
  if (location.kind === 'root' || !activeDrive) {
    return [rootItem]
  }
  const driveName = activeDrive.volume_name || activeDrive.name || activeDrive.driver_title || activeDrive.driver
  const letterSuffix =
    activeDrive.mounted && activeDrive.letter
      ? ` (${activeDrive.letter.replace(/[\\/]+$/, '').toUpperCase()})`
      : ''
  const driveItem: UnifiedBreadcrumbItem = {
    key: `drive:${activeDrive.id}`,
    kind: 'drive',
    driveId: activeDrive.id,
    path: '/',
    label: `${driveName}${letterSuffix}`
  }

  const normPath = normalizeRelPath(location.path)
  if (normPath === '/') {
    return [rootItem, driveItem]
  }
  const segs = normPath.split('/').filter(Boolean)
  const items: UnifiedBreadcrumbItem[] = [rootItem, driveItem]
  let acc = ''
  for (const seg of segs) {
    acc += `/${seg}`
    items.push({
      key: `dir:${activeDrive.id}:${acc}`,
      kind: 'dir',
      driveId: activeDrive.id,
      path: acc,
      label: seg
    })
  }
  return items
}

export function useWorkspaceNavigation(
  location: Ref<WorkspaceLocation>,
  onNavigate: (loc: WorkspaceLocation) => void
) {
  const historyStack = ref<WorkspaceLocation[]>([
    location.value.kind === 'root'
      ? { kind: 'root' }
      : { kind: 'drive', driveId: location.value.driveId, path: normalizeRelPath(location.value.path) }
  ])
  const historyIndex = ref(0)
  let skipNextHistoryPush = false

  watch(
    location,
    (nextLoc) => {
      const normalized: WorkspaceLocation =
        nextLoc.kind === 'root'
          ? { kind: 'root' }
          : { kind: 'drive', driveId: nextLoc.driveId, path: normalizeRelPath(nextLoc.path) }

      if (skipNextHistoryPush) {
        skipNextHistoryPush = false
        return
      }
      const cur = historyStack.value[historyIndex.value]
      if (cur && isSameLocation(cur, normalized)) {
        return
      }
      const nextStack = historyStack.value.slice(0, historyIndex.value + 1)
      nextStack.push(normalized)
      if (nextStack.length > 60) {
        nextStack.shift()
      }
      historyStack.value = nextStack
      historyIndex.value = nextStack.length - 1
    },
    { deep: true }
  )

  const canGoBack = computed(() => historyIndex.value > 0)
  const canGoForward = computed(() => historyIndex.value < historyStack.value.length - 1)
  const canGoUp = computed(() => location.value.kind === 'drive')

  function goBack() {
    if (!canGoBack.value) return
    historyIndex.value -= 1
    skipNextHistoryPush = true
    onNavigate(historyStack.value[historyIndex.value])
  }

  function goForward() {
    if (!canGoForward.value) return
    historyIndex.value += 1
    skipNextHistoryPush = true
    onNavigate(historyStack.value[historyIndex.value])
  }

  function goUp() {
    if (location.value.kind !== 'drive') return
    const norm = normalizeRelPath(location.value.path)
    if (norm === '/') {
      onNavigate({ kind: 'root' })
      return
    }
    onNavigate({
      kind: 'drive',
      driveId: location.value.driveId,
      path: parentRelPath(norm)
    })
  }

  return {
    historyStack,
    historyIndex,
    canGoBack,
    canGoForward,
    canGoUp,
    goBack,
    goForward,
    goUp
  }
}
