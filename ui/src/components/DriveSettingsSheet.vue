<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import {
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
  type DriveSettingsPatchRequest,
  type ProfileSpecItem
} from '../api/client'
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

const busy = ref(false)
const detectingProxy = ref(false)
const formError = ref('')
const showDeleteConfirm = ref(false)
const deleteCancelBtn = ref<HTMLButtonElement | null>(null)

const form = reactive({
  name: '',
  letter: '',
  autoMount: false,
  readOnly: false,
  profile: 'stream',
  linkMode: 'auto',
  proxy: '',
  cryptMode: 'off' as CryptMode,
  cryptScopePrefix: '/私密保险箱',
  cryptEncryptNames: true,
  cryptPassphrase: ''
})

watch(
  () => [props.open, props.drive],
  () => {
    formError.value = ''
    showDeleteConfirm.value = false
    const d = props.drive
    if (!props.open || !d) return
    form.name = d.name || d.driver_title || ''
    form.letter = d.letter || ''
    form.autoMount = Boolean(d.auto_mount)
    form.readOnly = Boolean(d.read_only)
    form.profile = d.profile || 'stream'
    form.linkMode = d.link_mode || 'auto'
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
  },
  { immediate: true }
)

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

async function handleDetectProxy() {
  detectingProxy.value = true
  try {
    const res = await api.detectLocalProxies()
    if (res.found && res.recommended) {
      form.proxy = res.recommended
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

async function handleSave() {
  const d = props.drive
  if (!d || d.is_temp_share || busy.value) return
  formError.value = ''

  const trimmedName = form.name.trim()
  if (!trimmedName) {
    formError.value = '网盘显示名称不能为空'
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

  const patch: DriveSettingsPatchRequest = {
    name: trimmedName,
    letter: form.letter,
    auto_mount: form.autoMount,
    read_only: form.readOnly,
    profile: form.profile,
    link_mode: form.linkMode,
    proxy: form.proxy.trim(),
    crypt: {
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
      <div v-if="drive.probe?.alert_active && drive.probe?.advice?.title" class="rp-ds__alert">
        <ShieldAlert :size="16" :stroke-width="1.6" class="rp-ds__alert-icon" />
        <div class="rp-ds__alert-text">
          <strong>{{ drive.probe.advice.title }}</strong>
          <p v-if="drive.probe.advice.reasons?.length" class="rp-ds__alert-desc">
            {{ drive.probe.advice.reasons[0] }}
          </p>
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
            <label class="rp-label" for="ds-proxy">专属代理地址（可选）</label>
            <div class="rp-ds__proxy-row">
              <input
                id="ds-proxy"
                v-model="form.proxy"
                class="rp-input"
                type="text"
                placeholder="例如 http://127.0.0.1:7890"
              />
              <button
                type="button"
                class="rp-btn rp-btn--secondary"
                :disabled="detectingProxy"
                @click="handleDetectProxy"
              >
                <Wifi :size="15" :stroke-width="1.6" />
                <span>{{ detectingProxy ? '探测中…' : '自动探测' }}</span>
              </button>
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
          class="rp-btn rp-btn--danger-text"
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
  gap: var(--space-2);
}

.rp-ds__proxy-row .rp-input {
  flex: 1;
}

.rp-ds__danger-zone {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: var(--space-2);
  padding-top: var(--space-2);
  border-top: 1px solid var(--color-separator);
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

.rp-ds__err {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
  font-weight: 500;
}

@media (max-width: 600px) {
  .rp-ds__row-2 {
    grid-template-columns: 1fr;
  }
}
</style>
