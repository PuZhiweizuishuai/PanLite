import { ref } from 'vue'
import { defineStore } from 'pinia'
import { listStorages } from '@/api/storage'

/**
 * 用户存储配置 / 挂载空间状态（GET /storages）：
 * 侧边栏「挂载空间」、个人设置「存储配置」与挂载浏览页共用，
 * 避免重复请求；存储配置新增 / 修改 / 删除后调用 invalidate() 触发下次刷新。
 */
export const useStoragesStore = defineStore('storages', () => {
  const items = ref([])
  const system = ref(null)
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref('')
  let requestSeq = 0

  async function load(force = false) {
    if (loading.value) return
    if (loaded.value && !force) return
    loading.value = true
    error.value = ''
    const seq = ++requestSeq
    try {
      const res = await listStorages()
      if (seq !== requestSeq) return
      items.value = res?.items ?? []
      system.value = res?.system ?? null
      loaded.value = true
    } catch (err) {
      if (seq === requestSeq) {
        error.value = err?.message || '加载存储配置失败'
      }
    } finally {
      if (seq === requestSeq) loading.value = false
    }
  }

  function invalidate() {
    loaded.value = false
  }

  function reset() {
    requestSeq += 1
    items.value = []
    system.value = null
    loading.value = false
    loaded.value = false
    error.value = ''
  }

  return { items, system, loading, loaded, error, load, invalidate, reset }
})
