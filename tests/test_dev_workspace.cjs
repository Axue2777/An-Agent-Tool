const test = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const os = require('node:os')
const path = require('node:path')
const { randomUUID } = require('node:crypto')
const { createSession, readSession, reviewSession, applySession, discardSession } =
  require('../electron/dev-workspace.cjs')

test('隔离副本只在明确合入后修改原项目，并保留检查点', async () => {
  const temp = await fs.mkdtemp(path.join(os.tmpdir(), 'agent-dev-test-'))
  const source = path.join(temp, 'demo')
  const userData = path.join(temp, 'user-data')
  const chatId = randomUUID()
  try {
    await fs.mkdir(source)
    await fs.writeFile(path.join(source, 'README.md'), '# 原项目\n')
    await fs.writeFile(path.join(source, '.env'), 'SECRET=local')
    const created = await createSession(userData, chatId, source)
    assert.equal(created.file_count, 1)
    assert.equal(await fs.readFile(path.join(source, 'README.md'), 'utf8'), '# 原项目\n')
    await assert.rejects(fs.stat(path.join(created.folder, '.env')), { code: 'ENOENT' })
    await fs.writeFile(path.join(created.folder, 'README.md'), '# 新内容\n')
    await fs.writeFile(path.join(created.folder, 'new.txt'), '新文件')
    const review = await reviewSession(userData, chatId, source)
    assert.deepEqual(review.files.map(item => item.path).sort(), ['README.md', 'new.txt'])
    assert.equal(await fs.readFile(path.join(source, 'README.md'), 'utf8'), '# 原项目\n')
    const applied = await applySession(userData, chatId, source)
    assert.equal(applied.files.length, 2)
    assert.equal(await fs.readFile(path.join(source, 'README.md'), 'utf8'), '# 新内容\n')
    assert.equal(await fs.readFile(path.join(source, 'new.txt'), 'utf8'), '新文件')
    assert.equal(await readSession(userData, chatId, source), null)
  } finally {
    await fs.rm(temp, { recursive: true, force: true })
  }
})

test('新密钥文件不会从差异中静默消失', async () => {
  const temp = await fs.mkdtemp(path.join(os.tmpdir(), 'agent-dev-test-'))
  const source = path.join(temp, 'demo')
  const userData = path.join(temp, 'user-data')
  const chatId = randomUUID()
  try {
    await fs.mkdir(source)
    const created = await createSession(userData, chatId, source)
    await fs.writeFile(path.join(created.folder, '.env'), 'SECRET=local')
    const review = await reviewSession(userData, chatId, source)
    assert.deepEqual(review.files.map(item => item.path), ['.env'])
    await discardSession(userData, chatId, source)
    await assert.rejects(fs.stat(path.join(source, '.env')), { code: 'ENOENT' })
  } finally {
    await fs.rm(temp, { recursive: true, force: true })
  }
})
