import { ref } from 'vue'
import { api, type DriveFileEntryDTO } from '../api/client'
import { normalizeRelPath, type WorkspaceLocation } from './useWorkspaceNavigation'

export function driveNodeKey(driveId: string): string {
  return `drive:${driveId}`
}

export function dirNodeKey(driveId: string, path: string): string {
  return `dir:${driveId}:${normalizeRelPath(path)}`
}

export function treeCacheKey(driveId: string, path: string): string {
  return `${driveId}::${normalizeRelPath(path)}`
}

export function useDriveTree() {
  const rootExpanded = ref(true)
  const expandedKeys = ref<Set<string>>(new Set())
  const childrenCache = ref<Record<string, DriveFileEntryDTO[]>>({})
  const loadingKeys = ref<Set<string>>(new Set())
  const errorKeys = ref<Record<string, string>>({})

  const inflight = new Map<string, Promise<void>>()

  function nodeKeyFor(driveId: string, path: string): string {
    const norm = normalizeRelPath(path)
    return norm === '/' ? driveNodeKey(driveId) : dirNodeKey(driveId, norm)
  }

  function isExpanded(key: string): boolean {
    return expandedKeys.value.has(key)
  }

  function isLoading(key: string): boolean {
    return loadingKeys.value.has(key)
  }

  function getError(driveId: string, path: string): string {
    return errorKeys.value[treeCacheKey(driveId, path)] || ''
  }

  function getFolders(driveId: string, path: string): DriveFileEntryDTO[] {
    return childrenCache.value[treeCacheKey(driveId, path)] || []
  }

  function hasLoaded(driveId: string, path: string): boolean {
    return Object.prototype.hasOwnProperty.call(childrenCache.value, treeCacheKey(driveId, path))
  }

  async function loadChildren(driveId: string, path: string, force = false): Promise<void> {
    const norm = normalizeRelPath(path)
    const ck = treeCacheKey(driveId, norm)
    if (!force && hasLoaded(driveId, norm)) {
      return
    }
    const existing = inflight.get(ck)
    if (existing && !force) {
      return existing
    }

    const nKey = nodeKeyFor(driveId, norm)
    const nextLoading = new Set(loadingKeys.value)
    nextLoading.add(nKey)
    loadingKeys.value = nextLoading

    if (errorKeys.value[ck]) {
      const nextErr = { ...errorKeys.value }
      delete nextErr[ck]
      errorKeys.value = nextErr
    }

    const req = (async () => {
      try {
        const res = await api.listDriveFiles(driveId, {
          path: norm,
          sort_by: 'name',
          order: 'asc'
        })
        const dirs = (res.entries ?? []).filter((e) => e.is_dir)
        childrenCache.value = {
          ...childrenCache.value,
          [ck]: dirs
        }
      } catch (err) {
        errorKeys.value = {
          ...errorKeys.value,
          [ck]: err instanceof Error ? err.message : '加载目录失败'
        }
      } finally {
        inflight.delete(ck)
        const afterLoading = new Set(loadingKeys.value)
        afterLoading.delete(nKey)
        loadingKeys.value = afterLoading
      }
    })()

    inflight.set(ck, req)
    return req
  }

  function toggleRoot() {
    rootExpanded.value = !rootExpanded.value
  }

  function setExpanded(key: string, expand: boolean) {
    const next = new Set(expandedKeys.value)
    if (expand) {
      next.add(key)
    } else {
      next.delete(key)
    }
    expandedKeys.value = next
  }

  async function toggleDriveNode(driveId: string) {
    const key = driveNodeKey(driveId)
    if (expandedKeys.value.has(key)) {
      setExpanded(key, false)
      return
    }
    rootExpanded.value = true
    setExpanded(key, true)
    await loadChildren(driveId, '/', Boolean(getError(driveId, '/')))
  }

  async function toggleFolderNode(driveId: string, path: string) {
    const norm = normalizeRelPath(path)
    const key = dirNodeKey(driveId, norm)
    if (expandedKeys.value.has(key)) {
      setExpanded(key, false)
      return
    }
    setExpanded(key, true)
    await loadChildren(driveId, norm, Boolean(getError(driveId, norm)))
  }

  async function invalidatePath(driveId: string, path?: string) {
    if (!driveId) return
    if (!path) {
      const nextCache: Record<string, DriveFileEntryDTO[]> = {}
      const prefix = `${driveId}::`
      for (const [k, v] of Object.entries(childrenCache.value)) {
        if (!k.startsWith(prefix)) {
          nextCache[k] = v
        }
      }
      childrenCache.value = nextCache

      const nextErr: Record<string, string> = {}
      for (const [k, v] of Object.entries(errorKeys.value)) {
        if (!k.startsWith(prefix)) {
          nextErr[k] = v
        }
      }
      errorKeys.value = nextErr

      const reloadTargets: string[] = []
      if (expandedKeys.value.has(driveNodeKey(driveId))) {
        reloadTargets.push('/')
      }
      const dirPrefix = `dir:${driveId}:`
      for (const k of expandedKeys.value) {
        if (k.startsWith(dirPrefix)) {
          reloadTargets.push(k.slice(dirPrefix.length))
        }
      }
      await Promise.all(reloadTargets.map((p) => loadChildren(driveId, p, true)))
      return
    }

    const norm = normalizeRelPath(path)
    const ck = treeCacheKey(driveId, norm)
    if (Object.prototype.hasOwnProperty.call(childrenCache.value, ck)) {
      const nextCache = { ...childrenCache.value }
      delete nextCache[ck]
      childrenCache.value = nextCache
    }
    const nKey = nodeKeyFor(driveId, norm)
    if (expandedKeys.value.has(nKey)) {
      await loadChildren(driveId, norm, true)
    }
  }

  async function revealLocation(loc: WorkspaceLocation) {
    if (loc.kind !== 'drive') return
    rootExpanded.value = true
    const next = new Set(expandedKeys.value)
    const drvKey = driveNodeKey(loc.driveId)
    const needLoad: string[] = []

    if (!next.has(drvKey)) {
      next.add(drvKey)
    }
    if (!hasLoaded(loc.driveId, '/')) {
      needLoad.push('/')
    }

    const norm = normalizeRelPath(loc.path)
    if (norm !== '/') {
      const segs = norm.split('/').filter(Boolean)
      let acc = ''
      // 展开父级路径链路，避免自动强制展开叶子目录本身
      for (let i = 0; i < segs.length - 1; i++) {
        acc += `/${segs[i]}`
        next.add(dirNodeKey(loc.driveId, acc))
        if (!hasLoaded(loc.driveId, acc)) {
          needLoad.push(acc)
        }
      }
    }
    expandedKeys.value = next
    for (const p of needLoad) {
      await loadChildren(loc.driveId, p, false)
    }
  }

  function clearAll() {
    expandedKeys.value = new Set()
    childrenCache.value = {}
    loadingKeys.value = new Set()
    errorKeys.value = {}
    inflight.clear()
  }

  return {
    rootExpanded,
    expandedKeys,
    childrenCache,
    loadingKeys,
    errorKeys,
    isExpanded,
    isLoading,
    getError,
    getFolders,
    hasLoaded,
    loadChildren,
    toggleRoot,
    toggleDriveNode,
    toggleFolderNode,
    invalidatePath,
    revealLocation,
    clearAll
  }
}

export type DriveTreeController = ReturnType<typeof useDriveTree>
