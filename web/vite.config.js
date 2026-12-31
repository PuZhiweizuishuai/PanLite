import { readFileSync } from 'node:fs'
import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'

// 与 node_modules/vditor 版本保持一致；线上 CDN 模式据此拼接 https://unpkg.com/vditor@<version>
const vditorVersion = JSON.parse(
  readFileSync(new URL('./node_modules/vditor/package.json', import.meta.url), 'utf8'),
).version

export default defineConfig({
  plugins: [vue(), tailwindcss()],
  define: {
    __VDITOR_VERSION__: JSON.stringify(vditorVersion),
  },
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    port: 5173,
    proxy: {
      // 后端 API 与下载路径（docs/08 §2.1）；ws: true 代理聊天 WebSocket 升级（/api/v1/chat/ws）
      '/api': { target: 'http://localhost:8080', changeOrigin: true, ws: true },
      '/dl': { target: 'http://localhost:8080', changeOrigin: true },
      // 运维健康检查（前端状态页也会经 /api/v1/healthz 访问）
      '/healthz': { target: 'http://localhost:8080', changeOrigin: true },
    },
  },
  build: {
    // 构建产物直接落到 Go embed 目录（docs/02 §2.6）
    outDir: '../backend/web/dist',
    emptyOutDir: true,
  },
  test: {
    environment: 'jsdom',
    include: ['src/**/*.test.js'],
  },
})
