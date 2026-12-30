<script setup>
import { reactive, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { setPrivacyFolder } from '@/api/privacy'
import { useToastStore } from '@/stores/toast'

/**
 * 设为隐私空间对话框：为文件夹设置隐私密码与自动上锁时长。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  folder: { type: Object, default: null },
})
const emit = defineEmits(['close', 'done'])

const toast = useToastStore()
const form = reactive({ password: '', confirm: '', autoLockMinutes: 15 })
const error = ref('')
const busy = ref(false)

watch(
  () => props.open,
  (open) => {
    if (open) {
      form.password = ''
      form.confirm = ''
      form.autoLockMinutes = 15
      error.value = ''
      busy.value = false
    }
  },
)

async function submit() {
  if (busy.value || !props.folder) return
  error.value = ''
  if (form.password.length < 4) {
    error.value = '隐私密码至少 4 个字符'
    return
  }
  if (form.password !== form.confirm) {
    error.value = '两次输入的隐私密码不一致'
    return
  }
  busy.value = true
  try {
    await setPrivacyFolder({
      file_id: props.folder.id,
      password: form.password,
      auto_lock_minutes: Number(form.autoLockMinutes) || 15,
    })
    toast.success('已设为隐私空间，子树内的分享已自动撤销')
    emit('done')
    emit('close')
  } catch (err) {
    error.value = err?.message || '设置失败，请稍后重试'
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
    aria-label="设为隐私空间"
  >
    <div class="modal-box max-w-md">
      <h3 class="flex items-center gap-2 text-lg font-semibold">
        <Icon name="lock" :size="18" class="text-primary" />
        设为隐私空间
      </h3>
      <p class="mt-2 text-sm text-base-content/60">
        将「{{
          folder?.name || '文件夹'
        }}」设为隐私空间后，整个子树默认隐藏，需输入隐私密码解锁后才能查看、下载与修改；子树内进行中的分享会被撤销，且隐私空间及其子目录不允许再分享。
      </p>
      <form class="mt-4 flex flex-col gap-3" @submit.prevent="submit">
        <div class="alert alert-info alert-soft py-2 text-xs">
          <Icon name="info" :size="16" />
          <span>
            安全边界提示：隐私空间只是访问门禁，文件本身<strong>未加密</strong>——服务器上的文件、数据库与备份中内容仍以明文存放（管理员与磁盘攻击者可见）。如需防磁盘泄露，请配合操作系统全盘加密使用。
          </span>
        </div>
        <label class="form-control w-full">
          <span class="label-text mb-1 text-xs">隐私密码（4–64 个字符）</span>
          <input
            v-model="form.password"
            type="password"
            class="input input-bordered input-sm w-full"
            autocomplete="new-password"
            placeholder="设置独立的隐私密码"
          />
        </label>
        <label class="form-control w-full">
          <span class="label-text mb-1 text-xs">确认隐私密码</span>
          <input
            v-model="form.confirm"
            type="password"
            class="input input-bordered input-sm w-full"
            autocomplete="new-password"
            placeholder="再次输入隐私密码"
          />
        </label>
        <label class="form-control w-full">
          <span class="label-text mb-1 text-xs">自动上锁时长</span>
          <select v-model="form.autoLockMinutes" class="select select-bordered select-sm w-full">
            <option :value="5">5 分钟</option>
            <option :value="15">15 分钟（默认）</option>
            <option :value="30">30 分钟</option>
            <option :value="60">60 分钟</option>
          </select>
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
            <Icon v-else name="lock" :size="15" />
            设为隐私空间
          </button>
        </div>
      </form>
    </div>
    <div class="modal-backdrop" @click="!busy && emit('close')"></div>
  </div>
</template>
