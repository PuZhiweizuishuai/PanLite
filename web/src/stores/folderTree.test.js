import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('@/api/files', () => ({
  listTree: vi.fn(),
}))

import * as filesApi from '@/api/files'
import { useFolderTreeStore } from './folderTree'

const folder = (id, name, extra = {}) => ({ id, name, kind: 'dir', ...extra })

describe('useFolderTreeStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  it('starts with only the root expanded and lazily loads children on demand', async () => {
    filesApi.listTree.mockResolvedValueOnce({ items: [folder(1, '文档'), folder(2, '图片')] })
    const tree = useFolderTreeStore()
    expect(Array.from(tree.expandedIds)).toEqual([0])

    await tree.loadChildren(0)
    expect(filesApi.listTree).toHaveBeenCalledTimes(1)
    expect(filesApi.listTree).toHaveBeenCalledWith(0)
    expect(tree.childrenOf(0).map((item) => item.id)).toEqual([1, 2])
    // 子文件夹默认不展开，也未预先加载
    expect(tree.expandedIds.has(1)).toBe(false)
    expect(filesApi.listTree).toHaveBeenCalledTimes(1)

    // 再次读取命中缓存
    await tree.loadChildren(0)
    expect(filesApi.listTree).toHaveBeenCalledTimes(1)
  })

  it('toggles a folder: expands with lazy load and collapses without dropping cache', async () => {
    filesApi.listTree
      .mockResolvedValueOnce({ items: [folder(1, '文档')] })
      .mockResolvedValueOnce({ items: [folder(11, '子目录')] })
    const tree = useFolderTreeStore()
    await tree.loadChildren(0)

    await tree.toggle(1)
    expect(tree.expandedIds.has(1)).toBe(true)
    expect(filesApi.listTree).toHaveBeenLastCalledWith(1)
    expect(tree.childrenOf(1).map((item) => item.id)).toEqual([11])

    await tree.toggle(1)
    expect(tree.expandedIds.has(1)).toBe(false)
    expect(tree.childrenOf(1)).toHaveLength(1)
    expect(filesApi.listTree).toHaveBeenCalledTimes(2)
  })

  it('reveals the active folder by expanding and loading its ancestor chain', async () => {
    filesApi.listTree.mockImplementation(async (parentId) => {
      if (parentId === 0) return { items: [folder(1, '文档')] }
      if (parentId === 1) return { items: [folder(2, '项目')] }
      if (parentId === 2) return { items: [folder(3, '设计')] }
      return { items: [] }
    })
    const tree = useFolderTreeStore()
    await tree.revealPath(2, [
      { id: 1, name: '文档' },
      { id: 2, name: '项目' },
    ])
    expect(tree.expandedIds.has(0)).toBe(true)
    expect(tree.expandedIds.has(1)).toBe(true)
    // 当前目录自身不展开（默认不展开），后续需点击箭头展开
    expect(tree.expandedIds.has(2)).toBe(false)
    expect(tree.childrenOf(1).map((item) => item.id)).toEqual([2])
  })

  it('records error without marking loaded and allows retry', async () => {
    filesApi.listTree
      .mockRejectedValueOnce(new Error('隐私空间已锁定'))
      .mockResolvedValueOnce({ items: [folder(5, '内部')] })
    const tree = useFolderTreeStore()

    await tree.toggle(9)
    expect(tree.errors[9]).toBe('隐私空间已锁定')
    expect(tree.isLoaded(9)).toBe(false)
    expect(tree.expandedIds.has(9)).toBe(true)

    await tree.loadChildren(9, { force: true })
    expect(tree.errors[9]).toBeUndefined()
    expect(tree.childrenOf(9).map((item) => item.id)).toEqual([5])
  })

  it('invalidates loaded nodes after mutations while keeping expansion state', async () => {
    filesApi.listTree.mockResolvedValueOnce({ items: [folder(1, '旧名称')] })
    const tree = useFolderTreeStore()
    await tree.loadChildren(0)
    tree.expandedIds.add(1)

    filesApi.listTree.mockResolvedValueOnce({ items: [folder(1, '新名称')] })
    await tree.invalidate()
    expect(tree.childrenOf(0)[0].name).toBe('新名称')
    expect(tree.expandedIds.has(1)).toBe(true)
  })

  it('finds loaded node name by id for lock prompts', async () => {
    filesApi.listTree.mockResolvedValueOnce({
      items: [folder(3, '私密档案', { is_privacy: true, privacy_locked: true })],
    })
    const tree = useFolderTreeStore()
    await tree.loadChildren(0)
    expect(tree.findNodeName(3)).toBe('私密档案')
    expect(tree.findNode(3)).toMatchObject({ id: 3, privacy_locked: true })
    expect(tree.findNodeName(999)).toBe('')
  })

  it('reset clears cache and restores default collapsed state', async () => {
    filesApi.listTree.mockResolvedValue({ items: [folder(1, '文档')] })
    const tree = useFolderTreeStore()
    await tree.loadChildren(0)
    await tree.toggle(1)
    tree.reset()
    expect(tree.childrenOf(0)).toEqual([])
    expect(tree.isLoaded(0)).toBe(false)
    expect(Array.from(tree.expandedIds)).toEqual([0])
  })
})
