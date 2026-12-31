<script setup>
import { computed, onMounted, ref } from 'vue'
import Icon from '@/components/common/Icon.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import StorageFormModal from '@/components/storage/StorageFormModal.vue'
import { deleteStorage, listStorages, setDefaultStorage, testStorage } from '@/api/storage'
import { useToastStore } from '@/stores/toast'
import { useUserStore } from '@/stores/user'
import { useStoragesStore } from '@/stores/storages'
import { formatBytes } from '@/utils/format'

/**
 * 个人设置 · 存储配置（docs/05 §8；系统级存储池分配）：
 * - 展示「系统分配空间」汇总（配额 / 已用 / 剩余可用），不暴露管理员配置的具体存储池；
 * - 维护个人 S3 / OpenList 存储：新建、编辑、测试连接、设为默认、删除；
 * - 默认写入位置可选「系统分配」或本人个人存储。
 */
const toast = useToastStore()
const user = useUserStore()
const storagesStore = useStoragesStore()

const items = ref([])
const system = ref(null)
const loading = ref(false)
const error = ref('')
const formState = ref({ open: false, policy: null })
const deleteState = ref({ open: false, policy: null, busy: false })
const testingId = ref(0)
const defaultBusyId = ref(0)

const personalItems = computed(() => items.value.filter((it) => it.personal))

const systemDefault = computed(() => Number(user.profile?.default_policy_id ?? 0) === 0)

const systemPercent = computed(() => {
  const s = system.value
  if (!s || s.unlimited || !s.quota_bytes) return 0
  return Math.min(100, Math.max(0, Math.round((s.used_bytes / s.quota_bytes) * 100)))
})

const driverMeta = {
  local: { label: '本地存储', icon: 'server', badge: 'badge-neutral' },
  s3: { label: 'S3 对象存储', icon: 'database', badge: 'badge-primary' },
  openlist: { label: 'OpenList', icon: 'link', badge: 'badge-secondary' },
  webdav: { label: 'WebDAV', icon: 'link', badge: 'badge-accent' },
}

function driverInfo(driver) {
  return driverMeta[driver] || { label: driver || '-', icon: 'database', badge: 'badge-ghost' }
}

function modeLabel(mode) {
  const map = { proxy: '服务端代理', direct: '直链预签名', redirect: '302 跳转' }
  return map[mode] || mode || '-'
}

function storageSummary(policy) {
  const cfg = policy.config || {}
  if (policy.driver === 'local') return policy.root_path || './data/storage'
  if (policy.driver === 's3') {
    const ep = cfg.endpoint || '-'
    const bucket = cfg.bucket ? `/${cfg.bucket}` : ''
    const prefix = cfg.path_prefix ? ` · 前缀 ${cfg.path_prefix}` : ''
    return `${ep}${bucket}${prefix}`
  }
  if (policy.driver === 'openlist') {
    const base = cfg.base_url || '-'
    const mount = cfg.mount_path ? ` · 挂载 ${cfg.mount_path}` : ''
    return `${base}${mount}`
  }
  if (policy.driver === 'webdav') {
    const base = cfg.base_url || '-'
    const mount = cfg.mount_path || policy.root_path || '/'
    return `${base} · 挂载 ${mount}`
  }
  return '-'
}

function isPersonalDefault(policy) {
  return Boolean(policy.is_default) || Number(user.profile?.default_policy_id ?? 0) === policy.id
}

/** 个人存储（S3 / OpenList / WebDAV）启用后即可作为「挂载空间」在文件管理侧边栏直接浏览远端既有文件。 */
function canBrowse(policy) {
  if (policy.status !== 'active') return false
  if (typeof policy.browsable === 'boolean') return policy.browsable
  return policy.driver === 's3' || policy.driver === 'openlist' || policy.driver === 'webdav'
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const res = await listStorages()
    items.value = res?.items ?? []
    system.value = res?.system ?? null
    // 同步侧边栏「挂载空间」：下次进入文件管理页时重新拉取
    storagesStore.invalidate()
  } catch (err) {
    error.value = err?.message || '加载存储配置失败'
  } finally {
    loading.value = false
  }
}

function openCreate() {
  formState.value = { open: true, policy: null }
}

function openEdit(policy) {
  formState.value = { open: true, policy }
}

async function handleTest(policy) {
  if (testingId.value) return
  testingId.value = policy.id
  try {
    const res = await testStorage(policy.id)
    toast.success(res?.message || '连接成功')
  } catch (err) {
    toast.error(err?.message || '连接测试失败')
  } finally {
    testingId.value = 0
  }
}

async function handleSetDefault(policyId, label) {
  if (defaultBusyId.value) return
  const busyKey = policyId === 0 ? 'system' : policyId
  defaultBusyId.value = busyKey
  try {
    const next = await setDefaultStorage(policyId)
    if (next && typeof next === 'object') user.setProfile(next)
    toast.success(`默认存储已切换为「${label}」`)
    await load()
  } catch (err) {
    toast.error(err?.message || '设置默认存储失败')
  } finally {
    defaultBusyId.value = 0
  }
}

