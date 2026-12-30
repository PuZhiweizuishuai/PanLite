<script setup>
import { onMounted, reactive, ref, watch } from 'vue'
import { exportAuditLogs, listAuditLogs, listLoginLogs } from '@/api/admin'
import { formatDateTime } from '@/utils/format'
import Icon from '@/components/common/Icon.vue'
import AppPagination from '@/components/common/AppPagination.vue'

/**
 * 管理后台 · 审计日志（docs/01 FR-11）：
 * 登录 / 关键操作记录查询与筛选，支持 CSV 导出（最多 10000 行）。
 */
const activeTab = ref('audit') // audit | login
const loading = ref(false)
const error = ref('')

const auditPage = reactive({ items: [], total: 0, page: 1, page_size: 20 })
const loginPage = reactive({ items: [], total: 0, page: 1, page_size: 20 })

const auditFilters = reactive({
  action: '',
  resource_type: '',
  user_id: '',
  time_from: '',
  time_to: '',
})
const loginFilters = reactive({ username: '', success: '' })

function normalizeDateInput(value, endOfDay = false) {
  const raw = String(value ?? '').trim()
  if (!raw) return undefined
  // date input 返回 YYYY-MM-DD；导出整天时补齐时间
  return endOfDay ? `${raw} 23:59:59` : `${raw} 00:00:00`
}

function buildAuditParams(page = auditPage.page) {
  const params = { page, page_size: auditPage.page_size }
  if (auditFilters.action.trim()) params.action = auditFilters.action.trim()
  if (auditFilters.resource_type.trim()) params.resource_type = auditFilters.resource_type.trim()
  const uid = Number(auditFilters.user_id)
  if (uid > 0) params.user_id = uid
  const from = normalizeDateInput(auditFilters.time_from)
  const to = normalizeDateInput(auditFilters.time_to, true)
  if (from) params.time_from = from
  if (to) params.time_to = to
  return params
}

async function loadAudit(page = 1) {
  loading.value = true
  error.value = ''
  try {
    const data = await listAuditLogs(buildAuditParams(page))
    Object.assign(auditPage, {
      items: data?.items ?? [],
      total: data?.total ?? 0,
      page: data?.page ?? page,
      page_size: data?.page_size ?? auditPage.page_size,
    })
  } catch (err) {
    error.value = err?.message || '加载审计日志失败'
  } finally {
    loading.value = false
  }
}

async function loadLogin(page = 1) {
  loading.value = true
  error.value = ''
  try {
    const params = { page, page_size: loginPage.page_size }
    if (loginFilters.username.trim()) params.username = loginFilters.username.trim()
    if (loginFilters.success === 'true' || loginFilters.success === 'false') {
      params.success = loginFilters.success
    }
    const data = await listLoginLogs(params)
    Object.assign(loginPage, {
      items: data?.items ?? [],
      total: data?.total ?? 0,
      page: data?.page ?? page,
      page_size: data?.page_size ?? loginPage.page_size,
    })
  } catch (err) {
    error.value = err?.message || '加载登录日志失败'
  } finally {
    loading.value = false
  }
}

function load(page = 1) {
  if (activeTab.value === 'audit') return loadAudit(page)
  return loadLogin(page)
}

function resetAndLoad() {
  load(1)
}

watch(activeTab, () => {
  error.value = ''
  load(1)
})

async function downloadCsv() {
  error.value = ''
  try {
    const blob = await exportAuditLogs(buildAuditParams(1))
    const url = URL.createObjectURL(new Blob([blob], { type: 'text/csv;charset=utf-8' }))
    const link = document.createElement('a')
    link.href = url
    link.download = `audit-logs-${new Date().toISOString().slice(0, 19).replaceAll(':', '')}.csv`
    document.body.appendChild(link)
    link.click()
    link.remove()
    URL.revokeObjectURL(url)
  } catch (err) {
    error.value = err?.message || '导出失败'
  }
}

onMounted(() => loadAudit(1))
</script>

