import { http } from './http'

/**
 * 个人 WebDAV 管理接口（docs/04 §3.12）。
 * 所有设备凭据的明文密码仅在创建设备时返回一次，服务端只保存哈希。
 */
export function fetchWebDAV() {
  return http.get('/users/me/webdav')
}

export function updateWebDAVEnabled(enabled) {
  return http.put('/users/me/webdav', { enabled: Boolean(enabled) })
}

export function createWebDAVDevice({ name }) {
  return http.post('/users/me/webdav/devices', { name })
}

export function renameWebDAVDevice(id, name) {
  return http.patch(`/users/me/webdav/devices/${id}`, { name })
}

export function revokeWebDAVDevice(id) {
  return http.delete(`/users/me/webdav/devices/${id}`)
}