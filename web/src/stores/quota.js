import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import { fetchQuota } from '@/api/user'

/**
 * 当前用户存储空间配额（/users/me/quota）。
 * 侧边栏底部进度条、个人设置「存储空间」等共用，避免重复请求。
 */
export const useQuotaStore = defineStore('quota', () => {
  const data = ref(null)
  const loading = ref(false)
  const loaded = ref(false)
  const error = ref('')
  let pending = null

  const usedBytes = computed(() => data.value?.total_used_bytes ?? 0)
  const quotaBytes = computed(() => data.value?.total_quota_bytes ?? 0)
  const unlimited = computed(() => Boolean(data.value?.unlimited))
  const availableBytes = computed(() => {
    if (!data.value || unlimited.value) return 0
    return Math.max(0, quotaBytes.value - usedBytes.value)
  })
  const percent = computed(() => {
    if (!data.value || unlimited.value || quotaBytes.value <= 0) return 0
    return Math.min(100, Math.max(0, Math.round((usedBytes.value / quotaBytes.value) * 100)))
  })

  /** 拉取配额；并发调用复用同一个请求。 */
  async function load({ force = false } = {}) {
    if (!force && loaded.value) return data.value
    if (pending) return pending
    loading.value = true
    error.value = ''
    pending = fetchQuota()
      .then((result) => {
        data.value = result
        loaded.value = true
        return result
      })
      .catch((err) => {
        error.value = err?.message || '加载存储空间失败'
        return null
      })
      .finally(() => {
        loading.value = false
        pending = null
      })
    return pending
  }

  /** 强制刷新（上传完成 / 路由切换 / 窗口重新聚焦时调用）。 */
  function refresh() {
    return load({ force: true })
  }

  function reset() {
    data.value = null
    loading.value = false
    loaded.value = false
    error.value = ''
    pending = null
  }

  return {
    data,
    loading,
    loaded,
    error,
    usedBytes,
    quotaBytes,
    unlimited,
    availableBytes,
    percent,
    load,
    refresh,
    reset,
  }
})