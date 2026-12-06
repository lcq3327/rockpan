<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { api, type AccountItem, type MountItem, type PreflightResponse } from './api/client'
import RpBanner from './components/RpBanner.vue'
import RpSidebar, { type NavKey } from './components/RpSidebar.vue'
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
  loadAll()
})
</script>

<template>
  <div class="rp-shell">
    <RpSidebar
      :active="activeNav"
      :active-mounts-count="activeMountsCount"
      :active-transfers-count="activeTransfersCount"
      :ready="preflight?.ready ?? true"
      @select="(k) => (activeNav = k)"
    />
    <main class="rp-main">
      <div class="rp-container">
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
        />
      </div>
    </main>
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

.rp-main {
  flex: 1;
  overflow-y: auto;
  padding: var(--space-6) var(--space-8);
}

.rp-container {
  max-width: 58rem;
  margin: 0 auto;
}
</style>
