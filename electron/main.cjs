
const { app, BrowserWindow, dialog, shell, ipcMain } = require('electron')
const { join, basename, resolve, extname, dirname, relative, parse } = require('node:path')
const { writeFile, copyFile, readFile, realpath, stat, mkdir, access } = require('node:fs/promises')
const { constants } = require('node:fs')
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
  projectRunner = createProjectRunner()
  terminalRunner = createTerminalRunner()
  // 开发模式可连接外部 Vite；安装版直接启动 Go 后端并由它提供 Vue 页面。
  let address = app.isPackaged ? null : process.env.AGENT_FRONTEND_URL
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
    backend = createBackend(executable, error => {
      if (quitting) return
      dialog.showErrorBox('后端停止运行', error.message)
      app.quit()
    }, { staticDir, dataDir })
    address = await backend.start()
  }

  // 页面只允许使用本机 HTTP 地址，不加载任意远程站点。
  const target = new URL(address)
  if (target.protocol !== 'http:' || target.hostname !== '127.0.0.1'
      || target.username || target.password) {
    throw new Error('桌面地址必须是 http://127.0.0.1:端口')
  }

  const win = new BrowserWindow({
    title: 'Agent 工作台 v0.1.4', width: 1200, height: 800,
    webPreferences: {
      nodeIntegration: false, contextIsolation: true, sandbox: true,
      preload: join(__dirname, 'preload.cjs'),
    },
  })

  const { isTrusted, canCopy, externalLink } =
    createPolicy(target.origin, win.webContents)

  function requireCurrentWindow(event) {
    if (event.sender !== win.webContents || !isTrusted(event.sender.getURL())) {
      throw new Error('仅当前工作台窗口可操作本地文件')
    }
  }

  const workspaceConfig = join(app.getPath('userData'), 'workspace.json')
  const projectConfig = join(app.getPath('userData'), 'projects.json')
  const themeConfig = join(app.getPath('userData'), 'theme.json')
  const permissionConfig = join(app.getPath('userData'), 'permissions.json')
  const permissionAssessments = new Map()
  const pickedFiles = new Map()
  async function permissionMode() {
    try {
      const value = JSON.parse(await readFile(permissionConfig, 'utf8'))
      return value.mode === 'ai' ? 'ai' : 'manual'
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
    if (needsApproval(await permissionMode(), assessment.rating.score) && approved !== true) {
      throw new Error('本次操作需要用户确认')
    }
    return assessment.rating
  }
  async function readTheme() {
    try {
      const saved = JSON.parse(await readFile(themeConfig, 'utf8'))
      return {
        color: /^#[0-9a-f]{6}$/i.test(saved.color) ? saved.color : '',
        opacity: Number.isFinite(saved.opacity) ? Math.max(0, Math.min(1, saved.opacity)) : 0.35,
        imageType: ['png', 'jpg', 'webp'].includes(saved.imageType) ? saved.imageType : '',
      }
    } catch { return { color: '', opacity: 0.35, imageType: '' } }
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
  async function loadProjectChanges(relativeUrl) {
    if (!validChangePath(relativeUrl)) throw new Error('项目改动地址无效')
    const response = await fetch(target.origin + relativeUrl, { redirect: 'error' })
    if (!response.ok) throw new Error(`读取改动失败：HTTP ${response.status}`)
    const raw = await response.text()
    if (Buffer.byteLength(raw) > 500000) throw new Error('改动清单过大')
    return JSON.parse(raw)
  }

  ipcMain.handle('get-workspace', async event => {
    requireCurrentWindow(event)
    return { folder: await workspaceRoot() }
  })
  ipcMain.handle('get-permission-mode', async event => {
    requireCurrentWindow(event)
    return { mode: await permissionMode() }
  })
  ipcMain.handle('set-permission-mode', async (event, mode) => {
    requireCurrentWindow(event)
    if (!['manual', 'ai'].includes(mode)) throw new Error('权限模式无效')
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
  ipcMain.handle('save-theme', async (event, color, opacity) => {
    requireCurrentWindow(event)
    if (color !== '' && (typeof color !== 'string' || !/^#[0-9a-f]{6}$/i.test(color))) {
      throw new Error('背景颜色无效')
    }
    if (typeof opacity !== 'number' || !Number.isFinite(opacity) || opacity < 0 || opacity > 1) {
      throw new Error('图片透明度无效')
    }
    const theme = { ...await readTheme(), color, opacity }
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
  ipcMain.handle('choose-workspace', async event => {
    requireCurrentWindow(event)
    const choice = await dialog.showOpenDialog(win, {
      title: '选择 Agent 工作文件夹', properties: ['openDirectory'],
      defaultPath: (await workspaceRoot()) || app.getPath('documents'),
    })
    if (choice.canceled || !choice.filePaths.length) return { canceled: true }
    const folder = await realpath(choice.filePaths[0])
    if (!(await stat(folder)).isDirectory()) throw new Error('请选择文件夹')
    await mkdir(app.getPath('userData'), { recursive: true })
    await writeFile(workspaceConfig, JSON.stringify({ folder }), 'utf8')
    return { canceled: false, folder }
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

  // 主进程在操作前评分。发给模型的只有固定类别和标签，具体路径与内容留在本机。
  ipcMain.handle('assess-workspace-action', async (event, conversationId, args, taskId) => {
    requireCurrentWindow(event)
    checkedChatId(conversationId)
    checkedChatId(taskId)
    const root = await projectFolder(conversationId)
    if (!root) throw new Error('请先为当前聊天选择项目文件夹')
    if (!args || typeof args !== 'object' || Array.isArray(args)) throw new Error('文件操作参数无效')
    checkedPurpose(args.purpose)
    await checkedPath(root, args.path, ['list', 'search', 'run', 'terminal'].includes(args.operation))
    if (['move', 'copy'].includes(args.operation)) await checkedPath(root, args.destination)
    const classified = classifyAction(args)
    // 工作文件夹以外（包括桌面）、整盘及用户主目录一律人工确认。
    const configuredRoot = await workspaceRoot()
    if (!configuredRoot || !insideWorkspace(configuredRoot, root) ||
        root === parse(root).root || root === app.getPath('home')) {
      classified.floor = Math.max(classified.floor, 9)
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
    return { id, ...rating, mode, requires_approval: needsApproval(mode, rating.score) }
  })

  // 模型只能操作当前聊天所选项目；执行时核对评分对应的原始参数与用户确认。
  ipcMain.handle('workspace-action', async (event, conversationId, args, provider, taskId, assessmentId, approved) => {
    requireCurrentWindow(event)
    checkedChatId(conversationId)
    // 当前聊天选中项目后，所有模型文件操作都以该项目为根，不能碰同一工作文件夹里的其他项目。
    const root = await projectFolder(conversationId)
    if (!root) throw new Error('请先为当前聊天选择项目文件夹')
    const rating = await consumeAssessment(conversationId, taskId, root, args, assessmentId, approved)
    if (!args || typeof args !== 'object' || Array.isArray(args)) throw new Error('文件操作参数无效')
    const operation = args.operation
    if (!['list', 'search', 'read', 'write', 'mkdir', 'move', 'copy', 'delete', 'save_artifact', 'run', 'terminal'].includes(operation)) {
      throw new Error('不支持的文件操作')
    }
    checkedPurpose(args.purpose)
    const path = await checkedPath(root, args.path, ['list', 'search', 'run', 'terminal'].includes(operation))
    if (['move', 'copy'].includes(operation)) await checkedPath(root, args.destination)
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
    // PDF、Office 文档和图片沿用现有解析流程，返回附件编号供模型按需分段读取。
    if (operation === 'read' && ['.pdf', '.docx', '.xlsx', '.pptx', '.png', '.jpg', '.jpeg']
      .includes(extname(path).toLowerCase())) {
      const approvedPath = await checkedPath(root, args.path)
      const file = await stat(approvedPath)
      if (!file.isFile() || file.size > 10 * 1024 * 1024) throw new Error('文档需为不超过 10 MB 的普通文件')
      const form = new FormData()
      form.append('file', new Blob([await readFile(approvedPath)]), basename(approvedPath))
      const response = await fetch(`${target.origin}/chat/upload/${conversationId}`, {
        method: 'POST', body: form, redirect: 'error',
      })
      const result = await response.json().catch(() => ({}))
      if (!response.ok) throw new Error(`文档解析失败：${result.detail || response.status}`)
      return { path: args.path, ...result, permission_score: rating.score,
        note: '文档文字请继续调用 read_attachment。图片只提取了文字，视觉内容需要用户单独点击识图。' }
    }
    return { ...await executeWorkspaceAction(root, args, async relativeUrl => {
      if (!validArtifactPath(relativeUrl)) throw new Error('生成物地址无效')
      return artifactBytes(relativeUrl)
    }), permission_score: rating.score }
  })

  ipcMain.handle('cancel-workspace-task', (event, taskId) => {
    requireCurrentWindow(event)
    return terminalRunner.cancel(checkedChatId(taskId))
  })

  // 每段聊天通过系统选择器绑定一个现有目录，可以是桌面上的项目。
  ipcMain.handle('choose-project', async (event, chatId) => {
    requireCurrentWindow(event)
    checkedChatId(chatId)
    const root = await projectFolder(chatId) || await workspaceRoot()
    const choice = await dialog.showOpenDialog(win, {
      title: '选择当前聊天允许操作的文件夹', defaultPath: root || app.getPath('documents'),
      properties: ['openDirectory'],
    })
    if (choice.canceled || !choice.filePaths.length) return { canceled: true }
    const folder = await realpath(choice.filePaths[0])
    if (!(await stat(folder)).isDirectory()) throw new Error('请选择现有文件夹')
    await rememberProject(chatId, folder)
    return { canceled: false, path: folder, name: basename(folder) }
  })
  ipcMain.handle('get-project', async (event, chatId) => {
    requireCurrentWindow(event)
    const folder = await projectFolder(checkedChatId(chatId))
    return folder ? { path: folder, name: basename(folder) } : null
  })
  // 解除当前聊天的项目绑定，不删除项目文件，也不影响其他聊天的选择。
  ipcMain.handle('clear-project', async (event, chatId) => {
    requireCurrentWindow(event)
    checkedChatId(chatId)
    let selections = {}
    try { selections = JSON.parse(await readFile(projectConfig, 'utf8')) }
    catch { return { cleared: true } }
    delete selections[chatId]
    await writeFile(projectConfig, JSON.stringify(selections), 'utf8')
    return { cleared: true }
  })
  ipcMain.handle('read-project', async (event, chatId, purpose, provider, assessmentId, approved) => {
    requireCurrentWindow(event)
    const folder = await projectFolder(checkedChatId(chatId))
    if (!folder) throw new Error('请先在当前聊天选择项目')
    // 本轮读取许可已在聊天框底部确认；桌面端再次限制项目位置与快照体积。
    checkedPurpose(purpose)
    await consumeAssessment(chatId, chatId, folder,
      { operation: 'list', path: '.', purpose }, assessmentId, approved)
    return { canceled: false, ...await snapshotProject(folder, { focus: purpose }) }
  })
  ipcMain.handle('preview-project-changes', async (event, chatId, relativeUrl) => {
    requireCurrentWindow(event)
    const folder = await projectFolder(checkedChatId(chatId))
    if (!folder) throw new Error('当前聊天没有选定项目')
    const manifest = await loadProjectChanges(relativeUrl)
    return { project: basename(folder), files: await previewChanges(folder, manifest) }
  })
  ipcMain.handle('apply-project-changes', async (event, chatId, relativeUrl, purpose) => {
    requireCurrentWindow(event)
    const folder = await projectFolder(checkedChatId(chatId))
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
    const folder = await projectFolder(checkedChatId(chatId))
    return folder ? listCheckpoints(app.getPath('userData'), chatId, folder) : []
  })
  ipcMain.handle('restore-project-checkpoint', async (event, chatId, checkpointId) => {
    requireCurrentWindow(event)
    const folder = await projectFolder(checkedChatId(chatId))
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
    const folder = await projectFolder(checkedChatId(chatId))
    if (!folder) throw new Error('当前聊天没有选定项目')
    const names = await listProjectPaths(folder)
    const approval = await dialog.showMessageBox(win, {
      type: 'question', buttons: ['取消', '在 Docker 中检查'], defaultId: 0, cancelId: 0,
      message: `允许读取并在隔离容器中检查“${basename(folder)}”？`,
      detail: `源目录：${folder}\n文件清单：\n${names.join('\n')}\n容器禁用网络，限时 90 秒。`,
    })
    if (approval.response !== 1) return { canceled: true }
    const snapshot = await snapshotProject(folder, { maxFiles: 200, maxBytes: 2_000_000 })
    if (snapshot.omitted.length) throw new Error('项目部分源文件超过检查上限，请缩小项目后重试')
    return { canceled: false, ...await runProjectChecks(snapshot) }
  })

  // 手动选择本机文件并返回名称；底部确认后才读取内容和上传。
  ipcMain.handle('pick-workspace-file', async (event, conversationId) => {
    requireCurrentWindow(event)
    checkedChatId(conversationId)
    const root = await workspaceRoot()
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
    const root = await workspaceRoot()
    if (root !== selected.root) throw new Error('工作文件夹已改变，请重新选择')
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

  // 只从用户指定的工作目录选择文件；每次读取前显示名称、用途和接收方。
  ipcMain.handle('read-workspace-file', async (event, conversationId, purpose, provider) => {
    requireCurrentWindow(event)
    const root = await workspaceRoot()
    if (!root) throw new Error('请先设置工作文件夹')
    if (typeof conversationId !== 'string' || !/^[0-9a-f-]{36}$/i.test(conversationId)) {
      throw new Error('当前聊天编号无效')
    }
    const reason = checkedPurpose(purpose)
    const choice = await dialog.showOpenDialog(win, {
      title: '选择要让 Agent 读取的文件', defaultPath: root,
      properties: ['openFile'],
    })
    if (choice.canceled || !choice.filePaths.length) return { canceled: true }
    const filePath = await realpath(choice.filePaths[0])
    if (!insideWorkspace(root, filePath)) throw new Error('只能读取工作文件夹内的文件')
    if (!(await stat(filePath)).isFile() || (await stat(filePath)).size > 10 * 1024 * 1024) {
      throw new Error('只能读取不超过 10 MB 的普通文件')
    }
    const name = basename(filePath)
    const approval = await dialog.showMessageBox(win, {
      type: 'question', buttons: ['取消', '允许读取'], defaultId: 0, cancelId: 0,
      message: `允许读取“${name}”？`,
      detail: `位置：${filePath}\n用途：${reason}\n接收方：${String(provider || '当前聊天模型').slice(0, 60)}`,
    })
    if (approval.response !== 1) return { canceled: true }
    const form = new FormData()
    form.append('file', new Blob([await readFile(filePath)]), name)
    const response = await fetch(`${target.origin}/chat/upload/${conversationId}`, {
      method: 'POST', body: form, redirect: 'error',
    })
    const result = await response.json().catch(() => ({}))
    if (!response.ok) throw new Error(`文件解析失败：${result.detail || response.status}`)
    return { canceled: false, ...result }
  })

  // 生成物只写入已设定的工作文件夹；每一份文件都要单独确认。
  ipcMain.handle('save-to-workspace', async (event, relativeUrl, filename, purpose) => {
    requireCurrentWindow(event)
    const root = await workspaceRoot()
    if (!root) throw new Error('请先设置工作文件夹')
    if (!validArtifactPath(relativeUrl) || !validFilename(filename)) {
      throw new Error('成果地址或文件名无效')
    }
    const reason = checkedPurpose(purpose)
    const extension = extname(filename)
    const stem = filename.slice(0, -extension.length || undefined)
    let destination = join(root, filename)
    for (let number = 2; number < 100; number++) {
      try { await access(destination); destination = join(root, `${stem} (${number})${extension}`) }
      catch { break }
    }
    const approval = await dialog.showMessageBox(win, {
      type: 'question', buttons: ['取消', '保存文件'], defaultId: 0, cancelId: 0,
      message: `将生成结果保存为“${basename(destination)}”？`,
      detail: `目标：${destination}\n用途：${reason}`,
    })
    if (approval.response !== 1) return { canceled: true }
    await writeFile(destination, await artifactBytes(relativeUrl), { flag: 'wx' })
    return { canceled: false, path: destination }
  })

  // 多文件项目先展示完整清单；确认后只在工作文件夹中新建目录，不覆盖旧项目。
  ipcMain.handle('save-project-to-workspace', async (event, manifestUrl, purpose, chatId) => {
    requireCurrentWindow(event)
    const root = await workspaceRoot()
    if (!root) throw new Error('请先设置工作文件夹')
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
      message: `在工作文件夹创建“${basename(folder)}”？`,
      detail: `目标：${folder}\n用途：${reason}\n文件（${manifest.files.length} 个）：\n${manifest.files.map(file => file.path).join('\n')}\n\n只创建新目录，不运行项目代码。`,
    })
    if (approval.response !== 1) return { canceled: true }
    await mkdir(folder)
    for (const file of manifest.files) {
      const path = projectFilePath(root, basename(folder), file.path)
      await mkdir(dirname(path), { recursive: true })
      await writeFile(path, file.content, { encoding: 'utf8', flag: 'wx' })
    }
    if (chatId) await rememberProject(chatId, root, folder)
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

  // 用户先选择现有文件，再选择新位置；只复制，不让模型指定任意路径。
  ipcMain.handle('copy-existing-file', async event => {
    requireCurrentWindow(event)
    const source = await dialog.showOpenDialog(win, {
      title: '选择要复制的文件', properties: ['openFile'],
    })
    if (source.canceled || !source.filePaths.length) return { canceled: true }
    const destination = await dialog.showSaveDialog(win, {
      title: '选择目标目录和文件名', defaultPath: basename(source.filePaths[0]),
    })
    if (destination.canceled || !destination.filePath) return { canceled: true }
    if (resolve(source.filePaths[0]).toLowerCase() === resolve(destination.filePath).toLowerCase()) {
      throw new Error('目标位置与原文件相同')
    }
    await copyFile(source.filePaths[0], destination.filePath, constants.COPYFILE_EXCL)
    return { canceled: false, filename: basename(destination.filePath) }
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
