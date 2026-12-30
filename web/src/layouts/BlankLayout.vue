<script setup>
import { useUIStore } from '@/stores/ui'
import Icon from '@/components/common/Icon.vue'

/**
 * 无侧栏的简洁布局：登录 / 注册 / 公开落地页（docs/05 §2）。
 */
const ui = useUIStore()
</script>

<template>
  <div class="relative flex min-h-full flex-col bg-base-200 text-base-content">
    <button
      v-tooltip="ui.theme === 'dark' ? '切换到亮色主题' : '切换到暗色主题'"
      class="btn btn-ghost btn-circle btn-sm absolute top-3 right-3"
      type="button"
      :aria-label="ui.theme === 'dark' ? '切换到亮色主题' : '切换到暗色主题'"
      @click="ui.toggleTheme()"
    >
      <Icon :name="ui.theme === 'dark' ? 'sun' : 'moon'" :size="18" />
    </button>

    <div class="flex flex-1 items-center justify-center p-4">
      <RouterView />
    </div>

    <footer class="pb-4 text-center text-xs text-base-content/50">PanLite · 轻量私有网盘</footer>
  </div>
</template>
