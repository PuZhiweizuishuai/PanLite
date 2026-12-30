import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import ImagePreview from './ImagePreview.vue'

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

function mountViewer(props = {}) {
  return mount(ImagePreview, {
    props: {
      src: 'https://example.test/photo.jpg',
      name: 'photo.jpg',
      ...props,
    },
    global: { directives: { tooltip: {} } },
    attachTo: document.body,
  })
}

async function loadImage(wrapper, { width = 2000, height = 1000 } = {}) {
  const img = wrapper.find('img')
  Object.defineProperty(img.element, 'naturalWidth', { configurable: true, value: width })
  Object.defineProperty(img.element, 'naturalHeight', { configurable: true, value: height })
  await img.trigger('load')
  return img
}

function findButton(wrapper, label) {
  return wrapper.find(`button[aria-label="${label}"]`)
}

describe('ImagePreview viewer', () => {
  beforeEach(() => {
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({ ...VIEW_RECT })
  })

  afterEach(() => {
    vi.restoreAllMocks()
    document.body.innerHTML = ''
  })

  it('shows loading state then fits image into the stage', async () => {
    const wrapper = mountViewer()
    expect(wrapper.text()).toContain('正在加载图片')

    const img = await loadImage(wrapper)
    // 2000×1000 放进 1000×800 → 适应倍率 0.5 → 50%
    expect(wrapper.text()).toContain('50%')
    expect(img.attributes('style')).toContain('scale(0.5)')
    expect(wrapper.emitted('loaded')?.[0]?.[0]).toEqual({ width: 2000, height: 1000 })
    wrapper.unmount()
  })

  it('zooms in / out with the toolbar buttons', async () => {
    const wrapper = mountViewer()
    await loadImage(wrapper)

    await findButton(wrapper, '放大').trigger('click')
    expect(wrapper.text()).toContain('67%') // 0.5 → 0.67

    await findButton(wrapper, '缩小').trigger('click')
    expect(wrapper.text()).toContain('50%')

    await findButton(wrapper, '实际大小').trigger('click')
    expect(wrapper.text()).toContain('100%')
    wrapper.unmount()
  })

  it('rotates, flips and resets the image', async () => {
    const wrapper = mountViewer()
    const img = await loadImage(wrapper)

    await findButton(wrapper, '顺时针旋转').trigger('click')
    expect(img.attributes('style')).toContain('rotate(90deg)')
    // 旋转 90° 后仍保持适应：1000×2000 放进 1000×800 → 0.4 → 40%
    expect(wrapper.text()).toContain('40%')

    await findButton(wrapper, '水平翻转').trigger('click')
    expect(img.attributes('style')).toContain('scaleX(-1)')

    await findButton(wrapper, '还原').trigger('click')
    expect(img.attributes('style')).toContain('rotate(0deg)')
    expect(img.attributes('style')).toContain('scaleX(1)')
    expect(wrapper.text()).toContain('50%')
    wrapper.unmount()
  })

  it('double-clicks to toggle between fit and actual size', async () => {
    const wrapper = mountViewer()
    await loadImage(wrapper)
    const stage = wrapper.find('[data-viewer-stage]')

    await stage.trigger('dblclick', { clientX: 500, clientY: 400 })
    expect(wrapper.text()).toContain('100%')

    await stage.trigger('dblclick', { clientX: 500, clientY: 400 })
    expect(wrapper.text()).toContain('50%')
    wrapper.unmount()
  })

  it('zooms with the mouse wheel anchored at the pointer', async () => {
    const wrapper = mountViewer()
    await loadImage(wrapper)

    const wheel = new WheelEvent('wheel', {
      deltaY: -100,
      clientX: 750,
      clientY: 400,
      bubbles: true,
      cancelable: true,
    })
    wrapper.find('[data-viewer-stage]').element.dispatchEvent(wheel)
    await wrapper.vm.$nextTick()

    const percent = Number(wrapper.text().match(/(\d+)%/)?.[1] || 0)
    expect(percent).toBeGreaterThan(50)
    expect(wheel.defaultPrevented).toBe(true)
    wrapper.unmount()
  })

  it('navigates with prev / next buttons when nav is enabled', async () => {
    const wrapper = mountViewer({ nav: true })
    await loadImage(wrapper)

    await findButton(wrapper, '上一张').trigger('click')
    await findButton(wrapper, '下一张').trigger('click')
    expect(wrapper.emitted('prev')).toHaveLength(1)
    expect(wrapper.emitted('next')).toHaveLength(1)
    wrapper.unmount()
  })

  it('shows error state and retries', async () => {
    const wrapper = mountViewer()
    await wrapper.find('img').trigger('error')

    expect(wrapper.text()).toContain('图片加载失败')
    const retryBtn = wrapper.findAll('button').find((btn) => btn.text().includes('重新加载'))
    await retryBtn.trigger('click')
    expect(wrapper.emitted('retry')).toHaveLength(1)
    wrapper.unmount()
  })

  it('shows pointer cursor on operation buttons', async () => {
    const wrapper = mountViewer({ nav: true })
    await loadImage(wrapper)

    expect(findButton(wrapper, '放大').classes()).toContain('cursor-pointer')
    expect(findButton(wrapper, '顺时针旋转').classes()).toContain('cursor-pointer')
    expect(findButton(wrapper, '上一张').classes()).toContain('cursor-pointer')
    wrapper.unmount()
  })

  it('expands / collapses the image list and selects a thumbnail', async () => {
    const gallery = [
      { id: 1, name: 'a.jpg', url: 'https://example.test/a.jpg' },
      { id: 2, name: 'b.jpg', url: '' },
      { id: 3, name: 'c.jpg', url: 'https://example.test/c.jpg' },
    ]
    const wrapper = mountViewer({ nav: true, gallery, activeId: 1 })
    await loadImage(wrapper)

    const toggle = findButton(wrapper, '展开图片列表')
    expect(toggle.exists()).toBe(true)
    expect(toggle.classes()).toContain('cursor-pointer')
    await toggle.trigger('click')
    expect(wrapper.emitted('toggle-list')).toHaveLength(1)
    // 折叠状态不渲染缩略图面板
    expect(wrapper.find('[aria-label="图片列表"]').exists()).toBe(false)

    await wrapper.setProps({ listOpen: true })
    const panel = wrapper.find('[aria-label="图片列表"]')
    expect(panel.exists()).toBe(true)
    const thumbs = wrapper.findAll('button[aria-label^="查看第"]')
    expect(thumbs).toHaveLength(3)
    expect(thumbs[0].attributes('data-active')).toBe('true')
    expect(thumbs[1].classes()).toContain('cursor-pointer')

    await thumbs[1].trigger('click')
    expect(wrapper.emitted('select')).toEqual([[2]])
    // 点击当前图片不重复触发
    await thumbs[0].trigger('click')
    expect(wrapper.emitted('select')).toHaveLength(1)

    // 键盘 L 切换列表
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'l' }))
    expect(wrapper.emitted('toggle-list')).toHaveLength(2)

    await wrapper.setProps({ listOpen: false })
    expect(wrapper.find('[aria-label="图片列表"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('compact mode emits open-full on click', async () => {
    const wrapper = mountViewer({ compact: true })
    await wrapper.find('.group').trigger('click')
    expect(wrapper.emitted('open-full')).toHaveLength(1)
    wrapper.unmount()
  })
})
