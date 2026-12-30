<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Bot, Copy, Eye, EyeOff, FolderPlus, RefreshCw, ShieldAlert, Trash2 } from 'lucide-vue-next'
import {
  api,
  formatTimestampSec,
  type DriveEntityDTO,
  type MCPMode,
  type MCPSettingsDTO
} from '../../api/client'
import RpInsetList from '../RpInsetList.vue'
import RpRow from '../RpRow.vue'
import RpSwitch from '../RpSwitch.vue'

const props = defineProps<{
  drives: DriveEntityDTO[]
}>()

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const loading = ref(false)
const saving = ref(false)
const rotating = ref(false)
const settings = ref<MCPSettingsDTO | null>(null)
const revealedKey = ref('')
const showKey = ref(false)
const draftAddr = ref('127.0.0.1:8732')
const draftAllowLAN = ref(false)
const draftMode = ref<MCPMode>('read_only')
const draftRestrictDrives = ref(false)
const draftAllowedDrives = ref<string[]>([])
const draftLocalDirs = ref<string[]>([])
const newLocalDir = ref('')
const activeSnippetTab = ref<'http' | 'claude' | 'cursor' | 'stdio'>('http')

const snippetText = computed(() => {
  const sn = settings.value?.client_snippets
  if (!sn) return ''
  switch (activeSnippetTab.value) {
    case 'claude':
      return sn.claude_desktop
    case 'cursor':
      return sn.cursor
    case 'stdio':
      return sn.stdio_command
    default:
      return sn.streamable_http
  }
})

const modeSummary = computed(() => {
  if (draftMode.value === 'full') return '完整控制（软删/清理仍受全局删除开关约束）'
  if (draftMode.value === 'read_write') return '读写整理（新建、重命名、移动、复制、上传下载）'
  return '仅只读（默认，浏览、搜索、读取文本与状态资源）'
})

function syncDrafts(dto: MCPSettingsDTO) {
  settings.value = dto
  draftAddr.value = dto.listen_addr || '127.0.0.1:8732'
  draftAllowLAN.value = Boolean(dto.allow_lan)
  draftMode.value = dto.mode || 'read_only'
  draftRestrictDrives.value = Boolean(dto.restrict_drives)
  draftAllowedDrives.value = [...(dto.allowed_drive_ids || [])]
  draftLocalDirs.value = [...(dto.allowed_local_dirs || [])]
  if (dto.auth_key) {
    revealedKey.value = dto.auth_key
  }
}

async function loadSettings(reveal = false) {
  loading.value = true
  try {
    const dto = await api.getMCPSettings(reveal)
    syncDrafts(dto)
    if (reveal && dto.auth_key) {
      revealedKey.value = dto.auth_key
      showKey.value = true
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '加载 MCP 配置失败')
  } finally {
    loading.value = false
  }
}

async function savePatch(patch: Parameters<typeof api.saveMCPSettings>[0], okMsg: string) {
  saving.value = true
  try {
    const dto = await api.saveMCPSettings(patch)
    syncDrafts(dto)
    if (dto.auth_key) {
      showKey.value = true
    }
    emit('notify', 'success', okMsg)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存 MCP 配置失败')
  } finally {
    saving.value = false
  }
}

function handleToggleEnabled(val: boolean) {
  void savePatch(
    {
      enabled: val,
      listen_addr: draftAddr.value.trim() || '127.0.0.1:8732',
      allow_lan: draftAllowLAN.value,
      mode: draftMode.value
    },
    val ? 'MCP 服务已启用' : 'MCP 服务已关闭'
  )
}

function handleSaveNetworkAndMode() {
  void savePatch(
    {
      listen_addr: draftAddr.value.trim() || '127.0.0.1:8732',
      allow_lan: draftAllowLAN.value,
      mode: draftMode.value,
      restrict_drives: draftRestrictDrives.value,
      allowed_drive_ids: draftAllowedDrives.value,
      allowed_local_dirs: draftLocalDirs.value
    },
    'MCP 安全策略与监听配置已保存'
  )
}

function toggleDriveAllow(driveId: string) {
  const idx = draftAllowedDrives.value.indexOf(driveId)
  if (idx >= 0) {
    draftAllowedDrives.value.splice(idx, 1)
  } else {
    draftAllowedDrives.value.push(driveId)
  }
}

