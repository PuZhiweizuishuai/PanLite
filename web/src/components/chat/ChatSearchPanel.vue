<script setup>
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import dayjs from 'dayjs'
import Icon from '@/components/common/Icon.vue'
import * as chatApi from '@/api/chat'
import { useUserStore } from '@/stores/user'
import { formatBytes } from '@/utils/format'
import {
  buildSearchParams,
  formatDayLabel,
  formatSearchTime,
  highlightParts,
  isDateRangeInvalid,
} from '@/utils/chat'

/**
 * 聊天记录侧栏（对标 Nextcloud Talk 会话内容侧栏的搜索 / 共享项目页签）：
 * - 搜索：关键词（消息内容 / 文件名）+ 可选筛选（日期范围 / 发送者 / 类型），支持「仅当前会话」与「全部会话」；
 * - 按日期：快捷区间（今天 / 近 7 天 / 近 30 天）或自定义起止日期，按天分组展示历史消息；
 * - 文件：当前会话内文件消息列表，支持按文件名筛选。
 * 点击任意结果 emit('jump', { conversationId, messageId })，由 ChatView 加载消息上下文并高亮定位。
 */
const props = defineProps({
  conversation: { type: Object, required: true },
})
const emit = defineEmits(['close', 'jump'])

const userStore = useUserStore()
const PAGE_SIZE = 30

const activeTab = ref('search')
const tabs = [
  { key: 'search', label: '搜索', icon: 'search' },
  { key: 'date', label: '按日期', icon: 'calendar' },
  { key: 'file', label: '文件', icon: 'file' },
]

/** 单个页签的结果列表状态（含请求序号防竞态、游标加载更多）。 */
function createSearchState() {
  let seq = 0
  const state = reactive({
    items: [],
    hasMore: false,
    loading: false,
    loadingMore: false,
    error: '',
    loaded: false,
    lastQuery: null,
  })
  state.run = async (params) => {
    const mySeq = ++seq
    state.loading = true
    state.loadingMore = false
    state.error = ''
    try {
      const res = await chatApi.searchMessages(params)
      if (mySeq !== seq) return
      state.items = res?.items || []
      state.hasMore = Boolean(res?.has_more)
      state.loaded = true
      state.lastQuery = params
    } catch (err) {
      if (mySeq !== seq) return
      state.items = []
      state.hasMore = false
      state.loaded = true
      state.lastQuery = null
      state.error = err?.message || '查询聊天记录失败'
    } finally {
      if (mySeq === seq) state.loading = false
    }
  }
  state.loadMore = async () => {
    if (state.loading || state.loadingMore || !state.hasMore || !state.lastQuery) return
    const last = state.items[state.items.length - 1]
    const beforeId = Number(last?.message?.id) || 0
    if (!beforeId) return
    const mySeq = seq
    state.loadingMore = true
    state.error = ''
    try {
      const res = await chatApi.searchMessages({ ...state.lastQuery, before_id: beforeId })
      if (mySeq !== seq) return
      const existing = state.items
      const seen = new Set(existing.map((item) => Number(item?.message?.id)))
      const appended = (res?.items || []).filter((item) => {
        const id = Number(item?.message?.id)
        if (!id || seen.has(id)) return false
        seen.add(id)
        return true
      })
      state.items = [...existing, ...appended]
      state.hasMore = Boolean(res?.has_more)
    } catch (err) {
      if (mySeq !== seq) return
      state.error = err?.message || '加载更多结果失败'
    } finally {
      if (mySeq === seq) state.loadingMore = false
    }
  }
  state.reset = () => {
    seq += 1
    state.items = []
    state.hasMore = false
    state.loading = false
    state.loadingMore = false
    state.error = ''
    state.loaded = false
    state.lastQuery = null
  }
  state.fail = (message) => {
    seq += 1
    state.items = []
    state.hasMore = false
    state.loading = false
    state.loadingMore = false
    state.loaded = true
    state.lastQuery = null
    state.error = message
  }
  return state
}

