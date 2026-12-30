import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'

vi.mock('@/api/files', () => ({
  getPreviewUrl: vi.fn(),
  getThumbnailUrls: vi.fn(),
  getFileContent: vi.fn(),
}))

import { getPreviewUrl, getThumbnailUrls } from '@/api/files'
import PreviewModal from './PreviewModal.vue'

const VIEW_RECT = {
  width: 1000,
  height: 800,
  top: 0,
  left: 0,
  right: 1000,
  bottom: 800,
  x: 0,
  y: 0,
  toJSON: () => ({}),
}

const images = [
  { id: 101, name: 'a.jpg', kind: 'file', size: 1024, has_thumbnail: true },
  { id: 102, name: 'b.jpg', kind: 'file', size: 2048 },
  { id: 103, name: 'c.jpg', kind: 'file', size: 3072 },
]

function previewMeta(id, name) {
  return {
    supported: true,
    mode: 'url',
    kind: 'image',
    name,
    url: `https://example.test/${id}.jpg`,
  }
}

describe('PreviewModal image lightbox', () => {
  beforeEach(() => {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({ ...VIEW_RECT })
    getPreviewUrl.mockImplementation((id) => {
      const file = images.find((item) => item.id === id)
      return Promise.resolve(previewMeta(id, file?.name || 'image.jpg'))
    })
    getThumbnailUrls.mockResolvedValue({
      items: [{ file_id: 101, url: 'https://example.test/thumb-101.jpg' }],
    })
  })

  afterEach(() => {
    vi.clearAllMocks()
    vi.restoreAllMocks()
    document.body.innerHTML = ''
  })

  async function mountOpenModal() {
    const wrapper = mount(PreviewModal, {
      props: { open: true, file: images[0], images },
      global: {
        plugins: [createPinia()],
        directives: { tooltip: {} },
        stubs: { teleport: true },
      },
      attachTo: document.body,
    })
    await flushPromises()
    const img = wrapper.find('[data-viewer-stage] img')
    Object.defineProperty(img.element, 'naturalWidth', { configurable: true, value: 2000 })
    Object.defineProperty(img.element, 'naturalHeight', { configurable: true, value: 1000 })
    await img.trigger('load')
    return wrapper
  }

  it('uses a translucent blurred backdrop instead of an opaque black canvas', async () => {
    const wrapper = await mountOpenModal()
    const html = wrapper.html()
    expect(html).toContain('bg-black/[0.65]')
    expect(html).toContain('backdrop-blur-2xl')
    expect(html).not.toContain('bg-[#0a0c11]')
    wrapper.unmount()
  })

  it('lazily loads thumbnails when the image list expands and navigates on click', async () => {
    const wrapper = await mountOpenModal()
    expect(getThumbnailUrls).not.toHaveBeenCalled()
    expect(wrapper.find('[aria-label="图片列表"]').exists()).toBe(false)

    const previewCallsBefore = getPreviewUrl.mock.calls.length
    const toggle = wrapper.find('button[aria-label="展开图片列表"]')
    expect(toggle.exists()).toBe(true)
    await toggle.trigger('click')
    await flushPromises()
    await flushPromises()

    // 仅对有缩略图的图片请求批量缩略图接口
    expect(getThumbnailUrls).toHaveBeenCalledWith([101])
    expect(getThumbnailUrls).toHaveBeenCalledTimes(1)
    // 列表绝不回退请求 preview-url 加载原图，避免一次拉取大量大图导致卡顿
    expect(getPreviewUrl.mock.calls.length).toBe(previewCallsBefore)

    const panel = wrapper.find('[aria-label="图片列表"]')
    expect(panel.exists()).toBe(true)
    const thumbs = wrapper.findAll('button[aria-label^="查看第"]')
    expect(thumbs).toHaveLength(3)
    expect(thumbs[0].find('img').attributes('src')).toBe('https://example.test/thumb-101.jpg')
    expect(thumbs[0].find('[data-thumb-placeholder]').exists()).toBe(false)
    // 没有缩略图的图片显示图片图标占位
    expect(thumbs[1].find('img').exists()).toBe(false)
    expect(thumbs[1].find('[data-thumb-placeholder]').exists()).toBe(true)
    expect(thumbs[2].find('img').exists()).toBe(false)
    expect(thumbs[2].find('[data-thumb-placeholder]').exists()).toBe(true)

    await thumbs[1].trigger('click')
    expect(wrapper.emitted('navigate')?.[0]?.[0]?.id).toBe(102)

    // 收起列表
    await wrapper.find('button[aria-label="收起图片列表"]').trigger('click')
    expect(wrapper.find('[aria-label="图片列表"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('shows a skeleton only while thumbnails are loading and icons for images without thumbnails', async () => {
    let resolveThumbs
    getThumbnailUrls.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveThumbs = resolve
        }),
    )
    const wrapper = await mountOpenModal()
    await wrapper.find('button[aria-label="展开图片列表"]').trigger('click')
    await flushPromises()

    const pending = wrapper.findAll('button[aria-label^="查看第"]')
    // 有缩略图、请求进行中：骨架占位
    expect(pending[0].find('.animate-pulse').exists()).toBe(true)
    expect(pending[0].find('img').exists()).toBe(false)
    // 没有缩略图：立即显示图片图标占位，不出现骨架也不请求原图
    expect(pending[1].find('.animate-pulse').exists()).toBe(false)
    expect(pending[1].find('[data-thumb-placeholder]').exists()).toBe(true)

    resolveThumbs({ items: [{ file_id: 101, url: 'https://example.test/thumb-101.jpg' }] })
    await flushPromises()
    await flushPromises()
    const loaded = wrapper.findAll('button[aria-label^="查看第"]')
    expect(loaded[0].find('img').attributes('src')).toBe('https://example.test/thumb-101.jpg')
    expect(loaded[0].find('.animate-pulse').exists()).toBe(false)
    wrapper.unmount()
  })

  it('shows icon placeholders without preview-url fallback when thumbnail request fails', async () => {
    getThumbnailUrls.mockRejectedValueOnce(new Error('thumbnail service unavailable'))
    const wrapper = await mountOpenModal()
    const previewCallsBefore = getPreviewUrl.mock.calls.length

    await wrapper.find('button[aria-label="展开图片列表"]').trigger('click')
    await flushPromises()
    await flushPromises()

    expect(getPreviewUrl.mock.calls.length).toBe(previewCallsBefore)
    const thumbs = wrapper.findAll('button[aria-label^="查看第"]')
    expect(thumbs).toHaveLength(3)
    expect(thumbs[0].find('[data-thumb-placeholder]').exists()).toBe(true)
    expect(thumbs[1].find('[data-thumb-placeholder]').exists()).toBe(true)
    expect(thumbs[2].find('[data-thumb-placeholder]').exists()).toBe(true)

    // 收起后再次展开会重试未成功的缩略图
    await wrapper.find('button[aria-label="收起图片列表"]').trigger('click')
    await wrapper.find('button[aria-label="展开图片列表"]').trigger('click')
    await flushPromises()
    await flushPromises()
    expect(getThumbnailUrls).toHaveBeenCalledTimes(2)
    const retried = wrapper.findAll('button[aria-label^="查看第"]')
    expect(retried[0].find('img').attributes('src')).toBe('https://example.test/thumb-101.jpg')
    expect(retried[0].find('[data-thumb-placeholder]').exists()).toBe(false)
    expect(retried[1].find('[data-thumb-placeholder]').exists()).toBe(true)
    wrapper.unmount()
  })
})
