// 执行步骤一行上的显示名与参数摘要：Bash 显示为 Shell，
// 搜索类合成 Search，文件路径去掉任务工作目录前缀；Codex 的条目类型映射到同一套名字。

const NAMES: Record<string, string> = {
  Bash: 'Shell', command_execution: 'Shell',
  Read: 'Read', Write: 'Write', Edit: 'Edit', MultiEdit: 'Edit', NotebookEdit: 'Edit', file_change: 'Edit',
  Grep: 'Search', Glob: 'Search', WebSearch: 'Search', web_search: 'Search',
  WebFetch: 'Fetch', Skill: 'Skill', Task: 'Agent', Agent: 'Agent', mcp_tool_call: 'MCP',
}

// 按信息量挑一个输入字段做摘要，对齐 `Shell(ls -la)` / `Read(src/main.go)` 的写法
const KEYS = ['command', 'file_path', 'notebook_path', 'path', 'pattern', 'query', 'url', 'skill', 'description', 'prompt']

// 向用户提问的几种工具（Milo 的 AskUser、Claude 的 AskUserQuestion、Codex 的 request_user_input）统一显示为「提问」。
const QUESTION_TOOLS = ['AskUser', 'AskUserQuestion', 'request_user_input', 'mcp__milo__AskUser']
export const isQuestionTool = (tool: string) => QUESTION_TOOLS.includes(tool)

export function toolName(tool: string, zh = false) {
  if (isQuestionTool(tool)) return zh ? '提问' : 'Ask'
  if (NAMES[tool]) return NAMES[tool]
  // MCP 工具 mcp__server__tool 只留工具名，服务名放进悬停提示
  const mcp = tool.match(/^mcp__.+?__(.+)$/)
  return mcp ? mcp[1] : tool || 'Tool'
}

// input 是后端记录的脱敏输入（JSON，可能被截断）；summary 是「工具名 + 摘要」的旧格式兜底。
export function toolArgument(tool: string, input: string | undefined, summary: string | undefined, cwd?: string) {
  let value = ''
  try {
    const parsed: unknown = JSON.parse(input || '')
    if (parsed && typeof parsed === 'object') {
      const record = parsed as Record<string, unknown>
      const key = KEYS.find(k => typeof record[k] === 'string' && (record[k] as string).trim())
      value = key ? String(record[key]) : String(Object.values(record).find(v => typeof v === 'string' && v.trim()) || '')
    }
  } catch { /* 截断或非 JSON：退回摘要 */ }
  if (!value && summary && summary !== tool) value = summary.startsWith(`${tool} `) ? summary.slice(tool.length + 1) : summary
  return oneLine(stripCwd(value.trim(), cwd), 120)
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
