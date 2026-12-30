import { http } from './http'

/**
 * 隐私空间门禁接口（docs/04 §3.10）。
 * 解锁令牌 X-Privacy-Token 由 api/privacyToken.js 统一保存与注入。
 */
export function listPrivacyFolders() {
  return http.get('/privacy/folders')
}

export function setPrivacyFolder(payload) {
  return http.post('/privacy/folders', payload)
}

export function unlockPrivacy(fileId, password) {
  return http.post('/privacy/unlock', { file_id: fileId, password })
}

export function lockPrivacy(fileId) {
  return http.post('/privacy/lock', { file_id: fileId })
}

export function changePrivacyPassword(fileId, newPassword) {
  return http.put(`/privacy/folders/${fileId}/password`, { new_password: newPassword })
}

export function removePrivacyFolder(fileId) {
  return http.delete(`/privacy/folders/${fileId}`)
}

export function getPrivacyStatus(fileId) {
  return http.get('/privacy/status', { params: { file_id: fileId } })
}

export function resetPrivacyPassword(fileId, newPassword) {
  return http.post(`/privacy/folders/${fileId}/reset`, { new_password: newPassword })
}
