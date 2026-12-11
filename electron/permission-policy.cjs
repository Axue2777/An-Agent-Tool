// 本地规则为权限评分设下限；模型只能提高分数，不能放宽危险操作。
const floors = Object.freeze({
  find_project: 3, select_project: 9, create_project_folder: 9,
  list: 2, search: 3, read: 3, mkdir: 4, write: 6, copy: 6,
  move: 9, delete: 9, save_artifact: 6, run: 9, terminal: 9,
})

const sensitive = /(^|[\\/])(?:\.env(?:\..*)?|id_rsa|id_ed25519|credentials|secrets?|tokens?|private.?key|\.ssh|\.aws)(?:$|[\\/])/i

function classifyAction(args) {
  const operation = args?.operation
  if (!Object.hasOwn(floors, operation)) throw new Error('不支持的权限操作')
  const path = String(args.path || '')
  const destination = String(args.destination || '')
  const tags = new Set()
  let floor = floors[operation]
  if (sensitive.test(path) || sensitive.test(destination)) {
    tags.add('sensitive_path')
    floor = Math.max(floor, 9)
  }
  if (/(^|[\\/])\.[^\\/.]/.test(path) || /(^|[\\/])\.[^\\/.]/.test(destination)) {
    tags.add('hidden_path')
    floor = Math.max(floor, 7)
  }
  if (['list', 'search'].includes(operation)) tags.add('many_files')
  if (operation === 'write' && args.expected_sha256 != null) {
    tags.add('overwrite')
    floor = Math.max(floor, 7)
  }
  if (operation === 'write' && String(args.content || '').length > 100000) {
    tags.add('large_content')
    floor = Math.max(floor, 7)
  }
  if (['move', 'delete'].includes(operation)) tags.add('destructive')
  if (['run', 'terminal'].includes(operation)) {
    tags.add('code_execution')
    tags.add('network_possible')
  }
  return { operation, tags: [...tags], floor }
}

function finalRating(classified, modelRating) {
  if (!Number.isInteger(modelRating?.score) || modelRating.score < 0 || modelRating.score > 10) {
    return { score: 10, reason: 'AI 评分失败，请确认是否允许本次操作', available: false }
  }
  return {
    score: Math.max(classified.floor, modelRating.score),
    reason: String(modelRating.reason || '权限风险评分').slice(0, 120),
    available: true,
  }
}

function needsApproval(mode, score) {
  if (mode === 'auto') return score >= 9
  if (mode === 'ai') return score >= 7
  return true
}

module.exports = { classifyAction, finalRating, needsApproval }
