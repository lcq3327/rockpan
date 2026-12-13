<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import {
  ArrowRight,
  Copy,
  Download,
  FileText,
  Folder,
  FolderOpen,
  HardDrive,
  Play,
  QrCode,
  RefreshCw,
  Send,
  Share2,
  ShieldAlert,
  Trash2
} from 'lucide-vue-next'
import {
  api,
  type AccountItem,
  type DetectedShare,
  type DriveEntityDTO,
  type ExportBundle,
  type MountItem,
  type ShareNodeItem,
  type TempShareMountItem
} from '../api/client'
import RpFileBrowserSheet, { type BrowserSelectedResult } from '../components/RpFileBrowserSheet.vue'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSheet from '../components/RpSheet.vue'
import RpSwitch from '../components/RpSwitch.vue'

interface SaveTargetOption {
  accountId: string
  driveName: string
  driver: string
  driverTitle: string
  supportsShare: boolean
}

const props = defineProps<{
  drives?: DriveEntityDTO[]
  accounts: AccountItem[]
  mounts: MountItem[]
  freeLetters: string[]
  incomingShare?: {
    seq: number
    rawText: string
    passcode: string
    displayName?: string
    source: 'paste' | 'drop'
  } | null
}>()

const emit = defineEmits<{
  reload: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  consumeIncomingShare: [seq: number]
  openTempDrive: [driveId: string]
}>()

const busy = ref(false)
const loadingSettings = ref(false)
const settingsInitialized = ref(false)
const qrFileInputEl = ref<HTMLInputElement | null>(null)
let lastConsumedSeq = 0
const directLinkOptIn = ref(false)
const tempMounts = ref<TempShareMountItem[]>([])

const showOptInSheet = ref(false)
const confirmToSRiskChecked = ref(false)

const shareForm = reactive({
  rawText: '',
  passcode: '',
  accountId: '',
  mountLetter: ''
})

const parsedSessionId = ref('')
const parsedDetected = ref<DetectedShare | null>(null)
const parsedSupported = ref(false)
const parsedTitle = ref('')
const parsedAuthor = ref('')
const parsedEntries = ref<ShareNodeItem[]>([])
const dirBreadcrumbs = ref<Array<{ fid: string; name: string; path: string }>>([])

const showExportSheet = ref(false)
const activeExport = ref<ExportBundle | null>(null)
const activeShareNode = ref<ShareNodeItem | null>(null)
const localSavePath = ref('')
const showLocalDirPicker = ref(false)
const lastSaveDir = ref(localStorage.getItem('rockpan_last_dl_dir') || '')

function friendlyProviderName(code: string): string {
  switch (code) {
    case 'quark':
    case 'Quark':
      return '夸克网盘'
    case 'uc':
    case 'UC':
      return 'UC 网盘'
    case 'baidu':
    case 'BaiduNetdisk':
      return '百度网盘'
    case 'aliyun':
    case 'AliyundriveOpen':
      return '阿里云盘'
    case '189':
    case '189CloudPC':
    case '189Cloud':
      return '天翼云盘'
    case '139':
    case '139Yun':
      return '移动云盘'
    case 'wopan':
    case 'WoPan':
      return '联通云盘'
    case 'google':
    case 'GoogleDrive':
      return 'Google 云盘'
    case 'xunlei':
    case 'Xunlei':
      return '迅雷云盘'
    default:
      return code || '网盘'
  }
}

const targetDriveOptions = computed<SaveTargetOption[]>(() => {
  const result: SaveTargetOption[] = []
  const seenAccount = new Set<string>()

  for (const drv of props.drives ?? []) {
    if (drv.is_temp_share || !drv.id || seenAccount.has(drv.id)) continue
    seenAccount.add(drv.id)
    result.push({
      accountId: drv.id,
      driveName: drv.name || drv.driver_title || friendlyProviderName(drv.driver),
      driver: drv.driver,
      driverTitle: drv.driver_title || friendlyProviderName(drv.driver),
      supportsShare: drv.driver === 'Quark' || drv.driver === 'UC'
    })
  }

  for (const acc of props.accounts) {
    if (seenAccount.has(acc.id)) continue
    seenAccount.add(acc.id)
    result.push({
      accountId: acc.id,
      driveName: acc.label || friendlyProviderName(acc.driver),
      driver: acc.driver,
      driverTitle: friendlyProviderName(acc.driver),
      supportsShare: acc.driver === 'Quark' || acc.driver === 'UC'
    })
  }
  return result
})

