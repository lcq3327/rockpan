<script setup lang="ts">
import { computed, onMounted, ref, watch, type Component } from 'vue'
import {
  Activity,
  Check,
  Code2,
  Copy,
  Download,
  ExternalLink,
  FileArchive,
  Gauge,
  Globe,
  KeyRound,
  Link2,
  Lock,
  Palette,
  Play,
  QrCode,
  RefreshCw,
  Save,
  ShieldAlert,
  ShieldCheck,
  Smartphone,
  Stethoscope,
  Trash2,
  Upload,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  type DetectedPlayerItem,
  type ExternalRPCPresetItem,
  type LANGatewayStatus,
  type MigrationImportSummaryDTO,
  type NetworkPolicyDTO,
  type PairedPeerItem,
  type PairQRCreateResponse,
  type PreflightItem,
  type PreflightResponse,
  type ProbesSummaryResponse,
  type ROMGuideItem,
  type VaultStatusResponse
} from '../api/client'
import {
  proxyApi,
  type DriveProxyRouteDTO,
  type ProxyProtocolType,
  type ProxyTestResponse
} from '../api/proxy'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSegmented, { type SegmentedOption } from '../components/RpSegmented.vue'
import RpSheet from '../components/RpSheet.vue'
import RpSwitch from '../components/RpSwitch.vue'

export type ThemeMode = 'system' | 'light' | 'dark'
export type SettingsGroupKey =
  | 'general'
  | 'security'
  | 'network'
  | 'lan'
  | 'external'
  | 'diagnostics'
  | 'advanced'

interface SettingsGroupSpec {
  key: SettingsGroupKey
  label: string
  desc: string
  icon: Component
}

const SETTINGS_GROUPS: SettingsGroupSpec[] = [
  { key: 'general', label: '外观与通用', desc: '主题色阶、托盘常驻与开源许可', icon: Palette },
  { key: 'security', label: '安全与保险箱', desc: '主密码双因子与云端防误删护栏', icon: ShieldCheck },
  { key: 'network', label: '网络与代理', desc: '全局代理与按网盘路由策略', icon: Globe },
  { key: 'lan', label: '跨端与局域网', desc: '私网共享开关与设备扫码配对', icon: Wifi },
  { key: 'external', label: '下载与播放', desc: 'Aria2 / Motrix 与外部播放器', icon: Download },
  { key: 'diagnostics', label: '系统体检与诊断', desc: '挂载自检、探针巡检与诊断包', icon: Stethoscope },
  { key: 'advanced', label: '高级（开发者）', desc: '开发者模式与原始调试凭据入口', icon: Code2 }
]

const props = defineProps<{
  theme: ThemeMode
  gatewayAddr: string
  vaultStatus?: VaultStatusResponse | null
  preflight?: PreflightResponse | null
  preflightLoading?: boolean
  probeSummary?: ProbesSummaryResponse | null
  probeRunning?: boolean
  desktopBridgeReady?: boolean
  minimizeToTray?: boolean
  developerMode?: boolean
  initialGroup?: SettingsGroupKey
  initialGroupTick?: number
  appVersion?: string
  appCommit?: string
}>()

const emit = defineEmits<{
  'update:theme': [mode: ThemeMode]
  'update:developerMode': [enabled: boolean]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
  vaultChanged: [status: VaultStatusResponse]
  toggleMinimizeToTray: []
  refreshPreflight: []
  runProbes: []
}>()

const activeGroup = ref<SettingsGroupKey>(props.initialGroup ?? 'general')

watch(
  [() => props.initialGroup, () => props.initialGroupTick],
  ([nextGroup]) => {
    if (nextGroup) {
      activeGroup.value = nextGroup
    }
  }
)

// 跨端局域网 WebDAV 与配对状态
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

// 云端轻维护防误删开关
const vfsAllowDelete = ref(false)
const vfsSettingBusy = ref(false)

// 主密码双因子保险箱管理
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

// 系统体检、诊断包与 Android 保活指引
const localPreflight = ref<PreflightResponse | null>(null)
const effectivePreflight = computed(() => props.preflight ?? localPreflight.value)
const copiedKey = ref('')
const romGuides = ref<ROMGuideItem[]>([])
const activeVendorKey = ref('xiaomi')
const hasAndroidHost = computed(() => Boolean(window.RockPanAndroid))
const selectedGuide = computed(
  () => romGuides.value.find((g) => g.vendor_key === activeVendorKey.value) ?? romGuides.value[0]
)
const localProbeSummary = ref<ProbesSummaryResponse | null>(null)
const effectiveProbeSummary = computed(() => props.probeSummary ?? localProbeSummary.value)
const diagExportBusy = ref(false)
const localProbeBusy = ref(false)

const fixableScript = computed(() => {
  const rep = effectivePreflight.value
  if (!rep) return ''
  return rep.items
    .filter((i) => (i.status === 'error' || i.status === 'warn') && i.fix_powershell)
    .map((i) => i.fix_powershell)
    .join('\n')
})

// 高级（开发者模式）
const localDevMode = ref(Boolean(props.developerMode))
const devModeBusy = ref(false)

// 顶层网络与全局代理路由管理
const proxyEnabled = ref(false)
const proxyType = ref<ProxyProtocolType>('http')
const proxyHost = ref('')
const proxyPort = ref(7890)
const proxyUsername = ref('')
const proxyAuthPass = ref('')
const proxyHasAuthPass = ref(false)
const proxyClearAuthPass = ref(false)
const proxyEffectiveURL = ref('')
const proxyDrives = ref<DriveProxyRouteDTO[]>([])
const proxySelectedIds = ref<string[]>([])
const proxyModeOverrides = ref<Record<string, 'direct' | 'global' | 'custom'>>({})
const proxyBusy = ref(false)
const proxyTesting = ref(false)
const proxyDetecting = ref(false)
const proxyTestResult = ref<ProxyTestResponse | null>(null)
const detectedProxyCandidates = ref<
  Array<{ url: string; scheme: string; port: number; label: string; latency_ms: number }>
>([])

function normalizeProxyProtocol(raw?: string): ProxyProtocolType {
  const s = (raw || '').toLowerCase().trim()
  if (s === 'https' || s === 'socks5' || s === 'socks5h') return s
  return 'http'
}

function applyProxySettingsResponse(res: unknown) {
  const data = (res && typeof res === 'object' ? res : {}) as Record<string, unknown>
  proxyEnabled.value = Boolean(data.enabled)
  proxyType.value = normalizeProxyProtocol(typeof data.type === 'string' ? data.type : 'http')
  proxyHost.value = typeof data.host === 'string' ? data.host : ''
  proxyPort.value = typeof data.port === 'number' && data.port > 0 ? data.port : 7890
  proxyUsername.value = typeof data.username === 'string' ? data.username : ''
  proxyHasAuthPass.value = Boolean(data.has_auth_pass)
  proxyEffectiveURL.value = typeof data.effective_url === 'string' ? data.effective_url : ''
  proxyDrives.value = Array.isArray(data.drives) ? (data.drives as DriveProxyRouteDTO[]) : []
  proxySelectedIds.value = Array.isArray(data.proxied_drive_ids)
    ? data.proxied_drive_ids.filter((id): id is string => typeof id === 'string')
    : []
  proxyModeOverrides.value = {}
}

