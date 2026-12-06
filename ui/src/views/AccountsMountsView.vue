<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { FolderOpen, KeyRound, Plus, Wifi } from 'lucide-vue-next'
import { api, type AccountItem, type MountItem } from '../api/client'
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'
import RpSheet from '../components/RpSheet.vue'
import RpSwitch from '../components/RpSwitch.vue'

const props = defineProps<{
  accounts: AccountItem[]
  mounts: MountItem[]
  freeLetters: string[]
  loading: boolean
}>()

const emit = defineEmits<{
  reload: []
  notify: [tone: 'info' | 'success' | 'warn' | 'error', msg: string]
}>()

const driverOptions = [
  { value: '139Yun', name: '中国移动云盘 (139Yun)', desc: '直链 302 高速流播，支持个人云与家庭云' },
  { value: 'WoPan', name: '中国联通云盘 (WoPan)', desc: '官方客户端协议接入（注意网页端同登会互踢）' },
  { value: '189CloudPC', name: '天翼云盘 (189CloudPC 主 + 189Cloud 备)', desc: '设备指纹持久化，支持主崩备自动无缝降级' },
  { value: 'BaiduNetdisk', name: '百度网盘 (BaiduNetdisk)', desc: '硬锁官方开放平台接口，本机自动注入 UA 中继' },
  { value: 'GoogleDrive', name: '谷歌云盘 (GoogleDrive)', desc: '自建 OAuth2 PKCE + 账号级独立代理（不影响国内盘直连）' }
]

const profileOptions = [
  { value: 'stream', name: '影视流播 (stream · 60s 缓存)' },
  { value: 'docs', name: '办公文档 (docs · 10min 强一致)' },
  { value: 'obsidian', name: '笔记同步 (obsidian · ETag 校验)' },
  { value: 'backup', name: '资料备份 (backup · 10min 缓存)' }
]

const showAccountSheet = ref(false)
const showSmsSheet = ref(false)
const showMountSheet = ref(false)
const busy = ref(false)
const proxyProbeText = ref('')
const smsTargetAccount = ref<AccountItem | null>(null)
const smsCodeInput = ref('')

const accountForm = reactive({
  driver: '139Yun',
  label: '',
  proxy: '',
  enable189Backup: true,
  yun139Token: '',
  yun139Type: 'personal',
  wopanAccess: '',
  wopanRefresh: '',
  c189LoginType: 'qrcode',
  c189User: '',
  c189Pass: '',
  c189BackupCookie: '',
  oauthClientId: '',
  oauthClientSec: '',
  oauthRefresh: ''
})

const mountForm = reactive({
  accountId: '',
  letter: '',
  profile: 'stream',
  readOnly: false,
  autoMount: true
})

const selectableLetters = computed(() => {
  if (props.freeLetters.length > 0) return props.freeLetters
  return ['Z:', 'Y:', 'X:', 'W:', 'V:', 'U:', 'T:']
})

function openAddAccount() {
  proxyProbeText.value = ''
  showAccountSheet.value = true
}

function openCreateMount(defaultAccId?: string) {
  mountForm.accountId = defaultAccId || (props.accounts[0]?.id ?? '')
  mountForm.letter = selectableLetters.value[0] || 'Z:'
  mountForm.profile = 'stream'
  mountForm.readOnly = false
  mountForm.autoMount = true
  showMountSheet.value = true
}

function openSmsPatch(acc: AccountItem) {
  smsTargetAccount.value = acc
  smsCodeInput.value = ''
  showSmsSheet.value = true
}

function statusDotForAccount(status: string): 'ok' | 'degraded' | 'error' | 'idle' {
  if (status === 'ok') return 'ok'
  if (status === 'degraded') return 'degraded'
  if (status === 'need_relogin' || status === 'error') return 'error'
  return 'idle'
}

