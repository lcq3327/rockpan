<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { FolderOpen, RefreshCw, ShieldAlert } from 'lucide-vue-next'
import {
  api,
  type AccountItem,
  type BackupFailureDTO,
  type BackupJobItem,
  type BackupStateResponse,
  type DriveEntityDTO,
  type MountItem
} from '../../api/client'
import RpFileBrowserSheet, { type BrowserSelectedResult } from '../RpFileBrowserSheet.vue'
import RpInsetList from '../RpInsetList.vue'
import RpRow from '../RpRow.vue'
import RpSegmented, { type SegmentedOption } from '../RpSegmented.vue'
import RpSheet from '../RpSheet.vue'
import RpSwitch from '../RpSwitch.vue'

const props = defineProps<{
  showList: boolean
  jobs: BackupJobItem[]
  drives?: DriveEntityDTO[]
  accounts: AccountItem[]
  mounts: MountItem[]
  loading?: boolean
}>()

const emit = defineEmits<{
  refresh: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const localBusy = ref(false)
const showBackupSheet = ref(false)
const backupInspectJob = ref<BackupJobItem | null>(null)
const backupInspectLoading = ref(false)
const backupInspectState = ref<BackupStateResponse | null>(null)
const backupInspectFailures = ref<BackupFailureDTO[]>([])

const hasAndroidHost = computed(() => typeof window !== 'undefined' && Boolean(window.RockPanAndroid))
const androidStorageGranted = ref(true)

function syncAndroidStorageState() {
  if (typeof window === 'undefined' || !window.RockPanAndroid?.getDeviceInfo) {
    androidStorageGranted.value = true
    return
  }
  try {
    const parsed = JSON.parse(window.RockPanAndroid.getDeviceInfo()) as {
      storage_all_files_granted?: boolean
    }
    androidStorageGranted.value = Boolean(parsed.storage_all_files_granted)
  } catch {
    androidStorageGranted.value = false
  }
}

function selectAndroidQuickDir(dirPath: string, defaultLabel: string) {
  backupForm.localDir = dirPath
  if (!backupForm.label.trim()) {
    backupForm.label = defaultLabel
  }
}

function openAndroidStorageSettings() {
  window.RockPanAndroid?.hapticTick?.()
  window.RockPanAndroid?.openStoragePermissionSettings?.()
}

onMounted(() => {
  syncAndroidStorageState()
  window.addEventListener('rockpan:android-hints-updated', syncAndroidStorageState)
})

onBeforeUnmount(() => {
  window.removeEventListener('rockpan:android-hints-updated', syncAndroidStorageState)
})

const backupSourceKindOptions: SegmentedOption[] = [
  { value: 'local', label: '本地 → 网盘' },
  { value: 'cloud', label: '网盘 → 网盘' }
]

const backupDeletePolicyOptions: SegmentedOption[] = [
  { value: 'keep', label: '保留目标独有' },
  { value: 'mirror', label: '镜像严格一致' }
]

const backupSchedulePresets = [
  { value: '', label: '仅手动执行' },
  { value: '0 * * * *', label: '每小时整点 (0 * * * *)' },
  { value: '0 */6 * * *', label: '每 6 小时 (0 */6 * * *)' },
  { value: '0 2 * * *', label: '每天凌晨 2 点 (0 2 * * *)' },
  { value: 'custom', label: '自定义 Cron 表达式' }
]

const backupForm = reactive({
  id: '',
  sourceKind: 'local' as 'local' | 'cloud',
  sourceAccountId: '',
  sourceVFSDir: '',
  accountId: '',
  label: '',
  localDir: '',
  remoteVFSDir: '',
  extraSubdir: '',
  schedulePreset: '',
  scheduleCron: '',
  deletePolicy: 'keep' as 'keep' | 'mirror',
  confirmMirror: '',
  ignoreRules: '',
  verifyHash: true,
  wifiOnly: false,
  enabled: true,
  runNow: true
})

type BackupPickerTarget =
  | 'backup-local-dir'
  | 'backup-source-cloud-dir'
  | 'backup-remote-dir'

const pickerState = reactive<{
  open: boolean
  target: BackupPickerTarget
  source: 'vfs' | 'local'
  initialPath: string
  title: string
  confirmLabel: string
}>({
  open: false,
  target: 'backup-local-dir',
  source: 'local',
  initialPath: '',
  title: '',
  confirmLabel: ''
})

const backupCloudOptions = computed(() => {
  const seen = new Set<string>()
  const list: Array<{ accountId: string; displayName: string }> = []
  for (const d of props.drives ?? []) {
    if (d.is_temp_share || !d.id || seen.has(d.id)) continue
    seen.add(d.id)
    list.push({
      accountId: d.id,
      displayName: d.name || d.driver_title || d.driver
    })
  }
  for (const a of props.accounts) {
    if (seen.has(a.id)) continue
    seen.add(a.id)
    list.push({
      accountId: a.id,
      displayName: `${a.label} (${a.driver})`
    })
  }
  return list
})

function readableDriveName(accId?: string, vfsPath?: string): string {
  let matchedAccId = accId || ''
  if (!matchedAccId && vfsPath) {
    const clean = vfsPath.replace(/\\/g, '/')
    const m = props.mounts.find(
      (item) => clean === item.vfs_path || clean.startsWith(item.vfs_path + '/')
    )
    if (m) matchedAccId = m.account_id
  }
  if (matchedAccId) {
    const drv = props.drives?.find((d) => !d.is_temp_share && d.id === matchedAccId)
    if (drv) return drv.name || drv.driver_title || '我的网盘'
    const acc = props.accounts.find((a) => a.id === matchedAccId)
    if (acc) return acc.label || acc.driver
  }
  return '我的网盘'
}

function formatCloudLocation(vfsPath: string, accId?: string): string {
  const raw = (vfsPath || '').replace(/\\/g, '/').trim()
  const driveName = readableDriveName(accId, raw)
  if (!raw || raw === '/') {
    return `${driveName} / 根目录`
  }
  const sortedMounts = [...props.mounts].sort((a, b) => b.vfs_path.length - a.vfs_path.length)
  for (const m of sortedMounts) {
    const base = m.vfs_path.replace(/\/+$/, '')
    if (!base) continue
    if (raw === base) {
      return `${readableDriveName(m.account_id || accId)} / 根目录`
    }
    if (raw.startsWith(base + '/')) {
      const rel = raw.slice(base.length + 1)
      return `${readableDriveName(m.account_id || accId)} / ${rel}`
    }
  }
  const stripped = raw.replace(/^\/+/, '')
  return stripped ? `${driveName} / ${stripped}` : `${driveName} / 根目录`
}

function mountRootForAccount(accId: string): string {
  const m = props.mounts.find((item) => item.account_id === accId && item.active)
  if (m) return m.vfs_path
  const anyM = props.mounts.find((item) => item.account_id === accId)
  return anyM ? anyM.vfs_path : '/'
}

function defaultMountPrefixForAccount(accId: string): string {
  const m = props.mounts.find((item) => item.account_id === accId)
  return m ? m.vfs_path : '/'
}

function openNewBackup() {
  const firstAcc = props.mounts[0]?.account_id || props.accounts[0]?.id || ''
  const secondAcc =
    backupCloudOptions.value.find((o) => o.accountId !== firstAcc)?.accountId || firstAcc
  backupForm.id = ''
  backupForm.sourceKind = 'local'
  backupForm.sourceAccountId = firstAcc
  backupForm.sourceVFSDir = defaultMountPrefixForAccount(firstAcc)
  backupForm.accountId = secondAcc
  backupForm.label = ''
  backupForm.localDir = ''
  backupForm.remoteVFSDir = defaultMountPrefixForAccount(secondAcc)
  backupForm.extraSubdir = 'Backup'
  backupForm.schedulePreset = ''
  backupForm.scheduleCron = ''
  backupForm.deletePolicy = 'keep'
  backupForm.confirmMirror = ''
  backupForm.ignoreRules = ''
  backupForm.verifyHash = true
  backupForm.wifiOnly = hasAndroidHost.value
  backupForm.enabled = true
  backupForm.runNow = true
  showBackupSheet.value = true
}

function openEditBackup(job: BackupJobItem) {
  const srcKind = job.source_kind === 'cloud' ? 'cloud' : 'local'
  const knownPresets = ['', '0 * * * *', '0 */6 * * *', '0 2 * * *']
  const cron = job.schedule_cron || ''
  backupForm.id = job.id
  backupForm.sourceKind = srcKind
  backupForm.sourceAccountId =
    job.source_account_id || props.mounts[0]?.account_id || props.accounts[0]?.id || ''
  backupForm.sourceVFSDir =
    job.source_vfs_dir || defaultMountPrefixForAccount(backupForm.sourceAccountId)
  backupForm.accountId = job.account_id
  backupForm.label = job.label
  backupForm.localDir = job.local_dir
  backupForm.remoteVFSDir = job.remote_vfs_dir
  backupForm.extraSubdir = ''
  backupForm.schedulePreset = knownPresets.includes(cron) ? cron : 'custom'
  backupForm.scheduleCron = cron
  backupForm.deletePolicy = job.delete_policy === 'mirror' ? 'mirror' : 'keep'
  backupForm.confirmMirror = ''
  backupForm.ignoreRules = job.ignore_rules || ''
  backupForm.verifyHash = job.verify_hash !== false
  backupForm.wifiOnly = Boolean(job.wifi_only)
  backupForm.enabled = job.enabled !== false
  backupForm.runNow = false
  showBackupSheet.value = true
}

function handleBackupSourceKindChange(val: string) {
  const next = val === 'cloud' ? 'cloud' : 'local'
  backupForm.sourceKind = next
  if (next === 'cloud') {
    if (!backupForm.sourceAccountId) {
      backupForm.sourceAccountId = props.mounts[0]?.account_id || props.accounts[0]?.id || ''
    }
    if (!backupForm.sourceVFSDir || backupForm.sourceVFSDir === '/') {
      backupForm.sourceVFSDir = defaultMountPrefixForAccount(backupForm.sourceAccountId)
    }
    if (backupForm.accountId === backupForm.sourceAccountId) {
      const alt = backupCloudOptions.value.find(
        (o) => o.accountId !== backupForm.sourceAccountId
      )?.accountId
      if (alt) {
        backupForm.accountId = alt
        backupForm.remoteVFSDir = defaultMountPrefixForAccount(alt)
      }
    }
  }
}

function handleBackupSchedulePresetChange() {
  if (backupForm.schedulePreset !== 'custom') {
    backupForm.scheduleCron = backupForm.schedulePreset
  }
}

function openPicker(target: BackupPickerTarget) {
  pickerState.target = target
  switch (target) {
    case 'backup-local-dir':
      pickerState.source = 'local'
      pickerState.initialPath = backupForm.localDir.trim()
      pickerState.title = '选择本地待备份源文件夹'
      pickerState.confirmLabel = '使用此本地目录'
      break
    case 'backup-source-cloud-dir':
      pickerState.source = 'vfs'
      pickerState.initialPath =
        backupForm.sourceVFSDir.trim() || mountRootForAccount(backupForm.sourceAccountId)
      pickerState.title = '选择同步源网盘目录'
      pickerState.confirmLabel = '以此目录为同步源'
      break
    case 'backup-remote-dir':
      pickerState.source = 'vfs'
      pickerState.initialPath =
        backupForm.remoteVFSDir.trim() || mountRootForAccount(backupForm.accountId)
      pickerState.title = '选择云端备份目标目录'
      pickerState.confirmLabel = '使用此云端目录'
      break
  }
  pickerState.open = true
}

function handlePickerConfirm(res: BrowserSelectedResult) {
  pickerState.open = false
  switch (pickerState.target) {
    case 'backup-local-dir':
      backupForm.localDir = res.currentPath
      break
    case 'backup-source-cloud-dir':
      backupForm.sourceVFSDir = res.currentPath
      if (res.accountId) {
        backupForm.sourceAccountId = res.accountId
      }
      break
    case 'backup-remote-dir':
      backupForm.remoteVFSDir = res.currentPath
      if (res.accountId) {
        backupForm.accountId = res.accountId
      }
      break
  }
}

function backupJobSubtitle(job: BackupJobItem): string {
  const isCloud = job.source_kind === 'cloud'
  const srcPart = isCloud
    ? `[云盘同步] ${formatCloudLocation(job.source_vfs_dir || '/', job.source_account_id)}`
    : `[本地备份] ${job.local_dir || '--'}`
  const dstPart = formatCloudLocation(job.remote_vfs_dir, job.account_id)
  const tags: string[] = []
  if (!job.enabled) tags.push('已停用')
  if (job.schedule_cron) tags.push(`定时 ${job.schedule_cron}`)
  if (job.delete_policy === 'mirror') tags.push('镜像一致')
  if (job.wifi_only) tags.push('仅 Wi-Fi')
  if (job.last_status) tags.push(job.last_status)
  return `${srcPart}  →  ${dstPart}${tags.length > 0 ? ' · ' + tags.join(' · ') : ''}`
}

async function openBackupDetails(job: BackupJobItem) {
  backupInspectJob.value = job
  backupInspectLoading.value = true
  backupInspectState.value = null
  backupInspectFailures.value = []
  try {
    const [stRes, failRes] = await Promise.all([
      api.getBackupState(job.id).catch(() => null),
      api.listBackupFailures(job.id).catch(() => null)
    ])
    backupInspectState.value = stRes
    backupInspectFailures.value = failRes?.failures ?? []
  } finally {
    backupInspectLoading.value = false
  }
}

async function handleSaveBackup() {
  const baseRemote = backupForm.remoteVFSDir.trim().replace(/\/+$/, '') || '/'
  const sub = backupForm.extraSubdir.trim().replace(/^[\\/]+|[\\/]+$/g, '')
  const targetRemoteDir = sub ? (baseRemote === '/' ? `/${sub}` : `${baseRemote}/${sub}`) : baseRemote
  if (!backupForm.accountId || !targetRemoteDir || targetRemoteDir === '/') {
    emit('notify', 'warn', '请选择目标网盘与目标存储目录')
    return
  }
  if (backupForm.sourceKind === 'cloud') {
    const cleanSrc = backupForm.sourceVFSDir.trim().replace(/\/+$/, '') || '/'
    if (cleanSrc === '/') {
      emit('notify', 'warn', '请选择具体的源云端同步文件夹')
      return
    }
    if (
      targetRemoteDir === cleanSrc ||
      targetRemoteDir.startsWith(`${cleanSrc}/`) ||
      cleanSrc.startsWith(`${targetRemoteDir}/`)
    ) {
      emit('notify', 'warn', '源云端目录与目标云端目录不能相同或互为父子目录')
      return
    }
  } else if (!backupForm.localDir.trim()) {
    emit('notify', 'warn', '请选择待备份的本地源文件夹')
    return
  }
  if (backupForm.deletePolicy === 'mirror') {
    if (!backupForm.label.trim()) {
      emit('notify', 'warn', '启用镜像删除模式必须先填写规则名称')
      return
    }
    if (backupForm.confirmMirror.trim() !== backupForm.label.trim()) {
      emit('notify', 'warn', '请准确输入上方规则名称以确认开启镜像删除模式')
      return
    }
  }

  localBusy.value = true
  try {
    const cronVal =
      backupForm.schedulePreset === 'custom'
        ? backupForm.scheduleCron.trim()
        : backupForm.schedulePreset
    const res = await api.saveBackupJob({
      id: backupForm.id || undefined,
      source_kind: backupForm.sourceKind,
      source_account_id: backupForm.sourceKind === 'cloud' ? backupForm.sourceAccountId : '',
      source_vfs_dir: backupForm.sourceKind === 'cloud' ? backupForm.sourceVFSDir.trim() : '',
      account_id: backupForm.accountId,
      label: backupForm.label.trim(),
      local_dir: backupForm.sourceKind === 'local' ? backupForm.localDir.trim() : '',
      remote_vfs_dir: targetRemoteDir,
      schedule_cron: cronVal,
      delete_policy: backupForm.deletePolicy,
      confirm_mirror: backupForm.deletePolicy === 'mirror' ? backupForm.confirmMirror.trim() : '',
      ignore_rules: backupForm.ignoreRules,
      verify_hash: backupForm.verifyHash,
      wifi_only: backupForm.wifiOnly,
      enabled: backupForm.enabled,
      run_now: backupForm.runNow
    })
    showBackupSheet.value = false
    const kindWord = backupForm.sourceKind === 'cloud' ? '跨盘同步规则' : '本地备份规则'
    emit(
      'notify',
      'success',
      res.summary ? `${kindWord}已启动：${res.summary.message}` : `${kindWord}已保存`
    )
    emit('refresh')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存同步规则失败')
  } finally {
    localBusy.value = false
  }
}

async function handleTriggerBackup(job: BackupJobItem) {
  localBusy.value = true
  try {
    const sum = await api.runBackupJob(job.id)
    emit('notify', 'success', sum.message)
    emit('refresh')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '执行增量扫描失败')
  } finally {
    localBusy.value = false
  }
}

