<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Lock, Loader2, ShieldCheck, Unlock, X } from 'lucide-vue-next'
import {
  api,
  type CryptMigrateResponse,
  type DriveEntityDTO
} from '../api/client'
import RpSwitch from './RpSwitch.vue'

const props = defineProps<{
  open: boolean
  direction: 'encrypt_in' | 'decrypt_out'
  sourceDrive: DriveEntityDTO
  sourcePaths: string[]
  drives: DriveEntityDTO[]
  allowDelete: boolean
}>()

const emit = defineEmits<{
  close: []
  submitted: [res: CryptMigrateResponse]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const targetDriveId = ref(props.sourceDrive.id)
const targetDir = ref('')
const onConflict = ref<'rename' | 'skip' | 'overwrite'>('rename')
const deleteSource = ref(false)
const submitting = ref(false)
const errMsg = ref('')

const candidateDrives = computed(() => {
  if (props.direction === 'encrypt_in') {
    const enabled = props.drives.filter((d) => !d.is_temp_share && !d.is_union_pool && !d.read_only && d.crypt?.enabled)
    return enabled.length > 0 ? enabled : [props.sourceDrive]
  }
  const writable = props.drives.filter((d) => {
    if (d.is_temp_share || d.is_union_pool || d.read_only) return false
    if (d.crypt?.enabled && !(d.crypt.scope_prefix || '').trim()) return false
    return true
  })
  return writable.length > 0 ? writable : [props.sourceDrive]
})

const selectedTargetDrive = computed(
  () =>
    candidateDrives.value.find((d) => d.id === targetDriveId.value) ??
    candidateDrives.value[0] ??
    props.sourceDrive
)

function defaultTargetDirFor(drive: DriveEntityDTO, dir: 'encrypt_in' | 'decrypt_out'): string {
  if (dir === 'encrypt_in') {
    const sp = (drive.crypt?.scope_prefix || '').trim()
    return sp || '/'
  }
  return drive.id === props.sourceDrive.id ? '/解密导出' : '/'
}

watch(
  () => [props.open, props.direction, props.sourceDrive.id],
  () => {
    if (!props.open) return
    errMsg.value = ''
    submitting.value = false
    deleteSource.value = false
    const first = candidateDrives.value.find((d) => d.id === props.sourceDrive.id) ?? candidateDrives.value[0]
    targetDriveId.value = first?.id || props.sourceDrive.id
    targetDir.value = defaultTargetDirFor(selectedTargetDrive.value, props.direction)
  },
  { immediate: true }
)

watch(targetDriveId, () => {
  targetDir.value = defaultTargetDirFor(selectedTargetDrive.value, props.direction)
})

const modalTitle = computed(() =>
  props.direction === 'encrypt_in' ? '加密迁入私密保险箱' : '从私密保险箱解密导出'
)

const directionHint = computed(() => {
  if (props.direction === 'encrypt_in') {
    return '所选明文文件/目录将通过后台零知识流式加密管道写入目标保险箱（文件名与内容均受 AES-256-GCM 保护）。'
  }
  return '所选加密条目将在本机解密后以明文形式写回目标目录，便于外部软件或分享读取。'
})

async function handleSubmit() {
  if (submitting.value) return
  errMsg.value = ''
  submitting.value = true
  try {
    const res = await api.migrateCryptVault({
      source_drive_id: props.sourceDrive.id,
      source_paths: props.sourcePaths,
      target_drive_id: selectedTargetDrive.value.id,
      target_dir: targetDir.value.trim() || undefined,
      direction: props.direction,
      delete_source: props.allowDelete ? deleteSource.value : false,
      on_conflict: onConflict.value
    })
    emit(
      'notify',
      'success',
      res.enqueued_count > 0
        ? `${modalTitle.value}已提交后台队列（共 ${res.enqueued_count} 个文件）`
        : `${modalTitle.value}处理完成`
    )
    emit('submitted', res)
  } catch (err) {
    errMsg.value = err instanceof Error ? err.message : '提交保险箱迁移任务失败'
  } finally {
    submitting.value = false
  }
}

function handleKeydown(ev: KeyboardEvent) {
  if (props.open && ev.key === 'Escape' && !submitting.value) {
    ev.preventDefault()
    ev.stopPropagation()
    emit('close')
  }
}

onMounted(() => window.addEventListener('keydown', handleKeydown, true))
onBeforeUnmount(() => window.removeEventListener('keydown', handleKeydown, true))
</script>

<template>
  <div
    v-if="open"
    class="rp-crypt-mig__overlay"
    @click.self="!submitting && emit('close')"
  >
    <section
      class="rp-crypt-mig"
      role="dialog"
      aria-modal="true"
      aria-labelledby="rp-crypt-mig-title"
    >
      <header class="rp-crypt-mig__head">
        <div class="rp-crypt-mig__title-wrap">
          <Lock v-if="direction === 'encrypt_in'" :size="18" :stroke-width="1.7" />
          <Unlock v-else :size="18" :stroke-width="1.7" />
          <h3 id="rp-crypt-mig-title" class="rp-crypt-mig__title">{{ modalTitle }}</h3>
        </div>
        <button
          type="button"
          class="rp-crypt-mig__close"
          aria-label="关闭保险箱迁移弹窗"
          :disabled="submitting"
          @click="emit('close')"
        >
          <X :size="17" :stroke-width="1.7" />
        </button>
      </header>

      <div class="rp-crypt-mig__body">
        <div class="rp-crypt-mig__note" role="note">
          <ShieldCheck :size="15" :stroke-width="1.7" class="rp-crypt-mig__note-icon" />
          <span>{{ directionHint }}</span>
        </div>

        <div class="rp-crypt-mig__summary">
          <span class="rp-label">已选待迁移项目（共 {{ sourcePaths.length }} 项）</span>
          <div class="rp-crypt-mig__chips">
            <span v-for="p in sourcePaths.slice(0, 4)" :key="p" class="rp-crypt-mig__chip">
              {{ p }}
            </span>
            <span v-if="sourcePaths.length > 4" class="rp-crypt-mig__chip">
              +{{ sourcePaths.length - 4 }} 项
            </span>
          </div>
        </div>

        <div class="rp-crypt-mig__field">
          <label class="rp-label" for="rp-crypt-mig-drive">目标网盘</label>
          <select id="rp-crypt-mig-drive" v-model="targetDriveId" class="rp-select">
            <option v-for="d in candidateDrives" :key="d.id" :value="d.id">
              {{ d.name }}
              {{ d.crypt?.enabled ? (d.crypt.scope_prefix ? `（${d.crypt.scope_prefix}）` : '（整盘加密）') : '（明文）' }}
            </option>
          </select>
        </div>

        <div class="rp-crypt-mig__field">
          <label class="rp-label" for="rp-crypt-mig-dir">目标目录路径</label>
          <input
            id="rp-crypt-mig-dir"
            v-model="targetDir"
            type="text"
            class="rp-input rp-crypt-mig__mono"
            :placeholder="direction === 'encrypt_in' ? '/私密保险箱' : '/解密导出'"
          />
        </div>

        <div class="rp-crypt-mig__field">
          <label class="rp-label" for="rp-crypt-mig-conflict">同名文件处理策略</label>
          <select id="rp-crypt-mig-conflict" v-model="onConflict" class="rp-select">
            <option value="rename">自动重命名保留双方（推荐）</option>
            <option value="skip">跳过同名已存在文件</option>
            <option value="overwrite">覆盖目标同名文件</option>
          </select>
        </div>

        <div class="rp-crypt-mig__switch-row">
          <div class="rp-crypt-mig__switch-text">
            <div class="rp-crypt-mig__switch-title">迁移完成后删除源文件</div>
            <div class="rp-hint">
              {{
                allowDelete
                  ? '仅当目标加密/解密写入 100% 完成后才会删除源条目'
                  : '「云端删除保护开关」当前关闭，请前往系统设置开启后再勾选'
              }}
            </div>
          </div>
          <RpSwitch
            v-model="deleteSource"
            label="迁移完成后删除源文件"
            :disabled="!allowDelete || submitting"
          />
        </div>

        <p v-if="errMsg" class="rp-crypt-mig__err" role="alert">{{ errMsg }}</p>
      </div>

      <footer class="rp-crypt-mig__foot">
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="submitting"
          @click="emit('close')"
        >
          取消
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary rp-crypt-mig__submit-btn"
          :disabled="submitting"
          @click="handleSubmit"
        >
          <Loader2 v-if="submitting" :size="15" :stroke-width="1.7" class="rp-crypt-mig__spin" />
          <span>{{ submitting ? '正在提交队列…' : '开始迁移' }}</span>
        </button>
      </footer>
    </section>
  </div>
</template>

<style scoped>
.rp-crypt-mig__overlay {
  position: fixed;
  inset: 0;
  z-index: 90;
  background-color: var(--color-overlay);
  display: flex;
  align-items: center;
  justify-content: center;
  padding: var(--space-4);
}

.rp-crypt-mig {
  width: min(32rem, 100%);
  max-height: 90vh;
  overflow-y: auto;
  border-radius: var(--radius-lg);
  background-color: var(--color-bg-elevated);
  border: 1px solid var(--color-separator);
  box-shadow: var(--shadow-elevated);
  display: flex;
  flex-direction: column;
}

.rp-crypt-mig__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-crypt-mig__title-wrap {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  color: var(--color-label-primary);
}

.rp-crypt-mig__title {
  margin: 0;
  font-size: var(--text-headline);
  font-weight: 600;
}

.rp-crypt-mig__close {
  width: 2.25rem;
  height: 2.25rem;
  border-radius: var(--radius-xs);
  border: none;
  background: transparent;
  color: var(--color-label-secondary);
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
}

.rp-crypt-mig__close:hover {
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
}

.rp-crypt-mig__body {
  padding: var(--space-4);
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-crypt-mig__note {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-accent-tint);
  color: var(--color-accent-text);
  font-size: var(--text-footnote);
  line-height: 1.5;
}

.rp-crypt-mig__note-icon {
  flex-shrink: 0;
  margin-top: 0.125rem;
}

.rp-crypt-mig__summary {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-crypt-mig__chips {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-crypt-mig__chip {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-pill);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-secondary-high);
  font-size: var(--text-caption);
  font-family: var(--font-mono);
}

.rp-crypt-mig__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-crypt-mig__mono {
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
}

.rp-crypt-mig__switch-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-3);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-crypt-mig__switch-text {
  flex: 1;
  min-width: 0;
}

.rp-crypt-mig__switch-title {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-crypt-mig__err {
  margin: 0;
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
  font-size: var(--text-footnote);
}

.rp-crypt-mig__foot {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-top: 1px solid var(--color-separator);
}

.rp-crypt-mig__submit-btn:hover:not(:disabled) {
  background-color: var(--color-accent);
}

.rp-crypt-mig__spin {
  animation: rpCryptSpin 900ms linear infinite;
}

@keyframes rpCryptSpin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}
</style>
