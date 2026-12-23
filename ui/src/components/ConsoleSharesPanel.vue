<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  Check,
  Copy,
  FolderOpen,
  Globe,
  KeyRound,
  Link2,
  Lock,
  RefreshCw,
  Server,
  ShieldAlert,
  Trash2
} from 'lucide-vue-next'
import {
  api,
  formatTimestampSec,
  type AccountItem,
  type DriveEntityDTO
} from '../api/client'
import {
  createConsoleShare,
  deleteConsoleShare,
  getConsoleStatus,
  listConsoleShares,
  type ConsoleShareLinkDTO,
  type ConsoleStatusDTO,
  type CreateConsoleShareResponse
} from '../api/p6'
import RpBanner from './RpBanner.vue'
import RpFileBrowserSheet, { type BrowserSelectedResult } from './RpFileBrowserSheet.vue'
import RpInsetList from './RpInsetList.vue'
import RpRow from './RpRow.vue'

interface SelectableAccountOption {
  id: string
  label: string
  driver: string
}

const props = withDefaults(
  defineProps<{
    drives?: DriveEntityDTO[]
  }>(),
  {
    drives: () => []
  }
)

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const status = ref<ConsoleStatusDTO | null>(null)
const shares = ref<ConsoleShareLinkDTO[]>([])
const fallbackAccounts = ref<AccountItem[]>([])
const loading = ref(false)
const creating = ref(false)
const revokingId = ref('')
const bannerTone = ref<'info' | 'success' | 'warn' | 'error'>('info')
const bannerMsg = ref('')

const accountId = ref('')
const vfsPath = ref('')
const shareTitle = ref('')
const passCodeInput = ref('')
const expiresHours = ref(24)
const maxDownloads = ref(0)

const latestCreated = ref<CreateConsoleShareResponse | null>(null)
const copiedLatest = ref(false)
const pickerOpen = ref(false)

const accountOptions = computed<SelectableAccountOption[]>(() => {
  if (props.drives && props.drives.length > 0) {
    return props.drives
      .filter((d) => !d.is_temp_share && !d.is_union_pool)
      .map((d) => ({
        id: d.id,
        label: d.volume_name || d.name || d.id,
        driver: d.driver_title || d.driver
      }))
  }
  return fallbackAccounts.value.map((a) => ({
    id: a.id,
    label: a.label || a.id,
    driver: a.driver
  }))
})

watch(
  accountOptions,
  (opts) => {
    if (!accountId.value && opts.length > 0) {
      accountId.value = opts[0].id
    }
  },
  { immediate: true }
)

const fullShareURL = computed(() => {
  if (!latestCreated.value?.share_url) return ''
  const rel = latestCreated.value.share_url
  if (typeof window !== 'undefined' && window.location?.origin) {
    return `${window.location.origin}${rel}`
  }
  return rel
})

function setBanner(tone: 'info' | 'success' | 'warn' | 'error', msg: string) {
  bannerTone.value = tone
  bannerMsg.value = msg
  emit('notify', tone, msg)
}

async function loadData(silent = false) {
  if (!silent) loading.value = true
  try {
    const [stRes, listRes] = await Promise.all([getConsoleStatus(), listConsoleShares()])
    status.value = stRes
    shares.value = Array.isArray(listRes?.shares) ? listRes.shares : []
    if ((!props.drives || props.drives.length === 0) && fallbackAccounts.value.length === 0) {
      const accRes = await api.listAccounts().catch(() => ({ accounts: [] as AccountItem[] }))
      fallbackAccounts.value = Array.isArray(accRes?.accounts) ? accRes.accounts : []
    }
  } catch (err) {
    if (!silent) {
      const msg = err instanceof Error ? err.message : '加载无头控制台与分享外链状态失败'
      setBanner('error', msg)
    }
  } finally {
    if (!silent) loading.value = false
  }
}

onMounted(() => {
  void loadData()
})

function handleBrowserConfirm(res: BrowserSelectedResult) {
  pickerOpen.value = false
  if (res.accountId) {
    accountId.value = res.accountId
  }
  const picked = res.paths[0] || res.currentPath
  if (picked && picked !== '/') {
    vfsPath.value = picked
  }
}

