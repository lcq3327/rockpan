<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  AlertTriangle,
  ArrowUpDown,
  Clock,
  Copy,
  HardDrive,
  Layers,
  RefreshCw,
  Search,
  Settings,
  Share2,
  Star,
  X
} from 'lucide-vue-next'
import type { DriveEntityDTO, ProbeAccountSnapshot, QuickAccessItemDTO } from '../api/client'
import type { NavKey } from './RpSidebar.vue'

const RECENT_STORAGE_KEY = 'rockpan_cmd_recent_v1'
const MAX_RECENT_ITEMS = 5

type CommandIconKind =
  | 'recent'
  | 'alert'
  | 'heal'
  | 'drive'
  | 'favorite'
  | 'drives'
  | 'transfers'
  | 'share'
  | 'dedupe'
  | 'settings'
  | 'action'

interface CommandEntry {
  id: string
  group: string
  title: string
  subtitle: string
  badge?: string
  tone?: 'danger' | 'warn'
  iconKind: CommandIconKind
  keywords: string[]
  isRecentSection?: boolean
  skipRecentRecord?: boolean
  run: () => void
  runInNewTab?: () => void
}

interface RenderedOption extends CommandEntry {
  domId: string
  flatIndex: number
}

interface OptionGroup {
  key: string
  label: string
  items: RenderedOption[]
}

const props = withDefaults(
  defineProps<{
    open: boolean
    drives?: DriveEntityDTO[]
    favorites?: QuickAccessItemDTO[]
    probeItems?: ProbeAccountSnapshot[]
    probeWarnings?: ProbeAccountSnapshot[]
    desktopBridgeReady?: boolean
    miniMode?: boolean
    alwaysOnTop?: boolean
    density?: 'comfortable' | 'compact'
    sidebarCollapsed?: boolean
  }>(),
  {
    drives: () => [],
    favorites: () => [],
    probeItems: () => [],
    probeWarnings: () => [],
    desktopBridgeReady: false,
    miniMode: false,
    alwaysOnTop: false,
    density: 'comfortable',
    sidebarCollapsed: false
  }
)

