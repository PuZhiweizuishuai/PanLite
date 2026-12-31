<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import {
  getAdminSettings,
  refreshMissingThumbnails,
  sendTestMail,
  testOfflineDownloader,
  updateAdminSettings,
} from '@/api/admin'
import { useToastStore } from '@/stores/toast'
import { useUserStore } from '@/stores/user'
import { LOCAL_VDITOR_CDN, UNPKG_VDITOR_CDN, VDITOR_VERSION, setVditorCdn } from '@/utils/vditorCdn'
import Icon from '@/components/common/Icon.vue'
import InviteCodesAdminPanel from '@/components/admin/InviteCodesAdminPanel.vue'

/**
 * 管理后台 · 系统设置：保存后无需重启即时生效（热生效）。
 */
const toast = useToastStore()
const currentUser = useUserStore()
const loading = ref(false)
const saving = ref(false)
const error = ref('')
// savedThumbnailEnabled 记录服务端当前已生效的缩略图开关，用于区分「已勾选未保存」与「已开启可刷新」
const savedThumbnailEnabled = ref(false)
const refreshingThumbnails = ref(false)
const refreshResult = ref(null)
// 邮箱（SMTP）配置状态
const savedMailEnabled = ref(false)
const mailPasswordSet = ref(false)
const testMailTo = ref('')
const sendingTestMail = ref(false)
const testMailResult = ref('')
// 离线下载（aria2 / qBittorrent）配置状态
const savedOfflineEnabled = ref(false)
const offlineAria2SecretSet = ref(false)
const offlineQbPasswordSet = ref(false)
const testingOffline = ref(false)
const offlineTestResult = ref('')
const offlineTestOk = ref(false)

const form = reactive({
  site_name: '',
  site_logo: '',
  vditor_cdn_mode: 'local',
  vditor_cdn_custom: '',
  register_mode: 'open',
  default_quota_bytes: 0,
  default_quota_gb: '0',
  trash_retention_days: 30,
  password_min_length: 8,
  share_default_expire_days: 7,
  share_max_downloads: 0,
  share_direct_enabled: false,
  thumbnail_enabled: false,
  chat_enabled: false,
  mail_enabled: false,
  mail_host: '',
  mail_port: 465,
  mail_user: '',
  mail_password: '',
  mail_from: '',
  mail_ssl: true,
  offline_enabled: false,
  offline_downloader: 'aria2',
  offline_aria2_rpc_url: '',
  offline_aria2_secret: '',
  offline_qbittorrent_url: '',
  offline_qbittorrent_username: '',
  offline_qbittorrent_password: '',
  offline_download_dir: '',
})

const registerModes = [
  { value: 'open', label: '开放注册：任何人可自助注册' },
  { value: 'invite', label: '邀请注册：需填写邀请码' },
  { value: 'admin_only', label: '仅管理员创建账号' },
  { value: 'closed', label: '关闭自助注册' },
]

// 把服务端返回的 vditor_cdn 映射为界面「资源加载方式」下拉选项
function resolveVditorForm(cdnValue) {
  const value = String(cdnValue ?? '').trim() || LOCAL_VDITOR_CDN
  if (value === LOCAL_VDITOR_CDN) return { mode: 'local', custom: '' }
  // 任何 unpkg 官方地址都归入「unpkg 公共 CDN」预设，保存后自动跟随当前内置 Vditor 版本
  if (value === UNPKG_VDITOR_CDN || /^https:\/\/unpkg\.com\/vditor@/i.test(value)) {
    return { mode: 'unpkg', custom: '' }
  }
  return { mode: 'custom', custom: value }
}

function parseQuotaInput(value) {
  const raw = String(value ?? '').trim()
  if (!raw) return 0
  // 默认单位 GB；也兼容 "5GB" / "500MB" 这类带单位写法
  const match = raw.match(/^([\d.]+)\s*(GB|G|MB|M|KB|K|B)?$/i)
  if (!match) return NaN
  const num = Number(match[1])
  if (!Number.isFinite(num)) return NaN
  const unit = (match[2] || 'GB').toUpperCase()
  const mult = {
    B: 1,
    K: 1024,
    KB: 1024,
    M: 1024 ** 2,
    MB: 1024 ** 2,
    G: 1024 ** 3,
    GB: 1024 ** 3,
  }[unit]
  return Math.round(num * mult)
}

function bytesToQuotaInput(bytes) {
  if (!bytes) return '0'
  const gb = bytes / 1024 ** 3
  return Number.isInteger(gb) ? String(gb) : String(Number(gb.toFixed(4)))
}

function quotaLabel(bytes) {
  if (!bytes) return '不限'
  const gb = bytes / 1024 ** 3
  if (gb >= 1 && Number.isInteger(gb)) return `${gb}GB`
  return `${bytes} 字节`
}

