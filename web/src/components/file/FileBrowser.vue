<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { onClickOutside } from '@vueuse/core'
import {
  copyFiles,
  createFolder,
  deleteFiles,
  downloadFile,
  downloadZip,
  listFiles,
  listTrash,
  moveFiles,
  purgeTrash,
  recentFiles,
  restoreTrash,
  searchFiles,
  starredFiles,
  updateFile,
} from '@/api/files'
import BreadcrumbsBar from '@/components/file/BreadcrumbsBar.vue'
import ContextMenu from '@/components/common/ContextMenu.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import DetailsPanel from '@/components/file/DetailsPanel.vue'
import FileGrid from '@/components/file/FileGrid.vue'
import FileTable from '@/components/file/FileTable.vue'
import Icon from '@/components/common/Icon.vue'
import MoveCopyDialog from '@/components/file/MoveCopyDialog.vue'
import OfflineDownloadDialog from '@/components/file/OfflineDownloadDialog.vue'
import AppPagination from '@/components/common/AppPagination.vue'
import PreviewModal from '@/components/preview/PreviewModal.vue'
import ShareDialog from '@/components/share/ShareDialog.vue'
import UnlockPrivacyDialog from '@/components/privacy/UnlockPrivacyDialog.vue'
import PrivacySetDialog from '@/components/privacy/PrivacySetDialog.vue'
import { useFilesStore } from '@/stores/files'
import { useFolderTreeStore } from '@/stores/folderTree'
import { usePrivacyStore } from '@/stores/privacy'
import { useToastStore } from '@/stores/toast'
import { useUploadStore } from '@/stores/upload'
import { useTransfersStore } from '@/stores/transfers'
import { useUserStore } from '@/stores/user'
import { canPreview, isPreviewImage } from '@/utils/fileType'

/**
 * 文件浏览器核心组件（docs/05 §5）：目录 / 最近使用 / 收藏 / 标签筛选 / 搜索结果 / 回收站共用。
 * 负责：数据加载、面包屑、工具栏、列表与网格视图、分页、多选、右键菜单、快捷键、
 * 拖拽（拖入上传 / 拖到文件夹移动 / 拖出下载）、新建 / 重命名 / 移动 / 复制 / 删除 / 恢复 /
 * 批量打包下载、详情侧栏与预览浮层、外部拖入上传。
 */
const props = defineProps({
  mode: { type: String, default: 'dir' }, // dir | recent | starred | tag | search | trash
  parentId: { type: Number, default: 0 },
  tagId: { type: Number, default: 0 },
  keyword: { type: String, default: '' },
  title: { type: String, default: '' },
  subtitle: { type: String, default: '' },
})

const router = useRouter()
const user = useUserStore()
const filesStore = useFilesStore()
const folderTree = useFolderTreeStore()
const privacy = usePrivacyStore()
const toast = useToastStore()
const upload = useUploadStore()
const transfers = useTransfersStore()

filesStore.ensureViewMode()

const loading = ref(false)
const error = ref('')
const items = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(50)
const totalPages = ref(1)
const breadcrumbs = ref([])
const filterKeyword = ref(props.mode === 'search' ? props.keyword : '')

const writable = computed(() => props.mode !== 'trash' && user.hasPermission('file:write'))
const isDirMode = computed(() => props.mode === 'dir')
const isTrash = computed(() => props.mode === 'trash')
const showFilter = computed(() => ['dir', 'tag', 'search'].includes(props.mode))
const showSort = computed(() => ['dir', 'starred', 'tag', 'search'].includes(props.mode))
const showViewToggle = computed(() => !isTrash.value)

const selectedIds = computed(() => filesStore.selectedIds)
const orderedIds = computed(() => items.value.map((item) => item.id))
const selectedItems = computed(() =>
  items.value.filter((item) => selectedIds.value.includes(item.id)),
)
const singleSelected = computed(() =>
  selectedItems.value.length === 1 ? selectedItems.value[0] : null,
)

// 详情侧栏
const detailsOpen = ref(false)
const detailFile = computed(() =>
  detailsOpen.value && singleSelected.value ? singleSelected.value : null,
)

// 预览浮层
const previewOpen = ref(false)
const previewFile = ref(null)
const previewImages = computed(() =>
  props.mode === 'trash'
    ? []
    : items.value.filter((item) => item.kind === 'file' && isPreviewImage(item)),
)

// 弹窗状态
const moveDialog = ref({ open: false, mode: 'move', loading: false, disabledId: 0 })
const confirmState = ref({
  open: false,
  title: '',
  message: '',
  confirmText: '确认',
  danger: false,
  loading: false,
  action: null,
})
const inputDialog = ref({ open: false, mode: 'folder', target: null, value: '', loading: false })
const offlineDialogOpen = ref(false)
const dialogInput = ref(null)
watch(
  () => inputDialog.value.open,
  (open) => {
    if (open) {
      setTimeout(() => dialogInput.value?.focus(), 30)
    }
  },
)

// 右键菜单
const ctx = ref({ open: false, x: 0, y: 0, file: null })

// 分享对话框
const shareDialog = ref({ open: false, file: null })
function openShare(file) {
  if (!file) return
  shareDialog.value = { open: true, file }
}

// 隐私空间对话框
const unlockDialog = ref({ open: false, folderId: 0, folderName: '', thenOpen: false })
const privacySetDialog = ref({ open: false, folder: null })
const lockedFolderId = ref(0)
const lockedFolderName = ref('')
// 当前目录所属的已解锁隐私空间根 id（后端 privacy_root_id），用于「手动上锁」
const privacyRootId = ref(0)
const lockingPrivacy = ref(false)

function askUnlock(file, thenOpen = false) {
  if (!file) return
  unlockDialog.value = {
    open: true,
    folderId: file.id ?? file.file_id ?? 0,
    folderName: file.name || '',
    thenOpen,
  }
}

