<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import {
  clamp,
  clampPan,
  clampScale,
  computeFitScale,
  nextZoomPreset,
  normalizeRotation,
  scaleBounds,
  zoomAtPoint,
} from '@/utils/imageViewer'

/**
 * 图片预览（docs/05 §6）：
 * - compact：详情栏内的小图预览，点击触发 open-full；
 * - 非 compact：全功能查看器（参考 PhotoSwipe / viewer.js / Fancybox 交互）：
 *   滚轮以指针为锚点缩放、双击 / 双轻点切换适应与原始大小、拖拽平移、
 *   双指捏合缩放、适应窗口时横向滑动切换、旋转（90° 步进）、水平翻转、还原，
 *   支持键盘 + / - / 0 / 1 / R 旋转 / F 翻转，加载态与失败重试。
 */
const props = defineProps({
  src: { type: String, required: true },
  name: { type: String, default: '' },
  compact: { type: Boolean, default: false },
  /** 是否显示上一张 / 下一张按钮并启用横向滑动切换。 */
  nav: { type: Boolean, default: false },
  /** 可展开的图片列表（缩略图条）：[{ id, name, url, pending }]，无 url 且非 pending 时显示图片图标占位。 */
  gallery: { type: Array, default: () => [] },
  /** 当前图片在列表中的 id。 */
  activeId: { type: [Number, String], default: null },
  /** 图片列表是否展开（受控，由外层保存，切换图片时不丢失展开态）。 */
  listOpen: { type: Boolean, default: false },
})

const emit = defineEmits(['open-full', 'prev', 'next', 'loaded', 'retry', 'toggle-list', 'select'])

const stageRef = ref(null)

const loading = ref(true)
const loaded = ref(false)
const error = ref(false)
const reloadKey = ref(0)

const natural = ref({ width: 0, height: 0 })
const view = ref({ width: 0, height: 0 })

const scale = ref(1)
const panX = ref(0)
const panY = ref(0)
const swipeX = ref(0)
const rotation = ref(0)
const flipX = ref(false)

/** 拖拽 / 捏合中：关闭 transform 过渡，保证跟手。 */
const interacting = ref(false)
/** 滚轮缩放中：使用较短过渡。 */
const wheelActive = ref(false)
const dragging = ref(false)
let wheelTimer = 0

const fitScale = computed(() =>
  computeFitScale(
    natural.value.width,
    natural.value.height,
    view.value.width,
    view.value.height,
    rotation.value,
  ),
)
const bounds = computed(() => scaleBounds(fitScale.value))
const isFit = computed(
  () => Math.abs(scale.value - fitScale.value) <= Math.max(1e-4, fitScale.value * 1e-3),
)
const isActual = computed(() => Math.abs(scale.value - 1) <= 0.005)
const canPan = computed(() => {
  if (!loaded.value || error.value) return false
  const swapped = rotation.value % 180 !== 0
  const width = swapped ? natural.value.height : natural.value.width
  const height = swapped ? natural.value.width : natural.value.height
  return width * scale.value > view.value.width + 1 || height * scale.value > view.value.height + 1
})
const zoomPercent = computed(() => Math.round(scale.value * 100))

const imageStyle = computed(() => {
  const hasSize = natural.value.width > 0 && natural.value.height > 0
  let transition = 'transform 0.3s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.2s ease'
  if (interacting.value) transition = 'none'
  else if (wheelActive.value) transition = 'transform 0.12s ease-out, opacity 0.2s ease'
  return {
    width: hasSize ? `${natural.value.width}px` : 'auto',
    height: hasSize ? `${natural.value.height}px` : 'auto',
    transform: `translate3d(${panX.value + swipeX.value}px, ${panY.value}px, 0) scale(${scale.value}) rotate(${rotation.value}deg) scaleX(${flipX.value ? -1 : 1})`,
    transition,
  }
})

const cursorClass = computed(() => {
  if (!loaded.value || error.value) return ''
  if (dragging.value) return 'cursor-grabbing'
  if (canPan.value) return 'cursor-grab'
  return 'cursor-zoom-in'
})

