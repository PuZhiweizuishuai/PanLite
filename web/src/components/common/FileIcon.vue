<script setup>
import { computed } from 'vue'
import { fileVisual } from '@/utils/fileType'
import Icon from '@/components/common/Icon.vue'

const props = defineProps({
  file: { type: Object, required: true },
  size: { type: [Number, String], default: 22 },
})

const visual = computed(() => fileVisual(props.file))
</script>

<template>
  <Icon :name="visual.icon" :size="size" :class="visual.color" />
</template>