const selectedTargetOption = computed(
  () => targetDriveOptions.value.find((opt) => opt.accountId === shareForm.accountId) ?? null
)

function ensureDefaultTargetSelection() {
  if (
    shareForm.accountId &&
    targetDriveOptions.value.some((o) => o.accountId === shareForm.accountId)
  ) {
    return
  }
  const preferred =
    targetDriveOptions.value.find((o) => o.supportsShare) ?? targetDriveOptions.value[0]
  if (preferred) {
    shareForm.accountId = preferred.accountId
  }
}

watch(
  targetDriveOptions,
  () => {
    ensureDefaultTargetSelection()
  },
  { immediate: true }
)

async function loadShareSettings() {
  loadingSettings.value = true
  try {
    const res = await api.getShareSettings()
    directLinkOptIn.value = res.direct_link_opt_in
    tempMounts.value = res.temp_mounts
    ensureDefaultTargetSelection()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '读取分享配置失败')
  } finally {
    loadingSettings.value = false
    settingsInitialized.value = true
  }
}

async function processIncomingShareIfNeeded() {
  const incoming = props.incomingShare
  if (!incoming || !settingsInitialized.value) return
  if (incoming.seq <= lastConsumedSeq) return
  lastConsumedSeq = incoming.seq
  emit('consumeIncomingShare', incoming.seq)

  shareForm.rawText = incoming.rawText
  shareForm.passcode = incoming.passcode || ''
  await handleParseShare()
}

watch(
  () => props.incomingShare?.seq,
  () => {
    void processIncomingShareIfNeeded()
  }
)

onMounted(async () => {
  await loadShareSettings()
  await processIncomingShareIfNeeded()
})

function triggerPickQRImage() {
  qrFileInputEl.value?.click()
}

async function handleQRFilePicked(ev: Event) {
  const input = ev.target as HTMLInputElement | null
  const file = input?.files?.[0]
  if (input) {
    input.value = ''
  }
  if (!file) return

  if (file.size > 10 * 1024 * 1024) {
    emit('notify', 'warn', '二维码图片大小不能超过 10 MiB')
    return
  }

  busy.value = true
  try {
    const res = await api.decodeShareQR(file, shareForm.passcode.trim() || undefined)
    shareForm.rawText = res.raw_text
    if (res.detected.passcode) {
      shareForm.passcode = res.detected.passcode
    }
    parsedDetected.value = res.detected
    busy.value = false
    await handleParseShare()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '识别分享二维码图片失败')
  } finally {
    busy.value = false
  }
}

async function handleToggleDirectOptIn(nextVal: boolean) {
  if (nextVal) {
    confirmToSRiskChecked.value = false
    showOptInSheet.value = true
    return
  }
  busy.value = true
  try {
    const res = await api.saveShareSettings({
      direct_link_opt_in: false,
      confirm_tos_risk: false
    })
    directLinkOptIn.value = res.direct_link_opt_in
    emit('notify', 'info', '已关闭免转存直链能力')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新免转存开关失败')
  } finally {
    busy.value = false
  }
}

async function handleConfirmEnableDirectLink() {
  if (!confirmToSRiskChecked.value) {
    emit('notify', 'warn', '请先勾选确认已了解服务条款风险')
    return
  }
  busy.value = true
  try {
    const res = await api.saveShareSettings({
      direct_link_opt_in: true,
      confirm_tos_risk: true
    })
    directLinkOptIn.value = res.direct_link_opt_in
    showOptInSheet.value = false
    emit('notify', 'success', '已开启自有账号免转存直链能力')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '开启免转存失败')
  } finally {
    busy.value = false
  }
}

