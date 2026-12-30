<script setup>
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import FileBrowser from '@/components/file/FileBrowser.vue'

/**
 * 全部文件页（docs/05 §5.1）：`/files?parent_id=` 目录浏览；顶栏全局搜索跳转 `/files?search=` 时展示全局搜索结果。
 */
const route = useRoute()

const parentId = computed(() => Number(route.query.parent_id) || 0)
const searchKeyword = computed(() => String(route.query.search || '').trim())
</script>

<template>
  <div class="h-full min-h-0">
    <FileBrowser
      v-if="searchKeyword"
      :key="`search-${searchKeyword}`"
      mode="search"
      :keyword="searchKeyword"
      title="搜索结果"
      :subtitle="`全局搜索（名称 / 备注 / 标签）：${searchKeyword}`"
    />
    <FileBrowser v-else mode="dir" :parent-id="parentId" />
  </div>
</template>
