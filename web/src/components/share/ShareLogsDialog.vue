<script setup>
import { ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import AppPagination from '@/components/common/AppPagination.vue'
import { listShareLogs } from '@/api/shares'
import { formatDateTime } from '@/utils/format'

/**
 * 分享访问日志弹窗：分页展示 page / action / IP / User-Agent / 时间。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  share: { type: Object, default: null },
})
const emit = defineEmits(['close'])

const items = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const loading = ref(false)
const error = ref('')

const actionLabels = {
  view: '访问浏览',
  unlock: '密码解锁',
  download: '下载文件',
  preview: '在线预览',
  content: '读取内容',
  zip: '打包下载',
  direct: '直链访问',
}

function actionLabel(a) {
  return actionLabels[a] || a || '访问'
}

const totalPages = ref(1)

async function load(p = page.value) {
  if (!props.share?.id) return
  loading.value = true
  error.value = ''
  try {
    const res = await listShareLogs(props.share.id, { page: p, page_size: pageSize.value })
    items.value = res?.items ?? []
    total.value = res?.total ?? 0
    page.value = res?.page ?? p
    totalPages.value = Math.max(1, Math.ceil(total.value / pageSize.value))
  } catch (err) {
    error.value = err?.message || '加载访问日志失败'
    items.value = []
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.open, props.share?.id],
  ([open]) => {
    if (open) {
      page.value = 1
      load(1)
    }
  },
)

function go(p) {
  if (p < 1 || p > totalPages.value || loading.value) return
  load(p)
}
</script>

<template>
  <div
    v-if="open"
    class="modal modal-open"
    role="dialog"
    aria-modal="true"
    aria-label="分享访问日志"
  >
    <div class="modal-box max-h-[88vh] max-w-3xl overflow-y-auto">
      <div class="flex items-start justify-between gap-2">
        <div class="min-w-0">
          <h3 class="text-lg font-semibold">访问日志</h3>
          <p class="mt-0.5 truncate text-xs text-base-content/55">
            {{ share?.file_name }} · 共 {{ total }} 条记录
          </p>
        </div>
        <button
          class="btn btn-ghost btn-xs btn-square"
          type="button"
          aria-label="关闭"
          @click="emit('close')"
        >
          <Icon name="x-mark" :size="16" />
        </button>
      </div>

      <div
        v-if="error"
        class="mt-3 flex items-center justify-between rounded-box border border-error/40 bg-error/10 px-3 py-2 text-sm text-error"
      >
        <span>{{ error }}</span>
        <button class="btn btn-ghost btn-xs" type="button" @click="load(page)">重试</button>
      </div>

      <div class="mt-3 overflow-x-auto rounded-box border border-base-300">
        <table class="table table-sm">
          <thead>
            <tr>
              <th class="w-36">时间</th>
              <th class="w-24">动作</th>
              <th class="w-36">IP</th>
              <th>User-Agent</th>
            </tr>
          </thead>
          <tbody>
            <tr v-if="loading && !items.length">
              <td colspan="4" class="py-6 text-center text-base-content/50">
                <span class="loading loading-spinner loading-sm"></span>
              </td>
            </tr>
            <tr v-else-if="!items.length">
              <td colspan="4" class="py-8 text-center text-sm text-base-content/50">
                暂无访问记录
              </td>
            </tr>
            <tr v-for="log in items" :key="log.id" :class="{ 'opacity-60': loading }">
              <td class="whitespace-nowrap text-xs">{{ formatDateTime(log.created_at) }}</td>
              <td class="whitespace-nowrap">
                <span class="badge badge-xs badge-outline">{{ actionLabel(log.action) }}</span>
              </td>
              <td>
                <div class="font-mono text-xs">{{ log.ip || '-' }}</div>
                <div v-if="log.ip_location" class="text-xs text-base-content/50">
                  {{ log.ip_location }}
                </div>
              </td>
              <td class="max-w-72 truncate text-xs text-base-content/60" :title="log.ua">
                {{ log.ua || '-' }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>

      <AppPagination
        class="mt-3"
        :page="page"
        :page-size="pageSize"
        :total="total"
        :disabled="loading"
        :show-total="false"
        @change="({ page: p }) => go(p)"
      />

      <div class="modal-action">
        <button class="btn btn-sm" type="button" @click="emit('close')">关闭</button>
      </div>
    </div>
    <div class="modal-backdrop" @click="emit('close')"></div>
  </div>
</template>
