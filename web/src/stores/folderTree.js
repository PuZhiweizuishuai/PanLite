import { defineStore } from 'pinia'
import { ref } from 'vue'
import { listTree } from '@/api/files'

/**
 * 文件应用侧栏「文件夹树」状态（类似 Windows 资源管理器）：
 * - 懒加载：仅展开节点时请求 GET /files/tree?parent_id=，根目录（id=0）在挂载时加载一级文件夹；
 * - 默认不展开：除根节点外所有文件夹初始均折叠，仅在用户点击展开或导航进入子目录时按需展开祖先链；
 * - 仅运行期状态，不持久化（刷新页面回到默认折叠态）。
 */
export const useFolderTreeStore = defineStore('folderTree', () => {
  /** @type {import('vue').Ref<Record<number, Array<object>>>} 父目录 id → 子文件夹列表 */
  const childrenByParent = ref({})
  /** 已成功加载过子列表的目录 id 集合 */
  const loadedIds = ref(new Set())
  /** 已展开的目录 id 集合（根节点 0 默认展开，展示一级文件夹） */
  const expandedIds = ref(new Set([0]))
  /** 正在加载子列表的目录 id 集合 */
  const loadingIds = ref(new Set())
  /** 加载失败的目录 id → 错误信息 */
  const errors = ref({})

  // 每个目录的请求序号，用于丢弃过期响应（reset 或重复刷新时）
  const seqMap = new Map()

  function normalizeId(id) {
    return Number(id) || 0
  }

  function childrenOf(parentId) {
    return childrenByParent.value[normalizeId(parentId)] || []
  }

  function isLoaded(parentId) {
    return loadedIds.value.has(normalizeId(parentId))
  }

  /** 在已加载的树节点中按 id 查找文件夹（用于展示名称，如解锁隐私空间提示）。 */
  function findNode(id) {
    const target = normalizeId(id)
    if (!target) return null
    for (const list of Object.values(childrenByParent.value)) {
      const hit = (list || []).find((item) => normalizeId(item?.id) === target)
      if (hit) return hit
    }
    return null
  }

  function findNodeName(id) {
    return String(findNode(id)?.name || '').trim()
  }

  /**
   * 加载（或强制刷新）指定目录的子文件夹。
   * 加载失败时记录 errors[id] 且不标记为已加载，便于展开重试。
   */
  async function loadChildren(parentId, { force = false } = {}) {
    const id = normalizeId(parentId)
    if (loadingIds.value.has(id)) return childrenOf(id)
    if (loadedIds.value.has(id) && !force) return childrenOf(id)

    loadingIds.value.add(id)
    if (errors.value[id]) delete errors.value[id]
    const seq = (seqMap.get(id) || 0) + 1
    seqMap.set(id, seq)
    try {
      const res = await listTree(id)
      if (seqMap.get(id) !== seq) return childrenOf(id)
      childrenByParent.value[id] = res?.items || []
      loadedIds.value.add(id)
      return childrenByParent.value[id]
    } catch (err) {
      if (seqMap.get(id) === seq) {
        errors.value[id] = err?.message || '文件夹加载失败'
      }
      return childrenOf(id)
    } finally {
      if (seqMap.get(id) === seq) loadingIds.value.delete(id)
    }
  }

  /**
   * 展开 / 折叠节点：折叠仅移除展开态（保留缓存）；展开时按需懒加载子文件夹。
   */
  async function toggle(id) {
    const pid = normalizeId(id)
    if (expandedIds.value.has(pid)) {
      expandedIds.value.delete(pid)
      return
    }
    expandedIds.value.add(pid)
    await loadChildren(pid)
  }

  /**
   * 根据当前目录面包屑展开祖先链，使当前位置在树中可见（类似资源管理器跟随当前位置）。
   * @param {number} targetId 当前目录 id（0 为根）
   * @param {Array<{id: number, name: string}>} breadcrumbs 后端返回的当前目录路径（含当前目录自身）
   */
  async function revealPath(targetId, breadcrumbs = []) {
    const target = normalizeId(targetId)
    expandedIds.value.add(0)
    if (!loadedIds.value.has(0)) await loadChildren(0)
    const ancestors = (breadcrumbs || [])
      .map((crumb) => normalizeId(crumb?.id))
      .filter((id) => id && id !== target)
    for (const id of ancestors) {
      expandedIds.value.add(id)
      if (!loadedIds.value.has(id)) await loadChildren(id)
    }
  }

  /**
   * 文件 / 文件夹增删改移后刷新已加载过的节点（保持展开态）。
   */
  function invalidate() {
    const ids = Array.from(loadedIds.value)
    if (!ids.length) return Promise.resolve()
    return Promise.all(ids.map((id) => loadChildren(id, { force: true })))
  }

  /** 手动刷新：强制重新加载根目录及所有已加载节点。 */
  function refresh() {
    const ids = Array.from(loadedIds.value)
    if (!ids.includes(0)) ids.unshift(0)
    return Promise.all(ids.map((id) => loadChildren(id, { force: true })))
  }

  /** 退出登录 / 切换账号时清空缓存并恢复默认折叠态。 */
  function reset() {
    seqMap.clear()
    childrenByParent.value = {}
    loadedIds.value = new Set()
    expandedIds.value = new Set([0])
    loadingIds.value = new Set()
    errors.value = {}
  }

  return {
    childrenByParent,
    loadedIds,
    expandedIds,
    loadingIds,
    errors,
    childrenOf,
    isLoaded,
    findNode,
    findNodeName,
    loadChildren,
    toggle,
    revealPath,
    invalidate,
    refresh,
    reset,
  }
})
