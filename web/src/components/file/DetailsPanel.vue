<script setup>
import { computed, ref, watch } from 'vue'
import { getFile, getPreviewUrl, listFiles, setFileTags, updateFile } from '@/api/files'
import FileIcon from '@/components/common/FileIcon.vue'
import Icon from '@/components/common/Icon.vue'
import TagBadge from '@/components/file/TagBadge.vue'
import TagPicker from '@/components/file/TagPicker.vue'
import PreviewRouter from '@/components/preview/PreviewRouter.vue'
import { useTagsStore } from '@/stores/tags'
import { useToastStore } from '@/stores/toast'
import { canPreview, fileTypeLabel, isPreviewImage } from '@/utils/fileType'
import { formatBytes, formatDateTime } from '@/utils/format'

/**
 * 文件详情侧栏（docs/05 §4.2）：预览 / 元数据 / 标签 / 备注 / 收藏 / 文件夹封面 / 操作。
 * 编辑后 emit('changed', 最新文件) 让列表同步刷新。
 */
const props = defineProps({
  file: { type: Object, default: null },
  writable: { type: Boolean, default: true },
})

const emit = defineEmits([
  'close',
  'changed',
  'download',
  'open-preview',
  'navigate',
  'share',
  'set-privacy',
  'unlock-privacy',
])

const tagsStore = useTagsStore()
const toast = useToastStore()

const detail = ref(null)
const editingTags = ref(false)
const selectedTagIds = ref([])
const savingTags = ref(false)
const editingRemark = ref(false)
const remarkText = ref('')
const savingRemark = ref(false)
const coverUrl = ref('')
const coverPickerOpen = ref(false)
const coverLoading = ref(false)
const coverImages = ref([])
const coverPreviews = ref({})
const busyStar = ref(false)
let loadSeq = 0

const current = computed(() => detail.value || props.file)
const availableTags = computed(() => tagsStore.items || [])

async function refreshDetail(id, base) {
  const seq = ++loadSeq
  try {
    const res = await getFile(id)
    if (seq !== loadSeq) return
    const merged = { ...(base || props.file || {}), ...res }
    if (!res.breadcrumbs?.length && base?.breadcrumbs?.length) merged.breadcrumbs = base.breadcrumbs
    detail.value = merged
  } catch {
    // 保留传入信息即可
  }
}

async function loadCoverPreview(file) {
  coverUrl.value = ''
  if (!file || file.kind !== 'dir' || !file.cover_file_id) return
  try {
    const meta = await getPreviewUrl(file.cover_file_id)
    if (current.value?.id === file.id && meta?.url) coverUrl.value = meta.url
  } catch {
    coverUrl.value = ''
  }
}

watch(
  () => props.file?.id,
  async (id) => {
    coverPickerOpen.value = false
    editingTags.value = false
    editingRemark.value = false
    coverImages.value = []
    coverPreviews.value = {}
    coverUrl.value = ''
    detail.value = props.file ? { ...props.file } : null
    if (!id || !props.file) return
    remarkText.value = props.file.remark || ''
    selectedTagIds.value = (props.file.tags || []).map((tag) => tag.id)
    if (props.writable) {
      tagsStore.load()
      await refreshDetail(id, props.file)
      const next = current.value
      remarkText.value = next?.remark || ''
      selectedTagIds.value = (next?.tags || []).map((tag) => tag.id)
      await loadCoverPreview(next)
    }
  },
  { immediate: true },
)

watch(
  () => props.file,
  (next) => {
    if (!next || next.id !== detail.value?.id) return
    // 列表刷新（如标签变更 / 收藏切换）后同步最新字段，保留已加载的面包屑
    detail.value = {
      ...detail.value,
      ...next,
      breadcrumbs: next.breadcrumbs?.length ? next.breadcrumbs : detail.value.breadcrumbs,
    }
    if (!editingRemark.value) remarkText.value = next.remark || ''
    if (!editingTags.value) selectedTagIds.value = (next.tags || []).map((tag) => tag.id)
    if (next.kind === 'dir') loadCoverPreview(detail.value)
  },
)

