import http from '@/api/http'

/**
 * 便签接口封装（docs/04 §3.8）。
 * 列表 / 回收站返回摘要（不含 content 全文），详情 GET /notes/:id 返回完整内容。
 */

export function listNotes(params = {}) {
  return http.get('/notes', { params })
}

export function createNote(payload = {}) {
  return http.post('/notes', payload)
}

export function getNote(id) {
  return http.get(`/notes/${id}`)
}

/** 更新便签（部分更新：自动保存仅传 content）。 */
export function updateNote(id, payload) {
  return http.put(`/notes/${id}`, payload)
}

export function deleteNote(id) {
  return http.delete(`/notes/${id}`)
}

export function batchDeleteNotes(ids) {
  return http.delete('/notes', { data: { ids } })
}

/** 置顶 / 取消置顶（不传 pinned 表示切换）。 */
export function pinNote(id, pinned) {
  return http.post(`/notes/${id}/pin`, pinned === undefined ? {} : { pinned })
}

export function setNoteTags(id, tagIds) {
  return http.post(`/notes/${id}/tags`, { tag_ids: tagIds })
}

export function listNoteTrash(params = {}) {
  return http.get('/notes/trash', { params })
}

export function restoreNotes(ids) {
  return http.post('/notes/trash/restore', { ids })
}

/** 彻底删除（ids 为空数组表示清空回收站）。 */
export function purgeNotes(ids = []) {
  return http.delete('/notes/trash', { data: { ids } })
}

/** 导出便签：返回 { format, filename, mime_type, content }。 */
export function exportNote(id, format = 'md') {
  return http.post(`/notes/${id}/export`, { format })
}

/** 上传便签附件（multipart，字段 file），返回 NoteAttachmentDTO。 */
export function uploadNoteAttachment(file, { onProgress } = {}) {
  const fd = new FormData()
  fd.append('file', file)
  return http.post('/notes/attachments', fd, {
    timeout: 120000,
    onUploadProgress: (e) => {
      if (onProgress && e.total) onProgress(Math.round((e.loaded / e.total) * 100))
    },
  })
}

/**
 * 查询便签中已引用的网盘文件 / 附件元数据（编辑区附件栏使用）。
 * 已删除、非文件或隐私空间内的引用会被后端静默跳过；返回 { items: NoteFileRefDTO[] }。
 */
export function listNoteFileRefs(ids = []) {
  const list = (ids || []).filter((id) => id).join(',')
  return http.get('/notes/file-refs', { params: list ? { ids: list } : {} })
}

/**
 * 为选中的网盘文件生成插入便签的 Markdown 片段：图片为 ![]()，其他文件为 []() 下载链接。
 * 返回 { items: NoteFileRefDTO[] }，顺序与传入 file_ids 一致。
 */
export function createNoteFileRefs(fileIds = []) {
  return http.post('/notes/file-refs', { file_ids: fileIds })
}