async function loadProxySettings() {
  try {
    const res = await proxyApi.getProxySettings()
    applyProxySettingsResponse(res)
  } catch {
    // 兼容无障碍检查空返回值或保险箱未解锁场景，保持默认展示
  }
}

function effectiveDriveRouteMode(d: DriveProxyRouteDTO): 'direct' | 'global' | 'custom' {
  const override = proxyModeOverrides.value[d.drive_id]
  if (override) return override
  if (proxySelectedIds.value.includes(d.drive_id)) return 'global'
  if (d.proxy_mode === 'custom') return 'custom'
  return 'direct'
}

function formatDriveProxySubtitle(d: DriveProxyRouteDTO): string {
  const mode = effectiveDriveRouteMode(d)
  const title = d.driver_title || d.driver
  if (mode === 'custom') {
    return `${title} · 独立代理 ${d.custom_proxy || ''}`.trim()
  }
  if (mode === 'global') {
    if (proxyEnabled.value && proxyEffectiveURL.value) {
      return `${title} · 经由全局代理 ${proxyEffectiveURL.value}`
    }
    return `${title} · 已设为跟随全局代理（全局开关关闭时直连）`
  }
  return `${title} · 直连出站（不经过代理）`
}

async function handleDetectGlobalProxies() {
  proxyDetecting.value = true
  try {
    const res = await api.detectLocalProxies()
    const list = Array.isArray(res?.proxies) ? res.proxies : []
    detectedProxyCandidates.value = list
    if (res?.found && res?.recommended) {
      applyDetectedProxyURL(res.recommended)
      emit('notify', 'success', `已探测到可用本机代理 ${res.recommended} (${res.latency_ms} ms)`)
    } else {
      emit('notify', 'info', '未探测到常见本地代理端口，请手动填写协议、主机与端口')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '探测本地代理失败')
  } finally {
    proxyDetecting.value = false
  }
}

function applyDetectedProxyURL(rawURL: string) {
  try {
    const u = new URL(rawURL)
    proxyType.value = normalizeProxyProtocol(u.protocol.replace(/:$/, ''))
    proxyHost.value = u.hostname.replace(/^\[|\]$/g, '')
    const parsedPort = Number(u.port)
    if (Number.isFinite(parsedPort) && parsedPort > 0) {
      proxyPort.value = parsedPort
    }
  } catch {
    // 忽略格式异常候选
  }
}

async function saveGlobalProxyConfig(nextEnabled: boolean, quietSuccessMsg?: string) {
  const cleanHost = proxyHost.value.trim()
  const portNum = Number(proxyPort.value)
  if (nextEnabled) {
    if (!cleanHost) {
      emit('notify', 'warn', '开启全局代理前请填写代理主机地址')
      return false
    }
    if (!Number.isFinite(portNum) || portNum <= 0 || portNum > 65535) {
      emit('notify', 'warn', '代理端口必须在 1～65535 之间')
      return false
    }
  } else if (cleanHost && (!Number.isFinite(portNum) || portNum <= 0 || portNum > 65535)) {
    emit('notify', 'warn', '代理端口必须在 1～65535 之间')
    return false
  }

  proxyBusy.value = true
  try {
    const overrides = proxyModeOverrides.value
    const res = await proxyApi.saveProxySettings({
      enabled: nextEnabled,
      type: proxyType.value,
      host: cleanHost,
      port: Number.isFinite(portNum) && portNum > 0 ? Math.trunc(portNum) : 0,
      username: proxyUsername.value.trim(),
      auth_pass: proxyAuthPass.value.trim() || undefined,
      clear_auth_pass: proxyClearAuthPass.value,
      proxied_drive_ids: [...proxySelectedIds.value],
      ...(Object.keys(overrides).length > 0 ? { drive_modes: overrides } : {})
    })
    applyProxySettingsResponse(res)
    proxyAuthPass.value = ''
    proxyClearAuthPass.value = false
    emit(
      'notify',
      nextEnabled ? 'success' : 'info',
      quietSuccessMsg ||
        (nextEnabled
          ? '全局代理与各网盘路由策略已保存并即时热生效'
          : '已关闭全局代理，相关网盘已即时切回直连并清空兜底代理')
    )
    return true
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存代理与路由策略失败')
    return false
  } finally {
    proxyBusy.value = false
  }
}

async function handleToggleGlobalProxy(nextVal: boolean) {
  if (!nextVal) {
    await saveGlobalProxyConfig(false)
    return
  }
  if (!proxyHost.value.trim() || !Number.isFinite(Number(proxyPort.value)) || Number(proxyPort.value) <= 0) {
    proxyEnabled.value = true
    emit('notify', 'info', '请填写代理主机和端口，并点击「保存代理与路由策略」')
    return
  }
  await saveGlobalProxyConfig(true)
}

async function handleSaveGlobalProxy() {
  await saveGlobalProxyConfig(proxyEnabled.value)
}

async function handleTestProxyConnectivity() {
  const cleanHost = proxyHost.value.trim()
  const portNum = Number(proxyPort.value)
  if (!cleanHost || !Number.isFinite(portNum) || portNum <= 0 || portNum > 65535) {
    emit('notify', 'warn', '请先填写有效的代理主机和端口 (1～65535)')
    return
  }
  proxyTesting.value = true
  proxyTestResult.value = null
  try {
    const res = await proxyApi.testProxySettings({
      type: proxyType.value,
      host: cleanHost,
      port: Math.trunc(portNum),
      username: proxyUsername.value.trim(),
      auth_pass: proxyAuthPass.value.trim() || undefined
    })
    proxyTestResult.value = res
    emit('notify', res.reachable ? 'success' : 'warn', res.message || '代理探测完成')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '代理连通性测试失败')
  } finally {
    proxyTesting.value = false
  }
}

async function toggleDriveGlobalProxy(d: DriveProxyRouteDTO, useGlobal: boolean) {
  const nextIds = new Set(proxySelectedIds.value)
  const nextOverrides = { ...proxyModeOverrides.value }
  if (useGlobal) {
    nextIds.add(d.drive_id)
    nextOverrides[d.drive_id] = 'global'
  } else {
    nextIds.delete(d.drive_id)
    nextOverrides[d.drive_id] = 'direct'
  }
  proxySelectedIds.value = Array.from(nextIds)
  proxyModeOverrides.value = nextOverrides

  const canAutoSave = !proxyEnabled.value || (proxyHost.value.trim() !== '' && Number(proxyPort.value) > 0)
  if (canAutoSave) {
    const label = d.name || d.driver_title || d.drive_id
    await saveGlobalProxyConfig(
      proxyEnabled.value,
      useGlobal ? `「${label}」已设为跟随全局代理` : `「${label}」已切回直连模式`
    )
  }
}

