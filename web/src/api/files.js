import http, { getAccessToken } from '@/api/http'
import { clearPrivacySession, getActivePrivacyToken, renewPrivacySession } from '@/api/privacyToken'

/**
 * 文件 / 文件夹 / 回收站 / 上传 / 预览接口封装（docs/04 §3.3、§3.4、§3.6）。
 */

function cleanParams(params = {}) {
  const out = {}
  Object.entries(params).forEach(([key, value]) => {
    if (value !== undefined && value !== null && value !== '') out[key] = value
  })
  return out
}

// ---------- 文件与文件夹 ----------

export function listFiles(params = {}) {
  return http.get('/files', { params: cleanParams(params) })
}

export function listTree(parentId = 0) {
  return http.get('/files/tree', { params: cleanParams({ parent_id: parentId }) })
}

export function getFile(id) {
  return http.get(`/files/${id}`)
}

export function createFolder(parentId, name) {
  return http.post('/files/folder', { parent_id: parentId, name })
}

export function updateFile(id, payload) {
  return http.patch(`/files/${id}`, payload)
}

export function moveFiles(ids, targetParentId) {
  return http.post('/files/move', { ids, target_parent_id: targetParentId })
}

export function copyFiles(ids, targetParentId) {
  return http.post('/files/copy', { ids, target_parent_id: targetParentId })
}

export function deleteFiles(ids) {
  return http.delete('/files', { data: { ids } })
}

export function recentFiles(params = {}) {
  return http.get('/files/recent', { params: cleanParams(params) })
}

export function starredFiles(params = {}) {
  return http.get('/files/starred', { params: cleanParams(params) })
}

export function searchFiles(params = {}) {
  return http.get('/files/search', { params: cleanParams(params) })
}

export function getPreviewUrl(id) {
  return http.get(`/files/${id}/preview-url`)
}

/** 批量获取有缩略图文件的签名缩略图地址（返回 { items: [{ file_id, url, expires_at }] }）。 */
export function getThumbnailUrls(ids = []) {
  const list = (ids || []).filter((id) => id).join(',')
  return http.get('/files/thumbnails', { params: list ? { ids: list } : {} })
}

export function getFileContent(id) {
  return http.get(`/files/${id}/content`)
}

/** 在线编辑保存文本 / 代码 / Markdown 文件内容（≤2MB），返回更新后的文件元数据。 */
export function updateFileContent(id, content) {
  return http.put(`/files/${id}/content`, { content })
}

export function setFileTags(id, tagIds) {
  return http.post(`/files/${id}/tags`, { tag_ids: tagIds })
}

// ---------- 压缩包在线预览与解压 ----------

/** 列出压缩包内指定目录（path 为空表示根目录）的子项与整包统计。 */
export function getArchiveList(id, path = '') {
  return http.get(`/files/${id}/archive`, { params: cleanParams({ path }) })
}

/** 读取压缩包内文本 / 代码 / Markdown 文件原文（≤2MB）。 */
export function getArchiveContent(id, path) {
  return http.get(`/files/${id}/archive/content`, { params: { path } })
}

/** 读取压缩包内单个文件字节流（带鉴权与隐私令牌）；inline=true 用于图片 / 音视频 / PDF 在线查看。 */
export async function fetchArchiveEntryBlob(id, path, { inline = false } = {}) {
  const query = new URLSearchParams({ path })
  if (inline) query.set('inline', '1')
  const res = await authFetch(`/api/v1/files/${id}/archive/entry?${query.toString()}`)
  if (!res.ok) throw await readFetchError(res, `读取压缩包内文件失败（HTTP ${res.status}）`)
  return res.blob()
}

/** 下载压缩包内单个条目（提取该文件到本地）。 */
export async function downloadArchiveEntry(id, entry) {
  const blob = await fetchArchiveEntryBlob(id, entry.path)
  triggerBlobDownload(blob, entry.name)
}

/** 在线解压压缩包：在目标父目录下新建文件夹（留空名称默认与压缩包同名），返回解压结果与新建文件夹。 */
export function extractArchive(id, payload) {
  return http.post(`/files/${id}/extract`, payload)
}

// ---------- 回收站 ----------

export function listTrash(params = {}) {
  return http.get('/trash', { params: cleanParams(params) })
}

export function restoreTrash(ids) {
  return http.post('/trash/restore', { ids })
}

export function purgeTrash(ids = []) {
  return http.delete('/trash', { data: { ids } })
}

// ---------- 上传（秒传 / 分片 / 断点 / 幂等完成） ----------

export function instantUpload(payload) {
  return http.post('/uploads/instant', payload)
}

