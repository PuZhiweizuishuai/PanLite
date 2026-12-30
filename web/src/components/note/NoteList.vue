<script setup>
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import AppPagination from '@/components/common/AppPagination.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import NoteCard from '@/components/note/NoteCard.vue'
import { deleteNote, pinNote, purgeNotes, restoreNotes } from '@/api/notes'
import { useNoteStore } from '@/stores/notes'
import { useTagsStore } from '@/stores/tags'
import { useToastStore } from '@/stores/toast'
import { useUserStore } from '@/stores/user'

/**
 * 便签列表栏（docs/05 §5.1）：搜索 / 全部 / 置顶 / 回收站 / 标签筛选 / 新建 / 置顶 / 删除 / 恢复 / 彻底删除。
 */
const emit = defineEmits(['select'])
const store = useNoteStore()
const tagsStore = useTagsStore()
const toast = useToastStore()
const user = useUserStore()

const mode = ref('all') // all | pinned | trash
const searchInput = ref(store.keyword)
const creating = ref(false)
const trashSelected = ref([])
const confirm = ref({
  open: false,
  title: '',
  message: '',
  confirmText: '确认',
  danger: false,
  loading: false,
  action: null,
})

const canWrite = computed(() => user.hasPermission('note:write'))
const totalPages = computed(() => Math.max(1, Math.ceil(store.total / (store.pageSize || 50))))
const filterTags = computed(() => tagsStore.items || [])

let searchTimer = null

function onSearchInput() {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    searchTimer = null
    store.keyword = searchInput.value
    if (mode.value !== 'trash') store.fetchList(true)
  }, 320)
}

function submitSearch() {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = null
  store.keyword = searchInput.value
  if (mode.value !== 'trash') store.fetchList(true)
}

function clearSearch() {
  searchInput.value = ''
  submitSearch()
}

function switchMode(next) {
  if (mode.value === next) return
  mode.value = next
  trashSelected.value = []
  if (next === 'trash') {
    store.fetchTrash()
  } else {
    store.pinnedFilter = next === 'pinned' ? 'pinned' : 'all'
    store.fetchList(true)
  }
}

function changeTag() {
  store.fetchList(true)
}

async function createNew() {
  if (creating.value || !canWrite.value) return
  creating.value = true
  try {
    const dto = await store.createNote({ title: '', content: '' })
    mode.value = 'all'
    store.pinnedFilter = 'all'
    searchInput.value = ''
    store.keyword = ''
    emit('select', dto)
  } catch (err) {
    toast.error(err?.message || '新建便签失败')
  } finally {
    creating.value = false
  }
}

function openNote(note) {
  emit('select', note)
}

function askConfirm(opts) {
  confirm.value = { ...confirm.value, ...opts, open: true, loading: false }
}

async function runConfirm() {
  const c = confirm.value
  if (c.loading || !c.action) return
  c.loading = true
  try {
    await c.action()
    c.open = false
  } catch (err) {
    toast.error(err?.message || '操作失败')
  } finally {
    c.loading = false
  }
}

async function reloadActive() {
  if (mode.value === 'trash') await store.fetchTrash()
  else await store.fetchList(false)
}

function togglePin(note) {
  askConfirm({
    title: note.pinned ? '取消置顶' : '置顶便签',
    message: note.pinned ? '取消置顶后该便签按更新时间排序。' : '置顶后该便签将显示在列表最前。',
    confirmText: note.pinned ? '取消置顶' : '置顶',
    danger: false,
    action: async () => {
      await pinNote(note.id, !note.pinned)
      toast.success(note.pinned ? '已取消置顶' : '已置顶')
      await reloadActive()
    },
  })
}

function askDelete(note) {
  askConfirm({
    title: '移入便签回收站',
    message: `将「${note.title || '无标题便签'}」移入回收站？可在回收站中恢复。`,
    confirmText: '移入回收站',
    danger: true,
    action: async () => {
      await deleteNote(note.id)
      if (store.current?.id === note.id) store.current = null
      toast.success('已移入回收站')
      await reloadActive()
    },
  })
}

function toggleTrashSelect(id) {
  const idx = trashSelected.value.indexOf(id)
  if (idx >= 0) trashSelected.value.splice(idx, 1)
  else trashSelected.value.push(id)
}

function askRestore(ids) {
  const list = ids && ids.length ? ids : [...trashSelected.value]
  if (!list.length) return
  askConfirm({
    title: '恢复便签',
    message: `将选中的 ${list.length} 条便签恢复到便签列表？`,
    confirmText: '恢复',
    danger: false,
    action: async () => {
      const res = await restoreNotes(list)
      toast.success(`已恢复 ${res?.restored ?? list.length} 条便签`)
      trashSelected.value = []
      await store.fetchTrash()
      if (mode.value !== 'trash') await store.fetchList(true)
    },
  })
}

