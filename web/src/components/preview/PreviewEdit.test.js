/* eslint-disable vue/one-component-per-file */
import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, h } from 'vue'

const editorState = vi.hoisted(() => ({ value: 'hello edited', dirty: true }))

vi.mock('@/api/files', () => ({
  getPreviewUrl: vi.fn(),
  getFileContent: vi.fn(),
  updateFileContent: vi.fn(),
  getThumbnailUrls: vi.fn(),
}))
vi.mock('@/api/storage', () => ({
  getMountPreviewUrl: vi.fn(),
  getMountContent: vi.fn(),
  saveMountContent: vi.fn(),
}))
vi.mock('@/components/preview/MarkdownView.vue', () => ({
  default: defineComponent({
    props: { content: String, format: String, language: String },
    setup(props) {
      return () => h('div', { 'data-testid': 'md-view' }, props.content)
    },
  }),
}))
vi.mock('@/components/preview/TextFileEditor.vue', () => ({
  default: defineComponent({
    props: { value: String, format: String, language: String, fileName: String },
    emits: ['change', 'ready'],
    setup(props, { expose }) {
      expose({ getValue: () => editorState.value, isDirty: () => editorState.dirty })
      return () => h('div', { 'data-testid': 'text-editor' }, props.value)
    },
  }),
}))

import { getFileContent, getPreviewUrl, updateFileContent } from '@/api/files'
import { getMountContent, getMountPreviewUrl, saveMountContent } from '@/api/storage'
import PreviewModal from './PreviewModal.vue'

function mountModal(props = {}) {
  return mount(PreviewModal, {
    props: {
      open: true,
      file: { id: 1, name: 'notes.txt', kind: 'file', size: 5 },
      images: [],
      ...props,
    },
    global: {
      plugins: [createPinia()],
      directives: { tooltip: {} },
      stubs: { teleport: true },
    },
    attachTo: document.body,
  })
}

afterEach(() => {
  vi.clearAllMocks()
  document.body.innerHTML = ''
  editorState.value = 'hello edited'
  editorState.dirty = true
})

describe('PreviewModal text online editing', () => {
  it('shows edit button beside download for text files and saves via PUT /files/:id/content', async () => {
    getPreviewUrl.mockResolvedValue({
      supported: true,
      mode: 'api',
      kind: 'text',
      name: 'notes.txt',
      size: 5,
    })
    getFileContent.mockResolvedValue({
      file_id: 1,
      name: 'notes.txt',
      kind: 'text',
      language: 'plaintext',
      size: 5,
      content: 'hello',
    })
    updateFileContent.mockResolvedValue({
      id: 1,
      name: 'notes.txt',
      size: 12,
      sha256: 'new-sha',
      updated_at: '2026-12-30T10:00:00Z',
    })
    const wrapper = mountModal()
    await flushPromises()

    const downloadBtn = wrapper.find('button[title="下载"]')
    const editBtn = wrapper.find('button[title="编辑"]')
    expect(downloadBtn.exists()).toBe(true)
    expect(editBtn.exists()).toBe(true)
    expect(editBtn.element.nextElementSibling).toBe(downloadBtn.element)

    await editBtn.trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-testid="text-editor"]').exists()).toBe(true)

    await wrapper.find('button[title="保存（Ctrl+S）"]').trigger('click')
    await flushPromises()
    expect(updateFileContent).toHaveBeenCalledWith(1, 'hello edited')
    expect(wrapper.find('[data-testid="text-editor"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="md-view"]').text()).toBe('hello edited')
    const saved = wrapper.emitted('saved')
    expect(saved).toBeTruthy()
    expect(saved[0][0]).toMatchObject({ id: 1, size: 12, sha256: 'new-sha' })
    wrapper.unmount()
  })

  it('saves mount-space text files via PUT /storages/:id/content and keeps size in sync', async () => {
    getMountPreviewUrl.mockResolvedValue({
      supported: true,
      mode: 'api',
      kind: 'markdown',
      name: 'readme.md',
    })
    getMountContent.mockResolvedValue({
      name: 'readme.md',
      kind: 'markdown',
      language: 'markdown',
      size: 5,
      content: '# old',
    })
    saveMountContent.mockResolvedValue({
      policy_id: 9,
      path: 'readme.md',
      name: 'readme.md',
      size: 12,
    })
    const wrapper = mountModal({
      policyId: 9,
      file: { name: 'readme.md', path: 'readme.md', kind: 'file' },
    })
    await flushPromises()
    await wrapper.find('button[title="编辑"]').trigger('click')
    await flushPromises()
    await wrapper.find('button[title="保存（Ctrl+S）"]').trigger('click')
    await flushPromises()
    expect(saveMountContent).toHaveBeenCalledWith(9, 'readme.md', 'hello edited')
    const saved = wrapper.emitted('saved')
    expect(saved?.[0][0]).toMatchObject({ policy_id: 9, path: 'readme.md', size: 12, mount: true })
    wrapper.unmount()
  })

  it('hides edit button when editing is disallowed or the file type is not editable', async () => {
    getPreviewUrl.mockResolvedValue({
      supported: true,
      mode: 'api',
      kind: 'text',
      name: 'notes.txt',
      size: 5,
    })
    getFileContent.mockResolvedValue({
      file_id: 1,
      name: 'notes.txt',
      kind: 'text',
      language: 'plaintext',
      size: 5,
      content: 'hello',
    })
    const readonly = mountModal({ allowEdit: false })
    await flushPromises()
    expect(readonly.find('button[title="编辑"]').exists()).toBe(false)
    readonly.unmount()

    getPreviewUrl.mockResolvedValue({
      supported: true,
      mode: 'api',
      kind: 'image',
      name: 'notes.txt',
      size: 5,
    })
    const nonText = mountModal()
    await flushPromises()
    // 非文本类型不会请求 content，也不会出现编辑按钮
    expect(nonText.find('button[title="编辑"]').exists()).toBe(false)
    nonText.unmount()
  })
})
