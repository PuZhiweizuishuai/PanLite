<script setup>
import { ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { usePrivacyStore } from '@/stores/privacy'
import { useToastStore } from '@/stores/toast'

/**
 * 隐私空间解锁对话框：输入隐私密码换取 X-Privacy-Token 会话。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  folderId: { type: [Number, String], default: 0 },
  folderName: { type: String, default: '' },
})
const emit = defineEmits(['close', 'unlocked'])

const privacy = usePrivacyStore()
const toast = useToastStore()

const password = ref('')
const error = ref('')
const busy = ref(false)

watch(
  () => props.open,
  (open) => {
    if (open) {
      password.value = ''
      error.value = ''
      busy.value = false
    }
  },
)

function formatCooldown(err) {
  if (err?.code === 70003) {
    return err?.message || '失败次数过多，已临时冻结，请稍后再试'
  }
  return err?.message || '解锁失败，请稍后重试'
}

async function submit() {
  if (busy.value) return
  if (!password.value) {
    error.value = '请输入隐私密码'
    return
  }
  busy.value = true
  error.value = ''
  try {
    await privacy.unlock(Number(props.folderId), password.value)
    password.value = ''
    toast.success('隐私空间已解锁，将在闲置后自动上锁')
    emit('unlocked')
    emit('close')
  } catch (err) {
    error.value = formatCooldown(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div
    v-if="open"
    class="modal modal-open"
    role="dialog"
    aria-modal="true"
    aria-label="解锁隐私空间"
  >
    <div class="modal-box max-w-md">
      <div class="flex items-start justify-between gap-2">
        <h3 class="flex items-center gap-2 text-lg font-semibold">
          <span
            class="inline-flex h-8 w-8 items-center justify-center rounded-lg bg-primary/10 text-primary"
          >
            <Icon name="lock" :size="18" />
          </span>
          解锁隐私空间
        </h3>
        <button
          class="btn btn-ghost btn-xs btn-square"
          type="button"
          aria-label="关闭"
          :disabled="busy"
          @click="emit('close')"
        >
          <Icon name="x-mark" :size="15" />
        </button>
      </div>
      <p class="mt-2 text-sm text-base-content/60">
        已进入「{{
          folderName || `文件夹 #${folderId}`
        }}」的隐私保护范围。请输入隐私密码完成解锁；解锁仅在当前标签页生效。
      </p>
      <form class="mt-4 flex flex-col gap-3" @submit.prevent="submit">
        <label class="input input-bordered flex items-center gap-2">
          <Icon name="lock" :size="16" class="text-base-content/50" />
          <input
            v-model="password"
            type="password"
            class="grow"
            autocomplete="off"
            placeholder="请输入隐私密码"
            aria-label="隐私密码"
            autofocus
          />
        </label>
        <div v-if="error" class="alert alert-error alert-soft py-2 text-sm">
          <Icon name="exclamation" :size="16" />
          <span>{{ error }}</span>
        </div>
        <div class="modal-action mt-1">
          <button
            class="btn btn-ghost btn-sm"
            type="button"
            :disabled="busy"
            @click="emit('close')"
          >
            取消
          </button>
          <button class="btn btn-primary btn-sm gap-1" type="submit" :disabled="busy">
            <span v-if="busy" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="unlock" :size="15" />
            解锁
          </button>
        </div>
      </form>
    </div>
    <div class="modal-backdrop" @click="!busy && emit('close')"></div>
  </div>
</template>
