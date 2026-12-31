<script setup>
import { computed, reactive, ref, watch } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { createAdminStorage, createStorage, updateAdminStorage, updateStorage } from '@/api/storage'
import { fetchSystemInfo } from '@/api/system'
import { useToastStore } from '@/stores/toast'

/**
 * 存储策略表单对话框：管理员全局策略（local / S3 / OpenList / WebDAV）与用户个人存储（S3 / OpenList / WebDAV）。
 * 编辑时密钥字段留空表示保留原值；后端返回的 config 已脱敏（密钥为空字符串）。
 */
const props = defineProps({
  open: { type: Boolean, default: false },
  /** 'global' | 'personal' */
  scope: { type: String, default: 'personal' },
  policy: { type: Object, default: null },
})
const emit = defineEmits(['close', 'saved'])

const toast = useToastStore()
const saving = ref(false)
const error = ref('')

const isEdit = computed(() => Boolean(props.policy?.id))
const isGlobal = computed(() => props.scope === 'global')
const drivers = computed(() =>
  isGlobal.value
    ? [
        { value: 'local', label: '本地存储（local）' },
        { value: 's3', label: 'S3 兼容对象存储（s3）' },
        { value: 'openlist', label: 'OpenList（openlist）' },
        { value: 'webdav', label: 'WebDAV 服务（webdav）' },
      ]
    : [
        { value: 's3', label: 'S3 兼容对象存储（s3）' },
        { value: 'openlist', label: 'OpenList（openlist）' },
        { value: 'webdav', label: 'WebDAV 服务（webdav）' },
      ],
)

const form = reactive({
  name: '',
  driver: 's3',
  status: 'active',
  transfer_mode: '',
  root_path: '',
  priority: 0,
  capacity_gb: 0,
  // S3
  endpoint: '',
  region: '',
  bucket: '',
  access_key: '',
  secret_key: '',
  path_prefix: '',
  path_style: false,
  use_ssl: true,
  // OpenList
  base_url: '',
  auth_mode: 'token',
  token: '',
  username: '',
  password: '',
  mount_path: '',
  // WebDAV 客户端标识（User-Agent，留空使用默认 Go-http-client/1.1;PanLite/{版本号}）
  user_agent: '',
})

// 默认客户端标识与后端 DefaultUserAgent() 对齐：Go-http-client/1.1;PanLite/{version.Version}
const serverVersion = ref('')
const defaultWebdavUserAgent = computed(
  () => `Go-http-client/1.1;PanLite/${serverVersion.value || '{版本号}'}`,
)

async function loadServerVersion() {
  if (serverVersion.value) return
  try {
    const info = await fetchSystemInfo()
    serverVersion.value = String(info?.version || '').trim()
  } catch {
    // 版本号获取失败不影响表单使用，占位保留 {版本号}
  }
}

const transferModes = computed(() => {
  if (form.driver === 'local') return []
  if (form.driver === 'webdav') return []
  if (form.driver === 's3') {
    return [
      { value: 'direct', label: 'direct（推荐：预签名直链）' },
      { value: 'proxy', label: 'proxy（服务端代理下载）' },
      { value: 'redirect', label: 'redirect（302 跳转）' },
    ]
  }
  return [
    { value: 'redirect', label: 'redirect（推荐：跳转下载）' },
    { value: 'proxy', label: 'proxy（服务端代理下载）' },
  ]
})

function resetForm() {
  const p = props.policy
  const cfg = p?.config || {}
  form.name = p?.name || ''
  form.driver = p?.driver || (isGlobal.value ? 'local' : 's3')
  form.status = p?.status || 'active'
  form.transfer_mode = p?.transfer_mode || ''
  form.root_path = p?.root_path || ''
  form.priority = Number(p?.priority ?? 0)
  const capacityBytes = Number(cfg.capacity_bytes ?? 0)
  form.capacity_gb = capacityBytes > 0 ? capacityBytes / 1024 ** 3 : 0
  form.endpoint = cfg.endpoint || ''
  form.region = cfg.region || ''
  form.bucket = cfg.bucket || ''
  form.access_key = cfg.access_key || ''
  form.secret_key = ''
  form.path_prefix = cfg.path_prefix || ''
  form.path_style = Boolean(cfg.path_style)
  form.use_ssl = cfg.use_ssl === undefined || cfg.use_ssl === null ? true : Boolean(cfg.use_ssl)
  form.base_url = cfg.base_url || ''
  const hasUserPass = Boolean(cfg.username)
  form.auth_mode = hasUserPass ? 'password' : 'token'
  form.token = ''
  form.username = cfg.username || ''
  form.password = ''
  form.mount_path = cfg.mount_path || ''
  form.user_agent = cfg.user_agent || ''
  error.value = ''
  saving.value = false
}

