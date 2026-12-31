<script setup>
import { computed, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import FileIcon from '@/components/common/FileIcon.vue'
import { listFiles } from '@/api/files'
import { formatBytes } from '@/utils/format'

/**
 * 「从我的文件上传」选择器：浏览「全部文件」VFS 目录并单选一个文件，
 * 确认后由父组件上传到当前挂载空间目录（保持原文件名，不覆盖同名文件）。
 * 隐私空间内的文件不提供选择，避免绕过隐私门禁。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  loading: { type: Boolean, default: false },
})

const emit = defineEmits(['cancel', 'confirm'])

const PAGE_SIZE = 100
const folderId = ref(0)
const breadcrumbs = ref([])
const items = ref([])
const total = ref(0)
const page = ref(1)
const loadingList = ref(false)
const loadingMore = ref(false)
const listError = ref('')
const selected = ref(null)
let seq = 0

const hasMore = computed(() => items.value.length < total.value)

function reset() {
  seq += 1
  folderId.value = 0
  breadcrumbs.value = []
  items.value = []
  total.value = 0
  page.value = 1
  loadingList.value = false
  loadingMore.value = false
  listError.value = ''
  selected.value = null
}

async function loadFolder(id = 0, { append = false } = {}) {
  const curSeq = ++seq
  const targetPage = append ? page.value + 1 : 1
  if (append) loadingMore.value = true
  else loadingList.value = true
  listError.value = ''
  try {
    const res = await listFiles({
      parent_id: id || undefined,
      page: targetPage,
      page_size: PAGE_SIZE,
      sort: 'name',
      order: 'asc',
    })
    if (curSeq !== seq || !props.open) return
    breadcrumbs.value = res?.breadcrumbs || []
    folderId.value = append ? folderId.value : Number(res?.parent?.id || id) || 0
    const list = res?.items || []
    items.value = append ? [...items.value, ...list] : list
    total.value = Number(res?.total || 0)
    page.value = Number(res?.page || targetPage) || targetPage
  } catch (err) {
    if (curSeq !== seq) return
    listError.value = err?.message || '加载文件列表失败'
    if (!append) {
      items.value = []
      total.value = 0
      breadcrumbs.value = []
    }
  } finally {
    if (curSeq === seq) {
      loadingList.value = false
      loadingMore.value = false
    }
  }
}

function isPrivacy(item) {
  return Boolean(item?.is_privacy || item?.privacy_locked)
}

function enterFolder(item) {
  if (isPrivacy(item)) return
  selected.value = null
  loadFolder(item.id)
}

function goCrumb(id) {
  selected.value = null
  loadFolder(id)
}

function selectFile(item) {
  if (item.kind !== 'file' || isPrivacy(item)) return
  selected.value = item
}

function loadMore() {
  if (loadingMore.value || loadingList.value || !hasMore.value) return
  loadFolder(folderId.value, { append: true })
}

function confirm() {
  if (!selected.value || props.loading) return
  emit('confirm', selected.value)
}

watch(
  () => props.open,
  (open) => {
    if (open) {
      reset()
      loadFolder(0)
    } else {
      reset()
    }
  },
)
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-3"
      role="dialog"
      aria-modal="true"
      aria-label="从我的文件选择要上传的文件"
    >
      <div class="flex w-full max-w-2xl flex-col overflow-hidden rounded-box bg-base-100 shadow-xl">
        <div class="flex shrink-0 items-center gap-2.5 border-b border-base-300 px-4 py-3">
          <span
            class="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary"
          >
            <Icon name="folder" :size="17" />
          </span>
          <div class="min-w-0 flex-1">
            <h3 class="truncate text-sm font-semibold">从我的文件选择文件</h3>
            <p class="truncate text-[11px] text-base-content/50">
              选择「全部文件」中的一个文件，上传到挂载空间当前目录（保持原文件名，不覆盖同名文件）
            </p>
          </div>
          <button
            class="btn btn-ghost btn-sm btn-square"
            type="button"
            aria-label="关闭"
            title="关闭"
            :disabled="loading"
            @click="emit('cancel')"
          >
            <Icon name="x-mark" :size="18" />
          </button>
        </div>

        <nav
          class="flex min-h-8 shrink-0 items-center gap-0.5 overflow-x-auto border-b border-base-200 px-4 py-1.5 text-xs text-base-content/65"
          aria-label="当前路径"
        >
          <button
            type="button"
            class="btn btn-ghost btn-xs h-6 min-h-0 shrink-0 gap-1 px-1.5"
            :class="folderId ? '' : 'font-semibold text-base-content'"
            @click="goCrumb(0)"
          >
            <Icon name="home" :size="13" />
            全部文件
          </button>
          <template v-for="crumb in breadcrumbs" :key="crumb.id">
            <Icon name="chevron-right" :size="12" class="shrink-0 text-base-content/35" />
            <button
              type="button"
              class="btn btn-ghost btn-xs h-6 min-h-0 max-w-44 shrink-0 px-1.5"
              :class="crumb.id === folderId ? 'font-semibold text-base-content' : ''"
              @click="goCrumb(crumb.id)"
            >
              <span class="truncate">{{ crumb.name }}</span>
            </button>
          </template>
        </nav>

        <div class="h-72 min-h-0 overflow-y-auto px-2 py-2 sm:h-80">
          <div
            v-if="loadingList"
            class="flex h-full items-center justify-center gap-2 text-sm text-base-content/55"
          >
            <span class="loading loading-spinner loading-sm"></span>
            加载中…
          </div>
          <div
            v-else-if="listError"
            class="flex h-full flex-col items-center justify-center gap-2 px-4 text-center text-sm text-error"
          >
            <Icon name="exclamation" :size="20" />
            <span>{{ listError }}</span>
            <button class="btn btn-ghost btn-xs" type="button" @click="loadFolder(folderId)">
              重试
            </button>
          </div>
          <div
            v-else-if="!items.length"
            class="flex h-full flex-col items-center justify-center gap-2 text-sm text-base-content/50"
          >
            <Icon name="folder" :size="26" class="opacity-50" />
            <span>当前文件夹为空</span>
          </div>
          <template v-else>
            <ul class="space-y-0.5">
              <li v-for="item in items" :key="`${item.kind}-${item.id}`">
                <button
                  v-if="item.kind === 'dir'"
                  type="button"
                  class="flex w-full items-center gap-2.5 rounded-field px-2 py-2 text-left text-sm"
                  :class="
                    isPrivacy(item)
                      ? 'cursor-not-allowed opacity-55'
                      : 'hover:bg-base-200 focus-visible:bg-base-200 focus-visible:outline-none'
                  "
                  :title="isPrivacy(item) ? '隐私空间内的文件不支持上传到挂载空间' : `打开文件夹 ${item.name}`"
                  @click="enterFolder(item)"
                >
                  <span class="flex h-5 w-5 shrink-0 items-center justify-center">
                    <Icon
                      :name="isPrivacy(item) ? 'lock' : 'folder'"
                      :size="18"
                      :class="isPrivacy(item) ? 'text-base-content/50' : 'text-warning'"
                    />
                  </span>
                  <span class="min-w-0 flex-1 truncate">{{ item.name }}</span>
                  <span v-if="isPrivacy(item)" class="shrink-0 text-[11px] text-base-content/45">
                    隐私空间
                  </span>
                  <Icon v-else name="chevron-right" :size="15" class="shrink-0 text-base-content/35" />
                </button>
                <button
                  v-else
                  type="button"
                  class="flex w-full items-center gap-2.5 rounded-field px-2 py-2 text-left text-sm transition-colors"
                  :class="
                    selected?.id === item.id
                      ? 'bg-primary/10 ring-1 ring-primary/40'
                      : 'hover:bg-base-200'
                  "
                  :title="`选择 ${item.name}`"
                  @click="selectFile(item)"
                >
                  <FileIcon :file="item" :size="18" />
                  <span class="min-w-0 flex-1 truncate">{{ item.name }}</span>
                  <span class="shrink-0 text-xs text-base-content/45 tabular-nums">
                    {{ formatBytes(item.size || 0) }}
                  </span>
                  <Icon
                    v-if="selected?.id === item.id"
                    name="check-circle"
                    :size="16"
                    class="shrink-0 text-primary"
                  />
                </button>
              </li>
            </ul>
            <div v-if="hasMore" class="mt-2 flex justify-center pb-1">
              <button
                type="button"
                class="btn btn-ghost btn-xs gap-1"
                :disabled="loadingMore"
                @click="loadMore"
              >
                <span v-if="loadingMore" class="loading loading-spinner loading-xs"></span>
                加载更多（已显示 {{ items.length }} / {{ total }}）
              </button>
            </div>
          </template>
        </div>

        <div
          class="flex shrink-0 flex-wrap items-center gap-2 border-t border-base-300 bg-base-200/30 px-4 py-3"
        >
          <div class="min-w-0 flex-1 text-xs text-base-content/65">
            <template v-if="selected">
              已选：
              <span class="font-medium text-base-content/85">{{ selected.name }}</span>
              <span class="ml-1 text-base-content/45">{{ formatBytes(selected.size || 0) }}</span>
            </template>
            <template v-else>点击文件进行选择</template>
          </div>
          <button
            type="button"
            class="btn btn-ghost btn-sm"
            :disabled="loading"
            @click="emit('cancel')"
          >
            取消
          </button>
          <button
            type="button"
            class="btn btn-primary btn-sm gap-1.5"
            :disabled="!selected || loading"
            @click="confirm"
          >
            <span v-if="loading" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="upload" :size="14" />
            {{ loading ? '正在上传…' : '上传到挂载空间' }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
