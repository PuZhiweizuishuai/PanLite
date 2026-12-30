<script setup>
import FileIcon from '@/components/common/FileIcon.vue'
import Icon from '@/components/common/Icon.vue'
import TagBadge from '@/components/file/TagBadge.vue'
import { fileTypeLabel } from '@/utils/fileType'
import { formatBytes, formatDateTime } from '@/utils/format'

/**
 * 列表视图（docs/05 §5.3）：名称（图标 / 收藏标记 / 位置面包屑）/ 标签 / 大小 / 修改时间 / 操作。
 */
const props = defineProps({
  items: { type: Array, default: () => [] },
  selectedIds: { type: Array, default: () => [] },
  loading: { type: Boolean, default: false },
  mode: { type: String, default: 'dir' },
  sort: { type: String, default: 'name' },
  order: { type: String, default: 'asc' },
})

const emit = defineEmits([
  'open',
  'select',
  'toggle',
  'context',
  'toggle-star',
  'drop-target',
  'navigate',
  'sort-change',
  'download',
])

function isSelected(id) {
  return props.selectedIds.includes(id)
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

function sortBy(field) {
  if (props.mode === 'trash' || props.mode === 'recent') return
  const nextOrder = props.sort === field && props.order === 'asc' ? 'desc' : 'asc'
  emit('sort-change', { sort: field, order: nextOrder })
}

function copySize(file) {
  if (file.kind === 'dir') {
    return '-'
  }
  return formatBytes(file.size)
}
</script>

<template>
  <div class="min-h-0 flex-1 overflow-auto">
    <table class="table table-sm table-pin-rows">
      <thead class="bg-base-100 text-xs text-base-content/60">
        <tr>
          <th class="w-8"></th>
          <th>
            <button
              type="button"
              class="inline-flex items-center gap-1 font-medium"
              :class="sort === 'name' ? 'text-primary' : ''"
              @click="sortBy('name')"
            >
              名称
              <Icon
                v-if="sort === 'name' && mode !== 'trash' && mode !== 'recent'"
                :name="order === 'asc' ? 'chevron-down' : 'chevron-right'"
                :size="12"
              />
            </button>
          </th>
          <th class="hidden md:table-cell">标签</th>
          <th class="w-24">
            <button
              type="button"
              class="inline-flex items-center gap-1 font-medium"
              :class="sort === 'size' ? 'text-primary' : ''"
              @click="sortBy('size')"
            >
              大小
            </button>
          </th>
          <th class="hidden w-40 sm:table-cell">
            <button
              type="button"
              class="inline-flex items-center gap-1 font-medium"
              :class="sort === 'updated_at' ? 'text-primary' : ''"
              @click="sortBy('updated_at')"
            >
              修改时间
            </button>
          </th>
          <th class="w-24 text-right">操作</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="loading && !items.length">
          <td colspan="6" class="py-10 text-center text-sm text-base-content/50">
            <span class="loading loading-spinner loading-sm mr-2 align-middle"></span>
            加载中…
          </td>
        </tr>
        <tr v-else-if="!items.length">
          <td colspan="6" class="py-12 text-center text-sm text-base-content/50">
            <div class="flex flex-col items-center gap-2">
              <Icon name="folder" :size="34" class="text-base-content/30" />
              <span>{{ mode === 'trash' ? '回收站是空的' : '这里还没有文件' }}</span>
            </div>
          </td>
        </tr>
        <tr
          v-for="(file, index) in items"
          :key="file.id"
          class="group cursor-pointer transition-colors hover:bg-base-200/70"
          :class="{ 'bg-primary/5': isSelected(file.id) }"
          :draggable="mode !== 'trash' && file.kind === 'file'"
          @dragstart="onDragStart($event, file)"
          @dragover.prevent
          @drop.prevent="file.kind === 'dir' && mode !== 'trash' ? onDrop($event, file) : null"
          @click="emit('select', file.id, index, $event)"
          @contextmenu.prevent="emit('context', file, $event)"
        >
          <td class="w-8">
            <input
              type="checkbox"
              class="checkbox checkbox-xs"
              :checked="isSelected(file.id)"
              :aria-label="`选择 ${file.name}`"
              @click.stop="emit('toggle', file.id)"
            />
          </td>
          <td class="max-w-0">
            <div class="flex items-center gap-2">
              <FileIcon :file="file" :size="21" />
              <div class="min-w-0">
                <div class="flex items-center gap-1">
                  <button
                    type="button"
                    class="block max-w-full truncate text-left text-sm font-medium hover:underline"
                    :title="`${file.name}（${fileTypeLabel(file)}）`"
                    @click.stop="emit('open', file)"
                  >
                    {{ file.name }}
                  </button>
                  <span
                    v-if="file.is_privacy || file.privacy_locked"
                    class="shrink-0"
                    :title="
                      file.privacy_locked ? '隐私空间（已锁定，双击解锁）' : '隐私空间（已解锁）'
                    "
                  >
                    <Icon
                      :name="file.privacy_locked ? 'lock' : 'unlock'"
                      :size="14"
                      :class="file.privacy_locked ? 'text-warning' : 'text-success'"
                    />
                  </span>
                  <button
                    v-if="mode !== 'trash'"
                    type="button"
                    class="shrink-0 rounded p-0.5 hover:bg-base-300"
                    :aria-label="file.is_starred ? '取消收藏' : '收藏'"
                    :title="file.is_starred ? '取消收藏' : '收藏'"
                    @click.stop="emit('toggle-star', file)"
                  >
                    <Icon
                      name="star"
                      :size="14"
                      :class="
                        file.is_starred ? 'fill-warning text-warning' : 'text-base-content/30'
                      "
                    />
                  </button>
                </div>
                <div
                  v-if="file.breadcrumbs?.length && mode !== 'trash'"
                  class="flex items-center gap-0.5 text-xs text-base-content/45"
                >
                  <button
                    type="button"
                    class="truncate hover:underline"
                    :title="file.breadcrumbs.map((c) => c.name).join(' / ')"
                    @click.stop="emit('navigate', 0)"
                  >
                    全部文件
                  </button>
                  <template v-for="crumb in file.breadcrumbs" :key="crumb.id">
                    <span>/</span>
                    <button
                      type="button"
                      class="truncate hover:underline"
                      @click.stop="emit('navigate', crumb.id)"
                    >
                      {{ crumb.name }}
                    </button>
                  </template>
                </div>
              </div>
            </div>
          </td>
          <td class="hidden max-w-56 md:table-cell">
            <div v-if="file.tags?.length" class="flex flex-wrap gap-1">
              <TagBadge v-for="tag in file.tags.slice(0, 3)" :key="tag.id" :tag="tag" />
              <span v-if="file.tags.length > 3" class="text-xs text-base-content/50">
                +{{ file.tags.length - 3 }}
              </span>
            </div>
            <span v-else class="text-xs text-base-content/30">-</span>
          </td>
          <td class="whitespace-nowrap text-xs text-base-content/70">{{ copySize(file) }}</td>
          <td class="hidden whitespace-nowrap text-xs text-base-content/60 sm:table-cell">
            {{ formatDateTime(file.updated_at, 'YYYY-MM-DD HH:mm') }}
          </td>
          <td class="text-right">
            <div class="flex items-center justify-end gap-0.5">
              <button
                v-if="file.kind === 'file' && mode !== 'trash'"
                type="button"
                class="btn btn-ghost btn-xs btn-square"
                title="下载"
                aria-label="下载"
                @click.stop="emit('download', file)"
              >
                <Icon name="download" :size="15" />
              </button>
              <button
                type="button"
                class="btn btn-ghost btn-xs btn-square"
                title="更多操作"
                aria-label="更多操作"
                @click.stop="emit('context', file, $event)"
              >
                <Icon name="more" :size="16" />
              </button>
            </div>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
