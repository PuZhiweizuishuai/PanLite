#!/usr/bin/env node
/**
 * `web` 目录下 `pnpm dev:all`：并行启动后端（go run ./cmd/panlite）与前端（Vite dev，代理 /api → :8080）。
 * 无额外依赖，Windows / Linux / macOS 通用；Ctrl+C 同时结束两个子进程。
 */
import { spawn, spawnSync } from 'node:child_process'
import { existsSync } from 'node:fs'
import path from 'node:path'
import readline from 'node:readline'
import { fileURLToPath } from 'node:url'

const webDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const root = path.resolve(webDir, '..')
const isWindows = process.platform === 'win32'
const backendDir = path.join(root, 'backend')
const distIndex = path.join(backendDir, 'web', 'dist', 'index.html')

/** Windows 下 pnpm 是 .cmd，经 cmd /c 启动（避免 shell:true + args 的弃用警告）。 */
function pnpmCommand(args) {
  if (isWindows) {
    return [process.env.ComSpec || 'cmd.exe', ['/d', '/s', '/c', `pnpm ${args.join(' ')}`]]
  }
  return ['pnpm', args]
}

// Go embed 在编译时要求 backend/web/dist 存在；缺失时先构建一次前端
if (!existsSync(distIndex)) {
  console.log('[dev] 未检测到 backend/web/dist，先执行一次前端构建（pnpm build）...')
  const [cmd, args] = pnpmCommand(['build'])
  const result = spawnSync(cmd, args, {
    cwd: webDir,
    stdio: 'inherit',
  })
  if (result.status !== 0) {
    process.exit(result.status ?? 1)
  }
}

const children = []
let shuttingDown = false

function killTree(child) {
  if (!child || child.exitCode !== null || child.killed) return
  if (isWindows) {
    spawn('taskkill', ['/pid', String(child.pid), '/T', '/F'], { stdio: 'ignore' })
  } else {
    child.kill('SIGTERM')
  }
}

function shutdown(code) {
  if (shuttingDown) return
  shuttingDown = true
  for (const child of children) killTree(child)
  setTimeout(() => process.exit(code), 500)
}

function start(name, command, args, cwd) {
  const child = spawn(command, args, {
    cwd,
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
    env: { ...process.env, FORCE_COLOR: '1' },
  })
  children.push(child)

  const prefix = `[${name}]`
  for (const stream of [child.stdout, child.stderr]) {
    if (!stream) continue
    readline.createInterface({ input: stream }).on('line', (line) => {
      console.log(`${prefix} ${line}`)
    })
  }

  child.on('error', (error) => {
    console.error(`${prefix} 启动失败：${error.message}`)
    shutdown(1)
  })
  child.on('exit', (code, signal) => {
    if (shuttingDown) return
    console.error(`${prefix} 进程已退出（code=${code ?? 'null'}, signal=${signal ?? 'null'}）`)
    shutdown(code && code !== 0 ? code : 1)
  })
}

console.log('[dev] 启动后端 http://localhost:8080 与前端 http://localhost:5173（Ctrl+C 退出）')
start('backend', 'go', ['run', './cmd/panlite'], backendDir)
const [webCmd, webArgs] = pnpmCommand(['dev'])
start('web', webCmd, webArgs, webDir)

process.on('SIGINT', () => shutdown(0))
process.on('SIGTERM', () => shutdown(0))
