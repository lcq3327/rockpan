<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import {
  Activity,
  Check,
  HardDrive,
  KeyRound,
  Lock,
  RefreshCw,
  ShieldAlert,
  Trash2,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  type DriveEntityDTO,
  type DriveProxyMode,
  type DriveSettingsPatchRequest,
  type ProfileSpecItem
} from '../api/client'
import { proxyApi, type GlobalProxySettingsDTO, type ProxyTestResponse } from '../api/proxy'
import RpSegmented, { type SegmentedOption } from './RpSegmented.vue'
import RpSheet from './RpSheet.vue'
import RpSwitch from './RpSwitch.vue'

const props = defineProps<{
  open: boolean
  drive: DriveEntityDTO | null
  freeLetters: string[]
  profiles: ProfileSpecItem[]
}>()

const emit = defineEmits<{
  close: []
  saved: [drive: DriveEntityDTO]
  deleted: [driveId: string]
  relogin: [drive: DriveEntityDTO]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

type CryptMode = 'off' | 'scope' | 'full'

const cryptModeOptions: SegmentedOption[] = [
  { value: 'off', label: '关闭' },
  { value: 'scope', label: '仅私密子目录' },
  { value: 'full', label: '整盘加密' }
]

const proxyModeOptions: SegmentedOption[] = [
  { value: 'direct', label: '直连' },
  { value: 'global', label: '跟随全局代理' },
  { value: 'custom', label: '自定义代理' }
]

const busy = ref(false)
const healingDrive = ref(false)
const mountingDrive = ref(false)
const renamingVolume = ref(false)
const detectingProxy = ref(false)
const testingCustomProxy = ref(false)
const customProxyTestResult = ref<ProxyTestResponse | null>(null)
const globalProxyInfo = ref<GlobalProxySettingsDTO | null>(null)
const formError = ref('')
const showDeleteConfirm = ref(false)
const deleteCancelBtn = ref<HTMLButtonElement | null>(null)

const form = reactive({
  name: '',
  volumeName: '',
  letter: '',
  autoMount: false,
  readOnly: false,
  profile: 'stream',
  linkMode: 'auto',
  proxyMode: 'direct' as DriveProxyMode,
  proxy: '',
  cryptMode: 'off' as CryptMode,
  cryptScopePrefix: '/私密保险箱',
  cryptEncryptNames: true,
  cryptPassphrase: ''
})

const initialSnapshot = reactive({
  volumeName: '',
  proxyMode: 'direct' as DriveProxyMode,
  proxy: '',
  cryptMode: 'off' as CryptMode,
  cryptScopePrefix: '/私密保险箱',
  cryptEncryptNames: true
})

async function refreshGlobalProxyHint() {
  try {
    const res = await proxyApi.getProxySettings()
    if (res && typeof res === 'object' && 'enabled' in res) {
      globalProxyInfo.value = {
        enabled: Boolean(res.enabled),
        type: typeof res.type === 'string' ? res.type : 'http',
        host: typeof res.host === 'string' ? res.host : '',
        port: typeof res.port === 'number' ? res.port : 0,
        username: typeof res.username === 'string' ? res.username : '',
        has_auth_pass: Boolean(res.has_auth_pass),
        proxied_drive_ids: Array.isArray(res.proxied_drive_ids) ? res.proxied_drive_ids : [],
        effective_url: typeof res.effective_url === 'string' ? res.effective_url : '',
        drives: Array.isArray(res.drives) ? res.drives : []
      }
    } else {
      globalProxyInfo.value = null
    }
  } catch {
    globalProxyInfo.value = null
  }
}

watch(
  () => [props.open, props.drive],
  () => {
    formError.value = ''
    showDeleteConfirm.value = false
    customProxyTestResult.value = null
    const d = props.drive
    if (!props.open || !d) return
    form.name = d.name || d.driver_title || ''
    form.volumeName = d.volume_name || d.name || d.driver_title || ''
    form.letter = d.letter || ''
    form.autoMount = Boolean(d.auto_mount)
    form.readOnly = Boolean(d.read_only)
    form.profile = d.profile || 'stream'
    form.linkMode = d.link_mode || 'auto'

    const resolvedMode: DriveProxyMode =
      d.proxy_mode === 'global' || d.proxy_mode === 'custom' || d.proxy_mode === 'direct'
        ? d.proxy_mode
        : d.proxy
          ? 'custom'
          : 'direct'
    form.proxyMode = resolvedMode
    form.proxy = d.proxy || ''

    if (!d.crypt?.enabled) {
      form.cryptMode = 'off'
      form.cryptScopePrefix = d.crypt?.scope_prefix || '/私密保险箱'
    } else if (d.crypt.scope_prefix) {
      form.cryptMode = 'scope'
      form.cryptScopePrefix = d.crypt.scope_prefix
    } else {
      form.cryptMode = 'full'
      form.cryptScopePrefix = '/私密保险箱'
    }
    form.cryptEncryptNames = d.crypt?.encrypt_names ?? true
    form.cryptPassphrase = ''

    initialSnapshot.volumeName = d.volume_name || ''
    initialSnapshot.proxyMode = resolvedMode
    initialSnapshot.proxy = d.proxy || ''
    initialSnapshot.cryptMode = form.cryptMode
    initialSnapshot.cryptScopePrefix = form.cryptScopePrefix
    initialSnapshot.cryptEncryptNames = form.cryptEncryptNames

    void refreshGlobalProxyHint()
  },
  { immediate: true }
)

function validateVolumeNameInput(raw: string): { value: string; error: string } {
  const cleaned = raw.replace(/^\uFEFF/, '').trim()
  if (!cleaned) {
    return { value: '', error: '本地挂载盘显示名称不能为空' }
  }
  if (Array.from(cleaned).length > 64) {
    return { value: '', error: '本地挂载盘显示名称不能超过 64 个字符' }
  }
  if (/[\\/:*?"<>|\u0000-\u001f\u007f\u200B-\u200F\u202A-\u202E\u2060\u2066-\u2069\uFEFF\uFFFD]/.test(cleaned)) {
    return { value: '', error: '本地挂载盘显示名称不能包含 \\ / : * ? " < > |、控制字符或不可见特殊字符' }
  }
  return { value: cleaned, error: '' }
}

const letterOptions = computed(() => {
  const set = new Set<string>()
  if (props.drive?.letter) set.add(props.drive.letter)
  for (const l of props.freeLetters) {
    if (l) set.add(l)
  }
  return Array.from(set).sort()
})

const selectedProfileDesc = computed(() => {
  const p = props.profiles.find((it) => it.name === form.profile)
  return p?.description || '按场景自动协调并发数、分片与直链策略。'
})

async function handleApplyVolumeName() {
  const d = props.drive
  if (!d || d.is_temp_share || renamingVolume.value || busy.value) return
  formError.value = ''

  const check = validateVolumeNameInput(form.volumeName)
  if (check.error) {
    formError.value = check.error
    return
  }

  renamingVolume.value = true
  try {
    const res = await api.patchDriveSettings(d.id, { volume_name: check.value })
    form.volumeName = res.drive.volume_name || check.value
    initialSnapshot.volumeName = res.drive.volume_name || check.value
    emit(
      'notify',
      'success',
      res.drive.mounted
        ? `已免重挂实时更新挂载盘名称为「${form.volumeName}」`
        : `已保存本地挂载盘名称「${form.volumeName}」`
    )
    emit('saved', res.drive)
  } catch (err) {
    formError.value = err instanceof Error ? err.message : '更新本地挂载盘名称失败'
  } finally {
    renamingVolume.value = false
  }
}

async function handleToggleMount() {
  const d = props.drive
  if (!d || d.is_temp_share || mountingDrive.value || busy.value) return
  formError.value = ''
  mountingDrive.value = true
  try {
    const res = await api.mountDrive(d.id, { enable: !d.mounted })
    if (res.letter) {
      form.letter = res.letter
    }
    emit(
      'notify',
      res.mounted ? 'success' : 'info',
      res.mounted
        ? `已挂载至本地盘符 ${res.letter || d.letter || ''}`
        : `已断开盘符 ${res.letter || d.letter || ''}`
    )
    emit('saved', { ...d, mounted: res.mounted, letter: res.letter || d.letter })
  } catch (err) {
    formError.value = err instanceof Error ? err.message : '切换本地盘符挂载失败'
  } finally {
    mountingDrive.value = false
  }
}

async function handleDetectProxy() {
  detectingProxy.value = true
  try {
    const res = await api.detectLocalProxies()
    if (res.found && res.recommended) {
      form.proxy = res.recommended
      form.proxyMode = 'custom'
      customProxyTestResult.value = null
      emit('notify', 'success', `已填充本机代理 ${res.recommended}`)
    } else {
      emit('notify', 'info', '未探测到活跃本机代理端口，可留空或手动填写')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '探测本机代理失败')
  } finally {
    detectingProxy.value = false
  }
}

async function handleTestCustomProxy() {
  const raw = form.proxy.trim()
  if (!raw) {
    formError.value = '请先输入自定义代理地址后再测试连通性'
    return
  }
  if (raw === initialSnapshot.proxy && raw.includes(':xxxxx@')) {
    formError.value = '当前显示为已脱敏代理口令，如需测速请重新输入完整代理地址'
    return
  }
  formError.value = ''
  testingCustomProxy.value = true
  customProxyTestResult.value = null
  try {
    const res = await proxyApi.testProxySettings({ proxy_url: raw })
    customProxyTestResult.value = res
    emit('notify', res.reachable ? 'success' : 'warn', res.message || '代理探测完成')
  } catch (err) {
    formError.value = err instanceof Error ? err.message : '自定义代理测试失败'
  } finally {
    testingCustomProxy.value = false
  }
}

async function handleSave() {
  const d = props.drive
  if (!d || d.is_temp_share || busy.value) return
  formError.value = ''

  const trimmedName = form.name.trim()
  if (!trimmedName) {
    formError.value = '网盘显示名称不能为空'
    return
  }

  const volCheck = validateVolumeNameInput(form.volumeName)
  if (volCheck.error) {
    formError.value = volCheck.error
    return
  }

  const trimmedProxy = form.proxy.trim()
  if (form.proxyMode === 'custom' && !trimmedProxy) {
    formError.value = '自定义代理模式下请填写有效的代理地址'
    return
  }

  let scopePrefix = ''
  if (form.cryptMode === 'scope') {
    const rawScope = form.cryptScopePrefix.trim()
    if (!rawScope || rawScope === '/') {
      formError.value = '私密子目录模式需填写非根路径（例如 /私密保险箱）'
      return
    }
    scopePrefix = rawScope.startsWith('/') ? rawScope : `/${rawScope}`
  }

  const cryptEnabled = form.cryptMode !== 'off'
  const pass = form.cryptPassphrase.trim()
  if (cryptEnabled) {
    if (!pass && !d.crypt?.has_passphrase) {
      formError.value = '首次开启私密保险箱必须设置至少 6 位加密口令'
      return
    }
    if (pass && pass.length < 6) {
      formError.value = '加密口令长度至少为 6 个字符'
      return
    }
  }

  const cryptChanged =
    form.cryptMode !== initialSnapshot.cryptMode ||
    form.cryptEncryptNames !== initialSnapshot.cryptEncryptNames ||
    (form.cryptMode === 'scope' && scopePrefix !== initialSnapshot.cryptScopePrefix) ||
    pass !== ''

  const patch: DriveSettingsPatchRequest = {
    name: trimmedName,
    letter: form.letter,
    auto_mount: form.autoMount,
    read_only: form.readOnly,
    profile: form.profile,
    link_mode: form.linkMode,
    proxy_mode: form.proxyMode
  }

  if (volCheck.value !== initialSnapshot.volumeName) {
    patch.volume_name = volCheck.value
  }
  if (form.proxyMode === 'custom' && trimmedProxy !== initialSnapshot.proxy) {
    patch.proxy = trimmedProxy
  }
  if (cryptChanged) {
    patch.crypt = {
      enabled: cryptEnabled,
      encrypt_names: form.cryptEncryptNames,
      scope_prefix: cryptEnabled ? scopePrefix : '',
      ...(pass ? { passphrase: pass } : {})
    }
  }

  busy.value = true
  try {
    const res = await api.patchDriveSettings(d.id, patch)
    emit('notify', 'success', `已保存「${res.drive.name}」的网盘设置`)
    emit('saved', res.drive)
    emit('close')
  } catch (err) {
    formError.value = err instanceof Error ? err.message : '保存网盘设置失败'
  } finally {
    busy.value = false
  }
}

async function openDeleteConfirmation() {
  showDeleteConfirm.value = true
  await nextTick()
  deleteCancelBtn.value?.focus()
}

async function confirmDeleteDrive() {
  const d = props.drive
  if (!d || busy.value) return
  busy.value = true
  try {
    await api.deleteDrive(d.id)
    showDeleteConfirm.value = false
    emit('notify', 'info', `已移除网盘「${d.name || d.driver_title}」`)
    emit('deleted', d.id)
    emit('close')
  } catch (err) {
    formError.value = err instanceof Error ? err.message : '移除网盘失败'
    showDeleteConfirm.value = false
  } finally {
    busy.value = false
  }
}

async function handleHealDrive() {
  if (!props.drive || healingDrive.value) return
  healingDrive.value = true
  try {
    const res = await api.healDrive(props.drive.id)
    emit('saved', props.drive)
    emit('notify', res.ok && !res.need_relogin ? 'success' : 'warn', res.message || '自愈检测完成')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '执行自愈重连失败')
  } finally {
    healingDrive.value = false
  }
}

function handleRelogin() {
  if (!props.drive) return
  const target = props.drive
  emit('close')
  emit('relogin', target)
}
</script>

<template>
  <RpSheet
    :open="open"
    :title="drive ? `${drive.name || drive.driver_title} · 设置` : '网盘设置'"
    @close="emit('close')"
  >
    <template v-if="drive">
      <div
        v-if="
          drive.probe?.alert_active ||
          drive.probe?.credential_health === 'expiring_soon' ||
          drive.probe?.credential_health === 'expired'
        "
        class="rp-ds__alert"
      >
        <ShieldAlert :size="16" :stroke-width="1.6" class="rp-ds__alert-icon" />
        <div class="rp-ds__alert-text">
          <strong>{{ drive.probe?.advice?.title || drive.probe?.credential_warning || '连接与凭据健康提醒' }}</strong>
          <p v-if="drive.probe?.credential_warning || drive.probe?.advice?.reasons?.length" class="rp-ds__alert-desc">
            {{ drive.probe?.credential_warning || drive.probe?.advice?.reasons?.[0] }}
          </p>
          <p v-if="drive.probe?.credential_age_days" class="rp-ds__alert-desc rp-tabular">
            当前凭据已使用 {{ drive.probe.credential_age_days }} 天
          </p>
          <div class="rp-ds__alert-actions">
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              :disabled="healingDrive || busy"
              @click="handleHealDrive"
            >
              <RefreshCw :size="14" :stroke-width="1.6" />
              <span>{{ healingDrive ? '自愈重连中…' : '一键自愈重连' }}</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--primary rp-btn--sm"
              :disabled="busy"
              @click="handleRelogin"
            >
              <span>立即续期重登</span>
            </button>
          </div>
        </div>
      </div>

      <template v-if="drive.is_temp_share">
        <div class="rp-ds__section">
          <h4 class="rp-ds__heading">临时分享只读挂载</h4>
          <p class="rp-ds__desc">
            此网盘为 7 天免转存只读临时挂载，当前盘符：
            <strong class="rp-tabular">{{ drive.letter || '未挂载' }}</strong>
            。支持直接预览、复制和下载，不支持更改远端设置或上传写入。
          </p>
        </div>
      </template>

      <template v-else>
        <div class="rp-ds__section">
          <h4 class="rp-ds__heading">基础与盘符</h4>
          <div class="rp-ds__field">
            <label class="rp-label" for="ds-name">显示名称</label>
            <input id="ds-name" v-model="form.name" class="rp-input" type="text" />
          </div>

          <div class="rp-ds__field">
            <label class="rp-label" for="ds-volume-name">本地挂载盘显示名称</label>
            <div class="rp-ds__proxy-row">
              <input
                id="ds-volume-name"
                v-model="form.volumeName"
                class="rp-input"
                type="text"
                maxlength="64"
                placeholder="例如 天翼云盘 - A3F9"
              />
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="renamingVolume || busy"
                @click="handleApplyVolumeName"
              >
                <Check :size="15" :stroke-width="1.6" />
                <span>{{ renamingVolume ? '应用中…' : '实时应用' }}</span>
              </button>
            </div>
            <p class="rp-hint">
              修改本地挂载磁盘显示名称可免卸载重挂实时在系统文件管理中刷新生效。
            </p>
          </div>

          <div class="rp-ds__row-2">
            <div class="rp-ds__field">
              <label class="rp-label" for="ds-letter">Windows 盘符</label>
              <select id="ds-letter" v-model="form.letter" class="rp-select rp-tabular">
                <option value="">不分配盘符</option>
                <option v-for="l in letterOptions" :key="l" :value="l">{{ l }}</option>
              </select>
            </div>
            <div class="rp-ds__field">
              <label class="rp-label" for="ds-profile">场景优化档</label>
              <select id="ds-profile" v-model="form.profile" class="rp-select">
                <option v-for="p in profiles" :key="p.name" :value="p.name">
                  {{ p.title || p.name }}
                </option>
              </select>
            </div>
          </div>
          <p class="rp-hint">{{ selectedProfileDesc }}</p>

          <div class="rp-ds__switch-row">
            <div>
              <div class="rp-ds__switch-title">本地挂载状态</div>
              <div class="rp-ds__switch-sub rp-tabular">
                {{
                  drive.mounted
                    ? `当前本地挂载状态：已挂载 ${drive.letter || '本地磁盘'}`
                    : '当前本地挂载状态：未挂载本地盘符'
                }}
              </div>
            </div>
            <button
              type="button"
              class="rp-btn"
              :class="drive.mounted ? 'rp-btn--secondary' : 'rp-btn--primary'"
              :disabled="mountingDrive || busy"
              @click="handleToggleMount"
            >
              <HardDrive :size="15" :stroke-width="1.6" />
              <span class="rp-tabular">
                {{
                  mountingDrive
                    ? '处理中…'
                    : drive.mounted
                      ? `已挂载 ${drive.letter || ''}（断开）`
                      : '立即挂载盘符'
                }}
              </span>
            </button>
          </div>

          <div class="rp-ds__switch-row">
            <div>
              <div class="rp-ds__switch-title">随程序自动挂载盘符</div>
              <div class="rp-ds__switch-sub">启动或解锁保险箱后自动连接本地盘符</div>
            </div>
            <RpSwitch v-model="form.autoMount" label="随程序自动挂载盘符" />
          </div>

          <div class="rp-ds__switch-row">
            <div>
              <div class="rp-ds__switch-title">只读保护模式</div>
              <div class="rp-ds__switch-sub">防止误删除或覆盖网盘原文件</div>
            </div>
            <RpSwitch v-model="form.readOnly" label="只读保护模式" />
          </div>
        </div>

        <div class="rp-ds__section">
          <h4 class="rp-ds__heading">
            <Lock :size="15" :stroke-width="1.7" />
            <span>私密保险箱（零知识加密）</span>
          </h4>
          <RpSegmented
            :model-value="form.cryptMode"
            :options="cryptModeOptions"
            @update:model-value="(val) => (form.cryptMode = val as CryptMode)"
          />

          <div v-if="form.cryptMode === 'scope'" class="rp-ds__field">
            <label class="rp-label" for="ds-scope">加密子目录路径</label>
            <input
              id="ds-scope"
              v-model="form.cryptScopePrefix"
              class="rp-input"
              type="text"
              placeholder="/私密保险箱"
            />
            <p class="rp-hint">仅此目录及下级文件透明加解密，网盘其余目录保持原样。</p>
          </div>

          <template v-if="form.cryptMode !== 'off'">
            <div class="rp-ds__field">
              <label class="rp-label" for="ds-pass">
                <KeyRound :size="13" :stroke-width="1.6" /> 加密口令
              </label>
              <input
                id="ds-pass"
                v-model="form.cryptPassphrase"
                class="rp-input"
                type="password"
                autocomplete="new-password"
                :placeholder="
                  drive.crypt?.has_passphrase
                    ? '已配置口令（留空则保持不变）'
                    : '请设置至少 6 位加密口令'
                "
              />
            </div>
            <div class="rp-ds__switch-row">
              <div>
                <div class="rp-ds__switch-title">同时加密文件名</div>
                <div class="rp-ds__switch-sub">云端不暴露原始文件与文件夹名称</div>
              </div>
              <RpSwitch v-model="form.cryptEncryptNames" label="同时加密文件名" />
            </div>
            <div v-if="drive.crypt?.enabled" class="rp-ds__crypt-tip" role="note">
              <span>提示：在文件工作区勾选普通文件或密区文件，点击操作栏「迁入保险箱 / 解密导出」即可后台加密迁入或解密导出。</span>
            </div>
          </template>
        </div>

        <div class="rp-ds__section">
          <h4 class="rp-ds__heading">网络与连接</h4>
          <div class="rp-ds__field">
            <label class="rp-label" for="ds-linkmode">直链策略</label>
            <select id="ds-linkmode" v-model="form.linkMode" class="rp-select">
              <option value="auto">智能匹配（推荐）</option>
              <option value="redirect">直链跳转（节省本机带宽）</option>
              <option value="proxy">本机中继代理（支持精确 ETag 与加密）</option>
            </select>
          </div>
          <div class="rp-ds__field">
            <span class="rp-label">代理通道策略</span>
            <RpSegmented
              :model-value="form.proxyMode"
              :options="proxyModeOptions"
              aria-label="选择单盘代理通道模式"
              :disabled="busy"
              @update:model-value="
                (val) => {
                  form.proxyMode = val as DriveProxyMode
                  customProxyTestResult = null
                }
              "
            />
          </div>

          <p v-if="form.proxyMode === 'direct'" class="rp-hint">
            当前网盘流量直接出站，不经过任何代理，也不受全局代理开关影响。
          </p>

          <p
            v-else-if="form.proxyMode === 'global'"
            class="rp-hint"
            :class="globalProxyInfo?.enabled && globalProxyInfo?.effective_url ? '' : 'rp-ds__warn-text'"
          >
            {{
              globalProxyInfo?.enabled && globalProxyInfo?.effective_url
                ? `将跟随全局代理出站：${globalProxyInfo.effective_url}`
                : '顶层全局代理当前未开启，本网盘将暂保持直连，直至您在「系统设置 → 网络与代理」开启全局代理。'
            }}
          </p>

          <div v-else class="rp-ds__field">
            <label class="rp-label" for="ds-proxy">专属代理地址</label>
            <div class="rp-ds__proxy-row">
              <input
                id="ds-proxy"
                v-model="form.proxy"
                class="rp-input rp-ds__input-mono"
                type="text"
                placeholder="例如 http://127.0.0.1:7890 或 socks5://127.0.0.1:10808"
                @input="customProxyTestResult = null"
              />
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="detectingProxy || busy"
                @click="handleDetectProxy"
              >
                <Wifi :size="15" :stroke-width="1.6" />
                <span>{{ detectingProxy ? '探测中…' : '自动探测' }}</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--ghost"
                :disabled="testingCustomProxy || busy"
                @click="handleTestCustomProxy"
              >
                <Activity :size="15" :stroke-width="1.6" />
                <span>{{ testingCustomProxy ? '测试中…' : '测试连通' }}</span>
              </button>
            </div>
            <div
              v-if="customProxyTestResult"
              class="rp-ds__proxy-test rp-tabular"
              :class="
                customProxyTestResult.reachable
                  ? 'rp-ds__proxy-test--ok'
                  : 'rp-ds__proxy-test--err'
              "
              role="status"
            >
              {{ customProxyTestResult.message }}
            </div>
          </div>
        </div>
      </template>

      <div class="rp-ds__danger-zone">
        <button
          v-if="!drive.is_temp_share"
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="busy"
          @click="handleRelogin"
        >
          <RefreshCw :size="15" :stroke-width="1.6" />
          <span>重新登录授权</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--danger-text rp-ds__danger-btn"
          :disabled="busy"
          @click="openDeleteConfirmation"
        >
          <Trash2 :size="15" :stroke-width="1.6" />
          <span>移除该网盘</span>
        </button>
      </div>

      <p v-if="formError" class="rp-ds__err" role="alert">{{ formError }}</p>
    </template>

    <template #footer>
      <button type="button" class="rp-btn rp-btn--ghost" :disabled="busy" @click="emit('close')">
        取消
      </button>
      <button
        v-if="drive && !drive.is_temp_share"
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="busy"
        @click="handleSave"
      >
        {{ busy ? '保存中…' : '保存设置' }}
      </button>
    </template>
  </RpSheet>

  <RpSheet
    :open="showDeleteConfirm"
    title="确认移除网盘"
    @close="showDeleteConfirm = false"
  >
    <p v-if="drive" class="rp-ds__desc">
      即将卸载盘符并从本机清除「<strong>{{ drive.name || drive.driver_title }}</strong>」的授权凭据。云端网盘内原有的文件不会被删除。
    </p>
    <template #footer>
      <button
        ref="deleteCancelBtn"
        type="button"
        class="rp-btn rp-btn--ghost"
        :disabled="busy"
        @click="showDeleteConfirm = false"
      >
        取消
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--danger-solid"
        :disabled="busy"
        @click="confirmDeleteDrive"
      >
        {{ busy ? '移除中…' : '移除该网盘' }}
      </button>
    </template>
  </RpSheet>
</template>

<style scoped>
.rp-ds__section {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-3);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-secondary);
}

