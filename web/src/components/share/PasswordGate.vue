<script setup>
import { ref } from 'vue'
import Icon from '@/components/common/Icon.vue'

/**
 * 公开分享密码门禁（docs/05 §7）：校验通过后由父组件持有 X-Share-Token。
 */
const props = defineProps({
  fileName: { type: String, default: '' },
  loading: { type: Boolean, default: false },
  error: { type: String, default: '' },
})

const emit = defineEmits(['submit'])
const password = ref('')
const visible = ref(false)

function submit() {
  if (props.loading) return
  emit('submit', password.value)
}
</script>

<template>
  <div class="mx-auto max-w-md">
    <div class="rounded-box border border-base-300 bg-base-100 p-5 shadow-sm sm:p-6">
      <div class="flex flex-col items-center text-center">
        <span
          class="flex h-12 w-12 items-center justify-center rounded-full bg-primary/10 text-primary"
        >
          <Icon name="lock" :size="24" />
        </span>
        <h1 class="mt-3 text-lg font-semibold">该分享已设置访问密码</h1>
        <p class="mt-1 max-w-full truncate text-sm text-base-content/60">
          「{{ fileName || '受保护的文件' }}」
        </p>
      </div>

      <form class="mt-5 space-y-3" @submit.prevent="submit">
        <label class="input input-bordered flex w-full items-center gap-2">
          <Icon name="key" :size="16" class="text-base-content/50" />
          <input
            v-model="password"
            :type="visible ? 'text' : 'password'"
            class="grow"
            maxlength="64"
            autocomplete="off"
            placeholder="请输入访问密码"
            aria-label="访问密码"
            autofocus
          />
          <button
            type="button"
            class="btn btn-ghost btn-xs btn-square"
            :aria-label="visible ? '隐藏密码' : '显示密码'"
            :title="visible ? '隐藏密码' : '显示密码'"
            @click="visible = !visible"
          >
            <Icon :name="visible ? 'eye-off' : 'eye'" :size="15" />
          </button>
        </label>

        <p
          v-if="error"
          class="flex items-start gap-1.5 rounded-box border border-error/40 bg-error/10 px-3 py-2 text-sm text-error"
        >
          <Icon name="exclamation" :size="16" class="mt-0.5 shrink-0" />
          <span>{{ error }}</span>
        </p>

        <button class="btn btn-primary w-full gap-1" type="submit" :disabled="loading || !password">
          <span v-if="loading" class="loading loading-spinner loading-xs"></span>
          <Icon v-else name="lock" :size="15" />
          解锁查看
        </button>
      </form>
      <p class="mt-3 text-center text-xs text-base-content/45">
        解锁后 2 小时内可继续访问，请勿将密码告知无关人员
      </p>
    </div>
  </div>
</template>
