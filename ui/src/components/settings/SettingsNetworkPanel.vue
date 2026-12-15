<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Activity, Globe, RefreshCw, Save, Wifi } from 'lucide-vue-next'
import { api } from '../../api/client'
import {
  proxyApi,
  type DriveProxyRouteDTO,
  type ProxyProtocolType,
  type ProxyTestResponse
} from '../../api/proxy'
import RpInsetList from '../RpInsetList.vue'
import RpRow from '../RpRow.vue'
import RpSwitch from '../RpSwitch.vue'

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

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

onMounted(() => {
  void loadProxySettings()
})
</script>

<template>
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

.rp-diag-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-proxy-route-bar {
  justify-content: space-between;
}

.rp-hint {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}
</style>
