<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { getThumbnailUrls } from '@/api/files'
import PreviewRouter from '@/components/preview/PreviewRouter.vue'
import ArchiveExtractDialog from '@/components/preview/ArchiveExtractDialog.vue'
import FileIcon from '@/components/common/FileIcon.vue'
import Icon from '@/components/common/Icon.vue'
import { useToastStore } from '@/stores/toast'
import { isPreviewImage, previewKindFor } from '@/utils/fileType'
import { formatBytes } from '@/utils/format'

/**
 * 全屏预览浮层（docs/05 §6）：图片 / 音视频 / PDF / 文本 / 代码 / Markdown。
 * - 图片：全屏沉浸式灯箱（半透明模糊遮罩 + 顶部信息栏 + 底部可展开图片列表与悬浮工具栏，见 ImagePreview），
 *   支持上一张 / 下一张（同目录图片文件）、键盘 ← → 与 Esc 关闭；
 * - 其他类型：居中卡片弹窗，保持原有预览布局。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  file: { type: Object, default: null },
  images: { type: Array, default: () => [] },
  /** 挂载空间所属个人存储 ID；传入后预览路由改走挂载空间接口（共用同一套预览组件）。 */
  policyId: { type: [Number, String], default: null },
  /** 是否允许在线编辑文本 / 代码 / Markdown 文件（只读场景如回收站传 false）。 */
  allowEdit: { type: Boolean, default: true },
  /** 是否显示下载按钮（分享禁止下载等场景传 false）。 */
  allowDownload: { type: Boolean, default: true },
  /**
   * 外部预览数据源（分享落地页等场景），透传给 PreviewRouter 替代 /files 接口；
   * 传入后图片列表不再请求登录态缩略图接口（无缩略图时显示图片图标占位）。
   */
  source: { type: Object, default: null },
})

const emit = defineEmits(['close', 'navigate', 'download', 'saved', 'extracted'])

const toast = useToastStore()
const routerRef = ref(null)
const editing = ref(false)
const savingEdit = ref(false)
const previewState = ref({ kind: 'none', editable: false })
const canEdit = computed(
  () => props.allowEdit && !isImage.value && Boolean(previewState.value.editable),
)

// ---------- 压缩包在线解压 ----------
const extractOpen = ref(false)
const isArchive = computed(() => Boolean(props.file) && previewKindFor(props.file) === 'archive')

function openExtract() {
  if (!props.allowEdit || isMount.value || !isArchive.value) return
  if (extractOpen.value) return
  extractOpen.value = true
}

function onExtractDone(result) {
  extractOpen.value = false
  if (!result) return
  const folderName = result.folder?.name || '新文件夹'
  const files = Number(result.extracted_files || 0)
  let message = `已解压到「${folderName}」（${files} 个文件）`
  if (result.root_stripped) message += '，已自动去除压缩包顶层文件夹'
  if (Number(result.skipped || 0) > 0) message += `，已忽略 ${result.skipped} 个不安全条目`
  toast.success(message)
  emit('extracted', result)
}

function resetEditState() {
  editing.value = false
  savingEdit.value = false
  extractOpen.value = false
  previewState.value = { kind: 'none', editable: false }
}

function onPreviewState(state) {
  previewState.value = state || { kind: 'none', editable: false }
  if (!previewState.value.editable) {
    editing.value = false
  }
}

function startEdit() {
  if (!canEdit.value || savingEdit.value) return
  editing.value = true
}

function confirmDiscard(message) {
  if (!routerRef.value?.isEditDirty?.()) return true
  return window.confirm(message)
}

function cancelEdit() {
  if (savingEdit.value) return
  if (!confirmDiscard('放弃未保存的修改？')) return
  editing.value = false
}

async function saveEdit() {
  if (savingEdit.value || !editing.value) return
  savingEdit.value = true
  try {
    const result = await routerRef.value?.saveEdit?.()
    if (!result) return
    editing.value = false
    toast.success('文件已保存')
    emit('saved', result)
  } catch (err) {
    toast.error(err?.message || '保存失败')
  } finally {
    savingEdit.value = false
  }
}

function requestClose() {
  if (savingEdit.value) return
  if (editing.value) {
    if (!confirmDiscard('放弃未保存的修改并关闭？')) return
    editing.value = false
  }
  emit('close')
}

