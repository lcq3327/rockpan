<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import {
  Copy,
  Download,
  Folder,
  FolderOpen,
  FileText,
  HardDrive,
  Lock,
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
  type ExportBundle,
  type MountItem,
  type ShareNodeItem,
  type TempShareMountItem
} from '../api/client'
import RpFileBrowserSheet from '../components/RpFileBrowserSheet.vue'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSheet from '../components/RpSheet.vue'
import RpSwitch from '../components/RpSwitch.vue'

const props = defineProps<{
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
}>()

const busy = ref(false)
const loadingSettings = ref(false)
const settingsInitialized = ref(false)
const qrFileInputEl = ref<HTMLInputElement | null>(null)
let lastConsumedSeq = 0
const directLinkOptIn = ref(false)
const tempMounts = ref<TempShareMountItem[]>([])

// 客户端透明加密视图状态
const showCryptSheet = ref(false)
const cryptForm = reactive({
  mountId: '',
  mountLabel: '',
  enabled: true,
  passphrase: '',
  encryptNames: true
})

// 免转存知情同意确认弹窗
const showOptInSheet = ref(false)
const confirmToSRiskChecked = ref(false)

// 分享解析表单与状态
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

// 直链 / curl / aria2c 导出与断点下载弹窗
const showExportSheet = ref(false)
const activeExport = ref<ExportBundle | null>(null)
const activeShareNode = ref<ShareNodeItem | null>(null)
const localSavePath = ref('')
const tempBrowseOpen = ref(false)
const tempBrowsePath = ref('/')

const quarkUcAccounts = computed(() =>
  props.accounts.filter((a) => a.driver === 'Quark' || a.driver === 'UC')
)

async function loadShareSettings() {
  loadingSettings.value = true
  try {
    const res = await api.getShareSettings()
    directLinkOptIn.value = res.direct_link_opt_in
    tempMounts.value = res.temp_mounts
    if (!shareForm.accountId && quarkUcAccounts.value.length > 0) {
      shareForm.accountId = quarkUcAccounts.value[0].id
    }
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
  if (incoming.passcode) {
    shareForm.passcode = incoming.passcode
  } else {
    shareForm.passcode = ''
  }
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

function openCryptConfig(m: MountItem) {
  cryptForm.mountId = m.id
  cryptForm.mountLabel = `${m.letter || m.vfs_path} · ${m.account_label || m.driver}`
  cryptForm.enabled = true
  cryptForm.passphrase = ''
  cryptForm.encryptNames = m.crypt_encrypt_names ?? true
  showCryptSheet.value = true
}

async function handleToggleMountCryptQuick(m: MountItem, nextEnabled: boolean) {
  if (nextEnabled) {
    openCryptConfig(m)
    return
  }
  busy.value = true
  try {
    await api.configureMountCrypt(m.id, {
      enabled: false,
      encrypt_names: m.crypt_encrypt_names ?? true
    })
    emit('notify', 'info', `已关闭挂载 ${m.letter || m.vfs_path} 的透明加密视图（云端原加密文件保持不变）`)
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '切换加密状态失败')
  } finally {
    busy.value = false
  }
}

async function handleSaveCryptConfig() {
  if (!cryptForm.mountId) return
  busy.value = true
  try {
    await api.configureMountCrypt(cryptForm.mountId, {
      enabled: cryptForm.enabled,
      passphrase: cryptForm.passphrase.trim(),
      encrypt_names: cryptForm.encryptNames
    })
    cryptForm.passphrase = ''
    showCryptSheet.value = false
    emit('notify', 'success', '客户端透明加密视图已生效，密钥已封装入保险箱')
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存透明加密配置失败')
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
    emit('notify', 'warn', '请先选择已登录的对应网盘账号')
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
    emit('notify', 'success', `已提交转存「${node.name}」至您的个人网盘根目录`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '转存至个人网盘失败')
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
    emit('notify', 'warn', '请先选择本机已登录的自有夸克或 UC 账号')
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
    localSavePath.value = ''
    showExportSheet.value = true
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '提取免转存直链失败')
  } finally {
    busy.value = false
  }
}

