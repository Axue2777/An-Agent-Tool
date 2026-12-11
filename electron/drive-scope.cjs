const { win32 } = require('node:path')

// 仅在聊天未绑定项目时，把用户给出的完整 Windows 路径转换成允许磁盘内的相对路径。
function driveActionArgs(root, args) {
  const scopedPath = (value, allowRoot = false) => {
    if (typeof value !== 'string') return value
    // 拒绝显式上级路径；路径库会将 D:\\..\\x 折叠成 D:\\x，先阻断以免误操作。
    if (value.split(/[\\/]/).includes('..')) throw new Error('路径不能包含上级目录')
    if (!win32.isAbsolute(value)) {
      if (/^[a-z]:/i.test(value)) throw new Error('路径须使用完整盘符或相对路径')
      return value
    }
    const part = win32.relative(root, value)
    if (!part && allowRoot) return '.'
    if (!part || part === '..' || part.startsWith('..\\') || win32.isAbsolute(part)) {
      throw new Error(`路径不在允许磁盘 ${root} 内`)
    }
    return part.split('\\').join('/')
  }
  const normalized = { ...args, path: scopedPath(args.path, ['list', 'search'].includes(args.operation)) }
  if (args.destination !== undefined) normalized.destination = scopedPath(args.destination)
  return normalized
}

module.exports = { driveActionArgs }
