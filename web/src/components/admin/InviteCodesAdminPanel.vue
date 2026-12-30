<script setup>
import { onMounted, reactive, ref } from 'vue'
import { deleteInviteCode, generateInviteCodes, listInviteCodes } from '@/api/admin'
import { formatDateTime } from '@/utils/format'
import { useToastStore } from '@/stores/toast'
import Icon from '@/components/common/Icon.vue'
import AppPagination from '@/components/common/AppPagination.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'

/**
 * 管理后台 · 邀请码管理：
 * 邀请码独立存储，按 UUID 生成，一码一用；使用后记录使用人、使用时间与来源 IP。
 */
const toast = useToastStore()
const loading = ref(false)
const generating = ref(false)
const error = ref('')
const statusFilter = ref('')
const generateForm = reactive({ count: 1, note: '' })
const page = reactive({ items: [], total: 0, page: 1, page_size: 10 })
const deleteState = reactive({ open: false, item: null, busy: false })

const statusMeta = {
  unused: { label: '未使用', badge: 'badge-success' },
  used: { label: '已使用', badge: 'badge-ghost' },
}

function statusBadge(status) {
  return statusMeta[status] ?? { label: status, badge: 'badge-ghost' }
}

async function load(nextPage = page.page) {
  loading.value = true
  error.value = ''
  try {
    const params = { page: nextPage, page_size: page.page_size }
    if (statusFilter.value) params.status = statusFilter.value
    const data = await listInviteCodes(params)
    Object.assign(page, {
      items: data?.items ?? [],
      total: data?.total ?? 0,
      page: data?.page ?? nextPage,
      page_size: data?.page_size ?? page.page_size,
    })
  } catch (err) {
    error.value = err?.message || '加载邀请码列表失败'
  } finally {
    loading.value = false
  }
}

function onFilterChange() {
  load(1)
}

async function generate() {
  error.value = ''
  const count = Number(generateForm.count)
  if (!Number.isInteger(count) || count < 1 || count > 20) {
    error.value = '生成数量需为 1-20 的整数'
    return
  }
  generating.value = true
  try {
    const data = await generateInviteCodes({ count, note: generateForm.note.trim() })
    const created = data?.items?.length ?? 0
    generateForm.note = ''
    toast.success(`已生成 ${created || count} 个邀请码`)
    await load(1)
  } catch (err) {
    error.value = err?.message || '生成邀请码失败'
    toast.error(error.value)
  } finally {
    generating.value = false
  }
}

async function copyCode(code) {
  try {
    await navigator.clipboard.writeText(code)
    toast.success('邀请码已复制')
  } catch {
    toast.error('复制失败，请手动选择复制')
  }
}

function askDelete(item) {
  deleteState.open = true
  deleteState.item = item
  deleteState.busy = false
}

async function confirmDelete() {
  const item = deleteState.item
  if (!item || deleteState.busy) return
  deleteState.busy = true
  try {
    await deleteInviteCode(item.id)
    deleteState.open = false
    toast.success('邀请码已删除')
    if (page.items.length === 1 && page.page > 1) {
      await load(page.page - 1)
    } else {
      await load(page.page)
    }
  } catch (err) {
    toast.error(err?.message || '删除邀请码失败')
  } finally {
    deleteState.busy = false
  }
}

onMounted(() => load(1))
</script>

