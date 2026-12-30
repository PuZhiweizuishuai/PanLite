import { http } from './http'

/**
 * 个人中心接口（docs/04 §3.2）。
 */
export function fetchMe() {
  return http.get('/users/me')
}

export function updateMe(payload) {
  return http.put('/users/me', payload)
}

export function updatePreferences(payload) {
  return http.put('/users/me/preferences', payload)
}

export function changePassword(payload) {
  return http.put('/users/me/password', payload)
}

export function uploadAvatar(file) {
  const form = new FormData()
  form.append('file', file)
  return http.post('/users/me/avatar', form)
}

export function fetchQuota() {
  return http.get('/users/me/quota')
}

export function fetchSessions() {
  return http.get('/users/me/sessions')
}

/** 当前用户登录历史（时间 / IP / 位置 / UA / 结果），params: page, page_size, success, time_from, time_to */
export function fetchLoginHistory(params = {}) {
  return http.get('/users/me/login-history', { params })
}

export function deleteSession(id) {
  return http.delete(`/users/me/sessions/${id}`)
}

// ---------- 两步验证（TOTP） ----------
export function setup2FA() {
  return http.post('/users/me/2fa/setup')
}

export function enable2FA(code) {
  return http.post('/users/me/2fa/enable', { code })
}

export function disable2FA(password) {
  return http.post('/users/me/2fa/disable', { password })
}

// ---------- 邮箱二次验证（邮箱验证码登录） ----------
/** 向绑定邮箱发送开启确认码。 */
export function sendEmail2FACode() {
  return http.post('/users/me/2fa/email/send')
}

export function enableEmail2FA(code) {
  return http.post('/users/me/2fa/email/enable', { code })
}

export function disableEmail2FA(password) {
  return http.post('/users/me/2fa/email/disable', { password })
}
