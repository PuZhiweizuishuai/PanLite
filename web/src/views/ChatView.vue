<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import ChatConversationList from '@/components/chat/ChatConversationList.vue'
import ChatMessageItem from '@/components/chat/ChatMessageItem.vue'
import ChatComposer from '@/components/chat/ChatComposer.vue'
import NewChatDialog from '@/components/chat/NewChatDialog.vue'
import ChatGroupDialog from '@/components/chat/ChatGroupDialog.vue'
import ChatSearchPanel from '@/components/chat/ChatSearchPanel.vue'
import { useChatStore } from '@/stores/chat'
import { useUserStore } from '@/stores/user'
import { formatDayLabel } from '@/utils/chat'

/**
 * 即时聊天主界面（M8 文本 + 文件消息）：左侧会话列表，右侧消息流与输入区。
 * 桌面端双栏 + 可展开的「历史搜索与筛选」右侧栏（对标 Nextcloud Talk 会话内容侧栏）：
 * 支持聊天记录搜索、按日期 / 按文件筛选，点击结果加载消息上下文并高亮定位，可回到最新消息。
 * WS 连接由主布局全局维持（顶栏未读角标共用）。
 */
const user = useUserStore()
const chat = useChatStore()

const newChatOpen = ref(false)
const groupDialogOpen = ref(false)
const replyTarget = ref(null)
const scrollerRef = ref(null)
const stickBottom = ref(true)
const searchPanelOpen = ref(false)
const highlightMessageId = ref(null)
const suppressAutoScroll = ref(false)
let highlightTimer = null

const canRead = computed(() => user.hasPermission('chat:read'))
const chatEnabled = computed(() => user.chatEnabled)
const canCreate = computed(() => user.hasPermission('chat:create'))
const canWrite = computed(() => user.hasPermission('chat:write'))
const activeConv = computed(() => chat.activeConversation)
const messages = computed(() => chat.activeMessages)
const isGroup = computed(() => activeConv.value?.type === 'group')

const subtitle = computed(() => {
  const conv = activeConv.value
  if (!conv) return ''
  if (conv.type === 'group') return `群聊 · ${conv.member_count || conv.members?.length || 0} 人`
  return '单聊'
})

const typingText = computed(() => {
  const names = chat.activeTypingNames
  if (!names.length) return ''
  if (names.length === 1) return `${names[0]} 正在输入…`
  return `${names.slice(0, 2).join('、')} 等 ${names.length} 人正在输入…`
})

function currentUserAvatar(conv) {
  return { avatar: conv?.avatar || '', nickname: conv?.name || '聊' }
}

function displayNameOf(member) {
  return member?.display_name || member?.nickname || member?.username || '对方'
}

function isOwnMessage(message) {
  return Number(message.sender_id) === Number(user.user?.id)
}

function showSenderFor(index) {
  if (!isGroup.value) return false
  const cur = messages.value[index]
  const prev = messages.value[index - 1]
  if (!cur) return false
  if (!prev) return true
  if (prev.sender_id !== cur.sender_id) return true
  const gap = new Date(cur.created_at).getTime() - new Date(prev.created_at).getTime()
  return gap > 5 * 60 * 1000
}

function replyMessageFor(message) {
  if (!message?.reply_to_id) return null
  return messages.value.find((item) => Number(item.id) === Number(message.reply_to_id)) || null
}

/** 日期分隔条：与上一条消息不在同一天时显示（今天 / 昨天 / M月D日 / YYYY年M月D日）。 */
function dayLabelFor(index) {
  const cur = messages.value[index]
  if (!cur) return ''
  const label = formatDayLabel(cur.created_at)
  const prev = messages.value[index - 1]
  if (!prev) return label
  return label !== formatDayLabel(prev.created_at) ? label : ''
}

function onScroll() {
  const el = scrollerRef.value
  if (!el) return
  stickBottom.value = el.scrollHeight - el.scrollTop - el.clientHeight < 120
}

