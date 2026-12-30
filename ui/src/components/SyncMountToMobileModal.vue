<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import {
  CheckCircle2,
  ChevronLeft,
  ChevronRight,
  Copy,
  Pause,
  Play,
  QrCode,
  RefreshCw,
  ShieldCheck,
  Smartphone,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  type DriveEntityDTO,
  type SyncMountSessionCreateDTO,
  type SyncMountSessionSnapshotDTO
} from '../api/client'
import RpSheet from './RpSheet.vue'

const props = defineProps<{
  open: boolean
  drives: DriveEntityDTO[]
}>()

const emit = defineEmits<{
  close: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const selectedIds = ref<string[]>([])
const mode = ref<'offline' | 'lan'>('offline')
const ttlSeconds = ref(180)
const busy = ref(false)
const session = ref<SyncMountSessionCreateDTO | null>(null)
const lanSnapshot = ref<SyncMountSessionSnapshotDTO | null>(null)
const nowUnix = ref(Math.floor(Date.now() / 1000))
const activeFrameIdx = ref(0)
const autoCycle = ref(true)

let tickTimer: number | null = null
let cycleTimer: number | null = null
let pollTimer: number | null = null

const selectedHasCrypt = computed(() =>
  props.drives.some((d) => selectedIds.value.includes(d.id) && Boolean(d.crypt?.enabled))
)

const remainingSec = computed(() => {
  if (!session.value) return 0
  return Math.max(0, session.value.expires_at - nowUnix.value)
})

const currentFrame = computed(() => {
  const s = session.value
  if (!s || !s.frames || s.frames.length === 0) return null
  return s.frames[activeFrameIdx.value % s.frames.length]
})

const statusLabel = computed(() => {
  const st = lanSnapshot.value?.status || session.value?.status || 'pending'
  switch (st) {
    case 'claimed':
      return '手机已连接并正在拉取加密配置…'
    case 'consumed':
      return `已成功同步 ${lanSnapshot.value?.synced_count ?? session.value?.drive_count ?? 0} 个网盘，票据已自动销毁`
    case 'expired':
      return '同步二维码已过期，请点击刷新重新生成'
    case 'revoked':
      return '同步会话已销毁'
    default:
      return mode.value === 'offline' ? '请使用手机 RockPan 扫描二维码并输入下方 6 位数字口令' : '等待手机扫码连接局域网临时端口…'
  }
})

function stopTimers() {
  if (tickTimer !== null) {
    window.clearInterval(tickTimer)
    tickTimer = null
  }
  if (cycleTimer !== null) {
    window.clearInterval(cycleTimer)
    cycleTimer = null
  }
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
}

function startSessionTimers() {
  stopTimers()
  nowUnix.value = Math.floor(Date.now() / 1000)
  tickTimer = window.setInterval(() => {
    nowUnix.value = Math.floor(Date.now() / 1000)
    if (session.value && nowUnix.value >= session.value.expires_at) {
      if (lanSnapshot.value && lanSnapshot.value.status === 'pending') {
        lanSnapshot.value = { ...lanSnapshot.value, status: 'expired' }
      }
      stopTimers()
    }
  }, 1000)

  if (session.value && session.value.frame_count > 1) {
    cycleTimer = window.setInterval(() => {
      if (autoCycle.value && session.value && session.value.frames.length > 1) {
        activeFrameIdx.value = (activeFrameIdx.value + 1) % session.value.frames.length
      }
    }, 400)
  }

  if (session.value?.mode === 'lan') {
    const sid = session.value.session_id
    pollTimer = window.setInterval(async () => {
      try {
        const snap = await api.getSyncMountSession(sid)
        lanSnapshot.value = snap
        if (snap.status === 'consumed' || snap.status === 'expired' || snap.status === 'revoked') {
          if (pollTimer !== null) {
            window.clearInterval(pollTimer)
            pollTimer = null
          }
          if (snap.status === 'consumed') {
            emit('notify', 'success', `手机端已成功同步 ${snap.synced_count} 个网盘，临时票据已自动销毁`)
          }
        }
      } catch {
        // 会话结束或已被清理时停止轮询
      }
    }, 1500)
  }
}

function initSelection() {
  // 默认勾选全部非 Crypt 网盘，Crypt 网盘默认不勾选但允许用户显式勾选。
  selectedIds.value = props.drives
    .filter((d) => !d.is_temp_share && !d.is_union_pool && !d.crypt?.enabled)
    .map((d) => d.id)
}

function toggleDrive(id: string) {
  const idx = selectedIds.value.indexOf(id)
  if (idx >= 0) {
    selectedIds.value.splice(idx, 1)
  } else {
    selectedIds.value.push(id)
  }
}

async function revokeCurrentSession(silent = true) {
  const sid = session.value?.session_id
  stopTimers()
  if (sid) {
    try {
      await api.revokeSyncMountSession(sid)
      if (!silent) {
        emit('notify', 'info', '已销毁当前同步二维码会话并关闭临时端口')
      }
    } catch {
      // 忽略已过期或已销毁会话
    }
  }
  session.value = null
  lanSnapshot.value = null
  activeFrameIdx.value = 0
}

async function handleGenerate() {
  if (selectedIds.value.length === 0) {
    emit('notify', 'warn', '请至少选择一个需要同步的网盘')
    return
  }
  busy.value = true
  try {
    if (session.value) {
      await revokeCurrentSession(true)
    }
    const res = await api.createSyncMountSession({
      drive_ids: selectedIds.value,
      mode: mode.value,
      ttl_seconds: ttlSeconds.value,
      include_crypt: selectedHasCrypt.value
    })
    session.value = res
    lanSnapshot.value = null
    activeFrameIdx.value = 0
    autoCycle.value = true
    startSessionTimers()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '生成同步二维码失败')
  } finally {
    busy.value = false
  }
}

