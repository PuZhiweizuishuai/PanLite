import { beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useUIStore } from './ui'

describe('useUIStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    document.documentElement.removeAttribute('data-theme')
  })

  it('defaults to panlite theme and applies it to <html>', () => {
    const ui = useUIStore()
    expect(ui.theme).toBe('panlite')
    ui.applyTheme()
    expect(document.documentElement.getAttribute('data-theme')).toBe('panlite')
  })

  it('toggles between panlite and dark', () => {
    const ui = useUIStore()
    ui.toggleTheme()
    expect(ui.theme).toBe('dark')
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark')
    ui.toggleTheme()
    expect(ui.theme).toBe('panlite')
  })

  it('toggles sidebar collapsed state', () => {
    const ui = useUIStore()
    expect(ui.sidebarCollapsed).toBe(false)
    ui.toggleSidebar()
    expect(ui.sidebarCollapsed).toBe(true)
  })
})