function onPrivacyUnlocked() {
  const { folderId, thenOpen } = unlockDialog.value
  folderTree.invalidate()
  if (thenOpen && folderId) {
    goFolder(folderId)
  } else {
    load(false)
  }
}

function openPrivacySet(file) {
  if (!file || file.kind !== 'dir') return
  privacySetDialog.value = { open: true, folder: file }
}

// 拖拽上传
const dragExternal = ref(false)
let dragDepth = 0
const fileInput = ref(null)
const folderInput = ref(null)

// 上传下拉菜单：一个「上传」按钮，展开后选择上传文件 / 上传文件夹
const uploadMenuOpen = ref(false)
const uploadMenuRef = ref(null)
onClickOutside(uploadMenuRef, () => {
  uploadMenuOpen.value = false
})

function toggleUploadMenu() {
  uploadMenuOpen.value = !uploadMenuOpen.value
}

function pickUploadFiles() {
  uploadMenuOpen.value = false
  fileInput.value?.click()
}

function pickUploadFolder() {
  uploadMenuOpen.value = false
  folderInput.value?.click()
}

// 剪贴板（组件内复制 / 剪切后 Ctrl+V 粘贴到当前目录）
const clipboard = ref({ op: '', ids: [] })
const zipBusy = ref(false)

async function load(preserveSelection = false) {
  loading.value = true
  error.value = ''
  lockedFolderId.value = 0
  lockedFolderName.value = ''
  privacyRootId.value = 0
  const params = {
    kind: undefined,
    page: page.value,
    page_size: pageSize.value,
  }
  try {
    let res
    if (props.mode === 'dir') {
      res = await listFiles({
        ...params,
        parent_id: props.parentId || undefined,
        keyword: filterKeyword.value.trim() || undefined,
        sort: filesStore.sort,
        order: filesStore.order,
      })
    } else if (props.mode === 'tag') {
      res = await listFiles({
        ...params,
        tag_id: props.tagId,
        keyword: filterKeyword.value.trim() || undefined,
        sort: filesStore.sort,
        order: filesStore.order,
      })
    } else if (props.mode === 'recent') {
      res = await recentFiles(params)
    } else if (props.mode === 'starred') {
      res = await starredFiles({ ...params, sort: filesStore.sort, order: filesStore.order })
    } else if (props.mode === 'search') {
      res = await searchFiles({
        ...params,
        keyword: filterKeyword.value.trim() || props.keyword.trim(),
        sort: filesStore.sort,
        order: filesStore.order,
      })
    } else if (props.mode === 'trash') {
      res = await listTrash(params)
    } else {
      res = { items: [], total: 0, page: 1, page_size: 50 }
    }
    items.value = res.items || []
    total.value = Number(res.total || 0)
    page.value = Number(res.page || page.value) || 1
    pageSize.value = Number(res.page_size || pageSize.value) || 50
    totalPages.value = Math.max(1, Math.ceil(total.value / pageSize.value))
    breadcrumbs.value = res.breadcrumbs || []
    if (props.mode === 'dir') {
      privacyRootId.value = Number(res.privacy_root_id) || 0
      // 侧栏文件夹树：展开当前目录的祖先链并高亮当前位置（首次进入时按需懒加载）
      folderTree.revealPath(props.parentId, breadcrumbs.value)
    }
    if (page.value > totalPages.value && page.value > 1) {
      page.value = totalPages.value
      loading.value = false
      return load(preserveSelection)
    }
    if (preserveSelection) {
      filesStore.pruneSelection(items.value.map((item) => item.id))
    } else {
      filesStore.clearSelection()
    }
  } catch (err) {
    if (err?.code === 70001 || err?.code === 70004) {
      // 当前目录位于未解锁（或解锁令牌已失效）的隐私子树内
      lockedFolderId.value = Number(props.parentId) || 0
      // 从侧栏文件夹树等入口进入锁定隐私空间时，优先取树中缓存的文件夹名称（避免提示里显示编号）
      lockedFolderName.value = folderTree.findNodeName(lockedFolderId.value)
      // 直接进入（刷新页面 / 地址栏 / 侧栏跳转）锁定隐私目录时，直接弹出解锁对话框，减少操作步骤
      if (lockedFolderId.value && !unlockDialog.value.open) {
        askUnlock({ id: lockedFolderId.value, name: lockedFolderName.value }, false)
      }
    }
    error.value = err?.message || '加载失败，请稍后重试'
    items.value = []
    total.value = 0
  } finally {
    loading.value = false
  }
}

function goFolder(id) {
  filesStore.clearSelection()
  detailsOpen.value = false
  const target = Number(id) || 0
  router.push({ path: '/files', query: target ? { parent_id: String(target) } : {} })
}

function changePage({ page: nextPage, pageSize: nextSize }) {
  page.value = nextPage
  if (nextSize && nextSize !== pageSize.value) {
    pageSize.value = nextSize
    page.value = 1
  }
  load(false)
}

function applySort({ sort, order }) {
  filesStore.setSort(sort, order)
  load(true)
}

function applyFilter() {
  page.value = 1
  load(false)
}

function clearFilter() {
  filterKeyword.value = ''
  applyFilter()
}

function toggleOrderClick() {
  filesStore.toggleOrder()
  applySort({ sort: filesStore.sort, order: filesStore.order })
}

// ---------- 选择 / 打开 / 详情 ----------
// 行 / 卡片单击：Ctrl/Cmd、Shift 仍用于多选，普通单击直接打开
function handleSelect(id, index, e = {}) {
  if (e.ctrlKey || e.metaKey || e.shiftKey) {
    filesStore.handleSelect(id, index, e, orderedIds.value)
    detailsOpen.value = filesStore.selectedIds.length === 1
    return
  }
  openFile(items.value.find((item) => item.id === id))
}

