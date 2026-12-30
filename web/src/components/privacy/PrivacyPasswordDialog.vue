<script setup>
import { reactive, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { resetPrivacyPassword } from '@/api/privacy'
import { usePrivacyStore } from '@/stores/privacy'
import { useToastStore } from '@/stores/toast'

/**
 * 隐私空间密码修改 / 管理员重置对话框。
 * - change：用户已解锁状态下修改密码，成功后后端返回新令牌并刷新会话。
 * - reset：管理员（user:manage）重置指定隐私空间密码并清除冷却与旧令牌。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  mode: { type: String, default: 'change' }, // 'change' | 'reset'
  folderId: { type: [Number, String], default: 0 },
  folderName: { type: String, default: '' },
})
const emit = defineEmits(['close', 'done'])

const privacy = usePrivacyStore()
const toast = useToastStore()
const form = reactive({ password: '', confirm: '' })
const error = ref('')
const busy = ref(false)

const isReset = () => props.mode === 'reset'

watch(
  () => props.open,
  (open) => {
    if (open) {
      form.password = ''
      form.confirm = ''
      error.value = ''
      busy.value = false
    }
  },
)

async function submit() {
  if (busy.value) return
  error.value = ''
  if (form.password.length < 4) {
    error.value = '新隐私密码至少 4 个字符'
    return
  }
  if (form.password.length > 64) {
    error.value = '新隐私密码不能超过 64 个字符'
    return
  }
  if (form.password !== form.confirm) {
    error.value = '两次输入的新隐私密码不一致'
    return
  }
  busy.value = true
  try {
    const id = Number(props.folderId)
    if (isReset()) {
      await resetPrivacyPassword(id, form.password)
      toast.success('隐私空间密码已重置，旧密码与旧解锁令牌已失效')
    } else {
      await privacy.changePassword(id, form.password)
      toast.success('隐私密码已修改，其它标签页的解锁会话已失效')
    }
    emit('done')
    emit('close')
  } catch (err) {
    error.value = err?.message || '操作失败，请稍后重试'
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
    :aria-label="isReset() ? '重置隐私密码' : '修改隐私密码'"
  >
    <div class="modal-box max-w-md">
      <h3 class="flex items-center gap-2 text-lg font-semibold">
        <Icon :name="isReset() ? 'shield' : 'lock'" :size="18" class="text-primary" />
        {{ isReset() ? '重置隐私密码' : '修改隐私密码' }}
      </h3>
      <p class="mt-2 text-sm text-base-content/60">
        {{
          isReset()
            ? `管理员将重置「${folderName || `文件夹 #${folderId}`}」的隐私密码，旧密码、失败冷却与全部旧解锁会话会同时失效。`
            : `为「${folderName || `文件夹 #${folderId}`}」设置新的隐私密码，修改后旧解锁令牌全部失效。`
        }}
      </p>
      <form class="mt-4 flex flex-col gap-3" @submit.prevent="submit">
        <label class="form-control w-full">
          <span class="label-text mb-1 text-xs">
            {{ isReset() ? '新的隐私密码（4–64 个字符）' : '新隐私密码（4–64 个字符）' }}
          </span>
          <input
            v-model="form.password"
            type="password"
            class="input input-bordered input-sm w-full"
            autocomplete="new-password"
            placeholder="请输入新隐私密码"
          />
        </label>
        <label class="form-control w-full">
          <span class="label-text mb-1 text-xs">确认新密码</span>
          <input
            v-model="form.confirm"
            type="password"
            class="input input-bordered input-sm w-full"
            autocomplete="new-password"
            placeholder="再次输入新隐私密码"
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
            <Icon v-else name="check" :size="15" />
            确认{{ isReset() ? '重置' : '修改' }}
          </button>
        </div>
      </form>
    </div>
    <div class="modal-backdrop" @click="!busy && emit('close')"></div>
  </div>
</template>
