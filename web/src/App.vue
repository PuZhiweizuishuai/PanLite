<script setup>
import { watch } from 'vue'
import { useUIStore } from '@/stores/ui'
import ToastHost from '@/components/common/ToastHost.vue'

const ui = useUIStore()

// 主题切换（data-theme）时同步到 <html>，并联动 Vditor 主题（预览组件响应 ui.theme）
watch(
  () => ui.theme,
  () => ui.applyTheme(),
)
</script>

<template>
  <RouterView />
  <ToastHost />
</template>
