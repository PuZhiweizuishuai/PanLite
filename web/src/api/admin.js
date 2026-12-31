import { http } from './http'

/**
 * 管理后台接口（docs/04 §3.10）。
 */

// ---------- 仪表盘 ----------
export function getDashboard() {
  return http.get('/admin/dashboard')
}

// ---------- 系统设置（修改后热生效） ----------
export function getAdminSettings() {
  return http.get('/admin/settings')
}

export function updateAdminSettings(payload) {
  return http.put('/admin/settings', payload)
}

/** 扫描系统内尚无缩略图的存量图片，批量提交后台异步生成任务。 */
export function refreshMissingThumbnails() {
  return http.post('/admin/settings/thumbnails/refresh', {})
}

/** 使用已保存的 SMTP 邮箱配置发送一封测试邮件。 */
export function sendTestMail(to) {
  return http.post('/admin/settings/mail/test', { to })
}

/** 测试已保存的离线下载器（aria2 / qBittorrent）连接，返回下载器类型与版本。 */
export function testOfflineDownloader() {
  return http.post('/admin/settings/offline/test')
}

// ---------- 邀请码管理（独立表，UUID 生成、一码一用） ----------
export function listInviteCodes(params = {}) {
  return http.get('/admin/invite-codes', { params })
}

export function generateInviteCodes(payload) {
  return http.post('/admin/invite-codes', payload)
}

export function deleteInviteCode(id) {
  return http.delete(`/admin/invite-codes/${id}`)
}

// ---------- 审计日志 / 登录日志 ----------
export function listAuditLogs(params = {}) {
  return http.get('/admin/audit-logs', { params })
}

export function listLoginLogs(params = {}) {
  return http.get('/admin/login-logs', { params })
}

/** 导出审计日志 CSV（最多 10000 行）。 */
export async function exportAuditLogs(params = {}) {
  const blob = await http.get('/admin/audit-logs/export', {
    params,
    responseType: 'blob',
    // 导出响应不是统一 JSON 信封，跳过信封解析
    transformResponse: [(data) => data],
  })
  return blob
}

// ---------- 任务中心 ----------
export function listTasks(params = {}) {
  return http.get('/admin/tasks', { params })
}

// ---------- 用户管理 ----------
export function listUsers(params = {}) {
  return http.get('/admin/users', { params })
}

export function getUser(id) {
  return http.get(`/admin/users/${id}`)
}

export function createUser(payload) {
  return http.post('/admin/users', payload)
}

export function updateUser(id, payload) {
  return http.put(`/admin/users/${id}`, payload)
}

export function setUserStatus(id, status) {
  return http.put(`/admin/users/${id}/status`, { status })
}

export function setUserRoles(id, roles) {
  return http.put(`/admin/users/${id}/roles`, { roles })
}

export function resetUserPassword(id) {
  return http.post(`/admin/users/${id}/reset-password`)
}

export function setUserQuota(id, payload) {
  return http.put(`/admin/users/${id}/quota`, payload)
}

export function deleteUser(id) {
  return http.delete(`/admin/users/${id}`)
}

// ---------- 角色管理 ----------
export function listRoles() {
  return http.get('/admin/roles')
}

export function createRole(payload) {
  return http.post('/admin/roles', payload)
}

export function updateRole(id, payload) {
  return http.put(`/admin/roles/${id}`, payload)
}

export function deleteRole(id) {
  return http.delete(`/admin/roles/${id}`)
}

export function setRolePermissions(id, permissions) {
  return http.put(`/admin/roles/${id}/permissions`, { permissions })
}

export function listPermissions() {
  return http.get('/admin/permissions')
}