async function handleCreateShare() {
  const acc = accountId.value.trim()
  const pathVal = vfsPath.value.trim()
  if (!acc) {
    setBanner('warn', '请先选择目标网盘账号')
    return
  }
  if (!pathVal || pathVal === '/') {
    setBanner('warn', '请输入或浏览选择具体的目录或文件 VFS 路径（禁止分享全局根目录）')
    return
  }

  creating.value = true
  copiedLatest.value = false
  try {
    const res = await createConsoleShare({
      account_id: acc,
      vfs_path: pathVal,
      title: shareTitle.value.trim() || undefined,
      pass_code: passCodeInput.value.trim() || undefined,
      expires_hours: Number(expiresHours.value) > 0 ? Number(expiresHours.value) : 0,
      max_downloads: Number(maxDownloads.value) > 0 ? Math.floor(Number(maxDownloads.value)) : 0
    })
    latestCreated.value = res
    passCodeInput.value = ''
    shareTitle.value = ''
    setBanner('success', '已创建只读分享外链，请立即复制链接（明文密钥仅展示这一次）')
    await loadData(true)
  } catch (err) {
    const msg = err instanceof Error ? err.message : '创建只读分享外链失败'
    setBanner('error', msg)
  } finally {
    creating.value = false
  }
}

async function handleCopyLatestURL() {
  const text = fullShareURL.value
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    copiedLatest.value = true
    setBanner('success', '已复制只读外链地址到剪贴板')
  } catch {
    setBanner('warn', '剪贴板写入失败，请手动选中下方地址复制')
  }
}

async function handleRevokeShare(item: ConsoleShareLinkDTO) {
  revokingId.value = item.id
  try {
    await deleteConsoleShare(item.id)
    if (latestCreated.value?.share?.id === item.id) {
      latestCreated.value = null
    }
    setBanner('info', `已吊销只读分享外链「${item.title || item.vfs_path}」`)
    await loadData(true)
  } catch (err) {
    const msg = err instanceof Error ? err.message : '吊销分享外链失败'
    setBanner('error', msg)
  } finally {
    revokingId.value = ''
  }
}

function resolveShareState(item: ConsoleShareLinkDTO): {
  label: string
  tone: 'ok' | 'warn' | 'err'
  dot: 'ok' | 'degraded' | 'error'
} {
  if (!item.enabled) {
    return { label: '已停用', tone: 'err', dot: 'error' }
  }
  const nowSec = Math.floor(Date.now() / 1000)
  if (item.expires_at > 0 && nowSec >= item.expires_at) {
    return { label: '已过期', tone: 'warn', dot: 'degraded' }
  }
  if (item.max_downloads > 0 && item.download_count >= item.max_downloads) {
    return { label: '已达次数上限', tone: 'warn', dot: 'degraded' }
  }
  return { label: '有效只读', tone: 'ok', dot: 'ok' }
}

function buildShareSubtitle(item: ConsoleShareLinkDTO): string {
  const parts = [
    item.vfs_path,
    item.is_dir ? '目录' : '文件',
    item.has_pass ? '需提取码' : '免提取码'
  ]
  if (item.max_downloads > 0) {
    parts.push(`下载 ${item.download_count}/${item.max_downloads}`)
  } else {
    parts.push(`下载 ${item.download_count} 次`)
  }
  parts.push(item.expires_at > 0 ? `过期 ${formatTimestampSec(item.expires_at)}` : '永久有效')
  return parts.join(' · ')
}
</script>

