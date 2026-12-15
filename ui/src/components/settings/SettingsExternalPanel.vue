<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Activity, Gauge, Play, Save } from 'lucide-vue-next'
import {
  api,
  type DetectedPlayerItem,
  type ExternalRPCPresetItem,
  type NetworkPolicyDTO
} from '../../api/client'
import RpInsetList from '../RpInsetList.vue'
import RpRow from '../RpRow.vue'
import RpSwitch from '../RpSwitch.vue'

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

// 外部下载器 RPC 与播放器配置
const extEndpoint = ref('http://127.0.0.1:16800/jsonrpc')
const extSecret = ref('')
const extHasSecret = ref(false)
const extClearSecret = ref(false)
const extDefaultDir = ref('')
const extPlayerPath = ref('')
const extDetectedPlayers = ref<DetectedPlayerItem[]>([])
const extPresets = ref<ExternalRPCPresetItem[]>([
  { id: 'motrix', label: 'Motrix 默认 (16800)', rpc_endpoint: 'http://127.0.0.1:16800/jsonrpc' },
  { id: 'aria2', label: 'Aria2 默认 (6800)', rpc_endpoint: 'http://127.0.0.1:6800/jsonrpc' }
])
const extOS = ref('windows')
const extBusy = ref(false)

// 传输限速与仅 Wi-Fi 守卫配置
const globalDownKBs = ref(0)
const globalUpKBs = ref(0)
const limitsBusy = ref(false)
const networkPolicy = ref<NetworkPolicyDTO>({
  wifi_only: false,
  network_type: 'unknown',
  metered: false,
  paused_by_network: false,
  blocked: false
})
const networkPolicyBusy = ref(false)
const throttleLimitPresets = [
  { label: '不限速', kbps: 0 },
  { label: '512 KB/s', kbps: 512 },
  { label: '2 MB/s', kbps: 2048 },
  { label: '10 MB/s', kbps: 10240 },
  { label: '50 MB/s', kbps: 51200 }
]

function bytesPerSecToKBs(bps?: number): number {
  if (!bps || bps <= 0) return 0
  return Math.round(bps / 1024)
}

function kbsToBytesPerSec(kbs: number): number {
  if (!Number.isFinite(kbs) || kbs <= 0) return 0
  return Math.round(kbs) * 1024
}

function formatNetworkTypeText(pol: NetworkPolicyDTO): string {
  const labels: Record<string, string> = {
    wifi: 'Wi-Fi',
    cellular: '蜂窝移动网络',
    ethernet: '有线以太网',
    none: '无网络连接',
    unknown: '常规网络'
  }
  const base = labels[pol.network_type] || '常规网络'
  return pol.metered ? `${base}（计费连接）` : base
}

async function loadExternalBridgeSettings() {
  try {
    const res = await api.getExternalSettings()
    extEndpoint.value = res.rpc_endpoint || 'http://127.0.0.1:16800/jsonrpc'
    extHasSecret.value = res.has_rpc_secret
    extDefaultDir.value = res.default_dir || ''
    extPlayerPath.value = res.player_path || ''
    extDetectedPlayers.value = res.detected_players || []
    if (res.presets && res.presets.length > 0) {
      extPresets.value = res.presets
    }
    extOS.value = res.os || 'windows'
  } catch {
    // 保持设置页其余区块正常渲染
  }
}

async function loadThrottleAndNetworkPolicy() {
  try {
    const [limRes, polRes] = await Promise.all([
      api.getXferLimits().catch(() => null),
      api.getNetworkPolicy().catch(() => null)
    ])
    if (limRes && typeof limRes.global_download_bps === 'number') {
      globalDownKBs.value = bytesPerSecToKBs(limRes.global_download_bps)
      globalUpKBs.value = bytesPerSecToKBs(limRes.global_upload_bps)
    }
    if (polRes && typeof polRes.wifi_only === 'boolean') {
      networkPolicy.value = {
        wifi_only: polRes.wifi_only,
        network_type: polRes.network_type || 'unknown',
        metered: Boolean(polRes.metered),
        paused_by_network: Boolean(polRes.paused_by_network),
        blocked: Boolean(polRes.blocked ?? polRes.paused_by_network)
      }
    }
  } catch {
    // 保持设置页其余区块正常渲染
  }
}

