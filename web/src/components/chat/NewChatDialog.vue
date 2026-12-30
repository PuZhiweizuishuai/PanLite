<script setup>
import { computed, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import { listChatUsers } from '@/api/chat'
import { useChatStore } from '@/stores/chat'
import { useToastStore } from '@/stores/toast'

/**
 * 发起聊天对话框：单聊（选择 1 位用户）/ 群聊（群名称 + 至少 1 位成员）。
 * 用户目录支持关键字搜索（排除自己，仅活跃用户）。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
})

const emit = defineEmits(['close', 'created'])

const chatStore = useChatStore()
const toast = useToastStore()

const mode = ref('dm')
const keyword = ref('')
const users = ref([])
const loadingUsers = ref(false)
const usersError = ref('')
const selectedIds = ref([])
const groupName = ref('')
const submitting = ref(false)
const formError = ref('')
let searchTimer = null
let searchSeq = 0

const canSubmit = computed(() => {
  if (submitting.value) return false
  if (!selectedIds.value.length) return false
  if (mode.value === 'group' && !groupName.value.trim()) return false
  return true
})

async function loadUsers() {
  const seq = ++searchSeq
  loadingUsers.value = true
  usersError.value = ''
  try {
    const res = await listChatUsers(keyword.value.trim())
    if (seq !== searchSeq) return
    users.value = res?.items || []
  } catch (err) {
    if (seq !== searchSeq) return
    usersError.value = err?.message || '加载用户失败'
  } finally {
    if (seq === searchSeq) loadingUsers.value = false
  }
}

function resetState() {
  mode.value = 'dm'
  keyword.value = ''
  users.value = []
  selectedIds.value = []
  groupName.value = ''
  formError.value = ''
  submitting.value = false
  loadUsers()
}

function onKeywordInput() {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => loadUsers(), 250)
}

function toggleUser(user) {
  if (mode.value === 'dm') {
    selectedIds.value = [user.id]
    return
  }
  const idx = selectedIds.value.indexOf(user.id)
  if (idx >= 0) selectedIds.value.splice(idx, 1)
  else selectedIds.value.push(user.id)
}

function switchMode(next) {
  if (mode.value === next) return
  mode.value = next
  selectedIds.value = []
  formError.value = ''
}

function isSelected(user) {
  return selectedIds.value.includes(user.id)
}

function displayName(user) {
  return user.display_name || user.nickname || user.username
}

async function submit() {
  formError.value = ''
  if (!selectedIds.value.length) {
    formError.value = mode.value === 'dm' ? '请选择 1 位聊天对象' : '请至少选择 1 位群成员'
    return
  }
  if (mode.value === 'group' && !groupName.value.trim()) {
    formError.value = '请填写群聊名称'
    return
  }
  submitting.value = true
  try {
    const conv = await chatStore.createConversation({
      type: mode.value,
      name: mode.value === 'group' ? groupName.value.trim() : '',
      member_ids: [...selectedIds.value],
    })
    toast.success(mode.value === 'group' ? '群聊已创建' : '会话已创建')
    emit('created', conv)
    emit('close')
  } catch (err) {
    formError.value = err?.message || '创建会话失败'
  } finally {
    submitting.value = false
  }
}

watch(
  () => props.open,
  (open) => {
    if (open) resetState()
  },
)
</script>

<template>
  <div v-if="open" class="modal modal-open" role="dialog" aria-modal="true" aria-label="发起聊天">
    <div class="modal-box flex max-h-[85vh] max-w-lg flex-col gap-3 p-4">
      <div class="flex items-center justify-between">
        <h2 class="text-base font-semibold">发起聊天</h2>
        <button type="button" class="btn btn-ghost btn-sm btn-square" aria-label="关闭" @click="emit('close')">
          <Icon name="x-mark" :size="16" />
        </button>
      </div>

      <div role="tablist" class="tabs tabs-boxed tabs-sm w-fit">
        <button
          type="button"
          role="tab"
          class="tab"
          :class="{ 'tab-active': mode === 'dm' }"
          @click="switchMode('dm')"
        >
          单聊
        </button>
        <button
          type="button"
          role="tab"
          class="tab"
          :class="{ 'tab-active': mode === 'group' }"
          @click="switchMode('group')"
        >
          群聊
        </button>
      </div>

      <label v-if="mode === 'group'" class="fieldset">
        <span class="fieldset-legend text-xs">群聊名称（1-64 个字符）</span>
        <input
          v-model="groupName"
          type="text"
          class="input input-bordered input-sm w-full"
          maxlength="64"
          placeholder="如：项目协作群"
        />
      </label>

      <label class="input input-bordered input-sm flex w-full items-center gap-2">
        <Icon name="search" :size="14" class="text-base-content/45" />
        <input
          v-model="keyword"
          type="search"
          class="grow bg-transparent text-sm"
          placeholder="搜索用户名 / 昵称"
          aria-label="搜索用户"
          @input="onKeywordInput"
        />
      </label>

      <div v-if="formError" class="alert alert-error alert-soft py-1.5 text-xs">
        {{ formError }}
      </div>

      <div class="min-h-40 flex-1 overflow-y-auto rounded-box border border-base-300">
        <div v-if="loadingUsers" class="py-8 text-center text-xs opacity-60">
          <span class="loading loading-dots loading-sm"></span>
          正在加载用户…
        </div>
        <div v-else-if="usersError" class="px-3 py-6 text-center text-xs text-error">{{ usersError }}</div>
        <div v-else-if="!users.length" class="px-3 py-6 text-center text-xs text-base-content/50">
          没有找到可聊天的用户
        </div>
        <ul v-else class="divide-y divide-base-200">
          <li v-for="u in users" :key="u.id">
            <button
              type="button"
              class="flex w-full items-center gap-2.5 px-3 py-2 text-left transition-colors"
              :class="isSelected(u) ? 'bg-primary/10' : 'hover:bg-base-200/60'"
              @click="toggleUser(u)"
            >
              <UserAvatar :user="{ avatar: u.avatar, nickname: displayName(u) }" :size="32" />
              <span class="min-w-0 flex-1">
                <span class="block truncate text-sm font-medium">{{ displayName(u) }}</span>
                <span class="block truncate text-[11px] text-base-content/45">@{{ u.username }}</span>
              </span>
              <span
                class="flex h-5 w-5 shrink-0 items-center justify-center rounded-full border"
                :class="
                  mode === 'dm'
                    ? isSelected(u)
                      ? 'border-primary bg-primary text-primary-content'
                      : 'border-base-300'
                    : isSelected(u)
                      ? 'border-primary bg-primary text-primary-content'
                      : 'border-base-300'
                "
              >
                <Icon v-if="isSelected(u)" name="check" :size="13" />
              </span>
            </button>
          </li>
        </ul>
      </div>

      <p class="text-xs text-base-content/50">
        {{ mode === 'dm' ? '已选择 1 位聊天对象' : `已选择 ${selectedIds.length} 位成员` }}
      </p>

      <div class="modal-action mt-0">
        <button type="button" class="btn btn-ghost btn-sm" :disabled="submitting" @click="emit('close')">
          取消
        </button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="!canSubmit" @click="submit">
          <span v-if="submitting" class="loading loading-spinner loading-xs"></span>
          {{ mode === 'group' ? '创建群聊' : '开始聊天' }}
        </button>
      </div>
    </div>
    <div class="modal-backdrop" @click="!submitting && emit('close')"></div>
  </div>
</template>
