import { http } from './http'

/**
 * 认证接口（docs/04 §3.1）。
 * refresh 依赖 httpOnly Cookie，access token 由调用方保存在内存（Pinia）。
 */
export function register(payload) {
  return http.post('/auth/register', payload, { skipAuthRefresh: true })
}

export function login(payload) {
  return http.post('/auth/login', payload, { skipAuthRefresh: true })
}

export function refresh() {
  return http.post('/auth/refresh', {}, { skipAuth: true, skipAuthRefresh: true })
}

export function logout() {
  return http.post('/auth/logout', {})
}

// ---------- 邮箱验证码（管理员开启邮箱服务后可用） ----------
/** 忘记密码：向账号绑定邮箱发送重置密码验证码。 */
export function sendPasswordResetCode(identifier) {
  return http.post('/auth/password/forgot', { identifier }, { skipAuthRefresh: true })
}

/** 忘记密码：校验邮箱验证码并重置密码。 */
export function resetPassword(payload) {
  return http.post('/auth/password/reset', payload, { skipAuthRefresh: true })
}

/** 登录二次验证：校验账号密码后向绑定邮箱发送登录验证码。 */
export function sendLoginEmailCode(payload) {
  return http.post('/auth/2fa/email/send', payload, { skipAuthRefresh: true })
}
