<script setup>
import FileBrowser from '@/components/file/FileBrowser.vue'
</script>

<template>
  <div class="h-full min-h-0">
    <FileBrowser mode="starred" title="收藏" subtitle="全部已收藏的文件与文件夹（跨目录）" />
  </div>
</template>