<template>
  <div class="flex flex-col gap-4">
    <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
      <Icon name="exclamation" :size="16" />
      <span>{{ error }}</span>
    </div>

    <!-- 生成邀请码 -->
    <div class="rounded-box border border-base-300 bg-base-200/40 p-3">
      <div class="flex flex-col gap-3 md:flex-row md:items-end">
        <label class="fieldset">
          <span class="fieldset-legend text-xs">生成数量（1-20）</span>
          <input
            v-model.number="generateForm.count"
            type="number"
            min="1"
            max="20"
            class="input input-bordered input-sm w-28"
            :disabled="generating"
          />
        </label>
        <label class="fieldset flex-1">
          <span class="fieldset-legend text-xs">备注（可选，最多 255 字符）</span>
          <input
            v-model="generateForm.note"
            type="text"
            maxlength="255"
            class="input input-bordered input-sm w-full"
            placeholder="例如：2026 年活动 / 某合作方"
            :disabled="generating"
          />
        </label>
        <button
          class="btn btn-primary btn-sm"
          type="button"
          :disabled="generating"
          @click="generate"
        >
          <span v-if="generating" class="loading loading-spinner loading-xs"></span>
          <Icon v-else name="plus" :size="16" />
          按 UUID 生成邀请码
        </button>
      </div>
      <p class="mt-2 text-xs text-base-content/60">
        邀请码由系统按 UUID
        生成并独立保存，每个邀请码仅可使用一次；用户注册成功后记录使用人、使用时间与来源 IP。
      </p>
    </div>

    <!-- 筛选与刷新 -->
    <div class="flex items-center justify-between gap-2">
      <label class="fieldset">
        <span class="fieldset-legend text-xs">使用状态</span>
        <select
          v-model="statusFilter"
          class="select select-bordered select-sm w-36"
          @change="onFilterChange"
        >
          <option value="">全部状态</option>
          <option value="unused">未使用</option>
          <option value="used">已使用</option>
        </select>
      </label>
      <span class="text-xs text-base-content/50">共 {{ page.total }} 个邀请码</span>
      <button class="btn btn-ghost btn-sm" type="button" :disabled="loading" @click="load()">
        <span v-if="loading" class="loading loading-spinner loading-xs"></span>
        <Icon v-else name="refresh" :size="16" />
        刷新
      </button>
    </div>

    <!-- 列表 -->
    <div class="rounded-box border border-base-300">
      <div v-if="loading && !page.items.length" class="py-6 text-center opacity-60">
        <span class="loading loading-dots loading-sm"></span>
      </div>
      <div v-else-if="!page.items.length" class="p-6 text-center text-sm text-base-content/60">
        暂无邀请码，点击上方「按 UUID 生成邀请码」创建
      </div>
      <div v-else class="overflow-x-auto">
        <table class="table table-zebra table-sm">
          <thead>
            <tr>
              <th>邀请码</th>
              <th>状态</th>
              <th>使用人</th>
              <th>使用时间</th>
              <th>创建时间</th>
              <th>备注</th>
              <th class="text-right">操作</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in page.items" :key="item.id">
              <td>
                <div class="flex items-center gap-1">
                  <code class="rounded bg-base-200 px-1.5 py-0.5 text-xs">{{ item.code }}</code>
                  <button
                    class="btn btn-ghost btn-xs btn-square"
                    type="button"
                    title="复制邀请码"
                    aria-label="复制邀请码"
                    @click="copyCode(item.code)"
                  >
                    <Icon name="copy" :size="14" />
                  </button>
                </div>
              </td>
              <td>
                <span class="badge badge-sm" :class="statusBadge(item.status).badge">
                  {{ statusBadge(item.status).label }}
                </span>
              </td>
              <td class="whitespace-nowrap text-xs">
                <template v-if="item.used_by_username">
                  {{ item.used_by_username }}
                  <span class="text-base-content/45">#{{ item.used_by }}</span>
                </template>
                <span v-else class="text-base-content/40">-</span>
              </td>
              <td class="whitespace-nowrap text-xs">
                <template v-if="item.used_at">
                  {{ formatDateTime(item.used_at) }}
                  <div v-if="item.used_ip" class="text-[11px] text-base-content/45">
                    IP: {{ item.used_ip }}
                    <span v-if="item.used_ip_location">（{{ item.used_ip_location }}）</span>
                  </div>
                </template>
                <span v-else class="text-base-content/40">-</span>
              </td>
              <td class="whitespace-nowrap text-xs">
                {{ formatDateTime(item.created_at) }}
                <div v-if="item.created_by_username" class="text-[11px] text-base-content/45">
                  创建人：{{ item.created_by_username }}
                </div>
              </td>
              <td class="max-w-[12rem] truncate text-xs" :title="item.note">
                {{ item.note || '-' }}
              </td>
              <td class="text-right">
                <button
                  v-if="item.status === 'unused'"
                  class="btn btn-ghost btn-xs text-error"
                  type="button"
                  @click="askDelete(item)"
                >
                  <Icon name="trash" :size="14" />
                  删除
                </button>
                <span v-else class="text-[11px] text-base-content/40">记录保留</span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <AppPagination
        class="border-t border-base-300 px-3 py-2"
        :page="page.page"
        :page-size="page.page_size"
        :total="page.total"
        :disabled="loading"
        :show-total="false"
        @change="({ page: p }) => load(p)"
      />
    </div>

    <ConfirmDialog
      :open="deleteState.open"
      title="删除邀请码"
      :message="`确定删除未使用的邀请码「${deleteState.item?.code || ''}」？删除后该邀请码将无法用于注册。`"
      confirm-text="删除"
      danger
      :loading="deleteState.busy"
      @cancel="deleteState.open = false"
      @confirm="confirmDelete"
    />
  </div>
</template>
