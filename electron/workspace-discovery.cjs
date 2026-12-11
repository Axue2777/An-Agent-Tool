const { readdir, realpath } = require('node:fs/promises')
const { existsSync } = require('node:fs')
const { join, basename, parse } = require('node:path')

const OMIT = new Set(['windows', 'program files', 'program files (x86)', 'programdata',
  '$recycle.bin', 'system volume information', 'node_modules', '.git', '.venv',
  'appdata', 'dist', 'build', 'release', 'cache', 'temp'])
const MARKERS = new Set(['package.json', 'go.mod', 'pyproject.toml', 'requirements.txt',
  'cargo.toml', 'pom.xml', 'readme.md', '.git'])

// 只用目录名和项目标记文件名查找候选；不读取文件正文，也不自动授权目录。
async function findWorkspaces(query, home, options = {}) {
  if (typeof query !== 'string' || query.length > 300) throw new Error('工作区线索无效')
  const lowerQuery = String(query || '').toLowerCase()
  const words = lowerQuery.match(/[\p{L}\p{N}_-]{2,}/gu)?.slice(0, 12) || []
  if (!words.length) throw new Error('请用 2–300 字描述项目名称或技术栈')
  const roots = options.roots || [home, ...'CDEFGHIJKLMNOPQRSTUVWXYZ'.split('').map(letter => `${letter}:\\`).filter(existsSync)]
  const maxEntries = options.maxEntries || 12000
  const maxDepth = options.maxDepth || 5
  const deadline = Date.now() + (options.timeoutMs || 10000)
  const seen = new Set()
  const queue = roots.map(root => ({ path: root, depth: 0 }))
  const candidates = []
  let visited = 0
  while (queue.length && visited < maxEntries && Date.now() < deadline) {
    const item = queue.shift()
    let canonical
    try { canonical = await realpath(item.path) } catch { continue }
    const key = canonical.toLowerCase()
    if (seen.has(key)) continue
    seen.add(key)
    let entries
    try { entries = await readdir(canonical, { withFileTypes: true }) } catch { continue }
    visited += entries.length
    const name = basename(canonical) || parse(canonical).root
    const lower = name.toLowerCase()
    const names = new Set(entries.map(entry => entry.name.toLowerCase()))
    const markers = [...MARKERS].filter(marker => names.has(marker))
    const matched = words.filter(word => lower.includes(word) || canonical.toLowerCase().includes(word))
    if (lower.length >= 2 && lowerQuery.includes(lower) && !matched.length) matched.push(lower)
    const score = matched.length * 5 + (lower.includes(words.join(' ')) ? 5 : 0)
      + (markers.length ? 2 : 0)
    if (matched.length && score >= 5) candidates.push({ path: canonical, name, markers, score })
    if (item.depth >= maxDepth) continue
    for (const entry of entries) {
      if (!entry.isDirectory() || entry.isSymbolicLink() || OMIT.has(entry.name.toLowerCase())) continue
      queue.push({ path: join(canonical, entry.name), depth: item.depth + 1 })
    }
  }
  candidates.sort((a, b) => b.score - a.score || a.path.length - b.path.length)
  return { candidates: candidates.slice(0, 15), scanned_entries: visited,
    truncated: queue.length > 0 }
}

module.exports = { findWorkspaces }