const isMount = computed(
  () => props.policyId !== null && props.policyId !== undefined && props.policyId !== '',
)
const isImage = computed(() => Boolean(props.file) && isPreviewImage(props.file))
const imageMeta = ref({ width: 0, height: 0 })

const imageIndex = computed(() => {
  if (isMount.value || !props.file || !props.images?.length) return -1
  return props.images.findIndex((item) => item.id === props.file.id)
})

const imageSiblings = computed(() => (imageIndex.value >= 0 ? props.images : []))

// ---------- 底部可展开图片列表（缩略图） ----------
const listOpen = ref(false)
const thumbUrls = ref({})
const thumbLoading = ref(false)
const thumbLoaded = ref(false)
let thumbSeq = 0

const galleryItems = computed(() =>
  imageSiblings.value.map((item) => {
    const url = thumbUrls.value[item.id] || ''
    return {
      id: item.id,
      name: item.name || '',
      url,
      // 仅在后端缩略图请求进行中显示加载占位；没有缩略图或获取失败时列表直接显示图片图标
      pending: Boolean(item.has_thumbnail) && !url && thumbLoading.value,
    }
  }),
)

function resetGallery() {
  thumbSeq += 1
  listOpen.value = false
  thumbUrls.value = {}
  thumbLoading.value = false
  thumbLoaded.value = false
}

/**
 * 按需获取图片列表的缩略图地址：只请求后端缩略图接口（GET /files/thumbnails），
 * 没有缩略图（has_thumbnail 为假）或获取失败时列表项显示图片图标占位，
 * 不回退 preview-url 加载原图，避免一次展开瞬间拉取大量大图导致卡顿。
 */
async function loadGalleryThumbs() {
  if (thumbLoading.value) return
  const list = imageSiblings.value.filter((item) => item && item.kind === 'file')
  if (list.length < 2) return
  // 外部数据源（分享落地页）无登录态缩略图接口：列表项直接显示图片图标占位
  if (props.source) {
    thumbLoaded.value = true
    return
  }
  const thumbIds = list
    .filter((item) => item.has_thumbnail && !thumbUrls.value[item.id])
    .map((item) => item.id)
  if (!thumbIds.length) {
    thumbLoaded.value = true
    return
  }
  const seq = ++thumbSeq
  thumbLoading.value = true
  try {
    const res = await getThumbnailUrls(thumbIds)
    if (seq !== thumbSeq) return
    const next = { ...thumbUrls.value }
    ;(res?.items || []).forEach((item) => {
      if (item?.file_id && item?.url) next[item.file_id] = item.url
    })
    thumbUrls.value = next
  } catch {
    // 批量缩略图获取失败：列表项保持图片图标占位，下次展开时会重试
  } finally {
    if (seq === thumbSeq) {
      thumbLoaded.value = true
      thumbLoading.value = false
    }
  }
}

function toggleList() {
  if (imageSiblings.value.length < 2) return
  listOpen.value = !listOpen.value
}

function selectGalleryImage(id) {
  const target = imageSiblings.value.find((item) => item.id === id)
  if (target) emit('navigate', target)
}

watch(listOpen, (open) => {
  if (open && props.open && isImage.value) loadGalleryThumbs()
})

watch(
  () => props.file?.id,
  () => {
    imageMeta.value = { width: 0, height: 0 }
  },
)

watch(
  () => props.open,
  () => {
    resetGallery()
  },
)

watch(
  () => props.images.map((item) => item.id).join(','),
  () => {
    if (!props.open) return
    resetGallery()
  },
)

function prevImage() {
  if (imageSiblings.value.length < 2) return
  const idx = (imageIndex.value - 1 + imageSiblings.value.length) % imageSiblings.value.length
  emit('navigate', imageSiblings.value[idx])
}

function nextImage() {
  if (imageSiblings.value.length < 2) return
  const idx = (imageIndex.value + 1) % imageSiblings.value.length
  emit('navigate', imageSiblings.value[idx])
}

function isEditableTarget(target) {
  if (!(target instanceof HTMLElement)) return false
  const tag = target.tagName
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || target.isContentEditable
}

