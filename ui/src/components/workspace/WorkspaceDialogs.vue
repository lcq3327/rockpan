<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, ref, watch } from 'vue'
import { Copy, HardDrive, ShieldAlert } from 'lucide-vue-next'
import type { ConflictPolicy, DriveFileEntryDTO, MountIssueHintDTO } from '../../api/client'
import RpSheet from '../RpSheet.vue'

const WinFspWizardSheet = defineAsyncComponent(
  () => import('../settings/WinFspWizardSheet.vue')
)

const props = withDefaults(
  defineProps<{
    showMkdirSheet: boolean
    mkdirName: string
    showNewFileSheet: boolean
    newFileName: string
    showRenameSheet: boolean
    renameInput: string
    deleteOpen: boolean
    deleteEntries: DriveFileEntryDTO[]
    deleteConfirmInput: string
    allowDelete: boolean
    enablingDelete: boolean
    conflictOpen: boolean
    conflictPath: string
    conflictSuggestedName: string
    conflictApplyAll: boolean
    showMountHintSheet: boolean
    mountHint: MountIssueHintDTO | null
    opBusy: boolean
    idPrefix?: string
  }>(),
  {
    idPrefix: 'ws'
  }
)

const emit = defineEmits<{
  'update:showMkdirSheet': [v: boolean]
  'update:mkdirName': [v: string]
  'update:showNewFileSheet': [v: boolean]
  'update:newFileName': [v: string]
  'update:showRenameSheet': [v: boolean]
  'update:renameInput': [v: string]
  'update:deleteOpen': [v: boolean]
  'update:deleteConfirmInput': [v: string]
  'update:conflictApplyAll': [v: boolean]
  'update:showMountHintSheet': [v: boolean]
  createFolder: []
  createFile: []
  confirmRename: []
  enableAllowDelete: []
  executeDelete: []
  resolveConflict: [action: ConflictPolicy | 'cancel']
  copyHintCommand: [cmd: string]
  retryMount: []
}>()

const mkdirInputEl = ref<HTMLInputElement | null>(null)
const newFileInputEl = ref<HTMLInputElement | null>(null)
const renameInputEl = ref<HTMLInputElement | null>(null)
const deleteCancelBtn = ref<HTMLButtonElement | null>(null)
const conflictCancelBtn = ref<HTMLButtonElement | null>(null)
const winfspWizardOpen = ref(false)

const deleteConfirmExpected = computed(() => {
  if (props.deleteEntries.length === 1) {
    return props.deleteEntries[0].name
  }
  return '删除'
})

watch(
  () => props.showMkdirSheet,
  (open) => {
    if (open) void nextTick(() => mkdirInputEl.value?.focus())
  }
)

watch(
  () => props.showNewFileSheet,
  (open) => {
    if (open) void nextTick(() => newFileInputEl.value?.focus())
  }
)

watch(
  () => props.showRenameSheet,
  (open) => {
    if (open) {
      void nextTick(() => {
        renameInputEl.value?.focus()
        renameInputEl.value?.select()
      })
    }
  }
)

watch(
  () => props.deleteOpen,
  (open) => {
    if (open) void nextTick(() => deleteCancelBtn.value?.focus())
  }
)

watch(
  () => props.conflictOpen,
  (open) => {
    if (open) void nextTick(() => conflictCancelBtn.value?.focus())
  }
)
</script>