function addLocalDir() {
  const dir = newLocalDir.value.trim()
  if (!dir) return
  if (!draftLocalDirs.value.includes(dir)) {
    draftLocalDirs.value.push(dir)
  }
  newLocalDir.value = ''
}

function removeLocalDir(dir: string) {
  draftLocalDirs.value = draftLocalDirs.value.filter((d) => d !== dir)
}

async function toggleRevealKey() {
  if (showKey.value) {
    showKey.value = false
    return
  }
  if (revealedKey.value) {
    showKey.value = true
    return
  }
  await loadSettings(true)
}

async function copyText(text: string, okMsg: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    emit('notify', 'success', okMsg)
  } catch {
    emit('notify', 'warn', '当前环境不支持自动复制，请手动选中复制')
  }
}

async function copyKey() {
  if (!revealedKey.value) {
    try {
      const dto = await api.getMCPSettings(true)
      syncDrafts(dto)
    } catch (err) {
      emit('notify', 'error', err instanceof Error ? err.message : '读取 MCP 密钥失败')
      return
    }
  }
  await copyText(revealedKey.value, '已复制 MCP Bearer 密钥')
}

async function handleRotateKey() {
  rotating.value = true
  try {
    const dto = await api.rotateMCPAuth()
    syncDrafts(dto)
    showKey.value = true
    emit('notify', 'success', '已轮换 MCP 密钥，旧密钥立即失效')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '轮换 MCP 密钥失败')
  } finally {
    rotating.value = false
  }
}

function isDriveCrypt(d: DriveEntityDTO): boolean {
  return Boolean(d.crypt?.enabled && !d.crypt?.scope_prefix)
}

onMounted(() => {
  void loadSettings(false)
})
</script>

