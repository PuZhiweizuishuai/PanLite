import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

vi.mock('@/api/webdav', () => ({
  fetchWebDAV: vi.fn(),
  updateWebDAVEnabled: vi.fn(),
  createWebDAVDevice: vi.fn(),
  renameWebDAVDevice: vi.fn(),
  revokeWebDAVDevice: vi.fn(),
}))

import {
  createWebDAVDevice,
  fetchWebDAV,
  revokeWebDAVDevice,
  updateWebDAVEnabled,
} from '@/api/webdav'
import WebDAVPanel from './WebDAVPanel.vue'

const device = {
  id: 5,
  name: '书房台式机',
  last_used_at: null,
  last_ip: '',
  last_ip_location: '',
  last_user_agent: '',
  created_at: '2026-12-30T10:00:00+08:00',
}

function mountPanel() {
  return mount(WebDAVPanel, { global: { stubs: { teleport: true } } })
}

function buttonByText(wrapper, text) {
  return wrapper.findAll('button').find((btn) => btn.text().includes(text))
}

describe('WebDAVPanel', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fetchWebDAV.mockResolvedValue({ enabled: false, username: 'alice', path: '/webdav', devices: [] })
    updateWebDAVEnabled.mockResolvedValue({
      enabled: true,
      username: 'alice',
      path: '/webdav',
      devices: [],
    })
  })

  afterEach(() => {
    vi.clearAllMocks()
  })

  it('默认关闭，可直接开启 WebDAV 并展示连接信息', async () => {
    const wrapper = mountPanel()
    await flushPromises()
    expect(wrapper.text()).toContain('已关闭')
    expect(buttonByText(wrapper, '添加设备').attributes('disabled')).toBeDefined()

    await wrapper.find('input.toggle').setValue(true)
    await flushPromises()
    expect(updateWebDAVEnabled).toHaveBeenCalledWith(true)
    expect(wrapper.text()).toContain('已开启')
    expect(wrapper.text()).toContain('alice')
    expect(wrapper.text()).toContain('/webdav')
  })

  it('创建后一次性展示专用密码，关闭即清空；可吊销设备', async () => {
    fetchWebDAV.mockResolvedValue({
      enabled: true,
      username: 'alice',
      path: '/webdav',
      devices: [device],
    })
    createWebDAVDevice.mockResolvedValue({
      device: { ...device, id: 6, name: '手机' },
      username: 'alice',
      password: 'plwd_6_secret-token',
    })
    revokeWebDAVDevice.mockResolvedValue({ revoked: true })

    const wrapper = mountPanel()
    await flushPromises()

    await buttonByText(wrapper, '添加设备').trigger('click')
    const nameInput = wrapper.find('.modal input[type="text"]')
    await nameInput.setValue('手机')
    await wrapper.find('.modal form').trigger('submit')
    await flushPromises()

    expect(createWebDAVDevice).toHaveBeenCalledWith({ name: '手机' })
    expect(wrapper.text()).toContain('仅显示这一次')
    expect(wrapper.text()).toContain('plwd_6_secret-token')

    await buttonByText(wrapper, '我已保存，关闭').trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain('plwd_6_secret-token')

    await buttonByText(wrapper, '吊销').trigger('click')
    await buttonByText(wrapper, '吊销凭据').trigger('click')
    await flushPromises()
    expect(revokeWebDAVDevice).toHaveBeenCalledWith(5)
    expect(wrapper.text()).not.toContain('书房台式机')
  })
})