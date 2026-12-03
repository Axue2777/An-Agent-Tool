const { spawn } = require('node:child_process')
const { mkdtemp, mkdir, writeFile, rm } = require('node:fs/promises')
const { join, dirname, resolve, sep } = require('node:path')
const { tmpdir } = require('node:os')
const { randomUUID } = require('node:crypto')

function run(executable, args, timeout = 90000) {
  return new Promise((resolveResult, reject) => {
    const child = spawn(executable, args, { windowsHide: true, shell: false })
    let output = ''
    let timedOut = false
    const timer = setTimeout(() => { timedOut = true; child.kill() }, timeout)
    for (const stream of [child.stdout, child.stderr]) {
      stream.on('data', chunk => { output = (output + chunk.toString('utf8')).slice(-64000) })
    }
    child.on('error', error => { clearTimeout(timer); reject(error) })
    child.on('close', code => { clearTimeout(timer); resolveResult({ code, output, timedOut }) })
  })
}

function selectCheck(files) {
  const names = new Set(files.map(file => file.path))
  if (names.has('pyproject.toml') || names.has('requirements.txt')
      || files.some(file => file.path.endsWith('.py'))) {
    const hasTests = !names.has('requirements.txt') && !names.has('pyproject.toml')
      && files.some(file => /(^|\/)(test_[^/]+\.py|[^/]+_test\.py)$/.test(file.path))
    return { image: 'python:3.11-alpine', kind: hasTests ? 'tests' : 'syntax',
      command: hasTests
        ? 'python -m compileall -q . && python -m unittest discover -v'
        : 'python -m compileall -q .' }
  }
  if (names.has('package.json')) {
    const pkg = JSON.parse(files.find(file => file.path === 'package.json').content)
    const dependencies = { ...pkg.dependencies, ...pkg.devDependencies }
    const canRunTests = !!pkg.scripts?.test && !Object.keys(dependencies).length
    return { image: 'node:22-alpine', kind: canRunTests ? 'tests' : 'syntax',
      command: canRunTests ? 'npm test'
        : 'find . -type f \\( -name "*.js" -o -name "*.mjs" -o -name "*.cjs" \\) -exec node --check {} \\;' }
  }
  throw new Error('暂未识别到可检查的 Python 或 Node 项目')
}

// 动态测试只在 Docker 容器里运行：无网络、只读宿主绑定、限额和超时。
async function runProjectChecks(snapshot) {
  const { image, command, kind } = selectCheck(snapshot.files)
  let available
  try { available = await run('docker', ['info', '--format', '{{.ServerVersion}}'], 15000) }
  catch { throw new Error('未检测到 Docker。请安装 Docker Desktop 并启动后重试。') }
  if (available.code !== 0) throw new Error('Docker 已安装但服务未启动，请先启动 Docker Desktop。')
  available = await run('docker', ['image', 'inspect', image], 15000)
  if (available.code !== 0) throw new Error(`缺少隔离测试镜像 ${image}；请先运行 docker pull ${image}`)
  const temp = await mkdtemp(join(tmpdir(), 'agent-project-check-'))
  if (!resolve(temp).startsWith(resolve(tmpdir()) + sep)) throw new Error('临时目录位置无效')
  const container = `agent-check-${randomUUID()}`
  try {
    for (const file of snapshot.files) {
      const path = join(temp, ...file.path.split('/'))
      await mkdir(dirname(path), { recursive: true })
      await writeFile(path, file.content, { encoding: 'utf8', flag: 'wx' })
    }
    const result = await run('docker', ['run', '--rm', '--pull', 'never', '--name', container,
      '--network', 'none', '--read-only', '--cap-drop', 'ALL',
      '--security-opt', 'no-new-privileges', '--pids-limit', '64',
      '--memory', '512m', '--cpus', '1', '--user', '1000:1000',
      '--tmpfs', '/tmp:uid=1000,gid=1000', '--tmpfs', '/work:uid=1000,gid=1000',
      '--mount', `type=bind,source=${temp},target=/src,readonly`,
      image, 'sh', '-lc', `cp -a /src/. /work && cd /work && ${command}`], 90000)
    if (result.timedOut) {
      await run('docker', ['rm', '-f', container], 15000).catch(() => {})
    }
    const noTests = kind === 'tests' && /Ran 0 tests\b/.test(result.output)
    return { passed: result.code === 0 && !result.timedOut && !noTests,
      check_kind: kind, timed_out: result.timedOut, image, command,
      output: (result.output || (kind === 'syntax' ? '语法检查完成；此项目未运行自动化测试。' : ''))
        + (noTests ? '\n没有发现测试文件，不能报告测试通过。' : '') }
  } finally { await rm(temp, { recursive: true, force: true }) }
}

module.exports = { selectCheck, runProjectChecks }
