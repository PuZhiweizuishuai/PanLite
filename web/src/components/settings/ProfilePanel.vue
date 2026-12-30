<script setup>
import { onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useUserStore } from '@/stores/user'
import Icon from '@/components/common/Icon.vue'
import UserAvatar from '@/components/common/UserAvatar.vue'
import AvatarCropper from '@/components/common/AvatarCropper.vue'

/**
 * 个人资料 Tab：头像裁剪上传、昵称 / 邮箱 / 简介、角色展示。
 */
const user = useUserStore()

const form = reactive({ nickname: '', email: '', bio: '' })
const saving = ref(false)
const error = ref('')
const success = ref('')

const avatarInput = ref(null)
const cropperOpen = ref(false)
const cropSrc = ref('')
const avatarError = ref('')
const avatarSuccess = ref('')
const uploadingAvatar = ref(false)

watch(
  () => user.user,
  (profile) => {
    if (!profile) return
    form.nickname = profile.nickname || ''
    form.email = profile.email || ''
    form.bio = profile.bio || ''
  },
  { immediate: true, deep: true },
)

function chooseAvatar() {
  avatarInput.value?.click()
}

function onAvatarSelected(event) {
  avatarError.value = ''
  avatarSuccess.value = ''
  const file = event.target.files?.[0]
  event.target.value = ''
  if (!file) return
  if (!file.type.startsWith('image/')) {
    avatarError.value = '请选择图片文件（PNG / JPEG / WebP / GIF）'
    return
  }
  if (file.size > 10 * 1024 * 1024) {
    avatarError.value = '图片不能超过 10MB'
    return
  }
  closeCropper()
  cropSrc.value = URL.createObjectURL(file)
  cropperOpen.value = true
}

function closeCropper() {
  cropperOpen.value = false
  if (cropSrc.value) {
    URL.revokeObjectURL(cropSrc.value)
    cropSrc.value = ''
  }
}

async function onCropConfirm(file) {
  uploadingAvatar.value = true
  avatarError.value = ''
  avatarSuccess.value = ''
  try {
    await user.uploadAvatar(file)
    avatarSuccess.value = '头像已更新'
    closeCropper()
  } catch (err) {
    avatarError.value = err?.message || '头像上传失败，请稍后重试'
  } finally {
    uploadingAvatar.value = false
  }
}

function onCropCancel() {
  if (uploadingAvatar.value) return
  closeCropper()
}

async function saveProfile() {
  error.value = ''
  success.value = ''
  if (!form.nickname.trim()) {
    error.value = '昵称不能为空'
    return
  }
  if (form.bio.length > 500) {
    error.value = '简介不能超过 500 个字符'
    return
  }
  saving.value = true
  try {
    await user.updateProfile({
      nickname: form.nickname.trim(),
      email: form.email.trim(),
      bio: form.bio.trim(),
    })
    success.value = '资料已保存'
  } catch (err) {
    error.value = err?.message || '保存失败，请稍后重试'
  } finally {
    saving.value = false
  }
}

onBeforeUnmount(closeCropper)
</script>

<template>
  <div class="grid grid-cols-1 gap-5 lg:grid-cols-3">
    <div class="card border border-base-300 bg-base-100 shadow-sm lg:col-span-1">
      <div class="card-body items-center gap-4 text-center">
        <div class="relative">
          <UserAvatar :user="user.user" :size="96" />
          <span
            v-if="uploadingAvatar"
            class="absolute inset-0 flex items-center justify-center rounded-full bg-base-100/60"
          >
            <span class="loading loading-spinner loading-sm"></span>
          </span>
        </div>
        <div>
          <div class="text-lg font-semibold">{{ user.displayName }}</div>
          <div class="text-xs text-base-content/60">@{{ user.user?.username }}</div>
        </div>

        <div class="flex flex-wrap justify-center gap-1">
          <span v-for="role in user.roles" :key="role.id" class="badge badge-outline badge-sm">
            {{ role.display_name }}
          </span>
        </div>

        <input
          ref="avatarInput"
          type="file"
          accept="image/png,image/jpeg,image/webp,image/gif"
          class="hidden"
          @change="onAvatarSelected"
        />
        <button
          class="btn btn-outline btn-sm"
          type="button"
          :disabled="uploadingAvatar"
          @click="chooseAvatar"
        >
          <Icon name="upload" :size="16" />
          更换头像
        </button>
        <p class="text-xs text-base-content/50">支持 PNG / JPEG / WebP / GIF，裁剪后不超过 2MB。</p>

        <div
          v-if="avatarError"
          role="alert"
          class="alert alert-error alert-soft w-full py-2 text-xs"
        >
          <Icon name="exclamation" :size="16" />
          <span>{{ avatarError }}</span>
        </div>
        <div
          v-if="avatarSuccess"
          role="status"
          class="alert alert-success alert-soft w-full py-2 text-xs"
        >
          <Icon name="check-circle" :size="16" />
          <span>{{ avatarSuccess }}</span>
        </div>
      </div>
    </div>

    <div class="card border border-base-300 bg-base-100 shadow-sm lg:col-span-2">
      <div class="card-body gap-4">
        <h2 class="card-title text-base">基本资料</h2>

        <div v-if="error" role="alert" class="alert alert-error alert-soft py-2 text-sm">
          <Icon name="exclamation" :size="16" />
          <span>{{ error }}</span>
        </div>
        <div v-if="success" role="status" class="alert alert-success alert-soft py-2 text-sm">
          <Icon name="check-circle" :size="16" />
          <span>{{ success }}</span>
        </div>

        <form class="flex flex-col gap-3" @submit.prevent="saveProfile">
          <div class="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label class="fieldset">
              <span class="fieldset-legend text-xs">用户名</span>
              <input
                :value="user.user?.username"
                type="text"
                class="input input-bordered w-full"
                disabled
              />
            </label>
            <label class="fieldset">
              <span class="fieldset-legend text-xs">昵称</span>
              <input
                v-model="form.nickname"
                type="text"
                class="input input-bordered w-full"
                maxlength="64"
                placeholder="显示名称"
                :disabled="saving"
              />
            </label>
          </div>

          <label class="fieldset">
            <span class="fieldset-legend text-xs">邮箱</span>
            <input
              v-model="form.email"
              type="email"
              class="input input-bordered w-full"
              placeholder="name@example.com（用于登录，可留空）"
              :disabled="saving"
            />
          </label>

          <label class="fieldset">
            <span class="fieldset-legend text-xs">个人简介</span>
            <textarea
              v-model="form.bio"
              class="textarea textarea-bordered w-full"
              rows="4"
              maxlength="500"
              placeholder="介绍一下自己…"
              :disabled="saving"
            ></textarea>
            <span class="mt-1 text-right text-xs text-base-content/50">
              {{ form.bio.length }} / 500
            </span>
          </label>

          <div class="flex justify-end">
            <button class="btn btn-primary" type="submit" :disabled="saving">
              <span v-if="saving" class="loading loading-spinner loading-xs"></span>
              <Icon v-else name="check" :size="16" />
              保存资料
            </button>
          </div>
        </form>
      </div>
    </div>

    <AvatarCropper
      :open="cropperOpen"
      :src="cropSrc"
      @cancel="onCropCancel"
      @confirm="onCropConfirm"
    />
  </div>
</template>
