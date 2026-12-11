const { extname } = require('node:path')

// 自动快照和搜索只选择常见源码/配置；用户仍可按明确路径读取其他文件。
const TEXT_EXTENSIONS = new Set([
  '.txt', '.text', '.md', '.mdx', '.rst', '.adoc', '.org', '.log', '.csv', '.tsv',
  '.json', '.jsonl', '.jsonc', '.ndjson', '.toml', '.ini', '.cfg', '.conf', '.config',
  '.properties', '.yaml', '.yml', '.xml', '.xsd', '.xsl', '.svg', '.sql', '.graphql',
  '.gql', '.proto', '.tf', '.tfvars', '.hcl', '.nix', '.lock', '.diff', '.patch',
  '.py', '.pyi', '.ipynb', '.js', '.mjs', '.cjs', '.jsx', '.ts', '.tsx', '.vue',
  '.svelte', '.astro', '.html', '.htm', '.css', '.scss', '.sass', '.less',
  '.go', '.rs', '.c', '.h', '.cc', '.cpp', '.cxx', '.hpp', '.hxx', '.cs', '.fs',
  '.java', '.kt', '.kts', '.scala', '.sc', '.swift', '.m', '.mm', '.rb', '.rake',
  '.php', '.phtml', '.dart', '.lua', '.r', '.jl', '.pl', '.ex', '.exs', '.erl',
  '.hrl', '.hs', '.lhs', '.clj', '.cljs', '.edn', '.elm', '.elm', '.vue',
  '.sh', '.bash', '.zsh', '.fish', '.ps1', '.psm1', '.bat', '.cmd', '.awk',
  '.gradle', '.cmake', '.mk', '.make', '.dockerfile', '.http', '.rest',
])
const TEXT_NAMES = new Set([
  'dockerfile', 'containerfile', 'makefile', 'gnumakefile', 'cmakelists.txt',
  'gemfile', 'rakefile', 'procfile', 'justfile', 'taskfile', 'go.mod', 'go.sum',
  'cargo.lock', 'package-lock.json', 'pnpm-lock.yaml', 'yarn.lock',
  '.gitignore', '.gitattributes', '.editorconfig', '.dockerignore',
  '.prettierrc', '.eslintrc', '.babelrc', '.nvmrc', '.env.example',
  '.env.sample', '.env.template',
])

function isSensitiveName(name) {
  const lower = name.toLowerCase()
  return (lower === '.env' || (lower.startsWith('.env.') &&
    !['.env.example', '.env.sample', '.env.template'].includes(lower))) ||
    ['.npmrc', '.pypirc', '.netrc', 'id_rsa', 'id_ed25519', 'credentials'].includes(lower) ||
    /\.(?:pem|key|p12|pfx|secret)$/i.test(lower)
}

function isTextCandidate(name) {
  const lower = name.toLowerCase()
  return !isSensitiveName(lower) && (TEXT_NAMES.has(lower) || TEXT_EXTENSIONS.has(extname(lower)))
}

function readable(text) {
  const count = [...text].length
  const bad = [...text].filter(ch => ch === '\0' || ch === '\ufffd' ||
    (ch.charCodeAt(0) < 32 && !'\n\r\t\f'.includes(ch))).length
  return count === 0 || bad * 100 < count
}

function decodeTextBytes(bytes, { legacy = true } = {}) {
  const raw = Buffer.isBuffer(bytes) ? bytes : Buffer.from(bytes)
  const decode = (name, data = raw) => {
    try {
      const text = new TextDecoder(name, { fatal: true }).decode(data)
      return readable(text) ? { content: text, encoding: name } : null
    } catch { return null }
  }
  if (raw[0] === 0xff && raw[1] === 0xfe) return decode('utf-16le', raw.subarray(2))
  if (raw[0] === 0xfe && raw[1] === 0xff) return decode('utf-16be', raw.subarray(2))
  const utf8 = decode('utf-8')
  if (utf8 || !legacy || raw.includes(0)) return utf8
  return decode('gb18030')
}

module.exports = { isTextCandidate, decodeTextBytes }
