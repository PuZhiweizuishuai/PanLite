<script setup>
import { computed, onMounted, ref } from 'vue'
import { getDashboard } from '@/api/admin'
import { formatBytes, formatDateTime } from '@/utils/format'
import Icon from '@/components/common/Icon.vue'

/**
 * 管理后台 · 仪表盘（docs/04 §3.10）：
 * 用户 / 文件 / 任务统计卡、存储策略用量分布、最近登录与最近审计。
 */
const loading = ref(false)
const error = ref('')
const stats = ref(null)

const taskTotal = computed(() => {
  const t = stats.value?.tasks
  if (!t) return 0
  return (t.pending || 0) + (t.running || 0) + (t.done || 0) + (t.failed || 0)
})

const storageRows = computed(() => {
  const rows = stats.value?.storage ?? []
  const max = Math.max(1, ...rows.map((row) => row.used_bytes || 0))
  return rows.map((row) => ({
    ...row,
    percent: Math.round(((row.used_bytes || 0) / max) * 100),
    usedLabel: formatBytes(row.used_bytes || 0),
    capacityLabel: row.capacity?.supported
      ? row.driver === 'local' && !row.capacity.limit_bytes
        ? `剩余可用 ${formatBytes(row.free_bytes || 0)} / ${formatBytes(row.total_bytes || 0)}`
        : `剩余可用 ${formatBytes(row.free_bytes || 0)} / 上限 ${formatBytes(row.total_bytes || 0)}`
      : '',
  }))
})

