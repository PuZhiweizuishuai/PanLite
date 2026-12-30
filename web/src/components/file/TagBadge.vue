<script setup>
import { computed } from 'vue'
import Icon from '@/components/common/Icon.vue'

const props = defineProps({
  tag: { type: Object, required: true },
  removable: { type: Boolean, default: false },
  active: { type: Boolean, default: false },
})

defineEmits(['remove', 'click'])

const style = computed(() => {
  if (!props.tag.color) return undefined
  return {
    backgroundColor: `${props.tag.color}1f`,
    borderColor: `${props.tag.color}66`,
    color: props.tag.color,
  }
})
</script>

<template>
  <span
    class="badge badge-sm gap-1 border"
    :class="[
      tag.color ? '' : 'badge-primary badge-outline',
      active ? 'ring-2 ring-primary/40' : '',
      $attrs.class,
    ]"
    :style="style"
  >
    <button type="button" class="inline-flex items-center gap-1" @click="$emit('click', tag)">
      <span
        class="inline-block h-2 w-2 rounded-full"
        :style="{ backgroundColor: tag.color || 'currentColor' }"
      ></span>
      <span class="max-w-28 truncate">{{ tag.name }}</span>
    </button>
    <button
      v-if="removable"
      type="button"
      class="ml-0.5 inline-flex items-center"
      :aria-label="`移除标签 ${tag.name}`"
      @click.stop="$emit('remove', tag)"
    >
      <Icon name="x-mark" :size="10" />
    </button>
  </span>
</template>
