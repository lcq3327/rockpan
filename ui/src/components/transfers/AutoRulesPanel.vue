<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import {
  FolderOpen,
  Lock,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  ShieldAlert,
  Trash2,
  Wifi
} from 'lucide-vue-next'
import {
  formatByteSize,
  formatTimestampSec,
  requestJSON,
  type DriveEntityDTO
} from '../../api/client'
import { p5Api, type AutoRuleDTO } from '../../api/p5'
import RpFileBrowserSheet, { type BrowserSelectedResult } from '../RpFileBrowserSheet.vue'
import RpInsetList from '../RpInsetList.vue'
import RpRow from '../RpRow.vue'
import RpSegmented, { type SegmentedOption } from '../RpSegmented.vue'
import RpSheet from '../RpSheet.vue'
import RpSwitch from '../RpSwitch.vue'

interface AutoRuleMatchItem {
  name: string
  source_path: string
  target_path?: string
  size: number
  mod_time: number
  age_sec: number
  matched: boolean
  queued: boolean
  skipped: boolean
  skip_reason?: string
  task_id?: string
}

interface AutoRuleRunResult {
  rule_id: string
  run_id?: string
  dry_run: boolean
  status: string
  matched_count: number
  queued_count: number
  skipped_count: number
  batch_id?: string
  summary_msg: string
  items: AutoRuleMatchItem[]
}

const props = defineProps<{
  drives: DriveEntityDTO[]
  allowDelete: boolean
}>()

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const rules = ref<AutoRuleDTO[]>([])
const loading = ref(false)
const busy = ref(false)
const showEditSheet = ref(false)
const dryRunPreview = ref<{ rule: AutoRuleDTO; result: AutoRuleRunResult } | null>(null)
const pendingDeleteId = ref('')

const writableDrives = computed(() =>
  props.drives.filter((d) => !d.is_temp_share && !d.read_only)
)

const encryptedDrives = computed(() => writableDrives.value.filter((d) => d.crypt?.enabled))

const sourceKindOptions: SegmentedOption[] = [
  { value: 'local', label: '本地文件夹 → 云盘' },
  { value: 'cloud', label: '云盘目录 → 云盘' }
]

const actionOptions: SegmentedOption[] = [
  { value: 'copy_to', label: '复制到目标' },
  { value: 'move_to', label: '移动到目标' },
  { value: 'encrypt_in', label: '加密送入保险箱' }
]

const cronPresets = [
  { value: '*/15 * * * *', label: '每 15 分钟 (*/15 * * * *)' },
  { value: '*/30 * * * *', label: '每 30 分钟 (*/30 * * * *)' },
  { value: '0 * * * *', label: '每小时整点 (0 * * * *)' },
  { value: '0 */6 * * *', label: '每 6 小时 (0 */6 * * *)' },
  { value: '0 2 * * *', label: '每天凌晨 2 点 (0 2 * * *)' },
  { value: 'custom', label: '自定义 Cron 表达式' }
]

const form = reactive({
  id: '',
  name: '',
  sourceKind: 'local' as 'local' | 'cloud',
  sourceAccountId: '',
  sourceDir: '',
  targetAccountId: '',
  targetDir: '',
  action: 'copy_to' as 'copy_to' | 'move_to' | 'encrypt_in',
  matchExtsText: '',
  matchRegex: '',
  minBytes: 0,
  maxBytes: 0,
  minAgeSec: 60,
  cronPreset: '*/30 * * * *',
  scheduleCron: '*/30 * * * *',
  wifiOnly: false,
  enabled: true
})

type PickerTarget = 'rule-local-src' | 'rule-cloud-src' | 'rule-target'

const picker = reactive<{
  open: boolean
  target: PickerTarget
  source: 'local' | 'vfs'
  initialPath: string
  title: string
  confirmLabel: string
}>({
  open: false,
  target: 'rule-local-src',
  source: 'local',
  initialPath: '',
  title: '',
  confirmLabel: ''
})

onMounted(() => {
  void loadRules()
})

function driveLabel(accId: string): string {
  const d = props.drives.find((item) => item.id === accId)
  if (d) return d.name || d.driver_title || d.driver
  return accId || '未指定网盘'
}

function actionLabel(action: AutoRuleDTO['action']): string {
  switch (action) {
    case 'copy_to':
      return '复制归档'
    case 'move_to':
      return '移动归档'
    case 'encrypt_in':
      return '加密送入保险箱'
  }
}

