import { useEffect, useMemo, useRef, useState, type CSSProperties } from 'react'
import type { Milestone, Task, TaskEvent } from './model'
import { nodeResult, nodeStatus } from './TaskProgress'
import { TaskOutputList } from './TaskArtifacts'
import { fallbackName } from './ModelSelector'
import './progress-graph.css'

// 任务标题那一行的进度岛：收起是一颗药丸（在做什么、几秒前有进展、几项完成、总用时），
// 悬停或点一下展开成浮层里的进度图：清单里每项一个节点，按 depends_on 分层连线，没有依赖的并排；
// 在做的节点带子进度环和分数，标签只写名字（状态看颜色），最右是「结果」。
// 悬停节点的说明写在图下面一行说明栏里，不用浮动提示，免得盖住图或盖到对话上；
// 点「结果」药丸或「结果」节点，同一个浮层换成交付物清单，两者不会同时出现。
// 进度由 Milo 从事件推算，不信 Agent 口述；交付物只从「结果」进。

type NodeState = 'queued' | 'active' | 'done' | 'wait' | 'dropped'
type Placed = { m: Milestone; x: number; y: number; state: NodeState }

const COL = 150, ROW = 64, X0 = 30, R = 12, RING = 18, LABEL_MAX = 12
// 标签按 12px 字估宽：中日韩字占满一格，其余约六成。
const labelWidth = (text: string) => [...text].reduce((sum, ch) => sum + (/[\u2e80-\uffff]/.test(ch) ? 12 : 7.2), 0)

// 派给成员的项：群主标完成之前，状态看成员那边——在做、等用户、停了。
const memberRunning = (m: Milestone) => !!m.delegation && (m.delegation.state === 'running' || m.delegation.state === 'starting')
const memberWaiting = (m: Milestone) => !!m.delegation && (m.delegation.state === 'waiting_user' || m.delegation.state === 'failed' || m.delegation.state === 'stopped')

function nodeState(m: Milestone): NodeState {
  const status = nodeStatus(m)
  if (status === 'completed') return 'done'
  if (status === 'not_applicable') return 'dropped'
  if (memberWaiting(m)) return 'wait'
  if (memberRunning(m) || m.delegation?.state === 'finished') return 'active'
  if (status === 'in_progress') return 'active'
  if (status === 'blocked' || status === 'failed') return 'wait'
  return 'queued'
}

const nodeName = (m: Milestone) => m.name?.trim() || m.title?.trim() || m.id
const shorten = (text: string, max: number) => text.length > max ? `${text.slice(0, max - 1)}…` : text
// 节点下面那一行小字：谁在做 · 用什么。
const memberLine = (m: Milestone) => m.delegation ? `${m.delegation.name} · ${fallbackName(m.delegation.runtime)}` : ''

// 按依赖算层：一项的层 = 它依赖的最深那项 + 1；同一层的项上下排开，标签都写在节点正下方。
// 列距和左右留白按最长的标签算，名字不会被浮层边缘裁掉，也不会和隔壁列的名字挤在一起。
function layout(plan: Milestone[]) {
  const ids = new Set(plan.map(m => m.id))
  const depth = new Map<string, number>()
  const visit = (id: string, seen: Set<string>): number => {
    if (depth.has(id)) return depth.get(id)!
    if (seen.has(id)) return 0
    seen.add(id)
    const deps = (plan.find(m => m.id === id)?.depends_on || []).filter(dep => ids.has(dep))
    const value = deps.length ? Math.max(...deps.map(dep => visit(dep, seen))) + 1 : 0
    depth.set(id, value)
    return value
  }
  for (const m of plan) visit(m.id, new Set())
  const layers: Milestone[][] = []
  for (const m of plan) { const d = depth.get(m.id) || 0; (layers[d] ||= []).push(m) }
  const rows = Math.max(1, ...layers.map(layer => layer.length))
  // 上面只留节点和进度环的位置，下面多留一行标签；有派给成员的项再多留一行写谁在做。
  const height = 30 + (rows - 1) * ROW + 46 + (plan.some(m => m.delegation) ? 14 : 0)
  const mid = (height - (plan.some(m => m.delegation) ? 14 : 0)) / 2
  const widest = (layer: Milestone[] = []) => Math.max(RING * 2, ...layer.map(m => Math.max(labelWidth(shorten(nodeName(m), LABEL_MAX)), labelWidth(memberLine(m)) * 0.88)))
  const col = Math.max(COL, ...layers.map(layer => widest(layer) + 24))
  const x0 = Math.max(X0, widest(layers[0]) / 2 + 4)
  const placed = new Map<string, Placed>()
  layers.forEach((layer, column) => layer.forEach((m, row) => {
    const offset = row - (layer.length - 1) / 2
    placed.set(m.id, { m, x: x0 + column * col, y: mid + offset * ROW, state: nodeState(m) })
  }))
  const resultX = x0 + layers.length * col
  return { placed, layers, height, mid, resultX, width: resultX + X0 + 10 }
}

