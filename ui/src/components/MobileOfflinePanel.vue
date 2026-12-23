<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  BatteryCharging,
  Camera,
  CloudUpload,
  ExternalLink,
  HardDriveDownload,
  Pin,
  RefreshCw,
  Save,
  ShieldAlert,
  Trash2,
  Wifi
} from 'lucide-vue-next'
import {
  api,
  formatByteSize,
  formatTimestampSec,
  type DriveEntityDTO
} from '../api/client'
import {
  getMobilePhotoBackup,
  listOfflineCache,
  pinOfflineCache,
  removeOfflineCache,
  runMobilePhotoBackup,
  saveMobilePhotoBackup,
  syncOfflineCache,
  type MobilePhotoBackupConfigDTO,
  type OfflineCacheItemDTO,
  type OfflineCacheStatus
} from '../api/p6'
import RpBanner from './RpBanner.vue'
import RpInsetList from './RpInsetList.vue'
import RpRow from './RpRow.vue'
import RpSwitch from './RpSwitch.vue'

const props = withDefaults(
  defineProps<{
    drives?: DriveEntityDTO[]
  }>(),
  {
    drives: () => []
  }
)

const emit = defineEmits<{
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const bannerTone = ref<'info' | 'success' | 'warn' | 'error'>('info')
const bannerMsg = ref('')

const loadedDrives = ref<DriveEntityDTO[]>([])
const loadingCache = ref(false)
const syncingAll = ref(false)
const syncingId = ref('')
const removingId = ref('')
const pinning = ref(false)

const capBytes = ref(512 * 1024 * 1024)
const usedBytes = ref(0)
const cacheItems = ref<OfflineCacheItemDTO[]>([])
const pinAccountId = ref('')
const pinVfsPath = ref('')

const loadingBackup = ref(false)
const savingBackup = ref(false)
const runningBackup = ref(false)
const backupConfig = ref<MobilePhotoBackupConfigDTO | null>(null)

const formEnabled = ref(false)
const formAccountId = ref('')
const formTargetDir = ref('/手机相册备份')
const formSourceDirsText = ref('/storage/emulated/0/DCIM/Camera\n/storage/emulated/0/Pictures')
const formWifiOnly = ref(true)
const formChargingOnly = ref(false)
const formBatteryMinPct = ref(20)
const formIntervalMin = ref(30)

const availableDrives = computed<DriveEntityDTO[]>(() =>
  props.drives.length > 0 ? props.drives : loadedDrives.value
)

const writableDrives = computed<DriveEntityDTO[]>(() =>
  availableDrives.value.filter((d) => !d.is_temp_share && !d.is_union_pool && !d.read_only)
)

const cacheUsagePct = computed(() => {
  if (!capBytes.value || capBytes.value <= 0) return 0
  return Math.min(100, Math.round((usedBytes.value / capBytes.value) * 100))
})

const cacheUsageBarToneClass = computed(() => {
  if (cacheUsagePct.value >= 95) return 'rp-mobile-quota__fill--danger'
  if (cacheUsagePct.value >= 80) return 'rp-mobile-quota__fill--warn'
  return 'rp-mobile-quota__fill--normal'
})

function pushNotice(tone: 'info' | 'success' | 'warn' | 'error', msg: string) {
  bannerTone.value = tone
  bannerMsg.value = msg
  emit('notify', tone, msg)
}

function statusBadgeLabel(st: OfflineCacheStatus): string {
  switch (st) {
    case 'cached':
      return '已缓存'
    case 'pending':
      return '待同步'
    case 'stale':
      return '待更新'
    case 'error':
      return '已拦截/异常'
    default:
      return st
  }
}

function statusBadgeClass(st: OfflineCacheStatus): string {
  switch (st) {
    case 'cached':
      return 'rp-badge--ok'
    case 'pending':
    case 'stale':
      return 'rp-badge--warn'
    case 'error':
      return 'rp-badge--err'
    default:
      return 'rp-badge--neutral'
  }
}

function cachedFileUrl(itemId: string): string {
  return `/api/offline-cache/${encodeURIComponent(itemId)}/file`
}

function ensureDefaultDriveSelection() {
  if (!pinAccountId.value && availableDrives.value.length > 0) {
    pinAccountId.value = availableDrives.value[0].id
  }
  if (!formAccountId.value && writableDrives.value.length > 0) {
    formAccountId.value = writableDrives.value[0].id
  }
}

watch(
  () => [props.drives, loadedDrives.value],
  () => {
    ensureDefaultDriveSelection()
  },
  { deep: false }
)

function applyBackupConfig(cfg: MobilePhotoBackupConfigDTO | null) {
  backupConfig.value = cfg
  if (!cfg) {
    ensureDefaultDriveSelection()
    return
  }
  formEnabled.value = cfg.enabled
  formAccountId.value = cfg.account_id || formAccountId.value
  formTargetDir.value = cfg.target_dir || '/手机相册备份'
  formSourceDirsText.value =
    Array.isArray(cfg.source_dirs) && cfg.source_dirs.length > 0
      ? cfg.source_dirs.join('\n')
      : '/storage/emulated/0/DCIM/Camera'
  formWifiOnly.value = cfg.wifi_only
  formChargingOnly.value = cfg.charging_only
  formBatteryMinPct.value = cfg.battery_min_pct
  formIntervalMin.value = cfg.interval_min > 0 ? cfg.interval_min : 30
}

async function loadDrivesIfNeeded() {
  if (props.drives.length > 0) {
    ensureDefaultDriveSelection()
    return
  }
  try {
    const res = await api.listDrives()
    loadedDrives.value = Array.isArray(res?.drives) ? res.drives : []
    ensureDefaultDriveSelection()
  } catch {
    // 兼容未解锁状态
  }
}

async function loadOfflineCacheList() {
  loadingCache.value = true
  try {
    const res = await listOfflineCache()
    capBytes.value = res.cap_bytes > 0 ? res.cap_bytes : 512 * 1024 * 1024
    usedBytes.value = Math.max(0, res.used_bytes || 0)
    cacheItems.value = Array.isArray(res.items) ? res.items : []
  } catch (err) {
    pushNotice('error', err instanceof Error ? err.message : '加载离线缓存列表失败')
  } finally {
    loadingCache.value = false
  }
}

async function loadPhotoBackupConfig() {
  loadingBackup.value = true
  try {
    const res = await getMobilePhotoBackup()
    applyBackupConfig(res.config ?? null)
  } catch (err) {
    pushNotice('error', err instanceof Error ? err.message : '读取自动相册备份配置失败')
  } finally {
    loadingBackup.value = false
  }
}

async function loadAll() {
  await Promise.all([loadDrivesIfNeeded(), loadOfflineCacheList(), loadPhotoBackupConfig()])
}

async function handlePinSubmit() {
  const path = pinVfsPath.value.trim()
  const accId = pinAccountId.value.trim()
  if (!path) {
    pushNotice('warn', '请输入需要固定为离线缓存的文件路径')
    return
  }
  pinning.value = true
  try {
    const res = await pinOfflineCache(accId, path)
    pinVfsPath.value = ''
    pushNotice('success', `已固定离线缓存：${res.item.vfs_path}`)
    await loadOfflineCacheList()
  } catch (err) {
    pushNotice('error', err instanceof Error ? err.message : '固定离线缓存失败')
  } finally {
    pinning.value = false
  }
}

async function handleSyncAll() {
  syncingAll.value = true
  try {
    const res = await syncOfflineCache()
    usedBytes.value = res.used_bytes
    pushNotice('success', `同步完成：已更新 ${res.synced} 项，LRU 淘汰 ${res.evicted} 项`)
    await loadOfflineCacheList()
  } catch (err) {
    pushNotice('error', err instanceof Error ? err.message : '同步离线缓存失败')
    await loadOfflineCacheList()
  } finally {
    syncingAll.value = false
  }
}

async function handleSyncOne(itemId: string) {
  syncingId.value = itemId
  try {
    const res = await syncOfflineCache(itemId)
    usedBytes.value = res.used_bytes
    pushNotice('success', `单条缓存同步完成（LRU 淘汰 ${res.evicted} 项）`)
    await loadOfflineCacheList()
  } catch (err) {
    pushNotice('error', err instanceof Error ? err.message : '单条缓存同步失败')
    await loadOfflineCacheList()
  } finally {
    syncingId.value = ''
  }
}

async function handleRemoveItem(item: OfflineCacheItemDTO) {
  removingId.value = item.id
  try {
    const res = await removeOfflineCache(item.id)
    usedBytes.value = res.used_bytes
    pushNotice('info', `已移除离线缓存：${item.vfs_path}`)
    await loadOfflineCacheList()
  } catch (err) {
    pushNotice('error', err instanceof Error ? err.message : '移除离线缓存失败')
  } finally {
    removingId.value = ''
  }
}

function parseSourceDirsText(): string[] {
  return formSourceDirsText.value
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter((s) => s.length > 0)
}

async function handleSaveBackupConfig() {
  const accId = formAccountId.value.trim()
  const targetDir = formTargetDir.value.trim()
  if (!accId) {
    pushNotice('warn', '请选择接收相册备份的目标网盘')
    return
  }
  if (!targetDir) {
    pushNotice('warn', '请填写网盘目标相册备份目录')
    return
  }
  const batteryMin = Math.trunc(Number(formBatteryMinPct.value))
  if (!Number.isFinite(batteryMin) || batteryMin < 0 || batteryMin > 100) {
    pushNotice('warn', '最低电量阈值必须在 0～100 之间')
    return
  }
  const intervalMin = Math.trunc(Number(formIntervalMin.value))
  if (!Number.isFinite(intervalMin) || intervalMin < 1) {
    pushNotice('warn', '扫描周期（分钟）必须大于 0')
    return
  }

  savingBackup.value = true
  try {
    const res = await saveMobilePhotoBackup({
      id: backupConfig.value?.id || '',
      account_id: accId,
      target_dir: targetDir,
      source_dirs: parseSourceDirsText(),
      wifi_only: formWifiOnly.value,
      charging_only: formChargingOnly.value,
      battery_min_pct: batteryMin,
      interval_min: intervalMin,
      enabled: formEnabled.value
    })
    applyBackupConfig(res.config)
    pushNotice('success', '已保存移动端自动相册备份配置')
  } catch (err) {
    pushNotice('error', err instanceof Error ? err.message : '保存自动相册备份配置失败')
  } finally {
    savingBackup.value = false
  }
}

async function handleRunBackupNow() {
  runningBackup.value = true
  try {
    const res = await runMobilePhotoBackup()
    await loadPhotoBackupConfig()
    if (res.err) {
      pushNotice('warn', `相册备份已完成部分处理或受限：${res.err}`)
    } else {
      pushNotice('success', `增量备份完成：新上传 ${res.uploaded} 张，跳过已备份 ${res.skipped} 张`)
    }
  } catch (err) {
    pushNotice('error', err instanceof Error ? err.message : '触发相册增量备份失败')
  } finally {
    runningBackup.value = false
  }
}

onMounted(() => {
  void loadAll()
})
</script>

<template>
  <div class="rp-mobile-panel">
    <RpBanner :tone="bannerTone" :message="bannerMsg" @dismiss="bannerMsg = ''" />

    <RpInsetList
      title="星标离线缓存（LRU 配额）"
      footer="私密保险箱加密路径严格禁止落盘明文缓存（D-020）；超出配额时按非固定优先、最久未访问优先自动淘汰。"
      :loading="loadingCache"
    >
      <template #action>
        <div class="rp-mobile-actions">
          <button
            type="button"
            class="rp-btn rp-btn--subtle rp-btn--sm"
            :disabled="loadingCache || syncingAll"
            @click="loadOfflineCacheList"
          >
            <RefreshCw :size="14" :stroke-width="1.6" />
            刷新
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--primary rp-btn--sm"
            :disabled="syncingAll || cacheItems.length === 0"
            @click="handleSyncAll"
          >
            <HardDriveDownload :size="14" :stroke-width="1.6" />
            {{ syncingAll ? '同步中...' : '一键同步' }}
          </button>
        </div>
      </template>

      <div class="rp-mobile-quota">
        <div class="rp-mobile-quota__head">
          <span class="rp-mobile-quota__label">已用空间 / 上限</span>
          <span class="rp-mobile-quota__value rp-tabular">
            {{ formatByteSize(usedBytes) }} / {{ formatByteSize(capBytes) }} ({{ cacheUsagePct }}%)
          </span>
        </div>
        <div class="rp-mobile-quota__track" role="progressbar" aria-label="星标离线缓存空间占用比例" :aria-valuenow="cacheUsagePct" aria-valuemin="0" aria-valuemax="100">
          <div
            class="rp-mobile-quota__fill"
            :class="cacheUsageBarToneClass"
            :style="{ width: `${cacheUsagePct}%` }"
          />
        </div>
        <div class="rp-mobile-quota__meta">
          <ShieldAlert :size="14" :stroke-width="1.6" />
          <span>已固定 {{ cacheItems.length }} 个条目 · 断网时仍可直接读取本地离线副本</span>
        </div>
      </div>

      <form class="rp-mobile-pin-form" @submit.prevent="handlePinSubmit">
        <select
          v-model="pinAccountId"
          class="rp-select rp-mobile-pin-form__drive"
          aria-label="选择离线缓存所属网盘"
        >
          <option value="" disabled>选择网盘</option>
          <option v-for="drv in availableDrives" :key="drv.id" :value="drv.id">
            {{ drv.name }} ({{ drv.driver_title }})
          </option>
        </select>
        <input
          v-model="pinVfsPath"
          type="text"
          class="rp-input rp-mobile-pin-form__path"
          placeholder="输入盘内或 VFS 文件路径（例如 /文档/手册.pdf）"
          aria-label="离线缓存文件路径"
        />
        <button type="submit" class="rp-btn rp-btn--secondary" :disabled="pinning">
          <Pin :size="14" :stroke-width="1.6" />
          {{ pinning ? '固定中...' : '固定离线' }}
        </button>
      </form>

      <div v-if="cacheItems.length === 0" class="rp-mobile-empty">
        暂无星标离线缓存文件，可在上方输入路径固定常用文档或资料。
      </div>

      <RpRow
        v-for="item in cacheItems"
        :key="item.id"
        :title="item.vfs_path"
        :subtitle="`占用 ${formatByteSize(item.size_bytes)} · 最近访问 ${formatTimestampSec(item.last_accessed_at)}`"
        :status-dot="item.status === 'cached' ? 'ok' : item.status === 'error' ? 'error' : 'degraded'"
      >
        <template #extra>
          <div class="rp-mobile-tags">
            <span class="rp-badge" :class="statusBadgeClass(item.status)">
              {{ statusBadgeLabel(item.status) }}
            </span>
            <span v-if="item.pinned" class="rp-badge rp-badge--neutral">已固定</span>
          </div>
        </template>
        <template #trailing>
          <a
            v-if="item.status === 'cached' || item.status === 'stale'"
            :href="cachedFileUrl(item.id)"
            target="_blank"
            rel="noopener"
            class="rp-btn rp-btn--subtle rp-btn--sm rp-mobile-link"
          >
            <ExternalLink :size="13" :stroke-width="1.6" />
            读取
          </a>
          <button
            type="button"
            class="rp-btn rp-btn--secondary rp-btn--sm"
            :disabled="syncingId === item.id || syncingAll"
            @click="handleSyncOne(item.id)"
          >
            {{ syncingId === item.id ? '同步中' : '同步' }}
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-text rp-btn--sm"
            :disabled="removingId === item.id"
            aria-label="移除离线缓存条目"
            @click="handleRemoveItem(item)"
          >
            <Trash2 :size="14" :stroke-width="1.6" />
            移除
          </button>
        </template>
      </RpRow>
    </RpInsetList>

    <RpInsetList
      title="Android 自动相册增量备份"
      footer="支持媒体后缀：.jpg / .jpeg / .png / .webp / .heic / .heif / .gif / .mp4 / .mov / .mkv；基于文件大小与修改时间增量去重。"
      :loading="loadingBackup"
    >
      <template #action>
        <div class="rp-mobile-actions">
          <button
            type="button"
            class="rp-btn rp-btn--subtle rp-btn--sm"
            :disabled="runningBackup || savingBackup"
            @click="handleRunBackupNow"
          >
            <CloudUpload :size="14" :stroke-width="1.6" />
            {{ runningBackup ? '备份中...' : '立即触发备份' }}
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--primary rp-btn--sm"
            :disabled="savingBackup"
            @click="handleSaveBackupConfig"
          >
            <Save :size="14" :stroke-width="1.6" />
            {{ savingBackup ? '保存中...' : '保存配置' }}
          </button>
        </div>
      </template>

      <RpRow
        title="启用后台自动相册备份"
        subtitle="由 Android JobScheduler 按周期唤醒并校验证书、网络与电量门控"
      >
        <template #icon>
          <Camera :size="18" :stroke-width="1.6" />
        </template>
        <template #trailing>
          <RpSwitch v-model="formEnabled" label="启用后台自动相册备份" />
        </template>
      </RpRow>

      <RpRow
        title="仅 Wi-Fi / 非计费网络备份"
        subtitle="处于蜂窝移动或计费热点时自动暂停相册上传"
      >
        <template #icon>
          <Wifi :size="18" :stroke-width="1.6" />
        </template>
        <template #trailing>
          <RpSwitch v-model="formWifiOnly" label="仅 Wi-Fi 备份" />
        </template>
      </RpRow>

      <RpRow
        title="仅连接充电器时备份"
        subtitle="开启后仅在设备处于充电状态时允许后台扫描上传"
      >
        <template #icon>
          <BatteryCharging :size="18" :stroke-width="1.6" />
        </template>
        <template #trailing>
          <RpSwitch v-model="formChargingOnly" label="仅充电时备份" />
        </template>
      </RpRow>

      <div class="rp-mobile-form">
        <div class="rp-mobile-form__grid">
          <div class="rp-mobile-form__field">
            <label class="rp-label" for="mpb-account">目标网盘账号</label>
            <select
              v-if="writableDrives.length > 0"
              id="mpb-account"
              v-model="formAccountId"
              class="rp-select"
            >
              <option value="" disabled>请选择可写网盘</option>
              <option v-for="drv in writableDrives" :key="drv.id" :value="drv.id">
                {{ drv.name }} ({{ drv.driver_title }})
              </option>
            </select>
            <input
              v-else
              id="mpb-account"
              v-model="formAccountId"
              type="text"
              class="rp-input"
              placeholder="输入目标网盘 Account ID"
            />
          </div>

          <div class="rp-mobile-form__field">
            <label class="rp-label" for="mpb-target">网盘目标目录</label>
            <input
              id="mpb-target"
              v-model="formTargetDir"
              type="text"
              class="rp-input"
              placeholder="/手机相册备份"
            />
          </div>

          <div class="rp-mobile-form__field">
            <label class="rp-label" for="mpb-battery">最低电量阈值 (%)</label>
            <input
              id="mpb-battery"
              v-model.number="formBatteryMinPct"
              type="number"
              min="0"
              max="100"
              class="rp-input rp-tabular"
            />
          </div>

          <div class="rp-mobile-form__field">
            <label class="rp-label" for="mpb-interval">调度周期（分钟）</label>
            <input
              id="mpb-interval"
              v-model.number="formIntervalMin"
              type="number"
              min="15"
              max="1440"
              class="rp-input rp-tabular"
            />
          </div>
        </div>

        <div class="rp-mobile-form__field">
          <label class="rp-label" for="mpb-sources">本地相册扫描目录（每行一个）</label>
          <textarea
            id="mpb-sources"
            v-model="formSourceDirsText"
            rows="3"
            class="rp-input rp-mobile-textarea"
            placeholder="/storage/emulated/0/DCIM/Camera"
          />
        </div>
      </div>

      <RpRow
        v-if="backupConfig"
        title="最近扫描统计"
        :subtitle="`上次扫描 ${formatTimestampSec(backupConfig.last_scan_at)} · 上传 ${backupConfig.uploaded_count} · 跳过 ${backupConfig.skipped_count}`"
        :status-dot="backupConfig.last_err ? 'degraded' : 'ok'"
      >
        <template #extra>
          <p v-if="backupConfig.last_err" class="rp-mobile-err-text">
            {{ backupConfig.last_err }}
          </p>
        </template>
      </RpRow>
    </RpInsetList>
  </div>
</template>

<style scoped>
.rp-mobile-panel {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.rp-mobile-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-mobile-quota {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-mobile-quota__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-mobile-quota__label {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-mobile-quota__value {
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-mobile-quota__track {
  width: 100%;
  height: 0.5rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-ring-track);
  overflow: hidden;
}

.rp-mobile-quota__fill {
  height: 100%;
  border-radius: var(--radius-pill);
  transition: width var(--dur-normal) var(--ease-sheet);
}

.rp-mobile-quota__fill--normal {
  background-color: var(--color-accent);
}

.rp-mobile-quota__fill--warn {
  background-color: var(--color-orange);
}

.rp-mobile-quota__fill--danger {
  background-color: var(--color-red);
}

.rp-mobile-quota__meta {
  display: flex;
  align-items: center;
  gap: var(--space-1);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-mobile-pin-form {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  padding: var(--space-3) var(--space-4);
  border-bottom: 1px solid var(--color-separator);
}

.rp-mobile-pin-form__drive {
  flex: 1 1 12rem;
  min-width: 10rem;
}

.rp-mobile-pin-form__path {
  flex: 2 1 16rem;
  min-width: 12rem;
}

.rp-mobile-empty {
  padding: var(--space-6) var(--space-4);
  text-align: center;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-mobile-tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
  margin-top: var(--space-1);
}

.rp-mobile-link {
  text-decoration: none;
}

.rp-mobile-form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border-top: 1px solid var(--color-separator);
  border-bottom: 1px solid var(--color-separator);
}

.rp-mobile-form__grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(12rem, 1fr));
  gap: var(--space-3);
}

.rp-mobile-form__field {
  display: flex;
  flex-direction: column;
}

.rp-mobile-textarea {
  min-height: 4.5rem;
  padding: var(--space-2) var(--space-3);
  font-family: var(--font-mono);
  font-size: var(--text-footnote);
  resize: vertical;
}

.rp-mobile-err-text {
  margin: var(--space-1) 0 0;
  font-size: var(--text-footnote);
  color: var(--color-orange-text);
}
</style>
