<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Check, Copy, Download, ExternalLink, RefreshCw, Terminal } from 'lucide-vue-next'
import { api, type WinFspWizardStatusDTO } from '../../api/client'
import RpSheet from '../RpSheet.vue'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  close: []
  refreshed: [status: WinFspWizardStatusDTO]
  installed: [status: WinFspWizardStatusDTO]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const status = ref<WinFspWizardStatusDTO | null>(null)
const loading = ref(false)
const busyMethod = ref<'' | 'winget' | 'msi' | 'open_release'>('')
const useProxyForMSI = ref(false)
const copiedCmd = ref(false)
const actionError = ref('')

const isReady = computed(() => Boolean(status.value?.installed))
const preferWinget = computed(() => status.value?.recommended_method === 'winget')

async function loadStatus(notifyIfInstalled = false) {
  loading.value = true
  actionError.value = ''
  try {
    const fresh = await api.getWinFspStatus()
    status.value = fresh
    emit('refreshed', fresh)
    if (notifyIfInstalled && fresh.installed) {
      emit('installed', fresh)
      emit('notify', 'success', '检测到 WinFsp 已就绪，现已启用 64 位原生盘符挂载与 >4GB 读写支持')
    } else if (notifyIfInstalled && !fresh.installed) {
      emit('notify', 'info', '尚未检测到已安装的 WinFsp，如刚完成安装请稍候再试或重启应用')
    }
  } catch (err) {
    actionError.value = err instanceof Error ? err.message : '读取 WinFsp 状态失败'
  } finally {
    loading.value = false
  }
}

async function triggerInstall(method: 'winget' | 'msi' | 'open_release') {
  if (busyMethod.value) return
  busyMethod.value = method
  actionError.value = ''
  try {
    const res = await api.startWinFspInstall({
      method,
      use_proxy: method === 'msi' ? useProxyForMSI.value : false
    })
    status.value = res.status
    emit('refreshed', res.status)
    if (res.status.message) {
      emit('notify', 'info', res.status.message)
    }
  } catch (err) {
    const msg = err instanceof Error ? err.message : '启动 WinFsp 安装流程失败'
    actionError.value = msg
    emit('notify', 'error', msg)
  } finally {
    busyMethod.value = ''
  }
}

async function copyWingetCmd() {
  const cmd = status.value?.winget_command || 'winget install --id WinFsp.WinFsp -e'
  try {
    await navigator.clipboard.writeText(cmd)
    copiedCmd.value = true
    emit('notify', 'success', '安装命令已复制到剪贴板')
    setTimeout(() => {
      copiedCmd.value = false
    }, 2000)
  } catch {
    emit('notify', 'warn', '当前剪贴板受限，请手动选中复制命令')
  }
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      void loadStatus(false)
    }
  }
)
</script>

