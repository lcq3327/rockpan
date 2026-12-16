<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import {
  AlertCircle,
  ArrowDown,
  ArrowRight,
  ArrowUp,
  CheckCircle2,
  Loader2,
  Plus,
  RefreshCw,
  RotateCcw,
  Trash2
} from 'lucide-vue-next'
import {
  p5Api,
  type BatchRenamePreviewItemDTO,
  type BatchRenameRuleDTO,
  type BatchRenameRuleType
} from '../api/p5'
import RpSheet from './RpSheet.vue'

interface EditableRule {
  uid: number
  type: BatchRenameRuleType
  find: string
  replace: string
  use_regex: boolean
  ignore_case: boolean
  prefix: string
  suffix: string
  start: number
  step: number
  pad_width: number
  case_mode: 'lower' | 'upper' | 'title' | 'ext_lower'
}

const props = defineProps<{
  open: boolean
  driveId: string
  paths: string[]
}>()

const emit = defineEmits<{
  close: []
  executed: [payload: { batchId: string; renamedCount: number }]
  rolledBack: [payload: { batchId: string; restoredCount: number }]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

let nextRuleUid = 1
function createDefaultRule(type: BatchRenameRuleType): EditableRule {
  return {
    uid: nextRuleUid++,
    type,
    find: '',
    replace: '',
    use_regex: false,
    ignore_case: false,
    prefix: '',
    suffix: type === 'sequence' ? '_{num:03}' : '',
    start: 1,
    step: 1,
    pad_width: 3,
    case_mode: 'lower'
  }
}

const ruleTypeOptions: Array<{ value: BatchRenameRuleType; label: string }> = [
  { value: 'replace', label: '查找与替换' },
  { value: 'affix', label: '添加前后缀' },
  { value: 'trim', label: '清理首尾与多余空格' },
  { value: 'sequence', label: '自然序递增编号' },
  { value: 'episode', label: '剧集规范化 (SxxExx)' },
  { value: 'case', label: '统一大小写' }
]

const newRuleType = ref<BatchRenameRuleType>('affix')
const rules = ref<EditableRule[]>([createDefaultRule('replace')])

const previewItems = ref<BatchRenamePreviewItemDTO[]>([])
const hasConflict = ref(false)
const previewLoading = ref(false)
const submitting = ref(false)
const rollingBack = ref(false)
const errorMsg = ref('')
const lastBatchId = ref('')
const lastRenamedCount = ref(0)
const rollbackDoneMsg = ref('')
const executedDone = ref(false)

let previewTimer: number | null = null
let previewSeq = 0

function clearPreviewTimer() {
  if (previewTimer !== null) {
    window.clearTimeout(previewTimer)
    previewTimer = null
  }
}

onUnmounted(() => {
  clearPreviewTimer()
})

function serializeRules(): BatchRenameRuleDTO[] {
  return rules.value.map((r): BatchRenameRuleDTO => {
    switch (r.type) {
      case 'replace':
        return {
          type: 'replace',
          find: r.find,
          replace: r.replace,
          use_regex: r.use_regex,
          ignore_case: r.ignore_case
        }
      case 'affix':
        return {
          type: 'affix',
          prefix: r.prefix,
          suffix: r.suffix
        }
      case 'trim':
        return { type: 'trim' }
      case 'sequence':
        return {
          type: 'sequence',
          prefix: r.prefix,
          suffix: r.suffix,
          start: Number.isFinite(r.start) && r.start > 0 ? Math.floor(r.start) : 1,
          step: Number.isFinite(r.step) && r.step > 0 ? Math.floor(r.step) : 1,
          pad_width: Number.isFinite(r.pad_width) && r.pad_width > 0 ? Math.floor(r.pad_width) : 3
        }
      case 'episode':
        return { type: 'episode' }
      case 'case':
        return {
          type: 'case',
          case_mode: r.case_mode
        }
    }
  })
}

const changedCount = computed(
  () => previewItems.value.filter((item) => item.status === 'ok').length
)

const conflictCount = computed(
  () =>
    previewItems.value.filter(
      (item) =>
        item.status === 'conflict_existing' ||
        item.status === 'conflict_duplicate' ||
        item.status === 'invalid_char'
    ).length
)

const canExecute = computed(
  () =>
    props.open &&
    Boolean(props.driveId) &&
    props.paths.length > 0 &&
    !previewLoading.value &&
    !submitting.value &&
    !rollingBack.value &&
    !executedDone.value &&
    !hasConflict.value &&
    changedCount.value > 0
)

async function refreshPreview() {
  if (!props.open || !props.driveId || props.paths.length === 0) {
    previewItems.value = []
    hasConflict.value = false
    return
  }
  const seq = ++previewSeq
  previewLoading.value = true
  errorMsg.value = ''
  try {
    const res = await p5Api.previewBatchRename(props.driveId, {
      paths: props.paths,
      rules: serializeRules()
    })
    if (seq !== previewSeq) return
    previewItems.value = Array.isArray(res.items) ? res.items : []
    hasConflict.value = Boolean(res.has_conflict)
  } catch (err) {
    if (seq !== previewSeq) return
    previewItems.value = []
    hasConflict.value = false
    errorMsg.value = err instanceof Error ? err.message : '生成重命名预览失败'
  } finally {
    if (seq === previewSeq) {
      previewLoading.value = false
    }
  }
}

function schedulePreview() {
  clearPreviewTimer()
  if (!props.open || executedDone.value) return
  previewTimer = window.setTimeout(() => {
    void refreshPreview()
  }, 220)
}

watch(
  () => [props.open, props.driveId, props.paths] as const,
  ([isOpen]) => {
    clearPreviewTimer()
    if (!isOpen) return
    errorMsg.value = ''
    lastBatchId.value = ''
    lastRenamedCount.value = 0
    rollbackDoneMsg.value = ''
    executedDone.value = false
    if (rules.value.length === 0) {
      rules.value = [createDefaultRule('replace')]
    }
    void refreshPreview()
  },
  { immediate: true }
)

watch(
  rules,
  () => {
    if (executedDone.value) return
    schedulePreview()
  },
  { deep: true }
)

function addRule() {
  if (executedDone.value) {
    executedDone.value = false
    rollbackDoneMsg.value = ''
  }
  rules.value.push(createDefaultRule(newRuleType.value))
}

function removeRule(idx: number) {
  if (rules.value.length <= 1) return
  rules.value.splice(idx, 1)
}

function moveRule(idx: number, delta: -1 | 1) {
  const next = idx + delta
  if (next < 0 || next >= rules.value.length) return
  const list = [...rules.value]
  const cur = list[idx]
  const target = list[next]
  if (!cur || !target) return
  list[idx] = target
  list[next] = cur
  rules.value = list
}

function ruleTitle(type: BatchRenameRuleType): string {
  return ruleTypeOptions.find((o) => o.value === type)?.label ?? type
}

function statusBadgeText(status: BatchRenamePreviewItemDTO['status']): string {
  switch (status) {
    case 'ok':
      return '将重命名'
    case 'unchanged':
      return '无变化'
    case 'conflict_existing':
      return '目标已存在'
    case 'conflict_duplicate':
      return '批内重名冲突'
    case 'invalid_char':
      return '非法文件名'
    default:
      return status
  }
}

function statusBadgeClass(status: BatchRenamePreviewItemDTO['status']): string {
  switch (status) {
    case 'ok':
      return 'rp-badge--ok'
    case 'unchanged':
      return 'rp-badge--neutral'
    case 'conflict_existing':
    case 'conflict_duplicate':
    case 'invalid_char':
      return 'rp-badge--err'
    default:
      return 'rp-badge--warn'
  }
}

async function handleExecute() {
  if (!canExecute.value) return
  clearPreviewTimer()
  submitting.value = true
  errorMsg.value = ''
  rollbackDoneMsg.value = ''
  try {
    const res = await p5Api.executeBatchRename(props.driveId, {
      paths: props.paths,
      rules: serializeRules()
    })
    lastBatchId.value = res.batch_id || ''
    lastRenamedCount.value = res.renamed_count || 0
    executedDone.value = true
    emit('notify', 'success', `批量重命名完成（共更新 ${res.renamed_count} 项）`)
    emit('executed', {
      batchId: res.batch_id || '',
      renamedCount: res.renamed_count || 0
    })
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '执行批量重命名失败'
    await refreshPreview()
  } finally {
    submitting.value = false
  }
}

async function handleRollback() {
  if (!lastBatchId.value || rollingBack.value || submitting.value) return
  const targetBatch = lastBatchId.value
  rollingBack.value = true
  errorMsg.value = ''
  try {
    const res = await p5Api.rollbackBatchRename(props.driveId, targetBatch)
    lastBatchId.value = ''
    executedDone.value = false
    rollbackDoneMsg.value = `已一键撤销批次 ${targetBatch}（恢复 ${res.restored_count} 项原文件名）`
    emit('notify', 'success', rollbackDoneMsg.value)
    emit('rolledBack', {
      batchId: targetBatch,
      restoredCount: res.restored_count
    })
    await refreshPreview()
  } catch (err) {
    errorMsg.value = err instanceof Error ? err.message : '一键回滚失败，可能原名称已被外部文件占用'
  } finally {
    rollingBack.value = false
  }
}
</script>

<template>
  <RpSheet
    :open="open"
    title="批量重命名规则引擎"
    @close="!submitting && !rollingBack && emit('close')"
  >
    <div class="rp-bren">
      <div class="rp-bren__top-bar">
        <span class="rp-bren__count rp-tabular">
          已选 {{ paths.length }} 项
        </span>
        <div class="rp-bren__add-group">
          <label class="rp-bren__sr-only" for="rp-bren-new-rule">选择要添加的规则类型</label>
          <select
            id="rp-bren-new-rule"
            v-model="newRuleType"
            class="rp-select rp-bren__add-select"
            :disabled="submitting || rollingBack"
          >
            <option v-for="opt in ruleTypeOptions" :key="opt.value" :value="opt.value">
              {{ opt.label }}
            </option>
          </select>
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            :disabled="submitting || rollingBack"
            @click="addRule"
          >
            <Plus :size="14" :stroke-width="1.8" />
            <span>添加规则</span>
          </button>
        </div>
      </div>

      <div class="rp-bren__rules" aria-label="重命名规则编排列表">
        <div v-for="(rule, idx) in rules" :key="rule.uid" class="rp-bren__rule-card">
          <div class="rp-bren__rule-head">
            <div class="rp-bren__rule-meta">
              <span class="rp-bren__step-idx rp-tabular">{{ idx + 1 }}</span>
              <label class="rp-bren__sr-only" :for="`rp-bren-type-${rule.uid}`">
                第 {{ idx + 1 }} 条规则类型
              </label>
              <select
                :id="`rp-bren-type-${rule.uid}`"
                v-model="rule.type"
                class="rp-select rp-bren__type-select"
                :disabled="executedDone || submitting"
              >
                <option v-for="opt in ruleTypeOptions" :key="opt.value" :value="opt.value">
                  {{ opt.label }}
                </option>
              </select>
            </div>
            <div class="rp-bren__rule-actions">
              <button
                type="button"
                class="rp-btn rp-btn--ghost rp-btn--sm"
                :aria-label="`上移规则 ${idx + 1}: ${ruleTitle(rule.type)}`"
                :disabled="idx === 0 || executedDone || submitting"
                @click="moveRule(idx, -1)"
              >
                <ArrowUp :size="13" :stroke-width="1.8" />
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--ghost rp-btn--sm"
                :aria-label="`下移规则 ${idx + 1}: ${ruleTitle(rule.type)}`"
                :disabled="idx === rules.length - 1 || executedDone || submitting"
                @click="moveRule(idx, 1)"
              >
                <ArrowDown :size="13" :stroke-width="1.8" />
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--danger-text rp-btn--sm"
                :aria-label="`删除规则 ${idx + 1}: ${ruleTitle(rule.type)}`"
                :disabled="rules.length <= 1 || executedDone || submitting"
                @click="removeRule(idx)"
              >
                <Trash2 :size="13" :stroke-width="1.8" />
              </button>
            </div>
          </div>

          <div v-if="rule.type === 'replace'" class="rp-bren__grid">
            <div>
              <label class="rp-label" :for="`rp-bren-find-${rule.uid}`">查找内容</label>
              <input
                :id="`rp-bren-find-${rule.uid}`"
                v-model="rule.find"
                type="text"
                class="rp-input rp-bren__mono"
                placeholder="输入字面文本或正则表达式"
                :disabled="executedDone || submitting"
              />
            </div>
            <div>
              <label class="rp-label" :for="`rp-bren-repl-${rule.uid}`">替换为</label>
              <input
                :id="`rp-bren-repl-${rule.uid}`"
                v-model="rule.replace"
                type="text"
                class="rp-input rp-bren__mono"
                placeholder="留空表示删除匹配内容"
                :disabled="executedDone || submitting"
              />
            </div>
            <div class="rp-bren__checks">
              <label class="rp-bren__check">
                <input
                  v-model="rule.use_regex"
                  type="checkbox"
                  :disabled="executedDone || submitting"
                />
                <span>正则表达式</span>
              </label>
              <label class="rp-bren__check">
                <input
                  v-model="rule.ignore_case"
                  type="checkbox"
                  :disabled="executedDone || submitting"
                />
                <span>忽略大小写</span>
              </label>
            </div>
          </div>

          <div v-else-if="rule.type === 'affix'" class="rp-bren__grid">
            <div>
              <label class="rp-label" :for="`rp-bren-pre-${rule.uid}`">前缀</label>
              <input
                :id="`rp-bren-pre-${rule.uid}`"
                v-model="rule.prefix"
                type="text"
                class="rp-input rp-bren__mono"
                placeholder="添加到文件名前"
                :disabled="executedDone || submitting"
              />
            </div>
            <div>
              <label class="rp-label" :for="`rp-bren-suf-${rule.uid}`">后缀（保留扩展名）</label>
              <input
                :id="`rp-bren-suf-${rule.uid}`"
                v-model="rule.suffix"
                type="text"
                class="rp-input rp-bren__mono"
                placeholder="添加到扩展名之前"
                :disabled="executedDone || submitting"
              />
            </div>
          </div>

          <div v-else-if="rule.type === 'trim'" class="rp-hint">
            自动清理文件名主体的首尾空白字符，并将连续多个空格折叠为单个空格。
          </div>

          <div v-else-if="rule.type === 'sequence'" class="rp-bren__grid">
            <div>
              <label class="rp-label" :for="`rp-bren-seq-pre-${rule.uid}`">前缀模板</label>
              <input
                :id="`rp-bren-seq-pre-${rule.uid}`"
                v-model="rule.prefix"
                type="text"
                class="rp-input rp-bren__mono"
                placeholder="如 {num:03}_"
                :disabled="executedDone || submitting"
              />
            </div>
            <div>
              <label class="rp-label" :for="`rp-bren-seq-suf-${rule.uid}`">后缀模板</label>
              <input
                :id="`rp-bren-seq-suf-${rule.uid}`"
                v-model="rule.suffix"
                type="text"
                class="rp-input rp-bren__mono"
                placeholder="如 _{num:03}"
                :disabled="executedDone || submitting"
              />
            </div>
            <div class="rp-bren__seq-nums">
              <div>
                <label class="rp-label" :for="`rp-bren-seq-start-${rule.uid}`">起始值</label>
                <input
                  :id="`rp-bren-seq-start-${rule.uid}`"
                  v-model.number="rule.start"
                  type="number"
                  min="1"
                  class="rp-input rp-tabular"
                  :disabled="executedDone || submitting"
                />
              </div>
              <div>
                <label class="rp-label" :for="`rp-bren-seq-step-${rule.uid}`">步长</label>
                <input
                  :id="`rp-bren-seq-step-${rule.uid}`"
                  v-model.number="rule.step"
                  type="number"
                  min="1"
                  class="rp-input rp-tabular"
                  :disabled="executedDone || submitting"
                />
              </div>
              <div>
                <label class="rp-label" :for="`rp-bren-seq-pad-${rule.uid}`">补零宽度</label>
                <input
                  :id="`rp-bren-seq-pad-${rule.uid}`"
                  v-model.number="rule.pad_width"
                  type="number"
                  min="1"
                  max="8"
                  class="rp-input rp-tabular"
                  :disabled="executedDone || submitting"
                />
              </div>
            </div>
          </div>

          <div v-else-if="rule.type === 'episode'" class="rp-hint">
            自动识别 EP01 / E1 / 第1集 / S1E2 / [01] 等集数标记并统一规范为 S01E01 格式。
          </div>

          <div v-else-if="rule.type === 'case'">
            <label class="rp-label" :for="`rp-bren-case-${rule.uid}`">大小写模式</label>
            <select
              :id="`rp-bren-case-${rule.uid}`"
              v-model="rule.case_mode"
              class="rp-select"
              :disabled="executedDone || submitting"
            >
              <option value="lower">文件名主体全小写 (lower)</option>
              <option value="upper">文件名主体全大写 (upper)</option>
              <option value="title">单词首字母大写 (title)</option>
              <option value="ext_lower">仅扩展名转小写 (ext_lower)</option>
            </select>
          </div>
        </div>
      </div>

      <div v-if="lastBatchId" class="rp-bren__banner rp-bren__banner--ok" role="status">
        <div class="rp-bren__banner-body">
          <CheckCircle2 :size="16" :stroke-width="1.8" />
          <span>
            已成功重命名 {{ lastRenamedCount }} 项（批次 {{ lastBatchId }}）。若发现有误，可立即一键恢复。
          </span>
        </div>
        <button
          type="button"
          class="rp-btn rp-btn--secondary rp-btn--sm"
          :disabled="rollingBack"
          @click="handleRollback"
        >
          <Loader2 v-if="rollingBack" :size="14" class="rp-bren__spin" />
          <RotateCcw v-else :size="14" :stroke-width="1.8" />
          <span>{{ rollingBack ? '回滚中…' : '一键回滚' }}</span>
        </button>
      </div>

      <div v-else-if="rollbackDoneMsg" class="rp-bren__banner rp-bren__banner--ok" role="status">
        <div class="rp-bren__banner-body">
          <CheckCircle2 :size="16" :stroke-width="1.8" />
          <span>{{ rollbackDoneMsg }}</span>
        </div>
      </div>

      <div v-if="errorMsg" class="rp-bren__banner rp-bren__banner--err" role="alert">
        <div class="rp-bren__banner-body">
          <AlertCircle :size="16" :stroke-width="1.8" />
          <span>{{ errorMsg }}</span>
        </div>
      </div>

      <div v-if="hasConflict" class="rp-bren__banner rp-bren__banner--err" role="alert">
        <div class="rp-bren__banner-body">
          <AlertCircle :size="16" :stroke-width="1.8" />
          <span>
            检测到 {{ conflictCount }} 处重名或非法字符冲突，已阻止执行覆盖，请调整规则后再提交。
          </span>
        </div>
      </div>

      <div class="rp-bren__preview">
        <div class="rp-bren__preview-head">
          <span class="rp-label rp-bren__preview-title">
            实时对照预览（将修改 {{ changedCount }} / {{ previewItems.length }} 项）
          </span>
          <button
            type="button"
            class="rp-btn rp-btn--ghost rp-btn--sm"
            :disabled="previewLoading || executedDone"
            @click="refreshPreview"
          >
            <RefreshCw :size="13" :stroke-width="1.8" :class="{ 'rp-bren__spin': previewLoading }" />
            <span>刷新预览</span>
          </button>
        </div>

        <div v-if="previewLoading && previewItems.length === 0" class="rp-bren__empty">
          <Loader2 :size="16" class="rp-bren__spin" />
          <span>正在计算重命名预览…</span>
        </div>
        <div v-else-if="previewItems.length === 0" class="rp-bren__empty">
          暂无可预览的文件项。
        </div>
        <div v-else class="rp-bren__list">
          <div
            v-for="item in previewItems"
            :key="item.src_path"
            class="rp-bren__row"
            :class="{
              'is-changed': item.status === 'ok',
              'is-conflict':
                item.status === 'conflict_existing' ||
                item.status === 'conflict_duplicate' ||
                item.status === 'invalid_char'
            }"
          >
            <div class="rp-bren__row-names">
              <span class="rp-bren__name rp-bren__name--src" :title="item.src_path">
                {{ item.src_name }}
              </span>
              <ArrowRight :size="13" :stroke-width="1.7" class="rp-bren__arrow" />
              <span
                class="rp-bren__name rp-bren__name--dst"
                :class="{ 'is-accent': item.status === 'ok' }"
                :title="item.dst_path"
              >
                {{ item.dst_name }}
              </span>
            </div>
            <div class="rp-bren__row-meta">
              <span class="rp-badge" :class="statusBadgeClass(item.status)">
                {{ statusBadgeText(item.status) }}
              </span>
              <span v-if="item.reason" class="rp-bren__reason">{{ item.reason }}</span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <template #footer>
      <button
        type="button"
        class="rp-btn rp-btn--subtle"
        :disabled="submitting || rollingBack"
        @click="emit('close')"
      >
        关闭
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="!canExecute"
        @click="handleExecute"
      >
        <Loader2 v-if="submitting" :size="15" class="rp-bren__spin" />
        <span>
          {{
            submitting
              ? '正在安全重命名…'
              : executedDone
                ? '本批已执行'
                : `确认重命名 (${changedCount})`
          }}
        </span>
      </button>
    </template>
  </RpSheet>
