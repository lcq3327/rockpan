export type HapticKind = 'light' | 'medium' | 'confirm' | 'reject'

export function triggerHaptic(kind: HapticKind = 'light'): void {
  if (typeof window === 'undefined') return
  const bridge = window.RockPanAndroid
  if (bridge?.hapticFeedback) {
    bridge.hapticFeedback(kind)
    return
  }
  if (kind === 'light') {
    bridge?.hapticTick?.()
  }
}

export function syncAndroidSystemBars(isDark: boolean): void {
  if (typeof window === 'undefined') return
  window.RockPanAndroid?.setSystemBarAppearance?.(Boolean(isDark))
}
