<script setup>
import { onMounted, ref } from 'vue'

const props = defineProps({
  conversationId: { type: String, required: true },
  busy: { type: Boolean, default: false },
  isolatedEnabled: { type: Boolean, default: true },
  sharedEnabled: { type: Boolean, default: false },
})
const emit = defineEmits(['close', 'changed'])
const isolated = ref(props.isolatedEnabled)
const shared = ref(props.sharedEnabled)
const query = ref('')
const oldMessages = ref([])
const sharedItems = ref([])
const newContent = ref('')
const editingId = ref('')
const editingContent = ref('')
const working = ref(false)
const error = ref('')

async function request(url, options) {
  const response = await fetch(url, options)
  const data = await response.json().catch(() => ({}))
  if (!response.ok) throw new Error(data.detail || `请求失败：${response.status}`)
  return data
}

async function load() {
  working.value = true
  error.value = ''
  try {
    const [history, global] = await Promise.all([
      request(`/chat/history/${encodeURIComponent(props.conversationId)}/memories?q=${encodeURIComponent(query.value.trim())}`),
      request('/chat/memories/shared'),
    ])
    oldMessages.value = history.items
    sharedItems.value = global.items
  } catch (cause) { error.value = cause.message }
  finally { working.value = false }
}

// 开关只影响今后发送的问题；通开记忆不会自动从别的聊天提取。
async function saveSwitches(nextIsolated, nextShared) {
  if (working.value || props.busy) return
  working.value = true
  error.value = ''
  try {
    const result = await request(`/chat/history/${encodeURIComponent(props.conversationId)}/memory-settings`, {
      method: 'PATCH', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        isolated_memory_enabled: nextIsolated,
        shared_memory_enabled: nextShared,
      }),
    })
    isolated.value = result.isolated_memory_enabled
    shared.value = result.shared_memory_enabled
    emit('changed', result)
  } catch (cause) { error.value = cause.message }
  finally { working.value = false }
}

async function addShared() {
  const content = newContent.value.trim()
  if (!content || working.value) return
  working.value = true
  error.value = ''
  try {
    const item = await request('/chat/memories/shared', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ content }),
    })
    sharedItems.value.unshift(item)
    newContent.value = ''
  } catch (cause) { error.value = cause.message }
  finally { working.value = false }
}

function startEdit(item) {
  editingId.value = item.id
  editingContent.value = item.content
}

async function saveEdit() {
  const content = editingContent.value.trim()
  if (!content || working.value) return
  working.value = true
  error.value = ''
  try {
    await request(`/chat/memories/shared/${encodeURIComponent(editingId.value)}`, {
      method: 'PATCH', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ content }),
    })
    const item = sharedItems.value.find(entry => entry.id === editingId.value)
    if (item) item.content = content
    editingId.value = ''
  } catch (cause) { error.value = cause.message }
  finally { working.value = false }
}

async function removeShared(item) {
  if (!window.confirm('删除这条通开记忆？其他聊天将无法再检索到它。')) return
  working.value = true
  error.value = ''
  try {
    await request(`/chat/memories/shared/${encodeURIComponent(item.id)}`, { method: 'DELETE' })
    sharedItems.value = sharedItems.value.filter(entry => entry.id !== item.id)
  } catch (cause) { error.value = cause.message }
  finally { working.value = false }
}

onMounted(load)
</script>