function toggleSelect(id) {
  if (filesStore.selectedIds.includes(id)) {
    filesStore.selectedIds = filesStore.selectedIds.filter((item) => item !== id)
  } else {
    filesStore.selectedIds = [...filesStore.selectedIds, id]
  }
  detailsOpen.value = filesStore.selectedIds.length === 1
}

function toggleAll() {
  if (selectedIds.value.length === orderedIds.value.length && orderedIds.value.length > 0) {
    filesStore.clearSelection()
    return
  }
  filesStore.selectedIds = [...orderedIds.value]
  detailsOpen.value = false
}

/** 打开文件夹或文件：文件夹进入目录，文件进入预览，不支持预览的文件展示详情侧栏。 */
function openFile(file) {
  if (!file) return
  if (isTrash.value) {
    showDetails(file)
    return
  }
  if (file.kind === 'dir') {
    if (file.privacy_locked) {
      askUnlock(file, true)
      return
    }
    goFolder(file.id)
    return
  }
  if (canPreview(file)) {
    openPreview(file)
    return
  }
  showDetails(file)
}

function showDetails(file) {
  filesStore.selectOnly(file.id)
  detailsOpen.value = true
}

function openPreview(file) {
  if (!file || file.kind !== 'file') return
  previewFile.value = file
  previewOpen.value = true
}

function handlePreviewNavigate(file) {
  previewFile.value = file
  filesStore.selectOnly(file.id)
}

/** 在线编辑保存成功后同步预览对象与当前列表中的文件元数据（大小 / 哈希 / 更新时间等）。 */
function handlePreviewSaved(updated) {
  if (!updated?.id) return
  const mergeItem = (item) => (item && item.id === updated.id ? { ...item, ...updated } : item)
  previewFile.value = mergeItem(previewFile.value)
  items.value = items.value.map(mergeItem)
  if (previewImages.value?.length) previewImages.value = previewImages.value.map(mergeItem)
}

/** 压缩包在线解压完成：刷新当前目录并让侧栏文件夹树感知新目录。 */
function handlePreviewExtracted() {
  folderTree.invalidate()
  load(true)
}

async function handleDownload(file) {
  if (!file || file.kind !== 'file') return
  try {
    toast.info(`开始下载：${file.name}`)
    await downloadFile(file)
  } catch (err) {
    toast.error(err?.message || '下载失败')
  }
}

// ---------- 新建文件夹 / 重命名 ----------
function openNewFolder() {
  inputDialog.value = { open: true, mode: 'folder', target: null, value: '', loading: false }
}

function openRename(file) {
  if (!file || !writable.value) return
  inputDialog.value = { open: true, mode: 'rename', target: file, value: file.name, loading: false }
}

async function submitInputDialog() {
  const dialog = inputDialog.value
  if (dialog.loading) return
  const value = dialog.value.trim()
  if (!value) {
    toast.error(dialog.mode === 'folder' ? '请输入文件夹名称' : '请输入新名称')
    return
  }
  dialog.loading = true
  try {
    if (dialog.mode === 'folder') {
      await createFolder(props.parentId, value)
      toast.success('文件夹已创建')
    } else {
      await updateFile(dialog.target.id, { name: value })
      toast.success('已重命名')
    }
    dialog.open = false
    folderTree.invalidate()
    await load(true)
  } catch (err) {
    toast.error(err?.message || '操作失败')
  } finally {
    dialog.loading = false
  }
}

// ---------- 收藏 / 移动 / 复制 ----------
async function toggleStar(file) {
  if (!writable.value || !file) return
  const next = !file.is_starred
  try {
    await updateFile(file.id, { is_starred: next })
    const target = items.value.find((item) => item.id === file.id)
    if (target) target.is_starred = next
    if (props.mode === 'starred' && !next) {
      await load(true)
    }
    toast.success(next ? '已加入收藏' : '已取消收藏')
  } catch (err) {
    toast.error(err?.message || '操作失败')
  }
}

function openMoveDialog(mode, idsOverride = null) {
  const ids = idsOverride || selectedIds.value
  if (!ids.length || !writable.value) return
  const single = ids.length === 1 ? items.value.find((item) => item.id === ids[0]) : null
  moveDialog.value = {
    open: true,
    mode,
    loading: false,
    disabledId: single?.kind === 'dir' ? single.id : 0,
  }
}

async function confirmMoveCopy(targetId) {
  const dialog = moveDialog.value
  if (dialog.loading) return
  const ids = [...selectedIds.value]
  if (!ids.length) {
    dialog.open = false
    return
  }
  dialog.loading = true
  try {
    if (dialog.mode === 'move') {
      await moveFiles(ids, targetId)
      toast.success(`已移动 ${ids.length} 项`)
    } else {
      await copyFiles(ids, targetId)
      toast.success(`已复制 ${ids.length} 项`)
    }
    dialog.open = false
    filesStore.clearSelection()
    folderTree.invalidate()
    await load(false)
  } catch (err) {
    toast.error(err?.message || '操作失败')
  } finally {
    dialog.loading = false
  }
}

async function handleDropTarget(folder, ids) {
  if (!writable.value || !ids?.length) return
  if (ids.includes(folder.id)) return
  try {
    await moveFiles(ids, folder.id)
    toast.success(`已移动到「${folder.name}」`)
    folderTree.invalidate()
    await load(true)
  } catch (err) {
    toast.error(err?.message || '移动失败')
  }
}

// ---------- 删除 / 恢复 / 彻底删除 / 打包 ----------
function askDelete() {
  const ids = [...selectedIds.value]
  if (!ids.length) return
  if (!user.hasPermission('file:write')) return
  if (isTrash.value) {
    confirmState.value = {
      open: true,
      title: `彻底删除 ${ids.length} 项？`,
      message: '彻底删除后无法恢复，物理文件将在无其他引用时被清理。',
      confirmText: '彻底删除',
      danger: true,
      loading: false,
      action: async () => {
        await purgeTrash(ids)
        toast.success('已彻底删除')
      },
    }
  } else {
    confirmState.value = {
      open: true,
      title: `删除 ${ids.length} 项？`,
      message: '所选文件与文件夹将移入回收站，可随时恢复。',
      confirmText: '移入回收站',
      danger: true,
      loading: false,
      action: async () => {
        await deleteFiles(ids)
        toast.success('已移入回收站')
      },
    }
  }
}

