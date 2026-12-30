import { beforeEach, describe, expect, it } from 'vitest'
import {
  clearPrivacySession,
  getActivePrivacyToken,
  getPrivacySession,
  renewPrivacySession,
  resetPrivacySession,
  setPrivacySession,
} from './privacyToken'

const futureIso = (minutes = 15) => new Date(Date.now() + minutes * 60 * 1000).toISOString()
const tokenWithExp = (expSeconds) => `1:22:3:${Math.floor(Date.now() / 1000)}:${expSeconds}.sig`

describe('api/privacyToken', () => {
  beforeEach(() => {
    resetPrivacySession()
    sessionStorage.clear()
  })

  it('保存解锁会话并按 folderId 读取', () => {
    const payload = {
      unlock_token: '1:22:3:1000:2000000000.sig',
      file_id: 22,
      folder_id: 22,
      expires_at: futureIso(),
      auto_lock_minutes: 30,
    }
    setPrivacySession(payload)
    expect(getActivePrivacyToken()).toBe(payload.unlock_token)
    expect(getPrivacySession(22)?.folderId).toBe(22)
    expect(getPrivacySession(99)).toBeNull()
    const stored = JSON.parse(sessionStorage.getItem('panlite-privacy-token'))
    expect(stored.token).toBe(payload.unlock_token)
    expect(stored.autoLockMinutes).toBe(30)
  })

  it('过期的会话视为无效并清理', () => {
    setPrivacySession({
      unlock_token: 'expired',
      file_id: 5,
      expires_at: new Date(Date.now() - 1000).toISOString(),
    })
    expect(getPrivacySession()).toBeNull()
    expect(getActivePrivacyToken()).toBe('')
    expect(sessionStorage.getItem('panlite-privacy-token')).toBeNull()
  })

  it('响应对应的滑动续期会更新令牌与到期时间', () => {
    setPrivacySession({
      unlock_token: 'old',
      file_id: 7,
      expires_at: futureIso(2),
    })
    const exp = Math.floor(Date.now() / 1000) + 1800
    const next = tokenWithExp(exp)
    renewPrivacySession(next)
    expect(getActivePrivacyToken()).toBe(next)
    expect(new Date(getPrivacySession().expiresAt).getTime()).toBe(exp * 1000)
  })

  it('按 folderId 清除或重置全部会话', () => {
    setPrivacySession({ unlock_token: 't1', file_id: 8, expires_at: futureIso() })
    clearPrivacySession(999)
    expect(getActivePrivacyToken()).toBe('t1')
    clearPrivacySession(8)
    expect(getActivePrivacyToken()).toBe('')

    setPrivacySession({ unlock_token: 't2', file_id: 9, expires_at: futureIso() })
    resetPrivacySession()
    expect(getPrivacySession()).toBeNull()
    expect(sessionStorage.getItem('panlite-privacy-token')).toBeNull()
  })
})
