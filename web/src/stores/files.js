import { defineStore } from 'pinia'
import { ref } from 'vue'
import { useUserStore } from '@/stores/user'

/**
 * 文件浏览偏好与选择集（docs/05 §5.1）：当前视图模式、排序、选择集。
 * 视图模式 / 排序持久化；选择集仅内存态。
 */
export const useFilesStore = defineStore(
  'files',
  () => {
    /** @type {import('vue').Ref<'list' | 'grid'>} */
    const viewMode = ref('')
    const sort = ref('name')
    const order = ref('asc')
    /** @type {import('vue').Ref<number[]>} */
    const selectedIds = ref([])
    const lastClickedIndex = ref(-1)

    function ensureViewMode() {
      if (viewMode.value) return
      const user = useUserStore()
      const preferred = user.profile?.default_view
      viewMode.value = preferred === 'grid' ? 'grid' : 'list'
    }

    function setViewMode(mode) {
      viewMode.value = mode === 'grid' ? 'grid' : 'list'
    }

    function setSort(nextSort, nextOrder) {
      if (nextSort) sort.value = nextSort
      if (nextOrder) order.value = nextOrder
    }

    function toggleOrder() {
      order.value = order.value === 'asc' ? 'desc' : 'asc'
    }

    function clearSelection() {
      selectedIds.value = []
      lastClickedIndex.value = -1
    }

    function selectOnly(id) {
      selectedIds.value = [id]
    }

    function isSelected(id) {
      return selectedIds.value.includes(id)
    }

    /**
     * 点击选择：普通点击单选；Ctrl/Cmd 切换；Shift 按展示顺序范围选择。
     * @param {number} id
     * @param {number} index
     * @param {{ shiftKey?: boolean, ctrlKey?: boolean, metaKey?: boolean }} e
     * @param {number[]} orderedIds
     */
    function handleSelect(id, index, e = {}, orderedIds = []) {
      const multi = e.ctrlKey || e.metaKey
      if (e.shiftKey && lastClickedIndex.value >= 0 && orderedIds.length) {
        const start = Math.min(lastClickedIndex.value, index)
        const end = Math.max(lastClickedIndex.value, index)
        const range = orderedIds.slice(start, end + 1)
        const merged = new Set(multi ? selectedIds.value : [])
        range.forEach((item) => merged.add(item))
        selectedIds.value = Array.from(merged)
        return
      }
      if (multi) {
        if (selectedIds.value.includes(id)) {
          selectedIds.value = selectedIds.value.filter((item) => item !== id)
        } else {
          selectedIds.value = [...selectedIds.value, id]
        }
        lastClickedIndex.value = index
        return
      }
      selectedIds.value = [id]
      lastClickedIndex.value = index
    }

    function pruneSelection(existingIds) {
      const set = new Set(existingIds)
      selectedIds.value = selectedIds.value.filter((id) => set.has(id))
    }

    return {
      viewMode,
      sort,
      order,
      selectedIds,
      lastClickedIndex,
      ensureViewMode,
      setViewMode,
      setSort,
      toggleOrder,
      clearSelection,
      selectOnly,
      isSelected,
      handleSelect,
      pruneSelection,
    }
  },
  {
    persist: {
      key: 'panlite-files',
      pick: ['viewMode', 'sort', 'order'],
    },
  },
)
