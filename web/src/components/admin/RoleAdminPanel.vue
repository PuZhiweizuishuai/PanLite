<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import {
  createRole,
  deleteRole,
  listPermissions,
  listRoles,
  setRolePermissions,
  updateRole,
} from '@/api/admin'
import { formatDateTime } from '@/utils/format'
import Icon from '@/components/common/Icon.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'

/**
 * 管理后台 · 角色与权限（需要 role:manage）。
 * 角色列表 + 创建 / 编辑 / 删除 + 权限勾选矩阵。
 */
const roles = ref([])
const permissions = ref([])
const loading = ref(false)
const error = ref('')
const success = ref('')

const deleteTarget = ref(null)
const deleting = ref(false)

const roleModal = reactive({ open: false, mode: 'create', target: null })
const roleForm = reactive({ name: '', display_name: '', description: '', permissions: [] })
const roleSaving = ref(false)
const roleError = ref('')

const permModal = reactive({ open: false, target: null, selected: [] })
const permSaving = ref(false)
const permError = ref('')

const matrixSaving = ref(0)

function permKey(perm) {
  return `${perm.resource}:${perm.action}`
}

const permissionGroups = computed(() => {
  const groups = new Map()
  for (const perm of permissions.value) {
    const group = perm.group || '其他'
    if (!groups.has(group)) groups.set(group, [])
    groups.get(group).push(perm)
  }
  return Array.from(groups, ([name, items]) => ({ name, items }))
})

const permissionNameMap = computed(() => {
  const map = new Map()
  for (const perm of permissions.value) {
    map.set(permKey(perm), perm.name)
  }
  return map
})

function permissionName(key) {
  return permissionNameMap.value.get(key) || key
}

function replaceRole(updated) {
  if (!updated) return
  const index = roles.value.findIndex((item) => item.id === updated.id)
  if (index >= 0) roles.value.splice(index, 1, updated)
}

async function loadAll() {
  loading.value = true
  error.value = ''
  try {
    const [roleData, permData] = await Promise.all([listRoles(), listPermissions()])
    roles.value = roleData?.items ?? []
    permissions.value = permData?.items ?? []
  } catch (err) {
    error.value = err?.message || '加载角色与权限失败'
  } finally {
    loading.value = false
  }
}

function openCreate() {
  success.value = ''
  roleError.value = ''
  roleForm.name = ''
  roleForm.display_name = ''
  roleForm.description = ''
  roleForm.permissions = []
  roleModal.mode = 'create'
  roleModal.target = null
  roleModal.open = true
}

function openEdit(role) {
  success.value = ''
  roleError.value = ''
  roleForm.name = role.name
  roleForm.display_name = role.display_name
  roleForm.description = role.description || ''
  roleForm.permissions = []
  roleModal.mode = 'edit'
  roleModal.target = role
  roleModal.open = true
}

function toggleFormPermission(key, checked) {
  if (checked) {
    if (!roleForm.permissions.includes(key)) roleForm.permissions = [...roleForm.permissions, key]
  } else {
    roleForm.permissions = roleForm.permissions.filter((item) => item !== key)
  }
}

async function submitRole() {
  roleError.value = ''
  if (!roleForm.name.trim()) {
    roleError.value = '请输入角色标识'
    return
  }
  if (!roleForm.display_name.trim()) {
    roleError.value = '请输入角色名称'
    return
  }
  roleSaving.value = true
  try {
    if (roleModal.mode === 'create') {
      const created = await createRole({
        name: roleForm.name.trim(),
        display_name: roleForm.display_name.trim(),
        description: roleForm.description.trim(),
        permissions: roleForm.permissions,
      })
      roleModal.open = false
      success.value = `角色「${created.display_name}」已创建`
    } else if (roleModal.target) {
      const updated = await updateRole(roleModal.target.id, {
        name: roleForm.name.trim(),
        display_name: roleForm.display_name.trim(),
        description: roleForm.description.trim(),
      })
      roleModal.open = false
      success.value = `角色「${updated.display_name}」已更新`
    }
    await loadAll()
  } catch (err) {
    roleError.value = err?.message || '保存角色失败'
  } finally {
    roleSaving.value = false
  }
}

function openPermissions(role) {
  success.value = ''
  permError.value = ''
  permModal.target = role
  permModal.selected = [...(role.permissions ?? [])]
  permModal.open = true
}

