<script setup lang="ts">
import { ref, watch } from 'vue'
import { Copy, FolderOpen, Play, Send, ShieldAlert } from 'lucide-vue-next'
import { api, type ExportBundle, type ShareNodeItem } from '../../api/client'
import {
  dirOfLocalPath,
  joinLocalPath,
  loadDownloadPathSettings,
  rememberLastDownloadDir,
  resolveEffectiveDownloadDir
} from '../../utils/downloadPath'
import RpFileBrowserSheet, { type BrowserSelectedResult } from '../RpFileBrowserSheet.vue'
import RpSheet from '../RpSheet.vue'

const props = defineProps<{
  optInOpen: boolean
  exportOpen: boolean
  activeExport: ExportBundle | null
  activeShareNode: ShareNodeItem | null
  sessionId: string
  accountId: string
  busy: boolean
}>()

const emit = defineEmits<{
  closeOptIn: []
  closeExport: []
  enableDirectLink: []
  playNode: [node: ShareNodeItem]
  pushRpc: [node: ShareNodeItem]
  enqueued: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const confirmToSRiskChecked = ref(false)
const localSavePath = ref('')
const showLocalDirPicker = ref(false)
const submitting = ref(false)
const lastSaveDir = ref('')

watch(
  () => props.optInOpen,
  (open) => {
    if (open) {
      confirmToSRiskChecked.value = false
    }
  }
)

watch(
  () => [props.exportOpen, props.activeShareNode?.fid],
  async ([open]) => {
    if (!open || !props.activeShareNode) return
    await loadDownloadPathSettings()
    const effDir = resolveEffectiveDownloadDir()
    lastSaveDir.value = effDir
    localSavePath.value = effDir ? joinLocalPath(effDir, props.activeShareNode.name) : ''
  }
)

function handlePickedSaveDir(res: BrowserSelectedResult) {
  showLocalDirPicker.value = false
  if (!res.currentPath) return
  lastSaveDir.value = res.currentPath
  rememberLastDownloadDir(res.currentPath)
  const fileName = props.activeExport?.file_name || props.activeShareNode?.name || 'download.bin'
  localSavePath.value = joinLocalPath(res.currentPath, fileName)
}

async function handleEnqueueShareDownload() {
  if (!props.activeShareNode || !props.sessionId || !localSavePath.value.trim()) {
    emit('notify', 'warn', '请先选择或填写本地保存完整路径')
    return
  }
  const targetFullPath = localSavePath.value.trim()
  submitting.value = true
  try {
    await api.resolveShareDirectLink({
      session_id: props.sessionId,
      account_id: props.accountId,
      fid: props.activeShareNode.fid,
      enqueue_local_path: targetFullPath
    })
    const pickedDir = dirOfLocalPath(targetFullPath)
    if (pickedDir) rememberLastDownloadDir(pickedDir)
    emit('closeExport')
    emit('notify', 'success', `已将「${props.activeShareNode.name}」加入断点续传下载队列`)
    emit('enqueued')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '加入下载队列失败')
  } finally {
    submitting.value = false
  }
}

async function copyText(text: string, label: string) {
  try {
    await navigator.clipboard.writeText(text)
    emit('notify', 'success', `已复制${label}到剪贴板`)
  } catch {
    emit('notify', 'warn', '复制失败，请手动选中复制')
  }
}

function handleConfirmEnable() {
  if (!confirmToSRiskChecked.value) {
    emit('notify', 'warn', '请先勾选确认已了解服务条款风险')
    return
  }
  emit('enableDirectLink')
}
</script>