const toolBtn =
  'flex h-8 w-8 shrink-0 cursor-pointer items-center justify-center rounded-full text-white/85 transition hover:bg-white/15 hover:text-white active:scale-90 disabled:pointer-events-none disabled:opacity-30 sm:h-9 sm:w-9'
const toolBtnAuto =
  'flex h-8 shrink-0 cursor-pointer items-center justify-center gap-1 rounded-full px-2.5 text-white/85 transition hover:bg-white/15 hover:text-white active:scale-90 sm:h-9'

const showGallery = computed(() => props.nav && props.gallery.length > 1)
const thumbFailed = ref({})
const thumbStripRef = ref(null)

function markThumbFailed(id) {
  thumbFailed.value = { ...thumbFailed.value, [id]: true }
}

function toggleList() {
  if (!showGallery.value) return
  emit('toggle-list')
}

function selectGallery(item) {
  if (!item || item.id === props.activeId) return
  emit('select', item.id)
}

function scrollActiveThumb() {
  nextTick(() => {
    const active = thumbStripRef.value?.querySelector('[data-active="true"]')
    active?.scrollIntoView?.({ behavior: 'smooth', inline: 'center', block: 'nearest' })
  })
}

watch(
  () => [props.listOpen, props.activeId],
  ([open]) => {
    if (open) scrollActiveThumb()
  },
)

// ---------- 视图几何 ----------

function applyFit() {
  panX.value = 0
  panY.value = 0
  swipeX.value = 0
  scale.value = fitScale.value
}

function clampCurrentTransform() {
  const nextScale = clampScale(scale.value, bounds.value)
  scale.value = nextScale
  const pan = clampPan(
    { x: panX.value, y: panY.value },
    {
      imageWidth: natural.value.width,
      imageHeight: natural.value.height,
      rotation: rotation.value,
      scale: nextScale,
      viewWidth: view.value.width,
      viewHeight: view.value.height,
    },
  )
  panX.value = pan.x
  panY.value = pan.y
}

function measureView() {
  const el = stageRef.value
  if (!el) return
  const rect = el.getBoundingClientRect()
  const width = Math.round(rect.width)
  const height = Math.round(rect.height)
  if (width <= 0 || height <= 0) return
  if (view.value.width === width && view.value.height === height) return
  const wasFit = isFit.value
  view.value = { width, height }
  if (loaded.value && wasFit) applyFit()
  else if (loaded.value) clampCurrentTransform()
}

/** 以视口内 (pointX, pointY) 为锚点缩放到 targetScale。 */
function zoomAt(targetScale, pointX, pointY) {
  if (!loaded.value || error.value) return
  const width = view.value.width
  const height = view.value.height
  if (!width || !height) return
  const nextScale = clampScale(targetScale, bounds.value)
  if (Math.abs(nextScale - scale.value) < 1e-6) return
  const next = zoomAtPoint(
    { scale: scale.value, panX: panX.value, panY: panY.value },
    nextScale,
    pointX,
    pointY,
    width,
    height,
  )
  const pan = clampPan(
    { x: next.panX, y: next.panY },
    {
      imageWidth: natural.value.width,
      imageHeight: natural.value.height,
      rotation: rotation.value,
      scale: nextScale,
      viewWidth: width,
      viewHeight: height,
    },
  )
  scale.value = nextScale
  panX.value = pan.x
  panY.value = pan.y
}

function zoomIn() {
  zoomAt(nextZoomPreset(scale.value, 1), view.value.width / 2, view.value.height / 2)
}

function zoomOut() {
  zoomAt(nextZoomPreset(scale.value, -1), view.value.width / 2, view.value.height / 2)
}

function fitView() {
  if (!loaded.value || error.value) return
  applyFit()
}

function actualSize() {
  if (!loaded.value || error.value) return
  scale.value = clampScale(1, bounds.value)
  panX.value = 0
  panY.value = 0
}

