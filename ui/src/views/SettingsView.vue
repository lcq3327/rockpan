<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Activity, Copy, Link2, Play, QrCode, Save, Trash2 } from 'lucide-vue-next'
import {
  api,
  type DetectedPlayerItem,
  type ExternalRPCPresetItem,
  type PairedPeerItem,
  type PairQRCreateResponse
} from '../api/client'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSheet from '../components/RpSheet.vue'

export type ThemeMode = 'system' | 'light' | 'dark'

defineProps<{
  theme: ThemeMode
  gatewayAddr: string
}>()

const emit = defineEmits<{
  'update:theme': [mode: ThemeMode]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const lanCandidates = ref<string[]>([])
const selectedTargetURL = ref('')
const pairLabel = ref('我的电脑 RockPan')
const pairResult = ref<PairQRCreateResponse | null>(null)
const showPairQRSheet = ref(false)
const pairInputText = ref('')
const pairedPeers = ref<PairedPeerItem[]>([])
const busy = ref(false)

// 外部下载器 RPC 与桌面播放器联动配置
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

async function loadPairingState() {
  try {
    const [candRes, peerRes] = await Promise.all([
      api.getLANCandidates(),
      api.listPairedPeers()
    ])
    lanCandidates.value = candRes.candidates
    if (!selectedTargetURL.value && candRes.candidates.length > 0) {
      selectedTargetURL.value = candRes.candidates[0]
    }
    pairedPeers.value = peerRes.peers
  } catch {
    // 保持设置页其他项正常渲染
  }
}

async function handleGeneratePairQR() {
  busy.value = true
  try {
    const res = await api.createPairQR({
      target_url: selectedTargetURL.value.trim(),
      label: pairLabel.value.trim() || '我的电脑 RockPan',
      ttl_minutes: 15
    })
    pairResult.value = res
    showPairQRSheet.value = true
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '生成局域网配对二维码失败')
  } finally {
    busy.value = false
  }
}

async function handleCopyPairURI() {
  if (!pairResult.value?.pair_uri) return
  try {
    await navigator.clipboard.writeText(pairResult.value.pair_uri)
    emit('notify', 'success', '已复制可信局域网配对码（15 分钟内有效）')
  } catch {
    emit('notify', 'warn', '剪贴板不可用，请直接用手机扫描二维码')
  }
}

async function handleImportPair() {
  if (!pairInputText.value.trim()) {
    emit('notify', 'warn', '请先粘贴 rockpan://pair?... 配对码')
    return
  }
  busy.value = true
  try {
    const res = await api.importPairQR(pairInputText.value.trim())
    pairInputText.value = ''
    emit('notify', 'success', `已加密配对至「${res.peer.label}」(${res.peer.dav_url})`)
    await loadPairingState()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导入局域网配对码失败')
  } finally {
    busy.value = false
  }
}

async function handleRemovePeer(peer: PairedPeerItem) {
  busy.value = true
  try {
    await api.deletePairedPeer(peer.id)
    emit('notify', 'info', `已移除配对节点「${peer.label}」`)
    await loadPairingState()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '移除配对节点失败')
  } finally {
    busy.value = false
  }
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
    emit('notify', 'success', '外部下载器 RPC 与播放器配置已保存（密钥已加密入保险箱）')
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
    emit('notify', 'success', `RPC 握手成功 (${res.endpoint}) · Aria2 核心版本 ${res.version || '未知'}`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : 'RPC 连通性测试失败')
  } finally {
    extBusy.value = false
  }
}

