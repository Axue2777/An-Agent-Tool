<script setup>
import { ref, onMounted, computed, watch, nextTick, onUnmounted } from 'vue'
import NewChatSetup from './components/NewChatSetup.vue'
import KnowledgePanel from './components/KnowledgePanel.vue'
import MemoryPanel from './components/MemoryPanel.vue'
import DevelopmentPanel from './components/DevelopmentPanel.vue'
import ApiSettings from './components/ApiSettings.vue'
import ThemeSettings from './components/ThemeSettings.vue'
import UsagePanel from './components/UsagePanel.vue'
import { Copy, Check, Square } from '@lucide/vue'
import { marked } from 'marked'
import { readChatStream } from './chat_stream'
import DOMPurify from 'dompurify'

const input = ref('')
const showNewChatSetup = ref(false)
const showKnowledgePanel = ref(false)
const showMemoryPanel = ref(false)
const isolatedMemoryEnabled = ref(true)
const sharedMemoryEnabled = ref(false)
const showProjectPanel = ref(false)
const showDevelopmentPanel = ref(false)
const showUsagePanel = ref(false)
const latestRun = ref(null)
const activeDevelopmentTask = ref(null)
const showPersonaEditor = ref(false)
const personaDraft = ref('')
const currentPersona = ref('')
const assistantNameDraft = ref('助手')
const currentAssistantName = ref('助手')
const renameTarget = ref(null)
const renameDraft = ref('')
const pendingAttachmentIds = ref([])
const selectedFiles = ref({ attachments: [], knowledge: [] })
const fileNotice = ref('')
const thinkingEnabled = ref(false)
const currentProvider = ref('deepseek')
const currentModel = ref('deepseek-flash')
const imageAvailable = ref(false)
const visionProvider = ref('')
const visionFallback = ref(false)
const desktopAvailable = Boolean(window.agentDesktop)
const permissionMode = ref('manual')
const permissionModeSaving = ref(false)
const pendingWorkspaceAction = ref(null)
const pendingArtifactSave = ref(null)
const pendingProjectRead = ref(null)
const pendingPickedFileRead = ref(null)
const workspaceActionBusy = ref(false)
const currentProject = ref(null)
const agentDrive = ref('')
const availableDrives = ref([])
const workspaceQuery = ref('')
const workspaceCandidates = ref([])
const workspaceSearching = ref(false)
const workspaceScanNote = ref('')
const backupBusy = ref(false)
const inputFormat = ref('markdown')
const outputFormat = ref('markdown')
const formatSaving = ref(false)
const projectCheckpoints = ref([])
const projectCheckResult = ref(null)
const projectPreview = ref(null)
const projectRepairAttempts = ref(0)
const messages = ref([])
const loading = ref(false)
const retryQuestion = ref(null)
// 只针对当前聊天的最后一次未完成任务显示“继续”；刷新后从数据库消息恢复。
const resumeCandidate = computed(() => {
  if (retryQuestion.value?.chatId === conversationId.value) return retryQuestion.value
  const last = messages.value[messages.value.length - 1]
  if (!last) return null
  const stopped = last.role === 'assistant' && last.content === '对话内容被主动停止'
  const interrupted = last.role === 'user' && latestRun.value?.user_message_id === last.id
    && ['interrupted', 'failed', 'stopped'].includes(latestRun.value.status)
  // 连接提前结束时后端可能来不及写失败状态；末尾只有用户消息也可显式继续。
  const incomplete = last.role === 'user' && !loading.value
  if (!stopped && !last.failed && !interrupted && !incomplete) return null
  const question = [...messages.value].reverse().find(message => message.role === 'user')
  return question ? { question: question.content,
    status: stopped ? '主动停止' : interrupted || incomplete ? '运行中断' : '执行失败',
    reason: question.failure_reason || latestRun.value?.error || '' } : null
})
// 控制下一次发送是否允许联网搜索。
const webSearchEnabled = ref(true)

// 后端总开关决定是否可用，原按钮控制本轮是否允许。
const searchAvailable = ref(false)
function applyApiSettings(settings) {
  currentProvider.value = settings.provider
  currentModel.value = settings[`${settings.provider}_model`] || ''
  visionProvider.value = settings.vision_provider || ''
  visionFallback.value = !!settings.fallback_enabled && visionProvider.value !== 'zhipu' && !!settings.has_zhipu_key
  imageAvailable.value = !!visionProvider.value
  if (settings.provider !== 'deepseek') thinkingEnabled.value = false
  searchAvailable.value = settings.search_enabled && settings.search_configured
  webSearchEnabled.value = searchAvailable.value
}

const error = ref('')
const conversationId = ref(null)
// 列表从后端读取，不再读取浏览器中的完整聊天内容。
const savedChats = ref([])
// 搜索只改变展示列表，不修改原始聊天记录。
const historyQuery = ref('')

const filteredChats = computed(() => {
  const keyword = historyQuery.value.trim().toLowerCase()
  if (!keyword) return savedChats.value
  return savedChats.value.filter(chat =>
    (chat.title || '').toLowerCase().includes(keyword),
  )
})
const sidebarOpen = ref(true)
const menuChatId = ref(null)
const progress = ref('')
const streamingText = ref('')
const streamingReasoning = ref('')
const messageList = ref(null)
const followLatest = ref(true)
// 当前任务编号和停止请求状态。
const activeTaskId = ref(null)
const stopping = ref(false)
const exporting = ref(false)
// 标题跟随当前选中的会话。
const currentChatTitle = computed(() => {
  const chat = savedChats.value.find(item => item.id === conversationId.value)
  return chat?.title || 'Agent 聊天'
})
// 顶部只显示真实用过的模型，另把当前选择的模型标成“下一轮”。
const modelUsages = computed(() => {
  const used = new Map()
  for (const message of messages.value) {
    if (message.role === 'assistant' && message.provider && message.model) {
      used.set(`${message.provider}/${message.model}`, `${message.provider} · ${message.model}`)
    }
    for (const step of message.tool_steps || []) {
      const result = step.result || {}
      if (result.provider && result.model) {
        used.set(`${result.provider}/${result.model}`, `${result.provider} · ${result.model}`)
      }
    }
  }
  return [...used.values()]
})
const allFiles = computed(() => [
  ...selectedFiles.value.attachments.map(file => ({ ...file, source: '附件' })),
  ...selectedFiles.value.knowledge.map(file => ({ ...file, source: '资料库' })),
])
// 从已保存的工具记录恢复本聊天用过的工作文件，重新打开聊天后仍能看见。
const workspaceFiles = computed(() => {
  const used = new Map()
  for (const message of messages.value) {
    for (const step of message.tool_steps || []) {
      if (step.name !== 'workspace_action' || step.result?.error) continue
      try {
        const args = JSON.parse(step.arguments)
        if (args.path && args.path !== '.' && args.operation !== 'list') {
          used.set(args.path, { path: args.path, operation: args.operation })
        }
      } catch { /* 旧版记录可能没有标准 JSON 参数 */ }
    }
  }
  return [...used.values()].slice(-30)
})
const readFileIds = computed(() => {
  const ids = new Set()
  for (const message of messages.value) {
    for (const step of message.tool_steps || []) {
      if (step.name === 'read_attachment') {
        try { ids.add(JSON.parse(step.arguments).file_id) } catch { /* 旧记录格式不正确 */ }
      }
      if (step.name === 'search_knowledge') {
        for (const match of step.result?.matches || []) if (match.file_id) ids.add(match.file_id)
      }
      if (step.name === 'lookup_inventory' && step.result?.file_id) ids.add(step.result.file_id)
    }
    if (message.role === 'user' && message.content.startsWith('识图：')) {
      const match = message.content.match(/\(([0-9a-f-]{36})\)/i)
      if (match) ids.add(match[1])
    }
  }
  return ids
})
async function refreshFiles(id = conversationId.value) {
  if (!id) { selectedFiles.value = { attachments: [], knowledge: [] }; return }
  try {
    const data = await requestJson(`/chat/history/${encodeURIComponent(id)}/files`)
    if (conversationId.value === id) selectedFiles.value = data
  } catch (cause) {
    if (conversationId.value === id) error.value = `文件列表读取失败：${cause.message}`
  }
}

function openPersonaEditor() {
  personaDraft.value = currentPersona.value
  assistantNameDraft.value = currentAssistantName.value
  showPersonaEditor.value = true
}

async function savePersona() {
  if (!conversationId.value || loading.value) return
  loading.value = true
  try {
    const data = await requestJson(`/chat/history/${conversationId.value}/assistant`, {
      method: 'PATCH', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ persona: personaDraft.value,
        assistant_name: assistantNameDraft.value.trim() }),
    })
    currentPersona.value = data.persona
    currentAssistantName.value = data.assistant_name
    showPersonaEditor.value = false
  } catch (cause) { error.value = cause.message }
  finally { loading.value = false }
}

async function inspectImage(file) {
  if (loading.value || !conversationId.value) return
  const question = window.prompt(`想了解“${file.filename}”的什么内容？`, '请描述这张图片的内容和重要细节。')
  if (!question?.trim()) return
  // 对话框明确告知图片名与接收方，取消时不会发生网络上传。
  const receiver = visionProvider.value
  const fallbackNotice = visionFallback.value ? '若该模型明确不支持图片输入，会再发送给智谱。' : ''
  if (!receiver || !window.confirm(`将“${file.filename}”发送给${receiver}视觉 API 识图？${fallbackNotice}`)) return
  loading.value = true
  progress.value = `正在使用${receiver}识图…`
  error.value = ''
  try {
    const data = await requestJson(`/chat/history/${conversationId.value}/analyze-image`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ file_id: file.id, question: question.trim() }),
    })
    messages.value.push({ role: 'user', content: `识图：${file.filename}（${file.id}）\n${question.trim()}` })
    messages.value.push({ role: 'assistant', content: data.reply,
      provider: data.provider, model: data.model })
    await loadHistory()
  } catch (cause) { error.value = cause.message }
  finally { progress.value = ''; loading.value = false }
}
// 仅展示本轮实时进度，最终执行记录仍由后端保存。
const liveToolSteps = ref([])
// 记录哪条消息刚复制成功，以及恢复图标的定时器。
const copiedMessage = ref(null)
let copyTimer = null

// 复制原始 Markdown，而不是页面转换后的 HTML。
async function copyMessage(message) {
  try {
    await navigator.clipboard.writeText(message.content)
    copiedMessage.value = message
    clearTimeout(copyTimer)
    copyTimer = setTimeout(() => {
      copiedMessage.value = null
    }, 1500)
  } catch {
    error.value = '复制失败，请检查浏览器的剪贴板权限。'
  }
}

// 下载服务器保存的记录，失败时在当前页面显示错误。
async function exportChat() {
  const id = conversationId.value
  if (!id || loading.value || exporting.value) return
  exporting.value = true
  error.value = ''
  try {
    const response = await fetch(`/chat/history/${id}/export`)
    if (!response.ok) {
      const data = await response.json().catch(() => null)
      throw new Error(data?.detail || `导出失败：${response.status}`)
    }
    // Blob 是文件数据；临时地址供浏览器触发下载。
    const url = URL.createObjectURL(await response.blob())
    const link = document.createElement('a')
    link.href = url
    link.download = `chat-${id}.md`
    document.body.appendChild(link)
    link.click()
    link.remove()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  } catch (err) {
    error.value = err.message
  } finally {
    exporting.value = false
  }
}

