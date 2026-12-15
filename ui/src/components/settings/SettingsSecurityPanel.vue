<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { Download, FileArchive, KeyRound, Lock, ShieldCheck, Trash2, Upload } from 'lucide-vue-next'
import {
  api,
  type MigrationImportSummaryDTO,
  type VaultStatusResponse
} from '../../api/client'
import RpInsetList from '../RpInsetList.vue'
import RpRow from '../RpRow.vue'
import RpSegmented, { type SegmentedOption } from '../RpSegmented.vue'
import RpSwitch from '../RpSwitch.vue'

const props = defineProps<{
  vaultStatus?: VaultStatusResponse | null
  gatewayAddr: string
}>()

const emit = defineEmits<{
  vaultChanged: [status: VaultStatusResponse]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

// 云端轻维护防误删开关
const vfsAllowDelete = ref(false)
const vfsSettingBusy = ref(false)

// 主密码双因子保险箱管理
const localVaultStatus = ref<VaultStatusResponse | null>(null)
const effectiveVaultStatus = computed(() => props.vaultStatus ?? localVaultStatus.value)
const hasMasterPwd = computed(() => Boolean(effectiveVaultStatus.value?.has_master_password))
const vaultActionTab = ref<'change' | 'disable'>('change')
const vaultSegOptions: SegmentedOption[] = [
  { value: 'change', label: '修改主密码' },
  { value: 'disable', label: '关闭主密码' }
]
const vaultCurPwd = ref('')
const vaultNewPwd = ref('')
const vaultConfirmPwd = ref('')
const vaultBusy = ref(false)

// .rpbak 五域加密迁移向导
const migTab = ref<'export' | 'import'>('export')
const migTabOptions: SegmentedOption[] = [
  { value: 'export', label: '导出迁移包 (.rpbak)' },
  { value: 'import', label: '从 .rpbak 恢复' }
]
const migExportPass = ref('')
const migExportConfirm = ref('')
const migExportBusy = ref(false)
const migImportFile = ref<File | null>(null)
const migImportPass = ref('')
const migConflictPolicy = ref<'skip' | 'overwrite'>('skip')
const migImportBusy = ref(false)
const migFileInputEl = ref<HTMLInputElement | null>(null)
const migImportSummary = ref<MigrationImportSummaryDTO | null>(null)

async function loadVaultStatus() {
  try {
    const st = await api.getVaultStatus()
    localVaultStatus.value = st
    emit('vaultChanged', st)
  } catch {
    // 保持其余设置区块正常显示
  }
}

async function loadVFSSettings() {
  try {
    const res = await api.getVFSSettings()
    vfsAllowDelete.value = Boolean(res.allow_delete)
  } catch {
    // 保持默认关闭保护状态
  }
}

async function handleSubmitMasterPassword() {
  const action: 'enable' | 'change' | 'disable' = !hasMasterPwd.value
    ? 'enable'
    : vaultActionTab.value

  if ((action === 'change' || action === 'disable') && !vaultCurPwd.value) {
    emit('notify', 'warn', '请输入当前主密码以验证身份')
    return
  }
  if (action === 'enable' || action === 'change') {
    if (vaultNewPwd.value.length < 8) {
      emit('notify', 'warn', '主密码长度至少为 8 位')
      return
    }
    if (vaultNewPwd.value !== vaultConfirmPwd.value) {
      emit('notify', 'warn', '两次输入的新主密码不一致')
      return
    }
  }

  vaultBusy.value = true
  try {
    const st = await api.updateMasterPassword({
      action,
      current_password: vaultCurPwd.value || undefined,
      new_password: action === 'disable' ? undefined : vaultNewPwd.value
    })
    vaultCurPwd.value = ''
    vaultNewPwd.value = ''
    vaultConfirmPwd.value = ''
    localVaultStatus.value = st
    emit('vaultChanged', st)
    if (action === 'enable') {
      emit('notify', 'success', '已开启主密码双因子保护，下次启动将进入锁定解锁屏')
    } else if (action === 'change') {
      emit('notify', 'success', '主密码已更新并完成密匙信封重封装')
    } else {
      emit('notify', 'info', '已关闭主密码双因子保护，恢复平台硬件密钥自动解锁')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新主密码配置失败')
  } finally {
    vaultBusy.value = false
  }
}

async function handleLockVaultNow() {
  vaultBusy.value = true
  try {
    const st = await api.lockVault()
    vaultCurPwd.value = ''
    vaultNewPwd.value = ''
    vaultConfirmPwd.value = ''
    localVaultStatus.value = st
    emit('vaultChanged', st)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '锁定保险箱失败')
  } finally {
    vaultBusy.value = false
  }
}

async function handleToggleVFSDelete(nextVal: boolean) {
  vfsSettingBusy.value = true
  try {
    const res = await api.setVFSSettings(nextVal)
    vfsAllowDelete.value = Boolean(res.allow_delete)
    if (res.allow_delete) {
      emit(
        'notify',
        'warn',
        '已允许在文件工作区执行云端删除（删除前仍须完整输入目标名称二次确认，并记录审计日志）'
      )
    } else {
      emit('notify', 'info', '已恢复关闭云端删除保护，仅保留新建/重命名/移动/复制')
    }
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存云端删除保护开关失败')
  } finally {
    vfsSettingBusy.value = false
  }
}

function handleMigFileChanged(ev: Event) {
  const input = ev.target as HTMLInputElement | null
  migImportFile.value = input?.files?.[0] ?? null
}

async function handleExportMigrationBundle() {
  const trimmed = migExportPass.value.trim()
  if (Array.from(trimmed).length < 12) {
    emit('notify', 'warn', '一次性迁移口令长度至少为 12 位字符')
    return
  }
  if (migExportPass.value !== migExportConfirm.value) {
    emit('notify', 'warn', '两次输入的迁移口令不一致')
    return
  }
  migExportBusy.value = true
  try {
    const res = await api.exportMigrationBundle(migExportPass.value)
    migExportPass.value = ''
    migExportConfirm.value = ''
    emit(
      'notify',
      'success',
      `已导出五域加密迁移包「${res.filename}」(${Math.max(1, Math.round(res.size_bytes / 1024))} KiB)`
    )
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导出 .rpbak 迁移包失败')
  } finally {
    migExportBusy.value = false
  }
}

async function handleImportMigrationBundle() {
  if (!migImportFile.value) {
    emit('notify', 'warn', '请先选择要恢复的 .rpbak 迁移文件')
    return
  }
  if (Array.from(migImportPass.value.trim()).length < 12) {
    emit('notify', 'warn', '请输入至少 12 位一次性迁移解密口令')
    return
  }
  migImportBusy.value = true
  try {
    const sum = await api.importMigrationBundle({
      file: migImportFile.value,
      passphrase: migImportPass.value,
      conflictPolicy: migConflictPolicy.value
    })
    migImportSummary.value = sum
    migImportPass.value = ''
    migImportFile.value = null
    if (migFileInputEl.value) {
      migFileInputEl.value.value = ''
    }
    emit(
      'notify',
      'success',
      `迁移恢复完成：账号 ${sum.accounts_restored} 个、挂载 ${sum.mounts_restored} 条、备份规则 ${sum.backups_restored} 条（已重封 ${sum.vault_domains_sealed.length} 类密域）`
    )
    void loadVaultStatus()
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '导入 .rpbak 迁移包失败')
  } finally {
    migImportBusy.value = false
  }
}