<template>
  <Teleport to="body">
    <div class="memory-backdrop">
      <section class="memory-panel" role="dialog" aria-modal="true" aria-label="检索记忆">
        <header><h2>检索记忆</h2><button type="button" @click="emit('close')">关闭</button></header>
        <p>最近消息照常参与对话；较早的内容只在相关时检索。命中后会先展示给你，确认后才发给当前聊天模型。</p>

        <section class="memory-section">
          <label class="memory-switch">
            <input type="checkbox" :checked="isolated" :disabled="working || busy"
              @change="saveSwitches($event.target.checked, shared)" />
            隔离式检索记忆
          </label>
          <small>只检索当前聊天的旧消息，不读取其他聊天。关闭后不删除历史记录。</small>
          <form class="memory-search" @submit.prevent="load">
            <input v-model="query" maxlength="300" aria-label="搜索当前聊天记忆"
              placeholder="搜索当前聊天的旧内容" />
            <button type="submit" :disabled="working">查找</button>
          </form>
          <p v-if="!oldMessages.length">当前没有匹配的聊天内容。</p>
          <ul v-else class="memory-list">
            <li v-for="item in oldMessages" :key="item.id">
              <strong>{{ item.role === 'user' ? '你' : '助手' }} · 消息 {{ item.id }}</strong>
              <p>{{ item.content }}</p>
            </li>
          </ul>
        </section>

        <section class="memory-section">
          <label class="memory-switch">
            <input type="checkbox" :checked="shared" :disabled="working || busy"
              @change="saveSwitches(isolated, $event.target.checked)" />
            通开式检索记忆
          </label>
          <small>只使用你在这里明确保存的内容；开启的聊天可以检索，其他聊天不会被自动搬进来。</small>
          <form @submit.prevent="addShared">
            <textarea v-model="newContent" maxlength="1000" aria-label="新增通开记忆"
              placeholder="例如：我希望代码每一步都有功能解释。"></textarea>
            <button type="submit" :disabled="working || !newContent.trim()">保存通开记忆</button>
          </form>
          <p v-if="!sharedItems.length">尚未添加通开记忆。</p>
          <ul v-else class="memory-list">
            <li v-for="item in sharedItems" :key="item.id">
              <template v-if="editingId === item.id">
                <textarea v-model="editingContent" maxlength="1000" aria-label="修改通开记忆"></textarea>
                <div><button type="button" :disabled="working || !editingContent.trim()" @click="saveEdit">保存</button>
                  <button type="button" @click="editingId = ''">取消</button></div>
              </template>
              <template v-else>
                <p>{{ item.content }}</p>
                <div><button type="button" :disabled="working" @click="startEdit(item)">编辑</button>
                  <button type="button" :disabled="working" @click="removeShared(item)">删除</button></div>
              </template>
            </li>
          </ul>
        </section>
        <p v-if="error" role="alert" class="memory-error">{{ error }}</p>
      </section>
    </div>
  </Teleport>
</template>

<style scoped>
.memory-backdrop { position: fixed; inset: 0; z-index: 140; display: grid; place-items: center; padding: 16px; background: rgb(39 35 72 / 44%); }
.memory-panel { box-sizing: border-box; width: min(680px, 100%); max-height: calc(100dvh - 32px); overflow: auto; padding: 20px; border: 1px solid #c9b9e9; border-radius: 20px; background: #fffdfb; color: #354063; }
.memory-panel header { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.memory-panel h2 { margin: 0; }
.memory-panel p, .memory-panel small { overflow-wrap: anywhere; }
.memory-section { border-top: 1px solid #ded8ee; margin-top: 16px; padding-top: 14px; }
.memory-switch { display: flex; align-items: center; gap: 8px; font-weight: 700; }
.memory-section small { display: block; margin: 6px 0 10px; color: #626b82; }
.memory-search { display: flex; gap: 8px; }
.memory-search input { flex: 1; min-width: 0; }
.memory-panel input, .memory-panel textarea { box-sizing: border-box; padding: 8px; border: 1px solid #d4c9ef; border-radius: 9px; background: #fff; }
.memory-panel textarea { width: 100%; min-height: 70px; resize: vertical; }
.memory-panel button { border: 1px solid #c9b9e9; border-radius: 9px; padding: 7px 11px; background: #f2edff; color: #574599; }
.memory-section form > button { margin-top: 6px; }
.memory-list { padding: 0; list-style: none; }
.memory-list li { padding: 9px 0; border-bottom: 1px solid #eee9f6; }
.memory-list li p { white-space: pre-wrap; margin: 5px 0; }
.memory-list li div { display: flex; gap: 6px; }
.memory-error { color: #b42318; }
</style>