// 仅桌面版可以调出系统“另存为”；网页仍保留普通下载链接。
async function saveArtifactToFolder(step) {
  if (!desktopAvailable) return
  const url = step.result?.download_url || step.result?.image_url
  const names = {
    save_report: 'report.md', save_presentation: 'presentation.pptx',
    generate_image: 'generated.png', save_document: 'document.docx',
    save_spreadsheet: 'spreadsheet.xlsx', save_pdf: 'document.pdf',
  }
  const filename = step.result?.filename || names[step.name] || 'file.txt'
  try {
    const result = await window.agentDesktop.saveArtifact(url, filename)
    if (!result.canceled) fileNotice.value = `已保存到你选择的位置：${result.filename}`
  } catch (cause) { error.value = `保存文件失败：${cause.message}` }
}

// 项目保存前由桌面窗口列出全部文件和目标目录，用户确认后才创建目录。
async function saveGeneratedProject(step, requestText = '保存聊天中生成的代码项目') {
  if (!desktopAvailable || !step.result?.manifest_url) return
  try {
    const saved = await window.agentDesktop.saveProjectToWorkspace(
      step.result.manifest_url, requestText.slice(0, 300), conversationId.value)
    if (!saved.canceled) {
      fileNotice.value = `项目已创建：${saved.path}（${saved.fileCount} 个文件）`
      await refreshProjectInfo()
    }
    return saved
  } catch (cause) { error.value = `保存项目失败：${cause.message}` }
}

// 项目工具的参数包含全部源代码，执行记录只展示摘要，避免长代码撑坏聊天界面。
function visibleToolArguments(step) {
  if (step.name === 'workspace_action') {
    try {
      const args = JSON.parse(step.arguments)
      return `${args.operation}${args.run_action ? ` · ${args.runtime} · ${args.run_action}` : ''}：${args.path}${args.destination ? ` → ${args.destination}` : ''}；用途：${args.purpose}`
    } catch { return '工作文件夹操作' }
  }
  if (!['create_project', 'add_project_files', 'propose_project_changes'].includes(step.name)) return step.arguments
  try {
    const args = JSON.parse(step.arguments)
    return `项目：${args.project_name || args.draft_id || '当前项目'}；文件数：${args.files?.length || 0}`
  } catch { return '项目文件已提交' }
}

async function refreshProjectInfo() {
  if (!desktopAvailable || !conversationId.value) {
    currentProject.value = null
    projectCheckpoints.value = []
    return
  }
  const id = conversationId.value
  const project = await window.agentDesktop.getProject(id)
  if (conversationId.value !== id) return
  currentProject.value = project
  const checkpoints = project ? await window.agentDesktop.listProjectCheckpoints(id) : []
  if (conversationId.value === id) projectCheckpoints.value = checkpoints
}

// 每段聊天只恢复自己的开发任务；切换聊天时不借用上一段的任务编号。
async function refreshDevelopmentTask() {
  const id = conversationId.value
  if (!id) { activeDevelopmentTask.value = null; return }
  const data = await requestJson(`/chat/history/${encodeURIComponent(id)}/dev-tasks`)
  if (conversationId.value === id) {
    activeDevelopmentTask.value = (data.tasks || []).find(item => item.status === 'active') || null
  }
}

async function refreshLatestRun() {
  const id = conversationId.value
  if (!id) { latestRun.value = null; return }
  const data = await requestJson(`/chat/history/${encodeURIComponent(id)}/runs`)
  if (conversationId.value === id) latestRun.value = data.runs?.[0] || null
}

function continueDevelopmentTask(task) {
  if (!task || loading.value) return
  showDevelopmentPanel.value = false
  input.value = '请继续当前开发任务，先检查已完成步骤，再完成剩余步骤并更新计划。'
  send()
}

watch(conversationId, () => {
  retryQuestion.value = null
  // 切换聊天立即清空旧项目，异步读取完成前不会把上一聊天的项目带入本轮请求。
  currentProject.value = null
  workspaceCandidates.value = []
  projectCheckpoints.value = []
  showProjectPanel.value = false
  showDevelopmentPanel.value = false
  activeDevelopmentTask.value = null
  latestRun.value = null
  projectPreview.value = null
  projectCheckResult.value = null
  refreshProjectInfo().catch(cause => { error.value = `读取项目信息失败：${cause.message}` })
  refreshDevelopmentTask().catch(cause => { error.value = `读取开发任务失败：${cause.message}` })
  refreshLatestRun().catch(cause => { error.value = `读取任务状态失败：${cause.message}` })
})

async function chooseExistingProject() {
  if (!desktopAvailable || !conversationId.value || loading.value) return
  try {
    const result = await window.agentDesktop.chooseProject(conversationId.value)
    if (!result.canceled) {
      await refreshProjectInfo()
      fileNotice.value = `当前聊天已选项目：${result.path}`
    }
  } catch (cause) { error.value = `选择项目失败：${cause.message}` }
}

// 只读取目录名称寻找候选；绑定时桌面主进程会再次弹窗确认完整路径。
async function findProjectFromNeed() {
  if (!desktopAvailable || !conversationId.value || workspaceSearching.value) return
  workspaceSearching.value = true
  workspaceCandidates.value = []
  workspaceScanNote.value = ''
  try {
    const result = await window.agentDesktop.findWorkspaces(conversationId.value, workspaceQuery.value.trim())
    workspaceCandidates.value = result.candidates || []
    workspaceScanNote.value = result.truncated
      ? `找到 ${workspaceCandidates.value.length} 个候选；扫描达到时间或数量上限。`
      : `找到 ${workspaceCandidates.value.length} 个候选。`
  } catch (cause) { error.value = `查找工作区失败：${cause.message}` }
  finally { workspaceSearching.value = false }
}

// 磁盘范围由用户明确设置，模型只能在这个磁盘里寻找或创建项目。
async function changeAgentDrive(event) {
  const letter = event.target.value
  if (!desktopAvailable || !letter || loading.value) return
  try {
    const saved = await window.agentDesktop.setAgentDrive(letter)
    agentDrive.value = saved.drive
    availableDrives.value = saved.available
    workspaceCandidates.value = []
    workspaceScanNote.value = `Agent 现在只会在 ${saved.drive} 寻找或创建项目。`
  } catch (cause) {
    error.value = `设置允许磁盘失败：${cause.message}`
    event.target.value = agentDrive.value.slice(0, 1)
  }
}

async function bindFoundProject(candidate) {
  if (loading.value || workspaceSearching.value) return
  try {
    const result = await window.agentDesktop.bindFoundWorkspace(conversationId.value, candidate.token)
    if (result.canceled) return
    await refreshProjectInfo()
    workspaceCandidates.value = []
    fileNotice.value = `当前聊天已选工作项目文件夹：${result.path}`
  } catch (cause) { error.value = `绑定工作区失败：${cause.message}` }
}

async function createDataBackup() {
  if (!desktopAvailable || backupBusy.value || loading.value) return
  backupBusy.value = true
  try {
    const result = await window.agentDesktop.createBackup()
    if (!result.canceled) fileNotice.value = `备份已保存：${result.path}（不含 API 密钥）`
  } catch (cause) { error.value = `备份失败：${cause.message}` }
  finally { backupBusy.value = false }
}

async function restoreDataBackup() {
  if (!desktopAvailable || backupBusy.value || loading.value) return
  backupBusy.value = true
  try {
    const result = await window.agentDesktop.restoreBackup()
    if (!result.canceled && result.restart_required) await window.agentDesktop.restartForRestore()
  } catch (cause) { error.value = `恢复失败：${cause.message}` }
  finally { backupBusy.value = false }
}

async function clearCurrentProject() {
  if (!desktopAvailable || !conversationId.value || loading.value) return
  try {
    await window.agentDesktop.clearProject(conversationId.value)
    currentProject.value = null
    projectCheckpoints.value = []
    fileNotice.value = '已解除当前聊天的项目绑定；磁盘文件未删除。'
  } catch (cause) { error.value = `解除项目失败：${cause.message}` }
}

// 格式是当前聊天的设置，后端保存后才用于下一轮模型请求。
async function saveFormats() {
  if (!conversationId.value || loading.value || formatSaving.value) return
  formatSaving.value = true
  try {
    await requestJson(`/chat/history/${conversationId.value}/formats`, {
      method: 'PATCH', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ input_format: inputFormat.value, output_format: outputFormat.value }),
    })
  } catch (cause) {
    error.value = `保存格式失败：${cause.message}`
    try {
      const chat = await requestJson(`/chat/history/${conversationId.value}`)
      inputFormat.value = chat.input_format || 'markdown'
      outputFormat.value = chat.output_format || 'markdown'
    } catch { /* 保留原始错误提示 */ }
  } finally { formatSaving.value = false }
}

async function openProjectPreview(step) {
  if (!desktopAvailable || !step.result?.changes_url) return
  try {
    const data = await window.agentDesktop.previewProjectChanges(
      conversationId.value, step.result.changes_url)
    projectPreview.value = { ...data, url: step.result.changes_url }
  } catch (cause) { error.value = `预览项目改动失败：${cause.message}` }
}

async function applyProjectPreview() {
  if (!projectPreview.value || loading.value) return
  const preview = projectPreview.value
  loading.value = true
  try {
    const result = await window.agentDesktop.applyProjectChanges(
      conversationId.value, preview.url, '应用当前聊天提出的代码修改')
    projectPreview.value = null
    if (!result.canceled) {
      fileNotice.value = `已修改 ${result.files.length} 个文件，检查点已保存。`
      await refreshProjectInfo()
    }
    if (result.canceled) return
  } catch (cause) { error.value = `应用项目改动失败：${cause.message}`; return }
  finally { loading.value = false }
  await checkCurrentProject(true)
}

async function restoreProject(id) {
  if (!desktopAvailable || loading.value) return
  loading.value = true
  try {
    const result = await window.agentDesktop.restoreProjectCheckpoint(conversationId.value, id)
    if (!result.canceled) {
      fileNotice.value = `已恢复 ${result.restored.length} 个文件。`
      await refreshProjectInfo()
    }
  } catch (cause) { error.value = `恢复检查点失败：${cause.message}` }
  finally { loading.value = false }
}

// 检查失败后，最多自动发起三轮修复；每一轮改动仍需用户预览和确认。
async function checkCurrentProject(autoRepair = false) {
  if (!desktopAvailable || !currentProject.value || loading.value) return
  loading.value = true
  progress.value = '正在隔离环境检查项目…'
  let result = null
  try {
    result = await window.agentDesktop.runProjectChecks(conversationId.value)
    if (result.canceled) return
    projectCheckResult.value = result
    fileNotice.value = result.passed
      ? (result.check_kind === 'syntax' ? '语法检查通过；尚未运行项目测试。' : '项目测试通过。')
      : '项目检查失败，输出已显示在下方。'
  } catch (cause) { error.value = `项目检查失败：${cause.message}`; return }
  finally { loading.value = false; progress.value = '' }
  if (result.passed) { projectRepairAttempts.value = 0; return }
  if (autoRepair && projectRepairAttempts.value < 3) {
    projectRepairAttempts.value += 1
    input.value = `当前项目隔离检查失败。检查命令：${result.command}\n输出：\n${result.output.slice(-4500)}\n请读取当前项目，修复导致失败的代码，并提交改动预览。`
    await send()
  }
}

