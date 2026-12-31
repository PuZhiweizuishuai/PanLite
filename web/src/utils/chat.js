import dayjs from 'dayjs'

/**
 * 即时聊天前端纯函数工具（便于单元测试，不依赖 Vue / 浏览器环境）。
 */

/** 消息排序：已落库（id>0）按 id 升序；本地待确认（id=0）排在后面按创建时间升序。 */
export function sortMessages(list = []) {
  return [...list].sort((a, b) => {
    const ai = Number(a?.id) || 0
    const bi = Number(b?.id) || 0
    if (ai && bi && ai !== bi) return ai - bi
    if (ai && !bi) return -1
    if (!ai && bi) return 1
    const at = new Date(a?.created_at || 0).getTime() || 0
    const bt = new Date(b?.created_at || 0).getTime() || 0
    return at - bt
  })
}

/**
 * 合并消息列表并去重：
 * - 按 id 去重（服务端消息）；
 * - 按 client_msg_id 去重（本地乐观消息收到 ack / message.new 后被服务端消息替换，并清除 _pending）。
 */
export function mergeMessages(existing = [], incoming = []) {
  const out = (Array.isArray(existing) ? existing : []).map((m) => ({ ...m }))
  const indexById = new Map()
  const indexByClient = new Map()
  out.forEach((m, idx) => {
    if (m.id) indexById.set(Number(m.id), idx)
    if (m.client_msg_id) indexByClient.set(m.client_msg_id, idx)
  })
  for (const raw of Array.isArray(incoming) ? incoming : []) {
    if (!raw) continue
    const inc = { ...raw }
    let idx
    if (inc.id && indexById.has(Number(inc.id))) idx = indexById.get(Number(inc.id))
    if (idx === undefined && inc.client_msg_id && indexByClient.has(inc.client_msg_id)) {
      idx = indexByClient.get(inc.client_msg_id)
    }
    if (idx !== undefined) {
      const prev = out[idx]
      out[idx] = { ...prev, ...inc, _pending: false, _failed: false }
      if (inc.id) indexById.set(Number(inc.id), idx)
      if (inc.client_msg_id) indexByClient.set(inc.client_msg_id, idx)
    } else {
      const next = { ...inc }
      out.push(next)
      const newIdx = out.length - 1
      if (next.id) indexById.set(Number(next.id), newIdx)
      if (next.client_msg_id) indexByClient.set(next.client_msg_id, newIdx)
    }
  }
  return sortMessages(out)
}

/** 移除指定 client_msg_id 的本地待确认消息（发送失败时调用）。 */
export function removeMessagesByClientId(list = [], clientMsgId) {
  if (!clientMsgId) return list
  return (Array.isArray(list) ? list : []).filter((m) => m?.client_msg_id !== clientMsgId)
}

/** 断线重连退避：1s, 2s, 4s, 8s, 16s, 30s（封顶）。 */
export function nextReconnectDelay(attempt = 0) {
  const n = Math.max(0, Number(attempt) || 0)
  return Math.min(30000, 1000 * 2 ** Math.min(n, 5))
}

/** 会话未读合计（顶栏角标 / 页面标题使用）。 */
export function totalUnread(conversations = []) {
  return (Array.isArray(conversations) ? conversations : []).reduce(
    (sum, conv) => sum + Math.max(0, Number(conv?.unread_count) || 0),
    0,
  )
}

/** 会话列表摘要文案（最后一条消息）。 */
export function previewText(message, maxLen = 42) {
  if (!message) return ''
  let text = ''
  if (message.type === 'file') {
    const name = message.file?.name || ''
    text = message.file?.is_image ? `[图片] ${name}` : `[文件] ${name}`
    if (message.content) text = `${text} ${message.content}`
  } else if (message.type === 'system') {
    text = message.content || ''
  } else {
    text = message.content || ''
  }
  text = text.replace(/\s+/g, ' ').trim()
  const chars = Array.from(text)
  if (chars.length > maxLen) return `${chars.slice(0, maxLen).join('')}…`
  return text
}

