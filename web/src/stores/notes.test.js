import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('@/api/notes', () => ({
  listNotes: vi.fn(),
  createNote: vi.fn(),
  getNote: vi.fn(),
  updateNote: vi.fn(),
  deleteNote: vi.fn(),
  listNoteTrash: vi.fn(),
  restoreNotes: vi.fn(),
  purgeNotes: vi.fn(),
}))

import * as notesApi from '@/api/notes'
import { useNoteStore } from './notes'

function deferred() {
  let resolve
  let reject
  const promise = new Promise((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const baseNote = {
  id: 1,
  title: '标题',
  content: '正文',
  excerpt: '正文',
  content_size: 2,
  pinned: false,
  color: '',
  tags: [],
  created_at: '2026-12-29T00:00:00Z',
  updated_at: '2026-12-29T00:00:00Z',
}

describe('useNoteStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('creates a note and prepends it to the list', async () => {
    notesApi.createNote.mockResolvedValue({ ...baseNote, id: 9, title: '' })
    const store = useNoteStore()
    const dto = await store.createNote({ title: '', content: '' })
    expect(dto.id).toBe(9)
    expect(store.current?.id).toBe(9)
    expect(store.items[0].id).toBe(9)
    expect(store.total).toBe(1)
  })

  it('serializes concurrent saves and merges pending fields', async () => {
    const first = deferred()
    const second = deferred()
    notesApi.updateNote.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    const store = useNoteStore()
    store.setCurrent({ ...baseNote })

    const p1 = store.saveCurrent({ content: 'a' })
    expect(store.saveStatus).toBe('saving')
    expect(notesApi.updateNote).toHaveBeenCalledTimes(1)
    expect(notesApi.updateNote).toHaveBeenLastCalledWith(1, { content: 'a' })

    // 保存进行中继续输入：只合并到待保存队列，不并发请求
    const p2 = store.saveCurrent({ content: 'ab' })
    expect(notesApi.updateNote).toHaveBeenCalledTimes(1)

    first.resolve({ ...baseNote, content: 'a' })
    await Promise.resolve()
    await Promise.resolve()
    expect(notesApi.updateNote).toHaveBeenCalledTimes(2)
    expect(notesApi.updateNote).toHaveBeenLastCalledWith(1, { content: 'ab' })

    second.resolve({ ...baseNote, content: 'ab' })
    const [ok1, ok2] = await Promise.all([p1, p2])
    expect(ok1).toBe(true)
    expect(ok2).toBe(true)
    expect(store.current.content).toBe('ab')
    expect(store.saveStatus).toBe('saved')
  })

  it('keeps failed payload for retry and reports error status', async () => {
    notesApi.updateNote
      .mockRejectedValueOnce(new Error('网络异常'))
      .mockResolvedValueOnce({ ...baseNote, content: '新内容' })
    const store = useNoteStore()
    store.setCurrent({ ...baseNote })

    const ok = await store.saveCurrent({ content: '新内容' })
    expect(ok).toBe(false)
    expect(store.saveStatus).toBe('error')
    expect(store.saveError).toBe('网络异常')
    expect(store.hasPendingSave()).toBe(true)

    const retried = await store.retrySave()
    expect(retried).toBe(true)
    expect(store.saveStatus).toBe('saved')
    expect(store.current.content).toBe('新内容')
  })

  it('removes a note from list and clears current', async () => {
    notesApi.deleteNote.mockResolvedValue({ deleted: 1 })
    const store = useNoteStore()
    store.items = [{ ...baseNote }, { ...baseNote, id: 2 }]
    store.total = 2
    store.setCurrent({ ...baseNote })

    await store.removeNote(1)
    expect(store.items.map((n) => n.id)).toEqual([2])
    expect(store.total).toBe(1)
    expect(store.current).toBe(null)
  })

  it('passes keyword / tag / pinned filters to listNotes', async () => {
    notesApi.listNotes.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 50 })
    const store = useNoteStore()
    store.keyword = ' 周报 '
    store.tagId = 3
    store.pinnedFilter = 'pinned'
    await store.fetchList(true)
    expect(notesApi.listNotes).toHaveBeenCalledWith({
      page: 1,
      page_size: 50,
      keyword: '周报',
      tag_id: 3,
      pinned: true,
    })
  })
})
