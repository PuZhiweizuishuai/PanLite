import { filesize } from 'filesize'
import dayjs from 'dayjs'

/**
 * 字节数 → 可读容量（二进制单位，与配额/文件大小展示一致）。
 * @param {number | null | undefined} bytes
 * @param {object} [options]
 */
export function formatBytes(bytes, options = {}) {
  if (bytes === null || bytes === undefined || bytes === '') return '-'
  const value = Number(bytes)
  if (!Number.isFinite(value) || value < 0) return '-'
  return filesize(value, { base: 2, standard: 'jedec', ...options })
}

/**
 * 时间 → 指定格式；无效值返回 '-'。
 * @param {string | number | Date | null | undefined} value
 * @param {string} [pattern]
 */
export function formatDateTime(value, pattern = 'YYYY-MM-DD HH:mm:ss') {
  if (!value) return '-'
  const d = dayjs(value)
  return d.isValid() ? d.format(pattern) : '-'
}

/** 相对时间（刚刚 / N 分钟前 / N 小时前 / 昨天 / 日期）。 */
export function formatRelativeTime(value) {
  if (!value) return '-'
  const d = dayjs(value)
  if (!d.isValid()) return '-'
  const diff = dayjs().diff(d, 'second')
  if (diff < 60) return '刚刚'
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`
  if (diff < 172800) return '昨天'
  if (diff < 86400 * 30) return `${Math.floor(diff / 86400)} 天前`
  return d.format('YYYY-MM-DD')
}