async function handleProbeProxy() {
  if (!accountForm.proxy.trim()) {
    emit('notify', 'warn', '请先输入 HTTP 或 SOCKS5 代理地址（例如 http://127.0.0.1:7890）')
    return
  }
  busy.value = true
  proxyProbeText.value = '正在通过代理探测 Google 连通性...'
  try {
    const res = await api.checkProxy(accountForm.proxy.trim())
    proxyProbeText.value = `代理连通成功 · 状态码 ${res.status_code} · 延迟 ${res.latency_ms} ms`
  } catch (err) {
    proxyProbeText.value = ''
    emit('notify', 'error', err instanceof Error ? err.message : '代理连通性测试失败')
  } finally {
    busy.value = false
  }
}

async function handleBrowserOAuth() {
  const provider = accountForm.driver === 'BaiduNetdisk' ? 'baidu' : 'gdrive'
  if (!accountForm.oauthClientId.trim() || !accountForm.oauthClientSec.trim()) {
    emit('notify', 'warn', '请先填写自建开放平台应用的 Client ID 与应用密钥')
    return
  }
  if (provider === 'gdrive' && !accountForm.proxy.trim()) {
    emit('notify', 'warn', 'Google Drive 需填写账号独立代理后再发起本地浏览器授权')
    return
  }
  busy.value = true
  emit('notify', 'info', '已在系统浏览器打开授权页面，请在浏览器确认登录（3 分钟内有效）...')
  try {
    await api.startLocalOAuth({
      provider,
      label: accountForm.label.trim(),
      proxy: accountForm.proxy.trim(),
      client_id: accountForm.oauthClientId.trim(),
      client_secret: accountForm.oauthClientSec.trim()
    })
    showAccountSheet.value = false
    emit('notify', 'success', '本地回环 OAuth 授权完成，凭据已直接加密存入保险箱')
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : 'OAuth 授权未完成')
  } finally {
    busy.value = false
  }
}

async function handleSaveAccount() {
  busy.value = true
  try {
    const addition: Record<string, unknown> = {}
    let backupDriver = ''
    switch (accountForm.driver) {
      case '139Yun':
        addition.authorization = accountForm.yun139Token.trim()
        addition.type = accountForm.yun139Type
        break
      case 'WoPan':
        addition.access_token = accountForm.wopanAccess.trim()
        addition.refresh_token = accountForm.wopanRefresh.trim()
        break
      case '189CloudPC':
        addition.login_type = accountForm.c189LoginType
        addition.username = accountForm.c189User.trim()
        addition.password = accountForm.c189Pass
        if (accountForm.enable189Backup) {
          backupDriver = '189Cloud'
          if (accountForm.c189BackupCookie.trim()) {
            addition.cookie = accountForm.c189BackupCookie.trim()
          }
        }
        break
      case 'BaiduNetdisk':
      case 'GoogleDrive':
        addition.client_id = accountForm.oauthClientId.trim()
        addition.client_secret = accountForm.oauthClientSec.trim()
        addition.refresh_token = accountForm.oauthRefresh.trim()
        break
    }
    await api.createAccount({
      driver: accountForm.driver,
      label: accountForm.label.trim(),
      proxy: accountForm.driver === 'GoogleDrive' ? accountForm.proxy.trim() : '',
      backup_driver: backupDriver,
      addition
    })
    showAccountSheet.value = false
    emit('notify', 'success', '账号凭据已通过 AES-256-GCM(AAD) + DPAPI 加密入库')
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '保存账号失败')
  } finally {
    busy.value = false
  }
}

async function handleSubmitSmsPatch() {
  if (!smsTargetAccount.value || !smsCodeInput.value.trim()) return
  busy.value = true
  try {
    await api.patchAccount(smsTargetAccount.value.id, {
      sms_code: smsCodeInput.value.trim()
    })
    showSmsSheet.value = false
    emit('notify', 'success', '二次验证码已合并重加密，可重新开启盘符挂载')
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '更新验证码失败')
  } finally {
    busy.value = false
  }
}

