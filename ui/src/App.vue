<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { api, type AccountItem, type MountItem, type PreflightResponse } from './api/client'
import RpBanner from './components/RpBanner.vue'
import RpSidebar, { type NavKey } from './components/RpSidebar.vue'
import RpTabBar from './components/RpTabBar.vue'
import AccountsMountsView from './views/AccountsMountsView.vue'
import CryptShareView from './views/CryptShareView.vue'
import PreflightView from './views/PreflightView.vue'
import SettingsView, { type ThemeMode } from './views/SettingsView.vue'
import TransfersBackupView from './views/TransfersBackupView.vue'

const activeNav = ref<NavKey>('mounts')
const loading = ref(false)
const theme = ref<ThemeMode>((localStorage.getItem('rockpan_theme') as ThemeMode) || 'system')

const preflight = ref<PreflightResponse | null>(null)
const accounts = ref<AccountItem[]>([])
const mounts = ref<MountItem[]>([])
const freeLetters = ref<string[]>([])
const activeTransfersCount = ref(0)

const banner = reactive<{
  tone: 'info' | 'success' | 'warn' | 'error'
  message: string
}>({
  tone: 'info',
  message: ''
})

function applyTheme(mode: ThemeMode) {
  const root = document.documentElement
  if (mode === 'system') {
    root.removeAttribute('data-theme')
  } else {
    root.setAttribute('data-theme', mode)
  }
  localStorage.setItem('rockpan_theme', mode)
}

watch(theme, (val) => applyTheme(val), { immediate: true })

function showBanner(tone: 'info' | 'success' | 'warn' | 'error', msg: string) {
  banner.tone = tone
  banner.message = msg
}

const activeMountsCount = computed(() => mounts.value.filter((m) => m.active).length)

const isAndroidHost = ref(Boolean(window.RockPanAndroid))
const isNarrowViewport = ref(typeof window !== 'undefined' ? window.innerWidth <= 896 : false)
const mainScrolled = ref(false)
const mainEl = ref<HTMLElement | null>(null)

const useMobileParadigm = computed(
  () => isAndroidHost.value || preflight.value?.os === 'android' || isNarrowViewport.value
)

const currentLargeTitle = computed(() => {
  switch (activeNav.value) {
    case 'preflight':
      return '环境体检'
    case 'mounts':
      return '账号与挂载'
    case 'transfers':
      return '传输与备份'
    case 'cryptshare':
      return '加密与分享'
    default:
      return '设置与协同'
  }
})

function handleWindowResize() {
  isNarrowViewport.value = window.innerWidth <= 896
}

function handleMainScroll(ev: Event) {
  const target = ev.target as HTMLElement | null
  mainScrolled.value = (target?.scrollTop ?? 0) > 44
}

function selectNav(k: NavKey) {
  activeNav.value = k
  if (mainEl.value) {
    mainEl.value.scrollTop = 0
  }
  mainScrolled.value = false
}

async function loadAll() {
  loading.value = true
  try {
    const [pf, accRes, mntRes] = await Promise.all([
      api.getPreflight(),
      api.listAccounts(),
      api.listMounts()
    ])
    preflight.value = pf
    accounts.value = accRes.accounts
    mounts.value = mntRes.mounts
    freeLetters.value = mntRes.free_letters
  } catch (err) {
    showBanner('error', err instanceof Error ? err.message : '加载核心状态失败')
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  window.addEventListener('resize', handleWindowResize)
  if (new URLSearchParams(window.location.search).has('pair_uri')) {
    activeNav.value = 'settings'
  }
  loadAll()
})

onUnmounted(() => {
  window.removeEventListener('resize', handleWindowResize)
})
</script>

