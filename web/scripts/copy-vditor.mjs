import { cpSync, existsSync, rmSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

// Vditor 资源自托管（docs/02 ADR A10）。
// Vditor 运行时按 `${cdn}/dist/...` 拼接资源路径，因此将 node_modules/vditor/dist
// 复制到 public/vditor/dist；配合 `cdn: '/vditor'` 即可全部走同域静态资源。
const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const src = resolve(root, 'node_modules/vditor/dist')
const dest = resolve(root, 'public/vditor/dist')

if (!existsSync(src)) {
  console.error('[copy-vditor] 未找到 node_modules/vditor/dist，请先执行 pnpm install')
  process.exit(1)
}

rmSync(dest, { recursive: true, force: true })
cpSync(src, dest, { recursive: true })
console.log(`[copy-vditor] 已复制 Vditor 静态资源 → ${dest}`)
