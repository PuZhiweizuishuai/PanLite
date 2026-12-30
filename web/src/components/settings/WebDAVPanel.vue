<script setup>
import { computed, onMounted, ref } from 'vue'
import {
  createWebDAVDevice,
  fetchWebDAV,
  renameWebDAVDevice,
  revokeWebDAVDevice,
  updateWebDAVEnabled,
} from '@/api/webdav'
import { useToastStore } from '@/stores/toast'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import Icon from '@/components/common/Icon.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'

/**
 * WebDAV 管理 Tab：开启 / 关闭 WebDAV、连接地址与用户名展示、
 * 设备凭据的新增 / 重命名 / 吊销（每台设备一个专用密码，仅创建时显示一次）。
 */
const toast = useToastStore()

const loading = ref(true)
const loadError = ref('')
const overview = ref({ enabled: false, username: '', path: '/webdav', devices: [] })

const toggling = ref(false)
const disableConfirmOpen = ref(false)

// 添加设备
const addOpen = ref(false)
const addName = ref('')
const addError = ref('')
const creating = ref(false)
// 创建成功后的设备凭据（明文密码仅此时可得，关闭弹窗即清空）
const created = ref(null)

// 重命名
const renameTarget = ref(null)
const renameName = ref('')
const renameError = ref('')
const renaming = ref(false)

// 吊销
const revokeTarget = ref(null)
const revoking = ref(false)

const serverUrl = computed(() => {
  const path = overview.value.path || '/webdav'
  if (typeof window === 'undefined') return path
  return `${window.location.origin}${path}`
})

const devices = computed(() => overview.value.devices || [])

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const data = await fetchWebDAV()
    overview.value = {
      enabled: Boolean(data?.enabled),
      username: data?.username || '',
      path: data?.path || '/webdav',
      devices: Array.isArray(data?.devices) ? data.devices : [],
    }
  } catch (err) {
    loadError.value = err?.message || '加载 WebDAV 配置失败'
  } finally {
    loading.value = false
  }
}

async function copyText(text, label = '内容') {
  if (!text) return
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text)
    } else {
      const textarea = document.createElement('textarea')
      textarea.value = text
      textarea.style.position = 'fixed'
      textarea.style.opacity = '0'
      document.body.appendChild(textarea)
      textarea.select()
      document.execCommand('copy')
      document.body.removeChild(textarea)
    }
    toast.success(`${label}已复制`)
  } catch {
    toast.error('复制失败，请手动选择文本复制')
  }
}

function onToggle(event) {
  const next = Boolean(event.target.checked)
  if (toggling.value) return
  if (!next) {
    // 关闭会让所有设备立即失效（凭据保留），先二次确认
    event.target.checked = true
    disableConfirmOpen.value = true
    return
  }
  applyEnabled(true)
}

async function applyEnabled(enabled) {
  toggling.value = true
  try {
    const data = await updateWebDAVEnabled(enabled)
    overview.value = {
      enabled: Boolean(data?.enabled),
      username: data?.username || overview.value.username,
      path: data?.path || overview.value.path || '/webdav',
      devices: Array.isArray(data?.devices) ? data.devices : overview.value.devices,
    }
    toast.success(enabled ? 'WebDAV 服务已开启' : 'WebDAV 服务已关闭，所有设备立即失效')
  } catch (err) {
    toast.error(err?.message || '操作失败')
  } finally {
    toggling.value = false
    disableConfirmOpen.value = false
  }
}

// ---------- 添加设备 ----------
function openAdd() {
  addName.value = ''
  addError.value = ''
  addOpen.value = true
}

function closeAdd() {
  if (creating.value) return
  addOpen.value = false
}

async function submitAdd() {
  const name = addName.value.trim()
  if (!name) {
    addError.value = '请输入设备名称'
    return
  }
  if (Array.from(name).length > 64) {
    addError.value = '设备名称不能超过 64 个字符'
    return
  }
  creating.value = true
  addError.value = ''
  try {
    const result = await createWebDAVDevice({ name })
    addOpen.value = false
    created.value = result
    await load()
  } catch (err) {
    addError.value = err?.message || '创建设备失败'
  } finally {
    creating.value = false
  }
}