<template>
  <div class="cs-panel">
    <RpBanner v-if="bannerMsg" :tone="bannerTone" :message="bannerMsg" @dismiss="bannerMsg = ''" />

    <RpInsetList
      title="NAS / Docker 无头控制台状态"
      footer="默认桌面模式下仅允许 127.0.0.1 回环管理；无头服务端启用 --web-console 后通过强口令 Argon2id 会话、Host 白名单与可信代理校验提供只读分享与远程管理。"
      :loading="loading && !status"
    >
      <template #action>
        <button
          type="button"
          class="rp-btn rp-btn--subtle rp-btn--sm"
          :disabled="loading"
          aria-label="刷新无头控制台状态与外链列表"
          @click="loadData(false)"
        >
          <RefreshCw :size="14" :stroke-width="1.5" />
          <span>刷新</span>
        </button>
      </template>

      <RpRow
        title="Web 控制台访问模式"
        :status-dot="status?.web_console_enabled ? 'ok' : 'idle'"
        :subtitle="
          status?.web_console_enabled
            ? '已开启无头 Web 控制台鉴权与 /share/{key} 只读外链入口'
            : '当前仅启用本机管理接口（未对外暴露 /console/login 与 /share/{key}）'
        "
      >
        <template #icon>
          <Globe :size="18" :stroke-width="1.5" />
        </template>
        <template #trailing>
          <span
            class="rp-badge"
            :class="status?.web_console_enabled ? 'rp-badge--ok' : 'rp-badge--neutral'"
          >
            {{ status?.web_console_enabled ? 'Web 控制台开启' : '桌面回环模式' }}
          </span>
        </template>
      </RpRow>

      <RpRow
        title="核心监听与边界摘要"
        :subtitle="`API: ${status?.api_addr || '--'} · WebDAV: ${status?.gateway_addr || '--'} · 运行形态: ${status?.headless ? '无头守护进程' : '桌面内核'}`"
      >
        <template #icon>
          <Server :size="18" :stroke-width="1.5" />
        </template>
        <template #trailing>
          <span class="rp-badge rp-badge--neutral rp-tabular">
            有效外链 {{ status?.active_shares ?? 0 }}
          </span>
        </template>
      </RpRow>

      <RpRow
        title="允许主机与可信反代"
        :subtitle="`Host 白名单: ${status?.allowed_hosts?.length ? status.allowed_hosts.join(', ') : '仅回环与监听地址'} · 可信代理: ${status?.trusted_proxies?.length ? status.trusted_proxies.join(', ') : '未配置（忽略转发头）'}`"
      >
        <template #icon>
          <Lock :size="18" :stroke-width="1.5" />
        </template>
      </RpRow>
    </RpInsetList>

    <section class="cs-card" aria-labelledby="cs-create-heading">
      <header class="cs-card__header">
        <div class="cs-card__title-wrap">
          <Link2 :size="18" :stroke-width="1.5" class="cs-card__icon" />
          <h2 id="cs-create-heading" class="cs-card__title">创建只读分享外链</h2>
        </div>
        <span class="rp-badge rp-badge--neutral">零写入权限 · Crypt 路径硬隔离</span>
      </header>

      <div class="cs-form">
        <div class="cs-grid">
          <div>
            <label for="cs-account" class="rp-label">所属网盘账号</label>
            <select id="cs-account" v-model="accountId" class="rp-select">
              <option value="" disabled>请选择网盘账号</option>
              <option v-for="acc in accountOptions" :key="acc.id" :value="acc.id">
                {{ acc.label }} ({{ acc.driver }})
              </option>
            </select>
          </div>

          <div>
            <label for="cs-title" class="rp-label">分享标题（可选）</label>
            <input
              id="cs-title"
              v-model="shareTitle"
              type="text"
              class="rp-input"
              placeholder="默认取目标文件或文件夹名称"
            />
          </div>
        </div>

        <div>
          <label for="cs-vfs-path" class="rp-label">目标 VFS 路径</label>
          <div class="cs-path-row">
            <input
              id="cs-vfs-path"
              v-model="vfsPath"
              type="text"
              class="rp-input"
              placeholder="例如 /baidu/公开资料/文档.pdf"
            />
            <button
              type="button"
              class="rp-btn rp-btn--subtle"
              @click="pickerOpen = true"
            >
              <FolderOpen :size="16" :stroke-width="1.5" />
              <span>浏览选择</span>
            </button>
          </div>
          <p class="rp-hint">
            处于私密保险箱（Crypt）加密作用域内的目录或文件将被系统拦截禁止创建分享外链。
          </p>
        </div>

        <div class="cs-grid cs-grid--three">
          <div>
            <label for="cs-passcode" class="rp-label">提取码（可选）</label>
            <input
              id="cs-passcode"
              v-model="passCodeInput"
              type="password"
              autocomplete="off"
              class="rp-input"
              placeholder="留空则免提取码"
            />
          </div>

          <div>
            <label for="cs-expires" class="rp-label">有效期</label>
            <select id="cs-expires" v-model.number="expiresHours" class="rp-select">
              <option :value="24">24 小时</option>
              <option :value="168">7 天</option>
              <option :value="720">30 天</option>
              <option :value="0">永久有效</option>
            </select>
          </div>

          <div>
            <label for="cs-max-dl" class="rp-label">最大下载次数</label>
            <input
              id="cs-max-dl"
              v-model.number="maxDownloads"
              type="number"
              min="0"
              step="1"
              class="rp-input rp-tabular"
              placeholder="0 表示不限"
            />
          </div>
        </div>

        <div class="cs-actions">
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="creating"
            @click="handleCreateShare"
          >
            <KeyRound :size="16" :stroke-width="1.5" />
            <span>{{ creating ? '生成中...' : '生成只读外链' }}</span>
          </button>
        </div>
      </div>
    </section>

    <section
      v-if="latestCreated"
      class="cs-once-box"
      role="status"
      aria-live="polite"
    >
      <div class="cs-once-box__head">
        <strong>一次性只读分享外链已生成（库内仅存 SHA-256 哈希，关闭后不可再次查看）</strong>
        <button
          type="button"
          class="rp-btn rp-btn--primary rp-btn--sm"
          @click="handleCopyLatestURL"
        >
          <Check v-if="copiedLatest" :size="14" :stroke-width="1.5" />
          <Copy v-else :size="14" :stroke-width="1.5" />
          <span>{{ copiedLatest ? '已复制' : '复制外链' }}</span>
        </button>
      </div>
      <div class="cs-once-box__url">
        <code>{{ fullShareURL }}</code>
      </div>
      <div class="cs-once-box__meta">
        <span>分享密钥（仅此次展示）：<code>{{ latestCreated.share_key }}</code></span>
      </div>
    </section>

    <RpInsetList
      title="已签发只读外链列表"
      :loading="loading && shares.length === 0"
      :empty="!loading && shares.length === 0"
      empty-text="尚未创建任何只读分享外链"
    >
      <RpRow
        v-for="item in shares"
        :key="item.id"
        :title="item.title || item.vfs_path"
        :subtitle="buildShareSubtitle(item)"
        :status-dot="resolveShareState(item).dot"
      >
        <template #icon>
          <ShieldAlert v-if="!item.enabled" :size="18" :stroke-width="1.5" />
          <Link2 v-else :size="18" :stroke-width="1.5" />
        </template>
        <template #trailing>
          <span
            class="rp-badge"
            :class="`rp-badge--${resolveShareState(item).tone}`"
          >
            {{ resolveShareState(item).label }}
          </span>
          <button
            type="button"
            class="rp-btn rp-btn--danger-text rp-btn--sm"
            :disabled="revokingId === item.id"
            :aria-label="`吊销外链 ${item.title || item.vfs_path}`"
            @click="handleRevokeShare(item)"
          >
            <Trash2 :size="14" :stroke-width="1.5" />
            <span>{{ revokingId === item.id ? '吊销中' : '吊销' }}</span>
          </button>
        </template>
      </RpRow>
    </RpInsetList>

    <RpFileBrowserSheet
      :open="pickerOpen"
      source="vfs"
      mode="multi"
      :initial-path="vfsPath || '/'"
      title="选择要只读分享的网盘目录或文件"
      confirm-label="选定此路径"
      @close="pickerOpen = false"
      @confirm="handleBrowserConfirm"
    />
  </div>
</template>

<style scoped>
.cs-panel {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.cs-card {
  background-color: var(--color-bg-tertiary);
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-card);
  padding: var(--space-4);
}

.cs-card__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  flex-wrap: wrap;
  margin-bottom: var(--space-4);
}

.cs-card__title-wrap {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.cs-card__icon {
  color: var(--color-accent-text);
}

.cs-card__title {
  margin: 0;
  font-size: var(--text-title-3);
  font-weight: 600;
  color: var(--color-label-primary);
}

.cs-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.cs-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-3);
}

.cs-grid--three {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.cs-path-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.cs-actions {
  display: flex;
  justify-content: flex-end;
  padding-top: var(--space-1);
}

.cs-once-box {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-label-primary);
}

.cs-once-box__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  flex-wrap: wrap;
  font-size: var(--text-subheadline);
  color: var(--color-accent-text);
}

.cs-once-box__url,
.cs-once-box__meta {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  word-break: break-all;
  color: var(--color-label-primary);
}

@media (max-width: 767px) {
  .cs-grid,
  .cs-grid--three {
    grid-template-columns: minmax(0, 1fr);
  }

  .cs-path-row {
    flex-direction: column;
    align-items: stretch;
  }
}
</style>
