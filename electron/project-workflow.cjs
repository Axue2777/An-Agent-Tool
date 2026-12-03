const { readdir, readFile, writeFile, mkdir, lstat, unlink, rename } = require('node:fs/promises')
const { join, resolve, relative, isAbsolute, sep, dirname, basename } = require('node:path')
const { createHash, randomUUID } = require('node:crypto')
const { validPart, validChangeManifest } = require('./project-files.cjs')

const IGNORED = new Set(['.git', '.venv', 'venv', 'node_modules', 'dist', 'build',
  '.next', '.nuxt', '__pycache__', '.idea', '.vscode', 'coverage'])
const TEXT_EXT = /\.(?:py|js|mjs|cjs|ts|tsx|jsx|vue|html|css|scss|json|md|txt|yaml|yml|toml|sql|sh)$/i
const TEXT_NAME = /^(?:Dockerfile|Makefile|\.gitignore|\.env\.example)$/i

function digest(content) {
  return createHash('sha256').update(content, 'utf8').digest('hex')
}

// 遍历时跳过依赖、构建物、密钥和符号链接；每次读取前仍需由主进程征得同意。
async function listProjectPaths(folder) {
  const found = []
  async function visit(directory, prefix = '') {
    if (found.length >= 250) return
    for (const entry of await readdir(directory, { withFileTypes: true })) {
      if (found.length >= 250) break
      if (!validPart(entry.name) || IGNORED.has(entry.name.toLowerCase())) continue
      const path = prefix ? `${prefix}/${entry.name}` : entry.name
      if (path.length > 240 || entry.isSymbolicLink()) continue
      if (entry.isDirectory()) await visit(join(directory, entry.name), path)
      else if (entry.isFile() && (TEXT_EXT.test(entry.name) || TEXT_NAME.test(entry.name))
               && !/^(?:\.env|.*\.(?:pem|key|secret))$/i.test(entry.name)) found.push(path)
    }
  }
  await visit(folder)
  found.sort((a, b) => a.localeCompare(b))
  return found
}

async function snapshotProject(folder, { maxFiles = 40, maxBytes = 100000, focus = '' } = {}) {
  const found = await listProjectPaths(folder)
  // 用户在问题中点名文件时优先读取，便于在较大的现有项目中定位目标。
  const terms = String(focus).toLowerCase().match(/[a-z0-9_./-]{3,}/g) || []
  found.sort((a, b) => {
    const score = path => terms.reduce((count, term) =>
      count + (path.toLowerCase().includes(term) ? term.length : 0), 0)
    return score(b) - score(a) || a.localeCompare(b)
  })
  const files = [], omitted = []
  let bytes = 0
  for (const path of found) {
    const full = await safeProjectPath(folder, path)
    const info = await lstat(full)
    if (!info.isFile() || info.size > 100000 || files.length >= maxFiles
        || bytes + info.size > maxBytes) { omitted.push(path); continue }
    const content = await readFile(full, 'utf8')
    bytes += Buffer.byteLength(content)
    files.push({ path, content, sha256: digest(content) })
  }
  return { project_name: basename(folder), files, omitted: omitted.slice(0, 50),
    omitted_count: omitted.length, total_files: found.length }
}

async function safeProjectPath(folder, relativePath) {
  if (typeof relativePath !== 'string' || relativePath.length > 240
      || !relativePath.split('/').every(validPart)) throw new Error('项目路径无效')
  const full = resolve(folder, ...relativePath.split('/'))
  const part = relative(folder, full)
  if (!part || part === '..' || part.startsWith('..' + sep) || isAbsolute(part)) {
    throw new Error('项目路径越界')
  }
  let parent = folder
  for (const segment of relativePath.split('/').slice(0, -1)) {
    parent = join(parent, segment)
    try {
      const info = await lstat(parent)
      if (!info.isDirectory() || info.isSymbolicLink()) throw new Error('项目目录包含链接或文件')
    } catch (error) { if (error.code !== 'ENOENT') throw error }
  }
  return full
}

async function previewChanges(folder, manifest) {
  if (!validChangeManifest(manifest) || manifest.project_name !== basename(folder)) {
    throw new Error('项目改动清单与当前项目不一致')
  }
  const preview = []
  for (const file of manifest.files) {
    const full = await safeProjectPath(folder, file.path)
    let before = null
    try {
      const info = await lstat(full)
      if (!info.isFile() || info.isSymbolicLink() || info.size > 100000) {
        throw new Error('只能修改普通文本文件')
      }
      before = await readFile(full, 'utf8')
    } catch (error) { if (error.code !== 'ENOENT') throw error }
    if (file.before_sha256 === null && before !== null) throw new Error(`${file.path} 已存在，请重新生成改动`)
    if (file.before_sha256 !== null && (before === null || digest(before) !== file.before_sha256)) {
      throw new Error(`${file.path} 已发生变化，请重新读取项目`)
    }
    preview.push({ path: file.path, before, after: file.content,
                   before_sha256: file.before_sha256,
                   after_sha256: file.content === null ? null : digest(file.content) })
  }
  return preview
}