<template>
  <!-- 按需 WinFsp / WebClient 轻量一步修复引导 Sheet -->
  <RpSheet
    :open="showMountHintSheet"
    :title="mountHint?.title || '本地盘符挂载环境引导'"
    @close="emit('update:showMountHintSheet', false)"
  >
    <p class="rp-wdlg__desc">
      {{
        mountHint?.summary ||
        '当前系统尚未启用 WinFsp 挂载驱动，但网页版浏览与文件传输均可正常使用。'
      }}
    </p>
    <div v-if="mountHint?.fix_powershell" class="rp-wdlg__cmd-box">
      <code class="rp-wdlg__cmd-code">{{ mountHint.fix_powershell }}</code>
      <button
        type="button"
        class="rp-btn rp-btn--secondary"
        @click="emit('copyHintCommand', mountHint.fix_powershell)"
      >
        <Copy :size="15" :stroke-width="1.6" />
        <span>复制安装/修复命令</span>
      </button>
    </div>
    <template #footer>
      <button
        type="button"
        class="rp-btn rp-btn--ghost"
        @click="emit('update:showMountHintSheet', false)"
      >
        暂不挂载（继续在线浏览）
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--secondary"
        @click="
          () => {
            emit('update:showMountHintSheet', false)
            winfspWizardOpen = true
          }
        "
      >
        <HardDrive :size="15" :stroke-width="1.6" />
        <span>打开 WinFsp 一键安装向导</span>
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        @click="
          () => {
            emit('update:showMountHintSheet', false)
            emit('retryMount')
          }
        "
      >
        重试挂载盘符
      </button>
    </template>
  </RpSheet>

  <WinFspWizardSheet
    v-if="winfspWizardOpen"
    :open="winfspWizardOpen"
    @close="winfspWizardOpen = false"
    @installed="
      () => {
        winfspWizardOpen = false
        emit('retryMount')
      }
    "
  />

  <!-- 同名文件冲突决策弹窗 -->
  <RpSheet
    :open="conflictOpen"
    title="目标位置已存在同名文件"
    @close="emit('resolveConflict', 'cancel')"
  >
    <p class="rp-wdlg__desc">
      路径 <code>{{ conflictPath }}</code> 已存在同名项。请选择如何处理：
    </p>
    <label class="rp-wdlg__check-row">
      <input
        type="checkbox"
        :checked="conflictApplyAll"
        @change="emit('update:conflictApplyAll', ($event.target as HTMLInputElement).checked)"
      />
      <span>对本次剩余所有同名冲突应用相同操作</span>
    </label>
    <template #footer>
      <button
        ref="conflictCancelBtn"
        type="button"
        class="rp-btn rp-btn--ghost"
        @click="emit('resolveConflict', 'cancel')"
      >
        取消
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--ghost"
        @click="emit('resolveConflict', 'skip')"
      >
        跳过此文件
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--secondary"
        @click="emit('resolveConflict', 'rename')"
      >
        自动重命名 ({{ conflictSuggestedName }})
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--danger-solid"
        @click="emit('resolveConflict', 'overwrite')"
      >
        覆盖现有文件
      </button>
    </template>
  </RpSheet>

  <!-- 新建文件夹弹窗 -->
  <RpSheet
    :open="showMkdirSheet"
    title="新建云端文件夹"
    @close="emit('update:showMkdirSheet', false)"
  >
    <div class="rp-wdlg__field">
      <label class="rp-label" :for="`${idPrefix}-mkdir-name`">文件夹名称</label>
      <input
        :id="`${idPrefix}-mkdir-name`"
        ref="mkdirInputEl"
        :value="mkdirName"
        class="rp-input"
        type="text"
        placeholder="例如 工作归档"
        @input="emit('update:mkdirName', ($event.target as HTMLInputElement).value)"
        @keydown.enter="emit('createFolder')"
      />
    </div>
    <template #footer>
      <button
        type="button"
        class="rp-btn rp-btn--ghost"
        @click="emit('update:showMkdirSheet', false)"
      >
        取消
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="opBusy || !mkdirName.trim()"
        @click="emit('createFolder')"
      >
        {{ opBusy ? '创建中…' : '创建文件夹' }}
      </button>
    </template>
  </RpSheet>

  <!-- 新建空白文件弹窗 -->
  <RpSheet
    :open="showNewFileSheet"
    title="新建云端空白文件"
    @close="emit('update:showNewFileSheet', false)"
  >
    <div class="rp-wdlg__field">
      <label class="rp-label" :for="`${idPrefix}-new-file-name`">文件名称（含扩展名）</label>
      <input
        :id="`${idPrefix}-new-file-name`"
        ref="newFileInputEl"
        :value="newFileName"
        class="rp-input"
        type="text"
        placeholder="例如 备忘录.md 或 notes.txt"
        @input="emit('update:newFileName', ($event.target as HTMLInputElement).value)"
        @keydown.enter="emit('createFile')"
      />
    </div>
    <template #footer>
      <button
        type="button"
        class="rp-btn rp-btn--ghost"
        @click="emit('update:showNewFileSheet', false)"
      >
        取消
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="opBusy || !newFileName.trim()"
        @click="emit('createFile')"
      >
        {{ opBusy ? '创建中…' : '创建文件' }}
      </button>
    </template>
  </RpSheet>

  <!-- 重命名弹窗 -->
  <RpSheet
    :open="showRenameSheet"
    title="重命名"
    @close="emit('update:showRenameSheet', false)"
  >
    <div class="rp-wdlg__field">
      <label class="rp-label" :for="`${idPrefix}-rename-input`">新名称</label>
      <input
        :id="`${idPrefix}-rename-input`"
        ref="renameInputEl"
        :value="renameInput"
        class="rp-input"
        type="text"
        @input="emit('update:renameInput', ($event.target as HTMLInputElement).value)"
        @keydown.enter="emit('confirmRename')"
      />
    </div>
    <template #footer>
      <button
        type="button"
        class="rp-btn rp-btn--ghost"
        @click="emit('update:showRenameSheet', false)"
      >
        取消
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="opBusy || !renameInput.trim()"
        @click="emit('confirmRename')"
      >
        {{ opBusy ? '提交中…' : '应用重命名' }}
      </button>
    </template>
  </RpSheet>

  <!-- 安全删除二次确认弹窗 -->
  <RpSheet
    :open="deleteOpen"
    title="确认永久删除云端项目"
    @close="emit('update:deleteOpen', false)"
  >
    <template v-if="deleteEntries.length > 0">
      <div v-if="!allowDelete" class="rp-wdlg__warn-box">
        <ShieldAlert :size="17" :stroke-width="1.6" />
        <div class="rp-wdlg__warn-body">
          <span>
            全局「云端删除保护开关」当前已关闭（防误删机制）。如需继续删除，可点击下方按钮临时允许删除：
          </span>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="enablingDelete"
            @click="emit('enableAllowDelete')"
          >
            {{ enablingDelete ? '开启中…' : '允许本次安全删除' }}
          </button>
        </div>
      </div>
      <template v-if="deleteEntries.length === 1">
        <p class="rp-wdlg__desc">
          删除后将不可恢复。请在下方准确输入条目名称「<strong>{{ deleteEntries[0].name }}</strong>」确认：
        </p>
      </template>
      <template v-else>
        <p class="rp-wdlg__desc">
          即将永久删除以下 {{ deleteEntries.length }} 个项目（不可恢复）。请在下方输入「<strong>删除</strong>」确认：
        </p>
        <ul class="rp-wdlg__del-list">
          <li v-for="dItem in deleteEntries.slice(0, 5)" :key="dItem.path">
            {{ dItem.name }}
          </li>
          <li v-if="deleteEntries.length > 5">
            …等共 {{ deleteEntries.length }} 项
          </li>
        </ul>
      </template>
      <div class="rp-wdlg__field">
        <label class="rp-label" :for="`${idPrefix}-del-confirm-name`">输入确认口令以解锁删除</label>
        <input
          :id="`${idPrefix}-del-confirm-name`"
          :value="deleteConfirmInput"
          class="rp-input"
          type="text"
          :placeholder="deleteConfirmExpected"
          @input="emit('update:deleteConfirmInput', ($event.target as HTMLInputElement).value)"
        />
      </div>
    </template>
    <template #footer>
      <button
        ref="deleteCancelBtn"
        type="button"
        class="rp-btn rp-btn--ghost"
        :disabled="opBusy"
        @click="emit('update:deleteOpen', false)"
      >
        取消
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--danger-solid"
        :disabled="
          opBusy ||
          !allowDelete ||
          deleteEntries.length === 0 ||
          deleteConfirmInput.trim() !== deleteConfirmExpected
        "
        @click="emit('executeDelete')"
      >
        {{ opBusy ? '删除中…' : '永久删除' }}
      </button>
    </template>
  </RpSheet>
</template>

<style scoped>
.rp-wdlg__desc {
  margin: 0;
  font-size: var(--text-body);
  color: var(--color-label-secondary);
  line-height: 1.5;
}

.rp-wdlg__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-wdlg__check-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  color: var(--color-label-primary);
  cursor: pointer;
}

.rp-wdlg__cmd-box {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-wdlg__cmd-code {
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  word-break: break-all;
}

.rp-wdlg__warn-box {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  font-size: var(--text-footnote);
}

.rp-wdlg__warn-body {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: var(--space-2);
  color: var(--color-label-primary);
}

.rp-wdlg__del-list {
  margin: 0;
  padding-left: var(--space-4);
  font-size: var(--text-footnote);
  color: var(--color-label-primary);
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}
</style>
