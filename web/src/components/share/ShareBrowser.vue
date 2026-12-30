<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import AppPagination from '@/components/common/AppPagination.vue'
import ImagePreview from '@/components/preview/ImagePreview.vue'
import MarkdownView from '@/components/preview/MarkdownView.vue'
import { triggerBlobDownload } from '@/api/files'
import {
  browseInternalShare,
  browsePublicShare,
  fetchInternalDownload,
  fetchInternalPreview,
  fetchInternalZip,
  fetchPublicDownload,
  fetchPublicPreview,
  fetchPublicZip,
  getInternalContent,
  getPublicContent,
} from '@/api/shares'
import { useToastStore } from '@/stores/toast'
import { fileVisual, previewKindFor } from '@/utils/fileType'
import { formatBytes, formatDateTime } from '@/utils/format'

/**
 * 分享内容浏览器：公开落地页与「共享给我」共用。
 * - 文件夹：面包屑、分页、多选、打包下载；
 * - 文件：可预览（图片 / 音视频 / PDF 经 Blob；文本 / Markdown 经 /content 交 Vditor 渲染）与下载；
 * - 通过 mode 区分公开（令牌头 X-Share-Token）与内部（登录态 ACL）请求。
 */
const props = defineProps({
  mode: { type: String, default: 'public' }, // public | internal
  token: { type: String, default: '' },
  shareId: { type: Number, default: 0 },
  shareToken: { type: String, default: '' },
  meta: { type: Object, default: null },
})

const emit = defineEmits(['need-unlock'])
const toast = useToastStore()

const localMeta = ref(props.meta)
watch(
  () => props.meta,
  (m) => {
    localMeta.value = m
  },
)

const items = ref([])
const breadcrumbs = ref([])
const parentId = ref(0)
const page = ref(1)
const pageSize = ref(50)
const total = ref(0)
const totalPages = ref(1)
const loading = ref(false)
const error = ref('')
const errorCode = ref(0)
const selectedIds = ref([])
const zipBusy = ref(false)

const allowPreview = computed(() => localMeta.value?.allow_preview !== false)
const allowDownload = computed(() => localMeta.value?.allow_download !== false)
const limitReached = computed(() => {
  const m = localMeta.value
  return Boolean(m && m.max_downloads > 0 && m.download_count >= m.max_downloads)
})
const canDownload = computed(() => allowDownload.value && !limitReached.value)
const rootIsFile = computed(() => localMeta.value?.file_kind === 'file')

function normalizeError(err) {
  const code = Number(err?.code || 0)
  errorCode.value = code
  const map = {
    50001: '分享不存在或已被取消',
    50002: '分享已过期',
    50003: '该分享需要访问密码，请重新解锁',
    50004: '分享下载次数已达上限',
    50005: '该分享不允许此操作',
  }
  if (map[code]) return map[code]
  return err?.message || '加载分享内容失败'
}

async function load(p = page.value) {
  loading.value = true
  error.value = ''
  errorCode.value = 0
  try {
    const params = { parent_id: parentId.value, page: p, page_size: pageSize.value }
    const res =
      props.mode === 'public'
        ? await browsePublicShare(props.token, params, props.shareToken)
        : await browseInternalShare(props.shareId, params)
    items.value = res?.items ?? []
    breadcrumbs.value = res?.breadcrumbs ?? []
    parentId.value = res?.parent_id ?? 0
    page.value = res?.page ?? p
    total.value = res?.total ?? 0
    totalPages.value = res?.total_pages ?? 1
    if (res?.share) localMeta.value = { ...localMeta.value, ...res.share }
    selectedIds.value = []
  } catch (err) {
    error.value = normalizeError(err)
    if (Number(err?.code) === 50003) emit('need-unlock')
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.mode, props.token, props.shareId, props.shareToken],
  () => {
    parentId.value = 0
    page.value = 1
    selectedIds.value = []
    load(1)
  },
  { immediate: true },
)

function goFolder(id) {
  parentId.value = id
  page.value = 1
  load(1)
}

function goPage(p) {
  if (p < 1 || p > totalPages.value || loading.value) return
  load(p)
}

function toggleSelect(id) {
  const idx = selectedIds.value.indexOf(id)
  if (idx >= 0) selectedIds.value.splice(idx, 1)
  else selectedIds.value.push(id)
}

const allSelected = computed(
  () => items.value.length > 0 && selectedIds.value.length === items.value.length,
)

function toggleSelectAll() {
  selectedIds.value = allSelected.value ? [] : items.value.map((i) => i.id)
}

