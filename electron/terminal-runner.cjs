const { spawn, execFileSync } = require('node:child_process')
const { lstat } = require('node:fs/promises')
const { existsSync } = require('node:fs')
const { join } = require('node:path')
const { checkedPath } = require('./workspace-ops.cjs')

const MAX_OUTPUT = 16000

// 命令输出会进入聊天记录和模型上下文；不向子进程继承 API 密钥等凭据。
function commandEnvironment(source = process.env) {
  const result = {}
  for (const [name, value] of Object.entries(source)) {
    if (!/(?:API[_-]?KEY|TOKEN|SECRET|PASSWORD|CREDENTIAL|AUTH)/i.test(name)) {
      result[name] = value
    }
  }
  return result
}

function createTerminalRunner() {
  const jobs = new Map()
  function stopChild(child) {
    if (!child?.pid || child.exitCode !== null) return
    if (process.platform === 'win32') {
      const taskkill = join(process.env.SystemRoot || 'C:\\Windows', 'System32', 'taskkill.exe')
      try { execFileSync(taskkill, ['/PID', String(child.pid), '/T', '/F'],
        { windowsHide: true, stdio: 'ignore', timeout: 5000 }) }
      catch { child.kill() }
    } else child.kill()
  }
  function cancel(taskId) {
    const child = jobs.get(taskId)
    if (!child) return false
    stopChild(child)
    return true
  }
  function stopAll() {
    for (const child of jobs.values()) stopChild(child)
    jobs.clear()
  }
  async function execute(root, args, taskId) {
    if (typeof args.command !== 'string' || !args.command.trim()
        || args.command.length > 2000 || args.command.includes('\0')) {
      throw new Error('终端命令必须为 1 到 2000 字符')
    }
    if (!Number.isInteger(args.timeout_seconds) || args.timeout_seconds < 1
        || args.timeout_seconds > 180) throw new Error('命令超时须为 1 到 180 秒')
    if (jobs.has(taskId) || jobs.size >= 2) throw new Error('当前运行的终端任务过多')
    const directory = await checkedPath(root, args.path, true)
    if (!(await lstat(directory)).isDirectory()) throw new Error('命令工作目录不存在')
    const exe = join(process.env.SystemRoot || 'C:\\Windows',
      'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe')
    if (!existsSync(exe)) throw new Error('未找到 Windows PowerShell')
    const child = spawn(exe, ['-NoProfile', '-NonInteractive', '-Command', args.command], {
      cwd: directory, shell: false, windowsHide: true,
      env: commandEnvironment(), stdio: ['ignore', 'pipe', 'pipe'],
    })
    jobs.set(taskId, child)
    let output = ''
    let timer
    const append = chunk => { output = (output + chunk.toString('utf8')).slice(-MAX_OUTPUT) }
    child.stdout.on('data', append)
    child.stderr.on('data', append)
    try {
      const closed = new Promise((resolveResult, reject) => {
        child.once('error', reject)
        child.once('close', (code, signal) => resolveResult({ code, signal }))
      })
      const outcome = await Promise.race([
        closed.then(exit => ({ exit })),
        new Promise(resolveResult => { timer = setTimeout(() =>
          resolveResult({ timedOut: true }), args.timeout_seconds * 1000) }),
      ])
      if (outcome.timedOut) stopChild(child)
      return { action: 'terminal', path: args.path, command: args.command,
        exit_code: outcome.exit?.code ?? null, timed_out: !!outcome.timedOut,
        output }
    } finally {
      clearTimeout(timer)
      if (jobs.get(taskId) === child) jobs.delete(taskId)
    }
  }
  return { execute, cancel, stopAll }
}

module.exports = { createTerminalRunner, commandEnvironment }