watch(
  () => props.open,
  (open) => {
    if (open) {
      resetForm()
      loadServerVersion()
    }
  },
  { immediate: true },
)

function buildPayload() {
  const config = {}
  if (form.driver === 's3') {
    config.endpoint = form.endpoint.trim()
    config.region = form.region.trim()
    config.bucket = form.bucket.trim()
    config.access_key = form.access_key.trim()
    config.secret_key = form.secret_key
    config.path_prefix = form.path_prefix.trim()
    config.path_style = form.path_style
    config.use_ssl = form.use_ssl
  } else if (form.driver === 'openlist') {
    config.base_url = form.base_url.trim()
    config.mount_path = form.mount_path.trim()
    if (form.auth_mode === 'token') {
      config.token = form.token.trim()
    } else {
      config.username = form.username.trim()
      config.password = form.password
    }
  } else if (form.driver === 'webdav') {
    config.base_url = form.base_url.trim()
    config.mount_path = form.mount_path.trim()
    config.username = form.username.trim()
    config.password = form.password
    config.user_agent = form.user_agent.trim()
  }
  if (isGlobal.value) {
    const gb = Number(form.capacity_gb)
    config.capacity_bytes = Number.isFinite(gb) && gb > 0 ? Math.round(gb * 1024 ** 3) : 0
  }
  const payload = {
    name: form.name.trim(),
    driver: form.driver,
    config,
    transfer_mode: form.transfer_mode || undefined,
    status: form.status,
  }
  if (isGlobal.value) {
    const priority = Number(form.priority)
    payload.priority = Number.isFinite(priority) ? Math.max(0, Math.trunc(priority)) : 0
  }
  if (form.driver === 'local') {
    payload.root_path = form.root_path.trim()
  } else if (form.driver === 's3' && form.path_prefix.trim() && !isEdit.value) {
    payload.root_path = form.path_prefix.trim()
  } else if (form.driver === 'openlist' && form.mount_path.trim() && !isEdit.value) {
    payload.root_path = form.mount_path.trim()
  } else if (form.driver === 'webdav' && form.mount_path.trim() && !isEdit.value) {
    payload.root_path = form.mount_path.trim()
  }
  return payload
}