async function applyUpdate(payload, successMessage) {
  const id = current.value.id
  await updateFile(id, payload)
  await refreshDetail(id, current.value)
  emit('changed', current.value)
  if (successMessage) toast.success(successMessage)
}

async function toggleStar() {
  if (!props.writable || busyStar.value || !current.value) return
  busyStar.value = true
  try {
    const next = !current.value.is_starred
    await applyUpdate({ is_starred: next }, next ? '已加入收藏' : '已取消收藏')
  } catch (err) {
    toast.error(err?.message || '操作失败')
  } finally {
    busyStar.value = false
  }
}

function startEditTags() {
  selectedTagIds.value = (current.value?.tags || []).map((tag) => tag.id)
  editingTags.value = true
  tagsStore.load()
}

async function saveTags() {
  if (savingTags.value) return
  savingTags.value = true
  try {
    const res = await setFileTags(current.value.id, selectedTagIds.value)
    const nextTags = res.items || []
    detail.value = { ...current.value, tags: nextTags }
    editingTags.value = false
    emit('changed', current.value)
    await tagsStore.load(true)
    toast.success('标签已更新')
  } catch (err) {
    toast.error(err?.message || '保存标签失败')
  } finally {
    savingTags.value = false
  }
}

function startEditRemark() {
  remarkText.value = current.value?.remark || ''
  editingRemark.value = true
}

async function saveRemark() {
  if (savingRemark.value) return
  savingRemark.value = true
  try {
    await applyUpdate({ remark: remarkText.value.trim() }, '备注已保存')
    editingRemark.value = false
  } catch (err) {
    toast.error(err?.message || '保存备注失败')
  } finally {
    savingRemark.value = false
  }
}

async function toggleCoverPicker() {
  if (coverPickerOpen.value) {
    coverPickerOpen.value = false
    return
  }
  coverPickerOpen.value = true
  coverLoading.value = true
  try {
    const res = await listFiles({
      parent_id: current.value.id,
      kind: 'file',
      page_size: 100,
      sort: 'name',
      order: 'asc',
    })
    const images = (res.items || []).filter((item) => isPreviewImage(item))
    coverImages.value = images
    const map = {}
    await Promise.allSettled(
      images.slice(0, 24).map(async (img) => {
        try {
          const meta = await getPreviewUrl(img.id)
          if (meta?.url) map[img.id] = meta.url
        } catch {
          // ignore
        }
      }),
    )
    coverPreviews.value = map
  } catch (err) {
    toast.error(err?.message || '加载文件夹图片失败')
  } finally {
    coverLoading.value = false
  }
}

async function setCover(fileId) {
  try {
    await applyUpdate({ cover_file_id: fileId }, fileId ? '封面已更新' : '封面已移除')
    coverPickerOpen.value = false
    await loadCoverPreview(current.value)
  } catch (err) {
    toast.error(err?.message || '设置封面失败')
  }
}

function onTagCreated() {
  tagsStore.load(true)
}

async function onTagRemoved(tag) {
  if (!props.writable) return
  const nextIds = (current.value.tags || []).filter((t) => t.id !== tag.id).map((t) => t.id)
  try {
    const res = await setFileTags(current.value.id, nextIds)
    detail.value = { ...current.value, tags: res.items || [] }
    selectedTagIds.value = (res.items || []).map((t) => t.id)
    emit('changed', current.value)
    await tagsStore.load(true)
  } catch (err) {
    toast.error(err?.message || '移除标签失败')
  }
}

function navigateTo(id) {
  emit('navigate', id)
}
</script>

