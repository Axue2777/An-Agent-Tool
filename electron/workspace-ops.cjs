const { readdir, lstat, readFile, writeFile, mkdir, rename, cp, open } = require('node:fs/promises')
const { resolve, relative, isAbsolute, sep, dirname, basename, join } = require('node:path')
const { randomUUID, createHash } = require('node:crypto')
const { validPart } = require('./project-files.cjs')
const { isTextCandidate, decodeTextBytes } = require('./text-files.cjs')

const hash = bytes => createHash('sha256').update(bytes).digest('hex')

function relativeParts(value, allowRoot = false) {
  if (allowRoot && value === '.') return []
  if (typeof value !== 'string' || value.length > 500) throw new Error('文件路径无效')
  const parts = value.split('/')
  if (!parts.every(validPart) || parts.some(part => part.toLowerCase() === '.agent-trash')) {
    throw new Error('路径必须位于工作文件夹内，且不能包含上级目录')
  }
  return parts
}

// 每个已存在的路径段都拒绝符号链接和 junction，阻止重定向到工作文件夹外。
async function checkedPath(root, value, allowRoot = false) {
  const parts = relativeParts(value, allowRoot)
  const target = resolve(root, ...parts)
  const part = relative(root, target)
  if (parts.length && (!part || part === '..' || part.startsWith('..' + sep) || isAbsolute(part))) {
    throw new Error('文件路径越界')
  }
  let cursor = root
  for (const segment of parts) {
    cursor = join(cursor, segment)
    try {
      const info = await lstat(cursor)
      if (info.isSymbolicLink()) throw new Error('不能操作链接或目录联接')
    } catch (error) { if (error.code !== 'ENOENT') throw error }
  }
  return target
}

async function existingInfo(path) {
  try { return await lstat(path) }
  catch (error) { if (error.code === 'ENOENT') return null; throw error }
}

// 复制目录前统计体积，拒绝链接，并给大目录设上限。
async function checkCopySize(path, count = { files: 0, bytes: 0 }) {
  const info = await lstat(path)
  if (info.isSymbolicLink()) throw new Error('文件夹含有链接，拒绝复制')
  count.files++
  if (count.files > 500) throw new Error('复制目录不能超过 500 项')
  if (info.isFile()) count.bytes += info.size
  else if (info.isDirectory()) {
    for (const name of await readdir(path)) await checkCopySize(join(path, name), count)
  } else throw new Error('只能复制普通文件和目录')
  if (count.bytes > 30_000_000) throw new Error('复制内容不能超过 30 MB')
  return count
}