async function handleEnqueueShareDownload() {
  if (!activeShareNode.value || !parsedSessionId.value || !localSavePath.value.trim()) {
    emit('notify', 'warn', '请填写本地保存完整文件路径')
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
    emit('notify', 'error', err instanceof Error ? err.message : '投递下载队列失败')
  } finally {
    busy.value = false
  }
}

async function handleMountTempShare() {
  if (!shareForm.accountId) {
    emit('notify', 'warn', '请先选择一个已登录的对应夸克或 UC 账号')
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
      `已挂载为 7 天只读临时存储：${meta.letter ? meta.letter + ' (' + meta.vfs_path + ')' : meta.vfs_path}`
    )
    await loadShareSettings()
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '创建临时分享挂载失败')
  } finally {
    busy.value = false
  }
}

async function handleDeleteTempMount(item: TempShareMountItem) {
  busy.value = true
  try {
    await api.deleteTempShareMount(item.id)
    emit('notify', 'info', `已卸载并清理临时分享挂载 ${item.vfs_path}`)
    await loadShareSettings()
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '移除临时挂载失败')
  } finally {
    busy.value = false
  }
}

function openTempMountBrowser(item: TempShareMountItem) {
  tempBrowsePath.value = item.vfs_path || '/'
  tempBrowseOpen.value = true
}

