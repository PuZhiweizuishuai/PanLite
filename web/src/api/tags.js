import http from '@/api/http'

/** 标签接口（docs/04 §3.5）。 */

export function listTags() {
  return http.get('/tags')
}

export function createTag(payload) {
  return http.post('/tags', payload)
}

export function updateTag(id, payload) {
  return http.patch(`/tags/${id}`, payload)
}

export function deleteTag(id) {
  return http.delete(`/tags/${id}`)
}