<template>
  <div class="rp-settings-stack">
    <RpInsetList
      title="AI / MCP 接入服务（Streamable HTTP + stdio）"
      footer="基于 MCP 2025-03-26 协议，供 Claude Desktop、Cursor 或第三方 Agent 安全管理网盘。默认关闭，仅监听本机回环 127.0.0.1。"
    >
      <RpRow
        title="启用 MCP 服务"
        :subtitle="
          settings?.running
            ? `运行中：${settings.endpoint_url} · ${settings.tool_count} 工具 / ${settings.resource_count} 资源`
            : '当前未运行（默认关闭以遵循最小权限）'
        "
        :status-dot="settings?.running ? 'ok' : settings?.last_error ? 'error' : 'idle'"
      >
        <template #icon>
          <Bot :size="18" :stroke-width="1.6" />
        </template>
        <template #trailing>
          <RpSwitch
            :model-value="Boolean(settings?.enabled)"
            :disabled="saving || loading"
            label="切换 AI / MCP 服务开关"
            @update:model-value="handleToggleEnabled"
          />
        </template>
      </RpRow>

      <div v-if="settings?.vault_locked" class="rp-mcp-banner rp-mcp-banner--warn" role="alert">
        <ShieldAlert :size="16" :stroke-width="1.8" aria-hidden="true" />
        <span>当前保险箱已锁定：MCP 将拒绝所有调用（-32001），解锁后自动恢复。</span>
      </div>

      <div v-if="settings?.last_error" class="rp-mcp-banner rp-mcp-banner--error" role="alert">
        <span>{{ settings.last_error }}</span>
      </div>

      <RpRow
        v-if="settings"
        title="运行统计"
        :subtitle="`累计调用 ${settings.request_count} 次 · 活跃会话 ${settings.active_sessions} · 最近工具：${settings.last_tool || '暂无'} · 最近时间：${formatTimestampSec(settings.last_call_at)}`"
      >
        <template #trailing>
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            :disabled="loading"
            @click="loadSettings(false)"
          >
            <RefreshCw :size="14" :stroke-width="1.6" />
            <span>刷新</span>
          </button>
        </template>
      </RpRow>
    </RpInsetList>

    <RpInsetList
      title="监听地址与权限档位"
      footer="安全红线（不可覆盖）：加密区（Crypt）永久不可见且禁止访问；彻底清空回收站永久禁止；保险箱锁定时拒绝全部请求。"
    >
      <RpRow title="监听地址" subtitle="默认 127.0.0.1:8732；严禁绑定全网卡通配地址">
        <template #trailing>
          <input
            v-model="draftAddr"
            type="text"
            class="rp-input rp-mcp-input"
            aria-label="MCP 监听地址"
            placeholder="127.0.0.1:8732"
          />
        </template>
      </RpRow>

      <RpRow
        title="允许局域网私网 IP 访问"
        subtitle="仅在可信内网开启，且必须填写具体 RFC1918 私网 IP（如 192.168.1.10:8732）"
      >
        <template #trailing>
          <RpSwitch v-model="draftAllowLAN" label="允许局域网私网 IP 访问 MCP" />
        </template>
      </RpRow>

      <RpRow title="权限档位" :subtitle="modeSummary">
        <template #trailing>
          <select v-model="draftMode" class="rp-select rp-mcp-select" aria-label="MCP 权限档位">
            <option value="read_only">仅只读 (read_only)</option>
            <option value="read_write">读写整理 (read_write)</option>
            <option value="full">完整控制 (full)</option>
          </select>
        </template>
      </RpRow>
    </RpInsetList>

    <RpInsetList
      title="独立 Bearer 接入密钥"
      footer="密钥独立于 WebDAV 与管理员口令，经 Vault 加密保存并随 .rpbak 迁移包重封迁移。"
    >
      <RpRow
        title="当前密钥"
        :subtitle="
          settings?.auth_from_env
            ? '当前由环境变量 ROCKPAN_MCP_TOKEN 接管，如需变更请修改环境变量后重启'
            : settings?.auth_configured
              ? showKey && revealedKey
                ? revealedKey
                : settings.auth_key_masked || '已配置（点击显示或复制）'
              : '尚未生成密钥，开启服务或点击轮换即可生成'
        "
      >
        <template #trailing>
          <div class="rp-mcp-actions">
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              :disabled="!settings?.auth_configured || loading"
              @click="toggleRevealKey"
            >
              <EyeOff v-if="showKey" :size="14" :stroke-width="1.6" />
              <Eye v-else :size="14" :stroke-width="1.6" />
              <span>{{ showKey ? '隐藏' : '显示' }}</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              :disabled="!settings?.auth_configured"
              @click="copyKey"
            >
              <Copy :size="14" :stroke-width="1.6" />
              <span>复制</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              :disabled="rotating || settings?.auth_from_env || settings?.vault_locked"
              @click="handleRotateKey"
            >
              <RefreshCw :size="14" :stroke-width="1.6" />
              <span>{{ rotating ? '轮换中…' : '轮换' }}</span>
            </button>
          </div>
        </template>
      </RpRow>
    </RpInsetList>

    <RpInsetList
      title="双重白名单（网盘 + 本地目录）"
      footer="本地目录白名单默认为空，表示拒绝所有本地磁盘读写（上传/下载/对比/同步/备份）；同时自动屏蔽 RockPan 数据库与保险箱密钥路径。"
    >
      <RpRow title="限定允许访问的网盘" subtitle="关闭时允许全部非加密网盘；开启后仅放行勾选的网盘">
        <template #trailing>
          <RpSwitch v-model="draftRestrictDrives" label="限定 MCP 允许访问的网盘" />
        </template>
      </RpRow>

      <div v-if="draftRestrictDrives" class="rp-mcp-drives">
        <label
          v-for="d in props.drives"
          :key="d.id"
          class="rp-mcp-drive-item"
          :class="{ 'rp-mcp-drive-item--disabled': isDriveCrypt(d) }"
        >
          <input
            type="checkbox"
            :disabled="isDriveCrypt(d)"
            :checked="draftAllowedDrives.includes(d.id)"
            @change="toggleDriveAllow(d.id)"
          />
          <span>{{ d.name }}</span>
          <span v-if="isDriveCrypt(d)" class="rp-mcp-tag">整盘加密已永久禁止</span>
        </label>
        <p v-if="props.drives.length === 0" class="rp-mcp-empty">暂无已连接网盘</p>
      </div>

      <div class="rp-mcp-dirs">
        <div class="rp-mcp-dirs__add">
          <input
            v-model="newLocalDir"
            type="text"
            class="rp-input rp-mcp-dirs__input"
            aria-label="新增允许的本地目录"
            placeholder="输入绝对目录路径，例如 D:\\Sync 或 /data/sync"
            @keydown.enter.prevent="addLocalDir"
          />
          <button type="button" class="rp-btn rp-btn--secondary rp-btn--sm" @click="addLocalDir">
            <FolderPlus :size="14" :stroke-width="1.6" />
            <span>添加目录</span>
          </button>
        </div>
        <div v-if="draftLocalDirs.length === 0" class="rp-mcp-empty">
          当前白名单为空：MCP 无法访问本机任何目录。
        </div>
        <div v-for="dir in draftLocalDirs" :key="dir" class="rp-mcp-dir-row">
          <span class="rp-mcp-dir-path">{{ dir }}</span>
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            @click="removeLocalDir(dir)"
          >
            <Trash2 :size="14" :stroke-width="1.6" />
            <span>移除</span>
          </button>
        </div>
      </div>

      <div class="rp-mcp-save-bar">
        <button
          type="button"
          class="rp-btn rp-btn--primary rp-btn--sm"
          :disabled="saving"
          @click="handleSaveNetworkAndMode"
        >
          {{ saving ? '保存中…' : '保存 MCP 配置' }}
        </button>
      </div>
    </RpInsetList>

    <RpInsetList
      title="客户端一键接入配置"
      footer="配置中的 <YOUR_KEY> 请替换为上方复制的 Bearer 密钥；桌面版 Windows 包已内置 --mcp-stdio 桥接参数。"
    >
      <div class="rp-mcp-tabs" role="tablist" aria-label="MCP 客户端配置片段">
        <button
          type="button"
          class="rp-mcp-tab"
          :class="{ 'rp-mcp-tab--active': activeSnippetTab === 'http' }"
          @click="activeSnippetTab = 'http'"
        >
          Streamable HTTP
        </button>
        <button
          type="button"
          class="rp-mcp-tab"
          :class="{ 'rp-mcp-tab--active': activeSnippetTab === 'claude' }"
          @click="activeSnippetTab = 'claude'"
        >
          Claude Desktop
        </button>
        <button
          type="button"
          class="rp-mcp-tab"
          :class="{ 'rp-mcp-tab--active': activeSnippetTab === 'cursor' }"
          @click="activeSnippetTab = 'cursor'"
        >
          Cursor
        </button>
        <button
          type="button"
          class="rp-mcp-tab"
          :class="{ 'rp-mcp-tab--active': activeSnippetTab === 'stdio' }"
          @click="activeSnippetTab = 'stdio'"
        >
          stdio 命令
        </button>
      </div>
      <div class="rp-mcp-snippet-box">
        <pre class="rp-mcp-code">{{ snippetText }}</pre>
        <button
          type="button"
          class="rp-btn rp-btn--secondary rp-btn--sm rp-mcp-copy"
          @click="copyText(snippetText, '已复制接入配置')"
        >
          <Copy :size="14" :stroke-width="1.6" />
          <span>复制配置</span>
        </button>
      </div>
    </RpInsetList>
  </div>