function ruleSubtitle(rule: AutoRuleDTO): string {
  const srcText =
    rule.source_kind === 'local'
      ? `本地 ${rule.source_dir}`
      : `${driveLabel(rule.source_account_id)} ${rule.source_dir}`
  const dstText = `${driveLabel(rule.target_account_id)} ${rule.target_dir}`
  const parts = [`${srcText} → ${dstText}`]
  if (rule.match_exts?.length) {
    parts.push(`后缀 ${rule.match_exts.join(',')}`)
  }
  if (rule.match_regex) {
    parts.push(`正则 /${rule.match_regex}/`)
  }
  if (rule.last_run_at > 0) {
    parts.push(`上次运行 ${formatTimestampSec(rule.last_run_at)}`)
  }
  return parts.join(' · ')
}

async function loadRules() {
  loading.value = true
  try {
    const res = await p5Api.listAutoRules()
    rules.value = Array.isArray(res?.rules) ? res.rules : []
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '加载自动化整理规则失败')
  } finally {
    loading.value = false
  }
}

function defaultTargetDirForDrive(accId: string, action: AutoRuleDTO['action']): string {
  const d = props.drives.find((item) => item.id === accId)
  if (action === 'encrypt_in' && d?.crypt?.enabled) {
    const scope = (d.crypt.scope_prefix || '').trim()
    return scope ? `${scope}/自动加密归档` : '/自动加密归档'
  }
  return '/自动整理'
}

function openCreateRule() {
  const firstId = writableDrives.value[0]?.id || ''
  const secondId = writableDrives.value[1]?.id || firstId
  form.id = ''
  form.name = ''
  form.sourceKind = 'local'
  form.sourceAccountId = firstId
  form.sourceDir = ''
  form.targetAccountId = secondId
  form.action = 'copy_to'
  form.targetDir = defaultTargetDirForDrive(secondId, 'copy_to')
  form.matchExtsText = ''
  form.matchRegex = ''
  form.minBytes = 0
  form.maxBytes = 0
  form.minAgeSec = 60
  form.cronPreset = '*/30 * * * *'
  form.scheduleCron = '*/30 * * * *'
  form.wifiOnly = false
  form.enabled = true
  showEditSheet.value = true
}

function openEditRule(rule: AutoRuleDTO) {
  const known = ['*/15 * * * *', '*/30 * * * *', '0 * * * *', '0 */6 * * *', '0 2 * * *']
  form.id = rule.id
  form.name = rule.name
  form.sourceKind = rule.source_kind
  form.sourceAccountId = rule.source_account_id || writableDrives.value[0]?.id || ''
  form.sourceDir = rule.source_dir
  form.targetAccountId = rule.target_account_id
  form.targetDir = rule.target_dir
  form.action = rule.action
  form.matchExtsText = (rule.match_exts || []).join(', ')
  form.matchRegex = rule.match_regex || ''
  form.minBytes = rule.min_bytes || 0
  form.maxBytes = rule.max_bytes || 0
  form.minAgeSec = rule.min_age_sec ?? 60
  form.cronPreset = known.includes(rule.schedule_cron) ? rule.schedule_cron : 'custom'
  form.scheduleCron = rule.schedule_cron || '*/30 * * * *'
  form.wifiOnly = Boolean(rule.wifi_only)
  form.enabled = Boolean(rule.enabled)
  showEditSheet.value = true
}

function handleActionChange(val: string) {
  const next = val as 'copy_to' | 'move_to' | 'encrypt_in'
  form.action = next
  if (next === 'encrypt_in' && encryptedDrives.value.length > 0) {
    const curIsEnc = encryptedDrives.value.some((d) => d.id === form.targetAccountId)
    if (!curIsEnc) {
      form.targetAccountId = encryptedDrives.value[0].id
    }
    form.targetDir = defaultTargetDirForDrive(form.targetAccountId, 'encrypt_in')
  }
}

function handleCronPresetChange() {
  if (form.cronPreset !== 'custom') {
    form.scheduleCron = form.cronPreset
  }
}

