const test = require('node:test')
const assert = require('node:assert/strict')
const { mkdtemp, mkdir, writeFile, rm } = require('node:fs/promises')
const { tmpdir } = require('node:os')
const { join } = require('node:path')
const { findWorkspaces } = require('../electron/workspace-discovery.cjs')
const { classifyAction, needsApproval } = require('../electron/permission-policy.cjs')

test('自动找项目只扫描允许范围，绑定和新建始终人工确认', async () => {
  const base = await mkdtemp(join(tmpdir(), 'agent-drive-scope-'))
  try {
    const allowed = join(base, 'allowed')
    const other = join(base, 'other')
    await mkdir(join(allowed, 'vue-project'), { recursive: true })
    await mkdir(join(other, 'vue-private'), { recursive: true })
    await writeFile(join(allowed, 'vue-project', 'package.json'), '{}')
    const result = await findWorkspaces('vue', allowed, { roots: [allowed], timeoutMs: 5000 })
    assert.equal(result.candidates.some(item => item.name === 'vue-project'), true)
    assert.equal(result.candidates.some(item => item.path.startsWith(other)), false)
    for (const operation of ['select_project', 'create_project_folder']) {
      assert.equal(classifyAction({ operation, path: 'demo' }).floor, 9)
      assert.equal(needsApproval('auto', 9), true)
    }
  } finally { await rm(base, { recursive: true, force: true }) }
})
