/**
 * 文件类型识别与预览分类（docs/05 §5.3、§6；与后端 service/file_preview.go 保持一致）。
 * - 图片（不含 SVG）/ 音视频 / PDF：使用后端签名内联地址预览；
 * - 文本 / 代码 / Markdown：拉取 /content 后由 Vditor 渲染（Markdown 富文本，代码按语言高亮）；
 * - 其余类型：不支持在线预览，仅下载。
 */

const IMAGE_EXTS = new Set(['jpg', 'jpeg', 'png', 'gif', 'webp', 'bmp', 'ico', 'avif'])
const VIDEO_EXTS = new Set(['mp4', 'm4v', 'webm', 'mov', 'mkv', 'ogv', 'avi'])
const AUDIO_EXTS = new Set(['mp3', 'wav', 'ogg', 'flac', 'm4a', 'aac', 'opus', 'weba'])
const TEXT_EXTS = new Set([
  'txt',
  'log',
  'json',
  'xml',
  'yaml',
  'yml',
  'csv',
  'ini',
  'conf',
  'cfg',
  'toml',
  'env',
  'properties',
  'css',
  'js',
  'mjs',
  'cjs',
  'ts',
  'tsx',
  'jsx',
  'vue',
  'svelte',
  'go',
  'py',
  'java',
  'kt',
  'kts',
  'c',
  'h',
  'cc',
  'cpp',
  'hpp',
  'cs',
  'rs',
  'rb',
  'php',
  'sh',
  'bash',
  'zsh',
  'bat',
  'ps1',
  'sql',
  'html',
  'htm',
  'srt',
  'vtt',
  'tex',
  'graphql',
  'proto',
  'dockerfile',
  'gitignore',
  'editorconfig',
])
const ARCHIVE_EXTS = new Set(['zip', 'rar', '7z', 'tar', 'gz', 'bz2', 'xz', 'tgz'])
const DOC_EXTS = new Set(['doc', 'docx', 'xls', 'xlsx', 'ppt', 'pptx', 'wps', 'rtf', 'odt'])
const SHEET_EXTS = new Set(['xls', 'xlsx', 'csv'])

/** 是否支持在线预览 / 解压的压缩包格式（与后端 archiveFormatFor 保持一致：ZIP、TAR、TAR.GZ / TGZ）。 */
export function isArchiveName(name = '') {
  const lower = String(name).toLowerCase()
  return (
    lower.endsWith('.zip') ||
    lower.endsWith('.tar') ||
    lower.endsWith('.tar.gz') ||
    lower.endsWith('.tgz')
  )
}

/** 取扩展名（小写，无点）。 */
export function extOf(name = '') {
  const base = String(name).split('/').pop() || ''
  const dot = base.lastIndexOf('.')
  if (dot <= 0) return ''
  return base.slice(dot + 1).toLowerCase()
}

/** 后端 / 前端统一的预览类型：image | video | audio | pdf | text | markdown | archive | none。 */
export function previewKindFor(file = {}) {
  const name = file.name || ''
  const ext = extOf(name)
  const mime = String(file.mime_type || '').toLowerCase()
  if (file.kind === 'dir') return 'none'
  if (ext === 'svg' || mime === 'image/svg+xml') return 'none'
  if (isArchiveName(name)) return 'archive'
  if (ext === 'md' || ext === 'markdown') return 'markdown'
  if (ext === 'pdf') return 'pdf'
  if (IMAGE_EXTS.has(ext)) return 'image'
  if (VIDEO_EXTS.has(ext)) return 'video'
  if (AUDIO_EXTS.has(ext)) return 'audio'
  if (TEXT_EXTS.has(ext)) return 'text'
  if (mime === 'application/pdf') return 'pdf'
  if (mime === 'text/markdown') return 'markdown'
  if (mime.startsWith('image/')) return 'image'
  if (mime.startsWith('video/')) return 'video'
  if (mime.startsWith('audio/')) return 'audio'
  if (
    mime.startsWith('text/') ||
    mime === 'application/json' ||
    mime === 'application/javascript' ||
    mime === 'application/xml' ||
    mime === 'application/x-yaml'
  ) {
    return 'text'
  }
  return 'none'
}

/** 文件能否在线预览。 */
export function canPreview(file) {
  return previewKindFor(file) !== 'none'
}

/** 是否为图片（用于网格原图展示）。 */
export function isPreviewImage(file) {
  return previewKindFor(file) === 'image'
}

/** 文件图标与配色（与 docs/05 §5.4 的文件类型图标一致）。 */
export function fileVisual(file = {}) {
  if (file.kind === 'dir') {
    return { icon: 'folder', color: 'text-warning', label: '文件夹' }
  }
  const kind = previewKindFor(file)
  const ext = extOf(file.name)
  if (kind === 'image') return { icon: 'photo', color: 'text-success', label: '图片' }
  if (kind === 'video') return { icon: 'film', color: 'text-error', label: '视频' }
  if (kind === 'audio') return { icon: 'music', color: 'text-secondary', label: '音频' }
  if (kind === 'pdf') return { icon: 'pdf', color: 'text-error', label: 'PDF' }
  if (kind === 'markdown') return { icon: 'markdown', color: 'text-info', label: 'Markdown' }
  if (kind === 'text') return { icon: 'code', color: 'text-info', label: '文本 / 代码' }
  if (kind === 'archive') return { icon: 'archive', color: 'text-warning', label: '压缩包' }
  if (ARCHIVE_EXTS.has(ext)) return { icon: 'archive', color: 'text-warning', label: '压缩包' }
  if (SHEET_EXTS.has(ext)) return { icon: 'table', color: 'text-success', label: '表格' }
  if (DOC_EXTS.has(ext)) return { icon: 'document', color: 'text-primary', label: '文档' }
  return { icon: 'file', color: 'text-base-content/60', label: '文件' }
}

/** 类型中文标签。 */
export function fileTypeLabel(file = {}) {
  if (file.kind === 'dir') return '文件夹'
  const ext = extOf(file.name)
  const visual = fileVisual(file)
  if (ext) return `${visual.label} · ${ext.toUpperCase()}`
  return visual.label
}
