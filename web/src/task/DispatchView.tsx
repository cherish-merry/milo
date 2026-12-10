import { useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { AlertTriangle, Check } from 'lucide-react'
import type { ListTask, Milestone, Task, TaskEvent } from './model'
import { nodeResult, nodeStatus } from './TaskProgress'
import { TaskOutputList } from './TaskArtifacts'
import { RoleAvatar, bindingText } from './TeamViews'
import type { Role } from './team'
import type { MentionItem } from '../ChatComposer'
import './dispatch.css'

// 群任务页的主体（用户 12-09 定的方向）：不放聊天流和进度条，一张分配图看清活分给了谁、现在到哪，
// 下面是时间泳道（谁同时在做、哪里停着等）和结果。点成员卡片进它的聊天页；负责人卡片切回这件任务自己的对话。

type Who = { name: string; glyph: string; color?: string; image?: string; model: string }
type Tone = 'done' | 'run' | 'wait' | 'stop' | 'idle'
type Card = { id: string; who: Who; job: string; output: string; tone: Tone; tag: string; latest: string; at?: string; open?: string; depends: string[]; note?: { text: string; at: string }; back?: boolean; role?: string; started?: string; count?: number }

// 在任务页 @ 成员说的话：发出后立刻贴到它的卡片上（转达记录在群聊里，这一页拿不到）。
const notes = new Map<string, { text: string; at: string }>()
const listeners = new Set<() => void>()
let notesRev = 0
export function noteToMember(taskID: string, text: string) { notes.set(taskID, { text, at: new Date().toISOString() }); notesRev++; listeners.forEach(listener => listener()) }
function useNotesRev() { return useSyncExternalStore(listener => { listeners.add(listener); return () => { listeners.delete(listener) } }, () => notesRev) }

const clock = (iso: string | undefined, zh: boolean) => {
  if (!iso) return ''
  const time = Date.parse(iso)
  if (!Number.isFinite(time)) return ''
  const ago = Date.now() - time
  if (ago < 60_000) return zh ? '刚刚' : 'now'
  const date = new Date(time), today = new Date()
  const hm = `${String(date.getHours()).padStart(2, '0')}:${String(date.getMinutes()).padStart(2, '0')}`
  return date.toDateString() === today.toDateString() ? hm : `${date.getMonth() + 1}/${date.getDate()} ${hm}`
}
const firstLine = (text: string, max = 60) => { const line = text.split('\n').map(item => item.trim()).find(Boolean) || ''; return line.length > max ? `${line.slice(0, max - 1)}…` : line }
// 有的运行时把模型记成 ["账号","模型"]，卡片上只写模型名。
const cleanModel = (model?: string) => { if (!model?.startsWith('[')) return model; try { const list = JSON.parse(model); return Array.isArray(list) ? String(list.at(-1) || '') : model } catch { return model } }
const modelText = (binding: Role['binding'], zh: boolean) => bindingText({ ...binding, model: cleanModel(binding.model) }, zh, true)
const doneStatus = (m: Milestone) => ['completed', 'not_applicable'].includes(nodeStatus(m))

export type DispatchProps = { task: Task; tasks: ListTask[]; roles: Role[]; lead: { name: string; glyph: string; color?: string; image?: string; binding: Role['binding'] }; active: boolean; zh: boolean; openTask: (id: string) => void; showChat: () => void }

export function DispatchView({ task, tasks, roles, lead, active, zh, openTask, showChat }: DispatchProps) {
  useNotesRev()
  const summary = tasks.find(item => item.id === task.id)
  const events = task.events || []
  const reviews = useMemo(() => {
    const map = new Map<string, boolean>()
    for (const event of events) if (event.kind === 'coordination' && event.origin?.kind === 'review' && event.origin.topic) map.set(event.origin.topic, /^通过/.test((event.text || '').trim()))
    return map
  }, [events])
  const plan = (task.plan || []).filter(m => !m.dismissed)
  const cards: Card[] = plan.map(m => {
    const d = m.delegation
    const role = roles.find(item => item.id === (d?.role || m.delegate?.role))
    const who: Who = d || role
      ? { name: d?.name || role!.name, glyph: d?.glyph || role?.avatar.glyph || [...(d?.name || '?')][0], color: d?.color || role?.avatar.color, image: role?.avatar.image, model: role ? modelText(role.binding, zh) : [d?.runtime, cleanModel(d?.model)].filter(Boolean).join(' · ') }
      : { name: lead.name, glyph: lead.glyph, color: lead.color, image: lead.image, model: modelText(lead.binding, zh) }
    const member = summary?.members?.find(item => item.task_id === d?.task_id)
    const state = member?.state || d?.state || ''
    const status = nodeStatus(m)
    const delivered = firstLine(nodeResult(m.result).delivered, 80)
    let back = false
    let tone: Tone = 'idle', tag = zh ? '还没开始' : 'Not started', latest = zh ? '等前面做完' : 'Waiting for earlier steps', at: string | undefined
    if (doneStatus(m)) {
      const passed = d ? reviews.get(d.task_id) : undefined
      tone = 'done'; tag = passed === false ? (zh ? '改过一次，做完了' : 'Done after a fix') : (zh ? '做完了' : 'Done')
      latest = delivered || (zh ? '做好了' : 'Done'); at = d?.finished_at || m.finished_at
    } else if (state === 'waiting_user' || status === 'blocked') {
      tone = 'wait'; tag = zh ? '等你' : 'Needs you'; latest = member?.reason || d?.reason || (zh ? '在等你回答' : 'Waiting for you')
    } else if (state === 'failed' || state === 'stopped') {
      tone = 'stop'; tag = zh ? '停住了' : 'Stopped'; latest = member?.reason || d?.reason || (zh ? '停下了' : 'Stopped')
    } else if (state === 'finished') {
      tone = 'run'; back = true; tag = zh ? '等负责人看' : 'Awaiting review'; latest = delivered || (zh ? '刚交回' : 'Just handed back'); at = d?.finished_at
    } else if (state === 'running' || state === 'starting' || status === 'in_progress') {
      tone = 'run'; tag = zh ? '正在做' : 'Working'
      const steps = member?.steps || d?.steps
      latest = member?.step ? (zh ? `在${member.step}` : member.step) : steps ? (zh ? `做到 ${steps.done}/${steps.total}` : `${steps.done}/${steps.total}`) : (zh ? '在做' : 'Working')
      at = d?.started_at || m.started_at
    }
    const note = d ? notes.get(d.task_id) : undefined
    if (note && (!at || Date.parse(note.at) > Date.parse(at))) { latest = zh ? '收到你的补充，正在改' : 'Got your note, revising'; at = note.at; if (tone !== 'wait' && tone !== 'stop') { tone = 'run'; tag = zh ? '正在改' : 'Revising' } }
    return { id: m.id, who, job: m.name?.trim() || m.title?.trim() || m.id, output: tone === 'done' || state === 'finished' ? delivered : '', tone, tag, latest, at, open: d?.task_id, depends: (m.depends_on || []).filter(dep => plan.some(item => item.id === dep)), note, back, role: d?.role || m.delegate?.role, started: d?.started_at || m.started_at }
  })

  // 按依赖分层：没有依赖的是第一段，依赖它们的是第二段……
  const depthOf = useMemo(() => {
    const depth = new Map<string, number>()
    const of = (card: Card, seen = new Set<string>()): number => {
      if (depth.has(card.id)) return depth.get(card.id)!
      if (seen.has(card.id)) return 0
      seen.add(card.id)
      const value = card.depends.length ? 1 + Math.max(...card.depends.map(dep => of(cards.find(item => item.id === dep)!, seen))) : 0
      depth.set(card.id, value); return value
    }
    cards.forEach(card => of(card))
    return depth
  }, [cards])
  // 用户 12-10：一个角色只占一格，接了几件活都在这一格里（不再一件活一格、越画越多）。
  // 这一格显示它眼下最要紧的那件：等你 > 停住 > 在做 > 没开始 > 做完了（同级取最近的）。
  // 还没派给成员的项不单独占格，记在负责人格子上。层数按这个角色最早开始的那件活算。
  const rank: Record<Tone, number> = { wait: 0, stop: 1, run: 2, idle: 3, done: 4 }
  const time = (iso?: string) => (iso ? Date.parse(iso) : NaN) || 0
  const roleKey = (id: string) => cards.find(card => card.id === id)?.role || 'lead'
  const roleCards: Card[] = []
  for (const card of cards) {
    if (!card.role) continue
    const jobs = cards.filter(item => item.role === card.role)
    if (jobs[0] !== card) continue
    const top = [...jobs].sort((x, y) => rank[x.tone] - rank[y.tone] || time(y.at) - time(x.at))[0]
    const first = [...jobs].sort((x, y) => (time(x.started) || Infinity) - (time(y.started) || Infinity))[0]
    const depends = [...new Set(jobs.flatMap(job => job.depends.map(roleKey)))].filter(key => key !== card.role)
    roleCards.push({ ...top, id: card.role, count: jobs.length, depends, started: String(depthOf.get(first.id) ?? 0) })
  }
  const layers: Card[][] = []
  for (const card of roleCards) (layers[Number(card.started)] ||= []).push(card)
  const layerOf = new Map(roleCards.map(card => [card.id, Number(card.started)]))
  const unassigned = cards.filter(card => !card.role && card.tone !== 'done').length

  // 负责人：派活、验收几次，最新一句话；你直接对它说的最后一句贴在卡片上。
  const lastSay = [...events].reverse().find(event => event.kind === 'proposal' || event.kind === 'assistant')
  const waiting = (task.pending_questions || 0) > 0 || (task.pending_permissions || 0) > 0
  const allDone = plan.length > 0 && plan.every(doneStatus)
  const leadTone: Tone = waiting ? 'wait' : active ? 'run' : allDone ? 'done' : 'idle'
  const leadLatest = waiting ? (zh ? '在等你回答，见输入框上方' : 'Waiting for your answer above the composer') : active ? (zh ? '在安排' : 'Coordinating') : firstLine(lastSay?.text || '', 60) || (zh ? '还没开始' : 'Not started')
  const outputs = (task.outputs || []).filter(output => output.status !== 'missing')

  // 用户 12-09 定的样子：分层宫格。最上层负责人，下面按派活先后一层一层，同层的就是同时做的；
  // 左边竖线 + 圆点是进度。每格是一个人，只放头像、名字、手上的活、最新一句；位置固定，不飞、不连线。
  const leadCard: Card = { id: 'lead', who: { name: lead.name, glyph: lead.glyph, color: lead.color, image: lead.image, model: modelText(lead.binding, zh) }, job: unassigned ? (zh ? `还有 ${unassigned} 件没派` : `${unassigned} not assigned`) : '', output: '', tone: leadTone, tag: leadTone === 'wait' ? (zh ? '✋ 等你' : 'Needs you') : leadTone === 'run' ? (zh ? '正在安排' : 'Working') : allDone ? (zh ? '已交给你' : 'Handed to you') : (zh ? '负责人' : 'Lead'), latest: leadLatest, at: lastSay?.time, depends: [] }
  const tile = (card: Card, isLead = false) => {
    const go = () => isLead ? showChat() : card.open && openTask(card.open)
    const said = card.note && (!card.at || Date.parse(card.note.at) >= Date.parse(card.at)) ? <><em>{zh ? '你：' : 'You: '}</em>{card.note.text}</> : card.latest
    return <article key={card.id} data-node={isLead ? 'lead' : card.id} className={`dv-tile is-${card.tone}${isLead ? ' is-lead' : ''}`} role="link" tabIndex={0} title={[card.who.name, card.who.model].filter(Boolean).join(' · ')}
      aria-label={zh ? `看${card.who.name}的执行细节` : `Open ${card.who.name}'s work`}
      onClick={go} onKeyDown={event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); go() } }}>
      <RoleAvatar glyph={card.who.glyph} color={card.who.color} image={card.who.image} owner={!card.who.color} size="xl" />
      <div className="dv-tile-body">
        <div className="dv-who"><b>{card.who.name}</b><small>{card.job}</small>{(card.count || 0) > 1 && <small className="dv-count">{zh ? `共 ${card.count} 件` : `${card.count} jobs`}</small>}<span className={`dv-chip is-${card.tone}`}>{card.tone === 'run' && <span className="dv-eq" aria-hidden="true"><i /><i /><i /></span>}{card.tag}</span></div>
        <p className="dv-say"><span>{said}</span>{card.at && <time>{clock(card.at, zh)}</time>}</p>
      </div>
    </article>
  }
  // 角色之间的连线（用户 12-10：体现交互和数据流，线的质感高级一点）：负责人 → 第一步的人，前一步 → 后一步。
  // 线的样子跟着接活的那个人走：正在做——光点顺着线流过去；做完等负责人看——光点往回流；做完了——静止的绿色；等你/停住——黄色虚线；还没轮到——淡虚线。
  const order: Record<Edge['kind'], number> = { flow: 0, back: 1, wait: 2, done: 3, idle: 4 }
  const edgeMap = new Map<string, Edge>()
  for (const card of cards) {
    if (!card.role) continue
    const kind: Edge['kind'] = card.tone === 'done' ? 'done' : card.tone === 'run' ? (card.back ? 'back' : 'flow') : card.tone === 'wait' || card.tone === 'stop' ? 'wait' : 'idle'
    for (const dep of card.depends.length ? card.depends : ['lead']) {
      const from = dep === 'lead' ? 'lead' : roleKey(dep), to = card.role
      // 同一个角色自己接自己、往回连（后一层连到前一层）都不画；负责人到谁都可以连。
      if (from === to || (from !== 'lead' && (layerOf.get(from) ?? 0) >= (layerOf.get(to) ?? 0))) continue
      const key = `${from}>${to}`, had = edgeMap.get(key)
      if (!had || order[kind] < order[had.kind]) edgeMap.set(key, { from, to, kind })
    }
  }
  const edges = [...edgeMap.values()]
  return <div className="dv">
    <section className="dv-layers" aria-label={zh ? '分工' : 'Who does what'}>
      <Links edges={edges} />
      <div className="dv-layer is-lead"><div className="dv-row" style={{ ['--n' as string]: 1 }}>{tile(leadCard, true)}</div></div>
      {layers.length ? layers.filter(Boolean).map((layer, i) => <div className="dv-layer" key={i}>
        <div className="dv-row" style={{ ['--n' as string]: layer.length }}>{layer.map(card => tile(card))}</div>
      </div>)
        : <div className="dv-layer"><p className="dv-empty">{active ? (zh ? '负责人在拆分，马上派活' : 'The lead is planning') : (zh ? '还没有派活' : 'Nothing assigned yet')}</p></div>}
    </section>
    <TimeLanes task={task} tasks={tasks} lead={leadCard.who} zh={zh} />
    {outputs.length > 0 && <section className="dv-results" aria-label={zh ? '结果' : 'Results'}>
      <header><h3>{zh ? '结果' : 'Results'}</h3><small>{outputs.length}</small></header>
      <TaskOutputList task={task} outputs={outputs} zh={zh} />
    </section>}
  </div>
}

