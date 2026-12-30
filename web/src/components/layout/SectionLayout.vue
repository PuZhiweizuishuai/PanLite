<script setup>
import Icon from '@/components/common/Icon.vue'

/**
 * 二级分栏页面布局（对标 Nextcloud 设置页）：全局顶栏由外层布局提供，
 * 本组件提供左侧分区导航（窄屏改为顶部可滚动标签）与右侧内容滚动区。
 * 个人设置与管理后台共用，保持设置类页面一致的信息架构。
 */
const props = defineProps({
  title: { type: String, required: true },
  subtitle: { type: String, default: '' },
  icon: { type: String, default: 'settings' },
  items: { type: Array, default: () => [] },
  activeKey: { type: String, default: '' },
  routeName: { type: String, required: true },
  paramKey: { type: String, default: 'section' },
})

function linkTo(item) {
  return { name: props.routeName, params: { [props.paramKey]: item.key } }
}
</script>

<template>
  <div class="flex h-full min-h-0">
    <!-- 左侧：设置分区导航（Nextcloud 设置页风格） -->
    <aside
      class="hidden w-60 shrink-0 flex-col border-r border-base-300 bg-base-100 md:flex"
      :aria-label="`${title}导航`"
    >
      <div class="border-b border-base-200 px-4 py-4">
        <div class="flex items-center gap-2.5">
          <span
            class="inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary"
          >
            <Icon :name="icon" :size="19" />
          </span>
          <div class="min-w-0">
            <div class="truncate text-sm leading-tight font-semibold">{{ title }}</div>
            <div v-if="subtitle" class="mt-0.5 truncate text-[11px] text-base-content/50">
              {{ subtitle }}
            </div>
          </div>
        </div>
      </div>

      <nav class="min-h-0 flex-1 overflow-y-auto p-2">
        <ul class="menu w-full gap-0.5 p-0">
          <li v-for="item in items" :key="item.key">
            <RouterLink :to="linkTo(item)" :class="{ 'menu-active': activeKey === item.key }">
              <Icon :name="item.icon" :size="18" />
              {{ item.label }}
            </RouterLink>
          </li>
        </ul>
      </nav>

      <div class="border-t border-base-200 p-2">
        <RouterLink
          to="/files"
          class="btn btn-ghost btn-sm w-full justify-start gap-2 text-base-content/70"
        >
          <Icon name="chevron-left" :size="16" />
          返回全部文件
        </RouterLink>
      </div>
    </aside>

    <!-- 右侧：分区内容 -->
    <div class="flex min-w-0 flex-1 flex-col overflow-hidden">
      <!-- 窄屏分区标签 -->
      <nav
        class="flex shrink-0 items-center gap-1 overflow-x-auto border-b border-base-300 bg-base-100 px-2 py-1.5 md:hidden"
        :aria-label="`${title}分区`"
      >
        <RouterLink
          v-for="item in items"
          :key="item.key"
          :to="linkTo(item)"
          class="flex shrink-0 items-center gap-1.5 rounded-full px-3 py-1.5 text-sm whitespace-nowrap transition-colors"
          :class="
            activeKey === item.key
              ? 'bg-primary/10 font-medium text-primary'
              : 'text-base-content/65 hover:bg-base-200'
          "
        >
          <Icon :name="item.icon" :size="15" />
          {{ item.label }}
        </RouterLink>
      </nav>

      <section class="min-h-0 flex-1 overflow-y-auto">
        <div class="flex w-full flex-col gap-5 p-4 md:p-6 xl:p-8">
          <slot />
        </div>
      </section>
    </div>
  </div>
</template>