const searchState = createSearchState()
const dateState = createSearchState()
const fileState = createSearchState()

// ---------- 搜索页签 ----------
const searchKeyword = ref('')
const searchScope = ref('current') // current（当前会话）| all（全部会话）
const searchSenderId = ref('')
const searchType = ref('')
const searchFrom = ref('')
const searchTo = ref('')
const searchShowOptions = ref(false)

const members = computed(() => props.conversation?.members || [])
const hasSearchCondition = computed(() =>
  Boolean(
    searchKeyword.value.trim() ||
    searchFrom.value ||
    searchTo.value ||
    searchType.value ||
    (searchScope.value === 'current' && searchSenderId.value),
  ),
)

function runSearch() {
  if (isDateRangeInvalid(searchFrom.value, searchTo.value)) {
    searchState.fail('开始日期不能晚于结束日期')
    return
  }
  if (!hasSearchCondition.value) {
    searchState.reset()
    return
  }
  searchState.run(
    buildSearchParams({
      keyword: searchKeyword.value,
      conversationId: searchScope.value === 'current' ? props.conversation.id : 0,
      senderId: searchScope.value === 'current' ? searchSenderId.value : 0,
      type: searchType.value,
      from: searchFrom.value,
      to: searchTo.value,
      limit: PAGE_SIZE,
    }),
  )
}

// ---------- 按日期页签 ----------
const dateFrom = ref('')
const dateTo = ref('')
const dateType = ref('')
const quickRanges = [
  { days: 1, label: '今天' },
  { days: 7, label: '近 7 天' },
  { days: 30, label: '近 30 天' },
]

function quickRange(days) {
  const today = dayjs()
  const end = today.format('YYYY-MM-DD')
  const start = days === 1 ? end : today.subtract(days - 1, 'day').format('YYYY-MM-DD')
  return { from: start, to: end }
}

function isQuickActive(days) {
  const range = quickRange(days)
  return dateFrom.value === range.from && dateTo.value === range.to
}

function applyQuickRange(days) {
  const range = quickRange(days)
  dateFrom.value = range.from
  dateTo.value = range.to
}

function clearDateFilters() {
  dateFrom.value = ''
  dateTo.value = ''
  dateType.value = ''
}

function runDateSearch() {
  if (isDateRangeInvalid(dateFrom.value, dateTo.value)) {
    dateState.fail('开始日期不能晚于结束日期')
    return
  }
  if (!dateFrom.value && !dateTo.value) {
    dateState.reset()
    return
  }
  dateState.run(
    buildSearchParams({
      conversationId: props.conversation.id,
      from: dateFrom.value,
      to: dateTo.value,
      type: dateType.value,
      limit: PAGE_SIZE,
    }),
  )
}

/** 日期页签按天分组：与上一条不是同一天时返回日期标题（今天 / 昨天 / M月D日 / YYYY年M月D日）。 */
function dateLabelAt(index) {
  const list = dateState.items
  const cur = list[index]?.message?.created_at
  const curLabel = formatDayLabel(cur)
  if (index === 0) return curLabel
  const prevLabel = formatDayLabel(list[index - 1]?.message?.created_at)
  return curLabel !== prevLabel ? curLabel : ''
}

// ---------- 文件页签 ----------
const fileKeyword = ref('')

function runFileSearch() {
  fileState.run(
    buildSearchParams({
      conversationId: props.conversation.id,
      type: 'file',
      filename: fileKeyword.value,
      limit: PAGE_SIZE,
    }),
  )
}

// ---------- 防抖调度 ----------
let searchTimer = null
let dateTimer = null
let fileTimer = null

function clearTimers() {
  if (searchTimer) clearTimeout(searchTimer)
  if (dateTimer) clearTimeout(dateTimer)
  if (fileTimer) clearTimeout(fileTimer)
  searchTimer = null
  dateTimer = null
  fileTimer = null
}

function scheduleSearch(delay = 300) {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    searchTimer = null
    runSearch()
  }, delay)
}

