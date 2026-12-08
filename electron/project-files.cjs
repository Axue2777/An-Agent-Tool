const { resolve, relative, isAbsolute, sep } = require('node:path')

const INVALID = /[<>:"|?*\/\\\u0000-\u001f]/
const DEVICE = /^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(?:\.|$)/i

// 清单来自模型生成物，主进程重新验证，避免路径穿越工作文件夹。
function validPart(part) {
  return typeof part === 'string' && part.length > 0 && part.length <= 100
    && part.toLowerCase() !== '.git'
    && part !== '.' && part !== '..' && !part.endsWith('.') && !part.endsWith(' ')
    && !INVALID.test(part) && !DEVICE.test(part)
}

function validProjectManifest(data) {
  if (!data || typeof data !== 'object' || Array.isArray(data)
      || !validPart(data.project_name) || !Array.isArray(data.files)
      || data.files.length < 2 || data.files.length > 200) return false
  const names = new Set()
  let bytes = 0
  for (const file of data.files) {
    if (!file || typeof file !== 'object' || Array.isArray(file)
        || typeof file.path !== 'string' || file.path.length > 240
        || typeof file.content !== 'string'
        || !file.path.split('/').every(validPart)) return false
    const key = file.path.toLowerCase()
    if (names.has(key)) return false
    if ([...names].some(other => key.startsWith(other + '/') || other.startsWith(key + '/'))) return false
    names.add(key)
    const length = Buffer.byteLength(file.content, 'utf8')
    if (length > 100000) return false
    bytes += length
    if (bytes > 2000000) return false
  }
  return true
}

function validChangeManifest(data, limits = { maxFiles: 20, maxBytes: 300000 }) {
  if (!data || !validPart(data.project_name) || !Array.isArray(data.files)
      || data.files.length < 1 || data.files.length > limits.maxFiles) return false
  const names = new Set()
  let bytes = 0
  for (const file of data.files) {
    if (!file || typeof file.path !== 'string' || file.path.length > 240
        || !file.path.split('/').every(validPart)
        || (file.content !== null && typeof file.content !== 'string')
        || (file.content !== null && Buffer.byteLength(file.content) > 100000)
        || (file.content === null && file.before_sha256 === null)
        || (file.before_sha256 !== null
          && (typeof file.before_sha256 !== 'string'
            || !/^[0-9a-f]{64}$/.test(file.before_sha256)))) return false
    const key = file.path.toLowerCase()
    if (names.has(key)) return false
    if ([...names].some(other => key.startsWith(other + '/') || other.startsWith(key + '/'))) return false
    names.add(key)
    bytes += file.content === null ? 0 : Buffer.byteLength(file.content)
    if (bytes > limits.maxBytes) return false
  }
  return true
}

function projectFilePath(root, projectName, filePath) {
  const folder = resolve(root, projectName)
  const target = resolve(folder, ...filePath.split('/'))
  const part = relative(folder, target)
  if (!part || part === '..' || part.startsWith('..' + sep) || isAbsolute(part)) {
    throw new Error('项目文件路径越界')
  }
  return target
}

module.exports = { validPart, validProjectManifest, validChangeManifest, projectFilePath }