<template>
  <div class="flex flex-col gap-5">
    <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
      <Icon name="exclamation" :size="16" />
      <span>{{ error }}</span>
    </div>

    <div role="tablist" class="tabs tabs-box">
      <button
        role="tab"
        class="tab"
        :class="{ 'tab-active': activeTab === 'audit' }"
        type="button"
        @click="activeTab = 'audit'"
      >
        审计日志
      </button>
      <button
        role="tab"
        class="tab"
        :class="{ 'tab-active': activeTab === 'login' }"
        type="button"
        @click="activeTab = 'login'"
      >
        登录日志
      </button>
    </div>

    <!-- 审计日志 -->
    <template v-if="activeTab === 'audit'">
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-3 p-4">
          <div class="grid grid-cols-2 gap-3 md:grid-cols-3 lg:grid-cols-5">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">动作（前缀匹配）</span>
              <input
                v-model="auditFilters.action"
                type="text"
                class="input input-bordered input-sm w-full"
                placeholder="auth. / file.delete"
                @keyup.enter="resetAndLoad"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">资源类型</span>
              <input
                v-model="auditFilters.resource_type"
                type="text"
                class="input input-bordered input-sm w-full"
                placeholder="user / file / share"
                @keyup.enter="resetAndLoad"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">用户 ID</span>
              <input
                v-model="auditFilters.user_id"
                type="number"
                min="1"
                class="input input-bordered input-sm w-full"
                @keyup.enter="resetAndLoad"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">开始日期</span>
              <input
                v-model="auditFilters.time_from"
                type="date"
                class="input input-bordered input-sm w-full"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">结束日期</span>
              <input
                v-model="auditFilters.time_to"
                type="date"
                class="input input-bordered input-sm w-full"
              />
            </label>
          </div>
          <div class="flex items-center justify-between gap-2">
            <span class="text-xs text-base-content/50">共 {{ auditPage.total }} 条记录</span>
            <div class="flex gap-2">
              <button class="btn btn-ghost btn-sm" type="button" @click="resetAndLoad">
                <Icon name="search" :size="16" />
                查询
              </button>
              <button class="btn btn-outline btn-sm" type="button" @click="downloadCsv">
                <Icon name="download" :size="16" />
                导出 CSV
              </button>
            </div>
          </div>
        </div>
      </div>

      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body p-4">
          <div v-if="loading" class="py-6 text-center opacity-60">
            <span class="loading loading-dots loading-sm"></span>
          </div>
          <div
            v-else-if="!auditPage.items.length"
            class="rounded-box border border-dashed border-base-300 p-6 text-center text-sm text-base-content/60"
          >
            暂无符合条件的审计记录
          </div>
          <div v-else class="overflow-x-auto">
            <table class="table table-zebra table-sm">
              <thead>
                <tr>
                  <th>时间</th>
                  <th>操作人</th>
                  <th>动作</th>
                  <th>资源</th>
                  <th>IP</th>
                  <th>详情</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="item in auditPage.items" :key="item.id">
                  <td class="whitespace-nowrap text-xs">
                    {{ formatDateTime(item.created_at) }}
                  </td>
                  <td class="whitespace-nowrap">
                    <span class="text-sm">{{ item.nickname || item.username || '系统' }}</span>
                    <span v-if="item.username" class="ml-1 text-xs text-base-content/50">
                      @{{ item.username }}
                    </span>
                  </td>
                  <td>
                    <code class="rounded bg-base-200 px-1.5 py-0.5 text-xs">{{ item.action }}</code>
                  </td>
                  <td class="whitespace-nowrap text-xs text-base-content/70">
                    <template v-if="item.resource_type">
                      {{ item.resource_type }}#{{ item.resource_id }}
                    </template>
                    <span v-else>-</span>
                  </td>
                  <td>
                    <div class="font-mono text-xs">{{ item.ip || '-' }}</div>
                    <div v-if="item.ip_location" class="text-xs text-base-content/50">
                      {{ item.ip_location }}
                    </div>
                  </td>
                  <td class="max-w-[22rem]">
                    <div class="truncate text-xs text-base-content/60" :title="item.detail">
                      {{ item.detail || '-' }}
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>

          <AppPagination
            class="mt-2"
            :page="auditPage.page"
            :page-size="auditPage.page_size"
            :total="auditPage.total"
            :disabled="loading"
            :show-total="false"
            @change="({ page: p }) => loadAudit(p)"
          />
        </div>
      </div>
    </template>

    <!-- 登录日志 -->
    <template v-else>
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-3 p-4">
          <div class="grid grid-cols-2 gap-3 md:grid-cols-4">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">用户名（模糊匹配）</span>
              <input
                v-model="loginFilters.username"
                type="text"
                class="input input-bordered input-sm w-full"
                @keyup.enter="resetAndLoad"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">结果</span>
              <select
                v-model="loginFilters.success"
                class="select select-bordered select-sm w-full"
              >
                <option value="">全部</option>
                <option value="true">成功</option>
                <option value="false">失败</option>
              </select>
            </label>
          </div>
          <div class="flex items-center justify-between gap-2">
            <span class="text-xs text-base-content/50">共 {{ loginPage.total }} 条记录</span>
            <button class="btn btn-ghost btn-sm" type="button" @click="resetAndLoad">
              <Icon name="search" :size="16" />
              查询
            </button>
          </div>
        </div>
      </div>

      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body p-4">
          <div v-if="loading" class="py-6 text-center opacity-60">
            <span class="loading loading-dots loading-sm"></span>
          </div>
          <div
            v-else-if="!loginPage.items.length"
            class="rounded-box border border-dashed border-base-300 p-6 text-center text-sm text-base-content/60"
          >
            暂无符合条件的登录记录
          </div>
          <div v-else class="overflow-x-auto">
            <table class="table table-zebra table-sm">
              <thead>
                <tr>
                  <th>时间</th>
                  <th>用户</th>
                  <th>结果</th>
                  <th>IP</th>
                  <th>设备</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="item in loginPage.items" :key="item.id">
                  <td class="whitespace-nowrap text-xs">{{ formatDateTime(item.created_at) }}</td>
                  <td class="whitespace-nowrap">
                    {{ item.username || `#${item.user_id}` }}
                  </td>
                  <td>
                    <span
                      class="badge badge-sm"
                      :class="item.success ? 'badge-success' : 'badge-error'"
                    >
                      {{ item.success ? '成功' : '失败' }}
                    </span>
                    <span
                      v-if="!item.success && item.reason"
                      class="ml-1 text-xs text-base-content/50"
                    >
                      {{ item.reason }}
                    </span>
                  </td>
                  <td>
                    <div class="font-mono text-xs">{{ item.ip || '-' }}</div>
                    <div v-if="item.ip_location" class="text-xs text-base-content/50">
                      {{ item.ip_location }}
                    </div>
                  </td>
                  <td class="max-w-[20rem]">
                    <div class="truncate text-xs text-base-content/60" :title="item.ua">
                      {{ item.ua || '-' }}
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>

          <AppPagination
            class="mt-2"
            :page="loginPage.page"
            :page-size="loginPage.page_size"
            :total="loginPage.total"
            :disabled="loading"
            :show-total="false"
            @change="({ page: p }) => loadLogin(p)"
          />
        </div>
      </div>
    </template>
  </div>
</template>
