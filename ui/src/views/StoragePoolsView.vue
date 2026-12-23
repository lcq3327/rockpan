<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  ArrowUp,
  Check,
  Database,
  File as FileIcon,
  Folder,
  HardDrive,
  Lock,
  Plus,
  RefreshCw,
  ShieldAlert,
  Trash2,
  Upload,
  X
} from 'lucide-vue-next'
import {
  api,
  formatByteSize,
  formatTimestampSec,
  requestJSON,
  type DriveEntityDTO
} from '../api/client'
import {
  p5Api,
  type StorageQuotaItemDTO,
  type UnionMemberDTO,
  type UnionPoolDTO
} from '../api/p5'
import RpSwitch from '../components/RpSwitch.vue'

interface UnionEntryView {
  name: string
  path: string
  size: number
  mod_time: string | number
  is_dir: boolean
  hash?: string
  source_account_id: string
  source_vfs_path: string
  source_count: number
}

interface UnionMemberErrorView {
  account_id: string
  error: string
}

interface UnionListResponse {
  ok: boolean
  pool_id: string
  path: string
  entries: UnionEntryView[]
  member_errors: UnionMemberErrorView[]
}

interface UnionUploadResponse {
  ok: boolean
  pool_id?: string
  target_account_id: string
  path: string
  name: string
  size: number
}

interface MemberDraft {
  selected: boolean
  root_path: string
  priority: number
  read_only: boolean
}

const props = withDefaults(
  defineProps<{
    drives?: DriveEntityDTO[]
    initialPoolId?: string
  }>(),
  {
    drives: () => [],
    initialPoolId: ''
  }
)