function askRestore() {
  const ids = [...selectedIds.value]
  if (!ids.length || !user.hasPermission('file:write')) return
  confirmState.value = {
    open: true,
    title: `恢复 ${ids.length} 项？`,
    message: '将恢复到原位置；若原文件夹不存在则恢复到根目录，重名会自动重命名。',
    confirmText: '恢复',
    danger: false,
    loading: false,
    action: async () => {
      await restoreTrash(ids)
      toast.success('已恢复')
    },
  }
}

function askEmptyTrash() {
  if (!user.hasPermission('file:write')) return
  confirmState.value = {
    open: true,
    title: '清空回收站？',
    message: '回收站中的全部文件与文件夹将被彻底删除，无法恢复。',
    confirmText: '清空回收站',
    danger: true,
    loading: false,
    action: async () => {
      await purgeTrash([])
      toast.success('回收站已清空')
    },
  }
}

async function confirmAction() {
  const state = confirmState.value
  if (state.loading || !state.action) return
  state.loading = true
  try {
    await state.action()
    state.open = false
    filesStore.clearSelection()
    detailsOpen.value = false
    folderTree.invalidate()
    await load(false)
  } catch (err) {
    toast.error(err?.message || '操作失败')
  } finally {
    state.loading = false
  }
}

async function zipSelected() {
  const ids = [...selectedIds.value]
  if (!ids.length || zipBusy.value) return
  if (isTrash.value) return
  zipBusy.value = true
  try {
    await downloadZip(ids, {
      onProgress: (msg) => toast.info(msg),
    })
    toast.success('打包下载已开始')
  } catch (err) {
    toast.error(err?.message || '打包下载失败')
  } finally {
    zipBusy.value = false
  }
}

// ---------- 右键菜单 ----------
function openContext(file, e) {
  if (!e) e = {}
  const event = e
  const x = typeof event.clientX === 'number' && event.clientX > 0 ? event.clientX : 240
  const y = typeof event.clientY === 'number' && event.clientY > 0 ? event.clientY : 160
  if (file && !selectedIds.value.includes(file.id)) {
    filesStore.selectOnly(file.id)
  }
  ctx.value = { open: true, x, y, file }
}

const contextItems = computed(() => {
  const file = ctx.value.file
  if (!file) return []
  const multi = selectedIds.value.length > 1
  // 已锁定的隐私空间根：仅提供解锁与详情
  if (file.privacy_locked) {
    return [
      { key: 'unlock-privacy', label: '解锁隐私空间', icon: 'unlock' },
      { key: 'details', label: '详情', icon: 'info' },
    ]
  }
  if (isTrash.value) {
    const canWrite = user.hasPermission('file:write')
    return [
      { key: 'restore', label: '恢复', icon: 'restore', disabled: !canWrite },
      { key: 'details', label: '查看详情', icon: 'info' },
      { divider: true },
      { key: 'purge', label: '彻底删除', icon: 'trash', danger: true, disabled: !canWrite },
    ]
  }
  const list = []
  if (!multi) {
    if (file.kind === 'dir') {
      list.push({ key: 'open', label: '打开', icon: 'folder' })
    } else if (canPreview(file)) {
      list.push({ key: 'preview', label: '预览', icon: 'eye' })
      list.push({ key: 'download', label: '下载', icon: 'download' })
    } else {
      list.push({ key: 'download', label: '下载', icon: 'download' })
    }
  }
  if (!multi && file.kind === 'dir' && !file.is_privacy && writable.value) {
    list.push({ key: 'set-privacy', label: '设为隐私空间', icon: 'lock' })
  }
  if (!multi && file.is_privacy) {
    list.push({ key: 'open-privacy', label: '隐私空间管理', icon: 'lock' })
  }
  list.push({ key: 'zip', label: multi ? '打包下载所选' : '打包下载', icon: 'download' })
  if (!multi && user.hasPermission('share:create') && !file.is_privacy) {
    list.push({ key: 'share', label: '分享', icon: 'share' })
  }
  list.push({ divider: true })
  if (writable.value) {
    list.push({ key: 'move', label: '移动到…', icon: 'move' })
    list.push({ key: 'copy', label: '复制到…', icon: 'copy' })
    if (!multi) list.push({ key: 'rename', label: '重命名', icon: 'edit' })
    list.push({
      key: 'star',
      label: file.is_starred ? '取消收藏' : '收藏',
      icon: 'star',
    })
  }
  list.push({ key: 'details', label: multi ? '查看首项详情' : '详情 / 标签 / 备注', icon: 'info' })
  list.push({ divider: true })
  list.push({
    key: 'delete',
    label: '删除',
    icon: 'trash',
    danger: true,
    disabled: !writable.value,
  })
  return list
})

function handleContextSelect(key) {
  const file = ctx.value.file
  switch (key) {
    case 'open':
      if (file) openFile(file)
      break
    case 'preview':
      if (file) openPreview(file)
      break
    case 'download':
      if (file) handleDownload(file)
      break
    case 'zip':
      zipSelected()
      break
    case 'share':
      if (file) openShare(file)
      break
    case 'unlock-privacy':
      if (file) askUnlock(file, file.kind === 'dir')
      break
    case 'set-privacy':
      if (file) openPrivacySet(file)
      break
    case 'open-privacy':
      router.push('/privacy')
      break
    case 'move':
      openMoveDialog('move')
      break
    case 'copy':
      openMoveDialog('copy')
      break
    case 'rename':
      if (file) openRename(file)
      break
    case 'star':
      if (file) toggleStar(file)
      break
    case 'details':
      detailsOpen.value = true
      break
    case 'restore':
      askRestore()
      break
    case 'purge':
      askDelete()
      break
    case 'delete':
      askDelete()
      break
    default:
  }
}