function rotate(delta) {
  if (!loaded.value || error.value) return
  const wasFit = isFit.value
  rotation.value = normalizeRotation(rotation.value + delta)
  if (wasFit) applyFit()
  else clampCurrentTransform()
}

function flip() {
  if (!loaded.value || error.value) return
  flipX.value = !flipX.value
}

function reset() {
  if (!loaded.value || error.value) return
  rotation.value = 0
  flipX.value = false
  panX.value = 0
  panY.value = 0
  swipeX.value = 0
  scale.value = fitScale.value
}

/** 双击 / 双轻点：适应窗口 ↔ 原始大小（小图在适应态即 100% 时放大到 200%）。 */
function toggleZoomAt(pointX, pointY) {
  if (!loaded.value || error.value) return
  if (isFit.value) {
    const target = fitScale.value >= 0.99 ? Math.min(bounds.value.max, 2) : 1
    zoomAt(target, pointX, pointY)
  } else {
    applyFit()
  }
}

// ---------- 滚轮 ----------

function onWheel(e) {
  if (props.compact || !loaded.value || error.value) return
  e.preventDefault()
  const rect = stageRef.value?.getBoundingClientRect()
  if (!rect) return
  const unit = e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? rect.height : 1
  const delta = clamp(e.deltaY * unit, -180, 180)
  wheelActive.value = true
  clearTimeout(wheelTimer)
  wheelTimer = window.setTimeout(() => {
    wheelActive.value = false
  }, 140)
  const factor = Math.exp(-delta * 0.0035)
  zoomAt(scale.value * factor, e.clientX - rect.left, e.clientY - rect.top)
}

// ---------- 指针：拖拽平移 / 双指捏合 / 滑动切换 / 双轻点 ----------

const pointers = new Map()
let drag = null
let pinch = null
let lastTap = { time: 0, x: 0, y: 0 }
let suppressDblUntil = 0

function panContext(scaleValue) {
  return {
    imageWidth: natural.value.width,
    imageHeight: natural.value.height,
    rotation: rotation.value,
    scale: scaleValue,
    viewWidth: view.value.width,
    viewHeight: view.value.height,
  }
}

function onPointerDown(e) {
  if (props.compact || !loaded.value || error.value) return
  if (e.pointerType === 'mouse' && e.button !== 0) return
  if (e.target instanceof Element && e.target.closest('button')) return
  const stage = stageRef.value
  if (!stage) return
  try {
    stage.setPointerCapture(e.pointerId)
  } catch {
    // 某些浏览器 / 指针已释放时忽略
  }
  pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
  swipeX.value = 0
  if (pointers.size === 1) {
    interacting.value = true
    pinch = null
    drag = {
      id: e.pointerId,
      pointerType: e.pointerType,
      startX: e.clientX,
      startY: e.clientY,
      panX0: panX.value,
      panY0: panY.value,
      mode: canPan.value ? 'pan' : props.nav ? 'swipe' : 'none',
      moved: false,
    }
    dragging.value = drag.mode === 'pan'
  } else if (pointers.size === 2) {
    const pts = [...pointers.values()]
    const rect = stage.getBoundingClientRect()
    drag = null
    dragging.value = false
    pinch = {
      dist0: Math.max(1, Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y)),
      mid0: {
        x: (pts[0].x + pts[1].x) / 2 - rect.left,
        y: (pts[0].y + pts[1].y) / 2 - rect.top,
      },
      scale0: scale.value,
      panX0: panX.value,
      panY0: panY.value,
    }
  }
}

