import { useEffect, useRef, useState, type ReactNode } from 'react'
import { ChevronRight } from 'lucide-react'
import { useI18n } from '../i18n'
import { MarkdownContent } from '../MarkdownContent'
import { ChatImagePreview } from '../ChatImagePreview'
import { MessageAttachments } from '../ChatAttachments'
import { answerText } from '../answerPresentation'
import { safeEvidence } from '../toolEvidence'
import type { TaskEvent } from './model'
import { useRevealedText } from './textReveal'
import { isQuestionTool, toolArgument, toolName } from './toolDisplay'
import './task-activity.css'

const protocolKeys = ['milestones', 'evidence_ids', 'continue']
function protocolObject(text: string) {
  try {
    const value = JSON.parse(text)
    return value && typeof value === 'object' && protocolKeys.some(key => key in value)
  } catch { return false }
}

// Streaming syntax is withheld until distinguishable. Final answers are not
// protocol envelopes: JSON examples (even with protocol-looking keys) are valid.
export function activitySummary(text: string, streaming = true) {
  let clean = text.replace(/<(thinking|analysis|reasoning)\b[^>]*>[\s\S]*?(?:<\/\1>|$)/gi, '')
  clean = clean.replace(/(^|\n)[ \t]*(`{3,}|~{3,})([^\n]*)(?:\n|$)([\s\S]*?)(?:(?:\n)[ \t]*\2[ \t]*(?=\n|$)|$)/g, (whole, prefix: string, _fence: string, language: string, body: string) => {
    const closed = new RegExp(`\\n[ \\t]*${_fence}[ \\t]*$`).test(whole.slice(prefix.length))
    if (language.trim().startsWith('milo_')) return prefix
    if (streaming && (!closed || protocolObject(body.trim()))) return prefix
    return whole
  })
  if (streaming) {
    // Includes one/two opening ticks and partial language/reasoning tags.
    clean = clean.replace(/(^|\n)[ \t]*(?:`{1,2}|~{1,2}|<[a-z]*)$/, (whole, prefix: string) => /<[a-z]*$/.test(whole) && !['<thinking', '<analysis', '<reasoning'].some(tag => tag.startsWith(whole.trim())) ? whole : prefix)
    clean = clean.replace(/(^|\n)[ \t]*(\{[\s\S]*)$/, (whole, prefix: string, candidate: string, offset: number) => {
      // A JSON line inside a complete ordinary code example is not an envelope.
      if ((clean.slice(0, offset).match(/(?:^|\n)[ \t]*(?:`{3,}|~{3,})/g)?.length || 0) % 2) return whole
      try { JSON.parse(candidate); return protocolObject(candidate) ? prefix : whole } catch { return prefix }
    })
  }
  return streaming ? clean.trim() : clean
}

// 仅过滤内部状态文件的落盘回执；示例代码、JSON、业务结论和用户原文不经此规则改写。
export function conversationText(text: string) {
  // 原始多行 JSON 是完整内容，不逐行过滤其字符串值。
  try { JSON.parse(text); return text } catch { /* 普通正文 */ }
  let fence = ''
  return text.split('\n').map(line => {
    const marker = line.match(/^\s*(`{3,}|~{3,})/)
    if (marker) { if (!fence) fence = marker[1]; else if (marker[1][0] === fence[0] && marker[1].length >= fence.length) fence = ''; return line }
    if (fence || /^(?:\s|\{|\[|>)/.test(line)) return line
    // 只接受完整的肯定回执句；不按关键词猜测，避免吞掉失败、否定及恢复建议。
    // 分隔符保留在原句中，未命中的正文逐字保留（包括英文句间空格）。
    return line.split(/(?<=[。！？])/).filter(sentence => !/^(?:已将(?:状态|进度|计划|证据)保存到 `?task\.json`?。|已按测试环境、参考日韩推进，并把查询证据及后续计划保存到 task\.json。)$/.test(sentence)).join('')
  }).join('\n')
}

type Operation = { id: string; tool: string; summary?: string; input?: string; detail?: string; resolved: boolean; denied?: boolean; elapsed?: number; status: 'running' | 'done' | 'error' }
// 子 Agent 按派出它的 Agent 调用归组；steps 是它自己的工具步骤，不计入主 Agent 的步数。
type Subagent = { description: string; started: boolean; finished?: 'done' | 'error' | 'stopped'; conclusion?: string; steps: Map<string, Operation> }
type TextPiece = { kind: 'text' | 'thought'; key: number; text: string }
// user 是执行中插进这一轮的用户消息，按到达位置排在过程里，不另起一段执行。
type Piece = TextPiece | { kind: 'tools'; key: number; ids: string[] } | { kind: 'user'; key: number; event: TaskEvent }
const terminalKinds = ['cancelled', 'completed', 'failed', 'stopped', 'paused', 'blocked', 'interrupted']
const heartbeat = /^running ([\d.]+)s$/

// 还有没写完的代码围栏或 JSON：协议信封可能被工具事件劈开，后文接回同一段，免得半截协议漏到界面上。
function unfinishedProtocol(text: string) {
  if ((text.match(/(?:^|\n)[ \t]*(?:`{3,}|~{3,})/g)?.length || 0) % 2 !== 0 || /(?:^|\n)[ \t]*[`~]{1,2}$/.test(text)) return true
  const objectTail = text.match(/(?:^|\n)[ \t]*(\{[\s\S]*)$/)?.[1]
  if (!objectTail) return false
  try { JSON.parse(objectTail); return false } catch { return true }
}

// 一轮执行按到达顺序还原成轨迹：旁白、思考、连续的工具步骤各成一段。
function applyTool(tools: Map<string, Operation>, p: NonNullable<TaskEvent['progress']>) {
  const previous = tools.get(p.ToolUseID)
  // 心跳只带已运行时长，不覆盖参数
  const beat = p.Kind === 'tool_progress' ? (p.Detail || '').match(heartbeat) : null
  const resolved = p.Kind === 'tool_result' || p.Kind === 'denied' || p.IsError
  tools.set(p.ToolUseID, {
    id: p.ToolUseID, tool: p.Tool || previous?.tool || '',
    summary: beat || resolved ? previous?.summary || p.Summary : p.Summary || previous?.summary,
    input: beat ? previous?.input : resolved ? p.InputEvidence || previous?.input : p.Detail || previous?.input,
    // 拒绝事件常常不带说明：保留前面工具结果里的原始错误，不被空说明覆盖。
    detail: resolved ? p.Detail || p.Summary || previous?.detail : previous?.detail,
    resolved: resolved || previous?.resolved || false,
    denied: p.Kind === 'denied' || previous?.denied,
    elapsed: beat ? Number(beat[1]) : previous?.elapsed,
    status: p.IsError || p.Kind === 'denied' || previous?.status === 'error' ? 'error' : resolved || previous?.resolved ? 'done' : 'running',
  })
  return !previous
}

const asyncLaunch = /^Async agent launched/

// 子 Agent 的状态：有完成通知以通知为准；同步执行的子 Agent 以 Agent 调用的结果为准。
function subagentState(agent: Subagent, call: Operation | undefined, active: boolean): 'running' | 'done' | 'error' | 'stopped' | 'unfinished' {
  if (agent.finished) return agent.finished
  if (call?.resolved && !asyncLaunch.test(call.detail || '')) return call.status === 'error' ? 'error' : 'done'
  return active ? 'running' : 'unfinished'
}

function trajectory(events: TaskEvent[]) {
  const tools = new Map<string, Operation>(), pieces: Piece[] = []
  const subagents = new Map<string, Subagent>()
  const subagent = (id: string) => {
    let agent = subagents.get(id)
    if (!agent) { agent = { description: '', started: false, steps: new Map() }; subagents.set(id, agent) }
    return agent
  }
  let narration: TextPiece | undefined, diagnostics = '', state = 'waiting'
  let lastProgressAt = events.find(event => event.kind === 'started')?.time || events[0]?.time
  const read = new Set<number>()
  for (const event of events) {
    const p = event.progress, last = pieces.at(-1)
    if (event.kind === 'user') { pieces.push({ kind: 'user', key: event.seq, event }); narration = undefined; continue }
    if (event.kind === 'steer_read') { if (event.ref) read.add(event.ref); continue }
    if (!p) {
      if (event.kind === 'proposal') {
        // 旧协议的阶段性答复是整段正文，替换同一段流式文字而不是重复一遍
        const text = event.proposal?.text || event.text || ''
        if (last?.kind === 'text') last.text = text
        else if (text.trim()) { narration = { kind: 'text', key: event.seq, text }; pieces.push(narration) }
      } else if (event.kind !== 'started' && (event.diagnostic || event.text)) diagnostics += `${event.diagnostic || event.text}\n`
      continue
    }
    if (p.Kind === 'subagent_started' || p.Kind === 'subagent_finished') {
      const agent = subagent(p.ToolUseID)
      if (p.Kind === 'subagent_started') { agent.started = true; agent.description = p.Summary || agent.description }
      else { agent.finished = !p.IsError ? 'done' : p.FailureClass === 'failed' ? 'error' : 'stopped'; agent.conclusion = p.Detail || agent.conclusion }
      lastProgressAt = event.time
      continue
    }
    // 命令心跳的父 ID 可能就是它自己（旧记录里也有），那仍是主 Agent 的工具步骤，不是子 Agent。
    if (p.ParentToolUseID && p.ParentToolUseID !== p.ToolUseID) {
      // 子 Agent 的正文与思考不进主过程；工具步骤收进它所属的子 Agent 行。
      if (p.ToolUseID && ['tool_use', 'tool_progress', 'tool_result', 'denied'].includes(p.Kind)) { applyTool(subagent(p.ParentToolUseID).steps, p); lastProgressAt = event.time }
      continue
    }
    if (p.Kind === 'retry') { state = p.FailureClass === 'network_retry' ? 'network_retry' : 'retry'; lastProgressAt = event.time; continue }
    if (p.Tool === 'StructuredOutput') continue
    if (p.Kind === 'text_delta' || p.Kind === 'text') {
      const chunk = p.Detail || p.Summary || ''
      if (p.Kind === 'text_delta' && last?.kind === 'text') last.text += chunk
      else if (p.Kind === 'text_delta' && narration && unfinishedProtocol(narration.text)) narration.text += chunk
      else { narration = { kind: 'text', key: event.seq, text: chunk }; pieces.push(narration) }
      if (chunk.trim()) { state = 'text'; lastProgressAt = event.time }
      continue
    }
    if (p.Kind === 'thinking_delta' || p.Kind === 'thinking') {
      if (p.Kind === 'thinking_delta' && last?.kind === 'thought') last.text += p.Summary || ''
      else pieces.push({ kind: 'thought', key: event.seq, text: p.Summary || '' })
      state = 'thinking'; lastProgressAt = event.time
      continue
    }
    if (!p.ToolUseID || !['tool_use', 'tool_progress', 'tool_result', 'denied'].includes(p.Kind)) continue
    state = 'tool'; lastProgressAt = event.time
    if (applyTool(tools, p)) {
      if (last?.kind === 'tools') last.ids.push(p.ToolUseID)
      else pieces.push({ kind: 'tools', key: event.seq, ids: [p.ToolUseID] })
    }
  }
  return { tools, subagents, pieces, read, diagnostics: diagnostics.trim(), state, lastProgressAt }
}

function duration(ms: number, zh: boolean) {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return zh ? `${s} 秒` : `${s}s`
  const m = Math.floor(s / 60), r = s % 60
  return zh ? (r ? `${m} 分 ${r} 秒` : `${m} 分钟`) : (r ? `${m}m ${r}s` : `${m}m`)
}

function ActivityText({ text, streaming, tail }: { text: string; streaming: boolean; tail: boolean }) {
  const shown = useRevealedText(text, streaming)
  return <div className={`assistant-body activity-text${tail ? ' is-tail' : ''}`}><MarkdownContent>{shown}</MarkdownContent></div>
}

// 执行中插话：显示在它送达时的位置；Agent 读到之前标「等待 Agent 读取」，这一轮结束仍没读到就随下一条消息转达。
function ActivityUserMessage({ event, read, active, zh }: { event: TaskEvent; read: boolean; active: boolean; zh: boolean }) {
  const label = read ? (zh ? '已送达当前执行' : 'Delivered to this run') : active ? (zh ? '等待 Agent 读取' : 'Waiting for the agent') : (zh ? '执行中发送' : 'Sent during the run')
  return <div className="user-message activity-steered"><div>{answerText(event.text || '')}<div className="chat-images">{event.images?.map((image, index) => <ChatImagePreview key={index} image={image} label={`${zh ? '图片' : 'Image'} ${index + 1}`} />)}</div><MessageAttachments files={event.files} zh={zh} /><small className={read ? 'is-read' : ''}>{label}</small></div></div>
}

function ActivityThought({ text, live, zh }: { text: string; live: boolean; zh: boolean }) {
  const [open, setOpen] = useState(false)
  return <div className="activity-thought">
    <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>
      <span className={`activity-thought-mark${live ? ' is-live' : ''}`} aria-hidden="true">✳</span>
      <span>{live ? (zh ? '思考中…' : 'Thinking…') : (zh ? '思考过程' : 'Thoughts')}</span>
      <ChevronRight className="activity-chevron" size={12} aria-hidden="true" />
    </button>
    {open && <div className="activity-thought-body">{text.trim()}</div>}
  </div>
}

function ActivityTool({ tool, active, zh, cwd }: { tool: Operation; active: boolean; zh: boolean; cwd?: string }) {
  const [open, setOpen] = useState(false)
  const running = !tool.resolved && active, unfinished = !tool.resolved && !active
  const arg = toolArgument(tool.tool, tool.input, tool.summary, cwd)
  const state = running ? 'running' : unfinished ? 'unfinished' : tool.status
  return <div className={`activity-tool is-${state}`}>
    <button type="button" className="activity-line" aria-expanded={open} title={tool.tool} onClick={() => setOpen(!open)}>
      <span className="activity-dot" aria-hidden="true" />
      <b>{toolName(tool.tool, zh)}</b>
      {arg && <span className="activity-arg">{safeEvidence(arg)}</span>}
      {running && (tool.elapsed || 0) >= 5 && <span className="activity-meta">{duration((tool.elapsed || 0) * 1000, zh)}</span>}
      {tool.status === 'error' && <span className="activity-tag is-danger">{tool.denied ? (zh ? '已拒绝' : 'Denied') : (zh ? '失败' : 'Failed')}</span>}
      {unfinished && <span className="activity-tag">{zh ? '未完成' : 'Unfinished'}</span>}
      <ChevronRight className="activity-chevron" size={12} aria-hidden="true" />
    </button>
    {open && <div className="activity-evidence">
      {tool.input && <><small>{zh ? '参数 / 操作' : 'Arguments / operation'}</small><pre>{safeEvidence(tool.input)}</pre></>}
      {tool.detail && <><small>{zh ? '结果' : 'Result'}</small><pre>{safeEvidence(tool.detail)}</pre></>}
      {!tool.resolved && <p className="muted">{running ? (isQuestionTool(tool.tool) ? (zh ? '等待你在问题卡上回答' : 'Waiting for your answer on the question card') : zh ? '等待工具结果' : 'Waiting for tool result') : (zh ? '未记录结果' : 'No result recorded')}</p>}
    </div>}
  </div>
}

// 连续的几步工具操作收成一行「N 步操作 Bash×2 · Read」，点开看每一步；正在执行的那一组自动展开，
// 执行完自动收起，用户手动点过之后不再自动切换。只有一步的不分组，子 Agent 单独成行。
function ActivityToolGroup({ tools, active, zh, cwd }: { tools: Operation[]; active: boolean; zh: boolean; cwd?: string }) {
  const running = active && tools.some(tool => !tool.resolved)
  const [open, setOpen] = useState(running)
  const toggled = useRef(false), wasRunning = useRef(running)
  useEffect(() => {
    if (wasRunning.current === running) return
    wasRunning.current = running
    if (!toggled.current) setOpen(running)
  }, [running])
  const counts = new Map<string, number>()
  for (const tool of tools) { const name = toolName(tool.tool, zh); counts.set(name, (counts.get(name) || 0) + 1) }
  const kinds = [...counts].map(([name, n]) => n > 1 ? `${name}×${n}` : name).join(' · ')
  const failed = tools.filter(tool => tool.status === 'error').length
  const unfinished = !active && tools.some(tool => !tool.resolved)
  const state = running ? 'running' : unfinished ? 'unfinished' : failed ? 'error' : 'done'
  return <div className={`activity-tool activity-group is-${state}`}>
    <button type="button" className="activity-line" aria-expanded={open} onClick={() => { toggled.current = true; setOpen(!open) }}>
      <span className="activity-dot" aria-hidden="true" />
      <b>{zh ? `${tools.length} 步操作` : `${tools.length} steps`}</b>
      <span className="activity-arg">{kinds}</span>
      {failed > 0 && <span className="activity-tag is-danger">{zh ? `失败 ${failed}` : `${failed} failed`}</span>}
      {unfinished && <span className="activity-tag">{zh ? '未完成' : 'Unfinished'}</span>}
      <ChevronRight className="activity-chevron" size={12} aria-hidden="true" />
    </button>
    {open && <div className="activity-evidence activity-group-body">{tools.map(tool => <ActivityTool key={tool.id} tool={tool} active={active} zh={zh} cwd={cwd} />)}</div>}
  </div>
}

function ActivitySubagent({ call, agent, active, zh, cwd }: { call?: Operation; agent: Subagent; active: boolean; zh: boolean; cwd?: string }) {
  const [open, setOpen] = useState(false)
  const state = subagentState(agent, call, active)
  const running = state === 'running'
  const steps = [...agent.steps.values()]
  const description = agent.description || toolArgument('Agent', call?.input, call?.summary, cwd)
  const conclusion = agent.conclusion || (call?.resolved && !asyncLaunch.test(call.detail || '') ? call.detail : '')
  const label = { running: zh ? '进行中' : 'Running', done: '', error: zh ? '失败' : 'Failed', stopped: zh ? '已停止' : 'Stopped', unfinished: zh ? '未完成' : 'Unfinished' }[state]
  return <div className={`activity-tool activity-subagent is-${state === 'stopped' ? 'unfinished' : state}`}>
    <button type="button" className="activity-line" aria-expanded={open} onClick={() => setOpen(!open)}>
      <span className="activity-dot" aria-hidden="true" />
      <b>{zh ? '子 Agent' : 'Subagent'}</b>
      {description && <span className="activity-subagent-title">{safeEvidence(description)}</span>}
      <span className="activity-count">{zh ? `${steps.length} 步` : `${steps.length} steps`}</span>
      {label && <span className={`activity-tag${state === 'error' ? ' is-danger' : ''}`}>{label}</span>}
      <ChevronRight className="activity-chevron" size={12} aria-hidden="true" />
    </button>
    {open && <div className="activity-evidence activity-subagent-body">
      {steps.map(step => <ActivityTool key={step.id} tool={step} active={active && running} zh={zh} cwd={cwd} />)}
      {!steps.length && <p className="muted">{running ? (zh ? '正在准备…' : 'Starting…') : (zh ? '没有记录到操作' : 'No steps recorded')}</p>}
      {conclusion && <><small>{zh ? '结论' : 'Conclusion'}</small><div className="activity-subagent-conclusion"><MarkdownContent>{safeEvidence(conclusion)}</MarkdownContent></div></>}
    </div>}
  </div>
}

// TaskActivity 一轮执行：工作中摊开，头部是实时状态「处理中… 第 N 步」，
// 下面按顺序列出旁白、思考与每一步工具；收工后自动收成一行「已完成 N 步操作 · 用时 X」，
// 用户手动展开或收起过之后不再自动切换。没有工具步骤的一轮直接显示文字，不套过程组。
export function TaskActivity({ events, active, completedAt, finalText, cwd }: { events: TaskEvent[]; active: boolean; completedAt?: string; finalText?: string; cwd?: string }) {
  const zh = useI18n().locale === 'zh-CN'
  const cancelled = events.some(event => event.kind === 'cancelled')
  active = active && !events.some(event => terminalKinds.includes(event.kind))
  const { tools, subagents, pieces, read, diagnostics, state, lastProgressAt } = trajectory(events)
  const toolList = [...tools.values()]
  const working = active
  const [open, setOpen] = useState(working)
  const toggled = useRef(false), wasWorking = useRef(working)
  useEffect(() => {
    if (wasWorking.current === working) return
    wasWorking.current = working
    if (!toggled.current) setOpen(working)
  }, [working])
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    if (!working) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [working])
  if (!events.length) return null

  // 收尾后尾部的正文就是下面单独显示的最终答复，过程里不再重复；流式中整段留在过程里，
  // 免得每说一句话过程区就收起、展开一次。
  let visible = pieces.filter(piece => piece.kind === 'tools' || piece.kind === 'user' || (piece.kind === 'text' ? conversationText(activitySummary(piece.text)) : piece.text.trim()))
  if (!active && finalText !== undefined) {
    let end = visible.length
    while (end > 0 && visible[end - 1].kind === 'text') end--
    visible = visible.slice(0, end)
  }
  const tail = visible.at(-1)
  const render = (piece: Piece) => {
    if (piece.kind === 'tools') {
      // 子 Agent 单独成行；其余连续的工具两步以上收成一组。组的 key 取第一步的 ID，后续步骤并进来时不重建。
      const rows: ReactNode[] = []
      let run: Operation[] = []
      const flush = () => {
        if (run.length === 1) rows.push(<ActivityTool key={run[0].id} tool={run[0]} active={active} zh={zh} cwd={cwd} />)
        else if (run.length > 1) rows.push(<ActivityToolGroup key={run[0].id} tools={run} active={active} zh={zh} cwd={cwd} />)
        run = []
      }
      for (const id of piece.ids) {
        const agent = subagents.get(id)
        if (agent) { flush(); rows.push(<ActivitySubagent key={id} call={tools.get(id)} agent={agent} active={active} zh={zh} cwd={cwd} />) }
        else run.push(tools.get(id)!)
      }
      flush()
      return rows
    }
    if (piece.kind === 'user') return <ActivityUserMessage key={piece.key} event={piece.event} read={read.has(piece.key)} active={active} zh={zh} />
    if (piece.kind === 'thought') return <ActivityThought key={piece.key} text={piece.text} live={active && piece === tail} zh={zh} />
    return <ActivityText key={piece.key} text={conversationText(activitySummary(piece.text))} streaming={active} tail={active && piece === tail} />
  }
  const retrying = state === 'network_retry' ? (zh ? '连接异常，正在重试' : 'Connection error, retrying') : state === 'retry' ? (zh ? '请求重试中' : 'Retrying request') : ''
  const stale = working && !!lastProgressAt && now - Date.parse(lastProgressAt) >= 30000
  const unfinished = toolList.some(tool => !tool.resolved)

  if (!toolList.length) {
    const status = retrying || (tail?.kind === 'thought' ? '' : !tail ? (zh ? '等待响应' : 'Waiting for response') : '')
    return <div className="task-activity is-plain">
      {visible.map(render)}
      {active && status && <div className="thinking" role="status"><span>{status}</span><i /><i /><i /></div>}
      {!active && diagnostics && <pre className="activity-diagnostics">{diagnostics}</pre>}
    </div>
  }

  const runningTool = active ? [...toolList].reverse().find(tool => !tool.resolved) : undefined
  const waitingAgents = active ? [...subagents.entries()].filter(([id, agent]) => subagentState(agent, tools.get(id), true) === 'running') : []
  const failed = toolList.filter(tool => tool.status === 'error').length
  // 收起后插话也藏在过程里，头部提示一下，免得以为消息丢了。
  const steered = pieces.filter(piece => piece.kind === 'user').length
  const startedAt = events.find(event => Number.isFinite(Date.parse(event.time)))?.time
  const end = active ? now : Date.parse(events.find(event => terminalKinds.includes(event.kind))?.time || completedAt || [...events].reverse().find(event => Number.isFinite(Date.parse(event.time)))?.time || '')
  const elapsed = Number.isFinite(end) && startedAt ? end - Date.parse(startedAt) : NaN
  let primary: string, arg = ''
  if (working) {
    if (retrying) primary = retrying
    else if (runningTool) { primary = isQuestionTool(runningTool.tool) ? (zh ? '等待你回答' : 'Waiting for your answer') : toolName(runningTool.tool, zh); arg = toolArgument(runningTool.tool, runningTool.input, runningTool.summary, cwd) }
    else if (waitingAgents.length) { primary = zh ? `等待 ${waitingAgents.length} 个子 Agent` : `Waiting for ${waitingAgents.length} subagent${waitingAgents.length > 1 ? 's' : ''}`; arg = waitingAgents.map(([, agent]) => agent.description).filter(Boolean).join(' · ') }
    else primary = tail?.kind === 'thought' ? (zh ? '思考中…' : 'Thinking…') : (zh ? '处理中…' : 'Working…')
  } else if (cancelled) primary = zh ? `已停止 · ${toolList.length} 步操作` : `Stopped · ${toolList.length} steps`
  else if (unfinished) primary = zh ? `已中断 · ${toolList.length} 步操作` : `Interrupted · ${toolList.length} steps`
  else primary = zh ? `已完成 ${toolList.length} 步操作` : `Completed ${toolList.length} steps`
  // 中途失败、随后处理好的不标红：有最终答复就算完成，没有答复且最后一步失败才标红
  const outcome = working ? 'running' : cancelled || unfinished ? 'unfinished' : finalText === undefined && toolList.at(-1)?.status === 'error' ? 'error' : 'done'
  return <div className="task-activity">
    <button type="button" className={`activity-head is-${outcome}`} aria-expanded={open} onClick={() => { toggled.current = true; setOpen(!open) }} title={open ? (zh ? '收起过程' : 'Collapse') : (zh ? '展开完整过程' : 'Show full activity')}>
      <span className="activity-dot" aria-hidden="true" />
      <span className="activity-primary">{safeEvidence(primary)}</span>
      {arg && <span className="activity-arg">{safeEvidence(arg)}</span>}
      {working && <span className="activity-count">{zh ? `第 ${toolList.length} 步` : `Step ${toolList.length}`}</span>}
      {stale && <span className="activity-tag">{zh ? '暂未收到新进展' : 'No new progress yet'}</span>}
      {!open && steered > 0 && <span className="activity-tag">{zh ? `含 ${steered} 条插话` : `${steered} message${steered > 1 ? 's' : ''} from you`}</span>}
      {!working && failed > 0 && <span className="activity-tag is-danger">{zh ? `失败 ${failed}` : `${failed} failed`}</span>}
      {Number.isFinite(elapsed) && (working || elapsed >= 3000) && <span className="activity-meta">{working ? '' : (zh ? '用时 ' : '')}{duration(elapsed, zh)}</span>}
      <ChevronRight className="activity-chevron" size={12} aria-hidden="true" />
    </button>
    {open && <div className="activity-body">
      {visible.map(render)}
      {!active && unfinished && <p className="muted">{zh ? '执行已停止，部分操作未记录结果。' : 'Execution stopped; some operations have no recorded result.'}</p>}
      {diagnostics && <pre className="activity-diagnostics">{diagnostics}</pre>}
    </div>}
  </div>
}

// 只有真实的回合边界才会拆分执行。 A tool result followed by text
// is still the same execution, with the same React key and disclosure state.
export function taskTranscript(events: TaskEvent[], status?: string, updatedAt?: string): Array<TaskEvent | TaskEvent[]> {
  // 只凭明确终态判断取消；错误字符串本身不证明用户按过停止。
  const ordered = [...events].sort((a, b) => a.seq - b.seq)
  // 执行中插话不是回合边界：它送进的是正在进行的这一轮。
  const lastBoundary = ordered.reduce((last, event, index) => (event.kind === 'user' && !event.steered) || event.kind === 'scheduled' || event.kind === 'started' ? index : last, -1)
  const lastTurn = ordered.slice(Math.max(0, lastBoundary))
  const cancelled = lastTurn.some(event => event.kind === 'cancelled') || status === 'cancelled'
  const projected = ordered.map((event, index) => cancelled && index >= lastBoundary && ['failed', 'stopped', 'cancelled'].includes(event.kind) ? { ...event, kind: 'cancelled', diagnostic: event.diagnostic || event.text, text: '' } : event)
  if (cancelled && !projected.some((event, index) => index >= lastBoundary && event.kind === 'cancelled')) projected.push({ seq: (ordered.at(-1)?.seq || 0) + 1, time: updatedAt || ordered.at(-1)?.time || '', kind: 'cancelled' })
  const rows: Array<TaskEvent | TaskEvent[]> = []
  const seen = new Set<number>()
  let group: TaskEvent[] | undefined
  for (const event of projected) {
    if (seen.has(event.seq)) continue
    seen.add(event.seq)
    if (event.kind === 'cancelled') {
      if (!group) { group = []; rows.push(group) }
      group.push(event)
      group = undefined
      continue
    }
    if (event.kind === 'started') {
      if (group?.some(item => item.kind === 'cancelled')) group = undefined
      group = [event]; rows.push(group); continue }
    // 插话和它的已读标记并进当前这段执行，Agent 后续动作接在同一段里，不像新开了一轮。
    if ((event.kind === 'user' && event.steered) || event.kind === 'steer_read') {
      if (!group) { group = []; rows.push(group) }
      group.push(event)
      continue
    }
    if (event.kind === 'progress' || event.kind === 'milestone_progress' || event.kind === 'artifact_rejected' || event.kind === 'verification_diagnostic' || (event.kind === 'proposal' && event.proposal?.continue === true)) {
      if (!group) { group = []; rows.push(group) }
      group.push(event)
    } else if (event.kind === 'user' || event.kind === 'scheduled' || event.kind === 'proposal' || event.kind === 'failed') {
      const text = event.kind === 'user' || event.kind === 'scheduled' ? event.text : conversationText(activitySummary(event.text || event.proposal?.text || '', false))
      rows.push(text === event.text ? event : { ...event, text })
      group = undefined
    } else if (event.kind === 'runtime_switched' || event.kind === 'queued') {
      // 运行时切换、排队等执行名额是对话里的一条分隔提示，不并入执行过程。
      rows.push(event)
      group = undefined
    } else if (event.kind === 'step' || event.kind === 'changes') {
      // 成果轮次的分隔与代码变更是独立行，不并入执行过程。
      rows.push(event)
      if (event.kind === 'step') group = undefined
    } else if (['completed', 'stopped', 'cancelled', 'paused', 'blocked', 'interrupted'].includes(event.kind)) {
      // 状态事件可能携带回合上限等恢复原因；仅投影脱敏后的正文，不展开协议或 proposal。
      const text = activitySummary(safeEvidence(event.text || ''))
      if (text && event.kind !== 'completed') rows.push({ seq: event.seq, time: event.time, kind: event.kind, text })
      group = undefined
    }
    // 其他事件属于系统日志，保留原始 task.events 供流程和调试使用，不投影为聊天消息。
  }
  return rows
}
