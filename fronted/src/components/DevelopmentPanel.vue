<script setup>
import { ref, computed, onMounted } from 'vue'

const props = defineProps({
  conversationId: { type: String, required: true },
  project: { type: Object, default: null },
  busy: { type: Boolean, default: false },
})
const emit = defineEmits(['close', 'changed', 'continue'])
const desktop = Boolean(window.agentDesktop)
const tasks = ref([])
const selectedTaskId = ref('')
const events = ref([])
const goal = ref('')
const session = ref(null)
const review = ref(null)
const checkResult = ref(null)
const gitState = ref(null)
const gitDiff = ref('')
const previewUrl = ref('')
const previewImage = ref('')
const skills = ref([])
const selectedSkillIds = ref([])
const skillDraft = ref({ id: '', name: '', description: '', instructions: '' })
const working = ref(false)
const error = ref('')
const notice = ref('')

const activeTask = computed(() => tasks.value.find(item => item.status === 'active') || null)
const selectedTask = computed(() => tasks.value.find(item => item.id === selectedTaskId.value) || null)

async function api(path, options = {}) {
  const response = await fetch(path, options)
  const data = await response.json().catch(() => ({}))
  if (!response.ok) throw new Error(data.detail || `HTTP ${response.status}`)
  return data
}

async function load() {
  const base = `/chat/history/${encodeURIComponent(props.conversationId)}`
  const [taskData, skillData, chosen] = await Promise.all([
    api(`${base}/dev-tasks`), api('/chat/skills'), api(`${base}/skills`),
  ])
  tasks.value = taskData.tasks || []
  skills.value = skillData.skills || []
  selectedSkillIds.value = (chosen.skills || []).map(item => item.id)
  selectedTaskId.value = activeTask.value?.id || tasks.value[0]?.id || ''
  if (selectedTaskId.value) await loadEvents()
  if (desktop && props.project) session.value = await window.agentDesktop.getDevSession(props.conversationId)
}

async function loadEvents() {
  if (!selectedTaskId.value) { events.value = []; return }
  const data = await api(`/chat/history/${props.conversationId}/dev-tasks/${selectedTaskId.value}/events`)
  events.value = data.events || []
}

async function action(work, success = '') {
  if (working.value || props.busy) return
  working.value = true
  error.value = ''
  notice.value = ''
  try {
    await work()
    if (success) notice.value = success
  } catch (cause) { error.value = cause.message }
  finally { working.value = false }
}

async function createTask() {
  await action(async () => {
    const task = await api(`/chat/history/${props.conversationId}/dev-tasks`, {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ goal: goal.value.trim() }),
    })
    goal.value = ''
    await load()
    selectedTaskId.value = task.id
    emit('changed')
  }, '开发任务已建立。发送问题后，Agent 会更新步骤。')
}

async function finishTask() {
  if (!activeTask.value) return
  await action(async () => {
    await api(`/chat/history/${props.conversationId}/dev-tasks/${activeTask.value.id}/finish`, { method: 'POST' })
    await load()
    emit('changed')
  }, '任务已标记完成。')
}

async function createWorkspace() {
  await action(async () => {
    const result = await window.agentDesktop.createDevSession(props.conversationId)
    if (result.canceled) return
    session.value = await window.agentDesktop.getDevSession(props.conversationId)
    emit('changed')
  }, '隔离工作区已创建；Agent 后续文件操作将写入副本。')
}

async function reviewWorkspace() {
  await action(async () => {
    review.value = await window.agentDesktop.reviewDevSession(props.conversationId)
    checkResult.value = null
    // 预览后尝试在隔离环境验证；没有 Docker 时明确展示未验证状态。
    try { checkResult.value = await window.agentDesktop.runProjectChecks(props.conversationId) }
    catch (cause) { checkResult.value = { passed: false, output: `自动检查未完成：${cause.message}` } }
  })
}

async function applyWorkspace() {
  await action(async () => {
    const result = await window.agentDesktop.applyDevSession(props.conversationId)
    if (result.canceled) return
    review.value = null
    session.value = await window.agentDesktop.getDevSession(props.conversationId)
    emit('changed')
    notice.value = `已合入 ${result.files.length} 个文件；检查点可在主页面恢复。`
  })
}

