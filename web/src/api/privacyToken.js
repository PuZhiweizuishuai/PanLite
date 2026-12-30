/**
 * 隐私空间解锁令牌的浏览器侧会话管理。
 * - 令牌按标签页保存在 sessionStorage（key: panlite-privacy-token），关闭标签页即清除。
 * - 每个标签页同一时间仅激活一个隐私空间的解锁令牌（切换解锁其它隐私空间会替换）。
 * - 自动上锁：前端按 expires_at 到期清理；后端在有效期内响应头 X-Privacy-Token 滑动续期。
 */

const STORAGE_KEY = 'panlite-privacy-token'

function readSession() {
  if (typeof sessionStorage === 'undefined') return null
  try {
    const raw = sessionStorage.getItem(STORAGE_KEY)
    if (!raw) return null
    const data = JSON.parse(raw)
    if (!data?.token || !data?.folderId || !data?.expiresAt) return null
    if (new Date(data.expiresAt).getTime() <= Date.now()) {
      sessionStorage.removeItem(STORAGE_KEY)
      return null
    }
    return data
  } catch {
    return null
  }
}

let current = readSession()
const listeners = new Set()

function notify() {
  listeners.forEach((fn) => {
    try {
      fn(current)
    } catch {
      // ignore listener errors
    }
  })
}

function persist(next) {
  current = next
  if (typeof sessionStorage !== 'undefined') {
    try {
      if (next) sessionStorage.setItem(STORAGE_KEY, JSON.stringify(next))
      else sessionStorage.removeItem(STORAGE_KEY)
    } catch {
      // sessionStorage 不可用时仅保留内存态
    }
  }
  notify()
}

/** 订阅令牌变化（Pinia store 用于保持响应式状态）。 */
export function subscribePrivacyToken(fn) {
  listeners.add(fn)
  return () => listeners.delete(fn)
}

/** 读取当前有效令牌（可选指定 folderId）。 */
export function getPrivacySession(folderId) {
  if (!current) return null
  if (new Date(current.expiresAt).getTime() <= Date.now()) {
    persist(null)
    return null
  }
  if (folderId && Number(current.folderId) !== Number(folderId)) return null
  return current
}

export function getActivePrivacyToken() {
  return getPrivacySession()?.token || ''
}

/** 解锁成功 / 改密成功：保存新会话（覆盖当前标签页活动令牌）。 */
export function setPrivacySession(payload, autoLockMinutes = 15) {
  if (!payload?.unlock_token || !payload?.file_id) return null
  const next = {
    token: payload.unlock_token,
    folderId: Number(payload.folder_id || payload.file_id),
    fileId: Number(payload.file_id),
    expiresAt: payload.expires_at || new Date(Date.now() + 15 * 60 * 1000).toISOString(),
    maxExpiresAt: payload.max_expires_at || '',
    autoLockMinutes: Number(payload.auto_lock_minutes || autoLockMinutes || 15),
  }
  persist(next)
  return next
}

/** 解析 JWT-like 令牌中的过期 Unix 秒（格式 uid:folder:ver:iat:exp.sig）。 */
function parseTokenExpiry(token) {
  try {
    const payload = String(token || '').split('.')[0]
    const parts = payload.split(':')
    const exp = Number(parts[4])
    if (Number.isFinite(exp) && exp > 0) return new Date(exp * 1000).toISOString()
  } catch {
    // ignore
  }
  return ''
}

/** 后端响应头 X-Privacy-Token 滑动续期：更新当前令牌与到期时间。 */
export function renewPrivacySession(newToken) {
  if (!newToken || !current) return
  const expiresAt = parseTokenExpiry(newToken) || current.expiresAt
  persist({ ...current, token: newToken, expiresAt })
}

/** 手动上锁 / 解除隐私 / 过期清理当前令牌。 */
export function clearPrivacySession(folderId) {
  if (!current) return
  if (folderId && Number(current.folderId) !== Number(folderId)) return
  persist(null)
}

/** 退出登录时清空。 */
export function resetPrivacySession() {
  persist(null)
}
