<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  Cast,
  Download,
  Film,
  ListMusic,
  Loader2,
  Pause,
  Play,
  RefreshCw,
  ShieldCheck,
  Square,
  Tv
} from 'lucide-vue-next'
import { requestJSON, type DriveFileEntryDTO } from '../api/client'
import { p5Api, type DlnaDeviceDTO } from '../api/p5'
import RpSheet from './RpSheet.vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    driveId: string
    entry: DriveFileEntryDTO | null
    currentDir: string
    mediaEntries?: DriveFileEntryDTO[]
  }>(),
  {
    mediaEntries: () => []
  }
)

const emit = defineEmits<{
  close: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const devices = ref<DlnaDeviceDTO[]>([])
const scanning = ref(false)
const scanError = ref('')
const selectedControlUrl = ref('')

const chosenEntryPath = ref('')
const casting = ref(false)
const controlling = ref(false)
const castError = ref('')

const activeControlUrl = ref('')
const castedStreamUrl = ref('')
const castedSubtitleUrl = ref('')
const playbackState = ref<'idle' | 'playing' | 'paused' | 'stopped'>('idle')
const positionSec = ref(0)
const durationSec = ref(0)
const seekDraftSec = ref(0)
const isSeeking = ref(false)

const m3uMode = ref<'loopback' | 'lan'>('loopback')
const exportingM3u = ref(false)

let posTimer: number | null = null

const normalizedDir = computed(() => {
  const raw = (props.currentDir || '/').trim()
  if (!raw || raw === '/') return '/'
  return raw.startsWith('/') ? raw : `/${raw}`
})

const selectableMediaEntries = computed<DriveFileEntryDTO[]>(() => {
  const list = props.mediaEntries ? [...props.mediaEntries] : []
  if (props.entry && !props.entry.is_dir) {
    const exists = list.some((e) => e.path === props.entry?.path)
    if (!exists) {
      list.unshift(props.entry)
    }
  }
  return list
})

const targetMediaEntry = computed<DriveFileEntryDTO | null>(() => {
  if (chosenEntryPath.value) {
    const found = selectableMediaEntries.value.find((e) => e.path === chosenEntryPath.value)
    if (found) return found
  }
  if (props.entry && !props.entry.is_dir) return props.entry
  return selectableMediaEntries.value[0] ?? null
})

const selectedDevice = computed<DlnaDeviceDTO | null>(() => {
  if (!selectedControlUrl.value) return null
  return devices.value.find((d) => d.control_url === selectedControlUrl.value) ?? null
})

const effectiveControlUrl = computed(() => activeControlUrl.value || selectedControlUrl.value)

function stopPositionPolling() {
  if (posTimer !== null) {
    window.clearInterval(posTimer)
    posTimer = null
  }
}

function startPositionPolling() {
  stopPositionPolling()
  posTimer = window.setInterval(() => {
    if (props.open && playbackState.value === 'playing' && activeControlUrl.value) {
      void syncDevicePosition(true)
    }
  }, 5000)
}

function formatSecClock(sec: number): string {
  const safe = Math.max(0, Math.floor(sec))
  const h = Math.floor(safe / 3600)
  const m = Math.floor((safe % 3600) / 60)
  const s = safe % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${pad(h)}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`
}

async function scanDevices() {
  if (!props.open) return
  scanning.value = true
  scanError.value = ''
  try {
    const res = await p5Api.listDlnaDevices()
    const list = Array.isArray(res.devices) ? res.devices : []
    devices.value = list
    if (list.length > 0 && !list.some((d) => d.control_url === selectedControlUrl.value)) {
      selectedControlUrl.value = list[0].control_url
    }
  } catch (err) {
    scanError.value = err instanceof Error ? err.message : '扫描局域网 DLNA 设备失败'
  } finally {
    scanning.value = false
  }
}

async function handleCast() {
  const dev = selectedDevice.value
  const media = targetMediaEntry.value
  if (!props.driveId || !dev || !media || casting.value) return

  casting.value = true
  castError.value = ''
  try {
    const res = (await p5Api.castToDlna({
      control_url: dev.control_url,
      drive_id: props.driveId,
      path: media.path
    })) as { ok: boolean; stream_url: string; subtitle_url?: string }

    activeControlUrl.value = dev.control_url
    castedStreamUrl.value = res.stream_url || ''
    castedSubtitleUrl.value = res.subtitle_url || ''
    playbackState.value = 'playing'
    positionSec.value = 0
    seekDraftSec.value = 0
    durationSec.value = 0
    startPositionPolling()
    void syncDevicePosition(true)
    emit('notify', 'success', `已将「${media.name}」投屏到 ${dev.friendly_name}`)
  } catch (err) {
    castError.value = err instanceof Error ? err.message : '投屏启动失败，请确认电视与本机处于同一局域网'
  } finally {
    casting.value = false
  }
}

async function syncDevicePosition(silent = false) {
  const ctl = effectiveControlUrl.value
  if (!ctl) return
  try {
    const res = await requestJSON<{ ok: boolean; duration_sec?: number; position_sec?: number }>(
      '/api/dlna/control',
      {
        method: 'POST',
        body: JSON.stringify({
          control_url: ctl,
          action: 'position'
        })
      }
    )
    if (typeof res.duration_sec === 'number' && res.duration_sec >= 0) {
      durationSec.value = res.duration_sec
    }
    if (typeof res.position_sec === 'number' && res.position_sec >= 0 && !isSeeking.value) {
      positionSec.value = res.position_sec
      seekDraftSec.value = res.position_sec
    }
  } catch (err) {
    if (!silent) {
      castError.value = err instanceof Error ? err.message : '读取电视播放进度失败'
    }
  }
}

async function sendControl(action: 'play' | 'pause' | 'stop' | 'seek', sec?: number) {
  const ctl = effectiveControlUrl.value
  if (!ctl || controlling.value) return
  controlling.value = true
  castError.value = ''
  try {
    await p5Api.controlDlna({
      control_url: ctl,
      action,
      position_sec: sec
    })
    if (action === 'play') {
      playbackState.value = 'playing'
      startPositionPolling()
    } else if (action === 'pause') {
      playbackState.value = 'paused'
    } else if (action === 'stop') {
      playbackState.value = 'stopped'
      castedStreamUrl.value = ''
      castedSubtitleUrl.value = ''
      activeControlUrl.value = ''
      positionSec.value = 0
      seekDraftSec.value = 0
      stopPositionPolling()
      emit('notify', 'info', '已停止电视投屏并撤销当前 HMAC 中继会话')
    } else if (action === 'seek' && typeof sec === 'number') {
      positionSec.value = sec
      seekDraftSec.value = sec
    }
  } catch (err) {
    castError.value = err instanceof Error ? err.message : '发送遥控指令失败'
  } finally {
    controlling.value = false
  }
}

function handleSeekInput(ev: Event) {
  const val = Number((ev.target as HTMLInputElement).value)
  isSeeking.value = true
  seekDraftSec.value = Number.isFinite(val) ? val : 0
}

function handleSeekCommit() {
  const target = Math.max(0, Math.round(seekDraftSec.value))
  isSeeking.value = false
  void sendControl('seek', target)
}

async function handleExportM3u() {
  if (!props.driveId || exportingM3u.value) return
  exportingM3u.value = true
  castError.value = ''
  try {
    const q = new URLSearchParams({
      dir: normalizedDir.value,
      mode: m3uMode.value
    })
    const url = `/api/drives/${encodeURIComponent(props.driveId)}/playlist.m3u?${q.toString()}`
    const resp = await fetch(url, {
      method: 'GET',
      credentials: 'same-origin',
      headers: {
        'X-RockPan-Client': 'webview'
      }
    })
    if (!resp.ok) {
      const payload = await resp.json().catch(() => ({}))
      const msg = typeof payload?.error === 'string' ? payload.error : `导出 .m3u 失败 (${resp.status})`
      throw new Error(msg)
    }
    const blob = await resp.blob()
    const blobUrl = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = blobUrl
    link.download = 'playlist.m3u'
    document.body.appendChild(link)
    link.click()
    link.remove()
    window.setTimeout(() => URL.revokeObjectURL(blobUrl), 1500)
    emit(
      'notify',
      'success',
      `已按自然序导出「${normalizedDir.value}」的 .m3u 聚合播单（${m3uMode.value === 'lan' ? '局域网私网中继' : '本机回环'}模式）`
    )
  } catch (err) {
    castError.value = err instanceof Error ? err.message : '导出 .m3u 聚合播单失败'
  } finally {
    exportingM3u.value = false
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (!isOpen) {
      stopPositionPolling()
      return
    }
    scanError.value = ''
    castError.value = ''
    if (props.entry && !props.entry.is_dir) {
      chosenEntryPath.value = props.entry.path
    } else if (selectableMediaEntries.value.length > 0) {
      chosenEntryPath.value = selectableMediaEntries.value[0].path
    } else {
      chosenEntryPath.value = ''
    }
    void scanDevices()
  },
  { immediate: true }
)

onBeforeUnmount(() => {
  stopPositionPolling()
})
</script>

<template>
  <RpSheet :open="open" title="局域网投屏与 .m3u 播单导出" @close="emit('close')">
    <div class="rp-dlna">
      <!-- 1. 媒体目标选择 -->
      <section class="rp-dlna__card" aria-label="投屏媒体选择">
        <div class="rp-dlna__card-head">
          <div class="rp-dlna__head-title">
            <Film :size="15" :stroke-width="1.7" />
            <span>待投屏媒体</span>
          </div>
          <span class="rp-dlna__dir-pill" :title="normalizedDir">目录：{{ normalizedDir }}</span>
        </div>

        <div v-if="selectableMediaEntries.length > 0" class="rp-dlna__field">
          <label for="dlna-media-select" class="rp-label">选择当前目录音视频文件</label>
          <select
            id="dlna-media-select"
            v-model="chosenEntryPath"
            class="rp-select"
            aria-label="选择要投屏的媒体文件"
          >
            <option v-for="item in selectableMediaEntries" :key="item.path" :value="item.path">
              {{ item.name }}
            </option>
          </select>
          <p class="rp-hint">同目录同名 .vtt / .srt 外挂字幕将在投屏时自动转码为 WebVTT 并推送给电视。</p>
        </div>

        <p v-else class="rp-hint">
          当前目录未检测到可直接投屏的音视频文件；你仍可扫描局域网渲染设备或导出当前目录的 .m3u 播单。
        </p>
      </section>

      <!-- 2. 局域网 DLNA 设备发现 -->
      <section class="rp-dlna__card" aria-label="局域网 DLNA 设备发现">
        <div class="rp-dlna__card-head">
          <div class="rp-dlna__head-title">
            <Tv :size="15" :stroke-width="1.7" />
            <span>局域网渲染设备（SSDP）</span>
          </div>
          <button
            type="button"
            class="rp-btn rp-btn--subtle rp-btn--sm"
            :disabled="scanning"
            @click="scanDevices"
          >
            <RefreshCw :size="13" :stroke-width="1.7" :class="{ 'rp-dlna__spin': scanning }" />
            <span>{{ scanning ? '扫描中…' : '重新扫描' }}</span>
          </button>
        </div>

        <div v-if="scanError" class="rp-dlna__alert rp-dlna__alert--err" role="alert">
          {{ scanError }}
        </div>

        <div v-if="scanning && devices.length === 0" class="rp-dlna__empty">
          <Loader2 :size="20" :stroke-width="1.7" class="rp-dlna__spin" />
          <span>正在通过 UDP 239.255.255.250:1900 搜索电视 / 投影仪…</span>
        </div>

        <div v-else-if="devices.length === 0" class="rp-dlna__empty">
          <span>未发现支持 AVTransport 的局域网设备。请确认电视与本机在同一私网内且已开启无线投屏 / DLNA 接收。</span>
        </div>

        <div v-else class="rp-dlna__dev-list" role="radiogroup" aria-label="可用局域网 DLNA 渲染器">
          <button
            v-for="dev in devices"
            :key="dev.udn || dev.control_url"
            type="button"
            role="radio"
            class="rp-dlna__dev-item"
            :class="{ 'rp-dlna__dev-item--active': selectedControlUrl === dev.control_url }"
            :aria-checked="selectedControlUrl === dev.control_url"
            @click="selectedControlUrl = dev.control_url"
          >
            <div class="rp-dlna__dev-main">
              <span class="rp-dlna__dev-name">{{ dev.friendly_name }}</span>
              <span class="rp-dlna__dev-ip rp-tabular">{{ dev.host_ip }}</span>
            </div>
            <span class="rp-dlna__dev-udn">{{ dev.control_url }}</span>
          </button>
        </div>

        <div class="rp-dlna__cast-row">
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="!selectedDevice || !targetMediaEntry || casting"
            @click="handleCast"
          >
            <Cast :size="15" :stroke-width="1.7" />
            <span>{{ casting ? '正在发起投屏…' : '投屏到选中设备' }}</span>
          </button>
        </div>
      </section>

      <!-- 3. 遥控面板与进度条 -->
      <section
        v-if="effectiveControlUrl"
        class="rp-dlna__card"
        aria-label="DLNA 遥控与进度控制"
      >
        <div class="rp-dlna__card-head">
          <div class="rp-dlna__head-title">
            <Play :size="15" :stroke-width="1.7" />
            <span>远程播放控制</span>
          </div>
          <span
            class="rp-badge"
            :class="playbackState === 'playing' ? 'rp-badge--ok' : 'rp-badge--neutral'"
          >
            {{
              playbackState === 'playing'
                ? '正在投屏'
                : playbackState === 'paused'
                  ? '已暂停'
                  : playbackState === 'stopped'
                    ? '已停止'
                    : '就绪'
            }}
          </span>
        </div>

        <div class="rp-dlna__ctrl-row">
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            :disabled="controlling"
            @click="sendControl('play')"
          >
            <Play :size="14" :stroke-width="1.7" />
            <span>播放</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--subtle rp-btn--sm"
            :disabled="controlling"
            @click="sendControl('pause')"
          >
            <Pause :size="14" :stroke-width="1.7" />
            <span>暂停</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-text rp-btn--sm"
            :disabled="controlling"
            @click="sendControl('stop')"
          >
            <Square :size="14" :stroke-width="1.7" />
            <span>停止投屏</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--ghost rp-btn--sm"
            :disabled="controlling"
            @click="syncDevicePosition(false)"
          >
            <RefreshCw :size="13" :stroke-width="1.7" />
            <span>同步进度</span>
          </button>
        </div>

        <div class="rp-dlna__seek-box">
          <div class="rp-dlna__seek-meta rp-tabular">
            <label for="dlna-seek-range">播放进度拖动</label>
            <span>{{ formatSecClock(seekDraftSec) }} / {{ formatSecClock(durationSec) }}</span>
          </div>
          <input
            id="dlna-seek-range"
            type="range"
            min="0"
            :max="Math.max(durationSec, 3600)"
            :value="seekDraftSec"
            class="rp-dlna__range"
            aria-label="拖动调整电视播放进度"
            @input="handleSeekInput"
            @change="handleSeekCommit"
          />
        </div>
      </section>

      <!-- 4. HMAC 本地单接口中继与安全说明 -->
      <section class="rp-dlna__security" aria-label="HMAC 中继状态与安全边界">
        <div class="rp-dlna__sec-head">
          <ShieldCheck :size="15" :stroke-width="1.7" />
          <span>单私网接口 HMAC 签名中继（6 小时短时有效）</span>
        </div>
        <p class="rp-dlna__sec-text">
          仅向 RFC1918 私网或 Tailscale（100.64.0.0/10）渲染器转发控制指令，严格阻断公网、云元数据与回环管理端口 SSRF；原始网盘 Cookie 与凭据永不发往电视。
        </p>
        <div v-if="castedStreamUrl" class="rp-dlna__relay-info">
          <div class="rp-dlna__relay-line">
            <span class="rp-badge rp-badge--ok">中继活跃</span>
            <code class="rp-dlna__mono">{{ castedStreamUrl }}</code>
          </div>
          <div v-if="castedSubtitleUrl" class="rp-dlna__relay-line">
            <span class="rp-badge rp-badge--neutral">WebVTT 字幕</span>
            <code class="rp-dlna__mono">{{ castedSubtitleUrl }}</code>
          </div>
        </div>
      </section>

      <!-- 5. 自然序 .m3u 聚合播单导出 -->
      <section class="rp-dlna__card" aria-label="导出自然序 .m3u 聚合播单">
        <div class="rp-dlna__card-head">
          <div class="rp-dlna__head-title">
            <ListMusic :size="15" :stroke-width="1.7" />
            <span>导出自然序 .m3u 聚合播单</span>
          </div>
        </div>
        <p class="rp-hint">
          自动筛选当前目录「{{ normalizedDir }}」内全部音视频并按剧集自然序（如 EP2 先于 EP10）输出 HMAC 签名流列表。
        </p>

        <div class="rp-dlna__m3u-row">
          <div class="rp-dlna__m3u-mode">
            <label for="dlna-m3u-mode" class="rp-label">流地址模式</label>
            <select
              id="dlna-m3u-mode"
              v-model="m3uMode"
              class="rp-select"
              aria-label="选择 .m3u 播单流地址模式"
            >
              <option value="loopback">本机播放器模式（127.0.0.1 回环签名流）</option>
              <option value="lan">局域网播放器模式（单私网 IP HMAC 中继）</option>
            </select>
          </div>

          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-dlna__m3u-btn"
            :disabled="!driveId || exportingM3u"
            @click="handleExportM3u"
          >
            <Download :size="15" :stroke-width="1.7" />
            <span>{{ exportingM3u ? '正在生成…' : '导出 .m3u 聚合播单' }}</span>
          </button>
        </div>
      </section>

      <div v-if="castError" class="rp-dlna__alert rp-dlna__alert--err" role="alert">
        {{ castError }}
      </div>
    </div>

    <template #footer>
      <button type="button" class="rp-btn rp-btn--subtle" @click="emit('close')">关闭</button>
    </template>
  </RpSheet>
</template>

<style scoped>
.rp-dlna {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-dlna__card {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-dlna__card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  flex-wrap: wrap;
}

.rp-dlna__head-title {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-dlna__dir-pill {
  max-width: 14rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  color: var(--color-label-secondary);
  font-family: var(--font-mono);
  font-size: var(--text-caption);
}

.rp-dlna__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-dlna__empty {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
}

.rp-dlna__dev-list {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  max-height: 11rem;
  overflow-y: auto;
}

.rp-dlna__dev-item {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
  width: 100%;
  padding: var(--space-2) var(--space-3);
  text-align: left;
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  cursor: pointer;
}

.rp-dlna__dev-item:hover {
  background-color: var(--color-bg-hover);
  border-color: var(--color-separator-strong);
}

.rp-dlna__dev-item--active {
  background-color: var(--color-bg-active);
  border-color: var(--color-accent);
}

.rp-dlna__dev-main {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-dlna__dev-name {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-dlna__dev-ip {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  color: var(--color-accent-text);
}

.rp-dlna__dev-udn {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-dlna__cast-row {
  display: flex;
  justify-content: flex-end;
  padding-top: var(--space-1);
}

.rp-dlna__ctrl-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-dlna__seek-box {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding-top: var(--space-1);
}

.rp-dlna__seek-meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-dlna__range {
  width: 100%;
  accent-color: var(--color-accent);
  cursor: pointer;
}

.rp-dlna__security {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-subtle);
}

.rp-dlna__sec-head {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-green-text);
}

.rp-dlna__sec-text {
  margin: 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-dlna__relay-info {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-dlna__relay-line {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-dlna__mono {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
}

.rp-dlna__m3u-row {
  display: flex;
  align-items: flex-end;
  gap: var(--space-2);
  flex-wrap: wrap;
}

.rp-dlna__m3u-mode {
  flex: 1;
  min-width: 12rem;
}

.rp-dlna__m3u-btn {
  flex-shrink: 0;
}

.rp-dlna__alert {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  font-size: var(--text-footnote);
}

.rp-dlna__alert--err {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-dlna__spin {
  animation: rp-dlna-spin 1s linear infinite;
}

@keyframes rp-dlna-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 767px) {
  .rp-dlna__m3u-row {
    flex-direction: column;
    align-items: stretch;
  }

  .rp-dlna__cast-row .rp-btn {
    width: 100%;
  }
}
</style>
