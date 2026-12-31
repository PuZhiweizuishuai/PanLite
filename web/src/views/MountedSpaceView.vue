<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { downloadMountFile, exportMountFile, importMountFile, listMountFiles, uploadMountFile } from '@/api/storage'
import FileIcon from '@/components/common/FileIcon.vue'
import Icon from '@/components/common/Icon.vue'
import AppPagination from '@/components/common/AppPagination.vue'
import PreviewModal from '@/components/preview/PreviewModal.vue'
import MountImportDialog from '@/components/storage/MountImportDialog.vue'
import MountFilePickerDialog from '@/components/storage/MountFilePickerDialog.vue'
import { useStoragesStore } from '@/stores/storages'
import { useFilesStore } from '@/stores/files'
import { useToastStore } from '@/stores/toast'
import { fileTypeLabel } from '@/utils/fileType'
import { formatBytes, formatDateTime } from '@/utils/format'

/**
 * 挂载空间浏览页（/mounts/:id?path=）：
 * 直接读取个人 S3 / OpenList / WebDAV 存储挂载路径下的既有文件，并支持：
 * - 单独上传本地电脑文件到当前目录（严格保持原始文件名与当前路径，不自动重命名 / 不覆盖同名文件）；
 * - 跨服务器互传：把远端文件「保存到我的文件」（下载到 PanLite VFS），把「全部文件」中的文件上传到当前挂载目录。
 * 与「全部文件」的 VFS 完全分离，不写入 files 表、不混入全部文件列表。
 */
const route = useRoute()
const router = useRouter()
const storages = useStoragesStore()
const filesStore = useFilesStore()
const toast = useToastStore()

/** 视图模式与「全部文件」共用同一持久化偏好（list / grid），网格视图只显示类型图标、不加载原图 / 缩略图 / 视频封面。 */
const viewMode = computed(() => (filesStore.viewMode === 'grid' ? 'grid' : 'list'))
function setViewMode(mode) {
  filesStore.setViewMode(mode)
}
function changeSortField(field) {
  if (sort.value === field) return
  sort.value = field
  order.value = 'asc'
  page.value = 1
  load()
}

const policyId = computed(() => Number(route.params.id) || 0)
const currentPath = computed(() => String(route.query.path || '').replace(/^\/+|\/+$/g, ''))

const loading = ref(false)
const error = ref('')
const policy = ref(null)
const breadcrumbs = ref([])
const entries = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(100)
const totalPages = ref(1)
const sort = ref('name')
const order = ref('asc')
const keywordDraft = ref('')
const keyword = ref('')
let requestSeq = 0

const previewOpen = ref(false)
const previewEntry = ref(null)
const downloadingPath = ref('')

// 上传（独立功能：只负责上传到当前目录，保持原文件名与路径）
const fileInput = ref(null)
const uploading = ref(false)
const uploadItems = ref([])
const uploadDir = ref('')

// 跨服务器互传：远端文件 → 我的文件（导入）/ 我的文件 → 远端挂载空间（导出）
const importDialog = ref({ open: false, entry: null })
const importing = ref(false)
const exportDialogOpen = ref(false)
const exporting = ref(false)

const driverLabel = computed(() => {
  if (policy.value?.driver === 'openlist') return 'OpenList'
  if (policy.value?.driver === 's3') return 'S3 对象存储'
  if (policy.value?.driver === 'webdav') return 'WebDAV'
  return policy.value?.driver || ''
})

const fallbackName = computed(() => {
  const hit = storages.items.find((it) => Number(it.id) === policyId.value)
  return hit?.name || '挂载空间'
})

const hasEntries = computed(() => entries.value.length > 0)

