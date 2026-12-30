/**
 * 管理后台分区（docs/05 §8）：按权限点过滤，供顶栏入口、路由守卫与后台导航共用。
 */
export const ADMIN_SECTIONS = [
  { key: 'dashboard', label: '仪表盘', icon: 'home', permission: 'dashboard:view' },
  { key: 'users', label: '用户管理', icon: 'users', permission: 'user:manage' },
  { key: 'roles', label: '角色权限', icon: 'shield', permission: 'role:manage' },
  { key: 'storage', label: '存储策略', icon: 'database', permission: 'storage:manage' },
  { key: 'settings', label: '系统设置', icon: 'settings', permission: 'setting:manage' },
  { key: 'audit', label: '审计日志', icon: 'list', permission: 'audit:view' },
  { key: 'tasks', label: '任务中心', icon: 'server', permission: 'task:view' },
]

/** 按 hasPermission 过滤出当前用户可访问的后台分区。 */
export function filterAdminSections(hasPermission) {
  return ADMIN_SECTIONS.filter((section) => hasPermission(section.permission))
}
