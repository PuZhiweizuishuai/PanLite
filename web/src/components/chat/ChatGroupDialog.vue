<script setup>
import { computed, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import { listChatUsers } from '@/api/chat'
import { useChatStore } from '@/stores/chat'
import { useToastStore } from '@/stores/toast'
import { useUserStore } from '@/stores/user'

/**
 * 群聊管理：修改群名、添加 / 移除成员（群主或管理员）、退出群聊（群主即解散群聊）。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  conversation: { type: Object, default: null },
})

const emit = defineEmits(['close', 'updated'])

const chatStore = useChatStore()
const toast = useToastStore()
const userStore = useUserStore()

const name = ref('')
const candidates = ref([])
const loadingCandidates = ref(false)
const keyword = ref('')
const errorMsg = ref('')
const submitting = ref(false)
const confirmState = ref({ open: false, type: '', member: null })
let searchTimer = null

const isGroup = computed(() => props.conversation?.type === 'group')
const canManage = computed(
  () => isGroup.value && ['owner', 'admin'].includes(props.conversation?.my_role),
)
const isOwner = computed(() => props.conversation?.my_role === 'owner')
const members = computed(() => props.conversation?.members || [])
const memberIds = computed(() => new Set(members.value.map((m) => m.user_id)))

const confirmTitle = computed(() =>
  confirmState.value.type === 'remove'
    ? '移除群成员'
    : isOwner.value
      ? '解散群聊'
      : '退出群聊',
)
const confirmMessage = computed(() => {
  const member = confirmState.value.member
  if (confirmState.value.type === 'remove') {
    return `确定将 ${member?.display_name || member?.username || '该成员'} 移出群聊吗？移除后对方将无法继续查看和发送消息。`
  }
  return isOwner.value
    ? '解散后所有成员将无法继续查看该群聊，操作不可恢复，确定解散吗？'
    : '退出后你将无法继续查看和发送该群聊消息，确定退出吗？'
})
const confirmText = computed(() => {
  if (confirmState.value.type === 'remove') return '移除'
  return isOwner.value ? '解散群聊' : '退出群聊'
})

function displayName(item) {
  return item.display_name || item.nickname || item.username
}

function avatarUser(item) {
  return { avatar: item.avatar || '', nickname: displayName(item) }
}

async function loadCandidates() {
  loadingCandidates.value = true
  try {
    const res = await listChatUsers(keyword.value.trim())
    candidates.value = (res?.items || []).filter((u) => !memberIds.value.has(u.id))
  } catch {
    candidates.value = []
  } finally {
    loadingCandidates.value = false
  }
}

function onKeywordInput() {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(loadCandidates, 250)
}

function resetState() {
  name.value = props.conversation?.name || ''
  keyword.value = ''
  candidates.value = []
  errorMsg.value = ''
  submitting.value = false
  confirmState.value = { open: false, type: '', member: null }
  if (canManage.value) loadCandidates()
}

async function saveName() {
  const next = name.value.trim()
  if (!next || next.length > 64) {
    errorMsg.value = '群聊名称长度需为 1-64 个字符'
    return
  }
  if (next === props.conversation?.name) return
  errorMsg.value = ''
  submitting.value = true
  try {
    const conv = await chatStore.updateConversation(props.conversation.id, { name: next })
    emit('updated', conv)
    toast.success('群聊名称已更新')
  } catch (err) {
    errorMsg.value = err?.message || '修改群聊名称失败'
  } finally {
    submitting.value = false
  }
}

async function addMember(user) {
  errorMsg.value = ''
  submitting.value = true
  try {
    const conv = await chatStore.updateConversation(props.conversation.id, {
      add_member_ids: [user.id],
    })
    emit('updated', conv)
    candidates.value = candidates.value.filter((item) => item.id !== user.id)
    toast.success(`已邀请 ${displayName(user)} 加入群聊`)
  } catch (err) {
    errorMsg.value = err?.message || '添加成员失败'
  } finally {
    submitting.value = false
  }
}

function askRemove(member) {
  confirmState.value = { open: true, type: 'remove', member }
}

function askLeave() {
  confirmState.value = { open: true, type: 'leave', member: null }
}

async function doConfirm() {
  const { type, member } = confirmState.value
  errorMsg.value = ''
  submitting.value = true
  try {
    if (type === 'remove') {
      const conv = await chatStore.updateConversation(props.conversation.id, {
        remove_member_ids: [member.user_id],
      })
      emit('updated', conv)
      toast.success('成员已移除')
      if (canManage.value) loadCandidates()
    } else {
      await chatStore.leaveConversation(props.conversation.id)
      emit('close')
    }
    confirmState.value = { open: false, type: '', member: null }
  } catch (err) {
    errorMsg.value = err?.message || '操作失败'
    confirmState.value = { open: false, type: '', member: null }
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
  <div v-if="open && conversation" class="modal modal-open" role="dialog" aria-modal="true" aria-label="群聊管理">
    <div class="modal-box flex max-h-[85vh] max-w-lg flex-col gap-3 p-4">
      <div class="flex items-center justify-between">
        <h2 class="text-base font-semibold">群聊管理</h2>
        <button type="button" class="btn btn-ghost btn-sm btn-square" aria-label="关闭" @click="emit('close')">
          <Icon name="x-mark" :size="16" />
        </button>
      </div>

      <div v-if="errorMsg" class="alert alert-error alert-soft py-1.5 text-xs">{{ errorMsg }}</div>

      <template v-if="canManage">
        <div class="fieldset">
          <span class="fieldset-legend text-xs">群聊名称</span>
          <div class="join w-full">
            <input
              v-model="name"
              type="text"
              class="input input-bordered input-sm join-item w-full"
              maxlength="64"
            />
            <button
              type="button"
              class="btn btn-outline btn-sm join-item"
              :disabled="submitting || !name.trim() || name.trim() === conversation.name"
              @click="saveName"
            >
              保存名称
            </button>
          </div>
        </div>
      </template>

      <div class="min-h-0 flex-1 overflow-y-auto">
        <h3 class="mb-1.5 text-xs font-semibold text-base-content/60">
          群成员（{{ members.length }}）
        </h3>
        <ul class="divide-y divide-base-200 rounded-box border border-base-300">
          <li v-for="m in members" :key="m.user_id" class="flex items-center gap-2.5 px-3 py-2">
            <UserAvatar :user="avatarUser(m)" :size="30" />
            <span class="min-w-0 flex-1">
              <span class="flex items-center gap-1.5">
                <span class="truncate text-sm">{{ m.display_name || m.username }}</span>
                <span v-if="m.role === 'owner'" class="badge badge-primary badge-xs">群主</span>
                <span v-else-if="m.role === 'admin'" class="badge badge-ghost badge-xs">管理员</span>
                <span v-if="m.user_id === userStore.user?.id" class="badge badge-ghost badge-xs">我</span>
              </span>
              <span class="block truncate text-[11px] text-base-content/45">@{{ m.username }}</span>
            </span>
            <button
              v-if="canManage && m.role !== 'owner' && m.user_id !== userStore.user?.id"
              type="button"
              class="btn btn-ghost btn-xs text-error"
              :disabled="submitting"
              @click="askRemove(m)"
            >
              移除
            </button>
          </li>
        </ul>

        <template v-if="canManage">
          <h3 class="mt-3 mb-1.5 text-xs font-semibold text-base-content/60">邀请成员</h3>
          <label class="input input-bordered input-sm mb-2 flex w-full items-center gap-2">
            <Icon name="search" :size="14" class="text-base-content/45" />
            <input
              v-model="keyword"
              type="search"
              class="grow bg-transparent text-sm"
              placeholder="搜索用户名 / 昵称"
              aria-label="搜索可邀请用户"
              @input="onKeywordInput"
            />
          </label>
          <div class="rounded-box border border-base-300">
            <div v-if="loadingCandidates" class="py-4 text-center text-xs opacity-60">
              <span class="loading loading-dots loading-sm"></span>
            </div>
            <p v-else-if="!candidates.length" class="px-3 py-4 text-center text-xs text-base-content/50">
              没有可邀请的用户
            </p>
            <ul v-else class="divide-y divide-base-200">
              <li v-for="u in candidates" :key="u.id" class="flex items-center gap-2.5 px-3 py-1.5">
                <UserAvatar :user="avatarUser(u)" :size="26" />
                <span class="min-w-0 flex-1 truncate text-sm">{{ displayName(u) }}</span>
                <button
                  type="button"
                  class="btn btn-outline btn-xs"
                  :disabled="submitting"
                  @click="addMember(u)"
                >
                  添加
                </button>
              </li>
            </ul>
          </div>
        </template>
      </div>

      <div class="flex items-center justify-between gap-2 border-t border-base-200 pt-3">
        <button
          type="button"
          class="btn btn-error btn-outline btn-sm"
          :disabled="submitting"
          @click="askLeave"
        >
          <Icon name="logout" :size="15" />
          {{ isOwner ? '解散群聊' : '退出群聊' }}
        </button>
        <button type="button" class="btn btn-ghost btn-sm" @click="emit('close')">关闭</button>
      </div>
    </div>
    <div class="modal-backdrop" @click="!submitting && emit('close')"></div>

    <ConfirmDialog
      :open="confirmState.open"
      :title="confirmTitle"
      :message="confirmMessage"
      :confirm-text="confirmText"
      :danger="true"
      :loading="submitting"
      @cancel="confirmState.open = false"
      @confirm="doConfirm"
    />
  </div>
</template>
