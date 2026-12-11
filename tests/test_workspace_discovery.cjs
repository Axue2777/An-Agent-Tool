const test = require('node:test')
const assert = require('node:assert/strict')
const { mkdtemp, mkdir, writeFile, rm } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { join } = require('node:path')
const { randomUUID } = require('node:crypto')
const { findWorkspaces } = require('../electron/workspace-discovery.cjs')
const { updateProjectIndex, queryProjectIndex } = require('../electron/project-index.cjs')
const { previewOrigin } = require('../electron/preview-policy.cjs')

let root
test.beforeEach(async () => { root = await mkdtemp(join(tmpdir(), 'agent-discovery-')) })
test.afterEach(async () => { await rm(root, { recursive: true, force: true }) })

test('按名称和项目标记查找候选，仅读取目录元数据', async () => {
  const project = join(root, 'Vue商店')
  await mkdir(project)
  await writeFile(join(project, 'package.json'), '{"name":"store"}')
  await writeFile(join(project, 'private.txt'), 'secret-file-body')
  const result = await findWorkspaces('帮我打开 Vue商店 项目', root,
    { roots: [root], maxDepth: 2, timeoutMs: 2000 })
  assert.equal(result.candidates[0].path, project)
  assert.deepEqual(result.candidates[0].markers, ['package.json'])
  assert.equal(JSON.stringify(result).includes('secret-file-body'), false)
})

test('代码索引只重新读取变化的文件，并按聊天隔离', async () => {
  const project = join(root, 'project')
  const data = join(root, 'data')
  await mkdir(project)
  await writeFile(join(project, 'app.js'), 'export function renderChat() {}')
  const chatId = randomUUID()
  const first = await updateProjectIndex(data, chatId, project, 'renderChat')
  assert.equal(first.refreshed_files, 1)
  assert.equal(first.matches[0].path, 'app.js')
  const second = await updateProjectIndex(data, chatId, project, 'renderChat')
  assert.equal(second.refreshed_files, 0)
  assert.equal((await queryProjectIndex(data, randomUUID(), project, 'renderChat')).indexed_files, 0)
})

test('网页预览仅接受本机运行端口', () => {
  assert.equal(previewOrigin('http://127.0.0.1:5173/'), 'http://127.0.0.1:5173')
  for (const url of ['https://127.0.0.1:5173', 'http://192.168.1.2:5173',
    'http://user@127.0.0.1:5173', 'file:///tmp/test.html']) {
    assert.throws(() => previewOrigin(url))
  }
})