function onPointerMove(e) {
  if (!pointers.has(e.pointerId)) return
  pointers.set(e.pointerId, { x: e.clientX, y: e.clientY })
  const stage = stageRef.value
  if (!stage) return

  if (pinch && pointers.size >= 2) {
    const pts = [...pointers.values()]
    const rect = stage.getBoundingClientRect()
    const mid = {
      x: (pts[0].x + pts[1].x) / 2 - rect.left,
      y: (pts[0].y + pts[1].y) / 2 - rect.top,
    }
    const dist = Math.max(1, Math.hypot(pts[0].x - pts[1].x, pts[0].y - pts[1].y))
    const nextScale = clampScale(pinch.scale0 * (dist / pinch.dist0), bounds.value)
    const movedPan = {
      x: pinch.panX0 + (mid.x - pinch.mid0.x),
      y: pinch.panY0 + (mid.y - pinch.mid0.y),
    }
    const next = zoomAtPoint(
      { scale: pinch.scale0, panX: movedPan.x, panY: movedPan.y },
      nextScale,
      mid.x,
      mid.y,
      view.value.width,
      view.value.height,
    )
    const pan = clampPan({ x: next.panX, y: next.panY }, panContext(nextScale))
    scale.value = nextScale
    panX.value = pan.x
    panY.value = pan.y
    return
  }

  if (!drag || drag.id !== e.pointerId) return
  const dx = e.clientX - drag.startX
  const dy = e.clientY - drag.startY
  if (Math.hypot(dx, dy) > 4) drag.moved = true

  if (drag.mode === 'pan') {
    const pan = clampPan({ x: drag.panX0 + dx, y: drag.panY0 + dy }, panContext(scale.value))
    panX.value = pan.x
    panY.value = pan.y
  } else if (drag.mode === 'swipe') {
    // 适应窗口时：横向拖动跟手（纵向分量做阻尼），松手超过阈值切换上一张 / 下一张
    swipeX.value = Math.abs(dx) > Math.abs(dy) ? dx * 0.85 : dx * 0.15
  }
}

function endPointer(e, cancelled) {
  if (!pointers.has(e.pointerId)) return
  pointers.delete(e.pointerId)
  const stage = stageRef.value
  try {
    stage?.releasePointerCapture(e.pointerId)
  } catch {
    // ignore
  }

  if (pinch && pointers.size < 2) {
    pinch = null
    if (pointers.size === 1) {
      // 双指松开一指：以剩余手指当前位置为新基准继续拖拽，避免跳变
      const [id, pos] = [...pointers.entries()][0]
      drag = {
        id,
        pointerType: 'touch',
        startX: pos.x,
        startY: pos.y,
        panX0: panX.value,
        panY0: panY.value,
        mode: canPan.value ? 'pan' : 'none',
        moved: true,
      }
      dragging.value = drag.mode === 'pan'
    } else {
      drag = null
      dragging.value = false
      interacting.value = false
    }
    return
  }

  if (!drag || drag.id !== e.pointerId) {
    if (pointers.size === 0) {
      dragging.value = false
      interacting.value = false
    }
    return
  }

  const current = drag
  drag = null
  dragging.value = false
  if (pointers.size === 0) interacting.value = false
  if (cancelled) {
    swipeX.value = 0
    return
  }

  if (current.moved) {
    suppressDblUntil = Date.now() + 260
    if (current.mode === 'swipe') {
      const dx = e.clientX - current.startX
      const dy = e.clientY - current.startY
      swipeX.value = 0
      const threshold = Math.min(120, Math.max(48, view.value.width * 0.12))
      if (props.nav && Math.abs(dx) > threshold && Math.abs(dx) > Math.abs(dy) * 1.2) {
        if (dx < 0) emit('next')
        else emit('prev')
      }
    }
    return
  }

  // 触屏双轻点缩放
  if (current.pointerType !== 'mouse' && stage) {
    const now = Date.now()
    const dist = Math.hypot(e.clientX - lastTap.x, e.clientY - lastTap.y)
    if (now - lastTap.time < 320 && dist < 36) {
      lastTap = { time: 0, x: 0, y: 0 }
      const rect = stage.getBoundingClientRect()
      toggleZoomAt(e.clientX - rect.left, e.clientY - rect.top)
    } else {
      lastTap = { time: now, x: e.clientX, y: e.clientY }
    }
  }
}

function onPointerUp(e) {
  endPointer(e, false)
}

function onPointerCancel(e) {
  endPointer(e, true)
}

