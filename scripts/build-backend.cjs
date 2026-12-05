const { spawnSync } = require('node:child_process')
const { mkdirSync } = require('node:fs')
const { join, resolve } = require('node:path')

// 单独构建 Go 服务，安装包只收 exe，不复制用户数据或源码目录。
const root = resolve(__dirname, '..')
const output = join(root, 'dist', 'agent-backend')
mkdirSync(output, { recursive: true })
const result = spawnSync('go', ['build', '-o', join(output, 'agent-backend.exe'), '.'], {
  cwd: join(root, 'backend-go'),
  stdio: 'inherit',
  windowsHide: true,
})
if (result.error) {
  console.error('无法启动 Go 编译器：', result.error.message)
  process.exitCode = 1
} else {
  process.exitCode = result.status ?? 1
}