// 安装版无需寻找隐藏的终端窗口，直接打开当前用户的后台日志目录。
async function openBackendLogs() {
  if (!desktopAvailable) return
  try { await window.agentDesktop.openBackendLogs() }
  catch (cause) { error.value = `打开后台日志失败：${cause.message}` }
}

async function readWorkspaceFile() {
  if (!desktopAvailable || loading.value) return false
  const draft = input.value
  if (!conversationId.value && !(await newChat())) return false
  input.value = draft
  loading.value = true
  error.value = ''
  try {
    const purpose = input.value.trim() || '阅读所选文件并回答后续问题'
    const picked = await window.agentDesktop.pickWorkspaceFile(conversationId.value)
    if (picked.canceled) return false
    const assessment = await window.agentDesktop.assessPickedWorkspaceFile(
      conversationId.value, picked.token, purpose)
    const approved = await new Promise(resolve => {
      pendingPickedFileRead.value = { ...picked, purpose, assessment,
        provider: `${currentProvider.value} / ${currentModel.value}`, resolve }
    })
    if (!approved) return false
    const result = await window.agentDesktop.readPickedWorkspaceFile(
      conversationId.value, picked.token, purpose, assessment.id, true)
    if (!result.canceled) {
      await refreshFiles()
      if (result.kind === 'image') {
        fileNotice.value = `已选中图片“${result.filename}”；请在文件框点击“识图”并单独确认。`
        return false
      }
      pendingAttachmentIds.value.push(result.file_id)
      fileNotice.value = `已读取本机文件“${result.filename}”；发送问题后模型才会使用。`
      return true
    }
    return false
  } catch (cause) { error.value = `读取本机文件失败：${cause.message}`; return false }
  finally { loading.value = false }
}

function answerPickedFileRead(allow) {
  const request = pendingPickedFileRead.value
  if (!request) return
  pendingPickedFileRead.value = null
  request.resolve(allow)
}

// 对模型正文中的成果链接先检查是否真的存在，失败时留在聊天页。
async function openMessageLink(event) {
  const link = event.target.closest?.('a')
  if (!link) return
  let url
  try { url = new URL(link.href, location.href) }
  catch { event.preventDefault(); error.value = '链接地址无效'; return }
  if (url.origin !== location.origin) {
    if (!['https:', 'http:'].includes(url.protocol)) event.preventDefault()
    return
  }
  event.preventDefault()
  if (!/^\/chat\/files\/[0-9a-f-]{36}\/[0-9a-f-]{36}$/.test(url.pathname)) {
    error.value = '文件地址无效，生成可能未成功；请查看执行记录。'
    return
  }
  try {
    const response = await fetch(url.pathname)
    if (!response.ok) throw new Error(`HTTP ${response.status}`)
    const blobUrl = URL.createObjectURL(await response.blob())
    const download = document.createElement('a')
    download.href = blobUrl
    download.download = response.headers.get('content-disposition')?.match(/filename="?([^";]+)/)?.[1] || '成果文件'
    document.body.appendChild(download)
    download.click()
    download.remove()
    setTimeout(() => URL.revokeObjectURL(blobUrl), 1000)
  } catch (cause) { error.value = `文件尚未生成：${cause.message}` }
}

async function removeDisplayedFile(file) {
  if (loading.value || !conversationId.value) return
  if (!window.confirm(`从当前聊天删除“${file.filename}”？`)) return
  loading.value = true
  try {
    const id = encodeURIComponent(conversationId.value)
    const route = file.source === '资料库' ? 'knowledge' : 'attachments'
    await requestJson(`/chat/history/${id}/${route}/${encodeURIComponent(file.id)}`,
      { method: 'DELETE' })
    pendingAttachmentIds.value = pendingAttachmentIds.value.filter(item => item !== file.id)
    await refreshFiles()
  } catch (cause) { error.value = cause.message }
  finally { loading.value = false }
}

function selectAttachmentForNextTurn(file) {
  if (loading.value || file.source !== '附件' || file.kind === 'image') return
  const purpose = input.value.trim() || '阅读并分析文件内容'
  if (!window.confirm(`允许模型在下一条消息中读取“${file.filename}”？\n用途：${purpose}`)) return
  if (!pendingAttachmentIds.value.includes(file.id)) pendingAttachmentIds.value.push(file.id)
  fileNotice.value = `已选择“${file.filename}”，发送下一条消息后模型才能读取。`
}

// Markdown 转换后再清理 HTML，避免直接插入不可信内容。
function renderMarkdown(content) {
  return DOMPurify.sanitize(marked.parse(content || '', { async: false }))
}

// 用户向上查看历史时暂停自动滚动。
function handleMessageScroll() {
  const element = messageList.value
  if (!element) return
  const distance = element.scrollHeight - element.scrollTop - element.clientHeight
  followLatest.value = distance < 80
}

async function scrollToLatest() {
  await nextTick()
  const element = messageList.value
  if (element) element.scrollTop = element.scrollHeight
}

function resumeFollowing() {
  followLatest.value = true
  scrollToLatest()
}

watch(
  [messages, progress, loading, streamingText, streamingReasoning],
  () => {
    if (followLatest.value) scrollToLatest()
  },
  { deep: true },
)

function toggleChatMenu(id) {
  menuChatId.value = menuChatId.value === id ? null : id
}

// 所有 JSON 接口统一检查 HTTP 状态，并显示 Go 后端返回的错误详情。
async function requestJson(url, options = {}) {
  const response = await fetch(url, options)
  const data = await response.json().catch(() => null)
  if (!response.ok) {
    const detail = typeof data?.detail === 'string'
      ? data.detail
      : JSON.stringify(data?.detail || data || '服务器未返回 JSON 详情')
    throw new Error(`请求失败：${response.status}，${detail}`)
  }
  if (data === null) throw new Error('接口未返回 JSON，请检查后端和 Vite 代理')
  return data
}

function applyMemorySettings(settings) {
  isolatedMemoryEnabled.value = settings.isolated_memory_enabled
  sharedMemoryEnabled.value = settings.shared_memory_enabled
}

// 浏览器只保留选中的编号，不再写入完整消息。
function rememberSelectedChat() {
  try {
    if (conversationId.value) {
      localStorage.setItem('agent-selected-chat', conversationId.value)
    } else {
      localStorage.removeItem('agent-selected-chat')
    }
  } catch {
    error.value = '无法记住选中状态；数据库中的聊天不受影响。'
  }
}

// 当前选中的聊天始终放在列表最前面，其余保持后端顺序。
function putSelectedFirst() {
  const selected = savedChats.value.find(item => item.id === conversationId.value)
  if (!selected) return
  savedChats.value = [
    selected,
    ...savedChats.value.filter(item => item.id !== selected.id),
  ]
}

// 列表接口只取标题和编号；完整消息等点击时再加载。
async function loadHistory() {
  const data = await requestJson('/chat/history')
  savedChats.value = data.conversations
  putSelectedFirst()
}

// 从搜索工具结果中提取链接，并去重、过滤非 HTTP 地址。
function searchSources(message) {
  const sources = new Map()
  for (const step of message.tool_steps || []) {
    if (step.name !== 'search_web') continue
    const items = Array.isArray(step.result?.sources)
      ? step.result.sources : []
    for (const item of items) {
      try {
        const url = new URL(item.url)
        if (!['http:', 'https:'].includes(url.protocol)) continue
        if (url.username || url.password) continue
        if (!sources.has(url.href)) {
          sources.set(url.href, {
            url: url.href,
            title: item.title || url.hostname,
            domain: url.hostname,
          })
        }
      } catch {
        // 地址格式不合法时跳过，不影响其他来源。
      }
    }
  }
  return [...sources.values()]
}

// 每段聊天使用独立的存储键，避免草稿混到其他聊天。
function saveDraft(id, text) {
  if (!id) return
  try {
    const key = `agent-draft:${id}`
    if (text) localStorage.setItem(key, text)
    else localStorage.removeItem(key)
  } catch {
    error.value = '草稿保存失败，请检查浏览器存储空间或权限。'
  }
}

// 没有草稿时返回空字符串；读取失败不阻止打开聊天。
function readDraft(id) {
  try {
    return localStorage.getItem(`agent-draft:${id}`) || ''
  } catch {
    error.value = '草稿读取失败，聊天记录不受影响。'
    return ''
  }
}

// 输入变化时立即保存；清空输入框时同时删除草稿。
watch(input, text => {
  saveDraft(conversationId.value, text)
}, { flush: 'sync' })

// 把后端返回的会话详情应用到聊天区域。
function applyChat(chat) {
  conversationId.value = chat.id
  messages.value = chat.messages.map(message => ({ ...message }))
  currentPersona.value = chat.persona || ''
  currentAssistantName.value = chat.assistant_name || '助手'
  inputFormat.value = chat.input_format || 'markdown'
  outputFormat.value = chat.output_format || 'markdown'
  isolatedMemoryEnabled.value = chat.isolated_memory_enabled ?? true
  sharedMemoryEnabled.value = chat.shared_memory_enabled ?? false
  pendingAttachmentIds.value = []
  fileNotice.value = ''
  refreshFiles(chat.id)
  // 先清理旧错误，再读取当前会话的草稿。
  error.value = ''
  input.value = readDraft(chat.id)
  streamingText.value = ''
  streamingReasoning.value = ''
  followLatest.value = true
  menuChatId.value = null
  showKnowledgePanel.value = false
  showMemoryPanel.value = false
  putSelectedFirst()
  rememberSelectedChat()
}

// 创建成功后才切换页面，失败时保留当前聊天。
async function newChat(settings = {}) {
  if (loading.value) return false
  loading.value = true
  error.value = ''
  progress.value = '正在新建聊天…'
  try {
    const chat = await requestJson('/chat/history', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(settings),
    })
    const { messages: unusedMessages, ...metadata } = chat
    savedChats.value = [metadata, ...savedChats.value]
    // 创建成功后清空旧筛选，确保新会话在左侧可见并显示选中背景。
    historyQuery.value = ''
    applyChat(chat)
    return chat
  } catch (err) {
    error.value = err.message
    return false
  } finally {
    progress.value = ''
    loading.value = false
  }
}

// 先创建会话取得编号，再把所选资料上传到该会话。
async function createConfiguredChat({ title, persona, assistant_name, files }) {
  if (files.length && !window.confirm(`允许把所选的 ${files.length} 个文件加入新聊天资料库，供当前模型按需读取？`)) return
  const chat = await newChat({ title, persona, assistant_name })
  if (!chat) return
  showNewChatSetup.value = false
  if (!files.length) return
  loading.value = true
  error.value = ''
  try {
    for (const file of files) {
      const form = new FormData()
      form.append('file', file)
      const response = await fetch(`/chat/history/${chat.id}/knowledge`, {
        method: 'POST', body: form,
      })
      if (!response.ok) {
        const detail = await response.json().catch(() => ({}))
        throw new Error(`${file.name}：${detail.detail || response.status}`)
      }
    }
  } catch (cause) {
    error.value = `部分资料上传失败：${cause.message}。可在资料库中重试。`
  } finally {
    loading.value = false
  }
}

// 点击历史时请求详情，不再从 localStorage 恢复消息。
async function openChat(chat) {
  if (loading.value) return
  loading.value = true
  error.value = ''
  progress.value = '正在读取聊天…'
  try {
    const detail = await requestJson(`/chat/history/${encodeURIComponent(chat.id)}`)
    applyChat(detail)
  } catch (err) {
    error.value = err.message
  } finally {
    progress.value = ''
    loading.value = false
  }
}

