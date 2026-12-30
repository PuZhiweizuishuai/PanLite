<script setup>
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'

/**
 * 头像裁剪器（原生 canvas，docs/05 §8）。
 * 选择图片后居中裁剪为 1:1，支持拖拽调整位置与缩放，输出 256×256 JPEG。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  src: { type: String, default: '' },
})

const emit = defineEmits(['cancel', 'confirm'])

const VIEWPORT = 320
const OUTPUT_SIZE = 256

const previewCanvas = ref(null)
const zoom = ref(1)
const offset = ref({ x: 0, y: 0 })
const dragging = ref(false)
const imageReady = ref(false)
const error = ref('')
const processing = ref(false)
const stage = ref(null)

let image = null
let dragStart = null

function clampOffset() {
  if (!image) return
  const baseScale = Math.max(VIEWPORT / image.naturalWidth, VIEWPORT / image.naturalHeight)
  const scale = baseScale * zoom.value
  const overflowW = Math.max(0, image.naturalWidth * scale - VIEWPORT)
  const overflowH = Math.max(0, image.naturalHeight * scale - VIEWPORT)
  offset.value = {
    x: Math.min(overflowW / 2, Math.max(-overflowW / 2, offset.value.x)),
    y: Math.min(overflowH / 2, Math.max(-overflowH / 2, offset.value.y)),
  }
}

function drawPreview() {
  const canvas = previewCanvas.value
  if (!canvas || !image || !imageReady.value) return
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  const baseScale = Math.max(VIEWPORT / image.naturalWidth, VIEWPORT / image.naturalHeight)
  const scale = baseScale * zoom.value
  const drawW = image.naturalWidth * scale
  const drawH = image.naturalHeight * scale
  const drawX = (VIEWPORT - drawW) / 2 + offset.value.x
  const drawY = (VIEWPORT - drawH) / 2 + offset.value.y

  ctx.clearRect(0, 0, VIEWPORT, VIEWPORT)
  ctx.fillStyle = '#111'
  ctx.fillRect(0, 0, VIEWPORT, VIEWPORT)
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(image, drawX, drawY, drawW, drawH)
}

function loadImage(src) {
  error.value = ''
  imageReady.value = false
  if (!src) return
  const img = new Image()
  img.onload = () => {
    image = img
    zoom.value = 1
    offset.value = { x: 0, y: 0 }
    imageReady.value = true
    nextTick(drawPreview)
  }
  img.onerror = () => {
    error.value = '无法读取该图片，请更换文件'
  }
  img.src = src
}

function onZoomInput() {
  clampOffset()
  nextTick(drawPreview)
}

function startDrag(event) {
  if (!imageReady.value) return
  dragging.value = true
  dragStart = {
    pointerX: event.clientX ?? event.touches?.[0]?.clientX ?? 0,
    pointerY: event.clientY ?? event.touches?.[0]?.clientY ?? 0,
    originX: offset.value.x,
    originY: offset.value.y,
  }
  window.addEventListener('pointermove', onDrag)
  window.addEventListener('pointerup', stopDrag)
}

function onDrag(event) {
  if (!dragging.value || !dragStart) return
  const dx = (event.clientX ?? 0) - dragStart.pointerX
  const dy = (event.clientY ?? 0) - dragStart.pointerY
  offset.value = { x: dragStart.originX + dx, y: dragStart.originY + dy }
  clampOffset()
  drawPreview()
}

function stopDrag() {
  dragging.value = false
  dragStart = null
  window.removeEventListener('pointermove', onDrag)
  window.removeEventListener('pointerup', stopDrag)
}

function reset() {
  zoom.value = 1
  offset.value = { x: 0, y: 0 }
  clampOffset()
  nextTick(drawPreview)
}

function confirmCrop() {
  if (!image || !imageReady.value) return
  const baseScale = Math.max(VIEWPORT / image.naturalWidth, VIEWPORT / image.naturalHeight)
  const scale = baseScale * zoom.value
  const drawW = image.naturalWidth * scale
  const drawH = image.naturalHeight * scale
  const drawX = (VIEWPORT - drawW) / 2 + offset.value.x
  const drawY = (VIEWPORT - drawH) / 2 + offset.value.y
  // 视口 (0,0,VIEWPORT,VIEWPORT) 映射到原图坐标
  const sx = -drawX / scale
  const sy = -drawY / scale
  const sw = VIEWPORT / scale
  const sh = VIEWPORT / scale

  const out = document.createElement('canvas')
  out.width = OUTPUT_SIZE
  out.height = OUTPUT_SIZE
  const ctx = out.getContext('2d')
  if (!ctx) {
    error.value = '当前浏览器不支持 canvas，无法裁剪头像'
    return
  }
  ctx.imageSmoothingQuality = 'high'
  ctx.drawImage(image, sx, sy, sw, sh, 0, 0, OUTPUT_SIZE, OUTPUT_SIZE)
  processing.value = true
  out.toBlob(
    (blob) => {
      processing.value = false
      if (!blob) {
        error.value = '生成头像失败，请重试'
        return
      }
      const file = new File([blob], 'avatar.jpg', { type: 'image/jpeg' })
      emit('confirm', file)
    },
    'image/jpeg',
    0.9,
  )
}

watch(
  () => [props.open, props.src],
  ([open, src]) => {
    if (open && src) loadImage(src)
    if (!open) {
      image = null
      imageReady.value = false
      error.value = ''
      stopDrag()
    }
  },
)

onBeforeUnmount(stopDrag)
</script>

<template>
  <div v-if="open" class="modal modal-open" role="dialog" aria-modal="true" aria-label="裁剪头像">
    <div class="modal-box max-w-lg">
      <h3 class="text-lg font-semibold">裁剪头像</h3>
      <p class="mt-1 text-xs text-base-content/60">
        拖拽调整位置，滑块缩放；头像会保存为 256×256 JPEG。
      </p>

      <div v-if="error" role="alert" class="alert alert-error alert-soft mt-3 py-2 text-sm">
        <Icon name="exclamation" :size="16" />
        <span>{{ error }}</span>
      </div>

      <div class="mt-4 flex flex-col items-center gap-4">
        <div
          ref="stage"
          class="relative touch-none overflow-hidden rounded-full border-4 border-primary/60 bg-base-300 select-none"
          :class="dragging ? 'cursor-grabbing' : 'cursor-grab'"
          :style="{ width: `${VIEWPORT}px`, height: `${VIEWPORT}px`, maxWidth: '100%' }"
          @pointerdown.prevent="startDrag"
        >
          <canvas
            ref="previewCanvas"
            :width="VIEWPORT"
            :height="VIEWPORT"
            class="block h-full w-full"
          ></canvas>
          <div
            v-if="!imageReady && !error"
            class="absolute inset-0 flex items-center justify-center text-xs text-base-content/60"
          >
            <span class="loading loading-spinner loading-sm"></span>
          </div>
        </div>

        <label class="flex w-full max-w-xs items-center gap-2 text-xs text-base-content/70">
          <span>缩放</span>
          <input
            v-model.number="zoom"
            type="range"
            min="1"
            max="3"
            step="0.01"
            class="range range-primary range-xs flex-1"
            :disabled="!imageReady"
            @input="onZoomInput"
          />
          <span class="w-10 text-right">{{ zoom.toFixed(1) }}×</span>
        </label>
      </div>

      <div class="modal-action">
        <button class="btn btn-ghost btn-sm" type="button" :disabled="!imageReady" @click="reset">
          重置
        </button>
        <button class="btn btn-ghost btn-sm" type="button" @click="emit('cancel')">取消</button>
        <button
          class="btn btn-primary btn-sm"
          type="button"
          :disabled="!imageReady || processing"
          @click="confirmCrop"
        >
          <span v-if="processing" class="loading loading-spinner loading-xs"></span>
          保存头像
        </button>
      </div>
    </div>
    <div class="modal-backdrop" @click="emit('cancel')"></div>
  </div>
</template>
