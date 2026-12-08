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

test('能列出并分段读取项目子文件夹里的文件', async () => {
  await mkdir(join(root, 'fronted', 'src'), { recursive: true })
  await writeFile(join(root, 'fronted', 'src', 'App.vue'), '<template>项目内容</template>')
  const listed = await executeWorkspaceAction(root, { operation: 'list', path: 'fronted/src' })
  assert.deepEqual(listed.entries, [{ name: 'App.vue', type: 'file' }])
  const read = await executeWorkspaceAction(root, {
    operation: 'read', path: 'fronted/src/App.vue', offset: 0,
  })
  assert.match(read.content, /项目内容/)
  assert.equal(read.next_offset, null)
})

test('超过 5 MB 的项目文件按字节分段读取，不一次载入整个文件', async () => {
  await writeFile(join(root, 'large.md'), '你好，项目。\n'.repeat(700000))
  const first = await executeWorkspaceAction(root, { operation: 'read', path: 'large.md', offset: 0 })
  assert.equal(first.offset_unit, 'byte')
  assert.equal(first.sha256, null)
  assert.match(first.content, /^你好，项目。/)
  assert.ok(first.next_offset > 0 && first.next_offset < first.size)
  const second = await executeWorkspaceAction(root, {
    operation: 'read', path: 'large.md', offset: first.next_offset,
  })
  assert.match(second.content, /^你好，项目。/)
  assert.ok(second.next_offset > first.next_offset)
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

test('大项目搜索超过旧 500 文件限制后仍能找到目标', async () => {
  for (let index = 0; index < 650; index++) {
    await writeFile(join(root, `part${String(index).padStart(3, '0')}.md`), '普通内容\n')
  }
  await writeFile(join(root, 'part650.md'), '第一行\n独特标记 31415\n')
  const result = await executeWorkspaceAction(root, {
    operation: 'search', path: '.', query: '独特标记 31415',
  })
  assert.equal(result.matches[0].path, 'part650.md')
  assert.equal(result.matches[0].line, 2)
  assert.ok(result.checked_files > 500)
})
