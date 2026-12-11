const test = require('node:test')
const assert = require('node:assert/strict')
const { classifyAction, finalRating, needsApproval } = require('../electron/permission-policy.cjs')

test('手动模式每项确认；AI 模式只自动通过低于七分的操作', () => {
  assert.equal(needsApproval('manual', 0), true)
  assert.equal(needsApproval('ai', 6), false)
  assert.equal(needsApproval('ai', 7), true)
  assert.equal(needsApproval('ai', 10), true)
  assert.equal(needsApproval('auto', 3), false)
  assert.equal(needsApproval('auto', 8), false)
  assert.equal(needsApproval('auto', 9), true)
  assert.equal(needsApproval('auto', 10), true)
})

test('模型低分不能覆盖本地危险操作下限', () => {
  const remove = classifyAction({ operation: 'delete', path: 'notes.md' })
  assert.equal(finalRating(remove, { score: 0, reason: '低风险' }).score, 9)
  assert.equal(needsApproval('auto', finalRating(remove, { score: 0 }).score), true)
  const secret = classifyAction({ operation: 'read', path: '.env' })
  assert.equal(finalRating(secret, { score: 1, reason: '低风险' }).score, 9)
  assert.equal(needsApproval('auto', finalRating(secret, { score: 1 }).score), true)
  const command = classifyAction({ operation: 'terminal', path: '.', command: 'pip install x' })
  assert.equal(finalRating(command, { score: 1, reason: '低风险' }).score, 9)
  const run = classifyAction({ operation: 'run', path: '.', run_action: 'install' })
  assert.equal(finalRating(run, { score: 1, reason: '低风险' }).score, 9)
})

test('评分服务失败时按十分处理', () => {
  const read = classifyAction({ operation: 'read', path: 'notes.md' })
  assert.deepEqual(finalRating(read, null), {
    score: 10, reason: 'AI 评分失败，请确认是否允许本次操作', available: false,
  })
  assert.equal(needsApproval('auto', finalRating(read, null).score), true)
})
