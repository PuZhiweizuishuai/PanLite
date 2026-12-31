import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'

vi.mock('@/api/files', () => ({
  getArchiveList: vi.fn(),
  getArchiveContent: vi.fn(),
  fetchArchiveEntryBlob: vi.fn(),
  downloadArchiveEntry: vi.fn(),
}))

import {
  downloadArchiveEntry,
  fetchArchiveEntryBlob,
  getArchiveContent,
  getArchiveList,
} from '@/api/files'
import ArchivePreview from './ArchivePreview.vue'

const zipFile = { id: 7, name: '资料.zip', kind: 'file', size: 2048, parent_id: 3 }

function rootList() {
  return {
    file_id: 7,
    name: '资料.zip',
    format: 'zip',
    path: '',
    total: 3,
    total_entries: 3,
    total_dirs: 1,
    total_size: 5000,
    compressed_size: 2048,
    skipped: 0,
    truncated: false,
    entries: [
      {
        name: 'docs',
        path: 'docs',
        is_dir: true,
        size: 0,
        compressed_size: 0,
        preview_kind: 'none',
      },
      {
        name: 'readme.md',
        path: 'readme.md',
        is_dir: false,
        size: 100,
        modified_at: '2026-01-02T03:04:05Z',
        preview_kind: 'markdown',
      },
      {
        name: 'photo.png',
        path: 'photo.png',
        is_dir: false,
        size: 4900,
        modified_at: '2026-01-02T03:04:05Z',
        preview_kind: 'image',
      },
    ],
  }
}

function docsList() {
  return {
    ...rootList(),
    path: 'docs',
    total: 1,
    entries: [
      { name: 'guide.txt', path: 'docs/guide.txt', is_dir: false, size: 20, preview_kind: 'text' },
    ],
  }
}

function mountPreview(props = {}) {
  return mount(ArchivePreview, {
    props: { file: zipFile, allowExtract: true, ...props },
    global: {
      plugins: [createPinia()],
      stubs: { MarkdownView: true },
    },
  })
}

describe('ArchivePreview', () => {
  afterEach(() => {
    vi.clearAllMocks()
    vi.restoreAllMocks()
  })

  it('加载根目录并按目录优先展示条目与统计，支持进入子目录与面包屑返回', async () => {
    getArchiveList.mockImplementation((id, path) =>
      Promise.resolve(path === 'docs' ? docsList() : rootList()),
    )
    const wrapper = mountPreview()
    await flushPromises()

    expect(getArchiveList).toHaveBeenCalledWith(7, '')
    const rows = wrapper.findAll('[role="button"]')
    expect(rows).toHaveLength(3)
    expect(rows[0].text()).toContain('docs')
    expect(rows[1].text()).toContain('readme.md')
    expect(wrapper.text()).toContain('3 个文件')

    // 点击目录进入子目录
    await rows[0].trigger('click')
    await flushPromises()
    expect(getArchiveList).toHaveBeenLastCalledWith(7, 'docs')
    expect(wrapper.findAll('[role="button"]')).toHaveLength(1)
    expect(wrapper.text()).toContain('guide.txt')
    expect(wrapper.text()).toContain('解压后')

    // 点击面包屑中的压缩包名称返回根目录
    await wrapper.find('button[title="压缩包根目录"]').trigger('click')
    await flushPromises()
    expect(getArchiveList).toHaveBeenLastCalledWith(7, '')
    expect(wrapper.findAll('[role="button"]')).toHaveLength(3)
  })

  it('点击可预览条目内嵌查看文本，并支持提取下载', async () => {
    getArchiveList.mockResolvedValue(rootList())
    getArchiveContent.mockResolvedValue({
      name: 'readme.md',
      kind: 'markdown',
      language: 'markdown',
      content: '# 标题',
    })
    downloadArchiveEntry.mockResolvedValue()
    const wrapper = mountPreview()
    await flushPromises()

    const readme = wrapper.findAll('[role="button"]')[1]
    await readme.trigger('click')
    await flushPromises()
    expect(getArchiveContent).toHaveBeenCalledWith(7, 'readme.md')
    const viewer = wrapper.find('[role="dialog"]')
    expect(viewer.exists()).toBe(true)
    expect(viewer.text()).toContain('readme.md')

    // 关闭内嵌预览回到压缩包目录
    await viewer.find('button[title="关闭内嵌预览"]').trigger('click')
    expect(wrapper.find('[role="dialog"]').exists()).toBe(false)

    // 点击行尾下载按钮提取单个文件
    const downloadBtn = wrapper.find('button[aria-label="提取并下载"]')
    await downloadBtn.trigger('click')
    await flushPromises()
    expect(downloadArchiveEntry).toHaveBeenCalledWith(7, rootList().entries[1])
  })

  it('图片条目内联读取字节流生成 blob 地址预览', async () => {
    getArchiveList.mockResolvedValue(rootList())
    const blob = new Blob(['png'], { type: 'image/png' })
    fetchArchiveEntryBlob.mockResolvedValue(blob)
    const createUrl = vi.fn(() => 'blob:archive-photo')
    const revokeUrl = vi.fn()
    const originalCreate = URL.createObjectURL
    const originalRevoke = URL.revokeObjectURL
    URL.createObjectURL = createUrl
    URL.revokeObjectURL = revokeUrl
    const wrapper = mountPreview()
    await flushPromises()

    const photo = wrapper.findAll('[role="button"]')[2]
    await photo.trigger('click')
    await flushPromises()
    expect(fetchArchiveEntryBlob).toHaveBeenCalledWith(7, 'photo.png', { inline: true })
    const img = wrapper.find('[role="dialog"] img')
    expect(img.exists()).toBe(true)
    expect(img.attributes('src')).toBe('blob:archive-photo')
    wrapper.unmount()
    expect(revokeUrl).toHaveBeenCalledWith('blob:archive-photo')
    URL.createObjectURL = originalCreate
    URL.revokeObjectURL = originalRevoke
  })

  it('允许解压时展示「解压到网盘」入口并派发 extract 事件', async () => {
    getArchiveList.mockResolvedValue(rootList())
    const wrapper = mountPreview()
    await flushPromises()
    const btn = wrapper.findAll('button').find((b) => b.text().includes('解压到网盘'))
    expect(btn).toBeTruthy()
    await btn.trigger('click')
    expect(wrapper.emitted('extract')).toHaveLength(1)

    const compact = mountPreview({ compact: true, allowExtract: false })
    await flushPromises()
    expect(compact.text()).not.toContain('解压到网盘')
    compact.unmount()
  })
})
