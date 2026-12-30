<script setup>
import FileBrowser from '@/components/file/FileBrowser.vue'
</script>

<template>
  <div class="h-full min-h-0">
    <FileBrowser
      mode="recent"
      title="最近使用"
      subtitle="按最近访问时间倒序，快速回到近期处理过的文件"
    />
  </div>
</template>
