import { reactive } from 'vue'
import { api, type DownloadPathSettingsDTO } from '../api/client'

const LEGACY_LAST_DIR_KEY = 'rockpan_last_dl_dir'

export interface DownloadPathState {
  default_download_dir: string
  use_last_download_dir: boolean
  last_download_dir: string
  loaded: boolean
}

export const downloadPathState = reactive<DownloadPathState>({
  default_download_dir: '',
  use_last_download_dir: false,
  last_download_dir: '',
  loaded: false
})

function readLegacyLastDir(): string {
  try {
    return (localStorage.getItem(LEGACY_LAST_DIR_KEY) || '').trim()
  } catch {
    return ''
  }
}

function writeLegacyLastDir(dir: string) {
  try {
    const clean = dir.trim()
    if (clean) {
      localStorage.setItem(LEGACY_LAST_DIR_KEY, clean)
    } else {
      localStorage.removeItem(LEGACY_LAST_DIR_KEY)
    }
  } catch {
    // 忽略受限环境下的 localStorage 异常
  }
}

export function resolveEffectiveDownloadDir(state: DownloadPathState = downloadPathState): string {
  const lastDir = state.last_download_dir.trim()
  const defaultDir = state.default_download_dir.trim()
  if (state.use_last_download_dir && lastDir) {
    return lastDir
  }
  return defaultDir
}

export function joinLocalPath(dir: string, fileName: string): string {
  const cleanDir = dir.trim().replace(/[\\/]+$/, '')
  const cleanName = fileName.trim().replace(/^[\\/]+/, '')
  if (!cleanDir) return cleanName
  if (!cleanName) return cleanDir
  const sep = cleanDir.includes('\\') || /^[A-Za-z]:/.test(cleanDir) ? '\\' : '/'
  return `${cleanDir}${sep}${cleanName}`
}

export function dirOfLocalPath(fullPath: string): string {
  const trimmed = fullPath.trim()
  if (!trimmed) return ''
  const norm = trimmed.replace(/[\\/]+$/, '')
  const idx = Math.max(norm.lastIndexOf('\\'), norm.lastIndexOf('/'))
  if (idx < 0) return ''
  if (idx === 0) return norm.slice(0, 1)
  if (idx === 2 && /^[A-Za-z]:/.test(norm)) return `${norm.slice(0, 2)}\\`
  return norm.slice(0, idx)
}

function applyServerDTO(res: DownloadPathSettingsDTO): DownloadPathSettingsDTO {
  const defDir = (res.default_download_dir || '').trim()
  const srvLast = (res.last_download_dir || '').trim()
  downloadPathState.default_download_dir = defDir
  downloadPathState.use_last_download_dir = Boolean(res.use_last_download_dir)
  downloadPathState.last_download_dir = srvLast
  downloadPathState.loaded = true
  writeLegacyLastDir(srvLast)
  return res
}

let inflightLoad: Promise<DownloadPathSettingsDTO> | null = null

export async function loadDownloadPathSettings(force = false): Promise<DownloadPathSettingsDTO> {
  if (!force && inflightLoad) {
    return inflightLoad
  }
  if (!force && downloadPathState.loaded) {
    return {
      default_download_dir: downloadPathState.default_download_dir,
      use_last_download_dir: downloadPathState.use_last_download_dir,
      last_download_dir: downloadPathState.last_download_dir,
      effective_dir: resolveEffectiveDownloadDir(downloadPathState),
      updated_at: 0
    }
  }
  const req = api
    .getDownloadPathSettings()
    .then((res) => {
      const defDir = (res.default_download_dir || '').trim()
      const srvLast = (res.last_download_dir || '').trim()
      const legacyLast = readLegacyLastDir()
      // 服务端尚未记录上一次路径时，仅将历史 localStorage 值作为过渡只读展示。
      const effectiveLast = srvLast || legacyLast
      downloadPathState.default_download_dir = defDir
      downloadPathState.use_last_download_dir = Boolean(res.use_last_download_dir)
      downloadPathState.last_download_dir = effectiveLast
      downloadPathState.loaded = true
      if (srvLast) {
        writeLegacyLastDir(srvLast)
      }
      return {
        ...res,
        default_download_dir: defDir,
        last_download_dir: effectiveLast,
        effective_dir: resolveEffectiveDownloadDir(downloadPathState)
      }
    })
    .catch(() => {
      const legacyLast = readLegacyLastDir()
      if (!downloadPathState.loaded && legacyLast) {
        downloadPathState.last_download_dir = legacyLast
      }
      return {
        default_download_dir: downloadPathState.default_download_dir,
        use_last_download_dir: downloadPathState.use_last_download_dir,
        last_download_dir: downloadPathState.last_download_dir,
        effective_dir: resolveEffectiveDownloadDir(downloadPathState),
        updated_at: 0
      }
    })
    .finally(() => {
      inflightLoad = null
    })
  inflightLoad = req
  return req
}

export async function saveDownloadPathSettings(patch: {
  default_download_dir?: string
  use_last_download_dir?: boolean
  last_download_dir?: string
  clear_last_download_dir?: boolean
}): Promise<DownloadPathSettingsDTO> {
  const res = await api.saveDownloadPathSettings(patch)
  return applyServerDTO(res)
}

export function rememberLastDownloadDir(dir: string) {
  const clean = dir.trim()
  if (!clean) return
  downloadPathState.last_download_dir = clean
  writeLegacyLastDir(clean)
}
