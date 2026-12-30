<script setup>
import { computed } from 'vue'

/**
 * 用户头像：有头像 URL 时显示图片，否则显示昵称 / 用户名首字。
 */
const props = defineProps({
  user: { type: Object, default: null },
  size: { type: [Number, String], default: 36 },
})

const src = computed(() => props.user?.avatar || '')
const initial = computed(() => {
  const name = props.user?.nickname || props.user?.username || '?'
  return String(name).trim().slice(0, 1).toUpperCase() || '?'
})
const pixelSize = computed(() => `${Number(props.size) || 36}px`)
const fontSize = computed(() => `${Math.max(12, Math.round((Number(props.size) || 36) * 0.42))}px`)
</script>

<template>
  <span
    class="inline-flex shrink-0 items-center justify-center overflow-hidden rounded-full bg-primary font-semibold text-primary-content select-none"
    :style="{ width: pixelSize, height: pixelSize, fontSize }"
    aria-hidden="true"
  >
    <img v-if="src" :src="src" :alt="user?.username || '头像'" class="h-full w-full object-cover" />
    <span v-else>{{ initial }}</span>
  </span>
</template>
