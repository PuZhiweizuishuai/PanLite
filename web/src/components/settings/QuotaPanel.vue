<script setup>
import { computed, onMounted, ref } from 'vue'
import { fetchQuota } from '@/api/user'
import { formatBytes } from '@/utils/format'
import Icon from '@/components/common/Icon.vue'

/**
 * 存储空间 Tab：展示系统分配空间（合并管理员全局存储池）与个人存储的配额 / 可用 / 已用。
 */
const quota = ref(null)
const loading = ref(false)
const error = ref('')

const percent = computed(() => {
  if (!quota.value || quota.value.unlimited) return 0
  if (!quota.value.total_quota_bytes) return 0
  return Math.min(
    100,
    Math.max(0, Math.round((quota.value.total_used_bytes / quota.value.total_quota_bytes) * 100)),
  )
})

function itemPercent(item) {
  if (!item || item.unlimited || !item.quota_bytes) return 0
  return Math.min(100, Math.max(0, Math.round((item.used_bytes / item.quota_bytes) * 100)))
}

async function loadQuota() {
  loading.value = true
  error.value = ''
  try {
    quota.value = await fetchQuota()
  } catch (err) {
    error.value = err?.message || '加载配额失败'
  } finally {
    loading.value = false
  }
}

onMounted(loadQuota)
</script>

<template>
  <div class="flex flex-col gap-5">
    <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
      <Icon name="exclamation" :size="16" />
      <span>{{ error }}</span>
    </div>

    <div class="grid grid-cols-1 gap-5 lg:grid-cols-3">
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body items-center gap-3">
          <h2 class="card-title self-start text-base">
            <Icon name="database" :size="18" />
            总配额
          </h2>

          <div v-if="loading && !quota" class="py-8 text-sm opacity-60">
            <span class="loading loading-dots loading-sm"></span>
            正在加载配额…
          </div>
          <template v-else-if="quota">
            <div
              class="radial-progress text-primary"
              :style="`--value:${percent};--size:8rem;--thickness:0.5rem`"
              role="progressbar"
              :aria-valuenow="percent"
              aria-valuemin="0"
              aria-valuemax="100"
            >
              <span v-if="quota.unlimited" class="text-sm font-semibold">不限</span>
              <span v-else class="text-lg font-semibold">{{ percent }}%</span>
            </div>
            <div class="text-center text-sm">
              <div>已用 {{ formatBytes(quota.total_used_bytes) }}</div>
              <div class="text-xs text-base-content/60">
                {{
                  quota.unlimited ? '配额不限' : `总配额 ${formatBytes(quota.total_quota_bytes)}`
                }}
              </div>
            </div>
          </template>
        </div>
      </div>

      <div class="card border border-base-300 bg-base-100 shadow-sm lg:col-span-2">
        <div class="card-body gap-4">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h2 class="card-title text-base">
              <Icon name="folder" :size="18" />
              存储空间用量
            </h2>
            <button
              class="btn btn-ghost btn-sm"
              type="button"
              :disabled="loading"
              @click="loadQuota"
            >
              <span v-if="loading" class="loading loading-spinner loading-xs"></span>
              <Icon v-else name="refresh" :size="16" />
              刷新
            </button>
          </div>

          <div class="alert alert-info alert-soft py-2 text-xs">
            <Icon name="info" :size="16" />
            <span>
              「系统分配空间」汇总了管理员配置的系统存储池配额，具体存储池配置与剩余容量仅管理员可见；如有个人存储会单独列出。
            </span>
          </div>

          <div
            v-if="(!quota || !quota.items?.length) && !loading"
            class="rounded-box border border-dashed border-base-300 p-6 text-center text-sm text-base-content/60"
          >
            暂无可用存储空间
          </div>
          <div v-else class="overflow-x-auto">
            <table class="table">
              <thead>
                <tr>
                  <th>存储空间</th>
                  <th>类型</th>
                  <th>已用</th>
                  <th>可用</th>
                  <th>配额</th>
                  <th class="w-44">使用率</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="item in quota?.items ?? []" :key="item.is_system ? 'system' : item.policy_id">
                  <td class="font-medium">
                    {{ item.policy_name }}
                    <span v-if="item.is_system" class="badge badge-ghost badge-xs ml-1">系统分配</span>
                  </td>
                  <td>
                    <span class="badge badge-outline badge-sm">
                      {{ item.is_system ? '系统存储池' : item.driver }}
                    </span>
                  </td>
                  <td>{{ formatBytes(item.used_bytes) }}</td>
                  <td>{{ item.unlimited ? '不限' : formatBytes(item.available_bytes ?? 0) }}</td>
                  <td>{{ item.unlimited ? '不限' : formatBytes(item.quota_bytes) }}</td>
                  <td>
                    <div v-if="item.unlimited" class="text-xs text-base-content/60">不限</div>
                    <div v-else class="flex items-center gap-2">
                      <progress
                        class="progress progress-primary w-full"
                        :value="itemPercent(item)"
                        max="100"
                      ></progress>
                      <span class="w-10 text-right text-xs">{{ itemPercent(item) }}%</span>
                    </div>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