function hasPreview(file) {
  return allowPreview.value && previewKindFor(file) !== 'none'
}

// ---------- 预览 ----------
const preview = ref({
  open: false,
  file: null,
  loading: false,
  error: '',
  kind: 'none',
  content: '',
  language: 'plaintext',
  objectUrl: '',
})

function revokePreviewUrl() {
  if (preview.value.objectUrl) {
    URL.revokeObjectURL(preview.value.objectUrl)
    preview.value.objectUrl = ''
  }
}

function closePreview() {
  revokePreviewUrl()
  preview.value = {
    open: false,
    file: null,
    loading: false,
    error: '',
    kind: 'none',
    content: '',
    language: 'plaintext',
    objectUrl: '',
  }
}

async function openPreview(file) {
  if (!hasPreview(file)) return
  revokePreviewUrl()
  const kind = previewKindFor(file)
  preview.value = {
    open: true,
    file,
    loading: true,
    error: '',
    kind,
    content: '',
    language: 'plaintext',
    objectUrl: '',
  }
  try {
    if (kind === 'text' || kind === 'markdown') {
      const res =
        props.mode === 'public'
          ? await getPublicContent(props.token, file.id, props.shareToken)
          : await getInternalContent(props.shareId, file.id)
      const content = res?.content ?? ''
      if (kind === 'markdown') {
        preview.value.content = content
      } else {
        const lang = res?.language || file.extension || 'plaintext'
        preview.value.language = lang || 'plaintext'
        preview.value.content = content
      }
    } else {
      const res =
        props.mode === 'public'
          ? await fetchPublicPreview(props.token, file.id, props.shareToken)
          : await fetchInternalPreview(props.shareId, file.id)
      preview.value.objectUrl = URL.createObjectURL(res.blob)
    }
  } catch (err) {
    errorCode.value = Number(err?.code || 0)
    preview.value.error = err?.message || '预览失败'
  } finally {
    preview.value.loading = false
  }
}

// ---------- 下载 / ZIP ----------
const downloadingId = ref(0)

async function handleDownload(file) {
  if (!canDownload.value || downloadingId.value) return
  downloadingId.value = file.id
  try {
    const res =
      props.mode === 'public'
        ? await fetchPublicDownload(props.token, file.id, props.shareToken, file.name)
        : await fetchInternalDownload(props.shareId, file.id, file.name)
    triggerBlobDownload(res.blob, res.filename || file.name)
    if (localMeta.value) {
      localMeta.value = {
        ...localMeta.value,
        download_count: (localMeta.value.download_count || 0) + 1,
      }
    }
    toast.success('下载已开始')
  } catch (err) {
    toast.error(err?.message || '下载失败')
    if (Number(err?.code) === 50004 || Number(err?.code) === 50002) {
      error.value = normalizeError(err)
    }
  } finally {
    downloadingId.value = 0
  }
}

async function handleZip() {
  if (!canDownload.value || zipBusy.value) return
  zipBusy.value = true
  try {
    const ids = selectedIds.value.length ? [...selectedIds.value] : []
    const res =
      props.mode === 'public'
        ? await fetchPublicZip(props.token, ids, props.shareToken)
        : await fetchInternalZip(props.shareId, ids)
    triggerBlobDownload(res.blob, res.filename || 'panlite-share.zip')
    if (localMeta.value) {
      localMeta.value = {
        ...localMeta.value,
        download_count: (localMeta.value.download_count || 0) + 1,
      }
    }
    toast.success('打包下载已开始')
  } catch (err) {
    toast.error(err?.message || '打包下载失败')
  } finally {
    zipBusy.value = false
  }
}

function onItemClick(file) {
  if (file.kind === 'dir') goFolder(file.id)
  else if (hasPreview(file)) openPreview(file)
}

onBeforeUnmount(revokePreviewUrl)

defineExpose({ reload: () => load(page.value), download: handleDownload })
</script>