// ---- 角色之间的连线 ----

type Edge = { from: string; to: string; kind: 'flow' | 'back' | 'done' | 'wait' | 'idle' }
const reducedMotion = () => typeof window !== 'undefined' && !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches

function Links({ edges }: { edges: Edge[] }) {
  // 子组件的布局副作用先于父级 ref 挂上，所以从自己的 svg 往上找那一块区域，不依赖父级传 ref。
  const svg = useRef<SVGSVGElement>(null)
  const [paths, setPaths] = useState<{ key: string; d: string; kind: Edge['kind']; x1: number; y1: number; x2: number; y2: number }[]>([])
  const shape = edges.map(edge => `${edge.from}>${edge.to}:${edge.kind}`).join('|')
  useLayoutEffect(() => {
    const el = svg.current?.parentElement
    if (!el) return
    const draw = () => {
      const box = el.getBoundingClientRect()
      const at = (id: string) => el.querySelector<HTMLElement>(`[data-node="${CSS.escape(id)}"]`)?.getBoundingClientRect()
      setPaths(edges.flatMap(edge => {
        const a = at(edge.from), b = at(edge.to)
        if (!a || !b) return []
        // 手机上同一步的人竖着排：线会从前一张卡片底下穿过去，这时不画（有别的格子挡在两头之间）。
        const cx = b.left + b.width / 2
        const blocked = [...el.querySelectorAll<HTMLElement>('[data-node]')].some(node => { const r = node.getBoundingClientRect(); return r.top >= a.bottom - 1 && r.bottom <= b.top + 1 && r.left < cx && r.right > cx })
        if (blocked) return []
        // 从上一格底边中点，弯到下一格顶边中点
        const x1 = a.left + a.width / 2 - box.left, y1 = a.bottom - box.top, x2 = b.left + b.width / 2 - box.left, y2 = b.top - box.top
        const my = (y1 + y2) / 2
        return [{ key: `${edge.from}>${edge.to}`, d: `M${x1},${y1} C${x1},${my} ${x2},${my} ${x2},${y2}`, kind: edge.kind, x1, y1, x2, y2 }]
      }))
    }
    draw()
    const observer = new ResizeObserver(draw)
    observer.observe(el)
    return () => observer.disconnect()
  }, [shape]) // eslint-disable-line react-hooks/exhaustive-deps
  const still = reducedMotion()
  return <svg ref={svg} className="dv-links" aria-hidden="true">
    <defs>
      <filter id="dv-glow" x="-50%" y="-50%" width="200%" height="200%"><feGaussianBlur stdDeviation="3" result="b" /><feMerge><feMergeNode in="b" /><feMergeNode in="SourceGraphic" /></feMerge></filter>
      {paths.map((p, i) => <linearGradient key={p.key} id={`dv-lg-${i}`} gradientUnits="userSpaceOnUse" x1={p.x1} y1={p.y1} x2={p.x2} y2={p.y2}>
        <stop offset="0" className={`dv-stop-a is-${p.kind}`} /><stop offset="1" className={`dv-stop-b is-${p.kind}`} />
      </linearGradient>)}
    </defs>
    {paths.map((p, i) => <g key={p.key} className={`dv-link is-${p.kind}`}>
      <path className="dv-link-halo" d={p.d} />
      <path className="dv-link-line" d={p.d} stroke={`url(#dv-lg-${i})`} />
      {(p.kind === 'flow' || p.kind === 'back') && <path className="dv-link-dash" d={p.d} />}
      <circle className="dv-link-dot" cx={p.x1} cy={p.y1} r={3} />
      <circle className="dv-link-dot is-end" cx={p.x2} cy={p.y2} r={3.5} />
      {(p.kind === 'flow' || p.kind === 'back') && !still && <circle className="dv-link-spark" r={4} filter="url(#dv-glow)">
        <animateMotion dur="1.8s" repeatCount="indefinite" path={p.d} keyPoints={p.kind === 'back' ? '1;0' : '0;1'} keyTimes="0;1" calcMode="linear" />
      </circle>}
    </g>)}
  </svg>
}

