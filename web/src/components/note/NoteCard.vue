<script setup>
import { computed } from 'vue'
import Icon from '@/components/common/Icon.vue'
import { formatRelativeTime } from '@/utils/format'

/**
 * 便签列表卡片（docs/05 §5.1）：标题 / 摘要 / 颜色 / 标签 / 置顶 / 更新时间。
 */
const props = defineProps({
  note: { type: Object, required: true },
  active: { type: Boolean, default: false },
  trash: { type: Boolean, default: false },
})

const emit = defineEmits(['select', 'pin', 'delete'])

const title = computed(() => props.note.title || '无标题便签')
const excerpt = computed(() => props.note.excerpt || '（空白便签）')
const tags = computed(() => props.note.tags || [])
const visibleTags = computed(() => tags.value.slice(0, 3))
const extraTags = computed(() => Math.max(0, tags.value.length - visibleTags.value.length))
</script>

<template>
  <article
    class="group relative rounded-box border p-2.5 transition"
    :class="[
      trash ? 'cursor-default' : 'cursor-pointer',
      active
        ? 'border-primary bg-primary/5 ring-1 ring-primary'
        : 'border-base-300 bg-base-100 hover:border-base-content/25',
    ]"
    :style="note.color && !active ? { backgroundColor: `${note.color}80` } : {}"
    :role="trash ? undefined : 'button'"
    :tabindex="trash ? undefined : 0"
    :aria-label="trash ? undefined : `打开便签 ${title}`"
    :aria-current="active ? 'true' : undefined"
    @click="!trash && emit('select', note)"
    @keydown.enter.prevent="!trash && emit('select', note)"
    @keydown.space.prevent="!trash && emit('select', note)"
  >
    <div class="flex items-start gap-1.5">
      <span
        v-if="note.color"
        class="mt-1 inline-block h-2.5 w-2.5 shrink-0 rounded-full border border-black/10"
        :style="{ backgroundColor: note.color }"
      ></span>
      <h3 class="min-w-0 flex-1 truncate text-sm font-semibold" :title="title">{{ title }}</h3>
      <Icon
        v-if="note.pinned && !trash"
        name="pin"
        :size="13"
        class="mt-0.5 shrink-0 text-warning"
      />
      <div class="flex shrink-0 items-center gap-0.5">
        <button
          v-if="!trash"
          type="button"
          class="btn btn-ghost btn-xs btn-square opacity-60 group-hover:opacity-100"
          :title="note.pinned ? '取消置顶' : '置顶'"
          :aria-label="note.pinned ? '取消置顶' : '置顶'"
          @click.stop="emit('pin', note)"
        >
          <Icon name="pin" :size="13" />
        </button>
        <button
          v-if="!trash"
          type="button"
          class="btn btn-ghost btn-error btn-xs btn-square opacity-60 group-hover:opacity-100"
          title="移入回收站"
          aria-label="移入回收站"
          @click.stop="emit('delete', note)"
        >
          <Icon name="trash" :size="13" />
        </button>
      </div>
    </div>

    <p class="mt-1 line-clamp-2 text-xs leading-relaxed text-base-content/55">{{ excerpt }}</p>

    <div class="mt-2 flex flex-wrap items-center gap-x-2 gap-y-1">
      <span
        v-for="t in visibleTags"
        :key="t.id"
        class="badge badge-outline badge-xs gap-1"
        :style="{ borderColor: t.color || undefined, color: t.color || undefined }"
      >
        {{ t.name }}
      </span>
      <span v-if="extraTags" class="text-[11px] text-base-content/45">+{{ extraTags }}</span>
      <span class="ml-auto text-[11px] whitespace-nowrap text-base-content/45">
        {{ formatRelativeTime(trash ? note.deleted_at : note.updated_at) }}
      </span>
    </div>
  </article>
</template>
