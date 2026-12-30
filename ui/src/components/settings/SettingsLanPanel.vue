<script setup lang="ts">
import { computed, defineAsyncComponent, onMounted, ref } from 'vue'
import { Copy, Link2, QrCode, RefreshCw, Save, ShieldAlert, Smartphone, Trash2, Wifi } from 'lucide-vue-next'
import {
  api,
  type DriveEntityDTO,
  type LANGatewayStatus,
  type PairedPeerItem,
  type PairQRCreateResponse
} from '../../api/client'
import RpInsetList from '../RpInsetList.vue'
import RpRow from '../RpRow.vue'
import RpSheet from '../RpSheet.vue'
import RpSwitch from '../RpSwitch.vue'

const SyncMountToMobileModal = defineAsyncComponent(() => import('../SyncMountToMobileModal.vue'))

const props = withDefaults(
  defineProps<{
    gatewayAddr: string
    drives?: DriveEntityDTO[]
  }>(),
  {
    drives: () => []
  }
)

const showSyncMountModal = ref(false)

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  synced: []
}>()

const lanCandidates = ref<string[]>([])
const selectedTargetURL = ref('')
const pairLabel = ref('我的电脑 RockPan')
const pairReadOnly = ref(true)
const pairResult = ref<PairQRCreateResponse | null>(null)
const showPairQRSheet = ref(false)
const pairInputText = ref('')
const pairedPeers = ref<PairedPeerItem[]>([])
const busy = ref(false)

const lanStatus = ref<LANGatewayStatus | null>(null)
const lanBindIP = ref('')
const lanPort = ref(8730)
const lanPassphrase = ref('')
const lanBusy = ref(false)

const lanEffectiveEnabled = computed(() => Boolean(lanStatus.value?.active))
const lanBindCandidates = computed(() => {
  const ips = lanStatus.value?.candidate_ips ?? []
  if (lanBindIP.value && !ips.includes(lanBindIP.value)) {
    return [lanBindIP.value, ...ips]
  }
  return ips
})

async function loadPairingState() {
  try {
    const [lanRes, candRes, peerRes] = await Promise.all([
      api.getGatewayLAN(),
      api.getLANCandidates(),
      api.listPairedPeers()
    ])
    lanStatus.value = lanRes
    if (lanRes.bind_ip) {
      lanBindIP.value = lanRes.bind_ip
    } else if (lanRes.candidate_ips.length > 0 && !lanBindIP.value) {
      lanBindIP.value = lanRes.candidate_ips[0]
    }
    if (lanRes.port > 0) {
      lanPort.value = lanRes.port
    }
    lanCandidates.value = candRes.candidates
    if (lanRes.active && lanRes.base_url) {
      selectedTargetURL.value = `${lanRes.base_url}/`
    } else if (!selectedTargetURL.value && candRes.candidates.length > 0) {
      selectedTargetURL.value = candRes.candidates[0]
    }
    pairedPeers.value = peerRes.peers
  } catch {
    // 保持设置页其他项正常渲染
  }
}

async function applyLANGatewayConfig(enable: boolean, rotateCred = false) {
  lanBusy.value = true
  try {
    const portNum = Number(lanPort.value)
    const res = await api.setGatewayLAN({
      enabled: enable,
      bind_ip: lanBindIP.value.trim(),
      port: Number.isFinite(portNum) ? portNum : 8730,
      passphrase: lanPassphrase.value.trim() || undefined,
      rotate_credential: rotateCred
    })
    lanStatus.value = res
    if (res.bind_ip) lanBindIP.value = res.bind_ip
    if (res.port > 0) lanPort.value = res.port
    lanPassphrase.value = ''
    if (res.active && res.base_url) {
      selectedTargetURL.value = `${res.base_url}/`
    }
    await loadPairingState()
    if (enable) {
      emit(
        'notify',
        'success',
        `可信局域网 WebDAV 已启用 (${res.base_url})，根目录已暴露只读 ${res.source_code_path}`
      )
    } else {
      emit('notify', 'info', '已关闭局域网 WebDAV 共享，恢复仅限 127.0.0.1 回环监听')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '切换局域网 WebDAV 共享状态失败')
  } finally {
    lanBusy.value = false
  }
}

