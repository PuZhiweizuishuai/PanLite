import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as transfersApi from '@/api/transfers'
import { useToastStore } from '@/stores/toast'

/**
 * 跨服务器传输任务（docs/05 §4.2 传输列表）：
 * 挂载空间「保存到我的文件」（import → 下载任务）、「上传到挂载空间」（export → 上传任务）
 * 以及离线下载（offline → 离线下载任务）由服务端后台执行，本 store 轮询 GET /transfers
 * 同步进度，驱动右上角传输列表弹框与角标。
 * - 有进行中任务或弹框打开时每 2s 轮询，空闲时自动停止；
 * - 任务完成 / 失败时给出提示，并广播 lastCompletedAt / exportsChanged 供文件列表、
 *   文件夹树、存储空间与挂载页联动刷新。
 */
export const useTransfersStore = defineStore('transfers', () => {
  const toast = useToastStore()
  const items = ref([])
  const importActive = ref(0)
  const exportActive = ref(0)
  const offlineActive = ref(0)
  const panelOpen = ref(false)
  /** 当前分栏：download（下载任务）/ upload（上传任务）/ offline（离线下载） */
  const activeTab = ref('download')
  const loading = ref(false)
  /** 导入 / 离线下载完成时间戳：文件列表 / 文件夹树 / 存储空间据此刷新 */
  const lastCompletedAt = ref(0)
  /** 导出完成事件 { policyId, at }：挂载页据此刷新远端目录 */
  const exportsChanged = ref({ policyId: 0, at: 0 })

  let timer = null
  let prevStatus = new Map()
  let initialized = false

  const activeCount = computed(() => importActive.value + exportActive.value + offlineActive.value)
  const importItems = computed(() => items.value.filter((it) => it.type === 'import'))
  const exportItems = computed(() => items.value.filter((it) => it.type === 'export'))
  const offlineItems = computed(() => items.value.filter((it) => it.type === 'offline'))
  const hasFinished = computed(() =>
    items.value.some((it) => ['done', 'failed', 'canceled'].includes(it.status)),
  )

  async function refresh() {
    if (loading.value) return
    loading.value = true
    try {
      const res = await transfersApi.listTransfers({ limit: 100 })
      const next = res?.items || []
      // 仅在已初始化后的状态变化时提示（首次加载不打扰）
      if (initialized) {
        for (const it of next) {
          const prev = prevStatus.get(it.id)
          if (!prev || prev === it.status) continue
          if (it.status === 'done') {
            if (it.type === 'import') {
              lastCompletedAt.value = Date.now()
              toast.success(
                it.is_dir
                  ? `已保存文件夹「${it.name}」到「全部文件」`
                  : `已保存到「全部文件」：${it.name}`,
              )
            } else if (it.type === 'offline') {
              lastCompletedAt.value = Date.now()
              toast.success(
                it.is_dir
                  ? `离线下载已完成，文件夹「${it.name}」已保存到「全部文件」`
                  : `离线下载已完成：${it.name}`,
              )
            } else {
              exportsChanged.value = { policyId: it.policy_id, at: Date.now() }
              toast.success(`已上传到挂载空间：${it.name}`)
            }
          } else if (it.status === 'failed') {
            toast.error(`${it.name}：${it.error || '传输失败'}`)
          }
        }
      }
      initialized = true
      prevStatus = new Map(next.map((it) => [it.id, it.status]))
      items.value = next
      importActive.value = Number(res?.import_active || 0)
      exportActive.value = Number(res?.export_active || 0)
      offlineActive.value = Number(res?.offline_active || 0)
    } catch {
      // 轮询失败静默忽略，下一轮自动重试
    } finally {
      loading.value = false
    }
    ensurePolling()
  }

  function ensurePolling() {
    const need = panelOpen.value || activeCount.value > 0
    if (need && !timer) {
      timer = window.setInterval(refresh, 2000)
    } else if (!need && timer) {
      window.clearInterval(timer)
      timer = null
    }
  }

  function openPanel(tab) {
    if (tab === 'upload' || tab === 'download' || tab === 'offline') activeTab.value = tab
    panelOpen.value = true
    refresh()
  }

  function closePanel() {
    panelOpen.value = false
    ensurePolling()
  }

  function togglePanel() {
    if (panelOpen.value) closePanel()
    else openPanel()
  }

  async function cancel(id) {
    try {
      await transfersApi.cancelTransfer(id)
    } catch (err) {
      toast.error(err?.message || '取消传输失败')
    }
    refresh()
  }

  async function retry(id) {
    try {
      await transfersApi.retryTransfer(id)
    } catch (err) {
      toast.error(err?.message || '重试传输失败')
    }
    refresh()
  }

  async function remove(id) {
    try {
      await transfersApi.removeTransfer(id)
    } catch (err) {
      toast.error(err?.message || '移除记录失败')
    }
    refresh()
  }

  async function clearFinished() {
    try {
      await transfersApi.clearTransfers()
    } catch (err) {
      toast.error(err?.message || '清理记录失败')
    }
    refresh()
  }

  function reset() {
    if (timer) {
      window.clearInterval(timer)
      timer = null
    }
    items.value = []
    importActive.value = 0
    exportActive.value = 0
    offlineActive.value = 0
    panelOpen.value = false
    prevStatus = new Map()
    initialized = false
    lastCompletedAt.value = 0
    exportsChanged.value = { policyId: 0, at: 0 }
  }

  return {
    items,
    importItems,
    exportItems,
    offlineItems,
    importActive,
    exportActive,
    offlineActive,
    activeCount,
    hasFinished,
    panelOpen,
    activeTab,
    loading,
    lastCompletedAt,
    exportsChanged,
    refresh,
    openPanel,
    closePanel,
    togglePanel,
    cancel,
    retry,
    remove,
    clearFinished,
    reset,
  }
})
