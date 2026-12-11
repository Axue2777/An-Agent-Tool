// 使用真实 Vue 构建产物与本地模拟接口检查交互，不连接真实模型或聊天数据库。
const fs = require('node:fs')
const path = require('node:path')
const http = require('node:http')
const { pathToFileURL } = require('node:url')
const { randomUUID } = require('node:crypto')
const assert = require('node:assert/strict')
const root = path.resolve(__dirname, '..')
const artifacts = path.join(__dirname, '_artifacts')
const A = '11111111-1111-4111-8111-111111111111'
const B = '22222222-2222-4222-8222-222222222222'
let chats, mode, settingsProvider, requests, pending, server, browser, sharedMemories, usageLimit
const checks = []
const runtimeErrors = []
const body = '# Vue 学习\n\n**重点内容**\n\n| 名称 | 说明 |\n| --- | --- |\n| computed | 缓存 |\n\n' +
  '<img src="data:," onerror="window.__unsafe=true"><script>window.__unsafe=true</script>\n\n[危险](javascript:alert(1))'
function reset() {
  chats = new Map([
    [A, { id: A, title: 'Vue 学习', messages: [{ role: 'user', content: '学习 Vue' }, {
      role: 'assistant', content: body, tool_steps: [{ name: 'search_web', arguments: '{}', duration_ms: 0, result: {
        sources: [
          { title: '官方文档', url: 'https://cn.vuejs.org/guide/' },
          { title: '重复', url: 'https://cn.vuejs.org/guide/' },
          { title: '危险', url: 'javascript:alert(1)' },
          { title: '凭证', url: 'https://user:pass@example.com/' },
        ],
      } }],
    }] }],
    [B, { id: B, title: '报告草稿', messages: [] }],
  ])
  mode = 'normal'
  settingsProvider = 'zhipu'
  requests = []
  pending = null
  sharedMemories = []
  usageLimit = 0
}
async function readBody(req) {
  const parts = []
  for await (const part of req) parts.push(part)
  return Buffer.concat(parts)
}
function json(res, data, status = 200) {
  res.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8' })
  res.end(JSON.stringify(data))
}
function event(res, data) { res.write('data: ' + JSON.stringify(data) + '\n\n') }

