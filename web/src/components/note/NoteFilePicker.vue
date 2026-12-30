<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import FileIcon from '@/components/common/FileIcon.vue'
import { listFiles, searchFiles } from '@/api/files'
import { formatBytes } from '@/utils/format'
import { useToastStore } from '@/stores/toast'

/**
 * 便签「从网盘引入文件」选择器（参考 Nextcloud 附件选择：浏览目录 + 搜索 + 多选后插入）。
 * - 目录浏览：显示文件夹与文件，可逐级进入 / 面包屑返回，大目录支持「加载更多」；
 * - 搜索：跨目录按文件名 / 备注 / 标签检索文件，结果展示所在路径；
 * - 选择：点击文件多选，已选列表跨目录保留；确认后由父组件生成 Markdown 并插入编辑器；
 * - 隐私空间（含锁定或已解锁的隐私目录）不允许进入与引入，避免稳定签名链接绕过隐私门禁。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  /** 父组件正在生成引用 / 插入编辑器时禁用重复提交 */
  loading: { type: Boolean, default: false },
})

const emit = defineEmits(['cancel', 'confirm'])

const toast = useToastStore()

const PAGE_SIZE = 100
const SEARCH_PAGE_SIZE = 100

const folderId = ref(0)
const breadcrumbs = ref([])
const items = ref([])
const total = ref(0)
const page = ref(1)
const loadingList = ref(false)
const loadingMore = ref(false)
const listError = ref('')

const keyword = ref('')
const activeKeyword = ref('')
const searchResults = ref([])
const searchTotal = ref(0)
const loadingSearch = ref(false)
const searchError = ref('')

const selected = ref([])
const searchInput = ref(null)

let listSeq = 0
let searchSeq = 0
let searchTimer = null

const searching = computed(() => Boolean(activeKeyword.value))
const visibleItems = computed(() => (searching.value ? searchResults.value : items.value))
const listBusy = computed(() => (searching.value ? loadingSearch.value : loadingList.value))
const currentError = computed(() => (searching.value ? searchError.value : listError.value))
const selectedIds = computed(() => new Set(selected.value.map((item) => item.id)))
const selectedNames = computed(() => selected.value.map((item) => item.name).join('、'))
const hasMore = computed(() => !searching.value && items.value.length < total.value)

function isPrivacyFolder(item) {
  return Boolean(item?.is_privacy || item?.privacy_locked)
}

function isSelected(file) {
  return selectedIds.value.has(file.id)
}

function toggleFile(file) {
  const idx = selected.value.findIndex((item) => item.id === file.id)
  if (idx >= 0) {
    selected.value.splice(idx, 1)
  } else {
    selected.value.push({
      id: file.id,
      name: file.name,
      size: file.size,
      mime_type: file.mime_type,
      kind: file.kind,
    })
  }
}

function clearSelection() {
  selected.value = []
}

function resetState() {
  listSeq += 1
  searchSeq += 1
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
  folderId.value = 0
  breadcrumbs.value = []
  items.value = []
  total.value = 0
  page.value = 1
  loadingList.value = false
  loadingMore.value = false
  listError.value = ''
  keyword.value = ''
  activeKeyword.value = ''
  searchResults.value = []
  searchTotal.value = 0
  loadingSearch.value = false
  searchError.value = ''
  selected.value = []
}

async function loadFolder(id = 0, { append = false } = {}) {
  const seq = ++listSeq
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
    if (seq !== listSeq || !props.open) return
    breadcrumbs.value = res?.breadcrumbs || []
    folderId.value = append ? folderId.value : Number(res?.parent?.id || id) || 0
    const list = res?.items || []
    items.value = append ? [...items.value, ...list] : list
    total.value = Number(res?.total || 0)
    page.value = Number(res?.page || targetPage) || targetPage
  } catch (err) {
    if (seq !== listSeq) return
    listError.value = err?.message || '加载文件列表失败'
    if (!append) {
      items.value = []
      total.value = 0
      breadcrumbs.value = []
    }
  } finally {
    if (seq === listSeq) {
      loadingList.value = false
      loadingMore.value = false
    }
  }
}

function reloadBrowse() {
  loadFolder(folderId.value)
}

function loadMore() {
  if (loadingMore.value || loadingList.value || !hasMore.value) return
  loadFolder(folderId.value, { append: true })
}

function enterFolder(item) {
  if (item.is_privacy || item.privacy_locked) {
    toast.info('隐私空间内的文件不支持引入便签')
    return
  }
  keyword.value = ''
  activeKeyword.value = ''
  loadFolder(item.id)
}

function goCrumb(id) {
  if (Number(id) === folderId.value && items.value.length) return
  loadFolder(id)
}

