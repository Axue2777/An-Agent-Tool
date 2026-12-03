const test = require('node:test')
const assert = require('node:assert/strict')
const { mkdtemp, mkdir, rm } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { join } = require('node:path')
const { createTerminalRunner, commandEnvironment } = require('../electron/terminal-runner.cjs')

test('终端环境不继承模型与服务密钥', () => {
  assert.deepEqual(commandEnvironment({ PATH: 'bin', DEEPSEEK_API_KEY: 'private',
    SESSION_TOKEN: 'private', PASSWORD: 'private' }), { PATH: 'bin' })
})

test('确认后的终端命令在选定目录执行并返回真实退出码', async () => {
  const root = await mkdtemp(join(tmpdir(), 'agent-terminal-'))
  const runner = createTerminalRunner()
  try {
    await mkdir(join(root, 'demo'))
    const result = await runner.execute(root, { path: 'demo',
      command: 'Write-Output "terminal-ok"; exit 7', timeout_seconds: 15 }, 'task-1')
    assert.equal(result.exit_code, 7)
    assert.match(result.output, /terminal-ok/)
    assert.equal(result.timed_out, false)
    await assert.rejects(() => runner.execute(root, { path: '..',
      command: 'Write-Output invalid', timeout_seconds: 5 }, 'task-2'))
  } finally {
    runner.stopAll()
    await rm(root, { recursive: true, force: true })
  }
})

test('停止只中断正在运行的本次命令', async () => {
  const root = await mkdtemp(join(tmpdir(), 'agent-terminal-'))
  const runner = createTerminalRunner()
  try {
    const pending = runner.execute(root, { path: '.',
      command: 'Start-Sleep -Seconds 30', timeout_seconds: 60 }, 'task-stop')
    await new Promise(resolve => setTimeout(resolve, 300))
    assert.equal(runner.cancel('other-task'), false)
    assert.equal(runner.cancel('task-stop'), true)
    const result = await pending
    assert.notEqual(result.exit_code, 0)
  } finally {
    runner.stopAll()
    await rm(root, { recursive: true, force: true })
  }
})