async function submit() {
  if (saving.value) return
  error.value = ''
  if (!form.name.trim()) {
    error.value = '请输入策略名称'
    return
  }
  if (isGlobal.value) {
    const priority = Number(form.priority)
    if (!Number.isFinite(priority) || priority < 0 || !Number.isInteger(priority)) {
      error.value = '分配顺序必须为不小于 0 的整数（数字越小越优先）'
      return
    }
    const capGb = Number(form.capacity_gb)
    if (!Number.isFinite(capGb) || capGb < 0) {
      error.value = '容量上限必须为不小于 0 的数字（0 表示不限）'
      return
    }
  }
  if (form.driver === 's3') {
    if (!form.endpoint.trim() || !form.bucket.trim()) {
      error.value = 'S3 配置必须填写 endpoint 与 bucket'
      return
    }
    if (!form.access_key.trim() || (!isEdit.value && !form.secret_key)) {
      error.value = 'S3 配置必须填写 access_key 与 secret_key'
      return
    }
  }
  if (form.driver === 'openlist') {
    if (!/^https?:\/\//i.test(form.base_url.trim())) {
      error.value = 'OpenList 地址必须以 http:// 或 https:// 开头'
      return
    }
    if (form.auth_mode === 'token' && !form.token.trim() && !isEdit.value) {
      error.value = '请填写 OpenList API Token'
      return
    }
    if (form.auth_mode === 'password') {
      if (!form.username.trim()) {
        error.value = '请填写 OpenList 用户名'
        return
      }
      if (!form.password && !isEdit.value) {
        error.value = '请填写 OpenList 密码'
        return
      }
    }
  }
  if (form.driver === 'webdav') {
    if (!/^https?:\/\//i.test(form.base_url.trim())) {
      error.value = 'WebDAV 地址必须以 http:// 或 https:// 开头（如 https://host/webdav）'
      return
    }
    if (!form.username.trim()) {
      error.value = '请填写 WebDAV 用户名'
      return
    }
    if (!form.password && !isEdit.value) {
      error.value = '请填写 WebDAV 密码（挂载 PanLite 时请使用设备专用密码）'
      return
    }
    if (form.user_agent.trim().length > 255) {
      error.value = 'WebDAV 客户端标识不能超过 255 个字符'
      return
    }
  }
  saving.value = true
  try {
    const payload = buildPayload()
    if (isGlobal.value) {
      if (isEdit.value) await updateAdminStorage(props.policy.id, payload)
      else await createAdminStorage(payload)
    } else if (isEdit.value) {
      await updateStorage(props.policy.id, payload)
    } else {
      await createStorage(payload)
    }
    toast.success(isEdit.value ? '存储策略已更新' : '存储策略已创建')
    emit('saved')
    emit('close')
  } catch (err) {
    error.value = err?.message || '保存失败，请稍后重试'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div
    v-if="open"
    class="modal modal-open"
    role="dialog"
    aria-modal="true"
    :aria-label="isEdit ? '编辑存储策略' : '新建存储策略'"
  >
    <div class="modal-box max-h-[90vh] max-w-2xl overflow-y-auto">
      <div class="flex items-start justify-between gap-2">
        <h3 class="flex items-center gap-2 text-lg font-semibold">
          <Icon name="database" :size="18" class="text-primary" />
          {{ isEdit ? '编辑存储策略' : isGlobal ? '新建全局存储策略' : '新建个人存储' }}
        </h3>
        <button
          class="btn btn-ghost btn-xs btn-square"
          type="button"
          aria-label="关闭"
          :disabled="saving"
          @click="emit('close')"
        >
          <Icon name="x-mark" :size="15" />
        </button>
      </div>
      <p class="mt-1 text-sm text-base-content/60">
        {{
          isGlobal
            ? '系统存储池由管理员统一配置与分配，普通用户不可见（仅能看到系统分配可用空间）；默认顺序填充，当前池写满后自动切换到下一个池。'
            : '个人存储仅对你自己生效：启用后会作为「挂载空间」显示在文件管理侧边栏，可直接浏览远端已有文件；也可设为默认写入位置。已写入文件的策略在清空前不能删除。'
        }}
      </p>

      <form class="mt-4 flex flex-col gap-3" @submit.prevent="submit">
        <div class="grid gap-3 sm:grid-cols-2">
          <label class="form-control w-full">
            <span class="label-text mb-1 text-xs">策略名称</span>
            <input
              v-model="form.name"
              type="text"
              class="input input-bordered input-sm w-full"
              maxlength="64"
              placeholder="如：公司 MinIO / 家庭 NAS"
            />
          </label>
          <label class="form-control w-full">
            <span class="label-text mb-1 text-xs">存储驱动</span>
            <select
              v-model="form.driver"
              class="select select-bordered select-sm w-full"
              :disabled="isEdit"
              @change="form.transfer_mode = ''"
            >
              <option v-for="d in drivers" :key="d.value" :value="d.value">{{ d.label }}</option>
            </select>
          </label>
        </div>

        <!-- 系统级存储池分配与容量 -->
        <div v-if="isGlobal" class="grid gap-3 sm:grid-cols-2">
          <label class="form-control w-full">
            <span class="label-text mb-1 text-xs">分配顺序（priority，数字越小越优先）</span>
            <input
              v-model.number="form.priority"
              type="number"
              min="0"
              step="1"
              class="input input-bordered input-sm w-full"
            />
            <span class="mt-1 text-xs text-base-content/50">
              顺序填充策略下按此顺序依次写入，当前池满后切换到下一个池
            </span>
          </label>
          <label class="form-control w-full">
            <span class="label-text mb-1 text-xs">容量上限（GB，0 = 不限）</span>
            <input
              v-model.number="form.capacity_gb"
              type="number"
              min="0"
              step="0.01"
              class="input input-bordered input-sm w-full"
            />
            <span class="mt-1 text-xs text-base-content/50">
              本地存储池同时受磁盘真实剩余空间约束；S3 / OpenList 可设置上限用于满后切换
            </span>
          </label>
        </div>

        <!-- 本地存储 -->
        <template v-if="form.driver === 'local'">
          <label class="form-control w-full">
            <span class="label-text mb-1 text-xs">本地根路径（root_path）</span>
            <input
              v-model="form.root_path"
              type="text"
              class="input input-bordered input-sm w-full font-mono"
              placeholder="./data/storage"
            />
            <span class="mt-1 text-xs text-base-content/50">
              相对于服务端运行目录的路径；默认 ./data/storage
            </span>
          </label>
        </template>

        <!-- S3 -->
        <template v-else-if="form.driver === 's3'">
          <div class="grid gap-3 sm:grid-cols-2">
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">Endpoint（S3 API 地址）</span>
              <input
                v-model="form.endpoint"
                type="text"
                class="input input-bordered input-sm w-full font-mono"
                placeholder="s3.amazonaws.com 或 127.0.0.1:9000"
              />
            </label>
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">Bucket</span>
              <input
                v-model="form.bucket"
                type="text"
                class="input input-bordered input-sm w-full font-mono"
                placeholder="panlite"
              />
            </label>
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">Region</span>
              <input
                v-model="form.region"
                type="text"
                class="input input-bordered input-sm w-full font-mono"
                placeholder="us-east-1（可选）"
              />
            </label>
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">路径前缀（path_prefix）</span>
              <input
                v-model="form.path_prefix"
                type="text"
                class="input input-bordered input-sm w-full font-mono"
                placeholder="panlite/（可选）"
              />
            </label>
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">Access Key</span>
              <input
                v-model="form.access_key"
                type="text"
                class="input input-bordered input-sm w-full font-mono"
                autocomplete="off"
                placeholder="Access Key ID"
              />
            </label>
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">Secret Key</span>
              <input
                v-model="form.secret_key"
                type="password"
                class="input input-bordered input-sm w-full font-mono"
                autocomplete="new-password"
                :placeholder="isEdit && policy?.has_secret ? '留空保留原密钥' : 'Secret Access Key'"
              />
            </label>
          </div>
          <div class="flex flex-wrap gap-4 text-sm">
            <label class="flex cursor-pointer items-center gap-2">
              <input v-model="form.use_ssl" type="checkbox" class="checkbox checkbox-sm" />
              <span>使用 HTTPS（use_ssl）</span>
            </label>
            <label class="flex cursor-pointer items-center gap-2">
              <input v-model="form.path_style" type="checkbox" class="checkbox checkbox-sm" />
              <span>Path-Style 访问（MinIO 等自建服务通常需要勾选）</span>
            </label>
          </div>
        </template>

        <!-- OpenList -->
        <template v-else-if="form.driver === 'openlist'">
          <div class="grid gap-3 sm:grid-cols-2">
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">OpenList 服务地址（base_url）</span>
              <input
                v-model="form.base_url"
                type="url"
                class="input input-bordered input-sm w-full font-mono"
                placeholder="https://openlist.example.com"
              />
            </label>
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">挂载路径（mount_path）</span>
              <input
                v-model="form.mount_path"
                type="text"
                class="input input-bordered input-sm w-full font-mono"
                placeholder="/panlite（默认根目录）"
              />
            </label>
          </div>
          <div class="form-control">
            <span class="label-text mb-1 text-xs">鉴权方式</span>
            <div class="flex flex-wrap gap-4 text-sm">
              <label class="flex cursor-pointer items-center gap-1.5">
                <input v-model="form.auth_mode" type="radio" class="radio radio-sm" value="token" />
                <span>API Token</span>
              </label>
              <label class="flex cursor-pointer items-center gap-1.5">
                <input
                  v-model="form.auth_mode"
                  type="radio"
                  class="radio radio-sm"
                  value="password"
                />
                <span>用户名 / 密码登录</span>
              </label>
            </div>
          </div>
          <label v-if="form.auth_mode === 'token'" class="form-control w-full">
            <span class="label-text mb-1 text-xs">Token</span>
            <input
              v-model="form.token"
              type="password"
              class="input input-bordered input-sm w-full font-mono"
              autocomplete="new-password"
              :placeholder="
                isEdit && policy?.has_secret ? '留空保留原 Token' : 'OpenList 后台生成的 API Token'
              "
            />
          </label>
          <div v-else class="grid gap-3 sm:grid-cols-2">
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">用户名</span>
              <input
                v-model="form.username"
                type="text"
                class="input input-bordered input-sm w-full"
                autocomplete="off"
                placeholder="OpenList 用户名"
              />
            </label>
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">密码</span>
              <input
                v-model="form.password"
                type="password"
                class="input input-bordered input-sm w-full"
                autocomplete="new-password"
                :placeholder="isEdit && policy?.has_secret ? '留空保留原密码' : 'OpenList 密码'"
              />
            </label>
          </div>
        </template>

        <!-- WebDAV -->
        <template v-else-if="form.driver === 'webdav'">
          <div class="alert alert-info alert-soft py-2 text-xs leading-relaxed">
            挂载任意标准 WebDAV 服务（可填写其他 PanLite 实例的
            <span class="font-mono">https://host/webdav</span>）。认证使用 HTTP Basic：服务器为 PanLite
            时，用户名填账号用户名或邮箱，密码填「个人设置 → WebDAV」创建的设备专用密码（不是登录密码）。
            <template v-if="isGlobal">
              作为全局存储策略时，该 WebDAV 目录会作为系统级存储池（内容寻址写入对象），由系统按分配策略分配给用户使用，不会出现在用户的挂载空间列表中。
            </template>
            <template v-else>
              该挂载会作为你的「挂载空间」显示在文件管理侧边栏，可浏览远端已有文件并与「全部文件」互传。
            </template>
          </div>
          <div class="grid gap-3 sm:grid-cols-2">
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">WebDAV 服务地址（base_url）</span>
              <input
                v-model="form.base_url"
                type="url"
                class="input input-bordered input-sm w-full font-mono"
                placeholder="https://host/webdav"
              />
            </label>
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">挂载路径（mount_path，可选）</span>
              <input
                v-model="form.mount_path"
                type="text"
                class="input input-bordered input-sm w-full font-mono"
                placeholder="/docs（留空 = base_url 根目录）"
              />
            </label>
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">用户名</span>
              <input
                v-model="form.username"
                type="text"
                class="input input-bordered input-sm w-full"
                autocomplete="off"
                placeholder="WebDAV 用户名 / 邮箱"
              />
            </label>
            <label class="form-control w-full">
              <span class="label-text mb-1 text-xs">密码 / 设备专用密码</span>
              <input
                v-model="form.password"
                type="password"
                class="input input-bordered input-sm w-full"
                autocomplete="new-password"
                :placeholder="isEdit && policy?.has_secret ? '留空保留原密码' : 'WebDAV 密码或设备专用密码'"
              />
            </label>
            <label class="form-control w-full sm:col-span-2">
              <span class="label-text mb-1 text-xs">客户端标识（User-Agent，可选）</span>
              <input
                v-model="form.user_agent"
                type="text"
                class="input input-bordered input-sm w-full font-mono"
                maxlength="255"
                autocomplete="off"
                :placeholder="`留空使用默认：${defaultWebdavUserAgent}`"
              />
              <span class="mt-1 text-[11px] leading-relaxed text-base-content/50">
                部分 WebDAV 服务按客户端标识做白名单限制，可在此自定义（如 PanLite/1.0 或厂商指定标识）；留空默认发送
                <span class="font-mono">{{ defaultWebdavUserAgent }}</span>（版本号为当前 PanLite 版本）。
              </span>
            </label>
          </div>
        </template>

        <div class="grid gap-3 sm:grid-cols-2">
          <label v-if="form.driver !== 'local' && form.driver !== 'webdav'" class="form-control w-full">
            <span class="label-text mb-1 text-xs">传输 / 下载模式</span>
            <select v-model="form.transfer_mode" class="select select-bordered select-sm w-full">
              <option value="">默认（跟随驱动推荐）</option>
              <option v-for="m in transferModes" :key="m.value" :value="m.value">
                {{ m.label }}
              </option>
            </select>
          </label>
          <label v-if="isEdit" class="form-control w-full">
            <span class="label-text mb-1 text-xs">启用状态</span>
            <select v-model="form.status" class="select select-bordered select-sm w-full">
              <option value="active">启用（active）</option>
              <option value="disabled" :disabled="Boolean(policy?.is_default)">
                停用（disabled）
              </option>
            </select>
          </label>
        </div>

        <div v-if="error" class="alert alert-error alert-soft py-2 text-sm">
          <Icon name="exclamation" :size="16" />
          <span>{{ error }}</span>
        </div>

        <div class="modal-action mt-1">
          <button
            class="btn btn-ghost btn-sm"
            type="button"
            :disabled="saving"
            @click="emit('close')"
          >
            取消
          </button>
          <button class="btn btn-primary btn-sm gap-1" type="submit" :disabled="saving">
            <span v-if="saving" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="check" :size="15" />
            保存
          </button>
        </div>
      </form>
    </div>
    <div class="modal-backdrop" @click="!saving && emit('close')"></div>
  </div>
</template>
