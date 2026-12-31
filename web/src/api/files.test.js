import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { setAccessToken } from './http'
import { getActivePrivacyToken, resetPrivacySession, setPrivacySession } from './privacyToken'
import { downloadFile, downloadZip } from './files'

function jsonErrorResponse(status, code, message) {
  return new Response(JSON.stringify({ code, message, data: null }), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

describe('api/files 下载鉴权', () => {
  let fetchMock

  beforeEach(() => {
    resetPrivacySession()
    setAccessToken('access-token')
    fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    vi.stubGlobal('URL', {
      ...URL,
      createObjectURL: vi.fn(() => 'blob:mock'),
      revokeObjectURL: vi.fn(),
    })
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    resetPrivacySession()
    setAccessToken('')
  })

  it('下载隐私空间文件时携带 X-Privacy-Token 与 Bearer', async () => {
    setPrivacySession({
      unlock_token: '1:22:3:1000:2000000000.sig',
      file_id: 22,
      folder_id: 22,
      expires_at: new Date(Date.now() + 15 * 60 * 1000).toISOString(),
    })
    fetchMock.mockResolvedValue(
      new Response('file-data', {
        status: 200,
        headers: {
          'Content-Type': 'application/octet-stream',
          'Content-Disposition': 'attachment; filename="secret.png"',
        },
      }),
    )

    await downloadFile({ id: 101, name: 'secret.png' })

    expect(fetchMock).toHaveBeenCalledTimes(1)
    const [url, options] = fetchMock.mock.calls[0]
    expect(url).toBe('/api/v1/files/101/download')
    expect(options.headers.get('Authorization')).toBe('Bearer access-token')
    expect(options.headers.get('X-Privacy-Token')).toBe('1:22:3:1000:2000000000.sig')
  })

  it('打包下载请求同样携带 X-Privacy-Token', async () => {
    setPrivacySession({
      unlock_token: '1:22:3:1000:2000000000.sig',
      file_id: 22,
      folder_id: 22,
      expires_at: new Date(Date.now() + 15 * 60 * 1000).toISOString(),
    })
    fetchMock.mockResolvedValue(
      new Response('zip-data', {
        status: 200,
        headers: { 'Content-Type': 'application/zip' },
      }),
    )

    await downloadZip([101, 102])

    const [, options] = fetchMock.mock.calls[0]
    expect(options.method).toBe('POST')
    expect(options.headers.get('Authorization')).toBe('Bearer access-token')
    expect(options.headers.get('X-Privacy-Token')).toBe('1:22:3:1000:2000000000.sig')
  })

  it('响应头滑动续期时更新本地隐私令牌', async () => {
    setPrivacySession({
      unlock_token: 'old-token',
      file_id: 22,
      folder_id: 22,
      expires_at: new Date(Date.now() + 2 * 60 * 1000).toISOString(),
    })
    const exp = Math.floor(Date.now() / 1000) + 1800
    const renewed = `1:22:3:${Math.floor(Date.now() / 1000)}:${exp}.sig`
    fetchMock.mockResolvedValue(
      new Response('file-data', {
        status: 200,
        headers: { 'Content-Type': 'application/octet-stream', 'X-Privacy-Token': renewed },
      }),
    )

    await downloadFile({ id: 101, name: 'secret.png' })

    expect(getActivePrivacyToken()).toBe(renewed)
  })

  it('失败时抛出后端业务错误信息（70001 隐私空间未解锁）', async () => {
    fetchMock.mockResolvedValue(jsonErrorResponse(403, 70001, '隐私空间未解锁'))

    await expect(downloadFile({ id: 101, name: 'secret.png' })).rejects.toThrow('隐私空间未解锁')
  })
})
