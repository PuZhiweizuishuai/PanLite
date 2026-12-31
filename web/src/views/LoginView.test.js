import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('vue-router', () => ({
  useRoute: () => ({ query: {} }),
  useRouter: () => ({ replace: vi.fn(), push: vi.fn() }),
}))

vi.mock('@/api/system', () => ({
  fetchSystemInfo: vi.fn(),
}))

vi.mock('@/api/auth', () => ({
  resetPassword: vi.fn(),
  sendLoginEmailCode: vi.fn(),
  sendPasswordResetCode: vi.fn(),
}))

import { fetchSystemInfo } from '@/api/system'
import { PROJECT_REPO_URL } from '@/utils/project'
import LoginView from './LoginView.vue'

const RouterLinkStub = {
  props: ['to'],
  template: '<a :href="to"><slot /></a>',
}

describe('LoginView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fetchSystemInfo.mockResolvedValue({
      site_name: 'PanLite',
      site_logo: '',
      version: '0.1.0',
      register_mode: 'open',
      invite_required: false,
      password_min_length: 8,
      mail_enabled: false,
    })
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  it('登录 / 注册页底部提供关于我们与开源项目入口', async () => {
    const wrapper = mount(LoginView, {
      global: { stubs: { RouterLink: RouterLinkStub } },
    })
    await flushPromises()

    const aboutLink = wrapper.findAll('a').find((a) => a.text().includes('关于我们'))
    expect(aboutLink).toBeTruthy()
    expect(aboutLink.attributes('href')).toBe('/about')

    const repoLink = wrapper
      .findAll('a')
      .find((a) => a.text().includes('开源项目') && a.attributes('href') === PROJECT_REPO_URL)
    expect(repoLink).toBeTruthy()
    expect(repoLink.attributes('target')).toBe('_blank')
    expect(repoLink.attributes('rel')).toBe('noopener noreferrer')
  })
})