function askPurge(ids) {
  const clearAll = !ids
  const list = clearAll ? [] : [...ids]
  askConfirm({
    title: clearAll ? '清空便签回收站' : '彻底删除便签',
    message: clearAll
      ? '将彻底删除回收站中的全部便签且不可恢复，确认继续吗？'
      : `将彻底删除选中的 ${list.length} 条便签且不可恢复，确认继续吗？`,
    confirmText: clearAll ? '清空回收站' : '彻底删除',
    danger: true,
    action: async () => {
      const res = await purgeNotes(list)
      toast.success(clearAll ? '回收站已清空' : `已彻底删除 ${res?.purged ?? list.length} 条便签`)
      trashSelected.value = []
      await store.fetchTrash()
    },
  })
}

function changePage({ page: p }) {
  if (p < 1 || p > totalPages.value || store.loading) return
  store.page = p
  store.fetchList(false)
}

watch(
  () => store.current?.id,
  () => {
    // 当前编辑的便签变化后，若不在当前列表筛选内无需强制刷新
  },
)

onMounted(() => {
  // 父页面负责首次加载列表；这里确保标签选项已加载
  tagsStore.load()
})

onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
})
</script>

<template>
  <div class="flex h-full min-h-0 flex-col border-base-300 bg-base-100 lg:border-r">
    <!-- 头部：搜索 + 新建 -->
    <div class="shrink-0 space-y-2 border-b border-base-300 p-2.5">
      <div class="flex items-center gap-1.5">
        <label class="input input-bordered input-sm flex min-w-0 flex-1 items-center gap-1.5">
          <Icon name="search" :size="14" class="text-base-content/50" />
          <input
            v-model="searchInput"
            type="search"
            class="grow"
            placeholder="搜索标题 / 正文（回车）"
            aria-label="搜索便签"
            @input="onSearchInput"
            @keyup.enter="submitSearch"
          />
          <button
            v-if="searchInput"
            type="button"
            class="btn btn-ghost btn-xs btn-square"
            aria-label="清除搜索"
            @click="clearSearch"
          >
            <Icon name="x-mark" :size="12" />
          </button>
        </label>
        <button
          class="btn btn-primary btn-sm shrink-0 gap-1"
          type="button"
          :disabled="creating || !canWrite"
          :title="canWrite ? '新建便签' : '没有新建便签权限'"
          @click="createNew"
        >
          <span v-if="creating" class="loading loading-spinner loading-xs"></span>
          <Icon v-else name="plus" :size="15" />
          <span class="hidden sm:inline">新建</span>
        </button>
      </div>

      <!-- 视图切换 -->
      <div class="tabs tabs-box tabs-xs">
        <button
          type="button"
          class="tab"
          :class="{ 'tab-active': mode === 'all' }"
          @click="switchMode('all')"
        >
          全部
        </button>
        <button
          type="button"
          class="tab"
          :class="{ 'tab-active': mode === 'pinned' }"
          @click="switchMode('pinned')"
        >
          <Icon name="pin" :size="12" />
          置顶
        </button>
        <button
          type="button"
          class="tab"
          :class="{ 'tab-active': mode === 'trash' }"
          @click="switchMode('trash')"
        >
          <Icon name="trash" :size="12" />
          回收站
        </button>
      </div>

      <!-- 标签筛选（非回收站） -->
      <div v-if="mode !== 'trash'" class="flex items-center gap-2">
        <select
          v-model="store.tagId"
          class="select select-bordered select-xs min-w-0 flex-1"
          aria-label="按标签筛选"
          @change="changeTag"
        >
          <option :value="0">全部标签</option>
          <option v-for="t in filterTags" :key="t.id" :value="t.id">
            {{ t.name }}{{ t.note_count ? `（${t.note_count}）` : '' }}
          </option>
        </select>
        <span class="shrink-0 text-[11px] text-base-content/45">共 {{ store.total }} 条</span>
      </div>
    </div>

    <!-- 回收站操作条 -->
    <div
      v-if="mode === 'trash' && (store.trashItems.length || store.trashTotal)"
      class="flex flex-wrap items-center gap-1.5 border-b border-base-200 bg-base-200/50 px-2.5 py-1.5 text-xs"
    >
      <span class="text-base-content/60">共 {{ store.trashTotal }} 条</span>
      <button
        class="btn btn-outline btn-xs gap-1"
        type="button"
        :disabled="!trashSelected.length || !canWrite"
        @click="askRestore()"
      >
        <Icon name="restore" :size="12" />
        恢复所选
      </button>
      <button
        class="btn btn-error btn-outline btn-xs gap-1"
        type="button"
        :disabled="!trashSelected.length || !canWrite"
        @click="askPurge(trashSelected)"
      >
        <Icon name="trash" :size="12" />
        彻底删除所选
      </button>
      <button
        class="btn btn-error btn-xs ml-auto gap-1"
        type="button"
        :disabled="!canWrite"
        @click="askPurge(null)"
      >
        清空回收站
      </button>
    </div>

    <!-- 列表内容 -->
    <div class="min-h-0 flex-1 overflow-y-auto p-2">
      <!-- 错误 -->
      <div
        v-if="mode !== 'trash' && store.listError"
        class="m-1 rounded-box border border-error/40 bg-error/10 px-3 py-2 text-sm text-error"
      >
        <p class="flex items-start gap-1.5">
          <Icon name="exclamation" :size="15" class="mt-0.5 shrink-0" />
          {{ store.listError }}
        </p>
        <button class="btn btn-ghost btn-xs mt-1" type="button" @click="store.fetchList(false)">
          重试
        </button>
      </div>

      <!-- 加载骨架 -->
      <div
        v-if="
          (mode === 'trash' ? store.trashLoading : store.loading) &&
          !(mode === 'trash' ? store.trashItems : store.items).length
        "
        class="space-y-2"
      >
        <div v-for="i in 4" :key="i" class="rounded-box border border-base-300 p-3">
          <div class="skeleton h-3.5 w-1/2"></div>
          <div class="skeleton mt-2 h-3 w-full"></div>
          <div class="skeleton mt-1.5 h-3 w-2/3"></div>
        </div>
      </div>

      <!-- 回收站列表 -->
      <template v-else-if="mode === 'trash'">
        <div v-if="!store.trashItems.length" class="py-10 text-center text-sm text-base-content/45">
          便签回收站是空的
        </div>
        <div v-else class="space-y-2">
          <div
            v-for="note in store.trashItems"
            :key="note.id"
            class="flex items-start gap-2 rounded-box border border-base-300 bg-base-100 p-1.5"
          >
            <input
              type="checkbox"
              class="checkbox checkbox-xs mt-2.5 ml-1 shrink-0"
              :checked="trashSelected.includes(note.id)"
              :aria-label="`选择 ${note.title || '无标题便签'}`"
              @change="toggleTrashSelect(note.id)"
            />
            <div class="min-w-0 flex-1">
              <NoteCard :note="note" :trash="true" />
            </div>
            <div class="mt-2 flex shrink-0 flex-col gap-1 pr-1">
              <button
                class="btn btn-outline btn-xs gap-1"
                type="button"
                :disabled="!canWrite"
                @click="askRestore([note.id])"
              >
                <Icon name="restore" :size="11" />
                恢复
              </button>
              <button
                class="btn btn-error btn-outline btn-xs gap-1"
                type="button"
                :disabled="!canWrite"
                @click="askPurge([note.id])"
              >
                <Icon name="trash" :size="11" />
                删除
              </button>
            </div>
          </div>
        </div>
      </template>

      <!-- 便签列表 -->
      <template v-else>
        <div
          v-if="!store.items.length && !store.loading && !store.listError"
          class="flex flex-col items-center py-10 text-center"
        >
          <span
            class="flex h-11 w-11 items-center justify-center rounded-full bg-base-200 text-base-content/40"
          >
            <Icon name="note" :size="22" />
          </span>
          <p class="mt-2 text-sm text-base-content/60">
            {{ store.keyword || store.tagId ? '没有匹配的便签' : '还没有便签' }}
          </p>
          <button
            v-if="!store.keyword && !store.tagId && canWrite"
            class="btn btn-primary btn-xs mt-3 gap-1"
            type="button"
            @click="createNew"
          >
            <Icon name="plus" :size="13" />
            新建第一条便签
          </button>
        </div>
        <div v-else class="space-y-2">
          <NoteCard
            v-for="note in store.items"
            :key="note.id"
            :note="note"
            :active="store.current?.id === note.id"
            @select="openNote"
            @pin="togglePin"
            @delete="askDelete"
          />
        </div>

        <!-- 分页（侧栏窄容器用紧凑模式；总数已在列表头展示） -->
        <AppPagination
          class="mt-3"
          compact
          :page="store.page"
          :page-size="store.pageSize"
          :total="store.total"
          :disabled="store.loading"
          :show-total="false"
          @change="changePage"
        />
      </template>
    </div>

    <ConfirmDialog
      :open="confirm.open"
      :title="confirm.title"
      :message="confirm.message"
      :confirm-text="confirm.confirmText"
      :danger="confirm.danger"
      :loading="confirm.loading"
      @confirm="runConfirm"
      @cancel="confirm.open = false"
    />
  </div>
</template>
