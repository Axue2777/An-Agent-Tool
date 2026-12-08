const { spawn, execFileSync } = require('node:child_process')
const { mkdtemp, rm } = require('node:fs/promises')
const { createServer } = require('node:net')
const { join, relative, resolve, sep } = require('node:path')
const { tmpdir } = require('node:os')
const assert = require('node:assert/strict')

async function freePort() {
  const server = createServer()
  await new Promise(resolveReady => server.listen(0, '127.0.0.1', resolveReady))
  const port = server.address().port
  await new Promise(resolveClosed => server.close(resolveClosed))
  return port
}

async function main() {
  const executable = resolve(__dirname, '..', 'release', 'win-unpacked',
    'resources', 'backend', 'agent-backend.exe')
  // 安装版后端使用临时用户数据，绝不迁移或修改真实聊天数据库。
  const temp = await mkdtemp(join(tmpdir(), 'agent-v014-smoke-'))
  const port = await freePort()
  const child = spawn(executable, ['--port', String(port)], {
    env: { ...process.env, LOCALAPPDATA: temp }, windowsHide: true,
    stdio: ['ignore', 'ignore', 'pipe'],
  })
  let stderr = ''
  child.stderr.on('data', chunk => { stderr += chunk.toString().slice(-2000) })
  try {
    const deadline = Date.now() + 45000
    let ready = false
    while (Date.now() < deadline) {
      if (child.exitCode !== null) throw new Error(`后端退出：${stderr}`)
      try {
        const response = await fetch(`http://127.0.0.1:${port}/health`, {
          signal: AbortSignal.timeout(1000),
        })
        const data = await response.json()
        ready = response.ok && data.status === 'ok'
        if (ready) break
      } catch { /* 等待后端启动 */ }
      await new Promise(done => setTimeout(done, 300))
    }
    assert.equal(ready, true, `安装版后端未就绪：${stderr}`)
    const page = await fetch(`http://127.0.0.1:${port}/`)
    assert.match(await page.text(), /Agent 工作台 v0\.1\.5/)
    // 在临时数据库里核对安装版确实包含记忆接口，不连接任何收费模型。
    const base = `http://127.0.0.1:${port}`
    const created = await fetch(`${base}/chat/history`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{}',
    })
    assert.equal(created.status, 201)
    const chat = await created.json()
    const enabled = await fetch(`${base}/chat/history/${chat.id}/memory-settings`, {
      method: 'PATCH', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ isolated_memory_enabled: true, shared_memory_enabled: true }),
    })
    assert.equal(enabled.status, 200)
    const saved = await fetch(`${base}/chat/memories/shared`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ content: '偏好 Vue 项目' }),
    })
    assert.equal(saved.status, 201)
    const memory = await saved.json()
    const preview = await fetch(`${base}/chat/history/${chat.id}/memory-preview`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ query: 'Vue 项目' }),
    })
    assert.equal(preview.status, 200)
    assert.equal((await preview.json()).items[0].id, memory.id)
    console.log('安装版后端健康检查及 v0.1.5 页面通过')
  } finally {
    if (process.platform === 'win32' && child.pid) {
      try { execFileSync('taskkill.exe', ['/PID', String(child.pid), '/T', '/F'],
        { windowsHide: true, stdio: 'ignore' }) }
      catch { child.kill() }
    } else child.kill()
    // 仅删除本测试自己创建的临时目录，先核实最终绝对路径仍在系统临时目录下。
    const checked = relative(resolve(tmpdir()), resolve(temp))
    if (checked.startsWith('agent-v014-smoke-') && !checked.includes(sep)) {
      await rm(temp, { recursive: true, force: true })
    }
  }
}

main().catch(error => { console.error(error); process.exitCode = 1 })
