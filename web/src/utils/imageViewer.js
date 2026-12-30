/**
 * 图片查看器的纯函数几何 / 缩放计算（供 ImagePreview.vue 使用，可单元测试）。
 *
 * 坐标约定：
 * - 视口（stage）中心为原点，panX / panY 为图片中心相对视口的平移像素；
 * - scale 为相对图片原始像素的缩放倍率（1 = 100% 原始大小）；
 * - 图片使用 CSS `transform: translate(pan) scale(scale) rotate(deg) scaleX(flip)`，
 *   图片中心与视口中心对齐，因此旋转 / 翻转后的包围盒以中心为轴计算。
 */

/** 常用缩放档位（相对原始像素的倍率，100% = 1）。 */
export const ZOOM_PRESETS = [
  0.05, 0.1, 0.17, 0.25, 0.33, 0.5, 0.67, 0.75, 1, 1.25, 1.5, 2, 3, 4, 6, 8, 12, 16,
]

/** 数值夹取。 */
export function clamp(value, min, max) {
  return Math.min(max, Math.max(min, value))
}

/** 角度归一化到 [0, 360)。 */
export function normalizeRotation(deg) {
  const value = Number(deg) || 0
  return ((value % 360) + 360) % 360
}

/** 旋转后的轴对齐包围盒尺寸（90° / 270° 时宽高互换）。 */
export function rotatedSize(width, height, rotation = 0) {
  const w = Math.max(0, Number(width) || 0)
  const h = Math.max(0, Number(height) || 0)
  const deg = normalizeRotation(rotation)
  if (deg === 90 || deg === 270) return { width: h, height: w }
  return { width: w, height: h }
}

/**
 * 计算「适应窗口」缩放倍率：在不放大小图（上限 1）的前提下完整展示整张图片。
 */
export function computeFitScale(imageWidth, imageHeight, viewWidth, viewHeight, rotation = 0) {
  const { width: w, height: h } = rotatedSize(imageWidth, imageHeight, rotation)
  if (!(w > 0 && h > 0 && viewWidth > 0 && viewHeight > 0)) return 1
  return Math.min(1, viewWidth / w, viewHeight / h)
}

/** 缩放边界：最小为适应倍率的一半，最大至少 400%（足够查看大图细节）。 */
export function scaleBounds(fitScale) {
  const fit = fitScale > 0 && Number.isFinite(fitScale) ? fitScale : 1
  return { min: fit * 0.5, max: Math.max(4, fit * 8) }
}

/** 将缩放倍率限制在边界内。 */
export function clampScale(scale, bounds) {
  return clamp(scale, bounds.min, bounds.max)
}

/** 当前缩放 / 旋转下，图片相对视口可平移的最大距离（不足以超出视口时返回 0，保持居中）。 */
export function panLimits({
  imageWidth,
  imageHeight,
  rotation = 0,
  scale = 1,
  viewWidth = 0,
  viewHeight = 0,
}) {
  const { width: w, height: h } = rotatedSize(imageWidth, imageHeight, rotation)
  return {
    maxX: Math.max(0, (w * scale - viewWidth) / 2),
    maxY: Math.max(0, (h * scale - viewHeight) / 2),
  }
}

/** 将平移量夹取到可视范围内，避免图片被拖出视口。 */
export function clampPan(pan, context) {
  const { maxX, maxY } = panLimits(context)
  return {
    x: clamp(Number(pan?.x) || 0, -maxX, maxX),
    y: clamp(Number(pan?.y) || 0, -maxY, maxY),
  }
}

/**
 * 以视口内某点为锚点缩放：缩放前后锚点下的图片像素保持在同一屏幕位置。
 * pointX / pointY 为相对视口左上角的坐标。
 */
export function zoomAtPoint(
  { scale, panX, panY },
  nextScale,
  pointX,
  pointY,
  viewWidth,
  viewHeight,
) {
  const ratio = scale > 0 ? nextScale / scale : 1
  const px = pointX - viewWidth / 2
  const py = pointY - viewHeight / 2
  return {
    scale: nextScale,
    panX: px - (px - panX) * ratio,
    panY: py - (py - panY) * ratio,
  }
}

/**
 * 在预设档位中取下一档（direction > 0 放大，< 0 缩小）。
 * 当前倍率不在档位上时，取比它大的最小档 / 比它小的最大档；到头则保持边界档。
 */
export function nextZoomPreset(scale, direction) {
  const current = Number(scale) || 1
  if (direction > 0) {
    const next = ZOOM_PRESETS.find((value) => value > current * 1.001)
    return next ?? ZOOM_PRESETS[ZOOM_PRESETS.length - 1]
  }
  const lower = [...ZOOM_PRESETS].reverse().find((value) => value < current * 0.999)
  return lower ?? ZOOM_PRESETS[0]
}