async function runSearch(rawKeyword) {
  const kw = String(rawKeyword || '').trim()
  if (!kw) {
    clearSearch()
    return
  }
  const seq = ++searchSeq
  activeKeyword.value = kw
  loadingSearch.value = true
  searchError.value = ''
  try {
    const res = await searchFiles({
      keyword: kw,
      kind: 'file',
      page: 1,
      page_size: SEARCH_PAGE_SIZE,
      sort: 'name',
      order: 'asc',
    })
    if (seq !== searchSeq || !props.open) return
    searchResults.value = res?.items || []
    searchTotal.value = Number(res?.total || 0)
  } catch (err) {
    if (seq !== searchSeq) return
    searchError.value = err?.message || '搜索失败'
    searchResults.value = []
    searchTotal.value = 0
  } finally {
    if (seq === searchSeq) loadingSearch.value = false
  }
}

function onKeywordInput() {
  if (searchTimer) clearTimeout(searchTimer)
  const kw = keyword.value.trim()
  if (!kw) {
    clearSearch()
    return
  }
  searchTimer = setTimeout(() => {
    searchTimer = null
    runSearch(kw)
  }, 320)
}

function submitSearch() {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
  runSearch(keyword.value)
}

function clearSearch() {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
  searchSeq += 1
  keyword.value = ''
  activeKeyword.value = ''
  searchResults.value = []
  searchTotal.value = 0
  loadingSearch.value = false
  searchError.value = ''
}

function reloadCurrent() {
  if (searching.value) runSearch(activeKeyword.value)
  else reloadBrowse()
}

function searchPath(item) {
  const crumbs = Array.isArray(item?.breadcrumbs) ? item.breadcrumbs : []
  return crumbs.map((crumb) => crumb.name).join(' / ')
}

function close() {
  if (props.loading) return
  emit('cancel')
}

function onBackdrop() {
  close()
}

function confirm() {
  if (!selected.value.length || props.loading) return
  emit(
    'confirm',
    selected.value.map((item) => item.id),
  )
}

function onKeydown(e) {
  if (!props.open) return
  if (e.key === 'Escape') {
    e.stopPropagation()
    close()
  }
}

watch(
  () => props.open,
  async (open) => {
    if (open) {
      resetState()
      loadFolder(0)
      await nextTick()
      searchInput.value?.focus?.()
    } else {
      resetState()
    }
  },
)