async function handlePushShareNodeRPC(node: ShareNodeItem) {
  if (!directLinkOptIn.value) {
    confirmToSRiskChecked.value = false
    showOptInSheet.value = true
    return
  }
  if (!parsedSessionId.value || !shareForm.accountId) {
    emit('notify', 'warn', '请先选择本机已登录的自有夸克或 UC 账号')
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
    emit('notify', 'success', `已通过本机 HMAC 流推送「${node.name}」至 ${res.endpoint}`)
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
    emit('notify', 'warn', '请先选择本机已登录的自有夸克或 UC 账号')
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
      await copyText(res.stream_url, '本机 6 小时免密流地址')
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
  if (diffSec <= 0) return '即将清理'
  const days = Math.ceil(diffSec / 86400)
  return `剩余 ${days} 天自动清理`
}
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">加密视图与分享免转存</h1>
        <p class="rp-view__subtitle">
          Argon2id + AES-256-GCM 客户端透明文件加密（云端零明文），以及分享链接解析、转存与 7 天临时只读挂载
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

    <!-- 一、客户端透明加密视图 (VFS Crypt) -->
    <RpInsetList
      title="客户端透明加密视图 (VFS Crypt)"
      footer="开启后写入该挂载点的文件在离开本机前即按 64KiB 分块完成 AES-256-GCM 认证加密，支持视频播放器任意拖动寻址，网盘服务端仅可见密文。"
      :empty="mounts.length === 0"
      empty-text="暂无本地盘符挂载 — 请先在「网盘账号与挂载」页面添加挂载盘后再为其开启透明加密"
    >
      <RpRow
        v-for="m in mounts"
        :key="m.id"
        :title="`${m.letter || m.vfs_path}  ${m.account_label || m.driver}`"
        :subtitle="
          m.crypt_enabled
            ? `已启用透明加密（${m.crypt_encrypt_names ? '文件名 + 内容双加密' : '仅内容加密 .rpcrypt'}） · VFS ${m.vfs_path}`
            : `标准明文视图 · VFS ${m.vfs_path}`
        "
        :status-dot="m.crypt_enabled ? 'ok' : 'idle'"
      >
        <template #trailing>
          <button
            type="button"
            class="rp-btn rp-btn--ghost"
            @click="openCryptConfig(m)"
          >
            <Lock :size="15" :stroke-width="1.5" />
            <span>{{ m.crypt_enabled ? '修改加密参数' : '配置加密' }}</span>
          </button>
          <RpSwitch
            :model-value="Boolean(m.crypt_enabled)"
            :disabled="busy"
            :label="`切换挂载 ${m.letter || m.vfs_path} 透明加密视图`"
            @update:model-value="(v) => handleToggleMountCryptQuick(m, v)"
          />
        </template>
      </RpRow>
    </RpInsetList>

    <!-- 二、分享链接解析与免转存面板 -->
    <div class="rp-section-bar">
      <span class="rp-section-bar__title">分享链接解析与免转存（支持自动识别提取码）</span>
      <div class="rp-inline-switch">
        <span class="rp-inline-switch__label">免转存直链开关（默认关闭）</span>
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
            粘贴分享链接、口令文案或按 Ctrl+V 粘贴二维码截图（支持任意页面拖拽识别）
          </label>
          <input
            id="sh-raw"
            v-model="shareForm.rawText"
            class="rp-input"
            placeholder="例如：https://pan.quark.cn/s/xxxxxx 提取码：abcd（自动识别九大网盘能力矩阵）"
          />
        </div>

        <div>
          <label class="rp-label" for="sh-pwd">提取码（留空则从文本自动提取）</label>
          <input
            id="sh-pwd"
            v-model="shareForm.passcode"
            class="rp-input"
            placeholder="可选，如 x7k2"
          />
        </div>

        <div>
          <label class="rp-label" for="sh-acc">执行账号（自有夸克 / UC 已登录账号）</label>
          <select id="sh-acc" v-model="shareForm.accountId" class="rp-select">
            <option value="">仅解析公开目录（转存/免转存需选账号）</option>
            <option v-for="acc in quarkUcAccounts" :key="acc.id" :value="acc.id">
              {{ acc.label }} ({{ acc.driver }})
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
          aria-label="上传分享二维码图片文件"
          @change="handleQRFilePicked"
        />
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleParseShare"
        >
          <Share2 :size="15" :stroke-width="1.5" />
          <span>解析分享文件树</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="busy"
          aria-label="选择本地或相册中的分享二维码图片进行识别"
          @click="triggerPickQRImage"
        >
          <QrCode :size="15" :stroke-width="1.5" />
          <span>识别二维码图片</span>
        </button>

        <template v-if="parsedSupported && parsedSessionId">
          <select
            v-model="shareForm.mountLetter"
            class="rp-select rp-select--compact"
            aria-label="临时挂载盘符"
          >
            <option value="">仅挂入 VFS（不占盘符）</option>
            <option v-for="ltr in freeLetters" :key="ltr" :value="ltr">
              映射空闲盘符 {{ ltr }}
            </option>
          </select>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handleMountTempShare"
          >
            <HardDrive :size="15" :stroke-width="1.5" />
            <span>挂为 7 天只读临时盘</span>
          </button>
        </template>
      </div>

      <p v-if="parsedDetected" class="rp-notice">
        <strong>{{ parsedDetected.display_name }}</strong>：{{ parsedDetected.notice }}
      </p>
    </section>

    <!-- 解析出的文件树 -->
    <RpInsetList
      v-if="parsedSupported && parsedSessionId"
      :title="`分享内容 — ${parsedTitle}${parsedAuthor ? ' · 来自 ' + parsedAuthor : ''}`"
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
            <span class="rp-share-node__sub">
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
            <span>转存到我的盘</span>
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
            <span>推送 Aria2</span>
          </button>
          <button
            v-if="!node.is_dir"
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handleOpenDirectExport(node)"
          >
            <Download :size="14" :stroke-width="1.5" />
            <span>免转存 / 导出</span>
          </button>
        </div>
      </div>
    </RpInsetList>

    <!-- 三、运行中的 7 天临时只读分享挂载 -->
    <RpInsetList
      title="临时分享只读挂载（7 天到期自动清理）"
      :empty="tempMounts.length === 0"
      empty-text="暂无临时分享挂载 — 解析夸克或 UC 分享后可一键挂为本地只读存储"
    >
      <RpRow
        v-for="tm in tempMounts"
        :key="tm.id"
        :title="`${tm.letter ? tm.letter + '  ' : ''}${tm.title || tm.share_id} (${tm.provider})`"
        :subtitle="`只读 VFS ${tm.vfs_path} · ${formatRemainDays(tm.expires_at)}`"
        :status-dot="tm.active ? 'ok' : 'idle'"
      >
        <template #trailing>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="openTempMountBrowser(tm)"
          >
            <FolderOpen :size="15" :stroke-width="1.5" />
            <span>浏览与播放</span>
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

    <!-- Sheet 1: 配置挂载点透明加密 -->
    <RpSheet
      :open="showCryptSheet"
      :title="`配置透明加密 — ${cryptForm.mountLabel}`"
      @close="showCryptSheet = false"
    >
      <div>
        <label class="rp-label" for="crypt-pwd">加密主口令（至少 6 位，经本机保险箱加密保存）</label>
        <input
          id="crypt-pwd"
          v-model="cryptForm.passphrase"
          type="password"
          class="rp-input"
          placeholder="请输入用于派生 Argon2id 密钥的口令（留空则沿用已存口令）"
        />
      </div>

      <div class="rp-inline-toggle">
        <div>
          <div class="rp-label">同时加密文件名与目录名（推荐）</div>
          <div class="rp-hint">
            开启后云端仅显示 rp1_ 密文标识；关闭则保留目录名并对加密文件附加 .rpcrypt 后缀
          </div>
        </div>
        <RpSwitch v-model="cryptForm.encryptNames" label="加密文件名与目录名" />
      </div>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showCryptSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleSaveCryptConfig"
        >
          启用透明加密视图
        </button>
      </template>
    </RpSheet>

    <!-- Sheet 2: 免转存知情同意风险确认 -->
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

    <!-- Sheet 3: 导出直链 / curl / aria2c 与断点下载队列投递 -->
    <RpSheet
      :open="showExportSheet"
      :title="`免转存下载与导出 — ${activeExport?.file_name ?? ''}`"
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
            <span>外部播放器播放 (HMAC 流)</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy"
            @click="handlePushShareNodeRPC(activeShareNode)"
          >
            <Send :size="15" :stroke-width="1.5" />
            <span>一键推送至 Aria2 / Motrix</span>
          </button>
        </div>

        <div>
          <label class="rp-label" for="exp-local">方式一：直接投递到 RockPan 断点续传队列（推荐，不暴露 Cookie）</label>
          <div class="rp-input-inline">
            <input
              id="exp-local"
              v-model="localSavePath"
              class="rp-input"
              :placeholder="`例如：D:\\Downloads\\${activeExport.file_name}`"
            />
            <button
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="busy"
              @click="handleEnqueueShareDownload"
            >
              加入下载队列
            </button>
          </div>
        </div>

        <div>
          <div class="rp-export-hdr">
            <span class="rp-label">方式二：导出 curl 命令（含鉴权 Header，请勿公开分享）</span>
            <button
              type="button"
              class="rp-btn rp-btn--ghost"
              @click="copyText(activeExport.curl_command, 'curl 命令')"
            >
              <Copy :size="14" :stroke-width="1.5" />
              <span>复制 curl</span>
            </button>
          </div>
          <textarea class="rp-code-box" readonly :value="activeExport.curl_command" rows="3" />
        </div>

        <div>
          <div class="rp-export-hdr">
            <span class="rp-label">方式三：导出 aria2c 多连接断点命令</span>
            <button
              type="button"
              class="rp-btn rp-btn--ghost"
              @click="copyText(activeExport.aria2c_command, 'aria2c 命令')"
            >
              <Copy :size="14" :stroke-width="1.5" />
              <span>复制 aria2c</span>
            </button>
          </div>
          <textarea class="rp-code-box" readonly :value="activeExport.aria2c_command" rows="3" />
        </div>
      </div>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--secondary" @click="showExportSheet = false">
          关闭
        </button>
      </template>
    </RpSheet>

    <RpFileBrowserSheet
      :open="tempBrowseOpen"
      source="vfs"
      mode="multi"
      :initial-path="tempBrowsePath"
      title="浏览临时分享文件（支持外部播放与推送 Aria2）"
      confirm-label="完成"
      @close="tempBrowseOpen = false"
      @confirm="tempBrowseOpen = false"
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
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
  margin: var(--space-6) 0 var(--space-2);
  padding: 0 var(--space-2);
}

.rp-section-bar__title {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-secondary);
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
  min-width: 11rem;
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
  color: var(--color-accent);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
  min-height: 2rem;
  padding: 0 var(--space-1);
}

.rp-share-node {
  display: flex;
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
  color: var(--color-accent);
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
  color: var(--color-accent);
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
  align-items: center;
  gap: var(--space-2);
}

.rp-inline-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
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
  color: var(--color-orange);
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
  align-items: center;
  gap: var(--space-2);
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
