const { spawn, execFileSync } = require('node:child_process')
const { readFile, lstat, access } = require('node:fs/promises')
const { existsSync } = require('node:fs')
const { join, dirname, basename, resolve, relative, isAbsolute } = require('node:path')
const { createHash } = require('node:crypto')
const { checkedPath } = require('./workspace-ops.cjs')
const { validPart } = require('./project-files.cjs')

const digest = value => createHash('sha256').update(value).digest('hex')
const MAX_LOG = 16000

function locateBinary(name) {
  const where = join(process.env.SystemRoot || 'C:\\Windows', 'System32', 'where.exe')
  let result
  try {
    result = execFileSync(where, [name], { encoding: 'utf8', windowsHide: true,
      cwd: process.resourcesPath || process.cwd(), timeout: 5000 })
  } catch { throw new Error(`未找到 ${name}，请先安装相应运行环境`) }
  const choices = result.split(/\r?\n/).map(line => line.trim()).filter(path => path && existsSync(path))
  const path = choices.find(item => !item.toLowerCase().includes('\\windowsapps\\')) || choices[0]
  if (!path) throw new Error(`未找到 ${name}，请先安装相应运行环境`)
  return resolve(path.trim())
}

function runtimeBinaries(runtime) {
  if (runtime === 'python') return { python: locateBinary('python.exe') }
  const node = locateBinary('node.exe')
  const npmCli = join(dirname(node), 'node_modules', 'npm', 'bin', 'npm-cli.js')
  if (!existsSync(npmCli)) throw new Error('未找到 npm，请安装 Node.js 完整版')
  return { node, npmCli }
}

// 只从固定的运行方式选命令；模型不能提供任意 shell 文本。
async function prepareProjectRun(root, args, binaries = null) {
  if (!['node', 'python'].includes(args.runtime)
      || !['install', 'start', 'test', 'status', 'stop'].includes(args.run_action)) {
    throw new Error('项目运行参数无效')
  }
  if (args.runtime === 'python' && args.run_action === 'install') {
    throw new Error('Python 依赖安装暂不支持自动执行')
  }
  const directory = await checkedPath(root, args.path, true)
  if (!(await lstat(directory)).isDirectory()) throw new Error('项目目录不存在')
  const plan = { directory, relativePath: args.path, runtime: args.runtime,
    action: args.run_action, display: '', script: '', fingerprint: null }
  if (['status', 'stop'].includes(args.run_action)) return plan
  const bins = binaries || runtimeBinaries(args.runtime)
  if (args.runtime === 'node') {
    const manifestPath = await checkedPath(root,
      args.path === '.' ? 'package.json' : `${args.path}/package.json`)
    const raw = await readFile(manifestPath)
    if (raw.length > 100000) throw new Error('package.json 过大')
    let manifest
    try { manifest = JSON.parse(raw.toString('utf8')) }
    catch { throw new Error('package.json 格式错误') }
    plan.fingerprint = { path: manifestPath, sha256: digest(raw) }
    if (args.run_action === 'install') {
      const lock = join(directory, 'package-lock.json')
      const hasLock = await access(lock).then(() => true, () => false)
      plan.executable = bins.node
      plan.argv = [bins.npmCli, hasLock ? 'ci' : 'install', '--ignore-scripts', '--no-audit', '--no-fund']
      plan.display = `npm ${hasLock ? 'ci' : 'install'} --ignore-scripts --no-audit --no-fund`
    } else {
      const scriptName = args.run_action === 'test' ? 'test'
        : manifest.scripts?.dev ? 'dev' : 'start'
      const script = manifest.scripts?.[scriptName]
      if (typeof script !== 'string' || !script.trim() || script.length > 1000) {
        throw new Error(`package.json 缺少可运行的 ${scriptName} 脚本`)
      }
      plan.script = script
      plan.executable = bins.node
      plan.argv = [bins.npmCli, 'run', scriptName]
      plan.display = `npm run ${scriptName}`
    }
  } else {
    plan.executable = bins.python
    if (args.run_action === 'start') {
      if (!validPart(args.entry) || !args.entry.endsWith('.py')) {
        throw new Error('Python 启动文件须为项目目录中的 .py 文件')
      }
      const entryPath = await checkedPath(root,
        args.path === '.' ? args.entry : `${args.path}/${args.entry}`)
      const info = await lstat(entryPath)
      if (!info.isFile() || info.size > 500000) throw new Error('Python 启动文件无效或过大')
      plan.fingerprint = { path: entryPath, sha256: digest(await readFile(entryPath)) }
      plan.argv = [entryPath]
      plan.display = `python ${args.entry}`
    } else {
      plan.argv = ['-m', 'unittest', 'discover', '-v']
      plan.display = 'python -m unittest discover -v'
    }
  }
  return plan
}

