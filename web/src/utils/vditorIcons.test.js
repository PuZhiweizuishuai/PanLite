import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const SPRITE = '<svg><defs><symbol id="vditor-icon-bold"></symbol></defs></svg>'

async function loadModule() {
  vi.resetModules()
  return import('./vditorIcons')
}

/**
 * 拦截 document.head.appendChild 的 <script> 注入，模拟浏览器加载图标脚本：
 * outcome = 'load' 时向 body 写入雪碧图并触发 onload，'error' 时触发 onerror。
 */
function stubIconScript({ outcome = 'load' } = {}) {
  const appended = []
  const originalAppend = document.head.appendChild.bind(document.head)
  vi.spyOn(document.head, 'appendChild').mockImplementation((node) => {
    const result = originalAppend(node)
    if (node?.tagName === 'SCRIPT') {
      appended.push(node)
      queueMicrotask(() => {
        if (outcome === 'load') {
          document.body.insertAdjacentHTML('afterbegin', SPRITE)
          node.onload?.()
        } else {
          node.onerror?.()
        }
      })
    }
    return result
  })
  return appended
}

beforeEach(() => {
  document.head.innerHTML = ''
  document.body.innerHTML = ''
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('ensureVditorIcons', () => {
  it('默认以本地 /vditor 外链脚本加载图标（不再注入内联脚本），重复调用不重复加载', async () => {
    const appended = stubIconScript()
    const { ensureVditorIcons } = await loadModule()

    await expect(ensureVditorIcons()).resolves.toBe(true)
    expect(appended).toHaveLength(1)
    expect(appended[0].getAttribute('src')).toBe('/vditor/dist/js/icons/ant.js')
    expect(appended[0].id).toBe('vditorIconScript')
    expect(document.getElementById('vditor-icon-bold')).not.toBeNull()

    await expect(ensureVditorIcons('/vditor')).resolves.toBe(true)
    expect(appended).toHaveLength(1)
  })

  it('传入 CDN 地址时从对应 CDN 加载图标脚本（自动去掉末尾斜杠）', async () => {
    const appended = stubIconScript()
    const { ensureVditorIcons } = await loadModule()

    await expect(ensureVditorIcons('https://unpkg.com/vditor@4.0.1/')).resolves.toBe(true)
    expect(appended).toHaveLength(1)
    expect(appended[0].getAttribute('src')).toBe(
      'https://unpkg.com/vditor@4.0.1/dist/js/icons/ant.js',
    )
  })

  it('vditor.destroy() 移除标记元素后，再次调用会补回标记且不重复加载脚本', async () => {
    const appended = stubIconScript()
    const { ensureVditorIcons } = await loadModule()

    await ensureVditorIcons('/vditor')
    // 模拟 vditor.destroy() 中的 document.getElementById('vditorIconScript').remove()
    document.getElementById('vditorIconScript').remove()
    expect(document.getElementById('vditorIconScript')).toBeNull()

    await expect(ensureVditorIcons('/vditor')).resolves.toBe(true)
    const marker = document.getElementById('vditorIconScript')
    expect(marker).not.toBeNull()
    expect(marker.tagName.toLowerCase()).toBe('span')
    expect(appended).toHaveLength(1)
  })

  it('页面已存在雪碧图（如 Vditor.preview 已加载）时不再加载脚本，仅补回标记', async () => {
    document.body.innerHTML = SPRITE
    const appended = stubIconScript()
    const { ensureVditorIcons } = await loadModule()

    await expect(ensureVditorIcons('/vditor')).resolves.toBe(true)
    expect(appended).toHaveLength(0)
    expect(document.getElementById('vditorIconScript')).not.toBeNull()
  })

  it('图标脚本加载失败时返回 false、不写标记，后续调用可重试', async () => {
    stubIconScript({ outcome: 'error' })
    const warnSpy = vi.spyOn(console, 'warn').mockImplementation(() => {})
    const { ensureVditorIcons } = await loadModule()

    await expect(ensureVditorIcons('/vditor')).resolves.toBe(false)
    expect(document.getElementById('vditorIconScript')).toBeNull()
    expect(document.getElementById('vditor-icon-bold')).toBeNull()

    // 第二次加载成功
    document.head.appendChild.mockRestore()
    const appended = stubIconScript()
    await expect(ensureVditorIcons('/vditor')).resolves.toBe(true)
    expect(appended).toHaveLength(1)
    expect(document.getElementById('vditorIconScript')).not.toBeNull()
    warnSpy.mockRestore()
  })
})
