import { describe, expect, it } from 'vitest'
import {
  clampPan,
  clampScale,
  computeFitScale,
  nextZoomPreset,
  normalizeRotation,
  panLimits,
  rotatedSize,
  scaleBounds,
  zoomAtPoint,
} from './imageViewer'

describe('imageViewer geometry', () => {
  it('normalizes rotation angles', () => {
    expect(normalizeRotation(0)).toBe(0)
    expect(normalizeRotation(90)).toBe(90)
    expect(normalizeRotation(-90)).toBe(270)
    expect(normalizeRotation(450)).toBe(90)
    expect(normalizeRotation(360)).toBe(0)
  })

  it('swaps width and height only for 90 / 270 degrees', () => {
    expect(rotatedSize(400, 200, 0)).toEqual({ width: 400, height: 200 })
    expect(rotatedSize(400, 200, 90)).toEqual({ width: 200, height: 400 })
    expect(rotatedSize(400, 200, 180)).toEqual({ width: 400, height: 200 })
    expect(rotatedSize(400, 200, 270)).toEqual({ width: 200, height: 400 })
  })

  it('computes fit scale without upscaling small images', () => {
    // 4000×2000 放进 1000×800 → 受宽度限制 0.25
    expect(computeFitScale(4000, 2000, 1000, 800)).toBeCloseTo(0.25)
    // 竖图 2000×4000 放进 1000×800 → 受高度限制 0.2
    expect(computeFitScale(2000, 4000, 1000, 800)).toBeCloseTo(0.2)
    // 旋转 90° 后宽高互换
    expect(computeFitScale(4000, 2000, 1000, 800, 90)).toBeCloseTo(0.2)
    // 小图不放大
    expect(computeFitScale(200, 100, 1000, 800)).toBe(1)
    // 非法尺寸兜底
    expect(computeFitScale(0, 0, 1000, 800)).toBe(1)
    expect(computeFitScale(400, 200, 0, 0)).toBe(1)
  })

  it('clamps scale between half-fit and at least 400%', () => {
    const bounds = scaleBounds(0.25)
    expect(bounds.min).toBeCloseTo(0.125)
    expect(bounds.max).toBe(4)
    expect(clampScale(0.01, bounds)).toBeCloseTo(0.125)
    expect(clampScale(10, bounds)).toBe(4)
    expect(clampScale(1, bounds)).toBe(1)

    const big = scaleBounds(2)
    expect(big.min).toBe(1)
    expect(big.max).toBe(16)
  })

  it('returns zero pan limits when image fits inside the viewport', () => {
    expect(
      panLimits({ imageWidth: 800, imageHeight: 600, scale: 1, viewWidth: 1000, viewHeight: 800 }),
    ).toEqual({ maxX: 0, maxY: 0 })
  })

  it('computes pan limits for zoomed and rotated images', () => {
    // 1000×500 @1.5 在 800×600 视口中：横向 (1500-800)/2=350，纵向 (750-600)/2=75
    const landscape = panLimits({
      imageWidth: 1000,
      imageHeight: 500,
      scale: 1.5,
      viewWidth: 800,
      viewHeight: 600,
    })
    expect(landscape.maxX).toBeCloseTo(350)
    expect(landscape.maxY).toBeCloseTo(75)

    // 旋转 90° 后宽高互换：横向 (750-800)=0，纵向 (1500-600)/2=450
    const rotated = panLimits({
      imageWidth: 1000,
      imageHeight: 500,
      rotation: 90,
      scale: 1.5,
      viewWidth: 800,
      viewHeight: 600,
    })
    expect(rotated.maxX).toBe(0)
    expect(rotated.maxY).toBeCloseTo(450)
  })

  it('clamps pan within bounds', () => {
    const ctx = { imageWidth: 1000, imageHeight: 500, scale: 1.5, viewWidth: 800, viewHeight: 600 }
    expect(clampPan({ x: 9999, y: -9999 }, ctx)).toEqual({ x: 350, y: -75 })
    expect(clampPan({ x: 100, y: 20 }, ctx)).toEqual({ x: 100, y: 20 })
  })

  it('keeps the anchor point fixed when zooming at a point', () => {
    const viewWidth = 1000
    const viewHeight = 800
    const pointX = 700 // 相对视口左上角
    const pointY = 300
    const before = { scale: 0.5, panX: 40, panY: -20 }
    const after = zoomAtPoint(before, 1, pointX, pointY, viewWidth, viewHeight)

    // 锚点在图片坐标系中的位置（相对图片中心）
    const imgXBefore = (pointX - viewWidth / 2 - before.panX) / before.scale
    const imgYBefore = (pointY - viewHeight / 2 - before.panY) / before.scale
    const imgXAfter = (pointX - viewWidth / 2 - after.panX) / after.scale
    const imgYAfter = (pointY - viewHeight / 2 - after.panY) / after.scale
    expect(imgXAfter).toBeCloseTo(imgXBefore)
    expect(imgYAfter).toBeCloseTo(imgYBefore)
    expect(after.scale).toBe(1)
  })

  it('steps through zoom presets in both directions', () => {
    expect(nextZoomPreset(0.18, 1)).toBe(0.25)
    expect(nextZoomPreset(1, 1)).toBe(1.25)
    expect(nextZoomPreset(0.18, -1)).toBe(0.17)
    expect(nextZoomPreset(1, -1)).toBe(0.75)
    expect(nextZoomPreset(0.5, 1)).toBe(0.67) // 恰好在档位上时跳到下一档
    expect(nextZoomPreset(100, 1)).toBe(16)
    expect(nextZoomPreset(0.001, -1)).toBe(0.05)
  })
})
