/**
 * 便签内引用文件解析（docs/05 §5）：识别 Markdown 中指向便签附件 / 网盘引用文件稳定签名地址的链接。
 * - 便签本地上传附件：/api/v1/notes/attachments/:id?uid=&sig=
 * - 从网盘引入文件：/api/v1/notes/files/:id?uid=&sig=
 * 同一文件被多次引用时只保留首次出现的顺序，供编辑区「引用文件」栏按序展示。
 */

const NOTE_FILE_LINK_RE =
  /!?\[(?:\\.|[^\]\\])*\]\(\s*\/api\/v1\/notes\/(?:attachments|files)\/(\d+)\?[^)\s]*\)/g

/** 从 Markdown 内容中提取被引用的文件 ID 列表（去重、保持首次出现顺序）。 */
export function extractNoteFileIds(markdown = '') {
  const text = typeof markdown === 'string' ? markdown : ''
  const seen = new Set()
  const ids = []
  let match
  NOTE_FILE_LINK_RE.lastIndex = 0
  while ((match = NOTE_FILE_LINK_RE.exec(text)) !== null) {
    const id = Number(match[1])
    if (!id || seen.has(id)) continue
    seen.add(id)
    ids.push(id)
  }
  return ids
}

/** 根据已解析元数据与引用顺序合并展示列表：失效引用以占位项保留，便于用户察觉并清理。 */
export function mergeNoteFileRefs(ids = [], items = []) {
  const byId = new Map((items || []).map((item) => [Number(item.id), item]))
  return (ids || []).map((id) => {
    const found = byId.get(Number(id))
    if (found) return { ...found, available: true }
    return {
      id: Number(id),
      name: `文件 #${id}`,
      size: 0,
      mime_type: '',
      kind: 'none',
      url: '',
      markdown: '',
      is_image: false,
      available: false,
    }
  })
}
