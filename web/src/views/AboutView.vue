<script setup>
import { computed, onMounted, ref } from 'vue'
import { fetchSystemInfo } from '@/api/system'
import { useUserStore } from '@/stores/user'
import { PROJECT_REPO_URL } from '@/utils/project'
import Icon from '@/components/common/Icon.vue'

/**
 * 关于我们页（BlankLayout，公开访问）：
 * 介绍 PanLite 的产品定位、核心能力与技术栈，并提供开源仓库地址与返回入口。
 * 站点名称 / Logo / 版本号来自公开接口 /system/info，获取失败时使用默认值不阻塞展示。
 */
const user = useUserStore()

const info = ref({
  site_name: 'PanLite',
  site_logo: '',
  version: '',
})
const siteName = computed(() => info.value.site_name || 'PanLite')
const backPath = computed(() => (user.isAuthenticated ? '/files' : '/login'))
const backLabel = computed(() => (user.isAuthenticated ? '返回网盘' : '返回登录'))

const highlights = [
  '开源项目',
  'Go + Vue 3',
  '单二进制部署',
  '默认 SQLite 开箱即用',
  '文件原始字节存储',
]

const features = [
  {
    icon: 'folder',
    title: '文件管理与多存储',
    desc: '多级虚拟目录、分片上传与秒传去重、回收站、标签与搜索、批量打包下载；支持本地 / S3 / OpenList 多存储。',
  },
  {
    icon: 'photo',
    title: '在线预览与编辑',
    desc: '图片、音视频、PDF 原生预览，文本 / 代码 / Markdown 使用 Vditor 渲染并支持在线编辑，压缩包可在线预览与解压。',
  },
  {
    icon: 'share',
    title: '分享、便签与聊天',
    desc: '公开链接与站内共享、基于 Vditor 的便签、即时文本聊天（由超级管理员统一开关）。',
  },
  {
    icon: 'shield',
    title: '隐私与安全',
    desc: '隐私空间访问门禁、RBAC 权限控制、TOTP / 邮箱两步验证、WebDAV 设备专用密码、审计日志与登录历史。',
  },
  {
    icon: 'settings',
    title: '管理后台',
    desc: '用户与角色权限、全局与个人存储策略、系统设置热生效、审计日志、任务中心与缩略图异步生成。',
  },
  {
    icon: 'server',
    title: '轻量部署',
    desc: '前端内嵌进单个 Go 二进制，默认 SQLite 开箱即用，可切换 MySQL / PostgreSQL，支持 Docker 与多平台交叉编译。',
  },
]

const stack = [
  'Go',
  'Gin',
  'GORM',
  'SQLite / MySQL / PostgreSQL',
  'Vue 3',
  'Vite',
  'Pinia',
  'Tailwind CSS 4',
  'DaisyUI 5',
  'Vditor',
]

onMounted(async () => {
  try {
    const data = await fetchSystemInfo()
    if (data) info.value = { ...info.value, ...data }
  } catch {
    // 系统信息获取失败不阻塞关于页展示；沿用默认站点名与无版本号状态
  }
})
</script>

