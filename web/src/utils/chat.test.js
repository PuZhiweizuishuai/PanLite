import { describe, expect, it } from 'vitest'
import {
  appendSearchResults,
  applyMessageContext,
  buildSearchParams,
  buildWsUrl,
  formatDayLabel,
  formatMessageTime,
  formatSearchTime,
  highlightParts,
  isChatAvailable,
  isDateRangeInvalid,
  isSuperAdmin,
  mergeMessages,
  newClientMsgId,
  nextReconnectDelay,
  previewText,
  removeMessagesByClientId,
  sortConversations,
  splitTextLinks,
  toDateBoundary,
  totalUnread,
} from '@/utils/chat'

describe('chat utils', () => {
  it('mergeMessages 按 id 去重并保持时间升序', () => {
    const existing = [
      { id: 2, content: 'b', created_at: '2026-01-02T00:00:00Z' },
      { id: 1, content: 'a', created_at: '2026-01-01T00:00:00Z' },
    ]
    const merged = mergeMessages(existing, [
      { id: 2, content: 'b-updated', created_at: '2026-01-02T00:00:00Z' },
      { id: 3, content: 'c', created_at: '2026-01-03T00:00:00Z' },
    ])
    expect(merged.map((m) => m.id)).toEqual([1, 2, 3])
    expect(merged[1].content).toBe('b-updated')
  })

  it('mergeMessages 用服务端消息替换乐观消息（client_msg_id）', () => {
    const existing = [
      {
        id: 0,
        client_msg_id: 'c-1',
        content: 'hello',
        _pending: true,
        created_at: '2026-01-01T00:00:00Z',
      },
    ]
    const merged = mergeMessages(existing, [
      { id: 10, client_msg_id: 'c-1', content: 'hello', created_at: '2026-01-01T00:00:00Z' },
    ])
    expect(merged).toHaveLength(1)
    expect(merged[0].id).toBe(10)
    expect(merged[0]._pending).toBe(false)
  })

  it('mergeMessages 不修改原数组', () => {
    const existing = [{ id: 1, content: 'a' }]
    const merged = mergeMessages(existing, [{ id: 1, content: 'b' }])
    expect(existing[0].content).toBe('a')
    expect(merged[0].content).toBe('b')
  })

  it('removeMessagesByClientId 移除发送失败的待确认消息', () => {
    const list = [
      { id: 1, client_msg_id: 'c-1' },
      { id: 0, client_msg_id: 'c-2', _pending: true },
    ]
    expect(removeMessagesByClientId(list, 'c-2').map((m) => m.id)).toEqual([1])
    expect(removeMessagesByClientId(list, '')).toBe(list)
  })

  it('nextReconnectDelay 指数退避并封顶 30s', () => {
    expect([0, 1, 2, 3, 5, 10].map(nextReconnectDelay)).toEqual([
      1000, 2000, 4000, 8000, 30000, 30000,
    ])
    expect(nextReconnectDelay(-1)).toBe(1000)
  })

  it('totalUnread 汇总未读数', () => {
    expect(totalUnread([{ unread_count: 2 }, { unread_count: 3 }, { unread_count: -1 }])).toBe(5)
    expect(totalUnread([])).toBe(0)
  })

  it('previewText 生成会话摘要', () => {
    expect(previewText({ type: 'text', content: '你好\n世界' })).toBe('你好 世界')
    expect(previewText({ type: 'file', file: { name: 'a.png', is_image: true } })).toBe(
      '[图片] a.png',
    )
    expect(previewText({ type: 'file', file: { name: 'a.pdf' }, content: '看这个' })).toBe(
      '[文件] a.pdf 看这个',
    )
    expect(previewText({ type: 'text', content: '一二三四五六七八九十' }, 5)).toBe('一二三四五…')
    expect(previewText(null)).toBe('')
  })

  it('formatMessageTime 按日期展示不同格式', () => {
    const now = new Date('2026-12-30T12:00:00+08:00')
    expect(formatMessageTime('2026-12-30T09:05:00+08:00', now)).toBe('09:05')
    expect(formatMessageTime('2026-12-29T20:00:00+08:00', now)).toBe('昨天 20:00')
    expect(formatMessageTime('2026-03-01T08:30:00+08:00', now)).toBe('03-01 08:30')
    expect(formatMessageTime('2025-03-01T08:30:00+08:00', now)).toBe('2025-03-01 08:30')
    expect(formatMessageTime('not-a-date', now)).toBe('')
  })

  it('splitTextLinks 识别 http/https 链接并保留其余文本', () => {
    const segs = splitTextLinks('看这个 https://example.com/a?b=1，还有 http://foo.txt.')
    expect(segs).toEqual([
      { type: 'text', text: '看这个 ' },
      { type: 'link', text: 'https://example.com/a?b=1', href: 'https://example.com/a?b=1' },
      { type: 'text', text: '，还有 ' },
      { type: 'link', text: 'http://foo.txt', href: 'http://foo.txt' },
      { type: 'text', text: '.' },
    ])
  })

  it('splitTextLinks 不识别 javascript: 等危险协议', () => {
    const segs = splitTextLinks('javascript:alert(1) <img src=x onerror=alert(1)>')
    expect(segs.every((seg) => seg.type === 'text')).toBe(true)
    expect(segs.map((s) => s.text).join('')).toBe(
      'javascript:alert(1) <img src=x onerror=alert(1)>',
    )
  })

  it('buildWsUrl 生成 wss / ws 地址并编码 ticket', () => {
    expect(buildWsUrl('a b', { protocol: 'https:', host: 'pan.example.com' })).toBe(
      'wss://pan.example.com/api/v1/chat/ws?ticket=a%20b',
    )
    expect(buildWsUrl('t1', { protocol: 'http:', host: 'localhost:5173' })).toBe(
      'ws://localhost:5173/api/v1/chat/ws?ticket=t1',
    )
  })

  it('isChatAvailable 需要总开关开启且有 chat:read 权限', () => {
    expect(isChatAvailable(null)).toBe(false)
    expect(isChatAvailable({ chat_enabled: false, permissions: ['chat:read'] })).toBe(false)
    expect(isChatAvailable({ chat_enabled: true, permissions: ['chat:create'] })).toBe(false)
    expect(isChatAvailable({ chat_enabled: true, permissions: ['chat:read'] })).toBe(true)
  })

  it('isSuperAdmin 判断超级管理员角色', () => {
    expect(isSuperAdmin({ roles: [{ name: 'admin' }] })).toBe(false)
    expect(isSuperAdmin({ roles: [{ name: 'super_admin' }] })).toBe(true)
    expect(isSuperAdmin(null)).toBe(false)
  })

  it('sortConversations 按最近活跃倒序', () => {
    const list = [
      { id: 1, last_message_at: '2026-01-01T00:00:00Z' },
      { id: 2, last_message_at: '2026-03-01T00:00:00Z' },
      { id: 3, created_at: '2026-02-01T00:00:00Z' },
    ]
    expect(sortConversations(list).map((c) => c.id)).toEqual([2, 3, 1])
  })

  it('newClientMsgId 生成非空唯一键', () => {
    const a = newClientMsgId()
    const b = newClientMsgId()
    expect(a).toBeTruthy()
    expect(a).not.toBe(b)
  })

  it('formatDayLabel 按今天 / 昨天 / 今年 / 跨年输出分隔文案', () => {
    const now = '2026-06-15T12:00:00'
    expect(formatDayLabel('2026-06-15T08:00:00', now)).toBe('今天')
    expect(formatDayLabel('2026-06-14T23:59:00', now)).toBe('昨天')
    expect(formatDayLabel('2026-03-02T10:00:00', now)).toBe('3月2日')
    expect(formatDayLabel('2025-12-31T10:00:00', now)).toBe('2025年12月31日')
    expect(formatDayLabel('', now)).toBe('')
    expect(formatDayLabel('not-a-date', now)).toBe('')
  })

  it('highlightParts 不区分大小写拆分多个命中片段', () => {
    expect(highlightParts('Schedule 会议 schedule 结束', 'SCHEDULE')).toEqual([
      { text: 'Schedule', match: true },
      { text: ' 会议 ', match: false },
      { text: 'schedule', match: true },
      { text: ' 结束', match: false },
    ])
    expect(highlightParts('进度 100% 完成', '100%')).toEqual([
      { text: '进度 ', match: false },
      { text: '100%', match: true },
      { text: ' 完成', match: false },
    ])
    // 关键词为空 / 无命中时原样返回单片段
    expect(highlightParts('纯文本', '   ')).toEqual([{ text: '纯文本', match: false }])
    expect(highlightParts('纯文本', '不存在')).toEqual([{ text: '纯文本', match: false }])
    expect(highlightParts('', 'abc')).toEqual([{ text: '', match: false }])
    expect(highlightParts(null, 'abc')).toEqual([{ text: '', match: false }])
  })

  it('toDateBoundary / isDateRangeInvalid 处理日期边界与倒置校验', () => {
    expect(toDateBoundary('2026-12-05')).toBe('2026-12-05 00:00:00')
    expect(toDateBoundary('2026-12-05', true)).toBe('2026-12-05 23:59:59')
    expect(toDateBoundary('')).toBeUndefined()
    expect(toDateBoundary(null, true)).toBeUndefined()
    expect(isDateRangeInvalid('2026-12-05', '2026-12-01')).toBe(true)
    expect(isDateRangeInvalid('2026-12-01', '2026-12-05')).toBe(false)
    expect(isDateRangeInvalid('2026-12-01', '')).toBe(false)
  })

  it('buildSearchParams 省略空值并转换日期 / 数字字段', () => {
    expect(
      buildSearchParams({
        keyword: '  进度  ',
        filename: ' ',
        conversationId: 12,
        senderId: '3',
        type: 'file',
        from: '2026-12-01',
        to: '2026-12-05',
        beforeId: 99,
        limit: 30,
      }),
    ).toEqual({
      keyword: '进度',
      conversation_id: 12,
      sender_id: 3,
      type: 'file',
      from: '2026-12-01 00:00:00',
      to: '2026-12-05 23:59:59',
      before_id: 99,
      limit: 30,
    })
    expect(buildSearchParams({ type: 'all', conversationId: 0, senderId: 0 })).toEqual({})
    expect(buildSearchParams({ type: 'system' })).toEqual({})
    expect(buildSearchParams()).toEqual({})
  })

  it('applyMessageContext 用上下文替换消息流并保留本地待确认消息', () => {
    const existing = [
      { id: 1, content: 'old' },
      { id: 2, content: 'old2' },
      {
        id: 0,
        client_msg_id: 'c-1',
        content: 'pending',
        _pending: true,
        created_at: '2026-01-02T00:00:00Z',
      },
    ]
    const merged = applyMessageContext(existing, [
      { id: 8, content: 'ctx' },
      { id: 9, content: 'ctx2' },
    ])
    expect(merged.map((m) => m.id)).toEqual([8, 9, 0])
    expect(merged[2].client_msg_id).toBe('c-1')
  })

  it('appendSearchResults 按消息 id 追加去重', () => {
    const first = [{ message: { id: 10 } }, { message: { id: 8 } }]
    const next = [{ message: { id: 8 } }, { message: { id: 6 } }, { message: { id: 0 } }]
    expect(appendSearchResults(first, next).map((item) => item.message.id)).toEqual([10, 8, 6])
    expect(appendSearchResults([], first)).toHaveLength(2)
  })

  it('formatSearchTime 今年省略年份、跨年显示完整日期', () => {
    const now = new Date('2026-12-30T12:00:00+08:00')
    expect(formatSearchTime('2026-03-01T08:30:00+08:00', now)).toBe('03-01 08:30')
    expect(formatSearchTime('2025-03-01T08:30:00+08:00', now)).toBe('2025-03-01 08:30')
    expect(formatSearchTime('', now)).toBe('')
    expect(formatSearchTime('bad', now)).toBe('')
  })
})