const emit = defineEmits<{
  poolsChanged: []
  poolCreated: [pool: UnionPoolDTO]
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const actionFeedback = ref<{ tone: 'info' | 'success' | 'warn' | 'error'; message: string } | null>(null)

function pushFeedback(tone: 'info' | 'success' | 'warn' | 'error', msg: string) {
  if (!msg) return
  actionFeedback.value = { tone, message: msg }
  emit('notify', tone, msg)
}

const fallbackDrives = ref<DriveEntityDTO[]>([])
const resolvedDrives = computed(() =>
  props.drives.length > 0 ? props.drives : fallbackDrives.value
)
const regularDrives = computed(() =>
  resolvedDrives.value.filter((d) => !d.is_temp_share && !d.is_union_pool)
)
const driveMap = computed(() => {
  const map = new Map<string, DriveEntityDTO>()
  for (const d of resolvedDrives.value) {
    map.set(d.id, d)
  }
  return map
})

// 13 盘汇总配额状态
const quotaItems = ref<StorageQuotaItemDTO[]>([])
const quotasLoading = ref(false)
const quotasError = ref('')

// 合并池管理状态
const unionPools = ref<UnionPoolDTO[]>([])
const poolsLoading = ref(false)
const poolsError = ref('')
const togglingPoolId = ref('')
const confirmDeletePoolId = ref('')
const deletingPoolId = ref('')

// 新建合并池表单状态
const createFormOpen = ref(false)
const createName = ref('')
const createWritePolicy = ref<UnionPoolDTO['write_policy']>('most_free')
const createReadPolicy = ref<UnionPoolDTO['read_policy']>('all_merge')
const memberDrafts = ref<Record<string, MemberDraft>>({})
const createBusy = ref(false)
const createError = ref('')

// 合并目录预览状态
const selectedPoolId = ref('')
const previewPath = ref('/')
const previewEntries = ref<UnionEntryView[]>([])
const previewMemberErrors = ref<UnionMemberErrorView[]>([])
const previewLoading = ref(false)
const previewError = ref('')
const uploadingToPool = ref(false)
const uploadInputRef = ref<HTMLInputElement | null>(null)

const quotaSummary = computed(() => {
  let totalCapable = 0
  let totalUnsupported = 0
  let totalBytes = 0
  let usedBytes = 0
  let freeBytes = 0
  let indexedBytes = 0

  for (const item of quotaItems.value) {
    indexedBytes += Math.max(0, item.indexed_bytes || 0)
    if (item.quota_supported && item.total_bytes > 0) {
      totalCapable += 1
      totalBytes += item.total_bytes
      usedBytes += Math.max(0, item.used_bytes || 0)
      freeBytes += Math.max(0, item.free_bytes || 0)
    } else {
      totalUnsupported += 1
    }
  }
  const usedPercent =
    totalBytes > 0 ? Math.min(100, Math.round((usedBytes / totalBytes) * 100)) : 0
  return {
    totalCapable,
    totalUnsupported,
    totalBytes,
    usedBytes,
    freeBytes,
    indexedBytes,
    usedPercent
  }
})

const selectedPool = computed(
  () => unionPools.value.find((p) => p.id === selectedPoolId.value) ?? null
)

const selectedMemberList = computed<UnionMemberDTO[]>(() => {
  const out: UnionMemberDTO[] = []
  regularDrives.value.forEach((drv, idx) => {
    if (drv.crypt?.enabled) return
    const draft = memberDrafts.value[drv.id]
    if (!draft?.selected) return
    out.push({
      account_id: drv.id,
      root_path: (draft.root_path || '/').trim() || '/',
      priority: Number.isFinite(draft.priority) ? draft.priority : idx + 1,
      read_only: Boolean(draft.read_only)
    })
  })
  return out
})

watch(
  regularDrives,
  (list) => {
    const next: Record<string, MemberDraft> = {}
    list.forEach((drv, idx) => {
      const existing = memberDrafts.value[drv.id]
      next[drv.id] = existing
        ? {
            ...existing,
            selected: drv.crypt?.enabled ? false : existing.selected
          }
        : {
            selected: false,
            root_path: '/',
            priority: idx + 1,
            read_only: Boolean(drv.read_only)
          }
    })
    memberDrafts.value = next
  },
  { immediate: true }
)

watch(
  () => props.initialPoolId,
  (nextId) => {
    if (nextId && unionPools.value.some((p) => p.id === nextId)) {
      void selectPoolForPreview(nextId, '/')
    }
  }
)

function quotaPercent(item: StorageQuotaItemDTO): number {
  if (!item.quota_supported || item.total_bytes <= 0) return 0
  return Math.min(100, Math.max(0, Math.round((item.used_bytes / item.total_bytes) * 100)))
}

function quotaFillClass(pct: number): string {
  if (pct >= 95) return 'rp-pools__bar-fill--danger'
  if (pct >= 80) return 'rp-pools__bar-fill--warn'
  return 'rp-pools__bar-fill--normal'
}

function isAccountCryptEnabled(accountID: string): boolean {
  return Boolean(driveMap.value.get(accountID)?.crypt?.enabled)
}

function driveLabel(accountID: string): string {
  const drv = driveMap.value.get(accountID)
  if (drv) return drv.name || drv.driver_title || drv.driver || accountID
  const quotaMatch = quotaItems.value.find((q) => q.account_id === accountID)
  if (quotaMatch) return quotaMatch.label || quotaMatch.driver || accountID
  return accountID
}

function writePolicyLabel(policy: UnionPoolDTO['write_policy']): string {
  switch (policy) {
    case 'most_free':
      return '剩余空间最多优先'
    case 'first_fit':
      return '按优先级顺序'
    case 'round_robin':
      return '轮询均衡写入'
    default:
      return policy
  }
}

function readPolicyLabel(policy: UnionPoolDTO['read_policy']): string {
  switch (policy) {
    case 'all_merge':
      return '全成员聚合合并'
    case 'first_found':
      return '按优先级命中即止'
    default:
      return policy
  }
}

function formatPoolModTime(raw: string | number): string {
  if (typeof raw === 'number') {
    return formatTimestampSec(raw)
  }
  if (!raw) return '--'
  const ts = Date.parse(raw)
  if (!Number.isFinite(ts) || ts <= 0) return '--'
  return formatTimestampSec(Math.floor(ts / 1000))
}

function normalizePoolPreviewPath(raw: string): string {
  const s = (raw || '/').trim().replaceAll('\\', '/')
  if (!s || s === '/') return '/'
  const clean = s.replace(/\/+/g, '/').replace(/\/$/, '')
  return clean.startsWith('/') ? clean : `/${clean}`
}

function parentPreviewPath(cur: string): string {
  const norm = normalizePoolPreviewPath(cur)
  if (norm === '/') return '/'
  const idx = norm.lastIndexOf('/')
  if (idx <= 0) return '/'
  return norm.slice(0, idx)
}

async function loadQuotas() {
  quotasLoading.value = true
  quotasError.value = ''
  try {
    const res = await p5Api.getStorageQuotas()
    quotaItems.value = res.items ?? []
  } catch (err) {
    quotasError.value = err instanceof Error ? err.message : '加载网盘配额总览失败'
  } finally {
    quotasLoading.value = false
  }
}

async function loadPools() {
  poolsLoading.value = true
  poolsError.value = ''
  try {
    const res = await p5Api.listUnionPools()
    unionPools.value = res.pools ?? []
    if (props.initialPoolId && unionPools.value.some((p) => p.id === props.initialPoolId)) {
      await selectPoolForPreview(props.initialPoolId, '/')
    } else if (
      selectedPoolId.value &&
      !unionPools.value.some((p) => p.id === selectedPoolId.value)
    ) {
      selectedPoolId.value = ''
      previewEntries.value = []
      previewMemberErrors.value = []
    }
  } catch (err) {
    poolsError.value = err instanceof Error ? err.message : '加载多盘合并池列表失败'
  } finally {
    poolsLoading.value = false
  }
}

async function loadInitialData() {
  const jobs: Promise<unknown>[] = [loadQuotas(), loadPools()]
  if (props.drives.length === 0) {
    jobs.push(
      api
        .listDrives()
        .then((res) => {
          fallbackDrives.value = res.drives ?? []
        })
        .catch(() => {})
    )
  }
  await Promise.all(jobs)
}

function toggleMemberChecked(driveId: string, checked: boolean) {
  const drv = driveMap.value.get(driveId)
  if (drv?.crypt?.enabled) return
  const cur = memberDrafts.value[driveId] ?? {
    selected: false,
    root_path: '/',
    priority: 1,
    read_only: false
  }
  memberDrafts.value = {
    ...memberDrafts.value,
    [driveId]: {
      ...cur,
      selected: checked
    }
  }
}

function updateMemberDraftField(
  driveId: string,
  patch: Partial<Pick<MemberDraft, 'root_path' | 'priority' | 'read_only'>>
) {
  const cur = memberDrafts.value[driveId]
  if (!cur) return
  memberDrafts.value = {
    ...memberDrafts.value,
    [driveId]: {
      ...cur,
      ...patch
    }
  }
}

function resetCreateForm() {
  createName.value = ''
  createWritePolicy.value = 'most_free'
  createReadPolicy.value = 'all_merge'
  createError.value = ''
  const next: Record<string, MemberDraft> = {}
  regularDrives.value.forEach((drv, idx) => {
    next[drv.id] = {
      selected: false,
      root_path: '/',
      priority: idx + 1,
      read_only: Boolean(drv.read_only)
    }
  })
  memberDrafts.value = next
}

async function submitCreatePool() {
  createError.value = ''
  const cleanName = createName.value.trim()
  if (!cleanName) {
    createError.value = '请输入合并池名称'
    return
  }
  if (selectedMemberList.value.length === 0) {
    createError.value = '请至少选择一个非加密网盘成员'
    return
  }

  createBusy.value = true
  try {
    const created = await p5Api.createUnionPool({
      name: cleanName,
      members: selectedMemberList.value,
      write_policy: createWritePolicy.value,
      read_policy: createReadPolicy.value,
      enabled: true
    })
    unionPools.value = [...unionPools.value, created]
    createFormOpen.value = false
    resetCreateForm()
    emit('poolsChanged')
    emit('poolCreated', created)
    pushFeedback('success', `已创建合并池「${created.name}」`)
    await selectPoolForPreview(created.id, '/')
  } catch (err) {
    createError.value = err instanceof Error ? err.message : '创建合并池失败'
  } finally {
    createBusy.value = false
  }
}

async function togglePoolEnabled(pool: UnionPoolDTO, nextEnabled: boolean) {
  togglingPoolId.value = pool.id
  try {
    const updated = await requestJSON<UnionPoolDTO>(
      `/api/unions/${encodeURIComponent(pool.id)}`,
      {
        method: 'PATCH',
        body: JSON.stringify({ enabled: nextEnabled })
      }
    )
    unionPools.value = unionPools.value.map((p) => (p.id === pool.id ? updated : p))
    emit('poolsChanged')
    pushFeedback(
      'success',
      nextEnabled ? `已启用合并池「${updated.name}」` : `已停用合并池「${updated.name}」`
    )
  } catch (err) {
    pushFeedback('error', err instanceof Error ? err.message : '更新合并池状态失败')
  } finally {
    togglingPoolId.value = ''
  }
}

async function deletePool(pool: UnionPoolDTO) {
  deletingPoolId.value = pool.id
  try {
    await requestJSON<{ ok: boolean }>(`/api/unions/${encodeURIComponent(pool.id)}`, {
      method: 'DELETE'
    })
    unionPools.value = unionPools.value.filter((p) => p.id !== pool.id)
    confirmDeletePoolId.value = ''
    if (selectedPoolId.value === pool.id) {
      selectedPoolId.value = ''
      previewEntries.value = []
      previewMemberErrors.value = []
    }
    emit('poolsChanged')
    pushFeedback('success', `已删除合并池「${pool.name}」`)
  } catch (err) {
    pushFeedback('error', err instanceof Error ? err.message : '删除合并池失败')
  } finally {
    deletingPoolId.value = ''
  }
}

async function selectPoolForPreview(poolId: string, path = '/') {
  selectedPoolId.value = poolId
  previewPath.value = normalizePoolPreviewPath(path)
  await refreshPreviewDir()
}

async function refreshPreviewDir() {
  if (!selectedPoolId.value) return
  previewLoading.value = true
  previewError.value = ''
  try {
    const q = new URLSearchParams({ path: previewPath.value })
    const res = await requestJSON<UnionListResponse>(
      `/api/unions/${encodeURIComponent(selectedPoolId.value)}/ls?${q.toString()}`
    )
    previewPath.value = normalizePoolPreviewPath(res.path || previewPath.value)
    previewEntries.value = res.entries ?? []
    previewMemberErrors.value = res.member_errors ?? []
  } catch (err) {
    previewEntries.value = []
    previewMemberErrors.value = []
    previewError.value = err instanceof Error ? err.message : '读取合并池目录失败'
  } finally {
    previewLoading.value = false
  }
}

function triggerPoolUpload() {
  uploadInputRef.value?.click()
}

async function handlePoolUploadFileChange(ev: Event) {
  const input = ev.target as HTMLInputElement | null
  const file = input?.files?.[0]
  if (input) input.value = ''
  if (!file || !selectedPoolId.value) return

  uploadingToPool.value = true
  try {
    const form = new FormData()
    form.append('dir', previewPath.value)
    form.append('on_conflict', 'rename')
    form.append('file', file)
    const res = await requestJSON<UnionUploadResponse>(
      `/api/unions/${encodeURIComponent(selectedPoolId.value)}/upload`,
      {
        method: 'POST',
        body: form
      }
    )
    pushFeedback(
      'success',
      `已按策略写入「${driveLabel(res.target_account_id)}」：${res.name}`
    )
    await Promise.all([refreshPreviewDir(), loadQuotas()])
  } catch (err) {
    pushFeedback('error', err instanceof Error ? err.message : '上传到合并池失败')
  } finally {
    uploadingToPool.value = false
  }
}

onMounted(() => {
  void loadInitialData()
})
</script>

<template>
  <div class="rp-pools">
    <div
      v-if="actionFeedback"
      class="rp-pools__alert rp-pools__alert--feedback"
      :class="`rp-pools__alert--${actionFeedback.tone === 'error' ? 'err' : actionFeedback.tone === 'warn' ? 'warn' : 'ok'}`"
      :role="actionFeedback.tone === 'error' ? 'alert' : 'status'"
    >
      <Check v-if="actionFeedback.tone === 'success'" :size="16" :stroke-width="1.7" />
      <ShieldAlert v-else :size="16" :stroke-width="1.7" />
      <span class="rp-pools__alert-text">{{ actionFeedback.message }}</span>
      <button
        type="button"
        class="rp-pools__alert-close"
        aria-label="关闭提示"
        @click="actionFeedback = null"
      >
        <X :size="14" :stroke-width="1.7" />
      </button>
    </div>

    <!-- 模块 1：13 盘汇总配额仪表盘 -->
    <section class="rp-pools__section" aria-labelledby="pools-quota-heading">
      <header class="rp-pools__section-head">
        <div class="rp-pools__title-group">
          <HardDrive :size="18" :stroke-width="1.7" class="rp-pools__section-icon" />
          <div>
            <h2 id="pools-quota-heading" class="rp-pools__heading">13 盘汇总配额仪表盘</h2>
            <p class="rp-pools__sub">
              并发探测各网盘实时容量；未提供容量接口的盘仅如实展示本地已索引明文大小
            </p>
          </div>
        </div>
        <button
          type="button"
          class="rp-btn rp-btn--subtle rp-btn--sm"
          :disabled="quotasLoading"
          @click="loadQuotas"
        >
          <RefreshCw
            :size="14"
            :stroke-width="1.7"
            :class="{ 'rp-pools__spin': quotasLoading }"
          />
          <span>{{ quotasLoading ? '探测中…' : '刷新配额' }}</span>
        </button>
      </header>

      <div class="rp-pools__kpi-grid">
        <div class="rp-pools__kpi">
          <span class="rp-pools__kpi-label">已探测总容量</span>
          <span class="rp-pools__kpi-val rp-tabular">{{ formatByteSize(quotaSummary.totalBytes) }}</span>
          <span class="rp-pools__kpi-sub rp-tabular">
            {{ quotaSummary.totalCapable }} 盘支持容量接口
          </span>
        </div>
        <div class="rp-pools__kpi">
          <span class="rp-pools__kpi-label">已用空间</span>
          <span class="rp-pools__kpi-val rp-tabular">{{ formatByteSize(quotaSummary.usedBytes) }}</span>
          <span class="rp-pools__kpi-sub rp-tabular">
            {{ quotaSummary.totalBytes > 0 ? `占比 ${quotaSummary.usedPercent}%` : '暂无可统计容量' }}
          </span>
        </div>
        <div class="rp-pools__kpi">
          <span class="rp-pools__kpi-label">可用剩余</span>
          <span class="rp-pools__kpi-val rp-pools__kpi-val--ok rp-tabular">
            {{ formatByteSize(quotaSummary.freeBytes) }}
          </span>
          <span class="rp-pools__kpi-sub">most_free 路由优先参考</span>
        </div>
        <div class="rp-pools__kpi">
          <span class="rp-pools__kpi-label">明文已索引体积</span>
          <span class="rp-pools__kpi-val rp-tabular">{{ formatByteSize(quotaSummary.indexedBytes) }}</span>
          <span class="rp-pools__kpi-sub rp-tabular">
            {{ quotaSummary.totalUnsupported }} 盘未提供容量接口
          </span>
        </div>
      </div>

      <div v-if="quotasError" class="rp-pools__alert rp-pools__alert--err" role="alert">
        <ShieldAlert :size="16" :stroke-width="1.7" />
        <span>{{ quotasError }}</span>
      </div>

      <div v-else-if="quotasLoading && quotaItems.length === 0" class="rp-pools__empty">
        正在并发查询各网盘容量配额…
      </div>

      <div v-else-if="quotaItems.length === 0" class="rp-pools__empty">
        暂无已接入网盘账号，请先在左侧添加网盘。
      </div>

      <ul v-else class="rp-pools__quota-list">
        <li v-for="item in quotaItems" :key="item.account_id" class="rp-pools__quota-row">
          <div class="rp-pools__quota-top">
            <div class="rp-pools__quota-name-wrap">
              <span class="rp-pools__quota-name">{{ item.label || item.account_id }}</span>
              <span class="rp-badge rp-badge--neutral">{{ item.driver }}</span>
              <span v-if="isAccountCryptEnabled(item.account_id)" class="rp-badge rp-badge--warn">
                <Lock :size="11" :stroke-width="1.8" class="rp-pools__inline-icon" />
                私密保险箱
              </span>
            </div>
            <div class="rp-pools__quota-nums rp-tabular">
              <template v-if="item.quota_supported && item.total_bytes > 0">
                <span>
                  {{ formatByteSize(item.used_bytes) }} / {{ formatByteSize(item.total_bytes) }}
                </span>
                <span class="rp-pools__quota-free">
                  剩余 {{ formatByteSize(item.free_bytes) }} ({{ quotaPercent(item) }}%)
                </span>
              </template>
              <template v-else>
                <span class="rp-pools__quota-honest">未提供容量接口（展示已索引大小）</span>
              </template>
            </div>
          </div>

          <div
            v-if="item.quota_supported && item.total_bytes > 0"
            class="rp-pools__bar-track"
            role="progressbar"
            :aria-valuenow="quotaPercent(item)"
            aria-valuemin="0"
            aria-valuemax="100"
            :aria-label="`${item.label || item.account_id} 容量使用率`"
          >
            <div
              class="rp-pools__bar-fill"
              :class="quotaFillClass(quotaPercent(item))"
              :style="{ width: `${quotaPercent(item)}%` }"
            />
          </div>

          <div class="rp-pools__quota-foot">
            <span class="rp-pools__quota-indexed rp-tabular">
              已索引明文：{{ formatByteSize(item.indexed_bytes) }}
            </span>
            <span v-if="item.err_msg" class="rp-pools__quota-err">
              探测提示：{{ item.err_msg }}
            </span>
          </div>
        </li>
      </ul>
    </section>

    <!-- 模块 2：多盘合并池管理与合并浏览 -->
    <section class="rp-pools__section" aria-labelledby="pools-union-heading">
      <header class="rp-pools__section-head">
        <div class="rp-pools__title-group">
          <Database :size="18" :stroke-width="1.7" class="rp-pools__section-icon" />
          <div>
            <h2 id="pools-union-heading" class="rp-pools__heading">多盘合并池 (Union View)</h2>
            <p class="rp-pools__sub">
              将多个明文网盘目录聚合成单一虚拟视图；严守加密隔离红线，禁止混编加密保险箱盘
            </p>
          </div>
        </div>
        <button
          type="button"
          class="rp-btn rp-btn--primary rp-btn--sm"
          @click="createFormOpen = !createFormOpen"
        >
          <Plus :size="14" :stroke-width="1.8" />
          <span>{{ createFormOpen ? '收起创建表单' : '新建合并池' }}</span>
        </button>
      </header>

      <!-- 创建合并池表单 -->
      <form
        v-if="createFormOpen"
        class="rp-pools__form"
        @submit.prevent="submitCreatePool"
      >
        <div class="rp-pools__form-grid">
          <div class="rp-pools__field">
            <label class="rp-label" for="union-create-name">合并池名称</label>
            <input
              id="union-create-name"
              v-model="createName"
              type="text"
              class="rp-input"
              placeholder="例如：影音聚合池"
              :disabled="createBusy"
            />
          </div>

          <div class="rp-pools__field">
            <label class="rp-label" for="union-create-write-policy">写入选盘策略</label>
            <select
              id="union-create-write-policy"
              v-model="createWritePolicy"
              class="rp-select"
              :disabled="createBusy"
            >
              <option value="most_free">剩余空间最多优先 (most_free)</option>
              <option value="first_fit">按优先级顺序写入 (first_fit)</option>
              <option value="round_robin">轮询均衡分布 (round_robin)</option>
            </select>
          </div>

          <div class="rp-pools__field">
            <label class="rp-label" for="union-create-read-policy">目录合并策略</label>
            <select
              id="union-create-read-policy"
              v-model="createReadPolicy"
              class="rp-select"
              :disabled="createBusy"
            >
              <option value="all_merge">全成员聚合合并 (all_merge)</option>
              <option value="first_found">按优先级命中即止 (first_found)</option>
            </select>
          </div>
        </div>

        <div class="rp-pools__members-box">
          <div class="rp-label">选择成员网盘（仅限未开启加密保险箱的网盘）</div>
          <div v-if="regularDrives.length === 0" class="rp-pools__empty-mini">
            暂无可用常规网盘账号
          </div>
          <ul v-else class="rp-pools__member-picker">
            <li
              v-for="drv in regularDrives"
              :key="drv.id"
              class="rp-pools__member-pick-row"
              :class="{ 'rp-pools__member-pick-row--disabled': drv.crypt?.enabled }"
            >
              <div class="rp-pools__member-pick-head">
                <label class="rp-pools__check-wrap">
                  <input
                    type="checkbox"
                    :checked="Boolean(memberDrafts[drv.id]?.selected)"
                    :disabled="Boolean(drv.crypt?.enabled) || createBusy"
                    @change="
                      toggleMemberChecked(
                        drv.id,
                        ($event.target as HTMLInputElement).checked
                      )
                    "
                  />
                  <span class="rp-pools__member-pick-name">{{ drv.name || drv.driver_title }}</span>
                  <span class="rp-badge rp-badge--neutral">{{ drv.driver_title }}</span>
                </label>

                <span v-if="drv.crypt?.enabled" class="rp-badge rp-badge--err">
                  <Lock :size="11" :stroke-width="1.8" class="rp-pools__inline-icon" />
                  加密保险箱盘禁止纳入合并池
                </span>
              </div>

              <div
                v-if="!drv.crypt?.enabled && memberDrafts[drv.id]?.selected"
                class="rp-pools__member-cfg"
              >
                <div class="rp-pools__member-cfg-field">
                  <label class="rp-pools__mini-label" :for="`union-root-${drv.id}`">盘内根目录</label>
                  <input
                    :id="`union-root-${drv.id}`"
                    type="text"
                    class="rp-input rp-pools__mini-input rp-mono"
                    :value="memberDrafts[drv.id]?.root_path"
                    :disabled="createBusy"
                    @input="
                      updateMemberDraftField(drv.id, {
                        root_path: ($event.target as HTMLInputElement).value
                      })
                    "
                  />
                </div>
                <div class="rp-pools__member-cfg-field rp-pools__member-cfg-field--prio">
                  <label class="rp-pools__mini-label" :for="`union-prio-${drv.id}`">优先级</label>
                  <input
                    :id="`union-prio-${drv.id}`"
                    type="number"
                    class="rp-input rp-pools__mini-input rp-tabular"
                    :value="memberDrafts[drv.id]?.priority"
                    :disabled="createBusy"
                    @input="
                      updateMemberDraftField(drv.id, {
                        priority: Number(($event.target as HTMLInputElement).value) || 1
                      })
                    "
                  />
                </div>
                <label class="rp-pools__check-wrap rp-pools__ro-check">
                  <input
                    type="checkbox"
                    :checked="Boolean(memberDrafts[drv.id]?.read_only)"
                    :disabled="createBusy"
                    @change="
                      updateMemberDraftField(drv.id, {
                        read_only: ($event.target as HTMLInputElement).checked
                      })
                    "
                  />
                  <span>只读成员</span>
                </label>
              </div>
            </li>
          </ul>
        </div>

        <div v-if="createError" class="rp-pools__alert rp-pools__alert--err" role="alert">
          <ShieldAlert :size="16" :stroke-width="1.7" />
          <span>{{ createError }}</span>
        </div>

        <div class="rp-pools__form-actions">
          <button
            type="button"
            class="rp-btn rp-btn--ghost rp-btn--sm"
            :disabled="createBusy"
            @click="createFormOpen = false"
          >
            取消
          </button>
          <button
            type="submit"
            class="rp-btn rp-btn--primary rp-btn--sm"
            :disabled="createBusy || selectedMemberList.length === 0"
          >
            <span>{{ createBusy ? '创建中…' : '保存并创建合并池' }}</span>
          </button>
        </div>
      </form>

      <div v-if="poolsError" class="rp-pools__alert rp-pools__alert--err" role="alert">
        <ShieldAlert :size="16" :stroke-width="1.7" />
        <span>{{ poolsError }}</span>
      </div>

      <div v-else-if="poolsLoading && unionPools.length === 0" class="rp-pools__empty">
        正在加载多盘合并池配置…
      </div>

      <div v-else-if="unionPools.length === 0" class="rp-pools__empty">
        尚未创建任何多盘合并池，点击上方「新建合并池」即可把多个明文盘空间统一聚合。
      </div>

      <ul v-else class="rp-pools__pool-list">
        <li
          v-for="pool in unionPools"
          :key="pool.id"
          class="rp-pools__pool-card"
          :class="{ 'rp-pools__pool-card--selected': selectedPoolId === pool.id }"
        >
          <div class="rp-pools__pool-head">
            <div class="rp-pools__pool-title-wrap">
              <span class="rp-pools__pool-name">{{ pool.name }}</span>
              <span
                class="rp-badge"
                :class="pool.enabled ? 'rp-badge--ok' : 'rp-badge--neutral'"
              >
                {{ pool.enabled ? '已启用' : '已停用' }}
              </span>
            </div>
            <RpSwitch
              :model-value="pool.enabled"
              :disabled="togglingPoolId === pool.id"
              :label="`切换合并池 ${pool.name} 启用状态`"
              @update:model-value="togglePoolEnabled(pool, $event)"
            />
          </div>

          <div class="rp-pools__pool-meta">
            <span>写入：{{ writePolicyLabel(pool.write_policy) }}</span>
            <span>读取：{{ readPolicyLabel(pool.read_policy) }}</span>
            <span class="rp-tabular">成员：{{ pool.members.length }} 盘</span>
          </div>

          <div class="rp-pools__member-tags">
            <span
              v-for="m in pool.members"
              :key="`${m.account_id}:${m.root_path}`"
              class="rp-pools__member-tag"
            >
              <span>{{ driveLabel(m.account_id) }}</span>
              <span class="rp-mono">{{ m.root_path }}</span>
              <span class="rp-tabular">P{{ m.priority }}</span>
              <span v-if="m.read_only" class="rp-pools__ro-pill">只读</span>
            </span>
          </div>

          <div class="rp-pools__pool-actions">
            <button
              type="button"
              class="rp-btn rp-btn--secondary rp-btn--sm"
              @click="selectPoolForPreview(pool.id, '/')"
            >
              <Folder :size="14" :stroke-width="1.7" />
              <span>{{ selectedPoolId === pool.id ? '正在浏览' : '浏览合并内容' }}</span>
            </button>

            <template v-if="confirmDeletePoolId === pool.id">
              <button
                type="button"
                class="rp-btn rp-btn--danger-solid rp-btn--sm"
                :disabled="deletingPoolId === pool.id"
                @click="deletePool(pool)"
              >
                <span>{{ deletingPoolId === pool.id ? '删除中…' : '确认删除' }}</span>
              </button>
              <button
                type="button"
                class="rp-btn rp-btn--ghost rp-btn--sm"
                :disabled="deletingPoolId === pool.id"
                @click="confirmDeletePoolId = ''"
              >
                取消
              </button>
            </template>
            <button
              v-else
              type="button"
              class="rp-btn rp-btn--danger-text rp-btn--sm"
              @click="confirmDeletePoolId = pool.id"
            >
              <Trash2 :size="14" :stroke-width="1.7" />
              <span>删除</span>
            </button>
          </div>
        </li>
      </ul>

      <!-- 合并目录交互式浏览面板 -->
      <div v-if="selectedPool" class="rp-pools__browser">
        <div class="rp-pools__browser-head">
          <div class="rp-pools__browser-path-wrap">
            <span class="rp-pools__browser-title">{{ selectedPool.name }}</span>
            <code class="rp-pools__browser-path rp-mono">{{ previewPath }}</code>
          </div>

          <div class="rp-pools__browser-actions">
            <button
              type="button"
              class="rp-btn rp-btn--subtle rp-btn--sm"
              :disabled="previewPath === '/' || previewLoading"
              @click="selectPoolForPreview(selectedPool.id, parentPreviewPath(previewPath))"
            >
              <ArrowUp :size="14" :stroke-width="1.7" />
              <span>上级</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--subtle rp-btn--sm"
              :disabled="previewLoading"
              @click="refreshPreviewDir"
            >
              <RefreshCw
                :size="14"
                :stroke-width="1.7"
                :class="{ 'rp-pools__spin': previewLoading }"
              />
              <span>刷新</span>
            </button>
            <button
              type="button"
              class="rp-btn rp-btn--primary rp-btn--sm"
              :disabled="uploadingToPool"
              @click="triggerPoolUpload"
            >
              <Upload :size="14" :stroke-width="1.7" />
              <span>{{ uploadingToPool ? '上传路由中…' : '上传文件' }}</span>
            </button>
            <input
              ref="uploadInputRef"
              type="file"
              class="rp-pools__hidden-file"
              aria-label="选择上传至合并池的文件"
              @change="handlePoolUploadFileChange"
            />
          </div>
        </div>

        <div
          v-if="previewMemberErrors.length > 0"
          class="rp-pools__alert rp-pools__alert--warn"
          role="status"
        >
          <ShieldAlert :size="16" :stroke-width="1.7" />
          <div>
            部分成员读取异常（其余成员正常展示）：
            <span v-for="(me, idx) in previewMemberErrors" :key="me.account_id">
              {{ idx > 0 ? '；' : '' }}{{ driveLabel(me.account_id) }} ({{ me.error }})
            </span>
          </div>
        </div>

        <div v-if="previewError" class="rp-pools__alert rp-pools__alert--err" role="alert">
          <ShieldAlert :size="16" :stroke-width="1.7" />
          <span>{{ previewError }}</span>
        </div>

        <div v-else-if="previewLoading" class="rp-pools__empty">
          正在并发合并各成员目录…
        </div>

        <div v-else-if="previewEntries.length === 0" class="rp-pools__empty">
          此合并目录暂无文件或子目录
        </div>

        <ul v-else class="rp-pools__entry-list">
          <li v-for="ent in previewEntries" :key="`${ent.path}:${ent.is_dir}`" class="rp-pools__entry-row">
            <button
              v-if="ent.is_dir"
              type="button"
              class="rp-pools__entry-dir-btn"
              @click="selectPoolForPreview(selectedPool.id, ent.path)"
            >
              <Folder :size="16" :stroke-width="1.7" class="rp-pools__entry-icon" />
              <span class="rp-pools__entry-name">{{ ent.name }}</span>
            </button>
            <div v-else class="rp-pools__entry-file">
              <FileIcon :size="16" :stroke-width="1.7" class="rp-pools__entry-icon" />
              <span class="rp-pools__entry-name">{{ ent.name }}</span>
            </div>

            <div class="rp-pools__entry-meta">
              <span v-if="ent.is_dir && ent.source_count > 1" class="rp-badge rp-badge--neutral rp-tabular">
                融合 {{ ent.source_count }} 盘
              </span>
              <span class="rp-pools__entry-source" :title="ent.source_vfs_path">
                {{ driveLabel(ent.source_account_id) }}
              </span>
              <span class="rp-pools__entry-size rp-tabular">
                {{ ent.is_dir ? '目录' : formatByteSize(ent.size) }}
              </span>
              <span class="rp-pools__entry-time rp-tabular">
                {{ formatPoolModTime(ent.mod_time) }}
              </span>
            </div>
          </li>
        </ul>
      </div>
    </section>
  </div>
</template>

<style scoped>
.rp-pools {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  min-width: 0;
}

.rp-pools__section {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-4);
  border-radius: var(--radius-md);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  box-shadow: var(--shadow-card);
}

