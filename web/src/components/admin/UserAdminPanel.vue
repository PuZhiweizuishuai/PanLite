<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { deleteUser, listRoles, listUsers, resetUserPassword, setUserStatus } from '@/api/admin'
import { useUserStore } from '@/stores/user'
import { formatDateTime } from '@/utils/format'
import Icon from '@/components/common/Icon.vue'
import AppPagination from '@/components/common/AppPagination.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import UserFormModal from '@/components/admin/UserFormModal.vue'
import UserRolesModal from '@/components/admin/UserRolesModal.vue'
import UserQuotaModal from '@/components/admin/UserQuotaModal.vue'

/**
 * 管理后台 · 用户管理（需要 user:manage；配额设置另需 quota:manage）。
 */
const actor = useUserStore()
const canManageQuota = computed(() => actor.hasPermission('quota:manage'))

const users = ref([])
const roles = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const keyword = ref('')
const status = ref('')
const loading = ref(false)
const error = ref('')
const success = ref('')

const formModal = reactive({ open: false, mode: 'create', target: null })
const rolesModal = reactive({ open: false, target: null })
const quotaModal = reactive({ open: false, target: null })
const resetTarget = ref(null)
const statusTarget = ref(null)
const deleteTarget = ref(null)
const confirmLoading = ref(false)

const passwordReveal = reactive({ open: false, username: '', password: '', copied: false })

const totalPages = computed(() => Math.max(1, Math.ceil(total.value / pageSize.value)))

async function loadUsers() {
  loading.value = true
  error.value = ''
  try {
    const data = await listUsers({
      page: page.value,
      page_size: pageSize.value,
      keyword: keyword.value.trim() || undefined,
      status: status.value || undefined,
    })
    users.value = data?.items ?? []
    total.value = data?.total ?? 0
  } catch (err) {
    error.value = err?.message || '加载用户失败'
    users.value = []
    total.value = 0
  } finally {
    loading.value = false
  }
}

async function loadRoles() {
  try {
    const data = await listRoles()
    roles.value = data?.items ?? []
  } catch {
    roles.value = []
  }
}

function search() {
  page.value = 1
  loadUsers()
}

function goPage(next) {
  const target = Math.min(totalPages.value, Math.max(1, next))
  if (target === page.value) return
  page.value = target
  loadUsers()
}

function openCreate() {
  success.value = ''
  formModal.mode = 'create'
  formModal.target = null
  formModal.open = true
}

function openEdit(item) {
  success.value = ''
  formModal.mode = 'edit'
  formModal.target = item
  formModal.open = true
}

function openRoles(item) {
  success.value = ''
  rolesModal.target = item
  rolesModal.open = true
}

function openQuota(item) {
  success.value = ''
  quotaModal.target = item
  quotaModal.open = true
}

async function onFormSaved({ mode, result }) {
  formModal.open = false
  if (mode === 'create') {
    success.value = `用户 ${result?.user?.username || ''} 已创建`
    if (result?.initial_password) {
      passwordReveal.username = result.user?.username || ''
      passwordReveal.password = result.initial_password
      passwordReveal.copied = false
      passwordReveal.open = true
    }
  } else {
    success.value = '用户资料已更新'
  }
  await Promise.all([loadUsers(), loadRoles()])
}

async function onRolesSaved() {
  const username = rolesModal.target?.username
  rolesModal.open = false
  success.value = `已更新 ${username} 的角色`
  await Promise.all([loadUsers(), loadRoles()])
}

function onQuotaSaved() {
  const username = quotaModal.target?.username
  quotaModal.open = false
  success.value = `已更新 ${username} 的存储配额`
}

async function confirmReset() {
  if (!resetTarget.value) return
  confirmLoading.value = true
  error.value = ''
  try {
    const result = await resetUserPassword(resetTarget.value.id)
    passwordReveal.username = result.user?.username || resetTarget.value.username
    passwordReveal.password = result.initial_password
    passwordReveal.copied = false
    passwordReveal.open = true
    resetTarget.value = null
    success.value = '密码已重置，该用户所有会话已失效'
    await loadUsers()
  } catch (err) {
    error.value = err?.message || '重置密码失败'
  } finally {
    confirmLoading.value = false
  }
}