<template>
  <div class="flex min-h-0 flex-col">
    <!-- 面包屑 / 工具栏 -->
    <div class="flex flex-wrap items-center gap-2 border-b border-base-300 px-3 py-2.5 sm:px-4">
      <nav
        v-if="!rootIsFile && breadcrumbs.length"
        class="flex min-w-0 flex-1 flex-wrap items-center gap-0.5 text-sm"
        aria-label="文件夹路径"
      >
        <template v-for="(c, idx) in breadcrumbs" :key="c.id">
          <Icon
            v-if="idx > 0"
            name="chevron-right"
            :size="12"
            class="shrink-0 text-base-content/40"
          />
          <button
            type="button"
            class="btn btn-ghost btn-xs max-w-40 truncate px-1.5"
            :class="{ 'font-semibold': idx === breadcrumbs.length - 1 }"
            :title="c.name"
            @click="goFolder(c.id)"
          >
            {{ c.name }}
          </button>
        </template>
      </nav>
      <div v-else class="min-w-0 flex-1 text-sm text-base-content/60">{{ total }} 个项目</div>
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          class="btn btn-ghost btn-xs gap-1"
          type="button"
          :disabled="loading"
          title="刷新"
          @click="load(page)"
        >
          <span v-if="loading" class="loading loading-spinner loading-xs"></span>
          <Icon v-else name="refresh" :size="14" />
          刷新
        </button>
        <button
          v-if="allowDownload"
          class="btn btn-primary btn-xs gap-1"
          type="button"
          :disabled="!canDownload || zipBusy"
          :title="
            limitReached
              ? '下载次数已达上限'
              : selectedIds.length
                ? `打包下载所选 ${selectedIds.length} 项`
                : '打包下载全部'
          "
          @click="handleZip"
        >
          <span v-if="zipBusy" class="loading loading-spinner loading-xs"></span>
          <Icon v-else name="download" :size="13" />
          {{ selectedIds.length ? `打包下载所选 (${selectedIds.length})` : '打包下载全部' }}
        </button>
      </div>
    </div>

    <!-- 错误 -->
    <div
      v-if="error"
      class="m-3 flex items-start gap-2 rounded-box border border-error/40 bg-error/10 px-3 py-2 text-sm text-error sm:m-4"
    >
      <Icon name="exclamation" :size="16" class="mt-0.5 shrink-0" />
      <div class="min-w-0 flex-1">
        <p>{{ error }}</p>
        <p v-if="errorCode === 50004" class="mt-0.5 text-xs text-base-content/55">
          当前分享已下载 {{ localMeta?.download_count }} / {{ localMeta?.max_downloads }} 次
        </p>
      </div>
      <button
        v-if="errorCode !== 50001 && errorCode !== 50002"
        class="btn btn-ghost btn-xs"
        type="button"
        @click="load(page)"
      >
        重试
      </button>
    </div>

    <!-- 选择工具条（文件夹模式） -->
    <div
      v-if="!rootIsFile && items.length && !error"
      class="flex items-center gap-2 px-3 py-1.5 text-xs sm:px-4"
    >
      <label class="flex cursor-pointer items-center gap-1.5">
        <input
          type="checkbox"
          class="checkbox checkbox-xs"
          :checked="allSelected"
          :indeterminate="selectedIds.length > 0 && !allSelected"
          @change="toggleSelectAll"
        />
        全选
      </label>
      <span v-if="selectedIds.length" class="text-primary">已选 {{ selectedIds.length }} 项</span>
      <span class="ml-auto text-base-content/45">共 {{ total }} 项</span>
    </div>

    <!-- 列表 -->
    <div class="min-h-0 flex-1 overflow-y-auto px-2 pb-3 sm:px-4">
      <div v-if="loading && !items.length" class="space-y-1.5 py-2">
        <div v-for="i in 5" :key="i" class="skeleton h-11 w-full"></div>
      </div>
      <template v-else-if="items.length">
        <ul class="divide-y divide-base-200">
          <li
            v-for="file in items"
            :key="file.id"
            class="flex items-center gap-2 rounded-box px-1.5 py-2 transition hover:bg-base-200/70 sm:gap-3"
          >
            <input
              v-if="!rootIsFile"
              type="checkbox"
              class="checkbox checkbox-xs shrink-0"
              :checked="selectedIds.includes(file.id)"
              :aria-label="`选择 ${file.name}`"
              @change="toggleSelect(file.id)"
            />
            <button
              type="button"
              class="flex min-w-0 flex-1 items-center gap-2.5 text-left sm:gap-3"
              @click="onItemClick(file)"
            >
              <span
                class="flex h-9 w-9 shrink-0 items-center justify-center rounded-box bg-base-200"
                :class="fileVisual(file).color"
              >
                <Icon :name="fileVisual(file).icon" :size="18" />
              </span>
              <span class="min-w-0 flex-1">
                <span class="block truncate text-sm font-medium">{{ file.name }}</span>
                <span class="mt-0.5 block text-xs text-base-content/50">
                  {{ file.kind === 'dir' ? '文件夹' : formatBytes(file.size) }}
                  <template v-if="file.kind === 'file' && file.mime_type">
                    · {{ file.mime_type }}
                  </template>
                  <template v-if="file.updated_at">
                    · {{ formatDateTime(file.updated_at) }}
                  </template>
                </span>
              </span>
            </button>
            <div class="flex shrink-0 items-center gap-0.5">
              <button
                v-if="file.kind === 'file' && hasPreview(file)"
                class="btn btn-ghost btn-xs btn-square"
                type="button"
                :title="`预览 ${file.name}`"
                :aria-label="`预览 ${file.name}`"
                @click="openPreview(file)"
              >
                <Icon name="eye" :size="15" />
              </button>
              <button
                v-if="file.kind === 'file' && allowDownload"
                class="btn btn-ghost btn-xs btn-square"
                type="button"
                :disabled="!canDownload || downloadingId === file.id"
                :title="limitReached ? '下载次数已达上限' : `下载 ${file.name}`"
                :aria-label="`下载 ${file.name}`"
                @click="handleDownload(file)"
              >
                <span
                  v-if="downloadingId === file.id"
                  class="loading loading-spinner loading-xs"
                ></span>
                <Icon v-else name="download" :size="15" />
              </button>
              <Icon
                v-if="file.kind === 'dir'"
                name="chevron-right"
                :size="15"
                class="text-base-content/35"
              />
            </div>
          </li>
        </ul>
      </template>
      <div v-else-if="!error" class="py-12 text-center text-sm text-base-content/45">
        这个文件夹是空的
      </div>
    </div>

    <!-- 分页（总数已在工具栏右侧展示） -->
    <AppPagination
      class="border-t border-base-300 px-3 py-2 sm:px-4"
      :page="page"
      :page-size="pageSize"
      :total="total"
      :total-pages="totalPages"
      :disabled="loading"
      :show-total="false"
      @change="({ page: p }) => goPage(p)"
    />

    <!-- 预览浮层 -->
    <div
      v-if="preview.open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-3 sm:p-6"
      role="dialog"
      aria-modal="true"
      :aria-label="`预览 ${preview.file?.name || ''}`"
      @click.self="closePreview"
    >
      <div
        class="flex max-h-full w-full max-w-4xl flex-col overflow-hidden rounded-box bg-base-100 shadow-2xl"
      >
        <div class="flex items-center gap-2 border-b border-base-300 px-3 py-2">
          <Icon name="eye" :size="16" class="shrink-0 text-primary" />
          <span class="min-w-0 flex-1 truncate text-sm font-medium">
            {{ preview.file?.name }}
          </span>
          <button
            v-if="preview.file && allowDownload"
            class="btn btn-ghost btn-xs gap-1"
            type="button"
            :disabled="!canDownload"
            @click="handleDownload(preview.file)"
          >
            <Icon name="download" :size="14" />
            下载
          </button>
          <button
            class="btn btn-ghost btn-xs btn-square"
            type="button"
            aria-label="关闭预览"
            @click="closePreview"
          >
            <Icon name="x-mark" :size="16" />
          </button>
        </div>
        <div class="min-h-0 flex-1 overflow-auto bg-base-200/50 p-3 sm:p-4">
          <div
            v-if="preview.loading"
            class="flex items-center justify-center gap-2 py-16 text-sm text-base-content/60"
          >
            <span class="loading loading-spinner loading-sm"></span>
            正在加载预览…
          </div>
          <div v-else-if="preview.error" class="py-12 text-center text-sm text-error">
            {{ preview.error }}
          </div>
          <template v-else>
            <div
              v-if="preview.kind === 'image'"
              class="h-[68vh] overflow-hidden rounded-box bg-[#0b0d12]"
            >
              <ImagePreview :src="preview.objectUrl" :name="preview.file?.name || ''" />
            </div>
            <video
              v-else-if="preview.kind === 'video'"
              :src="preview.objectUrl"
              controls
              class="mx-auto max-h-[68vh] w-full rounded bg-black"
            ></video>
            <audio
              v-else-if="preview.kind === 'audio'"
              :src="preview.objectUrl"
              controls
              class="mx-auto mt-8 w-full max-w-xl"
            ></audio>
            <iframe
              v-else-if="preview.kind === 'pdf'"
              :src="preview.objectUrl"
              :title="preview.file?.name"
              class="h-[68vh] w-full rounded border border-base-300 bg-white"
            ></iframe>
            <div v-else class="rounded-box bg-base-100 p-3 sm:p-4">
              <MarkdownView
                :content="preview.content"
                :format="preview.kind === 'markdown' ? 'markdown' : 'code'"
                :language="preview.language"
              />
            </div>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>