async function handleCopyText(text: string, okMsg: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    emit('notify', 'success', okMsg)
  } catch {
    emit('notify', 'warn', '剪贴板不可用，请手动核对屏幕显示')
  }
}

async function handleClose() {
  await revokeCurrentSession(true)
  emit('close')
}

function stepFrame(delta: number) {
  const n = session.value?.frames.length ?? 0
  if (n <= 1) return
  activeFrameIdx.value = (activeFrameIdx.value + delta + n) % n
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      initSelection()
    } else {
      void revokeCurrentSession(true)
    }
  },
  { immediate: true }
)

onUnmounted(() => {
  void revokeCurrentSession(true)
})
</script>

<template>
  <RpSheet :open="open" title="同步网盘到手机（扫码直传）" @close="handleClose">
    <div class="rp-sm-wrap">
      <!-- 阶段 1：选择网盘与同步模式 -->
      <template v-if="!session">
        <p class="rp-sm-desc">
          将当前桌面端已挂载的网盘配置与访问凭证安全加密后生成二维码；手机扫码后脱离电脑独立直连并自动挂载。
        </p>

        <div class="rp-sm-mode-row" role="radiogroup" aria-label="同步传输模式">
          <button
            type="button"
            class="rp-sm-mode-card"
            :class="{ 'rp-sm-mode-card--active': mode === 'offline' }"
            @click="mode = 'offline'"
          >
            <QrCode :size="18" :stroke-width="1.7" />
            <div class="rp-sm-mode-text">
              <strong>离线二维码直传（推荐）</strong>
              <span>免局域网，大载荷自动分片轮播 + 6 位数字 PIN</span>
            </div>
          </button>
          <button
            type="button"
            class="rp-sm-mode-card"
            :class="{ 'rp-sm-mode-card--active': mode === 'lan' }"
            @click="mode = 'lan'"
          >
            <Wifi :size="18" :stroke-width="1.7" />
            <div class="rp-sm-mode-text">
              <strong>局域网一次性同步（备选）</strong>
              <span>同 Wi-Fi 单码直拉，服务端阅后即焚并回显进度</span>
            </div>
          </button>
        </div>

        <div class="rp-sm-section">
          <div class="rp-sm-section-head">
            <span>选择要同步的网盘（已选 {{ selectedIds.length }}）</span>
            <select v-model.number="ttlSeconds" class="rp-select rp-sm-ttl" aria-label="二维码有效期">
              <option :value="60">有效 1 分钟</option>
              <option :value="180">有效 3 分钟（推荐）</option>
              <option :value="300">有效 5 分钟</option>
            </select>
          </div>
          <div class="rp-sm-drive-list">
            <label
              v-for="d in drives.filter((x) => !x.is_temp_share && !x.is_union_pool)"
              :key="d.id"
              class="rp-sm-drive-item"
            >
              <input
                type="checkbox"
                :checked="selectedIds.includes(d.id)"
                @change="toggleDrive(d.id)"
              />
              <span class="rp-sm-drive-main">
                <span class="rp-sm-drive-name">{{ d.name }}</span>
                <span class="rp-sm-drive-meta">{{ d.driver_title || d.driver }}</span>
              </span>
              <span v-if="d.crypt?.enabled" class="rp-sm-crypt-badge">
                <ShieldCheck :size="12" :stroke-width="2" />
                <span>透明加密 · 默认不选</span>
              </span>
            </label>
            <p v-if="drives.filter((x) => !x.is_temp_share && !x.is_union_pool).length === 0" class="rp-sm-empty">
              暂无可同步的已挂载网盘，请先添加网盘后再试。
            </p>
          </div>
        </div>

        <div class="rp-sm-footer">
          <button type="button" class="rp-btn rp-btn--ghost" @click="handleClose">取消</button>
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="busy || selectedIds.length === 0"
            @click="handleGenerate"
          >
            <Smartphone :size="15" :stroke-width="1.7" />
            <span>{{ busy ? '正在加密生成…' : '生成同步二维码' }}</span>
          </button>
        </div>
      </template>

      <!-- 阶段 2：展示二维码、PIN 与状态 -->
      <template v-else>
        <div class="rp-sm-status-bar" :class="{ 'rp-sm-status-bar--ok': lanSnapshot?.status === 'consumed' }">
          <CheckCircle2 v-if="lanSnapshot?.status === 'consumed'" :size="16" :stroke-width="2" />
          <span>{{ statusLabel }}</span>
          <span v-if="lanSnapshot?.status !== 'consumed' && remainingSec > 0" class="rp-sm-countdown rp-tabular">
            {{ Math.floor(remainingSec / 60) }}:{{ String(remainingSec % 60).padStart(2, '0') }}
          </span>
        </div>

        <div v-if="lanSnapshot?.status !== 'consumed' && remainingSec > 0" class="rp-sm-qr-stage">
          <img
            v-if="currentFrame"
            :src="currentFrame.qr_data_url"
            alt="RockPan 网盘同步二维码"
            class="rp-sm-qr-img"
          />

          <div v-if="session.frame_count > 1" class="rp-sm-frame-ctrl">
            <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" @click="stepFrame(-1)">
              <ChevronLeft :size="14" />
            </button>
            <span class="rp-sm-frame-label rp-tabular">
              动态分片 {{ activeFrameIdx + 1 }} / {{ session.frame_count }}
            </span>
            <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" @click="stepFrame(1)">
              <ChevronRight :size="14" />
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--ghost rp-btn--sm"
              @click="autoCycle = !autoCycle"
            >
              <Pause v-if="autoCycle" :size="14" />
              <Play v-else :size="14" />
              <span>{{ autoCycle ? '暂停' : '继续' }}</span>
            </button>
          </div>

          <div v-if="session.mode === 'offline' && session.pin" class="rp-sm-pin-box">
            <div class="rp-sm-pin-hint">6 位临时同步口令（PIN 不会写入二维码，请在手机端输入）</div>
            <div class="rp-sm-pin-row">
              <strong class="rp-sm-pin-val rp-tabular">{{ session.pin }}</strong>
              <button
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                @click="handleCopyText(session.pin || '', '已复制 6 位临时口令')"
              >
                <Copy :size="14" />
                <span>复制</span>
              </button>
            </div>
          </div>

          <div v-if="session.mode === 'lan' && session.endpoints?.length" class="rp-sm-lan-info">
            监听地址：{{ session.endpoints.join(' · ') }}（临时端到端加密端口，完成即关）
          </div>
        </div>

        <div class="rp-sm-footer">
          <button
            v-if="session.mode === 'offline' && session.qr_uri"
            type="button"
            class="rp-btn rp-btn--ghost"
            @click="handleCopyText(session.qr_uri || '', '已复制离线同步链接')"
          >
            <Copy :size="14" />
            <span>复制链接</span>
          </button>
          <button type="button" class="rp-btn rp-btn--secondary" :disabled="busy" @click="handleGenerate">
            <RefreshCw :size="14" />
            <span>刷新二维码</span>
          </button>
          <button type="button" class="rp-btn rp-btn--primary" @click="handleClose">
            {{ lanSnapshot?.status === 'consumed' ? '完成' : '立即销毁并关闭' }}
          </button>
        </div>
      </template>
    </div>
  </RpSheet>
