import { resolveTheme, type ThemePreference } from '@/lib/themes'

let systemThemeUnwatch: (() => void) | null = null

export function applyTheme(preference: ThemePreference): void {
  const resolved = resolveTheme(preference)
  document.documentElement.dataset.theme = resolved
}

export function watchSystemTheme(onChange: () => void): () => void {
  window.addEventListener('apla-theme-change', onChange)
  return () => window.removeEventListener('apla-theme-change', onChange)
}

export function syncThemePreference(preference: ThemePreference): void {
  systemThemeUnwatch?.()
  systemThemeUnwatch = null

  applyTheme(preference)


  if (preference === 'system') {
    systemThemeUnwatch = watchSystemTheme(() => {
      applyTheme('system')
    })
  }
}

export function stopThemeWatcher(): void {
  systemThemeUnwatch?.()
  systemThemeUnwatch = null
}
