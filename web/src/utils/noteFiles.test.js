import { describe, expect, it } from 'vitest'
import { extractNoteFileIds, mergeNoteFileRefs } from './noteFiles'

const BASE = '/api/v1/notes'

function attachUrl(id) {
  return `${BASE}/attachments/${id}?uid=1&sig=abc`
}

function driveUrl(id) {
  return `${BASE}/files/${id}?uid=1&sig=xyz`
}

describe('extractNoteFileIds', () => {
  it('识别便签附件与网盘引用文件的 Markdown 链接（图片与普通链接）', () => {
    const md = [
      `# 周报`,
      `![截图.png](${attachUrl(11)})`,
      `[产品图.png](${driveUrl(22)})`,
      `[周报\\[草稿\\].txt](${driveUrl(22)})`,
      `[说明.txt](${attachUrl(33)})`,
    ].join('\n\n')
    expect(extractNoteFileIds(md)).toEqual([11, 22, 33])
  })

  it('按首次出现顺序去重，忽略外部链接与普通站内链接', () => {
    const md = [
      `![a](https://example.com/a.png)`,
      `[b](${driveUrl(5)})`,
      `[c](/files?parent_id=5)`,
      `![d](${attachUrl(2)})`,
      `[e](${driveUrl(5)})`,
    ].join('\n')
    expect(extractNoteFileIds(md)).toEqual([5, 2])
  })

  it('非字符串或空内容返回空列表', () => {
    expect(extractNoteFileIds('')).toEqual([])
    expect(extractNoteFileIds(null)).toEqual([])
    expect(extractNoteFileIds(undefined)).toEqual([])
  })
})

describe('mergeNoteFileRefs', () => {
  it('按引用顺序合并元数据，失效引用保留占位项', () => {
    const ids = [9, 3]
    const items = [{ id: 3, name: '报告.pdf', size: 1024, available: true }]
    const merged = mergeNoteFileRefs(ids, items)
    expect(merged).toHaveLength(2)
    expect(merged[0]).toMatchObject({ id: 9, available: false, name: '文件 #9' })
    expect(merged[1]).toMatchObject({ id: 3, available: true, name: '报告.pdf' })
  })
})
