import http from './http'

/**
 * 传输列表接口（docs/04 §3.14）：挂载空间导入 / 导出后台任务的进度查询与生命周期管理。
 * 后端统一响应 { code, message, data }，http 拦截器成功时直接返回 data。
 */

/** 传输任务列表（最新在前）+ 各类型进行中数量。type 可选 import / export。 */
export function listTransfers(params = {}) {
  return http.get('/transfers', { params })
}

/** 单个传输任务（含实时进度与完成结果）。 */
export function getTransfer(id) {
  return http.get(`/transfers/${id}`)
}

/** 取消排队中 / 运行中的传输任务。 */
export function cancelTransfer(id) {
  return http.post(`/transfers/${id}/cancel`)
}

/** 重试失败 / 已取消的传输任务（清空进度重新入队）。 */
export function retryTransfer(id) {
  return http.post(`/transfers/${id}/retry`)
}

/** 移除已结束的任务记录。 */
export function removeTransfer(id) {
  return http.delete(`/transfers/${id}`)
}

/** 清理全部已结束任务记录（type 可选，按类型清理）。 */
export function clearTransfers(type) {
  return http.delete('/transfers', { params: type ? { type } : {} })
}

// ---------- 离线下载（docs/04 §3.16） ----------

/** 查询离线下载功能可用状态（是否开启、下载器是否已配置、支持的来源类型）。 */
export function getOfflineAvailability() {
  return http.get('/offline/availability')
}

/**
 * 创建磁力链 / HTTP 离线下载任务（JSON）。
 * payload: { source_type: 'magnet' | 'http', source, parent_id, conflict }
 */
export function createOfflineTask(payload) {
  return http.post('/offline/tasks', payload)
}

/**
 * 创建种子文件离线下载任务（multipart/form-data）。
 * formData: source_type=torrent、torrent=<File>、parent_id、conflict
 */
export function uploadOfflineTorrent(formData) {
  return http.post('/offline/tasks', formData, { timeout: 60000 })
}