// ---------- 键盘快捷键 ----------
function isEditableTarget(target) {
  if (!target) return false
  const tag = target.tagName
  return (
    tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || target.isContentEditable === true
  )
}

function onKeydown(e) {
  if (
    previewOpen.value ||
    moveDialog.value.open ||
    confirmState.value.open ||
    inputDialog.value.open
  ) {
    return
  }
  if (isEditableTarget(e.target)) return

  if (e.key === 'Escape' && uploadMenuOpen.value) {
    uploadMenuOpen.value = false
    return
  }

  const mod = e.ctrlKey || e.metaKey
  if (mod && e.key.toLowerCase() === 'a') {
    e.preventDefault()
    toggleAll()
    return
  }
  if (mod && e.key.toLowerCase() === 'c') {
    if (selectedIds.value.length && !isTrash.value) {
      clipboard.value = { op: 'copy', ids: [...selectedIds.value] }
      toast.info(`已复制 ${selectedIds.value.length} 项到剪贴板`)
    }
    return
  }
  if (mod && e.key.toLowerCase() === 'x') {
    if (selectedIds.value.length && writable.value) {
      clipboard.value = { op: 'cut', ids: [...selectedIds.value] }
      toast.info(`已剪切 ${selectedIds.value.length} 项到剪贴板`)
    }
    return
  }
  if (mod && e.key.toLowerCase() === 'v') {
    if (clipboard.value.ids.length && props.mode === 'dir' && writable.value) {
      e.preventDefault()
      const ids = clipboard.value.ids
      const op = clipboard.value.op
      ;(async () => {
        try {
          if (op === 'cut') {
            await moveFiles(ids, props.parentId)
            clipboard.value = { op: '', ids: [] }
            toast.success(`已移动到当前文件夹（${ids.length} 项）`)
          } else {
            await copyFiles(ids, props.parentId)
            toast.success(`已复制到当前文件夹（${ids.length} 项）`)
          }
          await load(true)
          folderTree.invalidate()
        } catch (err) {
          toast.error(err?.message || '粘贴失败')
        }
      })()
    }
    return
  }
  if (e.key === 'Delete' || e.key === 'Backspace') {
    if (selectedIds.value.length) {
      e.preventDefault()
      askDelete()
    }
    return
  }
  if (e.key === 'F2') {
    if (singleSelected.value) {
      e.preventDefault()
      openRename(singleSelected.value)
    }
    return
  }
  if (e.key === 'Escape') {
    if (ctx.value.open) {
      ctx.value.open = false
    } else if (selectedIds.value.length) {
      filesStore.clearSelection()
      detailsOpen.value = false
    }
    return
  }
  if (e.key === 'Enter' || e.key === ' ') {
    if (singleSelected.value) {
      e.preventDefault()
      openFile(singleSelected.value)
    }
    return
  }
  if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    if (!items.value.length) return
    e.preventDefault()
    const currentId = selectedIds.value.length === 1 ? selectedIds.value[0] : null
    let idx = currentId ? orderedIds.value.indexOf(currentId) : -1
    idx += e.key === 'ArrowDown' ? 1 : -1
    idx = Math.max(0, Math.min(items.value.length - 1, idx))
    filesStore.selectOnly(orderedIds.value[idx])
    filesStore.lastClickedIndex = idx
    detailsOpen.value = true
  }
}

// ---------- 外部拖入上传 ----------
function hasFiles(e) {
  return Array.from(e.dataTransfer?.types || []).includes('Files')
}

function onAreaDragEnter(e) {
  if (!isDirMode.value || !writable.value || !hasFiles(e)) return
  e.preventDefault()
  dragDepth += 1
  dragExternal.value = true
}

function onAreaDragOver(e) {
  if (!isDirMode.value || !writable.value || !hasFiles(e)) return
  e.preventDefault()
  e.dataTransfer.dropEffect = 'copy'
}

function onAreaDragLeave(e) {
  if (!hasFiles(e)) return
  dragDepth = Math.max(0, dragDepth - 1)
  if (dragDepth === 0) dragExternal.value = false
}

function onAreaDrop(e) {
  if (!hasFiles(e)) return
  e.preventDefault()
  dragDepth = 0
  dragExternal.value = false
  if (!isDirMode.value || !writable.value) return
  const files = e.dataTransfer?.files
  if (files?.length) {
    upload.enqueueFiles(files, props.parentId)
  }
}

function onFileInputChange(e) {
  const files = e.target.files
  if (files?.length) upload.enqueueFiles(files, props.parentId)
  e.target.value = ''
}

function onFolderInputChange(e) {
  const files = e.target.files
  if (files?.length) {
    upload.enqueueFolder(files, props.parentId)
  } else {
    toast.info('所选文件夹为空或没有可上传的文件')
  }
  e.target.value = ''
}

// ---------- 详情联动 ----------
function onDetailsChanged(updated) {
  if (!updated) return
  const idx = items.value.findIndex((item) => item.id === updated.id)
  const prevName = idx >= 0 ? items.value[idx].name : ''
  if (idx >= 0) {
    items.value[idx] = { ...items.value[idx], ...updated }
  }
  if (props.mode === 'starred' && updated.is_starred === false) {
    load(true)
    return
  }
  if (props.mode === 'tag' && props.tagId) {
    const stillTagged = (updated.tags || []).some((tag) => tag.id === props.tagId)
    if (!stillTagged) load(true)
  }
  if (props.mode === 'dir') {
    // 重命名文件夹后同步侧栏文件夹树
    if (prevName && prevName !== updated.name) folderTree.invalidate()
    load(true)
  }
}

function onPrivacySetDone() {
  folderTree.invalidate()
  load(false)
}