// 本地服务只提供测试数据和静态页面；任何其他网络地址均由浏览器拦截。
async function handle(req, res) {
  const url = new URL(req.url, 'http://localhost')
  const parts = url.pathname.split('/').filter(Boolean)
  if (url.pathname === '/chat/usage' && req.method === 'GET') {
    return json(res, { today_tokens: 50, daily_token_limit: usageLimit,
      models: [{ provider: 'deepseek', model: 'deepseek-chat', prompt_tokens: 35,
        completion_tokens: 15, has_estimates: false }] })
  }
  if (url.pathname === '/chat/usage/limit' && req.method === 'POST') {
    usageLimit = JSON.parse((await readBody(req)).toString()).daily_token_limit
    return json(res, { daily_token_limit: usageLimit })
  }
  if (url.pathname === '/chat/settings' && req.method === 'GET') {
    res.writeHead(200, { 'Content-Type': 'application/json' })
    res.end(JSON.stringify({
      revision: 'test-only', provider: settingsProvider,
      deepseek_model: 'deepseek-flash', zhipu_model: 'glm-4.7-flash',
      qwen_model: 'qwen-plus', openai_model: 'gpt-5-mini',
      gemini_model: 'gemini-3.8-flash', custom_model: 'custom-model',
      qwen_base_url: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
      custom_base_url: '',
      search_enabled: true, share_chat_key: settingsProvider === 'zhipu',
      chat_configured: true, search_configured: true,
      has_deepseek_key: true, has_zhipu_key: true, has_search_key: true,
      has_qwen_key: false, has_openai_key: false,
      has_gemini_key: false, has_custom_key: false,
    }))
    return
  }
  if (url.pathname === '/chat/history') {
    if (req.method === 'POST') {
      const settings = JSON.parse((await readBody(req)).toString() || '{}')
      const chat = { id: randomUUID(), title: settings.title || '新建聊天',
        persona: settings.persona || '', assistant_name: settings.assistant_name || '助手', messages: [] }
      chats.set(chat.id, chat)
      return json(res, chat)
    }
    return json(res, { conversations: [...chats.values()].map(({ messages, ...chat }) => chat) })
  }
  if (parts[0] === 'chat' && parts[1] === 'memories' && parts[2] === 'shared') {
    if (req.method === 'GET') return json(res, { items: sharedMemories })
    if (req.method === 'POST') {
      const item = { id: randomUUID(), content: JSON.parse((await readBody(req)).toString()).content }
      sharedMemories.unshift(item)
      return json(res, item, 201)
    }
    const item = sharedMemories.find(entry => entry.id === parts[3])
    if (!item) return json(res, { detail: '不存在' }, 404)
    if (req.method === 'PATCH') item.content = JSON.parse((await readBody(req)).toString()).content
    if (req.method === 'DELETE') sharedMemories = sharedMemories.filter(entry => entry.id !== item.id)
    return json(res, { updated: true, deleted: true })
  }
  if (url.pathname === '/chat/skills' && req.method === 'GET') {
    return json(res, { skills: [] })
  }
  if (parts[0] === 'chat' && parts[1] === 'history' && parts[3] === 'knowledge') {
    const chat = chats.get(parts[2])
    if (!chat) return json(res, { detail: '聊天不存在' }, 404)
    chat.knowledge ||= []
    if (req.method === 'POST' && parts.length === 4) {
      await readBody(req)
      const file = { id: randomUUID(), filename: 'stock.csv', kind: 'inventory' }
      chat.knowledge.push(file)
      return json(res, file, 201)
    }
    if (req.method === 'GET' && parts.length === 4) return json(res, { files: chat.knowledge })
    if (req.method === 'DELETE' && parts.length === 5) {
      chat.knowledge = chat.knowledge.filter(file => file.id !== parts[4])
      return json(res, { deleted: true })
    }
  }
  if (parts[0] === 'chat' && parts[1] === 'history') {
    const chat = chats.get(parts[2])
    if (!chat) return json(res, { detail: '不存在' }, 404)
    if (parts[3] === 'dev-tasks') {
      chat.devTasks ||= []
      if (req.method === 'GET' && parts.length === 4) return json(res, { tasks: chat.devTasks })
      if (req.method === 'POST' && parts.length === 4) {
        const { goal } = JSON.parse((await readBody(req)).toString())
        const task = { id: randomUUID(), goal, status: 'active', steps: [
          { title: '理解项目与目标', status: 'pending' } ] }
        chat.devTasks.unshift(task)
        return json(res, task, 201)
      }
      const task = chat.devTasks.find(item => item.id === parts[4])
      if (parts[5] === 'events') return json(res, { events: [] })
      if (parts[5] === 'finish' && task) { task.status = 'completed'; return json(res, task) }
    }
    if (parts[3] === 'skills' && req.method === 'GET') return json(res, { skills: [] })
    if (parts[3] === 'memory-settings' && req.method === 'PATCH') {
      const update = JSON.parse((await readBody(req)).toString())
      Object.assign(chat, update)
      return json(res, update)
    }
    if (parts[3] === 'memories' && req.method === 'GET') {
      return json(res, { items: chat.messages.map((message, id) => ({ id: id + 1,
        role: message.role, content: message.content })) })
    }
    if (parts[3] === 'memory-preview' && req.method === 'POST') {
      await readBody(req)
      const items = mode === 'memory' ? [{ scope: 'isolated', id: '1', role: 'user',
        content: '旧项目用 Vue 编写', digest: 'test-digest-1' }] : []
      if (mode === 'memory' && chat.shared_memory_enabled && sharedMemories.length) {
        items.push({ scope: 'shared', id: sharedMemories[0].id,
          content: sharedMemories[0].content, digest: 'test-digest-2' })
      }
      return json(res, { items })
    }
    if (parts[3] === 'files') return json(res, { attachments: chat.attachments || [], knowledge: chat.knowledge || [] })
    if (parts[3] === 'attachments' && req.method === 'DELETE') {
      chat.attachments = (chat.attachments || []).filter(file => file.id !== parts[4])
      return json(res, { deleted: true })
    }
    if (parts[3] === 'assistant' && req.method === 'PATCH') {
      const update = JSON.parse((await readBody(req)).toString())
      chat.persona = update.persona
      chat.assistant_name = update.assistant_name
      return json(res, { id: chat.id, persona: chat.persona, assistant_name: chat.assistant_name })
    }
    if (parts[3] === 'formats' && req.method === 'PATCH') {
      const update = JSON.parse((await readBody(req)).toString())
      chat.input_format = update.input_format
      chat.output_format = update.output_format
      return json(res, { id: chat.id, ...update })
    }
    if (parts[3] === 'analyze-image' && req.method === 'POST') {
      const payload = JSON.parse((await readBody(req)).toString())
      requests.push({ vision: payload })
      return json(res, { reply: '这是一片蓝天', provider: 'zhipu', model: 'glm-5.3-flash' })
    }
    if (parts[3] === 'export') {
      res.writeHead(200, { 'Content-Type': 'text/markdown; charset=utf-8' })
      return res.end('# 测试聊天\n\n导出的 Markdown')
    }
    if (req.method === 'PATCH') {
      chat.title = JSON.parse((await readBody(req)).toString()).title
    }
    if (req.method === 'DELETE') chats.delete(chat.id)
    return json(res, chat)
  }
  if (url.pathname.startsWith('/chat/upload/')) {
    const upload = (await readBody(req)).toString('utf8')
    const chat = chats.get(parts[2])
    chat.attachments ||= []
    const item = { filename: /filename="([^"]+)"/.exec(upload)?.[1] || '资料.md',
      file_id: randomUUID(), kind: 'document' }
    chat.attachments.push({ id: item.file_id, filename: item.filename, kind: item.kind })
    return json(res, item)
  }
  if (url.pathname === '/chat/stream') {
    const payload = JSON.parse((await readBody(req)).toString())
    requests.push(payload)
    const chat = chats.get(payload.conversation_id)
    chat.messages.push(payload.messages[0])
    if (chat.title === '新建聊天') chat.title = payload.messages[0].content.slice(0, 30)
    res.writeHead(200, { 'Content-Type': 'text/event-stream; charset=utf-8', 'Cache-Control': 'no-cache' })
    event(res, { type: 'start', task_id: '44444444-4444-4444-8444-444444444444' })
    event(res, { type: 'round_start' })
    if (mode === 'broken') {
      event(res, { type: 'text_delta', text: '未完成片段' })
      return res.end()
    }
    if (mode === 'slow') {
      event(res, { type: 'text_delta', text: '正在处理' })
      pending = { res, chat }
      return
    }
    if (mode === 'workspace' || mode === 'workspace_read_repeat') {
      const repeat = mode === 'workspace_read_repeat'
      event(res, { type: 'workspace_request',
        task_id: '44444444-4444-4444-8444-444444444444',
        request_id: '55555555-5555-4555-8555-555555555555',
        conversation_id: chat.id, operation: repeat ? 'read' : 'write',
        arguments: repeat
          ? { operation: 'read', path: 'notes.md', purpose: '读取同一文件的下一段', offset: 0 }
          : { operation: 'write', path: 'report.md', purpose: '生成报告',
            content: '# 新报告', expected_sha256: null } })
      pending = { res, chat, workspace: true, repeat, count: 0 }
      return
    }
    if (mode === 'tools' || mode === 'workspace') {
      event(res, { type: 'tool_start', name: 'save_report' })
      await new Promise(resolve => setTimeout(resolve, 500))
      event(res, { type: 'tool_end', name: 'save_report', result: { download_url: '/test/report.md' }, duration_ms: 100 })
      await new Promise(resolve => setTimeout(resolve, 500))
    }
    const reply = '测试回答：**已完成**'
    chat.messages.push({ role: 'assistant', content: reply })
    event(res, { type: 'text_delta', text: reply })
    const tool_steps = ['workspace', 'artifact_only'].includes(mode) ? [{ name: 'save_report',
      result: { download_url: `/chat/files/${chat.id}/${randomUUID()}`, filename: 'report.md' } }] : []
    event(res, { type: 'done', data: { conversation_id: chat.id, reply, tool_steps } })
    return res.end()
  }
  if (url.pathname.endsWith('/cancel')) {
    json(res, { status: 'cancelling' }, 202)
    if (pending) {
      pending.chat.messages.push({ role: 'assistant', content: '对话内容被主动停止' })
      event(pending.res, { type: 'cancelled' })
      pending.res.end()
      pending = null
    }
    return
  }
  if (/^\/chat\/tasks\/[^/]+\/workspace\/[^/]+$/.test(url.pathname) && pending?.workspace) {
    const result = JSON.parse((await readBody(req)).toString()).result
    requests.push({ workspace_result: result })
    json(res, { accepted: true })
    if (pending.repeat && pending.count === 0) {
      pending.count = 1
      event(pending.res, { type: 'workspace_request',
        task_id: '44444444-4444-4444-8444-444444444444',
        request_id: '66666666-6666-4666-8666-666666666666',
        conversation_id: pending.chat.id, operation: 'read',
        arguments: { operation: 'read', path: 'notes.md', purpose: '继续读取同一文件', offset: 8000 } })
      return
    }
    pending.chat.messages.push({ role: 'assistant', content: '报告已生成' })
    event(pending.res, { type: 'done', data: { conversation_id: pending.chat.id,
      reply: '报告已生成', tool_steps: [{ name: 'workspace_action',
        result, arguments: JSON.stringify({ operation: 'write', path: 'report.md' }) }] } })
    pending.res.end()
    pending = null
    return
  }
  const name = url.pathname === '/' ? 'index.html' : decodeURIComponent(url.pathname.slice(1))
  const file = path.resolve(artifacts, 'frontend-dist', name)
  if (!file.startsWith(path.resolve(artifacts, 'frontend-dist') + path.sep)) return json(res, {}, 403)
  if (!fs.existsSync(file) || !fs.statSync(file).isFile()) return json(res, {}, 404)
  const ext = path.extname(file)
  res.writeHead(200, { 'Content-Type': ({ '.html': 'text/html; charset=utf-8', '.js': 'text/javascript', '.css': 'text/css' })[ext] || 'application/octet-stream' })
  fs.createReadStream(file).pipe(res)
}
async function check(name, fn) {
  try { await fn(); checks.push({ name, status: 'passed' }); console.log('PASS', name) }
  catch (error) { checks.push({ name, status: 'failed', error: error.message }); console.log('FAIL', name, error.message) }
}
async function pageFor(origin, viewport = { width: 1440, height: 900 }, provider = 'zhipu', desktop = false) {
  reset()
  settingsProvider = provider
  const context = await browser.newContext({ viewport, acceptDownloads: true })
  if (desktop) await context.addInitScript(({ fileId }) => {
    window.__workspaceReads = []
    window.__workspaceActions = []
    window.__permissionMode = 'manual'
    window.__logsOpened = 0
    window.__projectReads = []
    window.__testProjects = {}
    window.__testTheme = { color: '', opacity: 0.35, image: '' }
    window.agentDesktop = {
      getPermissionMode: async () => ({ mode: window.__permissionMode }),
      setPermissionMode: async mode => { window.__permissionMode = mode; return { mode } },
      assessWorkspaceAction: async (chatId, args, taskId) => {
        // Electron IPC 会结构化克隆参数；Vue 的响应式 Proxy 在这里会直接报 DataCloneError。
        args = structuredClone(args)
        if (window.__forceScoringFailure) {
          return { id: `${taskId}:${args.path}`, score: 10, available: false,
            reason: 'AI 评分失败，请确认是否允许本次操作', mode: window.__permissionMode,
            requires_approval: true }
        }
        const score = Number.isInteger(window.__forcePermissionScore)
          ? window.__forcePermissionScore
          : ['run', 'terminal', 'delete', 'move'].includes(args.operation) ? 9 : 5
        return { id: `${taskId}:${args.path}`, score, reason: '测试评分',
          mode: window.__permissionMode,
          requires_approval: window.__permissionMode === 'manual'
            || score >= (window.__permissionMode === 'auto' ? 9 : 7) }
      },
      getTheme: async () => window.__testTheme,
      saveTheme: async (colors, opacity, opacities) => { Object.assign(window.__testTheme,
        { colors: structuredClone(colors), opacity, opacities: structuredClone(opacities) }) },
      chooseThemeImage: async () => {
        const image = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII='
        window.__testTheme.image = image
        return { canceled: false, image }
      },
      clearThemeImage: async () => { window.__testTheme.image = '' },
      chooseProject: async chatId => { window.__testProjects[chatId] = {
        path: 'D:\\WorkFiles\\demo', name: 'demo' }
        return { canceled: false, ...window.__testProjects[chatId] } },
      findWorkspaces: async () => ({ candidates: [{ token: 'found-test', name: 'Vue商店',
        path: 'D:\\Projects\\Vue商店', markers: ['package.json'] }], truncated: false }),
      bindFoundWorkspace: async (chatId, token) => {
        if (token !== 'found-test') throw new Error('候选目录已失效')
        window.__testProjects[chatId] = { path: 'D:\\Projects\\Vue商店', name: 'Vue商店' }
        return { canceled: false, ...window.__testProjects[chatId] }
      },
      getProject: async chatId => window.__testProjects[chatId] || null,
      clearProject: async chatId => { delete window.__testProjects[chatId]; return { cleared: true } },
      listProjectCheckpoints: async () => [],
      openBackendLogs: async () => { window.__logsOpened += 1 },
      readProject: async (chatId, purpose, provider, assessmentId, approved) => {
        window.__projectReads.push({ chatId, purpose, provider, assessmentId, approved })
        return { canceled: false, project_name: 'demo', files: [],
          omitted: [], omitted_count: 0, total_files: 0 }
      },
      pickWorkspaceFile: async () => ({ canceled: false, token: 'picked-test',
        filename: '学习.md', path: 'D:\\WorkFiles\\学习.md' }),
      assessPickedWorkspaceFile: async () => ({ id: 'picked-score', score: 7,
        reason: '读取本机文件需确认', requires_approval: true }),
      readPickedWorkspaceFile: async (chatId, token, purpose) => {
        window.__workspaceReads.push({ chatId, token, purpose })
        return { canceled: false, file_id: fileId, filename: '学习.md', kind: 'document' }
      },
      workspaceAction: async (chatId, args, provider, taskId, assessmentId, approved) => {
        args = structuredClone(args)
        window.__workspaceActions.push({ chatId, args, provider, taskId, assessmentId, approved })
        return args.operation === 'read'
          ? { path: args.path, content: '内容', next_offset: null }
          : { action: 'created', path: args.path }
      },
    }
  }, { fileId: B })
  await context.addInitScript(({ id }) => {
    if (!localStorage.getItem('agent-selected-chat')) localStorage.setItem('agent-selected-chat', id)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => { window.__copied = text } } })
  }, { id: A })
  await context.route('**/*', route => {
    const address = route.request().url()
    return address.startsWith(origin + '/') || address.startsWith('data:') || address.startsWith('blob:')
      ? route.continue() : route.abort()
  })
  const page = await context.newPage()
  page.on('pageerror', error => runtimeErrors.push(error.message))
  await page.goto(origin)
  await page.locator('.composer-editor').waitFor()
  await page.waitForFunction(() => document.querySelector('.composer-editor')?.disabled === false)
  return { page, context }
}
async function done(page) {
  await page.waitForFunction(() => document.querySelector('.composer-editor')?.disabled === false)
}
async function fixture(origin, fn, viewport, provider, desktop = false) {
  const { page, context } = await pageFor(origin, viewport, provider, desktop)
  try { await fn(page) } finally { await context.close(); if (pending) { pending.res.end(); pending = null } }
}
async function run() {
  fs.mkdirSync(artifacts, { recursive: true })
  const candidates = [
    process.env.AGENT_PLAYWRIGHT_PATH,
    'playwright',
    path.join(__dirname, '_browser_runtime', 'node_modules', 'playwright'),
    path.join(require('node:os').homedir(), '.cache', 'codex-runtimes', 'codex-primary-runtime', 'dependencies', 'node', 'node_modules', 'playwright'),
  ].filter(Boolean)
  let playwright
  for (const candidate of candidates) {
    try { playwright = require(candidate); break } catch {}
  }
  if (!playwright) throw new Error('未找到 Playwright，请配置 AGENT_PLAYWRIGHT_PATH；没有自动安装依赖。')
  const vite = await import(pathToFileURL(path.join(root, 'fronted/node_modules/vite/dist/node/index.js')).href)
  await vite.build({ root: path.join(root, 'fronted'), build: { outDir: path.join(artifacts, 'frontend-dist'), emptyOutDir: true }, logLevel: 'warn' })
  server = http.createServer((req, res) => handle(req, res).catch(error => { console.error(error); if (!res.headersSent) json(res, {}, 500); else res.end() }))
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  const origin = 'http://127.0.0.1:' + server.address().port
  browser = await playwright.chromium.launch({ channel: 'msedge', headless: true })
  await check('API 设置可切换服务商并分别编辑模型', () => fixture(origin, async page => {
    await page.getByRole('button', { name: 'API 设置' }).click()
    const dialog = page.getByRole('dialog', { name: 'API 设置' })
    await dialog.getByLabel('服务商').selectOption('qwen')
    assert.equal(await dialog.getByLabel('模型编号（可直接修改）').inputValue(), 'qwen-plus')
    await dialog.getByLabel('模型编号（可直接修改）').fill('qwen-flash')
    await dialog.getByLabel('服务商').selectOption('gemini')
    assert.equal(await dialog.getByLabel('模型编号（可直接修改）').inputValue(), 'gemini-3.8-flash')
    await dialog.getByLabel('服务商').selectOption('qwen')
    assert.equal(await dialog.getByLabel('模型编号（可直接修改）').inputValue(), 'qwen-flash')
    await dialog.getByText('已保存的密钥不会回显到输入框').waitFor()
  }))
  await check('恢复选中聊天、标题同步、置顶高亮', () => fixture(origin, async page => {
    assert.equal(await page.locator('.current-chat-title').innerText(), 'Vue 学习')
    assert.equal(await page.locator('.history-row.selected').count(), 1)
    await page.getByRole('button', { name: '报告草稿', exact: true }).click()
    await done(page)
    assert.equal(await page.locator('.history-title').first().innerText(), '报告草稿')
    await page.reload(); await done(page)
    assert.equal(await page.locator('.current-chat-title').innerText(), '报告草稿')
  }))
  await check('顶部模型、文件卡片与当前聊天助手设定', () => fixture(origin, async page => {
    await page.getByRole('region', { name: '使用模型' }).getByText('下一轮：zhipu · glm-4.7-flash').waitFor()
    await page.getByRole('button', { name: '助手设定', exact: true }).click()
    const editor = page.getByRole('dialog', { name: '助手设定' })
    await editor.getByRole('textbox', { name: '助手名字' }).fill('小月')
    await editor.getByRole('textbox', { name: '助手角色设定' }).fill('耐心的老师')
    await editor.getByRole('button', { name: '保存' }).click()
    await editor.waitFor({ state: 'hidden' })
    assert.equal(chats.get(A).persona, '耐心的老师')
    assert.equal(chats.get(A).assistant_name, '小月')
    assert.equal(await page.getByRole('region', { name: '本聊天文件' }).getByText('暂无文件').count(), 1)
  }))
  await check('输入输出格式按聊天保存并控制显示', () => fixture(origin, async page => {
    await page.getByLabel('输入格式').selectOption('plain')
    await page.getByLabel('回答格式').selectOption('json')
    await page.locator('.composer-editor').fill('纯文本问题')
    await page.getByRole('button', { name: '发送', exact: true }).click(); await done(page)
    assert.equal(chats.get(A).input_format, 'plain')
    assert.equal(chats.get(A).output_format, 'json')
    assert.equal(await page.locator('.plain-response').count() > 0, true)
    await page.getByRole('button', { name: '报告草稿', exact: true }).click(); await done(page)
    assert.equal(await page.getByLabel('回答格式').inputValue(), 'markdown')
  }))
  await check('项目选择仅属于当前聊天', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '项目与文件' }).click()
    const panel = page.getByRole('dialog', { name: '项目与文件' })
    await page.screenshot({ path: path.join(artifacts, 'project-panel.png') })
    await panel.getByRole('button', { name: '选择工作项目文件夹' }).click()
    await panel.getByRole('button', { name: '完成' }).click()
    await page.getByText('项目：D:\\WorkFiles\\demo', { exact: true }).waitFor()
    await page.getByRole('button', { name: '报告草稿', exact: true }).click(); await done(page)
    assert.equal(await page.getByRole('button', { name: '项目与文件' }).innerText(), '项目与文件')
    await page.getByRole('button', { name: 'Vue 学习', exact: true }).click(); await done(page)
    await page.getByText('项目：D:\\WorkFiles\\demo', { exact: true }).waitFor()
  }, undefined, 'zhipu', true))
  await check('可按需求寻找工作区并绑定到当前聊天', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '项目与文件' }).click()
    const panel = page.getByRole('dialog', { name: '项目与文件' })
    await panel.getByRole('textbox', { name: '工作区线索' }).fill('Vue商店')
    await panel.getByRole('button', { name: '查找候选目录' }).click()
    await panel.getByRole('button', { name: '选用此目录' }).click()
    await page.getByText('当前文件夹：D:\\Projects\\Vue商店').waitFor()
  }, undefined, 'zhipu', true))
  await check('API 用量可查看并设置每日上限', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '用量' }).click()
    const panel = page.getByRole('dialog', { name: 'API 用量' })
    await panel.getByText('50', { exact: true }).waitFor()
    await panel.getByRole('spinbutton', { name: '每日 token 上限（0 为不限制）' }).fill('200')
    await panel.getByRole('button', { name: '保存上限' }).click()
    await panel.getByText('每日上限已保存。达到上限后，新聊天请求会暂停。').waitFor()
    assert.equal(usageLimit, 200)
  }))
  await check('背景颜色和照片透明度可调', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '主题' }).click()
    const panel = page.getByRole('dialog', { name: '主题设置' })
    await panel.getByRole('checkbox', { name: '整页底色' }).check()
    await panel.getByRole('checkbox', { name: '正文文字' }).check()
    await panel.getByRole('button', { name: '选择照片' }).click()
    assert.match(await page.evaluate(() => document.documentElement.style.getPropertyValue('--theme-photo')), /data:image\/png/)
    await panel.getByRole('slider', { name: '照片不透明度' }).fill('0.7')
    await panel.getByRole('slider', { name: '整页底色透明度' }).fill('0.5')
    await page.screenshot({ path: path.join(artifacts, 'theme-panel.png') })
    await panel.getByRole('button', { name: '保存主题' }).click()
    await panel.waitFor({ state: 'hidden' })
    assert.equal(await page.evaluate(() => window.__testTheme.colors.canvas), '#f6f8ff')
    assert.equal(await page.evaluate(() => window.__testTheme.opacities.canvas), 0.5)
    assert.match(await page.evaluate(() => document.documentElement.style.getPropertyValue('--theme-canvas')), /0\.5/)
    assert.equal(await page.evaluate(() => document.documentElement.style.getPropertyValue('--theme-photo-opacity')), '0.7')
    assert.equal(await page.evaluate(() => document.documentElement.classList.contains('has-theme-photo')), true)
  }, undefined, 'zhipu', true))
  await check('无照片时纯色透明度可保存且项目入口唯一', () => fixture(origin, async page => {
    assert.equal(await page.locator('.chat-header').getByRole('button', { name: '项目与文件' }).count(), 1)
    assert.equal(await page.locator('.chat-header').getByRole('button', { name: '工作文件夹' }).count(), 0)
    assert.equal(await page.locator('.chat-header .icon-button').count(), 0)
    for (const label of ['API 设置', '资料库', '导出 Markdown']) {
      assert.equal((await page.locator('.chat-header').getByRole('button', { name: label }).innerText()).trim(), label)
    }
    assert.equal(await page.getByRole('region', { name: '本聊天文件' }).getByRole('button', { name: '管理当前项目' }).count(), 0)
    await page.getByRole('button', { name: '主题' }).click()
    const panel = page.getByRole('dialog', { name: '主题设置' })
    await panel.getByRole('checkbox', { name: '侧栏' }).check()
    await panel.getByRole('slider', { name: '侧栏透明度' }).fill('0.4')
    await panel.getByRole('button', { name: '保存主题' }).click()
    await panel.waitFor({ state: 'hidden' })
    assert.equal(await page.evaluate(() => window.__testTheme.opacities.sidebar), 0.4)
    assert.match(await page.evaluate(() => document.documentElement.style.getPropertyValue('--theme-sidebar')), /0\.4/)
    assert.equal(await page.evaluate(() => document.documentElement.classList.contains('has-theme-photo')), false)
    await page.getByRole('button', { name: '主题' }).click()
    assert.equal(await page.getByRole('slider', { name: '侧栏透明度' }).inputValue(), '0.4')
  }, undefined, 'zhipu', true))
  await check('DeepSeek 思考开关随本轮请求发送', () => fixture(origin, async page => {
    await page.getByLabel('深度思考').check()
    await page.locator('.composer-editor').fill('思考一下')
    await page.getByRole('button', { name: '发送', exact: true }).click(); await done(page)
    assert.equal(requests.at(-1).thinking, true)
  }, undefined, 'deepseek'))
  await check('隔离和通开记忆按聊天开启，发送时不再弹确认框', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '检索记忆' }).click()
    const panel = page.getByRole('dialog', { name: '检索记忆' })
    await panel.getByRole('checkbox', { name: '通开式检索记忆' }).check()
    await panel.getByRole('textbox', { name: '新增通开记忆' }).fill('我偏好 Vue')
    const saved = page.waitForResponse(response => response.url().endsWith('/chat/memories/shared')
      && response.request().method() === 'POST')
    await panel.getByRole('button', { name: '保存通开记忆' }).click()
    await saved
    assert.equal(sharedMemories.length, 1)
    await panel.getByRole('button', { name: '关闭' }).click()
    mode = 'memory'
    await page.locator('.composer-editor').fill('Vue 项目')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await done(page)
    assert.equal(await page.getByRole('dialog', { name: '确认检索记忆' }).count(), 0)
    assert.equal(requests.at(-1).approved_memories, undefined)
    await page.locator('.composer-editor').fill('Vue 项目')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await done(page)
    assert.equal(requests.at(-1).approved_memories, undefined)
    await page.getByRole('button', { name: '报告草稿', exact: true }).click(); await done(page)
    await page.getByRole('button', { name: '检索记忆' }).click()
    assert.equal(await page.getByRole('dialog', { name: '检索记忆' })
      .getByRole('checkbox', { name: '通开式检索记忆' }).isChecked(), false)
  }))
  await check('开发任务按聊天保存，继续时带上任务编号', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '开发任务', exact: true }).click()
    const panel = page.getByRole('dialog', { name: '开发任务' })
    await panel.getByRole('textbox', { name: '开发任务目标' }).fill('修复 Vue 页面')
    await panel.getByRole('button', { name: '开始任务' }).click()
    await panel.getByText('当前目标：修复 Vue 页面').waitFor()
    await panel.getByRole('button', { name: '继续执行' }).click()
    await done(page)
    assert.ok(requests.at(-1).development_task_id)
    await page.reload(); await done(page)
    await page.getByRole('button', { name: /开发任务/ }).click()
    await page.getByRole('dialog', { name: '开发任务' }).getByText('当前目标：修复 Vue 页面').waitFor()
  }))
  await check('各聊天草稿隔离、刷新恢复', () => fixture(origin, async page => {
    await page.getByRole('textbox', { name: '消息', exact: true }).fill('Vue 草稿')
    await page.getByRole('button', { name: '报告草稿', exact: true }).click(); await done(page)
    assert.equal(await page.locator('.composer-editor').inputValue(), '')
    await page.locator('.composer-editor').fill('报告草稿内容')
    await page.getByRole('button', { name: 'Vue 学习', exact: true }).click(); await done(page)
    assert.equal(await page.locator('.composer-editor').inputValue(), 'Vue 草稿')
    await page.reload(); await done(page)
    assert.equal(await page.locator('.composer-editor').inputValue(), 'Vue 草稿')
  }))
  await check('聊天标题筛选、空状态、清空恢复', () => fixture(origin, async page => {
    const search = page.getByRole('searchbox', { name: '搜索聊天标题' })
    await search.fill('vue')
    assert.equal(await page.locator('.history-title').count(), 1)
    await search.fill('不存在的标题')
    await page.getByText('没有匹配的聊天', { exact: true }).waitFor()
    await search.fill('')
    assert.equal(await page.locator('.history-title').count(), 2)
  }))
  await check('筛选期间新建聊天仍显示当前选中项', () => fixture(origin, async page => {
    await page.getByRole('searchbox').fill('Vue')
    await page.getByRole('button', { name: '＋ 新建聊天', exact: true }).click()
    await page.getByRole('button', { name: '开始聊天', exact: true }).click(); await done(page)
    assert.equal(await page.locator('.history-row.selected').count(), 1, '新聊天被旧搜索条件隐藏')
  }))
  await check('新聊天首次提问自动命名并保持置顶', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '＋ 新建聊天', exact: true }).click()
    await page.getByRole('button', { name: '开始聊天', exact: true }).click(); await done(page)
    assert.equal(await page.locator('.current-chat-title').innerText(), '新建聊天')
    await page.locator('.composer-editor').fill('三天 Vue 学习计划')
    await page.getByRole('button', { name: '发送', exact: true }).click(); await done(page)
    assert.equal(await page.locator('.current-chat-title').innerText(), '三天 Vue 学习计划')
    assert.equal(await page.locator('.history-title').first().innerText(), '三天 Vue 学习计划')
  }))
  await check('自定义聊天名称和角色', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '＋ 新建聊天', exact: true }).click()
    await page.getByLabel('聊天名称（可留空）').fill('店员助手')
    await page.getByLabel('角色与个性').fill('只根据资料库回答库存')
    await page.getByRole('button', { name: '开始聊天', exact: true }).click(); await done(page)
    assert.equal(await page.locator('.current-chat-title').innerText(), '店员助手')
    assert.equal(chats.get([...chats.keys()].at(-1)).persona, '只根据资料库回答库存')
  }))
  await check('新建聊天时上传资料并在资料库查看', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '＋ 新建聊天', exact: true }).click()
    const setupBounds = await page.getByRole('dialog', { name: '新建聊天' }).boundingBox()
    assert.ok(setupBounds && setupBounds.y >= 0 && setupBounds.y + setupBounds.height <= 900)
    await page.getByLabel('资料库文件（可稍后上传）').setInputFiles({
      name: 'stock.csv', mimeType: 'text/csv', buffer: Buffer.from('product_name,stock\nmouse,2\n'),
    })
    page.once('dialog', dialog => dialog.accept())
    await page.getByRole('button', { name: '开始聊天', exact: true }).click(); await done(page)
    await page.getByRole('button', { name: '资料库', exact: true }).click()
    const knowledgeBounds = await page.getByRole('dialog', { name: '当前聊天的资料库' }).boundingBox()
    assert.ok(knowledgeBounds && knowledgeBounds.y >= 0 && knowledgeBounds.y + knowledgeBounds.height <= 900)
    await page.getByText('stock.csv · 库存表').waitFor()
  }))
  await check('聊天重命名、删除与草稿清理', () => fixture(origin, async page => {
    await page.locator('.history-entry').first().hover()
    await page.getByRole('button', { name: '聊天选项', exact: true }).first().click()
    await page.locator('.chat-options').getByRole('button', { name: '重命名', exact: true }).click()
    const renameDialog = page.getByRole('dialog', { name: '重命名聊天' })
    await renameDialog.getByRole('textbox', { name: '新的聊天名称' }).fill('我的新标题')
    await renameDialog.getByRole('button', { name: '保存' }).click(); await done(page)
    assert.equal(await page.locator('.current-chat-title').innerText(), '我的新标题')
    await page.locator('.composer-editor').fill('待删除草稿')
    await page.locator('.history-entry').first().hover()
    await page.getByRole('button', { name: '聊天选项', exact: true }).first().click()
    page.once('dialog', dialog => dialog.accept())
    await page.getByRole('button', { name: '删除', exact: true }).click(); await done(page)
    assert.equal(await page.locator('.history-title').count(), 1)
    assert.equal(await page.evaluate(id => localStorage.getItem('agent-draft:' + id), A), null)
  }))
  await check('Enter 发送、Shift 换行、输入法确认不误发、联网开关', () => fixture(origin, async page => {
    const input = page.locator('.composer-editor')
    await input.fill('第一行'); await input.press('Shift+Enter')
    assert.equal(await input.inputValue(), '第一行\n')
    await input.dispatchEvent('keydown', { key: 'Enter', isComposing: true })
    assert.equal(requests.length, 0)
    await page.getByRole('button', { name: '联网搜索', exact: true }).click()
    await input.press('Enter'); await done(page)
    assert.equal(requests.length, 1)
    assert.equal(requests[0].web_search, false)
    assert.equal(requests[0].messages.length, 1)
    await page.getByText('测试回答：', { exact: false }).last().waitFor()
  }))
  await check('DeepSeek 可复用智谱搜索并可在本轮关闭', async () => {
    await fixture(origin, async page => {
      const search = page.getByRole('button', { name: '联网搜索', exact: true })
      assert.equal(await search.isDisabled(), false)
      await page.locator('.composer-editor').fill('只用 DeepSeek')
      await page.locator('.composer-editor').press('Enter'); await done(page)
      assert.equal(requests.at(-1).web_search, true)
      await search.click()
      await page.locator('.composer-editor').fill('不联网')
      await page.locator('.composer-editor').press('Enter'); await done(page)
      assert.equal(requests.at(-1).web_search, false)
    }, undefined, 'deepseek')
  })
  await check('主动停止后刷新仍可继续原任务', () => fixture(origin, async page => {
    mode = 'slow'
    await page.locator('.composer-editor').fill('长任务')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await page.getByRole('button', { name: '停止', exact: true }).click()
    await done(page)
    await page.getByText('对话内容被主动停止', { exact: true }).waitFor()
    assert.equal(await page.getByRole('button', { name: '停止', exact: true }).count(), 0)
    mode = 'normal'
    await page.reload()
    await page.getByRole('button', { name: '继续上次任务' }).click(); await done(page)
    assert.equal(requests.length, 2)
    assert.match(requests.at(-1).messages[0].content, /长任务/)
    assert.equal(await page.getByRole('button', { name: '继续上次任务' }).count(), 0)
  }))
  await check('连接提前结束会报错、允许重新发送', () => fixture(origin, async page => {
    mode = 'broken'
    await page.locator('.composer-editor').fill('异常连接')
    await page.getByRole('button', { name: '发送', exact: true }).click(); await done(page)
    assert.match(await page.getByRole('alert').innerText(), /连接提前结束/)
    mode = 'normal'
    await page.getByRole('button', { name: '继续上次任务' }).click(); await done(page)
    assert.match(requests.at(-1).messages[0].content, /异常连接/)
    assert.equal(await page.getByRole('alert').count(), 0)
  }))
  await check('实时工具进度与结束清理', () => fixture(origin, async page => {
    mode = 'tools'
    await page.locator('.composer-editor').fill('生成报告')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await page.getByRole('list', { name: '本轮工具进度' }).getByText('执行中', { exact: true }).waitFor()
    await page.getByRole('list', { name: '本轮工具进度' }).getByText('已完成', { exact: true }).waitFor()
    await done(page)
    assert.equal(await page.locator('.live-tool-list').count(), 0)
  }))
  await check('Markdown 渲染、安全清理、来源过滤去重', () => fixture(origin, async page => {
    assert.equal(await page.locator('.markdown-body table').count(), 1)
    assert.equal(await page.locator('.markdown-body script, .markdown-body [onerror], .markdown-body a[href^="javascript:"]').count(), 0)
    assert.equal(await page.evaluate(() => window.__unsafe), undefined)
    const links = page.getByRole('region', { name: '搜索来源' }).locator('a')
    assert.equal(await links.count(), 1)
    assert.equal(await links.first().getAttribute('rel'), 'noopener noreferrer')
  }))
  await check('复制原始 Markdown、导出 Markdown 下载', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '复制回答', exact: true }).click()
    assert.equal(await page.evaluate(() => window.__copied), body)
    const download = page.waitForEvent('download')
    await page.getByRole('button', { name: '导出 Markdown', exact: true }).click()
    const file = await download
    assert.match(file.suggestedFilename(), /\.md$/)
    await file.saveAs(path.join(artifacts, 'exported-chat.md'))
    assert.match(fs.readFileSync(path.join(artifacts, 'exported-chat.md'), 'utf8'), /测试聊天/)
  }))
  await check('附件上传保留草稿并在文件框显示', () => fixture(origin, async page => {
    await page.locator('.composer-editor').fill('请分析此资料')
    page.once('dialog', dialog => dialog.accept())
    await page.getByLabel('上传资料', { exact: true }).setInputFiles({ name: '资料.md', mimeType: 'text/markdown', buffer: Buffer.from('# 学习资料') })
    await page.getByRole('region', { name: '本聊天文件' }).getByText('资料.md').waitFor()
    assert.equal(await page.locator('.composer-editor').inputValue(), '请分析此资料')
    await page.getByRole('button', { name: '发送', exact: true }).click(); await done(page)
    assert.equal(requests.at(-1).attachment_ids.length, 1)
    page.once('dialog', dialog => dialog.accept())
    await page.getByRole('region', { name: '本聊天文件' }).getByRole('button', { name: '下轮读取' }).click()
    await page.locator('.composer-editor').fill('再读一次')
    await page.getByRole('button', { name: '发送', exact: true }).click(); await done(page)
    assert.equal(requests.at(-1).attachment_ids.length, 1)
  }))
  await check('多文件上传后列出每个选中的文件', () => fixture(origin, async page => {
    page.once('dialog', dialog => dialog.accept())
    await page.getByLabel('上传资料', { exact: true }).setInputFiles([
      { name: '第一份.md', mimeType: 'text/markdown', buffer: Buffer.from('# A') },
      { name: '第二份.json', mimeType: 'application/json', buffer: Buffer.from('{"ok":true}') },
    ])
    await page.getByRole('region', { name: '本聊天文件' }).getByText('第二份.json').waitFor()
    const draft = await page.locator('.composer-editor').inputValue()
    assert.equal(draft, '')
    assert.equal(await page.getByRole('region', { name: '本聊天文件' }).getByText('第一份.md').count(), 1)
  }))
  await check('工作文件夹生成文件先确认，结果返回 Agent', () => fixture(origin, async page => {
    mode = 'workspace'
    await page.getByRole('button', { name: '项目与文件' }).click()
    await page.getByRole('dialog', { name: '项目与文件' }).getByRole('button', { name: '选择工作项目文件夹' }).click()
    await page.getByRole('dialog', { name: '项目与文件' }).getByRole('button', { name: '完成' }).click()
    await page.locator('.composer-editor').fill('在工作文件夹生成报告')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await page.getByRole('dialog', { name: '确认读取项目' })
      .getByRole('button', { name: '允许本轮读取' }).click()
    await page.getByRole('dialog', { name: '确认文件操作' }).waitFor()
    await page.getByRole('dialog', { name: '确认文件操作' })
      .getByRole('button', { name: '允许本次操作' }).click()
    await done(page)
    const operations = await page.evaluate(() => ({
      actions: window.__workspaceActions,
    }))
    assert.equal(operations.actions.length, 1)
    assert.equal(operations.actions[0].args.path, 'report.md')
    assert.equal(requests.find(item => item.workspace_result)?.workspace_result.action, 'created')
    assert.equal(requests.find(item => item.workspace_enabled)?.workspace_enabled, true)
  }, undefined, 'zhipu', true))
  await check('AI 模式低分自动执行，高分仍需确认', () => fixture(origin, async page => {
    mode = 'workspace'
    await page.getByRole('button', { name: '项目与文件' }).click()
    const panel = page.getByRole('dialog', { name: '项目与文件' })
    await panel.getByRole('button', { name: '选择工作项目文件夹' }).click()
    await panel.getByLabel('Agent 文件权限模式').selectOption('ai')
    await panel.getByRole('button', { name: '完成' }).click()
    await page.locator('.composer-editor').fill('生成低风险文件')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await done(page)
    assert.equal((await page.evaluate(() => window.__workspaceActions))[0].approved, false)
    assert.equal((await page.evaluate(() => window.__projectReads))[0].approved, false)
    await page.evaluate(() => { window.__forcePermissionScore = 8 })
    await page.locator('.composer-editor').fill('生成高风险文件')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await page.getByRole('dialog', { name: '确认读取项目' })
      .getByRole('button', { name: '允许本轮读取' }).click()
    const approval = page.getByRole('dialog', { name: '确认文件操作' })
    await approval.getByText('高风险警告', { exact: false }).waitFor()
    assert.equal((await page.evaluate(() => window.__workspaceActions)).length, 1)
    await approval.getByRole('button', { name: '允许本次操作' }).click()
    await done(page)
    assert.equal((await page.evaluate(() => window.__workspaceActions))[1].approved, true)
  }, undefined, 'zhipu', true))
  await check('宽松模式普通读取自动执行，九分仍须确认', () => fixture(origin, async page => {
    mode = 'workspace'
    await page.getByRole('button', { name: '项目与文件' }).click()
    const panel = page.getByRole('dialog', { name: '项目与文件' })
    await panel.getByRole('button', { name: '选择工作项目文件夹' }).click()
    await panel.getByLabel('Agent 文件权限模式').selectOption('auto')
    await panel.getByRole('button', { name: '完成' }).click()
    await page.evaluate(() => { window.__forcePermissionScore = 8 })
    await page.locator('.composer-editor').fill('执行八分操作')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await done(page)
    assert.equal((await page.evaluate(() => window.__workspaceActions))[0].approved, false)
    await page.evaluate(() => { window.__forcePermissionScore = 9 })
    await page.locator('.composer-editor').fill('执行九分操作')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await page.getByRole('dialog', { name: '确认读取项目' })
      .getByRole('button', { name: '允许本轮读取' }).click()
    const approval = page.getByRole('dialog', { name: '确认文件操作' })
    await approval.waitFor()
    assert.equal((await page.evaluate(() => window.__workspaceActions)).length, 1)
    await approval.getByRole('button', { name: '允许本次操作' }).click()
    await done(page)
    assert.equal((await page.evaluate(() => window.__workspaceActions))[1].approved, true)
  }, undefined, 'zhipu', true))
  await check('评分失败时不自动操作，直接询问用户是否允许', () => fixture(origin, async page => {
    mode = 'workspace'
    await page.getByRole('button', { name: '项目与文件' }).click()
    const panel = page.getByRole('dialog', { name: '项目与文件' })
    await panel.getByRole('button', { name: '选择工作项目文件夹' }).click()
    await panel.getByLabel('Agent 文件权限模式').selectOption('auto')
    await panel.getByRole('button', { name: '完成' }).click()
    await page.evaluate(() => { window.__forceScoringFailure = true })
    await page.locator('.composer-editor').fill('读取并修改文件')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    const projectApproval = page.getByRole('dialog', { name: '确认读取项目' })
    await projectApproval.getByText('评分失败，无法判断实际风险', { exact: false }).waitFor()
    assert.equal((await page.evaluate(() => window.__projectReads)).length, 0)
    await projectApproval.getByRole('button', { name: '允许本轮读取' }).click()
    const approval = page.getByRole('dialog', { name: '确认文件操作' })
    await approval.getByText('评分失败，无法判断实际风险', { exact: false }).waitFor()
    assert.equal((await page.evaluate(() => window.__workspaceActions)).length, 0)
    await approval.getByRole('button', { name: '允许本次操作' }).click()
    await done(page)
    assert.equal((await page.evaluate(() => window.__workspaceActions))[0].approved, true)
  }, undefined, 'zhipu', true))
  await check('拒绝项目读取后仍回答，但不再访问或自动保存到该项目', () => fixture(origin, async page => {
    mode = 'artifact_only'
    await page.getByRole('button', { name: '项目与文件' }).click()
    const panel = page.getByRole('dialog', { name: '项目与文件' })
    await panel.getByRole('button', { name: '选择工作项目文件夹' }).click()
    await panel.getByRole('button', { name: '完成' }).click()
    await page.locator('.composer-editor').fill('分析项目并给我其他办法')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await page.getByRole('dialog', { name: '确认读取项目' })
      .getByRole('button', { name: '拒绝' }).click()
    await done(page)
    assert.equal(requests.at(-1).project_read_denied, true)
    assert.equal(requests.at(-1).workspace_enabled, false)
    assert.equal((await page.evaluate(() => window.__projectReads)).length, 0)
    assert.equal((await page.evaluate(() => window.__workspaceActions)).length, 0)
  }, undefined, 'zhipu', true))
  await check('拒绝文件操作后不执行，并把拒绝结果交给 Agent', () => fixture(origin, async page => {
    mode = 'workspace'
    await page.getByRole('button', { name: '项目与文件' }).click()
    const panel = page.getByRole('dialog', { name: '项目与文件' })
    await panel.getByRole('button', { name: '选择工作项目文件夹' }).click()
    await panel.getByRole('button', { name: '完成' }).click()
    await page.locator('.composer-editor').fill('生成文件')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await page.getByRole('dialog', { name: '确认读取项目' })
      .getByRole('button', { name: '允许本轮读取' }).click()
    await page.getByRole('dialog', { name: '确认文件操作' })
      .getByRole('button', { name: '拒绝' }).click()
    await done(page)
    assert.equal((await page.evaluate(() => window.__workspaceActions)).length, 0)
    const rejected = requests.find(item => item.workspace_result)?.workspace_result
    assert.equal(rejected.code, 'user_denied')
    assert.equal(rejected.executed, false)
  }, undefined, 'zhipu', true))
  await check('生成文件自动保存到当前聊天项目', () => fixture(origin, async page => {
    mode = 'artifact_only'
    await page.getByRole('button', { name: '项目与文件' }).click()
    const panel = page.getByRole('dialog', { name: '项目与文件' })
    await panel.getByRole('button', { name: '选择工作项目文件夹' }).click()
    await panel.getByLabel('Agent 文件权限模式').selectOption('ai')
    await panel.getByRole('button', { name: '完成' }).click()
    await page.locator('.composer-editor').fill('生成 Markdown 报告并保存')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await done(page)
    const saved = await page.evaluate(() => window.__workspaceActions)
    assert.equal(saved.length, 1)
    assert.equal(saved[0].args.operation, 'save_artifact')
    assert.equal(saved[0].args.path, 'report.md')
    assert.equal(saved[0].approved, false)
  }, undefined, 'zhipu', true))
  await check('手动模式每次读取同一路径都确认', () => fixture(origin, async page => {
    mode = 'workspace_read_repeat'
    await page.getByRole('button', { name: '项目与文件' }).click()
    await page.getByRole('dialog', { name: '项目与文件' }).getByRole('button', { name: '选择工作项目文件夹' }).click()
    await page.getByRole('dialog', { name: '项目与文件' }).getByRole('button', { name: '完成' }).click()
    await page.locator('.composer-editor').fill('连续读取 notes.md')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await page.getByRole('dialog', { name: '确认读取项目' })
      .getByRole('button', { name: '允许本轮读取' }).click()
    const approval = page.getByRole('dialog', { name: '确认文件操作' })
    await approval.waitFor()
    await approval.getByRole('button', { name: '允许本次操作' }).click()
    await approval.waitFor()
    await approval.getByRole('button', { name: '允许本次操作' }).click()
    await done(page)
    const actions = await page.evaluate(() => window.__workspaceActions)
    assert.equal(actions.length, 2)
    assert.deepEqual(actions.map(item => item.args.offset), [0, 8000])
    assert.equal(await approval.count(), 0)
  }, undefined, 'zhipu', true))
  await check('旧项目读取也先在底部确认', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '项目与文件' }).click()
    await page.getByRole('dialog', { name: '项目与文件' }).getByRole('button', { name: '选择工作项目文件夹' }).click()
    await page.getByRole('dialog', { name: '项目与文件' }).getByRole('button', { name: '完成' }).click()
    await page.locator('.composer-editor').fill('检查项目代码')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    const approval = page.getByRole('dialog', { name: '确认读取项目' })
    await approval.waitFor()
    await approval.getByRole('button', { name: '拒绝' }).click()
    await done(page)
    assert.equal(await page.evaluate(() => window.__projectReads.length), 0)
    await page.locator('.composer-editor').fill('检查项目代码')
    await page.getByRole('button', { name: '发送', exact: true }).click()
    await approval.getByRole('button', { name: '允许本轮读取' }).click()
    await done(page)
    assert.equal(await page.evaluate(() => window.__projectReads.length), 1)
    assert.equal(requests.at(-1).project_context.project_name, 'demo')
  }, undefined, 'zhipu', true))
  await check('手动选择文件后也在底部确认才读取', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '读取本机文件' }).click()
    const approval = page.getByRole('dialog', { name: '确认读取文件' })
    await approval.waitFor()
    assert.equal(await page.evaluate(() => window.__workspaceReads.length), 0)
    await approval.getByRole('button', { name: '允许读取一次' }).click()
    await page.getByRole('status').getByText(/已读取本机文件“学习.md”/).waitFor()
    assert.equal(await page.evaluate(() => window.__workspaceReads.length), 1)
  }, undefined, 'zhipu', true))
  await check('桌面端可直接打开后台日志目录', () => fixture(origin, async page => {
    await page.getByRole('button', { name: '项目与文件' }).click()
    await page.getByRole('dialog', { name: '项目与文件' }).getByRole('button', { name: '打开后台日志' }).click()
    assert.equal(await page.evaluate(() => window.__logsOpened), 1)
  }, undefined, 'zhipu', true))
  for (const width of [1440, 768, 390, 320]) {
    await check('布局宽度 ' + width + '：对齐、无横向溢出、侧栏伸缩', () => fixture(origin, async page => {
      for (const collapsed of [false, true]) {
        if (collapsed) await page.getByRole('button', { name: '收起侧栏', exact: true }).click()
        const metrics = await page.evaluate(() => {
          const tools = document.querySelector('.composer-tools').getBoundingClientRect()
          const editor = document.querySelector('.composer-editor').getBoundingClientRect()
          return { overflow: document.documentElement.scrollWidth > innerWidth, tools: { y: tools.y, height: tools.height }, editor: { y: editor.y, height: editor.height } }
        })
        assert.equal(metrics.overflow, false)
        assert.ok(Math.abs(metrics.tools.height - metrics.editor.height) <= 1)
        assert.ok(Math.abs(metrics.tools.y - metrics.editor.y) <= 1)
        await page.screenshot({ path: path.join(artifacts, 'layout-' + width + (collapsed ? '-closed' : '-open') + '.png'), fullPage: true })
      }
      await page.getByRole('button', { name: '展开侧栏', exact: true }).click()
      assert.equal(await page.locator('.sidebar').count(), 1)
    }, { width, height: width < 500 ? 844 : 900 }))
  }
  await check('所有页面无未处理 JavaScript 异常', async () => assert.deepEqual(runtimeErrors, []))
}
;(async () => {
  let fatal
  try { await run() } catch (error) { fatal = error.stack; console.error(fatal) }
  finally {
    if (browser) await browser.close()
    if (server) { server.closeAllConnections(); await new Promise(resolve => server.close(resolve)) }
    fs.mkdirSync(artifacts, { recursive: true })
    const status = fatal ? 'error' : checks.some(item => item.status === 'failed') ? 'failed' : 'passed'
    fs.writeFileSync(path.join(artifacts, 'browser-summary.json'), JSON.stringify({ status, checks, runtimeErrors, ...(fatal ? { message: fatal } : {}) }, null, 2))
    process.exitCode = status === 'passed' ? 0 : 1
  }
})()