</template>

<style scoped>
.rp-sm-wrap {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-sm-desc {
  margin: 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-sm-mode-row {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-2);
}

.rp-sm-mode-card {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  text-align: left;
  cursor: pointer;
}

.rp-sm-mode-card--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-sm-mode-text {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
  font-size: var(--text-caption);
}

.rp-sm-section {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-sm-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: var(--text-subheadline);
  font-weight: 600;
}

.rp-sm-ttl {
  min-width: 9rem;
}

.rp-sm-drive-list {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  max-height: 14rem;
  overflow-y: auto;
  padding: var(--space-2);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-sm-drive-item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2);
  border-radius: var(--radius-sm);
  font-size: var(--text-subheadline);
  cursor: pointer;
}

.rp-sm-drive-main {
  display: flex;
  flex-direction: column;
  flex: 1;
  min-width: 0;
}

.rp-sm-drive-name {
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-sm-drive-meta {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-sm-crypt-badge {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-caption);
}

.rp-sm-empty {
  margin: 0;
  padding: var(--space-3);
  text-align: center;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-sm-status-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-caption);
}

.rp-sm-status-bar--ok {
  background-color: var(--color-green-tint, var(--color-accent-tint));
  color: var(--color-green-text, var(--color-accent-text));
}

.rp-sm-countdown {
  font-weight: 700;
}

.rp-sm-qr-stage {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-3);
}

.rp-sm-qr-img {
  width: 17.5rem;
  height: 17.5rem;
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-sm-frame-ctrl {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-sm-frame-label {
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-sm-pin-box {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-1);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-sm-pin-hint {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-sm-pin-row {
  display: flex;
  align-items: center;
  gap: var(--space-3);
}

.rp-sm-pin-val {
  font-size: var(--text-title-1);
  letter-spacing: 0.25rem;
  color: var(--color-label-primary);
}

.rp-sm-lan-info {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  text-align: center;
}

.rp-sm-footer {
  display: flex;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: var(--space-2);
}

@media (max-width: 600px) {
  .rp-sm-mode-row {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