<template>
  <RpSheet
    :open="open"
    title="WinFsp 挂载驱动安装向导"
    @close="emit('close')"
  >
    <div class="rp-wf-body">
      <p class="rp-wf-intro">
        安装 WinFsp 后，Windows 盘符挂载将摆脱系统 WebClient 4GB 单文件与超时限制，支持大体积原盘视频随机读写。未安装时仍可正常使用在线浏览与内置 WebDAV。
      </p>

      <!-- 步骤 1：环境检测 -->
      <section class="rp-wf-step" aria-label="步骤 1 环境检测">
        <div class="rp-wf-step__head">
          <span class="rp-wf-step__idx rp-tabular">1</span>
          <strong>环境检测</strong>
        </div>
        <div v-if="loading && !status" class="rp-wf-muted">正在检测当前系统环境…</div>
        <div v-else-if="status" class="rp-wf-grid">
          <div class="rp-wf-chip">
            <span class="rp-wf-chip__k">桌面内置支持</span>
            <span class="rp-badge" :class="status.compiled_in ? 'rp-badge--ok' : 'rp-badge--neutral'">
              {{ status.compiled_in ? '已编译启用' : '未编入' }}
            </span>
          </div>
          <div class="rp-wf-chip">
            <span class="rp-wf-chip__k">本机驱动状态</span>
            <span class="rp-badge" :class="status.installed ? 'rp-badge--ok' : 'rp-badge--warn'">
              {{ status.installed ? '已安装就绪' : status.dll_present ? '仅检测到 DLL' : '未安装' }}
            </span>
          </div>
          <div class="rp-wf-chip">
            <span class="rp-wf-chip__k">WinGet 环境</span>
            <span class="rp-badge" :class="status.winget_available ? 'rp-badge--ok' : 'rp-badge--neutral'">
              {{ status.winget_available ? '可用' : '不可用' }}
            </span>
          </div>
        </div>
      </section>

      <!-- 步骤 2：一键安装 -->
      <section class="rp-wf-step" aria-label="步骤 2 一键安装">
        <div class="rp-wf-step__head">
          <span class="rp-wf-step__idx rp-tabular">2</span>
          <strong>{{ isReady ? '已准备就绪' : '选择安装方式' }}</strong>
        </div>

        <template v-if="isReady">
          <div class="rp-wf-banner rp-wf-banner--ok" role="status">
            WinFsp 已安装且当前桌面版已启用原生支持，无需重复安装。
          </div>
        </template>

        <template v-else-if="status && status.supported">
          <div class="rp-wf-actions">
            <button
              v-if="preferWinget"
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="Boolean(busyMethod)"
              @click="triggerInstall('winget')"
            >
              <Terminal :size="15" :stroke-width="1.6" />
              <span>{{ busyMethod === 'winget' ? '正在启动…' : '通过 WinGet 一键安装' }}</span>
            </button>
            <button
              v-else
              type="button"
              class="rp-btn rp-btn--primary"
              :disabled="Boolean(busyMethod)"
              @click="triggerInstall('msi')"
            >
              <Download :size="15" :stroke-width="1.6" />
              <span>{{ busyMethod === 'msi' ? '正在下载并启动…' : '自动下载官方 MSI 安装' }}</span>
            </button>

            <button
              v-if="preferWinget"
              type="button"
              class="rp-btn rp-btn--secondary"
              :disabled="Boolean(busyMethod)"
              @click="triggerInstall('msi')"
            >
              <Download :size="15" :stroke-width="1.6" />
              <span>{{ busyMethod === 'msi' ? '正在下载 MSI…' : '改用官方 MSI 安装包' }}</span>
            </button>
          </div>

          <label class="rp-wf-check">
            <input v-model="useProxyForMSI" type="checkbox" />
            <span>下载官方 MSI 安装包时启用当前全局代理</span>
          </label>

          <div class="rp-wf-cmd-box">
            <code class="rp-wf-cmd">{{ status.winget_command }}</code>
            <div class="rp-wf-cmd-btns">
              <button type="button" class="rp-btn rp-btn--ghost rp-btn--sm" @click="copyWingetCmd">
                <Check v-if="copiedCmd" :size="14" :stroke-width="1.6" />
                <Copy v-else :size="14" :stroke-width="1.6" />
                <span>{{ copiedCmd ? '已复制' : '复制命令' }}</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--ghost rp-btn--sm"
                :disabled="Boolean(busyMethod)"
                @click="triggerInstall('open_release')"
              >
                <ExternalLink :size="14" :stroke-width="1.6" />
                <span>打开发布页</span>
              </button>
            </div>
          </div>
        </template>

        <div v-else-if="status" class="rp-wf-banner rp-wf-banner--info" role="status">
          {{ status.message || '当前系统不是 Windows 桌面端，无需安装 WinFsp。' }}
        </div>

        <div
          v-if="actionError"
          class="rp-wf-banner rp-wf-banner--error"
          role="alert"
        >
          {{ actionError }}
        </div>
        <div
          v-else-if="status && status.message && !isReady && status.supported && status.installer_state !== 'idle'"
          class="rp-wf-banner rp-wf-banner--info"
          role="status"
        >
          {{ status.message }}
        </div>
      </section>
    </div>

    <template #footer>
      <button type="button" class="rp-btn rp-btn--ghost" @click="emit('close')">
        关闭
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="loading"
        @click="loadStatus(true)"
      >
        <RefreshCw :size="15" :stroke-width="1.6" />
        <span>{{ loading ? '检测中…' : '我已完成安装，重新检测' }}</span>
      </button>
    </template>
  </RpSheet>
</template>

<style scoped>
.rp-wf-body {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-wf-intro {
  margin: 0;
  font-size: var(--text-footnote);
  line-height: 1.5;
  color: var(--color-label-secondary);
}

.rp-wf-step {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
}

.rp-wf-step__head {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  color: var(--color-label-primary);
}

.rp-wf-step__idx {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.375rem;
  height: 1.375rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-accent);
  color: var(--color-accent-contrast);
  font-size: var(--text-caption);
  font-weight: 700;
}

.rp-wf-muted {
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-wf-grid {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-wf-chip {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
  font-size: var(--text-caption);
}

.rp-wf-chip__k {
  color: var(--color-label-secondary);
}

.rp-wf-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-wf-check {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  cursor: pointer;
}

.rp-wf-cmd-box {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-tertiary);
  border: 1px solid var(--color-separator);
}

.rp-wf-cmd {
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  word-break: break-all;
}

.rp-wf-cmd-btns {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-wf-banner {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  font-size: var(--text-footnote);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-tertiary);
  color: var(--color-label-primary);
}

.rp-wf-banner--ok {
  border-left: 3px solid var(--color-green);
}

.rp-wf-banner--info {
  border-left: 3px solid var(--color-accent);
}

.rp-wf-banner--error {
  border-left: 3px solid var(--color-red);
  color: var(--color-red-text);
}
</style>
