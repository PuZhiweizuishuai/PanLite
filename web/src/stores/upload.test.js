import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('@/api/files', () => ({
  listFiles: vi.fn(),
  createFolder: vi.fn(),
  instantUpload: vi.fn(),
  initUpload: vi.fn(),
  uploadPart: vi.fn(),
  completeUpload: vi.fn(),
  getUploadSession: vi.fn(),
  cancelUpload: vi.fn(),
}))

import * as filesApi from '@/api/files'
import { useUploadStore } from './upload'

function fakeFile(name, relativePath) {
  return {
    name,
    size: 3,
    lastModified: 1,
    webkitRelativePath: relativePath,
    arrayBuffer: async () => new ArrayBuffer(3),
    slice: () => new Blob(['abc']),
  }
}

async function waitIdle(store) {
  for (let i = 0; i < 100; i += 1) {
    const busy = store.items.some((it) => !['done', 'error', 'canceled'].includes(it.status))
    if (!busy) return
    await new Promise((resolve) => setTimeout(resolve, 10))
  }
}

describe('useUploadStore 文件夹上传', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    localStorage.clear()
    filesApi.instantUpload.mockRejectedValue({ code: 40004, message: '未命中秒传' })
    filesApi.initUpload.mockImplementation(async (payload) => ({
      session_id: `s-${payload.name}`,
      chunk_size: 4 * 1024 * 1024,
      total_chunks: 1,
      uploaded: [],
    }))
    filesApi.uploadPart.mockResolvedValue({})
    filesApi.completeUpload.mockImplementation(async (sessionId) => ({ name: sessionId.slice(2) }))
  })

  it('按 webkitRelativePath 递归创建文件夹并把文件上传到对应目录', async () => {
    const created = []
    filesApi.createFolder.mockImplementation(async (parentId, name) => {
      const id = created.length + 1
      created.push({ id, parentId, name })
      return { id, name, kind: 'dir' }
    })
    const store = useUploadStore()
    store.enqueueFolder(
      [fakeFile('根文件.txt', '相册/根文件.txt'), fakeFile('子文件.txt', '相册/2024/子文件.txt')],
      0,
    )
    await waitIdle(store)

    expect(created).toEqual([
      { id: 1, parentId: 0, name: '相册' },
      { id: 2, parentId: 1, name: '2024' },
    ])
    const parents = Object.fromEntries(
      filesApi.initUpload.mock.calls.map(([payload]) => [payload.name, payload.parent_id]),
    )
    expect(parents['根文件.txt']).toBe(1)
    expect(parents['子文件.txt']).toBe(2)
    expect(store.items.every((it) => it.status === 'done')).toBe(true)
    expect(store.items.map((it) => it.relativePath)).toEqual([
      '相册/根文件.txt',
      '相册/2024/子文件.txt',
    ])
  })

  it('同名文件夹已存在时复用（合并上传）而不是重复创建', async () => {
    filesApi.createFolder.mockRejectedValue({ code: 30003, message: '同名文件或文件夹已存在' })
    filesApi.listFiles.mockResolvedValue({
      items: [{ id: 88, name: '相册', kind: 'dir' }],
    })
    const store = useUploadStore()
    store.enqueueFolder([fakeFile('a.txt', '相册/a.txt')], 5)
    await waitIdle(store)

    expect(filesApi.createFolder).toHaveBeenCalledWith(5, '相册')
    expect(filesApi.initUpload).toHaveBeenCalledWith(
      expect.objectContaining({ name: 'a.txt', parent_id: 88 }),
    )
    expect(store.items[0].status).toBe('done')
  })
})
