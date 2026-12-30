<script setup>
import { computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useUserStore } from '@/stores/user'
import SectionLayout from '@/components/layout/SectionLayout.vue'
import ProfilePanel from '@/components/settings/ProfilePanel.vue'
import SecurityPanel from '@/components/settings/SecurityPanel.vue'
import PreferencesPanel from '@/components/settings/PreferencesPanel.vue'
import QuotaPanel from '@/components/settings/QuotaPanel.vue'
import StorageSettingsPanel from '@/components/settings/StorageSettingsPanel.vue'
import WebDAVPanel from '@/components/settings/WebDAVPanel.vue'

/**
 * 个人设置（docs/05 §8）：Nextcloud 个人设置页布局 —— 左侧设置分区导航 + 右侧内容区。
 * 分区：个人资料 / 账号安全 / 偏好 / 存储空间 / 存储配置；窄屏改为顶部可滚动分区标签。
 */
const route = useRoute()
const router = useRouter()
const user = useUserStore()

const tabs = [
  { key: 'profile', label: '个人资料', icon: 'user', desc: '头像、昵称、邮箱与个人简介' },
  {
    key: 'security',
    label: '账号安全',
    icon: 'shield',
    desc: '修改密码、两步验证与活跃会话管理',
  },
  { key: 'preferences', label: '偏好', icon: 'settings', desc: '主题、语言与默认文件视图' },
  { key: 'quota', label: '存储空间', icon: 'database', desc: '存储配额与各策略用量明细' },
  { key: 'storage', label: '存储配置', icon: 'server', desc: '个人存储与全局只读存储策略' },
  { key: 'webdav', label: 'WebDAV', icon: 'link', desc: '开启 WebDAV 服务，管理设备凭据与吊销' },
]

const activeTab = computed(() => {
  const key = route.params.tab
  return tabs.some((tab) => tab.key === key) ? key : 'profile'
})
const activeMeta = computed(() => tabs.find((tab) => tab.key === activeTab.value))
const subtitle = computed(() => (user.user?.username ? `@${user.user.username}` : '账号与偏好'))

watch(
  () => route.params.tab,
  (tab) => {
    if (tab && !tabs.some((item) => item.key === tab)) {
      router.replace({ name: 'settings', params: { tab: 'profile' } })
    }
  },
  { immediate: true },
)
</script>

<template>
  <SectionLayout
    title="个人设置"
    :subtitle="subtitle"
    icon="user"
    :items="tabs"
    :active-key="activeTab"
    route-name="settings"
    param-key="tab"
  >
    <div class="min-w-0">
      <p class="text-xs font-medium tracking-wide text-base-content/45">个人设置</p>
      <h1 class="mt-0.5 truncate text-2xl font-semibold">
        {{ activeMeta?.label || '个人资料' }}
      </h1>
      <p v-if="activeMeta?.desc" class="mt-1 text-sm text-base-content/55">
        {{ activeMeta.desc }}
      </p>
    </div>

    <ProfilePanel v-if="activeTab === 'profile'" />
    <SecurityPanel v-else-if="activeTab === 'security'" />
    <PreferencesPanel v-else-if="activeTab === 'preferences'" />
    <QuotaPanel v-else-if="activeTab === 'quota'" />
    <StorageSettingsPanel v-else-if="activeTab === 'storage'" />
    <WebDAVPanel v-else-if="activeTab === 'webdav'" />
  </SectionLayout>
</template>
