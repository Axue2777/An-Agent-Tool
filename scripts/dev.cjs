const { spawn, execFileSync } = require('node:child_process')
const { existsSync } = require('node:fs')
const { createServer } = require('node:net')
const { join, resolve } = require('node:path')

const root = resolve(__dirname, '..')
const built = process.argv.includes('--built')
const desktop = process.argv.includes('--desktop')
const children = []
let stopping = false

async function availablePort(preferred) {
  for (let port = preferred; port < preferred + 100; port++) {
    const free = await new Promise(resolveFree => {
      const server = createServer()
      server.once('error', () => resolveFree(false))
      server.listen(port, '127.0.0.1', () => server.close(() => resolveFree(true)))
    })
    if (free) return port
  }
  throw new Error(`端口 ${preferred} 附近没有空闲端口`)
}
function start(command, args, cwd, env = process.env) {
  const child = spawn(command, args, { cwd, env, stdio: 'inherit', windowsHide: true })
  children.push(child)
  return child
}
function stop() {
  if (stopping) return
  stopping = true
  for (const child of children.reverse()) {
    if (!child.pid || child.exitCode !== null) continue
    if (process.platform === 'win32') {
      try { execFileSync('taskkill.exe', ['/PID', String(child.pid), '/T', '/F'],
        { windowsHide: true, stdio: 'ignore' }) } catch { /* 已退出 */ }
    } else child.kill()
  }
}
async function waitFor(url) {
  const deadline = Date.now() + 45000
  while (Date.now() < deadline && !stopping) {
    if (children.some(child => child.exitCode !== null)) throw new Error('服务提前退出，请查看上方日志')
    try {
      const response = await fetch(url, { signal: AbortSignal.timeout(1000) })
      const data = await response.json()
      if (response.ok && data.service === 'agent-workspace') return
    } catch { /* 等待服务就绪 */ }
    await new Promise(done => setTimeout(done, 300))
  }
  throw new Error(`服务启动超时：${url}`)
}
async function main() {
  if (built && !existsSync(join(root, 'fronted', 'dist', 'index.html'))) {
    throw new Error('请先运行 npm run build:frontend')
  }
  const backendPort = await availablePort(8000)
  const frontendPort = built ? backendPort : await availablePort(5173)
  const backendURL = `http://127.0.0.1:${backendPort}`
  const frontendURL = `http://127.0.0.1:${frontendPort}`
  const env = { ...process.env, AGENT_API_TARGET: backendURL }
  if (!built) env.AGENT_SETTINGS_ORIGIN = frontendURL
  const backendArgs = ['run', '.', '--port', String(backendPort), '--data-dir', root]
  if (built) backendArgs.push('--static-dir', join(root, 'fronted', 'dist'))
  start('go', backendArgs, join(root, 'backend-go'), env)
  if (!built) {
    const vite = join(root, 'fronted', 'node_modules', 'vite', 'bin', 'vite.js')
    if (!existsSync(vite)) throw new Error('请先安装前端依赖')
    start(process.execPath, [vite, '--host', '127.0.0.1', '--port',
      String(frontendPort), '--strictPort'], join(root, 'fronted'), env)
  }
  await waitFor(backendURL + '/health')
  if (!built) await waitFor(frontendURL + '/health')
  if (desktop) {
    const electron = join(root, 'node_modules', 'electron', 'dist', 'electron.exe')
    if (!existsSync(electron)) throw new Error('请先安装 Electron')
    start(electron, [root], root,
      { ...env, AGENT_FRONTEND_URL: frontendURL, ELECTRON_RUN_AS_NODE: '' })
  }
  console.log(`启动就绪：${frontendURL}；按 Ctrl+C 停止`)
  await new Promise(resolveDone => {
    for (const child of children) child.once('exit', resolveDone)
  })
}
process.on('SIGINT', () => { stop(); process.exitCode = 0 })
process.on('SIGTERM', () => { stop(); process.exitCode = 0 })
main().catch(error => { console.error('启动失败：' + error.message); process.exitCode = 1 })
  .finally(stop)
