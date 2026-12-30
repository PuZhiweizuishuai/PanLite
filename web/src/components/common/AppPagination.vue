<script setup>
import { computed, ref } from 'vue'
import { useMediaQuery } from '@vueuse/core'
import Icon from '@/components/common/Icon.vue'

/**
 * 全站统一分页组件（替代旧 PaginationBar 与各页面散落的「上一页 / 下一页」实现）。
 *
 * 设计要点：
 * - 页码采用固定 7 槽位窗口（总页数 > 7 时槽位数恒定），以槽位下标作 key：
 *   翻页 / 数据刷新时只修补文字与高亮，DOM 节点不重建，避免按钮在按下与抬起之间
 *   被重建或位移导致 click 丢失（旧组件偶发「点页码不翻页」的根源）；
 * - 内部不使用横向滚动容器，窄屏 / 紧凑模式收起页码，杜绝一闪而过的横向滚动条；
 * - 支持跳转到指定页（回车或「跳转」按钮），越界页码自动收敛到有效范围；
 * - 视觉与全站一致：Lucide 图标 + DaisyUI ghost 按钮，当前页 primary 高亮。
 *
 * 事件：change({ page, pageSize })，与旧 PaginationBar 契约一致；
 * 外层间距 / 边框（如 border-t px-3 py-2、mt-3）由调用方通过 class 透传。
 */
const props = defineProps({
  page: { type: Number, default: 1 },
  pageSize: { type: Number, default: 20 },
  total: { type: Number, default: 0 },
  // 总页数：接口直接返回时优先使用；未传则按 total / pageSize 计算
  totalPages: { type: Number, default: 0 },
  // 加载中禁用全部交互，避免连点引发请求竞态
  disabled: { type: Boolean, default: false },
  // 每页条数选项；不传则不显示选择器
  pageSizeOptions: { type: Array, default: null },
  // 窄容器（侧栏 / 弹窗）紧凑模式：上一页 / 页码指示 / 下一页 / 跳页输入框
  compact: { type: Boolean, default: false },
  // 页面其他位置已展示总数时可关闭，避免重复
  showTotal: { type: Boolean, default: true },
  showJump: { type: Boolean, default: true },
})

const emit = defineEmits(['change'])

// 窄视口（<sm）收起页码按钮，只保留上一页 / 页码指示 / 下一页
const wideScreen = useMediaQuery('(min-width: 640px)')

const lastPage = computed(() => {
  if (props.totalPages > 0) return Math.max(1, props.totalPages)
  const size = Math.max(1, props.pageSize)
  return Math.max(1, Math.ceil(props.total / size))
})

const currentPage = computed(() => Math.min(Math.max(1, props.page), lastPage.value))

const visible = computed(() => (props.showTotal && props.total > 0) || lastPage.value > 1)

const showNumbers = computed(() => !props.compact && wideScreen.value)

// 固定 7 槽位窗口：总页数 > 7 时槽位数恒定，翻页时 DOM 稳定（key 为槽位下标）
const slots = computed(() => {
  const last = lastPage.value
  const cur = currentPage.value
  if (last <= 7) return Array.from({ length: last }, (_, i) => i + 1)
  if (cur <= 4) return [1, 2, 3, 4, 5, '…', last]
  if (cur >= last - 3) return [1, '…', last - 4, last - 3, last - 2, last - 1, last]
  return [1, '…', cur - 1, cur, cur + 1, '…', last]
})

const sizeOptions = computed(() => {
  if (!props.pageSizeOptions?.length) return []
  const set = new Set(props.pageSizeOptions.map(Number).filter((n) => n > 0))
  set.add(props.pageSize)
  return Array.from(set).sort((a, b) => a - b)
})

function go(next) {
  if (props.disabled) return
  const target = Math.min(Math.max(1, Math.trunc(next) || 1), lastPage.value)
  if (target !== currentPage.value) emit('change', { page: target, pageSize: props.pageSize })
}

function changeSize(e) {
  const size = Number(e.target.value)
  if (size > 0 && size !== props.pageSize) emit('change', { page: 1, pageSize: size })
}

// 跳转到指定页：仅保留数字，回车或「跳转」按钮提交，提交后清空输入
const jumpText = ref('')

function onJumpInput(e) {
  jumpText.value = e.target.value.replace(/\D/g, '').slice(0, 6)
  e.target.value = jumpText.value
}

function commitJump() {
  const n = Number(jumpText.value)
  jumpText.value = ''
  if (n >= 1) go(n)
}
</script>

<template>
  <div
    v-if="visible"
    class="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 text-xs text-base-content/60"
  >
    <div v-if="showTotal || sizeOptions.length" class="flex items-center gap-2">
      <span v-if="showTotal" class="tabular-nums">共 {{ total }} 项</span>
      <select
        v-if="sizeOptions.length"
        class="select select-bordered select-xs w-24"
        :value="pageSize"
        :disabled="disabled"
        aria-label="每页数量"
        @change="changeSize"
      >
        <option v-for="n in sizeOptions" :key="n" :value="n">{{ n }} 条/页</option>
      </select>
    </div>

    <div v-if="lastPage > 1" class="flex min-w-0 flex-wrap items-center gap-1">
      <button
        class="btn btn-ghost btn-xs btn-square"
        type="button"
        :disabled="disabled || currentPage <= 1"
        aria-label="上一页"
        @click="go(currentPage - 1)"
      >
        <Icon name="chevron-left" :size="14" />
      </button>

      <template v-if="showNumbers">
        <!-- key 用槽位下标而非页码：翻页时节点身份稳定，只修补内容，点击不会丢失 -->
        <template v-for="(slot, idx) in slots" :key="idx">
          <span
            v-if="slot === '…'"
            class="flex h-6 min-w-6 items-center justify-center text-base-content/40"
            aria-hidden="true"
          >
            …
          </span>
          <button
            v-else
            type="button"
            class="btn btn-xs min-w-6 px-1.5 tabular-nums"
            :class="slot === currentPage ? 'btn-primary' : 'btn-ghost'"
            :disabled="disabled"
            :aria-label="`第 ${slot} 页`"
            :aria-current="slot === currentPage ? 'page' : undefined"
            @click="go(slot)"
          >
            {{ slot }}
          </button>
        </template>
      </template>
      <span v-else class="px-1 tabular-nums">{{ currentPage }} / {{ lastPage }}</span>

      <button
        class="btn btn-ghost btn-xs btn-square"
        type="button"
        :disabled="disabled || currentPage >= lastPage"
        aria-label="下一页"
        @click="go(currentPage + 1)"
      >
        <Icon name="chevron-right" :size="14" />
      </button>

      <div v-if="showJump" class="ml-1 flex items-center gap-1">
        <span v-if="!compact" class="text-base-content/50">跳至</span>
        <input
          :value="jumpText"
          type="text"
          inputmode="numeric"
          class="input input-bordered input-xs w-12 text-center tabular-nums"
          :placeholder="compact ? '页码' : String(currentPage)"
          :disabled="disabled"
          aria-label="跳转到指定页"
          @input="onJumpInput"
          @keyup.enter="commitJump"
        />
        <span v-if="!compact" class="text-base-content/50">页</span>
        <button
          v-if="!compact"
          class="btn btn-ghost btn-xs"
          type="button"
          :disabled="disabled || !jumpText"
          @click="commitJump"
        >
          跳转
        </button>
      </div>
    </div>
  </div>
</template>
