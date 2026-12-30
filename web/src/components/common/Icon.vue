<script setup>
import { computed } from 'vue'
import {
  Archive,
  ArrowDown,
  ArrowUp,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  CircleAlert,
  CircleCheck,
  Clock,
  Code,
  Copy,
  Database,
  Download,
  Ellipsis,
  ExternalLink,
  Eye,
  EyeOff,
  File,
  FileCode2,
  FileText,
  Film,
  FlipHorizontal2,
  Folder,
  FolderPlus,
  House,
  Image,
  Images,
  Info,
  KeyRound,
  LayoutGrid,
  Link,
  List,
  Lock,
  LockOpen,
  LogOut,
  Mail,
  Menu,
  Moon,
  Move,
  Music,
  NotebookPen,
  Paperclip,
  Pause,
  Pencil,
  Pin,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  RotateCw,
  Save,
  Scan,
  Search,
  Server,
  Settings,
  Share2,
  ShieldCheck,
  Square,
  Star,
  Sun,
  Table2,
  Tag,
  Trash2,
  Upload,
  Undo2,
  User,
  UserPlus,
  Users,
  X,
  ZoomIn,
  ZoomOut,
} from '@lucide/vue'

/**
 * 全站统一图标组件：基于主流图标库 Lucide（@lucide/vue），按需引入、可按名称动态调用。
 * 名称保持语义化的短名（与历史调用点兼容），底层图形全部来自 Lucide，保证风格一致。
 */
const props = defineProps({
  name: { type: String, required: true },
  size: { type: [Number, String], default: 20 },
  strokeWidth: { type: [Number, String], default: 1.8 },
})

const ICONS = {
  folder: Folder,
  clock: Clock,
  star: Star,
  tag: Tag,
  share: Share2,
  note: NotebookPen,
  lock: Lock,
  unlock: LockOpen,
  trash: Trash2,
  settings: Settings,
  sun: Sun,
  moon: Moon,
  menu: Menu,
  search: Search,
  refresh: RefreshCw,
  'check-circle': CircleCheck,
  exclamation: CircleAlert,
  info: Info,
  server: Server,
  database: Database,
  check: Check,
  user: User,
  users: Users,
  shield: ShieldCheck,
  key: KeyRound,
  mail: Mail,
  logout: LogOut,
  upload: Upload,
  edit: Pencil,
  save: Save,
  'x-mark': X,
  plus: Plus,
  copy: Copy,
  eye: Eye,
  'eye-off': EyeOff,
  'user-plus': UserPlus,
  'chevron-down': ChevronDown,
  'chevron-up': ChevronUp,
  home: House,
  gallery: Images,
  document: FileText,
  file: File,
  pdf: FileText,
  markdown: FileCode2,
  photo: Image,
  film: Film,
  music: Music,
  code: Code,
  archive: Archive,
  table: Table2,
  grid: LayoutGrid,
  list: List,
  more: Ellipsis,
  download: Download,
  move: Move,
  restore: RotateCcw,
  'folder-plus': FolderPlus,
  'zoom-in': ZoomIn,
  'zoom-out': ZoomOut,
  rotate: RotateCw,
  'rotate-left': RotateCcw,
  'rotate-right': RotateCw,
  'flip-horizontal': FlipHorizontal2,
  'fit-screen': Scan,
  reset: Undo2,
  'chevron-left': ChevronLeft,
  'chevron-right': ChevronRight,
  pause: Pause,
  play: Play,
  stop: Square,
  external: ExternalLink,
  'arrow-up': ArrowUp,
  'arrow-down': ArrowDown,
  pin: Pin,
  link: Link,
  paperclip: Paperclip,
}

const iconComponent = computed(() => ICONS[props.name] ?? null)
</script>

<template>
  <component
    :is="iconComponent"
    v-if="iconComponent"
    :size="size"
    :stroke-width="strokeWidth"
    aria-hidden="true"
    class="shrink-0"
  />
  <svg
    v-else
    xmlns="http://www.w3.org/2000/svg"
    :width="size"
    :height="size"
    viewBox="0 0 24 24"
    fill="none"
    aria-hidden="true"
    class="shrink-0"
  ></svg>
</template>