const statCards = computed(() => {
  const s = stats.value
  if (!s) return []
  return [
    {
      label: '用户总数',
      value: s.users?.total ?? 0,
      hint: `活跃 ${s.users?.active ?? 0} · 禁用 ${s.users?.disabled ?? 0}`,
      icon: 'users',
    },
    {
      label: '文件总数',
      value: s.files?.count ?? 0,
      hint: `共 ${formatBytes(s.files?.size || 0)} · 回收站 ${s.files?.trashed ?? 0} 项`,
      icon: 'document',
    },
    {
      label: '有效分享',
      value: s.shares?.active ?? 0,
      hint: '未取消的公开 / 内部分享',
      icon: 'share',
    },
    {
      label: '后台任务',
      value: taskTotal.value,
      hint: `执行中 ${s.tasks?.running ?? 0} · 失败 ${s.tasks?.failed ?? 0}`,
      icon: 'server',
    },
  ]
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    stats.value = await getDashboard()
  } catch (err) {
    error.value = err?.message || '加载仪表盘数据失败'
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="flex flex-col gap-5">
    <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
      <Icon name="exclamation" :size="16" />
      <span>{{ error }}</span>
    </div>

    <div v-if="loading && !stats" class="py-10 text-center opacity-60">
      <span class="loading loading-dots loading-md"></span>
      正在加载仪表盘…
    </div>

    <template v-if="stats">
      <!-- 统计卡（Nextcloud 概览风格） -->
      <div class="grid grid-cols-2 gap-4 xl:grid-cols-4">
        <div
          v-for="card in statCards"
          :key="card.label"
          class="card border border-base-300 bg-base-100 shadow-sm"
        >
          <div class="card-body flex-row items-center gap-4 p-4">
            <span
              class="inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-xl bg-primary/10 text-primary"
            >
              <Icon :name="card.icon" :size="22" />
            </span>
            <div class="min-w-0">
              <div class="text-2xl font-semibold leading-tight">{{ card.value }}</div>
              <div class="text-xs text-base-content/60">{{ card.label }}</div>
              <div class="truncate text-xs text-base-content/50">{{ card.hint }}</div>
            </div>
          </div>
        </div>
      </div>

      <div class="grid grid-cols-1 gap-5 lg:grid-cols-2">
        <!-- 存储分布 -->
        <div class="card border border-base-300 bg-base-100 shadow-sm">
          <div class="card-body gap-3 p-4">
            <h2 class="card-title text-base">
              <Icon name="database" :size="18" />
              存储分布
              <span v-if="stats.storage_quota_default === 0" class="badge badge-ghost badge-sm"
                >默认配额不限</span
              >
            </h2>
            <div v-if="!storageRows.length" class="py-4 text-center text-sm text-base-content/60">
              暂无存储策略
            </div>
            <div v-else class="flex flex-col gap-3">
              <div v-for="row in storageRows" :key="row.policy_id" class="flex flex-col gap-1">
                <div class="flex items-center justify-between gap-2 text-sm">
                  <span class="flex min-w-0 items-center gap-1.5">
                    <span class="truncate font-medium">{{ row.name }}</span>
                    <span v-if="row.is_default" class="badge badge-primary badge-xs">默认</span>
                    <span
                      class="badge badge-xs"
                      :class="row.status === 'active' ? 'badge-success' : 'badge-ghost'"
                    >
                      {{ row.status === 'active' ? '启用' : '停用' }}
                    </span>
                  </span>
                  <span class="shrink-0 text-right text-xs text-base-content/60">
                    <span class="block">
                      已用 {{ row.usedLabel }} · {{ row.file_count }} 个文件
                    </span>
                    <span
                      v-if="row.capacityLabel"
                      class="block text-[11px] text-base-content/45"
                    >
                      {{ row.capacityLabel }}
                    </span>
                  </span>
                </div>
                <progress
                  class="progress progress-primary h-2"
                  :value="row.percent"
                  max="100"
                ></progress>
              </div>
            </div>
          </div>
        </div>

        <!-- 最近登录 -->
        <div class="card border border-base-300 bg-base-100 shadow-sm">
          <div class="card-body gap-3 p-4">
            <h2 class="card-title text-base">
              <Icon name="clock" :size="18" />
              最近登录
            </h2>
            <div
              v-if="!stats.recent_users?.length"
              class="py-4 text-center text-sm text-base-content/60"
            >
              暂无登录记录
            </div>
            <ul v-else class="flex flex-col divide-y divide-base-200">
              <li
                v-for="item in stats.recent_users"
                :key="item.id"
                class="flex items-center justify-between gap-2 py-2 text-sm"
              >
                <span class="min-w-0 truncate">
                  <span class="font-medium">{{ item.nickname || item.username }}</span>
                  <span class="ml-1 text-xs text-base-content/50">@{{ item.username }}</span>
                </span>
                <span class="shrink-0 text-xs text-base-content/60">
                  {{ formatDateTime(item.last_login_at) }}
                </span>
              </li>
            </ul>
          </div>
        </div>
      </div>

      <!-- 最近审计 -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-3 p-4">
          <h2 class="card-title text-base">
            <Icon name="shield" :size="18" />
            最近操作
          </h2>
          <div
            v-if="!stats.recent_audit?.length"
            class="py-4 text-center text-sm text-base-content/60"
          >
            暂无审计记录
          </div>
          <ul v-else class="flex flex-col divide-y divide-base-200">
            <li
              v-for="item in stats.recent_audit"
              :key="item.id"
              class="flex flex-wrap items-center justify-between gap-2 py-2 text-sm"
            >
              <span class="flex min-w-0 items-center gap-2">
                <code class="rounded bg-base-200 px-1.5 py-0.5 text-xs">{{ item.action }}</code>
                <span class="truncate text-base-content/70">
                  {{ item.nickname || item.username || '系统' }}
                </span>
                <span
                  v-if="item.resource_type"
                  class="text-xs text-base-content/50"
                >· {{ item.resource_type }}#{{ item.resource_id }}</span>
              </span>
              <span class="shrink-0 text-xs text-base-content/60">
                {{ formatDateTime(item.created_at) }}
              </span>
            </li>
          </ul>
        </div>
      </div>

      <div class="text-right text-xs text-base-content/40">
        数据生成时间：{{ formatDateTime(stats.generated_at) }}
      </div>
    </template>
  </div>
</template>