function duration(ms: number, zh: boolean) {
  const minutes = Math.max(1, Math.round(ms / 60_000))
  if (minutes < 60) return zh ? `${minutes} 分` : `${minutes}m`
  const hours = Math.floor(minutes / 60), rest = minutes % 60
  return zh ? `${hours} 小时${rest ? ` ${rest} 分` : ''}` : `${hours}h${rest ? ` ${rest}m` : ''}`
}

// ---- 时间泳道：每人一行；长时间没人在做的空档压窄（用户 12-10：不写「停了多久」） ----

type Span = { from: number; to: number; kind: 'work' | 'review' }
type Lane = { key: string; who: Pick<Who, 'name' | 'glyph' | 'color' | 'image'>; spans: Span[] }

function leadSpans(events: TaskEvent[], now: number): Span[] {
  const spans: Span[] = []
  let start: number | undefined
  for (const event of events) {
    const time = Date.parse(event.time)
    if (!Number.isFinite(time)) continue
    if (event.kind === 'started') start = time
    else if (start !== undefined && ['paused', 'failed', 'completed', 'stopped', 'interrupted'].includes(event.kind)) { spans.push({ from: start, to: time, kind: 'review' }); start = undefined }
  }
  if (start !== undefined) spans.push({ from: start, to: now, kind: 'review' })
  return spans
}

