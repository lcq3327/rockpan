import { computed, ref } from 'vue'
import {
  api,
  type QuickAccessItemDTO,
  type QuickAccessResponse,
  type QuickAccessUpsertRequest
} from '../api/client'
import { normalizeRelPath } from './useWorkspaceNavigation'

export function quickAccessKey(driveId: string, relPath: string): string {
  return `${driveId}::${normalizeRelPath(relPath)}`
}

export function useQuickAccess(opts?: {
  onNotify?: (tone: 'info' | 'success' | 'warn' | 'error', msg: string) => void
}) {
  const favorites = ref<QuickAccessItemDTO[]>([])
  const recents = ref<QuickAccessItemDTO[]>([])
  const loading = ref(false)

  const favoriteKeys = computed(() => {
    const set = new Set<string>()
    for (const item of favorites.value) {
      set.add(quickAccessKey(item.drive_id, item.path))
    }
    return set
  })

  function applyPayload(res: Partial<QuickAccessResponse> | null | undefined) {
    if (!res || typeof res !== 'object') return
    if (Array.isArray(res.favorites)) {
      favorites.value = res.favorites
    }
    if (Array.isArray(res.recents)) {
      recents.value = res.recents
    }
  }

  function isFavorited(driveId: string, relPath: string): boolean {
    if (!driveId) return false
    return favoriteKeys.value.has(quickAccessKey(driveId, relPath))
  }

  async function refresh() {
    loading.value = true
    try {
      const res = await api.getQuickAccess()
      applyPayload(res)
    } catch {
      // 快捷访问刷新失败不阻断主工作区加载
    } finally {
      loading.value = false
    }
  }

  async function toggleFavorite(item: QuickAccessUpsertRequest): Promise<boolean> {
    const normPath = normalizeRelPath(item.path)
    const currentlyFav = isFavorited(item.drive_id, normPath)
    try {
      if (currentlyFav) {
        const res = await api.removeFavorite(item.drive_id, normPath)
        applyPayload(res)
        opts?.onNotify?.('info', `已取消收藏「${item.name || normPath}」`)
        return false
      }
      const res = await api.addFavorite({
        ...item,
        path: normPath
      })
      applyPayload(res)
      opts?.onNotify?.('success', `已添加到快捷收藏「${item.name || normPath}」`)
      return true
    } catch (err) {
      opts?.onNotify?.('error', err instanceof Error ? err.message : '更新快捷收藏失败')
      return currentlyFav
    }
  }

  async function removeFavorite(driveId: string, relPath: string) {
    const normPath = normalizeRelPath(relPath)
    try {
      const res = await api.removeFavorite(driveId, normPath)
      applyPayload(res)
      opts?.onNotify?.('info', '已从快捷收藏移除')
    } catch (err) {
      opts?.onNotify?.('error', err instanceof Error ? err.message : '取消收藏失败')
    }
  }

  async function recordVisit(item: QuickAccessUpsertRequest) {
    if (!item.drive_id) return
    try {
      const res = await api.recordRecent({
        ...item,
        path: normalizeRelPath(item.path)
      })
      applyPayload(res)
    } catch {
      // 静默忽略最近访问上报失败，保证浏览流畅
    }
  }

  async function removeRecent(driveId: string, relPath: string) {
    try {
      const res = await api.removeRecent(driveId, normalizeRelPath(relPath))
      applyPayload(res)
    } catch (err) {
      opts?.onNotify?.('error', err instanceof Error ? err.message : '移除最近访问失败')
    }
  }

  async function clearRecents() {
    try {
      const res = await api.removeRecent()
      applyPayload(res)
      opts?.onNotify?.('info', '已清空最近访问记录')
    } catch (err) {
      opts?.onNotify?.('error', err instanceof Error ? err.message : '清空最近访问失败')
    }
  }

  function clearLocal() {
    favorites.value = []
    recents.value = []
  }

  return {
    favorites,
    recents,
    loading,
    favoriteKeys,
    isFavorited,
    refresh,
    toggleFavorite,
    removeFavorite,
    recordVisit,
    removeRecent,
    clearRecents,
    clearLocal
  }
}

export type QuickAccessController = ReturnType<typeof useQuickAccess>