async function handleDeleteBackup(job: BackupJobItem) {
  localBusy.value = true
  try {
    await api.deleteBackupJob(job.id)
    emit('notify', 'info', `已移除备份规则「${job.label}」`)
    emit('refresh')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '删除备份规则失败')
  } finally {
    localBusy.value = false
  }
}

defineExpose({
  openNewBackup
})
</script>

<template>
  <RpInsetList
    v-if="showList"
    title="自动增量同步与多盘冗余规则"
    :loading="loading && jobs.length === 0"
    :empty="jobs.length === 0"
    empty-text="尚未配置同步规则 — 点击右上角「新建同步 / 备份」支持本地文件夹备份或网盘→网盘多盘冗余同步"
    footer="支持零下载元数据/Hash 差异比对、Cron 定时触发、忽略规则过滤与单文件 3 次失败重试，默认仅增量追加不删除目标文件。"
  >
    <RpRow
      v-for="job in jobs"
      :key="job.id"
      :title="job.label"
      :subtitle="backupJobSubtitle(job)"
      :status-dot="job.enabled ? 'ok' : undefined"
    >
      <template #trailing>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="localBusy"
          @click="handleTriggerBackup(job)"
        >
          <RefreshCw :size="15" :stroke-width="1.5" />
          <span>立即同步</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="localBusy"
          @click="openBackupDetails(job)"
        >
          <span>明细</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--ghost"
          :disabled="localBusy"
          @click="openEditBackup(job)"
        >
          <span>编辑</span>
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--danger-text"
          :disabled="localBusy"
          @click="handleDeleteBackup(job)"
        >
          <span>移除</span>
        </button>
      </template>
    </RpRow>
  </RpInsetList>

  <!-- 新建 / 编辑增量同步与多盘冗余备份规则 Sheet -->
  <RpSheet
    :open="showBackupSheet"
    :title="backupForm.id ? '编辑自动增量同步规则' : '新建自动增量同步 / 冗余备份'"
    @close="showBackupSheet = false"
  >
    <div>
      <div class="rp-label">同步源类型</div>
      <RpSegmented
        :model-value="backupForm.sourceKind"
        :options="backupSourceKindOptions"
        aria-label="选择同步源类型"
        @update:model-value="handleBackupSourceKindChange"
      />
    </div>

    <div>
      <label class="rp-label" for="bk-label">
        规则名称{{ backupForm.deletePolicy === 'mirror' ? '（镜像模式必填）' : '（可选）' }}
      </label>
      <input
        id="bk-label"
        v-model="backupForm.label"
        class="rp-input"
        :placeholder="
          backupForm.sourceKind === 'cloud'
            ? '例如：百度盘工作目录冗余同步至夸克盘'
            : '例如：工作文档每日备份'
        "
      />
    </div>

    <template v-if="backupForm.sourceKind === 'cloud'">
      <div>
        <label class="rp-label" for="bk-src-acc">同步源网盘</label>
        <select
          id="bk-src-acc"
          v-model="backupForm.sourceAccountId"
          class="rp-select"
          @change="backupForm.sourceVFSDir = defaultMountPrefixForAccount(backupForm.sourceAccountId)"
        >
          <option v-for="opt in backupCloudOptions" :key="opt.accountId" :value="opt.accountId">
            {{ opt.displayName }}
          </option>
        </select>
      </div>

      <div>
        <label class="rp-label" for="bk-src-vfs">源云端文件夹</label>
        <div class="rp-picker-field">
          <div id="bk-src-vfs" class="rp-location-pill" role="status">
            {{ formatCloudLocation(backupForm.sourceVFSDir, backupForm.sourceAccountId) }}
          </div>
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-picker-field__btn"
            @click="openPicker('backup-source-cloud-dir')"
          >
            <FolderOpen :size="15" :stroke-width="1.5" />
            <span>浏览源目录…</span>
          </button>
        </div>
      </div>
    </template>

    <div v-else>
      <label class="rp-label" for="bk-local">本地源文件夹路径</label>
      <div class="rp-picker-field">
        <input
          id="bk-local"
          v-model="backupForm.localDir"
          class="rp-input"
          placeholder="点击右侧浏览选择，或手动输入本地绝对路径"
        />
        <button
          type="button"
          class="rp-btn rp-btn--secondary rp-picker-field__btn"
          @click="openPicker('backup-local-dir')"
        >
          <FolderOpen :size="15" :stroke-width="1.5" />
          <span>浏览选择…</span>
        </button>
      </div>
      <div v-if="hasAndroidHost" class="rp-android-quick-dirs">
        <button
          type="button"
          class="rp-btn rp-btn--secondary rp-btn--sm"
          @click="selectAndroidQuickDir('/storage/emulated/0/DCIM/Camera', '手机相册自动备份')"
        >
          手机相册 (DCIM/Camera)
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--secondary rp-btn--sm"
          @click="selectAndroidQuickDir('/storage/emulated/0/Download', '手机下载目录备份')"
        >
          系统下载 (Download)
        </button>
      </div>
      <div v-if="hasAndroidHost && !androidStorageGranted" class="rp-android-storage-warn" role="status">
        <ShieldAlert :size="15" :stroke-width="1.6" />
        <span class="rp-android-storage-warn__text">
          需授予“所有文件访问”权限后，后台增量扫描才能读取手机相册与系统下载目录。
        </span>
        <button
          type="button"
          class="rp-btn rp-btn--secondary rp-btn--sm"
          @click="openAndroidStorageSettings"
        >
          授权本地存储
        </button>
      </div>
    </div>

    <div>
      <label class="rp-label" for="bk-acc">目标冗余网盘</label>
      <select
        id="bk-acc"
        v-model="backupForm.accountId"
        class="rp-select"
        @change="backupForm.remoteVFSDir = defaultMountPrefixForAccount(backupForm.accountId)"
      >
        <option v-for="opt in backupCloudOptions" :key="opt.accountId" :value="opt.accountId">
          {{ opt.displayName }}
        </option>
      </select>
    </div>

    <div>
      <label class="rp-label" for="bk-remote">目标云端文件夹（可选附加子目录）</label>
      <div class="rp-picker-field">
        <div id="bk-remote" class="rp-location-pill" role="status">
          {{ formatCloudLocation(backupForm.remoteVFSDir, backupForm.accountId) }}
        </div>
        <button
          type="button"
          class="rp-btn rp-btn--secondary rp-picker-field__btn"
          @click="openPicker('backup-remote-dir')"
        >
          <FolderOpen :size="15" :stroke-width="1.5" />
          <span>浏览目标…</span>
        </button>
      </div>
      <div class="rp-subdir-row">
        <label class="rp-label" for="bk-subdir">
          新建或指定子目录名（可选，留空直接存入所选目录）
        </label>
        <input
          id="bk-subdir"
          v-model="backupForm.extraSubdir"
          class="rp-input"
          placeholder="例如：BackupNotes（留空则直接使用上方目录）"
        />
      </div>
    </div>

    <div>
      <label class="rp-label" for="bk-cron-preset">自动定时调度（Cron）</label>
      <select
        id="bk-cron-preset"
        v-model="backupForm.schedulePreset"
        class="rp-select"
        @change="handleBackupSchedulePresetChange"
      >
        <option v-for="p in backupSchedulePresets" :key="p.value" :value="p.value">
          {{ p.label }}
        </option>
      </select>
      <div v-if="backupForm.schedulePreset === 'custom'" class="rp-subdir-row">
        <label class="rp-label" for="bk-cron-custom">自定义 Cron 表达式（5 段：分 时 日 月 周）</label>
        <input
          id="bk-cron-custom"
          v-model="backupForm.scheduleCron"
          class="rp-input rp-tabular"
          placeholder="例如：*/30 * * * * 或 0 3 * * 1-5"
        />
      </div>
    </div>

    <div>
      <div class="rp-label">源端已删除文件处理策略</div>
      <RpSegmented
        :model-value="backupForm.deletePolicy"
        :options="backupDeletePolicyOptions"
        aria-label="选择源端删除处理策略"
        @update:model-value="(val) => (backupForm.deletePolicy = val as 'keep' | 'mirror')"
      />
      <div v-if="backupForm.deletePolicy === 'mirror'" class="rp-backup-warn-box">
        <div class="rp-backup-warn-box__msg">
          <ShieldAlert :size="15" :stroke-width="1.6" />
          <span>
            警告：镜像一致模式下，源端删除的文件也会在目标网盘删除！为防止误操作，请完整输入上方规则名称确认。
          </span>
        </div>
        <label class="rp-label" for="bk-confirm-mirror">二次确认规则名称</label>
        <input
          id="bk-confirm-mirror"
          v-model="backupForm.confirmMirror"
          class="rp-input"
          :placeholder="`请输入「${backupForm.label.trim() || '规则名称'}」`"
        />
      </div>
    </div>

    <div>
      <label class="rp-label" for="bk-ignore">忽略规则（支持通配符与目录斜杠，一行一条）</label>
      <textarea
        id="bk-ignore"
        v-model="backupForm.ignoreRules"
        rows="3"
        class="rp-input rp-textarea"
        placeholder="例如：&#10;*.tmp&#10;node_modules/&#10;.git/"
      />
    </div>

    <div class="rp-inline-toggle">
      <div>
        <div class="rp-label">
          {{ backupForm.sourceKind === 'cloud' ? '零下载元数据与同算法 Hash 校验' : '启用 Hash 内容校验' }}
        </div>
        <div class="rp-hint">
          {{
            backupForm.sourceKind === 'cloud'
              ? '仅对比大小/修改时间与两盘返回的同算法摘要，绝不耗费流量下载源文件算哈希'
              : '当文件大小或时间戳变更时对比本地与云端哈希，避免内容相同重复上传'
          }}
        </div>
      </div>
      <RpSwitch v-model="backupForm.verifyHash" label="启用摘要比对" />
    </div>

    <div class="rp-inline-toggle">
      <div>
        <div class="rp-label">仅在非计费 Wi-Fi 下自动运行</div>
        <div class="rp-hint">处于蜂窝网络或计费连接时自动跳过本次自动扫描与传输</div>
      </div>
      <RpSwitch v-model="backupForm.wifiOnly" label="仅 Wi-Fi 运行" />
    </div>

    <div class="rp-inline-toggle">
      <div>
        <div class="rp-label">启用规则</div>
        <div class="rp-hint">关闭后将暂停该规则的 Cron 定时触发，仍可手动点立即同步</div>
      </div>
      <RpSwitch v-model="backupForm.enabled" label="启用同步规则" />
    </div>

    <div class="rp-inline-toggle">
      <div>
        <div class="rp-label">保存后立即执行一次增量扫描</div>
        <div class="rp-hint">自动对比差异并把新增/变更文件推入后台异步迁移队列</div>
      </div>
      <RpSwitch v-model="backupForm.runNow" label="保存后立即扫描" />
    </div>

    <template #footer>
      <button type="button" class="rp-btn rp-btn--ghost" @click="showBackupSheet = false">
        取消
      </button>
      <button
        type="button"
        class="rp-btn rp-btn--primary"
        :disabled="localBusy"
        @click="handleSaveBackup"
      >
        {{ backupForm.id ? '保存修改' : '保存规则' }}
      </button>
    </template>
  </RpSheet>

  <!-- 同步状态与单文件 3 次重试失败明细 Sheet -->
  <RpSheet
    :open="Boolean(backupInspectJob)"
    :title="backupInspectJob ? `同步明细 · ${backupInspectJob.label}` : '同步明细'"
    @close="backupInspectJob = null"
  >
    <template v-if="backupInspectJob">
      <div class="rp-backup-detail-meta">
        <div>{{ backupJobSubtitle(backupInspectJob) }}</div>
        <div v-if="backupInspectState" class="rp-backup-detail-stats rp-tabular">
          已记录基线 {{ backupInspectState.total }} 项 · 成功 {{ backupInspectState.synced_count }} 项 ·
          失败 {{ backupInspectState.failed_count }} 项
        </div>
      </div>

      <div v-if="backupInspectLoading" class="rp-hint">正在读取同步状态与失败明细…</div>
      <div v-else-if="backupInspectFailures.length === 0" class="rp-hint">
        当前同步规则暂无单文件失败记录。
      </div>
      <div v-else class="rp-backup-fail-list">
        <div
          v-for="item in backupInspectFailures"
          :key="item.rel_path"
          class="rp-backup-fail-item"
        >
          <div class="rp-backup-fail-item__top">
            <span class="rp-backup-fail-item__path">{{ item.rel_path }}</span>
            <span class="rp-backup-fail-item__badge rp-tabular">失败 {{ item.fail_count }} 次</span>
          </div>
          <div class="rp-backup-fail-item__err">{{ item.last_err }}</div>
        </div>
      </div>
    </template>
    <template #footer>
      <button type="button" class="rp-btn rp-btn--primary" @click="backupInspectJob = null">
        关闭
      </button>
    </template>
  </RpSheet>

  <RpFileBrowserSheet
    :open="pickerState.open"
    :source="pickerState.source"
    mode="dir"
    :initial-path="pickerState.initialPath"
    :title="pickerState.title"
    :confirm-label="pickerState.confirmLabel"
    @close="pickerState.open = false"
    @confirm="handlePickerConfirm"
  />