function onDblClick(e) {
  if (props.compact || !loaded.value || error.value) return
  if (Date.now() < suppressDblUntil) return
  if (e.target instanceof Element && e.target.closest('button')) return
  const stage = stageRef.value
  if (!stage) return
  const rect = stage.getBoundingClientRect()
  toggleZoomAt(e.clientX - rect.left, e.clientY - rect.top)
}

// ---------- 加载 / 失败 ----------

function onImageLoad(e) {
  loading.value = false
  error.value = false
  loaded.value = true
  if (props.compact) return
  const img = e.target
  const width = img?.naturalWidth || 0
  const height = img?.naturalHeight || 0
  if (width > 0 && height > 0) {
    natural.value = { width, height }
    rotation.value = 0
    flipX.value = false
    applyFit()
    emit('loaded', { width, height })
  }
}

function onImageError() {
  loading.value = false
  loaded.value = false
  error.value = true
}

function retry() {
  error.value = false
  loading.value = true
  loaded.value = false
  reloadKey.value += 1
  emit('retry')
}

// ---------- 键盘 ----------

function isEditableTarget(target) {
  if (!(target instanceof HTMLElement)) return false
  const tag = target.tagName
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || target.isContentEditable
}

function onKeydown(e) {
  if (props.compact || e.ctrlKey || e.metaKey || e.altKey) return
  if (isEditableTarget(e.target)) return
  switch (e.key) {
    case '+':
    case '=':
      e.preventDefault()
      zoomIn()
      break
    case '-':
    case '_':
      e.preventDefault()
      zoomOut()
      break
    case '0':
      e.preventDefault()
      reset()
      break
    case '1':
      e.preventDefault()
      actualSize()
      break
    case 'r':
    case 'R':
      e.preventDefault()
      rotate(e.shiftKey ? -90 : 90)
      break
    case 'f':
    case 'F':
      e.preventDefault()
      flip()
      break
    case 'l':
    case 'L':
      e.preventDefault()
      toggleList()
      break
  }
}

// ---------- 生命周期 ----------

let resizeObserver = null

function resetState() {
  loading.value = true
  loaded.value = false
  error.value = false
  natural.value = { width: 0, height: 0 }
  scale.value = 1
  panX.value = 0
  panY.value = 0
  swipeX.value = 0
  rotation.value = 0
  flipX.value = false
  pointers.clear()
  drag = null
  pinch = null
  dragging.value = false
  interacting.value = false
}

watch(
  () => props.src,
  () => resetState(),
)

onMounted(() => {
  if (props.compact) return
  measureView()
  if (typeof ResizeObserver !== 'undefined' && stageRef.value) {
    resizeObserver = new ResizeObserver(() => measureView())
    resizeObserver.observe(stageRef.value)
  }
  stageRef.value?.addEventListener('wheel', onWheel, { passive: false })
  window.addEventListener('keydown', onKeydown)
  window.addEventListener('resize', measureView)
  if (props.listOpen && showGallery.value) scrollActiveThumb()
})

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  stageRef.value?.removeEventListener('wheel', onWheel)
  window.removeEventListener('keydown', onKeydown)
  window.removeEventListener('resize', measureView)
  clearTimeout(wheelTimer)
})
</script>