const emit = defineEmits<{
  close: []
  selectDrive: [driveId: string]
  openDriveInNewTab: [driveId: string]
  selectNav: [key: NavKey]
  openSettingsGroup: [group: 'general' | 'diagnostics']
  openQuickAccess: [item: QuickAccessItemDTO]
  healAllDrives: []
  healDrive: [driveId: string]
  reloginDrive: [driver: string]
  openDriveSettings: [driveId: string]
  mountAllDrives: []
  unmountAllDrives: []
  toggleMiniMode: []
  toggleAlwaysOnTop: []
  toggleDensity: []
  toggleSidebar: []
  openDataDir: []
  clearPerfCache: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const query = ref('')
const activeIndex = ref(0)
const recentIds = ref<string[]>(loadRecentIds())
const inputRef = ref<HTMLInputElement | null>(null)
const listboxRef = ref<HTMLElement | null>(null)

function loadRecentIds(): string[] {
  try {
    const raw = localStorage.getItem(RECENT_STORAGE_KEY)
    if (!raw) return []
    const parsed: unknown = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed
      .filter((x): x is string => typeof x === 'string' && x.trim().length > 0)
      .slice(0, MAX_RECENT_ITEMS)
  } catch {
    return []
  }
}

function saveRecentId(id: string) {
  const next = [id, ...recentIds.value.filter((x) => x !== id)].slice(0, MAX_RECENT_ITEMS)
  recentIds.value = next
  try {
    localStorage.setItem(RECENT_STORAGE_KEY, JSON.stringify(next))
  } catch {
    // 忽略受限存储写入失败
  }
}

function clearRecentIds() {
  recentIds.value = []
  try {
    localStorage.removeItem(RECENT_STORAGE_KEY)
  } catch {
    // 忽略受限存储清除失败
  }
}

const catalog = computed<CommandEntry[]>(() => {
  const items: CommandEntry[] = []

  const probeByAccountId = new Map<string, ProbeAccountSnapshot>()
  for (const p of props.probeItems) {
    if (p.account_id) probeByAccountId.set(p.account_id, p)
  }

  for (const warn of props.probeWarnings) {
    const name = warn.label || warn.driver
    const isErr = Boolean(warn.alert_active && !warn.backup_active) || warn.credential_health === 'expired'
    const needRelogin =
      warn.account_status === 'need_relogin' ||
      warn.advice?.action === 'relogin' ||
      warn.credential_health === 'expired'
    const isExpiring = warn.credential_health === 'expiring_soon'

    items.push({
      id: `alert:heal:${warn.account_id}`,
      group: 'alerts',
      title: `一键自愈：${name}`,
      subtitle: warn.advice?.title || warn.credential_warning || '重置连接池、刷新直链并重新探活',
      badge: isErr ? '异常' : '预警',
      tone: isErr ? 'danger' : 'warn',
      iconKind: 'heal',
      skipRecentRecord: true,
      keywords: [name, warn.driver, '自愈', '修复', '重连', '异常', '断线', 'heal', 'fix'].filter(Boolean),
      run: () => {
        emit('healDrive', warn.account_id)
        emit('close')
      }
    })

    if (needRelogin || isExpiring) {
      items.push({
        id: `alert:relogin:${warn.account_id}`,
        group: 'alerts',
        title: `${isExpiring && !needRelogin ? '续期登录' : '重新登录'}：${name}`,
        subtitle: warn.credential_warning || '打开重新授权窗口以更新会话凭据',
        badge: isExpiring && !needRelogin ? '快过期' : '需重登',
        tone: needRelogin ? 'danger' : 'warn',
        iconKind: 'alert',
        skipRecentRecord: true,
        keywords: [name, warn.driver, '重登', '续期', '过期', '登录', 'relogin', 'renew'].filter(Boolean),
        run: () => {
          emit('reloginDrive', warn.driver)
          emit('close')
        }
      })
    }
  }

  let regularIdx = 0
  for (const d of props.drives) {
    const name = d.name || d.driver_title || d.driver
    const probe = probeByAccountId.get(d.id)
    const st = (d.status || '').toLowerCase()
    const isErr =
      st === 'need_relogin' ||
      st === 'error' ||
      st === 'offline' ||
      Boolean(probe?.alert_active && !probe.backup_active) ||
      probe?.credential_health === 'expired'
    const isWarn = !isErr && Boolean(probe?.backup_active || probe?.credential_health === 'expiring_soon')
    const needRelogin =
      st === 'need_relogin' ||
      probe?.advice?.action === 'relogin' ||
      probe?.credential_health === 'expired'

    let hotkey = ''
    if (!d.is_temp_share) {
      if (regularIdx < 9) hotkey = `Alt+${regularIdx + 1}`
      regularIdx += 1
    }

    const mountTag = d.is_union_pool
      ? `虚拟合并池 · ${d.union_member_count ?? 0} 盘`
      : d.mounted && d.letter
        ? `盘符 ${d.letter}`
        : d.is_temp_share
          ? '临时只读分享'
          : '云端在线访问'
    const statusLabel = isErr
      ? needRelogin
        ? '需重登'
        : '连接异常'
      : isWarn
        ? probe?.backup_active
          ? '备用降级'
          : '快过期'
        : ''

    let badge: string | undefined
    if (statusLabel) {
      badge = statusLabel
    } else if (d.is_union_pool) {
      badge = hotkey ? `合并池 · ${hotkey}` : '合并池'
    } else if (d.mounted && d.letter) {
      badge = hotkey ? `${d.letter} · ${hotkey}` : d.letter
    } else {
      badge = hotkey || d.driver_title || undefined
    }

    items.push({
      id: `drive:${d.id}`,
      group: 'drives',
      title: name,
      subtitle: `${d.driver_title || d.driver} · ${mountTag}${statusLabel ? ` · ${statusLabel}` : ''}`,
      badge,
      tone: isErr ? 'danger' : isWarn ? 'warn' : undefined,
      iconKind: 'drive',
      keywords: [
        name,
        d.volume_name || '',
        d.driver_title || '',
        d.driver || '',
        d.letter || '',
        hotkey,
        statusLabel,
        '网盘',
        '切换网盘',
        'drive'
      ].filter(Boolean),
      run: () => {
        emit('selectDrive', d.id)
        emit('close')
      },
      runInNewTab: () => {
        emit('openDriveInNewTab', d.id)
        emit('close')
      }
    })
  }

  for (const fav of props.favorites) {
    const title = fav.name || fav.path
    const driveLabel = fav.drive_name || fav.drive_title || '网盘'
    items.push({
      id: `fav:${fav.drive_id}:${fav.path}`,
      group: 'favorites',
      title,
      subtitle: `${driveLabel} · ${fav.path}`,
      badge: fav.is_dir ? '收藏目录' : '收藏文件',
      iconKind: 'favorite',
      keywords: [title, fav.path, driveLabel, '收藏', '快捷', 'favorite'].filter(Boolean),
      run: () => {
        emit('openQuickAccess', fav)
        emit('close')
      }
    })
  }

  const navEntries: Array<{
    key: NavKey
    title: string
    subtitle: string
    badge: string
    iconKind: CommandIconKind
    keywords: string[]
  }> = [
    {
      key: 'drives',
      title: '全部网盘',
      subtitle: '打开网盘工作区与多盘统一文件浏览视图',
      badge: 'Ctrl+1',
      iconKind: 'drives',
      keywords: ['全部网盘', '工作区', '文件列表', 'drives', 'home']
    },
    {
      key: 'transfers',
      title: '传输与备份',
      subtitle: '管理上传下载队列、带宽限速策略与自动增量备份',
      badge: 'Ctrl+2',
      iconKind: 'transfers',
      keywords: ['传输', '备份', '上传', '下载', '队列', '限速', 'transfers', 'backup']
    },
    {
      key: 'share',
      title: '分享解析',
      subtitle: '解析网盘分享链接与二维码并快速转存或临时挂载',
      badge: 'Ctrl+3',
      iconKind: 'share',
      keywords: ['分享', '解析', '链接', '二维码', '转存', 'share']
    },
    {
      key: 'dedupe',
      title: '空间治理中心',
      subtitle: '跨盘重复文件查重、空间分布分析、冷数据与空目录清理',
      badge: 'Ctrl+4',
      iconKind: 'dedupe',
      keywords: [
        '空间治理',
        '重复清理',
        '查重',
        '空间分析',
        '冷文件',
        '空目录',
        'dedupe',
        'analytics',
        'cleanup'
      ]
    },
    {
      key: 'settings',
      title: '系统设置',
      subtitle: '调整删除保护门控、保险箱主密码、网络代理与诊断',
      badge: 'Ctrl+5',
      iconKind: 'settings',
      keywords: ['系统设置', '安全', '删除开关', '代理', '保险箱', '诊断', 'settings', 'security']
    }
  ]

  for (const nav of navEntries) {
    items.push({
      id: `nav:${nav.key}`,
      group: 'pages',
      title: nav.title,
      subtitle: nav.subtitle,
      badge: nav.badge,
      iconKind: nav.iconKind,
      keywords: nav.keywords,
      run: () => {
        emit('selectNav', nav.key)
        emit('close')
      }
    })
  }

  items.push({
    id: 'action:heal-all',
    group: 'actions',
    title: '全盘断线自愈与健康巡检',
    subtitle: '重置空闲连接池、刷新全盘直链缓存并立即重跑全部网盘探活',
    badge: '自愈',
    iconKind: 'heal',
    keywords: ['自愈', '巡检', '修复', '重连', '断线', '健康', 'heal', 'probe', 'health'],
    run: () => {
      emit('healAllDrives')
      emit('close')
    }
  })

  items.push({
    id: 'action:storage-analytics',
    group: 'actions',
    title: '全盘空间分布与冷数据雷达',
    subtitle: '跳转到空间治理中心查看各盘占用排行、大文件与空目录',
    badge: '操作',
    iconKind: 'action',
    keywords: ['空间', '占用', '冷数据', '大文件', '空目录', 'analytics', 'storage'],
    run: () => {
      emit('selectNav', 'dedupe')
      emit('notify', 'info', '已前往空间治理中心，可切换「空间分布与冷数据」或「空目录清理」')
      emit('close')
    }
  })

  items.push({
    id: 'action:mount-all',
    group: 'actions',
    title: '全部挂载网盘',
    subtitle: '串行分配空闲盘符并并发挂载所有未挂载常规网盘',
    badge: '操作',
    iconKind: 'action',
    keywords: ['全部挂载', '一键挂载', '盘符', 'mount', 'all'],
    run: () => {
      emit('mountAllDrives')
      emit('close')
    }
  })

  items.push({
    id: 'action:unmount-all',
    group: 'actions',
    title: '一键断开全部盘符',
    subtitle: '安全卸载所有当前已挂载的本地磁盘盘符',
    badge: '操作',
    iconKind: 'action',
    keywords: ['全部断开', '卸载', '断开', 'unmount', 'all'],
    run: () => {
      emit('unmountAllDrives')
      emit('close')
    }
  })

  items.push({
    id: 'action:toggle-sidebar',
    group: 'actions',
    title: props.sidebarCollapsed ? '展开左侧导航栏' : '折叠左侧导航栏',
    subtitle: '扩大桌面端多栏文件列表横向浏览视野',
    badge: 'Ctrl+B',
    iconKind: 'action',
    keywords: ['侧栏', '折叠', '展开', 'sidebar', 'collapse'],
    run: () => {
      emit('toggleSidebar')
      emit('close')
    }
  })

  items.push({
    id: 'action:toggle-density',
    group: 'actions',
    title: props.density === 'compact' ? '切换为标准舒适密度' : '切换为紧凑高密度视图',
    subtitle: '调整桌面宽屏下列表行高、侧栏与卡片间距',
    badge: '操作',
    iconKind: 'action',
    keywords: ['密度', '紧凑', '舒适', '行高', 'density', 'compact'],
    run: () => {
      emit('toggleDensity')
      emit('close')
    }
  })

  if (props.desktopBridgeReady) {
    items.push({
      id: 'action:toggle-mini',
      group: 'actions',
      title: props.miniMode ? '还原主窗口' : '切换迷你网速悬浮窗',
      subtitle: '收起为右下角置顶网速浮窗，支持拖放上传与粘贴分享链接',
      badge: 'Alt+M',
      iconKind: 'action',
      keywords: ['迷你窗', '悬浮窗', 'mini', 'pip'],
      run: () => {
        emit('toggleMiniMode')
        emit('close')
      }
    })
    items.push({
      id: 'action:toggle-top',
      group: 'actions',
      title: props.alwaysOnTop ? '取消主窗口置顶' : '主窗口始终置顶',
      subtitle: '将桌面端主窗口保持在其余应用窗口最前',
      badge: 'Alt+T',
      iconKind: 'action',
      keywords: ['置顶', '最前', 'topmost', 'pin'],
      run: () => {
        emit('toggleAlwaysOnTop')
        emit('close')
      }
    })
    items.push({
      id: 'action:open-data-dir',
      group: 'actions',
      title: '打开本地数据目录',
      subtitle: '在资源管理器中打开加密数据库与日志目录',
      badge: '操作',
      iconKind: 'action',
      keywords: ['数据目录', '本地', 'explorer', 'folder', 'data'],
      run: () => {
        emit('openDataDir')
        emit('close')
      }
    })
  }

  items.push({
    id: 'action:clear-perf-cache',
    group: 'actions',
    title: '释放媒体与分块缓存',
    subtitle: '立即清空本机 VFS 分块读缓存与 HLS 分片内存缓存',
    badge: '操作',
    iconKind: 'action',
    keywords: ['缓存', '清理', '释放', '内存', '视频', 'cache', 'clear'],
    run: () => {
      emit('clearPerfCache')
      emit('close')
    }
  })

  items.push({
    id: 'action:check-update',
    group: 'actions',
    title: '检查客户端更新 / 应用内升级',
    subtitle: '前往外观与通用设置查看版本更新并执行便携版安全升级',
    badge: '更新',
    iconKind: 'settings',
    keywords: ['更新', '升级', '版本', 'update', 'upgrade', 'release'],
    run: () => {
      emit('openSettingsGroup', 'general')
      emit('close')
    }
  })

  items.push({
    id: 'action:diagnostics-winfsp',
    group: 'actions',
    title: '系统体检、WinFsp 向导与脱敏诊断',
    subtitle: '打开挂载驱动安装向导、预览脱敏摘要或导出诊断包',
    badge: '诊断',
    iconKind: 'settings',
    keywords: ['体检', '诊断', 'winfsp', '驱动', '摘要', 'diagnostics', 'wizard'],
    run: () => {
      emit('openSettingsGroup', 'diagnostics')
      emit('close')
    }
  })

  if (recentIds.value.length > 0) {
    items.push({
      id: 'action:clear-recent',
      group: 'actions',
      title: '清空最近使用命令记忆',
      subtitle: '移除本机保存的最近 5 条快捷命令历史',
      badge: '操作',
      iconKind: 'action',
      keywords: ['清空', '最近命令', '历史', 'clear', 'recent'],
      skipRecentRecord: true,
      run: () => {
        clearRecentIds()
        emit('notify', 'info', '已清空最近命令记录')
      }
    })
  }

  return items
})

const catalogById = computed(() => {
  const map = new Map<string, CommandEntry>()
  for (const item of catalog.value) {
    map.set(item.id, item)
  }
  return map
})

const groupTitleMap: Record<string, string> = {
  recent: '最近使用',
  alerts: '异常与续期处理',
  drives: '网盘直达',
  favorites: '收藏目录',
  pages: '功能页面',
  actions: '快捷操作'
}

const groupedOptions = computed<OptionGroup[]>(() => {
  const rawQuery = query.value.trim().toLowerCase()
  const tokens = rawQuery.split(/\s+/).filter(Boolean)

  const groups: OptionGroup[] = []
  let flatIdx = 0

  const pushGroup = (key: string, label: string, entries: CommandEntry[]) => {
    if (entries.length === 0) return
    const rendered: RenderedOption[] = entries.map((entry) => {
      const item: RenderedOption = {
        ...entry,
        domId: `cmd-opt-${flatIdx}`,
        flatIndex: flatIdx
      }
      flatIdx += 1
      return item
    })
    groups.push({ key, label, items: rendered })
  }

  if (tokens.length === 0) {
    const recentEntries: CommandEntry[] = []
    for (const rid of recentIds.value) {
      const found = catalogById.value.get(rid)
      if (found) {
        recentEntries.push({
          ...found,
          group: 'recent',
          iconKind: 'recent',
          isRecentSection: true
        })
      }
    }
    pushGroup('recent', groupTitleMap.recent, recentEntries)

    for (const gKey of ['alerts', 'drives', 'favorites', 'pages', 'actions']) {
      pushGroup(
        gKey,
        groupTitleMap[gKey],
        catalog.value.filter((it) => it.group === gKey)
      )
    }
    return groups
  }

  const scored = catalog.value
    .map((entry) => {
      const titleLow = entry.title.toLowerCase()
      const subLow = entry.subtitle.toLowerCase()
      const kwLow = entry.keywords.join(' ').toLowerCase()
      const haystack = `${titleLow} ${subLow} ${kwLow}`
      const matched = tokens.every((tok) => haystack.includes(tok))
      if (!matched) return null

      let score = 0
      if (titleLow === rawQuery) score += 100
      else if (titleLow.startsWith(rawQuery)) score += 60
      else if (titleLow.includes(rawQuery)) score += 40
      else if (subLow.includes(rawQuery)) score += 20
      else score += 10
      return { entry, score }
    })
    .filter((x): x is { entry: CommandEntry; score: number } => x !== null)

  scored.sort((a, b) => b.score - a.score)

  for (const gKey of ['alerts', 'drives', 'favorites', 'pages', 'actions']) {
    const matches = scored.filter((s) => s.entry.group === gKey).map((s) => s.entry)
    pushGroup(gKey, groupTitleMap[gKey], matches)
  }

  return groups
})

const flatOptions = computed<RenderedOption[]>(() =>
  groupedOptions.value.flatMap((g) => g.items)
)

const activeOptionDomId = computed<string | undefined>(() => {
  if (flatOptions.value.length === 0) return undefined
  const clamped = Math.max(0, Math.min(activeIndex.value, flatOptions.value.length - 1))
  return flatOptions.value[clamped]?.domId
})

watch(query, () => {
  activeIndex.value = 0
})

watch(flatOptions, (list) => {
  if (list.length === 0) {
    activeIndex.value = 0
  } else if (activeIndex.value >= list.length) {
    activeIndex.value = list.length - 1
  }
})

watch(
  () => props.open,
  async (isOpen) => {
    if (isOpen) {
      query.value = ''
      activeIndex.value = 0
      recentIds.value = loadRecentIds()
      await nextTick()
      inputRef.value?.focus()
    }
  },
  { immediate: true }
)

function scrollActiveIntoView() {
  void nextTick(() => {
    const domId = activeOptionDomId.value
    if (!domId || !listboxRef.value) return
    const el = listboxRef.value.querySelector<HTMLElement>(`#${domId}`)
    el?.scrollIntoView({ block: 'nearest' })
  })
}

function executeOption(opt: RenderedOption) {
  if (!opt.skipRecentRecord) {
    saveRecentId(opt.id)
  }
  opt.run()
}

function handleInputKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape') {
    ev.preventDefault()
    ev.stopPropagation()
    emit('close')
    return
  }
  const len = flatOptions.value.length
  if (len === 0) return

  if (ev.key === 'ArrowDown') {
    ev.preventDefault()
    activeIndex.value = (activeIndex.value + 1) % len
    scrollActiveIntoView()
    return
  }
  if (ev.key === 'ArrowUp') {
    ev.preventDefault()
    activeIndex.value = (activeIndex.value - 1 + len) % len
    scrollActiveIntoView()
    return
  }
  if (ev.key === 'Enter' && !ev.isComposing) {
    ev.preventDefault()
    const target = flatOptions.value[activeIndex.value] ?? flatOptions.value[0]
    if (target) {
      if (ev.shiftKey && target.runInNewTab) {
        if (!target.skipRecentRecord) saveRecentId(target.id)
        target.runInNewTab()
        return
      }
      executeOption(target)
    }
  }
}

