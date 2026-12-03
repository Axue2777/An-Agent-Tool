<script setup>
import { ref, onMounted, onUnmounted } from 'vue'

const open = ref(false)
const color = ref('')
const opacity = ref(0.35)
const image = ref('')
const error = ref('')
const desktop = window.agentDesktop

// 图片只用于页面背景，不发送给聊天模型；安装版由主进程保存在用户数据目录。
function applyTheme() {
  const root = document.documentElement.style
  if (color.value) root.setProperty('--theme-chat-background', color.value)
  else root.removeProperty('--theme-chat-background')
  if (image.value) root.setProperty('--theme-photo', `url("${image.value}")`)
  else root.removeProperty('--theme-photo')
  root.setProperty('--theme-photo-opacity', String(opacity.value))
}

async function loadTheme() {
  try {
    const saved = desktop ? await desktop.getTheme()
      : JSON.parse(localStorage.getItem('agent-theme') || '{}')
    color.value = saved.color || ''
    opacity.value = saved.opacity ?? 0.35
    image.value = saved.image || ''
    applyTheme()
  } catch (cause) { error.value = `读取主题失败：${cause.message}` }
}

async function saveTheme() {
  try {
    if (desktop) await desktop.saveTheme(color.value, Number(opacity.value))
    else localStorage.setItem('agent-theme', JSON.stringify({
      color: color.value, opacity: Number(opacity.value), image: image.value,
    }))
    applyTheme()
    open.value = false
    error.value = ''
  } catch (cause) { error.value = `保存主题失败：${cause.message}` }
}

async function chooseImage(event) {
  try {
    if (desktop) {
      const result = await desktop.chooseThemeImage()
      if (!result.canceled) image.value = result.image
    } else {
      const file = event.target.files?.[0]
      if (!file) return
      if (!['image/png', 'image/jpeg', 'image/webp'].includes(file.type) || file.size > 3_000_000) {
        throw new Error('网页模式请选择不超过 3 MB 的 PNG、JPG 或 WebP 图片')
      }
      image.value = await new Promise((resolve, reject) => {
        const reader = new FileReader()
        reader.onload = () => resolve(reader.result)
        reader.onerror = reject
        reader.readAsDataURL(file)
      })
    }
    applyTheme()
  } catch (cause) { error.value = cause.message }
  if (event?.target) event.target.value = ''
}

async function clearImage() {
  try {
    if (desktop) await desktop.clearThemeImage()
    image.value = ''
    applyTheme()
  } catch (cause) { error.value = cause.message }
}

onMounted(loadTheme)
onUnmounted(() => {
  const root = document.documentElement.style
  for (const name of ['--theme-chat-background', '--theme-photo', '--theme-photo-opacity']) {
    root.removeProperty(name)
  }
})
</script>

<template>
  <button type="button" class="assistant-edit" @click="open = true" title="调整聊天背景">主题</button>
  <Teleport to="body">
    <div v-if="open" class="persona-backdrop">
      <section class="persona-panel theme-panel" role="dialog" aria-modal="true" aria-label="主题设置">
        <h2>主题设置</h2>
        <label class="theme-row">
          <span>自定义背景颜色</span>
          <input type="checkbox" :checked="!!color" @change="color = $event.target.checked ? '#f6f8ff' : ''; applyTheme()" />
          <input v-if="color" v-model="color" type="color" aria-label="背景颜色" @input="applyTheme" />
        </label>
        <div class="theme-row">
          <span>背景照片</span>
          <button v-if="desktop" type="button" @click="chooseImage">选择照片</button>
          <input v-else type="file" accept="image/png,image/jpeg,image/webp" aria-label="选择背景照片" @change="chooseImage" />
          <button v-if="image" type="button" @click="clearImage">移除照片</button>
        </div>
        <label class="theme-row">
          <span>照片不透明度 {{ Math.round(opacity * 100) }}%</span>
          <input v-model.number="opacity" type="range" min="0" max="1" step="0.05" @input="applyTheme" />
        </label>
        <p v-if="error" class="error" role="alert">{{ error }}</p>
        <div><button type="button" @click="open = false; loadTheme()">关闭</button>
          <button type="button" @click="saveTheme">保存主题</button></div>
      </section>
    </div>
  </Teleport>
</template>