async function handleParseShare() {
  if (!shareForm.rawText.trim()) {
    emit('notify', 'warn', '请粘贴网盘分享链接或带提取码的完整分享文本')
    return
  }
  busy.value = true
  try {
    const res = await api.parseShare({
      raw_text: shareForm.rawText.trim(),
      passcode: shareForm.passcode.trim(),
      account_id: shareForm.accountId
    })
    parsedDetected.value = res.detected ?? null
    parsedSupported.value = res.supported
    parsedSessionId.value = res.session_id ?? ''
    parsedTitle.value = res.title || res.detected?.share_id || '分享文件列表'
    parsedAuthor.value = res.author ?? ''
    parsedEntries.value = res.entries ?? []
    dirBreadcrumbs.value = [{ fid: '0', name: '根目录', path: '/' }]

    if (res.detected?.passcode && !shareForm.passcode) {
      shareForm.passcode = res.detected.passcode
    }
    if (!res.supported && res.detected) {
      emit('notify', 'info', res.detected.notice)
    } else {
      emit('notify', 'success', `解析完成，共 ${parsedEntries.value.length} 项`)
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '解析分享链接失败')
  } finally {
    busy.value = false
  }
}

async function handleEnterShareFolder(node: ShareNodeItem) {
  if (!node.is_dir || !parsedSessionId.value) return
  const curPath = dirBreadcrumbs.value[dirBreadcrumbs.value.length - 1]?.path ?? '/'
  const nextPath = curPath === '/' ? `/${node.name}` : `${curPath}/${node.name}`
  busy.value = true
  try {
    const res = await api.parseShare({
      session_id: parsedSessionId.value,
      parent_fid: node.fid,
      parent_dir: nextPath
    })
    parsedEntries.value = res.entries ?? []
    dirBreadcrumbs.value.push({ fid: node.fid, name: node.name, path: nextPath })
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '读取子目录失败')
  } finally {
    busy.value = false
  }
}

async function handleJumpBreadcrumb(idx: number) {
  const target = dirBreadcrumbs.value[idx]
  if (!target || !parsedSessionId.value) return
  busy.value = true
  try {
    const res = await api.parseShare({
      session_id: parsedSessionId.value,
      parent_fid: target.fid,
      parent_dir: target.path
    })
    parsedEntries.value = res.entries ?? []
    dirBreadcrumbs.value = dirBreadcrumbs.value.slice(0, idx + 1)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '返回上级目录失败')
  } finally {
    busy.value = false
  }
}

async function handleSaveNodeToCloud(node: ShareNodeItem) {
  if (!parsedSessionId.value || !shareForm.accountId) {
    emit('notify', 'warn', '请先选择已添加的目标网盘')
    return
  }
  busy.value = true
  try {
    await api.saveShareToCloud({
      session_id: parsedSessionId.value,
      account_id: shareForm.accountId,
      to_pdir_fid: '0',
      fids: [node.fid]
    })
    const driveLabel = selectedTargetOption.value?.driveName || '目标网盘'
    emit('notify', 'success', `已提交转存「${node.name}」至「${driveLabel}」根目录`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '转存至我的网盘失败')
  } finally {
    busy.value = false
  }
}

async function handleOpenDirectExport(node: ShareNodeItem) {
  if (!directLinkOptIn.value) {
    confirmToSRiskChecked.value = false
    showOptInSheet.value = true
    return
  }
  if (!parsedSessionId.value || !shareForm.accountId) {
    emit('notify', 'warn', '请先选择本机已登录的自有网盘账号')
    return
  }
  busy.value = true
  try {
    const res = await api.resolveShareDirectLink({
      session_id: parsedSessionId.value,
      account_id: shareForm.accountId,
      fid: node.fid
    })
    activeShareNode.value = node
    activeExport.value = res.export
    localSavePath.value = lastSaveDir.value
      ? `${lastSaveDir.value.replace(/[\\/]+$/, '')}\\${node.name}`
      : ''
    showExportSheet.value = true
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '提取免转存下载信息失败')
  } finally {
    busy.value = false
  }
}

