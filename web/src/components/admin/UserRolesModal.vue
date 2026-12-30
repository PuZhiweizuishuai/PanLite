<script setup>
import { computed, ref, watch } from 'vue'
import { setUserRoles } from '@/api/admin'
import { useUserStore } from '@/stores/user'
import Icon from '@/components/common/Icon.vue'

/**
 * 覆盖用户角色弹窗（管理后台 · 用户管理）。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  target: { type: Object, default: null },
  roles: { type: Array, default: () => [] },
})
const emit = defineEmits(['cancel', 'saved'])

const actor = useUserStore()
const selected = ref([])
const saving = ref(false)
const error = ref('')

const isActorSuper = computed(() => actor.roles.some((role) => role.name === 'super_admin'))
const roleOptions = computed(() =>
  props.roles.filter((role) => role.name !== 'super_admin' || isActorSuper.value),
)

watch(
  () => [props.open, props.target],
  ([open]) => {
    error.value = ''
    if (open && props.target) {
      selected.value = (props.target.roles ?? []).map((role) => role.name)
    }
  },
  { immediate: true },
)

function toggle(name, checked) {
  if (checked) {
    if (!selected.value.includes(name)) selected.value = [...selected.value, name]
  } else {
    selected.value = selected.value.filter((item) => item !== name)
  }
}

async function submit() {
  error.value = ''
  if (!props.target) return
  if (selected.value.length === 0) {
    error.value = '至少选择一个角色'
    return
  }
  saving.value = true
  try {
    const result = await setUserRoles(props.target.id, selected.value)
    emit('saved', result)
  } catch (err) {
    error.value = err?.message || '保存角色失败'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div v-if="open" class="modal modal-open" role="dialog" aria-modal="true">
    <div class="modal-box max-w-md">
      <h3 class="text-lg font-semibold">调整角色</h3>
      <p class="mt-1 text-xs text-base-content/60">
        用户：{{ target?.username }}
        <span v-if="target?.nickname">（{{ target?.nickname }}）</span>
      </p>

      <div v-if="error" role="alert" class="alert alert-error alert-soft mt-3 py-2 text-sm">
        <Icon name="exclamation" :size="16" />
        <span>{{ error }}</span>
      </div>

      <div class="mt-3 flex flex-col gap-2 rounded-box border border-base-300 p-3">
        <label
          v-for="role in roleOptions"
          :key="role.id"
          class="label cursor-pointer justify-start gap-2 p-1"
        >
          <input
            type="checkbox"
            class="checkbox checkbox-sm"
            :checked="selected.includes(role.name)"
            :disabled="saving"
            @change="toggle(role.name, $event.target.checked)"
          />
          <span class="text-sm font-medium">{{ role.display_name }}</span>
          <span class="text-xs text-base-content/50">({{ role.name }})</span>
        </label>
        <span v-if="!roleOptions.length" class="text-xs text-base-content/50">暂无可选角色</span>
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
          保存角色
        </button>
      </div>
    </div>
    <div class="modal-backdrop" @click="!saving && emit('cancel')"></div>
  </div>
</template>
