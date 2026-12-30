<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import {
  getAdminSettings,
  refreshMissingThumbnails,
  sendTestMail,
  updateAdminSettings,
} from '@/api/admin'
import { useToastStore } from '@/stores/toast'
import { useUserStore } from '@/stores/user'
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

const form = reactive({
  site_name: '',
  site_logo: '',
  register_mode: 'open',
  default_quota_bytes: 0,
  default_quota_gb: '0',
  trash_retention_days: 30,
  password_min_length: 8,
  share_default_expire_days: 7,
  share_max_downloads: 0,
  thumbnail_enabled: false,
  chat_enabled: false,
  mail_enabled: false,
  mail_host: '',
  mail_port: 465,
  mail_user: '',
  mail_password: '',
  mail_from: '',
  mail_ssl: true,
})

const registerModes = [
  { value: 'open', label: '开放注册：任何人可自助注册' },
  { value: 'invite', label: '邀请注册：需填写邀请码' },
  { value: 'admin_only', label: '仅管理员创建账号' },
  { value: 'closed', label: '关闭自助注册' },
]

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
    Object.assign(form, {
      site_name: data.site_name ?? 'PanLite',
      site_logo: data.site_logo ?? '',
      register_mode: data.register_mode ?? 'open',
      default_quota_bytes: data.default_quota_bytes ?? 0,
      default_quota_gb: bytesToQuotaInput(data.default_quota_bytes ?? 0),
      trash_retention_days: data.trash_retention_days ?? 30,
      password_min_length: data.password_min_length ?? 8,
      share_default_expire_days: data.share_default_expire_days ?? 0,
      share_max_downloads: data.share_max_downloads ?? 0,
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
  saving.value = true
  try {
    const payload = {
      site_name: form.site_name.trim(),
      site_logo: form.site_logo.trim(),
      register_mode: form.register_mode,
      default_quota_bytes: quotaBytes,
      trash_retention_days: Number(form.trash_retention_days),
      password_min_length: Number(form.password_min_length),
      share_default_expire_days: Number(form.share_default_expire_days),
      share_max_downloads: Number(form.share_max_downloads),
      thumbnail_enabled: Boolean(form.thumbnail_enabled),
      mail_enabled: Boolean(form.mail_enabled),
      mail_host: form.mail_host.trim(),
      mail_port: Number(form.mail_port) || 465,
      mail_user: form.mail_user.trim(),
      mail_from: form.mail_from.trim(),
      mail_ssl: Boolean(form.mail_ssl),
    }
    // 密码留空表示保持已保存密码不变
    if (form.mail_password) payload.mail_password = form.mail_password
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
    Object.assign(form, {
      site_name: data.site_name,
      site_logo: data.site_logo ?? '',
      register_mode: data.register_mode,
      default_quota_bytes: data.default_quota_bytes ?? 0,
      default_quota_gb: bytesToQuotaInput(data.default_quota_bytes ?? 0),
      trash_retention_days: data.trash_retention_days,
      password_min_length: data.password_min_length,
      share_default_expire_days: data.share_default_expire_days,
      share_max_downloads: data.share_max_downloads,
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
      <div v-if="currentUser.isSuperAdmin" class="card border border-base-300 bg-base-100 shadow-sm">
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
                  默认关闭；开启后顶栏「便签」之后会显示聊天入口，用户可发起单聊 / 群聊并发送文本与网盘文件消息；
                  关闭后接口立即拒绝且在线连接会断开。仅超级管理员可修改此开关。
                </span>
              </span>
            </label>
          </div>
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
              <span class="fieldset-legend text-xs">发件人邮箱（可选，默认与 SMTP 用户名相同）</span>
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