function createProjectRunner() {
  const running = new Map()
  const jobs = new Set()
  const keyOf = plan => plan.directory.toLowerCase()

  function stopChild(child) {
    if (!child?.pid || child.exitCode !== null) return
    if (process.platform === 'win32') {
      const taskkill = join(process.env.SystemRoot || 'C:\\Windows', 'System32', 'taskkill.exe')
      try { execFileSync(taskkill, ['/PID', String(child.pid), '/T', '/F'],
        { windowsHide: true, stdio: 'ignore', timeout: 5000 }) }
      catch { child.kill() }
    } else child.kill()
  }

  function stopAll() {
    for (const entry of running.values()) stopChild(entry.child)
    for (const child of jobs) stopChild(child)
    running.clear()
    jobs.clear()
  }

  async function execute(root, args, plan) {
    const currentDirectory = await checkedPath(root, args.path, true)
    if (currentDirectory !== plan.directory) throw new Error('项目路径已变化')
    if (!(await lstat(currentDirectory)).isDirectory()) throw new Error('项目目录已变化')
    const key = keyOf(plan)
    const prior = running.get(key)
    if (plan.action === 'status') {
      return prior ? { action: 'status', running: true, pid: prior.child.pid,
        output: prior.output, url: prior.url } : { action: 'status', running: false }
    }
    if (plan.action === 'stop') {
      if (!prior) return { action: 'stop', running: false }
      stopChild(prior.child)
      running.delete(key)
      return { action: 'stop', running: false, output: prior.output }
    }
    if (prior) throw new Error('该项目已在运行，请先停止')
    if (plan.fingerprint) {
      const current = await readFile(plan.fingerprint.path)
      if (digest(current) !== plan.fingerprint.sha256) throw new Error('项目文件已变化，请重新确认')
    }
    if (plan.action === 'start' && running.size >= 2) throw new Error('最多同时运行两个项目')
    const child = spawn(plan.executable, plan.argv, {
      cwd: currentDirectory, shell: false, windowsHide: true,
      env: { ...process.env, BROWSER: 'none', HOST: '127.0.0.1' },
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    jobs.add(child)
    child.once('close', () => jobs.delete(child))
    const entry = { child, output: '', url: null }
    let signalUrl
    const urlSeen = new Promise(resolveResult => { signalUrl = resolveResult })
    const addOutput = chunk => {
      entry.output = (entry.output + chunk.toString('utf8')).slice(-MAX_LOG)
      const match = entry.output.match(/https?:\/\/(?:127\.0\.0\.1|localhost):\d+\/?/i)
      if (match && !entry.url) {
        entry.url = match[0].replace('localhost', '127.0.0.1')
        signalUrl()
      }
    }
    child.stdout.on('data', addOutput)
    child.stderr.on('data', addOutput)
    const closed = new Promise((resolveResult, reject) => {
      child.once('error', reject)
      child.once('close', (code, signal) => resolveResult({ code, signal }))
    })
    if (plan.action === 'start') {
      running.set(key, entry)
      child.once('close', () => { if (running.get(key) === entry) running.delete(key) })
      let timer
      const outcome = await Promise.race([
        closed.then(exit => ({ exit })),
        urlSeen.then(() => new Promise(resolveResult =>
          setTimeout(() => resolveResult({ urlSeen: true }), 500))),
        new Promise(resolveResult => { timer = setTimeout(() => resolveResult({ waiting: true }), 8000) }),
      ]).finally(() => clearTimeout(timer))
      if (outcome.exit) return { action: 'start', running: false,
        exit_code: outcome.exit.code, output: entry.output, command: plan.display }
      return { action: 'start', running: true, pid: child.pid,
        url: entry.url, output: entry.output, command: plan.display }
    }
    const timeout = plan.action === 'install' ? 240000 : 90000
    let timer
    const outcome = await Promise.race([
      closed.then(exit => ({ exit })),
      new Promise(resolveResult => { timer = setTimeout(() => resolveResult({ timedOut: true }), timeout) }),
    ]).finally(() => clearTimeout(timer))
    if (outcome.timedOut) stopChild(child)
    return { action: plan.action, running: false, command: plan.display,
      exit_code: outcome.exit?.code ?? null, timed_out: !!outcome.timedOut,
      output: entry.output }
  }
  // 只暴露本次由桌面端启动、且位于当前聊天工作区内的预览地址。
  function previewFor(root) {
    const base = resolve(root).toLowerCase()
    for (const [directory, entry] of running) {
      const rel = relative(base, directory)
      if ((!rel || (rel !== '..' && !rel.startsWith('..\\') && !rel.startsWith('../') && !isAbsolute(rel)))
          && entry.url && entry.child.exitCode === null) {
        return { url: entry.url, directory, pid: entry.child.pid }
      }
    }
    return null
  }
  return { execute, stopAll, previewFor }
}

module.exports = { prepareProjectRun, createProjectRunner }
