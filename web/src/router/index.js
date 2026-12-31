import { createRouter, createWebHistory } from 'vue-router'
import { useUserStore } from '@/stores/user'
import { ADMIN_SECTIONS } from '@/utils/adminSections'

// 路由表见 docs/05 §2：登录 / 个人设置 / 管理后台（用户与角色）、文件 / 最近 / 收藏 / 标签 / 回收站、分享 / 共享给我 / 便签 / 聊天 / 公开分享落地页
const routes = [
  {
    path: '/s/:token',
    component: () => import('@/layouts/ShareLayout.vue'),
    children: [
      {
        path: '',
        name: 'share-public',
        component: () => import('@/views/SharePage.vue'),
        meta: { title: '文件分享' },
      },
    ],
  },
  {
    path: '/login',
    component: () => import('@/layouts/BlankLayout.vue'),
    children: [
      {
        path: '',
        name: 'login',
        component: () => import('@/views/LoginView.vue'),
        meta: { title: '登录', guestOnly: true },
      },
    ],
  },
  {
    // 关于我们：公开页面，登录 / 注册页底部入口可直达，已登录用户同样可访问
    path: '/about',
    component: () => import('@/layouts/BlankLayout.vue'),
    children: [
      {
        path: '',
        name: 'about',
        component: () => import('@/views/AboutView.vue'),
        meta: { title: '关于我们' },
      },
    ],
  },
  {
    path: '/',
    component: () => import('@/layouts/MainLayout.vue'),
    redirect: '/files',
    children: [
      {
        path: 'files',
        name: 'files',
        component: () => import('@/views/FilesView.vue'),
        meta: { title: '全部文件', requiresAuth: true, app: 'files' },
      },
      {
        path: 'mounts/:id(\\d+)',
        name: 'mount',
        component: () => import('@/views/MountedSpaceView.vue'),
        meta: { title: '挂载空间', requiresAuth: true, app: 'files' },
      },
      {
        path: 'recent',
        name: 'recent',
        component: () => import('@/views/RecentView.vue'),
        meta: { title: '最近使用', requiresAuth: true, app: 'files' },
      },
      {
        path: 'starred',
        name: 'starred',
        component: () => import('@/views/StarredView.vue'),
        meta: { title: '收藏', requiresAuth: true, app: 'files' },
      },
      {
        path: 'tags',
        name: 'tags',
        component: () => import('@/views/TagsView.vue'),
        meta: { title: '标签', requiresAuth: true, app: 'files' },
      },
      {
        path: 'tags/:id',
        name: 'tag',
        component: () => import('@/views/TagView.vue'),
        meta: { title: '标签', requiresAuth: true, app: 'files' },
      },
      {
        path: 'shares',
        name: 'shares',
        component: () => import('@/views/SharesView.vue'),
        meta: { title: '我分享的', requiresAuth: true, app: 'files' },
      },
      {
        path: 'shared-with-me',
        name: 'shared-with-me',
        component: () => import('@/views/SharedWithMeView.vue'),
        meta: { title: '共享给我', requiresAuth: true, app: 'files' },
      },
      {
        path: 'notes',
        name: 'notes',
        component: () => import('@/views/NotesView.vue'),
        meta: { title: '便签', requiresAuth: true, app: 'notes' },
      },
      {
        path: 'chat',
        name: 'chat',
        component: () => import('@/views/ChatView.vue'),
        meta: { title: '聊天', requiresAuth: true, app: 'chat' },
      },
      {
        path: 'privacy',
        name: 'privacy',
        component: () => import('@/views/PrivacyView.vue'),
        meta: { title: '隐私空间', requiresAuth: true, app: 'files' },
      },
      {
        path: 'trash',
        name: 'trash',
        component: () => import('@/views/TrashView.vue'),
        meta: { title: '回收站', requiresAuth: true, app: 'files' },
      },
      {
        path: 'settings/:tab?',
        name: 'settings',
        component: () => import('@/views/SettingsView.vue'),
        meta: { title: '个人设置', requiresAuth: true, app: 'settings' },
      },
    ],
  },
  {
    // 管理后台独立页面（对标 Nextcloud 管理设置页）：独立布局 AdminLayout，不沿用文件应用侧栏
    path: '/admin',
    component: () => import('@/layouts/AdminLayout.vue'),
    meta: { requiresAuth: true, admin: true, app: 'admin' },
    children: [
      {
        path: ':section?',
        name: 'admin',
        component: () => import('@/views/AdminView.vue'),
        meta: { title: '管理后台', requiresAuth: true, admin: true, app: 'admin' },
      },
    ],
  },
  {
    path: '/:pathMatch(.*)*',
    name: 'not-found',
    component: () => import('@/views/NotFoundView.vue'),
    meta: { title: '页面不存在' },
  },
]

const router = createRouter({
  history: createWebHistory(),
  routes,
})

router.beforeEach(async (to) => {
  const user = useUserStore()

  // 首次导航：尝试用 httpOnly refresh Cookie 恢复会话
  if (!user.initialized) {
    await user.bootstrap()
  }

  if (to.matched.some((record) => record.meta.guestOnly)) {
    if (user.isAuthenticated) return user.homePath
    return true
  }

  if (to.matched.some((record) => record.meta.requiresAuth)) {
    if (!user.isAuthenticated) {
      return { name: 'login', query: { redirect: to.fullPath } }
    }
    // 首登 / 管理员重置密码后，强制先完成改密
    if (user.mustChangePassword) {
      const isSecurityTab = to.name === 'settings' && to.params.tab === 'security'
      if (!isSecurityTab) {
        return { name: 'settings', params: { tab: 'security' }, query: { force: '1' } }
      }
    }
    if (
      to.meta.admin &&
      !ADMIN_SECTIONS.some((section) => user.hasPermission(section.permission))
    ) {
      return { name: 'files' }
    }
  }

  return true
})

router.afterEach((to) => {
  const title = to.meta?.title
  document.title = title ? `${title} · PanLite` : 'PanLite'
})

export default router