/** 消息时间展示：今天 HH:mm / 昨天 HH:mm / 今年 MM-DD HH:mm / 更早 YYYY-MM-DD HH:mm。 */
export function formatMessageTime(value, now = dayjs()) {
  if (!value) return ''
  const d = dayjs(value)
  if (!d.isValid()) return ''
  const ref = dayjs(now)
  if (d.isSame(ref, 'day')) return d.format('HH:mm')
  if (d.isSame(ref.subtract(1, 'day'), 'day')) return `昨天 ${d.format('HH:mm')}`
  if (d.isSame(ref, 'year')) return d.format('MM-DD HH:mm')
  return d.format('YYYY-MM-DD HH:mm')
}

/** 日期分隔条文案（消息流按天分组）：今天 / 昨天 / M月D日 / YYYY年M月D日。 */
export function formatDayLabel(value, now = dayjs()) {
  if (!value) return ''
  const d = dayjs(value)
  if (!d.isValid()) return ''
  const ref = dayjs(now)
  if (d.isSame(ref, 'day')) return '今天'
  if (d.isSame(ref.subtract(1, 'day'), 'day')) return '昨天'
  if (d.isSame(ref, 'year')) return d.format('M月D日')
  return d.format('YYYY年M月D日')
}

// 排除空白、引号 / 尖括号以及中文标点与全角符号（避免把「，还有」吞进链接）
const LINK_RE = /https?:\/\/[^\s<>"'\u3000-\u303f\uff00-\uffef]+/g

/**
 * 将纯文本拆分为文本 / 安全链接片段（仅识别 http / https）。
 * 返回 [{ type: 'text' | 'link', text, href? }]，渲染时使用文本插值 + <a :href>，不拼接 HTML。
 */
export function splitTextLinks(text = '') {
  const source = String(text ?? '')
  const segments = []
  let last = 0
  const re = new RegExp(LINK_RE.source, 'g')
  let match
  while ((match = re.exec(source)) !== null) {
    let raw = match[0]
    const start = match.index
    // 去掉尾部标点，避免把句末标点算作链接
    let href = raw
    while (/[.,;:!?)\]}，。；：！？）】》]$/.test(href)) {
      href = href.slice(0, -1)
    }
    if (!href) continue
    if (start > last) {
      segments.push({ type: 'text', text: source.slice(last, start) })
    }
    segments.push({ type: 'link', text: href, href })
    last = start + href.length
  }
  if (last < source.length) {
    segments.push({ type: 'text', text: source.slice(last) })
  }
  if (!segments.length) segments.push({ type: 'text', text: source })
  return segments
}

/** 生成聊天 WebSocket 地址（ticket 一次性，放在 query 中，服务端访问日志不记录 query）。 */
export function buildWsUrl(ticket, locationLike) {
  const loc = locationLike || (typeof window !== 'undefined' ? window.location : null)
  if (!loc) return ''
  const protocol = loc.protocol === 'https:' ? 'wss:' : 'ws:'
  return `${protocol}//${loc.host}/api/v1/chat/ws?ticket=${encodeURIComponent(ticket || '')}`
}

/** 当前账号是否可使用聊天：总开关开启 + 具备 chat:read 权限。 */
export function isChatAvailable(profile) {
  if (!profile?.chat_enabled) return false
  return Array.isArray(profile.permissions) && profile.permissions.includes('chat:read')
}

/** 是否超级管理员（仅超级管理员可在管理后台修改聊天开关）。 */
export function isSuperAdmin(profile) {
  return Boolean(
    Array.isArray(profile?.roles) && profile.roles.some((role) => role?.name === 'super_admin'),
  )
}

/** 会话列表排序：最近活跃在前。 */
export function sortConversations(list = []) {
  const timeOf = (conv) => {
    const value = conv?.last_message_at || conv?.updated_at || conv?.created_at
    const t = new Date(value || 0).getTime()
    return Number.isFinite(t) ? t : 0
  }
  return [...list].sort((a, b) => {
    const diff = timeOf(b) - timeOf(a)
    if (diff) return diff
    return (Number(b?.id) || 0) - (Number(a?.id) || 0)
  })
}

/** 生成客户端消息幂等键（同会话同发送者唯一）。 */
export function newClientMsgId() {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `c-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`
}