function checkpointFolder(userData, chatId) {
  if (!/^[0-9a-f-]{36}$/i.test(chatId)) throw new Error('聊天编号无效')
  return join(userData, 'project-checkpoints', chatId)
}

// 写入前保存原文与新文件校验值；恢复时若用户已手动修改，拒绝覆盖。
async function applyChanges(folder, manifest, userData, chatId) {
  const preview = await previewChanges(folder, manifest)
  const checkpointId = randomUUID()
  const checkpointPath = join(checkpointFolder(userData, chatId), `${checkpointId}.json`)
  await mkdir(dirname(checkpointPath), { recursive: true })
  await writeFile(checkpointPath, JSON.stringify({ folder, created_at: new Date().toISOString(),
    files: preview.map(({ path, before, after_sha256 }) => ({ path, before, after_sha256 })) }))
  const applied = []
  try {
    for (const item of preview) {
      const full = await safeProjectPath(folder, item.path)
      await mkdir(dirname(full), { recursive: true })
      if (item.after === null) {
        await unlink(full)
      } else if (item.before === null) {
        await writeFile(full, item.after, { encoding: 'utf8', flag: 'wx' })
      } else {
        const temporary = `${full}.agent-${randomUUID()}.tmp`
        try {
          await writeFile(temporary, item.after, { encoding: 'utf8', flag: 'wx' })
          await rename(temporary, full)
        } finally { await unlink(temporary).catch(() => {}) }
      }
      applied.push(item)
    }
  } catch (error) {
    let rollbackFailed = false
    for (const item of applied.reverse()) {
      try {
        const full = await safeProjectPath(folder, item.path)
        if (item.before === null) await unlink(full)
        else await writeFile(full, item.before, 'utf8')
      } catch { rollbackFailed = true }
    }
    if (!rollbackFailed) await unlink(checkpointPath).catch(() => {})
    throw new Error(rollbackFailed
      ? `项目写入失败，自动恢复也未完成；检查点：${checkpointId}`
      : `项目写入失败，已恢复原文件：${error.message}`)
  }
  return { checkpoint_id: checkpointId, path: folder, files: preview.map(item => item.path) }
}

async function listCheckpoints(userData, chatId, folder) {
  const directory = checkpointFolder(userData, chatId)
  let names
  try { names = await readdir(directory) } catch (error) {
    if (error.code === 'ENOENT') return []
    throw error
  }
  const result = []
  for (const name of names.filter(value => /^[0-9a-f-]{36}\.json$/i.test(value))) {
    const item = JSON.parse(await readFile(join(directory, name), 'utf8'))
    if (item.folder === folder) result.push({ id: name.slice(0, -5),
      created_at: item.created_at, files: item.files.map(file => file.path) })
  }
  return result.sort((a, b) => b.created_at.localeCompare(a.created_at)).slice(0, 30)
}

async function restoreCheckpoint(userData, chatId, folder, checkpointId) {
  if (!/^[0-9a-f-]{36}$/i.test(checkpointId)) throw new Error('检查点编号无效')
  const path = join(checkpointFolder(userData, chatId), `${checkpointId}.json`)
  const item = JSON.parse(await readFile(path, 'utf8'))
  if (item.folder !== folder) throw new Error('检查点不属于当前项目')
  for (const file of item.files) {
    const full = await safeProjectPath(folder, file.path)
    if (file.after_sha256 === null) {
      try { await lstat(full); throw new Error(`${file.path} 已重新出现，无法自动恢复`) }
      catch (error) { if (error.code !== 'ENOENT') throw error }
    } else {
      const info = await lstat(full)
      if (!info.isFile() || info.isSymbolicLink()
          || digest(await readFile(full, 'utf8')) !== file.after_sha256) {
        throw new Error(`${file.path} 已发生变化，无法自动恢复`)
      }
    }
  }
  for (const file of item.files) {
    const full = await safeProjectPath(folder, file.path)
    if (file.before === null) await unlink(full)
    else await writeFile(full, file.before, 'utf8')
  }
  await unlink(path)
  return { restored: item.files.map(file => file.path) }
}

module.exports = { listProjectPaths, snapshotProject, safeProjectPath, previewChanges,
  applyChanges, listCheckpoints, restoreCheckpoint, digest }