.rp-pools__section-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-3);
}

.rp-pools__title-group {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  min-width: 0;
  flex: 1;
}

.rp-pools__section-icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
  margin-top: 0.125rem;
}

.rp-pools__heading {
  margin: 0;
  font-size: var(--text-title-3);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-pools__sub {
  margin: 0.125rem 0 0;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-pools__kpi-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(10.5rem, 1fr));
  gap: var(--space-2);
}

.rp-pools__kpi {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
  min-width: 0;
}

.rp-pools__kpi-label {
  font-size: var(--text-caption);
  font-weight: 600;
  color: var(--color-label-secondary);
}

.rp-pools__kpi-val {
  font-size: var(--text-title-2);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-pools__kpi-val--ok {
  color: var(--color-green-text);
}

.rp-pools__kpi-sub {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-pools__quota-list,
.rp-pools__pool-list,
.rp-pools__member-picker,
.rp-pools__entry-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-pools__quota-row {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-pools__quota-top {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-pools__quota-name-wrap {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-pools__quota-name {
  font-size: var(--text-subheadline);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-pools__inline-icon {
  margin-right: 0.25rem;
  flex-shrink: 0;
}

.rp-pools__quota-nums {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: var(--space-2);
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
}

.rp-pools__quota-free {
  color: var(--color-label-secondary);
  font-weight: 500;
}

.rp-pools__quota-honest {
  color: var(--color-orange-text);
  font-weight: 600;
}

.rp-pools__bar-track {
  width: 100%;
  height: 0.4375rem;
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  overflow: hidden;
}

.rp-pools__bar-fill {
  height: 100%;
  border-radius: var(--radius-pill);
  transition: width var(--dur-normal) var(--ease-press);
}

.rp-pools__bar-fill--normal {
  background-color: var(--color-accent);
}

.rp-pools__bar-fill--warn {
  background-color: var(--color-orange);
}

.rp-pools__bar-fill--danger {
  background-color: var(--color-red);
}

.rp-pools__quota-foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  font-size: var(--text-caption);
}

.rp-pools__quota-indexed {
  color: var(--color-label-secondary);
}

.rp-pools__quota-err {
  color: var(--color-red-text);
  word-break: break-word;
}

.rp-pools__form {
  display: flex;
  flex-direction: column;
  gap: var(--space-3);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-secondary);
}

.rp-pools__form-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(12rem, 1fr));
  gap: var(--space-3);
}

.rp-pools__field {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.rp-pools__members-box {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.rp-pools__member-pick-row {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-pools__member-pick-row--disabled {
  background-color: var(--color-bg-subtle);
}

.rp-pools__member-pick-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-pools__check-wrap {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-footnote);
  font-weight: 600;
  color: var(--color-label-primary);
  cursor: pointer;
}

.rp-pools__member-pick-row--disabled .rp-pools__check-wrap {
  cursor: not-allowed;
  color: var(--color-label-secondary);
}

.rp-pools__member-cfg {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  gap: var(--space-2);
  padding-top: var(--space-1);
  border-top: 1px solid var(--color-separator);
}

.rp-pools__member-cfg-field {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
  flex: 1;
  min-width: 8rem;
}

.rp-pools__member-cfg-field--prio {
  flex: 0 0 5rem;
  min-width: 4.5rem;
}

.rp-pools__mini-label {
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
  font-weight: 600;
}

.rp-pools__mini-input {
  min-height: 2rem;
  font-size: var(--text-footnote);
  padding: 0 var(--space-2);
}

.rp-pools__ro-check {
  min-height: 2rem;
  font-weight: 500;
}

.rp-pools__form-actions {
  display: flex;
  justify-content: flex-end;
  gap: var(--space-2);
}

.rp-pools__pool-card {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-secondary);
}

.rp-pools__pool-card--selected {
  border-color: var(--color-accent);
  background-color: var(--color-bg-active);
}

.rp-pools__pool-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-pools__pool-title-wrap {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-pools__pool-name {
  font-size: var(--text-headline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-pools__pool-meta {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-3);
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-pools__member-tags {
  display: flex;
  flex-wrap: wrap;
  gap: var(--space-1);
}

.rp-pools__member-tag {
  display: inline-flex;
  align-items: center;
  gap: var(--space-1);
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
}

.rp-pools__ro-pill {
  color: var(--color-orange-text);
  font-weight: 600;
}

.rp-pools__pool-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-pools__browser {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
  padding: var(--space-3);
  border-radius: var(--radius-sm);
  border: 1px solid var(--color-separator-strong);
  background-color: var(--color-bg-secondary);
}

.rp-pools__browser-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
}

.rp-pools__browser-path-wrap {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
}

.rp-pools__browser-title {
  font-size: var(--text-subheadline);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-pools__browser-path {
  padding: 0.125rem var(--space-2);
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
  font-size: var(--text-caption);
  color: var(--color-label-primary);
  word-break: break-all;
}

.rp-pools__browser-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
}

.rp-pools__hidden-file {
  display: none;
}

.rp-pools__entry-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-xs);
  border: 1px solid var(--color-separator);
  background-color: var(--color-bg-tertiary);
}

.rp-pools__entry-dir-btn {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
  flex: 1;
  padding: 0;
  border: none;
  background: transparent;
  color: var(--color-accent-text);
  font-size: var(--text-footnote);
  font-weight: 600;
  text-align: left;
  cursor: pointer;
}

.rp-pools__entry-dir-btn:hover {
  text-decoration: underline;
}

.rp-pools__entry-file {
  display: inline-flex;
  align-items: center;
  gap: var(--space-2);
  min-width: 0;
  flex: 1;
  font-size: var(--text-footnote);
  font-weight: 500;
  color: var(--color-label-primary);
}

.rp-pools__entry-icon {
  color: var(--color-accent-text);
  flex-shrink: 0;
}

.rp-pools__entry-name {
  min-width: 0;
  word-break: break-all;
}

.rp-pools__entry-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--space-2);
  font-size: var(--text-caption);
  color: var(--color-label-secondary);
}

.rp-pools__entry-source {
  padding: 0.0625rem var(--space-2);
  border-radius: var(--radius-pill);
  background-color: var(--color-bg-subtle);
  border: 1px solid var(--color-separator);
  color: var(--color-label-primary);
  font-weight: 600;
}

.rp-pools__alert {
  display: flex;
  align-items: flex-start;
  gap: var(--space-2);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-sm);
  font-size: var(--text-footnote);
  font-weight: 500;
}