async function executeWorkspaceAction(root, args, artifactBytes) {
  const operation = args.operation
  const path = await checkedPath(root, args.path, operation === 'list' || operation === 'search')
  const info = await existingInfo(path)
  if (operation === 'search') {
    if (!info?.isDirectory()) throw new Error('搜索目录不存在')
    if (typeof args.query !== 'string' || !args.query.trim() || args.query.length > 120) {
      throw new Error('搜索文字须为 1 到 120 个字符')
    }
    const skipped = new Set(['.git', '.venv', 'venv', 'node_modules', 'dist', 'release',
      'build', '.agent-trash', '__pycache__'])
    const matches = []
    let checked = 0
    let checkedBytes = 0
    let visited = 0
    let truncated = false
    const needle = args.query.toLocaleLowerCase()
    // 只扫描普通文本文件，限制目录规模与单文件大小；返回行号便于继续逐段 read。
    async function walk(directory) {
      if (checked >= 5000 || checkedBytes >= 240 * 1024 * 1024 || matches.length >= 60
          || visited >= 30000) { truncated = true; return }
      let entries
      try { entries = await readdir(directory, { withFileTypes: true }) }
      catch (error) {
        if (['EACCES', 'EPERM', 'ENOENT', 'ENOTDIR'].includes(error.code)) { truncated = true; return }
        throw error
      }
      for (const entry of entries) {
        if (++visited > 30000) { truncated = true; return }
        if (checked >= 5000 || checkedBytes >= 240 * 1024 * 1024 || matches.length >= 60) {
          truncated = true; return
        }
        if (skipped.has(entry.name.toLowerCase())) continue
        const child = join(directory, entry.name)
        if (entry.isDirectory()) { await walk(child); continue }
        if (!entry.isFile()) continue
        if (!isTextCandidate(entry.name)) continue
        checked += 1
        let file
        try { file = await lstat(child) }
        catch (error) {
          if (['EACCES', 'EPERM', 'ENOENT'].includes(error.code)) { truncated = true; continue }
          throw error
        }
        if (file.size > 1_000_000) continue
        if (checkedBytes + file.size > 240 * 1024 * 1024) { truncated = true; return }
        checkedBytes += file.size
        let raw
        try { raw = await readFile(child) }
        catch (error) {
          if (['EACCES', 'EPERM', 'ENOENT'].includes(error.code)) { truncated = true; continue }
          throw error
        }
        const decoded = decodeTextBytes(raw)
        if (!decoded) continue
        const lines = decoded.content.split(/\r?\n/)
        for (let index = 0; index < lines.length; index++) {
          if (!lines[index].toLocaleLowerCase().includes(needle)) continue
          matches.push({ path: relative(root, child).split(sep).join('/'),
            line: index + 1, preview: lines[index].slice(0, 240) })
          if (matches.length >= 60) { truncated = true; break }
        }
        if (truncated) return
      }
    }
    await walk(path)
    return { path: args.path, query: args.query, checked_files: checked,
      checked_bytes: checkedBytes, matches, truncated }
  }
  if (operation === 'list') {
    if (!info?.isDirectory()) throw new Error('目录不存在')
    const entries = await readdir(path, { withFileTypes: true })
    return { path: args.path, entries: entries.slice(0, 200).map(item => ({
      name: item.name, type: item.isDirectory() ? 'directory'
        : item.isFile() ? 'file' : 'link-or-other',
    })), truncated: entries.length > 200 }
  }
  if (operation === 'read') {
    if (!info?.isFile() || info.size > 240 * 1024 * 1024) {
      throw new Error('只能分段读取不超过 240 MB 的普通文件')
    }
    if (!Number.isInteger(args.offset ?? 0) || (args.offset ?? 0) < 0) {
      throw new Error('读取偏移量无效')
    }
    // 大文件只读取本次需要的一小段，不把 240 MB 一次装入内存或发送给模型。
    if (info.size > 5_000_000) {
      const offset = args.offset || 0
      if (offset > info.size) throw new Error('读取偏移量超出文件大小')
      const handle = await open(path, 'r')
      let bytesRead, bytes
      try {
        bytes = Buffer.alloc(Math.min(8000, info.size - offset))
        ;({ bytesRead } = await handle.read(bytes, 0, bytes.length, offset))
      } finally { await handle.close() }
      bytes = bytes.subarray(0, bytesRead)
      let content, encoding = 'utf-8', consumed = bytesRead
      for (let trim = 0; trim <= 3; trim++) {
        if (bytesRead - trim <= 0) break
        try {
          const decoded = decodeTextBytes(bytes.subarray(0, bytesRead - trim), { legacy: false })
          if (!decoded) continue
          content = decoded.content
          encoding = decoded.encoding
          consumed = bytesRead - trim
          break
        } catch { /* 末尾可能截断了 UTF-8 字符，最多回退 3 字节 */ }
      }
      if (content === undefined) {
        content = bytes.toString('base64')
        encoding = 'base64'
      }
      return { path: args.path, encoding, content,
        next_offset: offset + consumed < info.size ? offset + consumed : null,
        offset_unit: 'byte', size: info.size, sha256: null,
        note: '大文件按字节分段读取；不能直接用 write 覆盖，请缩小改动范围。' }
    }
    const bytes = await readFile(path)
    let content, encoding, chunkSize
    const decoded = decodeTextBytes(bytes)
    if (decoded) {
      content = decoded.content
      encoding = decoded.encoding; chunkSize = 8000
    } else {
      content = bytes.toString('base64')
      encoding = 'base64'; chunkSize = 4000
    }
    const offset = args.offset || 0
    return { path: args.path, encoding, content: content.slice(offset, offset + chunkSize),
      next_offset: offset + chunkSize < content.length ? offset + chunkSize : null,
      size: bytes.length, sha256: hash(bytes) }
  }
  if (operation === 'write') {
    if (info && (!info.isFile() || info.size > 500_000)) throw new Error('只能修改不超过 500 KB 的普通文件')
    const old = info ? await readFile(path) : null
    if ((old ? hash(old) : null) !== args.expected_sha256) {
      throw new Error('文件已变化，请重新读取后再修改')
    }
    const parent = await checkedPath(root, args.path.split('/').slice(0, -1).join('/') || '.', true)
    if (!(await existingInfo(parent))?.isDirectory()) throw new Error('请先创建目标文件夹')
    const bytes = Buffer.from(args.content, 'utf8')
    if (old === null) await writeFile(path, bytes, { flag: 'wx' })
    else {
      const temp = `${path}.agent-${randomUUID()}.tmp`
      await writeFile(temp, bytes, { flag: 'wx' })
      try { await rename(temp, path) }
      finally { const { unlink } = require('node:fs/promises'); await unlink(temp).catch(() => {}) }
    }
    return { path: args.path, action: old === null ? 'created' : 'updated',
      sha256: hash(bytes), previous_sha256: old === null ? null : hash(old) }
  }
  if (operation === 'mkdir') {
    if (info) throw new Error('目标已存在')
    const parent = await checkedPath(root, args.path.split('/').slice(0, -1).join('/') || '.', true)
    if (!(await existingInfo(parent))?.isDirectory()) throw new Error('请先创建上级目录')
    await mkdir(path)
    return { path: args.path, action: 'directory_created' }
  }
  if (operation === 'save_artifact') {
    if (info) throw new Error('目标已存在')
    const parent = await checkedPath(root, args.path.split('/').slice(0, -1).join('/') || '.', true)
    if (!(await existingInfo(parent))?.isDirectory()) throw new Error('请先创建目标文件夹')
    const bytes = await artifactBytes(args.artifact_url)
    await writeFile(path, bytes, { flag: 'wx' })
    return { path: args.path, action: 'artifact_saved', size: bytes.length,
      artifact_url: args.artifact_url }
  }
  if (!info) throw new Error('源文件或文件夹不存在')
  if (operation === 'delete') {
    const trash = join(root, '.agent-trash')
    const trashInfo = await existingInfo(trash)
    if (trashInfo && (!trashInfo.isDirectory() || trashInfo.isSymbolicLink())) {
      throw new Error('回收目录不是普通目录')
    }
    if (!trashInfo) await mkdir(trash)
    if (!(await lstat(trash)).isDirectory() || (await lstat(trash)).isSymbolicLink()) {
      throw new Error('回收目录不安全')
    }
    const destination = join(trash, `${randomUUID()}-${basename(path)}`)
    await rename(path, destination)
    return { path: args.path, action: 'moved_to_trash',
      recover_path: relative(root, destination).split(sep).join('/') }
  }
  if (operation === 'move' || operation === 'copy') {
    const target = await checkedPath(root, args.destination)
    if (await existingInfo(target)) throw new Error('目标已存在')
    const parent = await checkedPath(root, args.destination.split('/').slice(0, -1).join('/') || '.', true)
    if (!(await existingInfo(parent))?.isDirectory()) throw new Error('请先创建目标文件夹')
    if (info.isDirectory() && target.startsWith(path + sep)) throw new Error('不能把文件夹放进自身')
    if (operation === 'move') await rename(path, target)
    else {
      await checkCopySize(path)
      await cp(path, target, { recursive: info.isDirectory(), errorOnExist: true,
        force: false, filter: async source => {
          const child = await lstat(source)
          if (child.isSymbolicLink()) throw new Error('文件夹含有链接，拒绝复制')
          return true
        } })
    }
    return { path: args.path, destination: args.destination, action: operation }
  }
  throw new Error('不支持的文件操作')
}

module.exports = { checkedPath, executeWorkspaceAction }