function handleWindowKeydown(ev: KeyboardEvent) {
  if (props.open && ev.key === 'Escape') {
    ev.preventDefault()
    emit('close')
  }
}

function handleAndroidBack(ev: Event) {
  if (!props.open) return
  ev.preventDefault()
  emit('close')
}

onMounted(() => {
  window.addEventListener('keydown', handleWindowKeydown)
  window.addEventListener('rockpan:back', handleAndroidBack)
})

onUnmounted(() => {
  window.removeEventListener('keydown', handleWindowKeydown)
  window.removeEventListener('rockpan:back', handleAndroidBack)
})
</script>

<template>
  <div v-if="open" class="rp-cmd-backdrop" @click.self="emit('close')">
    <div
      class="rp-cmd-dialog"
      role="dialog"
      aria-modal="true"
      aria-label="全局快速命令面板"
    >
      <div class="rp-cmd__header">
        <Search :size="17" :stroke-width="1.7" class="rp-cmd__search-icon" aria-hidden="true" />
        <input
          ref="inputRef"
          v-model="query"
          type="text"
          class="rp-cmd__input"
          role="combobox"
          aria-autocomplete="list"
          aria-expanded="true"
          aria-controls="cmd-palette-listbox"
          :aria-activedescendant="activeOptionDomId"
          aria-label="搜索网盘、收藏目录或功能页面"
          placeholder="搜索网盘、收藏目录、功能页面或快捷操作…"
          autocomplete="off"
          spellcheck="false"
          @keydown="handleInputKeydown"
        />
        <button
          type="button"
          class="rp-cmd__close-btn"
          aria-label="关闭命令面板"
          @click="emit('close')"
        >
          <X :size="16" :stroke-width="1.7" aria-hidden="true" />
        </button>
      </div>

      <div
        id="cmd-palette-listbox"
        ref="listboxRef"
        class="rp-cmd__list"
        role="listbox"
        aria-label="命令建议列表"
      >
        <div v-if="flatOptions.length === 0" class="rp-cmd__empty" role="status">
          未找到与「{{ query }}」匹配的网盘、收藏或功能命令
        </div>

        <template v-for="grp in groupedOptions" :key="grp.key">
          <div class="rp-cmd__group-title" role="presentation">{{ grp.label }}</div>
          <div
            v-for="opt in grp.items"
            :id="opt.domId"
            :key="opt.domId"
            role="option"
            class="rp-cmd__option"
            :class="{ 'rp-cmd__option--active': opt.flatIndex === activeIndex }"
            :aria-selected="opt.flatIndex === activeIndex ? 'true' : 'false'"
            @mouseenter="activeIndex = opt.flatIndex"
            @click="executeOption(opt)"
          >
            <span
              class="rp-cmd__option-icon"
              :class="opt.tone ? `rp-cmd__option-icon--${opt.tone}` : ''"
              aria-hidden="true"
            >
              <AlertTriangle v-if="opt.iconKind === 'alert'" :size="16" :stroke-width="1.7" />
              <RefreshCw v-else-if="opt.iconKind === 'heal'" :size="16" :stroke-width="1.7" />
              <HardDrive v-else-if="opt.iconKind === 'drive'" :size="16" :stroke-width="1.7" />
              <Star v-else-if="opt.iconKind === 'favorite'" :size="16" :stroke-width="1.7" />
              <ArrowUpDown v-else-if="opt.iconKind === 'transfers'" :size="16" :stroke-width="1.7" />
              <Share2 v-else-if="opt.iconKind === 'share'" :size="16" :stroke-width="1.7" />
              <Copy v-else-if="opt.iconKind === 'dedupe'" :size="16" :stroke-width="1.7" />
              <Settings v-else-if="opt.iconKind === 'settings'" :size="16" :stroke-width="1.7" />
              <Clock v-else-if="opt.iconKind === 'recent'" :size="16" :stroke-width="1.7" />
              <Layers v-else :size="16" :stroke-width="1.7" />
            </span>

            <span class="rp-cmd__option-body">
              <span class="rp-cmd__option-title">{{ opt.title }}</span>
              <span class="rp-cmd__option-sub">{{ opt.subtitle }}</span>
            </span>

            <span
              v-if="opt.badge"
              class="rp-cmd__option-badge rp-tabular"
              :class="opt.tone ? `rp-cmd__option-badge--${opt.tone}` : ''"
            >
              {{ opt.badge }}
            </span>
          </div>
        </template>
      </div>

      <footer class="rp-cmd__footer" aria-hidden="true">
        <div class="rp-cmd__hints">
          <span><kbd class="rp-cmd__kbd">↑</kbd> <kbd class="rp-cmd__kbd">↓</kbd> 选择</span>
          <span><kbd class="rp-cmd__kbd">Enter</kbd> 执行</span>
          <span><kbd class="rp-cmd__kbd">Shift+Enter</kbd> 新标签打开盘</span>
          <span><kbd class="rp-cmd__kbd">Esc</kbd> 关闭</span>
        </div>
        <span class="rp-cmd__count rp-tabular">{{ flatOptions.length }} 条命令</span>
      </footer>
    </div>
  </div>