<template>
  <div class="rp-shell" :class="{ 'rp-shell--mobile': useMobileParadigm }">
    <RpSidebar
      v-if="!useMobileParadigm"
      :active="activeNav"
      :active-mounts-count="activeMountsCount"
      :active-transfers-count="activeTransfersCount"
      :ready="preflight?.ready ?? true"
      @select="selectNav"
    />
    <div class="rp-stage">
      <!-- 移动端 iOS HIG 可折叠导航栏：滚动超过 44px 后由 Large Title 收拢为毛玻璃紧凑标题 -->
      <header
        v-if="useMobileParadigm"
        class="rp-mobile-nav"
        :class="{ 'rp-mobile-nav--compact': mainScrolled }"
      >
        <span class="rp-mobile-nav__compact-title">{{ currentLargeTitle }}</span>
      </header>

      <main ref="mainEl" class="rp-main" @scroll.passive="handleMainScroll">
        <div class="rp-container">
          <div
            v-if="useMobileParadigm"
            class="rp-large-title-bar"
            :class="{ 'rp-large-title-bar--collapsed': mainScrolled }"
          >
            <span class="rp-large-title-bar__text">{{ currentLargeTitle }}</span>
          </div>

          <RpBanner
            :tone="banner.tone"
            :message="banner.message"
            @dismiss="banner.message = ''"
          />
          <PreflightView
            v-if="activeNav === 'preflight'"
            :report="preflight"
            :loading="loading"
            @refresh="loadAll"
            @notify="showBanner"
          />
          <AccountsMountsView
            v-else-if="activeNav === 'mounts'"
            :accounts="accounts"
            :mounts="mounts"
            :free-letters="freeLetters"
            :loading="loading"
            @reload="loadAll"
            @notify="showBanner"
          />
          <TransfersBackupView
            v-else-if="activeNav === 'transfers'"
            :accounts="accounts"
            :mounts="mounts"
            @notify="showBanner"
            @active-count="(n) => (activeTransfersCount = n)"
          />
          <CryptShareView
            v-else-if="activeNav === 'cryptshare'"
            :accounts="accounts"
            :mounts="mounts"
            :free-letters="freeLetters"
            @reload="loadAll"
            @notify="showBanner"
          />
          <SettingsView
            v-else
            v-model:theme="theme"
            :gateway-addr="preflight?.gateway_addr ?? '127.0.0.1:8730'"
            @notify="showBanner"
          />
        </div>
      </main>

      <RpTabBar
        v-if="useMobileParadigm"
        :active="activeNav"
        :active-mounts-count="activeMountsCount"
        :active-transfers-count="activeTransfersCount"
        @select="selectNav"
      />
    </div>
  </div>
</template>

<style scoped>
.rp-shell {
  display: flex;
  height: 100vh;
  width: 100vw;
  overflow: hidden;
  background-color: var(--color-bg-secondary);
}

.rp-shell--mobile {
  flex-direction: column;
}

.rp-stage {
  flex: 1;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.rp-mobile-nav {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 2.75rem;
  padding: 0 var(--space-4);
  background-color: transparent;
  border-bottom: 1px solid transparent;
  transition: background-color var(--dur-normal) var(--ease-sheet),
    border-color var(--dur-normal) var(--ease-sheet);
}

.rp-mobile-nav--compact {
  background-color: var(--color-material-glass);
  backdrop-filter: blur(20px) saturate(180%);
  border-bottom-color: var(--color-separator);
}

.rp-mobile-nav__compact-title {
  font-size: var(--text-headline);
  font-weight: 600;
  color: var(--color-label-primary);
  opacity: 0;
  transform: translateY(var(--space-1));
  transition: opacity var(--dur-fast) var(--ease-press),
    transform var(--dur-fast) var(--ease-press);
}

.rp-mobile-nav--compact .rp-mobile-nav__compact-title {
  opacity: 1;
  transform: translateY(0);
}

.rp-large-title-bar {
  margin-bottom: var(--space-3);
  transition: opacity var(--dur-fast) var(--ease-press);
}

.rp-large-title-bar--collapsed {
  opacity: 0;
}

.rp-large-title-bar__text {
  font-size: var(--text-large-title);
  font-weight: 700;
  color: var(--color-label-primary);
}

.rp-main {
  flex: 1;
  overflow-y: auto;
  padding: var(--space-6) var(--space-8);
}

.rp-shell--mobile .rp-main {
  padding: var(--space-2) var(--space-4) var(--space-6);
}

.rp-container {
  max-width: 58rem;
  margin: 0 auto;
}
</style>
