import axios from 'axios'
import { clearPrivacySession, getActivePrivacyToken, renewPrivacySession } from './privacyToken'

/**
 * 统一 axios 实例（docs/04 §1）。
 * 后端统一响应：{ code, message, data, request_id }，code === 0 为成功。
 * 拦截器：
 * - 请求：从内存注入 Authorization: Bearer <access>（access token 不落 localStorage，见 docs/07 §2.2）。
 * - 响应：成功时直接返回 data；失败时抛出带 code / status / requestId 的 Error。
 * - 401：单飞调用 /auth/refresh（httpOnly Cookie），成功则重放原请求；失败则清空内存 token 并通知上层。
 */

let accessToken = ''
let refreshPromise = null
let authExpiredHandler = null

export function setAccessToken(token) {
  accessToken = typeof token === 'string' ? token : ''
}

export function getAccessToken() {
  return accessToken
}

export function setAuthExpiredHandler(handler) {
  authExpiredHandler = typeof handler === 'function' ? handler : null
}

export const http = axios.create({
  baseURL: '/api/v1',
  timeout: 15000,
  withCredentials: true,
})

http.interceptors.request.use((config) => {
  config.headers = config.headers ?? {}
  if (accessToken && !config.skipAuth) {
    config.headers.Authorization = `Bearer ${accessToken}`
  }
  // 隐私空间解锁令牌：仅对登录后的接口附带，公开分享等 skipAuth 请求不带
  if (!config.skipAuth && !config.headers['X-Privacy-Token']) {
    const privacyToken = getActivePrivacyToken()
    if (privacyToken) config.headers['X-Privacy-Token'] = privacyToken
  }
  return config
})

function isAuthEndpoint(url = '') {
  return (
    url.includes('/auth/login') || url.includes('/auth/register') || url.includes('/auth/refresh')
  )
}

/**
 * 单飞刷新：并发请求共享同一个 refresh Promise，避免 refresh token 轮换竞争。
 * @returns {Promise<object>} 刷新接口返回的 AuthResult
 */
export function refreshAccessToken() {
  if (!refreshPromise) {
    refreshPromise = axios
      .post('/api/v1/auth/refresh', {}, { withCredentials: true, timeout: 15000 })
      .then((response) => {
        const body = response.data
        if (!body || body.code !== 0) {
          const error = new Error(body?.message || '登录已失效，请重新登录')
          error.code = body?.code ?? -1
          throw error
        }
        setAccessToken(body.data.access_token)
        return body.data
      })
      .finally(() => {
        refreshPromise = null
      })
  }
  return refreshPromise
}

http.interceptors.response.use(
  (response) => {
    // 隐私空间滑动续期：后端在临近过期时返回新的 X-Privacy-Token 响应头
    const renewedPrivacy = response.headers?.['x-privacy-token']
    if (renewedPrivacy) {
      renewPrivacySession(renewedPrivacy)
    }
    const body = response.data
    if (body && typeof body === 'object' && typeof body.code === 'number') {
      if (body.code === 0) {
        return body.data
      }
      const error = new Error(body.message || '请求失败')
      error.code = body.code
      error.requestId = body.request_id
      return Promise.reject(error)
    }
    return body
  },
  async (error) => {
    const original = error.config
    const body = error.response?.data
    const status = error.response?.status

    if (
      status === 401 &&
      original &&
      !original._retry &&
      !original.skipAuthRefresh &&
      !isAuthEndpoint(original.url) &&
      accessToken
    ) {
      original._retry = true
      try {
        const result = await refreshAccessToken()
        original.headers = original.headers ?? {}
        original.headers.Authorization = `Bearer ${result.access_token}`
        return http(original)
      } catch {
        setAccessToken('')
        authExpiredHandler?.()
      }
    }

    const normalized = new Error(body?.message || error.message || '网络异常，请稍后重试')
    normalized.code = body?.code ?? -1
    normalized.status = status
    normalized.requestId = body?.request_id
    // 隐私解锁令牌过期 / 版本失效（70004）：清理本地令牌，由页面引导重新解锁
    if (normalized.code === 70004) {
      const headerToken =
        original?.headers?.['X-Privacy-Token'] || original?.headers?.['x-privacy-token']
      clearPrivacySession(headerToken ? undefined : undefined)
    }
    return Promise.reject(normalized)
  },
)

export default http