async function load() {
  if (!policyId.value) {
    error.value = '挂载空间不存在'
    return
  }
  const seq = ++requestSeq
  loading.value = true
  error.value = ''
  try {
    const res = await listMountFiles(policyId.value, {
      path: currentPath.value,
      keyword: keyword.value,
      sort: sort.value,
      order: order.value,
      page: page.value,
      page_size: pageSize.value,
    })
    if (seq !== requestSeq) return
    policy.value = res.policy || policy.value
    breadcrumbs.value = res.breadcrumbs || []
    entries.value = res.entries || []
    total.value = Number(res.total || 0)
    page.value = Number(res.page || page.value) || 1
    pageSize.value = Number(res.page_size || pageSize.value) || 100
    totalPages.value = Math.max(1, Math.ceil(total.value / pageSize.value))
    if (page.value > totalPages.value && page.value > 1) {
      page.value = totalPages.value
      loading.value = false
      return load()
    }
  } catch (err) {
    if (seq !== requestSeq) return
    error.value = err?.message || '读取挂载空间失败'
    entries.value = []
    total.value = 0
    totalPages.value = 1
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

function goTo(path) {
  const next = String(path || '').replace(/^\/+|\/+$/g, '')
  const query = next ? { path: next } : {}
  router.push({ name: 'mount', params: { id: String(policyId.value) }, query })
}

function applySearch() {
  keyword.value = keywordDraft.value.trim()
  page.value = 1
  load()
}

function clearSearch() {
  keywordDraft.value = ''
  if (keyword.value) {
    keyword.value = ''
    page.value = 1
    load()
  }
}

function toggleSort(field) {
  if (sort.value === field) {
    order.value = order.value === 'asc' ? 'desc' : 'asc'
  } else {
    sort.value = field
    order.value = 'asc'
  }
  page.value = 1
  load()
}

function changePage({ page: nextPage, pageSize: nextSize }) {
  page.value = nextPage
  if (nextSize && nextSize !== pageSize.value) {
    pageSize.value = nextSize
    page.value = 1
  }
  load()
}

function openEntry(entry) {
  if (!entry) return
  if (entry.kind === 'dir') {
    goTo(entry.path)
    return
  }
  previewEntry.value = {
    ...entry,
    extension: entry.extension || '',
    mime_type: entry.mime_type || '',
  }
  previewOpen.value = true
}

async function handleDownload(entry) {
  if (!entry || entry.kind === 'dir' || downloadingPath.value) return
  downloadingPath.value = entry.path
  try {
    await downloadMountFile(policyId.value, entry.path, entry.name)
  } catch (err) {
    toast.error(err?.message || '下载失败')
  } finally {
    downloadingPath.value = ''
  }
}

/** 预览浮层内的下载按钮统一走挂载空间代理下载。 */
function handlePreviewDownload(entry) {
  handleDownload(entry)
}

/** 在线编辑保存成功后同步预览条目大小并刷新当前目录（更新修改时间等元数据）。 */
function handlePreviewSaved(updated) {
  if (!updated?.path) return
  if (previewEntry.value && previewEntry.value.path === updated.path) {
    previewEntry.value = {
      ...previewEntry.value,
      size: Number(updated.size ?? previewEntry.value.size),
    }
  }
  const target = entries.value.find((entry) => entry.path === updated.path)
  if (target) target.size = Number(updated.size ?? target.size)
  load()
}

function triggerUpload() {
  if (!policy.value?.uploadable || uploading.value || loading.value) return
  fileInput.value?.click()
}

function onFileInputChange(e) {
  const files = Array.from(e.target?.files || [])
  if (e.target) e.target.value = ''
  if (!files.length) return
  startUpload(files)
}

async function startUpload(files) {
  if (!files.length || uploading.value || !policyId.value || !policy.value?.uploadable) return
  const targetPolicyId = policyId.value
  const targetPath = currentPath.value
  uploadDir.value = targetPath
  uploading.value = true
  uploadItems.value = files.map((file, index) => ({
    id: `${Date.now()}-${index}-${file.name}`,
    name: file.name,
    size: file.size,
    status: 'uploading',
    progress: 0,
    error: '',
  }))
  let successCount = 0
  try {
    for (let i = 0; i < files.length; i += 1) {
      try {
        await uploadMountFile(targetPolicyId, targetPath, files[i], (percent) => {
          if (uploadItems.value[i]) uploadItems.value[i].progress = percent
        })
        if (uploadItems.value[i]) {
          uploadItems.value[i].status = 'done'
          uploadItems.value[i].progress = 100
        }
        successCount += 1
      } catch (err) {
        if (uploadItems.value[i]) {
          uploadItems.value[i].status = 'error'
          uploadItems.value[i].error = err?.message || '上传失败'
        }
      }
    }
  } finally {
    uploading.value = false
    if (successCount > 0) {
      if (successCount === files.length) {
        toast.success(`已上传 ${successCount} 个文件`)
      } else {
        toast.info(`已上传 ${successCount}/${files.length} 个文件，其余上传失败`)
      }
      if (policyId.value === targetPolicyId && currentPath.value === targetPath) {
        load()
      }
    }
  }
}

function clearUploadRecords() {
  if (uploading.value) return
  uploadItems.value = []
  uploadDir.value = ''
}

/** 打开「保存到我的文件」对话框（将远端文件下载并保存到「全部文件」VFS）。 */
/** 打开「保存到我的文件」对话框（将远端文件 / 文件夹下载并保存到「全部文件」VFS）。 */
function openImportDialog(entry) {
  if (!entry || importing.value) return
  importDialog.value = { open: true, entry }
}

async function confirmImport({ parent_id, conflict }) {
  const entry = importDialog.value.entry
  if (!entry || importing.value) return
  importing.value = true
  try {
    const res = await importMountFile(policyId.value, {
      path: entry.path,
      parent_id: parent_id || 0,
      conflict,
    })
    if (entry.kind === 'dir' || res?.is_dir) {
      const imported = Number(res?.imported_count || 0)
      const skipped = Number(res?.skipped_count || 0)
      const failed = Number(res?.failed_count || 0)
      const parts = [`成功 ${imported} 个文件`]
      if (skipped) parts.push(`跳过 ${skipped} 项`)
      if (failed) parts.push(`失败 ${failed} 项`)
      const name = res?.name || entry.name
      if (imported === 0 && failed > 0) {
        const detail = res?.errors?.[0] ? `（${res.errors[0]}）` : ''
        toast.error(`保存文件夹「${name}」失败：${parts.join('，')}${detail}`)
      } else if (failed > 0) {
        const detail = res?.errors?.[0] ? `，如：${res.errors[0]}` : ''
        toast.info(`已保存文件夹「${name}」到「全部文件」：${parts.join('，')}${detail}`)
      } else {
        toast.success(`已保存文件夹「${name}」到「全部文件」：${parts.join('，')}`)
      }
    } else {
      toast.success(`已保存到「全部文件」：${res?.name || entry.name}`)
    }
    importDialog.value = { open: false, entry: null }
  } catch (err) {
    toast.error(err?.message || '保存到我的文件失败')
  } finally {
    importing.value = false
  }
}

function openExportDialog() {
  if (!policy.value?.uploadable || exporting.value) return
  exportDialogOpen.value = true
}

/** 将「全部文件」中选中的文件上传到当前挂载目录（保持原文件名，不覆盖同名文件）。 */
async function confirmExport(file) {
  if (!file || exporting.value) return
  exporting.value = true
  try {
    const res = await exportMountFile(policyId.value, {
      file_id: file.id,
      path: currentPath.value,
    })
    toast.success(`已上传到当前挂载目录：${res?.remote_path || res?.name || file.name}`)
    exportDialogOpen.value = false
    load()
  } catch (err) {
    toast.error(err?.message || '上传到挂载空间失败')
  } finally {
    exporting.value = false
  }
}

function entryLabel(entry) {
  if (entry.kind === 'dir') return '文件夹'
  return fileTypeLabel({ ...entry, kind: 'file' })
}

function entrySize(entry) {
  return entry.kind === 'dir' ? '-' : formatBytes(entry.size)
}

watch(
  () => [policyId.value, currentPath.value],
  () => {
    keywordDraft.value = ''
    keyword.value = ''
    page.value = 1
    entries.value = []
    total.value = 0
    previewOpen.value = false
    previewEntry.value = null
    load()
  },
  { immediate: true },
)

onMounted(() => {
  filesStore.ensureViewMode()
  storages.load()
})
</script>

<template>
  <div class="relative flex h-full min-h-0 flex-col bg-base-100">
    <!-- 顶部：挂载空间面包屑 + 来源信息（与「全部文件」明确区分） -->
    <div class="shrink-0 border-b border-base-300 bg-base-100 px-3 py-2.5 sm:px-4">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div class="min-w-0 flex-1">
          <div class="flex min-w-0 items-center gap-1 overflow-x-auto text-sm">
            <Icon
              :name="policy?.driver === 'openlist' || policy?.driver === 'webdav' ? 'link' : 'database'"
              :size="17"
              class="shrink-0 text-primary"
            />
            <template v-if="breadcrumbs.length">
              <template v-for="(crumb, idx) in breadcrumbs" :key="crumb.path || 'root'">
                <span v-if="idx > 0" class="shrink-0 text-base-content/30">/</span>
                <button
                  v-if="idx < breadcrumbs.length - 1"
                  type="button"
                  class="max-w-40 shrink-0 truncate rounded px-1 py-0.5 text-base-content/65 transition hover:bg-base-200 hover:text-base-content"
                  :title="`返回 ${crumb.name}`"
                  @click="goTo(crumb.path)"
                >
                  {{ crumb.name }}
                </button>
                <span
                  v-else
                  class="max-w-64 truncate px-1 py-0.5 font-semibold"
                  :title="crumb.name"
                >
                  {{ crumb.name }}
                </span>
              </template>
            </template>
            <span v-else class="truncate px-1 py-0.5 font-semibold">{{ fallbackName }}</span>
          </div>
          <p
            v-if="policy"
            class="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-base-content/50"
          >
            <span class="badge badge-outline badge-xs">{{ driverLabel }}</span>
            <span class="max-w-full truncate" :title="policy.source">{{ policy.source }}</span>
            <span class="hidden text-base-content/40 sm:inline">
              · 独立挂载空间，不显示在「全部文件」中
            </span>
          </p>
        </div>
        <div class="flex shrink-0 items-center gap-1">
          <button
            v-if="policy?.uploadable"
            class="btn btn-outline btn-primary btn-sm gap-1"
            type="button"
            title="从「全部文件」选择本服务器上的文件上传到当前目录（保持原文件名，不覆盖同名文件）"
            :disabled="uploading || exporting || loading"
            @click="openExportDialog"
          >
            <span v-if="exporting" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="folder" :size="15" />
            <span class="hidden sm:inline">{{ exporting ? '上传中…' : '从我的文件上传' }}</span>
          </button>
          <button
            v-if="policy?.uploadable"
            class="btn btn-primary btn-sm gap-1"
            type="button"
            title="上传本地电脑文件到当前目录（保持原文件名与路径，不覆盖同名文件）"
            :disabled="uploading || loading"
            @click="triggerUpload"
          >
            <span v-if="uploading" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="upload" :size="15" />
            <span>{{ uploading ? '上传中…' : '上传本地文件' }}</span>
          </button>
          <input
            ref="fileInput"
            type="file"
            multiple
            class="hidden"
            aria-hidden="true"
            @change="onFileInputChange"
          />
          <button
            class="btn btn-ghost btn-sm gap-1"
            type="button"
            title="刷新当前目录"
            :disabled="loading"
            @click="load()"
          >
            <Icon name="refresh" :size="15" :class="loading ? 'animate-spin' : ''" />
            <span class="hidden sm:inline">刷新</span>
          </button>
          <RouterLink
            to="/settings/storage"
            class="btn btn-ghost btn-sm gap-1"
            title="管理挂载空间"
          >
            <Icon name="settings" :size="15" />
            <span class="hidden sm:inline">存储配置</span>
          </RouterLink>
        </div>
      </div>

      <!-- 工具栏：目录内搜索 / 排序 -->
      <div class="mt-2.5 flex flex-wrap items-center gap-2">
        <form
          class="flex min-w-0 flex-1 items-center gap-1 sm:max-w-xs"
          @submit.prevent="applySearch"
        >
          <label class="input input-bordered input-sm flex min-w-0 flex-1 items-center gap-1.5">
            <Icon name="search" :size="14" class="text-base-content/40" />
            <input
              v-model="keywordDraft"
              type="text"
              class="grow"
              placeholder="在当前目录中筛选…"
              aria-label="在当前目录中筛选"
              @keydown.esc="clearSearch"
            />
            <button
              v-if="keywordDraft || keyword"
              type="button"
              class="cursor-pointer text-base-content/40 hover:text-base-content"
              aria-label="清空筛选"
              @click="clearSearch"
            >
              <Icon name="x-mark" :size="13" />
            </button>
          </label>
          <button
            class="btn btn-ghost btn-sm btn-square"
            type="submit"
            title="筛选"
            aria-label="筛选"
          >
            <Icon name="arrow-up" :size="15" class="rotate-90" />
          </button>
        </form>
        <span v-if="keyword" class="badge badge-soft badge-primary badge-sm">
          筛选：{{ keyword }}
        </span>
        <div class="ml-auto flex items-center gap-1.5">
          <template v-if="viewMode === 'grid'">
            <select
              class="select select-bordered select-sm w-auto"
              :value="sort"
              aria-label="排序字段"
              @change="changeSortField($event.target.value)"
            >
              <option value="name">名称</option>
              <option value="size">大小</option>
              <option value="modified">修改时间</option>
            </select>
            <button
              type="button"
              class="btn btn-ghost btn-sm btn-square"
              :title="order === 'asc' ? '升序（点击切换为降序）' : '降序（点击切换为升序）'"
              :aria-label="order === 'asc' ? '当前升序' : '当前降序'"
              :disabled="loading"
              @click="toggleSort(sort)"
            >
              <Icon :name="order === 'asc' ? 'arrow-up' : 'arrow-down'" :size="15" />
            </button>
          </template>
          <div class="join">
            <button
              type="button"
              class="btn join-item btn-sm btn-square"
              :class="viewMode === 'list' ? 'btn-active' : 'btn-ghost'"
              title="列表视图"
              aria-label="列表视图"
              @click="setViewMode('list')"
            >
              <Icon name="list" :size="16" />
            </button>
            <button
              type="button"
              class="btn join-item btn-sm btn-square"
              :class="viewMode === 'grid' ? 'btn-active' : 'btn-ghost'"
              title="网格视图"
              aria-label="网格视图"
              @click="setViewMode('grid')"
            >
              <Icon name="grid" :size="16" />
            </button>
          </div>
        </div>
      </div>

      <!-- 上传记录：仅展示当前批次的进度与结果，不提供其它远端管理操作 -->
      <div
        v-if="uploadItems.length"
        class="mt-2.5 flex flex-col gap-1.5 rounded-box border border-base-300 bg-base-200/40 p-2.5"
      >
        <div class="flex items-center justify-between gap-2 text-xs text-base-content/60">
          <span class="truncate">
            上传至：<span class="font-medium text-base-content/80">{{
              uploadDir || '根目录'
            }}</span>
            <span class="ml-1 text-base-content/45">（保持原文件名与路径，不覆盖同名文件）</span>
          </span>
          <button
            type="button"
            class="btn btn-ghost btn-xs shrink-0"
            :disabled="uploading"
            @click="clearUploadRecords"
          >
            清除记录
          </button>
        </div>
        <div v-for="item in uploadItems" :key="item.id" class="flex flex-col gap-1">
          <div class="flex items-center justify-between gap-2 text-xs">
            <div class="flex min-w-0 items-center gap-1.5">
              <span
                v-if="item.status === 'uploading'"
                class="loading loading-spinner loading-xs shrink-0"
              ></span>
              <Icon
                v-else-if="item.status === 'done'"
                name="check-circle"
                :size="14"
                class="shrink-0 text-success"
              />
              <Icon v-else name="exclamation" :size="14" class="shrink-0 text-error" />
              <span class="truncate font-medium" :title="item.name">{{ item.name }}</span>
              <span class="shrink-0 text-base-content/45">{{ formatBytes(item.size) }}</span>
            </div>
            <span v-if="item.status === 'uploading'" class="shrink-0 tabular-nums text-primary">
              {{ item.progress }}%
            </span>
            <span v-else-if="item.status === 'done'" class="shrink-0 text-success">已上传</span>
            <span v-else class="max-w-[55%] shrink-0 truncate text-error" :title="item.error">
              {{ item.error }}
            </span>
          </div>
          <progress
            v-if="item.status === 'uploading'"
            class="progress progress-primary h-1 w-full"
            :value="item.progress"
            max="100"
          ></progress>
        </div>
      </div>
    </div>

    <!-- 内容区 -->
    <div class="min-h-0 flex-1 overflow-auto">
      <div
        v-if="error"
        class="flex h-full flex-col items-center justify-center gap-3 p-6 text-center"
      >
        <Icon name="exclamation" :size="36" class="text-error" />
        <div>
          <p class="text-sm font-medium">无法读取该挂载空间</p>
          <p class="mt-1 max-w-md text-xs text-base-content/60">{{ error }}</p>
        </div>
        <div class="flex items-center gap-2">
          <button class="btn btn-primary btn-sm gap-1" type="button" @click="load()">
            <Icon name="refresh" :size="14" />
            重试
          </button>
          <RouterLink to="/settings/storage" class="btn btn-ghost btn-sm gap-1">
            <Icon name="settings" :size="14" />
            前往存储配置
          </RouterLink>
          <RouterLink to="/files" class="btn btn-ghost btn-sm gap-1">
            <Icon name="folder" :size="14" />
            返回全部文件
          </RouterLink>
        </div>
      </div>

      <!-- 网格视图：仅显示文件类型图标（不加载远端原图 / 缩略图 / 视频封面），样式与「全部文件」网格一致 -->
      <div v-else-if="viewMode === 'grid'" class="p-3">
        <div
          v-if="loading && !hasEntries"
          class="flex justify-center py-12 text-sm text-base-content/50"
        >
          <span class="loading loading-spinner loading-sm mr-2"></span>
          正在读取挂载空间…
        </div>
        <div
          v-else-if="!hasEntries"
          class="flex flex-col items-center gap-2 py-14 text-sm text-base-content/50"
        >
          <Icon name="folder" :size="40" class="text-base-content/30" />
          <span>{{ keyword ? `当前目录下没有匹配「${keyword}」的文件` : '该目录为空' }}</span>
        </div>
        <div
          v-else
          class="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-5 2xl:grid-cols-6"
        >
          <div
            v-for="entry in entries"
            :key="entry.path"
            class="group relative flex cursor-pointer flex-col overflow-hidden rounded-box border border-base-300 bg-base-100 transition-all hover:-translate-y-0.5 hover:shadow-md"
            :class="{ 'pointer-events-none opacity-60': loading }"
            @click="openEntry(entry)"
          >
            <div class="relative flex h-28 items-center justify-center overflow-hidden bg-base-200">
              <FileIcon
                :file="entry"
                :size="46"
                class="transition-transform duration-300 group-hover:scale-105"
              />
              <span
                v-if="entry.kind === 'file' && entry.preview_kind !== 'none'"
                class="badge badge-ghost badge-xs absolute left-2 top-2 border-none bg-base-100/85"
                title="支持在线预览"
              >
                可预览
              </span>
            </div>
            <div class="min-w-0 p-2">
              <div class="flex items-center gap-1">
                <FileIcon :file="entry" :size="15" class="shrink-0" />
                <button
                  type="button"
                  class="min-w-0 flex-1 truncate text-left text-sm font-medium hover:underline"
                  :title="`${entry.name}（${entryLabel(entry)}）`"
                  @click.stop="openEntry(entry)"
                >
                  {{ entry.name }}
                </button>
              </div>
              <div class="mt-1 flex items-center justify-between gap-1 text-[11px] text-base-content/50">
                <span class="truncate">
                  {{
                    entry.kind === 'dir'
                      ? formatDateTime(entry.modified_at, 'YYYY-MM-DD')
                      : entrySize(entry)
                  }}
                </span>
                <span class="shrink-0">{{ entryLabel(entry) }}</span>
              </div>
              <div class="mt-1.5 flex items-center justify-end gap-0.5" @click.stop>
                <button
                  v-if="entry.kind === 'file' && entry.preview_kind !== 'none'"
                  type="button"
                  class="btn btn-ghost btn-xs btn-square"
                  title="预览"
                  aria-label="预览"
                  @click="openEntry(entry)"
                >
                  <Icon name="eye" :size="15" />
                </button>
                <button
                  type="button"
                  class="btn btn-ghost btn-xs btn-square"
                  :title="
                    entry.kind === 'dir'
                      ? '保存到我的文件（递归下载整个文件夹到 PanLite 服务器「全部文件」）'
                      : '保存到我的文件（下载到 PanLite 服务器「全部文件」）'
                  "
                  :aria-label="entry.kind === 'dir' ? '保存文件夹到我的文件' : '保存到我的文件'"
                  :disabled="importing"
                  @click="openImportDialog(entry)"
                >
                  <span
                    v-if="importing && importDialog.entry?.path === entry.path"
                    class="loading loading-spinner loading-xs"
                  ></span>
                  <Icon v-else name="save" :size="15" />
                </button>
                <button
                  v-if="entry.kind === 'file'"
                  type="button"
                  class="btn btn-ghost btn-xs btn-square"
                  title="下载到本地电脑"
                  aria-label="下载"
                  :disabled="downloadingPath === entry.path"
                  @click="handleDownload(entry)"
                >
                  <span
                    v-if="downloadingPath === entry.path"
                    class="loading loading-spinner loading-xs"
                  ></span>
                  <Icon v-else name="download" :size="15" />
                </button>
                <button
                  v-if="entry.kind === 'dir'"
                  type="button"
                  class="btn btn-ghost btn-xs btn-square"
                  title="打开文件夹"
                  aria-label="打开文件夹"
                  @click="goTo(entry.path)"
                >
                  <Icon name="chevron-right" :size="16" />
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>

      <table v-else class="table table-sm table-pin-rows">
        <thead class="bg-base-100 text-xs text-base-content/60">
          <tr>
            <th>
              <button
                type="button"
                class="inline-flex cursor-pointer items-center gap-1 font-medium"
                :class="sort === 'name' ? 'text-primary' : ''"
                @click="toggleSort('name')"
              >
                名称
                <Icon
                  v-if="sort === 'name'"
                  :name="order === 'asc' ? 'chevron-down' : 'chevron-right'"
                  :size="12"
                />
              </button>
            </th>
            <th class="w-24">
              <button
                type="button"
                class="inline-flex cursor-pointer items-center gap-1 font-medium"
                :class="sort === 'size' ? 'text-primary' : ''"
                @click="toggleSort('size')"
              >
                大小
                <Icon
                  v-if="sort === 'size'"
                  :name="order === 'asc' ? 'chevron-down' : 'chevron-right'"
                  :size="12"
                />
              </button>
            </th>
            <th class="hidden w-40 sm:table-cell">
              <button
                type="button"
                class="inline-flex cursor-pointer items-center gap-1 font-medium"
                :class="sort === 'modified' ? 'text-primary' : ''"
                @click="toggleSort('modified')"
              >
                修改时间
                <Icon
                  v-if="sort === 'modified'"
                  :name="order === 'asc' ? 'chevron-down' : 'chevron-right'"
                  :size="12"
                />
              </button>
            </th>
            <th class="w-36 text-right">操作</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="loading && !hasEntries">
            <td colspan="4" class="py-12 text-center text-sm text-base-content/50">
              <span class="loading loading-spinner loading-sm mr-2 align-middle"></span>
              正在读取挂载空间…
            </td>
          </tr>
          <tr v-else-if="!hasEntries">
            <td colspan="4" class="py-12 text-center text-sm text-base-content/50">
              <div class="flex flex-col items-center gap-2">
                <Icon name="folder" :size="34" class="text-base-content/30" />
                <span>{{ keyword ? `当前目录下没有匹配「${keyword}」的文件` : '该目录为空' }}</span>
              </div>
            </td>
          </tr>
          <tr
            v-for="entry in entries"
            :key="entry.path"
            class="group cursor-pointer transition-colors hover:bg-base-200/70"
            :class="{ 'pointer-events-none opacity-60': loading }"
            @click="openEntry(entry)"
          >
            <td class="max-w-0">
              <div class="flex items-center gap-2">
                <FileIcon :file="entry" :size="21" />
                <div class="min-w-0">
                  <div class="flex items-center gap-1">
                    <button
                      type="button"
                      class="block max-w-full truncate text-left text-sm font-medium hover:underline"
                      :title="`${entry.name}（${entryLabel(entry)}）`"
                      @click.stop="openEntry(entry)"
                    >
                      {{ entry.name }}
                    </button>
                    <span
                      v-if="entry.kind === 'file' && entry.preview_kind !== 'none'"
                      class="badge badge-ghost badge-xs shrink-0"
                      title="支持在线预览"
                    >
                      可预览
                    </span>
                  </div>
                </div>
              </div>
            </td>
            <td class="whitespace-nowrap text-xs tabular-nums text-base-content/70">
              {{ entrySize(entry) }}
            </td>
            <td class="hidden whitespace-nowrap text-xs text-base-content/60 sm:table-cell">
              {{ formatDateTime(entry.modified_at, 'YYYY-MM-DD HH:mm') }}
            </td>
            <td class="text-right" @click.stop>
              <div class="flex items-center justify-end gap-0.5">
                <button
                  v-if="entry.kind === 'file' && entry.preview_kind !== 'none'"
                  type="button"
                  class="btn btn-ghost btn-xs btn-square"
                  title="预览"
                  aria-label="预览"
                  @click="openEntry(entry)"
                >
                  <Icon name="eye" :size="15" />
                </button>
                <button
                  type="button"
                  class="btn btn-ghost btn-xs btn-square"
                  :title="
                    entry.kind === 'dir'
                      ? '保存到我的文件（递归下载整个文件夹到 PanLite 服务器「全部文件」）'
                      : '保存到我的文件（下载到 PanLite 服务器「全部文件」）'
                  "
                  :aria-label="entry.kind === 'dir' ? '保存文件夹到我的文件' : '保存到我的文件'"
                  :disabled="importing"
                  @click="openImportDialog(entry)"
                >
                  <span v-if="importing && importDialog.entry?.path === entry.path" class="loading loading-spinner loading-xs"></span>
                  <Icon v-else name="save" :size="15" />
                </button>
                <button
                  v-if="entry.kind === 'file'"
                  type="button"
                  class="btn btn-ghost btn-xs btn-square"
                  title="下载到本地电脑"
                  aria-label="下载"
                  :disabled="downloadingPath === entry.path"
                  @click="handleDownload(entry)"
                >
                  <span
                    v-if="downloadingPath === entry.path"
                    class="loading loading-spinner loading-xs"
                  ></span>
                  <Icon v-else name="download" :size="15" />
                </button>
                <button
                  v-if="entry.kind === 'dir'"
                  type="button"
                  class="btn btn-ghost btn-xs btn-square"
                  title="打开文件夹"
                  aria-label="打开文件夹"
                  @click="goTo(entry.path)"
                >
                  <Icon name="chevron-right" :size="16" />
                </button>
              </div>
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <AppPagination
      v-if="!error"
      class="border-t border-base-300 px-3 py-2"
      :page="page"
      :page-size="pageSize"
      :total="total"
      :total-pages="totalPages"
      :disabled="loading"
      :page-size-options="[20, 50, 100]"
      @change="changePage"
    />

    <!-- 与「我的文件」共用同一个预览浮层（图片使用同一 ImagePreview 组件与沉浸式灯箱） -->
    <PreviewModal
      :open="previewOpen"
      :file="previewEntry"
      :policy-id="policyId"
      :images="[]"
      :allow-edit="Boolean(policy?.uploadable)"
      @close="previewOpen = false"
      @download="handlePreviewDownload"
      @saved="handlePreviewSaved"
    />

    <!-- 跨服务器互传：远端文件 / 文件夹保存到「全部文件」 -->
    <MountImportDialog
      :open="importDialog.open"
      :entry="importDialog.entry"
      :loading="importing"
      @cancel="importDialog.open = false"
      @confirm="confirmImport"
    />

    <!-- 跨服务器互传：从「全部文件」选择文件上传到当前挂载目录 -->
    <MountFilePickerDialog
      :open="exportDialogOpen"
      :loading="exporting"
      @cancel="exportDialogOpen = false"
      @confirm="confirmExport"
    />
  </div>
</template>
