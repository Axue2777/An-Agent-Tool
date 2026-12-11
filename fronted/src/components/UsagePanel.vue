<script setup>
import { ref, onMounted } from 'vue'

const props = defineProps({ conversationId: { type: String, default: '' } })
const emit = defineEmits(['close'])
const scope = ref('all')
const usage = ref({ today_tokens: 0, daily_token_limit: 0, models: [] })
const limit = ref(0)
const busy = ref(false)
const error = ref('')
const notice = ref('')

async function load() {
  busy.value = true
  error.value = ''
  try {
    const query = scope.value === 'chat' && props.conversationId
      ? `?conversation_id=${encodeURIComponent(props.conversationId)}` : ''
    const response = await fetch(`/chat/usage${query}`, { cache: 'no-store' })
    const data = await response.json()
    if (!response.ok) throw new Error(data.detail || `HTTP ${response.status}`)
    usage.value = data
    limit.value = data.daily_token_limit
  } catch (cause) { error.value = cause.message }
  finally { busy.value = false }
}

async function saveLimit() {
  if (!Number.isInteger(Number(limit.value)) || limit.value < 0) return
  busy.value = true
  error.value = ''
  try {
    const response = await fetch('/chat/usage/limit', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ daily_token_limit: Number(limit.value) }),
    })
    const data = await response.json()
    if (!response.ok) throw new Error(data.detail || `HTTP ${response.status}`)
    notice.value = '每日上限已保存。达到上限后，新聊天请求会暂停。'
    await load()
  } catch (cause) { error.value = cause.message }
  finally { busy.value = false }
}

onMounted(load)
</script>

<template>
  <Teleport to="body">
    <div class="persona-backdrop">
      <section class="persona-panel usage-panel" role="dialog" aria-modal="true" aria-label="API 用量">
        <header><h2>API 用量</h2><button type="button" @click="emit('close')">关闭</button></header>
        <p v-if="error" role="alert">{{ error }}</p>
        <p v-if="notice" role="status">{{ notice }}</p>
        <p>今日聊天模型已记录：<strong>{{ usage.today_tokens }}</strong> tokens</p>
        <p>服务商未返回精确用量时显示估算值；搜索与生图接口不计入此数字，也不换算费用。</p>
        <form class="usage-limit" @submit.prevent="saveLimit">
          <label>每日 token 上限（0 为不限制）
            <input v-model.number="limit" type="number" min="0" max="10000000" step="1" />
          </label>
          <button :disabled="busy">保存上限</button>
        </form>
        <label>统计范围
          <select v-model="scope" @change="load">
            <option value="all">全部聊天</option>
            <option v-if="conversationId" value="chat">当前聊天</option>
          </select>
        </label>
        <div class="usage-rows">
          <p v-if="!usage.models?.length">暂无调用记录</p>
          <p v-for="item in usage.models" :key="`${item.provider}/${item.model}`">
            {{ item.provider }} · {{ item.model }}：输入 {{ item.prompt_tokens }}，输出 {{ item.completion_tokens }}
            <small v-if="item.has_estimates">（包含估算）</small>
          </p>
        </div>
      </section>
    </div>
  </Teleport>
</template>
