<script setup>
import FileBrowser from '@/components/file/FileBrowser.vue'
</script>

<template>
  <div class="h-full min-h-0">
    <FileBrowser
      mode="trash"
      title="回收站"
      subtitle="删除的文件与文件夹可在此恢复；彻底删除或到期清理后不可找回"
    />
  </div>
</template>
