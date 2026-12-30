<script setup>
import { computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useUserStore } from '@/stores/user'
import { filterAdminSections } from '@/utils/adminSections'
import Icon from '@/components/common/Icon.vue'
import SectionLayout from '@/components/layout/SectionLayout.vue'
import DashboardAdminPanel from '@/components/admin/DashboardAdminPanel.vue'
import UserAdminPanel from '@/components/admin/UserAdminPanel.vue'
import RoleAdminPanel from '@/components/admin/RoleAdminPanel.vue'
import StorageAdminPanel from '@/components/admin/StorageAdminPanel.vue'
import SettingsAdminPanel from '@/components/admin/SettingsAdminPanel.vue'
import AuditAdminPanel from '@/components/admin/AuditAdminPanel.vue'
import TaskAdminPanel from '@/components/admin/TaskAdminPanel.vue'

/**
 * 管理后台独立页面（docs/05 §8：仪表盘 / 系统设置 / 审计日志 / 任务中心）。
 * 复用 SectionLayout：左侧后台分区导航 + 右侧内容区，窄屏改为顶部可滚动分区标签。
 */
const route = useRoute()
const router = useRouter()
const user = useUserStore()

const sections = computed(() => filterAdminSections((permission) => user.hasPermission(permission)))

const activeSection = computed(() => {
  const key = route.params.section
  if (sections.value.some((section) => section.key === key)) return key
  return sections.value[0]?.key || ''
})

const activeMeta = computed(() => sections.value.find((item) => item.key === activeSection.value))

watch(
  () => route.params.section,
  (section) => {
    if (section && !sections.value.some((item) => item.key === section) && sections.value.length) {
      router.replace({ name: 'admin', params: { section: sections.value[0].key } })
    }
  },
  { immediate: true },
)
</script>

<template>
  <SectionLayout
    title="管理后台"
    subtitle="系统管理与配置"
    icon="settings"
    :items="sections"
    :active-key="activeSection"
    route-name="admin"
    param-key="section"
  >
    <div v-if="!sections.length" role="alert" class="alert alert-error alert-soft">
      <Icon name="exclamation" />
      <span>
        你没有访问管理后台的权限（需要 dashboard:view、user:manage、setting:manage、audit:view 或
        task:view 等权限点）。
      </span>
    </div>

    <template v-else>
      <div class="min-w-0">
        <p class="text-xs font-medium tracking-wide text-base-content/45">管理后台</p>
        <h1 class="mt-0.5 truncate text-2xl font-semibold">
          {{ activeMeta?.label || '概览' }}
        </h1>
      </div>

      <DashboardAdminPanel v-if="activeSection === 'dashboard'" />
      <UserAdminPanel v-else-if="activeSection === 'users'" />
      <RoleAdminPanel v-else-if="activeSection === 'roles'" />
      <StorageAdminPanel v-else-if="activeSection === 'storage'" />
      <SettingsAdminPanel v-else-if="activeSection === 'settings'" />
      <AuditAdminPanel v-else-if="activeSection === 'audit'" />
      <TaskAdminPanel v-else-if="activeSection === 'tasks'" />
    </template>
  </SectionLayout>
</template>
