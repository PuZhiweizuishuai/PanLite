<script setup>
import { useToastStore } from '@/stores/toast'
import Icon from '@/components/common/Icon.vue'

const toast = useToastStore()
</script>

<template>
  <!-- 全局轻提示：固定在顶部居中（位于顶栏下方），不遮挡右下角上传管理器，也更醒目 -->
  <div
    class="pointer-events-none fixed inset-x-0 top-16 z-[110] flex flex-col items-center gap-2 px-3"
    aria-live="polite"
  >
    <div
      v-for="item in toast.items"
      :key="item.id"
      class="alert pointer-events-auto max-w-sm shadow-lg sm:max-w-md"
      :class="{
        'alert-success': item.type === 'success',
        'alert-error': item.type === 'error',
        'alert-info': item.type === 'info',
      }"
      role="status"
    >
      <Icon
        :name="
          item.type === 'error' ? 'exclamation' : item.type === 'success' ? 'check-circle' : 'info'
        "
        :size="18"
      />
      <span class="text-sm">{{ item.message }}</span>
      <button class="btn btn-ghost btn-xs" type="button" @click="toast.remove(item.id)">
        <Icon name="x-mark" :size="14" />
      </button>
    </div>
  </div>
</template>
