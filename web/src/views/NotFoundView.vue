<script setup>
import Icon from '@/components/common/Icon.vue'
</script>

<template>
  <div class="flex min-h-full items-center justify-center bg-base-200 p-6">
    <div class="card w-full max-w-md border border-base-300 bg-base-100 shadow-sm">
      <div class="card-body items-center text-center">
        <div class="text-5xl font-black text-primary">404</div>
        <h1 class="card-title">页面不存在</h1>
        <p class="text-sm text-base-content/60">你访问的地址不存在或已被移动。</p>
        <RouterLink to="/files" class="btn btn-primary btn-sm mt-2">
          <Icon name="folder" :size="16" />
          返回全部文件
        </RouterLink>
      </div>
    </div>
  </div>
</template>
