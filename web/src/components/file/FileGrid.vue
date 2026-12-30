<script setup>
import { onBeforeUnmount, ref, watch } from 'vue'
import { getPreviewUrl, getThumbnailUrls } from '@/api/files'
import FileIcon from '@/components/common/FileIcon.vue'
import Icon from '@/components/common/Icon.vue'
import TagBadge from '@/components/file/TagBadge.vue'
import { formatBytes, formatDateTime } from '@/utils/format'

/**
 * 网格视图（docs/05 §5.3）：文件夹按需显示封面原图；
 * 文件（图片缩略图 / 后续视频封面）若 has_thumbnail 为真则显示缩略图（≤50KB，与源文件同目录保存），否则显示类型图标。
 */
const props = defineProps({
  items: { type: Array, default: () => [] },
  selectedIds: { type: Array, default: () => [] },
  loading: { type: Boolean, default: false },
  mode: { type: String, default: 'dir' },
})

const emit = defineEmits([
  'open',
  'select',
  'toggle',
  'context',
  'toggle-star',
  'drop-target',
  'navigate',
  'download',
])

const previewMap = ref({})
const brokenMap = ref({})
const thumbMap = ref({})
const thumbBroken = ref({})
let disposed = false

async function loadPreviews() {
  if (props.mode === 'trash') return
  const targets = []
  const thumbIds = []
  props.items.forEach((file) => {
    if (file.kind === 'dir' && file.cover_file_id) {
      targets.push({ key: previewKey(file), fileId: file.cover_file_id })
    }
    if (file.kind === 'file' && file.has_thumbnail) {
      if (!(file.id in thumbMap.value) && !thumbBroken.value[file.id]) thumbIds.push(file.id)
    }
  })
  const jobs = []
  const pending = targets.filter((t) => !(t.key in previewMap.value) && !brokenMap.value[t.key])
  if (pending.length) {
    jobs.push(
      Promise.allSettled(
        pending.map(async (t) => {
          try {
            const meta = await getPreviewUrl(t.fileId)
            if (disposed) return
            if (meta?.supported && meta.url) {
              previewMap.value = { ...previewMap.value, [t.key]: meta.url }
            } else {
              brokenMap.value = { ...brokenMap.value, [t.key]: true }
            }
          } catch {
            if (!disposed) brokenMap.value = { ...brokenMap.value, [t.key]: true }
          }
        }),
      ),
    )
  }
  if (thumbIds.length) {
    jobs.push(
      (async () => {
        try {
          const res = await getThumbnailUrls(thumbIds)
          if (disposed) return
          const next = { ...thumbMap.value }
          ;(res?.items || []).forEach((item) => {
            if (item?.file_id && item?.url) next[item.file_id] = item.url
          })
          thumbMap.value = next
        } catch {
          // 获取失败时回退为文件类型图标
        }
      })(),
    )
  }
  await Promise.allSettled(jobs)
}

watch(() => [props.items, props.mode], loadPreviews, { immediate: true })
onBeforeUnmount(() => {
  disposed = true
})

function isSelected(id) {
  return props.selectedIds.includes(id)
}

function previewKey(file) {
  return `c-${file.id}-${file.cover_file_id || 0}`
}

function cardImage(file) {
  if (file.kind === 'dir') {
    const key = previewKey(file)
    if (brokenMap.value[key]) return ''
    return previewMap.value[key] || ''
  }
  if (thumbBroken.value[file.id]) return ''
  return thumbMap.value[file.id] || ''
}

function onImageError(file) {
  if (file.kind === 'dir') {
    brokenMap.value = { ...brokenMap.value, [previewKey(file)]: true }
  } else {
    thumbBroken.value = { ...thumbBroken.value, [file.id]: true }
  }
}

function onDragStart(e, file) {
  if (props.mode === 'trash' || file.kind !== 'file') return
  e.dataTransfer.effectAllowed = 'move'
  e.dataTransfer.setData('application/x-panlite-move', JSON.stringify([file.id]))
  e.dataTransfer.setData('text/plain', file.name)
}

function onDrop(e, folder) {
  const raw = e.dataTransfer?.getData('application/x-panlite-move')
  if (!raw) return
  try {
    const ids = JSON.parse(raw)
    if (Array.isArray(ids) && ids.length) emit('drop-target', folder, ids)
  } catch {
    // ignore
  }
}
</script>