async function setDriveRouteDirect(d: DriveProxyRouteDTO) {
  await toggleDriveGlobalProxy(d, false)
}

async function handleResetAllDrivesDirect() {
  const nextOverrides = { ...proxyModeOverrides.value }
  for (const d of proxyDrives.value) {
    nextOverrides[d.drive_id] = 'direct'
  }
  proxySelectedIds.value = []
  proxyModeOverrides.value = nextOverrides

  const canAutoSave = !proxyEnabled.value || (proxyHost.value.trim() !== '' && Number(proxyPort.value) > 0)
  if (canAutoSave) {
    await saveGlobalProxyConfig(proxyEnabled.value, '已将全部网盘设为直连出站')
  }
}

watch(
  () => props.developerMode,
  (val) => {
    if (typeof val === 'boolean') {
      localDevMode.value = val
    }
  }
)

function mapDot(s: PreflightItem['status']): 'ok' | 'degraded' | 'error' | 'idle' {
  if (s === 'ok') return 'ok'
  if (s === 'warn') return 'degraded'
  if (s === 'error') return 'error'
  return 'idle'
}

async function copyDiagText(key: string, text: string, label = '修复命令') {
  try {
    await navigator.clipboard.writeText(text)
    copiedKey.value = key
    emit('notify', 'success', `${label}已复制到剪贴板，请在管理员 PowerShell 中粘贴运行`)
    setTimeout(() => {
      if (copiedKey.value === key) copiedKey.value = ''
    }, 2000)
  } catch {
    emit('notify', 'warn', '当前环境剪贴板受限，请手动选中复制命令')
  }
}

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
      emit('notify', 'success', '主密码已更新并完成密匙信封重封装')
    } else {
      emit('notify', 'info', '已关闭主密码双因子保护，恢复平台硬件密钥自动解锁')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新主密码配置失败')
  } finally {
    vaultBusy.value = false
  }
}

// .rpbak 五域加密迁移向导
const migTab = ref<'export' | 'import'>('export')
const migTabOptions: SegmentedOption[] = [
  { value: 'export', label: '导出迁移包 (.rpbak)' },
  { value: 'import', label: '从 .rpbak 恢复' }
]
const migExportPass = ref('')
const migExportConfirm = ref('')
const migExportBusy = ref(false)
const migImportFile = ref<File | null>(null)
const migImportPass = ref('')
const migConflictPolicy = ref<'skip' | 'overwrite'>('skip')
const migImportBusy = ref(false)
const migFileInputEl = ref<HTMLInputElement | null>(null)
const migImportSummary = ref<MigrationImportSummaryDTO | null>(null)

function handleMigFileChanged(ev: Event) {
  const input = ev.target as HTMLInputElement | null
  migImportFile.value = input?.files?.[0] ?? null
}

async function handleExportMigrationBundle() {
  const trimmed = migExportPass.value.trim()
  if (Array.from(trimmed).length < 12) {
    emit('notify', 'warn', '一次性迁移口令长度至少为 12 位字符')
    return
  }
  if (migExportPass.value !== migExportConfirm.value) {
    emit('notify', 'warn', '两次输入的迁移口令不一致')
    return
  }
  migExportBusy.value = true
  try {
    const res = await api.exportMigrationBundle(migExportPass.value)
    migExportPass.value = ''
    migExportConfirm.value = ''
    emit(
      'notify',
      'success',
      `已导出五域加密迁移包「${res.filename}」(${Math.max(1, Math.round(res.size_bytes / 1024))} KiB)`
    )
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导出 .rpbak 迁移包失败')
  } finally {
    migExportBusy.value = false
  }
}