function scheduleDateSearch(delay = 350) {
  if (dateTimer) clearTimeout(dateTimer)
  dateTimer = setTimeout(() => {
    dateTimer = null
    runDateSearch()
  }, delay)
}

function scheduleFileSearch(delay = 300) {
  if (fileTimer) clearTimeout(fileTimer)
  fileTimer = setTimeout(() => {
    fileTimer = null
    runFileSearch()
  }, delay)
}

watch(searchKeyword, () => {
  if (activeTab.value === 'search') scheduleSearch()
})
watch([searchScope, searchSenderId, searchType, searchFrom, searchTo], () => {
  if (activeTab.value === 'search') runSearch()
})
watch([dateFrom, dateTo, dateType], () => {
  if (activeTab.value === 'date') scheduleDateSearch()
})
watch(fileKeyword, () => {
  if (activeTab.value === 'file') scheduleFileSearch()
})
watch(activeTab, (tab) => {
  if (tab === 'search') {
    if (hasSearchCondition.value || searchState.loaded) runSearch()
  } else if (tab === 'date') {
    runDateSearch()
  } else if (tab === 'file') {
    runFileSearch()
  }
})

// 切换会话 / 会话成员变化时重置全部条件与结果
watch(
  () => props.conversation?.id,
  () => {
    clearTimers()
    searchKeyword.value = ''
    searchScope.value = 'current'
    searchSenderId.value = ''
    searchType.value = ''
    searchFrom.value = ''
    searchTo.value = ''
    searchShowOptions.value = false
    dateFrom.value = ''
    dateTo.value = ''
    dateType.value = ''
    fileKeyword.value = ''
    searchState.reset()
    dateState.reset()
    fileState.reset()
    if (activeTab.value === 'file') runFileSearch()
  },
)

onBeforeUnmount(clearTimers)

// ---------- 展示辅助 ----------
function senderLabel(message) {
  if (Number(message?.sender_id) === Number(userStore.user?.id)) return '我'
  return message?.sender_name || '未知用户'
}

function showConversation(item) {
  return (
    activeTab.value === 'search' && searchScope.value === 'all' && Boolean(item?.conversation_name)
  )
}

function resultKeyword() {
  return activeTab.value === 'search' ? searchKeyword.value : ''
}

function jumpTo(item) {
  const messageId = Number(item?.message?.id) || 0
  if (!messageId) return
  emit('jump', {
    conversationId: item.conversation_id || item.message.conversation_id,
    messageId,
  })
}

function emptyText(tab) {
  if (tab === 'search') {
    return hasSearchCondition.value
      ? '未找到匹配的消息'
      : '输入关键词开始搜索，可展开筛选条件按日期、发送者或类型缩小范围'
  }
  if (tab === 'date') return '选择或点击快捷区间，查看该时间段的历史消息'
  return fileKeyword.value.trim() ? '没有匹配的文件消息' : '当前会话还没有发送过文件'
}
</script>

