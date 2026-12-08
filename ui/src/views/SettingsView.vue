<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Activity,
  Copy,
  KeyRound,
  Link2,
  Lock,
  Play,
  QrCode,
  RefreshCw,
  Save,
  ShieldAlert,
  ShieldCheck,
  Trash2,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  type DetectedPlayerItem,
  type ExternalRPCPresetItem,
  type LANGatewayStatus,
  type PairedPeerItem,
  type PairQRCreateResponse,
  type VaultStatusResponse
} from '../api/client'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSegmented, { type SegmentedOption } from '../components/RpSegmented.vue'
import RpSheet from '../components/RpSheet.vue'
import RpSwitch from '../components/RpSwitch.vue'

export type ThemeMode = 'system' | 'light' | 'dark'

const props = defineProps<{
  theme: ThemeMode
  gatewayAddr: string
  vaultStatus?: VaultStatusResponse | null
}>()

const emit = defineEmits<{
  'update:theme': [mode: ThemeMode]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  vaultChanged: [status: VaultStatusResponse]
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

// 可信局域网 WebDAV 动态开关与 AGPL SOURCE-CODE.txt 状态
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

// 云端轻维护删除二次门控开关 (D-017 默认关闭)
const vfsAllowDelete = ref(false)
const vfsSettingBusy = ref(false)

// 主密码双因子保险箱管理 (D-017)
const localVaultStatus = ref<VaultStatusResponse | null>(null)
const effectiveVaultStatus = computed(() => props.vaultStatus ?? localVaultStatus.value)
const hasMasterPwd = computed(() => Boolean(effectiveVaultStatus.value?.has_master_password))
const vaultActionTab = ref<'change' | 'disable'>('change')
const vaultSegOptions: SegmentedOption[] = [
  { value: 'change', label: '修改主密码' },
  { value: 'disable', label: '关闭主密码' }
]
const vaultCurPwd = ref('')
const vaultNewPwd = ref('')
const vaultConfirmPwd = ref('')
const vaultBusy = ref(false)

async function loadVaultStatus() {
  try {
    const st = await api.getVaultStatus()
    localVaultStatus.value = st
    emit('vaultChanged', st)
  } catch {
    // 保持其余设置区块正常显示
  }
}

async function handleSubmitMasterPassword() {
  const action: 'enable' | 'change' | 'disable' = !hasMasterPwd.value
    ? 'enable'
    : vaultActionTab.value

  if ((action === 'change' || action === 'disable') && !vaultCurPwd.value) {
    emit('notify', 'warn', '请输入当前主密码以验证身份')
    return
  }
  if (action === 'enable' || action === 'change') {
    if (vaultNewPwd.value.length < 8) {
      emit('notify', 'warn', '主密码长度至少为 8 位')
      return
    }
    if (vaultNewPwd.value !== vaultConfirmPwd.value) {
      emit('notify', 'warn', '两次输入的新主密码不一致')
      return
    }
  }

  vaultBusy.value = true
  try {
    const st = await api.updateMasterPassword({
      action,
      current_password: vaultCurPwd.value || undefined,
      new_password: action === 'disable' ? undefined : vaultNewPwd.value
    })
    vaultCurPwd.value = ''
    vaultNewPwd.value = ''
    vaultConfirmPwd.value = ''
    localVaultStatus.value = st
    emit('vaultChanged', st)
    if (action === 'enable') {
      emit('notify', 'success', '已开启主密码双因子保护，下次启动将进入锁定解锁屏')
    } else if (action === 'change') {
      emit('notify', 'success', '主密码已更新并完成 O(1) 密钥信封重封装')
    } else {
      emit('notify', 'info', '已关闭主密码双因子保护，恢复平台硬件密钥自动解锁')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新主密码配置失败')
  } finally {
    vaultBusy.value = false
  }
}

async function handleLockVaultNow() {
  vaultBusy.value = true
  try {
    const st = await api.lockVault()
    vaultCurPwd.value = ''
    vaultNewPwd.value = ''
    vaultConfirmPwd.value = ''
    localVaultStatus.value = st
    emit('vaultChanged', st)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '锁定保险箱失败')
  } finally {
    vaultBusy.value = false
  }
}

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
    const vfsHint = res.peer.mounted && res.peer.vfs_path ? ` · 已挂载至 ${res.peer.vfs_path}` : ''
    emit('notify', 'success', `已加密配对至「${res.peer.label}」(${res.peer.dav_url})${vfsHint}`)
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

async function loadVFSSettings() {
  try {
    const res = await api.getVFSSettings()
    vfsAllowDelete.value = Boolean(res.allow_delete)
  } catch {
    // 保持默认关闭保护状态
  }
}

async function handleToggleVFSDelete(nextVal: boolean) {
  vfsSettingBusy.value = true
  try {
    const res = await api.setVFSSettings(nextVal)
    vfsAllowDelete.value = Boolean(res.allow_delete)
    if (res.allow_delete) {
      emit(
        'notify',
        'warn',
        '已允许在云端文件浏览器执行删除（删除前仍需完整输入目标名称确认，并记录审计日志）'
      )
    } else {
      emit('notify', 'info', '已恢复关闭云端删除保护，仅保留新建/重命名/移动/复制')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存云端删除保护开关失败')
  } finally {
    vfsSettingBusy.value = false
  }
}

onMounted(async () => {
  await Promise.all([
    loadVaultStatus(),
    loadPairingState(),
    loadExternalBridgeSettings(),
    loadVFSSettings()
  ])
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

    <!-- D-017：Vault 主密码双因子保险箱开关、O(1) 改密与立即锁定 -->
    <RpInsetList
      title="主密码双因子保险箱 (D-017)"
      footer="开启后，每次启动 RockPan 需先输入主密码解封 DEK 后才激活自动挂载；修改主密码仅 O(1) 重封装 DEK，不重写账号凭据，主密码永不落盘。"
    >
      <RpRow
        :title="hasMasterPwd ? '主密码双因子保护：已开启' : '主密码双因子保护：未开启'"
        :subtitle="
          hasMasterPwd
            ? '重启或手动锁定后需输入主密码解锁；也支持通过环境变量 ROCKPAN_MASTER_PASSWORD 无头自动解封'
            : '当前仅使用本机平台硬件密钥（DPAPI / Keystore / Keyfile）自动解锁，建议为高敏感网盘开启主密码'
        "
        :status-dot="hasMasterPwd ? 'ok' : 'idle'"
      >
        <template #icon>
          <ShieldCheck :size="18" :stroke-width="1.6" />
        </template>
        <template v-if="hasMasterPwd" #trailing>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="vaultBusy"
            aria-label="立即锁定保险箱"
            @click="handleLockVaultNow"
          >
            <Lock :size="15" :stroke-width="1.5" />
            <span>立即锁定</span>
          </button>
        </template>
      </RpRow>

      <form class="rp-pair-panel" @submit.prevent="handleSubmitMasterPassword">
        <div v-if="hasMasterPwd" class="rp-vault-seg-wrap">
          <RpSegmented
            :model-value="vaultActionTab"
            :options="vaultSegOptions"
            aria-label="选择主密码操作类型"
            :disabled="vaultBusy"
            @update:model-value="(val) => (vaultActionTab = val as 'change' | 'disable')"
          />
        </div>

        <div class="rp-pair-panel__row">
          <div v-if="hasMasterPwd" class="rp-pair-panel__field">
            <label class="rp-label" for="vault-cur-pwd">当前主密码</label>
            <input
              id="vault-cur-pwd"
              v-model="vaultCurPwd"
              type="password"
              class="rp-input"
              autocomplete="current-password"
              placeholder="请输入当前主密码"
              :disabled="vaultBusy"
            />
          </div>

          <template v-if="!hasMasterPwd || vaultActionTab === 'change'">
            <div class="rp-pair-panel__field">
              <label class="rp-label" for="vault-new-pwd">
                {{ hasMasterPwd ? '新主密码（≥8 位）' : '设置主密码（≥8 位）' }}
              </label>
              <input
                id="vault-new-pwd"
                v-model="vaultNewPwd"
                type="password"
                class="rp-input"
                autocomplete="new-password"
                placeholder="至少 8 位字符（建议字母+数字+符号）"
                :disabled="vaultBusy"
              />
            </div>
            <div class="rp-pair-panel__field">
              <label class="rp-label" for="vault-confirm-pwd">确认主密码</label>
              <input
                id="vault-confirm-pwd"
                v-model="vaultConfirmPwd"
                type="password"
                class="rp-input"
                autocomplete="new-password"
                placeholder="再次输入以确认"
                :disabled="vaultBusy"
              />
            </div>
          </template>
        </div>

        <p v-if="hasMasterPwd && vaultActionTab === 'disable'" class="rp-hint rp-vault-warn">
          关闭主密码后，本机将退回仅靠操作系统当前登录凭据自动解锁模式。
        </p>

        <div class="rp-pair-panel__actions">
          <button
            type="submit"
            class="rp-btn"
            :class="hasMasterPwd && vaultActionTab === 'disable' ? 'rp-btn--ghost' : 'rp-btn--primary'"
            :disabled="vaultBusy"
          >
            <KeyRound :size="15" :stroke-width="1.5" />
            <span>
              {{
                !hasMasterPwd
                  ? '开启主密码保护'
                  : vaultActionTab === 'change'
                    ? '保存新主密码'
                    : '确认关闭主密码'
              }}
            </span>
          </button>
        </div>
      </form>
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

    <!-- 设计方案 §11.5 & D-017：可信局域网 WebDAV 动态开关、AGPL SOURCE-CODE.txt 与配对挂入 VFS -->
    <RpInsetList
      title="跨端协同：局域网 WebDAV 与手机扫码配对 (D-017)"
      footer="安全与合规：局域网共享严格绑定选定的 RFC1918 私网或 Tailscale (100.64/10) IP（严禁裸绑全网通配地址），需 ≥12 位强 BasicAuth 凭据；配对节点将自动以 WebDav 驱动挂入本机 VFS。"
    >
      <RpRow
        title="可信局域网 WebDAV 共享"
        :subtitle="
          lanEffectiveEnabled
            ? `运行中：${lanStatus?.base_url}（已自动挂载只读 ${lanStatus?.source_code_path || '/SOURCE-CODE.txt'}）`
            : '当前仅允许本机 127.0.0.1 访问，开启后可供同局域网或 Tailscale 设备挂载读取'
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

      <!-- 不可关闭的 AGPL-3.0 §13 源码声明固定提示栏 -->
      <div class="rp-agpl-notice" role="status" aria-live="polite">
        <ShieldAlert :size="16" :stroke-width="1.6" class="rp-agpl-notice__icon" />
        <div class="rp-agpl-notice__body">
          <div class="rp-agpl-notice__title">AGPL-3.0 网络服务源码义务（固定提示）</div>
          <p class="rp-agpl-notice__text">
            {{
              lanStatus?.source_code_notice ||
              '开启局域网 WebDAV 共享后，根目录将自动暴露只读虚拟文件 /SOURCE-CODE.txt（含仓库地址、开源许可与当前版本号）。'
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
                已由 Vault 加密托管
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
            <span>对端默认以只读挂载（/peer-*，保护电脑云盘防误改）</span>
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
            导入其他设备配对码（导入后自动以 WebDav 驱动挂入本机 VFS /peer-* 与 Android SAF）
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
              <span>验证并挂载</span>
            </button>
          </div>
        </div>
      </div>

      <RpRow
        v-for="peer in pairedPeers"
        :key="peer.id"
        :title="`${peer.label} (${peer.vfs_path || '/' + peer.id})`"
        :subtitle="`${peer.dav_url} · ${peer.read_only ? '只读' : '可读写'} · ${peer.mounted ? '已挂入 VFS（可在文件浏览器与 SAF 浏览）' : '未激活（待重连）'}`"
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

    <RpInsetList title="云端文件维护保护 (D-017)">
      <RpRow
        title="允许在云端文件浏览器中删除文件或文件夹"
        :subtitle="
          vfsAllowDelete
            ? '已开启（高风险）：执行删除前仍须完整输入目标名称二次确认，操作写入脱敏审计环'
            : '默认关闭（防误删护栏）：仅允许在云端浏览器执行新建文件夹、重命名、移动与跨盘复制'
        "
        :status-dot="vfsAllowDelete ? 'degraded' : 'ok'"
      >
        <template #icon>
          <Trash2 :size="18" :stroke-width="1.6" />
        </template>
        <template #trailing>
          <RpSwitch
            :model-value="vfsAllowDelete"
            :disabled="vfsSettingBusy"
            label="允许在云端文件浏览器中删除文件或文件夹"
            @update:model-value="handleToggleVFSDelete"
          />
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
  color: var(--color-orange);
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

.rp-pair-panel__actions--wrap {
  flex-wrap: wrap;
  justify-content: space-between;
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

.rp-vault-seg-wrap {
  display: flex;
  align-items: center;
}

.rp-vault-warn {
  margin: 0;
  color: var(--color-orange);
}
</style>