async function handleImportMigrationBundle() {
  if (!migImportFile.value) {
    emit('notify', 'warn', '请先选择要恢复的 .rpbak 迁移文件')
    return
  }
  if (Array.from(migImportPass.value.trim()).length < 12) {
    emit('notify', 'warn', '请输入至少 12 位一次性迁移解密口令')
    return
  }
  migImportBusy.value = true
  try {
    const sum = await api.importMigrationBundle({
      file: migImportFile.value,
      passphrase: migImportPass.value,
      conflictPolicy: migConflictPolicy.value
    })
    migImportSummary.value = sum
    migImportPass.value = ''
    migImportFile.value = null
    if (migFileInputEl.value) {
      migFileInputEl.value.value = ''
    }
    emit(
      'notify',
      'success',
      `迁移恢复完成：账号 ${sum.accounts_restored} 个、挂载 ${sum.mounts_restored} 条、备份规则 ${sum.backups_restored} 条（已重封 ${sum.vault_domains_sealed.length} 类密域）`
    )
    void loadVaultStatus()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导入 .rpbak 迁移包失败')
  } finally {
    migImportBusy.value = false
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
        '已允许在文件工作区执行云端删除（删除前仍须完整输入目标名称二次确认，并记录审计日志）'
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

async function loadDiagnosticsAndGuides() {
  try {
    const [pfRes, pbRes] = await Promise.all([
      props.preflight ? Promise.resolve(props.preflight) : api.getPreflight().catch(() => null),
      props.probeSummary
        ? Promise.resolve(props.probeSummary)
        : api.getProbesSummary().catch(() => null)
    ])
    if (pfRes) localPreflight.value = pfRes
    if (pbRes) localProbeSummary.value = pbRes

    let mfr = ''
    let brand = ''
    const rawDev = window.RockPanAndroid?.getDeviceInfo?.()
    if (rawDev) {
      const parsed = JSON.parse(rawDev) as { manufacturer?: string; brand?: string }
      mfr = parsed.manufacturer || ''
      brand = parsed.brand || ''
    }
    const romRes = await api.getROMGuides({ manufacturer: mfr, brand })
    romGuides.value = romRes.guides
    if (romRes.matched?.vendor_key) {
      activeVendorKey.value = romRes.matched.vendor_key
    }
  } catch {
    // 忽略加载异常
  }
}

async function handleRefreshDiagnostics() {
  emit('refreshPreflight')
  try {
    localPreflight.value = await api.getPreflight()
  } catch {
    // 交由主界面通知
  }
}

async function handleTriggerProbeRun() {
  emit('runProbes')
  localProbeBusy.value = true
  try {
    localProbeSummary.value = await api.runProbes()
  } catch {
    // 主视图已有提示
  } finally {
    localProbeBusy.value = false
  }
}

async function handleExportDiagnostics() {
  diagExportBusy.value = true
  try {
    const res = await api.exportDiagnosticsZip()
    emit('notify', 'success', `已导出脱敏诊断包：${res.filename}（${res.size_bytes} 字节）`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导出脱敏诊断包失败')
  } finally {
    diagExportBusy.value = false
  }
}

function openAndroidKeepAliveSettings() {
  const g = selectedGuide.value
  if (!g || !window.RockPanAndroid?.openKeepAliveSettings) return
  window.RockPanAndroid.hapticTick?.()
  const ok = window.RockPanAndroid.openKeepAliveSettings(g.primary_intent, g.vendor_component)
  if (!ok) {
    emit('notify', 'info', '已打开系统应用设置页，请按下方分步指引调整省电策略')
  }
}

async function loadDeveloperMode() {
  if (typeof props.developerMode === 'boolean') {
    localDevMode.value = props.developerMode
    return
  }
  try {
    const res = await api.getDeveloperMode()
    localDevMode.value = Boolean(res.enabled)
  } catch {
    // 默认关闭
  }
}

async function handleToggleDeveloperMode(nextVal: boolean) {
  devModeBusy.value = true
  try {
    const res = await api.setDeveloperMode(nextVal)
    localDevMode.value = Boolean(res.enabled)
    emit('update:developerMode', localDevMode.value)
    if (localDevMode.value) {
      emit('notify', 'info', '已开启开发者模式，「添加网盘」现已允许使用手动填入 Token / JSON 入口')
    } else {
      emit('notify', 'info', '已恢复消费级简洁模式，已隐藏手动填入 Token 调试入口')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '切换开发者模式失败')
  } finally {
    devModeBusy.value = false
  }
}

onMounted(async () => {
  await Promise.all([
    loadVaultStatus(),
    loadProxySettings(),
    loadPairingState(),
    loadExternalBridgeSettings(),
    loadThrottleAndNetworkPolicy(),
    loadVFSSettings(),
    loadDiagnosticsAndGuides(),
    loadDeveloperMode()
  ])
  const params = new URLSearchParams(window.location.search)
  const incomingPair = params.get('pair_uri')
  if (incomingPair) {
    activeGroup.value = 'lan'
    pairInputText.value = incomingPair
    await handleImportPair()
  }
})
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">系统设置与安全</h1>
        <p class="rp-view__subtitle">
          分组管理外观主题、保险箱安全护栏、网络与代理路由、局域网协同、外部下载播放、系统体检及开发者模式
        </p>
      </div>
    </header>

    <div class="rp-settings-layout">
      <!-- 左侧分组导航（桌面双栏，窄屏自动折叠为横向分组条） -->
      <nav class="rp-settings-nav" role="tablist" aria-label="设置分组导航">
        <button
          v-for="g in SETTINGS_GROUPS"
          :id="`settings-tab-${g.key}`"
          :key="g.key"
          type="button"
          role="tab"
          class="rp-settings-tab"
          :class="{ 'rp-settings-tab--active': activeGroup === g.key }"
          :aria-selected="activeGroup === g.key"
          :aria-controls="activeGroup === g.key ? 'settings-active-panel' : undefined"
          @click="activeGroup = g.key"
        >
          <component :is="g.icon" :size="17" :stroke-width="1.6" class="rp-settings-tab__icon" />
          <span class="rp-settings-tab__text">
            <span class="rp-settings-tab__label">{{ g.label }}</span>
            <span class="rp-settings-tab__desc">{{ g.desc }}</span>
          </span>
        </button>
      </nav>

      <!-- 右侧当前分组内容面板 -->
      <div
        id="settings-active-panel"
        class="rp-settings-panel"
        role="tabpanel"
        :aria-labelledby="`settings-tab-${activeGroup}`"
      >
        <!-- 分组一：外观与通用 -->
        <template v-if="activeGroup === 'general'">
          <RpInsetList title="外观显示与窗口行为">
            <RpRow title="界面主题模式" subtitle="遵循原生级语义浅色与暗色对比色阶，200ms 平滑过渡">
              <template #trailing>
                <select
                  class="rp-select rp-theme-select"
                  aria-label="选择界面主题模式"
                  :value="theme"
                  @change="emit('update:theme', ($event.target as HTMLSelectElement).value as ThemeMode)"
                >
                  <option value="system">跟随系统（自动）</option>
                  <option value="light">始终浅色</option>
                  <option value="dark">始终暗色</option>
                </select>
              </template>
            </RpRow>

            <RpRow
              v-if="desktopBridgeReady"
              title="点击关闭按钮时收进系统托盘"
              subtitle="开启后关闭主窗口将最小化到右下角托盘继续维持盘符挂载与断点传输"
              :status-dot="minimizeToTray ? 'ok' : 'idle'"
            >
              <template #trailing>
                <RpSwitch
                  :model-value="Boolean(minimizeToTray)"
                  label="切换关闭按钮最小化到系统托盘"
                  @update:model-value="emit('toggleMinimizeToTray')"
                />
              </template>
            </RpRow>
          </RpInsetList>

          <RpInsetList title="关于与开源合规">
            <RpRow
              :title="`RockPan 统一网盘挂载客户端 · ${appVersion || 'v2.3.0'} (Windows / Linux / Android)`"
              :subtitle="
                appCommit && appCommit !== 'unknown'
                  ? `构建提交：${appCommit} · 许可证：GNU AGPL-3.0 · 底层驱动基于 OpenList v4.2.10 公开派生分支`
                  : '许可证：GNU AGPL-3.0 · 底层驱动基于 OpenList v4.2.10 公开派生分支'
              "
            >
              <template #trailing>
                <span class="rp-settings-ver-pill rp-tabular" aria-label="当前版本">
                  {{ appVersion || 'v2.3.0' }}
                </span>
              </template>
            </RpRow>
          </RpInsetList>
        </template>

        <!-- 分组二：安全与保险箱 -->
        <template v-else-if="activeGroup === 'security'">
          <RpInsetList
            title="主密码双因子保险箱"
            footer="开启后，每次启动 RockPan 需先输入主密码解锁加密密钥才恢复自动挂载；修改主密码采用 O(1) 密匙信封重封装，主密码永不落盘。"
          >
            <RpRow
              :title="hasMasterPwd ? '主密码双因子保护：已开启' : '主密码双因子保护：未开启'"
              :subtitle="
                hasMasterPwd
                  ? '重启或手动锁定后需输入主密码解锁；也支持通过环境变量 ROCKPAN_MASTER_PASSWORD 无头解封'
                  : '当前仅依赖本机系统硬件密钥（DPAPI / Android Keystore / 0600 Keyfile）自动解锁'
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
                关闭主密码后，本机将退回仅靠当前系统登录凭据自动解锁模式。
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

          <RpInsetList title="云端防误删护栏">
            <RpRow
              title="允许在软件内删除云端文件或文件夹"
              :subtitle="
                vfsAllowDelete
                  ? '已开启（高风险）：执行删除前仍须完整输入目标名称二次确认，操作写入脱敏审计记录'
                  : '默认关闭（防误删护栏）：仅允许在文件工作区执行新建、重命名、移动与跨盘复制'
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
                  label="允许在文件工作区删除云端文件或文件夹"
                  @update:model-value="handleToggleVFSDelete"
                />
              </template>
            </RpRow>
          </RpInsetList>

          <RpInsetList
            title="换机加密迁移包（.rpbak 五域重封）"
            footer="采用 Argon2id（64 MiB / 3 轮 / 4 线程）与 AES-256-GCM(AAD) 封装全部 5 类保险箱密域（网盘凭据、透明加密口令、外链 RPC 密钥、局域网 WebDAV 凭据、设备配对码）及备份限速策略；导出/导入均强制要求 ≥12 位一次性口令，且导入失败不会污染已有配置。"
          >
            <RpRow
              title="跨设备 1 分钟无缝迁出与重封恢复"
              subtitle="在新设备先完成保险箱解锁，再导入旧机导出的 .rpbak 即可自动以新设备硬件密钥重封所有凭据"
              status-dot="ok"
            >
              <template #icon>
                <FileArchive :size="18" :stroke-width="1.6" />
              </template>
            </RpRow>

            <div class="rp-pair-panel">
              <div class="rp-vault-seg-wrap">
                <RpSegmented
                  :model-value="migTab"
                  :options="migTabOptions"
                  aria-label="选择迁移包导出或导入模式"
                  :disabled="migExportBusy || migImportBusy"
                  @update:model-value="(val) => (migTab = val as 'export' | 'import')"
                />
              </div>

              <form v-if="migTab === 'export'" class="rp-mig-form" @submit.prevent="handleExportMigrationBundle">
                <div class="rp-pair-panel__row">
                  <div class="rp-pair-panel__field">
                    <label class="rp-label" for="mig-export-pass">
                      一次性迁移口令（当前 {{ Array.from(migExportPass.trim()).length }}/12+ 位）
                    </label>
                    <input
                      id="mig-export-pass"
                      v-model="migExportPass"
                      type="password"
                      class="rp-input"
                      autocomplete="new-password"
                      placeholder="请设定至少 12 位临时高强度口令"
                      :disabled="migExportBusy"
                    />
                  </div>
                  <div class="rp-pair-panel__field">
                    <label class="rp-label" for="mig-export-confirm">确认迁移口令</label>
                    <input
                      id="mig-export-confirm"
                      v-model="migExportConfirm"
                      type="password"
                      class="rp-input"
                      autocomplete="new-password"
                      placeholder="再次输入一次性迁移口令"
                      :disabled="migExportBusy"
                    />
                  </div>
                </div>
                <div class="rp-pair-panel__actions">
                  <button
                    type="submit"
                    class="rp-btn rp-btn--primary"
                    :disabled="migExportBusy || Array.from(migExportPass.trim()).length < 12"
                  >
                    <Download :size="15" :stroke-width="1.5" />
                    <span>{{ migExportBusy ? '正在五域封装…' : '导出加密迁移包 (.rpbak)' }}</span>
                  </button>
                </div>
              </form>

              <form v-else class="rp-mig-form" @submit.prevent="handleImportMigrationBundle">
                <div class="rp-pair-panel__row">
                  <div class="rp-pair-panel__field">
                    <label class="rp-label" for="mig-import-file">选择 .rpbak 迁移文件</label>
                    <input
                      id="mig-import-file"
                      ref="migFileInputEl"
                      type="file"
                      accept=".rpbak,application/octet-stream"
                      class="rp-input"
                      :disabled="migImportBusy"
                      @change="handleMigFileChanged"
                    />
                  </div>
                  <div class="rp-pair-panel__field">
                    <label class="rp-label" for="mig-import-pass">一次性迁移解密口令（≥12 位）</label>
                    <input
                      id="mig-import-pass"
                      v-model="migImportPass"
                      type="password"
                      class="rp-input"
                      autocomplete="off"
                      placeholder="输入导出时设定的一次性迁移口令"
                      :disabled="migImportBusy"
                    />
                  </div>
                  <div class="rp-pair-panel__field">
                    <label class="rp-label" for="mig-conflict-policy">同名账号与配置冲突策略</label>
                    <select
                      id="mig-conflict-policy"
                      v-model="migConflictPolicy"
                      class="rp-select"
                      :disabled="migImportBusy"
                    >
                      <option value="skip">保留本机已有同名项（跳过冲突）</option>
                      <option value="overwrite">覆盖本机已有同名项（完整还原）</option>
                    </select>
                  </div>
                </div>

                <div v-if="migImportSummary" class="rp-mig-summary" role="status">
                  <span>
                    已还原：账号 {{ migImportSummary.accounts_restored }} 个（跳过 {{ migImportSummary.accounts_skipped }}），挂载 {{ migImportSummary.mounts_restored }} 条，备份规则 {{ migImportSummary.backups_restored }} 条，偏好 {{ migImportSummary.prefs_restored }} 项；已重封密域：{{ migImportSummary.vault_domains_sealed.join('、') || '无密文域' }}
                  </span>
                </div>

                <div class="rp-pair-panel__actions">
                  <button
                    type="submit"
                    class="rp-btn rp-btn--primary"
                    :disabled="migImportBusy || !migImportFile || Array.from(migImportPass.trim()).length < 12"
                  >
                    <Upload :size="15" :stroke-width="1.5" />
                    <span>{{ migImportBusy ? '正在校验并重封入库…' : '导入并重封到本机' }}</span>
                  </button>
                </div>
              </form>
            </div>
          </RpInsetList>

          <RpInsetList title="安全与隐私红线（默认强锁定）">
            <RpRow
              title="三层凭据加密保险箱"
              subtitle="Argon2id + 平台硬件密钥 + AES-256-GCM(AAD)，零明文落盘与日志脱敏"
              status-dot="ok"
            />
            <RpRow
              title="第三方在线令牌服务硬拦截"
              subtitle="传输层默认阻断非授权外发与明文请求；官方通道仅使用构建注入或个人授权凭据"
              status-dot="ok"
            />
            <RpRow
              title="本机回环鉴权隔离"
              :subtitle="`本机服务 (${gatewayAddr}) 与界面桥接层均绑定 127.0.0.1 并校验随机会话凭据`"
              status-dot="ok"
            />
          </RpInsetList>
        </template>

        <!-- 分组三：跨端与局域网 -->
        <template v-else-if="activeGroup === 'lan'">
          <RpInsetList
            title="跨端协同：局域网 WebDAV 与设备扫码配对"
            footer="局域网共享仅允许绑定 RFC1918 私网或 Tailscale (100.64/10) IP，须配合 ≥12 位强共享口令。"
          >
            <RpRow
              title="可信局域网 WebDAV 共享"
              :subtitle="
                lanEffectiveEnabled
                  ? `运行中：${lanStatus?.base_url}（根目录已挂载只读 ${lanStatus?.source_code_path || '/SOURCE-CODE.txt'}）`
                  : '当前仅允许本机 127.0.0.1 访问，开启后可供同局域网设备访问'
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
        </template>

        <!-- 分组四：下载与播放 -->
        <template v-else-if="activeGroup === 'external'">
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

        <!-- 分组五：系统体检与诊断 -->
        <template v-else-if="activeGroup === 'diagnostics'">
          <RpInsetList
            title="运行体检与诊断导出"
            footer="诊断包 .zip 已对所有密钥、Cookie、OAuth 令牌和完整路径进行自动脱敏，可安全用于排查问题。"
          >
            <div class="rp-diag-actions">
              <button
                v-if="fixableScript"
                type="button"
                class="rp-btn rp-btn--secondary"
                @click="copyDiagText('all', fixableScript, '全部修复命令')"
              >
                <Copy :size="15" :stroke-width="1.5" />
                <span>一键复制管理员修复脚本</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="preflightLoading"
                @click="handleRefreshDiagnostics"
              >
                <RefreshCw :size="15" :stroke-width="1.5" />
                <span>重新体检</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="probeRunning || localProbeBusy"
                @click="handleTriggerProbeRun"
              >
                <Activity :size="15" :stroke-width="1.5" />
                <span>{{ probeRunning || localProbeBusy ? '巡检中…' : '一键巡检探针' }}</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--primary"
                :disabled="diagExportBusy"
                @click="handleExportDiagnostics"
              >
                <FileArchive :size="15" :stroke-width="1.5" />
                <span>{{ diagExportBusy ? '正在打包…' : '导出脱敏诊断包 (.zip)' }}</span>
              </button>
            </div>

            <RpRow
              title="客户端运行版本"
              :subtitle="
                appCommit && appCommit !== 'unknown'
                  ? `当前内核与界面版本 ${appVersion || 'v2.3.0'}（提交 ${appCommit}）`
                  : `当前内核与界面版本 ${appVersion || 'v2.3.0'}`
              "
              status-dot="ok"
            >
              <template #trailing>
                <span class="rp-settings-ver-pill rp-tabular" aria-label="当前版本">
                  {{ appVersion || 'v2.3.0' }}
                </span>
              </template>
            </RpRow>

            <template v-if="effectivePreflight">
              <RpRow
                title="本机鉴权服务"
                :subtitle="`监听于 ${effectivePreflight.gateway_addr}（仅本机回环访问，随机会话保护）`"
                status-dot="ok"
              >
                <template #trailing>
                  <span class="rp-badge rp-badge--ok">运行中</span>
                </template>
              </RpRow>
              <RpRow
                title="网盘与本地盘符状态"
                :subtitle="`已托管 ${effectivePreflight.accounts_count} 个网盘 · 当前已开启 ${effectivePreflight.active_mounts_count} 个本地盘符`"
                :status-dot="effectivePreflight.active_mounts_count > 0 ? 'ok' : 'idle'"
              />
            </template>

            <template v-if="effectiveProbeSummary">
              <RpRow
                title="后台健康探针摘要"
                :subtitle="
                  effectiveProbeSummary.alert_count > 0
                    ? `共监测 ${effectiveProbeSummary.items.length} 个网盘，发现 ${effectiveProbeSummary.alert_count} 个异常预警`
                    : `共监测 ${effectiveProbeSummary.items.length} 个网盘，全部授权与网络连通正常`
                "
                :status-dot="effectiveProbeSummary.alert_count > 0 ? 'degraded' : 'ok'"
              />
            </template>
          </RpInsetList>

          <RpInsetList
            :title="effectivePreflight?.os === 'android' ? 'Android 挂载与保活检查' : '本机挂载前置检查'"
            footer="超过 4GB 的原盘视频可直接点击工作区右侧「外部播放」，通过本机直连流流畅拖动无需等待下载完。"
            :loading="Boolean(preflightLoading && !effectivePreflight)"
            :empty="!effectivePreflight || effectivePreflight.items.length === 0"
            empty-text="尚未获取到系统环境体检项"
          >
            <RpRow
              title="客户端运行版本"
              :subtitle="
                appCommit && appCommit !== 'unknown'
                  ? `当前内核与界面版本 ${appVersion || 'v2.3.0'}（提交 ${appCommit}）`
                  : `当前内核与界面版本 ${appVersion || 'v2.3.0'}`
              "
              status-dot="ok"
            >
              <template #trailing>
                <span class="rp-settings-ver-pill rp-tabular" aria-label="当前版本">
                  {{ appVersion || 'v2.3.0' }}
                </span>
              </template>
            </RpRow>

            <template v-if="effectivePreflight">
              <RpRow
                v-for="item in effectivePreflight.items"
                :key="item.key"
                :title="item.title"
                :subtitle="`${item.message}（当前：${item.current}｜建议：${item.recommended}）`"
                :status-dot="mapDot(item.status)"
              >
                <template #trailing>
                  <button
                    v-if="(item.status === 'error' || item.status === 'warn') && item.fix_powershell"
                    type="button"
                    class="rp-btn rp-btn--ghost"
                    :aria-label="copiedKey === item.key ? `已复制：${item.title}` : `复制命令：${item.title}`"
                    @click="copyDiagText(item.key, item.fix_powershell)"
                  >
                    <Check v-if="copiedKey === item.key" :size="16" :stroke-width="1.5" />
                    <Copy v-else :size="16" :stroke-width="1.5" />
                    <span>{{ copiedKey === item.key ? '已复制' : '复制命令' }}</span>
                  </button>
                  <span
                    v-else
                    class="rp-badge"
                    :class="item.status === 'ok' ? 'rp-badge--ok' : 'rp-badge--neutral'"
                  >
                    {{ item.status === 'ok' ? '就绪' : '正常' }}
                  </span>
                </template>
              </RpRow>
            </template>
          </RpInsetList>

          <RpInsetList
            v-if="romGuides.length > 0"
            title="Android 分机型后台保活向导（WPS / 微信文件选择不断流）"
            :footer="selectedGuide?.summary"
          >
            <div class="rp-vendor-bar" role="tablist" aria-label="选择手机厂商查看保活步骤">
              <button
                v-for="g in romGuides"
                :key="g.vendor_key"
                type="button"
                role="tab"
                class="rp-vendor-pill"
                :class="{ 'rp-vendor-pill--active': activeVendorKey === g.vendor_key }"
                :aria-selected="activeVendorKey === g.vendor_key"
                @click="activeVendorKey = g.vendor_key"
              >
                <Smartphone :size="14" :stroke-width="1.6" />
                <span>{{ g.display_name.split('（')[0] }}</span>
              </button>
            </div>

            <template v-if="selectedGuide">
              <RpRow
                v-for="(stepText, idx) in selectedGuide.steps"
                :key="`${selectedGuide.vendor_key}-${idx}`"
                :title="`第 ${idx + 1} 步`"
                :subtitle="stepText"
                status-dot="ok"
              />
              <RpRow
                v-if="hasAndroidHost"
                title="快捷跳转系统省电与自启动设置"
                :subtitle="selectedGuide.display_name"
              >
                <template #trailing>
                  <button
                    type="button"
                    class="rp-btn rp-btn--primary"
                    aria-label="打开当前手机系统省电策略设置"
                    @click="openAndroidKeepAliveSettings"
                  >
                    <ExternalLink :size="15" :stroke-width="1.5" />
                    <span>去设置</span>
                  </button>
                </template>
              </RpRow>
            </template>
          </RpInsetList>
        </template>

        <!-- 分组三：网络与代理 -->
        <template v-else-if="activeGroup === 'network'">
          <RpInsetList
            title="全局出站代理"
            footer="仅在下方勾选「走全局代理」的网盘才会经由此代理通道出站，其余网盘始终保持直连互不拖累；可选认证口令经凭据保险箱加密保存，绝不落入明文配置。"
          >
            <RpRow
              :title="proxyEnabled ? '全局出站代理：已开启' : '全局出站代理：未开启'"
              :subtitle="
                proxyEnabled
                  ? proxyEffectiveURL
                    ? `当前生效出口：${proxyEffectiveURL}`
                    : '开关已开启，请填写有效主机与端口后点击保存'
                  : '关闭后，跟随全局代理的网盘将即时切回直连并清空海外域名兜底代理'
              "
              :status-dot="proxyEnabled ? (proxyEffectiveURL ? 'ok' : 'degraded') : 'idle'"
            >
              <template #icon>
                <Globe :size="18" :stroke-width="1.6" />
              </template>
              <template #trailing>
                <RpSwitch
                  :model-value="proxyEnabled"
                  :disabled="proxyBusy"
                  label="启用全局出站代理"
                  @update:model-value="handleToggleGlobalProxy"
                />
              </template>
            </RpRow>

            <div class="rp-pair-panel">
              <div class="rp-ext-presets">
                <div class="rp-proxy-detect-head">
                  <span class="rp-label">本地代理快速探测与协议参数</span>
                  <button
                    type="button"
                    class="rp-btn rp-btn--secondary"
                    :disabled="proxyDetecting || proxyBusy"
                    @click="handleDetectGlobalProxies"
                  >
                    <Wifi :size="15" :stroke-width="1.6" />
                    <span>{{ proxyDetecting ? '探测中…' : '自动探测本机代理' }}</span>
                  </button>
                </div>
                <div v-if="detectedProxyCandidates.length > 0" class="rp-ext-presets__chips">
                  <button
                    v-for="cand in detectedProxyCandidates"
                    :key="cand.url"
                    type="button"
                    class="rp-chip-btn rp-tabular"
                    @click="applyDetectedProxyURL(cand.url)"
                  >
                    <span>{{ cand.label }}</span>
                    <span>({{ cand.latency_ms }} ms)</span>
                  </button>
                </div>
              </div>

              <div class="rp-pair-panel__row">
                <div class="rp-pair-panel__field">
                  <label class="rp-label" for="proxy-type-sel">代理协议</label>
                  <select
                    id="proxy-type-sel"
                    v-model="proxyType"
                    class="rp-select"
                    :disabled="proxyBusy"
                  >
                    <option value="http">HTTP</option>
                    <option value="https">HTTPS</option>
                    <option value="socks5">SOCKS5</option>
                    <option value="socks5h">SOCKS5H（远端解析域名）</option>
                  </select>
                </div>
                <div class="rp-pair-panel__field">
                  <label class="rp-label" for="proxy-host-in">主机地址</label>
                  <input
                    id="proxy-host-in"
                    v-model="proxyHost"
                    type="text"
                    class="rp-input rp-input--mono"
                    placeholder="例如 127.0.0.1"
                    :disabled="proxyBusy"
                  />
                </div>
                <div class="rp-pair-panel__field">
                  <label class="rp-label" for="proxy-port-in">端口</label>
                  <input
                    id="proxy-port-in"
                    v-model.number="proxyPort"
                    type="number"
                    min="1"
                    max="65535"
                    class="rp-input rp-input--mono rp-tabular"
                    :disabled="proxyBusy"
                  />
                </div>
              </div>

              <div class="rp-pair-panel__row">
                <div class="rp-pair-panel__field">
                  <label class="rp-label" for="proxy-user-in">认证用户名（可选）</label>
                  <input
                    id="proxy-user-in"
                    v-model="proxyUsername"
                    type="text"
                    class="rp-input rp-input--mono"
                    autocomplete="off"
                    placeholder="无需认证请留空"
                    :disabled="proxyBusy"
                  />
                </div>
                <div class="rp-pair-panel__field">
                  <label class="rp-label" for="proxy-pass-in">
                    认证口令（可选）
                    <span v-if="proxyHasAuthPass && !proxyClearAuthPass" class="rp-secret-badge">
                      已加密保存
                    </span>
                  </label>
                  <div class="rp-ext-secret-row">
                    <input
                      id="proxy-pass-in"
                      v-model="proxyAuthPass"
                      type="password"
                      class="rp-input rp-input--mono"
                      autocomplete="new-password"
                      :placeholder="
                        proxyHasAuthPass
                          ? '已加密留存（留空沿用原口令，输入则覆盖）'
                          : '可选，未设口令请留空'
                      "
                      :disabled="proxyBusy"
                      @input="proxyClearAuthPass = false"
                    />
                    <button
                      v-if="proxyHasAuthPass"
                      type="button"
                      class="rp-btn rp-btn--ghost"
                      :disabled="proxyBusy"
                      @click="proxyClearAuthPass = !proxyClearAuthPass"
                    >
                      {{ proxyClearAuthPass ? '撤销清空' : '清空口令' }}
                    </button>
                  </div>
                </div>
              </div>

              <div
                v-if="proxyTestResult"
                class="rp-proxy-test-box rp-tabular"
                :class="proxyTestResult.reachable ? 'rp-proxy-test-box--ok' : 'rp-proxy-test-box--err'"
                role="status"
              >
                <span>{{ proxyTestResult.message }}</span>
              </div>

              <div class="rp-pair-panel__actions">
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary"
                  :disabled="proxyTesting || proxyBusy"
                  @click="handleTestProxyConnectivity"
                >
                  <Activity :size="15" :stroke-width="1.5" />
                  <span>{{ proxyTesting ? '连通探测中…' : '测试代理连通性' }}</span>
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--primary"
                  :disabled="proxyBusy"
                  @click="handleSaveGlobalProxy"
                >
                  <Save :size="15" :stroke-width="1.5" />
                  <span>{{ proxyBusy ? '保存中…' : '保存代理与路由策略' }}</span>
                </button>
              </div>
            </div>
          </RpInsetList>

          <RpInsetList
            title="按网盘精细化路由（直连 / 全局代理）"
            footer="单个网盘也可在对应工作区右上角「网盘设置」中切换直连、跟随全局代理或独立自定义代理。"
            :empty="proxyDrives.length === 0"
            empty-text="暂无已托管网盘；添加网盘后可在此逐盘指定直连或走全局代理"
          >
            <div v-if="proxyDrives.length > 0" class="rp-diag-actions rp-proxy-route-bar">
              <span class="rp-hint rp-tabular">
                当前走全局代理网盘：{{ proxySelectedIds.length }} / {{ proxyDrives.length }} 个
              </span>
              <div class="rp-pair-panel__actions">
                <button
                  type="button"
                  class="rp-btn rp-btn--ghost"
                  :disabled="proxyBusy"
                  @click="loadProxySettings"
                >
                  <RefreshCw :size="15" :stroke-width="1.5" />
                  <span>刷新清单</span>
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--secondary"
                  :disabled="proxyBusy"
                  @click="handleResetAllDrivesDirect"
                >
                  <span>全部设为直连</span>
                </button>
              </div>
            </div>

            <RpRow
              v-for="drv in proxyDrives"
              :key="drv.drive_id"
              :title="drv.name || drv.driver_title || drv.drive_id"
              :subtitle="formatDriveProxySubtitle(drv)"
              :status-dot="
                effectiveDriveRouteMode(drv) === 'direct'
                  ? 'idle'
                  : effectiveDriveRouteMode(drv) === 'custom' || proxyEnabled
                    ? 'ok'
                    : 'degraded'
              "
            >
              <template #trailing>
                <span
                  v-if="effectiveDriveRouteMode(drv) === 'custom'"
                  class="rp-badge rp-badge--neutral"
                >
                  自定义代理
                </span>
                <span
                  v-else-if="effectiveDriveRouteMode(drv) === 'global'"
                  class="rp-badge"
                  :class="proxyEnabled ? 'rp-badge--ok' : 'rp-badge--warn'"
                >
                  {{ proxyEnabled ? '走全局代理' : '全局待开启' }}
                </span>
                <span v-else class="rp-badge rp-badge--neutral">直连</span>

                <button
                  v-if="effectiveDriveRouteMode(drv) === 'custom'"
                  type="button"
                  class="rp-btn rp-btn--ghost"
                  :disabled="proxyBusy"
                  @click="setDriveRouteDirect(drv)"
                >
                  切回直连
                </button>

                <RpSwitch
                  :model-value="effectiveDriveRouteMode(drv) === 'global'"
                  :disabled="proxyBusy"
                  :label="`切换 ${drv.name || drv.driver_title || drv.drive_id} 跟随全局代理`"
                  @update:model-value="(val) => toggleDriveGlobalProxy(drv, val)"
                />
              </template>
            </RpRow>
          </RpInsetList>
        </template>

        <!-- 分组六：高级（开发者模式） -->
        <template v-else>
          <RpInsetList
            title="开发者模式（高阶调试开关）"
            footer="日常使用保持关闭即可，通过官方网页直登、扫码或内嵌网页自动抓取会话完成连接。"
          >
            <RpRow
              title="启用开发者模式"
              :subtitle="
                localDevMode
                  ? '已开启：在「添加网盘」窗口中显示“手动填 Token / Cookie / Raw JSON”兜底入口'
                  : '默认关闭：隐藏手动抓取 Cookie、Refresh Token 与原始 JSON 调试表单'
              "
              :status-dot="localDevMode ? 'degraded' : 'idle'"
            >
              <template #icon>
                <Code2 :size="18" :stroke-width="1.6" />
              </template>
              <template #trailing>
                <RpSwitch
                  :model-value="localDevMode"
                  :disabled="devModeBusy"
                  label="切换高级开发者模式开关"
                  @update:model-value="handleToggleDeveloperMode"
                />
              </template>
            </RpRow>
          </RpInsetList>
        </template>
      </div>
    </div>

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
  margin-bottom: var(--space-4);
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

.rp-settings-layout {
  display: grid;
  grid-template-columns: 14rem minmax(0, 1fr);
  gap: var(--space-6);
  align-items: start;
}

.rp-settings-nav {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-2);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
  position: sticky;
  top: 0;
}

.rp-settings-tab {
  display: flex;
  align-items: flex-start;
  gap: var(--space-3);
  width: 100%;
  min-height: 2.75rem;
  padding: var(--space-2) var(--space-3);
  border: 1px solid transparent;
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-secondary);
  text-align: left;
  cursor: pointer;
  transition: background-color var(--dur-fast) var(--ease-press),
    color var(--dur-fast) var(--ease-press);
}

.rp-settings-tab:hover {
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
}

.rp-settings-tab--active {
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
}

.rp-settings-tab__icon {
  flex-shrink: 0;
  margin-top: 0.125rem;
}

.rp-settings-tab__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.rp-settings-tab__label {
  font-size: var(--text-subheadline);
  font-weight: 600;
}

.rp-settings-tab__desc {
  margin-top: 0.125rem;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-settings-tab--active .rp-settings-tab__desc {
  color: var(--color-accent-text);
}

.rp-settings-panel {
  min-width: 0;
}

@media (max-width: 859px) {
  .rp-settings-layout {
    grid-template-columns: minmax(0, 1fr);
    gap: var(--space-4);
  }

  .rp-settings-nav {
    position: static;
    flex-direction: row;
    overflow-x: auto;
    gap: var(--space-2);
  }

  .rp-settings-tab {
    width: auto;
    flex-shrink: 0;
    align-items: center;
  }

  .rp-settings-tab__desc {
    display: none;
  }
}

.rp-theme-select {
  width: 11rem;
}

.rp-diag-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-vendor-bar {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-vendor-pill {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  min-height: 2.25rem;
  padding: 0 var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
  font-weight: 600;
  cursor: pointer;
}

.rp-vendor-pill--active {
  border-color: var(--color-accent);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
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
  flex-wrap: wrap;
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
  color: var(--color-orange-text);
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
  color: var(--color-orange-text);
}

.rp-mig-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-mig-summary {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
  font-size: var(--text-caption);
  line-height: 1.5;
}

.rp-proxy-detect-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-proxy-test-box {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  font-size: var(--text-footnote);
  font-weight: 500;
}

.rp-proxy-test-box--ok {
  border-color: var(--color-green);
  background-color: var(--color-bg-tertiary);
  color: var(--color-green-text);
}

.rp-proxy-test-box--err {
  border-color: var(--color-red);
  background-color: var(--color-bg-tertiary);
  color: var(--color-red-text);
}

.rp-proxy-route-bar {
  justify-content: space-between;
}

.rp-settings-ver-pill {
  display: inline-flex;
  align-items: center;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
  line-height: 1.4;
  white-space: nowrap;
}
</style>