<template>
  <!-- 紧凑模式：详情侧栏等内嵌小图 -->
  <div
    v-if="compact"
    class="group relative flex max-h-64 min-h-32 w-full cursor-zoom-in items-center justify-center overflow-hidden rounded-box bg-base-200 p-2"
    @click="emit('open-full')"
  >
    <img
      v-if="!error"
      :key="`${src}:${reloadKey}`"
      :src="src"
      :alt="name"
      class="max-h-60 max-w-full object-contain transition-transform duration-300 group-hover:scale-[1.03]"
      draggable="false"
      @load="onImageLoad"
      @error="onImageError"
    />
    <div v-else class="flex flex-col items-center gap-1 text-xs text-base-content/50">
      <Icon name="photo" :size="28" />
      图片加载失败
    </div>
    <div
      v-if="!error && !loaded"
      class="pointer-events-none absolute inset-0 flex items-center justify-center"
    >
      <span class="loading loading-spinner loading-sm text-base-content/40"></span>
    </div>
    <div
      v-if="!error && loaded"
      class="pointer-events-none absolute inset-x-0 bottom-0 flex justify-center bg-gradient-to-t from-black/60 via-black/20 to-transparent pb-2.5 pt-8 opacity-0 transition-opacity duration-200 group-hover:opacity-100"
    >
      <span
        class="inline-flex items-center gap-1 rounded-full bg-black/55 px-2.5 py-1 text-[11px] font-medium text-white backdrop-blur"
      >
        <Icon name="zoom-in" :size="12" />
        点击查看大图
      </span>
    </div>
  </div>

  <!-- 全功能查看器（背景透明，由外层灯箱提供半透明遮罩） -->
  <div v-else class="relative h-full w-full overflow-hidden bg-transparent text-white">
    <div
      ref="stageRef"
      data-viewer-stage
      class="absolute inset-0 flex touch-none select-none items-center justify-center overflow-hidden"
      :class="cursorClass"
      @pointerdown="onPointerDown"
      @pointermove="onPointerMove"
      @pointerup="onPointerUp"
      @pointercancel="onPointerCancel"
      @dblclick="onDblClick"
      @contextmenu.prevent
    >
      <!-- 环境光晕 -->
      <div
        class="pointer-events-none absolute inset-0 bg-[radial-gradient(ellipse_at_center,rgba(84,104,150,0.26),transparent_62%)]"
      ></div>

      <img
        v-if="!error"
        :key="`${src}:${reloadKey}`"
        :src="src"
        :alt="name"
        class="viewer-image relative max-w-none shrink-0 will-change-transform"
        :class="loaded ? 'opacity-100' : 'opacity-0'"
        :style="imageStyle"
        draggable="false"
        @load="onImageLoad"
        @error="onImageError"
        @dragstart.prevent
      />

      <!-- 加载态 -->
      <Transition name="viewer-fade">
        <div
          v-if="loading && !loaded && !error"
          class="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-3"
        >
          <span class="loading loading-spinner loading-lg text-white/75"></span>
          <span class="text-xs tracking-wide text-white/50">正在加载图片…</span>
        </div>
      </Transition>

      <!-- 加载失败 -->
      <Transition name="viewer-fade">
        <div
          v-if="error"
          class="absolute inset-0 z-10 flex flex-col items-center justify-center gap-2.5 px-6 text-center"
        >
          <div
            class="flex h-16 w-16 items-center justify-center rounded-2xl bg-white/[0.07] ring-1 ring-white/10"
          >
            <Icon name="photo" :size="28" class="text-white/55" />
          </div>
          <p class="mt-1 text-sm text-white/80">图片加载失败</p>
          <p class="max-w-xs text-xs text-white/45">链接可能已失效，或图片文件已损坏</p>
          <button
            class="mt-2 inline-flex cursor-pointer items-center gap-1.5 rounded-full border border-white/15 bg-white/10 px-4 py-1.5 text-xs font-medium text-white/90 transition hover:bg-white/20 active:scale-95"
            type="button"
            @click="retry"
          >
            <Icon name="refresh" :size="13" />
            重新加载
          </button>
        </div>
      </Transition>

      <!-- 上一张 / 下一张 -->
      <template v-if="nav && loaded && !error">
        <button
          class="absolute left-2 top-1/2 z-20 flex h-10 w-10 -translate-y-1/2 cursor-pointer items-center justify-center rounded-full border border-white/10 bg-black/35 text-white/85 shadow-lg backdrop-blur-md transition hover:scale-105 hover:bg-black/60 hover:text-white active:scale-95 sm:left-5 sm:h-12 sm:w-12"
          type="button"
          aria-label="上一张"
          v-tooltip:right="'上一张（←）'"
          @click.stop="emit('prev')"
        >
          <Icon name="chevron-left" :size="22" />
        </button>
        <button
          class="absolute right-2 top-1/2 z-20 flex h-10 w-10 -translate-y-1/2 cursor-pointer items-center justify-center rounded-full border border-white/10 bg-black/35 text-white/85 shadow-lg backdrop-blur-md transition hover:scale-105 hover:bg-black/60 hover:text-white active:scale-95 sm:right-5 sm:h-12 sm:w-12"
          type="button"
          aria-label="下一张"
          v-tooltip:left="'下一张（→）'"
          @click.stop="emit('next')"
        >
          <Icon name="chevron-right" :size="22" />
        </button>
      </template>
    </div>

    <!-- 底部悬浮区：可展开的图片列表 + 工具栏 -->
    <div
      class="pointer-events-none absolute inset-x-0 bottom-0 z-20 flex flex-col items-center gap-2 px-2 pb-3 sm:gap-3 sm:px-4 sm:pb-5"
    >
      <!-- 图片列表（缩略图条） -->
      <Transition name="thumbs">
        <div
          v-if="showGallery && listOpen"
          class="pointer-events-auto w-full max-w-2xl rounded-2xl border border-white/10 bg-black/45 p-1.5 shadow-2xl backdrop-blur-xl"
          role="region"
          aria-label="图片列表"
          @pointerdown.stop
          @dblclick.stop
        >
          <div
            ref="thumbStripRef"
            class="no-scrollbar flex items-center gap-1.5 overflow-x-auto p-0.5"
          >
            <button
              v-for="(item, idx) in gallery"
              :key="item.id"
              type="button"
              :data-active="item.id === activeId ? 'true' : undefined"
              class="group/thumb relative h-14 w-20 shrink-0 cursor-pointer overflow-hidden rounded-xl border border-white/10 bg-white/[0.06] transition-all duration-200 focus-visible:outline-none sm:h-16 sm:w-24"
              :class="
                item.id === activeId
                  ? 'scale-[1.03] opacity-100 ring-2 ring-white/90'
                  : 'opacity-60 hover:opacity-100 hover:ring-1 hover:ring-white/30'
              "
              :title="item.name"
              :aria-label="`查看第 ${idx + 1} 张：${item.name}`"
              :aria-current="item.id === activeId ? 'true' : undefined"
              @click="selectGallery(item)"
            >
              <img
                v-if="item.url && !thumbFailed[item.id]"
                :src="item.url"
                :alt="item.name"
                class="h-full w-full object-cover"
                loading="lazy"
                decoding="async"
                draggable="false"
                @error="markThumbFailed(item.id)"
              />
              <!-- 仅在缩略图请求进行中显示骨架；无缩略图（或加载失败）时显示图片图标占位 -->
              <span
                v-else-if="item.pending"
                class="block h-full w-full animate-pulse bg-white/[0.08]"
                aria-hidden="true"
              ></span>
              <span
                v-else
                class="flex h-full w-full items-center justify-center text-white/35"
                data-thumb-placeholder
                aria-hidden="true"
              >
                <Icon name="photo" :size="18" />
              </span>
              <span
                class="pointer-events-none absolute bottom-1 right-1 rounded-md bg-black/60 px-1.5 py-0.5 text-[10px] font-medium tabular-nums text-white/85"
              >
                {{ idx + 1 }}
              </span>
            </button>
          </div>
        </div>
      </Transition>

      <!-- 工具栏 -->
      <Transition name="viewer-fade">
        <div
          v-if="loaded && !error"
          class="no-scrollbar pointer-events-auto flex max-w-[calc(100vw-1rem)] items-center gap-0.5 overflow-x-auto rounded-full border border-white/10 bg-black/50 p-1.5 text-white shadow-2xl backdrop-blur-xl sm:gap-1"
          @pointerdown.stop
          @dblclick.stop
        >
          <button
            :class="toolBtn"
            type="button"
            aria-label="缩小"
            v-tooltip:top="'缩小（-）'"
            :disabled="scale <= bounds.min + 1e-6"
            @click="zoomOut"
          >
            <Icon name="zoom-out" :size="17" />
          </button>
          <span
            class="min-w-9 shrink-0 text-center text-xs font-medium tabular-nums text-white/80 sm:min-w-12"
          >
            {{ zoomPercent }}%
          </span>
          <button
            :class="toolBtn"
            type="button"
            aria-label="放大"
            v-tooltip:top="'放大（+）'"
            :disabled="scale >= bounds.max - 1e-6"
            @click="zoomIn"
          >
            <Icon name="zoom-in" :size="17" />
          </button>

          <span class="mx-0.5 h-5 w-px shrink-0 bg-white/15 sm:mx-1"></span>

          <button
            :class="[toolBtn, isActual ? 'ring-1 ring-white/30' : '']"
            type="button"
            aria-label="实际大小"
            :aria-pressed="isActual"
            v-tooltip:top="'实际大小（1）'"
            @click="actualSize"
          >
            <span class="text-[11px] font-semibold tracking-tight">1:1</span>
          </button>
          <button
            :class="toolBtn"
            type="button"
            aria-label="适应窗口"
            v-tooltip:top="'适应窗口'"
            :disabled="isFit"
            @click="fitView"
          >
            <Icon name="fit-screen" :size="17" />
          </button>

          <span class="mx-0.5 h-5 w-px shrink-0 bg-white/15 sm:mx-1"></span>

          <button
            :class="toolBtn"
            type="button"
            aria-label="逆时针旋转"
            v-tooltip:top="'逆时针旋转（Shift+R）'"
            @click="rotate(-90)"
          >
            <Icon name="rotate-left" :size="17" />
          </button>
          <button
            :class="toolBtn"
            type="button"
            aria-label="顺时针旋转"
            v-tooltip:top="'顺时针旋转（R）'"
            @click="rotate(90)"
          >
            <Icon name="rotate-right" :size="17" />
          </button>
          <button
            :class="[toolBtn, flipX ? 'ring-1 ring-white/30' : '']"
            type="button"
            aria-label="水平翻转"
            :aria-pressed="flipX"
            v-tooltip:top="'水平翻转（F）'"
            @click="flip"
          >
            <Icon name="flip-horizontal" :size="17" />
          </button>

          <span class="mx-0.5 h-5 w-px shrink-0 bg-white/15 sm:mx-1"></span>

          <button
            :class="toolBtn"
            type="button"
            aria-label="还原"
            v-tooltip:top="'还原全部（0）'"
            @click="reset"
          >
            <Icon name="reset" :size="17" />
          </button>

          <template v-if="showGallery">
            <span class="mx-0.5 h-5 w-px shrink-0 bg-white/15 sm:mx-1"></span>
            <button
              :class="[toolBtnAuto, listOpen ? 'bg-white/15 text-white ring-1 ring-white/30' : '']"
              type="button"
              :aria-expanded="listOpen"
              :aria-label="listOpen ? '收起图片列表' : '展开图片列表'"
              v-tooltip:top="listOpen ? '收起图片列表（L）' : '展开图片列表（L）'"
              @click="toggleList"
            >
              <Icon name="gallery" :size="16" />
              <span class="hidden text-[11px] font-medium sm:inline">列表</span>
              <Icon :name="listOpen ? 'chevron-down' : 'chevron-up'" :size="13" />
            </button>
          </template>
        </div>
      </Transition>
    </div>
  </div>
</template>

<style scoped>
.viewer-image {
  -webkit-user-drag: none;
  user-select: none;
  -webkit-touch-callout: none;
}

.viewer-fade-enter-active,
.viewer-fade-leave-active {
  transition: opacity 0.25s ease;
}

.viewer-fade-enter-from,
.viewer-fade-leave-to {
  opacity: 0;
}

.thumbs-enter-active,
.thumbs-leave-active {
  transition:
    opacity 0.22s ease,
    transform 0.22s ease;
}

.thumbs-enter-from,
.thumbs-leave-to {
  opacity: 0;
  transform: translateY(10px) scale(0.98);
}

.no-scrollbar {
  scrollbar-width: none;
}

.no-scrollbar::-webkit-scrollbar {
  display: none;
}
</style>
