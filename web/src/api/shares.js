import http, { getAccessToken, refreshAccessToken } from '@/api/http'

/**
 * 分享接口封装（docs/04 §3.7）。
 * - 管理端（需登录）：/shares 创建 / 列表 / 更新 / 取消 / 日志 / 内部分享访问。
 * - 公开落地页（免登录）：/public/shares/:token 元信息 / 解锁 / 浏览 / 下载 / 预览 / 内容 / ZIP。
 * - 直链分享（免登录，对象存储风格）：/public/direct/:token 直接返回文件原始内容。
 * - 文本与 JSON 走统一 axios 实例；文件流（下载 / 预览 / ZIP）走 fetch 以处理 Blob 与 X-Share-Token 请求头。
 */

const API_BASE = '/api/v1'

/** 公开分享落地页链接（前端路由 /s/:token）。 */
export function shareLink(token) {
  if (typeof window === 'undefined') return `/s/${token}`
  return `${window.location.origin}/s/${token}`
}

/** 直链分享地址（对象存储风格，免登录直接返回文件原始内容）。 */
export function directLink(token) {
  const path = `/api/v1/public/direct/${encodeURIComponent(token)}`
  if (typeof window === 'undefined') return path
  return `${window.location.origin}${path}`
}

export function createShare(payload) {
  return http.post('/shares', payload)
}

export function listShares(params = {}) {
  return http.get('/shares', { params })
}

export function listReceivedShares() {
  return http.get('/shares/received')
}

/** 内部分享可选目标（用户 / 角色）。 */
export function listShareTargets() {
  return http.get('/shares/targets')
}

export function updateShare(id, payload) {
  return http.put(`/shares/${id}`, payload)
}

export function revokeShare(id) {
  return http.delete(`/shares/${id}`)
}

export function listShareLogs(id, params = {}) {
  return http.get(`/shares/${id}/logs`, { params })
}

/** 内部分享：浏览文件夹内容。 */
export function browseInternalShare(id, params = {}) {
  return http.get(`/shares/${id}/files`, { params })
}

/** 内部分享：读取文本 / Markdown 内容。 */
export function getInternalContent(id, fileId) {
  return http.get(`/shares/${id}/content/${fileId}`)
}

// ---------- 公开分享（免登录） ----------

const PUBLIC_AXIOS = { skipAuth: true, skipAuthRefresh: true }

export function getPublicShareMeta(token) {
  return http.get(`/public/shares/${encodeURIComponent(token)}`, PUBLIC_AXIOS)
}

export function unlockPublicShare(token, password) {
  return http.post(`/public/shares/${encodeURIComponent(token)}/unlock`, { password }, PUBLIC_AXIOS)
}

function shareHeaders(shareToken, extra = {}) {
  const headers = { ...extra }
  if (shareToken) headers['X-Share-Token'] = shareToken
  return headers
}

export function browsePublicShare(token, params = {}, shareToken = '') {
  return http.get(`/public/shares/${encodeURIComponent(token)}/files`, {
    ...PUBLIC_AXIOS,
    params,
    headers: shareHeaders(shareToken),
  })
}

export function getPublicContent(token, fileId, shareToken = '') {
  return http.get(`/public/shares/${encodeURIComponent(token)}/content/${fileId}`, {
    ...PUBLIC_AXIOS,
    headers: shareHeaders(shareToken),
  })
}

// ---------- 二进制流（fetch） ----------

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
  return plain?.[1] || fallback || 'download'
}

async function readError(res) {
  let body = null
  try {
    body = await res.json()
  } catch {
    // 非 JSON 响应
  }
  const err = new Error(body?.message || `请求失败（HTTP ${res.status}）`)
  err.code = body?.code ?? -1
  err.status = res.status
  return err
}

/**
 * 带认证 / 分享令牌的 fetch：401 时自动单飞刷新 access token 并重试一次。
 * @returns {Promise<Response>}
 */
async function shareFetch(
  path,
  { method = 'GET', headers = {}, body, auth = false, retried = false } = {},
) {
  const finalHeaders = new Headers(headers)
  if (auth) {
    const token = getAccessToken()
    if (token) finalHeaders.set('Authorization', `Bearer ${token}`)
  }
  const res = await fetch(`${API_BASE}${path}`, {
    method,
    headers: finalHeaders,
    body,
    credentials: auth ? 'include' : 'same-origin',
  })
  if (res.status === 401 && auth && !retried) {
    try {
      const next = await refreshAccessToken()
      finalHeaders.set('Authorization', `Bearer ${next.access_token}`)
      return fetch(`${API_BASE}${path}`, {
        method,
        headers: finalHeaders,
        body,
        credentials: 'include',
      })
    } catch {
      // 刷新失败则按普通错误处理
    }
  }
  if (!res.ok) throw await readError(res)
  return res
}

/** 公开分享：下载单文件 Blob。 */
export async function fetchPublicDownload(token, fileId, shareToken, fallbackName) {
  const res = await shareFetch(`/public/shares/${encodeURIComponent(token)}/download/${fileId}`, {
    headers: shareHeaders(shareToken),
  })
  return { blob: await res.blob(), filename: filenameFromHeaders(res.headers, fallbackName) }
}

/** 公开分享：预览 Blob（图片 / 音视频 / PDF）。 */
export async function fetchPublicPreview(token, fileId, shareToken) {
  const res = await shareFetch(`/public/shares/${encodeURIComponent(token)}/preview/${fileId}`, {
    headers: shareHeaders(shareToken),
  })
  return { blob: await res.blob(), contentType: res.headers.get('content-type') || '' }
}

/** 公开分享：打包下载（POST /zip）。 */
export async function fetchPublicZip(token, ids, shareToken) {
  const res = await shareFetch(`/public/shares/${encodeURIComponent(token)}/zip`, {
    method: 'POST',
    headers: shareHeaders(shareToken, { 'Content-Type': 'application/json' }),
    body: JSON.stringify({ ids }),
  })
  return { blob: await res.blob(), filename: filenameFromHeaders(res.headers, 'panlite-share.zip') }
}

/** 内部分享：下载单文件 Blob。 */
export async function fetchInternalDownload(shareId, fileId, fallbackName) {
  const res = await shareFetch(`/shares/${shareId}/download/${fileId}`, { auth: true })
  return { blob: await res.blob(), filename: filenameFromHeaders(res.headers, fallbackName) }
}

/** 内部分享：预览 Blob。 */
export async function fetchInternalPreview(shareId, fileId) {
  const res = await shareFetch(`/shares/${shareId}/preview/${fileId}`, { auth: true })
  return { blob: await res.blob(), contentType: res.headers.get('content-type') || '' }
}

/** 内部分享：打包下载。 */
export async function fetchInternalZip(shareId, ids) {
  const res = await shareFetch(`/shares/${shareId}/zip`, {
    method: 'POST',
    auth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ids }),
  })
  return { blob: await res.blob(), filename: filenameFromHeaders(res.headers, 'panlite-share.zip') }
}