async function handleRemoveAccount(acc: AccountItem) {
  busy.value = true
  try {
    await api.deleteAccount(acc.id)
    emit('notify', 'info', `已删除账号 ${acc.label} 及其加密凭据块`)
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '删除账号失败')
  } finally {
    busy.value = false
  }
}

async function handleCreateMount() {
  if (!mountForm.accountId) {
    emit('notify', 'warn', '请先选择要挂载的网盘账号')
    return
  }
  busy.value = true
  try {
    const res = await api.saveMount({
      account_id: mountForm.accountId,
      letter: mountForm.letter,
      profile: mountForm.profile,
      link_mode: mountForm.profile === 'obsidian' ? 'proxy' : 'auto',
      read_only: mountForm.readOnly,
      auto_mount: mountForm.autoMount,
      mount_now: true
    })
    showMountSheet.value = false
    emit(
      'notify',
      res.active ? 'success' : 'info',
      res.active ? `盘符 ${mountForm.letter} 已挂载就绪` : '挂载配置已保存'
    )
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '创建挂载失败')
  } finally {
    busy.value = false
  }
}

async function handleToggleMount(m: MountItem, enable: boolean) {
  busy.value = true
  try {
    await api.toggleMount(m.id, enable)
    emit('notify', 'success', enable ? `盘符 ${m.letter} 已挂载` : `盘符 ${m.letter} 已干净卸载`)
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '切换盘符挂载失败')
    emit('reload')
  } finally {
    busy.value = false
  }
}

async function handleRevealMount(m: MountItem) {
  try {
    await api.revealMount(m.id)
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '打开资源管理器失败')
  }
}

