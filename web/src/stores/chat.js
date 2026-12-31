import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import * as chatApi from '@/api/chat'
import { useToastStore } from '@/stores/toast'
import { useUserStore } from '@/stores/user'
import {
  applyMessageContext,
  buildWsUrl,
  mergeMessages,
  newClientMsgId,
  nextReconnectDelay,
  sortConversations,
  totalUnread,
} from '@/utils/chat'

/**
 * 即时聊天状态与 WebSocket 管理（docs/12 §9.1）。
 * - 会话列表 / 消息按会话缓存；主动会话加载最新 30 条，顶部按需加载更早历史；
 * - WS 优先：先换一次性 ticket 再握手；断线指数退避重连（1s→30s），重连后拉取增量补齐；
 * - 乐观发送：先插入本地待确认消息（client_msg_id），收到 ack / message.new 后替换；
 * - WS 不可用时自动降级为 REST 发送。
 */
export const useChatStore = defineStore('chat', () => {
  const toast = useToastStore()
  const userStore = useUserStore()

  const conversations = ref([])
  const activeId = ref(null)
  const messagesByConv = ref({})
  const hasMoreByConv = ref({})
  // 上下文模式：通过搜索 / 筛选结果跳转到历史消息时，当前消息流之后还有更新的消息未加载（hasNewerByConv[convId] = true）
  const hasNewerByConv = ref({})
  const loadingConversations = ref(false)
  const loadingMessages = ref(false)
  const loadingOlder = ref(false)
  const loadingNewer = ref(false)
  const connected = ref(false)
  const connecting = ref(false)
  const conversationsError = ref('')
  const messagesError = ref('')
  // typingByConv: { [convId]: [{ user_id, name }] }
  const typingByConv = ref({})

  // 非响应式长连接状态（避免被 Vue 代理）
  let ws = null
  let manualClose = false
  let reconnectAttempt = 0
  let reconnectTimer = null
  let typingSentAt = 0
  let typingClearTimer = null
  const typingTimers = new Map()
  // clientMsgId -> ack 超时定时器（超时未确认标记失败，可重试）
  const ackTimers = new Map()

  const activeConversation = computed(
    () => conversations.value.find((conv) => conv.id === activeId.value) || null,
  )
  const activeMessages = computed(() => messagesByConv.value[activeId.value] || [])
  const activeHasMore = computed(() => Boolean(hasMoreByConv.value[activeId.value]))
  const activeHasNewer = computed(() => Boolean(hasNewerByConv.value[activeId.value]))
  const unreadTotal = computed(() => totalUnread(conversations.value))
  const activeTypingNames = computed(() => {
    const list = typingByConv.value[activeId.value] || []
    return list.map((item) => item.name).filter(Boolean)
  })

  function isMe(userId) {
    return Number(userId) === Number(userStore.user?.id)
  }

  function upsertConversation(conv) {
    if (!conv?.id) return
    const idx = conversations.value.findIndex((item) => item.id === conv.id)
    if (idx >= 0) conversations.value.splice(idx, 1, conv)
    else conversations.value.push(conv)
    conversations.value = sortConversations(conversations.value)
  }

  function removeConversationLocal(convId, { dissolved = false } = {}) {
    conversations.value = conversations.value.filter((item) => item.id !== convId)
    delete messagesByConv.value[convId]
    delete hasMoreByConv.value[convId]
    delete hasNewerByConv.value[convId]
    delete typingByConv.value[convId]
    if (activeId.value === convId) activeId.value = null
    if (dissolved) toast.info('群聊已解散')
  }

  /** 用消息更新会话摘要（最后一条消息 / 时间 / 可选未读 +1）。 */
  function applyMessageToConversation(convId, message, { incrementUnread = false } = {}) {
    const conv = conversations.value.find((item) => item.id === convId)
    if (!conv || !message) return
    if (Number(message.id) > Number(conv.last_message_id || 0)) {
      conv.last_message_id = message.id
      conv.last_message = message
      conv.last_message_at = message.created_at
      conv.updated_at = message.created_at
    }
    if (incrementUnread) conv.unread_count = Math.max(0, Number(conv.unread_count) || 0) + 1
    conversations.value = sortConversations(conversations.value)
  }

  async function loadConversations() {
    loadingConversations.value = true
    conversationsError.value = ''
    try {
      const res = await chatApi.listConversations()
      conversations.value = sortConversations(res?.items || [])
    } catch (err) {
      conversationsError.value = err?.message || '加载会话列表失败'
    } finally {
      loadingConversations.value = false
    }
  }

  async function loadLatest(convId, { silent = false } = {}) {
    if (!convId) return
    if (!silent) loadingMessages.value = true
    messagesError.value = ''
    try {
      const res = await chatApi.listMessages(convId, { limit: 30 })
      messagesByConv.value = {
        ...messagesByConv.value,
        [convId]: mergeMessages([], res?.items || []),
      }
      hasMoreByConv.value = { ...hasMoreByConv.value, [convId]: Boolean(res?.has_more) }
      hasNewerByConv.value = { ...hasNewerByConv.value, [convId]: false }
    } catch (err) {
      messagesError.value = err?.message || '加载消息失败'
      throw err
    } finally {
      if (!silent) loadingMessages.value = false
    }
  }

  /** 加载更早消息（上下文模式下同样可用，合并去重）。 */
  async function loadOlder(convId = activeId.value) {
    if (!convId || loadingOlder.value) return
    const current = messagesByConv.value[convId] || []
    const firstReal = current.find((msg) => Number(msg.id) > 0)
    if (!firstReal || !hasMoreByConv.value[convId]) return
    loadingOlder.value = true
    messagesError.value = ''
    try {
      const res = await chatApi.listMessages(convId, { before_id: firstReal.id, limit: 30 })
      messagesByConv.value = {
        ...messagesByConv.value,
        [convId]: mergeMessages(current, res?.items || []),
      }
      hasMoreByConv.value = { ...hasMoreByConv.value, [convId]: Boolean(res?.has_more) }
    } catch (err) {
      messagesError.value = err?.message || '加载更早消息失败'
    } finally {
      loadingOlder.value = false
    }
  }

  /** 上下文模式下继续向后加载更新的消息（直至最新）。 */
  async function loadNewer(convId = activeId.value) {
    if (!convId || loadingNewer.value || !hasNewerByConv.value[convId]) return
    const current = messagesByConv.value[convId] || []
    const lastReal = [...current].reverse().find((msg) => Number(msg.id) > 0)
    if (!lastReal) return
    loadingNewer.value = true
    messagesError.value = ''
    try {
      const res = await chatApi.listMessages(convId, { after_id: lastReal.id, limit: 30 })
      messagesByConv.value = {
        ...messagesByConv.value,
        [convId]: mergeMessages(current, res?.items || []),
      }
      hasNewerByConv.value = { ...hasNewerByConv.value, [convId]: Boolean(res?.has_more) }
    } catch (err) {
      messagesError.value = err?.message || '加载更新消息失败'
    } finally {
      loadingNewer.value = false
    }
  }

  /**
   * 跳转到指定消息并加载其上下文（搜索结果 / 筛选结果点击定位，对标 Nextcloud Talk 消息跳转）：
   * 调 GET /chat/conversations/:id/messages/:messageId/context，替换当前消息窗口并记录前后是否还有更多。
   * 返回 false 表示定位失败（错误提示已展示）。
   */
  async function jumpToMessage(convId, messageId) {
    if (!convId || !messageId) return false
    if (!conversations.value.some((item) => item.id === convId)) {
      await loadConversations()
    }
    if (!conversations.value.some((item) => item.id === convId)) {
      toast.error('会话不存在或你已不是会话成员')
      return false
    }
    activeId.value = convId
    ensureConnected()
    loadingMessages.value = true
    messagesError.value = ''
    try {
      const res = await chatApi.getMessageContext(convId, Number(messageId), { limit: 25 })
      const existing = messagesByConv.value[convId] || []
      messagesByConv.value = {
        ...messagesByConv.value,
        [convId]: applyMessageContext(existing, res?.items || []),
      }
      hasMoreByConv.value = { ...hasMoreByConv.value, [convId]: Boolean(res?.has_more_before) }
      hasNewerByConv.value = { ...hasNewerByConv.value, [convId]: Boolean(res?.has_more_after) }
      return true
    } catch (err) {
      messagesError.value = err?.message || '加载消息上下文失败'
      toast.error(err?.message || '定位消息失败，消息可能已被撤回')
      return false
    } finally {
      loadingMessages.value = false
    }
  }

  /** 从历史上下文返回最新消息并标记已读。 */
  async function backToLatest(convId = activeId.value) {
    if (!convId) return
    try {
      await loadLatest(convId)
    } catch {
      // 错误已记录在 messagesError
      return
    }
    await markActiveRead(convId)
  }

  /** 发送消息前确保处于最新消息视图（避免在历史上下文中发送造成定位错乱）。 */
  async function ensureAtLatest(convId = activeId.value) {
    if (convId && hasNewerByConv.value[convId]) {
      await backToLatest(convId)
    }
  }

  async function markActiveRead(convId = activeId.value) {
    if (!convId) return
    // 正在查看历史上下文（后面还有未加载的新消息）时不自动标记已读，避免把未看到的新消息标为已读
    if (hasNewerByConv.value[convId]) return
    const conv = conversations.value.find((item) => item.id === convId)
    if (!conv) return
    const lastId = Number(conv.last_message_id) || 0
    if (!lastId) return
    const alreadyRead = Number(conv.last_read_message_id) || 0
    if (Number(conv.unread_count) === 0 && lastId <= alreadyRead) return
    conv.unread_count = 0
    conv.last_read_message_id = Math.max(alreadyRead, lastId)
    try {
      await chatApi.markRead(convId, lastId)
    } catch {
      // 已读同步失败不阻塞界面，下次进入会话 / 重连会再次上报
    }
  }

  async function selectConversation(convId) {
    activeId.value = convId
    if (!convId) return
    ensureConnected()
    // 首次进入或此前停留在历史上下文（hasNewerByConv）时加载最新消息并回到最新视图
    if (!messagesByConv.value[convId] || hasNewerByConv.value[convId]) {
      try {
        await loadLatest(convId)
      } catch {
        // 错误已在 state 中展示
      }
    }
    await markActiveRead(convId)
  }

  function clearTypingFor(convId) {
    if (!convId) return
    const next = { ...typingByConv.value }
    delete next[convId]
    typingByConv.value = next
  }

  // ---------- WebSocket ----------

  function sendEnvelope(type, data) {
    if (!ws || ws.readyState !== 1) return false
    try {
      ws.send(JSON.stringify({ type, data }))
      return true
    } catch {
      return false
    }
  }

  function scheduleReconnect() {
    if (manualClose || reconnectTimer) return
    const delay = nextReconnectDelay(reconnectAttempt)
    reconnectAttempt += 1
    reconnectTimer = setTimeout(() => {
      reconnectTimer = null
      ensureConnected()
    }, delay)
  }

  async function ensureConnected() {
    if (manualClose || ws || connecting.value) return
    if (!userStore.user?.chat_enabled) return
    connecting.value = true
    try {
      const res = await chatApi.createWsTicket()
      const ticket = res?.ticket
      if (!ticket) throw new Error('未获取到聊天连接凭据')
      const url = buildWsUrl(ticket)
      const socket = new WebSocket(url)
      ws = socket
      socket.onopen = () => {
        if (ws !== socket) return
        connected.value = true
        connecting.value = false
        reconnectAttempt = 0
        catchUp()
      }
      socket.onmessage = (event) => {
        if (ws !== socket) return
        try {
          handleEvent(JSON.parse(event.data))
        } catch {
          // 忽略非法事件帧
        }
      }
      socket.onclose = () => {
        if (ws === socket) ws = null
        connected.value = false
        connecting.value = false
        scheduleReconnect()
      }
      socket.onerror = () => {
        // 由 onclose 统一处理重连
      }
    } catch (err) {
      connecting.value = false
      if (Number(err?.code) === 91001 || Number(err?.code) === 30002) {
        // 聊天被关闭（91001）/ 无 chat:read 权限（30002）：刷新资料让顶栏入口同步隐藏，不再重连
        manualClose = true
        userStore.fetchProfile().catch(() => {})
        return
      }
      scheduleReconnect()
    }
  }

  /** 页面重新可见 / 网络恢复时调用：连接缺失则立即重连（不等退避定时器）。 */
  function resume() {
    if (manualClose || connected.value || connecting.value) return
    if (reconnectTimer) {
      clearTimeout(reconnectTimer)
      reconnectTimer = null
    }
    ensureConnected()
  }

  /** 重连后：拉取会话列表 + 已加载会话的增量消息补齐。 */
  async function catchUp() {
    await loadConversations()
    const entries = Object.entries(messagesByConv.value)
    for (const [convKey, list] of entries) {
      const convId = Number(convKey)
      // 历史上下文视图不自动补齐最新消息（避免出现断档），返回最新时由 loadLatest 重新拉取
      if (hasNewerByConv.value[convId]) continue
      const lastReal = [...(list || [])].reverse().find((msg) => Number(msg.id) > 0)
      if (!lastReal) continue
      try {
        const res = await chatApi.listMessages(convId, { after_id: lastReal.id, limit: 100 })
        const items = res?.items || []
        if (items.length) {
          mergeIncoming(convId, items)
        }
      } catch {
        // 单个会话补齐失败不影响其它会话
      }
    }
    if (
      activeId.value &&
      typeof document !== 'undefined' &&
      document.visibilityState !== 'hidden'
    ) {
      markActiveRead(activeId.value)
    }
  }

  function setTypingState(convId, userId, name, typing) {
    const current = typingByConv.value[convId] || []
    const filtered = current.filter((item) => item.user_id !== userId)
    if (typing) filtered.push({ user_id: userId, name: name || '对方' })
    typingByConv.value = { ...typingByConv.value, [convId]: filtered }
    const timerKey = `${convId}:${userId}`
    const existing = typingTimers.get(timerKey)
    if (existing) clearTimeout(existing)
    if (typing) {
      typingTimers.set(
        timerKey,
        setTimeout(() => setTypingState(convId, userId, name, false), 4000),
      )
    } else {
      typingTimers.delete(timerKey)
    }
  }

  function memberName(conv, userId) {
    const member = conv?.members?.find((item) => Number(item.user_id) === Number(userId))
    return member?.display_name || member?.username || '对方'
  }

  function handleEvent(env) {
    if (!env || !env.type) return
    const data = env.data || {}
    switch (env.type) {
      case 'message.new': {
        const convId = data.conversation_id
        const message = data.message
        if (!convId || !message) return
        const inContextView = Boolean(hasNewerByConv.value[convId])
        if (messagesByConv.value[convId] && !inContextView) {
          mergeIncoming(convId, [message])
        }
        // 会话不在本地列表（如被拉入新群 / 单聊身份恢复）：拉取会话元数据补齐
        if (!conversations.value.some((item) => item.id === convId)) {
          chatApi
            .getConversation(convId)
            .then((conv) => upsertConversation(conv))
            .catch(() => {})
        }
        const isActiveVisible =
          convId === activeId.value &&
          !inContextView &&
          (typeof document === 'undefined' || document.visibilityState !== 'hidden')
        const fromMe = isMe(message.sender_id)
        applyMessageToConversation(convId, message, {
          incrementUnread: !fromMe && !isActiveVisible,
        })
        if (isActiveVisible && !fromMe) markActiveRead(convId)
        if (convId === activeId.value) setTypingState(convId, message.sender_id, '', false)
        break
      }
      case 'message.ack': {
        const message = data.message
        if (!message) return
        const convId = message.conversation_id
        if (messagesByConv.value[convId]) {
          mergeIncoming(convId, [message])
        }
        applyMessageToConversation(convId, message)
        break
      }
      case 'conversation.updated': {
        if (data.conversation) {
          upsertConversation(data.conversation)
        } else if (data.conversation_id && data.removed) {
          removeConversationLocal(data.conversation_id, { dissolved: Boolean(data.dissolved) })
        }
        break
      }
      case 'typing': {
        if (!data.conversation_id || isMe(data.user_id)) return
        const conv = conversations.value.find((item) => item.id === data.conversation_id)
        setTypingState(
          data.conversation_id,
          data.user_id,
          memberName(conv, data.user_id),
          Boolean(data.typing),
        )
        break
      }
      case 'read':
        // 他人已读回执：M8 仅用于多端同步，列表未读由服务端计数，无需本地修改
        break
      case 'error': {
        if (data.message) toast.error(data.message)
        if (data.client_msg_id) {
          // 发送被服务端拒绝：保留消息并标记失败，供用户修改后重试
          for (const convKey of Object.keys(messagesByConv.value)) {
            const convId = Number(convKey)
            if (findMessageByClientId(convId, data.client_msg_id)) {
              markFailed(convId, data.client_msg_id)
              break
            }
          }
        }
        break
      }
      case 'auth.expired': {
        ws?.close()
        ws = null
        connected.value = false
        connecting.value = false
        if (data.reason === 'server_shutdown' || data.reason === 'too_many_connections') {
          // 服务重启 / 多端连接数超限：可恢复场景，退避后自动重连
          if (data.reason === 'too_many_connections') {
            // 直接按 30s 封顶退避，避免多标签页互踢形成高频重连乒乓
            reconnectAttempt = Math.max(reconnectAttempt, 5)
          }
          scheduleReconnect()
          return
        }
        manualClose = true
        if (data.message) toast.info(data.message)
        userStore.fetchProfile().catch(() => {})
        break
      }
      default:
        break
    }
  }

  function disconnect() {
    manualClose = true
    if (reconnectTimer) {
      clearTimeout(reconnectTimer)
      reconnectTimer = null
    }
    if (typingClearTimer) {
      clearTimeout(typingClearTimer)
      typingClearTimer = null
    }
    for (const timer of typingTimers.values()) clearTimeout(timer)
    typingTimers.clear()
    if (ws) {
      const socket = ws
      ws = null
      try {
        socket.close(1000, 'leave')
      } catch {
        // 忽略关闭异常
      }
    }
    connected.value = false
    connecting.value = false
  }

  // ---------- 发送 ----------

  function buildOptimisticMessage(convId, payload, clientMsgId) {
    const me = userStore.user || {}
    const msg = {
      id: 0,
      conversation_id: convId,
      sender_id: me.id,
      sender_name: me.nickname || me.username || '',
      sender_avatar: me.avatar || '',
      type: payload.type || 'text',
      content: payload.content || '',
      client_msg_id: clientMsgId,
      created_at: new Date().toISOString(),
      _pending: true,
    }
    if (payload.reply_to_id) msg.reply_to_id = payload.reply_to_id
    if (msg.type === 'file') {
      const picked = payload.fileSnapshot
      msg.file = picked
        ? {
            id: payload.file_id,
            name: picked.name,
            size: picked.size,
            mime_type: picked.mime_type,
            kind: picked.kind,
            is_image: picked.is_image,
            available: true,
            url: '',
          }
        : null
    }
    return msg
  }

  // ---------- 发送确认 / 失败重试 ----------

  function clearAckTimer(clientMsgId) {
    const timer = ackTimers.get(clientMsgId)
    if (timer) {
      clearTimeout(timer)
      ackTimers.delete(clientMsgId)
    }
  }

  function findMessageByClientId(convId, clientMsgId) {
    return (messagesByConv.value[convId] || []).find((m) => m.client_msg_id === clientMsgId) || null
  }

  function patchMessage(convId, clientMsgId, patch) {
    const list = messagesByConv.value[convId]
    if (!list) return
    messagesByConv.value = {
      ...messagesByConv.value,
      [convId]: list.map((m) => (m.client_msg_id === clientMsgId ? { ...m, ...patch } : m)),
    }
  }

  /** 标记待确认消息为发送失败（保留内容供重试）；已落库确认的消息忽略。 */
  function markFailed(convId, clientMsgId) {
    clearAckTimer(clientMsgId)
    const msg = findMessageByClientId(convId, clientMsgId)
    if (!msg || Number(msg.id) > 0) return
    patchMessage(convId, clientMsgId, { _pending: false, _failed: true })
  }

  /** 发送后 armed：15s 内未收到 ack / message.new 视为失败（WS 半开连接兜底）。 */
  function armAckTimer(convId, clientMsgId) {
    clearAckTimer(clientMsgId)
    ackTimers.set(
      clientMsgId,
      setTimeout(() => {
        ackTimers.delete(clientMsgId)
        markFailed(convId, clientMsgId)
      }, 15000),
    )
  }

  function mergeIncoming(convId, items) {
    messagesByConv.value = {
      ...messagesByConv.value,
      [convId]: mergeMessages(messagesByConv.value[convId] || [], items),
    }
    for (const item of items) {
      if (item?.client_msg_id) clearAckTimer(item.client_msg_id)
    }
  }

  async function sendPayload(payload) {
    const convId = activeId.value
    if (!convId) return
    const clientMsgId = newClientMsgId()
    const optimistic = buildOptimisticMessage(convId, payload, clientMsgId)
    mergeIncoming(convId, [optimistic])

    const body = {
      type: payload.type || 'text',
      content: payload.content || '',
      client_msg_id: clientMsgId,
    }
    if (payload.file_id) body.file_id = payload.file_id
    if (payload.reply_to_id) body.reply_to_id = payload.reply_to_id

    // 优先走 WS；不可用时降级 REST
    if (sendEnvelope('message.send', { conversation_id: convId, ...body })) {
      armAckTimer(convId, clientMsgId)
      return
    }
    try {
      const saved = await chatApi.sendMessage(convId, body)
      mergeIncoming(convId, [saved])
      applyMessageToConversation(convId, saved)
    } catch (err) {
      markFailed(convId, clientMsgId)
      toast.error(err?.message || '消息发送失败')
      throw err
    }
  }

  /** 重试失败消息：复用原 client_msg_id（服务端幂等，ack 丢失场景不会重复落库）。 */
  async function retryMessage(convId, clientMsgId) {
    const msg = findMessageByClientId(convId, clientMsgId)
    if (!msg || !msg._failed) return
    patchMessage(convId, clientMsgId, { _pending: true, _failed: false })
    const body = {
      type: msg.type || 'text',
      content: msg.content || '',
      client_msg_id: clientMsgId,
    }
    if (msg.file?.id) body.file_id = msg.file.id
    if (msg.reply_to_id) body.reply_to_id = msg.reply_to_id
    if (sendEnvelope('message.send', { conversation_id: convId, ...body })) {
      armAckTimer(convId, clientMsgId)
      return
    }
    try {
      const saved = await chatApi.sendMessage(convId, body)
      mergeIncoming(convId, [saved])
      applyMessageToConversation(convId, saved)
    } catch (err) {
      markFailed(convId, clientMsgId)
      toast.error(err?.message || '消息发送失败')
    }
  }

  async function sendText(content, { replyToId = 0 } = {}) {
    const text = String(content ?? '').trim()
    if (!text) return
    await sendPayload({ type: 'text', content: text, reply_to_id: replyToId || 0 })
  }

  async function sendFile(fileId, { caption = '', replyToId = 0, fileSnapshot = null } = {}) {
    if (!fileId) return
    await sendPayload({
      type: 'file',
      file_id: fileId,
      content: caption || '',
      reply_to_id: replyToId || 0,
      fileSnapshot,
    })
  }

  function sendTyping(typing = true) {
    const convId = activeId.value
    if (!convId || !ws || ws.readyState !== 1) return
    const now = Date.now()
    if (typing && now - typingSentAt < 1500) return
    typingSentAt = typing ? now : 0
    sendEnvelope('typing', { conversation_id: convId, typing: Boolean(typing) })
  }

  // ---------- 会话管理 ----------

  async function createConversation(payload) {
    const conv = await chatApi.createConversation(payload)
    upsertConversation(conv)
    activeId.value = conv.id
    if (!messagesByConv.value[conv.id]) {
      messagesByConv.value = { ...messagesByConv.value, [conv.id]: [] }
    }
    ensureConnected()
    return conv
  }

  async function updateConversation(convId, payload) {
    const conv = await chatApi.updateConversation(convId, payload)
    upsertConversation(conv)
    return conv
  }

  async function leaveConversation(convId) {
    await chatApi.deleteConversation(convId)
    const conv = conversations.value.find((item) => item.id === convId)
    const isDissolve = conv?.type === 'group' && conv?.my_role === 'owner'
    removeConversationLocal(convId)
    if (isDissolve) toast.success('群聊已解散')
    else if (conv?.type === 'group') toast.success('已退出群聊')
  }

  function reset() {
    disconnect()
    for (const timer of ackTimers.values()) clearTimeout(timer)
    ackTimers.clear()
    conversations.value = []
    activeId.value = null
    messagesByConv.value = {}
    hasMoreByConv.value = {}
    hasNewerByConv.value = {}
    conversationsError.value = ''
    messagesError.value = ''
    typingByConv.value = {}
    loadingConversations.value = false
    loadingMessages.value = false
    loadingOlder.value = false
    loadingNewer.value = false
    manualClose = false
    reconnectAttempt = 0
  }

  return {
    conversations,
    activeId,
    messagesByConv,
    hasMoreByConv,
    hasNewerByConv,
    loadingConversations,
    loadingMessages,
    loadingOlder,
    loadingNewer,
    connected,
    connecting,
    conversationsError,
    messagesError,
    typingByConv,
    activeConversation,
    activeMessages,
    activeHasMore,
    activeHasNewer,
    activeTypingNames,
    unreadTotal,
    loadConversations,
    loadLatest,
    loadOlder,
    loadNewer,
    markActiveRead,
    selectConversation,
    jumpToMessage,
    backToLatest,
    ensureAtLatest,
    ensureConnected,
    resume,
    disconnect,
    handleEvent,
    sendText,
    sendFile,
    sendTyping,
    retryMessage,
    createConversation,
    updateConversation,
    leaveConversation,
    clearTypingFor,
    reset,
  }
})
