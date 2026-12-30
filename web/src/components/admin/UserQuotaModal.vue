<script setup>
import { computed, ref, watch } from 'vue'
import { setUserQuota } from '@/api/admin'
import Icon from '@/components/common/Icon.vue'

/**
 * 设置用户配额弹窗（需要 quota:manage 权限；0 表示不限）。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  target: { type: Object, default: null },
})
const emit = defineEmits(['cancel', 'saved'])

const value = ref(0)
const unit = ref('GB')
const saving = ref(false)
const error = ref('')

const bytes = computed(() => {
  const num = Number(value.value)
  if (!Number.isFinite(num) || num < 0) return NaN
  const factor = unit.value === 'MB' ? 1024 * 1024 : 1024 * 1024 * 1024
  return Math.round(num * factor)
})

watch(
  () => [props.open, props.target],
  ([open]) => {
    error.value = ''
    if (open) {
      value.value = 0
      unit.value = 'GB'
    }
  },
  { immediate: true },
)

async function submit() {
  error.value = ''
  if (!props.target) return
  if (Number.isNaN(bytes.value)) {
    error.value = '请输入不小于 0 的数字'
    return
  }
  saving.value = true
  try {
    const summary = await setUserQuota(props.target.id, {
      policy_id: 0,
      quota_bytes: bytes.value,
    })
    emit('saved', summary)
  } catch (err) {
    error.value = err?.message || '设置配额失败'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div v-if="open" class="modal modal-open" role="dialog" aria-modal="true">
    <div class="modal-box max-w-md">
      <h3 class="text-lg font-semibold">设置存储配额</h3>
      <p class="mt-1 text-xs text-base-content/60">
        用户：{{ target?.username }}；配额针对系统分配空间（覆盖管理员配置的全部系统存储池），填 0 表示不限。
      </p>

      <div v-if="error" role="alert" class="alert alert-error alert-soft mt-3 py-2 text-sm">
        <Icon name="exclamation" :size="16" />
        <span>{{ error }}</span>
      </div>

      <div class="mt-3 flex items-end gap-2">
        <label class="fieldset flex-1">
          <span class="fieldset-legend text-xs">配额大小</span>
          <input
            v-model="value"
            type="number"
            min="0"
            step="0.1"
            class="input input-bordered w-full"
            :disabled="saving"
          />
        </label>
        <label class="fieldset w-28">
          <span class="fieldset-legend text-xs">单位</span>
          <select v-model="unit" class="select select-bordered w-full" :disabled="saving">
            <option value="GB">GB</option>
            <option value="MB">MB</option>
          </select>
        </label>
      </div>

      <div class="modal-action">
        <button
          class="btn btn-ghost btn-sm"
          type="button"
          :disabled="saving"
          @click="emit('cancel')"
        >
          取消
        </button>
        <button class="btn btn-primary btn-sm" type="button" :disabled="saving" @click="submit">
          <span v-if="saving" class="loading loading-spinner loading-xs"></span>
          保存配额
        </button>
      </div>
    </div>
    <div class="modal-backdrop" @click="!saving && emit('cancel')"></div>
  </div>
</template>