</template>

<style scoped>
.rp-cmd-backdrop {
  position: fixed;
  inset: 0;
  z-index: 65;
  display: flex;
  align-items: flex-start;
  justify-content: center;
  padding: min(12vh, var(--space-12)) var(--space-4) var(--space-6);
  background-color: var(--color-overlay-backdrop);
}

.rp-cmd-dialog {
  width: 100%;
  max-width: 38rem;
  max-height: 78vh;
  display: flex;
  flex-direction: column;
  border-radius: var(--radius-lg);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  box-shadow: var(--shadow-sheet);
  overflow: hidden;
}

.rp-cmd__header {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--color-separator);
  transition: box-shadow var(--dur-fast) var(--ease-press);
}

.rp-cmd__header:focus-within {
  box-shadow: inset 0 -2px 0 var(--color-focus);
}

.rp-cmd__search-icon {
  color: var(--color-label-secondary);
  flex-shrink: 0;
}

.rp-cmd__input {
  flex: 1;
  min-width: 0;
  min-height: 2.5rem;
  border: none;
  background: transparent;
  color: var(--color-label-primary);
  font-size: var(--text-body);
  outline: none;
}

.rp-cmd__input::placeholder {
  color: var(--color-label-tertiary);
}

.rp-cmd__close-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.25rem;
  min-height: 2.25rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: var(--color-label-secondary);
  cursor: pointer;
  flex-shrink: 0;
}