const canRefreshThumbnails = computed(
  () => form.thumbnail_enabled && savedThumbnailEnabled.value && !loading.value && !saving.value,
)

const refreshSummary = computed(() => {
  const data = refreshResult.value
  if (!data) return ''
  const parts = []
  if (data.enqueued > 0) parts.push(`已提交 ${data.enqueued} 个后台缩略图生成任务`)
  if (data.skipped_pending > 0) parts.push(`${data.skipped_pending} 个文件已在生成队列中`)
  if (data.failed > 0) parts.push(`${data.failed} 个文件提交失败，可稍后重试`)
  if (!parts.length) return '当前没有需要补生成缩略图的存量图片'
  return parts.join('，')
})

const canSendTestMail = computed(
  () => form.mail_enabled && savedMailEnabled.value && !loading.value && !saving.value,
)

const canTestOffline = computed(() => {
  if (loading.value || saving.value || testingOffline.value) return false
  if (form.offline_downloader === 'qbittorrent') {
    return Boolean(form.offline_qbittorrent_url.trim())
  }
  return Boolean(form.offline_aria2_rpc_url.trim())
})

function applyOfflineForm(data) {
  savedOfflineEnabled.value = Boolean(data.offline_enabled)
  offlineAria2SecretSet.value = Boolean(data.offline_aria2_secret_set)
  offlineQbPasswordSet.value = Boolean(data.offline_qbittorrent_password_set)
  Object.assign(form, {
    offline_enabled: Boolean(data.offline_enabled),
    offline_downloader: data.offline_downloader === 'qbittorrent' ? 'qbittorrent' : 'aria2',
    offline_aria2_rpc_url: data.offline_aria2_rpc_url ?? '',
    offline_aria2_secret: '',
    offline_qbittorrent_url: data.offline_qbittorrent_url ?? '',
    offline_qbittorrent_username: data.offline_qbittorrent_username ?? '',
    offline_qbittorrent_password: '',
    offline_download_dir: data.offline_download_dir ?? '',
  })
}

async function testOfflineConnection() {
  offlineTestResult.value = ''
  offlineTestOk.value = false
  testingOffline.value = true
  try {
    const data = await testOfflineDownloader()
    const downloader = data?.downloader === 'qbittorrent' ? 'qBittorrent' : 'aria2'
    const version = data?.version ? ` ${data.version}` : ''
    offlineTestResult.value = `连接成功：${downloader}${version}（测试使用已保存的配置）`
    offlineTestOk.value = true
    toast.success('离线下载器连接成功')
  } catch (err) {
    offlineTestResult.value = err?.message || '连接测试失败，请检查下载器配置'
    toast.error(offlineTestResult.value)
  } finally {
    testingOffline.value = false
  }
}

async function sendMailTest() {
  testMailResult.value = ''
  const to = testMailTo.value.trim()
  if (!to) {
    toast.error('请输入测试收件邮箱')
    return
  }
  sendingTestMail.value = true
  try {
    await sendTestMail(to)
    testMailResult.value = `测试邮件已发送至 ${to}，请查收（如未收到请检查垃圾箱及 SMTP 配置）`
    toast.success('测试邮件已发送')
  } catch (err) {
    testMailResult.value = err?.message || '测试邮件发送失败，请检查邮箱配置'
    toast.error(testMailResult.value)
  } finally {
    sendingTestMail.value = false
  }
}

async function refreshThumbnails() {
  if (!canRefreshThumbnails.value || refreshingThumbnails.value) return
  error.value = ''
  refreshingThumbnails.value = true
  try {
    const data = await refreshMissingThumbnails()
    refreshResult.value = {
      enqueued: Number(data?.enqueued ?? 0),
      skipped_pending: Number(data?.skipped_pending ?? 0),
      failed: Number(data?.failed ?? 0),
    }
    if (refreshResult.value.failed > 0) {
      toast.error(refreshSummary.value)
    } else if (refreshResult.value.enqueued > 0) {
      toast.success(`已提交 ${refreshResult.value.enqueued} 个缩略图生成任务，可在任务中心查看进度`)
    } else {
      toast.info(refreshSummary.value)
    }
  } catch (err) {
    error.value = err?.message || '刷新存量缩略图失败'
  } finally {
    refreshingThumbnails.value = false
  }
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await getAdminSettings()
    const thumbnailEnabled = Boolean(data.thumbnail_enabled)
    savedThumbnailEnabled.value = thumbnailEnabled
    savedMailEnabled.value = Boolean(data.mail_enabled)
    mailPasswordSet.value = Boolean(data.mail_password_set)
    if (!testMailTo.value && currentUser.user?.email) testMailTo.value = currentUser.user.email
    const vditorForm = resolveVditorForm(data.vditor_cdn)
    Object.assign(form, {
      site_name: data.site_name ?? 'PanLite',
      site_logo: data.site_logo ?? '',
      vditor_cdn_mode: vditorForm.mode,
      vditor_cdn_custom: vditorForm.custom,
      register_mode: data.register_mode ?? 'open',
      default_quota_bytes: data.default_quota_bytes ?? 0,
      default_quota_gb: bytesToQuotaInput(data.default_quota_bytes ?? 0),
      trash_retention_days: data.trash_retention_days ?? 30,
      password_min_length: data.password_min_length ?? 8,
      share_default_expire_days: data.share_default_expire_days ?? 0,
      share_max_downloads: data.share_max_downloads ?? 0,
      share_direct_enabled: Boolean(data.share_direct_enabled),
      thumbnail_enabled: thumbnailEnabled,
      chat_enabled: Boolean(data.chat_enabled),
      mail_enabled: Boolean(data.mail_enabled),
      mail_host: data.mail_host ?? '',
      mail_port: Number(data.mail_port) || 465,
      mail_user: data.mail_user ?? '',
      mail_password: '',
      mail_from: data.mail_from ?? '',
      mail_ssl: Boolean(data.mail_ssl),
    })
    applyOfflineForm(data)
  } catch (err) {
    error.value = err?.message || '加载系统设置失败'
  } finally {
    loading.value = false
  }
}