async function handleSaveGlobalLimits() {
  if (limitsBusy.value) return
  limitsBusy.value = true
  try {
    const res = await api.setXferLimits({
      global_download_bps: kbsToBytesPerSec(globalDownKBs.value),
      global_upload_bps: kbsToBytesPerSec(globalUpKBs.value)
    })
    globalDownKBs.value = bytesPerSecToKBs(res.global_download_bps)
    globalUpKBs.value = bytesPerSecToKBs(res.global_upload_bps)
    if (res.global_download_bps === 0 && res.global_upload_bps === 0) {
      emit('notify', 'info', '已取消全局限速，恢复全速传输')
    } else {
      emit('notify', 'success', '全局上下行限速已保存并即时热生效')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存全局限速失败')
  } finally {
    limitsBusy.value = false
  }
}

async function applySettingsLimitPreset(kbps: number) {
  globalDownKBs.value = kbps
  globalUpKBs.value = kbps
  await handleSaveGlobalLimits()
}

async function handleToggleWifiOnly(nextVal: boolean) {
  if (networkPolicyBusy.value) return
  networkPolicyBusy.value = true
  try {
    const res = await api.setNetworkPolicy(nextVal)
    networkPolicy.value = {
      wifi_only: res.wifi_only,
      network_type: res.network_type || 'unknown',
      metered: Boolean(res.metered),
      paused_by_network: Boolean(res.paused_by_network),
      blocked: Boolean(res.blocked ?? res.paused_by_network)
    }
    emit(
      'notify',
      res.wifi_only ? (res.paused_by_network ? 'warn' : 'success') : 'info',
      res.wifi_only
        ? res.paused_by_network
          ? '已开启「仅 Wi-Fi」：当前处于计费或蜂窝网络，队列已自动挂起'
          : '已开启「仅 Wi-Fi 自动传输与备份」'
        : '已关闭「仅 Wi-Fi」网络守卫'
    )
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新仅 Wi-Fi 策略失败')
  } finally {
    networkPolicyBusy.value = false
  }
}

async function handleSaveExternalBridge() {
  extBusy.value = true
  try {
    const res = await api.saveExternalSettings({
      rpc_endpoint: extEndpoint.value.trim(),
      rpc_secret: extSecret.value.trim() || undefined,
      clear_rpc_secret: extClearSecret.value,
      default_dir: extDefaultDir.value.trim(),
      player_path: extPlayerPath.value.trim()
    })
    extEndpoint.value = res.rpc_endpoint
    extHasSecret.value = res.has_rpc_secret
    extSecret.value = ''
    extClearSecret.value = false
    extDefaultDir.value = res.default_dir
    extPlayerPath.value = res.player_path
    extDetectedPlayers.value = res.detected_players || []
    emit('notify', 'success', '外部下载器与播放器配置已保存（密钥已加密入保险箱）')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存外部联动配置失败')
  } finally {
    extBusy.value = false
  }
}

async function handleTestExternalRPC() {
  extBusy.value = true
  try {
    const res = await api.testExternalRPC({
      rpc_endpoint: extEndpoint.value.trim(),
      rpc_secret: extSecret.value.trim() || undefined
    })
    emit('notify', 'success', `RPC 握手成功 (${res.endpoint}) · 内核版本 ${res.version || '未知'}`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : 'RPC 连通性测试失败')
  } finally {
    extBusy.value = false
  }
}

onMounted(() => {
  void Promise.all([loadExternalBridgeSettings(), loadThrottleAndNetworkPolicy()])
})
</script>

<template>
  <RpInsetList
    title="传输限速与仅 Wi-Fi 网络守卫"
    footer="全局令牌桶限速无需重启即可热生效（0 表示不限速）；在移动端或热点环境下开启「仅 Wi-Fi」可自动保护流量。"
  >
    <RpRow
      title="仅 Wi-Fi 自动传输与备份"
      :subtitle="
        networkPolicy.paused_by_network
          ? `已触发网络保护并挂起队列 · 当前网络：${formatNetworkTypeText(networkPolicy)}`
          : `当前网络：${formatNetworkTypeText(networkPolicy)} · 开启后切至蜂窝或计费网络将自动挂起队列`
      "
      :status-dot="
        networkPolicy.paused_by_network ? 'degraded' : networkPolicy.wifi_only ? 'ok' : 'idle'
      "
    >
      <template #icon>
        <Gauge :size="18" :stroke-width="1.6" />
      </template>
      <template #trailing>
        <RpSwitch
          :model-value="networkPolicy.wifi_only"
          :disabled="networkPolicyBusy"
          label="仅 Wi-Fi 自动传输与备份"
          @update:model-value="handleToggleWifiOnly"
        />
      </template>
    </RpRow>

    <div class="rp-pair-panel">
      <div class="rp-ext-presets">
        <span class="rp-label">全局上下行限速预设</span>
        <div class="rp-ext-presets__chips">
          <button
            v-for="p in throttleLimitPresets"
            :key="p.kbps"
            type="button"
            class="rp-chip-btn rp-tabular"
            :class="{
              'rp-chip-btn--active':
                globalDownKBs === p.kbps && globalUpKBs === p.kbps
            }"
            :disabled="limitsBusy"
            @click="applySettingsLimitPreset(p.kbps)"
          >
            {{ p.label }}
          </button>
        </div>
      </div>

      <div class="rp-pair-panel__row">
        <div class="rp-pair-panel__field">
          <label class="rp-label" for="set-global-down-kb">全局下载限速 (KB/s，0 不限速)</label>
          <input
            id="set-global-down-kb"
            v-model.number="globalDownKBs"
            type="number"
            min="0"
            step="64"
            class="rp-input rp-input--mono rp-tabular"
            :disabled="limitsBusy"
          />
        </div>
        <div class="rp-pair-panel__field">
          <label class="rp-label" for="set-global-up-kb">全局上传限速 (KB/s，0 不限速)</label>
          <input
            id="set-global-up-kb"
            v-model.number="globalUpKBs"
            type="number"
            min="0"
            step="64"
            class="rp-input rp-input--mono rp-tabular"
            :disabled="limitsBusy"
          />
        </div>
      </div>

      <div class="rp-pair-panel__actions">
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="limitsBusy"
          @click="applySettingsLimitPreset(0)"
        >
          <span>恢复不限速</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="limitsBusy"
          @click="handleSaveGlobalLimits"
        >
          <Save :size="15" :stroke-width="1.5" />
          <span>保存限速配置</span>
        </button>
      </div>
    </div>
  </RpInsetList>

  <RpInsetList
    title="外部下载器 RPC 与桌面播放器联动"
    footer="推送任务均经本机 127.0.0.1 6 小时签名中继流投递，由 RockPan 内核统一代持鉴权与限流退避，避免直链 403；RPC 密钥由保险箱加密存储。"
  >
    <div class="rp-pair-panel">
      <div class="rp-ext-presets">
        <span class="rp-label">快捷端口预设</span>
        <div class="rp-ext-presets__chips">
          <button
            v-for="p in extPresets"
            :key="p.id"
            type="button"
            class="rp-chip-btn"
            :class="{ 'rp-chip-btn--active': extEndpoint.trim() === p.rpc_endpoint }"
            @click="extEndpoint = p.rpc_endpoint"
          >
            {{ p.label }}
          </button>
        </div>
      </div>

      <div class="rp-pair-panel__row">
        <div class="rp-pair-panel__field">
          <label class="rp-label" for="ext-rpc-url">Aria2 / Motrix JSON-RPC 地址</label>
          <input
            id="ext-rpc-url"
            v-model="extEndpoint"
            class="rp-input rp-input--mono"
            placeholder="http://127.0.0.1:16800/jsonrpc"
          />
        </div>
        <div class="rp-pair-panel__field">
          <label class="rp-label" for="ext-rpc-secret">
            RPC 密钥 (Token)
            <span v-if="extHasSecret && !extClearSecret" class="rp-secret-badge">
              已加密保存
            </span>
          </label>
          <div class="rp-ext-secret-row">
            <input
              id="ext-rpc-secret"
              v-model="extSecret"
              type="password"
              class="rp-input rp-input--mono"
              :placeholder="extHasSecret ? '已加密留存（留空沿用原密钥，输入则覆盖）' : '可选，未设密钥请留空'"
              @input="extClearSecret = false"
            />
            <button
              v-if="extHasSecret"
              type="button"
              class="rp-btn rp-btn--ghost"
              :disabled="extBusy"
              @click="extClearSecret = !extClearSecret"
            >
              {{ extClearSecret ? '撤销清空' : '清空密钥' }}
            </button>
          </div>
        </div>
      </div>

      <div class="rp-pair-panel__row">
        <div class="rp-pair-panel__field">
          <label class="rp-label" for="ext-default-dir">外部下载器默认保存目录（可选）</label>
          <input
            id="ext-default-dir"
            v-model="extDefaultDir"
            class="rp-input rp-input--mono"
            placeholder="留空则使用 Motrix / Aria2 自身默认下载目录"
          />
        </div>
        <div v-if="extOS !== 'android'" class="rp-pair-panel__field">
          <label class="rp-label" for="ext-player-path">首选桌面播放器路径（可选）</label>
          <input
            id="ext-player-path"
            v-model="extPlayerPath"
            class="rp-input rp-input--mono"
            placeholder="留空自动探测本机 PotPlayer / VLC / MPV"
          />
        </div>
      </div>

      <div v-if="extOS !== 'android' && extDetectedPlayers.length > 0" class="rp-ext-presets">
        <span class="rp-label">已探测到的本机播放器（点击填入）</span>
        <div class="rp-ext-presets__chips">
          <button
            v-for="pl in extDetectedPlayers"
            :key="pl.path"
            type="button"
            class="rp-chip-btn"
            :class="{ 'rp-chip-btn--active': extPlayerPath.trim() === pl.path }"
            @click="extPlayerPath = pl.path"
          >
            <Play :size="13" :stroke-width="1.6" />
            <span>{{ pl.name }}</span>
          </button>
        </div>
      </div>

      <div class="rp-pair-panel__actions">
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="extBusy"
          @click="handleTestExternalRPC"
        >
          <Activity :size="15" :stroke-width="1.5" />
          <span>测试 RPC 连通性</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="extBusy"
          @click="handleSaveExternalBridge"
        >
          <Save :size="15" :stroke-width="1.5" />
          <span>保存外部联动配置</span>
        </button>
      </div>
    </div>
  </RpInsetList>
</template>

<style scoped>
.rp-pair-panel {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-pair-panel__row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(14rem, 1fr));
  gap: var(--space-3);
}

.rp-pair-panel__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-pair-panel__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-input--mono {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.rp-ext-presets {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-ext-presets__chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-chip-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2.75rem;
  padding: 0 var(--space-3);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 500;
  cursor: pointer;
}

.rp-chip-btn--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-weight: 600;
}

.rp-secret-badge {
  margin-left: var(--space-2);
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-ext-secret-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-ext-secret-row .rp-input {
  flex: 1;
}
</style>
