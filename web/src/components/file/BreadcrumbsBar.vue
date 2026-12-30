<script setup>
import Icon from '@/components/common/Icon.vue'

defineProps({
  breadcrumbs: { type: Array, default: () => [] },
  rootLabel: { type: String, default: '全部文件' },
  compact: { type: Boolean, default: false },
})

defineEmits(['navigate'])
</script>

<template>
  <nav class="flex min-w-0 items-center gap-0.5 overflow-x-auto" aria-label="当前位置">
    <button
      type="button"
      class="btn btn-ghost btn-xs gap-1 px-2"
      :class="breadcrumbs.length ? '' : 'pointer-events-none'"
      @click="$emit('navigate', 0)"
    >
      <Icon name="home" :size="14" />
      <span>{{ rootLabel }}</span>
    </button>
    <template v-for="crumb in breadcrumbs" :key="crumb.id">
      <Icon name="chevron-right" :size="13" class="text-base-content/40" />
      <button
        type="button"
        class="btn btn-ghost btn-xs max-w-40 truncate px-2"
        :class="compact ? 'font-normal' : ''"
        :title="crumb.name"
        @click="$emit('navigate', crumb.id)"
      >
        {{ crumb.name }}
      </button>
    </template>
  </nav>
</template>
