const test = require('node:test')
const assert = require('node:assert/strict')
const { mkdtemp, mkdir, writeFile, readFile, rm } = require('node:fs/promises')
const { join } = require('node:path')
const { tmpdir } = require('node:os')
const { randomUUID } = require('node:crypto')
const { snapshotProject, previewChanges, applyChanges,
  listCheckpoints, restoreCheckpoint, digest } = require('../electron/project-workflow.cjs')
const { selectCheck } = require('../electron/project-checks.cjs')

test('修改现有项目后可以从检查点恢复，且拒绝覆盖后来手动修改的文件', async () => {
  const root = await mkdtemp(join(tmpdir(), 'agent-project-workflow-test-'))
  try {
    const folder = join(root, 'demo')
    await mkdir(folder)
    await writeFile(join(folder, 'main.py'), 'print(1)\n')
    await writeFile(join(folder, 'other.py'), 'print(0)\n')
    await writeFile(join(folder, '.env'), 'SECRET=test')
    const snapshot = await snapshotProject(folder)
    assert.deepEqual(snapshot.files.map(file => file.path), ['main.py', 'other.py'])
    const focused = await snapshotProject(folder, { maxFiles: 1, focus: '请修改 other.py' })
    assert.deepEqual(focused.files.map(file => file.path), ['other.py'])
    const manifest = { project_name: 'demo', files: [
      { path: 'main.py', content: 'print(2)\n', before_sha256: digest('print(1)\n') },
      { path: 'src/helper.py', content: 'VALUE = 2\n', before_sha256: null },
    ] }
    const preview = await previewChanges(folder, manifest)
    assert.equal(preview[0].before, 'print(1)\n')
    const chatId = randomUUID()
    const result = await applyChanges(folder, manifest, root, chatId)
    assert.equal(await readFile(join(folder, 'main.py'), 'utf8'), 'print(2)\n')
    assert.equal((await listCheckpoints(root, chatId, folder)).length, 1)
    await writeFile(join(folder, 'main.py'), '手动修改')
    await assert.rejects(restoreCheckpoint(root, chatId, folder, result.checkpoint_id), /已发生变化/)
    await writeFile(join(folder, 'main.py'), 'print(2)\n')
    await restoreCheckpoint(root, chatId, folder, result.checkpoint_id)
    assert.equal(await readFile(join(folder, 'main.py'), 'utf8'), 'print(1)\n')
    await assert.rejects(readFile(join(folder, 'src/helper.py')), { code: 'ENOENT' })
    const deletion = { project_name: 'demo', files: [
      { path: 'main.py', content: null, before_sha256: digest('print(1)\n') },
    ] }
    const removed = await applyChanges(folder, deletion, root, chatId)
    await assert.rejects(readFile(join(folder, 'main.py')), { code: 'ENOENT' })
    await restoreCheckpoint(root, chatId, folder, removed.checkpoint_id)
    assert.equal(await readFile(join(folder, 'main.py'), 'utf8'), 'print(1)\n')
  } finally { await rm(root, { recursive: true, force: true }) }
})

test('隔离检查命令按项目类型固定选择', () => {
  assert.equal(selectCheck([{ path: 'test_app.py', content: '' }]).kind, 'tests')
  assert.equal(selectCheck([{ path: 'main.py', content: '' }]).kind, 'syntax')
  assert.equal(selectCheck([{ path: 'package.json', content: JSON.stringify({
    scripts: { test: 'node --test' }, dependencies: { vue: '3' },
  }) }]).kind, 'syntax')
})

test('超过旧清单上限时仍能按路径读取子文件夹文件', async () => {
  const root = await mkdtemp(join(tmpdir(), 'agent-deep-project-test-'))
  try {
    const folder = join(root, 'demo')
    await mkdir(join(folder, 'zdeep'), { recursive: true })
    for (let index = 0; index < 300; index++) {
      await writeFile(join(folder, `file${String(index).padStart(3, '0')}.md`), '普通内容')
    }
    await writeFile(join(folder, 'zdeep', 'notes.md'), '# 深层文件')
    const snapshot = await snapshotProject(folder, { maxFiles: 1, focus: '请读取 zdeep/notes.md' })
    assert.equal(snapshot.total_files, 301)
    assert.equal(snapshot.files[0].path, 'zdeep/notes.md')
    assert.match(snapshot.files[0].content, /深层文件/)
    assert.ok(snapshot.overview.directories.includes('zdeep'))
  } finally { await rm(root, { recursive: true, force: true }) }
})

test('大项目快照可读取更多文件和内容，并明确标记未纳入的文件', async () => {
  const root = await mkdtemp(join(tmpdir(), 'agent-large-project-test-'))
  try {
    const folder = join(root, 'demo')
    await mkdir(folder)
    for (let index = 0; index < 150; index++) {
      await writeFile(join(folder, `part${String(index).padStart(3, '0')}.md`), '项目说明\n'.repeat(160))
    }
    const snapshot = await snapshotProject(folder)
    assert.equal(snapshot.total_files, 150)
    assert.ok(snapshot.files.length > 40)
    assert.ok(Buffer.byteLength(JSON.stringify(snapshot)) > 65536)
    assert.equal(snapshot.files.length + snapshot.omitted_count, 150)
    assert.equal(snapshot.scan_truncated, false)
  } finally { await rm(root, { recursive: true, force: true }) }
})
