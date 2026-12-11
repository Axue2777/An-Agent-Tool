const test = require('node:test')
const assert = require('node:assert/strict')
const { mkdtemp, mkdir, writeFile, rm, symlink } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { join } = require('node:path')
const { prepareProjectRun, createProjectRunner } = require('../electron/project-runner.cjs')

let root
test.beforeEach(async () => { root = await mkdtemp(join(tmpdir(), 'agent-runner-')) })
test.afterEach(async () => { await rm(root, { recursive: true, force: true }) })

test('Node 项目选择固定命令并展示真实脚本', async () => {
  await mkdir(join(root, 'web'))
  await writeFile(join(root, 'web', 'package.json'), JSON.stringify({
    scripts: { dev: 'vite --host 127.0.0.1', test: 'node --test' },
  }))
  const bins = { node: 'C:/node.exe', npmCli: 'C:/npm-cli.js' }
  const start = await prepareProjectRun(root,
    { path: 'web', runtime: 'node', run_action: 'start' }, bins)
  assert.equal(start.display, 'npm run dev')
  assert.equal(start.script, 'vite --host 127.0.0.1')
  assert.deepEqual(start.argv, [bins.npmCli, 'run', 'dev'])
  const install = await prepareProjectRun(root,
    { path: 'web', runtime: 'node', run_action: 'install' }, bins)
  assert.equal(install.display, 'npm install --ignore-scripts --no-audit --no-fund')
  assert.equal((await prepareProjectRun(root,
    { path: 'web', runtime: 'node', run_action: 'test' }, bins)).display, 'npm run test')
})

test('缺少脚本、越界路径和链接项目拒绝执行', async () => {
  await mkdir(join(root, 'web'))
  await writeFile(join(root, 'web', 'package.json'), '{}')
  const bins = { node: 'C:/node.exe', npmCli: 'C:/npm-cli.js' }
  await assert.rejects(prepareProjectRun(root,
    { path: 'web', runtime: 'node', run_action: 'start' }, bins), /缺少/)
  await assert.rejects(prepareProjectRun(root,
    { path: '../elsewhere', runtime: 'node', run_action: 'start' }, bins), /路径/)
  const outside = await mkdtemp(join(tmpdir(), 'agent-runner-outside-'))
  try {
    await symlink(outside, join(root, 'link'), 'junction')
    await assert.rejects(prepareProjectRun(root,
      { path: 'link', runtime: 'node', run_action: 'start' }, bins), /链接/)
  } finally { await rm(outside, { recursive: true, force: true }) }
})

test('运行前重新确认入口文件未被改动', async () => {
  await mkdir(join(root, 'python'))
  await writeFile(join(root, 'python', 'main.py'), 'print(1)')
  const args = { path: 'python', runtime: 'python', run_action: 'start', entry: 'main.py' }
  const plan = await prepareProjectRun(root, args, { python: process.execPath })
  await writeFile(join(root, 'python', 'main.py'), 'print(2)')
  const runner = createProjectRunner()
  await assert.rejects(runner.execute(root, args, plan), /已变化/)
  runner.stopAll()
})

test('项目状态与停止只操作本软件启动的进程', async () => {
  await mkdir(join(root, 'sample'))
  const runner = createProjectRunner()
  const status = await prepareProjectRun(root,
    { path: 'sample', runtime: 'node', run_action: 'status' })
  assert.deepEqual(await runner.execute(root, { path: 'sample' }, status),
    { action: 'status', running: false })
  const stop = await prepareProjectRun(root,
    { path: 'sample', runtime: 'node', run_action: 'stop' })
  assert.deepEqual(await runner.execute(root, { path: 'sample' }, stop),
    { action: 'stop', running: false })
  runner.stopAll()
})

test('启动本机项目、返回预览地址，并能停止本次进程', async () => {
  await mkdir(join(root, 'demo'))
  const runner = createProjectRunner()
  const plan = { directory: join(root, 'demo'), action: 'start', runtime: 'node',
    executable: process.execPath,
    argv: ['-e', "require('http').createServer((req,res)=>res.end('ready')).listen(0,'127.0.0.1',function(){console.log('http://127.0.0.1:'+this.address().port)})"],
    display: 'test fixture', fingerprint: null }
  try {
    const started = await runner.execute(root, { path: 'demo' }, plan)
    assert.equal(started.running, true)
    assert.match(started.url, /^http:\/\/127\.0\.0\.1:\d+/)
    assert.equal(runner.previewFor(root).url, started.url)
    assert.equal(runner.previewFor(join(root, 'unrelated')), null)
    assert.equal(await (await fetch(started.url)).text(), 'ready')
    const status = await runner.execute(root, { path: 'demo' },
      { directory: plan.directory, action: 'status' })
    assert.equal(status.running, true)
    const stopped = await runner.execute(root, { path: 'demo' },
      { directory: plan.directory, action: 'stop' })
    assert.equal(stopped.running, false)
    assert.equal(runner.previewFor(root), null)
  } finally { runner.stopAll() }
})

test('真实 Node 项目可由固定命令安装并启动', async () => {
  await mkdir(join(root, 'site'))
  await writeFile(join(root, 'site', 'package.json'), JSON.stringify({
    name: 'agent-test-site', version: '1.0.0', private: true,
    scripts: { dev: 'node server.cjs' },
  }))
  await writeFile(join(root, 'site', 'server.cjs'),
    "require('http').createServer((req,res)=>res.end('site')).listen(0,'127.0.0.1',function(){console.log('http://127.0.0.1:'+this.address().port)})")
  const runner = createProjectRunner()
  try {
    const installArgs = { path: 'site', runtime: 'node', run_action: 'install' }
    const install = await runner.execute(root, installArgs,
      await prepareProjectRun(root, installArgs))
    assert.equal(install.exit_code, 0, install.output)
    const startArgs = { path: 'site', runtime: 'node', run_action: 'start' }
    const started = await runner.execute(root, startArgs,
      await prepareProjectRun(root, startArgs))
    assert.equal(started.running, true, started.output)
    assert.equal(await (await fetch(started.url)).text(), 'site')
  } finally { runner.stopAll() }
})
