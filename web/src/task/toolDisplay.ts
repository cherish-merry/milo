// 执行步骤一行上的显示：动词 + 对象（读取 c-done.png、编辑 v3.css、跑测试），不出现 Shell、Read、Edit、MCP 这类工具名，
// 也不出现命令原文；命令按调用时的 description 显示在做什么，没有 description 时按命令第一个词翻成人话。
// 文件路径去掉任务工作目录前缀；Codex 的条目类型（command_execution、file_change、mcp_tool_call）映射到同一套。

// 按信息量挑一个输入字段做摘要
const KEYS = ['command', 'file_path', 'notebook_path', 'path', 'pattern', 'query', 'url', 'skill', 'description', 'prompt']

// 向用户提问的几种工具（Milo 的 AskUser、Claude 的 AskUserQuestion、Codex 的 request_user_input）统一显示为「提问」。
const QUESTION_TOOLS = ['AskUser', 'AskUserQuestion', 'request_user_input', 'mcp__milo__AskUser']
export const isQuestionTool = (tool: string) => QUESTION_TOOLS.includes(tool)

export type ToolLine = { verb: string; object: string; mono: boolean }

type Verbs = Record<string, [string, string]>
const VERBS: Verbs = {
  Read: ['读取', 'Read'], Write: ['写入', 'Write'], Edit: ['编辑', 'Edit'], MultiEdit: ['编辑', 'Edit'], NotebookEdit: ['编辑', 'Edit'],
  Grep: ['搜索', 'Search'], Glob: ['查找文件', 'Find files'], WebSearch: ['搜索网页', 'Search the web'], web_search: ['搜索网页', 'Search the web'],
  WebFetch: ['打开网页', 'Open page'], Skill: ['使用技能', 'Use skill'], Task: ['交给助手', 'Delegate'], Agent: ['交给助手', 'Delegate'],
}

// 命令第一个词的人话；匹配不到时显示“运行命令”加命令名。
const COMMAND_VERBS: Array<[RegExp, string, string]> = [
  [/\b(go|npm|pnpm|yarn|pytest|jest|vitest|cargo|mvn|gradle)\s+(test|t)\b/, '跑测试', 'Run tests'],
  [/\b(npm|pnpm|yarn)\s+(install|i|ci)\b|\bpip3?\s+install\b|\bgo\s+mod\s+(tidy|download)\b|\bcargo\s+fetch\b/, '安装依赖', 'Install dependencies'],
  [/\b(go|npm|pnpm|yarn|cargo|make|tsc|vite)\s+(build|run\s+build)\b|\bgo\s+vet\b/, '构建', 'Build'],
  [/\bgit\s+(commit|add|push|pull|checkout|switch|merge|rebase|stash|status|diff|log)\b/, 'Git 操作', 'Git'],
  [/^(ls|find|tree|wc|du)\b/, '查看文件', 'List files'],
  [/^(cat|head|tail|less)\b|^sed\s+-n\b/, '查看内容', 'Show contents'],
  [/^(grep|rg|ag)\b/, '搜索', 'Search'],
  [/^(curl|wget|http)\b/, '请求接口', 'Request'],
  [/^(python3?|node|ruby|php|bash|sh|zsh)\s+\S+\.(py|js|mjs|ts|rb|php|sh)\b/, '运行脚本', 'Run script'],
  [/^(mkdir|cp|mv|rm|touch|chmod)\b/, '整理文件', 'Manage files'],
  [/^(docker|kubectl|helm)\b/, '操作容器', 'Containers'],
  [/^(open|xdg-open)\b/, '打开', 'Open'],
]

// MCP 服务名翻成人话；没列的显示服务名本身。
const SERVERS: Record<string, [string, string]> = { lark: ['飞书', 'Feishu'], feishu: ['飞书', 'Feishu'], milo: ['Milo', 'Milo'], github: ['GitHub', 'GitHub'], jira: ['Jira', 'Jira'], cua_repl: ['操作电脑', 'Computer use'], computer_use: ['操作电脑', 'Computer use'] }

function parseInput(input: string | undefined): Record<string, unknown> | undefined {
  try {
    const parsed: unknown = JSON.parse(input || '')
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed as Record<string, unknown> : undefined
  } catch { return undefined }
}

function pickField(record: Record<string, unknown> | undefined, keys: string[]) {
  if (!record) return ''
  const key = keys.find(k => typeof record[k] === 'string' && (record[k] as string).trim())
  return key ? String(record[key]) : ''
}

export function toolName(tool: string, zh = false) {
  if (isQuestionTool(tool)) return zh ? '提问' : 'Ask'
  const verb = VERBS[tool]
  if (verb) return zh ? verb[0] : verb[1]
  if (tool === 'Bash' || tool === 'command_execution') return zh ? '运行命令' : 'Run command'
  if (tool === 'file_change') return zh ? '编辑' : 'Edit'
  const mcp = tool.match(/^mcp__(.+?)__(.+)$/)
  return mcp ? mcp[2] : tool || (zh ? '操作' : 'Tool')
}

