import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import AppPagination from './AppPagination.vue'

// jsdom 的 matchMedia 恒为 false；这里模拟宽屏，让页码按钮可见
beforeEach(() => {
  vi.stubGlobal(
    'matchMedia',
    vi.fn((query) => ({
      matches: query === '(min-width: 640px)',
      media: query,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      addListener: vi.fn(),
      removeListener: vi.fn(),
    })),
  )
})

function mountBar(props = {}) {
  return mount(AppPagination, {
    props: { page: 1, pageSize: 20, total: 500, ...props },
  })
}

function pageButtons(wrapper) {
  return wrapper.findAll('button').filter((b) => /^\d+$/.test(b.text().trim()))
}

describe('AppPagination', () => {
  it('total 为 0 且只有一页时整体隐藏', () => {
    const wrapper = mountBar({ total: 0 })
    expect(wrapper.find('div').exists()).toBe(false)
  })

  it('展示总数；单页时不渲染翻页按钮', () => {
    const wrapper = mountBar({ total: 10 })
    expect(wrapper.text()).toContain('共 10 项')
    expect(pageButtons(wrapper)).toHaveLength(0)
  })

  it('总页数 > 7 时页码槽位恒为 7，翻页不改变槽位数量', async () => {
    const wrapper = mountBar({ total: 2000, pageSize: 20 }) // 100 页
    const count = () => pageButtons(wrapper).length + wrapper.findAll('span[aria-hidden]').length
    expect(count()).toBe(7)
    await wrapper.setProps({ page: 50 })
    expect(count()).toBe(7)
    await wrapper.setProps({ page: 100 })
    expect(count()).toBe(7)
  })

  it('点击页码触发 change，点击当前页不触发', async () => {
    const wrapper = mountBar({ total: 2000, pageSize: 20, page: 3 })
    const target = pageButtons(wrapper).find((b) => b.text().trim() === '5')
    await target.trigger('click')
    expect(wrapper.emitted('change')).toEqual([[{ page: 5, pageSize: 20 }]])

    const current = pageButtons(wrapper).find((b) => b.text().trim() === '3')
    await current.trigger('click')
    expect(wrapper.emitted('change')).toHaveLength(1)
  })

  it('首页禁用上一页，末页禁用下一页', async () => {
    const wrapper = mountBar({ total: 100, pageSize: 20, page: 1 })
    expect(wrapper.find('button[aria-label="上一页"]').attributes('disabled')).toBeDefined()
    await wrapper.setProps({ page: 5 })
    expect(wrapper.find('button[aria-label="下一页"]').attributes('disabled')).toBeDefined()
  })

  it('跳页：回车提交并收敛越界页码，非数字被过滤', async () => {
    const wrapper = mountBar({ total: 2000, pageSize: 20 }) // 100 页
    const input = wrapper.find('input[aria-label="跳转到指定页"]')
    await input.setValue('a1b2')
    expect(input.element.value).toBe('12')
    await input.trigger('keyup.enter')
    expect(wrapper.emitted('change')).toEqual([[{ page: 12, pageSize: 20 }]])
    expect(input.element.value).toBe('')

    await input.setValue('999')
    await input.trigger('keyup.enter')
    expect(wrapper.emitted('change')[1]).toEqual([{ page: 100, pageSize: 20 }])

    await input.setValue('')
    await input.trigger('keyup.enter')
    expect(wrapper.emitted('change')).toHaveLength(2)
  })

  it('disabled 时点击页码与跳页均不触发', async () => {
    const wrapper = mountBar({ total: 2000, pageSize: 20, disabled: true })
    const target = pageButtons(wrapper).find((b) => b.text().trim() === '2')
    await target.trigger('click')
    const input = wrapper.find('input[aria-label="跳转到指定页"]')
    await input.setValue('5')
    await input.trigger('keyup.enter')
    expect(wrapper.emitted('change')).toBeUndefined()
  })

  it('切换每页条数回到第 1 页', async () => {
    const wrapper = mountBar({ total: 2000, pageSize: 50, pageSizeOptions: [20, 50, 100] })
    const select = wrapper.find('select')
    await select.setValue('100')
    expect(wrapper.emitted('change')).toEqual([[{ page: 1, pageSize: 100 }]])
  })

  it('compact 模式收起页码，仅保留页码指示与跳页输入', () => {
    const wrapper = mountBar({ total: 2000, pageSize: 20, compact: true, showTotal: false })
    expect(pageButtons(wrapper)).toHaveLength(0)
    expect(wrapper.text()).toContain('1 / 100')
    expect(wrapper.find('input[aria-label="跳转到指定页"]').exists()).toBe(true)
  })

  it('接口返回的 totalPages 优先于 total / pageSize 计算', () => {
    const wrapper = mountBar({
      total: 10,
      pageSize: 20,
      totalPages: 9,
      compact: true,
      showTotal: false,
    })
    expect(wrapper.text()).toContain('1 / 9')
  })
})