<template>
  <aside
    class="flex h-full min-h-0 flex-col border-l border-base-300 bg-base-100"
    aria-label="聊天记录搜索与筛选"
  >
    <!-- 标题栏 -->
    <header class="flex shrink-0 items-center gap-2 border-b border-base-300 px-3 py-2.5">
      <Icon name="search" :size="16" class="text-base-content/60" />
      <h2 class="min-w-0 flex-1 truncate text-sm font-semibold">聊天记录</h2>
      <button
        type="button"
        class="btn btn-ghost btn-xs btn-square"
        aria-label="关闭聊天记录侧栏"
        v-tooltip="'关闭'"
        @click="emit('close')"
      >
        <Icon name="x-mark" :size="16" />
      </button>
    </header>

    <!-- 页签 -->
    <div role="tablist" class="flex shrink-0 border-b border-base-200 px-2">
      <button
        v-for="tab in tabs"
        :key="tab.key"
        type="button"
        role="tab"
        :aria-selected="activeTab === tab.key"
        class="flex flex-1 items-center justify-center gap-1.5 border-b-2 px-2 py-2 text-xs font-medium transition-colors"
        :class="
          activeTab === tab.key
            ? 'border-primary text-primary'
            : 'border-transparent text-base-content/55 hover:text-base-content'
        "
        @click="activeTab = tab.key"
      >
        <Icon :name="tab.icon" :size="13" />
        {{ tab.label }}
      </button>
    </div>

    <!-- ================= 搜索 ================= -->
    <div v-if="activeTab === 'search'" class="flex min-h-0 flex-1 flex-col">
      <div class="shrink-0 space-y-2 border-b border-base-200 p-3">
        <label class="input input-bordered input-sm flex w-full items-center gap-2">
          <Icon name="search" :size="14" class="text-base-content/45" />
          <input
            v-model="searchKeyword"
            type="search"
            class="grow bg-transparent text-sm"
            placeholder="搜索消息内容或文件名"
            aria-label="搜索聊天记录关键词"
            maxlength="100"
          />
          <button
            v-if="searchKeyword"
            type="button"
            class="btn btn-ghost btn-xs btn-square"
            aria-label="清空关键词"
            @click="searchKeyword = ''"
          >
            <Icon name="x-mark" :size="12" />
          </button>
        </label>
        <div class="flex items-center gap-2 text-xs text-base-content/65">
          <label class="flex cursor-pointer items-center gap-1.5">
            <input
              type="checkbox"
              class="checkbox checkbox-xs"
              :checked="searchScope === 'all'"
              @change="searchScope = $event.target.checked ? 'all' : 'current'"
            />
            搜索全部会话
          </label>
          <span class="flex-1"></span>
          <button
            type="button"
            class="btn btn-ghost btn-xs"
            @click="searchShowOptions = !searchShowOptions"
          >
            <Icon name="chevron-down" :size="12" :class="searchShowOptions ? 'rotate-180' : ''" />
            筛选条件
          </button>
        </div>
        <div
          v-if="searchShowOptions"
          class="space-y-2 rounded-box border border-base-200 bg-base-200/30 p-2.5 text-xs"
        >
          <div class="grid grid-cols-2 gap-2">
            <label class="flex flex-col gap-1">
              <span class="text-[11px] text-base-content/55">开始日期</span>
              <input
                v-model="searchFrom"
                type="date"
                class="input input-bordered input-xs w-full"
                aria-label="搜索开始日期"
              />
            </label>
            <label class="flex flex-col gap-1">
              <span class="text-[11px] text-base-content/55">结束日期</span>
              <input
                v-model="searchTo"
                type="date"
                class="input input-bordered input-xs w-full"
                aria-label="搜索结束日期"
              />
            </label>
          </div>
          <div class="grid grid-cols-2 gap-2">
            <label v-if="searchScope === 'current'" class="flex flex-col gap-1">
              <span class="text-[11px] text-base-content/55">发送者</span>
              <select
                v-model="searchSenderId"
                class="select select-bordered select-xs w-full"
                aria-label="按发送者筛选"
              >
                <option value="">全部成员</option>
                <option v-for="member in members" :key="member.user_id" :value="member.user_id">
                  {{ member.display_name || member.nickname || member.username }}
                </option>
              </select>
            </label>
            <label
              class="flex flex-col gap-1"
              :class="searchScope === 'current' ? '' : 'col-span-2'"
            >
              <span class="text-[11px] text-base-content/55">消息类型</span>
              <select
                v-model="searchType"
                class="select select-bordered select-xs w-full"
                aria-label="按消息类型筛选"
              >
                <option value="">全部类型</option>
                <option value="text">仅文本</option>
                <option value="file">仅文件</option>
              </select>
            </label>
          </div>
        </div>
      </div>

      <div class="min-h-0 flex-1 overflow-y-auto">
        <div
          v-if="searchState.error"
          class="m-3 rounded-box border border-error/30 bg-error/10 px-3 py-2 text-xs text-error"
        >
          {{ searchState.error }}
        </div>
        <div
          v-if="searchState.loading && !searchState.items.length"
          class="py-10 text-center text-xs opacity-60"
        >
          <span class="loading loading-dots loading-sm"></span>
          正在搜索…
        </div>
        <div
          v-else-if="!searchState.items.length"
          class="flex flex-col items-center gap-2 px-5 py-10 text-center text-xs text-base-content/45"
        >
          <Icon name="search" :size="26" class="text-base-content/25" />
          <p>{{ emptyText('search') }}</p>
        </div>
        <template v-else>
          <ul class="divide-y divide-base-200/70">
            <li v-for="item in searchState.items" :key="item.message.id">
              <button
                type="button"
                class="flex w-full flex-col gap-1 px-3 py-2.5 text-left transition-colors hover:bg-base-200/60"
                @click="jumpTo(item)"
              >
                <span class="flex w-full items-center gap-1.5">
                  <span class="truncate text-xs font-semibold">{{
                    senderLabel(item.message)
                  }}</span>
                  <span
                    v-if="showConversation(item)"
                    class="truncate text-[11px] text-base-content/45"
                  >
                    · {{ item.conversation_name }}
                  </span>
                  <span class="ml-auto shrink-0 text-[11px] text-base-content/45">
                    {{ formatSearchTime(item.message.created_at) }}
                  </span>
                </span>
                <span
                  v-if="item.message.type === 'file' && item.snippet !== item.message.file?.name"
                  class="flex max-w-full items-center gap-1 text-[11px] text-base-content/60"
                >
                  <Icon name="file" :size="12" />
                  <span class="truncate">{{ item.message.file?.name || '文件已失效' }}</span>
                </span>
                <span
                  class="line-clamp-2 text-xs break-words whitespace-pre-wrap text-base-content/75"
                >
                  <template
                    v-for="(part, idx) in highlightParts(
                      item.snippet || item.message.content || '',
                      resultKeyword(),
                    )"
                    :key="idx"
                  >
                    <mark
                      v-if="part.match"
                      class="rounded bg-warning/35 px-0.5 text-base-content"
                      >{{ part.text }}</mark
                    >
                    <template v-else>{{ part.text }}</template>
                  </template>
                </span>
              </button>
            </li>
          </ul>
          <div class="flex justify-center p-3">
            <button
              v-if="searchState.hasMore"
              type="button"
              class="btn btn-ghost btn-xs"
              :disabled="searchState.loadingMore"
              @click="searchState.loadMore()"
            >
              <span
                v-if="searchState.loadingMore"
                class="loading loading-spinner loading-xs"
              ></span>
              {{ searchState.loadingMore ? '加载中…' : '加载更多结果' }}
            </button>
            <span v-else class="text-[11px] text-base-content/40">已显示全部结果</span>
          </div>
        </template>
      </div>
    </div>

    <!-- ================= 按日期 ================= -->
    <div v-else-if="activeTab === 'date'" class="flex min-h-0 flex-1 flex-col">
      <div class="shrink-0 space-y-2 border-b border-base-200 p-3">
        <div class="flex flex-wrap items-center gap-1.5">
          <button
            v-for="range in quickRanges"
            :key="range.days"
            type="button"
            class="btn btn-xs"
            :class="isQuickActive(range.days) ? 'btn-primary' : 'btn-ghost border border-base-300'"
            @click="applyQuickRange(range.days)"
          >
            {{ range.label }}
          </button>
          <button
            v-if="dateFrom || dateTo || dateType"
            type="button"
            class="btn btn-ghost btn-xs ml-auto"
            @click="clearDateFilters"
          >
            清空
          </button>
        </div>
        <div class="grid grid-cols-2 gap-2 text-xs">
          <label class="flex flex-col gap-1">
            <span class="text-[11px] text-base-content/55">开始日期</span>
            <input
              v-model="dateFrom"
              type="date"
              class="input input-bordered input-xs w-full"
              aria-label="历史消息开始日期"
            />
          </label>
          <label class="flex flex-col gap-1">
            <span class="text-[11px] text-base-content/55">结束日期</span>
            <input
              v-model="dateTo"
              type="date"
              class="input input-bordered input-xs w-full"
              aria-label="历史消息结束日期"
            />
          </label>
        </div>
        <label class="flex items-center gap-2 text-xs text-base-content/65">
          <span class="shrink-0 text-[11px]">消息类型</span>
          <select
            v-model="dateType"
            class="select select-bordered select-xs w-full"
            aria-label="按日期筛选时的消息类型"
          >
            <option value="">全部类型</option>
            <option value="text">仅文本</option>
            <option value="file">仅文件</option>
          </select>
        </label>
      </div>

      <div class="min-h-0 flex-1 overflow-y-auto">
        <div
          v-if="dateState.error"
          class="m-3 rounded-box border border-error/30 bg-error/10 px-3 py-2 text-xs text-error"
        >
          {{ dateState.error }}
        </div>
        <div
          v-if="dateState.loading && !dateState.items.length"
          class="py-10 text-center text-xs opacity-60"
        >
          <span class="loading loading-dots loading-sm"></span>
          正在查询…
        </div>
        <div
          v-else-if="!dateState.items.length"
          class="flex flex-col items-center gap-2 px-5 py-10 text-center text-xs text-base-content/45"
        >
          <Icon name="calendar" :size="26" class="text-base-content/25" />
          <p>{{ emptyText('date') }}</p>
        </div>
        <template v-else>
          <ul class="divide-y divide-base-200/70">
            <template v-for="(item, idx) in dateState.items" :key="item.message.id">
              <li
                v-if="dateLabelAt(idx)"
                class="sticky top-0 z-10 flex items-center gap-2 bg-base-200/80 px-3 py-1 text-[11px] text-base-content/55 backdrop-blur"
              >
                <span>{{ dateLabelAt(idx) }}</span>
              </li>
              <li>
                <button
                  type="button"
                  class="flex w-full flex-col gap-1 px-3 py-2.5 text-left transition-colors hover:bg-base-200/60"
                  @click="jumpTo(item)"
                >
                  <span class="flex w-full items-center gap-1.5">
                    <span class="truncate text-xs font-semibold">{{
                      senderLabel(item.message)
                    }}</span>
                    <span class="ml-auto shrink-0 text-[11px] text-base-content/45">
                      {{ formatSearchTime(item.message.created_at) }}
                    </span>
                  </span>
                  <span
                    v-if="item.message.type === 'file' && item.snippet !== item.message.file?.name"
                    class="flex max-w-full items-center gap-1 text-[11px] text-base-content/60"
                  >
                    <Icon name="file" :size="12" />
                    <span class="truncate">{{ item.message.file?.name || '文件已失效' }}</span>
                  </span>
                  <span
                    v-if="item.snippet || item.message.content"
                    class="line-clamp-2 text-xs break-words whitespace-pre-wrap text-base-content/75"
                  >
                    {{ item.snippet || item.message.content }}
                  </span>
                </button>
              </li>
            </template>
          </ul>
          <div class="flex justify-center p-3">
            <button
              v-if="dateState.hasMore"
              type="button"
              class="btn btn-ghost btn-xs"
              :disabled="dateState.loadingMore"
              @click="dateState.loadMore()"
            >
              <span v-if="dateState.loadingMore" class="loading loading-spinner loading-xs"></span>
              {{ dateState.loadingMore ? '加载中…' : '加载更早消息' }}
            </button>
            <span v-else class="text-[11px] text-base-content/40">已显示全部结果</span>
          </div>
        </template>
      </div>
    </div>

    <!-- ================= 文件 ================= -->
    <div v-else class="flex min-h-0 flex-1 flex-col">
      <div class="shrink-0 border-b border-base-200 p-3">
        <label class="input input-bordered input-sm flex w-full items-center gap-2">
          <Icon name="file" :size="14" class="text-base-content/45" />
          <input
            v-model="fileKeyword"
            type="search"
            class="grow bg-transparent text-sm"
            placeholder="按文件名筛选"
            aria-label="按文件名筛选聊天文件"
            maxlength="120"
          />
          <button
            v-if="fileKeyword"
            type="button"
            class="btn btn-ghost btn-xs btn-square"
            aria-label="清空文件名关键词"
            @click="fileKeyword = ''"
          >
            <Icon name="x-mark" :size="12" />
          </button>
        </label>
        <p class="mt-1.5 text-[11px] text-base-content/45">
          当前会话中发送过的文件，点击定位到对应消息
        </p>
      </div>

      <div class="min-h-0 flex-1 overflow-y-auto">
        <div
          v-if="fileState.error"
          class="m-3 rounded-box border border-error/30 bg-error/10 px-3 py-2 text-xs text-error"
        >
          {{ fileState.error }}
        </div>
        <div
          v-if="fileState.loading && !fileState.items.length"
          class="py-10 text-center text-xs opacity-60"
        >
          <span class="loading loading-dots loading-sm"></span>
          正在加载文件…
        </div>
        <div
          v-else-if="!fileState.items.length"
          class="flex flex-col items-center gap-2 px-5 py-10 text-center text-xs text-base-content/45"
        >
          <Icon name="file" :size="26" class="text-base-content/25" />
          <p>{{ emptyText('file') }}</p>
        </div>
        <template v-else>
          <ul class="divide-y divide-base-200/70">
            <li v-for="item in fileState.items" :key="item.message.id">
              <button
                type="button"
                class="flex w-full items-start gap-2.5 px-3 py-2.5 text-left transition-colors hover:bg-base-200/60"
                @click="jumpTo(item)"
              >
                <span
                  class="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-base-200 text-base-content/60"
                >
                  <Icon name="file" :size="17" />
                </span>
                <span class="min-w-0 flex-1">
                  <span class="flex items-center justify-between gap-2">
                    <span class="truncate text-sm font-medium">
                      <template
                        v-for="(part, idx) in highlightParts(
                          item.message.file?.name || '文件已失效',
                          fileKeyword,
                        )"
                        :key="idx"
                      >
                        <mark
                          v-if="part.match"
                          class="rounded bg-warning/35 px-0.5 text-base-content"
                          >{{ part.text }}</mark
                        >
                        <template v-else>{{ part.text }}</template>
                      </template>
                    </span>
                    <span class="shrink-0 text-[11px] text-base-content/45">
                      {{ formatSearchTime(item.message.created_at) }}
                    </span>
                  </span>
                  <span class="mt-0.5 block truncate text-[11px] text-base-content/50">
                    {{ senderLabel(item.message) }}
                    <template v-if="item.message.file">
                      · {{ formatBytes(item.message.file.size) }}</template
                    >
                  </span>
                  <span
                    v-if="item.message.content"
                    class="mt-0.5 line-clamp-2 block text-xs text-base-content/70"
                  >
                    {{ item.message.content }}
                  </span>
                  <span
                    v-if="item.message.file && !item.message.file.available"
                    class="mt-0.5 block text-[11px] text-error"
                  >
                    文件已失效或已被删除
                  </span>
                </span>
              </button>
            </li>
          </ul>
          <div class="flex justify-center p-3">
            <button
              v-if="fileState.hasMore"
              type="button"
              class="btn btn-ghost btn-xs"
              :disabled="fileState.loadingMore"
              @click="fileState.loadMore()"
            >
              <span v-if="fileState.loadingMore" class="loading loading-spinner loading-xs"></span>
              {{ fileState.loadingMore ? '加载中…' : '加载更多文件' }}
            </button>
            <span v-else class="text-[11px] text-base-content/40">已显示全部文件</span>
          </div>
        </template>
      </div>
    </div>
  </aside>
</template>
