<script setup>
import { computed, onMounted, watch } from 'vue'
import { useRoute } from 'vue-router'
import FileBrowser from '@/components/file/FileBrowser.vue'
import { useTagsStore } from '@/stores/tags'

/** 标签筛选页 `/tags/:id`：跨目录列出绑定该标签的文件与文件夹。 */
const route = useRoute()
const tagsStore = useTagsStore()

const tagId = computed(() => Number(route.params.id) || 0)
const tag = computed(() => tagsStore.byId(tagId.value))
const subtitle = computed(() => {
  if (!tag.value) return '标签筛选'
  const color = tag.value.color || '默认'
  return `${tag.value.file_count} 项 · 颜色 ${color} · 支持批量移动 / 复制 / 下载 / 删除`
})

onMounted(() => tagsStore.load(true))
watch(tagId, () => tagsStore.load(true))
</script>

<template>
  <div class="h-full min-h-0">
    <FileBrowser
      :key="`tag-${tagId}`"
      mode="tag"
      :tag-id="tagId"
      :title="tag ? tag.name : '标签'"
      :subtitle="subtitle"
    />
  </div>
</template>