function closeCreated() {
  created.value = null
  addName.value = ''
}

// ---------- 重命名 ----------
function openRename(device) {
  renameTarget.value = device
  renameName.value = device.name
  renameError.value = ''
}

function closeRename() {
  if (renaming.value) return
  renameTarget.value = null
}

async function submitRename() {
  const name = renameName.value.trim()
  if (!name) {
    renameError.value = '请输入设备名称'
    return
  }
  if (Array.from(name).length > 64) {
    renameError.value = '设备名称不能超过 64 个字符'
    return
  }
  renaming.value = true
  renameError.value = ''
  try {
    const updated = await renameWebDAVDevice(renameTarget.value.id, name)
    const list = devices.value.map((item) => (item.id === updated.id ? updated : item))
    overview.value = { ...overview.value, devices: list }
    renameTarget.value = null
    toast.success('设备已重命名')
  } catch (err) {
    renameError.value = err?.message || '重命名失败'
  } finally {
    renaming.value = false
  }
}

// ---------- 吊销 ----------
async function confirmRevoke() {
  if (!revokeTarget.value) return
  revoking.value = true
  try {
    const id = revokeTarget.value.id
    await revokeWebDAVDevice(id)
    overview.value = { ...overview.value, devices: devices.value.filter((item) => item.id !== id) }
    if (created.value?.device?.id === id) created.value = null
    revokeTarget.value = null
    toast.success('设备凭据已吊销')
  } catch (err) {
    toast.error(err?.message || '吊销失败')
  } finally {
    revoking.value = false
  }
}

function deviceUsageText(device) {
  if (!device.last_used_at) return '尚未使用'
  return formatRelativeTime(device.last_used_at)
}

function deviceAgentText(device) {
  const ua = device.last_user_agent || ''
  if (!ua) return '—'
  return ua.length > 64 ? `${ua.slice(0, 64)}…` : ua
}

onMounted(load)
</script>

