import http from '@/api/http'

/**
 * 即时聊天接口封装（docs/04 §3.11）。
 * WebSocket 实时通道：先 POST /chat/ws-ticket 取一次性票据，再连接 /chat/ws?ticket=。
 */

export function listChatUsers(keyword = '') {
  return http.get('/chat/users', { params: keyword ? { keyword } : {} })
}

export function listConversations() {
  return http.get('/chat/conversations')
}

export function createConversation(payload) {
  return http.post('/chat/conversations', payload)
}

export function getConversation(id) {
  return http.get(`/chat/conversations/${id}`)
}

export function updateConversation(id, payload) {
  return http.put(`/chat/conversations/${id}`, payload)
}

/** 退出会话（群主调用即解散群聊）。 */
export function deleteConversation(id) {
  return http.delete(`/chat/conversations/${id}`)
}

export function listMessages(id, params = {}) {
  return http.get(`/chat/conversations/${id}/messages`, { params })
}

/** REST 发送消息（WS 不可用时的降级通道，与 WS message.send 等价）。 */
export function sendMessage(id, payload) {
  return http.post(`/chat/conversations/${id}/messages`, payload)
}

export function markRead(id, messageId = 0) {
  return http.post(`/chat/conversations/${id}/read`, { message_id: messageId })
}

export function createWsTicket() {
  return http.post('/chat/ws-ticket')
}
