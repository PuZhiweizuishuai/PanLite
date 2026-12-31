<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import {
  downloadArchiveEntry,
  fetchArchiveEntryBlob,
  getArchiveContent,
  getArchiveList,
} from '@/api/files'
import FileIcon from '@/components/common/FileIcon.vue'
import Icon from '@/components/common/Icon.vue'
import MarkdownView from '@/components/preview/MarkdownView.vue'
import { useToastStore } from '@/stores/toast'
import { formatBytes, formatDateTime } from '@/utils/format'

/**
 * 压缩包在线预览（docs/05 §6）：
 * - 浏览压缩包内目录（面包屑导航、目录优先排序、隐式目录自动补齐）；
 * - 点击可预览条目直接内嵌查看：文本 / Markdown 走原文渲染，图片 / 音视频 / PDF 走内联字节流；
 * - 每个文件均可单独「提取下载」，底部可一键「解压到网盘」（由 PreviewModal 承载解压对话框）。
 */
const props = defineProps({
  file: { type: Object, required: true },
  /** 侧栏紧凑模式：限制高度、隐藏次要列。 */
  compact: { type: Boolean, default: false },
  /** 是否展示「解压到网盘」入口（只读 / 挂载空间场景为 false）。 */
  allowExtract: { type: Boolean, default: false },
})

const emit = defineEmits(['extract'])

const toast = useToastStore()

const loading = ref(false)
const error = ref('')
const result = ref(null)
const downloadingPath = ref('')
let requestSeq = 0

const viewer = ref({
  open: false,
  entry: null,
  kind: 'none',
  loading: false,
  error: '',
  content: null,
  blobUrl: '',
})
let viewerSeq = 0

const breadcrumbs = computed(() => {
  const current = result.value?.path || ''
  if (!current) return []
  const segments = current.split('/')
  return segments.map((name, index) => ({
    name,
    path: segments.slice(0, index + 1).join('/'),
  }))
})

const summaryText = computed(() => {
  const info = result.value
  if (!info) return ''
  return `${info.total_entries} 个文件 · 解压后 ${formatBytes(info.total_size || 0)}`
})