function handlePickedSaveDir(res: BrowserSelectedResult) {
  showLocalDirPicker.value = false
  if (!res.currentPath) return
  lastSaveDir.value = res.currentPath
  localStorage.setItem('rockpan_last_dl_dir', res.currentPath)
  const fileName = activeExport.value?.file_name || activeShareNode.value?.name || 'download.bin'
  const cleanDir = res.currentPath.replace(/[\\/]+$/, '')
  const sep = cleanDir.includes('\\') || /^[A-Za-z]:/.test(cleanDir) ? '\\' : '/'
  localSavePath.value = `${cleanDir}${sep}${fileName}`
}

async function handleEnqueueShareDownload() {
  if (!activeShareNode.value || !parsedSessionId.value || !localSavePath.value.trim()) {
    emit('notify', 'warn', '请先选择或填写本地保存完整路径')
    return
  }
  busy.value = true
  try {
    await api.resolveShareDirectLink({
      session_id: parsedSessionId.value,
      account_id: shareForm.accountId,
      fid: activeShareNode.value.fid,
      enqueue_local_path: localSavePath.value.trim()
    })
    showExportSheet.value = false
    emit('notify', 'success', `已将「${activeShareNode.value.name}」加入断点续传下载队列`)
    await loadShareSettings()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '加入下载队列失败')
  } finally {
    busy.value = false
  }
}

async function handleMountTempShare() {
  if (!shareForm.accountId) {
    emit('notify', 'warn', '请先选择一个已添加的对应网盘')
    return
  }
  busy.value = true
  try {
    const meta = await api.createTempShareMount({
      session_id: parsedSessionId.value || undefined,
      raw_text: shareForm.rawText.trim() || undefined,
      passcode: shareForm.passcode.trim() || undefined,
      account_id: shareForm.accountId,
      letter: shareForm.mountLetter || undefined
    })
    emit(
      'notify',
      'success',
      `已挂为 7 天只读临时盘：${meta.title || meta.share_id}${meta.letter ? ' (' + meta.letter + ')' : ''}，正在跳转查看`
    )
    await loadShareSettings()
    emit('openTempDrive', meta.id)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '创建临时分享盘失败')
  } finally {
    busy.value = false
  }
}

async function handleDeleteTempMount(item: TempShareMountItem) {
  busy.value = true
  try {
    await api.deleteTempShareMount(item.id)
    emit('notify', 'info', `已卸载并清理临时分享盘「${item.title || item.share_id}」`)
    await loadShareSettings()
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '移除临时分享盘失败')
  } finally {
    busy.value = false
  }
}

async function handlePushShareNodeRPC(node: ShareNodeItem) {
  if (!directLinkOptIn.value) {
    confirmToSRiskChecked.value = false
    showOptInSheet.value = true
    return
  }
  if (!parsedSessionId.value || !shareForm.accountId) {
    emit('notify', 'warn', '请先选择本机已登录的自有网盘账号')
    return
  }
  busy.value = true
  try {
    const res = await api.pushExternalRPC({
      share_session_id: parsedSessionId.value,
      share_account_id: shareForm.accountId,
      share_fid: node.fid,
      out: node.name
    })
    emit('notify', 'success', `已推送「${node.name}」至 ${res.endpoint}`)
    await loadShareSettings()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '推送 Aria2 / Motrix 失败')
  } finally {
    busy.value = false
  }
}

