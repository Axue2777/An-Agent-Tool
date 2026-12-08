const { readdir, lstat, readFile, writeFile, mkdir, copyFile, realpath, rm } = require('node:fs/promises')
const { join, resolve, relative, isAbsolute, sep, basename, dirname } = require('node:path')
const { randomUUID, createHash } = require('node:crypto')
const { validPart } = require('./project-files.cjs')
const { previewChanges, applyChanges } = require('./project-workflow.cjs')

const IGNORED = new Set(['.git', '.venv', 'venv', 'node_modules', 'dist', 'release',
  'build', '.next', '.nuxt', '__pycache__', '.idea', 'coverage', '.agent-trash'])
const SECRET = /^(?:\.env(?:\..*)?|.*\.(?:pem|key|secret)|id_rsa|id_ed25519)$/i
const LIMIT_FILES = 1000
const LIMIT_BYTES = 100_000_000
const hash = bytes => createHash('sha256').update(bytes).digest('hex')

function isWithin(parent, child) {
  const part = relative(resolve(parent), resolve(child))
  return part === '' || (part !== '..' && !part.startsWith('..' + sep) && !isAbsolute(part))
}

function sessionPaths(userData, chatId, source) {
  if (typeof chatId !== 'string' || !/^[0-9a-f-]{36}$/i.test(chatId)) throw new Error('聊天编号无效')
  const parent = join(userData, 'dev-workspaces', chatId)
  return { parent, metadata: join(parent, 'session.json'), folder: join(parent, basename(source)) }
}

async function scan(folder, { includeSecrets = false } = {}) {
  const files = new Map()
  let bytes = 0
  async function visit(directory, prefix = '') {
    for (const entry of await readdir(directory, { withFileTypes: true })) {
      if (!validPart(entry.name) || IGNORED.has(entry.name.toLowerCase())
          || (!includeSecrets && SECRET.test(entry.name))) continue
      const name = prefix ? `${prefix}/${entry.name}` : entry.name
      if (name.length > 240) throw new Error('项目路径过长，无法建立隔离工作区')
      const full = join(directory, entry.name)
      const info = await lstat(full)
      if (info.isSymbolicLink()) throw new Error(`项目含链接，无法安全复制：${name}`)
      if (info.isDirectory()) { await visit(full, name); continue }
      if (!info.isFile()) throw new Error(`项目含特殊文件：${name}`)
      bytes += info.size
      if (files.size >= LIMIT_FILES || bytes > LIMIT_BYTES || info.size > 10_000_000) {
        throw new Error('项目超过隔离复制上限（1000 个文件、100 MB、单文件 10 MB）')
      }
      files.set(name, { full, size: info.size })
    }
  }
  await visit(folder)
  return files
}

async function readSession(userData, chatId, source) {
  const paths = sessionPaths(userData, chatId, source)
  let saved
  try { saved = JSON.parse(await readFile(paths.metadata, 'utf8')) }
  catch (error) { if (error.code === 'ENOENT') return null; throw error }
  if (saved.source !== source || saved.folder !== paths.folder) return null
  const actual = await realpath(paths.folder).catch(() => null)
  if (actual !== paths.folder || !(await lstat(actual)).isDirectory()) return null
  return { ...saved, ...paths }
}

// 复制当前项目的普通文件；原项目和 Git 历史均不在此步骤修改。
async function createSession(userData, chatId, source) {
  const paths = sessionPaths(userData, chatId, source)
  if (isWithin(source, paths.parent) || isWithin(paths.parent, source)) {
    throw new Error('隔离目录不能位于待复制项目内，或反过来包含该项目')
  }
  if (await lstat(paths.parent).then(() => true, error => error.code === 'ENOENT' ? false : Promise.reject(error))) {
    throw new Error('当前聊天已有隔离工作区，请先应用或放弃旧工作区')
  }
  const files = await scan(source)
  await mkdir(paths.folder, { recursive: true })
  const baseline = {}
  try {
    for (const [name, item] of files) {
      const bytes = await readFile(item.full)
      const target = join(paths.folder, ...name.split('/'))
      await mkdir(dirname(target), { recursive: true })
      await writeFile(target, bytes, { flag: 'wx' })
      baseline[name] = hash(bytes)
    }
    const saved = { source, folder: paths.folder, created_at: new Date().toISOString(), baseline }
    await writeFile(paths.metadata, JSON.stringify(saved), { flag: 'wx' })
    return { folder: paths.folder, source, file_count: files.size, created_at: saved.created_at }
  } catch (error) {
    // 仅清理自己刚创建的子目录，并核实其绝对路径仍在用户数据目录内。
    if (isWithin(join(userData, 'dev-workspaces'), paths.parent)) {
      await rm(paths.parent, { recursive: true, force: true }).catch(() => {})
    }
    throw error
  }
}

async function reviewSession(userData, chatId, source) {
  const session = await readSession(userData, chatId, source)
  if (!session) throw new Error('当前聊天没有隔离工作区')
  // 工作副本里后来新建的密钥文件也必须出现在差异中，不能静默丢弃。
  const files = await scan(session.folder, { includeSecrets: true })
  const names = new Set([...Object.keys(session.baseline), ...files.keys()])
  const changes = []
  for (const name of names) {
    const item = files.get(name)
    const afterBytes = item ? await readFile(item.full) : null
    const afterHash = afterBytes ? hash(afterBytes) : null
    const beforeHash = session.baseline[name] ?? null
    if (afterHash === beforeHash) continue
    if (afterBytes && afterBytes.length > 100000) throw new Error(`改动文件超过 100 KB：${name}`)
    let content = null
    if (afterBytes) {
      try { content = new TextDecoder('utf-8', { fatal: true }).decode(afterBytes) }
      catch { throw new Error(`暂不支持合入二进制改动：${name}`) }
    }
    changes.push({ path: name, content, before_sha256: beforeHash })
  }
  if (changes.length > 200) throw new Error('单次合入不能超过 200 个文件')
  const manifest = { project_name: basename(source), files: changes }
  return { session, manifest, files: changes.length
    ? await previewChanges(source, manifest, { maxFiles: 200, maxBytes: 2_000_000 }) : [] }
}

async function applySession(userData, chatId, source) {
  const review = await reviewSession(userData, chatId, source)
  if (!review.files.length) return { files: [], checkpoint_id: null }
  const result = await applyChanges(source, review.manifest, userData, chatId,
    { maxFiles: 200, maxBytes: 2_000_000 })
  // 原项目已经合入时，清理失败不应把成功操作误报成失败；副本仍可稍后放弃。
  await discardSession(userData, chatId, source).catch(() => {})
  return result
}

async function discardSession(userData, chatId, source) {
  const session = await readSession(userData, chatId, source)
  if (!session) return false
  const base = join(userData, 'dev-workspaces')
  if (!isWithin(base, session.parent) || session.parent === base) throw new Error('隔离目录路径无效')
  await rm(session.parent, { recursive: true, force: false })
  return true
}

module.exports = { createSession, readSession, reviewSession, applySession, discardSession, scan }
