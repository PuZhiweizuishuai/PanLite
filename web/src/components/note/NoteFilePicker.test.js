import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('@/api/files', () => ({
  listFiles: vi.fn(),
  searchFiles: vi.fn(),
}))

import { listFiles, searchFiles } from '@/api/files'
import NoteFilePicker from './NoteFilePicker.vue'

const rootFiles = [
  { id: 10, name: '资料', kind: 'dir', size: 0 },
  { id: 11, name: '私密照片', kind: 'dir', size: 0, is_privacy: true, privacy_locked: true },
  { id: 21, name: '产品图.png', kind: 'file', size: 2048, mime_type: 'image/png' },
  { id: 22, name: '周报.txt', kind: 'file', size: 512, mime_type: 'text/plain' },
]

const folderFiles = [
  { id: 31, name: '会议纪要.pdf', kind: 'file', size: 4096, mime_type: 'application/pdf' },
]

function folderResult(parentId, items) {
  return {
    items,
    total: items.length,
    page: 1,
    page_size: 100,
    breadcrumbs: parentId ? [{ id: parentId, name: '资料' }] : [],
    parent: parentId ? { id: parentId, name: '资料', kind: 'dir' } : null,
  }
}

async function mountOpen(props = {}) {
  const wrapper = mount(NoteFilePicker, {
    props: { open: false, ...props },
    global: { stubs: { teleport: true } },
  })
  await wrapper.setProps({ open: true })
  await flushPromises()
  return wrapper
}

function fileCheckboxes(wrapper) {
  return wrapper.findAll('input[type="checkbox"]')
}

function buttonByText(wrapper, text) {
  return wrapper.findAll('button').find((btn) => btn.text().includes(text))
}

describe('NoteFilePicker', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    listFiles.mockImplementation(({ parent_id: parentId }) =>
      Promise.resolve(
        folderResult(Number(parentId) || 0, parentId === 10 ? folderFiles : rootFiles),
      ),
    )
    searchFiles.mockResolvedValue({
      items: [
        {
          id: 22,
          name: '周报.txt',
          kind: 'file',
          size: 512,
          mime_type: 'text/plain',
          breadcrumbs: [{ id: 10, name: '资料' }],
        },
      ],
      total: 1,
      page: 1,
      page_size: 100,
    })
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  it('打开后加载根目录：文件夹可进入、隐私空间不可进入并标注', async () => {
    const wrapper = await mountOpen()
    expect(listFiles).toHaveBeenCalledWith(
      expect.objectContaining({ parent_id: undefined, sort: 'name', order: 'asc' }),
    )
    expect(wrapper.text()).toContain('资料')
    expect(wrapper.text()).toContain('产品图.png')
    expect(wrapper.text()).toContain('隐私空间')

    // 点击隐私空间：不请求子目录
    const calls = listFiles.mock.calls.length
    await buttonByText(wrapper, '私密照片').trigger('click')
    await flushPromises()
    expect(listFiles).toHaveBeenCalledTimes(calls)

    // 点击普通文件夹：进入并展示内部文件
    await buttonByText(wrapper, '资料').trigger('click')
    await flushPromises()
    expect(listFiles).toHaveBeenLastCalledWith(expect.objectContaining({ parent_id: 10 }))
    expect(wrapper.text()).toContain('会议纪要.pdf')
    wrapper.unmount()
  })

  it('支持跨目录多选，确认时按选择顺序返回文件 ID', async () => {
    const wrapper = await mountOpen()

    // 根目录勾选图片
    await fileCheckboxes(wrapper)[0].setValue(true)
    expect(wrapper.text()).toContain('已选')

    // 进入子目录再勾选一个文件
    await buttonByText(wrapper, '资料').trigger('click')
    await flushPromises()
    await fileCheckboxes(wrapper)[0].setValue(true)

    const confirmBtn = buttonByText(wrapper, '插入便签')
    expect(confirmBtn.attributes('disabled')).toBeUndefined()
    await confirmBtn.trigger('click')
    expect(wrapper.emitted('confirm')).toEqual([[[21, 31]]])

    // 清空重新选择
    await buttonByText(wrapper, '清空').trigger('click')
    expect(buttonByText(wrapper, '插入便签').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('回车搜索跨目录文件并可直接选择插入', async () => {
    const wrapper = await mountOpen()
    const input = wrapper.find('input[type="search"]')
    await input.setValue('周报')
    await input.trigger('keydown.enter')
    await flushPromises()

    expect(searchFiles).toHaveBeenCalledWith(
      expect.objectContaining({ keyword: '周报', kind: 'file', page: 1 }),
    )
    expect(wrapper.text()).toContain('搜索「周报」：共 1 个文件')
    expect(wrapper.text()).toContain('资料')

    await fileCheckboxes(wrapper)[0].setValue(true)
    await buttonByText(wrapper, '插入便签').trigger('click')
    expect(wrapper.emitted('confirm')).toEqual([[[22]]])
    wrapper.unmount()
  })

  it('loading 状态下禁用确认与关闭', async () => {
    const wrapper = await mountOpen({ loading: true })
    await fileCheckboxes(wrapper)[0].setValue(true)
    expect(buttonByText(wrapper, '插入便签').attributes('disabled')).toBeDefined()
    await buttonByText(wrapper, '取消').trigger('click')
    expect(wrapper.emitted('cancel')).toBeUndefined()
    wrapper.unmount()
  })
})