function togglePermModal(key, checked) {
  if (checked) {
    if (!permModal.selected.includes(key)) permModal.selected = [...permModal.selected, key]
  } else {
    permModal.selected = permModal.selected.filter((item) => item !== key)
  }
}

async function submitPermissions() {
  permError.value = ''
  if (!permModal.target) return
  permSaving.value = true
  try {
    const updated = await setRolePermissions(permModal.target.id, permModal.selected)
    replaceRole(updated)
    permModal.open = false
    success.value = `已更新「${updated.display_name}」的权限点`
  } catch (err) {
    permError.value = err?.message || '保存权限失败'
  } finally {
    permSaving.value = false
  }
}

async function toggleMatrix(role, key, checked) {
  if (role.wildcard || matrixSaving.value) return
  const next = checked
    ? Array.from(new Set([...(role.permissions ?? []), key]))
    : (role.permissions ?? []).filter((item) => item !== key)
  matrixSaving.value = role.id
  error.value = ''
  try {
    const updated = await setRolePermissions(role.id, next)
    replaceRole(updated)
    success.value = `已更新「${updated.display_name}」的权限点`
  } catch (err) {
    error.value = err?.message || '更新权限失败'
  } finally {
    matrixSaving.value = 0
  }
}

async function confirmDelete() {
  if (!deleteTarget.value) return
  const target = deleteTarget.value
  deleting.value = true
  error.value = ''
  try {
    await deleteRole(target.id)
    deleteTarget.value = null
    success.value = `角色「${target.display_name}」已删除`
    await loadAll()
  } catch (err) {
    error.value = err?.message || '删除角色失败'
  } finally {
    deleting.value = false
  }
}

onMounted(loadAll)
</script>