<template>
  <div class="space-y-5">
    <!-- 加载 / 错误 -->
    <div v-if="loading" class="flex items-center gap-3 py-10 text-sm text-base-content/60">
      <span class="loading loading-spinner loading-sm"></span>
      正在加载 WebDAV 配置…
    </div>
    <div v-else-if="loadError" role="alert" class="alert alert-error alert-soft">
      <Icon name="exclamation" class="h-5 w-5 shrink-0" />
      <span class="text-sm">{{ loadError }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="load">
        <Icon name="refresh" class="h-4 w-4" />
        重试
      </button>
    </div>

    <template v-else>
      <!-- 服务开关与连接信息 -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4">
          <div class="flex flex-wrap items-start justify-between gap-4">
            <div class="flex items-start gap-3">
              <span class="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl bg-primary/10 text-primary">
                <Icon name="link" class="h-5 w-5" />
              </span>
              <div>
                <h2 class="card-title text-base">
                  WebDAV 服务
                  <span
                    class="badge badge-sm"
                    :class="overview.enabled ? 'badge-success' : 'badge-ghost'"
                  >
                    {{ overview.enabled ? '已开启' : '已关闭' }}
                  </span>
                </h2>
                <p class="mt-1 text-sm text-base-content/60">
                  在任何支持 WebDAV 的客户端中挂载 PanLite 文件，像本地磁盘一样浏览、上传和编辑。
                </p>
              </div>
            </div>
            <label class="flex cursor-pointer items-center gap-2">
              <span class="text-sm text-base-content/70">{{ overview.enabled ? '开启中' : '关闭中' }}</span>
              <input
                type="checkbox"
                class="toggle toggle-primary"
                :checked="overview.enabled"
                :disabled="toggling"
                aria-label="开启或关闭 WebDAV 服务"
                @change="onToggle"
              />
            </label>
          </div>

          <div v-if="overview.enabled" class="grid gap-3 rounded-xl bg-base-200/50 p-3 sm:grid-cols-2">
            <div class="min-w-0">
              <p class="text-xs text-base-content/50">服务器地址</p>
              <div class="mt-1 flex items-center gap-1.5">
                <code class="min-w-0 flex-1 truncate rounded bg-base-100 px-2 py-1 text-xs">{{ serverUrl }}</code>
                <button
                  type="button"
                  class="btn btn-ghost btn-xs"
                  title="复制服务器地址"
                  @click="copyText(serverUrl, '服务器地址')"
                >
                  <Icon name="copy" class="h-3.5 w-3.5" />
                  复制
                </button>
              </div>
            </div>
            <div class="min-w-0">
              <p class="text-xs text-base-content/50">用户名</p>
              <div class="mt-1 flex items-center gap-1.5">
                <code class="min-w-0 flex-1 truncate rounded bg-base-100 px-2 py-1 text-xs">{{ overview.username }}</code>
                <button
                  type="button"
                  class="btn btn-ghost btn-xs"
                  title="复制用户名"
                  @click="copyText(overview.username, '用户名')"
                >
                  <Icon name="copy" class="h-3.5 w-3.5" />
                  复制
                </button>
              </div>
            </div>
          </div>

          <div role="note" class="alert alert-info alert-soft py-2 text-xs leading-relaxed">
            <Icon name="info" class="h-4 w-4 shrink-0" />
            <div>
              <p>密码请使用下方为每台设备单独生成的专用密码（不是账号登录密码）；建议通过 HTTPS 访问。</p>
              <p class="mt-0.5">隐私空间不会通过 WebDAV 暴露；关闭服务后所有设备立即失效，但已生成凭据会保留，重新开启即可恢复使用。</p>
            </div>
          </div>
        </div>
      </div>

      <!-- 设备列表 -->
      <div class="card border border-base-300 bg-base-100 shadow-sm">
        <div class="card-body gap-4">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div>
              <h2 class="card-title text-base">
                设备凭据
                <span class="badge badge-ghost badge-sm">{{ devices.length }}</span>
              </h2>
              <p class="mt-1 text-sm text-base-content/60">
                为每台电脑、手机或客户端单独创建凭据，丢失或不再使用时只需吊销对应设备。
              </p>
            </div>
            <button
              type="button"
              class="btn btn-primary btn-sm"
              :disabled="!overview.enabled"
              :title="overview.enabled ? '' : '请先开启 WebDAV 服务'"
              @click="openAdd"
            >
              <Icon name="plus" class="h-4 w-4" />
              添加设备
            </button>
          </div>

          <div
            v-if="!overview.enabled && devices.length"
            role="note"
            class="alert alert-warning alert-soft py-2 text-xs"
          >
            <Icon name="exclamation" class="h-4 w-4 shrink-0" />
            <span>WebDAV 当前已关闭，下列已有凭据暂时无法连接；重新开启后恢复可用。</span>
          </div>

          <div
            v-if="devices.length === 0"
            class="flex flex-col items-center gap-2 rounded-xl border border-dashed border-base-300 px-4 py-10 text-center"
          >
            <Icon name="key" class="h-8 w-8 text-base-content/30" />
            <p class="text-sm font-medium">还没有 WebDAV 设备</p>
            <p class="text-xs text-base-content/55">
              {{ overview.enabled ? '点击“添加设备”并保存生成的专用密码。' : '开启 WebDAV 服务后即可为设备生成专用密码。' }}
            </p>
          </div>

          <ul v-else class="space-y-2.5">
            <li
              v-for="device in devices"
              :key="device.id"
              class="rounded-xl border border-base-300 bg-base-100 p-3 transition-colors hover:bg-base-200/30"
            >
              <div class="flex flex-wrap items-start justify-between gap-3">
                <div class="min-w-0 flex-1">
                  <div class="flex items-center gap-2">
                    <Icon name="key" class="h-4 w-4 shrink-0 text-primary" />
                    <span class="truncate font-medium">{{ device.name }}</span>
                  </div>
                  <div class="mt-2 grid gap-1 text-xs text-base-content/60 sm:grid-cols-2">
                    <p class="flex min-w-0 items-center gap-1.5">
                      <Icon name="clock" class="h-3.5 w-3.5 shrink-0" />
                      <span class="truncate">
                        最近使用：{{ deviceUsageText(device) }}
                        <template v-if="device.last_used_at">
                          （{{ formatDateTime(device.last_used_at) }}）
                        </template>
                      </span>
                    </p>
                    <p class="flex min-w-0 items-center gap-1.5">
                      <Icon name="server" class="h-3.5 w-3.5 shrink-0" />
                      <span class="truncate">
                        来源：
                        <template v-if="device.last_ip">
                          {{ device.last_ip }}
                          <template v-if="device.last_ip_location"> · {{ device.last_ip_location }}</template>
                        </template>
                        <template v-else>—</template>
                      </span>
                    </p>
                    <p class="flex min-w-0 items-center gap-1.5 sm:col-span-2" :title="device.last_user_agent || ''">
                      <Icon name="info" class="h-3.5 w-3.5 shrink-0" />
                      <span class="truncate">客户端：{{ deviceAgentText(device) }}</span>
                    </p>
                    <p class="flex min-w-0 items-center gap-1.5 sm:col-span-2">
                      <Icon name="clock" class="h-3.5 w-3.5 shrink-0" />
                      <span class="truncate">创建时间：{{ formatDateTime(device.created_at) }}</span>
                    </p>
                  </div>
                </div>
                <div class="flex shrink-0 items-center gap-1">
                  <button
                    type="button"
                    class="btn btn-ghost btn-xs"
                    title="重命名设备"
                    @click="openRename(device)"
                  >
                    <Icon name="edit" class="h-3.5 w-3.5" />
                    重命名
                  </button>
                  <button
                    type="button"
                    class="btn btn-ghost btn-xs text-error"
                    title="吊销设备凭据"
                    @click="revokeTarget = device"
                  >
                    <Icon name="trash" class="h-3.5 w-3.5" />
                    吊销
                  </button>
                </div>
              </div>
            </li>
          </ul>
        </div>
      </div>
    </template>

    <!-- 关闭服务确认 -->
    <ConfirmDialog
      :open="disableConfirmOpen"
      title="关闭 WebDAV 服务"
      message="关闭后所有设备将立即无法连接（已生成的设备凭据会保留，重新开启即可恢复）。确定要关闭吗？"
      confirm-text="关闭服务"
      danger
      :loading="toggling"
      @confirm="applyEnabled(false)"
      @cancel="disableConfirmOpen = false"
    />

    <!-- 添加设备弹窗 -->
    <div v-if="addOpen" class="modal modal-open" role="dialog" aria-modal="true" aria-label="添加 WebDAV 设备">
      <div class="modal-box max-w-md">
        <h3 class="text-lg font-semibold">添加 WebDAV 设备</h3>
        <p class="mt-1 text-sm text-base-content/60">
          为这台设备起一个容易辨认的名称（如“书房台式机”“我的手机”）。创建后会生成一条只显示一次的专用密码。
        </p>
        <form class="mt-4 space-y-3" @submit.prevent="submitAdd">
          <div v-if="addError" role="alert" class="alert alert-error alert-soft py-2 text-sm">
            <span>{{ addError }}</span>
          </div>
          <label class="form-control w-full">
            <span class="label-text mb-1 text-sm">设备名称</span>
            <input
              v-model="addName"
              type="text"
              class="input input-bordered input-sm w-full"
              maxlength="64"
              placeholder="例如：书房台式机"
              autofocus
            />
          </label>
          <div class="modal-action">
            <button type="button" class="btn btn-ghost btn-sm" :disabled="creating" @click="closeAdd">
              取消
            </button>
            <button type="submit" class="btn btn-primary btn-sm" :disabled="creating">
              <span v-if="creating" class="loading loading-spinner loading-xs"></span>
              生成凭据
            </button>
          </div>
        </form>
      </div>
      <div class="modal-backdrop" @click="closeAdd"></div>
    </div>

    <!-- 一次性凭据展示弹窗 -->
    <div
      v-if="created"
      class="modal modal-open"
      role="dialog"
      aria-modal="true"
      aria-label="WebDAV 设备凭据"
    >
      <div class="modal-box max-w-lg">
        <h3 class="flex items-center gap-2 text-lg font-semibold">
          <Icon name="check-circle" class="h-5 w-5 text-success" />
          设备“{{ created.device?.name }}”已创建
        </h3>
        <div role="alert" class="alert alert-warning alert-soft mt-3 py-2 text-xs leading-relaxed">
          <Icon name="exclamation" class="h-4 w-4 shrink-0" />
          <span>下面的专用密码<strong>仅显示这一次</strong>，关闭弹窗后无法再次查看；请立即复制并保存到密码管理器，或直接填入 WebDAV 客户端。</span>
        </div>
        <div class="mt-4 space-y-3">
          <div>
            <p class="text-xs text-base-content/50">服务器地址</p>
            <div class="mt-1 flex items-center gap-1.5">
              <code class="min-w-0 flex-1 break-all rounded bg-base-200 px-2 py-1.5 text-xs">{{ serverUrl }}</code>
              <button
                type="button"
                class="btn btn-ghost btn-xs shrink-0"
                @click="copyText(serverUrl, '服务器地址')"
              >
                <Icon name="copy" class="h-3.5 w-3.5" />
                复制
              </button>
            </div>
          </div>
          <div>
            <p class="text-xs text-base-content/50">用户名</p>
            <div class="mt-1 flex items-center gap-1.5">
              <code class="min-w-0 flex-1 break-all rounded bg-base-200 px-2 py-1.5 text-xs">{{ created.username }}</code>
              <button
                type="button"
                class="btn btn-ghost btn-xs shrink-0"
                @click="copyText(created.username, '用户名')"
              >
                <Icon name="copy" class="h-3.5 w-3.5" />
                复制
              </button>
            </div>
          </div>
          <div>
            <p class="text-xs text-base-content/50">设备专用密码</p>
            <div class="mt-1 flex items-center gap-1.5">
              <code class="min-w-0 flex-1 break-all rounded bg-base-200 px-2 py-1.5 font-mono text-xs">{{ created.password }}</code>
              <button
                type="button"
                class="btn btn-primary btn-xs shrink-0"
                @click="copyText(created.password, '设备密码')"
              >
                <Icon name="copy" class="h-3.5 w-3.5" />
                复制
              </button>
            </div>
          </div>
        </div>
        <div class="modal-action">
          <button type="button" class="btn btn-primary btn-sm" @click="closeCreated">
            我已保存，关闭
          </button>
        </div>
      </div>
      <div class="modal-backdrop" @click="closeCreated"></div>
    </div>

    <!-- 重命名弹窗 -->
    <div
      v-if="renameTarget"
      class="modal modal-open"
      role="dialog"
      aria-modal="true"
      aria-label="重命名 WebDAV 设备"
    >
      <div class="modal-box max-w-md">
        <h3 class="text-lg font-semibold">重命名设备</h3>
        <form class="mt-4 space-y-3" @submit.prevent="submitRename">
          <div v-if="renameError" role="alert" class="alert alert-error alert-soft py-2 text-sm">
            <span>{{ renameError }}</span>
          </div>
          <label class="form-control w-full">
            <span class="label-text mb-1 text-sm">设备名称</span>
            <input
              v-model="renameName"
              type="text"
              class="input input-bordered input-sm w-full"
              maxlength="64"
              autofocus
            />
          </label>
          <div class="modal-action">
            <button type="button" class="btn btn-ghost btn-sm" :disabled="renaming" @click="closeRename">
              取消
            </button>
            <button type="submit" class="btn btn-primary btn-sm" :disabled="renaming">
              <span v-if="renaming" class="loading loading-spinner loading-xs"></span>
              保存
            </button>
          </div>
        </form>
      </div>
      <div class="modal-backdrop" @click="closeRename"></div>
    </div>

    <!-- 吊销确认 -->
    <ConfirmDialog
      :open="Boolean(revokeTarget)"
      title="吊销设备凭据"
      :message="`吊销后设备“${revokeTarget?.name || ''}”将立即无法连接 WebDAV，此操作不可恢复。`"
      confirm-text="吊销凭据"
      danger
      :loading="revoking"
      @confirm="confirmRevoke"
      @cancel="!revoking && (revokeTarget = null)"
    />
  </div>
</template>