// PATCH 成功后再更新本地标题，避免页面改名但数据库没有改。
function renameChat(chat) {
  if (loading.value || !chat) return
  menuChatId.value = null
  renameTarget.value = chat
  renameDraft.value = chat.title
}

async function saveRename() {
  const chat = renameTarget.value
  const title = renameDraft.value.trim()
  if (!chat || loading.value || !title) return
  loading.value = true
  error.value = ''
  try {
    const result = await requestJson(`/chat/history/${encodeURIComponent(chat.id)}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ title: title.slice(0, 60) }),
    })
    chat.title = result.title
    renameTarget.value = null
  } catch (err) {
    error.value = err.message
  } finally {
    loading.value = false
  }
}

// 只删除数据库会话；现有后端仍保留磁盘上的 Markdown 和附件。
async function deleteChat(chat) {
  if (loading.value) return
  menuChatId.value = null
  if (!window.confirm(`删除聊天“${chat.title}”？Markdown 文件仍保留。`)) return
  loading.value = true
  error.value = ''
  try {
    await requestJson(`/chat/history/${encodeURIComponent(chat.id)}`, {
      method: 'DELETE',
    })
    // 后端删除成功后，才清除这段聊天的本地草稿。
    saveDraft(chat.id, '')
    savedChats.value = savedChats.value.filter(item => item.id !== chat.id)
    if (conversationId.value === chat.id) {
      conversationId.value = null
      messages.value = []
      selectedFiles.value = { attachments: [], knowledge: [] }
      currentPersona.value = ''
      input.value = ''
      streamingText.value = ''
      rememberSelectedChat()
    }
  } catch (err) {
    error.value = err.message
  } finally {
    loading.value = false
  }
}

// Enter 发送，Shift+Enter 换行；中文输入法选字时不发送。
function handleComposerKeydown(event) {
  // 其他按键和 Shift+Enter 保留输入框原来的行为。
  if (event.key !== 'Enter' || event.shiftKey) return

  // 中文输入法按 Enter 确认文字时，不触发发送。
  if (event.isComposing || event.keyCode === 229) return

  // 阻止普通 Enter 在输入框中插入换行。
  event.preventDefault()

  // 按住 Enter 或正在等待回答时，不重复发送。
  if (event.repeat || loading.value) return

  // 复用现有发送函数，空消息仍由 send 拦截。
  send()
}


// 这里只请求停止，任务是否结束由后端事件流确认。
async function stopGeneration() {
  const id = activeTaskId.value
  if (!id || stopping.value) return
  stopping.value = true

  try {
    await window.agentDesktop?.cancelWorkspaceTask?.(id)
    await requestJson(`/chat/tasks/${id}/cancel`, { method: 'POST' })
    // 请求被接受不等于任务已结束，此处不解除 loading。
  } catch (err) {
    // 只更新原任务，避免迟到的响应影响下一轮任务。
    if (activeTaskId.value === id) {
      stopping.value = false
      error.value = `停止失败：${err.message}`
    }
  }
}

// 用户逐项确认后，桌面主进程才真正操作工作文件夹；结果返回给正在等待的 Agent。
// 选中旧项目时，在底部确认本轮快照读取，结果再交回发送流程。
function answerProjectRead(allow) {
  const request = pendingProjectRead.value
  if (!request) return
  pendingProjectRead.value = null
  request.resolve({ allow, approved: allow })
}

// 权限模式由桌面主进程保存；切换模式不会改变当前已发出的操作评分。
async function changePermissionMode() {
  if (!desktopAvailable || permissionModeSaving.value) return
  permissionModeSaving.value = true
  try {
    const saved = await window.agentDesktop.setPermissionMode(permissionMode.value)
    permissionMode.value = saved.mode
  } catch (cause) {
    permissionMode.value = (await window.agentDesktop.getPermissionMode()).mode
    error.value = `保存权限模式失败：${cause.message}`
  } finally { permissionModeSaving.value = false }
}

// 后端事件放入 Vue ref 后会变成 Proxy；Electron IPC 只能接收可克隆的普通数据。
function plainWorkspaceArgs(args) {
  return JSON.parse(JSON.stringify(args))
}

async function assessPendingWorkspaceAction(item) {
  if (!item || pendingWorkspaceAction.value?.request_id !== item.request_id) return
  pendingWorkspaceAction.value.assessing = true
  pendingWorkspaceAction.value.assessmentError = ''
  try {
    const assessment = await window.agentDesktop.assessWorkspaceAction(
      item.conversation_id, plainWorkspaceArgs(item.arguments), item.task_id)
    if (pendingWorkspaceAction.value?.request_id !== item.request_id) return
    pendingWorkspaceAction.value.assessment = assessment
    progress.value = assessment.requires_approval
      ? assessment.available === false ? '评分失败，等待你决定是否允许本次操作…'
        : `等待你确认文件操作（风险 ${assessment.score}/10）…`
      : `AI 已评估为低风险（${assessment.score}/10），正在执行…`
    if (!assessment.requires_approval) queueMicrotask(() => answerWorkspaceAction(true, true))
  } catch (cause) {
    if (pendingWorkspaceAction.value?.request_id === item.request_id) {
      pendingWorkspaceAction.value.assessmentError = cause.message
      progress.value = '操作校验失败，请检查路径后重试或拒绝…'
    }
  } finally {
    if (pendingWorkspaceAction.value?.request_id === item.request_id) {
      pendingWorkspaceAction.value.assessing = false
    }
  }
}

async function answerWorkspaceAction(allow, automatic = false) {
  const item = pendingWorkspaceAction.value
  if (!item || workspaceActionBusy.value || (allow && !item.assessment?.id)) return
  workspaceActionBusy.value = true
  // 明确告知后端这是用户拒绝，而非工具故障；Agent 可改用其他办法，但不得重试同一路径。
  let result = { error: '用户拒绝本次文件操作', code: 'user_denied', executed: false }
  try {
    if (allow && !stopping.value && activeTaskId.value === item.task_id) {
      result = await window.agentDesktop.workspaceAction(
        item.conversation_id, plainWorkspaceArgs(item.arguments),
        `${currentProvider.value} / ${currentModel.value}`, item.task_id,
        item.assessment.id, !automatic)
    }
  } catch (cause) { result = { error: cause.message } }
  try {
    await requestJson(`/chat/tasks/${item.task_id}/workspace/${item.request_id}`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ result }),
    })
  } catch (cause) { if (!stopping.value) error.value = `文件操作结果回传失败：${cause.message}` }
  if (pendingWorkspaceAction.value?.request_id === item.request_id) pendingWorkspaceAction.value = null
  workspaceActionBusy.value = false
}

function answerArtifactSave(allow) {
  const pending = pendingArtifactSave.value
  if (!pending) return
  pendingArtifactSave.value = null
  pending.resolve(allow)
}

// 工具真的生成了文件后，优先保存到本聊天的项目；沿用同一套评分和权限模式。
async function saveArtifactIntoProject(url, filename, purpose) {
  const chatId = conversationId.value
  if (!desktopAvailable || !chatId || !currentProject.value) return null
  const safeName = String(filename || '成果文件.md').split(/[\\/]/).at(-1)
  if (!safeName || safeName === '.' || safeName === '..') throw new Error('生成文件名无效')
  const base = { operation: 'save_artifact', path: safeName,
    artifact_url: url, purpose: purpose.slice(0, 300) }
  for (let attempt = 0; attempt < 2; attempt++) {
    const args = attempt === 0 ? base : { ...base,
      path: safeName.replace(/(\.[^.]+)?$/, `-${Date.now()}$1`) }
    const assessment = await window.agentDesktop.assessWorkspaceAction(chatId, args, chatId)
    let approved = false
    if (assessment.requires_approval) {
      const allow = await new Promise(resolve => {
        pendingArtifactSave.value = { path: args.path, purpose, assessment, resolve }
      })
      if (!allow) return { canceled: true }
      approved = true
    }
    try {
      return await window.agentDesktop.workspaceAction(chatId, args,
        `${currentProvider.value} / ${currentModel.value}`, chatId, assessment.id, approved)
    } catch (cause) {
      if (attempt === 0 && /目标已存在/.test(cause.message)) continue
      throw cause
    }
  }
  return null
}

// 发送仍走流式接口；消息入库由后端负责，前端不要重复保存。
async function send({ resume = false } = {}) {
  const previous = resume ? resumeCandidate.value : null
  if (resume && !previous) return
  // “继续”启动新请求，先核对上次实际完成的步骤；不会复用已经断开的模型流。
  const text = previous
    ? `请继续上次未完成的任务。原任务：\n${previous.question.slice(0, 7500)}\n\n上次状态：${previous.status}${previous.reason ? `；原因：${previous.reason.slice(0, 400)}` : ''}。先核对已有结果，只完成剩余步骤，避免重复执行。`
    : input.value.trim() || (pendingAttachmentIds.value.length
      ? '请阅读我选中的文件并总结重点。' : '')
  if (!text || loading.value || formatSaving.value) return
  if (!conversationId.value && !(await newChat())) return
  if (desktopAvailable) {
    try { await refreshProjectInfo() }
    catch (cause) { error.value = `读取项目信息失败：${cause.message}`; return }
  }
  let projectContext = null
  let projectReadDenied = false
  if (desktopAvailable && currentProject.value) {
    loading.value = true
    const purpose = text.slice(0, 300)
    progress.value = '正在评估读取项目的风险…'
    let assessment
    try {
      assessment = await window.agentDesktop.assessWorkspaceAction(conversationId.value,
        { operation: 'list', path: '.', purpose }, conversationId.value)
    } catch (cause) {
      error.value = `评估项目读取失败：${cause.message}`
      loading.value = false
      progress.value = ''
      return
    }
    let decision = { allow: true, approved: false }
    if (assessment.requires_approval) {
      progress.value = `等待你确认读取项目（风险 ${assessment.score}/10）…`
      decision = await new Promise(resolve => {
        pendingProjectRead.value = { path: currentProject.value.path,
          purpose, assessment, resolve }
      })
    }
    if (!decision.allow) {
      projectReadDenied = true
      fileNotice.value = '你拒绝了本轮项目读取；Agent 将寻找不需要访问该项目的办法。'
    } else {
      try {
        const snapshot = await window.agentDesktop.readProject(
          conversationId.value, purpose, `${currentProvider.value} / ${currentModel.value}`,
          assessment.id, decision.approved)
        if (snapshot.canceled) { loading.value = false; progress.value = ''; return }
        projectContext = { project_name: snapshot.project_name, files: snapshot.files,
          omitted: snapshot.omitted, omitted_count: snapshot.omitted_count,
          total_files: snapshot.total_files, overview: snapshot.overview,
          index_matches: snapshot.index?.matches || [],
          scan_truncated: snapshot.scan_truncated, unreadable_count: snapshot.unreadable_count }
        if (snapshot.omitted_count || snapshot.scan_truncated || snapshot.unreadable_count) {
          fileNotice.value = `本轮读取 ${snapshot.files.length} 个文件；${snapshot.omitted_count || 0} 个未收入快照` +
            (snapshot.unreadable_count ? `，${snapshot.unreadable_count} 处无法读取` : '') +
            (snapshot.scan_truncated ? '；目录扫描达到上限，可指定子目录继续读取' : '') + '。'
        }
      } catch (cause) { error.value = `读取项目失败：${cause.message}`; loading.value = false; progress.value = ''; return }
    }
    loading.value = false
  }
  // 旧聊天的相关片段由 Go 后端按关键词自动检索；文件读取仍沿用独立审批。
  // 新问题开始时清除上一轮的临时进度。
  liveToolSteps.value = []
  streamingText.value = ''
  streamingReasoning.value = ''
  followLatest.value = true
  const userMessage = { role: 'user', content: text, input_format: inputFormat.value }
  const userIndex = messages.value.length
  messages.value.push(userMessage)
  if (!resume) input.value = ''
  loading.value = true
  progress.value = '正在连接 Agent…'
  error.value = ''
  activeTaskId.value = null
  pendingWorkspaceAction.value = null
  // 每轮请求独立，不沿用上一轮的停止状态。
  stopping.value = false

  let backendCompleted = false
  retryQuestion.value = null
  try {
    const response = await fetch('/chat/stream', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        // 只提交本次问题；过去的对话由后端从数据库读取。
      messages: [{ role: 'user', content: text }],
        web_search: searchAvailable.value && webSearchEnabled.value,
        thinking: currentProvider.value === 'deepseek' && thinkingEnabled.value,
        conversation_id: conversationId.value,
        attachment_ids: pendingAttachmentIds.value,
        project_context: projectContext,
        workspace_enabled: desktopAvailable && !projectReadDenied && !!(currentProject.value || agentDrive.value),
        project_read_denied: projectReadDenied,
        allowed_drive: currentProject.value ? '' : agentDrive.value,
        development_task_id: activeDevelopmentTask.value?.id || '',
      }),
    })
    if (!response.ok) {
      throw new Error(`请求失败：${response.status}，${await response.text()}`)
    }

    let completed = false
    let finishedData = null
    const toolNames = {
      read_attachment: '读取附件',
      read_attachment_bytes: '检查原始文件字节',
      save_report: '生成报告',
      create_project: '制作代码项目',
      begin_project: '规划大型项目',
      add_project_files: '追加项目文件',
      finish_project: '完成大型项目',
      propose_project_changes: '提出代码改动',
      search_web: '联网搜索',
      fetch_web_page: '核对网页正文',
      lookup_inventory: '查询资料库库存',
      search_knowledge: '检索资料库',
      save_presentation: '制作 PPT',
      generate_image: 'AI 生图',
      save_document: '制作 Word',
      save_spreadsheet: '制作 Excel',
      save_pdf: '制作 PDF',
      save_text_file: '保存文件',
      workspace_action: '操作工作文件夹',
      update_dev_plan: '更新开发计划',
    }


    // 此回调只同步更新页面，不在其中启动未等待的历史请求。
    await readChatStream(response, event => {
      const name = toolNames[event.name] || event.name
      if (event.type === 'start') {
        activeTaskId.value = event.task_id
        progress.value = '正在理解任务…'
        return
      }
      if (event.type === 'workspace_request') {
        pendingWorkspaceAction.value = event
        progress.value = '正在评估文件操作风险…'
        queueMicrotask(() => assessPendingWorkspaceAction(event))
        return
      }
      // 后端确认已经停止，显示固定回复并清除临时文字。
      if (event.type === 'cancelled') {
        pendingWorkspaceAction.value = null
        messages.value.push({
          role: 'assistant', content: '对话内容被主动停止',
          tool_steps: event.tool_steps || [],
        })
        streamingText.value = ''
        streamingReasoning.value = ''
        completed = true // 主动停止也是正常结束，不能当作连接异常。
        backendCompleted = true
        return
      }
      // 停止等待期间冻结文字，但仍接收最终完成或错误通知。
      if (stopping.value && !['done', 'error'].includes(event.type)) return
      if (event.type === 'round_start') {
        streamingText.value = ''
        progress.value = '正在生成…'
      }
      if (event.type === 'reasoning_delta') {
        streamingReasoning.value += event.text
        progress.value = '正在思考…'
      }
      if (event.type === 'text_delta') {
        streamingText.value += event.text
        progress.value = '正在生成…'
      }
      if (event.type === 'tool_start') {
        // 同名工具可以多次执行，因此每次开始都新增一项。
        liveToolSteps.value.push({
          name: event.name, label: name, status: '执行中',
        })
        streamingText.value = ''
        progress.value = `正在${name}…`
      }
      if (event.type === 'tool_end') {
        if (event.name === 'workspace_action' && !event.result?.error) {
          if (event.result?.candidates) {
            workspaceCandidates.value = event.result.candidates
            workspaceScanNote.value = `Agent 在 ${event.result.drive} 找到 ${event.result.candidates.length} 个候选项目。`
          }
          if (['project_selected', 'project_created'].includes(event.result?.action)) {
            workspaceCandidates.value = []
            refreshProjectInfo().catch(cause => { error.value = cause.message })
          }
        }
        // 当前后端串行执行工具，找到对应的未完成项更新状态。
        const step = liveToolSteps.value.find(
          item => item.name === event.name && item.status === '执行中',
        )
        if (step) step.status = event.result?.error ? '失败' : '已完成'
        progress.value = event.result?.error
          ? `${name}未成功，正在处理…`
          : `${name}完成，正在处理下一步…`
        if (event.name === 'update_dev_plan') {
          refreshDevelopmentTask().catch(() => {})
        }
      }
      if (event.type === 'error') throw new Error(event.message)
      if (event.type === 'done') {
        pendingWorkspaceAction.value = null
        const data = event.data
        finishedData = data
        conversationId.value = data.conversation_id
        const failedStep = (data.tool_steps || []).find(step => step.result?.error)
        if (failedStep) {
          messages.value[userIndex] = { ...messages.value[userIndex], failed: true,
            failure_reason: `${failedStep.name}：${failedStep.result.error}` }
        }
        messages.value.push({
          role: 'assistant',
          content: data.reply,
          tool_steps: data.tool_steps || [],
          reasoning: data.reasoning || streamingReasoning.value,
          provider: data.provider, model: data.model,
          output_format: data.output_format || outputFormat.value,
          failed: !!failedStep,
        })
        streamingText.value = ''
        streamingReasoning.value = ''
        if (!(data.tool_steps || []).some(step => step.result?.error)) pendingAttachmentIds.value = []
        rememberSelectedChat()
        completed = true
        backendCompleted = true
      }
    })
    if (!completed) throw new Error('连接提前结束，未收到最终结果')
    // 生成物只写到当前聊天选中的文件夹；没有选文件夹时仍可手动下载。
    if (desktopAvailable && currentProject.value && !projectReadDenied && finishedData) {
      for (const step of finishedData.tool_steps || []) {
        if (step.result?.manifest_url) {
          await saveGeneratedProject(step, `根据本轮问题创建项目：${text}`)
          continue
        }
        if (step.result?.changes_url) {
          await openProjectPreview(step)
          continue
        }
        const url = step.result?.download_url || step.result?.image_url
        if (!url) continue
        if ((finishedData.tool_steps || []).some(saved =>
          saved.name === 'workspace_action' && saved.result?.action === 'artifact_saved'
          && saved.result?.artifact_url === url)) continue
        const filename = step.result?.filename || '成果文件.md'
        // 同一轮若 Agent 已直接写出同名项目文件，不再另存一份重复成果。
        if ((finishedData.tool_steps || []).some(saved =>
          saved.name === 'workspace_action' && !saved.result?.error
          && saved.result?.path === filename
          && ['created', 'updated', 'artifact_saved'].includes(saved.result?.action))) continue
        try {
          const purpose = `根据本轮问题生成：${text.slice(0, 120)}`
          const saved = await saveArtifactIntoProject(url, filename, purpose)
          if (saved && !saved.canceled) {
            fileNotice.value = `成果已保存：${currentProject.value.working_path || currentProject.value.path} / ${saved.path}`
          }
        } catch (cause) { error.value = `保存工作文件失败：${cause.message}` }
      }
    }
  } catch (err) {
    error.value = err.message
    if (!backendCompleted) {
      retryQuestion.value = { chatId: conversationId.value, question: previous?.question || text,
        status: '运行中断', reason: err.message }
      messages.value[userIndex] = { ...messages.value[userIndex], failed: true,
        failure_reason: err.message }
    }
  } finally {
    // 成功、失败或取消，都在事件流处理结束后统一收尾。
    activeTaskId.value = null
    pendingWorkspaceAction.value = null
    if (pendingArtifactSave.value) answerArtifactSave(false)
    stopping.value = false
    progress.value = '正在刷新历史…'

    try {
      await loadHistory()
      await refreshFiles()
      await refreshDevelopmentTask()
      await refreshLatestRun()
    } catch (err) {
      const warning = `历史列表刷新失败：${err.message}`
      error.value = error.value ? `${error.value}；${warning}` : warning
    }

    progress.value = ''
    loading.value = false
  }
}

// 上传前等待后端建立会话，防止附件写到空编号或错误会话下。
async function uploadAttachment(event) {
  const files = Array.from(event.target.files || [])
  if (!files.length || loading.value) return
  // 系统文件读取前明确征得用户同意，取消时不上传也不交给模型。
  if (!window.confirm(`允许读取并上传 ${files.map(file => file.name).join('、')} 到当前聊天？模型只会在你发送问题后按需读取。`)) {
    event.target.value = ''
    return
  }
  const draft = input.value
  if (!conversationId.value) {
    const created = await newChat()
    if (!created) {
      event.target.value = ''
      return
    }
    // 新建会话会清空输入框，恢复上传前正在编写的问题。
    input.value = draft
  }
  const chatId = conversationId.value
  loading.value = true
  error.value = ''
  const uploaded = []
  const failed = []
  try {
    for (const file of files) {
      try {
        const formData = new FormData()
        formData.append('file', file)
        const response = await fetch(`/chat/upload/${encodeURIComponent(chatId)}`, {
          method: 'POST', body: formData,
        })
        if (!response.ok) {
          const detail = await response.json().catch(() => ({}))
          throw new Error(detail.detail || `HTTP ${response.status}`)
        }
        uploaded.push(await response.json())
      } catch (cause) { failed.push(`${file.name}：${cause.message}`) }
    }
    await refreshFiles(chatId)
    const documents = uploaded.filter(file => file.kind !== 'image')
    pendingAttachmentIds.value.push(...documents.map(file => file.file_id))
    if (documents.length) fileNotice.value = `已选择 ${documents.length} 个文件；文件显示在上方文件框，发送后模型才会读取。`
    const images = uploaded.filter(file => file.kind === 'image')
    if (images.length) fileNotice.value = `已上传 ${images.length} 张图片；在文件框点击“识图”才会发送给${visionProvider.value || '已配置的视觉服务'}。`
    if (failed.length) error.value = `部分文件上传失败：${failed.join('；')}`
  } finally {
    loading.value = false
    event.target.value = ''
  }
}

// 页面刷新后，先加载后端列表，再按浏览器记住的编号恢复详情。
onMounted(async () => {
  loading.value = true
  progress.value = '正在加载历史…'
  try {
    let selectedId = null
    try {
      selectedId = localStorage.getItem('agent-selected-chat')
    } catch {
      // 浏览器禁用本地存储时，仍可加载数据库列表。
    }
    await loadHistory()
    const selected = savedChats.value.find(chat => chat.id === selectedId)
    if (selected) {
      const detail = await requestJson(`/chat/history/${encodeURIComponent(selected.id)}`)
      applyChat(detail)
    } else {
      // 只移除失效的选中编号，不碰旧版 agent-chats 备份。
      rememberSelectedChat()
    }
  } catch (err) {
    error.value = `加载历史失败：${err.message}`
  } finally {
    progress.value = ''
    loading.value = false
  }
  if (desktopAvailable) {
    try { permissionMode.value = (await window.agentDesktop.getPermissionMode()).mode }
    catch (cause) { error.value = `读取权限模式失败：${cause.message}` }
    try {
      const scope = await window.agentDesktop.getAgentDrive()
      agentDrive.value = scope.drive || ''
      availableDrives.value = scope.available || []
    } catch (cause) { error.value = `读取允许磁盘失败：${cause.message}` }
  }
})

// 页面卸载时取消定时器，避免遗留任务。
onUnmounted(() => clearTimeout(copyTimer))


</script>

<template>
  <div class="workspace" :class="{ collapsed: !sidebarOpen }">
    <!-- // collapsed 是否折叠 -->
    <Transition name="sidebar-slide">
    <aside v-if="sidebarOpen" class="sidebar">
      <header class="sidebar-header">
        <!-- 品牌图标沿用网页标签和桌面安装包的同一设计。 -->
        <div class="sidebar-brand">
          <img src="/agent-workspace-icon.png" alt="" width="30" height="30" />
          <strong>Agent 工作台 <small>v0.1.6</small></strong>
        </div>
        <button class="icon-button" @click="sidebarOpen = false"
          title="收起侧栏" aria-label="收起侧栏">‹</button>
      </header>
      <button
        class="sidebar-item new-chat-button"
        :disabled="loading"
        @click="showNewChatSetup = true"
      >
        ＋ 新建聊天
      </button>
      <!-- 搜索时关闭旧菜单，避免菜单残留在筛选结果中。 -->
      <input
        v-model="historyQuery"
        class="history-search"
        type="search"
        aria-label="搜索聊天标题"
        placeholder="搜索聊天标题"
        @input="menuChatId = null"
      />
      <nav class="history" aria-label="历史聊天">
        <!-- 区分没有聊天与没有匹配结果，不在加载期间显示。 -->
        <p v-if="!loading && !filteredChats.length" class="history-empty">
          {{ historyQuery.trim() ? '没有匹配的聊天' : '暂无聊天记录' }}
        </p>
        <div v-for="chat in filteredChats" :key="chat.id" class="history-entry">
          <!-- 当前会话添加 selected 类，显示选中背景。 -->
          <div
            class="history-row"
            :class="{ selected: conversationId === chat.id }"
          >
            <button class="sidebar-item history-title" :disabled="loading"
              @click="menuChatId = null; openChat(chat)" :title="chat.title">
              {{ chat.title }}
            </button>
            <button class="more-button" :class="{ visible: menuChatId === chat.id }"
              :disabled="loading" @click="toggleChatMenu(chat.id)"
              :aria-expanded="menuChatId === chat.id" aria-label="聊天选项" title="聊天选项">
              ⋯
            </button>
          </div>
          <div v-if="menuChatId === chat.id" class="chat-options">
            <button @click="renameChat(chat)" :disabled="loading">重命名</button>
            <button class="delete-option" @click="deleteChat(chat)" :disabled="loading">删除</button>
          </div>
        </div>
      </nav>
    </aside>
    </Transition>

    <main class="chat-area">
      <header class="chat-header">
        <button v-if="!sidebarOpen" class="assistant-edit"
          @click="sidebarOpen = true" title="展开侧栏" aria-label="展开侧栏">展开侧栏</button>
        <!-- 顶部标题与当前选中的聊天同步。 -->
        <span class="current-chat-title" :title="currentChatTitle">
          {{ currentChatTitle }}
        </span>
        <button type="button" class="assistant-edit" :disabled="loading || !conversationId"
          @click="openPersonaEditor" aria-label="助手设定"
          title="调整当前聊天的助手设定">{{ currentAssistantName }}设定</button>
        <button type="button" class="assistant-edit" :disabled="loading || !conversationId"
          @click="showMemoryPanel = true" aria-label="检索记忆" title="管理隔离与通开记忆">记忆</button>
        <button type="button" class="assistant-edit" :disabled="!conversationId"
          @click="showDevelopmentPanel = true" aria-label="开发任务" title="计划、隔离工作区与执行记录">
          开发任务{{ activeDevelopmentTask ? ' · 进行中' : '' }}
        </button>
        <!-- 项目选择和文件相关设置只从此入口进入，文件卡片负责展示结果。 -->
        <button v-if="desktopAvailable" type="button" class="assistant-edit"
          :disabled="loading || !conversationId" @click="workspaceQuery ||= input.trim(); showProjectPanel = true"
          aria-label="项目与文件" :title="currentProject?.path || '为当前聊天选择项目'">
          项目与文件{{ currentProject ? ` · ${currentProject.name}` : '' }}
        </button>
        <ApiSettings :busy="loading" @updated="applyApiSettings" />
        <button type="button" class="assistant-edit" @click="showUsagePanel = true">用量</button>
        <ThemeSettings />
        <UsagePanel v-if="showUsagePanel" :conversation-id="conversationId || ''"
          @close="showUsagePanel = false" />
        <button type="button" class="assistant-edit" title="资料库" aria-label="资料库"
          :disabled="loading || !conversationId" @click="showKnowledgePanel = true">
          资料库
        </button>
        <NewChatSetup
          v-if="showNewChatSetup"
          :busy="loading"
          @cancel="showNewChatSetup = false"
          @create="createConfiguredChat"
        />
        <KnowledgePanel v-if="showKnowledgePanel && conversationId"
          :conversation-id="conversationId" @close="showKnowledgePanel = false"
          @changed="refreshFiles" />
        <MemoryPanel v-if="showMemoryPanel && conversationId" :key="conversationId"
          :conversation-id="conversationId" :busy="loading"
          :isolated-enabled="isolatedMemoryEnabled" :shared-enabled="sharedMemoryEnabled"
          @close="showMemoryPanel = false" @changed="applyMemorySettings" />
        <DevelopmentPanel v-if="showDevelopmentPanel && conversationId" :key="conversationId"
          :conversation-id="conversationId" :project="currentProject" :busy="loading"
          @close="showDevelopmentPanel = false"
          @changed="refreshDevelopmentTask(); refreshProjectInfo()"
          @continue="continueDevelopmentTask" />
        <!-- 生成期间禁止导出，避免下载到尚未写完的记录。 -->
        <button type="button" class="assistant-edit export-chat"
          :disabled="loading || exporting || !conversationId || !messages.length"
          title="导出 Markdown" aria-label="导出 Markdown" @click="exportChat">
          导出 Markdown
        </button>
      </header>
      <Teleport to="body">
        <div v-if="showProjectPanel" class="persona-backdrop">
          <section class="persona-panel project-picker-panel" role="dialog" aria-modal="true" aria-label="项目与文件">
            <h2>项目与文件</h2>
            <p>先选允许操作的磁盘。没有绑定项目时，也可以直接指定该磁盘内的文件路径；绑定项目后，操作限制在该项目中。</p>
            <p>当前文件夹：{{ currentProject?.path || '未选择' }}</p>
            <label>允许 Agent 自动寻找和新建项目的磁盘
              <select :value="agentDrive.slice(0, 1)" :disabled="loading" @change="changeAgentDrive">
                <option value="" disabled>先选择一个磁盘</option>
                <option v-for="letter in availableDrives" :key="letter" :value="letter">{{ letter }}:\\</option>
              </select>
            </label>
            <p>未选择项目时，Agent 可直接在这个磁盘内读取或创建你指定路径的文件；逐项评分并确认。要运行项目或终端命令，仍需先绑定该项目。</p>
            <div class="project-controls">
              <button type="button" :disabled="loading" @click="chooseExistingProject">选择工作项目文件夹</button>
              <button type="button" :disabled="loading || !currentProject" @click="clearCurrentProject">解除文件夹绑定</button>
            </div>
            <form class="workspace-discovery" @submit.prevent="findProjectFromNeed">
              <label>按需求查找工作区
                <input v-model="workspaceQuery" maxlength="300" aria-label="工作区线索"
                  placeholder="例如：Agent 项目、Vue 网站或文件夹名称" />
              </label>
              <button type="submit" :disabled="workspaceSearching || !workspaceQuery.trim()">
                {{ workspaceSearching ? '正在查找…' : '查找候选目录' }}
              </button>
            </form>
            <p v-if="workspaceScanNote" role="status">{{ workspaceScanNote }}</p>
            <div v-if="workspaceCandidates.length" class="workspace-candidates">
              <div v-for="candidate in workspaceCandidates" :key="candidate.token" class="workspace-candidate">
                <div><strong>{{ candidate.name }}</strong><small>{{ candidate.path }}</small>
                  <small>项目标记：{{ candidate.markers.join('、') || '无' }}</small></div>
                <button type="button" :disabled="loading" @click="bindFoundProject(candidate)">选用此目录</button>
              </div>
            </div>
            <h3>文件与检查</h3>
            <div class="project-controls">
              <button type="button" :disabled="loading || !currentProject" @click="showProjectPanel = false; checkCurrentProject()">运行项目检查</button>
              <button type="button" @click="openBackendLogs">打开后台日志</button>
            </div>
            <h3>数据备份</h3>
            <p>备份聊天数据库、附件、主题和项目绑定；API 密钥仍保存在本机 Windows 凭据中，不会写入 ZIP。</p>
            <div class="project-controls">
              <button type="button" :disabled="loading || backupBusy" @click="createDataBackup">导出完整备份</button>
              <button type="button" :disabled="loading || backupBusy" @click="restoreDataBackup">恢复备份并重启</button>
            </div>
            <h3>操作权限</h3>
            <label>Agent 文件权限模式
              <select v-model="permissionMode" :disabled="loading || permissionModeSaving"
                @change="changePermissionMode">
                <option value="manual">手动批准：每项操作都询问</option>
                <option value="ai">AI 批准：0–6 分自动执行</option>
                <option value="auto">宽松自动批准：0–8 分自动执行</option>
              </select>
            </label>
            <p>三种模式都会先由 AI 评分。宽松自动批准允许普通读取等 0–8 分操作直接执行；删除、移动、运行代码、终端命令、敏感文件和评分失败仍须你确认。</p>
            <p>Agent 文件操作仅限当前聊天选中的文件夹。终端命令可能访问文件夹外和网络，执行前始终询问。</p>
            <div class="project-panel-footer">
              <button type="button" @click="showProjectPanel = false">完成</button>
            </div>
          </section>
        </div>
      </Teleport>
      <!-- 自定义重命名框不依赖浏览器 prompt，桌面版也能稳定输入。 -->
      <Teleport to="body">
        <div v-if="renameTarget" class="persona-backdrop">
          <section class="persona-panel" role="dialog" aria-modal="true" aria-label="重命名聊天">
            <h2>重命名聊天</h2>
            <form @submit.prevent="saveRename">
              <input v-model="renameDraft" maxlength="60" autofocus aria-label="新的聊天名称" />
              <div><button type="button" @click="renameTarget = null">取消</button>
                <button type="submit" :disabled="loading || !renameDraft.trim()">保存</button></div>
            </form>
          </section>
        </div>
      </Teleport>
      <!-- 模型只提交建议；用户逐文件预览原文和新文后，再决定是否写入项目。 -->
      <Teleport to="body">
        <div v-if="projectPreview" class="persona-backdrop">
          <section class="project-preview-panel" role="dialog" aria-modal="true" aria-label="预览项目改动">
            <h2>预览“{{ projectPreview.project }}”的代码改动</h2>
            <p>确认后会保存检查点，再修改这些文件。</p>
            <div class="project-preview-list">
              <details v-for="file in projectPreview.files" :key="file.path" open>
                <summary>{{ file.path }} · {{ file.after === null ? '删除' : file.before === null ? '新建' : '修改' }}</summary>
                <div class="project-preview-columns">
                  <section><strong>修改前</strong><pre>{{ file.before ?? '（新文件）' }}</pre></section>
                  <section><strong>修改后</strong><pre>{{ file.after ?? '（删除文件）' }}</pre></section>
                </div>
              </details>
            </div>
            <div class="project-preview-actions">
              <button type="button" @click="projectPreview = null">暂不应用</button>
              <button type="button" :disabled="loading" @click="applyProjectPreview">确认应用</button>
            </div>
          </section>
        </div>
      </Teleport>
      <!-- 模型和文件分开展示；历史模型是实际使用记录。 -->
      <div class="context-strip">
        <section v-if="currentProject || workspaceCandidates.length || agentDrive" class="context-card" aria-label="当前项目">
          <strong>◇ 当前项目</strong>
          <span v-if="currentProject">{{ currentProject.name }} · {{ currentProject.path }}</span>
          <span v-else>未绑定项目 · 允许磁盘 {{ agentDrive || '未设置' }}</span>
          <div v-if="!currentProject && workspaceCandidates.length" class="workspace-candidates">
            <small>Agent 找到的候选项目：</small>
            <div v-for="candidate in workspaceCandidates" :key="candidate.token" class="workspace-candidate">
              <span>{{ candidate.name }} · {{ candidate.path }}</span>
              <button type="button" :disabled="loading" @click="bindFoundProject(candidate)">选用</button>
            </div>
          </div>
        </section>
        <section class="context-card" aria-label="使用模型">
          <strong>✦ 模型</strong>
          <span>下一轮：{{ currentProvider }} · {{ currentModel }}</span>
          <small v-if="modelUsages.length">已使用：{{ modelUsages.join('、') }}</small>
        </section>
        <section class="context-card files-card" aria-label="本聊天文件">
          <strong>▣ 本聊天文件</strong>
          <button v-if="desktopAvailable" type="button" :disabled="loading"
            @click="readWorkspaceFile">读取本机文件</button>
          <small v-if="currentProject">项目：{{ currentProject.path }}</small>
          <div v-if="projectCheckpoints.length" class="project-checkpoints">
            <strong>改动检查点</strong>
            <button v-for="checkpoint in projectCheckpoints" :key="checkpoint.id"
              type="button" :disabled="loading" @click="restoreProject(checkpoint.id)">
              恢复 {{ checkpoint.created_at.slice(0, 16).replace('T', ' ') }} · {{ checkpoint.files.length }} 个文件
            </button>
          </div>
          <small>你选中的文件可供当前聊天模型读取；图片识图需单独确认。</small>
          <div v-if="workspaceFiles.length" class="workspace-used-files">
            <strong>本聊天操作过的工作文件</strong>
            <ul><li v-for="file in workspaceFiles" :key="file.path">
              <span :title="file.path">{{ file.path }}</span><small>{{ file.operation }}</small>
            </li></ul>
          </div>
          <span v-if="!allFiles.length && !workspaceFiles.length">暂无文件</span>
          <ul v-else>
            <li v-for="file in allFiles" :key="file.id">
              <span :title="file.filename">{{ file.filename }}</span>
              <small>{{ file.source }}{{ readFileIds.has(file.id) ? ' · 已读取' : '' }}{{ pendingAttachmentIds.includes(file.id) ? ' · 下轮可读取' : '' }}</small>
              <button v-if="file.source === '附件' && file.kind !== 'image'" type="button"
                :disabled="loading" @click="selectAttachmentForNextTurn(file)">下轮读取</button>
              <button v-if="file.kind === 'image'" type="button" :disabled="loading || !imageAvailable"
                :title="imageAvailable ? `将这张图片发送给${visionProvider}视觉 API` : '先在 API 设置中配置支持识图的密钥'"
                @click="inspectImage(file)">识图</button>
              <button type="button" :disabled="loading" @click="removeDisplayedFile(file)">删除</button>
            </li>
          </ul>
        </section>
      </div>
      <p v-if="fileNotice" class="file-notice" role="status">{{ fileNotice }}</p>
      <details v-if="projectCheckResult" class="project-check-result" open>
        <summary>{{ projectCheckResult.check_kind === 'syntax' ? '项目语法检查' : '项目测试' }}{{ projectCheckResult.passed ? '通过' : '未通过' }} · {{ projectCheckResult.command }}</summary>
        <pre>{{ projectCheckResult.output }}</pre>
      </details>
      <Teleport to="body">
      <div v-if="showPersonaEditor" class="persona-backdrop">
        <section class="persona-panel" role="dialog" aria-modal="true" aria-label="助手设定">
          <h2>当前聊天的助手</h2>
          <p>写下角色、语气或专业方向；保存后从下一条消息开始生效。</p>
          <label>助手名字<input v-model="assistantNameDraft" maxlength="30" aria-label="助手名字" /></label>
          <textarea v-model="personaDraft" maxlength="2000" aria-label="助手角色设定"
            placeholder="例如：你是一位耐心的 Vue 入门老师，每步都解释原因。"></textarea>
          <div><button type="button" :disabled="loading" @click="showPersonaEditor = false">取消</button>
            <button type="button" :disabled="loading || !assistantNameDraft.trim()" @click="savePersona">保存</button></div>
        </section>
      </div>
      </Teleport>
      <!-- 获取消息容器，并监听用户是否主动向上浏览。 -->
      <section
        ref="messageList"
        class="message-list"
        aria-label="聊天消息"
        @scroll="handleMessageScroll"
      >
        <article v-for="(message, index) in messages" :key="index"
          :class="message.role === 'user' ? 'user-message' : 'assistant-message'">
          <!-- 助手回答显示复制按钮，用户消息保持原样。 -->
          <div class="message-header">
            <strong>{{ message.role === 'user' ? '你' : currentAssistantName }}</strong>
            <small v-if="message.failed" class="message-failed">本轮失败；后续会收到失败状态，失败回答不算完成结果</small>
            <button v-if="message.role === 'assistant'"
              type="button" class="copy-button"
              :title="copiedMessage === message ? '已复制' : '复制回答'"
              :aria-label="copiedMessage === message ? '已复制' : '复制回答'"
              @click="copyMessage(message)">
              <component :is="copiedMessage === message ? Check : Copy" :size="16" />
            </button>
          </div>
          <details v-if="message.reasoning" class="reasoning-panel" open>
            <summary>思考过程 · 点击收起或展开</summary>
            <div class="reasoning-text">{{ message.reasoning }}</div>
          </details>
          <!-- 展示 Markdown 正文；原始消息仍用于接口请求和记录保存。 -->
          <div v-if="(message.role === 'user' ? message.input_format : message.output_format) === 'markdown' || !(message.input_format || message.output_format)"
            class="markdown-body" v-html="renderMarkdown(message.content)" @click="openMessageLink"></div>
          <pre v-else class="plain-response">{{ message.content }}</pre>
          <!-- 标题使用普通文本插值，外部链接在新标签页打开。 -->
          <section v-if="searchSources(message).length"
            class="search-sources" aria-label="搜索来源">
            <strong>搜索来源</strong>
            <ul>
              <li v-for="source in searchSources(message)" :key="source.url">
                <a :href="source.url" target="_blank" rel="noopener noreferrer">
                  {{ source.title }}
                </a>
                <small>{{ source.domain }}</small>
              </li>
            </ul>
          </section>
          <!-- 有工具调用时显示可展开的执行记录。 -->
          <details v-if="message.tool_steps?.length" class="tool-details">
            <summary>执行记录 · {{ message.tool_steps.length }} 次工具调用</summary>
            <section v-for="(step, index) in message.tool_steps" :key="index">
              <strong>{{ step.name }}</strong>
              <!-- 兼容旧记录：缺少耗时字段时不显示，0 毫秒仍然显示。 -->
              <small v-if="step.duration_ms != null" class="tool-duration">
                · {{ step.duration_ms }} ms
              </small>
              <p>参数：{{ visibleToolArguments(step) }}</p>
              <pre>{{ JSON.stringify(step.result, null, 2) }}</pre>
              <p v-if="step.name === 'create_project' && step.result?.files?.length">
                项目文件：{{ step.result.files.join('、') }}
              </p>
              <button v-if="desktopAvailable && step.result?.manifest_url"
                type="button" class="report-download save-local"
                @click="saveGeneratedProject(step)">保存项目到当前文件夹</button>
              <button v-if="desktopAvailable && step.result?.changes_url"
                type="button" class="report-download save-local"
                @click="openProjectPreview(step)">预览代码改动</button>
              <!-- 直接使用报告工具返回的地址，不依赖助手正文中的链接。 -->
              <a
                v-if="step.result?.download_url"
                class="report-download"
                :href="step.result.download_url" @click="openMessageLink"
              >
                下载 {{ step.result.filename || (step.name === 'save_presentation' ? 'PPTX' : '成果文件') }}
              </a>
              <a v-if="step.result?.image_url" class="report-download"
                :href="step.result.image_url" @click="openMessageLink">查看生成图片</a>
              <a v-if="step.name === 'workspace_action' && step.result?.url"
                class="report-download" :href="step.result.url" target="_blank"
                rel="noopener noreferrer">打开运行中的项目</a>
              <button v-if="desktopAvailable && (step.result?.download_url || step.result?.image_url)"
                type="button" class="report-download save-local"
                @click="saveArtifactToFolder(step)">另存到…</button>
            </section>
          </details>
        </article>
        <!-- 临时回答单独展示，避免未完成的内容混入下一次模型上下文。 -->
        <article v-if="streamingText" class="streaming-message">
          <strong>{{ currentAssistantName }} · {{ loading ? '生成中' : '未完成' }}</strong>
          <details v-if="streamingReasoning" class="reasoning-panel" open>
            <summary>思考过程 · 点击收起或展开</summary>
            <div class="reasoning-text">{{ streamingReasoning }}</div>
          </details>
          <div v-if="outputFormat === 'markdown'" class="markdown-body"
            v-html="renderMarkdown(streamingText)" @click="openMessageLink"></div>
          <pre v-else class="plain-response">{{ streamingText }}</pre>
        </article>
        <article v-else-if="streamingReasoning && loading" class="streaming-message">
          <details class="reasoning-panel" open>
            <summary>正在思考 · 点击收起或展开</summary>
            <div class="reasoning-text">{{ streamingReasoning }}</div>
          </details>
        </article>
        <!-- 仅在当前任务执行期间展示，结束后使用原有执行记录。 -->
        <ol v-if="loading && activeTaskId && liveToolSteps.length"
          class="live-tool-list" aria-label="本轮工具进度">
          <li v-for="(step, index) in liveToolSteps" :key="index">
            <span>{{ step.label }}</span>
            <span :class="{ 'tool-failed': step.status === '失败' }">
              {{ stopping && step.status === '执行中' ? '等待停止确认' : step.status }}
            </span>
          </li>
        </ol>
        <!-- 随后端事件更新状态；上传资料时使用默认提示。 -->
        <p v-if="loading" role="status">
          {{ stopping ? '正在停止生成…' : (progress || '正在上传并解析资料…') }}
        </p>
        <p v-if="error" class="error" role="alert">{{ error }}</p>
      </section>
      <!-- 用户离开底部时，提供恢复跟随的入口。 -->
      <div v-if="!followLatest" class="latest-bar">
        <button type="button" @click="resumeFollowing">
          ↓ 回到最新
        </button>
      </div>

      <!-- 文件权限请求固定显示在输入框上方，默认只允许一次读取。 -->
      <section v-if="pendingPickedFileRead" class="workspace-approval-panel"
        role="dialog" aria-modal="false" aria-label="确认读取文件">
        <strong>允许读取这个文件？</strong>
        <p>文件：{{ pendingPickedFileRead.path }}</p>
        <p v-if="pendingPickedFileRead.assessment.available === false" role="alert">评分失败，无法判断实际风险。请核对文件名：是否允许读取一次？</p>
        <p v-else>权限风险：{{ pendingPickedFileRead.assessment.score }}/10 · {{ pendingPickedFileRead.assessment.reason }}</p>
        <p v-if="pendingPickedFileRead.assessment.score >= 7 && pendingPickedFileRead.assessment.available !== false" role="alert">高风险警告：文件内容将发送给当前聊天模型，请核对文件名。</p>
        <p>用途：{{ pendingPickedFileRead.purpose }}</p>
        <p>接收方：{{ pendingPickedFileRead.provider }}</p>
        <div class="workspace-approval-actions">
          <button type="button" @click="answerPickedFileRead(false)">拒绝</button>
          <button type="button" @click="answerPickedFileRead(true)">允许读取一次</button>
        </div>
      </section>
      <section v-if="pendingProjectRead" class="workspace-approval-panel"
        role="dialog" aria-modal="false" aria-label="确认读取项目">
        <strong>Agent 请求读取当前项目</strong>
        <p>位置：{{ pendingProjectRead.path }}</p>
        <p>用途：{{ pendingProjectRead.purpose }}</p>
        <p v-if="pendingProjectRead.assessment.available === false" role="alert">评分失败，无法判断实际风险。请核对项目目录：是否允许本轮读取？</p>
        <p v-else>权限风险：{{ pendingProjectRead.assessment.score }}/10 · {{ pendingProjectRead.assessment.reason }}</p>
        <p v-if="pendingProjectRead.assessment.score >= 7 && pendingProjectRead.assessment.available !== false" role="alert">高风险警告：请核对选中的项目目录，再决定是否读取。</p>
        <p>本轮快照最多读取 120 个文件、约 240 KB 内容；未收入快照的子文件可在你批准后继续逐个读取。</p>
        <div class="workspace-approval-actions">
          <button type="button" @click="answerProjectRead(false)">拒绝</button>
          <button type="button" @click="answerProjectRead(true)">允许本轮读取</button>
        </div>
      </section>
      <section v-if="pendingArtifactSave" class="workspace-approval-panel"
        role="dialog" aria-modal="false" aria-label="确认保存生成文件">
        <strong>将生成文件保存到当前项目？</strong>
        <p>位置：{{ currentProject?.working_path || currentProject?.path }} / {{ pendingArtifactSave.path }}</p>
        <p>用途：{{ pendingArtifactSave.purpose }}</p>
        <p v-if="pendingArtifactSave.assessment.available === false" role="alert">评分失败，无法判断实际风险。请核对目标文件：是否允许保存一次？</p>
        <p v-else>权限风险：{{ pendingArtifactSave.assessment.score }}/10 · {{ pendingArtifactSave.assessment.reason }}</p>
        <p v-if="pendingArtifactSave.assessment.score >= 7 && pendingArtifactSave.assessment.available !== false" role="alert">高风险警告：请核对目标项目及文件名。</p>
        <div class="workspace-approval-actions">
          <button type="button" @click="answerArtifactSave(false)">不保存</button>
          <button type="button" @click="answerArtifactSave(true)">允许保存一次</button>
        </div>
      </section>
      <section v-if="pendingWorkspaceAction" class="workspace-approval-panel"
        role="dialog" aria-modal="false" aria-label="确认文件操作">
        <strong>Agent 请求{{ pendingWorkspaceAction.operation === 'read' ? '读取文件'
          : pendingWorkspaceAction.operation === 'find_project' ? '寻找项目'
          : pendingWorkspaceAction.operation === 'select_project' ? '绑定找到的项目'
          : pendingWorkspaceAction.operation === 'create_project_folder' ? '创建项目目录'
          : pendingWorkspaceAction.operation === 'list' ? '查看目录'
          : pendingWorkspaceAction.operation === 'search' ? '搜索项目文件'
          : pendingWorkspaceAction.operation === 'run' ? '运行项目'
          : pendingWorkspaceAction.operation === 'terminal' ? '运行终端命令' : '操作文件' }}</strong>
        <p>{{ pendingWorkspaceAction.arguments.purpose }}</p>
        <p v-if="pendingWorkspaceAction.assessment?.display_path">目标：{{ pendingWorkspaceAction.assessment.display_path }}</p>
        <p v-if="pendingWorkspaceAction.assessing">正在给本次操作评分…</p>
        <p v-else-if="pendingWorkspaceAction.assessment?.available === false" role="alert">
          评分失败，无法判断实际风险。请核对操作和路径：是否允许本次操作？
        </p>
        <p v-else-if="pendingWorkspaceAction.assessment">
          权限风险：{{ pendingWorkspaceAction.assessment.score }}/10 · {{ pendingWorkspaceAction.assessment.reason }}
        </p>
        <p v-if="pendingWorkspaceAction.assessment?.score >= 7 && pendingWorkspaceAction.assessment?.available !== false" role="alert">
          高风险警告：此操作可能修改、删除或泄露文件，或运行代码。请核对路径和内容后决定。
        </p>
        <p v-if="pendingWorkspaceAction.assessmentError" role="alert">
          操作校验失败：{{ pendingWorkspaceAction.assessmentError }}
          <button type="button" @click="assessPendingWorkspaceAction(pendingWorkspaceAction)">重试校验</button>
        </p>
        <p>位置：{{ pendingWorkspaceAction.assessment?.display_path || (currentProject?.working_path || currentProject?.path || agentDrive) + ' / ' + pendingWorkspaceAction.arguments.path }}</p>
        <p v-if="pendingWorkspaceAction.operation === 'search'">搜索文字：{{ pendingWorkspaceAction.arguments.query }}</p>
        <p v-if="pendingWorkspaceAction.arguments.destination">目标：{{ pendingWorkspaceAction.arguments.destination }}</p>
        <p v-if="pendingWorkspaceAction.operation === 'run'">
          操作：{{ pendingWorkspaceAction.arguments.run_action }} · {{ pendingWorkspaceAction.arguments.runtime }}
        </p>
        <p v-if="pendingWorkspaceAction.operation === 'run' && pendingWorkspaceAction.arguments.entry">
          启动文件：{{ pendingWorkspaceAction.arguments.entry }}
        </p>
        <p v-if="pendingWorkspaceAction.operation === 'terminal'">完整 PowerShell 命令（用当前 Windows 用户权限执行，最长 {{ pendingWorkspaceAction.arguments.timeout_seconds }} 秒）：</p>
        <pre v-if="pendingWorkspaceAction.operation === 'terminal'">{{ pendingWorkspaceAction.arguments.command }}</pre>
        <p v-if="pendingWorkspaceAction.operation === 'run' && ['install', 'start', 'test'].includes(pendingWorkspaceAction.arguments.run_action)">
          运行项目代码会使用当前 Windows 用户权限；请确认项目来源和执行内容。
        </p>
        <details v-if="pendingWorkspaceAction.operation === 'write'">
          <summary>预览即将写入的完整内容</summary>
          <pre>{{ pendingWorkspaceAction.arguments.content }}</pre>
        </details>
        <p v-if="pendingWorkspaceAction.operation === 'delete'">删除会移入工作文件夹的 .agent-trash。</p>
        <div class="workspace-approval-actions">
          <button type="button" :disabled="workspaceActionBusy" @click="answerWorkspaceAction(false)">拒绝</button>
          <button type="button" :disabled="workspaceActionBusy || !pendingWorkspaceAction.assessment?.id"
            @click="answerWorkspaceAction(true)">
            {{ workspaceActionBusy ? '处理中…' : '允许本次操作' }}
          </button>
        </div>
      </section>

      <!-- 统一表单：点击发送或按 Enter 都复用 send。 -->
      <div class="composer-options">
        <label>输入格式
          <select v-model="inputFormat" :disabled="loading || formatSaving || !conversationId" @change="saveFormats">
            <option value="markdown">Markdown</option><option value="plain">纯文本</option>
          </select>
        </label>
        <label>回答格式
          <select v-model="outputFormat" :disabled="loading || formatSaving || !conversationId" @change="saveFormats">
            <option value="markdown">Markdown</option><option value="plain">纯文本</option><option value="json">JSON</option>
          </select>
        </label>
        <label class="thinking-switch" :class="{ disabled: currentProvider !== 'deepseek' }">
          <input type="checkbox" v-model="thinkingEnabled"
            :disabled="loading || currentProvider !== 'deepseek'" />
          深度思考
        </label>
        <small v-if="currentProvider !== 'deepseek'">思考过程目前支持 DeepSeek</small>
        <button v-if="resumeCandidate" type="button" class="resume-task-button"
          :disabled="loading" @click="send({ resume: true })">继续上次任务</button>
      </div>
      <form class="bottom-composer" @submit.prevent="send">
        <!-- 左侧两行工具，总高度与输入框一致。 -->
        <div class="composer-tools">
          <!-- 普通按钮切换联网状态；type="button" 避免触发表单发送。 -->
          <button
            type="button"
            class="composer-tool search-tool"
            :disabled="loading || !searchAvailable"
            :aria-pressed="webSearchEnabled"
            :title="!searchAvailable ? '当前模式不可联网搜索' : webSearchEnabled ? '联网搜索已开启，点击关闭' : '联网搜索已关闭，点击开启'"
            @click="webSearchEnabled = !webSearchEnabled"
          >
            联网搜索
          </button>

          <label class="composer-tool upload-tool" :class="{ 'is-disabled': loading }">
            <span>上传资料</span>
            <input
              class="upload-picker"
              type="file" multiple
              :disabled="loading"
              aria-label="上传资料"
              @change="uploadAttachment"
            />
          </label>
        </div>

        <!-- 禁止手动拉伸，保持与左侧工具总高度对齐。 -->
        <textarea
          v-model="input"
          class="composer-editor"
          aria-label="消息"
          placeholder="输入问题，或上传资料…"
          :disabled="loading"
          @keydown="handleComposerKeydown"
        ></textarea>

        <button v-if="activeTaskId" class="composer-action" type="button"
          :disabled="stopping" @click="stopGeneration">
          {{ stopping ? '停止中…' : '停止' }}
        </button>
        <button v-else class="composer-action" type="submit"
          :disabled="loading || formatSaving || (!input.trim() && !pendingAttachmentIds.length)">
          发送
        </button>
      </form>
    </main>
  </div>
</template>
