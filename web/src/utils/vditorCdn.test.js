import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/api/system', () => ({ fetchSystemInfo: vi.fn() }))

const SPRITE = '<svg><defs><symbol id="vditor-icon-bold"></symbol></defs></svg>'
const UNPKG = 'https://unpkg.com/vditor@4.0.1'

async function loadModules() {
  vi.resetModules()
  const system = await import('@/api/system')
  const cdn = await import('./vditorCdn')
  return { fetchSystemInfo: system.fetchSystemInfo, cdn }
}

function stubIconScript() {
  const appended = []
  const originalAppend = document.head.appendChild.bind(document.head)
  vi.spyOn(document.head, 'appendChild').mockImplementation((node) => {
    const result = originalAppend(node)
    if (node?.tagName === 'SCRIPT') {
      appended.push(node)
      queueMicrotask(() => {
        document.body.insertAdjacentHTML('afterbegin', SPRITE)
        node.onload?.()
      })
    }
    return result
  })
  return appended
}

beforeEach(() => {
  document.head.innerHTML = ''
  document.body.innerHTML = ''
  vi.clearAllMocks()
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('vditorCdn', () => {
  it('常量：版本号来自构建期注入，unpkg 地址与版本号一致', async () => {
    const { cdn } = await loadModules()
    expect(cdn.LOCAL_VDITOR_CDN).toBe('/vditor')
    expect(cdn.VDITOR_VERSION).toBe('4.0.1')
    expect(cdn.UNPKG_VDITOR_CDN).toBe('https://unpkg.com/vditor@4.0.1')
  })

  it('normalizeVditorCdn：仅接受站内路径或 http(s) 地址，其余回退本地自托管', async () => {
    const { cdn } = await loadModules()
    expect(cdn.normalizeVditorCdn('')).toBe('/vditor')
    expect(cdn.normalizeVditorCdn('   ')).toBe('/vditor')
    expect(cdn.normalizeVditorCdn('/vditor/')).toBe('/vditor')
    expect(cdn.normalizeVditorCdn(`${UNPKG}/`)).toBe(UNPKG)
    // 旧版本 unpkg 地址自动归一到当前内置 Vditor 版本（升级后无需手动改数据库）
    expect(cdn.normalizeVditorCdn('https://unpkg.com/vditor@3.11.3')).toBe(UNPKG)
    expect(cdn.normalizeVditorCdn('http://192.168.1.10:8080/vditor ')).toBe(
      'http://192.168.1.10:8080/vditor',
    )
    expect(cdn.normalizeVditorCdn('javascript:alert(1)')).toBe('/vditor')
    expect(cdn.normalizeVditorCdn('//evil.example/vditor')).toBe('/vditor')
    expect(cdn.normalizeVditorCdn('ftp://example.com/vditor')).toBe('/vditor')
  })

  it('loadVditorCdn 读取 /system/info 的 vditor_cdn 并只请求一次', async () => {
    const { fetchSystemInfo, cdn } = await loadModules()
    fetchSystemInfo.mockResolvedValue({ vditor_cdn: UNPKG })

    expect(cdn.getVditorCdn()).toBe('/vditor')
    await expect(cdn.loadVditorCdn()).resolves.toBe(UNPKG)
    expect(cdn.getVditorCdn()).toBe(UNPKG)
    await cdn.loadVditorCdn()
    expect(fetchSystemInfo).toHaveBeenCalledTimes(1)
  })

  it('loadVditorCdn 请求失败时回退本地，并可再次重试', async () => {
    const { fetchSystemInfo, cdn } = await loadModules()
    fetchSystemInfo
      .mockRejectedValueOnce(new Error('network'))
      .mockResolvedValueOnce({ vditor_cdn: UNPKG })

    await expect(cdn.loadVditorCdn()).resolves.toBe('/vditor')
    expect(cdn.getVditorCdn()).toBe('/vditor')
    await expect(cdn.loadVditorCdn()).resolves.toBe(UNPKG)
    expect(fetchSystemInfo).toHaveBeenCalledTimes(2)
  })

  it('setVditorCdn 可立即切换并规范化；prepareVditor 按当前 CDN 预载图标脚本', async () => {
    const { fetchSystemInfo, cdn } = await loadModules()
    fetchSystemInfo.mockResolvedValue({ vditor_cdn: UNPKG })
    const appended = stubIconScript()

    await expect(cdn.prepareVditor()).resolves.toBe(UNPKG)
    expect(appended).toHaveLength(1)
    expect(appended[0].getAttribute('src')).toBe(`${UNPKG}/dist/js/icons/ant.js`)
    expect(document.getElementById('vditorIconScript')).not.toBeNull()

    expect(cdn.setVditorCdn('/vditor/')).toBe('/vditor')
    expect(cdn.getVditorCdn()).toBe('/vditor')
    expect(cdn.setVditorCdn('')).toBe('/vditor')
  })
})