async function discardWorkspace() {
  await action(async () => {
    const result = await window.agentDesktop.discardDevSession(props.conversationId)
    if (result.canceled) return
    session.value = null
    review.value = null
    emit('changed')
  }, '隔离副本已放弃，原项目未改动。')
}

async function inspectGit() {
  await action(async () => {
    gitState.value = await window.agentDesktop.inspectGit(props.conversationId)
    gitDiff.value = (await window.agentDesktop.readGitDiff(props.conversationId)).diff
  })
}

async function openPreview() {
  await action(async () => {
    const result = await window.agentDesktop.previewRunningProject(props.conversationId)
    previewUrl.value = result.url
    previewImage.value = ''
  }, '已打开项目预览窗口。')
}

async function capturePreview() {
  await action(async () => {
    const result = await window.agentDesktop.captureProjectPreview(props.conversationId)
    previewImage.value = result.data_url
  }, '已截取当前项目页面。')
}

function editSkill(item) {
  skillDraft.value = { id: item.id, name: item.name, description: item.description,
    instructions: item.instructions }
}

async function saveSkill() {
  await action(async () => {
    const draft = skillDraft.value
    await api(draft.id ? `/chat/skills/${draft.id}` : '/chat/skills', {
      method: draft.id ? 'PATCH' : 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: draft.name, description: draft.description,
        instructions: draft.instructions }),
    })
    skillDraft.value = { id: '', name: '', description: '', instructions: '' }
    await load()
  }, '技能已保存。')
}

async function deleteSkill(item) {
  if (!window.confirm(`删除技能“${item.name}”？`)) return
  await action(async () => {
    await api(`/chat/skills/${item.id}`, { method: 'DELETE' })
    selectedSkillIds.value = selectedSkillIds.value.filter(id => id !== item.id)
    await load()
  }, '技能已删除。')
}

async function saveSelectedSkills() {
  await action(async () => {
    await api(`/chat/history/${props.conversationId}/skills`, {
      method: 'PUT', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ skill_ids: selectedSkillIds.value }),
    })
  }, '当前聊天的技能选择已保存，下轮生效。')
}

onMounted(() => { load().catch(cause => { error.value = cause.message }) })
</script>