function scrollToBottom(force = false) {
  nextTick(() => {
    const el = scrollerRef.value
    if (!el) return
    if (force || stickBottom.value) {
      el.scrollTop = el.scrollHeight
      stickBottom.value = true
    }
  })
}

function clearHighlight() {
  if (highlightTimer) {
    clearTimeout(highlightTimer)
    highlightTimer = null
  }
  highlightMessageId.value = null
}

function scrollToHighlighted(messageId) {
  const el = scrollerRef.value
  if (!el) return
  const node = el.querySelector(`[data-message-id="${Number(messageId)}"]`)
  if (node && typeof node.scrollIntoView === 'function') {
    node.scrollIntoView({ block: 'center', behavior: 'smooth' })
  }
}

async function openConversation(id) {
  replyTarget.value = null
  stickBottom.value = true
  suppressAutoScroll.value = false
  clearHighlight()
  await chat.selectConversation(id)
  scrollToBottom(true)
}

/** 搜索 / 筛选结果点击：加载目标消息上下文，滚动到该消息并高亮提示。 */
async function handleJump({ conversationId, messageId }) {
  const targetId = Number(messageId)
  if (!conversationId || !targetId) return
  replyTarget.value = null
  if (typeof window !== 'undefined' && window.innerWidth < 1024) searchPanelOpen.value = false
  clearHighlight()
  stickBottom.value = false
  suppressAutoScroll.value = true
  try {
    const ok = await chat.jumpToMessage(Number(conversationId), targetId)
    if (!ok || Number(chat.activeId) !== Number(conversationId)) return
    highlightMessageId.value = targetId
    await nextTick()
    scrollToHighlighted(targetId)
    highlightTimer = setTimeout(() => {
      highlightMessageId.value = null
      highlightTimer = null
    }, 4000)
  } finally {
    suppressAutoScroll.value = false
  }
}

/** 从历史上下文回到最新消息并标记已读。 */
async function backToLatestAndScroll() {
  clearHighlight()
  stickBottom.value = true
  await chat.backToLatest()
  scrollToBottom(true)
}

function toggleSearchPanel() {
  searchPanelOpen.value = !searchPanelOpen.value
}

/** 加载更早消息并保持视口锚定（ prepend 后补偿滚动高度，避免画面跳动）。 */
async function loadOlderAnchored() {
  const el = scrollerRef.value
  const prevHeight = el?.scrollHeight || 0
  const prevTop = el?.scrollTop || 0
  await chat.loadOlder()
  nextTick(() => {
    if (!el) return
    el.scrollTop = el.scrollHeight - prevHeight + prevTop
  })
}

function retryMessage(message) {
  if (!message?.client_msg_id) return
  chat.retryMessage(message.conversation_id || chat.activeId, message.client_msg_id)
}

function backToList() {
  chat.activeId = null
  replyTarget.value = null
  searchPanelOpen.value = false
  clearHighlight()
}

function setReply(message) {
  if (!message?.id) return
  replyTarget.value = {
    id: message.id,
    name: isOwnMessage(message) ? '我' : message.sender_name || displayNameOf(null),
    message,
  }
}

function cancelReply() {
  replyTarget.value = null
}

async function handleSendText(text) {
  const replyToId = replyTarget.value?.id || 0
  replyTarget.value = null
  clearHighlight()
  stickBottom.value = true
  try {
    // 历史上下文模式下发送：先回到最新消息，避免新消息与上下文窗口之间出现断档
    await chat.ensureAtLatest()
    await chat.sendText(text, { replyToId })
    scrollToBottom(true)
  } catch {
    // 错误已由 store toast 提示
  }
}

async function handleSendFile({ fileId, caption }) {
  const replyToId = replyTarget.value?.id || 0
  replyTarget.value = null
  clearHighlight()
  stickBottom.value = true
  try {
    await chat.ensureAtLatest()
    await chat.sendFile(fileId, { caption, replyToId })
    scrollToBottom(true)
  } catch {
    // 错误已由 store toast 提示
  }
}