.rp-ds__heading {
  margin: 0;
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-ds__desc {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-label-secondary);
  line-height: 1.5;
}

.rp-ds__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-ds__row-2 {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: var(--space-3);
}

.rp-ds__switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-ds__switch-title {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-ds__switch-sub {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-ds__proxy-row {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-ds__proxy-row .rp-input {
  flex: 1;
  min-width: 11rem;
}

.rp-ds__input-mono {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.rp-ds__warn-text {
  color: var(--color-orange-text);
}

.rp-ds__proxy-test {
  margin-top: var(--space-1);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  font-size: var(--text-footnote);
  font-weight: 500;
}

.rp-ds__proxy-test--ok {
  border: 1px solid var(--color-green);
  background-color: var(--color-bg-tertiary);
  color: var(--color-green-text);
}

.rp-ds__proxy-test--err {
  border: 1px solid var(--color-red);
  background-color: var(--color-bg-tertiary);
  color: var(--color-red-text);
}

.rp-ds__danger-zone {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-md);
  background-color: var(--color-bg-secondary);
}

.rp-ds__danger-btn {
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
}

.rp-ds__alert {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
}

.rp-ds__alert-icon {
  color: var(--color-orange-text);
  flex-shrink: 0;
  margin-top: 0.125rem;
}

.rp-ds__alert-text {
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
}

.rp-ds__alert-desc {
  margin: var(--space-1) 0 0;
  color: var(--color-label-secondary);
}

.rp-ds__alert-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  margin-top: var(--space-2);
}

.rp-ds__err {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-red);
  background-color: var(--color-bg-tertiary);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
  font-weight: 500;
}

.rp-ds__crypt-tip {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-caption);
  line-height: 1.5;
}

@media (max-width: 600px) {
  .rp-ds__row-2 {
    grid-template-columns: 1fr;
  }
}
</style>