async function load(dirPath = '') {
  if (!props.file?.id) return
  const seq = ++requestSeq
  loading.value = true
  error.value = ''
  try {
    const res = await getArchiveList(props.file.id, dirPath)
    if (seq !== requestSeq) return
    result.value = res
  } catch (err) {
    if (seq !== requestSeq) return
    error.value = err?.message || '压缩包内容加载失败'
    result.value = null
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

function enterDir(entry) {
  if (!entry?.is_dir) return
  closeViewer()
  load(entry.path)
}

function goRoot() {
  closeViewer()
  load('')
}

function goCrumb(targetPath) {
  if ((result.value?.path || '') === targetPath) return
  closeViewer()
  load(targetPath)
}

function onEntryClick(entry) {
  if (entry.is_dir) {
    enterDir(entry)
    return
  }
  if (entry.preview_kind && entry.preview_kind !== 'none') {
    openViewer(entry)
    return
  }
  downloadEntry(entry)
}

async function downloadEntry(entry, event) {
  event?.stopPropagation?.()
  if (!entry || entry.is_dir || downloadingPath.value) return
  downloadingPath.value = entry.path
  try {
    toast.info(`开始提取：${entry.name}`)
    await downloadArchiveEntry(props.file.id, entry)
  } catch (err) {
    toast.error(err?.message || '提取文件失败')
  } finally {
    if (downloadingPath.value === entry.path) downloadingPath.value = ''
  }
}

function closeViewer() {
  viewerSeq += 1
  if (viewer.value.blobUrl) {
    URL.revokeObjectURL(viewer.value.blobUrl)
  }
  viewer.value = {
    open: false,
    entry: null,
    kind: 'none',
    loading: false,
    error: '',
    content: null,
    blobUrl: '',
  }
}

async function openViewer(entry) {
  closeViewer()
  const seq = ++viewerSeq
  const kind = entry.preview_kind
  viewer.value = {
    open: true,
    entry,
    kind,
    loading: true,
    error: '',
    content: null,
    blobUrl: '',
  }
  try {
    if (kind === 'text' || kind === 'markdown') {
      const data = await getArchiveContent(props.file.id, entry.path)
      if (seq !== viewerSeq) return
      viewer.value.content = data
    } else {
      const blob = await fetchArchiveEntryBlob(props.file.id, entry.path, { inline: true })
      if (seq !== viewerSeq) return
      viewer.value.blobUrl = URL.createObjectURL(blob)
    }
  } catch (err) {
    if (seq !== viewerSeq) return
    viewer.value.error = err?.message || '预览失败'
  } finally {
    if (seq === viewerSeq) viewer.value.loading = false
  }
}

function onViewerKeydown(e) {
  if (viewer.value.open && e.key === 'Escape') {
    // 仅关闭内嵌条目预览，避免误关闭整个预览弹窗
    e.stopPropagation()
    closeViewer()
  }
}

watch(
  () => props.file?.id,
  () => {
    closeViewer()
    load('')
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  viewerSeq += 1
  requestSeq += 1
  if (viewer.value.blobUrl) URL.revokeObjectURL(viewer.value.blobUrl)
})
</script>

<template>
  <div
    class="relative flex w-full flex-col overflow-hidden rounded-box border border-base-300 bg-base-100"
    :class="compact ? 'max-h-72' : 'h-full min-h-0'"
    @keydown="onViewerKeydown"
  >
    <!-- 顶部：压缩包内路径导航 + 统计 -->
    <div class="flex shrink-0 items-center gap-2 border-b border-base-300 px-2.5 py-2">
      <nav
        class="flex min-w-0 flex-1 items-center gap-0.5 overflow-x-auto whitespace-nowrap text-xs"
        aria-label="压缩包内路径"
      >
        <button
          type="button"
          class="inline-flex shrink-0 cursor-pointer items-center gap-1 rounded px-1.5 py-1 font-medium hover:bg-base-200"
          :class="!result?.path ? 'text-base-content' : 'text-base-content/65'"
          title="压缩包根目录"
          @click="goRoot"
        >
          <Icon name="archive" :size="15" class="text-warning" />
          <span class="max-w-40 truncate">{{ file.name }}</span>
        </button>
        <template v-for="(crumb, index) in breadcrumbs" :key="crumb.path">
          <Icon name="chevron-right" :size="13" class="shrink-0 text-base-content/35" />
          <button
            type="button"
            class="max-w-36 shrink-0 cursor-pointer truncate rounded px-1.5 py-1 hover:bg-base-200"
            :class="
              index === breadcrumbs.length - 1
                ? 'font-medium text-base-content'
                : 'text-base-content/65'
            "
            :title="crumb.name"
            @click="goCrumb(crumb.path)"
          >
            {{ crumb.name }}
          </button>
        </template>
      </nav>
      <span
        v-if="result && !compact"
        class="hidden shrink-0 text-[11px] tabular-nums text-base-content/50 md:inline"
      >
        {{ summaryText }}
      </span>
    </div>

    <!-- 条目列表 -->
    <div class="min-h-0 flex-1 overflow-y-auto">
      <div
        v-if="loading"
        class="flex items-center justify-center gap-2 py-12 text-sm text-base-content/55"
      >
        <span class="loading loading-spinner loading-sm"></span>
        正在读取压缩包目录…
      </div>

      <div
        v-else-if="error"
        class="flex flex-col items-center justify-center gap-2 px-4 py-10 text-center"
      >
        <Icon name="exclamation" :size="28" class="text-error" />
        <p class="text-sm text-base-content/70">{{ error }}</p>
        <button
          class="btn btn-ghost btn-xs cursor-pointer gap-1"
          type="button"
          @click="load(result?.path || '')"
        >
          <Icon name="refresh" :size="14" />
          重试
        </button>
      </div>

      <template v-else-if="result">
        <div
          v-if="!compact"
          class="hidden grid-cols-[minmax(0,1fr)_96px_148px_76px] items-center gap-2 border-b border-base-200 bg-base-200/50 px-3 py-1.5 text-[11px] font-medium text-base-content/50 sm:grid"
        >
          <span>名称</span>
          <span class="text-right">大小</span>
          <span>修改时间</span>
          <span class="text-right">操作</span>
        </div>

        <div
          v-if="result.truncated"
          class="mx-3 mt-2 rounded-box bg-warning/10 px-3 py-2 text-xs text-warning"
        >
          压缩包内条目过多，仅展示前部分内容；建议下载后使用本地工具查看完整目录。
        </div>

        <p
          v-if="!result.entries?.length"
          class="flex flex-col items-center justify-center gap-1.5 py-10 text-xs text-base-content/45"
        >
          <Icon name="folder" :size="26" class="text-base-content/30" />
          此文件夹为空
        </p>

        <div
          v-for="entry in result.entries"
          :key="entry.path"
          class="group grid cursor-pointer items-center gap-2 px-3 py-2 text-sm transition-colors hover:bg-base-200/70"
          :class="
            compact
              ? 'grid-cols-[minmax(0,1fr)_auto]'
              : 'grid-cols-[minmax(0,1fr)_auto] sm:grid-cols-[minmax(0,1fr)_96px_148px_76px]'
          "
          role="button"
          tabindex="0"
          :title="
            entry.is_dir
              ? `打开文件夹 ${entry.name}`
              : entry.preview_kind !== 'none'
                ? `预览 ${entry.name}`
                : `提取下载 ${entry.name}`
          "
          @click="onEntryClick(entry)"
          @keydown.enter.prevent="onEntryClick(entry)"
        >
          <span class="flex min-w-0 items-center gap-2">
            <Icon v-if="entry.is_dir" name="folder" :size="18" class="text-warning" />
            <FileIcon v-else :file="{ name: entry.name, kind: 'file' }" :size="18" />
            <span class="truncate" :title="entry.name">{{ entry.name }}</span>
            <span
              v-if="entry.is_dir && compact"
              class="shrink-0 rounded bg-base-200 px-1 text-[10px] text-base-content/50"
            >
              文件夹
            </span>
          </span>

          <span
            v-if="!compact"
            class="hidden text-right text-xs tabular-nums text-base-content/60 sm:block"
          >
            {{ entry.is_dir ? '—' : formatBytes(entry.size || 0) }}
          </span>
          <span v-if="!compact" class="hidden text-xs tabular-nums text-base-content/45 sm:block">
            {{ entry.modified_at ? formatDateTime(entry.modified_at) : '—' }}
          </span>

          <span class="flex items-center justify-end gap-0.5">
            <button
              v-if="entry.is_dir"
              type="button"
              class="inline-flex h-7 w-7 items-center justify-center rounded-full text-base-content/45 transition group-hover:bg-base-300/60 group-hover:text-base-content"
              title="打开文件夹"
              aria-label="打开文件夹"
              @click.stop="enterDir(entry)"
            >
              <Icon name="chevron-right" :size="16" />
            </button>
            <template v-else>
              <button
                v-if="entry.preview_kind !== 'none' && !compact"
                type="button"
                class="hidden h-7 w-7 items-center justify-center rounded-full text-base-content/50 transition hover:bg-base-300/70 hover:text-base-content sm:inline-flex"
                title="在线预览"
                aria-label="在线预览"
                @click.stop="openViewer(entry)"
              >
                <Icon name="eye" :size="15" />
              </button>
              <button
                type="button"
                class="inline-flex h-7 w-7 cursor-pointer items-center justify-center rounded-full text-base-content/55 transition hover:bg-base-300/70 hover:text-base-content disabled:opacity-50"
                title="提取并下载"
                aria-label="提取并下载"
                :disabled="downloadingPath === entry.path"
                @click="downloadEntry(entry, $event)"
              >
                <span
                  v-if="downloadingPath === entry.path"
                  class="loading loading-spinner loading-xs"
                ></span>
                <Icon v-else name="download" :size="15" />
              </button>
            </template>
          </span>
        </div>
      </template>
    </div>

    <!-- 底部信息与解压入口（完整预览模式） -->
    <div
      v-if="!compact && result && !error"
      class="flex shrink-0 flex-wrap items-center gap-2 border-t border-base-300 bg-base-100 px-3 py-2"
    >
      <span class="min-w-0 flex-1 truncate text-xs text-base-content/55">
        {{ summaryText }}
        <template v-if="result.skipped > 0">
          · 已忽略 {{ result.skipped }} 个不安全或非常规条目
        </template>
      </span>
      <button
        v-if="allowExtract"
        type="button"
        class="btn btn-primary btn-sm cursor-pointer gap-1"
        @click="emit('extract')"
      >
        <Icon name="archive" :size="15" />
        解压到网盘
      </button>
    </div>

    <!-- 内嵌条目预览遮罩 -->
    <div
      v-if="viewer.open"
      class="absolute inset-0 z-20 flex flex-col bg-base-100"
      role="dialog"
      aria-modal="true"
      :aria-label="`预览 ${viewer.entry?.name || ''}`"
    >
      <div class="flex shrink-0 items-center gap-1.5 border-b border-base-300 px-2.5 py-2">
        <button
          type="button"
          class="btn btn-ghost btn-sm cursor-pointer gap-1"
          @click="closeViewer"
        >
          <Icon name="arrow-left" :size="16" />
          <span class="hidden sm:inline">返回压缩包</span>
        </button>
        <div class="min-w-0 flex-1">
          <div class="truncate text-sm font-medium" :title="viewer.entry?.name">
            {{ viewer.entry?.name }}
          </div>
          <div class="text-[11px] tabular-nums text-base-content/45">
            {{ formatBytes(viewer.entry?.size || 0) }}
          </div>
        </div>
        <button
          type="button"
          class="btn btn-ghost btn-sm cursor-pointer gap-1"
          :disabled="downloadingPath === viewer.entry?.path"
          @click="downloadEntry(viewer.entry)"
        >
          <span
            v-if="downloadingPath === viewer.entry?.path"
            class="loading loading-spinner loading-xs"
          ></span>
          <Icon v-else name="download" :size="15" />
          <span class="hidden sm:inline">提取下载</span>
        </button>
        <button
          type="button"
          class="btn btn-ghost btn-sm btn-square cursor-pointer"
          title="关闭内嵌预览"
          aria-label="关闭内嵌预览"
          @click="closeViewer"
        >
          <Icon name="x-mark" :size="17" />
        </button>
      </div>

      <div class="min-h-0 flex-1 overflow-auto bg-base-200 p-3">
        <div
          v-if="viewer.loading"
          class="flex h-full items-center justify-center gap-2 py-10 text-sm text-base-content/55"
        >
          <span class="loading loading-spinner loading-sm"></span>
          正在加载文件…
        </div>
        <div
          v-else-if="viewer.error"
          class="flex h-full flex-col items-center justify-center gap-2 py-10 text-center"
        >
          <Icon name="exclamation" :size="26" class="text-error" />
          <p class="text-sm text-base-content/70">{{ viewer.error }}</p>
          <button
            class="btn btn-ghost btn-xs cursor-pointer gap-1"
            type="button"
            @click="openViewer(viewer.entry)"
          >
            <Icon name="refresh" :size="13" />
            重试
          </button>
        </div>

        <div
          v-else-if="(viewer.kind === 'text' || viewer.kind === 'markdown') && viewer.content"
          class="rounded-box border border-base-300 bg-base-100 p-3"
        >
          <MarkdownView
            :content="viewer.content.content"
            :format="viewer.kind === 'markdown' ? 'markdown' : 'code'"
            :language="viewer.content.language"
          />
        </div>

        <div
          v-else-if="viewer.kind === 'image' && viewer.blobUrl"
          class="flex h-full min-h-40 items-center justify-center"
        >
          <img
            :src="viewer.blobUrl"
            :alt="viewer.entry?.name"
            class="max-h-full max-w-full rounded object-contain shadow"
          />
        </div>

        <div
          v-else-if="viewer.kind === 'video' && viewer.blobUrl"
          class="flex h-full min-h-40 items-center justify-center rounded-box bg-black p-2"
        >
          <video
            :src="viewer.blobUrl"
            controls
            preload="metadata"
            class="max-h-full max-w-full rounded"
          ></video>
        </div>

        <div
          v-else-if="viewer.kind === 'audio' && viewer.blobUrl"
          class="flex h-full flex-col items-center justify-center gap-4 rounded-box bg-base-100 p-6"
        >
          <Icon name="music" :size="40" class="text-secondary" />
          <p class="max-w-full truncate text-sm font-medium">{{ viewer.entry?.name }}</p>
          <audio :src="viewer.blobUrl" controls preload="metadata" class="w-full max-w-md"></audio>
        </div>

        <iframe
          v-else-if="viewer.kind === 'pdf' && viewer.blobUrl"
          :src="viewer.blobUrl"
          :title="viewer.entry?.name"
          class="h-full min-h-[60vh] w-full rounded-box border border-base-300 bg-base-100"
        ></iframe>

        <p v-else class="py-10 text-center text-xs text-base-content/50">暂无可用的内嵌预览</p>
      </div>
    </div>
  </div>
</template>