// input 是后端记录的脱敏输入（JSON，可能被截断）；summary 是「工具名 + 摘要」的旧格式兜底。
export function toolArgument(tool: string, input: string | undefined, summary: string | undefined, cwd?: string) {
  let value = pickField(parseInput(input), KEYS)
  if (!value) {
    const record = parseInput(input)
    value = record ? String(Object.values(record).find(v => typeof v === 'string' && (v as string).trim()) || '') : ''
  }
  if (!value && summary && summary !== tool) value = summary.startsWith(`${tool} `) ? summary.slice(tool.length + 1) : summary
  return oneLine(stripCwd(value.trim(), cwd), 120)
}

const basename = (path: string) => path.replace(/[\\/]+$/, '').split(/[\\/]/).pop() || path

// Codex 的命令带 shell 包装：/bin/zsh -lc "…"。剥掉后再看命令本身。
function unwrapShell(command: string) {
  const inner = command.trim().match(/^(?:\/bin\/|\/usr\/bin\/)?(?:zsh|bash|sh)\s+-l?c\s+(?:"([\s\S]*)"|'([\s\S]*)'|([\s\S]*))$/)
  return (inner ? inner[1] ?? inner[2] ?? inner[3] : command).trim()
}

// 命令里像文件的参数（带点或斜杠、不是选项）：显示成对象。
function commandObject(command: string) {
  const first = command.split(/\n|&&|\|\||;|\|/)[0] || ''
  const tokens = first.trim().split(/\s+/).filter(token => token && !/^[A-Z_][A-Z0-9_]*=/.test(token))
  const candidate = tokens.slice(1).find(token => !token.startsWith('-') && /[./]/.test(token) && !/^['"]/.test(token))
  return candidate ? basename(candidate.replace(/['"]/g, '')) : ''
}

// Codex file_change 的内容：[{path, kind: {type}, diff}]，在调用和结果里都可能出现。
type FileChange = { path?: string; kind?: { type?: string }; diff?: string }
function fileChanges(text: string | undefined): FileChange[] {
  try {
    const parsed: unknown = JSON.parse(text || '')
    return Array.isArray(parsed) ? parsed.filter(item => item && typeof item === 'object') as FileChange[] : []
  } catch { return [] }
}

// 一行里显示的动词和对象。文件类对象只留文件名（完整路径放在悬停提示里），命令只显示“做什么”。
export function toolLine(tool: string, input: string | undefined, summary: string | undefined, cwd: string | undefined, zh: boolean, detail?: string): ToolLine {
  const record = parseInput(input)
  // 提问带上问题摘要（「平台 等 2 个问题」），列表里和精简态那一行都不用点开就知道在等什么。
  if (isQuestionTool(tool)) return { verb: zh ? '提问' : 'Ask', object: toolArgument(tool, input, summary, cwd), mono: false }
  if (tool === 'Bash' || tool === 'command_execution') {
    const description = pickField(record, ['description']).trim()
    if (description) return { verb: oneLine(description, 60), object: '', mono: false }
    const raw = pickField(record, ['command']) || (summary && summary !== tool ? summary.replace(/^(Bash|Shell)\s+/, '') : '')
    const command = unwrapShell(raw)
    const hit = COMMAND_VERBS.find(([pattern]) => pattern.test(command))
    if (hit) return { verb: zh ? hit[1] : hit[2], object: /查看|Show|List|Search|Open|Request/.test(hit[1] + hit[2]) ? commandObject(command) : '', mono: true }
    // 跳过 shell 关键字和 cd/set 这类前缀，取真正的命令名。
    const skip = new Set(['if', 'then', 'else', 'fi', 'for', 'while', 'do', 'done', 'test', '[', '[[', '!', 'set', 'export', 'cd', 'true', 'false', 'time', 'sudo', 'env', 'command', 'exec'])
    const word = command.replace(/\[\[?[^\]]*\]\]?/g, ' ').split(/[\s;&|()]+/).find(part => part && !/^[A-Z_][A-Z0-9_]*=/.test(part) && !part.startsWith('-') && !skip.has(part)) || ''
    return { verb: zh ? '运行命令' : 'Run command', object: oneLine(word.replace(/^.*\//, '').replace(/['"]/g, ''), 40), mono: true }
  }
  if (tool === 'file_change') {
    const changes = fileChanges(input).length ? fileChanges(input) : fileChanges(detail)
    const first = changes[0]
    const kind = first?.kind?.type
    const verb = kind === 'add' ? (zh ? '写入' : 'Write') : kind === 'delete' ? (zh ? '删除' : 'Delete') : (zh ? '编辑' : 'Edit')
    const names = changes.map(change => change.path ? basename(stripCwd(change.path, cwd)) : '').filter(Boolean)
    return { verb, object: names.length > 1 ? `${names[0]} ${zh ? `等 ${names.length} 个文件` : `and ${names.length - 1} more`}` : names[0] || '', mono: true }
  }
  if (tool === 'mcp_tool_call') {
    const [server = '', name = ''] = (summary || '').split('/')
    const known = SERVERS[server]
    return { verb: known ? (zh ? known[0] : known[1]) : server || (zh ? '连接器' : 'Connector'), object: name.replace(/[_-]+/g, ' '), mono: false }
  }
  const verb = VERBS[tool]
  if (verb) {
    const path = pickField(record, ['file_path', 'notebook_path', 'path'])
    if (path) return { verb: zh ? verb[0] : verb[1], object: basename(stripCwd(path, cwd)), mono: true }
    const text = pickField(record, ['pattern', 'query', 'url', 'skill', 'description', 'prompt']) || toolArgument(tool, input, summary, cwd)
    const object = tool === 'WebFetch' ? text.replace(/^https?:\/\//, '').split('/')[0] : text
    return { verb: zh ? verb[0] : verb[1], object: oneLine(object, 60), mono: tool === 'Grep' || tool === 'Glob' || tool === 'WebFetch' }
  }
  const mcp = tool.match(/^mcp__(.+?)__(.+)$/)
  if (mcp) {
    const known = SERVERS[mcp[1]]
    return { verb: known ? (zh ? known[0] : known[1]) : mcp[1], object: mcp[2].replace(/[_-]+/g, ' '), mono: false }
  }
  return { verb: toolName(tool, zh), object: toolArgument(tool, input, summary, cwd), mono: false }
}

// 点开一步看到的内容按工具分：命令给命令行、读取给文件路径、其余给参数键值；图片按扩展名识别。
export function commandOf(tool: string, input: string | undefined, summary: string | undefined) {
  if (tool !== 'Bash' && tool !== 'command_execution') return ''
  const raw = pickField(parseInput(input), ['command']) || (summary && summary !== tool ? summary.replace(/^(Bash|Shell)\s+/, '') : '')
  return unwrapShell(raw)
}

export function filePathOf(input: string | undefined) {
  return pickField(parseInput(input), ['file_path', 'notebook_path', 'path'])
}

export const isImagePath = (path: string) => /\.(png|jpe?g|gif|webp)$/i.test(path.trim())

// 参数里的字符串字段（长文本截到 2000 字），跳过已经在别处显示的 command / 文件路径 / 改动正文。
export function inputFields(input: string | undefined): Array<[string, string]> {
  const record = parseInput(input)
  if (!record) return []
  const skip = new Set(['command', 'description', 'file_path', 'notebook_path', 'path', 'old_string', 'new_string', 'content'])
  return Object.entries(record).filter(([key, value]) => !skip.has(key) && (typeof value === 'string' ? value.trim() : typeof value === 'number' || typeof value === 'boolean'))
    .map(([key, value]) => [key, typeof value === 'string' ? (value.length > 2000 ? `${value.slice(0, 2000)}…` : value) : String(value)])
}

export type DiffLine = { type: 'add' | 'del' | 'ctx'; text: string }

// 改动的红减绿加：Codex file_change 自带 diff；Claude 的 Edit 有 old_string / new_string；Write 全绿。
export function editPreview(tool: string, input: string | undefined, detail: string | undefined): DiffLine[] | undefined {
  if (tool === 'file_change') {
    const changes = fileChanges(input).length ? fileChanges(input) : fileChanges(detail)
    const lines = changes.flatMap(change => (change.diff || '').split('\n'))
    if (!lines.some(line => /^[+-]/.test(line))) return undefined
    return lines.filter(line => !/^(\+\+\+|---|@@|\\ No newline)/.test(line)).map(line => ({ type: line.startsWith('+') ? 'add' : line.startsWith('-') ? 'del' : 'ctx', text: line.replace(/^[+\- ]/, '') }))
  }
  const record = parseInput(input)
  if (!record) return undefined
  if ((tool === 'Edit' || tool === 'MultiEdit') && typeof record.old_string === 'string' && typeof record.new_string === 'string') {
    return [...record.old_string.split('\n').map(text => ({ type: 'del' as const, text })), ...record.new_string.split('\n').map(text => ({ type: 'add' as const, text }))]
  }
  if (tool === 'Write' && typeof record.content === 'string') return record.content.split('\n').slice(0, 80).map(text => ({ type: 'add' as const, text }))
  return undefined
}

// 工作目录下的路径写成相对路径（命令里出现的也一并替换）；Windows 路径按 \ 或 / 分隔
function stripCwd(text: string, cwd?: string) {
  const dir = (cwd || '').replace(/[\\/]+$/, '')
  if (!dir || dir === '/' || /^[A-Za-z]:$/.test(dir)) return text
  return text === dir ? '.' : text.split(`${dir}/`).join('').split(`${dir}\\`).join('')
}

function oneLine(text: string, max: number) {
  const line = text.replace(/\s*\n\s*/g, ' ⏎ ')
  return line.length > max ? `${line.slice(0, max)}…` : line
}
