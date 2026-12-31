import { describe, expect, it } from 'vitest'
import {
  canPreview,
  extOf,
  fileTypeLabel,
  fileVisual,
  isPreviewImage,
  previewKindFor,
} from '@/utils/fileType'

describe('fileType 预览分类', () => {
  it('extOf 取扩展名（小写、无点、隐藏文件无扩展名）', () => {
    expect(extOf('报告.MD')).toBe('md')
    expect(extOf('archive.tar.gz')).toBe('gz')
    expect(extOf('README')).toBe('')
    expect(extOf('.gitignore')).toBe('')
  })

  it('按扩展名 / MIME 识别预览类型', () => {
    expect(previewKindFor({ name: 'photo.JPG' })).toBe('image')
    expect(previewKindFor({ name: 'clip.mp4' })).toBe('video')
    expect(previewKindFor({ name: 'song.flac' })).toBe('audio')
    expect(previewKindFor({ name: 'doc.pdf' })).toBe('pdf')
    expect(previewKindFor({ name: '说明.md', mime_type: 'text/markdown' })).toBe('markdown')
    expect(previewKindFor({ name: 'main.go' })).toBe('text')
    expect(previewKindFor({ name: 'page.html' })).toBe('text')
    expect(previewKindFor({ name: 'data.json' })).toBe('text')
    expect(previewKindFor({ name: 'noext', mime_type: 'text/plain' })).toBe('text')
    expect(previewKindFor({ name: 'report.docx' })).toBe('none')
  })

  it('SVG 与文件夹不支持预览；HTML 只按文本代码预览而非内联渲染', () => {
    expect(previewKindFor({ name: 'icon.svg' })).toBe('none')
    expect(previewKindFor({ name: 'a.bin', mime_type: 'image/svg+xml' })).toBe('none')
    expect(previewKindFor({ name: 'folder', kind: 'dir' })).toBe('none')
    expect(previewKindFor({ name: 'evil.html' })).toBe('text')
    expect(canPreview({ name: 'evil.html' })).toBe(true)
    expect(isPreviewImage({ name: 'evil.html' })).toBe(false)
    expect(isPreviewImage({ name: 'cover.png' })).toBe(true)
  })

  it('压缩包格式识别为 archive 预览类型（仅 ZIP / TAR / TAR.GZ / TGZ）', () => {
    expect(previewKindFor({ name: 'photos.zip' })).toBe('archive')
    expect(previewKindFor({ name: 'backup.TAR' })).toBe('archive')
    expect(previewKindFor({ name: 'logs.tar.gz' })).toBe('archive')
    expect(previewKindFor({ name: 'pack.tgz' })).toBe('archive')
    expect(canPreview({ name: 'pack.zip' })).toBe(true)
    expect(isPreviewImage({ name: 'pack.zip' })).toBe(false)
    // RAR / 7Z 等暂不支持在线预览与解压
    expect(previewKindFor({ name: 'old.rar' })).toBe('none')
    expect(previewKindFor({ name: 'old.7z' })).toBe('none')
    expect(canPreview({ name: 'old.rar' })).toBe(false)
    expect(fileVisual({ name: 'a.zip' })).toEqual({
      icon: 'archive',
      color: 'text-warning',
      label: '压缩包',
    })
  })

  it('文件图标与类型标签', () => {
    expect(fileVisual({ name: 'dir', kind: 'dir' }).icon).toBe('folder')
    expect(fileVisual({ name: 'a.png' }).icon).toBe('photo')
    expect(fileVisual({ name: 'a.mp4' }).icon).toBe('film')
    expect(fileVisual({ name: 'a.mp3' }).icon).toBe('music')
    expect(fileVisual({ name: 'a.pdf' }).icon).toBe('pdf')
    expect(fileVisual({ name: 'a.md' }).icon).toBe('markdown')
    expect(fileVisual({ name: 'a.go' }).icon).toBe('code')
    expect(fileVisual({ name: 'a.zip' }).icon).toBe('archive')
    expect(fileVisual({ name: 'a.xlsx' }).icon).toBe('table')
    expect(fileVisual({ name: 'a.docx' }).icon).toBe('document')
    expect(fileTypeLabel({ name: 'a.md' })).toContain('MD')
    expect(fileTypeLabel({ name: 'dir', kind: 'dir' })).toBe('文件夹')
  })
})