function handleTyping(typing) {
  chat.sendTyping(typing)
}

function onVisibilityChange() {
  if (document.visibilityState === 'visible') {
    chat.resume()
    if (chat.activeId) chat.markActiveRead(chat.activeId)
  }
}

function onKeydown(e) {
  if (e.key === 'Escape' && replyTarget.value && !newChatOpen.value && !groupDialogOpen.value) {
    replyTarget.value = null
  }
}

onMounted(async () => {
  document.addEventListener('visibilitychange', onVisibilityChange)
  window.addEventListener('keydown', onKeydown)
  if (!canRead.value || !chatEnabled.value) return
  chat.ensureConnected()
  if (!chat.conversations.length) await chat.loadConversations()
  if (chat.activeId) {
    await chat.selectConversation(chat.activeId)
    scrollToBottom(true)
  } else if (chat.conversations.length && window.innerWidth >= 1024) {
    await openConversation(chat.conversations[0].id)
  }
})

onBeforeUnmount(() => {
  document.removeEventListener('visibilitychange', onVisibilityChange)
  window.removeEventListener('keydown', onKeydown)
  if (highlightTimer) clearTimeout(highlightTimer)
})

watch(
  () => messages.value.length,
  (next, prev) => {
    if (next > prev && !suppressAutoScroll.value && !highlightMessageId.value) scrollToBottom(false)
  },
)

watch(
  () => chat.loadingMessages,
  (loading) => {
    if (loading || !chat.activeId || !messages.value.length) return
    if (suppressAutoScroll.value || highlightMessageId.value) return
    scrollToBottom(true)
  },
)

watch(
  () => chat.activeId,
  (id, prev) => {
    replyTarget.value = null
    if (suppressAutoScroll.value || Number(id) === Number(prev)) return
    clearHighlight()
  },
)
</script>