onMounted(async () => {
  await Promise.all([loadPairingState(), loadExternalBridgeSettings()])
  // 支持 Android 系统相机扫码唤起 rockpan://pair 深链后经 URL Hash/Query 自动带入
  const params = new URLSearchParams(window.location.search)
  const incomingPair = params.get('pair_uri')
  if (incomingPair) {
    pairInputText.value = incomingPair
    await handleImportPair()
  }
})
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">偏好设置与安全</h1>
        <p class="rp-view__subtitle">外观主题、跨端局域网扫码配对、本机隔离策略与开源许可说明</p>
      </div>
    </header>

    <RpInsetList title="外观显示">
      <RpRow title="界面主题模式" subtitle="遵循 Apple HIG 浅色与暗色语义色阶，200ms 平滑过渡">
        <template #trailing>
          <select
            class="rp-select rp-theme-select"
            aria-label="选择界面主题模式"
            :value="theme"
            @change="emit('update:theme', ($event.target as HTMLSelectElement).value as ThemeMode)"
          >
            <option value="system">跟随系统 (自动)</option>
            <option value="light">始终浅色</option>
            <option value="dark">始终暗色</option>
          </select>
        </template>
      </RpRow>
    </RpInsetList>

    <!-- D-016：本机网关 HMAC 免密流 → 外部下载器 RPC 与桌面播放器联动 -->
    <RpInsetList
      title="外部下载器与播放器联动 (D-016)"
      footer="推送任务均通过本机 127.0.0.1 6 小时 HMAC 免密中继流投递，由 RockPan 内核代持 Cookie/UA 与限流退避，彻底避免直链 403；RPC 密钥由 Vault 加密存储。"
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
                已由 Vault 加密保存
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

    <!-- 设计方案 §11.5：手机连电脑 Core 的可信局域网二维码配对 -->
    <RpInsetList
      title="跨端协同：手机扫码连接电脑核心（仅限可信局域网）"
      footer="安全提示：局域网 WebDAV 采用 HTTP + BasicAuth 传输，仅允许私网 IP 或 Tailscale (100.64/10) 内网地址；公网明文 HTTP 会被内核直接拦截。"
    >
      <div class="rp-pair-panel">
        <div class="rp-pair-panel__row">
          <div class="rp-pair-panel__field">
            <label class="rp-label" for="pair-url-in">本机可信局域网地址</label>
            <input
              id="pair-url-in"
              v-model="selectedTargetURL"
              list="lan-url-candidates"
              class="rp-input rp-input--mono"
              placeholder="http://192.168.1.x:8730/"
            />
            <datalist id="lan-url-candidates">
              <option v-for="u in lanCandidates" :key="u" :value="u" />
            </datalist>
          </div>
          <div class="rp-pair-panel__field">
            <label class="rp-label" for="pair-lbl-in">设备备注名称</label>
            <input
              id="pair-lbl-in"
              v-model="pairLabel"
              class="rp-input"
              placeholder="例如：书房台式机"
            />
          </div>
        </div>
        <div class="rp-pair-panel__actions">
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="busy"
            @click="handleGeneratePairQR"
          >
            <QrCode :size="16" :stroke-width="1.5" />
            <span>生成手机扫码配对二维码</span>
          </button>
        </div>

        <div class="rp-pair-panel__divider" />

        <div class="rp-pair-panel__import">
          <label class="rp-label" for="pair-import-in">
            在手机端导入电脑配对码（支持扫码唤起或粘贴 rockpan://pair?...）
          </label>
          <div class="rp-pair-panel__import-row">
            <input
              id="pair-import-in"
              v-model="pairInputText"
              class="rp-input rp-input--mono"
              placeholder="粘贴 rockpan://pair?v=1&..."
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary"
              :disabled="busy"
              @click="handleImportPair"
            >
              <Link2 :size="16" :stroke-width="1.5" />
              <span>验证并导入</span>
            </button>
          </div>
        </div>
      </div>

      <RpRow
        v-for="peer in pairedPeers"
        :key="peer.id"
        :title="peer.label"
        :subtitle="`${peer.dav_url} · 账号 ${peer.user} · 凭据已由 Vault 加密保护`"
        status-dot="ok"
      >
        <template #trailing>
          <button
            type="button"
            class="rp-btn rp-btn--danger-text"
            :aria-label="`移除配对设备 ${peer.label}`"
            @click="handleRemovePeer(peer)"
          >
            <Trash2 :size="15" :stroke-width="1.5" />
            <span>移除</span>
          </button>
        </template>
      </RpRow>
    </RpInsetList>

    <RpInsetList title="安全与隐私红线（已锁定启用）">
      <RpRow
        title="三层凭据加密保险箱"
        subtitle="Argon2id + 平台硬件密钥（DPAPI / Android Keystore / 0600 Keyfile）+ AES-256-GCM(AAD)，零明文落盘"
        status-dot="ok"
      />
      <RpRow
        title="第三方在线令牌服务硬拦截 (D-010)"
        subtitle="传输层默认阻断 api.oplist.org 与明文 api.extscreen.com；百度网盘硬锁官方开放平台接口"
        status-dot="ok"
      />
      <RpRow
        title="本机回环鉴权隔离 (D-013)"
        :subtitle="`WebDAV 网关 (${gatewayAddr}) 与 UI 桥接层均绑定 127.0.0.1 并校验 Host/Origin 与随机会话凭据`"
        status-dot="ok"
      />
    </RpInsetList>

    <RpInsetList title="关于与开源合规">
      <RpRow
        title="RockPan 统一网盘挂载客户端 (Windows / Linux / Android)"
        subtitle="许可证：GNU AGPL-3.0 · 驱动层基于 OpenList v4.2.10 公开 fork（增量 2 处 Hook + Facade）"
      />
    </RpInsetList>

    <RpSheet
      :open="showPairQRSheet"
      title="使用手机 RockPan 扫描配对"
      @close="showPairQRSheet = false"
    >
      <div v-if="pairResult" class="rp-qr-modal">
        <img
          :src="pairResult.qr_data_url"
          alt="可信局域网配对二维码"
          class="rp-qr-modal__img"
        />
        <p class="rp-qr-modal__url">{{ pairResult.dav_url }}</p>
        <p class="rp-qr-modal__warn">{{ pairResult.lan_notice }}</p>
        <button type="button" class="rp-btn rp-btn--secondary" @click="handleCopyPairURI">
          <Copy :size="15" :stroke-width="1.5" />
          <span>复制配对链接（15 分钟有效）</span>
        </button>
      </div>
    </RpSheet>
  </div>
</template>

<style scoped>
.rp-view__header {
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

.rp-theme-select {
  width: 11rem;
}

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
  align-items: center;
  gap: var(--space-2);
}

.rp-pair-panel__divider {
  height: 1px;
  background-color: var(--color-separator);
}

.rp-pair-panel__import {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-pair-panel__import-row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-pair-panel__import-row .rp-input {
  flex: 1;
  min-width: 12rem;
}

.rp-input--mono {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.rp-qr-modal {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: var(--space-3);
  text-align: center;
}

.rp-qr-modal__img {
  width: 13rem;
  height: 13rem;
  padding: var(--space-2);
  border-radius: var(--radius-sm);
  background-color: var(--color-switch-knob);
}

.rp-qr-modal__url {
  margin: 0;
  font-family: var(--font-mono);
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-qr-modal__warn {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange);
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
  color: var(--color-accent);
  font-weight: 600;
}

.rp-secret-badge {
  margin-left: var(--space-2);
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-green-tint);
  color: var(--color-green);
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
