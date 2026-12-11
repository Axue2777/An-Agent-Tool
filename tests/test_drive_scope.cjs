const test = require('node:test')
const assert = require('node:assert/strict')
const { mkdtemp, rm } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { win32 } = require('node:path')
const { driveActionArgs } = require('../electron/drive-scope.cjs')
const { executeWorkspaceAction } = require('../electron/workspace-ops.cjs')

test('未绑定项目时将允许磁盘的完整路径转换为工作路径', () => {
  const original = { operation: 'read', path: 'D:\\AgentTest\\src\\main.js', purpose: '检查代码' }
  const result = driveActionArgs('D:\\', original)
  assert.equal(result.path, 'AgentTest/src/main.js')
  assert.equal(original.path, 'D:\\AgentTest\\src\\main.js')
  assert.deepEqual(driveActionArgs('D:\\', {
    operation: 'move', path: 'D:\\AgentTest\\a.txt', destination: 'D:\\other\\b.txt',
  }), { operation: 'move', path: 'AgentTest/a.txt', destination: 'other/b.txt' })
})

test('可列出磁盘根目录，但不能覆盖根目录', () => {
  assert.equal(driveActionArgs('D:\\', { operation: 'list', path: 'D:\\' }).path, '.')
  assert.throws(() => driveActionArgs('D:\\', { operation: 'write', path: 'D:\\' }), /路径不在允许磁盘/)
})

test('拒绝跨磁盘、盘符相对路径和上级目录', () => {
  for (const path of ['C:\\secret.txt', 'D:secret.txt', 'D:\\..\\secret.txt']) {
    assert.throws(() => driveActionArgs('D:\\', { operation: 'read', path }), /路径/)
  }
  assert.throws(() => driveActionArgs('D:\\', {
    operation: 'copy', path: 'D:\\good.txt', destination: 'C:\\secret.txt',
  }), /路径不在允许磁盘/)
})

test('未选项目时能在指定位置实际创建并读取文件', async () => {
  const folder = await mkdtemp(win32.join(tmpdir(), 'agent-direct-path-'))
  const root = win32.parse(folder).root
  try {
    const target = win32.join(folder, 'memo.txt')
    const write = driveActionArgs(root, { operation: 'write', path: target,
      content: '指定位置可写', expected_sha256: null })
    await executeWorkspaceAction(root, write)
    const read = driveActionArgs(root, { operation: 'read', path: target })
    const result = await executeWorkspaceAction(root, read)
    assert.equal(result.content, '指定位置可写')
  } finally { await rm(folder, { recursive: true, force: true }) }
})