<template>
  <Teleport to="body">
    <div class="persona-backdrop">
      <section class="development-panel" role="dialog" aria-modal="true" aria-label="开发任务">
        <header><h2>开发任务</h2><button type="button" @click="emit('close')">关闭</button></header>
        <p v-if="error" role="alert">{{ error }}</p>
        <p v-if="notice" role="status">{{ notice }}</p>

        <section>
          <h3>任务计划</h3>
          <form v-if="!activeTask" @submit.prevent="createTask" class="development-form">
            <input v-model="goal" maxlength="500" aria-label="开发任务目标"
              placeholder="例如：修复聊天页并运行检查" />
            <button :disabled="working || busy || !goal.trim()">开始任务</button>
          </form>
          <p v-else>当前目标：{{ activeTask.goal }}</p>
          <div v-if="activeTask" class="development-actions">
            <button type="button" :disabled="working || busy" @click="emit('continue', activeTask)">继续执行</button>
            <button type="button" :disabled="working || busy" @click="finishTask">标记完成</button>
          </div>
          <select v-if="tasks.length" v-model="selectedTaskId" aria-label="选择开发任务"
            @change="loadEvents">
            <option v-for="item in tasks" :key="item.id" :value="item.id">
              {{ item.status === 'active' ? '进行中' : '已完成' }} · {{ item.goal.slice(0, 45) }}
            </option>
          </select>
          <ol v-if="selectedTask" class="development-steps">
            <li v-for="(step, index) in selectedTask.steps" :key="index">
              <span>{{ step.status === 'done' ? '✓' : step.status === 'in_progress' ? '●' : step.status === 'blocked' ? '!' : '○' }}</span>
              {{ step.title }}
            </li>
          </ol>
        </section>

        <section v-if="desktop && project">
          <h3>隔离工作区</h3>
          <p>原项目：{{ project.path }}</p>
          <p>工作副本：{{ session?.folder || '尚未创建' }}</p>
          <div class="development-actions">
            <button v-if="!session" type="button" :disabled="working || busy" @click="createWorkspace">创建隔离工作区</button>
            <template v-else>
              <button type="button" :disabled="working || busy" @click="reviewWorkspace">预览改动并检查</button>
              <button type="button" :disabled="working || busy" @click="discardWorkspace">放弃副本</button>
            </template>
          </div>
          <div v-if="review" class="development-review">
            <h4>待合入的文件：{{ review.files.length }}</h4>
            <details v-for="file in review.files" :key="file.path">
              <summary>{{ file.path }} · {{ file.after === null ? '删除' : file.before === null ? '新建' : '修改' }}</summary>
              <div class="project-preview-columns">
                <section><strong>原项目</strong><pre>{{ file.before ?? '（无文件）' }}</pre></section>
                <section><strong>工作副本</strong><pre>{{ file.after ?? '（已删除）' }}</pre></section>
              </div>
            </details>
            <p v-if="checkResult" :role="checkResult.passed ? 'status' : 'alert'">
              {{ checkResult.passed ? '自动检查通过' : '自动检查未通过或未完成' }}
            </p>
            <pre v-if="checkResult">{{ checkResult.output }}</pre>
            <button v-if="review.files.length" type="button" :disabled="working || busy"
              @click="applyWorkspace">确认合入原项目</button>
          </div>
        </section>

        <section v-if="desktop && project">
          <h3>Git 本地查看</h3>
          <button type="button" :disabled="working || busy" @click="inspectGit">查看分支与差异</button>
          <p v-if="gitState">分支：{{ gitState.branch }}</p>
          <pre v-if="gitState">{{ gitState.status || '工作区无改动' }}{{ '\n' }}{{ gitState.diff_stat }}</pre>
          <details v-if="gitDiff"><summary>查看 Git 差异</summary><pre>{{ gitDiff }}</pre></details>
        </section>

        <section v-if="desktop && project">
          <h3>运行页面预览</h3>
          <p>项目启动并输出本机网页地址后，可在独立窗口检查实际页面。</p>
          <div class="development-actions">
            <button type="button" :disabled="working || busy" @click="openPreview">打开预览</button>
            <button type="button" :disabled="working || busy || !previewUrl" @click="capturePreview">截取页面</button>
          </div>
          <p v-if="previewUrl">{{ previewUrl }}</p>
          <img v-if="previewImage" :src="previewImage" alt="当前项目页面截图" class="development-preview-image" />
        </section>

        <section>
          <h3>可复用技能</h3>
          <p>技能是你保存的 Markdown 工作步骤；每段聊天最多启用五个。</p>
          <label v-for="item in skills" :key="item.id" class="development-skill-row">
            <input v-model="selectedSkillIds" type="checkbox" :value="item.id" :disabled="working || busy" />
            <span>{{ item.name }} · {{ item.description }}</span>
            <button type="button" @click="editSkill(item)">编辑</button>
            <button type="button" @click="deleteSkill(item)">删除</button>
          </label>
          <button type="button" :disabled="working || busy || selectedSkillIds.length > 5"
            @click="saveSelectedSkills">保存本聊天技能</button>
          <form class="development-form" @submit.prevent="saveSkill">
            <input v-model="skillDraft.name" maxlength="60" aria-label="技能名称" placeholder="技能名称" />
            <input v-model="skillDraft.description" maxlength="300" aria-label="技能用途" placeholder="何时使用" />
            <textarea v-model="skillDraft.instructions" maxlength="4000" aria-label="技能步骤"
              placeholder="写出要执行的步骤和验收条件（可用 Markdown）"></textarea>
            <button :disabled="working || busy || !skillDraft.name.trim() || !skillDraft.instructions.trim()">
              {{ skillDraft.id ? '更新技能' : '新增技能' }}
            </button>
          </form>
        </section>

        <section v-if="selectedTask">
          <h3>执行时间线</h3>
          <button type="button" :disabled="working" @click="loadEvents">刷新记录</button>
          <ol class="development-events">
            <li v-for="event in events" :key="event.id">
              <time>{{ event.created_at.replace('T', ' ').slice(0, 19) }}</time>
              {{ event.summary }}
              <span v-if="event.detail?.ok === false"> · 失败</span>
            </li>
          </ol>
        </section>
      </section>
    </div>
  </Teleport>
</template>