function timeOf(event?: TaskEvent) { const value = event ? Date.parse(event.time) : NaN; return Number.isFinite(value) ? value : undefined }

// 最近一次进展：工具、文字、思考任一事件；没有就取这一轮开始的时间。
function lastProgress(events: TaskEvent[]) {
  for (let index = events.length - 1; index >= 0; index--) {
    const event = events[index]
    if (event.kind === 'progress' || event.kind === 'milestone_progress' || event.kind === 'started' || event.kind === 'user' || event.kind === 'scheduled') return timeOf(event)
  }
  return undefined
}

// 某一项开始做的时间：Agent 把它标成 in_progress 时 Milo 记的 step 事件；没有就不显示用时。
function startedAt(events: TaskEvent[], nodeID: string) {
  return timeOf([...events].reverse().find(event => event.kind === 'step' && event.node_id === nodeID))
}

function durationText(ms: number, zh: boolean) {
  const minutes = Math.round(ms / 60000)
  if (minutes < 1) return zh ? '不到 1 分钟' : 'under a minute'
  if (minutes < 60) return zh ? `${minutes} 分钟` : `${minutes} min`
  const hours = Math.floor(minutes / 60), rest = minutes % 60
  return zh ? (rest ? `${hours} 小时 ${rest} 分` : `${hours} 小时`) : (rest ? `${hours}h ${rest}m` : `${hours}h`)
}

function agoText(ms: number, zh: boolean) {
  const seconds = Math.max(0, Math.round(ms / 1000))
  if (seconds < 5) return zh ? '刚刚有进展' : 'just now'
  if (seconds < 60) return zh ? `${seconds} 秒前有进展` : `${seconds}s ago`
  const minutes = Math.floor(seconds / 60)
  return zh ? `${minutes} 分 ${seconds % 60} 秒没动静` : `${minutes}m ${seconds % 60}s quiet`
}

const terminal = ['completed', 'failed', 'stopped', 'cancelled', 'paused', 'blocked', 'interrupted']