<template>
  <div class="flex flex-col gap-4">
    <div class="card border border-base-300 bg-base-100 shadow-sm">
      <div class="card-body gap-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 class="card-title text-base">
              <Icon name="shield" :size="18" />
              角色管理
              <span class="badge badge-ghost badge-sm">共 {{ roles.length }} 个</span>
            </h2>
            <p class="mt-1 text-xs text-base-content/60">
              内置角色可调整权限点（超级管理员固定通配）；自定义角色可改名与删除，被用户使用或内置角色不可删除。
            </p>
          </div>
          <div class="flex gap-1">
            <button class="btn btn-ghost btn-sm" type="button" :disabled="loading" @click="loadAll">
              <span v-if="loading" class="loading loading-spinner loading-xs"></span>
              <Icon v-else name="refresh" :size="15" />
              刷新
            </button>
            <button class="btn btn-primary btn-sm" type="button" @click="openCreate">
              <Icon name="plus" :size="15" />
              新建角色
            </button>
          </div>
        </div>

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
                <th>角色</th>
                <th>描述</th>
                <th>权限点</th>
                <th>用户数</th>
                <th>创建时间</th>
                <th class="text-right">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="loading && !roles.length">
                <td colspan="6" class="py-8 text-center text-sm opacity-60">
                  <span class="loading loading-dots loading-sm"></span>
                  正在加载角色…
                </td>
              </tr>
              <tr v-for="role in roles" :key="role.id">
                <td>
                  <div class="flex items-center gap-1.5 font-medium">
                    {{ role.display_name }}
                    <span v-if="role.is_builtin" class="badge badge-ghost badge-xs">内置</span>
                    <span v-if="role.wildcard" class="badge badge-primary badge-xs">通配</span>
                  </div>
                  <div class="font-mono text-xs text-base-content/50">{{ role.name }}</div>
                </td>
                <td class="max-w-56 text-xs text-base-content/70">{{ role.description || '-' }}</td>
                <td>
                  <template v-if="role.wildcard">
                    <span class="badge badge-primary badge-outline badge-sm">全部权限</span>
                  </template>
                  <template v-else>
                    <span class="badge badge-outline badge-sm"
                      >{{ role.permissions.length }} 项</span
                    >
                    <div class="mt-1 flex max-w-52 flex-wrap gap-1">
                      <span
                        v-for="key in role.permissions.slice(0, 4)"
                        :key="key"
                        class="badge badge-ghost badge-xs"
                        :title="key"
                      >
                        {{ permissionName(key) }}
                      </span>
                      <span v-if="role.permissions.length > 4" class="text-xs text-base-content/50">
                        +{{ role.permissions.length - 4 }}
                      </span>
                    </div>
                  </template>
                </td>
                <td>{{ role.user_count }}</td>
                <td class="text-xs">{{ formatDateTime(role.created_at, 'YYYY-MM-DD') }}</td>
                <td>
                  <div class="flex flex-wrap justify-end gap-1">
                    <button class="btn btn-ghost btn-xs" type="button" @click="openEdit(role)">
                      <Icon name="edit" :size="13" />
                      编辑
                    </button>
                    <button
                      class="btn btn-ghost btn-xs"
                      type="button"
                      :disabled="role.wildcard"
                      :title="role.wildcard ? '超级管理员权限不可修改' : ''"
                      @click="openPermissions(role)"
                    >
                      <Icon name="key" :size="13" />
                      权限
                    </button>
                    <button
                      class="btn btn-ghost btn-xs text-error"
                      type="button"
                      :disabled="role.is_builtin || role.user_count > 0"
                      :title="
                        role.is_builtin
                          ? '内置角色不可删除'
                          : role.user_count > 0
                            ? '角色仍被用户使用'
                            : ''
                      "
                      @click="deleteTarget = role"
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
      </div>
    </div>

    <div class="card border border-base-300 bg-base-100 shadow-sm">
      <div class="card-body gap-4">
        <div>
          <h2 class="card-title text-base">
            <Icon name="settings" :size="18" />
            权限矩阵
          </h2>
          <p class="mt-1 text-xs text-base-content/60">
            勾选即时保存对应角色的权限点；超级管理员为通配权限，不可修改。
          </p>
        </div>

        <div
          v-if="!roles.length"
          class="rounded-box border border-dashed border-base-300 p-6 text-center text-sm text-base-content/60"
        >
          暂无角色
        </div>
        <div v-else class="overflow-x-auto">
          <table class="table table-sm">
            <thead>
              <tr>
                <th class="min-w-48">权限点</th>
                <th v-for="role in roles" :key="role.id" class="text-center">
                  <div class="text-xs font-semibold">{{ role.display_name }}</div>
                  <div class="font-mono text-[10px] font-normal text-base-content/40">
                    {{ role.name }}
                  </div>
                </th>
              </tr>
            </thead>
            <tbody>
              <template v-for="group in permissionGroups" :key="group.name">
                <tr class="bg-base-200/60">
                  <td :colspan="roles.length + 1" class="py-1 text-xs font-semibold">
                    {{ group.name }}
                  </td>
                </tr>
                <tr v-for="perm in group.items" :key="permKey(perm)">
                  <td>
                    <div class="text-sm">{{ perm.name }}</div>
                    <div class="font-mono text-xs text-base-content/50">{{ permKey(perm) }}</div>
                  </td>
                  <td v-for="role in roles" :key="role.id" class="text-center">
                    <input
                      type="checkbox"
                      class="checkbox checkbox-xs"
                      :checked="role.wildcard || role.permissions.includes(permKey(perm))"
                      :disabled="role.wildcard || matrixSaving === role.id"
                      :aria-label="`${role.display_name} - ${perm.name}`"
                      @change="toggleMatrix(role, permKey(perm), $event.target.checked)"
                    />
                  </td>
                </tr>
              </template>
            </tbody>
          </table>
        </div>
      </div>
    </div>

    <!-- 新建 / 编辑角色 -->
    <div v-if="roleModal.open" class="modal modal-open" role="dialog" aria-modal="true">
      <div class="modal-box max-w-xl">
        <h3 class="text-lg font-semibold">
          {{ roleModal.mode === 'create' ? '新建角色' : '编辑角色' }}
        </h3>

        <div v-if="roleError" role="alert" class="alert alert-error alert-soft mt-3 py-2 text-sm">
          <Icon name="exclamation" :size="16" />
          <span>{{ roleError }}</span>
        </div>

        <form class="mt-3 flex flex-col gap-3" @submit.prevent="submitRole">
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">角色标识（小写字母/数字/下划线）</span>
              <input
                v-model="roleForm.name"
                type="text"
                class="input input-bordered w-full font-mono"
                placeholder="例如 auditor"
                :disabled="
                  roleSaving || (roleModal.mode === 'edit' && roleModal.target?.is_builtin)
                "
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">显示名称</span>
              <input
                v-model="roleForm.display_name"
                type="text"
                class="input input-bordered w-full"
                placeholder="例如 审计员"
                maxlength="64"
                :disabled="roleSaving"
              />
            </label>
          </div>
          <label class="fieldset">
            <span class="fieldset-legend text-xs">描述</span>
            <textarea
              v-model="roleForm.description"
              class="textarea textarea-bordered w-full"
              rows="2"
              maxlength="255"
              :disabled="roleSaving"
            ></textarea>
          </label>

          <div v-if="roleModal.mode === 'create'" class="fieldset">
            <span class="fieldset-legend text-xs">权限点</span>
            <div
              class="flex max-h-64 flex-col gap-3 overflow-y-auto rounded-box border border-base-300 p-3"
            >
              <div v-for="group in permissionGroups" :key="group.name">
                <div class="mb-1 text-xs font-semibold text-base-content/60">{{ group.name }}</div>
                <div class="grid grid-cols-1 gap-1 sm:grid-cols-2">
                  <label
                    v-for="perm in group.items"
                    :key="permKey(perm)"
                    class="label cursor-pointer justify-start gap-2 p-0.5 text-sm"
                  >
                    <input
                      type="checkbox"
                      class="checkbox checkbox-xs"
                      :checked="roleForm.permissions.includes(permKey(perm))"
                      :disabled="roleSaving"
                      @change="toggleFormPermission(permKey(perm), $event.target.checked)"
                    />
                    <span>{{ perm.name }}</span>
                  </label>
                </div>
              </div>
            </div>
          </div>

          <div class="modal-action">
            <button
              class="btn btn-ghost btn-sm"
              type="button"
              :disabled="roleSaving"
              @click="roleModal.open = false"
            >
              取消
            </button>
            <button class="btn btn-primary btn-sm" type="submit" :disabled="roleSaving">
              <span v-if="roleSaving" class="loading loading-spinner loading-xs"></span>
              {{ roleModal.mode === 'create' ? '创建角色' : '保存修改' }}
            </button>
          </div>
        </form>
      </div>
      <div class="modal-backdrop" @click="!roleSaving && (roleModal.open = false)"></div>
    </div>

    <!-- 编辑角色权限点 -->
    <div v-if="permModal.open" class="modal modal-open" role="dialog" aria-modal="true">
      <div class="modal-box max-w-xl">
        <h3 class="text-lg font-semibold">编辑权限点 · {{ permModal.target?.display_name }}</h3>
        <p class="mt-1 text-xs text-base-content/60">
          角色：<span class="font-mono">{{ permModal.target?.name }}</span>
        </p>

        <div v-if="permError" role="alert" class="alert alert-error alert-soft mt-3 py-2 text-sm">
          <Icon name="exclamation" :size="16" />
          <span>{{ permError }}</span>
        </div>

        <div
          class="mt-3 flex max-h-80 flex-col gap-3 overflow-y-auto rounded-box border border-base-300 p-3"
        >
          <div v-for="group in permissionGroups" :key="group.name">
            <div class="mb-1 text-xs font-semibold text-base-content/60">{{ group.name }}</div>
            <div class="grid grid-cols-1 gap-1 sm:grid-cols-2">
              <label
                v-for="perm in group.items"
                :key="permKey(perm)"
                class="label cursor-pointer justify-start gap-2 p-0.5 text-sm"
              >
                <input
                  type="checkbox"
                  class="checkbox checkbox-xs"
                  :checked="permModal.selected.includes(permKey(perm))"
                  :disabled="permSaving"
                  @change="togglePermModal(permKey(perm), $event.target.checked)"
                />
                <span>{{ perm.name }}</span>
              </label>
            </div>
          </div>
        </div>

        <div class="modal-action">
          <button
            class="btn btn-ghost btn-sm"
            type="button"
            :disabled="permSaving"
            @click="permModal.open = false"
          >
            取消
          </button>
          <button
            class="btn btn-primary btn-sm"
            type="button"
            :disabled="permSaving"
            @click="submitPermissions"
          >
            <span v-if="permSaving" class="loading loading-spinner loading-xs"></span>
            保存权限
          </button>
        </div>
      </div>
      <div class="modal-backdrop" @click="!permSaving && (permModal.open = false)"></div>
    </div>

    <ConfirmDialog
      :open="Boolean(deleteTarget)"
      title="删除角色"
      :message="
        deleteTarget
          ? `确认删除自定义角色「${deleteTarget.display_name}」（${deleteTarget.name}）？`
          : ''
      "
      confirm-text="确认删除"
      :danger="true"
      :loading="deleting"
      @cancel="deleteTarget = null"
      @confirm="confirmDelete"
    />
  </div>
</template>
