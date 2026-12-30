import { computed, ref } from 'vue'
import { defineStore } from 'pinia'
import * as notesApi from '@/api/notes'

/**
 * 便签状态（docs/05 §3、§5）：列表 / 当前编辑 / 自动保存状态 / 回收站。
 * 自动保存采用“串行队列 + 合并待保存字段”：保存进行中产生的新修改在下一轮合并提交，避免并发覆盖。
 */
export const useNoteStore = defineStore('notes', () => {
  // ---------- 列表 ----------
  const items = ref([])
  const total = ref(0)
  const page = ref(1)
  const pageSize = ref(50)
  const keyword = ref('')
  const tagId = ref(0)
  const pinnedFilter = ref('all') // all | pinned
  const loading = ref(false)
  const listError = ref('')

  // ---------- 回收站 ----------
  const trashItems = ref([])
  const trashTotal = ref(0)
  const trashLoading = ref(false)

  // ---------- 当前编辑 ----------
  const current = ref(null)
  const loadingCurrent = ref(false)
  const saveStatus = ref('idle') // idle | saving | saved | error
  const saveError = ref('')
  const lastSavedAt = ref(null)

  let pendingPayload = null
  let savingPromise = null

  const hasNotes = computed(() => items.value.length > 0)

  function patchSummary(note) {
    if (!note?.id) return
    const idx = items.value.findIndex((n) => n.id === note.id)
    if (idx >= 0) {
      items.value[idx] = { ...items.value[idx], ...note }
      // 置顶优先、其次更新时间倒序（本地即时排序）
      if (pinnedFilter.value === 'pinned' && !items.value[idx].pinned) {
        items.value.splice(idx, 1)
        total.value = Math.max(0, total.value - 1)
      }
    }
  }

  async function fetchList(resetPage = false) {
    if (resetPage) page.value = 1
    loading.value = true
    listError.value = ''
    try {
      const params = { page: page.value, page_size: pageSize.value }
      if (keyword.value.trim()) params.keyword = keyword.value.trim()
      if (tagId.value) params.tag_id = tagId.value
      if (pinnedFilter.value === 'pinned') params.pinned = true
      const res = await notesApi.listNotes(params)
      items.value = res?.items ?? []
      total.value = res?.total ?? 0
    } catch (err) {
      listError.value = err?.message || '加载便签失败'
      items.value = []
      total.value = 0
    } finally {
      loading.value = false
    }
  }

  async function fetchTrash() {
    trashLoading.value = true
    try {
      const res = await notesApi.listNoteTrash({ page: 1, page_size: 100 })
      trashItems.value = res?.items ?? []
      trashTotal.value = res?.total ?? 0
    } finally {
      trashLoading.value = false
    }
  }

  /** 新建便签并设为当前编辑（title / content / color 可选）。 */
  async function createNote(payload = {}) {
    const dto = await notesApi.createNote(payload)
    items.value = [dto, ...items.value]
    total.value += 1
    current.value = dto
    saveStatus.value = 'saved'
    saveError.value = ''
    lastSavedAt.value = new Date()
    return dto
  }

  /** 打开便签：拉取全文（列表项不含 content）。 */
  async function openNote(id) {
    if (current.value?.id === id && !loadingCurrent.value && current.value?.content !== undefined) {
      return current.value
    }
    // 打开其它便签前把挂起字段尽量落盘
    await flushPending()
    loadingCurrent.value = true
    try {
      const dto = await notesApi.getNote(id)
      current.value = dto
      saveStatus.value = 'saved'
      saveError.value = ''
      lastSavedAt.value = dto?.updated_at ? new Date(dto.updated_at) : null
      return dto
    } finally {
      loadingCurrent.value = false
    }
  }

  function setCurrent(note) {
    current.value = note
    saveStatus.value = 'saved'
    saveError.value = ''
    lastSavedAt.value = note?.updated_at ? new Date(note.updated_at) : null
  }

  /** 等待保存队列清空（切换便签 / 离开页面前调用）。 */
  async function flushPending() {
    if (savingPromise) {
      try {
        await savingPromise
      } catch {
        // 错误状态已记录
      }
    }
    if (pendingPayload) {
      try {
        await saveCurrent(pendingPayload)
      } catch {
        // ignore
      }
    }
  }

  /**
   * 更新当前便签（部分字段），串行自动保存。
   * @param {object} patch 例如 { content } / { title } / { color } / { pinned } / { tag_ids }
   */
  async function saveCurrent(patch) {
    const note = current.value
    if (!note?.id) return false
    const id = note.id
    // 本地立即生效
    if (patch.content !== undefined) note.content = patch.content
    if (patch.title !== undefined) note.title = patch.title
    if (patch.color !== undefined) note.color = patch.color
    if (patch.pinned !== undefined) note.pinned = patch.pinned
    pendingPayload = { ...(pendingPayload || {}), ...patch }
    saveStatus.value = 'saving'
    saveError.value = ''
    if (savingPromise) return savingPromise

    savingPromise = (async () => {
      let ok = true
      while (pendingPayload) {
        const payload = pendingPayload
        pendingPayload = null
        try {
          const dto = await notesApi.updateNote(id, payload)
          if (current.value && current.value.id === id) {
            const keepContent = pendingPayload && pendingPayload.content !== undefined
            const keepTitle = pendingPayload && pendingPayload.title !== undefined
            const keepColor = pendingPayload && pendingPayload.color !== undefined
            current.value = {
              ...current.value,
              ...dto,
              content: keepContent ? current.value.content : (dto.content ?? current.value.content),
              title: keepTitle ? current.value.title : (dto.title ?? current.value.title),
              color: keepColor ? current.value.color : (dto.color ?? current.value.color),
            }
          }
          // 列表摘要不携带 content，避免把全文塞进列表
          const summary = { ...dto }
          delete summary.content
          patchSummary(summary)
          lastSavedAt.value = new Date()
          saveStatus.value = pendingPayload ? 'saving' : 'saved'
        } catch (err) {
          // 保存失败：把失败字段放回待保存队列（保留更新字段），等待重试
          pendingPayload = { ...payload, ...(pendingPayload || {}) }
          saveStatus.value = 'error'
          saveError.value = err?.message || '保存失败'
          ok = false
          break
        }
      }
      return ok
    })()

    try {
      return await savingPromise
    } finally {
      savingPromise = null
    }
  }

  /** 手动重试尚未落盘的修改。 */
  async function retrySave() {
    if (!pendingPayload) {
      saveStatus.value = 'saved'
      return true
    }
    const payload = pendingPayload
    pendingPayload = null
    return saveCurrent(payload)
  }

  /** 当前便签是否存在尚未成功保存的修改。 */
  function hasPendingSave() {
    return Boolean(pendingPayload) || saveStatus.value === 'saving' || saveStatus.value === 'error'
  }

  async function removeNote(id) {
    await notesApi.deleteNote(id)
    items.value = items.value.filter((n) => n.id !== id)
    total.value = Math.max(0, total.value - 1)
    if (current.value?.id === id) {
      current.value = null
      saveStatus.value = 'idle'
      pendingPayload = null
    }
  }

  async function restoreFromTrash(ids) {
    const res = await notesApi.restoreNotes(ids)
    trashItems.value = trashItems.value.filter((n) => !ids.includes(n.id))
    trashTotal.value = Math.max(0, trashTotal.value - (res?.restored ?? ids.length))
    return res
  }

  async function purgeFromTrash(ids = []) {
    const res = await notesApi.purgeNotes(ids)
    if (!ids.length) {
      trashItems.value = []
      trashTotal.value = 0
    } else {
      trashItems.value = trashItems.value.filter((n) => !ids.includes(n.id))
      trashTotal.value = Math.max(0, trashTotal.value - (res?.purged ?? ids.length))
    }
    return res
  }

  function reset() {
    items.value = []
    total.value = 0
    trashItems.value = []
    trashTotal.value = 0
    current.value = null
    keyword.value = ''
    tagId.value = 0
    pinnedFilter.value = 'all'
    saveStatus.value = 'idle'
    saveError.value = ''
    lastSavedAt.value = null
    pendingPayload = null
  }

  return {
    items,
    total,
    page,
    pageSize,
    keyword,
    tagId,
    pinnedFilter,
    loading,
    listError,
    trashItems,
    trashTotal,
    trashLoading,
    current,
    loadingCurrent,
    saveStatus,
    saveError,
    lastSavedAt,
    hasNotes,
    fetchList,
    fetchTrash,
    createNote,
    openNote,
    setCurrent,
    saveCurrent,
    retrySave,
    flushPending,
    hasPendingSave,
    removeNote,
    restoreFromTrash,
    purgeFromTrash,
    reset,
  }
})
