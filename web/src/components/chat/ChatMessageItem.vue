<script setup>
import { computed } from 'vue'
import Icon from '@/components/common/Icon.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import { formatBytes } from '@/utils/format'
import { formatMessageTime, previewText, splitTextLinks } from '@/utils/chat'

/**
 * 单条聊天消息：文本 / 文件消息、引用回复、时间与待确认状态。
 * 文本仅按纯文本渲染（链接由 splitTextLinks 拆分为安全片段），不使用 v-html。
 */
const props = defineProps({
  message: { type: Object, required: true },
  isOwn: { type: Boolean, default: false },
  showSender: { type: Boolean, default: false },
  replyMessage: { type: Object, default: null },
  /** 当前用户是否可回复（无 chat:write 权限时隐藏回复入口） */
  allowReply: { type: Boolean, default: true },
})

const emit = defineEmits(['reply', 'retry'])

const segments = computed(() => {
  if (props.message.type !== 'text') return []
  return splitTextLinks(props.message.content || '')
})

const senderUser = computed(() => ({
  avatar: props.message.sender_avatar || '',
  nickname: props.message.sender_name || '?',
}))

const timeText = computed(() => formatMessageTime(props.message.created_at))
const pending = computed(() => Boolean(props.message._pending))
const failed = computed(() => Boolean(props.message._failed))
const file = computed(() => props.message.file || null)

const replyPreview = computed(() => {
  if (props.replyMessage) {
    const name = props.replyMessage.sender_name || ''
    return `${name ? `${name}：` : ''}${previewText(props.replyMessage, 48)}`
  }
  return '引用的消息'
})

function canReply() {
  return props.allowReply && !pending.value && !failed.value && Number(props.message.id) > 0
}
</script>

<template>
  <div class="flex gap-2" :class="isOwn ? 'flex-row-reverse' : 'flex-row'">
    <UserAvatar v-if="!isOwn && showSender" :user="senderUser" :size="34" />
    <div v-else-if="!isOwn" class="w-[34px] shrink-0"></div>

    <div class="flex max-w-[82%] min-w-0 flex-col sm:max-w-[70%]" :class="isOwn ? 'items-end' : 'items-start'">
      <span v-if="showSender && !isOwn" class="mb-0.5 text-[11px] text-base-content/50">
        {{ message.sender_name }}
      </span>

      <!-- 引用回复摘要 -->
      <div
        v-if="message.reply_to_id"
        class="mb-1 max-w-full truncate rounded-md border-l-2 border-primary/60 bg-base-200/70 px-2 py-1 text-[11px] text-base-content/60"
      >
        {{ replyPreview }}
      </div>

      <!-- 文件消息卡片 -->
      <div
        v-if="message.type === 'file'"
        class="overflow-hidden rounded-2xl border text-sm shadow-sm"
        :class="
          isOwn
            ? 'rounded-br-md border-primary/40 bg-primary text-primary-content'
            : 'rounded-bl-md border-base-300 bg-base-100 text-base-content'
        "
      >
        <template v-if="file && file.available">
          <a
            v-if="file.is_image && file.url"
            :href="file.url"
            target="_blank"
            rel="noopener noreferrer"
            class="block bg-base-200/40"
            :title="`查看图片 ${file.name}`"
          >
            <img :src="file.url" :alt="file.name" class="max-h-60 max-w-full object-contain" loading="lazy" />
          </a>
          <div class="flex items-center gap-2.5 px-3 py-2.5">
            <span
              class="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg"
              :class="isOwn ? 'bg-white/15' : 'bg-base-200'"
            >
              <Icon name="file" :size="18" />
            </span>
            <span class="min-w-0 flex-1">
              <span class="block truncate font-medium">{{ file.name }}</span>
              <span class="block text-[11px] opacity-70">{{ formatBytes(file.size) }}</span>
            </span>
            <a
              v-if="file.url"
              :href="file.url"
              target="_blank"
              rel="noopener noreferrer"
              class="btn btn-ghost btn-xs shrink-0"
              :class="isOwn ? 'text-primary-content hover:bg-white/15' : ''"
              :download="file.name"
              :aria-label="`下载 ${file.name}`"
            >
              <Icon name="download" :size="15" />
              下载
            </a>
          </div>
        </template>
        <div v-else class="flex items-center gap-2 px-3 py-2.5 text-xs opacity-80">
          <Icon name="file" :size="16" />
          <span>文件已失效或已被删除</span>
        </div>
        <p
          v-if="message.content"
          class="border-t px-3 py-2 text-sm whitespace-pre-wrap break-words"
          :class="isOwn ? 'border-white/15' : 'border-base-200'"
        >
          {{ message.content }}
        </p>
      </div>

      <!-- 文本消息气泡 -->
      <div
        v-else
        class="rounded-2xl px-3.5 py-2 text-sm leading-relaxed break-words whitespace-pre-wrap shadow-sm"
        :class="
          isOwn
            ? 'rounded-br-md bg-primary text-primary-content'
            : 'rounded-bl-md border border-base-300 bg-base-100 text-base-content'
        "
      >
        <template v-for="(seg, idx) in segments" :key="idx">
          <a
            v-if="seg.type === 'link'"
            :href="seg.href"
            target="_blank"
            rel="noopener noreferrer"
            class="break-all underline underline-offset-2"
            :class="isOwn ? 'text-primary-content' : 'text-primary'"
            >{{ seg.text }}</a
          >
          <template v-else>{{ seg.text }}</template>
        </template>
      </div>

      <span class="mt-0.5 flex items-center gap-1.5 text-[11px] text-base-content/40">
        <span v-if="pending" class="loading loading-spinner loading-xs"></span>
        <template v-if="failed">
          <span class="inline-flex items-center gap-1 text-error">
            <Icon name="exclamation" :size="12" />
            发送失败
          </span>
          <button
            type="button"
            class="link-hover font-medium text-primary"
            @click="emit('retry', message)"
          >
            重试
          </button>
        </template>
        <span v-else>{{ pending ? '发送中…' : timeText }}</span>
        <button
          v-if="canReply()"
          type="button"
          class="link-hover hidden text-[11px] text-primary group-hover/msg:inline sm:inline"
          @click="emit('reply', message)"
        >
          回复
        </button>
      </span>
    </div>
  </div>
</template>
