import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('@/api/transfers', () => ({
  listTransfers: vi.fn(),
  getTransfer: vi.fn(),
  cancelTransfer: vi.fn(),
  retryTransfer: vi.fn(),
  removeTransfer: vi.fn(),
  clearTransfers: vi.fn(),
}))

import * as transfersApi from '@/api/transfers'
import { useTransfersStore } from './transfers'

function task(overrides = {}) {
  return {
    id: 1,
    type: 'import',
    policy_id: 9,
    policy_name: '远程 WebDAV',
    name: 'big.txt',
    remote_path: 'docs/big.txt',
    is_dir: false,
    size: 100,
    transferred_bytes: 40,
    status: 'running',
    imported_count: 0,
    skipped_count: 0,
    failed_count: 0,
    ...overrides,
  }
}

describe('useTransfersStore 传输列表', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
  })

  afterEach(() => {
    // 停止轮询定时器，避免跨用例残留
    useTransfersStore().reset()
  })

  it('refresh 加载任务列表并按类型拆分，统计进行中数量', async () => {
    transfersApi.listTransfers.mockResolvedValue({
      items: [task(), task({ id: 2, type: 'export', name: '导出.txt', status: 'pending' })],
      import_active: 1,
      export_active: 1,
    })
    const store = useTransfersStore()
    await store.refresh()

    expect(store.items).toHaveLength(2)
    expect(store.importItems.map((it) => it.id)).toEqual([1])
    expect(store.exportItems.map((it) => it.id)).toEqual([2])
    expect(store.activeCount).toBe(2)
  })

  it('导入完成联动 lastCompletedAt，导出完成联动 exportsChanged', async () => {
    const store = useTransfersStore()
    transfersApi.listTransfers.mockResolvedValue({
      items: [task(), task({ id: 2, type: 'export', status: 'running' })],
      import_active: 1,
      export_active: 1,
    })
    await store.refresh()
    expect(store.lastCompletedAt).toBe(0)

    transfersApi.listTransfers.mockResolvedValue({
      items: [task({ status: 'done' }), task({ id: 2, type: 'export', status: 'done' })],
      import_active: 0,
      export_active: 0,
    })
    await store.refresh()
    expect(store.lastCompletedAt).toBeGreaterThan(0)
    expect(store.exportsChanged.policyId).toBe(9)
    expect(store.exportsChanged.at).toBeGreaterThan(0)
  })

  it('首次加载不触发完成联动（避免刷新页面误报）', async () => {
    transfersApi.listTransfers.mockResolvedValue({
      items: [task({ status: 'done' })],
      import_active: 0,
      export_active: 0,
    })
    const store = useTransfersStore()
    await store.refresh()
    expect(store.lastCompletedAt).toBe(0)
    expect(store.exportsChanged.at).toBe(0)
  })

  it('取消 / 重试 / 移除 / 清理调用对应接口并刷新列表', async () => {
    transfersApi.listTransfers.mockResolvedValue({ items: [], import_active: 0, export_active: 0 })
    transfersApi.cancelTransfer.mockResolvedValue({ canceled: true })
    transfersApi.retryTransfer.mockResolvedValue(task({ status: 'pending' }))
    transfersApi.removeTransfer.mockResolvedValue({ deleted: true })
    transfersApi.clearTransfers.mockResolvedValue({ deleted: 2 })
    const store = useTransfersStore()

    await store.cancel(1)
    expect(transfersApi.cancelTransfer).toHaveBeenCalledWith(1)
    await store.retry(1)
    expect(transfersApi.retryTransfer).toHaveBeenCalledWith(1)
    await store.remove(1)
    expect(transfersApi.removeTransfer).toHaveBeenCalledWith(1)
    await store.clearFinished()
    expect(transfersApi.clearTransfers).toHaveBeenCalled()
    expect(transfersApi.listTransfers).toHaveBeenCalledTimes(4)
  })

  it('openPanel 切换分栏并展开，reset 清空状态', async () => {
    transfersApi.listTransfers.mockResolvedValue({
      items: [task()],
      import_active: 1,
      export_active: 0,
    })
    const store = useTransfersStore()
    store.openPanel('upload')
    expect(store.panelOpen).toBe(true)
    expect(store.activeTab).toBe('upload')
    await store.refresh()

    store.openPanel('offline')
    expect(store.activeTab).toBe('offline')
    store.reset()
    expect(store.panelOpen).toBe(false)
    expect(store.items).toHaveLength(0)
    expect(store.activeCount).toBe(0)
  })

  it('离线下载任务按类型拆分、纳入进行中数量，完成后联动 lastCompletedAt', async () => {
    const store = useTransfersStore()
    transfersApi.listTransfers.mockResolvedValue({
      items: [
        task({
          id: 21,
          type: 'offline',
          source_type: 'magnet',
          downloader: 'aria2',
          progress: 45,
          name: 'ubuntu.iso',
        }),
      ],
      import_active: 0,
      export_active: 0,
      offline_active: 1,
    })
    await store.refresh()
    expect(store.offlineItems.map((it) => it.id)).toEqual([21])
    expect(store.importItems).toHaveLength(0)
    expect(store.exportItems).toHaveLength(0)
    expect(store.offlineActive).toBe(1)
    expect(store.activeCount).toBe(1)
    expect(store.lastCompletedAt).toBe(0)

    transfersApi.listTransfers.mockResolvedValue({
      items: [
        task({
          id: 21,
          type: 'offline',
          source_type: 'magnet',
          downloader: 'aria2',
          progress: 100,
          name: 'ubuntu.iso',
          status: 'done',
        }),
      ],
      import_active: 0,
      export_active: 0,
      offline_active: 0,
    })
    await store.refresh()
    expect(store.offlineActive).toBe(0)
    expect(store.activeCount).toBe(0)
    expect(store.lastCompletedAt).toBeGreaterThan(0)
  })
})
