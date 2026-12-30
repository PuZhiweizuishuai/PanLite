<script setup>
import AppHeader from '@/components/layout/AppHeader.vue'

/**
 * 管理后台独立布局（对标 Nextcloud 管理设置页）：共享全局顶栏，但作为独立页面渲染，
 * 不沿用文件应用侧栏（后台分区导航由 AdminView 提供）。
 */
</script>

<template>
  <div class="flex h-full flex-col bg-base-200 text-base-content">
    <AppHeader />
    <div class="min-h-0 flex-1 overflow-hidden">
      <RouterView />
    </div>
  </div>
</template>