<template>
  <!-- 免转存知情同意风险确认 -->
  <RpSheet
    :open="optInOpen"
    title="开启免转存直链风险确认"
    @close="emit('closeOptIn')"
  >
    <div class="rp-risk-box">
      <ShieldAlert :size="20" :stroke-width="1.5" class="rp-risk-box__icon" />
      <div class="rp-risk-box__text">
        <p>
          1. 免转存直链通过您本机已登录的<strong>自有网盘账号会话</strong>直接请求分享文件下载源，不向任何第三方服务器上传您的凭据。
        </p>
        <p>
          2. 高频批量拉取他人分享直链可能触发网盘风控或涉及服务条款限制，请仅用于个人合法自用访问，风险自担。
        </p>
      </div>
    </div>

    <label class="rp-checkbox-row">
      <input v-model="confirmToSRiskChecked" type="checkbox" />
      <span>我已阅读并知晓上述服务条款与风控风险，确认仅在本人自有账号下使用</span>
    </label>

    <template #footer>
      <button type="button" class="rp-btn rp-btn--ghost" @click="emit('closeOptIn')">
        暂不开启
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="busy || !confirmToSRiskChecked"
        @click="handleConfirmEnable"
      >
        确认开启免转存
      </button>
    </template>
  </RpSheet>

  <!-- 免转存下载队列投递与命令行导出 -->
  <RpSheet
    :open="exportOpen"
    :title="`免转存下载 — ${activeExport?.file_name ?? ''}`"
    @close="emit('closeExport')"
  >
    <div v-if="activeExport" class="rp-export-stack">
      <div v-if="activeShareNode" class="rp-export-bridge-bar">
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="busy || submitting"
          @click="emit('playNode', activeShareNode)"
        >
          <Play :size="15" :stroke-width="1.5" />
          <span>外部播放器播放</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="busy || submitting"
          @click="emit('pushRpc', activeShareNode)"
        >
          <Send :size="15" :stroke-width="1.5" />
          <span>推送至 Aria2 / Motrix</span>
        </button>
      </div>

      <div>
        <label class="rp-label" for="exp-local">
          方式一：加入本机断点续传队列（推荐，由内核自动续传）
        </label>
        <div class="rp-input-inline">
          <input
            id="exp-local"
            v-model="localSavePath"
            class="rp-input"
            :placeholder="`点击右侧选择保存文件夹，如 D:\\Downloads\\${activeExport.file_name}`"
          />
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            :disabled="busy || submitting"
            @click="showLocalDirPicker = true"
          >
            <FolderOpen :size="15" :stroke-width="1.5" />
            <span>选目录…</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--primary"
            :disabled="busy || submitting"
            @click="handleEnqueueShareDownload"
          >
            立即下载
          </button>
        </div>
      </div>

      <div>
        <div class="rp-export-hdr">
          <span class="rp-label">方式二：导出 curl 下载命令（含鉴权头，勿公开分享）</span>
          <button
            type="button"
            class="rp-btn rp-btn--ghost"
            @click="copyText(activeExport.curl_command, 'curl 命令')"
          >
            <Copy :size="14" :stroke-width="1.5" />
            <span>复制 curl</span>
          </button>
        </div>
        <textarea
          class="rp-code-box"
          readonly
          aria-label="导出的 curl 下载命令"
          :value="activeExport.curl_command"
          rows="3"
        />
      </div>

      <div>
        <div class="rp-export-hdr">
          <span class="rp-label">方式三：导出 aria2c 多线程命令</span>
          <button
            type="button"
            class="rp-btn rp-btn--ghost"
            @click="copyText(activeExport.aria2c_command, 'aria2c 命令')"
          >
            <Copy :size="14" :stroke-width="1.5" />
            <span>复制 aria2c</span>
          </button>
        </div>
        <textarea
          class="rp-code-box"
          readonly
          aria-label="导出的 aria2c 下载命令"
          :value="activeExport.aria2c_command"
          rows="3"
        />
      </div>
    </div>

    <template #footer>
      <button type="button" class="rp-btn rp-btn--secondary" @click="emit('closeExport')">
        关闭
      </button>
    </template>
  </RpSheet>

  <RpFileBrowserSheet
    :open="showLocalDirPicker"
    source="local"
    mode="dir"
    :initial-path="lastSaveDir"
    title="选择分享文件保存文件夹"
    confirm-label="保存到这里"
    @close="showLocalDirPicker = false"
    @confirm="handlePickedSaveDir"
  />
</template>

<style scoped>
.rp-risk-box {
  display: flex;
  align-items: flex-start;
  gap: var(--space-3);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-label-primary);
  font-size: var(--text-callout);
}

.rp-risk-box__icon {
  color: var(--color-orange-text);
  flex-shrink: 0;
  margin-top: var(--space-1);
}

.rp-risk-box__text p {
  margin: 0 0 var(--space-2);
}

.rp-risk-box__text p:last-child {
  margin-bottom: 0;
}

.rp-checkbox-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-callout);
  color: var(--color-label-primary);
  min-height: 2.75rem;
  cursor: pointer;
}

.rp-export-stack {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-export-bridge-bar {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-input-inline {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-input-inline .rp-input {
  flex: 1;
  min-width: 12rem;
}

.rp-export-hdr {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: var(--space-1);
}

.rp-code-box {
  width: 100%;
  padding: var(--space-2) var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  resize: vertical;
}
</style>
