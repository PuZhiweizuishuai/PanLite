<script setup>
import { computed, reactive, ref, watch } from 'vue'
import { createUser, updateUser } from '@/api/admin'
import { useUserStore } from '@/stores/user'
import Icon from '@/components/common/Icon.vue'

/**
 * 新建 / 编辑用户弹窗（管理后台 · 用户管理）。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  mode: { type: String, default: 'create' },
  target: { type: Object, default: null },
  roles: { type: Array, default: () => [] },
})
const emit = defineEmits(['cancel', 'saved'])

const actor = useUserStore()
const saving = ref(false)
const error = ref('')

const form = reactive({
  username: '',
  nickname: '',
  email: '',
  bio: '',
  password: '',
  roles: [],
  status: 'active',
  must_change_password: false,
  quota_gb: '',
})

const isCreate = computed(() => props.mode === 'create')
const isActorSuper = computed(() => actor.roles.some((role) => role.name === 'super_admin'))
const roleOptions = computed(() =>
  props.roles.filter((role) => role.name !== 'super_admin' || isActorSuper.value),
)

function resetForm() {
  error.value = ''
  if (isCreate.value || !props.target) {
    form.username = ''
    form.nickname = ''
    form.email = ''
    form.bio = ''
    form.password = ''
    form.status = 'active'
    form.must_change_password = false
    form.quota_gb = ''
    const defaultRole = props.roles.find((role) => role.name === 'user')
    form.roles = defaultRole ? [defaultRole.name] : []
    return
  }
  form.username = props.target.username || ''
  form.nickname = props.target.nickname || ''
  form.email = props.target.email || ''
  form.bio = props.target.bio || ''
  form.password = ''
  form.status = props.target.status || 'active'
  form.must_change_password = Boolean(props.target.must_change_password)
  form.quota_gb = ''
  form.roles = (props.target.roles ?? []).map((role) => role.name)
}

watch(
  () => [props.open, props.mode, props.target],
  ([open]) => {
    if (open) resetForm()
  },
  { immediate: true },
)

function toggleRole(name, checked) {
  if (checked) {
    if (!form.roles.includes(name)) form.roles = [...form.roles, name]
  } else {
    form.roles = form.roles.filter((item) => item !== name)
  }
}

async function submit() {
  error.value = ''
  if (isCreate.value) {
    if (!form.username.trim()) {
      error.value = '请输入用户名'
      return
    }
    if (form.roles.length === 0 && roleOptions.value.length > 0) {
      error.value = '至少选择一个角色'
      return
    }
  } else if (!form.nickname.trim()) {
    error.value = '昵称不能为空'
    return
  }

  saving.value = true
  try {
    if (isCreate.value) {
      const payload = {
        username: form.username.trim(),
        nickname: form.nickname.trim(),
        email: form.email.trim(),
        bio: form.bio.trim(),
        roles: form.roles,
        status: form.status,
        must_change_password: form.must_change_password,
      }
      if (form.password) payload.password = form.password
      if (String(form.quota_gb).trim() !== '') {
        const gb = Number(form.quota_gb)
        if (!Number.isFinite(gb) || gb < 0) {
          error.value = '配额需为不小于 0 的数字'
          saving.value = false
          return
        }
        payload.quota_bytes = Math.round(gb * 1024 * 1024 * 1024)
      }
      const result = await createUser(payload)
      emit('saved', { mode: 'create', result })
    } else {
      const result = await updateUser(props.target.id, {
        nickname: form.nickname.trim(),
        email: form.email.trim(),
        bio: form.bio.trim(),
      })
      emit('saved', { mode: 'edit', result })
    }
  } catch (err) {
    error.value = err?.message || '操作失败，请稍后重试'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div v-if="open" class="modal modal-open" role="dialog" aria-modal="true">
    <div class="modal-box max-w-xl">
      <h3 class="text-lg font-semibold">{{ isCreate ? '新建用户' : '编辑用户' }}</h3>

      <div v-if="error" role="alert" class="alert alert-error alert-soft mt-3 py-2 text-sm">
        <Icon name="exclamation" :size="16" />
        <span>{{ error }}</span>
      </div>

      <form class="mt-3 flex flex-col gap-3" @submit.prevent="submit">
        <div v-if="isCreate" class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <label class="fieldset">
            <span class="fieldset-legend text-xs">用户名</span>
            <input
              v-model="form.username"
              type="text"
              class="input input-bordered w-full"
              placeholder="3-32 位字母、数字或 _ . -"
              :disabled="saving"
            />
          </label>
          <label class="fieldset">
            <span class="fieldset-legend text-xs">初始密码（可选）</span>
            <input
              v-model="form.password"
              type="password"
              class="input input-bordered w-full"
              placeholder="留空自动生成"
              autocomplete="new-password"
              :disabled="saving"
            />
          </label>
        </div>

        <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <label class="fieldset">
            <span class="fieldset-legend text-xs">昵称</span>
            <input
              v-model="form.nickname"
              type="text"
              class="input input-bordered w-full"
              placeholder="留空同用户名"
              maxlength="64"
              :disabled="saving"
            />
          </label>
          <label class="fieldset">
            <span class="fieldset-legend text-xs">邮箱</span>
            <input
              v-model="form.email"
              type="email"
              class="input input-bordered w-full"
              placeholder="可留空"
              :disabled="saving"
            />
          </label>
        </div>

        <label class="fieldset">
          <span class="fieldset-legend text-xs">简介</span>
          <textarea
            v-model="form.bio"
            class="textarea textarea-bordered w-full"
            rows="2"
            maxlength="500"
            :disabled="saving"
          ></textarea>
        </label>

        <template v-if="isCreate">
          <div class="fieldset">
            <span class="fieldset-legend text-xs">角色</span>
            <div class="flex flex-wrap gap-3 rounded-box border border-base-300 p-3">
              <label
                v-for="role in roleOptions"
                :key="role.id"
                class="label cursor-pointer gap-1.5 p-0 text-sm"
              >
                <input
                  type="checkbox"
                  class="checkbox checkbox-sm"
                  :checked="form.roles.includes(role.name)"
                  :disabled="saving"
                  @change="toggleRole(role.name, $event.target.checked)"
                />
                <span>{{ role.display_name }}</span>
                <span class="text-xs text-base-content/50">({{ role.name }})</span>
              </label>
              <span v-if="!roleOptions.length" class="text-xs text-base-content/50">
                暂无可选角色
              </span>
            </div>
          </div>

          <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">状态</span>
              <select
                v-model="form.status"
                class="select select-bordered w-full"
                :disabled="saving"
              >
                <option value="active">启用</option>
                <option value="disabled">禁用</option>
              </select>
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">配额（GB，可留空）</span>
              <input
                v-model="form.quota_gb"
                type="number"
                min="0"
                step="0.1"
                class="input input-bordered w-full"
                placeholder="留空使用默认"
                :disabled="saving"
              />
            </label>
            <div class="fieldset">
              <span class="fieldset-legend text-xs">登录设置</span>
              <label class="label cursor-pointer justify-start gap-2">
                <input
                  v-model="form.must_change_password"
                  type="checkbox"
                  class="checkbox checkbox-sm"
                  :disabled="saving"
                />
                <span class="text-sm">首次登录强制改密</span>
              </label>
            </div>
          </div>
          <p v-if="!form.password" class="text-xs text-base-content/50">
            初始密码留空时会由系统随机生成（16
            位），并在创建成功后仅显示一次；同时勾选首次登录强制改密。
          </p>
        </template>

        <div class="modal-action">
          <button
            class="btn btn-ghost btn-sm"
            type="button"
            :disabled="saving"
            @click="emit('cancel')"
          >
            取消
          </button>
          <button class="btn btn-primary btn-sm" type="submit" :disabled="saving">
            <span v-if="saving" class="loading loading-spinner loading-xs"></span>
            {{ isCreate ? '创建用户' : '保存修改' }}
          </button>
        </div>
      </form>
    </div>
    <div class="modal-backdrop" @click="!saving && emit('cancel')"></div>
  </div>
</template>