onMounted(() => window.addEventListener('keydown', onKeydown))
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  if (searchTimer) clearTimeout(searchTimer)
})
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-3"
      role="dialog"
      aria-modal="true"
      aria-label="从网盘引入文件"
      @click.self="onBackdrop"
    >
      <div class="flex w-full max-w-2xl flex-col overflow-hidden rounded-box bg-base-100 shadow-xl">
        <!-- 头部 -->
        <div class="flex shrink-0 items-center gap-2.5 border-b border-base-300 px-4 py-3">
          <span
            class="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary"
          >
            <Icon name="paperclip" :size="17" />
          </span>
          <div class="min-w-0 flex-1">
            <h3 class="truncate text-sm font-semibold">从网盘引入文件</h3>
            <p class="truncate text-[11px] text-base-content/50">
              图片将内联显示，其他文件以链接插入便签 · 隐私空间文件不支持引入
            </p>
          </div>
          <button
            class="btn btn-ghost btn-sm btn-square"
            type="button"
            aria-label="关闭"
            title="关闭"
            @click="close"
          >
            <Icon name="x-mark" :size="18" />
          </button>
        </div>

        <!-- 搜索 + 路径 -->
        <div class="shrink-0 space-y-2 border-b border-base-200 px-4 py-2.5">
          <label
            class="flex h-9 w-full items-center gap-2 rounded-field border border-base-300 bg-base-100 px-2.5 focus-within:border-primary"
          >
            <Icon name="search" :size="15" class="text-base-content/40" />
            <input
              ref="searchInput"
              v-model="keyword"
              type="search"
              class="min-w-0 grow bg-transparent text-sm outline-none"
              placeholder="搜索网盘中的文件…"
              aria-label="搜索网盘文件"
              @input="onKeywordInput"
              @keydown.enter.prevent="submitSearch"
            />
            <button
              v-if="keyword"
              type="button"
              class="btn btn-ghost btn-xs btn-square"
              aria-label="清空搜索"
              title="清空搜索"
              @click="clearSearch"
            >
              <Icon name="x-mark" :size="14" />
            </button>
          </label>

          <nav
            v-if="!searching"
            class="flex min-h-6 items-center gap-0.5 overflow-x-auto text-xs text-base-content/65"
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
          <p v-else class="flex min-h-6 items-center text-xs text-base-content/60">
            搜索「{{ activeKeyword }}」：共 {{ searchTotal }} 个文件
          </p>
        </div>

        <!-- 列表 -->
        <div class="h-72 min-h-0 overflow-y-auto px-2 py-2 sm:h-80">
          <div
            v-if="listBusy"
            class="flex h-full items-center justify-center gap-2 text-sm text-base-content/55"
          >
            <span class="loading loading-spinner loading-sm"></span>
            加载中…
          </div>
          <div
            v-else-if="currentError"
            class="flex h-full flex-col items-center justify-center gap-2 px-4 text-center text-sm text-error"
          >
            <Icon name="exclamation" :size="20" />
            <span>{{ currentError }}</span>
            <button class="btn btn-ghost btn-xs" type="button" @click="reloadCurrent">重试</button>
          </div>
          <div
            v-else-if="!visibleItems.length"
            class="flex h-full flex-col items-center justify-center gap-2 text-sm text-base-content/50"
          >
            <Icon name="folder" :size="26" class="opacity-50" />
            <span>{{ searching ? '没有找到匹配的文件' : '当前文件夹为空' }}</span>
          </div>
          <template v-else>
            <ul class="space-y-0.5">
              <li v-for="item in visibleItems" :key="`${item.kind}-${item.id}`">
                <!-- 文件夹 -->
                <button
                  v-if="item.kind === 'dir'"
                  type="button"
                  class="flex w-full items-center gap-2.5 rounded-field px-2 py-2 text-left text-sm"
                  :class="
                    isPrivacyFolder(item)
                      ? 'cursor-not-allowed opacity-55'
                      : 'hover:bg-base-200 focus-visible:bg-base-200 focus-visible:outline-none'
                  "
                  :title="
                    isPrivacyFolder(item)
                      ? '隐私空间内的文件不支持引入便签'
                      : `打开文件夹 ${item.name}`
                  "
                  @click="enterFolder(item)"
                >
                  <span class="flex h-5 w-5 shrink-0 items-center justify-center">
                    <Icon
                      :name="isPrivacyFolder(item) ? 'lock' : 'folder'"
                      :size="18"
                      :class="isPrivacyFolder(item) ? 'text-base-content/50' : 'text-warning'"
                    />
                  </span>
                  <span class="min-w-0 flex-1 truncate">{{ item.name }}</span>
                  <span
                    v-if="isPrivacyFolder(item)"
                    class="shrink-0 text-[11px] text-base-content/45"
                  >
                    隐私空间
                  </span>
                  <Icon
                    v-else
                    name="chevron-right"
                    :size="15"
                    class="shrink-0 text-base-content/35"
                  />
                </button>
                <!-- 文件 -->
                <label
                  v-else
                  class="flex cursor-pointer items-center gap-2.5 rounded-field px-2 py-2 text-sm transition-colors"
                  :class="isSelected(item) ? 'bg-primary/10' : 'hover:bg-base-200'"
                >
                  <input
                    type="checkbox"
                    class="checkbox checkbox-primary checkbox-sm shrink-0"
                    :checked="isSelected(item)"
                    @change="toggleFile(item)"
                  />
                  <FileIcon :file="item" :size="18" />
                  <span class="min-w-0 flex-1">
                    <span class="block truncate">{{ item.name }}</span>
                    <span
                      v-if="searching && searchPath(item)"
                      class="block truncate text-[11px] text-base-content/45"
                    >
                      {{ searchPath(item) }}
                    </span>
                  </span>
                  <span class="shrink-0 text-xs text-base-content/45 tabular-nums">
                    {{ formatBytes(item.size || 0) }}
                  </span>
                </label>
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

        <!-- 底部：已选摘要 + 操作 -->
        <div
          class="flex shrink-0 flex-wrap items-center gap-2 border-t border-base-300 bg-base-200/30 px-4 py-3"
        >
          <div class="min-w-0 flex-1 text-xs text-base-content/65">
            <template v-if="selected.length">
              <span>
                已选 <span class="font-semibold text-primary">{{ selected.length }}</span> 个文件
              </span>
              <button
                type="button"
                class="btn btn-link btn-xs h-auto min-h-0 px-1.5 py-0 text-base-content/50"
                @click="clearSelection"
              >
                清空
              </button>
              <div class="mt-0.5 truncate text-base-content/45" :title="selectedNames">
                {{ selectedNames }}
              </div>
            </template>
            <template v-else>点击文件进行选择，支持跨目录多选</template>
          </div>
          <button type="button" class="btn btn-ghost btn-sm" :disabled="loading" @click="close">
            取消
          </button>
          <button
            type="button"
            class="btn btn-primary btn-sm gap-1.5"
            :disabled="!selected.length || loading"
            @click="confirm"
          >
            <span v-if="loading" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="paperclip" :size="14" />
            插入便签{{ selected.length ? `（${selected.length}）` : '' }}
          </button>
        </div>
      </div>
    </div>
  </Teleport>
</template>
