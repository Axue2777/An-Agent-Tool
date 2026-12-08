<script setup>
import { ref, onMounted } from 'vue'

const open = ref(false)
const colors = ref({})
const colorOpacities = ref({})
const photoOpacity = ref(0.35)
const image = ref('')
const error = ref('')
const desktop = window.agentDesktop
const groups = [
  { title: '背景区域', description: '各区域可分别设置颜色与透明度，纯色模式下也能预览。', sections: [
    { key: 'canvas', label: '整页底色', default: '#f6f8ff' },
    { key: 'sidebar', label: '侧栏', default: '#f0edff' },
    { key: 'content', label: '聊天区域', default: '#f9faff' },
    { key: 'header', label: '顶部栏', default: '#fffdfb' },
    { key: 'card', label: '信息卡片', default: '#fffdfb' },
    { key: 'composer', label: '输入框和按钮', default: '#fffdfb' },
  ] },
  { title: '文字与线条', description: '调整文字、强调色和边框，让内容保持清晰。', sections: [
    { key: 'text', label: '正文文字', default: '#354063' },
    { key: 'muted', label: '次要文字', default: '#69718a' },
    { key: 'accent', label: '强调文字和焦点', default: '#7157bd' },
    { key: 'border', label: '边框', default: '#c8c6e8' },
  ] },
]

const sections = groups.flatMap(group => group.sections)

function colorWithOpacity(hex, alpha) {
  const value = Number.parseInt(hex.slice(1), 16)
  return `rgb(${(value >> 16) & 255} ${(value >> 8) & 255} ${value & 255} / ${alpha})`
}

// 照片和纯色分别控制；每个自定义色独立保存透明度，不发送给聊天模型。
function applyTheme() {
  const root = document.documentElement
  for (const { key } of sections) {
    if (colors.value[key]) root.style.setProperty(`--theme-${key}`,
      colorWithOpacity(colors.value[key], colorOpacities.value[key] ?? 1))
    else root.style.removeProperty(`--theme-${key}`)
  }
  if (image.value) root.style.setProperty('--theme-photo', `url("${image.value}")`)
  else root.style.removeProperty('--theme-photo')
  root.style.setProperty('--theme-photo-opacity', String(photoOpacity.value))
  root.classList.toggle('has-theme-photo', Boolean(image.value))
}

async function loadTheme() {
  try {
    const saved = desktop ? await desktop.getTheme()
      : JSON.parse(localStorage.getItem('agent-theme') || '{}')
    colors.value = { ...(saved.colors || {}),
      ...(!saved.colors?.content && saved.color ? { content: saved.color } : {}) }
    colorOpacities.value = { ...(saved.opacities || {}) }
    photoOpacity.value = saved.opacity ?? 0.35
    image.value = saved.image || ''
    applyTheme()
  } catch (cause) { error.value = `读取主题失败：${cause.message}` }
}

async function saveTheme() {
  try {
    // Vue ref 中的颜色表是 Proxy；先展开为普通对象，再交给 Electron IPC。
    if (desktop) await desktop.saveTheme({ ...colors.value }, Number(photoOpacity.value),
      { ...colorOpacities.value })
    else localStorage.setItem('agent-theme', JSON.stringify({
      colors: colors.value, opacities: colorOpacities.value,
      opacity: Number(photoOpacity.value), image: image.value,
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
</script>

<template>
  <button type="button" class="assistant-edit" @click="open = true" title="调整整个界面的颜色与照片">主题</button>
  <Teleport to="body">
    <div v-if="open" class="persona-backdrop">
      <section class="persona-panel theme-panel" role="dialog" aria-modal="true" aria-label="主题设置">
        <header class="theme-panel-header">
          <div><h2>主题设置</h2><p>先选背景，再调整区域和文字。修改会立即预览，保存后重开仍保留。</p></div>
          <button type="button" aria-label="关闭主题设置" @click="open = false; loadTheme()">×</button>
        </header>
        <div class="theme-panel-content">
          <section class="theme-section">
            <h3>背景照片</h3>
            <p>照片会铺满整个窗口；没有照片时，区域颜色和透明度仍然生效。</p>
            <div class="theme-row">
              <button v-if="desktop" type="button" @click="chooseImage">选择照片</button>
              <input v-else type="file" accept="image/png,image/jpeg,image/webp" aria-label="选择背景照片" @change="chooseImage" />
              <button v-if="image" type="button" @click="clearImage">移除照片</button>
              <span>{{ image ? '已选择照片' : '未选择照片' }}</span>
            </div>
            <label class="theme-slider-row">照片不透明度 {{ Math.round(photoOpacity * 100) }}%
              <input v-model.number="photoOpacity" aria-label="照片不透明度" type="range"
                min="0" max="1" step="0.05" :disabled="!image" @input="applyTheme" />
            </label>
          </section>
          <section v-for="group in groups" :key="group.title" class="theme-section">
            <h3>{{ group.title }}</h3>
            <p>{{ group.description }}</p>
            <div class="theme-color-grid">
              <div v-for="section in group.sections" :key="section.key" class="theme-color-row">
                <label class="theme-color-toggle">
                  <input type="checkbox" :checked="!!colors[section.key]"
                    @change="colors[section.key] = $event.target.checked ? section.default : ''; applyTheme()" />
                  <span>{{ section.label }}</span>
                </label>
                <template v-if="colors[section.key]">
                  <input v-model="colors[section.key]" type="color"
                    :aria-label="section.label + '颜色'" @input="applyTheme" />
                  <label class="theme-color-opacity">
                    <span>透明度 {{ Math.round((colorOpacities[section.key] ?? 1) * 100) }}%</span>
                    <input :value="colorOpacities[section.key] ?? 1" type="range" min="0" max="1" step="0.05"
                      :aria-label="section.label + '透明度'"
                      @input="colorOpacities[section.key] = Number($event.target.value); applyTheme()" />
                  </label>
                </template>
              </div>
            </div>
          </section>
        </div>
        <p v-if="error" class="error" role="alert">{{ error }}</p>
        <div class="theme-panel-actions"><button type="button" @click="open = false; loadTheme()">取消</button>
          <button type="button" @click="saveTheme">保存主题</button></div>
      </section>
    </div>
  </Teleport>
</template>
