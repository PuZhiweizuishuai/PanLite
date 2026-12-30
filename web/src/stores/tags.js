import { defineStore } from 'pinia'
import { ref } from 'vue'
import * as tagsApi from '@/api/tags'

/**
 * 用户标签缓存（侧栏与标签页共用，docs/05 §3.3）。写完（创建 / 更新 / 删除 / 文件改标签）后调用 load 刷新。
 */
export const useTagsStore = defineStore('tags', () => {
  const items = ref([])
  const loaded = ref(false)
  const loading = ref(false)

  async function load(force = false) {
    if (loading.value) return items.value
    if (loaded.value && !force) return items.value
    loading.value = true
    try {
      const res = await tagsApi.listTags()
      items.value = res.items || []
      loaded.value = true
      return items.value
    } finally {
      loading.value = false
    }
  }

  function byId(id) {
    return items.value.find((tag) => tag.id === Number(id)) || null
  }

  function reset() {
    items.value = []
    loaded.value = false
  }

  return { items, loaded, loading, load, byId, reset }
})
