<script setup>
import { onMounted, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import AppPagination from '@/components/common/AppPagination.vue'
import ShareDialog from '@/components/share/ShareDialog.vue'
import ShareList from '@/components/share/ShareList.vue'
import ShareLogsDialog from '@/components/share/ShareLogsDialog.vue'
import { useShareStore } from '@/stores/shares'
import { useUserStore } from '@/stores/user'

/**
 * 我分享的（/shares，docs/05 §2、§4）：公开链接、站内共享与直链分享的统一管理页。
 */
const user = useUserStore()
const shareStore = useShareStore()

const editState = ref({ open: false, share: null })
const logsState = ref({ open: false, share: null })

const canRead = () => user.hasPermission('share:read')

const kindTabs = [
  { value: '', label: '全部' },
  { value: 'public', label: '公开链接' },
  { value: 'internal', label: '站内共享' },
  ...(user.hasPermission('share:direct') ? [{ value: 'direct', label: '直链分享' }] : []),
]

function changeKind(value) {
  if (shareStore.kind === value) return
  shareStore.kind = value
  shareStore.fetchShares(true)
}

function changeStatus() {
  shareStore.fetchShares(true)
}

function changePage({ page: p }) {
  if (p === shareStore.page || shareStore.loading) return
  shareStore.page = p
  shareStore.fetchShares(false)
}

function openEdit(share) {
  editState.value = { open: true, share }
}

function openLogs(share) {
  logsState.value = { open: true, share }
}

function onUpdated() {
  shareStore.fetchShares(false)
}

onMounted(() => {
  if (canRead()) shareStore.fetchShares(true)
})

watch(
  () => user.permissions,
  () => {
    if (canRead() && !shareStore.items.length && !shareStore.loading) {
      shareStore.fetchShares(true)
    }
  },
)
</script>

<template>
  <div class="mx-auto w-full max-w-5xl p-3 sm:p-5">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <h1 class="flex items-center gap-2 text-xl font-semibold">
          <Icon name="share" :size="22" class="text-primary" />
          我分享的
        </h1>
        <p class="mt-0.5 text-sm text-base-content/55">
          管理你创建的公开链接、站内共享与直链分享：复制链接、修改密码与有效期、查看访问日志或取消分享
        </p>
      </div>
      <button
        class="btn btn-ghost btn-sm gap-1"
        type="button"
        :disabled="shareStore.loading"
        @click="shareStore.fetchShares(false)"
      >
        <span v-if="shareStore.loading" class="loading loading-spinner loading-xs"></span>
        <Icon v-else name="refresh" :size="15" />
        刷新
      </button>
    </div>

    <!-- 无权限 -->
    <div
      v-if="!canRead()"
      class="mt-5 rounded-box border border-warning/40 bg-warning/10 px-4 py-6 text-center text-sm"
    >
      当前账号没有查看分享的权限（share:read），请联系管理员。
    </div>

    <template v-else>
      <!-- 筛选条 -->
      <div class="mt-4 flex flex-wrap items-center gap-2">
        <div class="tabs tabs-box tabs-sm">
          <button
            v-for="tab in kindTabs"
            :key="tab.value"
            type="button"
            class="tab"
            :class="{ 'tab-active': shareStore.kind === tab.value }"
            @click="changeKind(tab.value)"
          >
            {{ tab.label }}
          </button>
        </div>
        <select
          v-model="shareStore.status"
          class="select select-bordered select-sm w-32"
          aria-label="按状态筛选"
          @change="changeStatus"
        >
          <option value="">全部状态</option>
          <option value="active">分享中</option>
          <option value="revoked">已取消</option>
        </select>
        <span class="ml-auto text-xs text-base-content/50">共 {{ shareStore.total }} 条</span>
      </div>

      <!-- 错误 -->
      <div
        v-if="shareStore.error"
        class="mt-3 flex items-center justify-between gap-2 rounded-box border border-error/40 bg-error/10 px-3 py-2 text-sm text-error"
      >
        <span class="flex items-center gap-1.5">
          <Icon name="exclamation" :size="16" />
          {{ shareStore.error }}
        </span>
        <button class="btn btn-ghost btn-xs" type="button" @click="shareStore.fetchShares(false)">
          重试
        </button>
      </div>

      <!-- 列表 -->
      <div class="mt-3">
        <ShareList
          :items="shareStore.items"
          :loading="shareStore.loading"
          @refresh="shareStore.fetchShares(false)"
          @edit="openEdit"
          @logs="openLogs"
        />
      </div>

      <!-- 分页（总数已在筛选条右侧展示） -->
      <AppPagination
        class="mt-4"
        :page="shareStore.page"
        :page-size="shareStore.pageSize"
        :total="shareStore.total"
        :disabled="shareStore.loading"
        :show-total="false"
        @change="changePage"
      />
    </template>

    <ShareDialog
      :open="editState.open"
      :share="editState.share"
      @close="editState.open = false"
      @updated="onUpdated"
    />

    <ShareLogsDialog
      :open="logsState.open"
      :share="logsState.share"
      @close="logsState.open = false"
    />
  </div>
</template>