/** 手动上锁后退出隐私空间：回到该隐私空间根目录的上级目录（根目录在顶层时回「全部文件」）。 */
function leavePrivacyFolder(rootId) {
  const idx = breadcrumbs.value.findIndex((crumb) => Number(crumb.id) === Number(rootId))
  const parentId = idx > 0 ? Number(breadcrumbs.value[idx - 1].id) : 0
  goFolder(parentId)
}

async function lockCurrentPrivacy() {
  if (!privacyRootId.value || lockingPrivacy.value) return
  lockingPrivacy.value = true
  try {
    await privacy.lock(privacyRootId.value)
    toast.success('隐私空间已上锁')
  } catch (err) {
    toast.error(err?.message || '上锁失败')
  } finally {
    lockingPrivacy.value = false
  }
}

// 手动上锁（本页按钮 / 侧栏文件夹树 / 隐私空间页）后，若正在该隐私空间内浏览则立即退回上级目录
watch(
  () => privacy.lockEvents,
  () => {
    if (!privacyRootId.value || privacyRootId.value !== privacy.lastLockedId) return
    const lockedId = privacyRootId.value
    folderTree.invalidate()
    leavePrivacyFolder(lockedId)
  },
)

function onDetailsNavigate(parentId) {
  detailsOpen.value = false
  goFolder(parentId)
}

// ---------- 生命周期 ----------
watch(
  () => [props.mode, props.parentId, props.tagId],
  () => {
    page.value = 1
    filterKeyword.value = props.mode === 'search' ? props.keyword : ''
    detailsOpen.value = false
    ctx.value.open = false
    load(false)
  },
)

watch(
  () => props.keyword,
  (kw) => {
    if (props.mode !== 'search') return
    filterKeyword.value = kw
    page.value = 1
    load(false)
  },
)

watch(
  () => upload.lastCompletedAt,
  () => {
    if (['dir', 'recent', 'starred', 'tag'].includes(props.mode)) {
      load(true)
    }
  },
)

// 挂载空间后台导入完成：刷新文件列表与文件夹树（导入可能新建目录）
watch(
  () => transfers.lastCompletedAt,
  (value) => {
    if (!value) return
    if (['dir', 'recent', 'starred', 'tag'].includes(props.mode)) {
      load(true)
    }
    folderTree.invalidate()
  },
)

// 文件夹上传自动创建目录后，同步刷新侧栏文件夹树
watch(
  () => upload.foldersChangedAt,
  () => {
    folderTree.invalidate()
  },
)

// 点击空白处清除选择
function onContentClick(e) {
  if (e.target === e.currentTarget) {
    filesStore.clearSelection()
    detailsOpen.value = false
  }
}