<template>
  <div class="w-full max-w-4xl py-4">
    <div class="card overflow-hidden border border-base-300 bg-base-100 shadow-xl">
      <!-- 顶部品牌区 -->
      <div
        class="relative overflow-hidden bg-gradient-to-br from-primary via-primary to-secondary px-6 py-8 text-primary-content sm:px-8"
      >
        <div
          class="pointer-events-none absolute -top-16 -right-12 h-48 w-48 rounded-full bg-white/10 blur-2xl"
        ></div>
        <div
          class="pointer-events-none absolute -bottom-20 -left-10 h-44 w-44 rounded-full bg-black/10 blur-2xl"
        ></div>
        <div class="relative flex flex-wrap items-start justify-between gap-4">
          <div class="flex min-w-0 items-center gap-4">
            <span
              class="inline-flex h-14 w-14 shrink-0 items-center justify-center overflow-hidden rounded-2xl bg-white/15 shadow-inner ring-1 ring-white/25"
            >
              <img
                v-if="info.site_logo"
                :src="info.site_logo"
                alt="站点 Logo"
                class="h-full w-full object-cover"
              />
              <Icon v-else name="folder" :size="30" />
            </span>
            <div class="min-w-0">
              <p
                class="text-[11px] font-medium tracking-[0.22em] text-primary-content/70 uppercase"
              >
                About Us
              </p>
              <h1 class="mt-0.5 text-2xl font-bold tracking-tight sm:text-3xl">关于我们</h1>
              <p class="mt-1 truncate text-sm text-primary-content/85">
                {{ siteName }} · 轻量级可自托管的私有网盘
              </p>
            </div>
          </div>
          <RouterLink
            :to="backPath"
            class="btn btn-sm cursor-pointer gap-1 border-0 bg-white/15 text-primary-content hover:bg-white/25"
          >
            <Icon name="arrow-left" :size="15" />
            {{ backLabel }}
          </RouterLink>
        </div>
      </div>

      <div class="card-body gap-6 p-5 sm:p-8">
        <!-- 产品简介 -->
        <section>
          <p class="text-sm leading-7 text-base-content/75">
            <strong class="font-semibold text-base-content">PanLite</strong>
            是一个轻量级、可自托管的多用户私有网盘。我们希望它在 Cloudreve 的「轻」与 Nextcloud
            的「全」之间取得平衡：单二进制部署、默认 SQLite
            开箱即用，文件不加密、不改内容（保存原始字节），同时保留虚拟目录树与去重 /
            秒传等现代网盘能力。
          </p>
          <div class="mt-4 flex flex-wrap gap-2">
            <span
              v-for="item in highlights"
              :key="item"
              class="badge badge-sm border-0 bg-primary/10 font-normal text-primary"
            >
              {{ item }}
            </span>
          </div>
        </section>

        <!-- 开源仓库入口 -->
        <section
          class="flex flex-col gap-4 rounded-box border border-primary/20 bg-primary/5 p-4 sm:flex-row sm:items-center sm:justify-between"
        >
          <div class="min-w-0">
            <h2 class="flex items-center gap-2 text-base font-semibold">
              <Icon name="code" :size="18" class="text-primary" />
              开源项目
            </h2>
            <p class="mt-1 text-xs leading-5 text-base-content/65">
              项目源码已托管至 GitHub，欢迎 Star、提交 Issue 或参与贡献，一起把 PanLite 做得更好。
            </p>
            <p class="mt-1.5 font-mono text-xs break-all text-primary">
              github.com/PuZhiweizuishuai/PanLite
            </p>
          </div>
          <a
            :href="PROJECT_REPO_URL"
            target="_blank"
            rel="noopener noreferrer"
            class="btn btn-primary btn-sm shrink-0 cursor-pointer gap-1.5"
          >
            <Icon name="code" :size="15" />
            前往 GitHub
            <Icon name="external" :size="14" />
          </a>
        </section>

        <!-- 核心能力 -->
        <section>
          <h2 class="text-base font-semibold">核心能力</h2>
          <div class="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <div
              v-for="item in features"
              :key="item.title"
              class="rounded-box border border-base-200 bg-base-100 p-4 transition-colors hover:border-primary/30 hover:bg-base-200/30"
            >
              <span
                class="inline-flex h-9 w-9 items-center justify-center rounded-lg bg-primary/10 text-primary"
              >
                <Icon :name="item.icon" :size="18" />
              </span>
              <h3 class="mt-2.5 text-sm font-semibold">{{ item.title }}</h3>
              <p class="mt-1 text-xs leading-5 text-base-content/65">{{ item.desc }}</p>
            </div>
          </div>
        </section>

        <!-- 技术栈 -->
        <section>
          <h2 class="text-base font-semibold">技术栈</h2>
          <div class="mt-3 flex flex-wrap gap-2">
            <span
              v-for="item in stack"
              :key="item"
              class="badge badge-outline badge-sm font-normal text-base-content/70"
            >
              {{ item }}
            </span>
          </div>
        </section>

        <!-- 底部信息 -->
        <div
          class="flex flex-wrap items-center justify-between gap-3 border-t border-base-200 pt-4 text-xs text-base-content/55"
        >
          <span>
            {{ siteName }}
            <template v-if="info.version"> · v{{ info.version }}</template>
          </span>
          <div class="flex flex-wrap items-center gap-4">
            <RouterLink
              v-if="!user.isAuthenticated"
              to="/login"
              class="link link-hover inline-flex items-center gap-1"
            >
              登录 / 注册
            </RouterLink>
            <a
              :href="PROJECT_REPO_URL"
              target="_blank"
              rel="noopener noreferrer"
              class="link link-hover inline-flex items-center gap-1"
            >
              开源项目
              <Icon name="external" :size="12" />
            </a>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