onMounted(() => {
  void Promise.all([loadVaultStatus(), loadVFSSettings()])
})
</script>

<template>
  <RpInsetList
    title="主密码双因子保险箱"
    footer="开启后，每次启动 RockPan 需先输入主密码解锁加密密钥才恢复自动挂载；修改主密码采用 O(1) 密匙信封重封装，主密码永不落盘。"
  >
    <RpRow
      :title="hasMasterPwd ? '主密码双因子保护：已开启' : '主密码双因子保护：未开启'"
      :subtitle="
        hasMasterPwd
          ? '重启或手动锁定后需输入主密码解锁；也支持通过环境变量 ROCKPAN_MASTER_PASSWORD 无头解封'
          : '当前仅依赖本机系统硬件密钥（DPAPI / Android Keystore / 0600 Keyfile）自动解锁'
      "
      :status-dot="hasMasterPwd ? 'ok' : 'idle'"
    >
      <template #icon>
        <ShieldCheck :size="18" :stroke-width="1.6" />
      </template>
      <template v-if="hasMasterPwd" #trailing>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="vaultBusy"
          aria-label="立即锁定保险箱"
          @click="handleLockVaultNow"
        >
          <Lock :size="15" :stroke-width="1.5" />
          <span>立即锁定</span>
        </button>
      </template>
    </RpRow>

    <form class="rp-pair-panel" @submit.prevent="handleSubmitMasterPassword">
      <div v-if="hasMasterPwd" class="rp-vault-seg-wrap">
        <RpSegmented
          :model-value="vaultActionTab"
          :options="vaultSegOptions"
          aria-label="选择主密码操作类型"
          :disabled="vaultBusy"
          @update:model-value="(val) => (vaultActionTab = val as 'change' | 'disable')"
        />
      </div>

      <div class="rp-pair-panel__row">
        <div v-if="hasMasterPwd" class="rp-pair-panel__field">
          <label class="rp-label" for="vault-cur-pwd">当前主密码</label>
          <input
            id="vault-cur-pwd"
            v-model="vaultCurPwd"
            type="password"
            class="rp-input"
            autocomplete="current-password"
            placeholder="请输入当前主密码"
            :disabled="vaultBusy"
          />
        </div>

        <template v-if="!hasMasterPwd || vaultActionTab === 'change'">
          <div class="rp-pair-panel__field">
            <label class="rp-label" for="vault-new-pwd">
              {{ hasMasterPwd ? '新主密码（≥8 位）' : '设置主密码（≥8 位）' }}
            </label>
            <input
              id="vault-new-pwd"
              v-model="vaultNewPwd"
              type="password"
              class="rp-input"
              autocomplete="new-password"
              placeholder="至少 8 位字符（建议字母+数字+符号）"
              :disabled="vaultBusy"
            />
          </div>
          <div class="rp-pair-panel__field">
            <label class="rp-label" for="vault-confirm-pwd">确认主密码</label>
            <input
              id="vault-confirm-pwd"
              v-model="vaultConfirmPwd"
              type="password"
              class="rp-input"
              autocomplete="new-password"
              placeholder="再次输入以确认"
              :disabled="vaultBusy"
            />
          </div>
        </template>
      </div>

      <p v-if="hasMasterPwd && vaultActionTab === 'disable'" class="rp-hint rp-vault-warn">
        关闭主密码后，本机将退回仅靠当前系统登录凭据自动解锁模式。
      </p>

      <div class="rp-pair-panel__actions">
        <button
          type="submit"
          class="rp-btn"
          :class="hasMasterPwd && vaultActionTab === 'disable' ? 'rp-btn--ghost' : 'rp-btn--primary'"
          :disabled="vaultBusy"
        >
          <KeyRound :size="15" :stroke-width="1.5" />
          <span>
            {{
              !hasMasterPwd
                ? '开启主密码保护'
                : vaultActionTab === 'change'
                  ? '保存新主密码'
                  : '确认关闭主密码'
            }}
          </span>
        </button>
      </div>
    </form>
  </RpInsetList>

  <RpInsetList title="云端防误删护栏">
    <RpRow
      title="允许在软件内删除云端文件或文件夹"
      :subtitle="
        vfsAllowDelete
          ? '已开启（高风险）：执行删除前仍须完整输入目标名称二次确认，操作写入脱敏审计记录'
          : '默认关闭（防误删护栏）：仅允许在文件工作区执行新建、重命名、移动与跨盘复制'
      "
      :status-dot="vfsAllowDelete ? 'degraded' : 'ok'"
    >
      <template #icon>
        <Trash2 :size="18" :stroke-width="1.6" />
      </template>
      <template #trailing>
        <RpSwitch
          :model-value="vfsAllowDelete"
          :disabled="vfsSettingBusy"
          label="允许在文件工作区删除云端文件或文件夹"
          @update:model-value="handleToggleVFSDelete"
        />
      </template>
    </RpRow>
  </RpInsetList>

  <RpInsetList
    title="换机加密迁移包（.rpbak 五域重封）"
    footer="采用 Argon2id（64 MiB / 3 轮 / 4 线程）与 AES-256-GCM(AAD) 封装全部 5 类保险箱密域（网盘凭据、透明加密口令、外链 RPC 密钥、局域网 WebDAV 凭据、设备配对码）及备份限速策略；导出/导入均强制要求 ≥12 位一次性口令，且导入失败不会污染已有配置。"
  >
    <RpRow
      title="跨设备 1 分钟无缝迁出与重封恢复"
      subtitle="在新设备先完成保险箱解锁，再导入旧机导出的 .rpbak 即可自动以新设备硬件密钥重封所有凭据"
      status-dot="ok"
    >
      <template #icon>
        <FileArchive :size="18" :stroke-width="1.6" />
      </template>
    </RpRow>

    <div class="rp-pair-panel">
      <div class="rp-vault-seg-wrap">
        <RpSegmented
          :model-value="migTab"
          :options="migTabOptions"
          aria-label="选择迁移包导出或导入模式"
          :disabled="migExportBusy || migImportBusy"
          @update:model-value="(val) => (migTab = val as 'export' | 'import')"
        />
      </div>

      <form v-if="migTab === 'export'" class="rp-mig-form" @submit.prevent="handleExportMigrationBundle">
        <div class="rp-pair-panel__row">
          <div class="rp-pair-panel__field">
            <label class="rp-label" for="mig-export-pass">
              一次性迁移口令（当前 {{ Array.from(migExportPass.trim()).length }}/12+ 位）
            </label>
            <input
              id="mig-export-pass"
              v-model="migExportPass"
              type="password"
              class="rp-input"
              autocomplete="new-password"
              placeholder="请设定至少 12 位临时高强度口令"
              :disabled="migExportBusy"
            />
          </div>
          <div class="rp-pair-panel__field">
            <label class="rp-label" for="mig-export-confirm">确认迁移口令</label>
            <input
              id="mig-export-confirm"
              v-model="migExportConfirm"
              type="password"
              class="rp-input"
              autocomplete="new-password"
              placeholder="再次输入一次性迁移口令"
              :disabled="migExportBusy"
            />
          </div>
        </div>
        <div class="rp-pair-panel__actions">
          <button
            type="submit"
            class="rp-btn rp-btn--primary"
            :disabled="migExportBusy || Array.from(migExportPass.trim()).length < 12"
          >
            <Download :size="15" :stroke-width="1.5" />
            <span>{{ migExportBusy ? '正在五域封装…' : '导出加密迁移包 (.rpbak)' }}</span>
          </button>
        </div>
      </form>

      <form v-else class="rp-mig-form" @submit.prevent="handleImportMigrationBundle">
        <div class="rp-pair-panel__row">
          <div class="rp-pair-panel__field">
            <label class="rp-label" for="mig-import-file">选择 .rpbak 迁移文件</label>
            <input
              id="mig-import-file"
              ref="migFileInputEl"
              type="file"
              accept=".rpbak,application/octet-stream"
              class="rp-input"
              :disabled="migImportBusy"
              @change="handleMigFileChanged"
            />
          </div>
          <div class="rp-pair-panel__field">
            <label class="rp-label" for="mig-import-pass">一次性迁移解密口令（≥12 位）</label>
            <input
              id="mig-import-pass"
              v-model="migImportPass"
              type="password"
              class="rp-input"
              autocomplete="off"
              placeholder="输入导出时设定的一次性迁移口令"
              :disabled="migImportBusy"
            />
          </div>
          <div class="rp-pair-panel__field">
            <label class="rp-label" for="mig-conflict-policy">同名账号与配置冲突策略</label>
            <select
              id="mig-conflict-policy"
              v-model="migConflictPolicy"
              class="rp-select"
              :disabled="migImportBusy"
            >
              <option value="skip">保留本机已有同名项（跳过冲突）</option>
              <option value="overwrite">覆盖本机已有同名项（完整还原）</option>
            </select>
          </div>
        </div>

        <div v-if="migImportSummary" class="rp-mig-summary" role="status">
          <span>
            已还原：账号 {{ migImportSummary.accounts_restored }} 个（跳过 {{ migImportSummary.accounts_skipped }}），挂载 {{ migImportSummary.mounts_restored }} 条，备份规则 {{ migImportSummary.backups_restored }} 条，偏好 {{ migImportSummary.prefs_restored }} 项；已重封密域：{{ migImportSummary.vault_domains_sealed.join('、') || '无密文域' }}
          </span>
        </div>

        <div class="rp-pair-panel__actions">
          <button
            type="submit"
            class="rp-btn rp-btn--primary"
            :disabled="migImportBusy || !migImportFile || Array.from(migImportPass.trim()).length < 12"
          >
            <Upload :size="15" :stroke-width="1.5" />
            <span>{{ migImportBusy ? '正在校验并重封入库…' : '导入并重封到本机' }}</span>
          </button>
        </div>
      </form>
    </div>
  </RpInsetList>

  <RpInsetList title="安全与隐私红线（默认强锁定）">
    <RpRow
      title="三层凭据加密保险箱"
      subtitle="Argon2id + 平台硬件密钥 + AES-256-GCM(AAD)，零明文落盘与日志脱敏"
      status-dot="ok"
    />
    <RpRow
      title="第三方在线令牌服务硬拦截"
      subtitle="传输层默认阻断非授权外发与明文请求；官方通道仅使用构建注入或个人授权凭据"
      status-dot="ok"
    />
    <RpRow
      title="本机回环鉴权隔离"
      :subtitle="`本机服务 (${gatewayAddr}) 与界面桥接层均绑定 127.0.0.1 并校验随机会话凭据`"
      status-dot="ok"
    />
  </RpInsetList>
</template>

<style scoped>
.rp-pair-panel {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-pair-panel__row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(14rem, 1fr));
  gap: var(--space-3);
}

.rp-pair-panel__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
}

.rp-pair-panel__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-vault-seg-wrap {
  display: flex;
  align-items: center;
}

.rp-hint {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-vault-warn {
  margin: 0;
  color: var(--color-orange-text);
}

.rp-mig-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
}

.rp-mig-summary {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
  font-size: var(--text-caption);
  line-height: 1.5;
}
</style>