function openPicker(target: PickerTarget) {
  picker.target = target
  if (target === 'rule-local-src') {
    picker.source = 'local'
    picker.initialPath = form.sourceDir.trim()
    picker.title = '选择本地扫描源目录'
    picker.confirmLabel = '以此本地目录为源'
  } else if (target === 'rule-cloud-src') {
    picker.source = 'vfs'
    picker.initialPath = form.sourceDir.trim().startsWith('/') ? form.sourceDir.trim() : '/'
    picker.title = '选择云端扫描源目录'
    picker.confirmLabel = '以此云端目录为源'
  } else {
    picker.source = 'vfs'
    picker.initialPath = form.targetDir.trim().startsWith('/') ? form.targetDir.trim() : '/'
    picker.title = '选择整理目标云端目录'
    picker.confirmLabel = '使用此目标目录'
  }
  picker.open = true
}

function handlePickerConfirm(res: BrowserSelectedResult) {
  picker.open = false
  if (picker.target === 'rule-local-src') {
    form.sourceDir = res.currentPath
  } else if (picker.target === 'rule-cloud-src') {
    form.sourceDir = res.currentPath
    if (res.accountId) form.sourceAccountId = res.accountId
  } else {
    form.targetDir = res.currentPath
    if (res.accountId) form.targetAccountId = res.accountId
  }
}

function parseExtsInput(raw: string): string[] {
  return raw
    .split(/[,，\s]+/)
    .map((s) => s.trim())
    .filter(Boolean)
}

async function saveRule() {
  if (!form.name.trim()) {
    emit('notify', 'warn', '请填写整理规则名称')
    return
  }
  if (!form.sourceDir.trim()) {
    emit('notify', 'warn', '请填写或选择待扫描源目录')
    return
  }
  if (!form.targetAccountId || !form.targetDir.trim()) {
    emit('notify', 'warn', '请选择目标网盘与目标目录')
    return
  }
  const cronExpr =
    form.cronPreset === 'custom' ? form.scheduleCron.trim() : form.cronPreset
  const payload = {
    name: form.name.trim(),
    source_kind: form.sourceKind,
    source_account_id: form.sourceKind === 'cloud' ? form.sourceAccountId : '',
    source_dir: form.sourceDir.trim(),
    target_account_id: form.targetAccountId,
    target_dir: form.targetDir.trim(),
    action: form.action,
    match_exts: parseExtsInput(form.matchExtsText),
    match_regex: form.matchRegex.trim(),
    min_bytes: Number(form.minBytes) || 0,
    max_bytes: Number(form.maxBytes) || 0,
    min_age_sec: Number(form.minAgeSec) || 0,
    schedule_cron: cronExpr,
    wifi_only: form.wifiOnly,
    enabled: form.enabled
  }

  busy.value = true
  try {
    if (form.id) {
      await requestJSON(`/api/auto-rules/${encodeURIComponent(form.id)}`, {
        method: 'PATCH',
        body: JSON.stringify(payload)
      })
      emit('notify', 'success', `已更新整理规则「${payload.name}」`)
    } else {
      await requestJSON('/api/auto-rules', {
        method: 'POST',
        body: JSON.stringify(payload)
      })
      emit('notify', 'success', `已创建整理规则「${payload.name}」`)
    }
    showEditSheet.value = false
    await loadRules()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存自动化整理规则失败')
  } finally {
    busy.value = false
  }
}

