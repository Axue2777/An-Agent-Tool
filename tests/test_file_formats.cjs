const test = require('node:test')
const assert = require('node:assert/strict')
const { mkdtemp, writeFile, mkdir, rm } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { join } = require('node:path')
const { isTextCandidate, decodeTextBytes } = require('../electron/text-files.cjs')
const { snapshotProject } = require('../electron/project-workflow.cjs')
const { executeWorkspaceAction } = require('../electron/workspace-ops.cjs')

let root
test.beforeEach(async () => { root = await mkdtemp(join(tmpdir(), 'agent-formats-')) })
test.afterEach(async () => { await rm(root, { recursive: true, force: true }) })

test('项目源码与配置格式扩展，同时自动快照排除密钥', async () => {
  for (const name of ['main.rs', 'service.go', 'Program.cs', 'build.gradle',
    'Dockerfile', 'go.mod', '.gitignore', 'request.http', 'trace.log']) {
    assert.equal(isTextCandidate(name), true, name)
    await writeFile(join(root, name), `文件 ${name}`)
  }
  for (const name of ['.env', '.npmrc', 'secret.pem']) {
    assert.equal(isTextCandidate(name), false, name)
    await writeFile(join(root, name), 'secret')
  }
  const result = await snapshotProject(root, { maxFiles: 30, maxBytes: 100000 })
  assert.equal(result.files.some(file => file.path === 'main.rs'), true)
  assert.equal(result.files.some(file => file.path === '.gitignore'), true)
  assert.equal(result.files.some(file => file.path === '.env'), false)
  assert.equal(result.files.some(file => file.path === '.npmrc'), false)
})

test('项目搜索覆盖 Rust、隐藏配置及子目录', async () => {
  await mkdir(join(root, '.github'))
  await writeFile(join(root, 'main.rs'), 'fn main() { println!("needle"); }')
  await writeFile(join(root, '.github', 'workflow.yml'), 'name: needle')
  const result = await executeWorkspaceAction(root, { operation: 'search', path: '.', query: 'needle' })
  assert.equal(result.matches.some(item => item.path === 'main.rs'), true)
  assert.equal(result.matches.some(item => item.path === '.github/workflow.yml'), true)
})

test('明确指定路径可读未知扩展、中文编码和二进制', async () => {
  await writeFile(join(root, 'custom.xyz'), 'custom text')
  await writeFile(join(root, 'chinese.log'), Buffer.from([0xd6, 0xd0, 0xce, 0xc4]))
  await writeFile(join(root, 'data.bin'), Buffer.from([0, 1, 2, 3]))
  const read = async path => executeWorkspaceAction(root, { operation: 'read', path, offset: 0 })
  assert.match((await read('custom.xyz')).content, /custom text/)
  const chinese = await read('chinese.log')
  assert.equal(chinese.encoding, 'gb18030')
  assert.equal(chinese.content, '中文')
  const binary = await read('data.bin')
  assert.equal(binary.encoding, 'base64')
  assert.equal(binary.content, 'AAECAw==')
  assert.equal(decodeTextBytes(Buffer.from([0, 1, 2, 3])), null)
})
