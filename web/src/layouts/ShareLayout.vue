<script setup>
import { useUIStore } from '@/stores/ui'
import Icon from '@/components/common/Icon.vue'

/**
 * 公开分享落地页布局（docs/05 §2、§7）：无侧栏，品牌顶栏 + 主题切换 + 页脚。
 */
const ui = useUIStore()
</script>

<template>
  <div class="relative flex min-h-full flex-col bg-base-200 text-base-content">
    <header class="border-b border-base-300 bg-base-100">
      <div class="mx-auto flex h-14 w-full max-w-5xl items-center gap-2 px-4">
        <RouterLink to="/" class="flex items-center gap-2 text-lg font-bold">
          <span
            class="inline-flex h-7 w-7 items-center justify-center rounded-lg bg-primary text-primary-content"
          >
            <Icon name="folder" :size="18" />
          </span>
          <span class="tracking-tight">PanLite</span>
        </RouterLink>
        <span class="badge badge-ghost badge-sm ml-1">文件分享</span>
        <button
          v-tooltip="ui.theme === 'dark' ? '切换到亮色主题' : '切换到暗色主题'"
          class="btn btn-ghost btn-circle btn-sm ml-auto"
          type="button"
          :aria-label="ui.theme === 'dark' ? '切换到亮色主题' : '切换到暗色主题'"
          @click="ui.toggleTheme()"
        >
          <Icon :name="ui.theme === 'dark' ? 'sun' : 'moon'" :size="18" />
        </button>
      </div>
    </header>

    <main class="mx-auto w-full max-w-5xl flex-1 px-3 py-4 sm:px-4 sm:py-6">
      <RouterView />
    </main>

    <footer class="pb-4 text-center text-xs text-base-content/50">
      PanLite · 轻量私有网盘 · 分享内容由分享者提供
    </footer>
  </div>
</template>
