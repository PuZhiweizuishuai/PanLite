import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { getAccessToken, setAccessToken } from '@/api/http'

vi.mock('@/api/auth', () => ({
  login: vi.fn(),
  register: vi.fn(),
  refresh: vi.fn(),
  logout: vi.fn(),
}))

vi.mock('@/api/user', () => ({
  fetchMe: vi.fn(),
  updateMe: vi.fn(),
  updatePreferences: vi.fn(),
  uploadAvatar: vi.fn(),
  changePassword: vi.fn(),
}))

import * as authApi from '@/api/auth'
import * as userApi from '@/api/user'
import { useUserStore } from './user'

const profile = {
  id: 1,
  username: 'alice',
  nickname: 'Alice',
  theme: 'dark',
  must_change_password: false,
  roles: [{ id: 2, name: 'user', display_name: '普通用户' }],
  permissions: ['file:read', 'file:write'],
}

const authResult = { access_token: 'tok-1', user: profile }

describe('useUserStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    setAccessToken('')
    localStorage.clear()
  })

  it('stores access token in memory only and exposes permission helpers', async () => {
    authApi.login.mockResolvedValue(authResult)
    const store = useUserStore()

    await store.login({ username: 'alice', password: 'secret' })

    expect(store.isAuthenticated).toBe(true)
    expect(getAccessToken()).toBe('tok-1')
    expect(store.displayName).toBe('Alice')
    expect(store.hasPermission('file:read')).toBe(true)
    expect(store.hasAnyPermission(['user:manage', 'file:write'])).toBe(true)
    expect(store.hasPermission('user:manage')).toBe(false)
    expect(store.isAdmin).toBe(false)
    expect(store.homePath).toBe('/files')
    // access token 不落持久化存储
    expect(JSON.stringify(localStorage)).not.toContain('tok-1')
  })

  it('restores session via refresh during bootstrap and clears on failure', async () => {
    const store = useUserStore()
    authApi.refresh.mockResolvedValueOnce(authResult)

    await expect(store.bootstrap()).resolves.toBe(true)
    expect(store.isAuthenticated).toBe(true)
    expect(store.initialized).toBe(true)

    setActivePinia(createPinia())
    setAccessToken('')
    authApi.refresh.mockRejectedValueOnce(new Error('未登录'))
    const second = useUserStore()
    await expect(second.bootstrap()).resolves.toBe(false)
    expect(second.isAuthenticated).toBe(false)
    expect(getAccessToken()).toBe('')
  })

  it('forces password change route and clears it after changePassword', async () => {
    authApi.login.mockResolvedValue({
      ...authResult,
      user: { ...profile, must_change_password: true },
    })
    const store = useUserStore()
    await store.login({ username: 'alice', password: 'secret' })
    expect(store.mustChangePassword).toBe(true)
    expect(store.homePath).toBe('/settings/security')

    userApi.changePassword.mockResolvedValue({ changed: true })
    userApi.fetchMe.mockResolvedValue({ ...profile, must_change_password: false })
    await store.changePassword({ old_password: 'secret', new_password: 'new-secret' })
    expect(userApi.changePassword).toHaveBeenCalledWith({
      old_password: 'secret',
      new_password: 'new-secret',
    })
    expect(store.mustChangePassword).toBe(false)
  })

  it('clears local session on logout even if API call fails', async () => {
    authApi.login.mockResolvedValue(authResult)
    authApi.logout.mockRejectedValue(new Error('network'))
    const store = useUserStore()
    await store.login({ username: 'alice', password: 'secret' })

    await store.logout()

    expect(store.isAuthenticated).toBe(false)
    expect(store.profile).toBeNull()
    expect(getAccessToken()).toBe('')
  })
})
