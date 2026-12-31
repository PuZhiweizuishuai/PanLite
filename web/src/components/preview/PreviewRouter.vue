<script setup>
import { computed, ref, watch } from 'vue'
import { getFileContent, getPreviewUrl, updateFileContent } from '@/api/files'
import { getMountContent, getMountPreviewUrl, saveMountContent } from '@/api/storage'
import ImagePreview from '@/components/preview/ImagePreview.vue'
import ArchivePreview from '@/components/preview/ArchivePreview.vue'
import MarkdownView from '@/components/preview/MarkdownView.vue'
import TextFileEditor from '@/components/preview/TextFileEditor.vue'
import Icon from '@/components/common/Icon.vue'
import FileIcon from '@/components/common/FileIcon.vue'

/**
 * 预览路由（docs/05 §6）：
 * - 图片 / 音视频 / PDF：调用 preview-url 获取短时效签名内联地址（浏览器原生渲染）；
 * - 文本 / 代码 / Markdown：调用 content 获取原文后由 Vditor 渲染；
 * - 其余类型：提示不支持在线预览，仅支持下载。
 * - 传入 policyId 时表示挂载空间文件（file.path 为挂载相对路径），走挂载空间接口，
 *   与「我的文件」共用同一套 ImagePreview 等预览组件与交互。
 */
const props = defineProps({
  file: { type: Object, required: true },
  /** 挂载空间所属个人存储 ID；为空表示普通文件（走 /files 接口）。 */
  policyId: { type: [Number, String], default: null },
  compact: { type: Boolean, default: false },
  /** 全屏沉浸式（图片灯箱）：加载 / 错误状态使用深色样式，并透传图片导航事件。 */
  immersive: { type: Boolean, default: false },
  /** 图片查看器是否启用上一张 / 下一张。 */
  nav: { type: Boolean, default: false },
  /** 图片查看器的缩略图列表：[{ id, name, url }]。 */
  gallery: { type: Array, default: () => [] },
  /** 当前图片在列表中的 id。 */
  activeId: { type: [Number, String], default: null },
  /** 图片列表是否展开。 */
  listOpen: { type: Boolean, default: false },
  /** 是否处于文本在线编辑模式（仅文本 / 代码 / Markdown 且原文加载完成后生效）。 */
  editing: { type: Boolean, default: false },
  /** 压缩包预览是否允许展示解压入口（只读 / 挂载空间场景为 false）。 */
  allowExtract: { type: Boolean, default: false },
  /**
   * 外部预览数据源（分享落地页等免登录 / 非 /files 接口场景）：
   * { getPreviewUrl(file): Promise<meta>, getContent(file): Promise<content> }。
   * 传入后替代 /files 与挂载空间接口，meta 结构与 preview-url 返回一致
   * （{ supported, kind, mode: 'url'|'api', url?, name, size }）。
   */
  source: { type: Object, default: null },
})

const emit = defineEmits([
  'download',
  'open-full',
  'prev',
  'next',
  'loaded',
  'toggle-list',
  'select',
  'state',
  'extract',
])

const loading = ref(false)
const error = ref('')
const meta = ref(null)
const contentData = ref(null)
const editorRef = ref(null)
const savingEdit = ref(false)
let requestSeq = 0

/** preview-url 签名有效期 10 分钟，本次预览会话内缓存 8 分钟，来回切换图片无需重复请求。 */
const URL_CACHE_TTL = 8 * 60 * 1000
const metaCache = new Map()

const previewKind = computed(() => meta.value?.kind || 'none')
const supported = computed(() => Boolean(meta.value?.supported))

/** 挂载空间模式：传入 policyId 且文件带 path（无普通文件 id）。 */
const isMount = computed(
  () =>
    props.policyId !== null &&
    props.policyId !== undefined &&
    props.policyId !== '' &&
    Boolean(props.file?.path),
)

/** 当前预览源的缓存键：普通文件按 id，挂载文件按 策略 + 路径。 */
const sourceKey = computed(() =>
  isMount.value ? `mount:${props.policyId}:${props.file?.path || ''}` : props.file?.id || '',
)

/** 当前文件是否支持在线编辑：文本 / 代码 / Markdown 且原文已成功加载（详情侧栏 compact 模式不编辑；外部数据源只读）。 */
const editable = computed(
  () =>
    !props.source &&
    !props.compact &&
    supported.value &&
    meta.value?.mode === 'api' &&
    (previewKind.value === 'markdown' || previewKind.value === 'text') &&
    Boolean(contentData.value),
)

