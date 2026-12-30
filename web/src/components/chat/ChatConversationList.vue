<script setup>
import { computed, ref } from 'vue'
import Icon from '@/components/common/Icon.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import { formatRelativeTime } from '@/utils/format'
import { previewText } from '@/utils/chat'
import { useUserStore } from '@/stores/user'

/**
 * 聊天会话列表（左侧栏）：全部会话 / 本地筛选 / 未读角标 / 连接状态 / 输入中提示。
 */
const props = defineProps({
  conversations: { type: Array, default: () => [] },
  activeId: { type: Number, default: null },
  loading: { type: Boolean, default: false },
  error: { type: String, default: '' },
  connected: { type: Boolean, default: false },
  connecting: { type: Boolean, default: false },
  /** { [convId]: [{ user_id, name }] } 输入中状态（来自 store） */
  typing: { type: Object, default: () => ({}) },
})

const emit = defineEmits(['select', 'create'])

const user = useUserStore()
const keyword = ref('')

const filtered = computed(() => {
  const kw = keyword.value.trim().toLowerCase()
  if (!kw) return props.conversations
  return props.conversations.filter((conv) => {
    const last = previewText(conv.last_message)
    return `${conv.name || ''} ${last}`.toLowerCase().includes(kw)
  })
})

function avatarUser(conv) {
  return { avatar: conv.avatar || '', nickname: conv.name || '聊' }
}

function badgeText(count) {
  return count > 99 ? '99+' : String(count)
}

function isTyping(conv) {
  return (props.typing?.[conv.id] || []).length > 0
}

/** 摘要：群聊带发送者前缀（对标 Nextcloud Talk），输入中时优先显示提示。 */
function lastPreview(conv) {
  if (isTyping(conv)) return '正在输入…'
  const msg = conv.last_message
  if (!msg) return '暂无消息'
  const text = previewText(msg)
  if (conv.type === 'group' && msg.sender_id) {
    const name = Number(msg.sender_id) === Number(user.user?.id) ? '我' : msg.sender_name || ''
    return name ? `${name}：${text}` : text
  }
  return text
}
</script>

<template>
  <div class="flex h-full min-h-0 w-full flex-col border-r border-base-300 bg-base-100">
    <div class="flex items-center justify-between gap-2 border-b border-base-200 px-3 py-2.5">
      <div class="flex min-w-0 items-center gap-2">
        <h1 class="truncate text-base font-semibold">聊天</h1>
        <span
          class="inline-flex items-center gap-1 text-[11px]"
          :class="connected ? 'text-success' : connecting ? 'text-warning' : 'text-base-content/45'"
          :title="connected ? '实时连接已建立' : connecting ? '正在连接…' : '实时连接已断开，将自动重连'"
        >
          <span
            class="inline-block h-1.5 w-1.5 rounded-full"
            :class="connected ? 'bg-success' : connecting ? 'bg-warning' : 'bg-base-content/30'"
          ></span>
          {{ connected ? '在线' : connecting ? '连接中' : '离线' }}
        </span>
      </div>
      <button
        type="button"
        class="btn btn-primary btn-sm btn-square"
        v-tooltip="'发起聊天'"
        aria-label="发起聊天"
        @click="emit('create')"
      >
        <Icon name="plus" :size="16" />
      </button>
    </div>

    <div class="border-b border-base-200 px-3 py-2">
      <label class="input input-bordered input-sm flex w-full items-center gap-2">
        <Icon name="search" :size="14" class="text-base-content/45" />
        <input
          v-model="keyword"
          type="search"
          class="grow bg-transparent text-sm"
          placeholder="搜索会话"
          aria-label="搜索会话"
        />
      </label>
    </div>

    <div v-if="error" class="mx-3 mt-2 rounded-box border border-error/30 bg-error/10 px-3 py-2 text-xs text-error">
      {{ error }}
    </div>

    <div class="min-h-0 flex-1 overflow-y-auto">
      <div v-if="loading && !conversations.length" class="py-10 text-center text-xs opacity-60">
        <span class="loading loading-dots loading-sm"></span>
        正在加载会话…
      </div>
      <div
        v-else-if="!filtered.length"
        class="flex flex-col items-center gap-2 px-4 py-10 text-center text-xs text-base-content/50"
      >
        <Icon name="chat" :size="26" class="text-base-content/25" />
        <p>{{ keyword.trim() ? '没有匹配的会话' : '暂无会话' }}</p>
        <button v-if="!keyword.trim()" type="button" class="btn btn-outline btn-xs" @click="emit('create')">
          发起单聊或群聊
        </button>
      </div>
      <ul v-else class="divide-y divide-base-200/70">
        <li v-for="conv in filtered" :key="conv.id">
          <button
            type="button"
            class="flex w-full items-center gap-3 px-3 py-2.5 text-left transition-colors"
            :class="conv.id === activeId ? 'bg-primary/10' : 'hover:bg-base-200/60'"
            @click="emit('select', conv.id)"
          >
            <UserAvatar
              v-if="conv.type !== 'group' || conv.avatar"
              :user="avatarUser(conv)"
              :size="40"
            />
            <span
              v-else
              class="flex h-10 w-10 shrink-0 items-center justify-center rounded-full bg-secondary/15 text-secondary"
              aria-hidden="true"
            >
              <Icon name="users" :size="20" />
            </span>
            <span class="min-w-0 flex-1">
              <span class="flex items-center justify-between gap-2">
                <span class="truncate text-sm font-medium">{{ conv.name || '私聊' }}</span>
                <span class="shrink-0 text-[11px] text-base-content/45">
                  {{ formatRelativeTime(conv.last_message_at || conv.updated_at) }}
                </span>
              </span>
              <span class="mt-0.5 flex items-center justify-between gap-2">
                <span
                  class="truncate text-xs"
                  :class="isTyping(conv) ? 'text-primary italic' : 'text-base-content/55'"
                >
                  {{ lastPreview(conv) }}
                </span>
                <span
                  v-if="conv.unread_count > 0"
                  class="badge badge-error badge-xs shrink-0 font-semibold text-error-content"
                >
                  {{ badgeText(conv.unread_count) }}
                </span>
              </span>
            </span>
          </button>
        </li>
      </ul>
    </div>
  </div>
</template>
