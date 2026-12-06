<script setup lang="ts">
import RpInsetList from '../components/RpInsetList.vue'
import RpRow from '../components/RpRow.vue'

export type ThemeMode = 'system' | 'light' | 'dark'

defineProps<{
  theme: ThemeMode
  gatewayAddr: string
}>()

const emit = defineEmits<{
  'update:theme': [mode: ThemeMode]
}>()
</script>

<template>
  <div class="rp-view">
    <header class="rp-view__header">
      <div>
        <h1 class="rp-view__title">偏好设置与安全</h1>
        <p class="rp-view__subtitle">外观主题、本机隔离策略与开源许可说明</p>
      </div>
    </header>

    <RpInsetList title="外观显示">
      <RpRow title="界面主题模式" subtitle="遵循 Apple HIG 浅色与暗色语义色阶，200ms 平滑过渡">
        <template #trailing>
          <select
            class="rp-select rp-theme-select"
            aria-label="选择界面主题模式"
            :value="theme"
            @change="emit('update:theme', ($event.target as HTMLSelectElement).value as ThemeMode)"
          >
            <option value="system">跟随系统 (自动)</option>
            <option value="light">始终浅色</option>
            <option value="dark">始终暗色</option>
          </select>
        </template>
      </RpRow>
    </RpInsetList>

    <RpInsetList title="安全与隐私红线（已锁定启用）">
      <RpRow
        title="三层凭据加密保险箱"
        subtitle="Argon2id + Windows DPAPI + AES-256-GCM（强制绑定 account_id AAD），SQLite 零明文落盘"
        status-dot="ok"
      />
      <RpRow
        title="第三方在线令牌服务硬拦截 (D-010)"
        subtitle="传输层默认阻断 api.oplist.org 与明文 api.extscreen.com；百度网盘硬锁官方开放平台接口"
        status-dot="ok"
      />
      <RpRow
        title="本机回环鉴权隔离 (D-013)"
        :subtitle="`WebDAV 网关 (${gatewayAddr}) 与 UI 桥接层均绑定 127.0.0.1 并校验 Host/Origin 与随机会话凭据`"
        status-dot="ok"
      />
    </RpInsetList>

    <RpInsetList title="关于与开源合规">
      <RpRow
        title="RockPan 切片 1 (Windows Desktop)"
        subtitle="许可证：GNU AGPL-3.0 · 驱动层基于 OpenList v4.2.10 公开 fork（增量 2 处 Hook + Facade）"
      />
    </RpInsetList>
  </div>
</template>

<style scoped>
.rp-view__header {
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

.rp-theme-select {
  width: 11rem;
}
</style>