function onKey(e) {
  if (!props.open) return
  if (editing.value && (e.ctrlKey || e.metaKey) && e.key?.toLowerCase() === 's') {
    e.preventDefault()
    saveEdit()
    return
  }
  if (isEditableTarget(e.target)) return
  if (e.key === 'Escape') {
    e.preventDefault()
    if (editing.value) {
      cancelEdit()
    } else {
      requestClose()
    }
  } else if (e.key === 'ArrowLeft') {
    e.preventDefault()
    prevImage()
  } else if (e.key === 'ArrowRight') {
    e.preventDefault()
    nextImage()
  }
}

watch(
  () => [props.open, props.file?.id, props.file?.path],
  () => {
    resetEditState()
  },
)

watch(
  () => props.open,
  (open) => {
    document.body.style.overflow = open ? 'hidden' : ''
  },
  { immediate: true },
)

onMounted(() => window.addEventListener('keydown', onKey))
onBeforeUnmount(() => {
  thumbSeq += 1
  window.removeEventListener('keydown', onKey)
  document.body.style.overflow = ''
})
</script>

<template>
  <Teleport to="body">
    <Transition name="pv-fade">
      <div
        v-if="open && file"
        class="fixed inset-0 z-[80]"
        role="dialog"
        aria-modal="true"
        :aria-label="`预览 ${file.name}`"
      >
        <!-- 图片：全屏沉浸式灯箱 -->
        <div
          v-if="isImage"
          class="relative flex h-full w-full flex-col overflow-hidden bg-black/[0.65] text-white backdrop-blur-2xl backdrop-saturate-150"
        >
          <div
            class="pointer-events-none absolute inset-0 bg-[radial-gradient(ellipse_at_50%_42%,rgba(64,80,118,0.28),transparent_64%)]"
          ></div>

          <header
            class="pointer-events-none absolute inset-x-0 top-0 z-30 flex items-start gap-3 bg-gradient-to-b from-black/80 via-black/40 to-transparent px-3 pb-10 pt-3 sm:px-5 sm:pt-4"
          >
            <div class="pointer-events-auto flex min-w-0 flex-1 items-center gap-2.5">
              <span
                class="hidden h-9 w-9 shrink-0 items-center justify-center rounded-full bg-white/10 ring-1 ring-white/10 sm:flex"
              >
                <Icon name="photo" :size="17" class="text-white/85" />
              </span>
              <div class="min-w-0">
                <div class="truncate text-sm font-medium text-white/95" :title="file.name">
                  {{ file.name }}
                </div>
                <div
                  class="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] tabular-nums text-white/50"
                >
                  <span
                    v-if="imageSiblings.length > 1"
                    class="rounded-full bg-white/10 px-2 py-0.5 font-medium text-white/80"
                  >
                    {{ imageIndex + 1 }} / {{ imageSiblings.length }}
                  </span>
                  <span v-if="imageMeta.width">{{ imageMeta.width }} × {{ imageMeta.height }}</span>
                  <span v-if="file.size">{{ formatBytes(file.size) }}</span>
                </div>
              </div>
            </div>
            <div class="pointer-events-auto flex shrink-0 items-center gap-1.5">
              <button
                v-if="allowDownload"
                class="inline-flex h-9 cursor-pointer items-center gap-1.5 rounded-full border border-white/10 bg-white/10 px-3 text-xs font-medium text-white/90 backdrop-blur-md transition hover:bg-white/20 active:scale-95 sm:px-3.5"
                type="button"
                aria-label="下载"
                v-tooltip:bottom="'下载'"
                @click="emit('download', file)"
              >
                <Icon name="download" :size="15" />
                <span class="hidden sm:inline">下载</span>
              </button>
              <button
                class="flex h-9 w-9 cursor-pointer items-center justify-center rounded-full border border-white/10 bg-white/10 text-white/90 backdrop-blur-md transition hover:bg-white/20 active:scale-95"
                type="button"
                aria-label="关闭预览"
                v-tooltip:bottom="'关闭（Esc）'"
                @click="emit('close')"
              >
                <Icon name="x-mark" :size="18" />
              </button>
            </div>
          </header>

          <div class="relative z-10 min-h-0 flex-1">
            <PreviewRouter
              :file="file"
              :policy-id="policyId"
              :source="source"
              immersive
              :nav="imageSiblings.length > 1"
              :gallery="galleryItems"
              :active-id="file.id"
              :list-open="listOpen"
              @download="emit('download', $event)"
              @open-full="emit('close')"
              @prev="prevImage"
              @next="nextImage"
              @loaded="imageMeta = $event"
              @toggle-list="toggleList"
              @select="selectGalleryImage"
            />
          </div>
        </div>

        <!-- 其他类型：居中卡片弹窗 -->
        <div
          v-else
          class="absolute inset-0 flex items-center justify-center bg-black/80 p-2 backdrop-blur-sm sm:p-4"
          @click.self="requestClose"
        >
          <div
            class="flex h-[92vh] w-full max-w-6xl flex-col overflow-hidden rounded-box bg-base-100 shadow-2xl"
          >
            <div class="flex shrink-0 items-center gap-2 border-b border-base-300 px-3 py-2">
              <FileIcon :file="file" :size="20" />
              <div class="min-w-0 flex-1">
                <div class="flex items-center gap-2">
                  <span class="truncate text-sm font-medium" :title="file.name">{{
                    file.name
                  }}</span>
                  <span v-if="editing" class="badge badge-warning badge-sm shrink-0 font-normal">
                    编辑中
                  </span>
                </div>
              </div>
              <template v-if="editing">
                <button
                  class="btn btn-primary btn-sm cursor-pointer gap-1"
                  type="button"
                  title="保存（Ctrl+S）"
                  aria-label="保存"
                  :disabled="savingEdit"
                  @click="saveEdit"
                >
                  <span v-if="savingEdit" class="loading loading-spinner loading-xs"></span>
                  <Icon v-else name="save" :size="16" />
                  <span class="hidden sm:inline">保存</span>
                </button>
                <button
                  class="btn btn-ghost btn-sm cursor-pointer"
                  type="button"
                  title="取消编辑"
                  :disabled="savingEdit"
                  @click="cancelEdit"
                >
                  取消
                </button>
              </template>
              <button
                v-else-if="isArchive && allowEdit && !isMount"
                class="btn btn-primary btn-sm cursor-pointer gap-1"
                type="button"
                title="解压到网盘"
                aria-label="解压"
                :disabled="savingEdit"
                @click="openExtract"
              >
                <Icon name="archive" :size="16" />
                <span class="hidden sm:inline">解压</span>
              </button>
              <button
                v-else-if="canEdit"
                class="btn btn-ghost btn-sm cursor-pointer gap-1"
                type="button"
                title="编辑"
                aria-label="编辑"
                @click="startEdit"
              >
                <Icon name="edit" :size="16" />
                <span class="hidden sm:inline">编辑</span>
              </button>
              <button
                v-if="allowDownload"
                class="btn btn-ghost btn-sm cursor-pointer gap-1"
                type="button"
                title="下载"
                @click="emit('download', file)"
              >
                <Icon name="download" :size="16" />
                <span class="hidden sm:inline">下载</span>
              </button>
              <button
                class="btn btn-ghost btn-sm btn-square cursor-pointer"
                type="button"
                title="关闭（Esc）"
                aria-label="关闭预览"
                :disabled="savingEdit"
                @click="requestClose"
              >
                <Icon name="x-mark" :size="18" />
              </button>
            </div>
            <div class="flex min-h-0 flex-1 flex-col overflow-hidden bg-base-200 p-3">
              <PreviewRouter
                ref="routerRef"
                :file="file"
                :policy-id="policyId"
                :source="source"
                :editing="editing"
                :allow-extract="allowEdit && !isMount"
                @download="emit('download', $event)"
                @open-full="requestClose"
                @state="onPreviewState"
                @extract="openExtract"
              />
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
  <ArchiveExtractDialog
    :open="extractOpen"
    :file="file"
    @cancel="extractOpen = false"
    @done="onExtractDone"
  />
</template>

<style scoped>
.pv-fade-enter-active,
.pv-fade-leave-active {
  transition: opacity 0.2s ease;
}

.pv-fade-enter-from,
.pv-fade-leave-to {
  opacity: 0;
}
</style>