export function initUpload(payload) {
  return http.post('/uploads/init', payload)
}

export function getUploadSession(sessionId) {
  return http.get(`/uploads/${sessionId}`)
}

export function uploadPart(sessionId, index, blob, options = {}) {
  return http.put(`/uploads/${sessionId}/parts/${index}`, blob, {
    headers: { 'Content-Type': 'application/octet-stream' },
    transformRequest: [(data) => data],
    timeout: options.timeout ?? 0,
  })
}

export function completeUpload(sessionId, conflict = 'rename') {
  return http.post(`/uploads/${sessionId}/complete`, { conflict })
}

export function cancelUpload(sessionId) {
  return http.delete(`/uploads/${sessionId}`)
}

// ---------- 带鉴权的二进制下载（download / ZIP） ----------

function filenameFromHeaders(headers, fallback) {
  const cd = headers?.get?.('content-disposition') || ''
  const star = /filename\*=UTF-8''([^;]+)/i.exec(cd)
  if (star?.[1]) {
    try {
      return decodeURIComponent(star[1])
    } catch {
      // ignore
    }
  }
  const plain = /filename="?([^";]+)"?/i.exec(cd)
  return plain?.[1] || fallback
}

function triggerBlobDownload(blob, name) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name || 'download'
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1500)
}

/**
 * 带鉴权的二进制请求：与 axios 拦截器保持一致，同时注入 Bearer 与隐私空间解锁令牌
 * （X-Privacy-Token），并在响应头带有滑动续期令牌时更新本地隐私会话。
 */
async function authFetch(url, options = {}) {
  const headers = new Headers(options.headers || {})
  const token = getAccessToken()
  if (token && !headers.has('Authorization')) headers.set('Authorization', `Bearer ${token}`)
  if (!headers.has('X-Privacy-Token')) {
    const privacyToken = getActivePrivacyToken()
    if (privacyToken) headers.set('X-Privacy-Token', privacyToken)
  }
  const res = await fetch(url, { ...options, headers })
  const renewedPrivacy = res.headers?.get?.('x-privacy-token')
  if (renewedPrivacy) renewPrivacySession(renewedPrivacy)
  return res
}

/** 从失败响应中提取后端业务错误信息（统一响应结构 { code, message }）。 */
async function readFetchError(res, fallback) {
  let message = fallback
  let code = -1
  try {
    const body = await res.clone().json()
    if (body?.message) message = body.message
    if (typeof body?.code === 'number') code = body.code
  } catch {
    // 非 JSON 响应保留默认提示
  }
  if (code === 70004) clearPrivacySession()
  const err = new Error(message)
  err.code = code
  err.status = res.status
  return err
}

/** 下载单个文件（带 Bearer 与隐私解锁令牌，响应为 attachment）。 */
export async function downloadFile(file) {
  const res = await authFetch(`/api/v1/files/${file.id}/download`)
  if (!res.ok) throw await readFetchError(res, `下载失败（HTTP ${res.status}）`)
  const blob = await res.blob()
  triggerBlobDownload(blob, filenameFromHeaders(res.headers, file.name))
}

/**
 * 批量打包下载：先用同步流式 ZIP；后端判定需异步（>512MB / >2000 项 / async）时返回任务，
 * 随后轮询 GET /files/zip/:task_id 直到归档可下载或失败。
 */
export async function downloadZip(ids, { onProgress } = {}) {
  const res = await authFetch('/api/v1/files/zip', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids }),
  })
  if (!res.ok) throw await readFetchError(res, `打包失败（HTTP ${res.status}）`)
  const ct = res.headers.get('content-type') || ''
  if (ct.includes('application/json')) {
    const env = await res.json()
    if (env.code !== 0 || !env.data?.task_id) {
      throw new Error(env.message || '创建打包任务失败')
    }
    const taskId = env.data.task_id
    for (let attempt = 0; attempt < 120; attempt += 1) {
      onProgress?.('正在服务端打包，请稍候…')
      await new Promise((resolve) => setTimeout(resolve, attempt < 3 ? 800 : 2000))
      const check = await authFetch(`/api/v1/files/zip/${taskId}`)
      if (check.status === 409) continue
      if (!check.ok) throw await readFetchError(check, `打包任务失败（HTTP ${check.status}）`)
      const blob = await check.blob()
      triggerBlobDownload(blob, filenameFromHeaders(check.headers, 'panlite-files.zip'))
      return
    }
    throw new Error('打包任务超时，请稍后重试')
  }
  const blob = await res.blob()
  triggerBlobDownload(blob, filenameFromHeaders(res.headers, 'panlite-files.zip'))
}

export { triggerBlobDownload }
