const { readFile, writeFile, mkdir, stat } = require('node:fs/promises')
const { join } = require('node:path')
const { listProjectPaths, safeProjectPath } = require('./project-workflow.cjs')
const { decodeTextBytes } = require('./text-files.cjs')

const SYMBOLS = /(?:^|\n)\s*(?:(?:export\s+)?(?:async\s+)?(?:function|class|interface|type|const|let|def|func|struct)\s+)([\p{L}\p{N}_$]{2,80})/gu

function matchingIndex(entries, query) {
  const terms = String(query || '').toLowerCase().match(/[\p{L}\p{N}_-]{2,}/gu)?.slice(0, 15) || []
  if (!terms.length) return []
  return entries.map(item => {
    const filename = item.path.toLowerCase()
    const symbols = item.symbols.filter(symbol => terms.some(term => symbol.toLowerCase().includes(term)))
    const score = terms.reduce((sum, term) => sum + (filename.includes(term) ? 5 : 0), 0) + symbols.length * 3
    return { path: item.path, symbols: symbols.slice(0, 8), score }
  }).filter(item => item.score > 0).sort((a, b) => b.score - a.score).slice(0, 15)
}

// 只缓存文件路径、大小、修改时间和声明名；增量更新不重复读取未修改文件。
async function updateProjectIndex(userData, chatId, root, query = '') {
  if (!/^[0-9a-f-]{36}$/i.test(chatId)) throw new Error('聊天编号无效')
  const folder = join(userData, 'project-index')
  const cachePath = join(folder, `${chatId}.json`)
  let prior = { root: '', entries: [] }
  try { prior = JSON.parse(await readFile(cachePath, 'utf8')) } catch { /* 首次建立 */ }
  const old = new Map(prior.root === root ? prior.entries.map(item => [item.path, item]) : [])
  const paths = (await listProjectPaths(root)).slice(0, 3000)
  const entries = []
  let refreshed = 0
  let bytes = 0
  for (const path of paths) {
    let full, info
    try {
      full = await safeProjectPath(root, path)
      info = await stat(full)
    } catch { continue }
    if (!info.isFile() || info.size > 150000) continue
    const cached = old.get(path)
    if (cached && cached.size === info.size && cached.mtime === info.mtimeMs) {
      entries.push(cached)
      continue
    }
    if (bytes + info.size > 20 * 1024 * 1024) continue
    let raw
    try { raw = await readFile(full) } catch { continue }
    if (!decodeTextBytes(raw, { legacy: false })) continue
    const content = raw.toString('utf8')
    bytes += info.size
    const symbols = [...content.matchAll(SYMBOLS)].map(match => match[1]).slice(0, 80)
    entries.push({ path, size: info.size, mtime: info.mtimeMs, symbols })
    refreshed++
  }
  await mkdir(folder, { recursive: true })
  await writeFile(cachePath, JSON.stringify({ root, entries, updated_at: new Date().toISOString() }), 'utf8')
  return { indexed_files: entries.length, refreshed_files: refreshed, matches: matchingIndex(entries, query) }
}

async function queryProjectIndex(userData, chatId, root, query) {
  if (!/^[0-9a-f-]{36}$/i.test(chatId)) throw new Error('聊天编号无效')
  let cache
  try { cache = JSON.parse(await readFile(join(userData, 'project-index', `${chatId}.json`), 'utf8')) }
  catch { return { indexed_files: 0, matches: [] } }
  if (cache.root !== root) return { indexed_files: 0, matches: [] }
  return { indexed_files: cache.entries.length, updated_at: cache.updated_at,
    matches: matchingIndex(cache.entries, query) }
}

module.exports = { updateProjectIndex, queryProjectIndex, matchingIndex }