.rp-pools__alert--err {
  background-color: var(--color-red-tint);
  color: var(--color-red-text);
}

.rp-pools__alert--warn {
  background-color: var(--color-orange-tint);
  color: var(--color-orange-text);
}

.rp-pools__alert--ok {
  background-color: var(--color-green-tint);
  color: var(--color-green-text);
}

.rp-pools__alert--feedback {
  align-items: center;
}

.rp-pools__alert-text {
  flex: 1;
  min-width: 0;
}

.rp-pools__alert-close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.75rem;
  height: 1.75rem;
  border: none;
  border-radius: var(--radius-xs);
  background: transparent;
  color: inherit;
  cursor: pointer;
  flex-shrink: 0;
}

.rp-pools__empty,
.rp-pools__empty-mini {
  padding: var(--space-4) var(--space-2);
  text-align: center;
  font-size: var(--text-footnote);
  color: var(--color-label-secondary);
}

.rp-mono {
  font-family: var(--font-mono);
}

.rp-pools__spin {
  animation: rp-pools-spin 1s linear infinite;
}

@keyframes rp-pools-spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

@media (max-width: 767px) {
  .rp-pools__section {
    padding: var(--space-3);
  }
  .rp-pools__kpi-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .rp-pools__entry-dir-btn,
  .rp-pools__entry-file {
    min-width: 100%;
  }
}
</style>
