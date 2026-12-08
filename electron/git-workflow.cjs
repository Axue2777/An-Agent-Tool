const { promisify } = require('node:util')
const { execFile } = require('node:child_process')
const { realpath } = require('node:fs/promises')

const runFile = promisify(execFile)

async function git(folder, args) {
  try {
    const { stdout } = await runFile('git', ['-C', folder, ...args], {
      windowsHide: true, shell: false, timeout: 30000, maxBuffer: 300000,
    })
    return stdout.trim()
  } catch (error) {
    throw new Error(`读取 Git 状态失败：${String(error.stderr || error.message).slice(0, 500)}`)
  }
}

// 只读取用户选中的仓库根目录，不调用暂存、提交、推送等修改命令。
async function inspectRepository(folder) {
  const selected = await realpath(folder)
  const top = await realpath(await git(selected, ['rev-parse', '--show-toplevel']))
  if (top.toLowerCase() !== selected.toLowerCase()) {
    throw new Error('请在当前聊天选择 Git 仓库根目录')
  }
  const [branch, status, diffStat] = await Promise.all([
    git(selected, ['branch', '--show-current']),
    git(selected, ['status', '--short', '--untracked-files=normal']),
    git(selected, ['diff', '--stat', '--no-ext-diff']),
  ])
  return { branch: branch || '(分离 HEAD)', status: status.slice(0, 12000),
    diff_stat: diffStat.slice(0, 12000) }
}

async function showDiff(folder) {
  const selected = await realpath(folder)
  const top = await realpath(await git(selected, ['rev-parse', '--show-toplevel']))
  if (top.toLowerCase() !== selected.toLowerCase()) throw new Error('请在当前聊天选择 Git 仓库根目录')
  return (await git(selected, ['diff', '--no-ext-diff', '--', '.'])).slice(0, 120000)
}

module.exports = { inspectRepository, showDiff }