async function save() {
  error.value = ''
  const quotaBytes = parseQuotaInput(form.default_quota_gb)
  if (Number.isNaN(quotaBytes) || quotaBytes < 0) {
    error.value = '默认存储空间格式不正确（默认单位 GB，示例：5 或 5GB；0 = 不限）'
    return
  }
  if (form.site_name.trim().length < 1 || form.site_name.trim().length > 64) {
    error.value = '站点名称长度需为 1-64 个字符'
    return
  }
  let vditorCdn = LOCAL_VDITOR_CDN
  if (form.vditor_cdn_mode === 'unpkg') {
    vditorCdn = UNPKG_VDITOR_CDN
  } else if (form.vditor_cdn_mode === 'custom') {
    vditorCdn = form.vditor_cdn_custom.trim()
    if (!vditorCdn) {
      error.value = '请填写自定义 Vditor CDN 地址'
      return
    }
    if (
      vditorCdn.startsWith('//') ||
      (!vditorCdn.startsWith('/') && !/^https?:\/\//i.test(vditorCdn))
    ) {
      error.value = '自定义 Vditor CDN 地址需以 https://、http:// 或单个 / 开头'
      return
    }
  }
  if (form.mail_enabled) {
    if (!form.mail_host.trim()) {
      error.value = '开启邮箱服务前请填写 SMTP 服务器地址'
      return
    }
    const port = Number(form.mail_port)
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      error.value = 'SMTP 端口需为 1-65535 的整数'
      return
    }
    if (!form.mail_from.trim() && !form.mail_user.trim()) {
      error.value = '开启邮箱服务前请填写发件人邮箱（或与 SMTP 用户名相同）'
      return
    }
  }
  const aria2RpcUrl = form.offline_aria2_rpc_url.trim()
  const qbUrl = form.offline_qbittorrent_url.trim()
  if (aria2RpcUrl && !/^https?:\/\//i.test(aria2RpcUrl)) {
    error.value = 'aria2 RPC 地址需以 http:// 或 https:// 开头'
    return
  }
  if (qbUrl && !/^https?:\/\//i.test(qbUrl)) {
    error.value = 'qBittorrent WebUI 地址需以 http:// 或 https:// 开头'
    return
  }
  if (form.offline_enabled) {
    if (form.offline_downloader === 'aria2' && !aria2RpcUrl) {
      error.value = '开启离线下载前请填写 aria2 RPC 地址'
      return
    }
    if (form.offline_downloader === 'qbittorrent' && !qbUrl) {
      error.value = '开启离线下载前请填写 qBittorrent WebUI 地址'
      return
    }
  }
  saving.value = true
  try {
    const payload = {
      site_name: form.site_name.trim(),
      site_logo: form.site_logo.trim(),
      vditor_cdn: vditorCdn,
      register_mode: form.register_mode,
      default_quota_bytes: quotaBytes,
      trash_retention_days: Number(form.trash_retention_days),
      password_min_length: Number(form.password_min_length),
      share_default_expire_days: Number(form.share_default_expire_days),
      share_max_downloads: Number(form.share_max_downloads),
      share_direct_enabled: Boolean(form.share_direct_enabled),
      thumbnail_enabled: Boolean(form.thumbnail_enabled),
      mail_enabled: Boolean(form.mail_enabled),
      mail_host: form.mail_host.trim(),
      mail_port: Number(form.mail_port) || 465,
      mail_user: form.mail_user.trim(),
      mail_from: form.mail_from.trim(),
      mail_ssl: Boolean(form.mail_ssl),
      offline_enabled: Boolean(form.offline_enabled),
      offline_downloader: form.offline_downloader,
      offline_aria2_rpc_url: aria2RpcUrl,
      offline_qbittorrent_url: qbUrl,
      offline_qbittorrent_username: form.offline_qbittorrent_username.trim(),
      offline_download_dir: form.offline_download_dir.trim(),
    }
    // 密码留空表示保持已保存密码不变
    if (form.mail_password) payload.mail_password = form.mail_password
    // 离线下载密钥 / 密码留空表示保持已保存值不变
    if (form.offline_aria2_secret) payload.offline_aria2_secret = form.offline_aria2_secret
    if (form.offline_qbittorrent_password) {
      payload.offline_qbittorrent_password = form.offline_qbittorrent_password
    }
    // 聊天总开关仅超级管理员可修改：其他管理员不提交该字段，避免越权保存被服务端拒绝
    if (currentUser.isSuperAdmin) payload.chat_enabled = Boolean(form.chat_enabled)
    const data = await updateAdminSettings(payload)
    const thumbnailEnabled = Boolean(data.thumbnail_enabled)
    savedThumbnailEnabled.value = thumbnailEnabled
    savedMailEnabled.value = Boolean(data.mail_enabled)
    mailPasswordSet.value = Boolean(data.mail_password_set)
    testMailResult.value = ''
    if (!thumbnailEnabled) {
      refreshResult.value = null
    }
    const vditorForm = resolveVditorForm(data.vditor_cdn)
    // 当前页面立即生效：之后新打开 / 新渲染的 Vditor 编辑器与预览将使用新的资源地址
    setVditorCdn(data.vditor_cdn)
    Object.assign(form, {
      site_name: data.site_name,
      site_logo: data.site_logo ?? '',
      vditor_cdn_mode: vditorForm.mode,
      vditor_cdn_custom: vditorForm.custom,
      register_mode: data.register_mode,
      default_quota_bytes: data.default_quota_bytes ?? 0,
      default_quota_gb: bytesToQuotaInput(data.default_quota_bytes ?? 0),
      trash_retention_days: data.trash_retention_days,
      password_min_length: data.password_min_length,
      share_default_expire_days: data.share_default_expire_days,
      share_max_downloads: data.share_max_downloads,
      share_direct_enabled: Boolean(data.share_direct_enabled),
      thumbnail_enabled: thumbnailEnabled,
      chat_enabled: Boolean(data.chat_enabled),
      mail_enabled: Boolean(data.mail_enabled),
      mail_host: data.mail_host ?? '',
      mail_port: Number(data.mail_port) || 465,
      mail_user: data.mail_user ?? '',
      mail_password: '',
      mail_from: data.mail_from ?? '',
      mail_ssl: Boolean(data.mail_ssl),
    })
    applyOfflineForm(data)
    offlineTestResult.value = ''
    offlineTestOk.value = false
    // 功能开关（直链分享 / 离线下载 / 聊天）随个人资料下发：保存后立即刷新当前会话资料，
    // 让管理员自己的页面入口即时生效，无需重新登录或刷新页面
    currentUser.fetchProfile().catch(() => {})
    toast.success('系统设置已保存并即时生效')
  } catch (err) {
    error.value = err?.message || '保存系统设置失败'
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="flex flex-col gap-5">
    <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
      <Icon name="exclamation" :size="16" />
      <span>{{ error }}</span>
    </div>

    <div v-if="loading && !form.site_name" class="py-10 text-center opacity-60">
      <span class="loading loading-dots loading-md"></span>
      正在加载设置…
    </div>

    <form v-else class="flex flex-col gap-5" @submit.prevent="save">
      <!-- 站点信息 -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4 p-4">
          <h2 class="card-title text-base">
            <Icon name="settings" :size="18" />
            站点信息
          </h2>
          <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">站点名称（登录页 / 验证器展示）</span>
              <input
                v-model="form.site_name"
                type="text"
                class="input input-bordered w-full"
                maxlength="64"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">站点 Logo 地址（可选）</span>
              <input
                v-model="form.site_logo"
                type="text"
                class="input input-bordered w-full"
                placeholder="https://…/logo.png"
              />
            </label>
          </div>
        </div>
      </div>

      <!-- 编辑器资源（Vditor） -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4 p-4">
          <h2 class="card-title text-base">
            <Icon name="markdown" :size="18" />
            编辑器资源（Vditor）
          </h2>
          <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">资源加载方式</span>
              <select v-model="form.vditor_cdn_mode" class="select select-bordered w-full">
                <option value="local">本地自托管（/vditor，内网 / 离线可用）</option>
                <option value="unpkg">unpkg 公共 CDN（{{ UNPKG_VDITOR_CDN }}）</option>
                <option value="custom">自定义 CDN / 资源地址</option>
              </select>
            </label>
            <label v-if="form.vditor_cdn_mode === 'custom'" class="fieldset">
              <span class="fieldset-legend text-xs">
                自定义 Vditor 资源地址（https://… 或 / 开头的站内路径）
              </span>
              <input
                v-model="form.vditor_cdn_custom"
                type="text"
                class="input input-bordered w-full"
                :placeholder="`https://unpkg.com/vditor@${VDITOR_VERSION}`"
                maxlength="512"
                autocomplete="off"
              />
            </label>
          </div>
          <p class="text-xs text-base-content/60">
            本地自托管：使用随应用同域打包的 Vditor 资源，不依赖外网，适合内网 / 离线部署； unpkg
            CDN：Vditor 的 Markdown 渲染（lute）、代码高亮、图标、主题等运行时资源改为从
            {{ UNPKG_VDITOR_CDN }}/dist/… 加载，适合公网部署（客户端需能访问
            unpkg.com，服务端会自动在 CSP 中放行该域名）；CDN 版本号与当前内置 Vditor（{{
              VDITOR_VERSION
            }}）保持一致。保存后新打开的编辑器 / 预览立即生效，刷新页面后全部生效。
          </p>
        </div>
      </div>

      <!-- 注册与账号安全 -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4 p-4">
          <h2 class="card-title text-base">
            <Icon name="shield" :size="18" />
            注册与账号安全
          </h2>
          <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">注册模式</span>
              <select v-model="form.register_mode" class="select select-bordered w-full">
                <option v-for="mode in registerModes" :key="mode.value" :value="mode.value">
                  {{ mode.label }}
                </option>
              </select>
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">密码最小长度（6-128）</span>
              <input
                v-model.number="form.password_min_length"
                type="number"
                min="6"
                max="128"
                class="input input-bordered w-full"
              />
            </label>
          </div>
          <div class="rounded-box border border-base-300 bg-base-100 p-3">
            <div class="mb-3 flex items-center gap-2">
              <Icon name="key" :size="16" />
              <h3 class="text-sm font-semibold">邀请码管理</h3>
            </div>
            <InviteCodesAdminPanel />
          </div>
        </div>
      </div>

      <!-- 存储与分享默认值 -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4 p-4">
          <h2 class="card-title text-base">
            <Icon name="database" :size="18" />
            存储与分享默认值
          </h2>
          <div class="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-4">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">
                新用户默认存储空间（单位：GB，0 = 不限；当前：{{
                  quotaLabel(form.default_quota_bytes)
                }}）
              </span>
              <div class="join w-full">
                <input
                  v-model="form.default_quota_gb"
                  type="text"
                  inputmode="decimal"
                  class="input input-bordered join-item w-full"
                  placeholder="如 5（默认单位 GB），0 = 不限"
                />
                <span
                  class="join-item flex items-center border border-base-300 bg-base-200 px-3 text-xs"
                  >GB</span
                >
              </div>
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">回收站保留天数（1-3650）</span>
              <input
                v-model.number="form.trash_retention_days"
                type="number"
                min="1"
                max="3650"
                class="input input-bordered w-full"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">分享默认有效期（天，0 = 永久）</span>
              <input
                v-model.number="form.share_default_expire_days"
                type="number"
                min="0"
                max="3650"
                class="input input-bordered w-full"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">分享默认最大下载次数（0 = 不限）</span>
              <input
                v-model.number="form.share_max_downloads"
                type="number"
                min="0"
                class="input input-bordered w-full"
              />
            </label>
          </div>
        </div>
      </div>

      <!-- 文件直链分享（对象存储风格，独立权限 share:direct） -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4 p-4">
          <div class="flex items-center justify-between gap-2">
            <h2 class="card-title text-base">
              <Icon name="link" :size="18" />
              文件直链分享
            </h2>
            <span
              class="badge badge-sm"
              :class="form.share_direct_enabled ? 'badge-success' : 'badge-ghost'"
            >
              {{ form.share_direct_enabled ? '已开启' : '未开启' }}
            </span>
          </div>
          <div class="rounded-box border border-base-300 bg-base-100 p-3">
            <label class="flex cursor-pointer items-center gap-3">
              <input
                v-model="form.share_direct_enabled"
                type="checkbox"
                class="toggle toggle-primary toggle-sm"
                aria-label="开启直链分享"
              />
              <span class="flex flex-col">
                <span class="text-sm font-medium">开启直链分享功能</span>
                <span class="text-xs text-base-content/60">
                  默认关闭。类似对象存储的直链：访问链接直接返回文件原始内容（无落地页），图片 /
                  音视频 / PDF 等安全类型内联展示并支持 Range 断点续传，其余类型强制按附件下载。
                  直链是独立权限
                  share:direct：普通用户默认不具备，需要管理员在「角色与权限」中显式授予；
                  关闭后所有已创建的直链立即失效，重新开启后恢复。
                </span>
              </span>
            </label>
          </div>
        </div>
      </div>

      <!-- 缩略图生成 -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4 p-4">
          <h2 class="card-title text-base">
            <Icon name="photo" :size="18" />
            缩略图生成
          </h2>
          <div class="rounded-box border border-base-300 bg-base-100 p-3">
            <label class="flex cursor-pointer items-center gap-3">
              <input
                v-model="form.thumbnail_enabled"
                type="checkbox"
                class="toggle toggle-primary toggle-sm"
              />
              <span class="flex flex-col">
                <span class="text-sm font-medium">开启图片缩略图生成</span>
                <span class="text-xs text-base-content/60">
                  默认关闭；开启后上传的新图片会在后台异步生成不超过 50KB 的 JPEG
                  缩略图（保存在图片所在目录），避免阻塞上传；列表平铺视图优先显示缩略图。
                </span>
              </span>
            </label>
          </div>
          <div
            v-if="form.thumbnail_enabled"
            class="rounded-box border border-base-300 bg-base-200/40 p-3"
          >
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div class="text-xs text-base-content/70">
                <p class="text-sm font-medium text-base-content/90">刷新存量缩略图</p>
                <p class="mt-1">
                  扫描系统中现有没有缩略图的图片文件，在后台异步补生成；已在队列中的文件不会重复入队，进度可在任务中心（类型：缩略图生成）查看。
                </p>
                <p v-if="!savedThumbnailEnabled" class="mt-1 text-warning">
                  请先保存设置开启缩略图功能，再点击刷新。
                </p>
                <p
                  v-else-if="refreshResult"
                  role="status"
                  aria-live="polite"
                  class="mt-1"
                  :class="refreshResult.failed > 0 ? 'text-warning' : 'text-success'"
                >
                  {{ refreshSummary }}
                </p>
              </div>
              <button
                type="button"
                class="btn btn-outline btn-sm shrink-0"
                :disabled="!canRefreshThumbnails || refreshingThumbnails"
                @click="refreshThumbnails"
              >
                <span v-if="refreshingThumbnails" class="loading loading-spinner loading-xs"></span>
                <Icon v-else name="refresh" :size="16" />
                {{ refreshingThumbnails ? '正在刷新…' : '刷新缩略图' }}
              </button>
            </div>
          </div>
        </div>
      </div>

      <!-- 即时聊天（仅超级管理员可控制开关） -->
      <div
        v-if="currentUser.isSuperAdmin"
        class="card border border-base-300 bg-base-100 shadow-sm"
      >
        <div class="card-body gap-4 p-4">
          <h2 class="card-title text-base">
            <Icon name="chat" :size="18" />
            即时聊天
          </h2>
          <div class="rounded-box border border-base-300 bg-base-100 p-3">
            <label class="flex cursor-pointer items-center gap-3">
              <input
                v-model="form.chat_enabled"
                type="checkbox"
                class="toggle toggle-primary toggle-sm"
                aria-label="开启即时聊天"
              />
              <span class="flex flex-col">
                <span class="text-sm font-medium">开启即时聊天功能</span>
                <span class="text-xs text-base-content/60">
                  默认关闭；开启后顶栏「便签」之后会显示聊天入口，用户可发起单聊 /
                  群聊并发送文本与网盘文件消息；
                  关闭后接口立即拒绝且在线连接会断开。仅超级管理员可修改此开关。
                </span>
              </span>
            </label>
          </div>
        </div>
      </div>

      <!-- 离线下载（aria2 / qBittorrent） -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4 p-4">
          <div class="flex items-center justify-between gap-2">
            <h2 class="card-title text-base">
              <Icon name="cloud-download" :size="18" />
              离线下载
            </h2>
            <span
              class="badge badge-sm"
              :class="form.offline_enabled ? 'badge-success' : 'badge-ghost'"
            >
              {{ form.offline_enabled ? '已开启' : '未开启' }}
            </span>
          </div>

          <div class="rounded-box border border-base-300 bg-base-100 p-3">
            <label class="flex cursor-pointer items-center gap-3">
              <input
                v-model="form.offline_enabled"
                type="checkbox"
                class="toggle toggle-primary toggle-sm"
                aria-label="开启离线下载"
              />
              <span class="flex flex-col">
                <span class="text-sm font-medium">开启离线下载功能</span>
                <span class="text-xs text-base-content/60">
                  开启后，拥有「使用离线下载」权限的用户可在「全部文件」创建磁力链接、HTTP 链接（仅
                  aria2）或种子下载任务，服务端下载完成后自动保存到用户指定的文件夹；关闭后新任务会被拒绝，已有任务进度仍可在传输列表中查看。
                </span>
              </span>
            </label>
          </div>

          <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">下载器</span>
              <select v-model="form.offline_downloader" class="select select-bordered w-full">
                <option value="aria2">aria2（JSON-RPC，支持磁力 / HTTP / 种子）</option>
                <option value="qbittorrent">
                  qBittorrent（WebUI，支持磁力 / 种子，不支持 HTTP）
                </option>
              </select>
              <span class="text-xs text-base-content/50">
                配置好任意一个下载器即可使用，切换后请保存并测试连接
              </span>
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">下载临时目录（可选）</span>
              <input
                v-model="form.offline_download_dir"
                type="text"
                class="input input-bordered w-full"
                placeholder="留空使用下载器默认目录"
                maxlength="512"
                autocomplete="off"
              />
              <span class="text-xs text-base-content/50">
                PanLite 服务端需能读取此目录；与下载器在同一台服务器时建议留空
              </span>
            </label>
          </div>

          <!-- aria2 配置 -->
          <div
            v-if="form.offline_downloader === 'aria2'"
            class="grid grid-cols-1 gap-4 rounded-box border border-base-300 bg-base-200/40 p-3 md:grid-cols-2"
          >
            <label class="fieldset">
              <span class="fieldset-legend text-xs">aria2 RPC 地址</span>
              <input
                v-model="form.offline_aria2_rpc_url"
                type="url"
                class="input input-bordered input-sm w-full"
                placeholder="http://127.0.0.1:6800/jsonrpc"
                maxlength="512"
                autocomplete="off"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">aria2 RPC 密钥（Secret，可选）</span>
              <input
                v-model="form.offline_aria2_secret"
                type="password"
                class="input input-bordered input-sm w-full"
                :placeholder="offlineAria2SecretSet ? '已设置，留空保持不变' : '未设置则留空'"
                maxlength="512"
                autocomplete="new-password"
              />
              <span class="text-xs text-base-content/50">
                {{
                  offlineAria2SecretSet
                    ? '密钥已加密保存，出于安全不回显'
                    : '对应 aria2 启动参数 --rpc-secret'
                }}
              </span>
            </label>
          </div>

          <!-- qBittorrent 配置 -->
          <div
            v-else
            class="grid grid-cols-1 gap-4 rounded-box border border-base-300 bg-base-200/40 p-3 md:grid-cols-2"
          >
            <label class="fieldset md:col-span-2">
              <span class="fieldset-legend text-xs">qBittorrent WebUI 地址</span>
              <input
                v-model="form.offline_qbittorrent_url"
                type="url"
                class="input input-bordered input-sm w-full"
                placeholder="http://127.0.0.1:8080"
                maxlength="512"
                autocomplete="off"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">WebUI 用户名</span>
              <input
                v-model="form.offline_qbittorrent_username"
                type="text"
                class="input input-bordered input-sm w-full"
                placeholder="如 admin"
                maxlength="128"
                autocomplete="off"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">WebUI 密码</span>
              <input
                v-model="form.offline_qbittorrent_password"
                type="password"
                class="input input-bordered input-sm w-full"
                :placeholder="offlineQbPasswordSet ? '已设置，留空保持不变' : '请输入 WebUI 密码'"
                maxlength="512"
                autocomplete="new-password"
              />
              <span class="text-xs text-base-content/50">
                {{
                  offlineQbPasswordSet ? '密码已加密保存，出于安全不回显' : '密码使用主密钥加密保存'
                }}
              </span>
            </label>
          </div>

          <div class="rounded-box border border-base-300 bg-base-200/40 p-3">
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div class="min-w-0 text-xs text-base-content/70">
                <p class="text-sm font-medium text-base-content/90">测试下载器连接</p>
                <p class="mt-1">
                  测试使用已保存的配置；修改下载器设置后请先点击页面底部「保存设置」再测试。
                </p>
                <p v-if="form.offline_enabled && !savedOfflineEnabled" class="mt-1 text-warning">
                  离线下载尚未保存为开启状态，请先保存设置。
                </p>
                <p
                  v-if="offlineTestResult"
                  role="status"
                  aria-live="polite"
                  class="mt-1 break-all"
                  :class="offlineTestOk ? 'text-success' : 'text-error'"
                >
                  {{ offlineTestResult }}
                </p>
              </div>
              <button
                type="button"
                class="btn btn-outline btn-sm shrink-0"
                :disabled="!canTestOffline"
                @click="testOfflineConnection"
              >
                <span v-if="testingOffline" class="loading loading-spinner loading-xs"></span>
                <Icon v-else name="server" :size="16" />
                {{ testingOffline ? '正在测试…' : '测试连接' }}
              </button>
            </div>
          </div>

          <p class="text-xs text-base-content/55">
            <Icon name="info" :size="13" class="mr-1 inline" />
            离线下载为独立权限，普通用户默认没有；请在「角色与权限」中为对应用户角色授权「使用离线下载」。
            {{
              form.offline_downloader === 'qbittorrent'
                ? 'qBittorrent 不支持 HTTP 直链。'
                : 'aria2 支持磁力链接、HTTP 直链与种子文件。'
            }}
          </p>
        </div>
      </div>

      <!-- 邮箱服务（SMTP） -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4 p-4">
          <div class="flex items-center justify-between gap-2">
            <h2 class="card-title text-base">
              <Icon name="mail" :size="18" />
              邮箱服务（SMTP）
            </h2>
            <span
              class="badge badge-sm"
              :class="form.mail_enabled ? 'badge-success' : 'badge-ghost'"
            >
              {{ form.mail_enabled ? '已开启' : '未开启' }}
            </span>
          </div>

          <div class="rounded-box border border-base-300 bg-base-100 p-3">
            <label class="flex cursor-pointer items-center gap-3">
              <input
                v-model="form.mail_enabled"
                type="checkbox"
                class="toggle toggle-primary toggle-sm"
              />
              <span class="flex flex-col">
                <span class="text-sm font-medium">开启邮箱服务</span>
                <span class="text-xs text-base-content/60">
                  开启后：用户忘记密码可通过绑定邮箱接收验证码重置密码；已开启「邮箱二次验证」的用户登录时可通过邮箱接收验证码完成验证。关闭后登录将不再要求邮箱验证码。
                </span>
              </span>
            </label>
          </div>

          <div class="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-4">
            <label class="fieldset lg:col-span-2">
              <span class="fieldset-legend text-xs">SMTP 服务器地址</span>
              <input
                v-model="form.mail_host"
                type="text"
                class="input input-bordered w-full"
                placeholder="如 smtp.example.com"
                maxlength="255"
                autocomplete="off"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">SMTP 端口（1-65535）</span>
              <input
                v-model.number="form.mail_port"
                type="number"
                min="1"
                max="65535"
                class="input input-bordered w-full"
              />
            </label>
            <div class="fieldset">
              <span class="fieldset-legend text-xs">连接加密方式</span>
              <label class="flex h-10 cursor-pointer items-center gap-2 text-sm">
                <input v-model="form.mail_ssl" type="checkbox" class="checkbox checkbox-sm" />
                SSL/TLS 直接连接
              </label>
              <span class="text-xs text-base-content/50">
                465 端口勾选；587 端口不勾选（自动使用 STARTTLS）
              </span>
            </div>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">SMTP 用户名（可选）</span>
              <input
                v-model="form.mail_user"
                type="text"
                class="input input-bordered w-full"
                placeholder="通常为完整邮箱地址"
                maxlength="255"
                autocomplete="off"
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">SMTP 密码 / 授权码</span>
              <input
                v-model="form.mail_password"
                type="password"
                class="input input-bordered w-full"
                :placeholder="mailPasswordSet ? '已设置，留空保持不变' : '请输入密码或授权码'"
                maxlength="512"
                autocomplete="new-password"
              />
              <span class="text-xs text-base-content/50">
                {{ mailPasswordSet ? '密码已加密保存，出于安全不回显' : '密码使用主密钥加密保存' }}
              </span>
            </label>
            <label class="fieldset lg:col-span-2">
              <span class="fieldset-legend text-xs"
                >发件人邮箱（可选，默认与 SMTP 用户名相同）</span
              >
              <input
                v-model="form.mail_from"
                type="email"
                class="input input-bordered w-full"
                placeholder="如 noreply@example.com"
                maxlength="255"
                autocomplete="off"
              />
            </label>
          </div>

          <div class="rounded-box border border-base-300 bg-base-200/40 p-3">
            <div class="flex flex-col gap-3 sm:flex-row sm:items-end">
              <label class="fieldset min-w-0 grow">
                <span class="fieldset-legend text-xs">测试收件邮箱（需先保存邮箱配置）</span>
                <input
                  v-model="testMailTo"
                  type="email"
                  class="input input-bordered input-sm w-full"
                  placeholder="name@example.com"
                  autocomplete="off"
                />
              </label>
              <button
                type="button"
                class="btn btn-outline btn-sm shrink-0"
                :disabled="!canSendTestMail || sendingTestMail"
                @click="sendMailTest"
              >
                <span v-if="sendingTestMail" class="loading loading-spinner loading-xs"></span>
                <Icon v-else name="mail" :size="16" />
                {{ sendingTestMail ? '正在发送…' : '发送测试邮件' }}
              </button>
            </div>
            <p v-if="!savedMailEnabled" class="mt-2 text-xs text-warning">
              请先保存设置并开启邮箱服务，再发送测试邮件。
            </p>
            <p
              v-else-if="testMailResult"
              role="status"
              aria-live="polite"
              class="mt-2 text-xs text-base-content/70"
            >
              {{ testMailResult }}
            </p>
          </div>
        </div>
      </div>

      <div class="flex items-center justify-end gap-2">
        <span class="text-xs text-base-content/50">保存后立即生效，无需重启服务</span>
        <button class="btn btn-primary btn-sm" type="submit" :disabled="saving">
          <span v-if="saving" class="loading loading-spinner loading-xs"></span>
          保存设置
        </button>
      </div>
    </form>
  </div>
</template>
