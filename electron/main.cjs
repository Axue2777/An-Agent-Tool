
const { app, BrowserWindow, Menu, dialog, shell, ipcMain } = require('electron')
const { join, basename, extname, dirname, relative, parse } = require('node:path')
const { writeFile, readFile, realpath, stat, mkdir, access, unlink } = require('node:fs/promises')
const { createReadStream, createWriteStream } = require('node:fs')
const { existsSync } = require('node:fs')
const { pipeline } = require('node:stream/promises')
const { Readable } = require('node:stream')
const { randomUUID, createHash } = require('node:crypto')
const { createPolicy } = require('./security.cjs')
const { createBackend } = require('./backend.cjs')
const { validArtifactPath, validProjectPath, validChangePath, validFilename } = require('./local-files.cjs')
const { insideWorkspace } = require('./workspace-paths.cjs')
const { validProjectManifest, projectFilePath } = require('./project-files.cjs')
const { listProjectPaths, snapshotProject, previewChanges, applyChanges,
  listCheckpoints, restoreCheckpoint } = require('./project-workflow.cjs')
const { runProjectChecks } = require('./project-checks.cjs')
const { checkedPath, executeWorkspaceAction } = require('./workspace-ops.cjs')
const { prepareProjectRun, createProjectRunner } = require('./project-runner.cjs')
const { createTerminalRunner } = require('./terminal-runner.cjs')
const { createSession, readSession, reviewSession, applySession, discardSession } = require('./dev-workspace.cjs')
const { inspectRepository, showDiff } = require('./git-workflow.cjs')
const { findWorkspaces } = require('./workspace-discovery.cjs')
const { driveActionArgs } = require('./drive-scope.cjs')
const { updateProjectIndex, queryProjectIndex } = require('./project-index.cjs')
const { previewOrigin } = require('./preview-policy.cjs')
const { classifyAction, finalRating, needsApproval } = require('./permission-policy.cjs')

let backend = null
let quitting = false
let projectRunner = null
let terminalRunner = null

// 正常退出时清理本窗口自行启动的后端；外接开发服务不归它管理。
app.on('before-quit', () => {
  quitting = true
  projectRunner?.stopAll()
  terminalRunner?.stopAll()
  backend?.stop()
})