export function TaskProgressGraph({ task, active, zh, openTask }: { task: Task; active: boolean; zh: boolean; openTask?: (id: string) => void }) {
  // 派给成员的项：子步骤取成员子任务自己的清单，节点下面写是谁在做。
  const plan = useMemo(() => (task.plan || []).map(m => m.delegation?.steps && !m.steps ? { ...m, steps: m.delegation.steps } : m), [task.plan])
  const graph = useMemo(() => layout(plan), [plan])
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    if (!active) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [active])
  const [tip, setTip] = useState<string>()
  // 像灵动岛：默认收成一行；悬停就展开，点一下钉住（鼠标走了也不收），再点或点外面、按 Esc 收起。
  // 浮层里放什么由鼠标停在岛的哪一段决定：停在「结果」药丸上是交付物清单，停在别处是进度图。
  const [hovered, setHovered] = useState(false)
  const [pinned, setPinned] = useState(false)
  const [view, setView] = useState<'graph' | 'results'>('graph')
  const card = useRef<HTMLElement>(null)
  const resultsButton = useRef<HTMLButtonElement>(null)
  // 鼠标移出后留 200ms 宽限再收起，经过边缘时不会闪一下。
  const leaveTimer = useRef<number | undefined>(undefined)
  const enter = () => { window.clearTimeout(leaveTimer.current); setHovered(true) }
  const leave = () => { window.clearTimeout(leaveTimer.current); leaveTimer.current = window.setTimeout(() => { setHovered(false); setTip(undefined) }, 200) }
  const collapse = () => { window.clearTimeout(leaveTimer.current); setPinned(false); setHovered(false); setTip(undefined) }
  useEffect(() => () => window.clearTimeout(leaveTimer.current), [])
  const open = pinned || hovered
  // 收起后下次再展开从进度图开始。
  useEffect(() => { if (!open) setView('graph') }, [open])
  // 展开着的时候：点外面或按 Esc 收起；Esc 顺带把焦点从岛上拿走，不留焦点框。
  useEffect(() => {
    if (!open) return
    const close = (event: MouseEvent) => { if (!card.current?.contains(event.target as Node)) collapse() }
    const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') { collapse(); (document.activeElement as HTMLElement | null)?.blur?.() } }
    document.addEventListener('mousedown', close)
    document.addEventListener('keydown', escape)
    return () => { document.removeEventListener('mousedown', close); document.removeEventListener('keydown', escape) }
  }, [open])
  // 清单还没写出来但任务在跑（成员刚接活）：岛照样要在；成员的子任务（parent）做完了、停了也留一行（用户 11-21：C 的进度条不能没有）。
  // 只有普通任务既没清单也没在跑才不画。
  if (!plan.length && !active && task.status !== 'running' && task.status !== 'queued' && !task.parent) return null

  const nodes = [...graph.placed.values()]
  const running = nodes.filter(node => node.state === 'active')
  const waiting = nodes.filter(node => node.state === 'wait')
  const done = nodes.filter(node => node.state === 'done' || node.state === 'dropped').length
  const allDone = nodes.every(node => node.state === 'done' || node.state === 'dropped')
  const outputs = (task.outputs || []).filter(output => output.status !== 'missing')
  const started = timeOf(task.events.find(event => event.kind === 'started')) || Date.parse(task.created_at)
  const lastTerminal = timeOf([...task.events].reverse().find(event => terminal.includes(event.kind)))
  const end = active ? now : (lastTerminal || Date.parse(task.updated_at) || now)
  const elapsed = Number.isFinite(started) ? Math.max(0, end - started) : 0
  const progressAt = lastProgress(task.events)
  const quiet = active && progressAt ? now - progressAt : 0
  // 预计一项要多久：本任务里已完成项从开始到下一项开始的平均间隔；没有可参考的按 5 分钟，最少 1 分钟。
  const expected = (() => {
    const steps = task.events.filter(event => event.kind === 'step' && event.node_id).map(event => ({ id: event.node_id!, at: Date.parse(event.time) })).filter(step => Number.isFinite(step.at))
    const spans = steps.map((step, index) => ({ id: step.id, span: (steps[index + 1]?.at ?? lastTerminal ?? NaN) - step.at })).filter(item => Number.isFinite(item.span) && item.span > 0 && nodeState(plan.find(m => m.id === item.id) || plan[0]) === 'done')
    const average = spans.length ? spans.reduce((sum, item) => sum + item.span, 0) / spans.length : 5 * 60000
    return Math.max(60000, average)
  })()
  // 在做的那一项的进度环：有子步骤按子步骤，没有就按用时估算，1 倍预计用时走到 63%，2 倍到 86%，封顶 92%。
  const timeRing = (node: Placed) => {
    const begun = (node.m.delegation ? Date.parse(node.m.delegation.started_at) || undefined : undefined) ?? startedAt(task.events, node.m.id) ?? started
    const spent = Math.max(0, now - (begun || now))
    return Math.min(0.92, 1 - Math.exp(-spent / expected))
  }
  const text = (cn: string, en: string) => zh ? cn : en
  const fraction = (m: Milestone) => m.steps && m.steps.total > 0 ? `${m.steps.done}/${m.steps.total}` : ''

  // 还没有清单（成员刚接活、清单还没写）：岛也要在，写在做 · 第几步 · 多久没动，不能让人以为没进度。
  const lastStart = task.events.reduce((last, event, index) => event.kind === 'started' ? index : last, -1)
  // 步数 = 用过几次工具（按 ToolUseID 去重；codex 这类运行时只报 tool_result，不报 tool_use）：在做时数这一轮，做完了数整个任务。
  const steps = new Set((active ? task.events.slice(lastStart + 1) : task.events).filter(event => event.kind === 'progress' && event.progress?.ToolUseID && ['tool_use', 'tool_progress', 'tool_result', 'denied'].includes(event.progress.Kind)).map(event => event.progress!.ToolUseID)).size
  let title: string, meta = '', stale = false
  const emptyStopped = ['stopped', 'cancelled', 'interrupted', 'failed'].includes(task.status)
  const emptyDone = !nodes.length && !active && !emptyStopped && steps > 0 && (task.pending_questions || 0) === 0
  if (!nodes.length) {
    // 没清单的任务只按状态说：在做 / 等你回答 / 停了 / 这一轮做完了 / 还没开始；步数是这一轮用了几次工具。
    title = active ? text('在做', 'Working') : (task.pending_questions || 0) > 0 ? text('等你回答', 'Waiting for your answer') : emptyStopped ? text('停了', 'Stopped') : steps ? text('做完了', 'Done') : text('还没开始', 'Not started')
    meta = [active ? (steps ? text(`第 ${steps} 步`, `step ${steps}`) : text('还没列清单', 'no list yet')) : steps ? text(`共 ${steps} 步`, `${steps} steps`) : '', active && progressAt ? agoText(quiet, zh) : ''].filter(Boolean).join(' · ')
    stale = active && quiet >= 60000
  }
  else if (task.plan_state === 'proposed') { title = text('等你确认清单', 'Waiting for you to confirm the list'); meta = text('在下面的输入框里点开始', 'Confirm in the composer below') }
  else if ((task.pending_questions || 0) > 0 || (task.pending_permissions || 0) > 0) { title = text('等你回答', 'Waiting for your answer'); meta = text('在下面的输入框里', 'In the composer below') }
  else if (running.length && (active || running.some(node => memberRunning(node.m)))) {
    // 群主自己在做，或者成员在做：都算在做。成员做的那项写“谁 到 3/5”。
    title = text(`在做：${running.map(node => nodeName(node.m)).join('、')}`, `Working on: ${running.map(node => nodeName(node.m)).join(', ')}`)
    const parts = [running.length > 1 ? text(`${running.length} 项同时做`, `${running.length} in parallel`) : '', ...running.map(node => fraction(node.m) ? (running.length > 1 || node.m.delegation ? `${node.m.delegation ? node.m.delegation.name : shorten(nodeName(node.m), 6)} ${text('到', 'at')} ${fraction(node.m)}` : text(`${fraction(node.m)} 子步骤`, `${fraction(node.m)} steps`)) : ''), active && progressAt ? agoText(quiet, zh) : '']
    meta = parts.filter(Boolean).join(' · ')
    stale = active && quiet >= 60000
  } else if (active) { title = allDone ? text('收尾中', 'Wrapping up') : text('正在开始', 'Starting'); meta = progressAt ? agoText(quiet, zh) : ''; stale = quiet >= 60000 }
  else if (waiting.length) {
    title = text(`等你：${waiting.map(node => nodeName(node.m)).join('、')}`, `Waiting for you: ${waiting.map(node => nodeName(node.m)).join(', ')}`)
    const first = waiting[0].m
    // 成员停在等用户的地方：写明是谁在等；停了就写停了。
    meta = first.delegation ? (first.delegation.state === 'waiting_user' ? text(`${first.delegation.name}在等你`, `${first.delegation.name} needs you`) : text(`${first.delegation.name}停了${first.delegation.reason ? `：${first.delegation.reason}` : ''}`, `${first.delegation.name} stopped${first.delegation.reason ? `: ${first.delegation.reason}` : ''}`)) : nodeResult(first.result).needsYou || text('在下面的输入框里回复', 'Reply in the composer below')
  }
  else if (allDone) { title = text('做好了', 'Done'); meta = text(`${nodes.length} 项都完成`, `All ${nodes.length} items finished`) }
  else { title = text('已暂停', 'Paused'); meta = text(`还有 ${nodes.length - done} 项`, `${nodes.length - done} items left`) }

  const resultDone = allDone && nodes.length > 0
  const tone = active || running.some(node => memberRunning(node.m)) ? 'active' : waiting.length || task.plan_state === 'proposed' || (task.pending_questions || 0) > 0 ? 'wait' : (nodes.length && allDone) || emptyDone ? 'done' : 'idle'
  const describe = (node: Placed) => {
    const name = nodeName(node.m), result = nodeResult(node.m.result), member = node.m.delegation
    const begun = member ? (timeOf({ time: member.started_at } as TaskEvent) ?? startedAt(task.events, node.m.id)) : startedAt(task.events, node.m.id)
    const who = member ? [member.name] : []
    if (node.state === 'active') return [name, ...who, fraction(node.m) ? text(`${fraction(node.m)} 子步骤`, `${fraction(node.m)} steps`) : '', member?.state === 'finished' ? text('做完了，等群主验收', 'done, awaiting the owner') : begun ? text(`在做 ${durationText(now - begun, zh)}`, `working ${durationText(now - begun, zh)}`) : text('在做', 'working'), member ? text('点开看它的过程', 'click to open its work') : ''].filter(Boolean).join(' · ')
    if (node.state === 'done') return [name, ...who, result.delivered ? shorten(result.delivered, 60) : text('做好了', 'done')].join(' · ')
    if (node.state === 'wait') return [name, ...who, member && member.state !== 'waiting_user' ? text(`停了${member.reason ? `：${shorten(member.reason, 40)}` : ''}`, `stopped${member.reason ? `: ${shorten(member.reason, 40)}` : ''}`) : result.needsYou ? shorten(result.needsYou, 60) : text('等你', 'waiting for you'), member ? text('点开看它的过程', 'click to open its work') : ''].filter(Boolean).join(' · ')
    if (node.state === 'dropped') return `${name} · ${text('不做了', 'dropped')}`
    return `${name} · ${text('排队', 'queued')}${node.m.outcome ? ` · ${shorten(node.m.outcome, 60)}` : ''}`
  }
  const edge = (from: Placed, x2: number, y2: number, key: string) => {
    const x1 = from.x + (from.state === 'active' ? RING + 2 : R), xEnd = x2 - R, bend = Math.min(56, (xEnd - x1) / 2)
    return <path key={key} className={`edge${from.state === 'done' ? ' is-done' : ''}`} d={`M${x1} ${from.y} C${x1 + bend} ${from.y} ${xEnd - bend} ${y2} ${xEnd} ${y2}`} />
  }
  const sinks = nodes.filter(node => !nodes.some(other => (other.m.depends_on || []).includes(node.m.id)))
  const circumference = 2 * Math.PI * RING
  const resultTip = resultDone ? text(`结果 · ${outputs.length} 个交付物`, `Results · ${outputs.length} deliverables`) : text('结果 · 全部做完后点亮', 'Results · lights up when everything is done')
  // 没悬停时说明栏写当前最要紧的那一项，悬停哪个节点就换成哪个。
  const caption = tip ?? (!nodes.length ? text('清单还没写出来，过程在下面', 'No list yet; the work is below') : running.length ? describe(running[0]) : waiting.length ? describe(waiting[0]) : allDone ? resultTip : nodes.find(node => node.state === 'queued') ? describe(nodes.find(node => node.state === 'queued')!) : '')
  const showingResults = view === 'results' && outputs.length > 0
  const openResults = () => { if (outputs.length) { setView('results'); setPinned(true) } }
  const toggle = () => { if (pinned) collapse(); else setPinned(true) }
  // 停在「结果」上换成交付物；只有停到标题那一段才换回进度图。掠过岛的空白边和右侧用时不切换，
  // 否则从「结果」往下移到清单时会途经岛的下边沿，清单还没够到就被换掉。
  const hoverHead = (target: EventTarget) => {
    const node = target as Element
    if (outputs.length && resultsButton.current?.contains(node)) setView('results')
    else if (node.closest?.('.progress-graph-dot, .progress-graph-title, .progress-graph-meta')) setView('graph')
  }
  return <section ref={card} className={`progress-graph is-${tone}${open ? ' is-open' : ''}`} aria-label={text('任务进度', 'Task progress')} onMouseEnter={enter} onMouseMove={() => { if (!hovered) enter() }} onMouseLeave={leave}>
    <div className="progress-graph-head" role="button" tabIndex={0} aria-expanded={open} onMouseOver={event => hoverHead(event.target)} onClick={event => { toggle(); if (event.detail > 0) event.currentTarget.blur() }} onKeyDown={event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); toggle() } }}>
      <span className="progress-graph-dot" aria-hidden="true" />
      <span className="progress-graph-title" role="status">{title}</span>
      {meta && <span className={`progress-graph-meta${stale ? ' is-stale' : ''}`}>{meta}</span>}
      <span className="progress-graph-right">
        <span>{nodes.length ? `${done}/${nodes.length} · ` : ''}{durationText(elapsed, zh)}</span>
        {outputs.length > 0 && <button ref={resultsButton} type="button" className={`progress-graph-results${resultDone ? ' is-done' : ''}`} aria-expanded={open && showingResults} onClick={event => { event.stopPropagation(); if (pinned && showingResults) collapse(); else openResults() }}>{text('结果', 'Results')}<span className="count">{outputs.length}</span></button>}
      </span>
    </div>
    <div className="progress-graph-body"><div className={showingResults ? 'is-results' : undefined}>
    {showingResults ? <TaskOutputList task={task} outputs={outputs} zh={zh} /> : <>
    <svg viewBox={`0 0 ${graph.width} ${graph.height}`} style={{ '--graph-w': graph.width } as CSSProperties} preserveAspectRatio="xMidYMid meet" role="img" aria-label={text(`${done} / ${nodes.length} 项完成`, `${done} of ${nodes.length} done`)} onMouseLeave={() => setTip(undefined)}>
      {nodes.flatMap(node => (node.m.depends_on || []).map(dep => graph.placed.get(dep)).filter((from): from is Placed => !!from).map(from => edge(from, node.x, node.y, `${from.m.id}->${node.m.id}`)))}
      {sinks.map(node => edge(node, graph.resultX, graph.mid, `${node.m.id}->result`))}
      {nodes.map(node => {
        const steps = node.m.steps, counted = steps && steps.total > 0
        const ring = counted ? Math.max(0, Math.min(1, steps.done / steps.total)) : node.state === 'active' ? timeRing(node) : 0
        const member = node.m.delegation, child = member?.task_id && openTask ? member.task_id : ''
        return <g key={node.m.id} className={`pnode is-${node.state}${child ? ' is-clickable' : ''}`} transform={`translate(${node.x} ${node.y})`} onMouseEnter={() => setTip(describe(node))} onMouseLeave={() => setTip(undefined)} onClick={child ? () => openTask!(child) : undefined} role={child ? 'link' : undefined} aria-label={child ? text(`打开 ${member!.name} 做「${nodeName(node.m)}」的过程`, `Open ${member!.name}'s work on “${nodeName(node.m)}”`) : undefined}>
          {node.state === 'active' && <circle className="halo" r={R} />}
          {node.state === 'active' && <><circle className="track" r={RING} /><circle className="arc" r={RING} strokeDasharray={`${circumference * Math.max(0.04, ring)} ${circumference}`} transform="rotate(-90)" /></>}
          <circle className={`node is-${node.state}`} r={R} />
          {node.state === 'done' && <path className="check" d="M-5 0 l3.5 3.5 l6.5 -7" />}
          {node.state === 'active' && counted && <text className="sub" y="3.5" textAnchor="middle">{steps!.done}/{steps!.total}</text>}
          <text className="lbl" y={RING + 16} textAnchor="middle">{shorten(nodeName(node.m), LABEL_MAX)}</text>
          {member && <text className="role" y={RING + 30} textAnchor="middle">{memberLine(node.m)}</text>}
          <circle className="hit" r={RING + 6} />
        </g>
      })}
      <g className={`pnode is-result${resultDone ? ' is-done' : ''}${outputs.length ? ' is-clickable' : ''}`} transform={`translate(${graph.resultX} ${graph.mid})`} onMouseEnter={() => setTip(resultTip)} onMouseLeave={() => setTip(undefined)} onClick={openResults}>
        <circle className={`node is-result${resultDone ? ' is-done' : ''}`} r={R} />
        {resultDone && <path className="check" d="M-5 0 l3.5 3.5 l6.5 -7" />}
        <text className="lbl" y={RING + 16} textAnchor="middle">{text('结果', 'Result')}</text>
        <circle className="hit" r={RING + 6} />
      </g>
    </svg>
    <p className="progress-graph-caption" aria-live="polite">{caption}</p>
    </>}
    </div></div>
  </section>
}