</template>

<style scoped>
.rp-picker-field {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-picker-field__btn {
  flex-shrink: 0;
  white-space: nowrap;
}

.rp-location-pill {
  flex: 1;
  min-width: 0;
  min-height: 2.75rem;
  display: flex;
  align-items: center;
  padding: 0 var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  color: var(--color-label-primary);
  font-size: var(--text-callout);
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-subdir-row {
  margin-top: var(--space-2);
}

.rp-inline-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
}

.rp-hint {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-textarea {
  min-height: 4.5rem;
  resize: vertical;
  font-family: var(--font-mono);
  font-size: var(--text-caption);
  line-height: 1.45;
  padding-top: var(--space-2);
  padding-bottom: var(--space-2);
}

.rp-backup-warn-box {
  margin-top: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-backup-warn-box__msg {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  font-size: var(--text-caption);
  font-weight: 600;
  line-height: 1.4;
}

.rp-backup-detail-meta {
  display: flex;
  flex-direction: column;
  gap: var(--space-1);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-backup-detail-stats {
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-backup-fail-list {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  max-height: 18rem;
  overflow-y: auto;
}

.rp-backup-fail-item {
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-red-tint);
  border: 1px solid var(--color-separator);
}

.rp-backup-fail-item__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-backup-fail-item__path {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rp-backup-fail-item__badge {
  flex-shrink: 0;
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-red-text);
}

.rp-backup-fail-item__err {
  margin-top: var(--space-1);
  font-size: var(--text-caption);
  color: var(--color-red-text);
}

.rp-android-quick-dirs {
  margin-top: var(--space-2);
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-android-storage-warn {
  margin-top: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  background-color: var(--color-bg-secondary);
  border: 1px solid var(--color-separator-strong);
  border-left: 3px solid var(--color-orange);
  color: var(--color-label-primary);
  font-size: var(--text-caption);
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
}

.rp-android-storage-warn__text {
  flex: 1 1 12rem;
  line-height: 1.4;
}
</style>
