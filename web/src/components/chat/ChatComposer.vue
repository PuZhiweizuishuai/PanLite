<script setup>
import { nextTick, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import NoteFilePicker from '@/components/note/NoteFilePicker.vue'
import { previewText } from '@/utils/chat'

/**
 * 消息输入区：文本（Enter 发送 / Shift+Enter 换行）、引用回复、从网盘选择文件发送、正在输入提示。
 */
const props = defineProps({
  disabled: { type: Boolean, default: false },
  replyTarget: { type: Object, default: null },
  /** 输入中回调（store 内部节流） */
  placeholder: { type: String, default: '输入消息，Enter 发送，Shift+Enter 换行' },
})

const emit = defineEmits(['send', 'send-file', 'typing', 'cancel-reply'])

const text = ref('')
const textareaRef = ref(null)
const filePickerOpen = ref(false)
const sending = ref(false)

function autoResize() {
  const el = textareaRef.value
  if (!el) return
  el.style.height = 'auto'
  el.style.height = `${Math.min(el.scrollHeight, 160)}px`
}

watch(text, () => {
  nextTick(autoResize)
  emit('typing', Boolean(text.value.trim()))
})

async function submit() {
  const value = text.value.trim()
  if (!value || props.disabled || sending.value) return
  sending.value = true
  try {
    emit('send', value)
    text.value = ''
  } finally {
    sending.value = false
  }
}

function onKeydown(e) {
  if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) {
    e.preventDefault()
    submit()
  }
}

async function onPickFiles(ids) {
  filePickerOpen.value = false
  const list = Array.isArray(ids) ? ids.filter(Boolean) : []
  if (!list.length) return
  const caption = text.value.trim()
  for (let i = 0; i < list.length; i += 1) {
    emit('send-file', { fileId: list[i], caption: i === 0 ? caption : '' })
  }
  text.value = ''
}
</script>

<template>
  <div class="border-t border-base-300 bg-base-100 px-3 py-2.5">
    <!-- 引用回复提示条 -->
    <div
      v-if="replyTarget"
      class="mb-2 flex items-center gap-2 rounded-lg border-l-2 border-primary bg-base-200/70 px-2.5 py-1.5 text-xs"
    >
      <div class="min-w-0 flex-1">
        <p class="font-medium text-base-content/80">回复 {{ replyTarget.name }}</p>
        <p class="truncate text-base-content/55">{{ previewText(replyTarget.message, 60) }}</p>
      </div>
      <button
        type="button"
        class="btn btn-ghost btn-xs btn-square"
        aria-label="取消回复"
        @click="emit('cancel-reply')"
      >
        <Icon name="x-mark" :size="14" />
      </button>
    </div>

    <div class="flex items-end gap-2">
      <button
        type="button"
        class="btn btn-ghost btn-sm btn-square shrink-0"
        v-tooltip="'发送网盘文件'"
        aria-label="发送网盘文件"
        :disabled="disabled"
        @click="filePickerOpen = true"
      >
        <Icon name="paperclip" :size="18" />
      </button>
      <textarea
        ref="textareaRef"
        v-model="text"
        rows="1"
        class="textarea textarea-bordered min-h-10 max-h-40 flex-1 resize-none py-2 text-sm leading-relaxed"
        :placeholder="placeholder"
        :disabled="disabled"
        aria-label="消息内容"
        @keydown="onKeydown"
      ></textarea>
      <button
        type="button"
        class="btn btn-primary btn-sm shrink-0"
        :disabled="disabled || !text.trim()"
        aria-label="发送消息"
        @click="submit"
      >
        <Icon name="send" :size="16" />
        <span class="hidden sm:inline">发送</span>
      </button>
    </div>

    <NoteFilePicker
      :open="filePickerOpen"
      @cancel="filePickerOpen = false"
      @confirm="onPickFiles"
    />
  </div>
</template>
