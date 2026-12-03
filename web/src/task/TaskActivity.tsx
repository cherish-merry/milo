import { useApiSrc } from '../apiMedia'
import { useEffect, useRef, useState } from 'react'
import { ChevronRight } from 'lucide-react'
import { useI18n } from '../i18n'
import { MarkdownContent } from '../MarkdownContent'
import { ChatImagePreview } from '../ChatImagePreview'
import { MessageAttachments } from '../ChatAttachments'
import { answerText } from '../answerPresentation'
import { safeEvidence } from '../toolEvidence'
import type { TaskEvent } from './model'
import { useRevealedText } from './textReveal'
import { commandOf, editPreview, filePathOf, inputFields, isImagePath, isQuestionTool, toolArgument, toolLine } from './toolDisplay'
import { taskFileURL } from './TaskArtifacts'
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
    // 分隔符保留在原句中，未命中的正文逐字保留（包括英文句间空格）。按句切分不用后行断言（旧 WebKit 解析不了）。
    return (line.match(/[^。！？]*[。！？]|[^。！？]+$/g) ?? []).filter(sentence => !/^(?:已将(?:状态|进度|计划|证据)保存到 `?task\.json`?。|已按测试环境、参考日韩推进，并把查询证据及后续计划保存到 task\.json。)$/.test(sentence)).join('')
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

