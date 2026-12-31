import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('@/api/system', () => ({
  fetchSystemInfo: vi.fn(),
}))

import { fetchSystemInfo } from '@/api/system'
import { PROJECT_REPO_URL } from '@/utils/project'
import AboutView from './AboutView.vue'

const RouterLinkStub = {
  props: ['to'],
  template: '<a :href="to"><slot /></a>',
}

function mountAbout() {
  return mount(AboutView, {
    global: { stubs: { RouterLink: RouterLinkStub } },
  })
}

describe('AboutView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fetchSystemInfo.mockResolvedValue({
      site_name: 'PanLite',
      site_logo: '',
      version: '0.1.0',
    })
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  it('展示项目介绍、版本、核心能力与开源仓库入口', async () => {
    const wrapper = mountAbout()
    await flushPromises()
    const text = wrapper.text()
    expect(text).toContain('关于我们')
    expect(text).toContain('PanLite')
    expect(text).toContain('v0.1.0')
    expect(text).toContain('核心能力')
    expect(text).toContain('技术栈')

    const repoLinks = wrapper.findAll(`a[href="${PROJECT_REPO_URL}"]`)
    expect(repoLinks.length).toBeGreaterThan(0)
    expect(repoLinks[0].attributes('target')).toBe('_blank')
    expect(repoLinks[0].attributes('rel')).toBe('noopener noreferrer')
  })

  it('未登录时提供返回登录与登录注册入口', async () => {
    const wrapper = mountAbout()
    await flushPromises()
    const back = wrapper.findAll('a').find((a) => a.text().includes('返回登录'))
    expect(back).toBeTruthy()
    expect(back.attributes('href')).toBe('/login')
    const login = wrapper.findAll('a').find((a) => a.text().includes('登录 / 注册'))
    expect(login).toBeTruthy()
    expect(login.attributes('href')).toBe('/login')
  })

  it('系统信息获取失败时仍正常展示默认站点名', async () => {
    fetchSystemInfo.mockRejectedValue(new Error('network'))
    const wrapper = mountAbout()
    await flushPromises()
    expect(wrapper.text()).toContain('PanLite')
    expect(wrapper.find(`a[href="${PROJECT_REPO_URL}"]`).exists()).toBe(true)
  })
})
