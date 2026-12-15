<script setup lang="ts">
import { ref, watch } from 'vue'
import { AlertCircle, CheckCircle2, RefreshCw, RotateCcw } from 'lucide-vue-next'
import { api, formatTimestampSec, type OpLogItem } from '../api/client'
import RpSheet from './RpSheet.vue'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  close: []
  retried: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const loading = ref(false)
const errorText = ref('')
const items = ref<OpLogItem[]>([])
const total = ref(0)
const statusFilter = ref('')
const opTypeFilter = ref('')
const retryingId = ref<number | null>(null)

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      void loadOpLogs()
    }
  },
  { immediate: true }
)

watch([statusFilter, opTypeFilter], () => {
  if (props.open) {
    void loadOpLogs()
  }
})

async function loadOpLogs() {
  loading.value = true
  errorText.value = ''
  try {
    const res = await api.listOpLogs({
      status: statusFilter.value || undefined,
      op_type: opTypeFilter.value || undefined,
      limit: 60
    })
    items.value = Array.isArray(res?.items) ? res.items : []
    total.value = typeof res?.total === 'number' ? res.total : items.value.length
  } catch (err) {
    items.value = []
    total.value = 0
    errorText.value = err instanceof Error ? err.message : '读取批量操作日志失败'
  } finally {
    loading.value = false
  }
}

async function handleRetry(item: OpLogItem) {
  if (retryingId.value !== null) return
  retryingId.value = item.id
  try {
    const res = await api.retryOpLog(item.id)
    if (res?.item) {
      items.value = items.value.map((row) => (row.id === item.id ? res.item! : row))
    } else {
      await loadOpLogs()
    }
    emit('notify', 'success', `操作 #${item.id} 重试成功`)
    emit('retried')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : `操作 #${item.id} 重试失败`)
    await loadOpLogs()
  } finally {
    retryingId.value = null
  }
}

function opTypeLabel(op: string): string {
  switch (op) {
    case 'copy':
      return '跨盘/同盘复制'
    case 'move':
      return '移动'
    case 'rename':
      return '重命名'
    case 'mkdir':
      return '新建文件夹'
    case 'delete':
      return '云端删除'
    case 'backup':
      return '备份执行'
    default:
      return op
  }
}

function statusLabel(st: string): string {
  switch (st) {
    case 'ok':
      return '成功'
    case 'failed':
      return '失败'
    case 'skipped':
      return '已跳过'
    default:
      return st
  }
}
</script>