function TimeLanes({ task, tasks, lead, zh }: { task: Task; tasks: ListTask[]; lead: Pick<Who, 'name' | 'glyph' | 'color' | 'image'>; zh: boolean }) {
  const [now, setNow] = useState(Date.now)
  useEffect(() => { const timer = window.setInterval(() => setNow(Date.now()), 30_000); return () => window.clearInterval(timer) }, [])
  const lanes: Lane[] = [{ key: 'lead', who: lead, spans: leadSpans(task.events || [], now) }]
  for (const m of task.plan || []) {
    const d = m.delegation
    if (!d?.started_at) continue
    // 只有还在做的才画到现在；中途停下、没记结束时间的，画到它那件子任务最后一次有动静的时候。
    const live = ['running', 'starting', 'waiting_user'].includes(d.state || '')
    const child = tasks.find(item => item.id === d.task_id)
    const from = Date.parse(d.started_at), to = d.finished_at ? Date.parse(d.finished_at) : live ? now : Math.max(from, Date.parse(child?.updated_at || '') || from)
    if (!Number.isFinite(from)) continue
    // 一个角色一行（用户 12-10）：同一角色接的几件活画在同一行上。
    const span: Span = { from, to: Number.isFinite(to) ? to : now, kind: 'work' }
    const key = d.role || m.id, had = lanes.find(lane => lane.key === key)
    if (had) had.spans.push(span)
    else lanes.push({ key, who: { name: d.name, glyph: d.glyph || [...d.name][0], color: d.color }, spans: [span] })
  }
  const all = lanes.flatMap(lane => lane.spans).sort((a, b) => a.from - b.from)
  if (!all.length) return null
  // 合并出「有人在做」的时段，之间超过 20 分钟的空档压成固定宽度的一段。
  const busy: { from: number; to: number }[] = []
  for (const span of all) { const last = busy.at(-1); if (last && span.from <= last.to + 60_000) last.to = Math.max(last.to, span.to); else busy.push({ from: span.from, to: span.to }) }
  const GAP = 20 * 60_000
  const segments: { from: number; to: number; gap: boolean }[] = []
  busy.forEach((range, i) => { if (i && range.from - busy[i - 1].to > GAP) segments.push({ from: busy[i - 1].to, to: range.from, gap: true }); else if (i) segments.push({ from: busy[i - 1].to, to: range.from, gap: false }); segments.push({ ...range, gap: false }) })
  const gapShare = 12, gaps = segments.filter(item => item.gap).length
  const live = segments.filter(item => !item.gap).reduce((sum, item) => sum + Math.max(1, item.to - item.from), 0)
  const scale = (100 - gaps * gapShare) / live
  const pos = (time: number) => {
    let x = 0
    for (const seg of segments) {
      const width = seg.gap ? gapShare : Math.max(1, seg.to - seg.from) * scale
      if (time <= seg.to) return x + (seg.gap ? gapShare / 2 : (Math.max(0, time - seg.from)) * scale)
      x += width
    }
    return 100
  }
  const breaks = segments.filter(item => item.gap).map(item => ({ left: pos(item.from), label: duration(item.to - item.from, zh) }))
  const hm = (time: number) => { const d = new Date(time); return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}` }
  // 同一角色同时在做的几段只算一次（重叠的部分合并）。
  const sum = (spans: Span[]) => { let total = 0, end = -Infinity; for (const span of [...spans].sort((a, b) => a.from - b.from)) { const from = Math.max(span.from, end); if (span.to > from) total += span.to - from; end = Math.max(end, span.to) } return duration(total, zh) }
  return <section className="dv-lanes" aria-label={zh ? '各自在什么时候做' : 'When each one worked'}>
    <div className="dv-axis"><span style={{ left: 0 }}>{hm(segments[0].from)}</span><span style={{ right: 0 }}>{hm(segments.at(-1)!.to)}</span></div>
    {lanes.map(lane => <div className="dv-lane" key={lane.key}>
      <span className="dv-who"><RoleAvatar glyph={lane.who.glyph} color={lane.who.color} image={lane.who.image} owner={!lane.who.color} size="xs" /><span>{lane.who.name}</span></span>
      <span className="dv-track">{lane.spans.map((span, i) => { const left = pos(span.from), right = pos(span.to); return <i key={i} className={`dv-bar is-${span.kind}`} style={{ left: `${left}%`, width: `${Math.max(0.8, right - left)}%` }} title={`${hm(span.from)} – ${hm(span.to)}`} /> })}{breaks.map((item, i) => <i key={`g${i}`} className="dv-gap" style={{ left: `${item.left}%`, width: `${gapShare}%` }} />)}</span>
      <span className="dv-sum">{sum(lane.spans)}</span>
    </div>)}
  </section>
}

// 群页任务卡片里的小流程：负责人 → 各成员（按清单顺序），做完的接到交付。
export function MiniFlow({ task, roles, lead, zh }: { task: ListTask; roles: Role[]; lead: { name: string; glyph: string; color?: string; image?: string }; zh: boolean }) {
  const plan = (task.plan || []).filter(m => !m.dismissed)
  const members = task.members || []
  // 同一个角色接了几件活只画一个头像、带件数（用户 12-10：三个「码」看着像新加了三个角色，也会挤出卡片）。
  const rank: Record<Tone, number> = { wait: 0, stop: 1, run: 2, idle: 3, done: 4 }
  const byRole = new Map<string, { id: string; name: string; glyph: string; color?: string; tone: Tone; count: number; jobs: string[] }>()
  for (const m of plan) {
    const d = m.delegation, role = roles.find(item => item.id === (d?.role || m.delegate?.role))
    const member = members.find(item => item.node === m.id && (!d || item.task_id === d.task_id))
    const state = member?.state || d?.state || ''
    const tone: Tone = doneStatus(m) ? 'done' : state === 'waiting_user' || nodeStatus(m) === 'blocked' ? 'wait' : state === 'failed' || state === 'stopped' ? 'stop' : state === 'running' || state === 'starting' || state === 'finished' || nodeStatus(m) === 'in_progress' ? 'run' : 'idle'
    const key = d?.role || m.delegate?.role || 'lead'
    const job = m.name?.trim() || m.title?.trim() || m.id
    const prev = byRole.get(key)
    if (prev) { prev.count++; prev.jobs.push(job); if (rank[tone] < rank[prev.tone]) prev.tone = tone; continue }
    byRole.set(key, { id: key, name: member?.name || d?.name || role?.name || lead.name, glyph: member?.glyph || d?.glyph || role?.avatar.glyph || lead.glyph, color: member?.color || d?.color || role?.avatar.color || lead.color, tone, count: 1, jobs: [job] })
  }
  const nodes = [...byRole.values()]
  const done = nodes.length > 0 && nodes.every(node => node.tone === 'done')
  if (!nodes.length) return <div className="mf"><span className="mf-node is-lead"><RoleAvatar glyph={lead.glyph} color={lead.color} image={lead.image} owner={!lead.color} size="sm" /><small>{lead.name}</small></span><i className="mf-edge is-live" /><span className="mf-plan">{zh ? '在拆分' : 'Planning'}</span></div>
  return <div className="mf">
    <span className="mf-node is-lead"><RoleAvatar glyph={lead.glyph} color={lead.color} image={lead.image} owner={!lead.color} size="sm" /><small>{lead.name}</small></span>
    {nodes.map((node, i) => <span className="mf-step" key={node.id}><i className={`mf-edge${(i ? nodes[i - 1].tone : 'done') === 'done' ? ' is-done' : ''}${node.tone === 'run' ? ' is-live' : ''}`} /><span className={`mf-node is-${node.tone}`} title={node.jobs.join('、')}><span className="mf-ava"><RoleAvatar glyph={node.glyph} color={node.color} size="sm" />{node.count > 1 && <b className="mf-count">{node.count}</b>}</span><small>{node.name}</small></span></span>)}
    {done && <span className="mf-step"><i className="mf-edge is-done" /><span className="mf-node is-end"><span className="mf-end"><Check size={14} aria-hidden="true" /></span><small>{zh ? '交付' : 'Done'}</small></span></span>}
    {nodes.some(node => node.tone === 'stop') && <AlertTriangle className="mf-alert" size={14} aria-label={zh ? '有成员停下了' : 'A member stopped'} />}
  </div>
}

// 群任务页交给对话组件的那几样：主体换成分配图、@ 候选是这件任务里的成员、@ 的话经群的转达送进成员。
export function dispatchTeam({ task, tasks, roles, lead, group, active, zh, openTask }: Omit<DispatchProps, 'showChat'> & { group: { chat_task?: string } }) {
  const seen = new Set<string>()
  const mentions: MentionItem[] = []
  const summary = tasks.find(item => item.id === task.id)
  for (const m of task.plan || []) {
    const d = m.delegation
    if (!d || seen.has(d.task_id)) continue
    seen.add(d.task_id)
    const state = summary?.members?.find(item => item.task_id === d.task_id)?.state || d.state || ''
    const live = state === 'running' || state === 'starting' || state === 'waiting_user'
    mentions.push({ id: d.task_id, kind: 'member', name: `${d.name} · ${m.name || m.id}`, icon: <RoleAvatar glyph={d.glyph || [...d.name][0]} color={d.color} size="xs" />, status: live ? (zh ? '在做' : 'working') : (zh ? '做完了，话会先到负责人' : 'done; goes to the lead'), tone: live ? 'run' : 'idle' })
  }
  return {
    board: (ctl: { showChat: () => void }) => <DispatchView task={task} tasks={tasks} roles={roles} lead={lead} active={active} zh={zh} openTask={openTask} showChat={ctl.showChat} />,
    relayChat: group.chat_task,
    noted: (target: string, text: string) => noteToMember(target, text),
    mentions,
    placeholder: zh ? `跟${lead.name}说，或 @ 一个成员补充…` : `Tell ${lead.name}, or @ a member…`,
  }
}
