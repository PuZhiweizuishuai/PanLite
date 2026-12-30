import { describe, expect, it } from 'vitest'
import { formatBytes, formatDateTime } from './format'

describe('formatBytes', () => {
  it('formats byte sizes with binary units', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(1024)).toBe('1 KB')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(1024 ** 3)).toBe('1 GB')
  })

  it('returns placeholder for invalid input', () => {
    expect(formatBytes(null)).toBe('-')
    expect(formatBytes(undefined)).toBe('-')
    expect(formatBytes(-1)).toBe('-')
    expect(formatBytes('abc')).toBe('-')
  })
})

describe('formatDateTime', () => {
  it('formats valid dates', () => {
    expect(formatDateTime('2026-12-29 10:00:00')).toBe('2026-12-29 10:00:00')
    expect(formatDateTime('2026-12-29 10:00:00', 'YYYY/MM/DD')).toBe('2026/12/29')
  })

  it('returns placeholder for empty or invalid values', () => {
    expect(formatDateTime('')).toBe('-')
    expect(formatDateTime(null)).toBe('-')
    expect(formatDateTime('not-a-date')).toBe('-')
  })
})