async function handlePlayShareNode(node: ShareNodeItem) {
  if (!directLinkOptIn.value) {
    confirmToSRiskChecked.value = false
    showOptInSheet.value = true
    return
  }
  if (!parsedSessionId.value || !shareForm.accountId) {
    emit('notify', 'warn', '请先选择本机已登录的自有网盘账号')
    return
  }
  busy.value = true
  try {
    const res = await api.openExternalPlayer({
      share_session_id: parsedSessionId.value,
      share_account_id: shareForm.accountId,
      share_fid: node.fid
    })
    if (!res.launched && res.stream_url) {
      await copyText(res.stream_url, '本机 6 小时直连流地址')
    } else {
      emit('notify', 'success', res.message)
    }
    await loadShareSettings()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '外部播放器调起失败')
  } finally {
    busy.value = false
  }
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    emit('notify', 'success', `已复制${label}到剪贴板`)
  } catch {
    emit('notify', 'warn', '复制失败，请手动选中复制')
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

function formatRemainDays(expiresAt: number): string {
  const diffSec = expiresAt - Math.floor(Date.now() / 1000)
  if (diffSec <= 0) return '即将到期清理'
  const days = Math.ceil(diffSec / 86400)
  return `剩余 ${days} 天自动清理`
}
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">分享解析</h1>
        <p class="rp-view__subtitle">
          粘贴分享链接、口令或 Ctrl+V 二维码截图，浏览文件树后一键转存、免转存下载或挂为 7 天临时盘
        </p>
      </div>
      <div class="rp-view__actions">
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="loadingSettings || busy"
          @click="loadShareSettings"
        >
          <RefreshCw :size="15" :stroke-width="1.5" />
          <span>刷新</span>
        </button>
      </div>
    </header>

    <div class="rp-section-bar">
      <span class="rp-section-bar__title">链接解析与二维码识别</span>
      <div class="rp-inline-switch">
        <span class="rp-inline-switch__label">免转存直链（默认关闭）</span>
        <RpSwitch
          :model-value="directLinkOptIn"
          :disabled="busy"
          label="切换免转存直链知情同意开关"
          @update:model-value="handleToggleDirectOptIn"
        />
      </div>
    </div>

    <section class="rp-card">
      <div class="rp-form-grid">
        <div class="rp-form-grid__full">
          <label class="rp-label" for="sh-raw">
            分享链接或口令文本（也可随时按 Ctrl+V 粘贴或拖入分享二维码截图）
          </label>
          <input
            id="sh-raw"
            v-model="shareForm.rawText"
            class="rp-input"
            placeholder="例如：https://pan.quark.cn/s/xxxxxx 提取码：abcd"
          />
        </div>

        <div>
          <label class="rp-label" for="sh-pwd">提取码（留空时自动从文本提取）</label>
          <input
            id="sh-pwd"
            v-model="shareForm.passcode"
            class="rp-input"
            placeholder="可选，如 x7k2"
          />
        </div>

        <div>
          <label class="rp-label" for="sh-acc">转存目标网盘 / 访问账号</label>
          <select id="sh-acc" v-model="shareForm.accountId" class="rp-select">
            <option value="">仅解析公开目录（转存/免转存需选已添加网盘）</option>
            <option
              v-for="opt in targetDriveOptions"
              :key="opt.accountId"
              :value="opt.accountId"
            >
              {{ opt.driveName }}（{{ opt.driverTitle }}{{ opt.supportsShare ? '' : ' · 仅基础连接' }}）
            </option>
          </select>
        </div>
      </div>

      <div class="rp-card__actions">
        <input
          ref="qrFileInputEl"
          type="file"
          accept="image/png,image/jpeg,image/gif"
          class="rp-sr-only"
          aria-label="选择分享二维码图片文件"
          @change="handleQRFilePicked"
        />
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleParseShare"
        >
          <Share2 :size="15" :stroke-width="1.5" />
          <span>解析分享内容</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="busy"
          @click="triggerPickQRImage"
        >
          <QrCode :size="15" :stroke-width="1.5" />
          <span>识别二维码图片</span>
        </button>

        <template v-if="parsedSupported && parsedSessionId">
          <select
            v-model="shareForm.mountLetter"
            class="rp-select rp-select--compact"
            aria-label="临时盘盘符选项"
          >
            <option value="">仅在应用内浏览（不占盘符）</option>
            <option v-for="ltr in freeLetters" :key="ltr" :value="ltr">
              映射桌面盘符 {{ ltr }}
            </option>
          </select>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handleMountTempShare"
          >
            <HardDrive :size="15" :stroke-width="1.5" />
            <span>挂为 7 天临时盘</span>
          </button>
        </template>
      </div>

      <p v-if="parsedDetected" class="rp-notice">
        <strong>{{ parsedDetected.display_name }}</strong>：{{ parsedDetected.notice }}
      </p>
    </section>

    <!-- 解析出的分享文件树 -->
    <RpInsetList
      v-if="parsedSupported && parsedSessionId"
      :title="`分享文件 — ${parsedTitle}${parsedAuthor ? ' · 来自 ' + parsedAuthor : ''}`"
      :empty="parsedEntries.length === 0"
      empty-text="该分享目录为空"
    >
      <div v-if="dirBreadcrumbs.length > 1" class="rp-breadcrumbs">
        <button
          v-for="(bc, idx) in dirBreadcrumbs"
          :key="bc.fid + idx"
          type="button"
          class="rp-crumb-btn"
          @click="handleJumpBreadcrumb(idx)"
        >
          {{ idx === 0 ? '根目录' : `/ ${bc.name}` }}
        </button>
      </div>

      <div v-for="node in parsedEntries" :key="node.fid" class="rp-share-node">
        <div class="rp-share-node__left">
          <Folder v-if="node.is_dir" :size="17" :stroke-width="1.5" class="rp-share-node__icon" />
          <FileText v-else :size="17" :stroke-width="1.5" class="rp-share-node__icon" />
          <div class="rp-share-node__meta">
            <button
              v-if="node.is_dir"
              type="button"
              class="rp-link-btn"
              @click="handleEnterShareFolder(node)"
            >
              {{ node.name }}
            </button>
            <span v-else class="rp-share-node__name">{{ node.name }}</span>
            <span class="rp-share-node__sub rp-tabular">
              {{ node.is_dir ? '文件夹（点击进入）' : formatBytes(node.size) }}
            </span>
          </div>
        </div>

        <div class="rp-share-node__actions">
          <button
            type="button"
            class="rp-btn rp-btn--ghost"
            :disabled="busy"
            @click="handleSaveNodeToCloud(node)"
          >
            <span>一键转存</span>
          </button>
          <button
            v-if="!node.is_dir"
            type="button"
            class="rp-btn rp-btn--ghost"
            :disabled="busy"
            :aria-label="`使用外部播放器播放 ${node.name}`"
            @click="handlePlayShareNode(node)"
          >
            <Play :size="14" :stroke-width="1.5" />
            <span>播放</span>
          </button>
          <button
            v-if="!node.is_dir"
            type="button"
            class="rp-btn rp-btn--ghost"
            :disabled="busy"
            :aria-label="`推送 ${node.name} 至 Aria2 / Motrix`"
            @click="handlePushShareNodeRPC(node)"
          >
            <Send :size="14" :stroke-width="1.5" />
            <span>推送 RPC</span>
          </button>
          <button
            v-if="!node.is_dir"
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handleOpenDirectExport(node)"
          >
            <Download :size="14" :stroke-width="1.5" />
            <span>免转存下载</span>
          </button>
        </div>
      </div>
    </RpInsetList>

    <!-- 已挂载的 7 天临时分享盘 -->
    <RpInsetList
      title="7 天只读临时盘"
      footer="临时盘挂入后会自动出现在左侧「我的网盘」列表中，7 天到期后自动卸载清理，不占用个人云盘空间。"
      :empty="tempMounts.length === 0"
      empty-text="暂无临时分享盘 — 解析夸克或 UC 分享后点击「挂为 7 天临时盘」即可在左侧我的网盘直接浏览"
    >
      <RpRow
        v-for="tm in tempMounts"
        :key="tm.id"
        :title="`${tm.letter ? tm.letter + ' · ' : ''}${tm.title || tm.share_id}`"
        :subtitle="`${friendlyProviderName(tm.provider)} 只读临时盘 · ${formatRemainDays(tm.expires_at)}`"
        :status-dot="tm.active ? 'ok' : 'idle'"
      >
        <template #trailing>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="emit('openTempDrive', tm.id)"
          >
            <ArrowRight :size="15" :stroke-width="1.5" />
            <span>在我的网盘中查看</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-text"
            :disabled="busy"
            @click="handleDeleteTempMount(tm)"
          >
            <Trash2 :size="15" :stroke-width="1.5" />
            <span>卸载清理</span>
          </button>
        </template>
      </RpRow>
    </RpInsetList>

    <!-- 免转存知情同意风险确认 -->
    <RpSheet
      :open="showOptInSheet"
      title="开启免转存直链风险确认"
      @close="showOptInSheet = false"
    >
      <div class="rp-risk-box">
        <ShieldAlert :size="20" :stroke-width="1.5" class="rp-risk-box__icon" />
        <div class="rp-risk-box__text">
          <p>
            1. 免转存直链通过您本机已登录的<strong>自有网盘账号会话</strong>直接请求分享文件下载源，不向任何第三方服务器上传您的 Cookie。
          </p>
          <p>
            2. 高频批量拉取他人分享直链可能触发网盘风控或涉及服务条款限制，请仅用于个人合法自用访问，风险自担。
          </p>
        </div>
      </div>

      <label class="rp-checkbox-row">
        <input v-model="confirmToSRiskChecked" type="checkbox" />
        <span>我已阅读并知晓上述服务条款与风控风险，确认仅在本人自有账号下使用</span>
      </label>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showOptInSheet = false">
          暂不开启
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy || !confirmToSRiskChecked"
          @click="handleConfirmEnableDirectLink"
        >
          确认开启免转存
        </button>
      </template>
    </RpSheet>

    <!-- 免转存下载队列投递与命令行导出 -->
    <RpSheet
      :open="showExportSheet"
      :title="`免转存下载 — ${activeExport?.file_name ?? ''}`"
      @close="showExportSheet = false"
    >
      <div v-if="activeExport" class="rp-export-stack">
        <div v-if="activeShareNode" class="rp-export-bridge-bar">
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handlePlayShareNode(activeShareNode)"
          >
            <Play :size="15" :stroke-width="1.5" />
            <span>外部播放器播放</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handlePushShareNodeRPC(activeShareNode)"
          >
            <Send :size="15" :stroke-width="1.5" />
            <span>推送至 Aria2 / Motrix</span>
          </button>
        </div>

        <div>
          <label class="rp-label" for="exp-local">
            方式一：加入本机断点续传队列（推荐，由内核自动续传）
          </label>
          <div class="rp-input-inline">
            <input
              id="exp-local"
              v-model="localSavePath"
              class="rp-input"
              :placeholder="`点击右侧选择保存文件夹，如 D:\\Downloads\\${activeExport.file_name}`"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary"
              :disabled="busy"
              @click="showLocalDirPicker = true"
            >
              <FolderOpen :size="15" :stroke-width="1.5" />
              <span>选目录…</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="busy"
              @click="handleEnqueueShareDownload"
            >
              立即下载
            </button>
          </div>
        </div>

        <div>
          <div class="rp-export-hdr">
            <span class="rp-label">方式二：导出 curl 下载命令（含鉴权头，勿公开分享）</span>
            <button
              type="button"
              class="rp-btn rp-btn--ghost"
              @click="copyText(activeExport.curl_command, 'curl 命令')"
            >
              <Copy :size="14" :stroke-width="1.5" />
              <span>复制 curl</span>
            </button>
          </div>
          <textarea
            class="rp-code-box"
            readonly
            aria-label="导出的 curl 下载命令"
            :value="activeExport.curl_command"
            rows="3"
          />
        </div>

        <div>
          <div class="rp-export-hdr">
            <span class="rp-label">方式三：导出 aria2c 多线程命令</span>
            <button
              type="button"
              class="rp-btn rp-btn--ghost"
              @click="copyText(activeExport.aria2c_command, 'aria2c 命令')"
            >
              <Copy :size="14" :stroke-width="1.5" />
              <span>复制 aria2c</span>
            </button>
          </div>
          <textarea
            class="rp-code-box"
            readonly
            aria-label="导出的 aria2c 下载命令"
            :value="activeExport.aria2c_command"
            rows="3"
          />
        </div>
      </div>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--secondary" @click="showExportSheet = false">
          关闭
        </button>
      </template>
    </RpSheet>

    <RpFileBrowserSheet
      :open="showLocalDirPicker"
      source="local"
      mode="dir"
      :initial-path="lastSaveDir"
      title="选择分享文件保存文件夹"
      confirm-label="保存到这里"
      @close="showLocalDirPicker = false"
      @confirm="handlePickedSaveDir"
    />
  </div>
</template>

<style scoped>
.rp-view__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-4);
  margin-bottom: var(--space-6);
}