async function handleToggleLAN(nextVal: boolean) {
  await applyLANGatewayConfig(nextVal, false)
}

async function handleGeneratePairQR() {
  busy.value = true
  try {
    const res = await api.createPairQR({
      target_url: selectedTargetURL.value.trim(),
      label: pairLabel.value.trim() || '我的电脑 RockPan',
      ttl_minutes: 15,
      read_only: pairReadOnly.value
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

async function importPairURI(uri: string) {
  pairInputText.value = uri
  await handleImportPair()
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

defineExpose({
  importPairURI
})

onMounted(() => {
  void loadPairingState()
})
</script>

<template>
  <RpInsetList
    title="跨端协同：局域网 WebDAV 与设备扫码配对"
    footer="局域网共享仅允许绑定 RFC1918 私网或 Tailscale (100.64/10) IP，须配合 ≥12 位强共享口令。"
  >
    <RpRow
      title="多端网盘同步（手机 / 电视）"
      subtitle="支持桌面端 ↔ 手机端双向扫码互传，以及向 Android TV 一键加密推送普通网盘"
      status-dot="ok"
    >
      <template #icon>
        <Smartphone :size="18" :stroke-width="1.6" />
      </template>
      <template #trailing>
        <button
          type="button"
          class="rp-btn rp-btn--primary rp-btn--sm"
          @click="showSyncMountModal = true"
        >
          <QrCode :size="15" :stroke-width="1.6" />
          <span>生成同步二维码</span>
        </button>
      </template>
    </RpRow>

    <RpRow
      title="可信局域网 WebDAV 共享"
      :subtitle="
        lanEffectiveEnabled
          ? `运行中：${lanStatus?.base_url}（根目录已挂载只读 ${lanStatus?.source_code_path || '/SOURCE-CODE.txt'}）`
          : `当前仅允许本机 ${gatewayAddr} 访问，开启后可供同局域网设备访问`
      "
      :status-dot="lanEffectiveEnabled ? 'ok' : 'idle'"
    >
      <template #icon>
        <Wifi :size="18" :stroke-width="1.6" />
      </template>
      <template #trailing>
        <RpSwitch
          :model-value="lanEffectiveEnabled"
          :disabled="lanBusy"
          label="切换可信局域网 WebDAV 共享"
          @update:model-value="handleToggleLAN"
        />
      </template>
    </RpRow>

    <div class="rp-agpl-notice" role="status" aria-live="polite">
      <ShieldAlert :size="16" :stroke-width="1.6" class="rp-agpl-notice__icon" />
      <div class="rp-agpl-notice__body">
        <div class="rp-agpl-notice__title">AGPL-3.0 网络服务源码义务（固定提示）</div>
        <p class="rp-agpl-notice__text">
          {{
            lanStatus?.source_code_notice ||
            '开启局域网 WebDAV 共享后，根目录将自动暴露只读文件 /SOURCE-CODE.txt（含仓库地址、开源许可与当前版本号）。'
          }}
        </p>
      </div>
    </div>

    <div class="rp-pair-panel">
      <div class="rp-pair-panel__row">
        <div class="rp-pair-panel__field">
          <label class="rp-label" for="lan-bind-ip">绑定私网 IP（仅限内网 / Tailscale）</label>
          <select
            id="lan-bind-ip"
            v-model="lanBindIP"
            class="rp-select rp-input--mono"
            :disabled="lanBusy"
            aria-label="选择局域网 WebDAV 绑定私网 IP"
          >
            <option v-if="lanBindCandidates.length === 0" value="">未检测到活跃私网网卡</option>
            <option v-for="ip in lanBindCandidates" :key="ip" :value="ip">{{ ip }}</option>
          </select>
        </div>
        <div class="rp-pair-panel__field">
          <label class="rp-label" for="lan-port-in">监听端口</label>
          <input
            id="lan-port-in"
            v-model.number="lanPort"
            type="number"
            min="1"
            max="65535"
            class="rp-input rp-input--mono"
            :disabled="lanBusy"
          />
        </div>
        <div class="rp-pair-panel__field">
          <label class="rp-label" for="lan-pass-in">
            共享访问口令（≥12 位）
            <span v-if="lanStatus?.has_credential" class="rp-secret-badge">
              已由保险箱托管
            </span>
          </label>
          <input
            id="lan-pass-in"
            v-model="lanPassphrase"
            type="password"
            class="rp-input rp-input--mono"
            :disabled="lanBusy"
            :placeholder="
              lanStatus?.has_credential
                ? '留空沿用当前强凭据（输入至少 12 位则更新）'
                : '留空自动生成 32 位高熵随机凭据'
            "
          />
        </div>
      </div>
      <div class="rp-pair-panel__actions">
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="lanBusy || !lanBindIP"
          @click="applyLANGatewayConfig(true, false)"
        >
          <Save :size="15" :stroke-width="1.5" />
          <span>{{ lanEffectiveEnabled ? '应用并重启局域网监听' : '按所选私网 IP 开启共享' }}</span>
        </button>
        <button
          v-if="lanEffectiveEnabled"
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="lanBusy"
          @click="applyLANGatewayConfig(true, true)"
        >
          <RefreshCw :size="15" :stroke-width="1.5" />
          <span>轮换随机强口令</span>
        </button>
      </div>

      <div class="rp-pair-panel__divider" />

      <div class="rp-pair-panel__row">
        <div class="rp-pair-panel__field">
          <label class="rp-label" for="pair-url-in">配对二维码目标地址</label>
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
      <div class="rp-pair-panel__actions rp-pair-panel__actions--wrap">
        <label class="rp-check-inline">
          <input v-model="pairReadOnly" type="checkbox" />
          <span>对端默认以只读接入（保护本机云盘防误改）</span>
        </label>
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
          导入其他设备配对码（导入后直接出现在设备列表与工作区中）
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
            <span>验证并连接</span>
          </button>
        </div>
      </div>
    </div>

    <RpRow
      v-for="peer in pairedPeers"
      :key="peer.id"
      :title="peer.label"
      :subtitle="`${peer.dav_url} · ${peer.read_only ? '只读' : '可读写'} · ${peer.mounted ? '已连接可用' : '离线待重连'}`"
      :status-dot="peer.mounted ? 'ok' : 'idle'"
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

  <SyncMountToMobileModal
    v-if="showSyncMountModal"
    :open="showSyncMountModal"
    :drives="props.drives"
    @close="showSyncMountModal = false"
    @synced="emit('synced')"
    @notify="(t, m) => emit('notify', t, m)"
  />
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

.rp-pair-panel__actions--wrap {
  flex-wrap: wrap;
  justify-content: space-between;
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

.rp-secret-badge {
  margin-left: var(--space-2);
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-agpl-notice {
  display: flex;
  align-items: flex-start;
  gap: var(--space-3);
  margin: var(--space-3) var(--space-4) 0;
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-orange-tint);
  color: var(--color-label-primary);
}

.rp-agpl-notice__icon {
  flex-shrink: 0;
  margin-top: 0.125rem;
  color: var(--color-orange-text);
}

.rp-agpl-notice__body {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-agpl-notice__title {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-agpl-notice__text {
  margin: 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-check-inline {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  min-height: 2.75rem;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
  cursor: pointer;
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
  color: var(--color-orange-text);
  font-size: var(--text-footnote);
}
</style>
