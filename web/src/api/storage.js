import http, { getAccessToken } from './http'
import { triggerBlobDownload } from './files'

/**
 * 存储策略接口（docs/04 §3.11，多存储）。
 * - 管理员：全局策略（local / s3 / openlist）CRUD、测试连接、设为默认。
 * - 用户：查看可见策略、维护个人 S3 / OpenList 存储、测试连接、设置默认存储。
 * - 挂载空间：直接浏览 / 预览 / 下载个人存储中的远端既有文件，并支持独立上传到当前目录（不进入「全部文件」）。
 */

// ---------- 管理员全局存储 ----------
export function listAdminStorages() {
  return http.get('/admin/storages')
}

export function createAdminStorage(payload) {
  return http.post('/admin/storages', payload)
}

export function updateAdminStorage(id, payload) {
  return http.put(`/admin/storages/${id}`, payload)
}

export function deleteAdminStorage(id) {
  return http.delete(`/admin/storages/${id}`)
}

export function testAdminStorage(id) {
  return http.post(`/admin/storages/${id}/test`)
}

export function setAdminDefaultStorage(id) {
  return http.post(`/admin/storages/${id}/default`)
}

// ---------- 用户个人存储 ----------
export function listStorages() {
  return http.get('/storages')
}

export function createStorage(payload) {
  return http.post('/storages', payload)
}

export function updateStorage(id, payload) {
  return http.put(`/storages/${id}`, payload)
}

export function deleteStorage(id) {
  return http.delete(`/storages/${id}`)
}

export function testStorage(id) {
  return http.post(`/storages/${id}/test`)
}

export function setDefaultStorage(policyId) {
  return http.post('/storages/default', { policy_id: policyId })
}

// ---------- 用户挂载空间（个人 S3 / OpenList 远端内容直览与独立上传） ----------

function cleanMountParams(params = {}) {
  const out = {}
  Object.entries(params).forEach(([key, value]) => {
    if (value !== undefined && value !== null && value !== '') out[key] = value
  })
  return out
}

export function listMountFiles(id, params = {}) {
  return http.get(`/storages/${id}/files`, { params: cleanMountParams(params) })
}

export function getMountPreviewUrl(id, path) {
  return http.get(`/storages/${id}/preview-url`, { params: { path } })
}

export function getMountContent(id, path) {
  return http.get(`/storages/${id}/content`, { params: { path } })
}

/** 在线编辑保存挂载空间文本 / 代码 / Markdown 文件内容（≤2MB），覆盖目标文件。 */
export function saveMountContent(id, path, content) {
  return http.put(`/storages/${id}/content`, { content }, { params: { path } })
}

/**
 * 上传文件到个人挂载空间指定目录（multipart，字段 file）。
 * 严格保持 File 的原始文件名与目标目录路径，由后端拒绝同名冲突，不做自动重命名 / 覆盖。
 */
export function uploadMountFile(id, dirPath, file, onProgress) {
  const form = new FormData()
  form.append('file', file, file.name)
  return http.post(`/storages/${id}/files`, form, {
    params: cleanMountParams({ path: dirPath }),
    timeout: 0,
    onUploadProgress: (event) => {
      if (typeof onProgress !== 'function' || !event?.total) return
      onProgress(Math.min(100, Math.round((event.loaded * 100) / event.total)))
    },
  })
}

/** 带 Bearer 代理下载挂载空间文件（响应强制 attachment，无法用普通 <a> 直链）。 */
export async function downloadMountFile(id, path, fallbackName = 'download') {
  const headers = new Headers()
  const token = getAccessToken()
  if (token) headers.set('Authorization', `Bearer ${token}`)
  const query = `path=${encodeURIComponent(path || '')}`
  const res = await fetch(`/api/v1/storages/${id}/download?${query}`, { headers })
  if (!res.ok) {
    let message = `下载失败（HTTP ${res.status}）`
    try {
      const body = await res.json()
      if (body?.message) message = body.message
    } catch {
      // ignore
    }
    throw new Error(message)
  }
  const blob = await res.blob()
  triggerBlobDownload(blob, fallbackName)
}

/**
 * 将挂载空间中的远端文件或文件夹「保存到我的文件」（支持 WebDAV / S3 / OpenList 挂载）。
 * 后台异步传输（docs/04 §3.14）：入队后立即返回传输任务记录（status=pending），
 * 服务端后台下载并保存到「全部文件」，进度在右上角「传输列表」轮询查看，无需停留在页面等待。
 * 路径非法 / 远端不存在等错误仍在入队时同步返回；文件夹递归导入保留目录结构。
 * payload: { path: 远程文件或文件夹相对路径, parent_id?: 目标文件夹 ID（0=根目录）, conflict?: rename|overwrite|skip }
 */
export function importMountFile(id, payload) {
  return http.post(`/storages/${id}/import`, payload, { timeout: 30000 })
}

/**
 * 将「全部文件」中的文件上传到挂载空间指定目录（保持原文件名，不覆盖同名文件）。
 * 后台异步传输（docs/04 §3.14）：入队后立即返回传输任务记录，进度在「传输列表」上传任务分栏查看。
 * payload: { file_id: 文件 ID, path?: 目标目录相对路径（空串=挂载根目录） }
 */
export function exportMountFile(id, payload) {
  return http.post(`/storages/${id}/export`, payload, { timeout: 30000 })
}