.rp-view__title {
  margin: 0;
  font-size: var(--text-title-1);
  font-weight: 700;
}

.rp-view__subtitle {
  margin: var(--space-1) 0 0;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-view__actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-section-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
  margin: 0 0 var(--space-2);
  padding: 0 var(--space-1);
}

.rp-section-bar__title {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-group);
}

.rp-inline-switch {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-inline-switch__label {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-card {
  background-color: var(--color-bg-tertiary);
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-card);
  padding: var(--space-4);
  margin-bottom: var(--space-6);
}

.rp-form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-3);
}

.rp-form-grid__full {
  grid-column: 1 / -1;
}

.rp-card__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  margin-top: var(--space-4);
}

.rp-select--compact {
  width: auto;
  min-width: 12rem;
}

.rp-notice {
  margin: var(--space-3) 0 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-accent-tint);
  color: var(--color-label-primary);
  font-size: var(--text-footnote);
}

.rp-breadcrumbs {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-2) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-crumb-btn {
  border: none;
  background: transparent;
  color: var(--color-accent-text);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
  min-height: 2.25rem;
  padding: 0 var(--space-2);
}

.rp-share-node {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-share-node:last-child {
  border-bottom: none;
}

.rp-share-node__left {
  display: flex;
  align-items: center;
  gap: var(--space-3);
  min-width: 0;
  flex: 1;
}

.rp-share-node__icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-share-node__meta {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.rp-share-node__name {
  font-size: var(--text-body);
  font-weight: 500;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-link-btn {
  border: none;
  padding: 0;
  background: transparent;
  color: var(--color-accent-text);
  font-size: var(--text-body);
  font-weight: 600;
  text-align: left;
  cursor: pointer;
}

.rp-share-node__sub {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-share-node__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-risk-box {
  display: flex;
  align-items: flex-start;
  gap: var(--space-3);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-label-primary);
  font-size: var(--text-callout);
}

.rp-risk-box__icon {
  color: var(--color-orange-text);
  flex-shrink: 0;
  margin-top: var(--space-1);
}

.rp-risk-box__text p {
  margin: 0 0 var(--space-2);
}

.rp-risk-box__text p:last-child {
  margin-bottom: 0;
}

.rp-checkbox-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-callout);
  color: var(--color-label-primary);
  min-height: 2.75rem;
  cursor: pointer;
}

.rp-export-stack {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-export-bridge-bar {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-input-inline {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-input-inline .rp-input {
  flex: 1;
  min-width: 12rem;
}

.rp-export-hdr {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: var(--space-1);
}

.rp-code-box {
  width: 100%;
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  resize: vertical;
}

.rp-sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}
</style>