app.whenReady().then(async () => {
  // 移除 Electron 自带的 File / Edit / View / Window 菜单，让窗口只显示工作台界面。
  app.setName('Agent 工作台')
  Menu.setApplicationMenu(null)
  projectRunner = createProjectRunner()
  terminalRunner = createTerminalRunner()
  // 开发模式可连接外部 Vite；安装版直接启动 Go 后端并由它提供 Vue 页面。
  let address = app.isPackaged ? null : process.env.AGENT_FRONTEND_URL
  let backupToken = null
  let backendDataDir = null
  if (!address) {
    const executable = app.isPackaged
      ? join(process.resourcesPath, 'backend', 'agent-backend.exe')
      : join(__dirname, '..', 'dist', 'agent-backend', 'agent-backend.exe')
    const staticDir = app.isPackaged
      ? join(process.resourcesPath, 'frontend')
      : join(__dirname, '..', 'fronted', 'dist')
    const dataDir = app.isPackaged
      ? join(process.env.LOCALAPPDATA || app.getPath('userData'), 'AgentWorkspace')
      : join(__dirname, '..')
    backendDataDir = dataDir
    backupToken = randomUUID()
    backend = createBackend(executable, error => {
      if (quitting) return
      dialog.showErrorBox('后端停止运行', error.message)
      app.quit()
    }, { staticDir, dataDir, backupToken, desktopData: app.getPath('userData') })
    address = await backend.start()
  }

  // 页面只允许使用本机 HTTP 地址，不加载任意远程站点。
  const target = new URL(address)
  if (target.protocol !== 'http:' || target.hostname !== '127.0.0.1'
      || target.username || target.password) {
    throw new Error('桌面地址必须是 http://127.0.0.1:端口')
  }

  const win = new BrowserWindow({
    title: 'Agent 工作台 v0.1.6', width: 1200, height: 800,
    autoHideMenuBar: true,
    webPreferences: {
      nodeIntegration: false, contextIsolation: true, sandbox: true,
      preload: join(__dirname, 'preload.cjs'),
    },
  })
  win.setMenu(null)
  let projectPreview = null

  const { isTrusted, canCopy, externalLink } =
    createPolicy(target.origin, win.webContents)

  function requireCurrentWindow(event) {
    if (event.sender !== win.webContents || !isTrusted(event.sender.getURL())) {
      throw new Error('仅当前工作台窗口可操作本地文件')
    }
  }

  const workspaceConfig = join(app.getPath('userData'), 'workspace.json')
  const driveConfig = join(app.getPath('userData'), 'agent-drive.json')
  const projectConfig = join(app.getPath('userData'), 'projects.json')
  const themeConfig = join(app.getPath('userData'), 'theme.json')
  const permissionConfig = join(app.getPath('userData'), 'permissions.json')
  const permissionAssessments = new Map()
  const pickedFiles = new Map()
  const foundFolders = new Map()
  // 用户先指定一个磁盘；未配置时 Agent 无权跨磁盘自动寻找或新建项目。
  function availableDrives() {
    return 'CDEFGHIJKLMNOPQRSTUVWXYZ'.split('').filter(letter => existsSync(`${letter}:\\`))
  }
  async function allowedDrive() {
    try {
      const { letter } = JSON.parse(await readFile(driveConfig, 'utf8'))
      return availableDrives().includes(letter) ? `${letter}:\\` : null
    } catch { return null }
  }
  ipcMain.handle('get-agent-drive', async event => {
    requireCurrentWindow(event)
    return { drive: await allowedDrive(), available: availableDrives() }
  })
  ipcMain.handle('set-agent-drive', async (event, letter) => {
    requireCurrentWindow(event)
    if (!availableDrives().includes(letter)) throw new Error('所选磁盘不可用')
    await mkdir(app.getPath('userData'), { recursive: true })
    await writeFile(driveConfig, JSON.stringify({ letter }), 'utf8')
    foundFolders.clear()
    return { drive: `${letter}:\\`, available: availableDrives() }
  })
  async function permissionMode() {
    try {
      const value = JSON.parse(await readFile(permissionConfig, 'utf8'))
      return ['manual', 'ai', 'auto'].includes(value.mode) ? value.mode : 'manual'
    } catch { return 'manual' }
  }
  function actionFingerprint(chatId, taskId, root, args) {
    return createHash('sha256').update(JSON.stringify([chatId, taskId, root, args])).digest('hex')
  }
  async function consumeAssessment(chatId, taskId, root, args, assessmentId, approved) {
    const assessment = permissionAssessments.get(assessmentId)
    permissionAssessments.delete(assessmentId)
    if (!assessment || Date.now() - assessment.created > 120000 ||
        assessment.fingerprint !== actionFingerprint(chatId, taskId, root, args)) {
      throw new Error('权限评分已失效，请重新评估操作')
    }
    if ((assessment.rating.available === false ||
        needsApproval(await permissionMode(), assessment.rating.score)) && approved !== true) {
      throw new Error('本次操作需要用户确认')
    }
    return assessment.rating
  }
  async function readTheme() {
    try {
      const saved = JSON.parse(await readFile(themeConfig, 'utf8'))
      const colorKeys = ['canvas', 'sidebar', 'content', 'header', 'card', 'composer',
        'text', 'muted', 'accent', 'border']
      const colors = {}
      const opacities = {}
      for (const key of colorKeys) {
        const value = saved.colors?.[key]
        if (typeof value === 'string' && /^#[0-9a-f]{6}$/i.test(value)) colors[key] = value
        const alpha = saved.opacities?.[key]
        if (typeof alpha === 'number' && Number.isFinite(alpha) && alpha >= 0 && alpha <= 1) {
          opacities[key] = alpha
        }
      }
      if (saved.color && !colors.content && /^#[0-9a-f]{6}$/i.test(saved.color)) {
        colors.content = saved.color
      }
      return {
        color: /^#[0-9a-f]{6}$/i.test(saved.color) ? saved.color : '',
        colors,
        opacities,
        opacity: Number.isFinite(saved.opacity) ? Math.max(0, Math.min(1, saved.opacity)) : 0.35,
        imageType: ['png', 'jpg', 'webp'].includes(saved.imageType) ? saved.imageType : '',
      }
    } catch { return { color: '', colors: {}, opacities: {}, opacity: 0.35, imageType: '' } }
  }
  async function writeTheme(value) {
    await mkdir(app.getPath('userData'), { recursive: true })
    await writeFile(themeConfig, JSON.stringify(value), 'utf8')
  }
  async function workspaceRoot() {
    try {
      const saved = JSON.parse(await readFile(workspaceConfig, 'utf8'))
      const root = await realpath(saved.folder)
      if (!(await stat(root)).isDirectory()) throw new Error('工作文件夹不是目录')
      return root
    } catch { return null }
  }
  function checkedPurpose(value) {
    if (typeof value !== 'string' || !value.trim() || value.length > 300) {
      throw new Error('请先写明读取或保存文件的用途')
    }
    return value.trim()
  }
  async function artifactBytes(relativeUrl) {
    const response = await fetch(target.origin + relativeUrl, { redirect: 'error' })
    if (!response.ok) throw new Error(`读取成果失败：HTTP ${response.status}`)
    const reader = response.body.getReader()
    const chunks = []
    let size = 0
    try {
      while (true) {
        const { value, done } = await reader.read()
        if (done) break
        size += value.length
        if (size > 30 * 1024 * 1024) throw new Error('成果超过 30 MB')
        chunks.push(Buffer.from(value))
      }
    } finally { reader.releaseLock() }
    return Buffer.concat(chunks)
  }

  function checkedChatId(value) {
    if (typeof value !== 'string' || !/^[0-9a-f-]{36}$/i.test(value)) {
      throw new Error('当前聊天编号无效')
    }
    return value
  }
  async function projectFolder(chatId) {
    let selected
    try { selected = JSON.parse(await readFile(projectConfig, 'utf8'))[checkedChatId(chatId)] }
    catch { return null }
    if (!selected) return null
    // 新配置直接保存用户通过系统选择器选定的绝对目录；兼容旧版相对路径配置。
    let folder = null
    if (typeof selected.folder === 'string') {
      folder = await realpath(selected.folder).catch(() => null)
      if (!folder || folder !== selected.folder) return null
    } else {
      const root = await workspaceRoot()
      if (!root || selected.root !== root || typeof selected.relative !== 'string') return null
      folder = await realpath(join(root, selected.relative)).catch(() => null)
      if (!folder || !insideWorkspace(root, folder)) return null
    }
    if (!(await stat(folder)).isDirectory()) return null
    const scope = await allowedDrive()
    if (scope && folder !== scope && !insideWorkspace(scope, folder)) return null
    return folder
  }
  async function rememberProject(chatId, folder) {
    checkedChatId(chatId)
    let selections = {}
    try { selections = JSON.parse(await readFile(projectConfig, 'utf8')) }
    catch { /* 第一次使用时还没有配置 */ }
    selections[chatId] = { folder }
    await mkdir(app.getPath('userData'), { recursive: true })
    await writeFile(projectConfig, JSON.stringify(selections), 'utf8')
  }
  async function workingFolder(chatId) {
    const source = await projectFolder(chatId)
    if (!source) return null
    const session = await readSession(app.getPath('userData'), chatId, source)
    return session?.folder || source
  }
  async function loadProjectChanges(relativeUrl) {
    if (!validChangePath(relativeUrl)) throw new Error('项目改动地址无效')
    const response = await fetch(target.origin + relativeUrl, { redirect: 'error' })
    if (!response.ok) throw new Error(`读取改动失败：HTTP ${response.status}`)
    const raw = await response.text()
    if (Buffer.byteLength(raw) > 500000) throw new Error('改动清单过大')
    return JSON.parse(raw)
  }

  ipcMain.handle('get-permission-mode', async event => {
    requireCurrentWindow(event)
    return { mode: await permissionMode() }
  })
  ipcMain.handle('set-permission-mode', async (event, mode) => {
    requireCurrentWindow(event)
    if (!['manual', 'ai', 'auto'].includes(mode)) throw new Error('权限模式无效')
    await mkdir(app.getPath('userData'), { recursive: true })
    await writeFile(permissionConfig, JSON.stringify({ mode }), 'utf8')
    permissionAssessments.clear()
    return { mode }
  })
  // 主题配置与图片存于安装版的用户数据目录，端口变化或重开窗口不会丢失。
  ipcMain.handle('get-theme', async event => {
    requireCurrentWindow(event)
    const theme = await readTheme()
    let image = ''
    if (theme.imageType) {
      try {
        const bytes = await readFile(join(app.getPath('userData'), `theme-background.${theme.imageType}`))
        const mime = theme.imageType === 'jpg' ? 'jpeg' : theme.imageType
        image = `data:image/${mime};base64,${bytes.toString('base64')}`
      } catch { /* 图片被手动删除时仍可使用颜色 */ }
    }
    return { ...theme, image }
  })
  ipcMain.handle('save-theme', async (event, palette, opacity, colorOpacities = {}) => {
    requireCurrentWindow(event)
    const colors = typeof palette === 'string' ? { content: palette } : palette
    const colorKeys = ['canvas', 'sidebar', 'content', 'header', 'card', 'composer',
      'text', 'muted', 'accent', 'border']
    if (!colors || typeof colors !== 'object' || Array.isArray(colors)
        || Object.keys(colors).some(key => !colorKeys.includes(key)
          || (colors[key] !== '' && !/^#[0-9a-f]{6}$/i.test(colors[key])))) {
      throw new Error('主题颜色无效')
    }
    if (typeof opacity !== 'number' || !Number.isFinite(opacity) || opacity < 0 || opacity > 1) {
      throw new Error('图片透明度无效')
    }
    if (!colorOpacities || typeof colorOpacities !== 'object' || Array.isArray(colorOpacities)
        || Object.keys(colorOpacities).some(key => !colorKeys.includes(key)
          || typeof colorOpacities[key] !== 'number' || !Number.isFinite(colorOpacities[key])
          || colorOpacities[key] < 0 || colorOpacities[key] > 1)) {
      throw new Error('区域颜色透明度无效')
    }
    const theme = { ...await readTheme(), color: colors.content || '', colors,
      opacities: colorOpacities, opacity }
    await writeTheme(theme)
    return theme
  })
  ipcMain.handle('choose-theme-image', async event => {
    requireCurrentWindow(event)
    const picked = await dialog.showOpenDialog(win, {
      title: '选择背景照片', properties: ['openFile'],
      filters: [{ name: '图片', extensions: ['png', 'jpg', 'jpeg', 'webp'] }],
    })
    if (picked.canceled || !picked.filePaths.length) return { canceled: true }
    const source = picked.filePaths[0]
    const size = await stat(source)
    if (!size.isFile() || size.size > 10_000_000) throw new Error('请选择不超过 10 MB 的图片')
    const suffix = extname(source).toLowerCase()
    if (!['.png', '.jpg', '.jpeg', '.webp'].includes(suffix)) throw new Error('图片格式无效')
    const imageType = suffix === '.jpeg' ? 'jpg' : suffix.slice(1)
    await mkdir(app.getPath('userData'), { recursive: true })
    const bytes = await readFile(source)
    await writeFile(join(app.getPath('userData'), `theme-background.${imageType}`), bytes)
    const theme = { ...await readTheme(), imageType }
    await writeTheme(theme)
    const mime = imageType === 'jpg' ? 'jpeg' : imageType
    return { canceled: false, image: `data:image/${mime};base64,${bytes.toString('base64')}` }
  })
  ipcMain.handle('clear-theme-image', async event => {
    requireCurrentWindow(event)
    const theme = { ...await readTheme(), imageType: '' }
    await writeTheme(theme)
    return theme
  })
  // 安装版后端将输出写在当前 Windows 用户的本机数据目录。
  ipcMain.handle('open-backend-logs', async event => {
    requireCurrentWindow(event)
    const local = process.env.LOCALAPPDATA || join(app.getPath('home'), 'AppData', 'Local')
    const folder = join(local, 'AgentWorkspace', 'logs')
    await mkdir(folder, { recursive: true })
    const error = await shell.openPath(folder)
    if (error) throw new Error('无法打开后台日志文件夹')
    return { folder }
  })

  // 备份密钥只留在主进程；渲染页面不能直接请求完整数据库或恢复接口。
  ipcMain.handle('create-backup', async event => {
    requireCurrentWindow(event)
    if (!backupToken) throw new Error('请使用安装版或内置后端启动备份')
    const chosen = await dialog.showSaveDialog(win, {
      title: '保存 Agent 工作台备份',
      defaultPath: join(app.getPath('downloads'), `AgentWorkspace-backup-${new Date().toISOString().slice(0, 10)}.zip`),
      filters: [{ name: 'ZIP 备份', extensions: ['zip'] }],
    })
    if (chosen.canceled || !chosen.filePath) return { canceled: true }
    const response = await fetch(`${target.origin}/chat/backup`, {
      headers: { 'X-Agent-Backup-Token': backupToken }, redirect: 'error',
      signal: AbortSignal.timeout(120000),
    })
    if (!response.ok || !response.body) throw new Error(`创建备份失败：HTTP ${response.status}`)
    try {
      await pipeline(Readable.fromWeb(response.body), createWriteStream(chosen.filePath))
    } catch (error) {
      await unlink(chosen.filePath).catch(() => {})
      throw error
    }
    return { canceled: false, path: chosen.filePath }
  })
  ipcMain.handle('restore-backup', async event => {
    requireCurrentWindow(event)
    if (!backupToken) throw new Error('请使用安装版或内置后端恢复备份')
    const chosen = await dialog.showOpenDialog(win, {
      title: '选择 Agent 工作台备份', properties: ['openFile'],
      filters: [{ name: 'ZIP 备份', extensions: ['zip'] }],
    })
    if (chosen.canceled || !chosen.filePaths.length) return { canceled: true }
    const filePath = chosen.filePaths[0]
    const info = await stat(filePath)
    if (!info.isFile() || info.size > 256 * 1024 * 1024) throw new Error('备份文件须小于 256 MB')
    const decision = await dialog.showMessageBox(win, {
      type: 'warning', buttons: ['取消', '暂存备份并重启'], defaultId: 0, cancelId: 0,
      message: '恢复此备份并重启软件？',
      detail: `备份文件：${filePath}\n现有聊天数据会保留在 pre-restore 目录供回退。API 密钥不会从备份恢复。`,
    })
    if (decision.response !== 1) return { canceled: true }
    const response = await fetch(`${target.origin}/chat/backup/restore`, {
      method: 'POST', headers: { 'X-Agent-Backup-Token': backupToken,
        'Content-Type': 'application/zip' },
      body: createReadStream(filePath), duplex: 'half', redirect: 'error',
      signal: AbortSignal.timeout(120000),
    })
    const result = await response.json().catch(() => ({}))
    if (!response.ok) throw new Error(result.detail || `恢复备份失败：HTTP ${response.status}`)
    return { canceled: false, restart_required: true }
  })
  ipcMain.handle('restart-for-restore', async event => {
    requireCurrentWindow(event)
    if (!backendDataDir) throw new Error('当前没有内置后端')
    await access(join(backendDataDir, 'restore-pending', 'manifest.json'))
    app.relaunch()
    app.quit()
    return { restarting: true }
  })

  // 主进程在操作前评分。发给模型的只有固定类别和标签，具体路径与内容留在本机。
  ipcMain.handle('assess-workspace-action', async (event, conversationId, args, taskId) => {
    requireCurrentWindow(event)
    checkedChatId(conversationId)
    checkedChatId(taskId)
    if (!args || typeof args !== 'object' || Array.isArray(args)) throw new Error('文件操作参数无效')
    checkedPurpose(args.purpose)
    const discovery = ['find_project', 'select_project', 'create_project_folder'].includes(args.operation)
    const selectedRoot = discovery ? null : await workingFolder(conversationId)
    const root = discovery ? await allowedDrive() : selectedRoot || await allowedDrive()
    if (!root) throw new Error('请先在“项目与文件”中设置允许操作的磁盘')
    const unbound = !discovery && !selectedRoot
    if (unbound && ['run', 'terminal'].includes(args.operation)) throw new Error('运行项目或终端命令前请先绑定该项目')
    const operationArgs = unbound ? driveActionArgs(root, args) : args
    if (discovery) {
      if (await projectFolder(conversationId)) throw new Error('本聊天已有项目；请先解除绑定')
      if (args.operation === 'find_project' && (args.path !== '.' || typeof args.query !== 'string' || !args.query.trim())) throw new Error('项目线索无效')
      if (args.operation === 'select_project' && (!foundFolders.has(args.path) || foundFolders.get(args.path).chatId !== conversationId || foundFolders.get(args.path).root !== root)) throw new Error('候选项目已过期')
      if (args.operation === 'create_project_folder' && (!/^[^\\/:*?"<>|.][^\\/:*?"<>|]{0,79}$/.test(args.path) || args.path.endsWith(' '))) throw new Error('新项目目录名无效')
    } else {
      await checkedPath(root, operationArgs.path, ['list', 'search', 'run', 'terminal'].includes(args.operation))
      if (['move', 'copy'].includes(args.operation)) await checkedPath(root, operationArgs.destination)
    }
    const classified = classifyAction(operationArgs)
    // 用户明确为本聊天选中的目录即工作范围；系统根目录仍强制人工确认。
    const selectedSource = await projectFolder(conversationId)
    const isolated = selectedSource && root !== selectedSource
      && !!(await readSession(app.getPath('userData'), conversationId, selectedSource))
    const trustedProject = selectedSource && (root === selectedSource || isolated)
    if ((!discovery && !trustedProject) ||
        root === parse(root).root || root === app.getPath('home')) {
      classified.floor = Math.max(classified.floor, discovery && args.operation === 'find_project' ? 3 : 9)
      if (!classified.tags.includes('sensitive_path')) classified.tags.push('sensitive_path')
    }
    let modelRating = null
    try {
      const response = await fetch(`${target.origin}/chat/permissions/score`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ operation: classified.operation, tags: classified.tags }),
        redirect: 'error', signal: AbortSignal.timeout(25000),
      })
      if (response.ok) modelRating = await response.json()
    } catch { /* 模型失效时按 10 分处理，绝不自动执行 */ }
    const rating = finalRating(classified, modelRating)
    const mode = await permissionMode()
    const id = randomUUID()
    for (const [oldId, entry] of permissionAssessments) {
      if (Date.now() - entry.created > 120000) permissionAssessments.delete(oldId)
    }
    permissionAssessments.set(id, {
      created: Date.now(), fingerprint: actionFingerprint(conversationId, taskId, root, args), rating,
    })
    const displayPath = args.operation === 'select_project' ? foundFolders.get(args.path)?.path
      : args.operation === 'create_project_folder' ? join(root, args.path)
        : unbound ? join(root, operationArgs.path) : null
    return { id, ...rating, mode, display_path: displayPath,
      requires_approval: rating.available === false || needsApproval(mode, rating.score) }
  })

  // 模型只能操作当前聊天所选项目；执行时核对评分对应的原始参数与用户确认。
  ipcMain.handle('workspace-action', async (event, conversationId, args, provider, taskId, assessmentId, approved) => {
    requireCurrentWindow(event)
    checkedChatId(conversationId)
    // 当前聊天选中项目后，所有模型文件操作都以该项目为根，不能碰同一工作文件夹里的其他项目。
    if (!args || typeof args !== 'object' || Array.isArray(args)) throw new Error('文件操作参数无效')
    const discovery = ['find_project', 'select_project', 'create_project_folder'].includes(args.operation)
    const selectedRoot = discovery ? null : await workingFolder(conversationId)
    const root = discovery ? await allowedDrive() : selectedRoot || await allowedDrive()
    if (!root) throw new Error('工作范围尚未设置')
    const rating = await consumeAssessment(conversationId, taskId, root, args, assessmentId, approved)
    const operation = args.operation
    const unbound = !discovery && !selectedRoot
    if (unbound && ['run', 'terminal'].includes(operation)) throw new Error('运行项目或终端命令前请先绑定该项目')
    const operationArgs = unbound ? driveActionArgs(root, args) : args
    if (discovery) {
      if (await projectFolder(conversationId)) throw new Error('本聊天已有项目')
      if (operation === 'find_project') {
        if (args.path !== '.' || typeof args.query !== 'string' || !args.query.trim()) throw new Error('项目线索无效')
        const result = await findWorkspaces(args.query, root, { roots: [root] })
        const candidates = result.candidates.map(item => {
          const token = randomUUID()
          foundFolders.set(token, { chatId: conversationId, path: item.path, root, created: Date.now() })
          return { ...item, token }
        })
        return { ...result, candidates, drive: root, permission_score: rating.score }
      }
      if (operation === 'select_project') {
        const found = foundFolders.get(args.path)
        foundFolders.delete(args.path)
        if (!found || found.chatId !== conversationId || found.root !== root || Date.now() - found.created > 300000) throw new Error('候选项目已过期')
        const folder = await realpath(found.path)
        if (folder !== found.path || !insideWorkspace(root, folder) || !(await stat(folder)).isDirectory()) throw new Error('项目已改变或超出允许磁盘')
        await rememberProject(conversationId, folder)
        return { action: 'project_selected', path: folder, name: basename(folder), permission_score: rating.score }
      }
      if (operation === 'create_project_folder') {
        if (!/^[^\\/:*?"<>|.][^\\/:*?"<>|]{0,79}$/.test(args.path) || args.path.endsWith(' ')) throw new Error('新项目目录名无效')
        const folder = join(root, args.path)
        try { await stat(folder); throw new Error('目标目录已存在，请先查找并选用') }
        catch (error) { if (error.code !== 'ENOENT') throw error }
        await mkdir(folder)
        const canonical = await realpath(folder)
        if (!insideWorkspace(root, canonical)) throw new Error('新项目超出允许磁盘')
        await rememberProject(conversationId, canonical)
        return { action: 'project_created', path: canonical, name: basename(canonical), permission_score: rating.score }
      }
    }
    if (!['list', 'search', 'read', 'write', 'mkdir', 'move', 'copy', 'delete', 'save_artifact', 'run', 'terminal'].includes(operation)) {
      throw new Error('不支持的文件操作')
    }
    checkedPurpose(args.purpose)
    const path = await checkedPath(root, operationArgs.path, ['list', 'search', 'run', 'terminal'].includes(operation))
    if (['move', 'copy'].includes(operation)) await checkedPath(root, operationArgs.destination)
    if (operation === 'terminal') {
      checkedChatId(taskId)
      if (typeof args.command !== 'string' || !args.command.trim()
          || args.command.length > 2000 || args.command.includes('\0')
          || !Number.isInteger(args.timeout_seconds) || args.timeout_seconds < 1
          || args.timeout_seconds > 180) throw new Error('终端命令或超时无效')
      return { ...await terminalRunner.execute(root, args, taskId), permission_score: rating.score }
    }
    if (operation === 'run') {
      const plan = await prepareProjectRun(root, args)
      return { ...await projectRunner.execute(root, args, plan), permission_score: rating.score }
    }
    if (operation === 'save_artifact' && (!validArtifactPath(args.artifact_url)
        || !args.artifact_url.startsWith(`/chat/files/${conversationId}/`))) {
      throw new Error('生成物地址无效')
    }
    // 结构化文档、压缩包和数据库走后端解析；普通源码仍在项目中分段读取。
    if (operation === 'read' && ['.pdf', '.docx', '.xlsx', '.pptx', '.png', '.jpg', '.jpeg',
      '.zip', '.jar', '.war', '.apk', '.epub', '.odt', '.ods', '.tar', '.tgz', '.gz', '.db', '.sqlite', '.sqlite3']
      .includes(extname(path).toLowerCase())) {
      const approvedPath = await checkedPath(root, operationArgs.path)
      const file = await stat(approvedPath)
      if (!file.isFile()) throw new Error('只能读取普通文件')
      if (file.size > 10 * 1024 * 1024) {
        return { ...await executeWorkspaceAction(root, operationArgs), permission_score: rating.score,
          note: '文件超过 10 MB 的专用解析上限，已返回原始分段；可继续按 next_offset 读取。' }
      }
      const form = new FormData()
      form.append('file', new Blob([await readFile(approvedPath)]), basename(approvedPath))
      const response = await fetch(`${target.origin}/chat/upload/${conversationId}`, {
        method: 'POST', body: form, redirect: 'error',
      })
      const result = await response.json().catch(() => ({}))
      if (!response.ok) throw new Error(`文档解析失败：${result.detail || response.status}`)
      return { path: operationArgs.path, absolute_path: path, ...result, permission_score: rating.score,
        note: '文档文字请继续调用 read_attachment。图片只提取了文字，视觉内容需要用户单独点击识图。' }
    }
    return { ...await executeWorkspaceAction(root, operationArgs, async relativeUrl => {
      if (!validArtifactPath(relativeUrl)) throw new Error('生成物地址无效')
      return artifactBytes(relativeUrl)
    }), absolute_path: path, permission_score: rating.score }
  })

  ipcMain.handle('cancel-workspace-task', (event, taskId) => {
    requireCurrentWindow(event)
    return terminalRunner.cancel(checkedChatId(taskId))
  })

  // 每段聊天通过系统选择器绑定一个现有目录，可以是桌面上的项目。
  ipcMain.handle('choose-project', async (event, chatId) => {
    requireCurrentWindow(event)
    checkedChatId(chatId)
    const existing = await projectFolder(chatId)
    if (existing && await readSession(app.getPath('userData'), chatId, existing)) {
      throw new Error('请先应用或放弃当前隔离工作区，再更换项目')
    }
    const root = await projectFolder(chatId)
    const choice = await dialog.showOpenDialog(win, {
      title: '选择当前聊天允许操作的文件夹', defaultPath: root || app.getPath('documents'),
      properties: ['openDirectory'],
    })
    if (choice.canceled || !choice.filePaths.length) return { canceled: true }
    const folder = await realpath(choice.filePaths[0])
    if (!(await stat(folder)).isDirectory()) throw new Error('请选择现有文件夹')
    const scope = await allowedDrive()
    if (scope && folder !== scope && !insideWorkspace(scope, folder)) throw new Error(`所选目录不在允许磁盘 ${scope} 内`)
    await rememberProject(chatId, folder)
    return { canceled: false, path: folder, name: basename(folder) }
  })
  // 目录发现只返回名称与项目标记；用户点击候选后才绑定到当前聊天。
  ipcMain.handle('find-workspaces', async (event, chatId, query) => {
    requireCurrentWindow(event)
    checkedChatId(chatId)
    const root = await allowedDrive()
    if (!root) throw new Error('请先设置允许操作的磁盘')
    const result = await findWorkspaces(query, root, { roots: [root] })
    const candidates = result.candidates.map(item => {
      const token = randomUUID()
      foundFolders.set(token, { chatId, path: item.path, root, created: Date.now() })
      return { ...item, token }
    })
    for (const [token, found] of foundFolders) {
      if (Date.now() - found.created > 300000) foundFolders.delete(token)
    }
    return { ...result, candidates }
  })
  ipcMain.handle('bind-found-workspace', async (event, chatId, token) => {
    requireCurrentWindow(event)
    checkedChatId(chatId)
    const found = foundFolders.get(token)
    foundFolders.delete(token)
    if (!found || found.chatId !== chatId || found.root !== await allowedDrive() || Date.now() - found.created > 300000) {
      throw new Error('候选目录已过期，请重新查找')
    }
    const existing = await projectFolder(chatId)
    if (existing && await readSession(app.getPath('userData'), chatId, existing)) {
      throw new Error('请先应用或放弃当前隔离工作区')
    }
    const folder = await realpath(found.path)
    if (folder !== found.path || !insideWorkspace(found.root, folder) || !(await stat(folder)).isDirectory()) {
      throw new Error('目录已变化，请重新查找')
    }
    const decision = await dialog.showMessageBox(win, {
      type: 'question', buttons: ['取消', '绑定当前聊天'], defaultId: 0, cancelId: 0,
      message: `使用“${basename(folder)}”作为本聊天工作文件夹？`,
      detail: `位置：${folder}\n绑定后 Agent 可按当前权限模式申请读取和修改此目录。`,
    })
    if (decision.response !== 1) return { canceled: true }
    await rememberProject(chatId, folder)
    return { canceled: false, path: folder, name: basename(folder) }
  })
  ipcMain.handle('get-project', async (event, chatId) => {
    requireCurrentWindow(event)
    const folder = await projectFolder(checkedChatId(chatId))
    if (!folder) return null
    const session = await readSession(app.getPath('userData'), chatId, folder)
    return { path: folder, name: basename(folder), working_path: session?.folder || folder,
      isolated: !!session }
  })
  // 解除当前聊天的项目绑定，不删除项目文件，也不影响其他聊天的选择。
  ipcMain.handle('clear-project', async (event, chatId) => {
    requireCurrentWindow(event)
    checkedChatId(chatId)
    const existing = await projectFolder(chatId)
    if (existing && await readSession(app.getPath('userData'), chatId, existing)) {
      throw new Error('请先应用或放弃当前隔离工作区')
    }
    let selections = {}
    try { selections = JSON.parse(await readFile(projectConfig, 'utf8')) }
    catch { return { cleared: true } }
    delete selections[chatId]
    await writeFile(projectConfig, JSON.stringify(selections), 'utf8')
    return { cleared: true }
  })
  // 开发任务先在每段聊天独立的工作副本中修改；只有明确合入才触碰原项目。
  ipcMain.handle('create-dev-session', async (event, chatId) => {
    requireCurrentWindow(event)
    const source = await projectFolder(checkedChatId(chatId))
    if (!source) throw new Error('请先选择当前聊天的项目文件夹')
    const approval = await dialog.showMessageBox(win, {
      type: 'question', buttons: ['取消', '创建隔离副本'], defaultId: 0, cancelId: 0,
      message: `为“${basename(source)}”创建隔离工作区？`,
      detail: `来源：${source}\n副本保存在本机应用数据目录。普通文件最多 1000 个、100 MB；依赖目录、密钥和链接不会复制。原项目保持不变。`,
    })
    if (approval.response !== 1) return { canceled: true }
    return { canceled: false, ...await createSession(app.getPath('userData'), chatId, source) }
  })
  ipcMain.handle('get-dev-session', async (event, chatId) => {
    requireCurrentWindow(event)
    const source = await projectFolder(checkedChatId(chatId))
    if (!source) return null
    const session = await readSession(app.getPath('userData'), chatId, source)
    return session ? { source, folder: session.folder, created_at: session.created_at } : null
  })
  ipcMain.handle('review-dev-session', async (event, chatId) => {
    requireCurrentWindow(event)
    const source = await projectFolder(checkedChatId(chatId))
    if (!source) throw new Error('当前聊天没有选定项目')
    const review = await reviewSession(app.getPath('userData'), chatId, source)
    return { source, folder: review.session.folder, files: review.files }
  })
  ipcMain.handle('apply-dev-session', async (event, chatId) => {
    requireCurrentWindow(event)
    const source = await projectFolder(checkedChatId(chatId))
    if (!source) throw new Error('当前聊天没有选定项目')
    const review = await reviewSession(app.getPath('userData'), chatId, source)
    if (!review.files.length) return { canceled: false, files: [], checkpoint_id: null }
    const approval = await dialog.showMessageBox(win, {
      type: 'warning', buttons: ['取消', '合入原项目'], defaultId: 0, cancelId: 0,
      message: `确认将 ${review.files.length} 处改动合入原项目？`,
      detail: `原项目：${source}\n文件：\n${review.files.map(file => file.path).join('\n')}\n合入前会保存可恢复的检查点。`,
    })
    if (approval.response !== 1) return { canceled: true }
    return { canceled: false, ...await applySession(app.getPath('userData'), chatId, source) }
  })
  ipcMain.handle('discard-dev-session', async (event, chatId) => {
    requireCurrentWindow(event)
    const source = await projectFolder(checkedChatId(chatId))
    if (!source) return { canceled: false, discarded: false }
    const session = await readSession(app.getPath('userData'), chatId, source)
    if (!session) return { canceled: false, discarded: false }
    const approval = await dialog.showMessageBox(win, {
      type: 'warning', buttons: ['取消', '放弃副本'], defaultId: 0, cancelId: 0,
      message: '放弃这段聊天的隔离工作区？',
      detail: `仅删除隔离副本：${session.folder}\n原项目和已保存的检查点不会删除。`,
    })
    if (approval.response !== 1) return { canceled: true }
    return { canceled: false, discarded: await discardSession(app.getPath('userData'), chatId, source) }
  })
  ipcMain.handle('inspect-git', async (event, chatId) => {
    requireCurrentWindow(event)
    const source = await projectFolder(checkedChatId(chatId))
    if (!source) throw new Error('请先选择当前聊天的项目文件夹')
    return inspectRepository(source)
  })
  ipcMain.handle('read-git-diff', async (event, chatId) => {
    requireCurrentWindow(event)
    const source = await projectFolder(checkedChatId(chatId))
    if (!source) throw new Error('请先选择当前聊天的项目文件夹')
    return { diff: await showDiff(source) }
  })
  ipcMain.handle('read-project', async (event, chatId, purpose, provider, assessmentId, approved) => {
    requireCurrentWindow(event)
    const folder = await workingFolder(checkedChatId(chatId))
    if (!folder) throw new Error('请先在当前聊天选择项目')
    // 本轮读取许可已在聊天框底部确认；桌面端再次限制项目位置与快照体积。
    checkedPurpose(purpose)
    await consumeAssessment(chatId, chatId, folder,
      { operation: 'list', path: '.', purpose }, assessmentId, approved)
    const snapshot = await snapshotProject(folder, { focus: purpose })
    // 读取已获准后建立本聊天独立的增量索引，仅把相关路径和声明名送给模型。
    const index = await updateProjectIndex(app.getPath('userData'), chatId, folder, purpose)
    return { canceled: false, ...snapshot, index }
  })
  ipcMain.handle('refresh-project-index', async (event, chatId, query) => {
    requireCurrentWindow(event)
    const folder = await workingFolder(checkedChatId(chatId))
    if (!folder) throw new Error('请先选择项目文件夹')
    if (typeof query !== 'string' || query.length > 300) throw new Error('索引查询无效')
    const choice = await dialog.showMessageBox(win, {
      type: 'question', buttons: ['取消', '建立索引'], defaultId: 0, cancelId: 0,
      message: `允许扫描“${basename(folder)}”里的代码文件？`,
      detail: `路径：${folder}\n最多读取 3000 个文件、20 MB；只缓存路径和声明名称。`,
    })
    if (choice.response !== 1) return { canceled: true }
    return { canceled: false, ...await updateProjectIndex(app.getPath('userData'), chatId, folder, query) }
  })
  ipcMain.handle('query-project-index', async (event, chatId, query) => {
    requireCurrentWindow(event)
    const folder = await workingFolder(checkedChatId(chatId))
    if (!folder) throw new Error('请先选择项目文件夹')
    if (typeof query !== 'string' || query.length > 300) throw new Error('索引查询无效')
    return queryProjectIndex(app.getPath('userData'), chatId, folder, query)
  })
  ipcMain.handle('preview-running-project', async (event, chatId) => {
    requireCurrentWindow(event)
    const folder = await workingFolder(checkedChatId(chatId))
    if (!folder) throw new Error('请先选择当前聊天的项目文件夹')
    const current = projectRunner.previewFor(folder)
    if (!current) throw new Error('当前项目没有运行中的本地网页；请先让 Agent 启动项目')
    const origin = previewOrigin(current.url)
    projectPreview?.close()
    const preview = new BrowserWindow({
      title: `项目预览 · ${basename(folder)}`, width: 1100, height: 780,
      autoHideMenuBar: true,
      parent: win, webPreferences: { nodeIntegration: false, contextIsolation: true,
        sandbox: true, partition: `preview-${randomUUID()}` },
    })
    preview.setMenu(null)
    projectPreview = preview
    preview.on('closed', () => { if (projectPreview === preview) projectPreview = null })
    preview.webContents.setWindowOpenHandler(() => ({ action: 'deny' }))
    preview.webContents.on('will-navigate', (navigationEvent, url) => {
      try { if (previewOrigin(url) === origin) return } catch { /* 拒绝非本机地址。 */ }
      navigationEvent.preventDefault()
    })
    await preview.loadURL(current.url)
    return { url: current.url, directory: current.directory }
  })
  ipcMain.handle('capture-project-preview', async (event, chatId) => {
    requireCurrentWindow(event)
    const folder = await workingFolder(checkedChatId(chatId))
    const current = folder && projectRunner.previewFor(folder)
    if (!current || !projectPreview || projectPreview.isDestroyed()) {
      throw new Error('请先打开当前项目的预览窗口')
    }
    if (previewOrigin(projectPreview.webContents.getURL()) !== previewOrigin(current.url)) {
      throw new Error('预览窗口已切换地址')
    }
    const image = await projectPreview.webContents.capturePage()
    return { data_url: image.toDataURL(), url: current.url }
  })
  ipcMain.handle('preview-project-changes', async (event, chatId, relativeUrl) => {
    requireCurrentWindow(event)
    const folder = await workingFolder(checkedChatId(chatId))
    if (!folder) throw new Error('当前聊天没有选定项目')
    const manifest = await loadProjectChanges(relativeUrl)
    return { project: basename(folder), files: await previewChanges(folder, manifest) }
  })
  ipcMain.handle('apply-project-changes', async (event, chatId, relativeUrl, purpose) => {
    requireCurrentWindow(event)
    const folder = await workingFolder(checkedChatId(chatId))
    if (!folder) throw new Error('当前聊天没有选定项目')
    const manifest = await loadProjectChanges(relativeUrl)
    const preview = await previewChanges(folder, manifest)
    const approval = await dialog.showMessageBox(win, {
      type: 'question', buttons: ['取消', '应用改动'], defaultId: 0, cancelId: 0,
      message: `确认修改“${basename(folder)}”？`,
      detail: `目标：${folder}\n用途：${checkedPurpose(purpose)}\n文件：\n${preview.map(file => file.path).join('\n')}\n应用前会保存检查点。`,
    })
    if (approval.response !== 1) return { canceled: true }
    return { canceled: false, ...await applyChanges(folder, manifest, app.getPath('userData'), chatId) }
  })
  ipcMain.handle('list-project-checkpoints', async (event, chatId) => {
    requireCurrentWindow(event)
    const folder = await workingFolder(checkedChatId(chatId))
    return folder ? listCheckpoints(app.getPath('userData'), chatId, folder) : []
  })
  ipcMain.handle('restore-project-checkpoint', async (event, chatId, checkpointId) => {
    requireCurrentWindow(event)
    const folder = await workingFolder(checkedChatId(chatId))
    if (!folder) throw new Error('当前聊天没有选定项目')
    const items = await listCheckpoints(app.getPath('userData'), chatId, folder)
    const selected = items.find(item => item.id === checkpointId)
    if (!selected) throw new Error('检查点不存在')
    const approval = await dialog.showMessageBox(win, {
      type: 'question', buttons: ['取消', '恢复'], defaultId: 0, cancelId: 0,
      message: `恢复 ${selected.created_at} 的项目检查点？`,
      detail: `项目：${folder}\n涉及文件：\n${selected.files.join('\n')}\n如果文件后来被手动修改，恢复会被拒绝。`,
    })
    if (approval.response !== 1) return { canceled: true }
    return { canceled: false, ...await restoreCheckpoint(app.getPath('userData'), chatId,
      folder, checkpointId) }
  })
  ipcMain.handle('run-project-checks', async (event, chatId) => {
    requireCurrentWindow(event)
    const folder = await workingFolder(checkedChatId(chatId))
    if (!folder) throw new Error('当前聊天没有选定项目')
    const names = await listProjectPaths(folder)
    const approval = await dialog.showMessageBox(win, {
      type: 'question', buttons: ['取消', '在 Docker 中检查'], defaultId: 0, cancelId: 0,
      message: `允许读取并在隔离容器中检查“${basename(folder)}”？`,
      detail: `源目录：${folder}\n文件清单：\n${names.join('\n')}\n容器禁用网络，限时 90 秒。`,
    })
    if (approval.response !== 1) return { canceled: true }
    const snapshot = await snapshotProject(folder, { maxFiles: 200, maxBytes: 2_000_000,
      maxJSONBytes: 4_000_000 })
    if (snapshot.omitted.length) throw new Error('项目部分源文件超过检查上限，请缩小项目后重试')
    return { canceled: false, ...await runProjectChecks(snapshot) }
  })

  // 手动选择本机文件并返回名称；底部确认后才读取内容和上传。
  ipcMain.handle('pick-workspace-file', async (event, conversationId) => {
    requireCurrentWindow(event)
    checkedChatId(conversationId)
    const root = await projectFolder(conversationId)
    const choice = await dialog.showOpenDialog(win, {
      title: '选择要读取的本机文件', defaultPath: root || app.getPath('documents'), properties: ['openFile'],
    })
    if (choice.canceled || !choice.filePaths.length) return { canceled: true }
    const filePath = await realpath(choice.filePaths[0])
    const info = await stat(filePath)
    if (!info.isFile() || info.size > 10 * 1024 * 1024) throw new Error('只能读取不超过 10 MB 的普通文件')
    for (const [oldToken, item] of pickedFiles) {
      if (Date.now() - item.created > 300000) pickedFiles.delete(oldToken)
    }
    const token = randomUUID()
    pickedFiles.set(token, { conversationId, root, filePath, created: Date.now() })
    return { canceled: false, token, filename: basename(filePath), path: filePath }
  })

  // 桌面等任意位置的单个文件仍须本人批准；AI 只给出抽象风险评分。
  ipcMain.handle('assess-picked-workspace-file', async (event, conversationId, token, purpose) => {
    requireCurrentWindow(event)
    checkedChatId(conversationId)
    checkedPurpose(purpose)
    const selected = pickedFiles.get(token)
    if (!selected || selected.conversationId !== conversationId || Date.now() - selected.created > 300000) {
      throw new Error('文件选择已过期，请重新选择')
    }
    const classified = classifyAction({ operation: 'read', path: selected.filePath })
    classified.floor = Math.max(classified.floor, 7)
    let modelRating = null
    try {
      const response = await fetch(`${target.origin}/chat/permissions/score`, {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ operation: classified.operation, tags: classified.tags }),
        redirect: 'error', signal: AbortSignal.timeout(25000),
      })
      if (response.ok) modelRating = await response.json()
    } catch { /* 评分失效按 10 分处理 */ }
    const rating = finalRating(classified, modelRating)
    const id = randomUUID()
    for (const [oldId, entry] of permissionAssessments) {
      if (Date.now() - entry.created > 120000) permissionAssessments.delete(oldId)
    }
    permissionAssessments.set(id, { created: Date.now(),
      fingerprint: actionFingerprint(conversationId, token, selected.filePath,
        { operation: 'read', path: selected.filePath, purpose }), rating })
    return { id, ...rating, requires_approval: true }
  })

  ipcMain.handle('read-picked-workspace-file', async (event, conversationId, token, purpose, assessmentId, approved) => {
    requireCurrentWindow(event)
    checkedChatId(conversationId)
    checkedPurpose(purpose)
    const selected = pickedFiles.get(token)
    pickedFiles.delete(token)
    if (!selected || selected.conversationId !== conversationId || Date.now() - selected.created > 300000) {
      throw new Error('文件选择已过期，请重新选择')
    }
    const root = await projectFolder(conversationId)
    if (root !== selected.root) throw new Error('当前聊天文件夹已改变，请重新选择')
    const filePath = await realpath(selected.filePath)
    if (filePath !== selected.filePath) {
      throw new Error('文件位置已变化，请重新选择')
    }
    const assessment = permissionAssessments.get(assessmentId)
    permissionAssessments.delete(assessmentId)
    if (!assessment || Date.now() - assessment.created > 120000 || approved !== true ||
        assessment.fingerprint !== actionFingerprint(conversationId, token, filePath,
          { operation: 'read', path: filePath, purpose })) {
      throw new Error('桌面文件需要重新评分并由你确认')
    }
    const info = await stat(filePath)
    if (!info.isFile() || info.size > 10 * 1024 * 1024) throw new Error('文件已变化或过大')
    const form = new FormData()
    form.append('file', new Blob([await readFile(filePath)]), basename(filePath))
    const response = await fetch(`${target.origin}/chat/upload/${conversationId}`, {
      method: 'POST', body: form, redirect: 'error',
    })
    const result = await response.json().catch(() => ({}))
    if (!response.ok) throw new Error(`文件解析失败：${result.detail || response.status}`)
    return { canceled: false, ...result }
  })

  // 多文件项目只在当前聊天选中的目录下创建；完成后绑定新项目目录。
  ipcMain.handle('save-project-to-workspace', async (event, manifestUrl, purpose, chatId) => {
    requireCurrentWindow(event)
    const root = await projectFolder(checkedChatId(chatId))
    if (!root) throw new Error('请先为当前聊天选择工作项目文件夹')
    if (!validProjectPath(manifestUrl)) throw new Error('项目清单地址无效')
    const reason = checkedPurpose(purpose)
    const response = await fetch(target.origin + manifestUrl, { redirect: 'error' })
    if (!response.ok) throw new Error(`读取项目清单失败：HTTP ${response.status}`)
    const raw = await response.text()
    if (Buffer.byteLength(raw, 'utf8') > 3_000_000) throw new Error('项目清单过大')
    let manifest
    try { manifest = JSON.parse(raw) } catch { throw new Error('项目清单格式错误') }
    if (!validProjectManifest(manifest)) throw new Error('项目文件清单无效')
    let folder = join(root, manifest.project_name)
    for (let number = 2; number < 100; number++) {
      try { await access(folder); folder = join(root, `${manifest.project_name} (${number})`) }
      catch { break }
    }
    if (!insideWorkspace(root, folder)) throw new Error('项目目录越界')
    const approval = await dialog.showMessageBox(win, {
      type: 'question', buttons: ['取消', '创建项目'], defaultId: 0, cancelId: 0,
      message: `在当前聊天的文件夹创建“${basename(folder)}”？`,
      detail: `目标：${folder}\n用途：${reason}\n文件（${manifest.files.length} 个）：\n${manifest.files.map(file => file.path).join('\n')}\n\n只创建新目录，不运行项目代码。`,
    })
    if (approval.response !== 1) return { canceled: true }
    await mkdir(folder)
    for (const file of manifest.files) {
      const path = projectFilePath(root, basename(folder), file.path)
      await mkdir(dirname(path), { recursive: true })
      await writeFile(path, file.content, { encoding: 'utf8', flag: 'wx' })
    }
    // 绑定刚创建的项目本身；否则后续 src/ 等相对路径会误从工作文件夹根目录查找。
    if (chatId) await rememberProject(chatId, folder)
    return { canceled: false, path: folder, fileCount: manifest.files.length }
  })

  // 成果始终从本机聊天接口读取；目标文件由系统“另存为”窗口选定。
  ipcMain.handle('save-artifact', async (event, relativeUrl, filename) => {
    requireCurrentWindow(event)
    if (!validArtifactPath(relativeUrl) || !validFilename(filename)) {
      throw new Error('成果地址或文件名无效')
    }
    const response = await fetch(target.origin + relativeUrl, { redirect: 'error' })
    if (!response.ok) throw new Error(`读取成果失败：HTTP ${response.status}`)
    const reader = response.body.getReader()
    const chunks = []
    let size = 0
    try {
      while (true) {
        const { value, done } = await reader.read()
        if (done) break
        size += value.length
        if (size > 30 * 1024 * 1024) throw new Error('成果超过 30 MB')
        chunks.push(Buffer.from(value))
      }
    } finally { reader.releaseLock() }
    const choice = await dialog.showSaveDialog(win, {
      title: '将成果保存到指定位置',
      defaultPath: join(app.getPath('downloads'), filename),
    })
    if (choice.canceled || !choice.filePath) return { canceled: true }
    await writeFile(choice.filePath, Buffer.concat(chunks))
    return { canceled: false, filename: basename(choice.filePath) }
  })

  win.webContents.session.setPermissionCheckHandler(
    (contents, permission, origin) => canCopy(contents, permission, origin),
  )
  win.webContents.session.setPermissionRequestHandler(
    (contents, permission, reply, details) =>
      reply(canCopy(contents, permission, details.requestingUrl)),
  )

  // 外部网页仅在用户确认后交给系统浏览器打开。
  function openLink(address) {
    const link = externalLink(address)
    if (!link || !isTrusted(win.webContents.getURL())) return
    const choice = dialog.showMessageBoxSync(win, {
      type: 'question', buttons: ['取消', '打开浏览器'],
      defaultId: 0, cancelId: 0,
      message: '是否使用系统浏览器打开？', detail: link.href,
    })
    if (choice === 1) {
      shell.openExternal(link.href).catch(() =>
        dialog.showErrorBox('打开失败', '无法打开系统浏览器。'))
    }
  }

  win.webContents.setWindowOpenHandler(({ url }) => {
    openLink(url)
    return { action: 'deny' }
  })
  win.webContents.on('will-navigate', event => {
    if (!isTrusted(event.url)) {
      event.preventDefault()
      openLink(event.url)
    }
  })
  win.webContents.on('will-redirect', event => {
    if (!isTrusted(event.url)) event.preventDefault()
  })
  await win.loadURL(target.href)
}).catch(error => {
  quitting = true
  backend?.stop()
  dialog.showErrorBox('桌面窗口启动失败', error.message)
  // app.exit 不触发 before-quit，因此上面先显式清理后端。
  app.exit(1)
})

// 当前面向 Windows：关闭全部窗口后退出。
app.on('window-all-closed', () => app.quit())