async function handleDeleteMount(m: MountItem) {
  busy.value = true
  try {
    await api.deleteMount(m.id)
    emit('notify', 'info', `已移除挂载项 ${m.letter}`)
    emit('reload')
  } catch (err) {
    emit('notify', 'error', err instanceof Error ? err.message : '移除挂载失败')
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">网盘账号与本地盘符</h1>
        <p class="rp-view__subtitle">
          支持移动、联通、天翼（主备降级）、百度（锁官方接口）与谷歌（账号级独立代理）五盘统一挂载
        </p>
      </div>
      <div class="rp-view__actions">
        <button type="button" class="rp-btn rp-btn--secondary" @click="openCreateMount()">
          <Plus :size="16" :stroke-width="1.5" />
          <span>新建盘符挂载</span>
        </button>
        <button type="button" class="rp-btn rp-btn--primary" @click="openAddAccount">
          <Plus :size="16" :stroke-width="1.5" />
          <span>添加网盘账号</span>
        </button>
      </div>
    </header>

    <RpInsetList
      title="已加密托管的网盘账号"
      footer="凭据经 Argon2id + Windows DPAPI + AES-256-GCM(AAD=account_id) 三层加密存储，界面与日志绝不回传明文。"
      :loading="loading && accounts.length === 0"
      :empty="accounts.length === 0"
      empty-text="尚未添加网盘账号，点击右上角“添加网盘账号”开始配置"
    >
      <template #emptyAction>
        <button type="button" class="rp-btn rp-btn--primary" @click="openAddAccount">
          <Plus :size="16" :stroke-width="1.5" />
          <span>添加第一个网盘账号</span>
        </button>
      </template>

      <RpRow
        v-for="acc in accounts"
        :key="acc.id"
        :title="acc.label"
        :subtitle="`${acc.primary_driver}${acc.backup_driver ? ' → 备 ' + acc.backup_driver : ''}${acc.proxy ? ' · 独立代理 ' + acc.proxy : ' · 本机直连'}${acc.status_msg ? ' · ' + acc.status_msg : ''}`"
        :status-dot="statusDotForAccount(acc.status)"
      >
        <template #trailing>
          <button
            v-if="acc.driver === '189CloudPC' || acc.driver === '139Yun'"
            type="button"
            class="rp-btn rp-btn--ghost"
            :aria-label="`为 ${acc.label} 填入短信二次验证码`"
            @click="openSmsPatch(acc)"
          >
            <KeyRound :size="15" :stroke-width="1.5" />
            <span>二次验证</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--secondary"
            @click="openCreateMount(acc.id)"
          >
            <span>挂为盘符</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-text"
            :aria-label="`删除账号 ${acc.label}`"
            @click="handleRemoveAccount(acc)"
          >
            <span>移除</span>
          </button>
        </template>
      </RpRow>
    </RpInsetList>

    <RpInsetList
      title="Windows 本地盘符挂载"
      :loading="loading && mounts.length === 0"
      :empty="mounts.length === 0"
      empty-text="暂无挂载配置，添加账号后可将网盘直接映射为本地 Z:～D: 盘符"
    >
      <RpRow
        v-for="m in mounts"
        :key="m.id"
        :title="`${m.letter}  ${m.account_label || m.driver}`"
        :subtitle="`VFS 路径 ${m.vfs_path} · 场景档 ${m.profile}${m.read_only ? ' · 只读保护' : ''}${m.active ? ' · 已映射至资源管理器' : ' · 未挂载'}`"
        :status-dot="m.active ? 'ok' : 'idle'"
      >
        <template #trailing>
          <button
            v-if="m.active"
            type="button"
            class="rp-btn rp-btn--ghost"
            :aria-label="`在资源管理器打开 ${m.letter}`"
            @click="handleRevealMount(m)"
          >
            <FolderOpen :size="16" :stroke-width="1.5" />
            <span>打开盘符</span>
          </button>
          <button
            type="button"
            class="rp-btn rp-btn--danger-text"
            :aria-label="`删除挂载 ${m.letter}`"
            @click="handleDeleteMount(m)"
          >
            <span>删除</span>
          </button>
          <RpSwitch
            :model-value="m.active"
            :disabled="busy"
            :label="`切换盘符 ${m.letter} 挂载状态`"
            @update:model-value="(val) => handleToggleMount(m, val)"
          />
        </template>
      </RpRow>
    </RpInsetList>

    <!-- 添加五盘账号向导 Sheet -->
    <RpSheet :open="showAccountSheet" title="添加网盘账号" @close="showAccountSheet = false">
      <div>
        <label class="rp-label" for="drv-select">选择网盘类型</label>
        <select id="drv-select" v-model="accountForm.driver" class="rp-select">
          <option v-for="opt in driverOptions" :key="opt.value" :value="opt.value">
            {{ opt.name }}
          </option>
        </select>
        <p class="rp-hint">
          {{ driverOptions.find((d) => d.value === accountForm.driver)?.desc }}
        </p>
      </div>

      <div>
        <label class="rp-label" for="acc-label">显示名称（可选）</label>
        <input
          id="acc-label"
          v-model="accountForm.label"
          class="rp-input"
          placeholder="例如：我的主力影视盘"
        />
      </div>

      <!-- 1. 移动云盘 -->
      <template v-if="accountForm.driver === '139Yun'">
        <div>
          <label class="rp-label" for="y139-type">云盘空间类型</label>
          <select id="y139-type" v-model="accountForm.yun139Type" class="rp-select">
            <option value="personal">个人云（新引擎 personal_new）</option>
            <option value="family">家庭云（family）</option>
          </select>
        </div>
        <div>
          <label class="rp-label" for="y139-auth">Authorization 授权令牌</label>
          <input
            id="y139-auth"
            v-model="accountForm.yun139Token"
            type="password"
            class="rp-input"
            placeholder="粘贴移动云盘客户端或网页端 Authorization 字段"
          />
        </div>
      </template>

      <!-- 2. 联通云盘 -->
      <template v-else-if="accountForm.driver === 'WoPan'">
        <div>
          <label class="rp-label" for="wo-at">Access Token（不少于 16 位）</label>
          <input
            id="wo-at"
            v-model="accountForm.wopanAccess"
            type="password"
            class="rp-input"
            placeholder="输入联通云盘 Access Token"
          />
        </div>
        <div>
          <label class="rp-label" for="wo-rt">Refresh Token</label>
          <input
            id="wo-rt"
            v-model="accountForm.wopanRefresh"
            type="password"
            class="rp-input"
            placeholder="输入联通云盘 Refresh Token（用于后台静默续期）"
          />
        </div>
      </template>

      <!-- 3. 天翼云盘主备双驱 -->
      <template v-else-if="accountForm.driver === '189CloudPC'">
        <div>
          <label class="rp-label" for="c189-mode">登录方式</label>
          <select id="c189-mode" v-model="accountForm.c189LoginType" class="rp-select">
            <option value="qrcode">天翼 App 扫码登录（推荐，免图形验证码）</option>
            <option value="password">账号密码登录（首次新设备可能触发短信二次验证）</option>
          </select>
        </div>
        <template v-if="accountForm.c189LoginType === 'password'">
          <div>
            <label class="rp-label" for="c189-user">手机号 / 天翼账号</label>
            <input id="c189-user" v-model="accountForm.c189User" class="rp-input" />
          </div>
          <div>
            <label class="rp-label" for="c189-pass">登录密码</label>
            <input id="c189-pass" v-model="accountForm.c189Pass" type="password" class="rp-input" />
          </div>
        </template>
        <div class="rp-inline-toggle">
          <div>
            <div class="rp-label">启用 189Cloud Web 备用驱动自动降级</div>
            <div class="rp-hint">当客户端协议接口异常熔断时自动切至备驱动保障读取不断流</div>
          </div>
          <RpSwitch
            v-model="accountForm.enable189Backup"
            label="启用天翼备用驱动自动降级"
          />
        </div>
      </template>

      <!-- 4 & 5. 百度网盘 / 谷歌云盘（自建 OAuth2 + Google 独立代理） -->
      <template v-else>
        <div v-if="accountForm.driver === 'GoogleDrive'">
          <label class="rp-label" for="gd-proxy">账号独立代理（仅作用于此 Google 账号，国内盘保持直连）</label>
          <div class="rp-input-row">
            <input
              id="gd-proxy"
              v-model="accountForm.proxy"
              class="rp-input"
              placeholder="例如 http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
            />
            <button
              type="button"
              class="rp-btn rp-btn--secondary"
              :disabled="busy"
              @click="handleProbeProxy"
            >
              <Wifi :size="16" :stroke-width="1.5" />
              <span>测试连通</span>
            </button>
          </div>
          <p v-if="proxyProbeText" class="rp-hint">{{ proxyProbeText }}</p>
        </div>

        <div>
          <label class="rp-label" for="oa-cid">自建开放平台 Client ID</label>
          <input
            id="oa-cid"
            v-model="accountForm.oauthClientId"
            class="rp-input"
            placeholder="填入您自己创建的 OAuth2 应用 Client ID（默认禁用第三方令牌中转）"
          />
        </div>
        <div>
          <label class="rp-label" for="oa-csec">自建开放平台 Client Secret</label>
          <input
            id="oa-csec"
            v-model="accountForm.oauthClientSec"
            type="password"
            class="rp-input"
            placeholder="填入应用密钥（仅加密保存在本机 vault）"
          />
        </div>
        <div>
          <label class="rp-label" for="oa-rt">Refresh Token（或直接点击下方“浏览器一键本地授权”）</label>
          <input
            id="oa-rt"
            v-model="accountForm.oauthRefresh"
            type="password"
            class="rp-input"
            placeholder="已有 Refresh Token 可直接粘贴；留空可走浏览器授权"
          />
        </div>
      </template>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showAccountSheet = false">
          取消
        </button>
        <button
          v-if="accountForm.driver === 'BaiduNetdisk' || accountForm.driver === 'GoogleDrive'"
          type="button"
          class="rp-btn rp-btn--secondary"
          :disabled="busy"
          @click="handleBrowserOAuth"
        >
          浏览器一键本地授权
        </button>
        <button
          type="button"
          class="rp-btn rp-btn--primary"
          :disabled="busy"
          @click="handleSaveAccount"
        >
          加密保存账号
        </button>
      </template>
    </RpSheet>

    <!-- 二次设备短信码补填 Sheet -->
    <RpSheet
      :open="showSmsSheet"
      :title="`填入二次验证码 — ${smsTargetAccount?.label ?? ''}`"
      @close="showSmsSheet = false"
    >
      <div>
        <label class="rp-label" for="sms-code-in">手机短信验证码 (sms_code)</label>
        <input
          id="sms-code-in"
          v-model="smsCodeInput"
          class="rp-input"
          placeholder="输入收到的 6 位短信验证码，将在保留原设备指纹的前提下合并加密"
        />
      </div>
      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showSmsSheet = false">取消</button>
        <button type="button" class="rp-btn rp-btn--primary" :disabled="busy" @click="handleSubmitSmsPatch">
          合并并重加密
        </button>
      </template>
    </RpSheet>

    <!-- 新建盘符挂载 Sheet -->
    <RpSheet :open="showMountSheet" title="新建本地盘符挂载" @close="showMountSheet = false">
      <div>
        <label class="rp-label" for="mnt-acc">目标网盘账号</label>
        <select id="mnt-acc" v-model="mountForm.accountId" class="rp-select">
          <option v-for="acc in accounts" :key="acc.id" :value="acc.id">
            {{ acc.label }} ({{ acc.driver }})
          </option>
        </select>
      </div>
      <div>
        <label class="rp-label" for="mnt-letter">空闲盘符</label>
        <select id="mnt-letter" v-model="mountForm.letter" class="rp-select">
          <option v-for="l in selectableLetters" :key="l" :value="l">{{ l }}</option>
        </select>
        <p class="rp-hint">已自动排除系统盘与已记忆的网络驱动器盘符</p>
      </div>
      <div>
        <label class="rp-label" for="mnt-prof">使用场景配置档</label>
        <select id="mnt-prof" v-model="mountForm.profile" class="rp-select">
          <option v-for="p in profileOptions" :key="p.value" :value="p.value">{{ p.name }}</option>
        </select>
      </div>
      <div class="rp-inline-toggle">
        <div>
          <div class="rp-label">只读保护挂载</div>
          <div class="rp-hint">开启后拦截一切新建、覆盖与删除请求，防止误删云端资料</div>
        </div>
        <RpSwitch v-model="mountForm.readOnly" label="切换只读挂载模式" />
      </div>
      <div class="rp-inline-toggle">
        <div>
          <div class="rp-label">启动 RockPan 时自动挂载</div>
          <div class="rp-hint">程序退出时会自动干净卸载全部盘符，不留失效残留</div>
        </div>
        <RpSwitch v-model="mountForm.autoMount" label="切换启动自动挂载" />
      </div>

      <template #footer>
        <button type="button" class="rp-btn rp-btn--ghost" @click="showMountSheet = false">取消</button>
        <button type="button" class="rp-btn rp-btn--primary" :disabled="busy" @click="handleCreateMount">
          保存并立即挂载
        </button>
      </template>
    </RpSheet>
  </div>
</template>

<style scoped>
.rp-view__header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-4);
  margin-bottom: var(--space-6);
}

.rp-view__title {
  margin: 0;
  font-size: var(--text-title-1);
  font-weight: 700;
}

.rp-view__subtitle {
  margin: var(--space-1) 0 0;
  font-size: var(--text-subheadline);
  color: var(--color-label-secondary);
}

.rp-view__actions {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-input-row {
  display: flex;
  align-items: center;
  gap: var(--space-2);
}

.rp-inline-toggle {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-4);
}
</style>