async function load(force = false) {
  if (!props.file || props.file.kind === 'dir') return
  if (isMount.value ? !props.file.path : !props.file.id) return
  const seq = ++requestSeq
  const cacheKey = sourceKey.value

  if (force) metaCache.delete(cacheKey)
  const cached = metaCache.get(cacheKey)
  if (cached && Date.now() - cached.ts < URL_CACHE_TTL) {
    meta.value = cached.meta
    contentData.value = null
    error.value = ''
    loading.value = false
    return
  }

  loading.value = true
  error.value = ''
  meta.value = null
  contentData.value = null
  try {
    const nextMeta = props.source
      ? await props.source.getPreviewUrl(props.file)
      : isMount.value
        ? await getMountPreviewUrl(props.policyId, props.file.path)
        : await getPreviewUrl(props.file.id)
    if (seq !== requestSeq) return
    meta.value = nextMeta
    if (nextMeta.supported && nextMeta.mode === 'api') {
      const content = props.source
        ? await props.source.getContent(props.file)
        : isMount.value
          ? await getMountContent(props.policyId, props.file.path)
          : await getFileContent(props.file.id)
      if (seq !== requestSeq) return
      contentData.value = content
    } else if (nextMeta.supported && nextMeta.url) {
      metaCache.set(cacheKey, { meta: nextMeta, ts: Date.now() })
    }
  } catch (err) {
    if (seq !== requestSeq) return
    error.value = err?.message || '预览加载失败'
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

function retry() {
  load(true)
}

/** 保存在线编辑内容：普通文件走 PUT /files/:id/content，挂载文件走 PUT /storages/:id/content。 */
async function saveEdit() {
  if (savingEdit.value || !editorRef.value || !contentData.value) return null
  const content = editorRef.value.getValue()
  if (content.includes('\u0000')) {
    throw new Error('内容包含无效的空字符（NUL），无法保存')
  }
  savingEdit.value = true
  try {
    if (isMount.value) {
      const res = await saveMountContent(props.policyId, props.file.path, content)
      const size = Number(res?.size ?? 0)
      meta.value = { ...meta.value, size }
      contentData.value = { ...contentData.value, content, size }
      metaCache.delete(sourceKey.value)
      return { ...res, size, mount: true }
    }
    const updated = await updateFileContent(props.file.id, content)
    meta.value = {
      ...meta.value,
      name: updated.name || meta.value.name,
      mime_type: updated.mime_type || meta.value.mime_type,
      size: updated.size,
    }
    contentData.value = {
      ...contentData.value,
      name: updated.name || contentData.value.name,
      mime_type: updated.mime_type || contentData.value.mime_type,
      size: updated.size,
      content,
    }
    metaCache.delete(sourceKey.value)
    return updated
  } finally {
    savingEdit.value = false
  }
}

function isEditDirty() {
  return Boolean(editorRef.value?.isDirty?.())
}

watch([previewKind, editable], ([kind, canEdit]) => emit('state', { kind, editable: canEdit }), {
  immediate: true,
})

defineExpose({ saveEdit, isEditDirty })

watch(
  () => [sourceKey.value, props.file?.kind],
  () => load(),
  { immediate: true },
)
</script>

<template>
  <div class="flex h-full min-h-0 w-full flex-col">
    <div
      v-if="loading"
      class="flex flex-1 flex-col items-center justify-center gap-2 py-10 text-sm"
      :class="immersive ? 'text-white/55' : 'text-base-content/60'"
    >
      <span
        class="loading loading-spinner loading-md"
        :class="immersive ? 'text-white/75' : ''"
      ></span>
      正在加载预览…
    </div>

    <div
      v-else-if="error"
      class="flex flex-1 flex-col items-center justify-center gap-2 rounded-box border border-dashed p-6 text-center"
      :class="immersive ? 'border-white/15' : 'border-base-300'"
    >
      <Icon name="exclamation" :size="30" class="text-error" />
      <p class="text-sm" :class="immersive ? 'text-white/75' : 'text-base-content/70'">
        {{ error }}
      </p>
      <button
        class="btn btn-ghost btn-xs cursor-pointer gap-1"
        :class="immersive ? 'text-white/80 hover:bg-white/10' : ''"
        type="button"
        @click="retry"
      >
        <Icon name="refresh" :size="14" />
        重试
      </button>
    </div>

    <div
      v-else-if="meta && !supported"
      class="flex flex-1 flex-col items-center justify-center gap-3 rounded-box border border-dashed p-6 text-center"
      :class="immersive ? 'border-white/15 text-white' : 'border-base-300'"
    >
      <FileIcon :file="file" :size="40" />
      <div>
        <p class="text-sm font-medium">该文件类型暂不支持在线预览</p>
        <p class="mt-1 text-xs" :class="immersive ? 'text-white/50' : 'text-base-content/50'">
          下载后使用本地应用打开
        </p>
      </div>
      <button
        class="btn btn-primary btn-sm cursor-pointer gap-1"
        type="button"
        @click="emit('download', file)"
      >
        <Icon name="download" :size="15" />
        下载文件
      </button>
    </div>

    <template v-else-if="meta">
      <ArchivePreview
        v-if="previewKind === 'archive' && !isMount && !source"
        :file="file"
        :compact="compact"
        :allow-extract="allowExtract"
        @extract="emit('extract')"
      />

      <ImagePreview
        v-else-if="previewKind === 'image' && meta.url"
        :src="meta.url"
        :name="meta.name || file.name"
        :compact="compact"
        :nav="nav"
        :gallery="gallery"
        :active-id="activeId"
        :list-open="listOpen"
        @open-full="emit('open-full')"
        @prev="emit('prev')"
        @next="emit('next')"
        @loaded="emit('loaded', $event)"
        @retry="retry"
        @toggle-list="emit('toggle-list')"
        @select="emit('select', $event)"
      />

      <div
        v-else-if="previewKind === 'video' && meta.url"
        class="flex min-h-0 flex-1 items-center justify-center rounded-box bg-black p-2"
      >
        <video
          :src="meta.url"
          controls
          preload="metadata"
          class="max-h-full max-w-full rounded"
          :class="compact ? 'max-h-64' : ''"
        ></video>
      </div>

      <div
        v-else-if="previewKind === 'audio' && meta.url"
        class="flex flex-1 flex-col items-center justify-center gap-4 rounded-box bg-base-200 p-6"
      >
        <Icon name="music" :size="42" class="text-secondary" />
        <p class="max-w-full truncate text-sm font-medium">{{ meta.name }}</p>
        <audio :src="meta.url" controls preload="metadata" class="w-full max-w-md"></audio>
      </div>

      <iframe
        v-else-if="previewKind === 'pdf' && meta.url"
        :src="meta.url"
        :title="meta.name"
        class="w-full flex-1 rounded-box border border-base-300 bg-base-100"
        :class="compact ? 'h-64 min-h-48' : 'min-h-[70vh]'"
      ></iframe>

      <div
        v-else-if="(previewKind === 'markdown' || previewKind === 'text') && contentData"
        class="min-h-0 rounded-box border border-base-300 bg-base-100"
        :class="compact ? 'overflow-hidden' : 'flex flex-1 flex-col overflow-hidden'"
      >
        <TextFileEditor
          v-if="editing"
          ref="editorRef"
          class="min-h-0 flex-1"
          :value="contentData.content"
          :format="previewKind"
          :language="contentData.language"
          :file-name="meta.name || file.name"
        />
        <template v-else>
          <div
            v-if="previewKind === 'text' && !compact"
            class="shrink-0 border-b border-base-200 px-3 py-1.5 text-xs text-base-content/50"
          >
            {{ contentData.language }} · {{ meta.name }}
          </div>
          <!-- 只读预览仅保留此唯一滚动容器；MarkdownView 内部 Vditor 不再产生独立滚动条 -->
          <div
            class="min-h-0"
            :class="compact ? 'max-h-64 overflow-hidden p-3' : 'flex-1 overflow-auto p-3'"
          >
            <MarkdownView
              :content="contentData.content"
              :format="previewKind === 'markdown' ? 'markdown' : 'code'"
              :language="contentData.language"
            />
          </div>
          <div
            v-if="compact && previewKind === 'markdown'"
            class="shrink-0 border-t border-base-200 p-2 text-center"
          >
            <button class="btn btn-ghost btn-xs gap-1" type="button" @click="emit('open-full')">
              <Icon name="external" :size="13" />
              全屏阅读
            </button>
          </div>
        </template>
      </div>

      <div
        v-else
        class="flex flex-1 flex-col items-center justify-center gap-3 rounded-box border border-dashed border-base-300 p-6 text-center"
      >
        <FileIcon :file="file" :size="40" />
        <p class="text-sm text-base-content/60">暂无可用预览</p>
        <button
          class="btn btn-primary btn-sm cursor-pointer gap-1"
          type="button"
          @click="emit('download', file)"
        >
          <Icon name="download" :size="15" />
          下载文件
        </button>
      </div>
    </template>
  </div>
</template>
