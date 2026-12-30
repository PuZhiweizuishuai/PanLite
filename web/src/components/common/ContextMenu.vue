<script setup>
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'

/**
 * 通用右键菜单：Teleport 到 body，点击外部 / Esc / 滚动自动关闭（docs/05 §5.3）。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  x: { type: Number, default: 0 },
  y: { type: Number, default: 0 },
  items: { type: Array, default: () => [] },
})

const emit = defineEmits(['select', 'close'])
const menuRef = ref(null)
const pos = ref({ left: 0, top: 0 })

function updatePosition() {
  const width = 220
  const height = Math.min(480, props.items.length * 34 + 16)
  const vw = window.innerWidth
  const vh = window.innerHeight
  pos.value = {
    left: Math.max(8, Math.min(props.x, vw - width - 8)),
    top: Math.max(8, Math.min(props.y, vh - height - 8)),
  }
}

function onPointerDown(e) {
  if (menuRef.value && !menuRef.value.contains(e.target)) emit('close')
}
function onKey(e) {
  if (e.key === 'Escape') emit('close')
}

watch(
  () => [props.open, props.x, props.y],
  () => {
    if (props.open) updatePosition()
  },
  { immediate: true },
)

onMounted(() => {
  window.addEventListener('pointerdown', onPointerDown, true)
  window.addEventListener('keydown', onKey)
  window.addEventListener('resize', updatePosition)
})
onBeforeUnmount(() => {
  window.removeEventListener('pointerdown', onPointerDown, true)
  window.removeEventListener('keydown', onKey)
  window.removeEventListener('resize', updatePosition)
})

function pick(item) {
  if (item.disabled) return
  emit('select', item.key)
  emit('close')
}
</script>

<template>
  <Teleport to="body">
    <ul
      v-if="open"
      ref="menuRef"
      class="menu fixed z-[90] w-56 rounded-box border border-base-300 bg-base-100 p-1.5 text-sm shadow-xl"
      role="menu"
      :style="{ left: `${pos.left}px`, top: `${pos.top}px` }"
      @contextmenu.prevent
    >
      <template v-for="(item, idx) in items" :key="item.key || `divider-${idx}`">
        <li v-if="item.divider" class="my-1 border-t border-base-200"></li>
        <li v-else>
          <button
            type="button"
            class="gap-2"
            :class="item.danger ? 'text-error' : ''"
            :disabled="item.disabled"
            role="menuitem"
            @click="pick(item)"
          >
            <Icon v-if="item.icon" :name="item.icon" :size="16" />
            <span>{{ item.label }}</span>
          </button>
        </li>
      </template>
    </ul>
  </Teleport>
</template>