async function confirmStatus() {
  if (!statusTarget.value) return
  const target = statusTarget.value
  const nextStatus = target.status === 'active' ? 'disabled' : 'active'
  confirmLoading.value = true
  error.value = ''
  try {
    await setUserStatus(target.id, nextStatus)
    statusTarget.value = null
    success.value =
      nextStatus === 'disabled' ? `已禁用 ${target.username}` : `已启用 ${target.username}`
    await loadUsers()
  } catch (err) {
    error.value = err?.message || '更新状态失败'
  } finally {
    confirmLoading.value = false
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return
  const target = deleteTarget.value
  confirmLoading.value = true
  error.value = ''
  try {
    await deleteUser(target.id)
    deleteTarget.value = null
    success.value = `已删除用户 ${target.username}`
    if (users.value.length === 1 && page.value > 1) page.value -= 1
    await Promise.all([loadUsers(), loadRoles()])
  } catch (err) {
    error.value = err?.message || '删除用户失败'
  } finally {
    confirmLoading.value = false
  }
}

async function copyPassword() {
  if (!passwordReveal.password) return
  try {
    await navigator.clipboard?.writeText(passwordReveal.password)
    passwordReveal.copied = true
  } catch {
    passwordReveal.copied = false
  }
}

onMounted(() => {
  loadRoles()
  loadUsers()
})
</script>

<template>
  <div class="flex flex-col gap-4">
    <div class="card border border-base-300 bg-base-100 shadow-sm">
      <div class="card-body gap-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 class="card-title text-base">
              <Icon name="users" :size="18" />
              用户列表
              <span class="badge badge-ghost badge-sm">共 {{ total }} 人</span>
            </h2>
            <p class="mt-1 text-xs text-base-content/60">
              管理账号状态、角色、配额与密码重置；禁用或删除会立即吊销该用户全部会话。
            </p>
          </div>
          <button class="btn btn-primary btn-sm" type="button" @click="openCreate">
            <Icon name="user-plus" :size="16" />
            新建用户
          </button>
        </div>

        <form class="flex flex-wrap items-end gap-2" @submit.prevent="search">
          <label class="input input-sm input-bordered flex w-full max-w-xs items-center gap-2">
            <Icon name="search" :size="15" class="opacity-60" />
            <input
              v-model="keyword"
              type="search"
              class="grow"
              placeholder="搜索用户名 / 昵称 / 邮箱"
              aria-label="搜索用户"
            />
          </label>
          <select
            v-model="status"
            class="select select-sm select-bordered"
            aria-label="状态筛选"
            @change="search"
          >
            <option value="">全部状态</option>
            <option value="active">仅启用</option>
            <option value="disabled">仅禁用</option>
          </select>
          <button class="btn btn-outline btn-sm" type="submit" :disabled="loading">
            <span v-if="loading" class="loading loading-spinner loading-xs"></span>
            查询
          </button>
          <button class="btn btn-ghost btn-sm" type="button" :disabled="loading" @click="loadUsers">
            <Icon name="refresh" :size="15" />
            刷新
          </button>
        </form>

        <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
          <Icon name="exclamation" :size="16" />
          <span>{{ error }}</span>
        </div>
        <div v-if="success" role="status" class="alert alert-success alert-soft py-2 text-sm">
          <Icon name="check-circle" :size="16" />
          <span>{{ success }}</span>
        </div>

        <div class="overflow-x-auto">
          <table class="table table-zebra">
            <thead>
              <tr>
                <th>用户</th>
                <th>邮箱</th>
                <th>角色</th>
                <th>状态</th>
                <th>最近登录</th>
                <th class="text-right">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="loading && !users.length">
                <td colspan="6" class="py-8 text-center text-sm opacity-60">
                  <span class="loading loading-dots loading-sm"></span>
                  正在加载用户…
                </td>
              </tr>
              <tr v-else-if="!users.length">
                <td colspan="6" class="py-8 text-center text-sm text-base-content/60">
                  没有找到匹配的用户
                </td>
              </tr>
              <tr v-for="item in users" :key="item.id">
                <td>
                  <div class="flex items-center gap-2">
                    <UserAvatar :user="item" :size="34" />
                    <div class="min-w-0">
                      <div class="flex items-center gap-1.5">
                        <span class="truncate font-medium">{{
                          item.nickname || item.username
                        }}</span>
                        <span
                          v-if="item.username === actor.user?.username"
                          class="badge badge-ghost badge-xs"
                        >
                          我
                        </span>
                      </div>
                      <div class="truncate text-xs text-base-content/50">@{{ item.username }}</div>
                    </div>
                  </div>
                </td>
                <td class="max-w-48 truncate text-xs">{{ item.email || '-' }}</td>
                <td>
                  <div class="flex flex-wrap gap-1">
                    <span
                      v-for="role in item.roles"
                      :key="role.id"
                      class="badge badge-outline badge-sm"
                    >
                      {{ role.display_name }}
                    </span>
                    <span v-if="!item.roles?.length" class="text-xs text-base-content/40">-</span>
                  </div>
                </td>
                <td>
                  <span
                    class="badge badge-sm"
                    :class="item.status === 'active' ? 'badge-success' : 'badge-error'"
                  >
                    {{ item.status === 'active' ? '启用' : '禁用' }}
                  </span>
                  <span
                    v-if="item.must_change_password"
                    class="badge badge-warning badge-outline badge-sm ml-1"
                    title="下次登录需修改密码"
                  >
                    待改密
                  </span>
                </td>
                <td class="text-xs">{{ formatDateTime(item.last_login_at) }}</td>
                <td>
                  <div class="flex flex-wrap justify-end gap-1">
                    <button class="btn btn-ghost btn-xs" type="button" @click="openEdit(item)">
                      <Icon name="edit" :size="13" />
                      编辑
                    </button>
                    <button class="btn btn-ghost btn-xs" type="button" @click="openRoles(item)">
                      <Icon name="shield" :size="13" />
                      角色
                    </button>
                    <button
                      v-if="canManageQuota"
                      class="btn btn-ghost btn-xs"
                      type="button"
                      @click="openQuota(item)"
                    >
                      <Icon name="database" :size="13" />
                      配额
                    </button>
                    <button class="btn btn-ghost btn-xs" type="button" @click="resetTarget = item">
                      <Icon name="key" :size="13" />
                      重置密码
                    </button>
                    <button
                      class="btn btn-ghost btn-xs"
                      type="button"
                      :disabled="item.id === actor.user?.id"
                      :title="item.id === actor.user?.id ? '不能禁用当前登录账号' : ''"
                      @click="statusTarget = item"
                    >
                      {{ item.status === 'active' ? '禁用' : '启用' }}
                    </button>
                    <button
                      class="btn btn-ghost btn-xs text-error"
                      type="button"
                      :disabled="item.id === actor.user?.id"
                      :title="item.id === actor.user?.id ? '不能删除当前登录账号' : ''"
                      @click="deleteTarget = item"
                    >
                      <Icon name="trash" :size="13" />
                      删除
                    </button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <AppPagination
          :page="page"
          :page-size="pageSize"
          :total="total"
          :disabled="loading"
          @change="({ page: p }) => goPage(p)"
        />
      </div>
    </div>

    <UserFormModal
      :open="formModal.open"
      :mode="formModal.mode"
      :target="formModal.target"
      :roles="roles"
      @cancel="formModal.open = false"
      @saved="onFormSaved"
    />
    <UserRolesModal
      :open="rolesModal.open"
      :target="rolesModal.target"
      :roles="roles"
      @cancel="rolesModal.open = false"
      @saved="onRolesSaved"
    />
    <UserQuotaModal
      :open="quotaModal.open"
      :target="quotaModal.target"
      @cancel="quotaModal.open = false"
      @saved="onQuotaSaved"
    />

    <ConfirmDialog
      :open="Boolean(resetTarget)"
      title="重置用户密码"
      :message="
        resetTarget
          ? `确认重置「${resetTarget.username}」的密码？将生成新的随机初始密码，并吊销其全部会话。`
          : ''
      "
      confirm-text="重置密码"
      :danger="true"
      :loading="confirmLoading"
      @cancel="resetTarget = null"
      @confirm="confirmReset"
    />
    <ConfirmDialog
      :open="Boolean(statusTarget)"
      :title="statusTarget?.status === 'active' ? '禁用用户' : '启用用户'"
      :message="
        statusTarget
          ? statusTarget.status === 'active'
            ? `确认禁用「${statusTarget.username}」？禁用后该用户将无法登录，现有会话立即失效。`
            : `确认启用「${statusTarget.username}」？启用后该用户可重新登录。`
          : ''
      "
      :confirm-text="statusTarget?.status === 'active' ? '确认禁用' : '确认启用'"
      :danger="statusTarget?.status === 'active'"
      :loading="confirmLoading"
      @cancel="statusTarget = null"
      @confirm="confirmStatus"
    />
    <ConfirmDialog
      :open="Boolean(deleteTarget)"
      title="删除用户"
      :message="
        deleteTarget
          ? `确认删除用户「${deleteTarget.username}」？该操作将软删除账号并吊销其全部会话。`
          : ''
      "
      confirm-text="确认删除"
      :danger="true"
      :loading="confirmLoading"
      @cancel="deleteTarget = null"
      @confirm="confirmDelete"
    />

    <!-- 初始密码仅显示一次 -->
    <div
      v-if="passwordReveal.open"
      class="modal modal-open"
      role="dialog"
      aria-modal="true"
      aria-label="初始密码"
    >
      <div class="modal-box max-w-md">
        <h3 class="text-lg font-semibold">初始密码（仅显示一次）</h3>
        <p class="mt-1 text-xs text-base-content/60">
          用户
          <span class="font-mono">{{ passwordReveal.username }}</span>
          的新密码，请立即转交用户，关闭后将无法再次查看。
        </p>
        <div class="mt-3 flex items-center gap-2">
          <input
            :value="passwordReveal.password"
            type="text"
            class="input input-bordered w-full font-mono"
            readonly
            aria-label="初始密码"
            @focus="$event.target.select()"
          />
          <button class="btn btn-outline btn-sm" type="button" @click="copyPassword">
            <Icon name="copy" :size="15" />
            {{ passwordReveal.copied ? '已复制' : '复制' }}
          </button>
        </div>
        <div class="modal-action">
          <button class="btn btn-primary btn-sm" type="button" @click="passwordReveal.open = false">
            我已保存
          </button>
        </div>
      </div>
      <div class="modal-backdrop" @click="passwordReveal.open = false"></div>
    </div>
  </div>
</template>
