import { describe, expect, it } from 'vitest'
import { mount } from '@vue/test-utils'
import Icon from './Icon.vue'

describe('Icon', () => {
  it('renders inline svg paths for a known icon', () => {
    const wrapper = mount(Icon, { props: { name: 'folder', size: 18 } })
    const svg = wrapper.find('svg')
    expect(svg.exists()).toBe(true)
    expect(svg.attributes('width')).toBe('18')
    expect(wrapper.findAll('path').length).toBeGreaterThan(0)
  })

  it('renders an empty svg for an unknown icon', () => {
    const wrapper = mount(Icon, { props: { name: 'not-exist' } })
    expect(wrapper.find('svg').exists()).toBe(true)
    expect(wrapper.findAll('path')).toHaveLength(0)
  })
})