<template>
  <div class="flex h-full min-h-0 flex-col bg-base-100">
    <!-- 无权限 / 功能未开启 -->
    <div
      v-if="!canRead || !chatEnabled"
      class="m-4 rounded-box border border-warning/40 bg-warning/10 px-4 py-6 text-center text-sm"
    >
      <p v-if="!chatEnabled">即时聊天功能当前未开启，请联系超级管理员在管理后台开启。</p>
      <p v-else>当前账号没有使用聊天的权限（chat:read），请联系管理员。</p>
    </div>

    <div v-else class="relative flex min-h-0 flex-1">
      <!-- 左：会话列表 -->
      <aside
        class="min-h-0"
        :class="
          chat.activeId
            ? 'hidden lg:flex lg:w-80 lg:shrink-0 xl:w-96'
            : 'flex w-full lg:w-80 lg:shrink-0 xl:w-96'
        "
      >
        <ChatConversationList
          :conversations="chat.conversations"
          :active-id="chat.activeId"
          :loading="chat.loadingConversations"
          :error="chat.conversationsError"
          :connected="chat.connected"
          :connecting="chat.connecting"
          :typing="chat.typingByConv"
          @select="openConversation"
          @create="canCreate ? (newChatOpen = true) : null"
        />
      </aside>

      <!-- 右：消息流 -->
      <section class="min-h-0 min-w-0 flex-1" :class="chat.activeId ? 'flex' : 'hidden lg:flex'">
        <div v-if="activeConv" class="flex h-full min-h-0 w-full flex-col bg-base-200/30">
          <!-- 会话头部 -->
          <header
            class="flex shrink-0 items-center gap-2 border-b border-base-300 bg-base-100 px-3 py-2"
          >
            <button
              type="button"
              class="btn btn-ghost btn-sm btn-square lg:hidden"
              aria-label="返回会话列表"
              @click="backToList"
            >
              <Icon name="arrow-left" :size="18" />
            </button>
            <UserAvatar :user="currentUserAvatar(activeConv)" :size="34" />
            <div class="min-w-0 flex-1">
              <h2 class="truncate text-sm font-semibold">{{ activeConv.name || '私聊' }}</h2>
              <p class="truncate text-[11px] text-base-content/50">{{ subtitle }}</p>
            </div>
            <!-- 聊天记录搜索与筛选（搜索 / 按日期 / 文件） -->
            <button
              type="button"
              class="btn btn-ghost btn-sm btn-square"
              :class="searchPanelOpen ? 'bg-base-200 text-primary' : ''"
              v-tooltip="'搜索与筛选聊天记录'"
              aria-label="搜索与筛选聊天记录"
              :aria-expanded="searchPanelOpen"
              @click="toggleSearchPanel"
            >
              <Icon name="search" :size="16" />
            </button>
            <!-- 通话入口预留（M9 语音 / 视频规划）：当前仅展示能力占位 -->
            <button
              type="button"
              class="btn btn-ghost btn-sm btn-square"
              disabled
              v-tooltip="'语音 / 视频通话（即将推出）'"
              aria-label="发起通话（即将推出）"
            >
              <Icon name="phone" :size="16" />
            </button>
            <button
              v-if="isGroup"
              type="button"
              class="btn btn-ghost btn-sm"
              v-tooltip="'群聊管理'"
              aria-label="群聊管理"
              @click="groupDialogOpen = true"
            >
              <Icon name="users" :size="16" />
              <span class="hidden sm:inline">群聊管理</span>
            </button>
          </header>

          <!-- 消息滚动区 -->
          <div
            ref="scrollerRef"
            class="min-h-0 flex-1 overflow-y-auto px-3 py-3 sm:px-4"
            @scroll="onScroll"
          >
            <div
              v-if="chat.messagesError"
              class="mb-3 rounded-box border border-error/30 bg-error/10 px-3 py-2 text-xs text-error"
            >
              {{ chat.messagesError }}
            </div>
            <div v-if="chat.activeHasMore" class="mb-3 flex justify-center">
              <button
                type="button"
                class="btn btn-ghost btn-xs"
                :disabled="chat.loadingOlder"
                @click="loadOlderAnchored"
              >
                <span v-if="chat.loadingOlder" class="loading loading-spinner loading-xs"></span>
                <Icon v-else name="chevron-up" :size="13" />
                {{ chat.loadingOlder ? '加载中…' : '加载更早消息' }}
              </button>
            </div>

            <div
              v-if="chat.loadingMessages && !messages.length"
              class="py-10 text-center text-xs opacity-60"
            >
              <span class="loading loading-dots loading-md"></span>
              正在加载消息…
            </div>
            <div
              v-else-if="!messages.length"
              class="flex flex-col items-center gap-2 py-12 text-center text-xs text-base-content/45"
            >
              <Icon name="chat" :size="30" class="text-base-content/25" />
              <p>还没有消息，发一句问候开始聊天吧</p>
            </div>
            <div v-else class="flex flex-col gap-3">
              <div
                v-for="(msg, idx) in messages"
                :key="msg.id || msg.client_msg_id || idx"
                :data-message-id="msg.id || undefined"
                class="group/msg rounded-2xl transition-all duration-300"
                :class="
                  highlightMessageId && Number(msg.id) === highlightMessageId
                    ? '-mx-1.5 bg-warning/10 px-1.5 py-1 ring-2 ring-warning/70'
                    : ''
                "
              >
                <!-- 日期分隔条（对标 Nextcloud Talk 按天分组） -->
                <div
                  v-if="dayLabelFor(idx)"
                  class="my-2 flex items-center gap-3 text-[11px] text-base-content/45"
                  role="separator"
                >
                  <span class="h-px flex-1 bg-base-300"></span>
                  <span>{{ dayLabelFor(idx) }}</span>
                  <span class="h-px flex-1 bg-base-300"></span>
                </div>
                <ChatMessageItem
                  :message="msg"
                  :is-own="isOwnMessage(msg)"
                  :show-sender="showSenderFor(idx)"
                  :reply-message="replyMessageFor(msg)"
                  :allow-reply="canWrite"
                  @reply="setReply"
                  @retry="retryMessage"
                />
              </div>
              <!-- 历史上下文模式尾部：可继续向后加载更新消息 -->
              <div
                v-if="chat.activeHasNewer"
                class="flex flex-col items-center gap-1.5 pb-1 text-center"
              >
                <button
                  type="button"
                  class="btn btn-ghost btn-xs"
                  :disabled="chat.loadingNewer"
                  @click="chat.loadNewer()"
                >
                  <span v-if="chat.loadingNewer" class="loading loading-spinner loading-xs"></span>
                  <Icon v-else name="chevron-down" :size="13" />
                  {{ chat.loadingNewer ? '加载中…' : '加载更新消息' }}
                </button>
                <p class="text-[11px] text-base-content/45">
                  正在查看历史消息，点击「回到最新消息」可同步新消息
                </p>
              </div>
            </div>
          </div>

          <!-- 历史上下文模式提示条：一键回到最新并标记已读 -->
          <div
            v-if="chat.activeHasNewer"
            class="flex shrink-0 items-center justify-center gap-2 border-t border-base-200 bg-base-100/90 px-3 py-1.5"
          >
            <span class="text-[11px] text-base-content/50">正在查看历史消息</span>
            <button type="button" class="btn btn-primary btn-xs" @click="backToLatestAndScroll">
              <Icon name="arrow-down" :size="13" />
              回到最新消息
            </button>
          </div>

          <!-- 正在输入提示 -->
          <div v-if="typingText" class="px-4 pb-1 text-[11px] text-base-content/50">
            {{ typingText }}
          </div>

          <ChatComposer
            :reply-target="replyTarget"
            :disabled="!canWrite"
            :placeholder="
              canWrite
                ? '输入消息，Enter 发送，Shift+Enter 换行'
                : '当前账号仅有只读权限，无法发送消息'
            "
            @send="handleSendText"
            @send-file="handleSendFile"
            @typing="handleTyping"
            @cancel-reply="cancelReply"
          />
        </div>

        <!-- 未选择会话占位 -->
        <div
          v-else
          class="flex h-full w-full flex-col items-center justify-center gap-2 bg-base-100 px-6 text-center"
        >
          <span
            class="flex h-14 w-14 items-center justify-center rounded-full bg-base-200 text-base-content/35"
          >
            <Icon name="chat" :size="28" />
          </span>
          <p class="text-sm font-medium text-base-content/65">选择左侧会话开始聊天</p>
          <p class="text-xs text-base-content/45">支持单聊、群聊、发送文本与网盘文件</p>
          <button
            v-if="canCreate"
            type="button"
            class="btn btn-primary btn-sm mt-1"
            @click="newChatOpen = true"
          >
            <Icon name="plus" :size="15" />
            发起聊天
          </button>
        </div>
      </section>

      <!-- 右侧：聊天记录搜索与筛选（窄屏覆盖整页，宽屏并排显示） -->
      <ChatSearchPanel
        v-if="searchPanelOpen && activeConv"
        :conversation="activeConv"
        class="absolute inset-0 z-30 lg:static lg:z-auto lg:w-80 lg:shrink-0 xl:w-96"
        @close="searchPanelOpen = false"
        @jump="handleJump"
      />
    </div>

    <NewChatDialog
      :open="newChatOpen"
      @close="newChatOpen = false"
      @created="(conv) => openConversation(conv.id)"
    />

    <ChatGroupDialog
      v-if="activeConv && isGroup"
      :open="groupDialogOpen"
      :conversation="activeConv"
      @close="groupDialogOpen = false"
    />
  </div>
</template>
