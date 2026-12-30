import { ref } from 'vue'
import { defineStore } from 'pinia'
import * as sharesApi from '@/api/shares'

/**
 * 分享状态（docs/05 §3）：我分享的列表 / 筛选分页 / 访问日志缓存。
 */
export const useShareStore = defineStore('shares', () => {
  const items = ref([])
  const total = ref(0)
  const page = ref(1)
  const pageSize = ref(20)
  const kind = ref('')
  const status = ref('')
  const loading = ref(false)
  const error = ref('')
  const received = ref([])
  const receivedLoading = ref(false)

  async function fetchShares(resetPage = false) {
    if (resetPage) page.value = 1
    loading.value = true
    error.value = ''
    try {
      const params = {
        page: page.value,
        page_size: pageSize.value,
      }
      if (kind.value) params.kind = kind.value
      if (status.value) params.status = status.value
      const res = await sharesApi.listShares(params)
      items.value = res?.items ?? []
      total.value = res?.total ?? 0
    } catch (err) {
      error.value = err?.message || '加载分享列表失败'
      items.value = []
      total.value = 0
    } finally {
      loading.value = false
    }
  }

  async function fetchReceived() {
    receivedLoading.value = true
    try {
      const res = await sharesApi.listReceivedShares()
      received.value = res?.items ?? []
    } finally {
      receivedLoading.value = false
    }
  }

  function reset() {
    items.value = []
    total.value = 0
    page.value = 1
    kind.value = ''
    status.value = ''
    error.value = ''
    received.value = []
  }

  return {
    items,
    total,
    page,
    pageSize,
    kind,
    status,
    loading,
    error,
    received,
    receivedLoading,
    fetchShares,
    fetchReceived,
    reset,
  }
})