<template>
  <div class="min-h-0 flex-1 overflow-auto p-3">
    <div
      v-if="loading && !items.length"
      class="flex justify-center py-12 text-sm text-base-content/50"
    >
      <span class="loading loading-spinner loading-sm mr-2"></span>
      加载中…
    </div>
    <div
      v-else-if="!items.length"
      class="flex flex-col items-center gap-2 py-14 text-sm text-base-content/50"
    >
      <Icon name="folder" :size="40" class="text-base-content/30" />
      <span>{{ mode === 'trash' ? '回收站是空的' : '这里还没有文件' }}</span>
    </div>
    <div
      v-else
      class="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-5 2xl:grid-cols-6"
    >
      <div
        v-for="(file, index) in items"
        :key="file.id"
        class="group relative flex cursor-pointer flex-col overflow-hidden rounded-box border bg-base-100 transition-all hover:-translate-y-0.5 hover:shadow-md"
        :class="isSelected(file.id) ? 'border-primary ring-2 ring-primary/30' : 'border-base-300'"
        :draggable="mode !== 'trash' && file.kind === 'file'"
        @dragstart="onDragStart($event, file)"
        @dragover.prevent
        @drop.prevent="file.kind === 'dir' && mode !== 'trash' ? onDrop($event, file) : null"
        @click="emit('select', file.id, index, $event)"
        @contextmenu.prevent="emit('context', file, $event)"
      >
        <div class="relative flex h-28 items-center justify-center overflow-hidden bg-base-200">
          <img
            v-if="cardImage(file)"
            :src="cardImage(file)"
            :alt="file.name"
            class="h-full w-full object-cover transition-transform duration-300 group-hover:scale-105"
            loading="lazy"
            draggable="false"
            @error="onImageError(file)"
          />
          <FileIcon v-else :file="file" :size="40" />
          <input
            type="checkbox"
            class="checkbox checkbox-xs absolute left-2 top-2 z-10"
            :checked="isSelected(file.id)"
            :aria-label="`选择 ${file.name}`"
            @click.stop="emit('toggle', file.id)"
          />
          <button
            v-if="mode !== 'trash'"
            type="button"
            class="absolute right-2 top-2 z-10 rounded-full bg-base-100/80 p-1 shadow-sm hover:bg-base-100"
            :aria-label="file.is_starred ? '取消收藏' : '收藏'"
            :title="file.is_starred ? '取消收藏' : '收藏'"
            @click.stop="emit('toggle-star', file)"
          >
            <Icon
              name="star"
              :size="14"
              :class="file.is_starred ? 'fill-warning text-warning' : 'text-base-content/40'"
            />
          </button>
          <span
            v-if="file.kind === 'dir' && file.cover_file_id"
            class="badge badge-xs absolute bottom-1.5 left-1.5 border-none bg-base-100/80 text-[10px]"
          >
            封面
          </span>
          <span
            v-if="file.is_privacy || file.privacy_locked"
            class="badge badge-xs absolute bottom-1.5 right-1.5 z-10 gap-1 border-none bg-base-100/85 text-[10px]"
            :class="file.privacy_locked ? 'text-warning' : 'text-success'"
          >
            <Icon :name="file.privacy_locked ? 'lock' : 'unlock'" :size="10" />
            隐私空间
          </span>
        </div>

        <div class="min-w-0 p-2">
          <div class="flex items-center gap-1">
            <FileIcon :file="file" :size="15" />
            <button
              type="button"
              class="min-w-0 flex-1 truncate text-left text-sm font-medium"
              :title="file.name"
              @click.stop="emit('open', file)"
            >
              {{ file.name }}
            </button>
          </div>
          <div v-if="file.tags?.length" class="mt-1 flex flex-wrap gap-1">
            <TagBadge v-for="tag in file.tags.slice(0, 2)" :key="tag.id" :tag="tag" />
            <span v-if="file.tags.length > 2" class="text-[10px] text-base-content/50">
              +{{ file.tags.length - 2 }}
            </span>
          </div>
          <div
            class="mt-1 flex items-center justify-between gap-1 text-[11px] text-base-content/50"
          >
            <span class="truncate">
              {{
                file.kind === 'dir'
                  ? formatDateTime(file.updated_at, 'YYYY-MM-DD')
                  : formatBytes(file.size)
              }}
            </span>
            <button
              v-if="file.kind === 'file' && mode !== 'trash'"
              type="button"
              class="rounded p-0.5 hover:bg-base-200"
              title="下载"
              aria-label="下载"
              @click.stop="emit('download', file)"
            >
              <Icon name="download" :size="13" />
            </button>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