<template>
  <RpSheet :open="open" title="批量操作记录与失败重试" @close="emit('close')">
    <div class="rp-oplog">
      <div class="rp-oplog__notice" role="note">
        <span>
          审计日志默认保留 90 天并自动清理；为保障云端数据安全，不提供高风险跨盘自动撤销，仅支持按失败记录单条重试。
        </span>
      </div>

      <div class="rp-oplog__filters">
        <select v-model="statusFilter" class="rp-select rp-oplog__select" aria-label="按状态筛选操作日志">
          <option value="">全部状态</option>
          <option value="failed">仅失败项</option>
          <option value="ok">仅成功项</option>
          <option value="skipped">仅跳过项</option>
        </select>

        <select v-model="opTypeFilter" class="rp-select rp-oplog__select" aria-label="按操作类型筛选操作日志">
          <option value="">全部操作</option>
          <option value="copy">复制</option>
          <option value="move">移动</option>
          <option value="rename">重命名</option>
          <option value="mkdir">新建目录</option>
          <option value="delete">删除</option>
          <option value="backup">备份</option>
        </select>

        <button
          type="button"
          class="rp-btn rp-btn--ghost rp-oplog__refresh"
          :disabled="loading"
          @click="loadOpLogs"
        >
          <RefreshCw :size="14" :stroke-width="1.6" :class="{ 'rp-oplog__spin': loading }" />
          <span>刷新</span>
        </button>

        <span class="rp-oplog__total rp-tabular">共 {{ total }} 条</span>
      </div>

      <div v-if="errorText" class="rp-oplog__error" role="alert">
        <AlertCircle :size="15" :stroke-width="1.6" />
        <span>{{ errorText }}</span>
      </div>

      <div v-else-if="loading && items.length === 0" class="rp-oplog__empty">
        正在加载操作记录…
      </div>

      <div v-else-if="items.length === 0" class="rp-oplog__empty">
        当前筛选条件下暂无云端批量操作记录。
      </div>

      <div v-else class="rp-oplog__list">
        <article v-for="item in items" :key="item.id" class="rp-oplog__row">
          <div class="rp-oplog__row-top">
            <div class="rp-oplog__row-title">
              <span class="rp-oplog__op">{{ opTypeLabel(item.op_type) }}</span>
              <span
                class="rp-oplog__status"
                :class="`rp-oplog__status--${item.status}`"
              >
                <CheckCircle2 v-if="item.status === 'ok'" :size="12" :stroke-width="1.8" />
                <AlertCircle v-else-if="item.status === 'failed'" :size="12" :stroke-width="1.8" />
                <span>{{ statusLabel(item.status) }}</span>
              </span>
              <span class="rp-oplog__batch">批次 {{ item.batch_id }}</span>
            </div>
            <span class="rp-oplog__time rp-tabular">{{ formatTimestampSec(item.ts) }}</span>
          </div>

          <div class="rp-oplog__paths">
            <span class="rp-oplog__path">源：{{ item.src_path || '--' }}</span>
            <span v-if="item.dst_path" class="rp-oplog__path">目标：{{ item.dst_path }}</span>
          </div>

          <div v-if="item.err_msg || item.status === 'failed'" class="rp-oplog__row-foot">
            <span v-if="item.err_msg" class="rp-oplog__err-msg">{{ item.err_msg }}</span>
            <span v-else class="rp-oplog__err-msg">执行异常，可尝试重新执行</span>

            <button
              v-if="item.status === 'failed' && item.op_type !== 'backup'"
              type="button"
              class="rp-btn rp-btn--secondary rp-oplog__retry-btn"
              :disabled="retryingId !== null"
              @click="handleRetry(item)"
            >
              <RotateCcw :size="13" :stroke-width="1.6" />
              <span>{{ retryingId === item.id ? '重试中…' : '重试该项' }}</span>
            </button>
          </div>
        </article>
      </div>
    </div>

    <template #footer>
      <button type="button" class="rp-btn rp-btn--ghost" @click="emit('close')">
        关闭
      </button>
    </template>
  </RpSheet>
</template>

<style scoped>
.rp-oplog {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-oplog__notice {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
  color: var(--color-label-secondary-high);
  font-size: var(--text-caption);
  line-height: 1.5;
}

.rp-oplog__filters {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-oplog__select {
  width: auto;
  min-height: 2.125rem;
  font-size: var(--text-footnote);
}

.rp-oplog__refresh {
  min-height: 2.125rem;
  padding: 0 var(--space-2);
  font-size: var(--text-footnote);
}

.rp-oplog__total {
  margin-left: auto;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary-high);
}

.rp-oplog__error {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
}

.rp-oplog__empty {
  padding: var(--space-6) var(--space-3);
  text-align: center;
  color: var(--color-label-secondary);
  font-size: var(--text-footnote);
}

.rp-oplog__list {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  max-height: 24rem;
  overflow-y: auto;
}

.rp-oplog__row {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-oplog__row-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  flex-wrap: wrap;
}

.rp-oplog__row-title {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  flex-wrap: wrap;
}

.rp-oplog__op {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-oplog__status {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  font-size: var(--text-caption);
  font-weight: 600;
}

.rp-oplog__status--ok {
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
}

.rp-oplog__status--failed {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-oplog__status--skipped {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-oplog__batch {
  font-size: var(--text-caption);
  color: var(--color-label-secondary-high);
}

.rp-oplog__time {
  font-size: var(--text-caption);
  color: var(--color-label-secondary-high);
}

.rp-oplog__paths {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.rp-oplog__path {
  font-size: var(--text-caption);
  color: var(--color-label-secondary-high);
  word-break: break-all;
}

.rp-oplog__row-foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  margin-top: var(--space-1);
}

.rp-oplog__err-msg {
  font-size: var(--text-caption);
  color: var(--color-red-text);
  word-break: break-word;
}

.rp-oplog__retry-btn {
  min-height: 1.875rem;
  padding: 0 var(--space-2);
  font-size: var(--text-caption);
  flex-shrink: 0;
}

.rp-oplog__spin {
  animation: rp-oplog-rotate 1s linear infinite;
}

@keyframes rp-oplog-rotate {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