.rp-cmd__close-btn:hover {
  background-color: var(--color-bg-hover);
  color: var(--color-label-primary);
}

.rp-cmd__list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: var(--space-2);
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-cmd__empty {
  padding: var(--space-8) var(--space-4);
  text-align: center;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-cmd__group-title {
  padding: var(--space-2) var(--space-2) var(--space-1);
  font-size: var(--text-caption);
  font-weight: 700;
  color: var(--color-label-group);
}

.rp-cmd__option {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  min-height: 2.75rem;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid transparent;
  color: var(--color-label-primary);
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    border-color var(--dur-fast) var(--ease-press);
}

.rp-cmd__option--active {
  background-color: var(--color-bg-active);
  border-color: var(--color-accent);
}

.rp-cmd__option-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 2rem;
  height: 2rem;
  border-radius: var(--radius-xs);
  background-color: var(--color-bg-subtle);
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-cmd__option--active .rp-cmd__option-icon {
  background-color: var(--color-accent-tint);
}

.rp-cmd__option-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-cmd__option-title {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-cmd__option-sub {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-cmd__option-badge {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
}

.rp-cmd__option--active .rp-cmd__option-badge {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-cmd__option-icon--danger {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-cmd__option-icon--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-cmd__option-badge--danger {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-cmd__option-badge--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-cmd__footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-top: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-cmd__hints {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-3);
}

.rp-cmd__kbd {
  display: inline-flex;
  align-items: center;
  padding: 0.0625rem var(--space-1);
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-tertiary);
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
}

.rp-cmd__count {
  color: var(--color-label-secondary);
}

@media (prefers-reduced-transparency: reduce) {
  .rp-cmd-dialog {
    backdrop-filter: none;
    -webkit-backdrop-filter: none;
    background-color: var(--color-material-solid);
  }
}

@media (max-width: 640px) {
  .rp-cmd-backdrop {
    padding: var(--space-4) var(--space-3);
  }
  .rp-cmd-dialog {
    max-height: 85vh;
  }
}
</style>