function askDelete(policy) {
  deleteState.value = { open: true, policy, busy: false }
}

async function confirmDelete() {
  const policy = deleteState.value.policy
  if (!policy || deleteState.value.busy) return
  deleteState.value.busy = true
  try {
    await deleteStorage(policy.id)
    toast.success('个人存储已删除')
    deleteState.value.open = false
    await load()
  } catch (err) {
    toast.error(err?.message || '删除失败')
  } finally {
    deleteState.value.busy = false
  }
}

onMounted(load)
</script>

<template>
  <div class="flex flex-col gap-4">
    <div class="flex flex-wrap items-start justify-between gap-2">
      <div>
        <h2 class="flex items-center gap-2 text-lg font-semibold">
          <Icon name="database" :size="18" class="text-primary" />
          存储配置
        </h2>
        <p class="mt-1 text-sm text-base-content/60">
          系统存储由管理员统一配置并按策略自动分配；你也可以挂载自己的 S3、OpenList 或
          WebDAV。个人存储启用后会作为
          「挂载空间」显示在文件管理侧边栏，可直接浏览远端已有文件（与「全部文件」分开，不混在一起）。
        </p>
      </div>
      <div class="flex gap-2">
        <button class="btn btn-ghost btn-sm gap-1" type="button" :disabled="loading" @click="load">
          <Icon name="refresh" :size="15" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
        <button class="btn btn-primary btn-sm gap-1" type="button" @click="openCreate">
          <Icon name="plus" :size="15" />
          新建个人存储
        </button>
      </div>
    </div>

    <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
      <Icon name="exclamation" :size="16" />
      <span>{{ error }}</span>
      <button class="btn btn-ghost btn-xs" type="button" @click="load">重试</button>
    </div>

    <!-- 系统分配空间（不暴露管理员具体存储池） -->
    <section class="flex flex-col gap-2">
      <h3 class="flex items-center gap-2 text-sm font-semibold text-base-content/75">
        <Icon name="server" :size="15" />
        系统分配空间
      </h3>
      <div class="rounded-box border border-base-300 bg-base-100 p-4">
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="min-w-0">
            <div class="flex flex-wrap items-center gap-1.5">
              <Icon name="database" :size="16" class="text-primary" />
              <span class="font-medium">系统存储空间</span>
              <span class="badge badge-xs badge-outline">系统自动分配</span>
              <span v-if="systemDefault" class="badge badge-success badge-xs">当前默认</span>
            </div>
            <p class="mt-1 text-xs text-base-content/55">
              由系统从管理员配置的存储池中自动分配，当前池写满后自动切换到下一个，不展示具体存储池信息。
            </p>
          </div>
          <button
            v-if="!systemDefault"
            class="btn btn-outline btn-xs gap-1"
            type="button"
            :disabled="defaultBusyId === 'system'"
            @click="handleSetDefault(0, '系统分配空间')"
          >
            <span
              v-if="defaultBusyId === 'system'"
              class="loading loading-spinner loading-xs"
            ></span>
            <Icon v-else name="star" :size="12" />
            使用系统分配
          </button>
        </div>

        <div v-if="loading && !system" class="py-3 text-xs text-base-content/60">
          <span class="loading loading-dots loading-xs"></span>
          正在加载可用空间…
        </div>
        <div v-else-if="system" class="mt-3">
          <template v-if="system.unlimited">
            <div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
              <span>剩余可用：<span class="font-semibold text-success">不限</span></span>
              <span class="text-base-content/60">已用 {{ formatBytes(system.used_bytes) }}</span>
            </div>
          </template>
          <template v-else>
            <div class="flex flex-wrap items-baseline justify-between gap-2 text-sm">
              <span>
                剩余可用：
                <span class="font-semibold text-primary">{{
                  formatBytes(system.available_bytes)
                }}</span>
              </span>
              <span class="text-xs text-base-content/55">
                已用 {{ formatBytes(system.used_bytes) }} / 配额
                {{ formatBytes(system.quota_bytes) }}
              </span>
            </div>
            <div class="mt-2 flex items-center gap-2">
              <progress
                class="progress progress-primary w-full"
                :value="systemPercent"
                max="100"
              ></progress>
              <span class="w-10 text-right text-xs">{{ systemPercent }}%</span>
            </div>
          </template>
        </div>
        <div v-else class="mt-3 text-xs text-base-content/55">暂未获取到系统分配空间信息。</div>
      </div>
    </section>

    <!-- 个人存储 = 挂载空间 -->
    <section class="flex flex-col gap-2">
      <h3 class="flex items-center gap-2 text-sm font-semibold text-base-content/75">
        <Icon name="key" :size="15" />
        我的挂载空间（个人存储）
      </h3>
      <p class="-mt-1 text-xs text-base-content/50">
        挂载后可点击「浏览文件」直接查看、预览、下载 OpenList / S3 / WebDAV 中已有的文件，也可以上传文件到
        指定目录，并支持与「全部文件」双向互传（把远端文件保存到本机、把本机文件上传到远端）；这些远端内容不会出现在「全部文件」中。
      </p>
      <div
        v-if="!personalItems.length && !loading"
        class="rounded-box border border-dashed border-base-300 p-6 text-center text-sm text-base-content/55"
      >
        你还没有个人存储。点击右上角「新建个人存储」添加自己的 S3、OpenList 或 WebDAV 挂载。
      </div>
      <div class="grid gap-2 sm:grid-cols-2">
        <div
          v-for="policy in personalItems"
          :key="policy.id"
          class="rounded-box border border-base-300 bg-base-100 p-3"
        >
          <div class="flex items-start justify-between gap-2">
            <div class="min-w-0">
              <div class="flex items-center gap-1.5">
                <Icon :name="driverInfo(policy.driver).icon" :size="15" class="text-primary" />
                <span class="truncate font-medium">{{ policy.name }}</span>
                <span class="badge badge-xs" :class="driverInfo(policy.driver).badge">
                  {{ driverInfo(policy.driver).label }}
                </span>
                <span v-if="policy.status !== 'active'" class="badge badge-error badge-xs"
                  >已停用</span
                >
                <span v-else-if="canBrowse(policy)" class="badge badge-info badge-outline badge-xs">
                  挂载空间 · 可直览
                </span>
              </div>
              <div
                class="mt-1 truncate font-mono text-xs text-base-content/50"
                :title="storageSummary(policy)"
              >
                {{ storageSummary(policy) }}
              </div>
            </div>
            <span v-if="isPersonalDefault(policy)" class="badge badge-success badge-sm shrink-0"
              >当前默认</span
            >
          </div>
          <div class="mt-2 flex flex-wrap items-center justify-between gap-2">
            <span class="text-xs text-base-content/50">
              传输：{{ modeLabel(policy.transfer_mode) }} · PanLite 已写入 {{ policy.file_count }}
              个文件
              <template v-if="policy.has_secret"> · 密钥已保存</template>
            </span>
            <div class="flex flex-wrap gap-1">
              <RouterLink
                v-if="canBrowse(policy)"
                :to="`/mounts/${policy.id}`"
                class="btn btn-primary btn-outline btn-xs gap-1"
              >
                <Icon name="eye" :size="12" />
                浏览文件
              </RouterLink>
              <button
                class="btn btn-ghost btn-xs gap-1"
                type="button"
                :disabled="testingId === policy.id"
                @click="handleTest(policy)"
              >
                <span
                  v-if="testingId === policy.id"
                  class="loading loading-spinner loading-xs"
                ></span>
                <Icon v-else name="link" :size="12" />
                测试
              </button>
              <button
                v-if="!isPersonalDefault(policy) && policy.status === 'active'"
                class="btn btn-ghost btn-xs gap-1"
                type="button"
                :disabled="defaultBusyId === policy.id"
                @click="handleSetDefault(policy.id, policy.name)"
              >
                <Icon name="star" :size="12" />
                设为默认
              </button>
              <button class="btn btn-ghost btn-xs gap-1" type="button" @click="openEdit(policy)">
                <Icon name="edit" :size="12" />
                编辑
              </button>
              <button
                class="btn btn-ghost btn-xs gap-1 text-error"
                type="button"
                @click="askDelete(policy)"
              >
                <Icon name="trash" :size="12" />
                删除
              </button>
            </div>
          </div>
        </div>
      </div>
    </section>

    <div
      role="note"
      class="rounded-box border border-info/30 bg-info/10 p-3 text-xs leading-relaxed text-base-content/70"
    >
      <p class="font-medium text-base-content/80">说明</p>
      <ul class="mt-1 list-inside list-disc space-y-0.5">
        <li>
          默认写入位置为「系统分配空间」时，新上传文件由系统按管理员策略自动分配（默认顺序填充满后切换到下一个池）；
          个人存储不可用或已满时也会自动回退到系统分配。
        </li>
        <li>
          已写入的文件仍保留在原存储策略中；删除被文件引用的个人存储会被拒绝，需要先切换默认存储再删除。
        </li>
        <li>密钥仅用于后端访问对象存储，接口返回时会脱敏；编辑时密钥留空表示保留原值。</li>
        <li>
          已启用的个人 S3 / OpenList
          会以「挂载空间」出现在文件管理侧边栏，可直接浏览、预览、下载和上传远端挂载路径下的文件，
          不会写入「全部文件」，也不占用系统分配空间配额。
        </li>
      </ul>
    </div>

    <StorageFormModal
      :open="formState.open"
      scope="personal"
      :policy="formState.policy"
      @close="formState.open = false"
      @saved="load"
    />

    <ConfirmDialog
      :open="deleteState.open"
      title="删除个人存储"
      :message="`确定删除个人存储「${deleteState.policy?.name || ''}」？若仍有关联文件或正被设为默认存储，将被拒绝。`"
      confirm-text="删除"
      danger
      :loading="deleteState.busy"
      @cancel="deleteState.open = false"
      @confirm="confirmDelete"
    />
  </div>
</template>
