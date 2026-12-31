<script setup>
import { onMounted, onUnmounted, reactive, ref } from 'vue'
import { listTasks } from '@/api/admin'
import { formatDateTime } from '@/utils/format'
import Icon from '@/components/common/Icon.vue'
import AppPagination from '@/components/common/AppPagination.vue'

/**
 * 管理后台 · 任务中心：后台任务列表、类型 / 状态筛选与自动刷新。
 */
const loading = ref(false)
const error = ref('')
const filters = reactive({ type: '', status: '' })
const page = reactive({ items: [], total: 0, page: 1, page_size: 20 })
let autoTimer = null

const taskTypes = [
  { value: '', label: '全部类型' },
  { value: 'zip', label: '打包下载' },
  { value: 'purge_trash', label: '回收站清理' },
  { value: 'clean_uploads', label: '分片清理' },
  { value: 'migrate', label: '存储迁移' },
  { value: 'recompute_quota', label: '配额重算' },
  { value: 'thumbnail', label: '缩略图生成' },
  { value: 'purge_history', label: '历史数据清理' },
]

const statusMeta = {
  pending: { label: '等待中', badge: 'badge-warning' },
  running: { label: '执行中', badge: 'badge-info' },
  done: { label: '已完成', badge: 'badge-success' },
  failed: { label: '失败', badge: 'badge-error' },
}

function statusBadge(status) {
  return statusMeta[status] ?? { label: status, badge: 'badge-ghost' }
}

async function load(nextPage = page.page) {
  loading.value = true
  error.value = ''
  try {
    const params = { page: nextPage, page_size: page.page_size }
    if (filters.type) params.type = filters.type
    if (filters.status) params.status = filters.status
    const data = await listTasks(params)
    Object.assign(page, {
      items: data?.items ?? [],
      total: data?.total ?? 0,
      page: data?.page ?? nextPage,
      page_size: data?.page_size ?? page.page_size,
    })
  } catch (err) {
    error.value = err?.message || '加载任务列表失败'
  } finally {
    loading.value = false
  }
}

function resetAndLoad() {
  load(1)
}

onMounted(() => {
  load(1)
  // 执行中的任务 10s 自动刷新（仅当存在未完结任务时）
  autoTimer = setInterval(() => {
    if (page.items.some((item) => item.status === 'pending' || item.status === 'running')) {
      load(page.page)
    }
  }, 10000)
})

onUnmounted(() => {
  if (autoTimer) clearInterval(autoTimer)
})
</script>

<template>
  <div class="flex flex-col gap-5">
    <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
      <Icon name="exclamation" :size="16" />
      <span>{{ error }}</span>
    </div>

    <div class="card border border-base-300 bg-base-100 shadow-sm">
      <div class="card-body gap-3 p-4">
        <div class="grid grid-cols-2 gap-3 md:grid-cols-4">
          <label class="fieldset">
            <span class="fieldset-legend text-xs">任务类型</span>
            <select
              v-model="filters.type"
              class="select select-bordered select-sm w-full"
              @change="resetAndLoad"
            >
              <option v-for="item in taskTypes" :key="item.value" :value="item.value">
                {{ item.label }}
              </option>
            </select>
          </label>
          <label class="fieldset">
            <span class="fieldset-legend text-xs">状态</span>
            <select
              v-model="filters.status"
              class="select select-bordered select-sm w-full"
              @change="resetAndLoad"
            >
              <option value="">全部状态</option>
              <option value="pending">等待中</option>
              <option value="running">执行中</option>
              <option value="done">已完成</option>
              <option value="failed">失败</option>
            </select>
          </label>
        </div>
        <div class="flex items-center justify-between gap-2">
          <span class="text-xs text-base-content/50"
            >共 {{ page.total }} 个任务（10 秒自动刷新未完结任务）</span
          >
          <button class="btn btn-ghost btn-sm" type="button" :disabled="loading" @click="load()">
            <span v-if="loading" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="refresh" :size="16" />
            刷新
          </button>
        </div>
      </div>
    </div>

    <div class="card border border-base-300 bg-base-100 shadow-sm">
      <div class="card-body p-4">
        <div v-if="loading && !page.items.length" class="py-6 text-center opacity-60">
          <span class="loading loading-dots loading-sm"></span>
        </div>
        <div
          v-else-if="!page.items.length"
          class="rounded-box border border-dashed border-base-300 p-6 text-center text-sm text-base-content/60"
        >
          暂无后台任务
        </div>
        <div v-else class="overflow-x-auto">
          <table class="table table-zebra table-sm">
            <thead>
              <tr>
                <th>ID</th>
                <th>类型</th>
                <th>状态</th>
                <th>重试</th>
                <th>创建时间</th>
                <th>结果 / 错误</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in page.items" :key="item.id">
                <td class="font-mono text-xs">#{{ item.id }}</td>
                <td>
                  <code class="rounded bg-base-200 px-1.5 py-0.5 text-xs">{{ item.type }}</code>
                </td>
                <td>
                  <span class="badge badge-sm" :class="statusBadge(item.status).badge">
                    {{ statusBadge(item.status).label }}
                  </span>
                </td>
                <td class="whitespace-nowrap text-xs text-base-content/70">
                  {{ item.attempts }}/{{ item.max_attempts }}
                </td>
                <td class="whitespace-nowrap text-xs">{{ formatDateTime(item.created_at) }}</td>
                <td class="max-w-[24rem]">
                  <div v-if="item.error" class="truncate text-xs text-error" :title="item.error">
                    {{ item.error }}
                  </div>
                  <div
                    v-else-if="item.result"
                    class="truncate font-mono text-xs text-base-content/60"
                    :title="item.result"
                  >
                    {{ item.result }}
                  </div>
                  <span v-else class="text-xs text-base-content/40">-</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <AppPagination
          class="mt-2"
          :page="page.page"
          :page-size="page.page_size"
          :total="page.total"
          :disabled="loading"
          :show-total="false"
          @change="({ page: p }) => load(p)"
        />
      </div>
    </div>
  </div>
</template>