</template>

<style scoped>
.rp-mcp-banner {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: var(--space-2) var(--space-4);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  font-size: var(--text-caption);
}

.rp-mcp-banner--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-mcp-banner--error {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-mcp-input,
.rp-mcp-select {
  min-width: 12rem;
}

.rp-mcp-actions {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-mcp-drives {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-top: 1px solid var(--color-separator);
}

.rp-mcp-drive-item {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-subheadline);
  color: var(--color-label-primary);
}

.rp-mcp-drive-item--disabled {
  opacity: 0.6;
}

.rp-mcp-tag {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-mcp-dirs {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-top: 1px solid var(--color-separator);
}

.rp-mcp-dirs__add {
  display: flex;
  gap: var(--space-2);
}

.rp-mcp-dirs__input {
  flex: 1;
  min-width: 0;
}

.rp-mcp-dir-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
}

.rp-mcp-dir-path {
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  word-break: break-all;
}

.rp-mcp-empty {
  margin: 0;
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-mcp-save-bar {
  display: flex;
  justify-content: flex-end;
  padding: var(--space-3) var(--space-4);
  border-top: 1px solid var(--color-separator);
}

.rp-mcp-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4) 0;
}

.rp-mcp-tab {
  padding: var(--space-1) var(--space-3);
  border: 1px solid var(--color-separator);
  border-radius: var(--radius-sm);
  background: transparent;
  color: var(--color-label-secondary);
  font-size: var(--text-caption);
  cursor: pointer;
}

.rp-mcp-tab--active {
  background-color: var(--color-accent-tint);
  border-color: var(--color-accent);
  color: var(--color-accent-text);
}

.rp-mcp-snippet-box {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
}

.rp-mcp-code {
  margin: 0;
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  overflow-x: auto;
  white-space: pre-wrap;
  word-break: break-all;
}

.rp-mcp-copy {
  align-self: flex-end;
}
</style>