<template>
  <template v-if="current">
    <div class="fixed inset-0 z-30 bg-black/30 xl:hidden" @click="emit('close')"></div>
    <aside
      class="fixed inset-y-0 right-0 z-40 flex h-full w-80 max-w-[90vw] shrink-0 flex-col border-l border-base-300 bg-base-100 shadow-2xl xl:static xl:z-auto xl:shadow-none"
      aria-label="文件详情"
    >
      <!-- 头部 -->
      <div class="flex shrink-0 items-start gap-2 border-b border-base-300 px-3 py-2.5">
        <FileIcon :file="current" :size="22" class="mt-0.5" />
        <div class="min-w-0 flex-1">
          <h3 class="break-all text-sm font-semibold leading-snug">{{ current.name }}</h3>
          <p class="mt-0.5 text-xs text-base-content/50">{{ fileTypeLabel(current) }}</p>
          <span
            v-if="current.is_privacy || current.privacy_locked"
            class="badge badge-sm mt-1 gap-1"
            :class="current.privacy_locked ? 'badge-neutral' : 'badge-success'"
          >
            <Icon :name="current.privacy_locked ? 'lock' : 'unlock'" :size="11" />
            {{ current.privacy_locked ? '隐私空间 · 已锁定' : '隐私空间 · 已解锁' }}
          </span>
        </div>
        <button
          class="btn btn-ghost btn-xs btn-square"
          type="button"
          aria-label="关闭详情"
          title="关闭详情"
          @click="emit('close')"
        >
          <Icon name="x-mark" :size="16" />
        </button>
      </div>

      <div class="min-h-0 flex-1 space-y-4 overflow-y-auto p-3">
        <!-- 预览 -->
        <section v-if="writable && current.kind === 'file'">
          <PreviewRouter
            :file="current"
            compact
            @download="emit('download', current)"
            @open-full="emit('open-preview', current)"
          />
        </section>

        <!-- 文件夹封面 -->
        <section v-if="current.kind === 'dir'">
          <div class="mb-1.5 flex items-center justify-between">
            <h4 class="text-xs font-semibold uppercase tracking-wide text-base-content/50">封面</h4>
            <div v-if="writable" class="flex gap-1">
              <button
                v-if="current.cover_file_id"
                type="button"
                class="btn btn-ghost btn-xs"
                @click="setCover(0)"
              >
                移除封面
              </button>
              <button type="button" class="btn btn-ghost btn-xs gap-1" @click="toggleCoverPicker">
                <Icon name="photo" :size="13" />
                {{ coverPickerOpen ? '收起' : '选择封面' }}
              </button>
            </div>
          </div>
          <div
            class="flex h-28 items-center justify-center overflow-hidden rounded-box border border-base-300 bg-base-200"
          >
            <img
              v-if="coverUrl"
              :src="coverUrl"
              :alt="current.name"
              class="h-full w-full object-cover"
            />
            <div v-else class="flex flex-col items-center gap-1 text-base-content/40">
              <Icon name="folder" :size="34" class="text-warning" />
              <span class="text-xs">{{
                current.cover_file_id ? '封面加载中…' : '未设置封面'
              }}</span>
            </div>
          </div>
          <div
            v-if="writable && coverPickerOpen"
            class="mt-2 rounded-box border border-base-300 p-2"
          >
            <p class="mb-1.5 text-xs text-base-content/50">
              从当前文件夹内的图片选择（网格视图将显示封面原图）
            </p>
            <div
              v-if="coverLoading"
              class="flex items-center gap-2 py-2 text-xs text-base-content/50"
            >
              <span class="loading loading-spinner loading-xs"></span>
              加载中…
            </div>
            <p v-else-if="!coverImages.length" class="py-2 text-xs text-base-content/40">
              文件夹内没有可用作封面的图片
            </p>
            <div v-else class="grid max-h-44 grid-cols-3 gap-1.5 overflow-auto">
              <button
                v-for="img in coverImages"
                :key="img.id"
                type="button"
                class="relative aspect-square overflow-hidden rounded border-2 bg-base-200"
                :class="
                  current.cover_file_id === img.id
                    ? 'border-primary'
                    : 'border-transparent hover:border-base-300'
                "
                :title="img.name"
                @click="setCover(img.id)"
              >
                <img
                  v-if="coverPreviews[img.id]"
                  :src="coverPreviews[img.id]"
                  :alt="img.name"
                  class="h-full w-full object-cover"
                />
                <span v-else class="flex h-full items-center justify-center">
                  <Icon name="photo" :size="18" class="text-success" />
                </span>
              </button>
            </div>
          </div>
        </section>

        <!-- 快捷操作 -->
        <section v-if="writable || current.kind === 'file'" class="flex flex-wrap gap-1.5">
          <button
            v-if="writable && current.kind === 'file' && canPreview(current)"
            type="button"
            class="btn btn-primary btn-xs flex-1 gap-1"
            @click="emit('open-preview', current)"
          >
            <Icon name="eye" :size="14" />
            预览
          </button>
          <button
            v-if="writable && current.kind === 'file'"
            type="button"
            class="btn btn-outline btn-xs flex-1 gap-1"
            @click="emit('download', current)"
          >
            <Icon name="download" :size="14" />
            下载
          </button>
          <button
            v-if="writable && !current.is_privacy && !current.privacy_locked"
            type="button"
            class="btn btn-outline btn-xs flex-1 gap-1"
            @click="emit('share', current)"
          >
            <Icon name="share" :size="14" />
            分享
          </button>
          <button
            v-if="current.privacy_locked"
            type="button"
            class="btn btn-warning btn-xs flex-1 gap-1"
            @click="emit('unlock-privacy', current)"
          >
            <Icon name="unlock" :size="14" />
            解锁隐私空间
          </button>
          <button
            v-if="
              writable && current.kind === 'dir' && !current.is_privacy && !current.privacy_locked
            "
            type="button"
            class="btn btn-outline btn-xs flex-1 gap-1"
            @click="emit('set-privacy', current)"
          >
            <Icon name="lock" :size="14" />
            设为隐私空间
          </button>
          <button
            v-if="writable"
            type="button"
            class="btn btn-outline btn-xs flex-1 gap-1"
            :disabled="busyStar"
            @click="toggleStar"
          >
            <Icon
              name="star"
              :size="14"
              :class="current.is_starred ? 'fill-warning text-warning' : ''"
            />
            {{ current.is_starred ? '已收藏' : '收藏' }}
          </button>
        </section>

        <!-- 标签 -->
        <section v-if="writable">
          <div class="mb-1.5 flex items-center justify-between">
            <h4 class="text-xs font-semibold uppercase tracking-wide text-base-content/50">标签</h4>
            <button
              v-if="!editingTags"
              type="button"
              class="btn btn-ghost btn-xs gap-1"
              @click="startEditTags"
            >
              <Icon name="tag" :size="13" />
              编辑
            </button>
          </div>
          <div v-if="!editingTags" class="flex flex-wrap gap-1.5">
            <template v-if="current.tags?.length">
              <TagBadge
                v-for="tag in current.tags"
                :key="tag.id"
                :tag="tag"
                removable
                @remove="onTagRemoved"
              />
            </template>
            <span v-else class="text-xs text-base-content/40">未添加标签</span>
          </div>
          <div v-else class="space-y-2 rounded-box border border-base-300 p-2">
            <TagPicker
              v-model="selectedTagIds"
              :tags="availableTags"
              :disabled="savingTags"
              @created="onTagCreated"
            />
            <div class="flex justify-end gap-1">
              <button
                type="button"
                class="btn btn-ghost btn-xs"
                :disabled="savingTags"
                @click="editingTags = false"
              >
                取消
              </button>
              <button
                type="button"
                class="btn btn-primary btn-xs"
                :disabled="savingTags"
                @click="saveTags"
              >
                <span v-if="savingTags" class="loading loading-spinner loading-xs"></span>
                保存
              </button>
            </div>
          </div>
        </section>

        <!-- 备注 -->
        <section v-if="writable">
          <div class="mb-1.5 flex items-center justify-between">
            <h4 class="text-xs font-semibold uppercase tracking-wide text-base-content/50">备注</h4>
            <button
              v-if="!editingRemark"
              type="button"
              class="btn btn-ghost btn-xs gap-1"
              @click="startEditRemark"
            >
              <Icon name="edit" :size="13" />
              编辑
            </button>
          </div>
          <template v-if="!editingRemark">
            <p
              v-if="current.remark"
              class="whitespace-pre-wrap break-words rounded-box bg-base-200/60 p-2 text-xs leading-relaxed"
            >
              {{ current.remark }}
            </p>
            <p v-else class="text-xs text-base-content/40">暂无备注（备注支持全局搜索）</p>
          </template>
          <div v-else class="space-y-2">
            <textarea
              v-model="remarkText"
              class="textarea textarea-bordered w-full text-xs"
              rows="3"
              maxlength="500"
              placeholder="添加备注（最多 500 字，可被全局搜索匹配）"
            ></textarea>
            <div class="flex justify-end gap-1">
              <button
                type="button"
                class="btn btn-ghost btn-xs"
                :disabled="savingRemark"
                @click="editingRemark = false"
              >
                取消
              </button>
              <button
                type="button"
                class="btn btn-primary btn-xs"
                :disabled="savingRemark"
                @click="saveRemark"
              >
                <span v-if="savingRemark" class="loading loading-spinner loading-xs"></span>
                保存
              </button>
            </div>
          </div>
        </section>

        <!-- 元数据 -->
        <section>
          <h4 class="mb-1.5 text-xs font-semibold uppercase tracking-wide text-base-content/50">
            详细信息
          </h4>
          <dl class="space-y-1.5 text-xs">
            <div class="flex justify-between gap-2">
              <dt class="text-base-content/50">类型</dt>
              <dd class="text-right">{{ fileTypeLabel(current) }}</dd>
            </div>
            <div v-if="current.kind === 'file'" class="flex justify-between gap-2">
              <dt class="text-base-content/50">大小</dt>
              <dd>{{ formatBytes(current.size) }}</dd>
            </div>
            <div class="flex justify-between gap-2">
              <dt class="text-base-content/50">修改时间</dt>
              <dd>{{ formatDateTime(current.updated_at, 'YYYY-MM-DD HH:mm') }}</dd>
            </div>
            <div class="flex justify-between gap-2">
              <dt class="text-base-content/50">创建时间</dt>
              <dd>{{ formatDateTime(current.created_at, 'YYYY-MM-DD HH:mm') }}</dd>
            </div>
            <div v-if="current.last_accessed_at" class="flex justify-between gap-2">
              <dt class="text-base-content/50">最近访问</dt>
              <dd>{{ formatDateTime(current.last_accessed_at, 'YYYY-MM-DD HH:mm') }}</dd>
            </div>
            <div v-if="current.kind === 'file' && current.sha256" class="space-y-0.5">
              <dt class="text-base-content/50">SHA-256</dt>
              <dd class="break-all font-mono text-[10px] leading-snug">{{ current.sha256 }}</dd>
            </div>
            <div v-if="writable && current.breadcrumbs" class="space-y-1 pt-0.5">
              <dt class="text-base-content/50">所在位置</dt>
              <dd class="flex flex-wrap items-center gap-1">
                <button type="button" class="btn btn-ghost btn-xs h-6 px-1" @click="navigateTo(0)">
                  全部文件
                </button>
                <template v-for="crumb in current.breadcrumbs" :key="crumb.id">
                  <span class="text-base-content/30">/</span>
                  <button
                    type="button"
                    class="btn btn-ghost btn-xs h-6 max-w-28 truncate px-1"
                    :title="crumb.name"
                    @click="navigateTo(crumb.id)"
                  >
                    {{ crumb.name }}
                  </button>
                </template>
              </dd>
            </div>
          </dl>
        </section>
      </div>
    </aside>
  </template>
</template>