onMounted(() => {
  window.addEventListener('keydown', onKeydown)
  load(false)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div
    class="relative flex h-full min-h-0 flex-col bg-base-100"
    @dragenter="onAreaDragEnter"
    @dragover="onAreaDragOver"
    @dragleave="onAreaDragLeave"
    @drop="onAreaDrop"
  >
    <!-- 顶部：标题 / 面包屑 + 操作 -->
    <div class="shrink-0 border-b border-base-300 bg-base-100 px-3 py-2.5 sm:px-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="min-w-0 flex-1">
          <template v-if="isDirMode">
            <BreadcrumbsBar :breadcrumbs="breadcrumbs" @navigate="goFolder" />
          </template>
          <template v-else>
            <h1 class="truncate text-lg font-semibold">{{ title }}</h1>
            <p v-if="subtitle" class="mt-0.5 truncate text-xs text-base-content/50">
              {{ subtitle }}
            </p>
          </template>
        </div>
        <div class="flex flex-wrap items-center gap-1.5">
          <!-- 已解锁隐私空间：随时手动上锁并退出该目录 -->
          <button
            v-if="privacyRootId"
            class="btn btn-warning btn-outline btn-sm gap-1"
            type="button"
            title="手动上锁当前隐私空间"
            :disabled="lockingPrivacy"
            @click="lockCurrentPrivacy"
          >
            <span v-if="lockingPrivacy" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="lock" :size="15" />
            上锁
          </button>
          <template v-if="isDirMode && writable">
            <div
              ref="uploadMenuRef"
              class="dropdown dropdown-end"
              :class="{ 'dropdown-open': uploadMenuOpen }"
            >
              <button
                class="btn btn-primary btn-sm gap-1"
                type="button"
                aria-haspopup="menu"
                :aria-expanded="uploadMenuOpen"
                title="上传文件 / 上传文件夹"
                @click="toggleUploadMenu"
              >
                <Icon name="upload" :size="16" />
                上传
                <Icon name="chevron-down" :size="13" class="opacity-70" />
              </button>
              <ul
                class="dropdown-content menu z-30 mt-1 w-44 max-w-[calc(100vw-1rem)] origin-top-right rounded-box border border-base-300 bg-base-100 p-1.5 text-base-content shadow-lg"
                role="menu"
                aria-label="上传方式"
              >
                <li>
                  <button type="button" role="menuitem" @click="pickUploadFiles">
                    <Icon name="upload" :size="15" />
                    上传文件
                  </button>
                </li>
                <li>
                  <button type="button" role="menuitem" @click="pickUploadFolder">
                    <Icon name="folder-up" :size="15" />
                    上传文件夹
                  </button>
                </li>
              </ul>
            </div>
            <button class="btn btn-ghost btn-sm gap-1" type="button" @click="openNewFolder">
              <Icon name="folder-plus" :size="16" />
              <span class="hidden sm:inline">新建文件夹</span>
            </button>
            <button
              v-if="user.offlineEnabled && user.hasPermission('offline:use')"
              class="btn btn-primary btn-outline btn-sm gap-1"
              type="button"
              title="离线下载（磁力链接 / HTTP 链接 / 种子文件）"
              @click="offlineDialogOpen = true"
            >
              <Icon name="cloud-download" :size="16" />
              <span class="hidden sm:inline">离线下载</span>
            </button>
            <input
              ref="fileInput"
              type="file"
              multiple
              class="hidden"
              aria-hidden="true"
              @change="onFileInputChange"
            />
            <input
              ref="folderInput"
              type="file"
              webkitdirectory
              directory
              multiple
              class="hidden"
              aria-hidden="true"
              @change="onFolderInputChange"
            />
          </template>
          <button
            v-if="isTrash && user.hasPermission('file:write') && total > 0"
            class="btn btn-error btn-outline btn-sm gap-1"
            type="button"
            @click="askEmptyTrash"
          >
            <Icon name="trash" :size="16" />
            清空回收站
          </button>
        </div>
      </div>

      <!-- 工具条：筛选 / 排序 / 视图切换 -->
      <div class="mt-2 flex flex-wrap items-center gap-2">
        <label
          v-if="showFilter"
          class="input input-bordered input-sm flex min-w-40 flex-1 items-center gap-1.5 sm:max-w-xs"
        >
          <Icon name="search" :size="15" class="text-base-content/50" />
          <input
            v-model="filterKeyword"
            type="search"
            class="grow"
            :placeholder="mode === 'search' ? '在当前搜索结果中筛选' : '按名称 / 备注筛选（回车）'"
            aria-label="筛选文件"
            @keyup.enter="applyFilter"
          />
          <button
            v-if="filterKeyword"
            type="button"
            class="btn btn-ghost btn-xs btn-square"
            aria-label="清除筛选"
            @click="clearFilter"
          >
            <Icon name="x-mark" :size="13" />
          </button>
        </label>

        <div class="ml-auto flex items-center gap-1.5">
          <template v-if="showSort">
            <select
              class="select select-bordered select-sm"
              :value="filesStore.sort"
              aria-label="排序方式"
              @change="applySort({ sort: $event.target.value, order: filesStore.order })"
            >
              <option value="name">按名称</option>
              <option value="updated_at">按修改时间</option>
              <option value="size">按大小</option>
              <option value="created_at">按创建时间</option>
            </select>
            <button
              type="button"
              class="btn btn-ghost btn-sm btn-square"
              :title="
                filesStore.order === 'asc' ? '升序（点击切换为降序）' : '降序（点击切换为升序）'
              "
              :aria-label="filesStore.order === 'asc' ? '当前升序' : '当前降序'"
              @click="toggleOrderClick"
            >
              <Icon :name="filesStore.order === 'asc' ? 'arrow-up' : 'arrow-down'" :size="15" />
            </button>
          </template>
          <div v-if="showViewToggle" class="join">
            <button
              type="button"
              class="btn join-item btn-sm btn-square"
              :class="filesStore.viewMode === 'list' ? 'btn-active' : 'btn-ghost'"
              title="列表视图"
              aria-label="列表视图"
              @click="filesStore.setViewMode('list')"
            >
              <Icon name="list" :size="16" />
            </button>
            <button
              type="button"
              class="btn join-item btn-sm btn-square"
              :class="filesStore.viewMode === 'grid' ? 'btn-active' : 'btn-ghost'"
              title="网格视图"
              aria-label="网格视图"
              @click="filesStore.setViewMode('grid')"
            >
              <Icon name="grid" :size="16" />
            </button>
          </div>
        </div>
      </div>

      <!-- 批量选择工具条 -->
      <div
        v-if="selectedIds.length > 0"
        class="mt-2 flex flex-wrap items-center gap-1.5 rounded-box border border-primary/30 bg-primary/5 px-2 py-1.5 text-sm"
      >
        <span class="mr-1 text-xs font-medium text-primary">已选 {{ selectedIds.length }} 项</span>
        <button class="btn btn-ghost btn-xs" type="button" @click="toggleAll">
          {{ selectedIds.length === items.length ? '取消全选' : '全选' }}
        </button>
        <template v-if="isTrash">
          <button
            class="btn btn-outline btn-xs gap-1"
            type="button"
            :disabled="!user.hasPermission('file:write')"
            @click="askRestore"
          >
            <Icon name="restore" :size="13" />
            恢复
          </button>
          <button
            class="btn btn-error btn-outline btn-xs gap-1"
            type="button"
            :disabled="!user.hasPermission('file:write')"
            @click="askDelete"
          >
            <Icon name="trash" :size="13" />
            彻底删除
          </button>
        </template>
        <template v-else>
          <button
            class="btn btn-outline btn-xs gap-1"
            type="button"
            :disabled="zipBusy"
            @click="zipSelected"
          >
            <span v-if="zipBusy" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="download" :size="13" />
            打包下载
          </button>
          <template v-if="writable">
            <button
              class="btn btn-outline btn-xs gap-1"
              type="button"
              @click="openMoveDialog('move')"
            >
              <Icon name="move" :size="13" />
              移动到
            </button>
            <button
              class="btn btn-outline btn-xs gap-1"
              type="button"
              @click="openMoveDialog('copy')"
            >
              <Icon name="copy" :size="13" />
              复制到
            </button>
            <button class="btn btn-error btn-outline btn-xs gap-1" type="button" @click="askDelete">
              <Icon name="trash" :size="13" />
              删除
            </button>
          </template>
        </template>
      </div>
    </div>

    <!-- 错误提示 -->
    <div
      v-if="error"
      class="mx-3 mt-3 flex items-center justify-between gap-2 rounded-box border border-error/40 bg-error/10 px-3 py-2 text-sm"
    >
      <span class="flex items-center gap-1.5 text-error">
        <Icon name="exclamation" :size="16" />
        {{ error }}
      </span>
      <div class="flex gap-1">
        <button
          v-if="lockedFolderId"
          class="btn btn-warning btn-xs gap-1"
          type="button"
          @click="askUnlock({ id: lockedFolderId, name: lockedFolderName }, false)"
        >
          <Icon name="unlock" :size="13" />
          解锁隐私空间
        </button>
        <button class="btn btn-ghost btn-xs" type="button" @click="load(false)">重试</button>
      </div>
    </div>

    <!-- 内容区：列表 / 网格 + 详情侧栏 -->
    <div class="flex min-h-0 flex-1">
      <div class="flex min-w-0 flex-1 flex-col" @click="onContentClick">
        <FileTable
          v-if="filesStore.viewMode === 'list' || isTrash"
          :items="items"
          :selected-ids="selectedIds"
          :loading="loading"
          :mode="mode"
          :sort="filesStore.sort"
          :order="filesStore.order"
          @open="openFile"
          @select="handleSelect"
          @toggle="toggleSelect"
          @context="openContext"
          @toggle-star="toggleStar"
          @drop-target="handleDropTarget"
          @navigate="goFolder"
          @sort-change="applySort"
          @download="handleDownload"
        />
        <FileGrid
          v-else
          :items="items"
          :selected-ids="selectedIds"
          :loading="loading"
          :mode="mode"
          @open="openFile"
          @select="handleSelect"
          @toggle="toggleSelect"
          @context="openContext"
          @toggle-star="toggleStar"
          @drop-target="handleDropTarget"
          @navigate="goFolder"
          @download="handleDownload"
        />
        <AppPagination
          class="border-t border-base-300 px-3 py-2"
          :page="page"
          :page-size="pageSize"
          :total="total"
          :total-pages="totalPages"
          :disabled="loading"
          :page-size-options="[20, 50, 100]"
          @change="changePage"
        />
      </div>
      <DetailsPanel
        :file="detailFile"
        :writable="writable && user.hasPermission('file:write')"
        @close="detailsOpen = false"
        @changed="onDetailsChanged"
        @download="handleDownload"
        @open-preview="openPreview"
        @navigate="onDetailsNavigate"
        @share="openShare"
        @set-privacy="openPrivacySet"
        @unlock-privacy="askUnlock($event, true)"
      />
    </div>

    <!-- 拖拽上传高亮遮罩 -->
    <div
      v-if="dragExternal"
      class="pointer-events-none absolute inset-0 z-20 flex items-center justify-center rounded-box border-2 border-dashed border-primary bg-primary/10"
    >
      <div class="flex flex-col items-center gap-2 rounded-box bg-base-100/90 px-6 py-4 shadow-lg">
        <Icon name="upload" :size="30" class="text-primary" />
        <p class="text-sm font-medium">释放鼠标上传到当前文件夹</p>
        <p class="text-xs text-base-content/50">支持多文件、秒传与断点续传</p>
      </div>
    </div>

    <ContextMenu
      :open="ctx.open"
      :x="ctx.x"
      :y="ctx.y"
      :items="contextItems"
      @select="handleContextSelect"
      @close="ctx.open = false"
    />

    <MoveCopyDialog
      :open="moveDialog.open"
      :mode="moveDialog.mode"
      :loading="moveDialog.loading"
      :disabled-id="moveDialog.disabledId"
      @confirm="confirmMoveCopy"
      @cancel="moveDialog.open = false"
    />

    <OfflineDownloadDialog
      :open="offlineDialogOpen"
      :parent-id="props.parentId || 0"
      @close="offlineDialogOpen = false"
    />

    <ShareDialog
      :open="shareDialog.open"
      :file="shareDialog.file"
      @close="shareDialog.open = false"
    />

    <UnlockPrivacyDialog
      :open="unlockDialog.open"
      :folder-id="unlockDialog.folderId"
      :folder-name="unlockDialog.folderName"
      @close="unlockDialog.open = false"
      @unlocked="onPrivacyUnlocked"
    />

    <PrivacySetDialog
      :open="privacySetDialog.open"
      :folder="privacySetDialog.folder"
      @close="privacySetDialog.open = false"
      @done="onPrivacySetDone"
    />

    <ConfirmDialog
      :open="confirmState.open"
      :title="confirmState.title"
      :message="confirmState.message"
      :confirm-text="confirmState.confirmText"
      :danger="confirmState.danger"
      :loading="confirmState.loading"
      @confirm="confirmAction"
      @cancel="confirmState.open = false"
    />

    <!-- 新建文件夹 / 重命名 -->
    <div
      v-if="inputDialog.open"
      class="modal modal-open"
      role="dialog"
      aria-modal="true"
      :aria-label="inputDialog.mode === 'folder' ? '新建文件夹' : '重命名'"
    >
      <div class="modal-box max-w-md">
        <h3 class="text-lg font-semibold">
          {{ inputDialog.mode === 'folder' ? '新建文件夹' : '重命名' }}
        </h3>
        <input
          ref="dialogInput"
          v-model="inputDialog.value"
          class="input input-bordered mt-3 w-full"
          maxlength="100"
          :placeholder="inputDialog.mode === 'folder' ? '文件夹名称' : '新名称'"
          @keyup.enter="submitInputDialog"
        />
        <div class="modal-action">
          <button
            class="btn btn-ghost btn-sm"
            type="button"
            :disabled="inputDialog.loading"
            @click="inputDialog.open = false"
          >
            取消
          </button>
          <button
            class="btn btn-primary btn-sm"
            type="button"
            :disabled="inputDialog.loading"
            @click="submitInputDialog"
          >
            <span v-if="inputDialog.loading" class="loading loading-spinner loading-xs"></span>
            确定
          </button>
        </div>
      </div>
      <div class="modal-backdrop" @click="!inputDialog.loading && (inputDialog.open = false)"></div>
    </div>

    <PreviewModal
      :open="previewOpen"
      :file="previewFile"
      :images="previewImages"
      :allow-edit="writable"
      @close="previewOpen = false"
      @navigate="handlePreviewNavigate"
      @download="handleDownload"
      @saved="handlePreviewSaved"
      @extracted="handlePreviewExtracted"
    />
  </div>
</template>
