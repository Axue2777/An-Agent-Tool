// 预览窗口仅能打开本机项目运行器报告的 HTTP 地址。
function previewOrigin(value) {
  let parsed
  try { parsed = new URL(value) } catch { throw new Error('没有可用的项目预览地址') }
  if (parsed.protocol !== 'http:' || parsed.hostname !== '127.0.0.1'
      || !parsed.port || parsed.username || parsed.password) {
    throw new Error('项目预览只允许本机地址')
  }
  return parsed.origin
}

module.exports = { previewOrigin }