/**
 * 将文本按关键词拆分为高亮片段（不区分大小写，支持多个命中，纯函数便于单测）。
 * 返回 [{ text, match }]，渲染时用 <mark> 输出匹配片段，不使用 v-html。
 */
export function highlightParts(text = '', keyword = '') {
  const source = String(text ?? '')
  const kw = String(keyword ?? '').trim()
  if (!kw) return [{ text: source, match: false }]
  const lowerSource = source.toLowerCase()
  const lowerKeyword = kw.toLowerCase()
  const parts = []
  let index = 0
  while (index < source.length) {
    const pos = lowerSource.indexOf(lowerKeyword, index)
    if (pos < 0) {
      parts.push({ text: source.slice(index), match: false })
      break
    }
    if (pos > index) parts.push({ text: source.slice(index, pos), match: false })
    parts.push({ text: source.slice(pos, pos + kw.length), match: true })
    index = pos + kw.length
  }
  return parts.length ? parts : [{ text: source, match: false }]
}

/** 日期控件值 YYYY-MM-DD → 后端约定的本地时间边界（与审计日志查询一致）。 */
export function toDateBoundary(dateStr, endOfDay = false) {
  const raw = String(dateStr ?? '').trim()
  if (!raw) return undefined
  return endOfDay ? `${raw} 23:59:59` : `${raw} 00:00:00`
}

/** 日期范围是否倒置（起止均填写且起始晚于结束）。 */
export function isDateRangeInvalid(from, to) {
  const f = String(from ?? '').trim()
  const t = String(to ?? '').trim()
  return Boolean(f && t && f > t)
}

/**
 * 组装聊天记录搜索 / 筛选请求参数（空值省略）。
 * filters: { keyword, filename, conversationId, senderId, type, from, to, beforeId, limit }
 */
export function buildSearchParams(filters = {}) {
  const params = {}
  const keyword = String(filters.keyword ?? '').trim()
  if (keyword) params.keyword = keyword
  const filename = String(filters.filename ?? '').trim()
  if (filename) params.filename = filename
  const conversationId = Number(filters.conversationId) || 0
  if (conversationId > 0) params.conversation_id = conversationId
  const senderId = Number(filters.senderId) || 0
  if (senderId > 0) params.sender_id = senderId
  const type = String(filters.type ?? '').trim()
  if (type === 'text' || type === 'file') params.type = type
  const from = toDateBoundary(filters.from, false)
  if (from) params.from = from
  const to = toDateBoundary(filters.to, true)
  if (to) params.to = to
  const beforeId = Number(filters.beforeId) || 0
  if (beforeId > 0) params.before_id = beforeId
  const limit = Number(filters.limit) || 0
  if (limit > 0) params.limit = limit
  return params
}

/** 用消息上下文替换当前消息流：保留尚未落库的本地待确认 / 失败消息（id=0）。 */
export function applyMessageContext(existing = [], contextItems = []) {
  const pending = (Array.isArray(existing) ? existing : []).filter((msg) => !(Number(msg?.id) > 0))
  return mergeMessages(pending, Array.isArray(contextItems) ? contextItems : [])
}

/** 追加搜索结果并去重（按消息 id；翻页「加载更多」使用）。 */
export function appendSearchResults(existing = [], incoming = []) {
  const out = Array.isArray(existing) ? [...existing] : []
  const seen = new Set(out.map((item) => Number(item?.message?.id)).filter(Boolean))
  for (const item of Array.isArray(incoming) ? incoming : []) {
    const id = Number(item?.message?.id)
    if (!id || seen.has(id)) continue
    seen.add(id)
    out.push(item)
  }
  return out
}

/** 搜索结果时间展示：今年 MM-DD HH:mm / 跨年 YYYY-MM-DD HH:mm。 */
export function formatSearchTime(value, now = dayjs()) {
  if (!value) return ''
  const d = dayjs(value)
  if (!d.isValid()) return ''
  const ref = dayjs(now)
  return d.isSame(ref, 'year') ? d.format('MM-DD HH:mm') : d.format('YYYY-MM-DD HH:mm')
}