// 头部的新鲜度：几秒前有进展；超过一分钟没动静就说在等模型，用户看得出是慢还是卡。
function freshness(quietMs: number, zh: boolean): { text: string; stale: boolean } {
  const s = Math.max(0, Math.round(quietMs / 1000))
  if (s < 5) return { text: zh ? '刚刚' : 'just now', stale: false }
  if (s < 60) return { text: zh ? `${s} 秒前有进展` : `${s}s ago`, stale: false }
  return { text: zh ? `在等模型响应 · ${duration(quietMs, zh)}` : `Waiting for the model · ${duration(quietMs, zh)}`, stale: true }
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

// 读过的图片直接显示（点开在新标签看大图）；不在工作目录里或读不到时给一句话，不留空框。
function ActivityImage({ src: url, name, zh }: { src: string; name: string; zh: boolean }) {
  const [broken, setFailed] = useState(false)
  // 手机 App 里图片要经加密通道取回（见 apiMedia.ts）；取回之前先占位。
  const loaded = useApiSrc(url), src = loaded.src, failed = broken || loaded.failed
  if (url && !src && !failed) return <p className="muted" role="status">{zh ? '正在加载图片…' : 'Loading image…'}</p>
  if (!src || failed) return <p className="muted">{zh ? `图片无法在这里预览：${name}` : `Image cannot be previewed here: ${name}`}</p>
  return <a className="activity-image" href={src} target="_blank" rel="noopener noreferrer"><img src={src} alt={name} loading="lazy" onError={() => setFailed(true)} /></a>
}

const readTools = ['Read', 'NotebookRead', 'view']

// 点开一步看到的内容按工具分：改动是红减绿加；读取文本是带行号的内容、读取图片直接显示图；
// 命令是命令行加输出；其余列参数键值和结果。不把原始 JSON 参数摆出来。
function ToolDetail({ tool, zh, cwd, taskID }: { tool: Operation; zh: boolean; cwd?: string; taskID?: string }) {
  const diff = editPreview(tool.tool, tool.input, tool.detail)
  if (diff) return <div className="activity-diff">{diff.map((entry, index) => <div key={index} className={`is-${entry.type}`}>{entry.type === 'add' ? '+' : entry.type === 'del' ? '−' : ' '} {safeEvidence(entry.text)}</div>)}</div>
  const path = filePathOf(tool.input), reading = readTools.includes(tool.tool)
  if (reading && path && isImagePath(path)) return <ActivityImage src={taskID ? taskFileURL(taskID, path) : ''} name={path.split(/[\\/]/).pop() || path} zh={zh} />
  const command = commandOf(tool.tool, tool.input, tool.summary)
  const fields = reading || command ? [] : inputFields(tool.input)
  void cwd
  return <>
    {command && <pre className="activity-command"><span aria-hidden="true">$ </span>{safeEvidence(command)}</pre>}
    {fields.length > 0 && <dl className="activity-fields">{fields.map(([key, value]) => <div key={key}><dt>{key}</dt><dd>{safeEvidence(value)}</dd></div>)}</dl>}
    {tool.detail && <pre className={reading ? 'activity-code' : undefined}>{safeEvidence(tool.detail)}</pre>}
  </>
}

// RowControl 让外面接管一行的展开：精简态里当前一步的展开由过程区管理，换了一步就收回。
type RowControl = { open?: boolean; onToggle?: () => void }

// 一步一行：圆点、动词、对象（读取 c-done.png、编辑 v3.css、跑测试）。不出现工具名和命令原文，
// 点开才看内容（见 ToolDetail）；没成功的一步是琥珀点加中性标签，不标红。
// 连着几步同一个动作也是一步一行，不合并、不计数（用户 11-21：×N 效果不好）。
function ActivityTool({ tool, active, zh, cwd, taskID, open: controlled, onToggle }: { tool: Operation; active: boolean; zh: boolean; cwd?: string; taskID?: string } & RowControl) {
  const [own, setOwn] = useState(false)
  const open = controlled ?? own
  const toggle = onToggle ?? (() => setOwn(!own))
  const running = !tool.resolved && active, unfinished = !tool.resolved && !active
  const line = toolLine(tool.tool, tool.input, tool.summary, cwd, zh, tool.detail)
  const full = toolArgument(tool.tool, tool.input, tool.summary, cwd)
  const state = running ? 'running' : unfinished ? 'unfinished' : tool.status
  return <div className={`activity-tool is-${state}`}>
    <button type="button" className="activity-line" aria-expanded={open} title={full || tool.tool} onClick={toggle}>
      <span className="activity-dot" aria-hidden="true" />
      <b className="activity-verb">{safeEvidence(line.verb)}</b>
      {line.object && <span className={`activity-arg${line.mono ? ' is-mono' : ''}`}>{safeEvidence(line.object)}</span>}
      {tool.status === 'error' && <span className="activity-tag is-warn">{tool.denied ? (zh ? '未批准' : 'Not approved') : (zh ? '没成功' : 'Did not work')}</span>}
      {unfinished && <span className="activity-tag">{zh ? '未完成' : 'Unfinished'}</span>}
      {running && (tool.elapsed || 0) >= 5 && <span className="activity-meta">{zh ? '运行中 · ' : 'running · '}{duration((tool.elapsed || 0) * 1000, zh)}</span>}
      <ChevronRight className="activity-chevron" size={12} aria-hidden="true" />
    </button>
    {open && <div className="activity-evidence">
      <ToolDetail tool={tool} zh={zh} cwd={cwd} taskID={taskID} />
      {!tool.resolved && <p className="muted">{running ? (isQuestionTool(tool.tool) ? (zh ? '等待你在输入框上方回答' : 'Waiting for your answer above the composer') : zh ? '等待结果' : 'Waiting for the result') : (zh ? '未记录结果' : 'No result recorded')}</p>}
    </div>}
  </div>
}

function ActivitySubagent({ call, agent, active, zh, cwd, taskID, open: controlled, onToggle }: { call?: Operation; agent: Subagent; active: boolean; zh: boolean; cwd?: string; taskID?: string } & RowControl) {
  const [own, setOwn] = useState(false)
  const open = controlled ?? own
  const toggle = onToggle ?? (() => setOwn(!own))
  const state = subagentState(agent, call, active)
  const running = state === 'running'
  const steps = [...agent.steps.values()]
  const description = agent.description || toolArgument('Agent', call?.input, call?.summary, cwd)
  const conclusion = agent.conclusion || (call?.resolved && !asyncLaunch.test(call.detail || '') ? call.detail : '')
  const label = { running: zh ? '进行中' : 'Running', done: '', error: zh ? '没成功' : 'Did not work', stopped: zh ? '已停止' : 'Stopped', unfinished: zh ? '未完成' : 'Unfinished' }[state]
  return <div className={`activity-tool activity-subagent is-${state === 'stopped' ? 'unfinished' : state}`}>
    <button type="button" className="activity-line" aria-expanded={open} onClick={toggle}>
      <span className="activity-dot" aria-hidden="true" />
      <b className="activity-verb">{zh ? '交给助手' : 'Delegated'}</b>
      {description && <span className="activity-subagent-title">{safeEvidence(description)}</span>}
      <span className="activity-count">{zh ? `${steps.length} 步` : `${steps.length} steps`}</span>
      {label && <span className={`activity-tag${state === 'error' ? ' is-warn' : ''}`}>{label}</span>}
      <ChevronRight className="activity-chevron" size={12} aria-hidden="true" />
    </button>
    {open && <div className="activity-evidence activity-subagent-body">
      {steps.map(step => <ActivityTool key={step.id} tool={step} active={active && running} zh={zh} cwd={cwd} taskID={taskID} />)}
      {!steps.length && <p className="muted">{running ? (zh ? '正在准备…' : 'Starting…') : (zh ? '没有记录到操作' : 'No steps recorded')}</p>}
      {conclusion && <><small>{zh ? '结论' : 'Conclusion'}</small><div className="activity-subagent-conclusion"><MarkdownContent>{safeEvidence(conclusion)}</MarkdownContent></div></>}
    </div>}
  </div>
}

// TaskActivity 一轮执行：运行中始终是精简态，头部「正在做 · 第 N 步 · 几秒前有进展」下只有当前这句旁白
// （和它之后的插话）和当前一步一行；点当前一步只展开它自己的内容，换了一步就收回；点头部才展开全部执行。
// 收工后自动收成一行「已完成 N 步操作 · 用时 X」，点开是逐级的：先精简态，再全部平铺，再收回。
// 用户手动展开或收起过之后不再自动切换。没有工具步骤的一轮直接显示文字，不套过程组。
// who 是这段过程的干活者（群里是群主或成员的头像和名字），写在头部“正在做”前面；taskID 用来预览读过的图片。
export function TaskActivity({ events, active, completedAt, finalText, cwd, taskID, who }: { events: TaskEvent[]; active: boolean; completedAt?: string; finalText?: string; cwd?: string; taskID?: string; who?: React.ReactNode }) {
  const zh = useI18n().locale === 'zh-CN'
  const cancelled = events.some(event => event.kind === 'cancelled')
  active = active && !events.some(event => terminalKinds.includes(event.kind))
  const { tools, subagents, pieces, read, diagnostics, state, lastProgressAt } = trajectory(events)
  const toolList = [...tools.values()]
  const working = active
  // 逐级展开（用户 11-21）：做完后头部收成一行；点一下先看精简态（最后一段旁白 + 最后一步），再点才是全部步骤，再点收起。
  // 运行中默认就是精简态，点一下直接全部。用户点过之后不再自动切换。
  const [level, setLevel] = useState<0 | 1 | 2>(0)
  const open = level === 2
  const setOpen = (value: boolean) => setLevel(value ? 2 : 0)
  // 精简态里点开的是哪一步：只记步骤 ID，新一步换上来时 ID 对不上就自然是收着的；做完、点头部切层时也收回。
  const [liteOpenID, setLiteOpenID] = useState<string | null>(null)
  // 全部列表里点开了哪几段的步骤（按每段第一条的 key 记）。
  const [openGroups, setOpenGroups] = useState<Set<number>>(() => new Set())
  const toggled = useRef(false), wasWorking = useRef(working)
  useEffect(() => {
    if (wasWorking.current === working) return
    wasWorking.current = working
    setLiteOpenID(null)
    if (!toggled.current) setLevel(0)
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
  // 每一步单独一行；子 Agent 也是一行，点开看它自己的步骤。
  const stepRows = (ids: string[]) => ids.map(id => {
    const agent = subagents.get(id)
    return agent ? <ActivitySubagent key={id} call={tools.get(id)} agent={agent} active={active} zh={zh} cwd={cwd} taskID={taskID} />
      : <ActivityTool key={id} tool={tools.get(id)!} active={active} zh={zh} cwd={cwd} taskID={taskID} />
  })
  const render = (piece: Piece) => {
    if (piece.kind === 'tools') return stepRows(piece.ids)
    if (piece.kind === 'user') return <ActivityUserMessage key={piece.key} event={piece.event} read={read.has(piece.key)} active={active} zh={zh} />
    if (piece.kind === 'thought') return <ActivityThought key={piece.key} text={piece.text} live={active && piece === tail} zh={zh} />
    return <ActivityText key={piece.key} text={conversationText(activitySummary(piece.text))} streaming={active} tail={active && piece === tail} />
  }
  // 全部列表里，每段旁白下面连续的步骤和思考收成一行「N 步操作」，点开才按顺序列出来（用户 11-21：展开后命令还是折叠的，
  // 再点才展开）。只有思考、没有步骤的一组照旧一行一条。运行中的那组圆点呼吸、行尾写正在做哪一步；有没成功的标出来。
  type FoldGroup = { key: number; pieces: Piece[] }
  const bodyItems: Array<Piece | FoldGroup> = []
  for (const piece of visible) {
    if (piece.kind !== 'tools' && piece.kind !== 'thought') { bodyItems.push(piece); continue }
    const last = bodyItems.at(-1)
    if (last && 'pieces' in last) last.pieces.push(piece)
    else bodyItems.push({ key: piece.key, pieces: [piece] })
  }
  const foldRow = (group: FoldGroup) => {
    const ids = group.pieces.flatMap(piece => piece.kind === 'tools' ? piece.ids : [])
    if (!ids.length) return group.pieces.map(piece => render(piece))
    const open = openGroups.has(group.key)
    const failed = ids.filter(id => tools.get(id)?.status === 'error').length
    const current = active ? ids.map(id => tools.get(id)!).find(tool => !tool.resolved) : undefined
    const currentLine = current ? toolLine(current.tool, current.input, current.summary, cwd, zh, current.detail) : undefined
    return <div key={group.key} className={`activity-fold${current ? ' is-running' : failed ? ' is-error' : ''}`}>
      <button type="button" className="activity-line" aria-expanded={open} onClick={() => setOpenGroups(previous => { const next = new Set(previous); if (next.has(group.key)) next.delete(group.key); else next.add(group.key); return next })}>
        <span className="activity-dot" aria-hidden="true" />
        <b className="activity-verb">{zh ? `${ids.length} 步操作` : `${ids.length} step${ids.length > 1 ? 's' : ''}`}</b>
        {failed > 0 && <span className="activity-tag is-warn">{zh ? `${failed} 步没成功` : `${failed} did not work`}</span>}
        {currentLine && <span className="activity-meta">{zh ? '正在 ' : 'Now: '}{safeEvidence(currentLine.verb)}{currentLine.object ? ` ${safeEvidence(currentLine.object)}` : ''}</span>}
        <ChevronRight className="activity-chevron" size={12} aria-hidden="true" />
      </button>
      {open && <div className="activity-fold-body">{group.pieces.map(piece => render(piece))}</div>}
    </div>
  }
  const retrying = state === 'network_retry' ? (zh ? '连接异常，正在重试' : 'Connection error, retrying') : state === 'retry' ? (zh ? '请求重试中' : 'Retrying request') : ''
  const quiet = working && lastProgressAt ? now - Date.parse(lastProgressAt) : 0
  const fresh = working && lastProgressAt ? freshness(quiet, zh) : undefined
  const unfinished = toolList.some(tool => !tool.resolved)

  if (!toolList.length) {
    const status = retrying || (tail?.kind === 'thought' ? '' : !tail ? (zh ? '正在开始' : 'Starting') : '')
    return <div className="task-activity is-plain">
      {visible.map(piece => render(piece))}
      {active && status && <div className="thinking" role="status"><span>{status}</span><i /><i /><i /></div>}
      {!active && diagnostics && <pre className="activity-diagnostics">{diagnostics}</pre>}
    </div>
  }

  const runningTool = active ? [...toolList].reverse().find(tool => !tool.resolved) : undefined
  // 做完收起后插话藏在过程里，头部提示一下，免得以为消息丢了；运行中精简态里本来就看得到。
  const steered = pieces.filter(piece => piece.kind === 'user').length
  const startedAt = events.find(event => Number.isFinite(Date.parse(event.time)))?.time
  const end = active ? now : Date.parse(events.find(event => terminalKinds.includes(event.kind))?.time || completedAt || [...events].reverse().find(event => Number.isFinite(Date.parse(event.time)))?.time || '')
  const elapsed = Number.isFinite(end) && startedAt ? end - Date.parse(startedAt) : NaN
  let primary: string
  if (working) primary = retrying || (runningTool && isQuestionTool(runningTool.tool) ? (zh ? '等待你回答' : 'Waiting for your answer') : zh ? '正在做' : 'Working')
  else if (cancelled) primary = zh ? `已停止 · ${toolList.length} 步操作` : `Stopped · ${toolList.length} steps`
  else if (unfinished) primary = zh ? `已中断 · ${toolList.length} 步操作` : `Interrupted · ${toolList.length} steps`
  else primary = zh ? `已完成 ${toolList.length} 步操作` : `Completed ${toolList.length} steps`
  // 精简态：最近一句旁白起的旁白和插话，下面只有这一段当前的一步，就这些。前面的步骤只在点头部后的全部列表里。
  // 点当前一步只展开它自己的内容，新一步换上来时收着。正在思考时最下面露一行「思考中」。
  let liteFrom = visible.length - 1
  while (liteFrom > 0 && visible[liteFrom].kind !== 'text') liteFrom--
  const liteSlice = visible.slice(Math.max(liteFrom, 0))
  const liteNarration = liteSlice.filter(piece => piece.kind === 'text' || piece.kind === 'user')
  const latestStep = liteSlice.flatMap(piece => piece.kind === 'tools' ? piece.ids : []).at(-1)
  const latestRow = (id: string) => {
    const agent = subagents.get(id)
    const control: RowControl = { open: liteOpenID === id, onToggle: () => setLiteOpenID(liteOpenID === id ? null : id) }
    return agent ? <ActivitySubagent key={id} call={tools.get(id)} agent={agent} active={active} zh={zh} cwd={cwd} taskID={taskID} {...control} />
      : <ActivityTool key={id} tool={tools.get(id)!} active={active} zh={zh} cwd={cwd} taskID={taskID} {...control} />
  }
  const liteThought = tail?.kind === 'thought' ? tail : undefined
  // 中途没成功、随后处理好的不标红：有最终答复就算完成，没有答复且最后一步失败才标出来
  const outcome = working ? 'running' : cancelled || unfinished ? 'unfinished' : finalText === undefined && toolList.at(-1)?.status === 'error' ? 'error' : 'done'
  return <div className="task-activity">
    <button type="button" className={`activity-head is-${outcome}`} aria-expanded={level > 0} onClick={() => { toggled.current = true; setLiteOpenID(null); if (working) setOpen(!open); else setLevel(level === 0 ? 1 : level === 1 ? 2 : 0) }} title={level === 2 ? (zh ? '收起' : 'Collapse') : level === 1 ? (zh ? '展开全部步骤' : 'Show all steps') : (zh ? '看最近一步' : 'Show the latest step')}>
      <span className="activity-dot" aria-hidden="true" />
      {who}
      <span className="activity-primary">{safeEvidence(primary)}</span>
      {working && <span className="activity-count">{zh ? `第 ${toolList.length} 步` : `Step ${toolList.length}`}</span>}
      {fresh && <span className={`activity-tag${fresh.stale ? ' is-stale' : ''}`}>{fresh.text}</span>}
      {!open && !working && steered > 0 && <span className="activity-tag">{zh ? `含 ${steered} 条插话` : `${steered} message${steered > 1 ? 's' : ''} from you`}</span>}
      {Number.isFinite(elapsed) && (working || elapsed >= 3000) && <span className="activity-meta">{working ? '' : (zh ? '用时 ' : '')}{duration(elapsed, zh)}</span>}
      <ChevronRight className="activity-chevron" size={12} aria-hidden="true" />
    </button>
    {open ? <div className="activity-body">
      {bodyItems.map(item => 'pieces' in item ? foldRow(item) : render(item))}
      {!active && unfinished && <p className="muted">{zh ? '执行已停止，部分操作未记录结果。' : 'Execution stopped; some operations have no recorded result.'}</p>}
      {diagnostics && <pre className="activity-diagnostics">{diagnostics}</pre>}
    </div> : (working || level === 1) && <div className="activity-lite">
      {liteNarration.map(piece => render(piece))}
      {latestStep && latestRow(latestStep)}
      {liteThought && render(liteThought)}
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
    } else if (event.kind === 'runtime_switched' || event.kind === 'queued' || event.kind === 'watch_created' || event.kind === 'group_task' || event.kind === 'group_note' || event.kind === 'relay' || event.kind === 'coordination' || event.kind === 'owner_relay') {
      // 运行时切换、排队等执行名额是对话里的一条分隔提示，不并入执行过程。
      rows.push(event)
      group = undefined
    } else if (event.kind === 'step') {
      // 成果轮次的分隔是独立行，不并入执行过程。
      rows.push(event)
      group = undefined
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