async function toggleRuleEnabled(rule: AutoRuleDTO, enabled: boolean) {
  if (busy.value) return
  busy.value = true
  try {
    await requestJSON(`/api/auto-rules/${encodeURIComponent(rule.id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ enabled })
    })
    rule.enabled = enabled
    emit('notify', 'info', `${enabled ? '已启用' : '已暂停'}整理规则「${rule.name}」`)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新规则状态失败')
  } finally {
    busy.value = false
  }
}

async function runDryRun(rule: AutoRuleDTO) {
  if (busy.value) return
  busy.value = true
  try {
    const res = await requestJSON<AutoRuleRunResult>(
      `/api/auto-rules/${encodeURIComponent(rule.id)}/dry-run`,
      {
        method: 'POST',
        body: JSON.stringify({})
      }
    )
    dryRunPreview.value = { rule, result: res }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '规则预演 (Dry-Run) 失败')
  } finally {
    busy.value = false
  }
}

async function runRuleNow(rule: AutoRuleDTO) {
  if (busy.value) return
  if (rule.action === 'move_to' && !props.allowDelete) {
    emit('notify', 'warn', 'move_to 规则需要开启系统设置中的「云端删除保护开关」')
    return
  }
  busy.value = true
  try {
    const res = await requestJSON<AutoRuleRunResult>(
      `/api/auto-rules/${encodeURIComponent(rule.id)}/run`,
      {
        method: 'POST',
        body: JSON.stringify({})
      }
    )
    dryRunPreview.value = null
    const tone = res.status === 'skipped_network' ? 'warn' : 'success'
    emit('notify', tone, res.summary_msg || `规则「${rule.name}」执行完成`)
    await loadRules()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '立即执行整理规则失败')
  } finally {
    busy.value = false
  }
}

async function deleteRule(rule: AutoRuleDTO) {
  if (busy.value) return
  busy.value = true
  try {
    await requestJSON(`/api/auto-rules/${encodeURIComponent(rule.id)}`, {
      method: 'DELETE'
    })
    pendingDeleteId.value = ''
    emit('notify', 'info', `已删除整理规则「${rule.name}」`)
    await loadRules()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '删除整理规则失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="rp-ar-panel" aria-label="自动化整理规则引擎">
    <header class="rp-ar-panel__head">
      <div>
        <h2 class="rp-ar-panel__title">自动化整理规则引擎</h2>
        <p class="rp-ar-panel__sub">
          按后缀、正则、体积与驻留稳定期自动归档，支持预演 (Dry-Run) 与加密送入私密保险箱
        </p>
      </div>
      <div class="rp-ar-panel__head-btns">
        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-btn--sm"
          :disabled="loading || busy"
          @click="loadRules"
        >
          <RefreshCw :size="14" :stroke-width="1.5" :class="{ 'rp-ar-spin': loading }" />
          <span>刷新</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary rp-btn--sm"
          :disabled="busy || writableDrives.length === 0"
          @click="openCreateRule"
        >
          <Plus :size="14" :stroke-width="1.5" />
          <span>新建整理规则</span>
        </button>
      </div>
    </header>

    <RpInsetList
      :loading="loading && rules.length === 0"
      :empty="rules.length === 0"
      empty-text="尚未创建自动化整理规则 — 点击右上角「新建整理规则」配置定时归档或加密入库"
      footer="硬性稳定期守卫：刚修改且未满 min_age_sec 的文件在预演与实盘执行中均会被安全跳过，避免抢搬未写完临时文件。"
    >
      <RpRow
        v-for="rule in rules"
        :key="rule.id"
        :title="rule.name"
        :subtitle="ruleSubtitle(rule)"
        :status-dot="rule.enabled ? 'ok' : undefined"
      >
        <template #trailing>
          <div class="rp-ar-row-trailing">
            <div class="rp-ar-badges">
              <span
                class="rp-badge"
                :class="
                  rule.action === 'encrypt_in'
                    ? 'rp-badge--ok'
                    : rule.action === 'move_to'
                      ? 'rp-badge--warn'
                      : 'rp-badge--neutral'
                "
              >
                <Lock v-if="rule.action === 'encrypt_in'" :size="11" :stroke-width="1.5" />
                <span>{{ actionLabel(rule.action) }}</span>
              </span>
              <span class="rp-badge rp-badge--neutral rp-tabular">
                {{ rule.schedule_cron }}
              </span>
              <span class="rp-badge rp-badge--neutral rp-tabular">
                稳定期 {{ rule.min_age_sec }}s
              </span>
              <span v-if="rule.wifi_only" class="rp-badge rp-badge--warn">
                <Wifi :size="11" :stroke-width="1.5" />
                <span>仅 Wi-Fi</span>
              </span>
            </div>

            <div class="rp-ar-actions">
              <RpSwitch
                :model-value="rule.enabled"
                :disabled="busy"
                :label="`启用规则 ${rule.name}`"
                @update:model-value="(val) => toggleRuleEnabled(rule, val)"
              />
              <button
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                :disabled="busy"
                @click="runDryRun(rule)"
              >
                <span>预演 (Dry-Run)</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--primary rp-btn--sm"
                :disabled="busy || (rule.action === 'move_to' && !allowDelete)"
                @click="runRuleNow(rule)"
              >
                <Play :size="13" :stroke-width="1.5" />
                <span>立即执行</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--ghost rp-btn--sm"
                :disabled="busy"
                @click="openEditRule(rule)"
              >
                <Pencil :size="13" :stroke-width="1.5" />
                <span>编辑</span>
              </button>
              <button
                v-if="pendingDeleteId !== rule.id"
                type="button"
                class="rp-btn rp-btn--danger-text rp-btn--sm"
                :disabled="busy"
                @click="pendingDeleteId = rule.id"
              >
                <Trash2 :size="13" :stroke-width="1.5" />
                <span>删除</span>
              </button>
              <template v-else>
                <button
                  type="button"
                  class="rp-btn rp-btn--danger-solid rp-btn--sm"
                  :disabled="busy"
                  @click="deleteRule(rule)"
                >
                  确认删除
                </button>
                <button
                  type="button"
                  class="rp-btn rp-btn--ghost rp-btn--sm"
                  @click="pendingDeleteId = ''"
                >
                  取消
                </button>
              </template>
            </div>
          </div>
        </template>
      </RpRow>
    </RpInsetList>

    <!-- 新建 / 编辑自动化整理规则 Sheet -->
    <RpSheet
      :open="showEditSheet"
      :title="form.id ? '编辑自动化整理规则' : '新建自动化整理规则'"
      @close="showEditSheet = false"
    >
      <div class="rp-ar-form">
        <div>
          <label class="rp-label" for="ar-name">规则名称</label>
          <input
            id="ar-name"
            v-model="form.name"
            class="rp-input"
            placeholder="例如：下载目录视频自动归档"
          />
        </div>

        <div>
          <div class="rp-label">扫描源位置</div>
          <RpSegmented
            :model-value="form.sourceKind"
            :options="sourceKindOptions"
            aria-label="选择扫描源类型"
            @update:model-value="(val) => (form.sourceKind = val as 'local' | 'cloud')"
          />
        </div>

        <template v-if="form.sourceKind === 'local'">
          <div>
            <label class="rp-label" for="ar-local-src">本地源目录路径</label>
            <div class="rp-ar-picker-row">
              <input
                id="ar-local-src"
                v-model="form.sourceDir"
                class="rp-input"
                placeholder="输入本地绝对路径或点击浏览选择"
              />
              <button
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                @click="openPicker('rule-local-src')"
              >
                <FolderOpen :size="14" :stroke-width="1.5" />
                <span>浏览…</span>
              </button>
            </div>
          </div>
        </template>

        <template v-else>
          <div>
            <label class="rp-label" for="ar-src-drive">源网盘</label>
            <select id="ar-src-drive" v-model="form.sourceAccountId" class="rp-select">
              <option v-for="d in writableDrives" :key="d.id" :value="d.id">
                {{ d.name || d.driver_title || d.driver }}
              </option>
            </select>
          </div>
          <div>
            <label class="rp-label" for="ar-cloud-src">源云端目录</label>
            <div class="rp-ar-picker-row">
              <input
                id="ar-cloud-src"
                v-model="form.sourceDir"
                class="rp-input"
                placeholder="例如：/待整理 或点击右侧浏览"
              />
              <button
                type="button"
                class="rp-btn rp-btn--secondary rp-btn--sm"
                @click="openPicker('rule-cloud-src')"
              >
                <FolderOpen :size="14" :stroke-width="1.5" />
                <span>浏览…</span>
              </button>
            </div>
          </div>
        </template>

        <div>
          <div class="rp-label">执行动作</div>
          <RpSegmented
            :model-value="form.action"
            :options="actionOptions"
            aria-label="选择整理执行动作"
            @update:model-value="handleActionChange"
          />
          <div v-if="form.action === 'move_to' && !allowDelete" class="rp-ar-warn" role="status">
            <ShieldAlert :size="14" :stroke-width="1.5" />
            <span>当前「云端删除保护开关」未开启，立即执行 move_to 时会被安全守卫拦截。</span>
          </div>
          <div v-if="form.action === 'encrypt_in'" class="rp-hint">
            目标目录必须位于已启用「私密保险箱」加密作用域的网盘路径内。
          </div>
        </div>

        <div>
          <label class="rp-label" for="ar-dst-drive">目标网盘</label>
          <select id="ar-dst-drive" v-model="form.targetAccountId" class="rp-select">
            <option
              v-for="d in form.action === 'encrypt_in' && encryptedDrives.length > 0 ? encryptedDrives : writableDrives"
              :key="d.id"
              :value="d.id"
            >
              {{ d.name || d.driver_title || d.driver }}{{ d.crypt?.enabled ? ' (已开启加密)' : '' }}
            </option>
          </select>
        </div>

        <div>
          <label class="rp-label" for="ar-dst-dir">目标云端目录</label>
          <div class="rp-ar-picker-row">
            <input
              id="ar-dst-dir"
              v-model="form.targetDir"
              class="rp-input"
              placeholder="例如：/自动归档 或点击浏览选择"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              @click="openPicker('rule-target')"
            >
              <FolderOpen :size="14" :stroke-width="1.5" />
              <span>浏览…</span>
            </button>
          </div>
        </div>

        <div class="rp-ar-grid-2">
          <div>
            <label class="rp-label" for="ar-exts">匹配扩展名（逗号分隔，留空不限）</label>
            <input
              id="ar-exts"
              v-model="form.matchExtsText"
              class="rp-input"
              placeholder="例如：.jpg, .png, .mp4"
            />
          </div>
          <div>
            <label class="rp-label" for="ar-regex">文件名正则（可选）</label>
            <input
              id="ar-regex"
              v-model="form.matchRegex"
              class="rp-input rp-ar-mono"
              placeholder="例如：^IMG_\d+"
            />
          </div>
        </div>

        <div class="rp-ar-grid-3">
          <div>
            <label class="rp-label" for="ar-min-bytes">最小字节数 (0=不限)</label>
            <input
              id="ar-min-bytes"
              v-model.number="form.minBytes"
              type="number"
              min="0"
              class="rp-input rp-tabular"
            />
          </div>
          <div>
            <label class="rp-label" for="ar-max-bytes">最大字节数 (0=不限)</label>
            <input
              id="ar-max-bytes"
              v-model.number="form.maxBytes"
              type="number"
              min="0"
              class="rp-input rp-tabular"
            />
          </div>
          <div>
            <label class="rp-label" for="ar-min-age">稳定驻留秒数</label>
            <input
              id="ar-min-age"
              v-model.number="form.minAgeSec"
              type="number"
              min="0"
              class="rp-input rp-tabular"
            />
          </div>
        </div>

        <div>
          <label class="rp-label" for="ar-cron-preset">定时调度计划 (Cron)</label>
          <select
            id="ar-cron-preset"
            v-model="form.cronPreset"
            class="rp-select"
            @change="handleCronPresetChange"
          >
            <option v-for="p in cronPresets" :key="p.value" :value="p.value">
              {{ p.label }}
            </option>
          </select>
          <input
            v-if="form.cronPreset === 'custom'"
            v-model="form.scheduleCron"
            class="rp-input rp-tabular rp-ar-cron-custom"
            aria-label="自定义 Cron 表达式"
            placeholder="例如：*/20 * * * *"
          />
        </div>

        <div class="rp-ar-toggle-row">
          <div>
            <div class="rp-label">仅在非计费 Wi-Fi 下自动运行</div>
            <div class="rp-hint">蜂窝或计费网络下自动跳过执行并记录 skipped_network</div>
          </div>
          <RpSwitch v-model="form.wifiOnly" label="仅 Wi-Fi 执行" />
        </div>

        <div class="rp-ar-toggle-row">
          <div>
            <div class="rp-label">启用规则</div>
            <div class="rp-hint">停用后不参与自动定时调度，仍支持手动预演</div>
          </div>
          <RpSwitch v-model="form.enabled" label="启用自动整理规则" />
        </div>
      </div>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showEditSheet = false">
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="saveRule"
        >
          {{ form.id ? '保存修改' : '创建规则' }}
        </button>
      </template>
    </RpSheet>

    <!-- 预演 (Dry-Run) 结果预览 Sheet -->
    <RpSheet
      :open="Boolean(dryRunPreview)"
      :title="dryRunPreview ? `预演预览 · ${dryRunPreview.rule.name}` : '预演预览'"
      @close="dryRunPreview = null"
    >
      <template v-if="dryRunPreview">
        <div class="rp-ar-dry-summary">
          <div class="rp-ar-dry-stat">
            <span class="rp-ar-dry-stat__k">规则命中</span>
            <strong class="rp-ar-dry-stat__v rp-tabular">{{ dryRunPreview.result.matched_count }}</strong>
          </div>
          <div class="rp-ar-dry-stat">
            <span class="rp-ar-dry-stat__k">待执行</span>
            <strong class="rp-ar-dry-stat__v rp-tabular">
              {{ dryRunPreview.result.matched_count - dryRunPreview.result.skipped_count }}
            </strong>
          </div>
          <div class="rp-ar-dry-stat">
            <span class="rp-ar-dry-stat__k">已跳过</span>
            <strong class="rp-ar-dry-stat__v rp-tabular">{{ dryRunPreview.result.skipped_count }}</strong>
          </div>
        </div>

        <div class="rp-hint">{{ dryRunPreview.result.summary_msg }}</div>

        <div v-if="dryRunPreview.result.items.length === 0" class="rp-ar-dry-empty">
          当前源目录下没有命中该规则条件的文件。
        </div>

        <div v-else class="rp-ar-dry-list">
          <article
            v-for="item in dryRunPreview.result.items"
            :key="item.source_path"
            class="rp-ar-dry-item"
          >
            <div class="rp-ar-dry-item__top">
              <span class="rp-ar-dry-item__name">{{ item.name }}</span>
              <span
                class="rp-badge"
                :class="item.skipped ? 'rp-badge--warn' : 'rp-badge--ok'"
              >
                {{
                  item.skip_reason === 'min_age_not_reached'
                    ? '未达稳定期跳过'
                    : item.skipped
                      ? item.skip_reason || '已跳过'
                      : '就绪可执行'
                }}
              </span>
            </div>
            <div class="rp-ar-dry-item__meta rp-tabular">
              <span>{{ formatByteSize(item.size) }}</span>
              <span>·</span>
              <span>驻留 {{ item.age_sec }}s</span>
              <span v-if="item.target_path">· → {{ item.target_path }}</span>
            </div>
          </article>
        </div>
      </template>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="dryRunPreview = null">
          关闭
        </button>
        <button
          v-if="dryRunPreview"
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="
            busy ||
            dryRunPreview.result.matched_count - dryRunPreview.result.skipped_count <= 0 ||
            (dryRunPreview.rule.action === 'move_to' && !allowDelete)
          "
          @click="runRuleNow(dryRunPreview.rule)"
        >
          <Play :size="14" :stroke-width="1.5" />
          <span>立即执行</span>
        </button>
      </template>
    </RpSheet>

    <RpFileBrowserSheet
      :open="picker.open"
      :source="picker.source"
      mode="dir"
      :initial-path="picker.initialPath"
      :title="picker.title"
      :confirm-label="picker.confirmLabel"
      @close="picker.open = false"
      @confirm="handlePickerConfirm"
    />
  </section>
</template>

<style scoped>
.rp-ar-panel {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-ar-panel__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-ar-panel__title {
  margin: 0;
  font-size: var(--text-title-3);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-ar-panel__sub {
  margin: var(--space-1) 0 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-ar-panel__head-btns {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-ar-row-trailing {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: var(--space-2);
}

.rp-ar-badges {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-1);
}

.rp-ar-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-ar-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-ar-picker-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-ar-grid-2 {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: var(--space-3);
}

.rp-ar-grid-3 {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--space-2);
}

.rp-ar-mono {
  font-family: var(--font-mono);
}

.rp-ar-cron-custom {
  margin-top: var(--space-2);
}

.rp-ar-toggle-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-ar-warn {
  margin-top: var(--space-2);
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-ar-dry-summary {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--space-2);
}

.rp-ar-dry-stat {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-ar-dry-stat__k {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-ar-dry-stat__v {
  font-size: var(--text-title-3);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-ar-dry-empty {
  padding: var(--space-6) var(--space-3);
  text-align: center;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-ar-dry-list {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  max-height: 20rem;
  overflow-y: auto;
}

.rp-ar-dry-item {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-ar-dry-item__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-ar-dry-item__name {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
  word-break: break-word;
}

.rp-ar-dry-item__meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  word-break: break-all;
}

.rp-ar-spin {
  animation: rp-ar-rotate 1s linear infinite;
}

@keyframes rp-ar-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 767px) {
  .rp-ar-row-trailing {
    align-items: flex-start;
  }

  .rp-ar-grid-2,
  .rp-ar-grid-3 {
    grid-template-columns: 1fr;
  }
}
</style>