</template>

<style scoped>
.rp-bren {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-bren__sr-only {
  position: absolute;
  width: 1px;
  height: 1px;
  padding: 0;
  margin: -1px;
  overflow: hidden;
  clip: rect(0, 0, 0, 0);
  white-space: nowrap;
  border: 0;
}

.rp-bren__top-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-bren__count {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-bren__add-group {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-bren__add-select {
  width: auto;
  min-height: 2rem;
  font-size: var(--text-footnote);
}

.rp-bren__rules {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-bren__rule-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-bren__rule-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-bren__rule-meta {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex: 1;
  min-width: 0;
}

.rp-bren__step-idx {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 1.5rem;
  height: 1.5rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-footnote);
  font-weight: 600;
}

.rp-bren__type-select {
  min-height: 2rem;
  font-size: var(--text-footnote);
  font-weight: 600;
}

.rp-bren__rule-actions {
  display: flex;
  align-items: center;
  gap: var(--space-1);
}

.rp-bren__grid {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-bren__seq-nums {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: var(--space-2);
}

.rp-bren__checks {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-3);
}

.rp-bren__check {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
  cursor: pointer;
}

.rp-bren__mono {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.rp-bren__banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  font-size: var(--text-footnote);
}

.rp-bren__banner-body {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex: 1;
  min-width: 0;
}

.rp-bren__banner--ok {
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
}

.rp-bren__banner--err {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-bren__preview {
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  overflow: hidden;
}

.rp-bren__preview-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-bren__preview-title {
  margin-bottom: 0;
}

.rp-bren__list {
  max-height: 15rem;
  overflow-y: auto;
  display: flex;
  flex-direction: column;
}

.rp-bren__row {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-2) var(--space-3);
  border-bottom: 1px solid var(--color-separator);
}

.rp-bren__row:last-child {
  border-bottom: none;
}

.rp-bren__row.is-changed {
  background-color: var(--color-bg-active);
}

.rp-bren__row.is-conflict {
  background-color: var(--color-red-tint);
}

.rp-bren__row-names {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.rp-bren__name {
  min-width: 0;
  word-break: break-all;
}

.rp-bren__name--src {
  color: var(--color-label-secondary);
}

.rp-bren__name--dst {
  color: var(--color-label-primary);
  font-weight: 600;
}

.rp-bren__name--dst.is-accent {
  color: var(--color-accent-text);
}

.rp-bren__arrow {
  flex-shrink: 0;
  color: var(--color-label-tertiary);
}

.rp-bren__row-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-bren__reason {
  font-size: var(--text-caption);
  color: var(--color-red-text);
}

.rp-bren__empty {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: var(--space-2);
  padding: var(--space-4);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-bren__spin {
  animation: rp-bren-spin 1s linear infinite;
}

@keyframes rp-bren-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
