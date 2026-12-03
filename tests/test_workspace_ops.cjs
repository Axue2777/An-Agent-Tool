const test = require('node:test')
const assert = require('node:assert/strict')
const { mkdtemp, mkdir, readFile, writeFile, symlink, readdir, rm } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { join } = require('node:path')
const { createHash } = require('node:crypto')
const { checkedPath, executeWorkspaceAction } = require('../electron/workspace-ops.cjs')

const sha = text => createHash('sha256').update(text).digest('hex')
let root
test.beforeEach(async () => { root = await mkdtemp(join(tmpdir(), 'agent-workspace-')) })
test.afterEach(async () => { await rm(root, { recursive: true, force: true }) })

test('生成、读取、修改及移动文件', async () => {
  await executeWorkspaceAction(root, { operation: 'mkdir', path: 'demo' })
  const created = await executeWorkspaceAction(root, {
    operation: 'write', path: 'demo/app.py', content: 'print(1)', expected_sha256: null,
  })
  assert.equal(created.action, 'created')
  const read = await executeWorkspaceAction(root, { operation: 'read', path: 'demo/app.py' })
  assert.equal(read.content, 'print(1)')
  await assert.rejects(executeWorkspaceAction(root, {
    operation: 'write', path: 'demo/app.py', content: 'bad', expected_sha256: sha('old'),
  }), /文件已变化/)
  await executeWorkspaceAction(root, {
    operation: 'write', path: 'demo/app.py', content: 'print(2)', expected_sha256: read.sha256,
  })
  assert.equal(await readFile(join(root, 'demo', 'app.py'), 'utf8'), 'print(2)')
  await executeWorkspaceAction(root, { operation: 'move', path: 'demo/app.py', destination: 'demo/main.py' })
  assert.equal(await readFile(join(root, 'demo', 'main.py'), 'utf8'), 'print(2)')
})

test('生成物保存、目录复制与可恢复删除', async () => {
  await mkdir(join(root, 'source'))
  await writeFile(join(root, 'source', 'note.md'), '# hello')
  await executeWorkspaceAction(root, { operation: 'copy', path: 'source', destination: 'target' })
  assert.equal(await readFile(join(root, 'target', 'note.md'), 'utf8'), '# hello')
  await executeWorkspaceAction(root, { operation: 'save_artifact', path: 'target/report.pdf',
    artifact_url: '/chat/files/example' }, async () => Buffer.from('PDF'))
  assert.equal(await readFile(join(root, 'target', 'report.pdf'), 'utf8'), 'PDF')
  const deleted = await executeWorkspaceAction(root, { operation: 'delete', path: 'target/note.md' })
  assert.match(deleted.recover_path, /^\.agent-trash\//)
  assert.equal(await readFile(join(root, ...deleted.recover_path.split('/')), 'utf8'), '# hello')
})

test('拒绝越界和指向外部的链接', async () => {
  await assert.rejects(checkedPath(root, '../outside'), /路径/)
  await assert.rejects(checkedPath(root, 'C:/outside'), /路径/)
  const outside = await mkdtemp(join(tmpdir(), 'agent-outside-'))
  try {
    await symlink(outside, join(root, 'link'), 'junction')
    await assert.rejects(checkedPath(root, 'link/private.txt'), /链接/)
    await symlink(outside, join(root, '.agent-trash'), 'junction')
    await writeFile(join(root, 'victim.txt'), 'keep')
    await assert.rejects(executeWorkspaceAction(root, { operation: 'delete', path: 'victim.txt' }), /回收目录/)
    assert.equal(await readFile(join(root, 'victim.txt'), 'utf8'), 'keep')
  } finally { await rm(outside, { recursive: true, force: true }) }
})

test('目录列表只返回名称，不读取内容', async () => {
  await writeFile(join(root, 'a.txt'), 'secret')
  const result = await executeWorkspaceAction(root, { operation: 'list', path: '.' })
  assert.deepEqual(result.entries, [{ name: 'a.txt', type: 'file' }])
})

test('项目内搜索返回行号且不会读取兄弟项目或依赖目录', async () => {
  await mkdir(join(root, 'one'))
  await mkdir(join(root, 'two'))
  await mkdir(join(root, 'one', 'node_modules'))
  await writeFile(join(root, 'one', 'app.py'), 'first\nprint("needle")\n')
  await writeFile(join(root, 'two', 'app.py'), 'needle in other project')
  await writeFile(join(root, 'one', 'node_modules', 'skip.py'), 'needle in dependency')
  const result = await executeWorkspaceAction(join(root, 'one'), {
    operation: 'search', path: '.', query: 'needle',
  })
  assert.deepEqual(result.matches, [{ path: 'app.py', line: 2, preview: 'print("needle")' }])
  await assert.rejects(executeWorkspaceAction(join(root, 'one'), {
    operation: 'search', path: '../two', query: 'needle',
  }), /路径/)
})
