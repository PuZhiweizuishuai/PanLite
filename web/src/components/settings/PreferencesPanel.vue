<script setup>
import { reactive, ref, watch } from 'vue'
import { useUserStore } from '@/stores/user'
import Icon from '@/components/common/Icon.vue'

/**
 * 偏好 Tab：主题 / 语言 / 默认视图（保存在账号偏好中，主题会同步到界面）。
 */
const user = useUserStore()

const form = reactive({
  theme: 'system',
  language: 'zh-CN',
  default_view: 'list',
})
const saving = ref(false)
const error = ref('')
const success = ref('')

watch(
  () => user.user,
  (profile) => {
    if (!profile) return
    form.theme = profile.theme || 'system'
    form.language = profile.language || 'zh-CN'
    form.default_view = profile.default_view || 'list'
  },
  { immediate: true, deep: true },
)

async function savePreferences() {
  error.value = ''
  success.value = ''
  saving.value = true
  try {
    await user.updatePreferences({
      theme: form.theme,
      language: form.language,
      default_view: form.default_view,
    })
    success.value = '偏好已保存'
  } catch (err) {
    error.value = err?.message || '保存失败，请稍后重试'
  } finally {
    saving.value = false
  }
}
</script>

<template>
  <div class="card border border-base-300 bg-base-100 shadow-sm">
    <div class="card-body gap-4">
      <h2 class="card-title text-base">
        <Icon name="settings" :size="18" />
        界面与行为偏好
      </h2>
      <p class="text-sm text-base-content/60">
        以下偏好保存在账号中，登录后同步到当前设备；顶栏的主题切换按钮仍可临时覆盖界面主题。
      </p>

      <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
        <Icon name="exclamation" :size="16" />
        <span>{{ error }}</span>
      </div>
      <div v-if="success" role="status" class="alert alert-success alert-soft py-2 text-sm">
        <Icon name="check-circle" :size="16" />
        <span>{{ success }}</span>
      </div>

      <form class="flex flex-col gap-4" @submit.prevent="savePreferences">
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-3">
          <label class="fieldset">
            <span class="fieldset-legend text-xs">主题</span>
            <select v-model="form.theme" class="select select-bordered w-full" :disabled="saving">
              <option value="system">跟随系统</option>
              <option value="light">浅色（panlite）</option>
              <option value="dark">深色</option>
            </select>
            <span class="mt-1 text-xs text-base-content/50">登录后应用，可被顶栏按钮临时覆盖</span>
          </label>

          <label class="fieldset">
            <span class="fieldset-legend text-xs">语言</span>
            <select
              v-model="form.language"
              class="select select-bordered w-full"
              :disabled="saving"
            >
              <option value="zh-CN">简体中文</option>
              <option value="en">English</option>
            </select>
            <span class="mt-1 text-xs text-base-content/50"
              >多语言文案将在后续版本完善</span
            >
          </label>

          <label class="fieldset">
            <span class="fieldset-legend text-xs">默认文件视图</span>
            <select
              v-model="form.default_view"
              class="select select-bordered w-full"
              :disabled="saving"
            >
              <option value="list">列表视图</option>
              <option value="grid">网格视图</option>
            </select>
          </label>
        </div>

        <div class="flex justify-end">
          <button class="btn btn-primary" type="submit" :disabled="saving">
            <span v-if="saving" class="loading loading-spinner loading-xs"></span>
            <Icon v-else name="check" :size="16" />
            保存偏好
          </button>
        </div>
      </form>
    </div>
  </div>
</template>
