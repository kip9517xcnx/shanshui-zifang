import { useEffect } from 'react'

export type ThemePreference = 'system' | 'light' | 'dark'
export function savedTheme(): ThemePreference {
  try {
    const value = localStorage.getItem('shanshui.theme')
    return value === 'dark' || value === 'light' ? value : 'system'
  } catch { return 'system' }
}
export function applyTheme(theme: ThemePreference) {
  document.documentElement.dataset.theme = theme === 'system'
    ? (window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light') : theme
}
export function useWindowTheme(preference?: ThemePreference) {
  useEffect(() => {
    const update = () => applyTheme(preference ?? savedTheme())
    const stored = (event: StorageEvent) => { if (event.key === 'shanshui.theme') update() }
    const media = window.matchMedia('(prefers-color-scheme: dark)')
    update()
    media.addEventListener('change', update)
    if (!preference) window.addEventListener('storage', stored)
    return () => { media.removeEventListener('change', update); window.removeEventListener('storage', stored) }
  }, [preference])
}
