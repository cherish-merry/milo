import { useEffect, useMemo, useRef, useState, type CSSProperties } from 'react'
import type { Milestone, Task, TaskEvent, TaskOutput } from './model'
import { nodeResult, nodeStatus } from './TaskProgress'
import { artifactPreviewOpen, insideArtifactPreview, TaskOutputList } from './TaskArtifacts'
import { fallbackName } from './ModelSelector'
import { ChevronDown, ChevronUp } from 'lucide-react'
import './progress-graph.css'

// 任务标题那一行的进度岛：收起是一颗药丸（在做什么、几秒前有进展、几项完成、总用时），
// 悬停或点一下展开成浮层里的进度图：清单里每项一个节点，按 depends_on 分层连线，没有依赖的并排；
// 在做的节点带子进度环和分数，标签只写名字（状态看颜色），最右是「结果」。
// 悬停节点的说明写在图下面一行说明栏里，不用浮动提示，免得盖住图或盖到对话上；
// 点「结果」药丸或「结果」节点，同一个浮层换成交付物清单，两者不会同时出现。
// 进度由 Milo 从事件推算，不信 Agent 口述；交付物只从「结果」进。
// Agent 用自带待办随做随勾时（todos 事件），每条开头的「[id]」说明它属于清单哪一项：只属于一项的算成那一项的子步骤，
// 那一项还没标开始就当它在做，全勾完了显示「做完，待验收」；跨项和没标的只用来写“现在在做什么”。
// 这一轮在跑却没有哪一项在做时（Agent 没报），按顺序推测第一个能开始的项在做，用灰色画，Agent 一报就换成真的。
// 一个任务聊久了清单会越积越多：一批清单一张卡片，用岛上结果右边的上下按钮切换；切到哪一轮，岛上的标题、几项完成、结果数
// 和展开的图、结果都换成那一轮的（那一轮没有结果就是 0）。默认是当前这一张，新一轮开始时回到最新。
// 加了新清单项的那条消息才开一张新卡片；之后只是补充、修改的消息（没加清单项）都算在这张卡片里，不单独成卡片。
// 当前这张卡片的图里是最近一轮新加的项和以前没做完的项，头部的几分之几也只数这些；以前各轮的卡片里是那一轮做完的项。
// 结果也跟着卡片走：当前这张只列每个产出的最新版，以前各张卡片里是那一批（连同后续修改）交付的最后一版，不再另有一份历史版本列表。
// 轮次是后端在清单项第一次出现、文件每次归档时记的（round）。

type NodeState = 'queued' | 'active' | 'done' | 'wait' | 'dropped'
// inferred：todo 是从待办推出来的在做，guess 是按顺序推测的在做；review 是它的待办都勾完了、Agent 还没标完成。
type Item = Milestone & { inferred?: 'todo' | 'guess'; review?: boolean }
type Placed = { m: Item; x: number; y: number; state: NodeState }
type Todo = { text: string; status: string; items: string[] }

// 「[id]」「[a,b]」「【id】」：归属只认清单里有的 id（不分大小写）。像 id 列表的标注一律不显示：
// Agent 有时先列待办、后写清单，那时还对不上，等清单写出来再按同一份待办算归属。
const TODO_TAG = /^\s*[[【]([^\]】]{1,80})[\]】]\s*/
const ID_LIST = /^[\w.-]+(\s*[,，、]\s*[\w.-]+)*$/
function parseTodo(text: string, status: string, ids: Map<string, string>): Todo {
  const match = text.match(TODO_TAG)
  const items = match ? [...new Set(match[1].split(/[,，、\s]+/).map(id => ids.get(id.trim().toLowerCase())).filter((id): id is string => !!id))] : []
  const hide = match && (items.length || ID_LIST.test(match[1].trim()))
  return { text: hide ? text.slice(match[0].length) : text, status: status || 'pending', items }
}

// 这一轮的待办：最新一份，和每一项的待办第一次动起来的时间（那一项没标开始时，用它算用时）。
function turnTodos(events: TaskEvent[], planIDs: string[]) {
  const ids = new Map(planIDs.map(id => [id.toLowerCase(), id]))
  const begin = events.reduce((last, event, index) => event.kind === 'started' ? index : last, -1)
  let todos: Todo[] = []
  const movedAt = new Map<string, number>()
  for (const event of events.slice(begin + 1)) {
    if (event.kind !== 'todos') continue
    todos = (event.todos || []).map(todo => parseTodo(todo.text || '', todo.status, ids))
    const at = timeOf(event)
    for (const todo of todos) if (todo.items.length === 1 && todo.status !== 'pending' && at && !movedAt.has(todo.items[0])) movedAt.set(todo.items[0], at)
  }
  return { todos, movedAt }
}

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
// 跨好几列的连线（比如第一列的项直连「结果」）在经过的每一列里占一个空位、从空位穿过去，
// 不再直直压过中间列的节点和名字；每列按连线来处的上下位置排序，少交叉。
const RESULT = '\u0000result'
type Point = { x: number; y: number }
type Edge = { key: string; from: Placed; points: Point[] }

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
  const resultColumn = layers.length
  const columnOf = (id: string) => id === RESULT ? resultColumn : depth.get(id) || 0
  // 连线：依赖关系 + 没人依赖的项连到「结果」。
  const links = [
    ...plan.flatMap(m => [...new Set(m.depends_on || [])].filter(dep => ids.has(dep)).map(dep => ({ from: dep, to: m.id }))),
    ...plan.filter(m => !plan.some(other => (other.depends_on || []).includes(m.id))).map(m => ({ from: m.id, to: RESULT })),
  ]
  // 每列的位置：真节点和跨列连线经过的空位。
  const columns: string[][] = layers.map(layer => layer.map(m => m.id))
  const preds = new Map<string, string[]>()
  const chains = links.map((link, index) => {
    const chain = [link.from]
    for (let column = columnOf(link.from) + 1; column < columnOf(link.to); column++) {
      const slot = `\u0000${index}:${column}`
      columns[column].push(slot)
      chain.push(slot)
    }
    chain.push(link.to)
    for (let k = 1; k < chain.length; k++) { if (!preds.has(chain[k])) preds.set(chain[k], []); preds.get(chain[k])!.push(chain[k - 1]) }
    return { link, chain }
  })
  // 从左往右排：每列按来处的平均高度排，没有来处的保持原顺序。
  const offset = new Map<string, number>()
  columns.forEach((column, c) => {
    if (c > 0) {
      const weight = (id: string, original: number) => {
        const known = (preds.get(id) || []).filter(p => offset.has(p)).map(p => offset.get(p)!)
        return known.length ? known.reduce((a, b) => a + b, 0) / known.length : original - (column.length - 1) / 2
      }
      const keyed = column.map((id, i) => ({ id, i, w: weight(id, i) }))
      keyed.sort((a, b) => a.w - b.w || a.i - b.i)
      columns[c] = column = keyed.map(item => item.id)
    }
    column.forEach((id, row) => offset.set(id, row - (column.length - 1) / 2))
  })
  const rows = Math.max(1, ...columns.map(column => column.length))
  // 上面只留节点和进度环的位置，下面多留一行标签；有派给成员的项再多留一行写谁在做。
  const height = 30 + (rows - 1) * ROW + 46 + (plan.some(m => m.delegation) ? 14 : 0)
  const mid = (height - (plan.some(m => m.delegation) ? 14 : 0)) / 2
  const widest = (layer: Milestone[] = []) => Math.max(RING * 2, ...layer.map(m => Math.max(labelWidth(shorten(nodeName(m), LABEL_MAX)), labelWidth(memberLine(m)) * 0.88)))
  const col = Math.max(COL, ...layers.map(layer => widest(layer) + 24))
  const x0 = Math.max(X0, widest(layers[0]) / 2 + 4)
  const resultX = x0 + resultColumn * col
  const point = (id: string): Point => id === RESULT ? { x: resultX, y: mid } : { x: x0 + columnOf(id) * col, y: mid + (offset.get(id) || 0) * ROW }
  const slotPoint = (id: string, column: number): Point => ({ x: x0 + column * col, y: mid + (offset.get(id) || 0) * ROW })
  const placed = new Map<string, Placed>()
  for (const m of plan) placed.set(m.id, { m, ...point(m.id), state: nodeState(m) })
  const edges: Edge[] = chains.map(({ link, chain }) => ({
    key: `${link.from}->${link.to === RESULT ? 'result' : link.to}`,
    from: placed.get(link.from)!,
    points: chain.slice(1).map((id, k) => k < chain.length - 2 ? slotPoint(id, columnOf(link.from) + k + 1) : point(id)),
  }))
  return { placed, edges, layers, height, mid, resultX, width: resultX + X0 + 10 }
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

// 某一项开始做的时间：Agent 把它标成 in_progress 时 Milo 记的 item_started 事件（旧记录里是 step）；没有就不显示用时。
const isStart = (event: TaskEvent) => (event.kind === 'item_started' || event.kind === 'step') && !!event.node_id
function startedAt(events: TaskEvent[], nodeID: string) {
  return timeOf([...events].reverse().find(event => isStart(event) && event.node_id === nodeID))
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
  // 派给成员的项：子步骤取成员子任务自己的清单，节点下面写是谁在做。自己做的项：子步骤取标了它的待办。
  const { plan, todos, movedAt } = useMemo(() => {
    const base: Item[] = (task.plan || []).map(m => m.delegation?.steps && !m.steps ? { ...m, steps: m.delegation.steps } : m)
    const { todos, movedAt } = turnTodos(task.events, base.map(m => m.id))
    let items: Item[] = base.map(m => {
      const own = todos.filter(todo => todo.items.length === 1 && todo.items[0] === m.id)
      const status = nodeStatus(m)
      if (!own.length || m.delegation || (status !== 'pending' && status !== 'in_progress')) return m
      // 有标了这一项的待办就以待办为准：Agent 在 task.json 里写的 steps 常常只写一次、之后不更新（实测 Codex 一直停在 0/3）。
      const done = own.filter(todo => todo.status === 'completed').length
      const next: Item = { ...m, steps: { total: own.length, done } }
      if (status === 'pending' && own.some(todo => todo.status !== 'pending')) { next.status = 'in_progress'; next.inferred = 'todo' }
      if (nodeStatus(next) === 'in_progress' && done === own.length) next.review = true
      return next
    })
    // Agent 没报：这一轮在跑、清单已定、没有哪一项在做也没有在等人，就推测第一个依赖都做完的项在做。
    const busy = items.some(m => nodeStatus(m) === 'in_progress' || nodeStatus(m) === 'blocked' || memberRunning(m) || memberWaiting(m))
    if (active && task.plan_state !== 'proposed' && !busy) {
      const ids = new Set(items.map(m => m.id))
      const finished = new Set(items.filter(m => ['completed', 'not_applicable'].includes(nodeStatus(m))).map(m => m.id))
      const index = items.findIndex(m => nodeStatus(m) === 'pending' && !m.delegation && (m.depends_on || []).every(dep => finished.has(dep) || !ids.has(dep)))
      if (index >= 0) items = items.map((m, i) => i === index ? { ...m, status: 'in_progress', inferred: 'guess' } : m)
    }
    return { plan: items, todos, movedAt }
  }, [task.plan, task.events, task.plan_state, active])
  // 最近一轮：在跑的时候是任务当前这一轮（哪怕这一轮还没加清单项，也不再拿上一轮的几分之几充数），
  // 停下以后是清单里最大的轮次；以前各轮里做完（或不做了）的收起来，没做完的留在图里。
  // 轮次都换算成从任务第一条消息数起的序号：后端把每一轮的开始时间给过来（round_starts，老记录也有），
  // 记在清单项和文件上的 round 是从开始计数那一刻数起的，要加上之前已有的轮数；没记的清单项按它开始做的那一轮（item_rounds）。
  const roundTotal = task.round_starts?.length ?? task.rounds ?? 0
  const roundShift = task.round_starts ? Math.max(0, task.round_starts.length - (task.rounds || 0)) : 0
  const planRound = useMemo(() => new Map(plan.map(m => [m.id, m.round ? m.round + roundShift : task.item_rounds?.[m.id] ?? 0])), [plan, roundShift, task.item_rounds])
  const { shown, past, latest } = useMemo(() => {
    const listed = Math.max(0, ...planRound.values())
    const latest = active ? Math.max(listed, roundTotal) : listed
    const old = (m: Item) => planRound.get(m.id)! < latest && ['completed', 'not_applicable'].includes(nodeStatus(m))
    return { shown: plan.filter(m => !old(m)), past: plan.filter(old), latest }
  }, [plan, planRound, active, roundTotal])
  const graph = useMemo(() => layout(shown), [shown])
  // 以前各轮：一轮一张卡片，从旧到新。
  const pastGraphs = useMemo(() => [...new Set(past.map(m => planRound.get(m.id)!))].sort((a, b) => a - b).map(round => ({ round, graph: layout(past.filter(m => planRound.get(m.id) === round)) })), [past, planRound])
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
  // 在看第几张卡片（空 = 最新一张）；dir 是刚才往哪边翻的，新卡片从那一边进来。
  const [page, setPage] = useState<number>()
  const [dir, setDir] = useState(1)
  const card = useRef<HTMLElement>(null)
  const resultsButton = useRef<HTMLButtonElement>(null)
  // 鼠标移出后留 200ms 宽限再收起，经过边缘时不会闪一下。
  const leaveTimer = useRef<number | undefined>(undefined)
  // 停在切换轮次的上下按钮上不展开：翻轮次只换岛上的标题和计数，要看详情再点岛或停到别处。
  const onSwitch = (target: EventTarget) => !!(target as Element).closest?.('.progress-graph-switch')
  const enter = (target: EventTarget) => { window.clearTimeout(leaveTimer.current); if (!onSwitch(target)) setHovered(true) }
  const leave = () => { window.clearTimeout(leaveTimer.current); leaveTimer.current = window.setTimeout(() => { if (artifactPreviewOpen()) return; setHovered(false); setTip(undefined) }, 200) }
  // 结果是不是点「结果」钉开的：只有这样再点「结果」才收起；悬停换成结果、或切了轮次以后点它，是要看结果。
  const resultsClicked = useRef(false)
  const collapse = () => { window.clearTimeout(leaveTimer.current); resultsClicked.current = false; setPinned(false); setHovered(false); setTip(undefined) }
  useEffect(() => () => window.clearTimeout(leaveTimer.current), [])
  const open = pinned || hovered
  // 收起后下次再展开从进度图开始。
  useEffect(() => { if (!open) setView('graph') }, [open])
  // 展开着的时候：点外面或按 Esc 收起；Esc 顺带把焦点从岛上拿走，不留焦点框。
  useEffect(() => {
    if (!open) return
    const close = (event: MouseEvent) => { if (!card.current?.contains(event.target as Node) && !insideArtifactPreview(event.target)) collapse() }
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
  const progressAt = lastProgress(task.events)
  const quiet = active && progressAt ? now - progressAt : 0
  // 预计一项要多久：本任务里已完成项从开始到下一项开始的平均间隔；没有可参考的按 5 分钟，最少 1 分钟。
  const expected = (() => {
    const steps = task.events.filter(isStart).map(event => ({ id: event.node_id!, at: Date.parse(event.time) })).filter(step => Number.isFinite(step.at))
    const spans = steps.map((step, index) => ({ id: step.id, span: (steps[index + 1]?.at ?? lastTerminal ?? NaN) - step.at })).filter(item => Number.isFinite(item.span) && item.span > 0 && nodeState(plan.find(m => m.id === item.id) || plan[0]) === 'done')
    const average = spans.length ? spans.reduce((sum, item) => sum + item.span, 0) / spans.length : 5 * 60000
    return Math.max(60000, average)
  })()
  // 在做的那一项的进度环：有子步骤按子步骤，没有就按用时估算，1 倍预计用时走到 63%，2 倍到 86%，封顶 92%。
  // 一项开始的时间：Agent 标开始时 Milo 记的，没有就取它的待办第一次动起来的时间。
  const begunAt = (id: string) => startedAt(task.events, id) ?? movedAt.get(id)
  const timeRing = (node: Placed) => {
    const begun = (node.m.delegation ? Date.parse(node.m.delegation.started_at) || undefined : undefined) ?? begunAt(node.m.id) ?? started
    const spent = Math.max(0, now - (begun || now))
    return Math.min(0.92, 1 - Math.exp(-spent / expected))
  }
  const text = (cn: string, en: string) => zh ? cn : en
  const fraction = (m: Milestone) => m.steps && m.steps.total > 0 ? `${m.steps.done}/${m.steps.total}` : ''
  // 现在在做的那条待办（不管标了哪项）：头部写它，让人知道具体在干什么。
  const doing = active ? todos.find(todo => todo.status === 'in_progress') : undefined
  const doingFor = (id: string) => todos.find(todo => todo.status === 'in_progress' && todo.items.length === 1 && todo.items[0] === id)
  const todoDone = todos.filter(todo => todo.status === 'completed').length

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
    // 清单还没写，但 Agent 列了自己的待办：按待办报进度，写正在做的那条。
    const progress = active && todos.length ? [`${todoDone}/${todos.length}`, doing ? shorten(doing.text, 28) : ''] : [active ? (steps ? text(`第 ${steps} 步`, `step ${steps}`) : text('还没列清单', 'no list yet')) : steps ? text(`共 ${steps} 步`, `${steps} steps`) : '']
    meta = [...progress, active && progressAt ? agoText(quiet, zh) : ''].filter(Boolean).join(' · ')
    stale = active && quiet >= 60000
  }
  else if (task.plan_state === 'proposed') { title = text('等你确认清单', 'Waiting for you to confirm the list'); meta = text('在下面的输入框里点开始', 'Confirm in the composer below') }
  else if ((task.pending_questions || 0) > 0 || (task.pending_permissions || 0) > 0) { title = text('等你回答', 'Waiting for your answer'); meta = text('在下面的输入框里', 'In the composer below') }
  else if (running.length && (active || running.some(node => memberRunning(node.m)))) {
    // 群主自己在做，或者成员在做：都算在做。成员做的那项写“谁 到 3/5”。只是推测的（Agent 还没报）写“推测在做”。
    const names = running.map(node => nodeName(node.m))
    title = running.every(node => node.m.inferred === 'guess') ? text(`推测在做：${names.join('、')}`, `Probably working on: ${names.join(', ')}`) : text(`在做：${names.join('、')}`, `Working on: ${names.join(', ')}`)
    const parts = [running.length > 1 ? text(`${running.length} 项同时做`, `${running.length} in parallel`) : '', ...running.map(node => node.m.review ? text('做完，待验收', 'done, checking') : fraction(node.m) ? (running.length > 1 || node.m.delegation ? `${node.m.delegation ? node.m.delegation.name : shorten(nodeName(node.m), 6)} ${text('到', 'at')} ${fraction(node.m)}` : text(`${fraction(node.m)} 子步骤`, `${fraction(node.m)} steps`)) : ''), doing ? shorten(doing.text, 28) : '', active && progressAt ? agoText(quiet, zh) : '']
    meta = parts.filter(Boolean).join(' · ')
    stale = active && quiet >= 60000
  } else if (active) { title = allDone ? text('收尾中', 'Wrapping up') : text('正在开始', 'Starting'); meta = progressAt ? agoText(quiet, zh) : ''; stale = quiet >= 60000 }
  else if (waiting.length) {
    title = text(`等你：${waiting.map(node => nodeName(node.m)).join('、')}`, `Waiting for you: ${waiting.map(node => nodeName(node.m)).join(', ')}`)
    const first = waiting[0].m
    // 成员停在等用户的地方：写明是谁在等；停了就写停了。
    meta = first.delegation ? (first.delegation.state === 'waiting_user' ? text(`${first.delegation.name}在等你`, `${first.delegation.name} needs you`) : text(`${first.delegation.name}停了${first.delegation.reason ? `：${first.delegation.reason}` : ''}`, `${first.delegation.name} stopped${first.delegation.reason ? `: ${first.delegation.reason}` : ''}`)) : nodeResult(first.result).needsYou || text('在下面的输入框里回复', 'Reply in the composer below')
  }
  else if (allDone) { title = text('做好了', 'Done'); meta = past.length ? text(`本轮 ${nodes.length} 项都完成`, `All ${nodes.length} items this round finished`) : text(`${nodes.length} 项都完成`, `All ${nodes.length} items finished`) }
  else { title = text('已暂停', 'Paused'); meta = text(`还有 ${nodes.length - done} 项`, `${nodes.length - done} items left`) }

  const resultDone = allDone && nodes.length > 0
  const tone = active || running.some(node => memberRunning(node.m)) ? 'active' : waiting.length || task.plan_state === 'proposed' || (task.pending_questions || 0) > 0 ? 'wait' : (nodes.length && allDone) || emptyDone ? 'done' : 'idle'
  const describe = (node: Placed) => {
    const name = nodeName(node.m), result = nodeResult(node.m.result), member = node.m.delegation
    const begun = member ? (timeOf({ time: member.started_at } as TaskEvent) ?? begunAt(node.m.id)) : begunAt(node.m.id)
    const who = member ? [member.name] : []
    if (node.state === 'active' && node.m.inferred === 'guess') return [name, text('Agent 还没标，按顺序推测在做这一项', 'not marked yet; inferred from the order')].join(' · ')
    if (node.state === 'active') return [name, ...who, fraction(node.m) ? text(`${fraction(node.m)} 子步骤`, `${fraction(node.m)} steps`) : '', node.m.review ? text('做完了，待验收', 'done, being checked') : member?.state === 'finished' ? text('做完了，等群主验收', 'done, awaiting the owner') : begun ? text(`在做 ${durationText(now - begun, zh)}`, `working ${durationText(now - begun, zh)}`) : text('在做', 'working'), doingFor(node.m.id) ? shorten(doingFor(node.m.id)!.text, 40) : '', member ? text('点开看它的过程', 'click to open its work') : ''].filter(Boolean).join(' · ')
    if (node.state === 'done') return [name, ...who, result.delivered ? shorten(result.delivered, 60) : text('做好了', 'done')].join(' · ')
    if (node.state === 'wait') return [name, ...who, member && member.state !== 'waiting_user' ? text(`停了${member.reason ? `：${shorten(member.reason, 40)}` : ''}`, `stopped${member.reason ? `: ${shorten(member.reason, 40)}` : ''}`) : result.needsYou ? shorten(result.needsYou, 60) : text('等你', 'waiting for you'), member ? text('点开看它的过程', 'click to open its work') : ''].filter(Boolean).join(' · ')
    if (node.state === 'dropped') return `${name} · ${text('不做了', 'dropped')}`
    return `${name} · ${text('排队', 'queued')}${node.m.outcome ? ` · ${shorten(node.m.outcome, 60)}` : ''}`
  }
  // 连线逐段画平滑 S 形：起点在节点（或进度环）右边，经过空位时水平穿过，终点在目标节点左边。
  const edge = ({ key, from, points }: { key: string; from: Placed; points: { x: number; y: number }[] }) => {
    let x = from.x + (from.state === 'active' ? RING + 2 : R), y = from.y, d = `M${x} ${y}`
    points.forEach((p, k) => {
      const xEnd = k === points.length - 1 ? p.x - R : p.x, bend = Math.min(56, (xEnd - x) / 2)
      d += ` C${x + bend} ${y} ${xEnd - bend} ${p.y} ${xEnd} ${p.y}`
      x = xEnd; y = p.y
    })
    return <path key={key} className={`edge${from.state === 'done' ? ' is-done' : ''}`} d={d} />
  }
  const circumference = 2 * Math.PI * RING
  const resultTip = resultDone ? text(`结果 · ${outputs.length} 个交付物`, `Results · ${outputs.length} deliverables`) : text('结果 · 全部做完后点亮', 'Results · lights up when everything is done')
  // 没悬停时说明栏写当前最要紧的那一项，悬停哪个节点就换成哪个。
  const liveCaption = (!nodes.length && past.length ? (todos.length ? text('没加新清单项，这是 Agent 列的步骤', 'No new items this round; these are the agent’s own steps') : text('这一轮没加新清单项，过程在下面', 'No new items this round; the work is below')) : !nodes.length ? (todos.length ? text('清单还没写出来，这是 Agent 自己列的步骤', 'No list yet; these are the agent’s own steps') : text('清单还没写出来，过程在下面', 'No list yet; the work is below')) : running.length ? describe(running[0]) : waiting.length ? describe(waiting[0]) : allDone ? resultTip : nodes.find(node => node.state === 'queued') ? describe(nodes.find(node => node.state === 'queued')!) : '')
  const todoList = !nodes.length && todos.length > 0
  // 每一轮用户说了什么只在事件齐全时写（事件可能只载入了后一段，对不上就只写第几轮）。
  const roundStarts = task.events.filter(event => (event.kind === 'user' || event.kind === 'scheduled') && event.origin?.kind !== 'system' && event.origin?.kind !== 'member')
  // 轮次从后往前对：最后一条开头的消息就是任务当前这一轮。事件只载入了后一段、或轮次是后来才开始记的（更早的消息没有编号），都对得上。
  const roundOffset = roundTotal - roundStarts.length
  const roundAsk = (round: number) => round > 0 ? (roundStarts[round - 1 - roundOffset]?.text || '').split(/\r?\n/)[0].trim() : ''
  // 一版文件属于哪一轮：归档时记了就用记的；旧记录按归档时间落在哪一轮算，时间对不上才跟它的清单项走。
  const roundAt = (time: string) => {
    const at = Date.parse(time)
    if (!Number.isFinite(at)) return undefined
    if (task.round_starts) return task.round_starts.reduce((found, start, i) => at >= Date.parse(start) ? i + 1 : found, 0)
    // 后端没给各轮的时间（旧版后端）：按已载入的消息从后往前对。
    const found = roundStarts.reduce((last, event, i) => at >= Date.parse(event.time) ? i : last, -1)
    if (!roundTotal) return undefined
    return found >= 0 ? Math.max(0, roundOffset + found + 1) : roundOffset <= 0 ? 0 : undefined
  }
  const artifacts = new Map((task.artifacts || []).map(artifact => [artifact.id, artifact]))
  // 一个文件产出能打开的各版，带上各自的轮次；最近一轮之后归档的也算在当前这一轮。
  const fileVersions = (output: TaskOutput) => {
    const own = output.artifact_id ? artifacts.get(output.artifact_id) : undefined
    const list = output.versions?.length ? output.versions : own ? [{ artifact_id: own.id, size: own.size, created_at: own.created_at, round: own.round }] : []
    return list.filter(version => artifacts.has(version.artifact_id)).map((version, i) => ({ version, number: i + 1, round: Math.min(latest, (version.round ? version.round + roundShift : undefined) ?? roundAt(version.created_at) ?? planRound.get(output.node_id || '') ?? 0) }))
  }
  // 卡片：以前各批清单 + 当前这一张（最后一张）。
  const cards = [...pastGraphs.map(item => ({ ...item, current: false })), { round: latest, graph, current: true }]
  // 某一轮落在哪张卡片：不晚于它的最后一张（没加清单项的轮次并进前一张）；比第一张还早的归第一张。
  const cardRound = (round: number) => cards.reduce((found, item) => item.round <= round ? item.round : found, cards[0].round)
  // 一张卡片之后、下一张之前，用户又发了几条没加清单项的消息。
  const followUps = (i: number) => cards[i].round > 0 ? Math.max(0, (i < cards.length - 1 ? cards[i + 1].round : (roundTotal || latest) + 1) - cards[i].round - 1) : 0
  const index = Math.max(0, Math.min(page ?? cards.length - 1, cards.length - 1))
  // 新一轮开始（卡片变多）时回到最新那一张。
  const cardCount = useRef(cards.length)
  useEffect(() => { if (cards.length !== cardCount.current) { cardCount.current = cards.length; setPage(undefined) } }, [cards.length])
  const shownCard = cards[index]
  // 某一张卡片交付的结果：文件是这一批（连同后续修改）归档的版本，这期间改过不止一版才带版本列表（可预览、删除）；
  // 链接和预览跟它的清单项走。当前这一张只列这一批的：这一批里归档过的文件（列最新版）和图里这些项的产出；
  // 以前各批交付、这一批没再动过的结果只在它们那一张里。认不出属于哪一项的链接放在当前这一张。
  const shownIDs = new Set(shown.map(m => m.id))
  const outputsOf = (round: number, current: boolean): TaskOutput[] => outputs.flatMap(output => {
    const node = output.node_id || '', itemRound = planRound.get(node)
    const ownsItem = current ? shownIDs.has(node) : itemRound !== undefined && cardRound(itemRound) === round
    if (output.type !== 'file') return ownsItem || (current && itemRound === undefined) ? [output] : []
    const all = fileVersions(output), mine = all.filter(item => cardRound(item.round) === round), last = mine.at(-1)
    const versions = mine.length > 1 ? mine.map(item => item.version) : undefined
    if (current) return mine.length || ownsItem || !all.length ? [{ ...output, versions }] : []
    if (!last) return []
    return [{ ...output, artifact_id: last.version.artifact_id, size: last.version.size, versions, reason: all.length > 1 ? text(`第 ${last.number} 版`, `Version ${last.number}`) : output.reason }]
  })
  const cardOutputs = outputsOf(shownCard.round, shownCard.current)
  // 看结果时翻到哪一张都还是看结果：那一张没有新交付的就写明没有，不换成流程图。
  const showingResults = view === 'results' && (cardOutputs.length > 0 || cards.length > 1)
  // 翻到另一张卡片，在看图就还是看图，在看结果就还是看结果。
  const flip = (step: number) => {
    const next = Math.max(0, Math.min(index + step, cards.length - 1))
    if (next === index) return
    setDir(step); setPage(next === cards.length - 1 ? undefined : next); setTip(undefined); resultsClicked.current = false
    // 没钉开时翻轮次不展开详情（路过岛时被悬停展开的也收起）；已经点开着的照常换内容。
    if (!pinned) setHovered(false)
  }
  // 卡片按先后编号（不是消息的序号）；没有轮次记录的旧清单叫「更早」。
  const cardName = shownCard.current && cards.length > 1 ? text('本轮', 'This round') : shownCard.round ? text(`第 ${index + 1 - (cards[0].round ? 0 : 1)} 轮`, `Round ${index + 1 - (cards[0].round ? 0 : 1)}`) : text('更早', 'Earlier')
  const later = followUps(index)
  const laterText = later ? text(`含 ${later} 条后续消息`, `+${later} follow-ups`) : ''
  const caption = tip ?? (shownCard.current ? liveCaption : [text(`${cardName} · ${shownCard.graph.placed.size} 项都做完了`, `${cardName} · all ${shownCard.graph.placed.size} items finished`), roundAsk(shownCard.round) ? `「${shorten(roundAsk(shownCard.round), 40)}」` : ''].filter(Boolean).join(' · '))
  const openResults = () => { if (cardOutputs.length || cards.length > 1) { setView('results'); setPinned(true) } }
  const toggle = () => { if (pinned) collapse(); else setPinned(true) }
  // 停在「结果」上换成交付物；只有停到标题那一段才换回进度图。掠过岛的空白边和右侧用时不切换，
  // 否则从「结果」往下移到清单时会途经岛的下边沿，清单还没够到就被换掉。
  const hoverHead = (target: EventTarget) => {
    const node = target as Element
    if ((cardOutputs.length || cards.length > 1) && resultsButton.current?.contains(node)) setView('results')
    else if (view === 'results' && node.closest?.('.progress-graph-dot, .progress-graph-title, .progress-graph-meta')) setView('graph')
  }
  // 画一张图。lit：这张图的「结果」是否点亮（以前各轮都做完了，一律点亮）；round：以前某一轮的图，它的「结果」点开是那一轮交付的。
  const drawGraph = (g: ReturnType<typeof layout>, lit: boolean, round?: number) => {
    const items = [...g.placed.values()], finished = items.filter(node => node.state === 'done' || node.state === 'dropped').length
    const delivered = round === undefined ? outputs.length : outputsOf(round, false).length
    const tipOfResult = round === undefined ? resultTip : delivered ? text(`结果 · 这一轮交付了 ${delivered} 个`, `Results · ${delivered} delivered this round`) : text('结果 · 这一轮没有登记交付物', 'Results · nothing registered this round')
    const showResults = round === undefined ? openResults : delivered ? () => { setView('results'); setPinned(true) } : undefined
    return <svg viewBox={`0 0 ${g.width} ${g.height}`} style={{ '--graph-w': g.width } as CSSProperties} preserveAspectRatio="xMidYMid meet" role="img" aria-label={text(`${finished} / ${items.length} 项完成`, `${finished} of ${items.length} done`)} onMouseLeave={() => setTip(undefined)}>
      {g.edges.map(edge)}
      {items.map(node => {
        const steps = node.m.steps, counted = steps && steps.total > 0
        const ring = counted ? Math.max(0, Math.min(1, steps.done / steps.total)) : node.state === 'active' ? timeRing(node) : 0
        const member = node.m.delegation, child = member?.task_id && openTask ? member.task_id : ''
        return <g key={node.m.id} className={`pnode is-${node.state}${node.m.inferred === 'guess' ? ' is-guess' : ''}${node.m.review ? ' is-review' : ''}${child ? ' is-clickable' : ''}`} transform={`translate(${node.x} ${node.y})`} onMouseEnter={() => setTip(describe(node))} onMouseLeave={() => setTip(undefined)} onClick={child ? () => openTask!(child) : undefined} role={child ? 'link' : undefined} aria-label={child ? text(`打开 ${member!.name} 做「${nodeName(node.m)}」的过程`, `Open ${member!.name}'s work on “${nodeName(node.m)}”`) : undefined}>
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
      <g className={`pnode is-result${lit ? ' is-done' : ''}${delivered ? ' is-clickable' : ''}`} transform={`translate(${g.resultX} ${g.mid})`} onMouseEnter={() => setTip(tipOfResult)} onMouseLeave={() => setTip(undefined)} onClick={showResults}>
        <circle className={`node is-result${lit ? ' is-done' : ''}`} r={R} />
        {lit && <path className="check" d="M-5 0 l3.5 3.5 l6.5 -7" />}
        <text className="lbl" y={RING + 16} textAnchor="middle">{text('结果', 'Result')}</text>
        <circle className="hit" r={RING + 6} />
      </g>
    </svg>
  }
  // 当前这一轮：有清单项画图；还没有清单项但 Agent 列了待办就列待办。
  const currentRound = todoList
    ? <ol className="progress-graph-todos" aria-label={text('Agent 列的步骤', 'Agent’s steps')}>{todos.map((todo, index) => <li key={index} className={`is-${todo.status}`}>{todo.text}</li>)}</ol>
    : drawGraph(graph, resultDone)
  // 岛上显示的是选中的那一轮：以前的轮次都做完了，标题写第几轮，说明写那一轮用户说了什么。
  const viewingPast = !shownCard.current
  const pastCount = shownCard.graph.placed.size
  const headTitle = viewingPast ? text(`${cardName} · 做好了`, `${cardName} · done`) : title
  const headMeta = viewingPast ? [shorten(roundAsk(shownCard.round), 28), laterText].filter(Boolean).join(' · ') : meta
  const headCount = viewingPast ? (pastCount ? `${pastCount}/${pastCount}` : '') : nodes.length ? `${cards.length > 1 ? text('本轮 ', 'This round ') : ''}${done}/${nodes.length}` : ''
  const headTone = viewingPast ? 'done' : tone
  const headResultsDone = viewingPast || resultDone
  const showResultsPill = outputs.length > 0 || cards.length > 1
  return <section ref={card} className={`progress-graph is-${headTone}${open ? ' is-open' : ''}`} aria-label={text('任务进度', 'Task progress')} onMouseEnter={event => enter(event.target)} onMouseMove={event => { if (!hovered) enter(event.target) }} onMouseLeave={leave}>
    <div className="progress-graph-head" role="button" tabIndex={0} aria-expanded={open} onMouseOver={event => hoverHead(event.target)} onClick={event => { toggle(); if (event.detail > 0) event.currentTarget.blur() }} onKeyDown={event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); toggle() } }}>
      <span className="progress-graph-dot" aria-hidden="true" />
      <span className="progress-graph-title" role="status">{headTitle}</span>
      {headMeta && <span className={`progress-graph-meta${stale && !viewingPast ? ' is-stale' : ''}`}>{headMeta}</span>}
      <span className="progress-graph-right">
        {headCount && <span>{headCount}</span>}
        {showResultsPill && <button ref={resultsButton} type="button" className={`progress-graph-results${headResultsDone ? ' is-done' : ''}${cardOutputs.length ? '' : ' is-empty'}`} aria-expanded={open && showingResults} aria-label={text(`${cardName}的结果 · ${cardOutputs.length} 个`, `${cardName} results · ${cardOutputs.length}`)} onClick={event => { event.stopPropagation(); if (pinned && showingResults && resultsClicked.current) collapse(); else { openResults(); resultsClicked.current = true } }}>{text('结果', 'Results')}<span className="count">{cardOutputs.length}</span></button>}
        {cards.length > 1 && <span className="progress-graph-switch" role="group" aria-label={text(`切换轮次，现在是第 ${index + 1} 张，共 ${cards.length} 张`, `Switch rounds, ${index + 1} of ${cards.length}`)} onClick={event => event.stopPropagation()} onKeyDown={event => { if (event.key === 'Enter' || event.key === ' ') event.stopPropagation() }}>
          <button type="button" disabled={index === 0} onClick={() => flip(-1)} aria-label={text('上一轮', 'Previous round')} title={text('上一轮', 'Previous round')}><ChevronUp size={14} aria-hidden="true" /></button>
          <span className="progress-graph-switch-count" aria-live="polite">{index + 1}/{cards.length}</span>
          <button type="button" disabled={index === cards.length - 1} onClick={() => flip(1)} aria-label={text('下一轮', 'Next round')} title={text('下一轮', 'Next round')}><ChevronDown size={14} aria-hidden="true" /></button>
        </span>}
      </span>
    </div>
    <div className="progress-graph-body"><div className={showingResults ? 'is-results' : undefined}>
    {showingResults ? <TaskOutputList key={index} task={task} outputs={cardOutputs} zh={zh} empty={<p className="progress-graph-empty">{text(`${cardName}没有交付结果`, `No results in ${cardName.toLowerCase()}`)}</p>} /> : <>
    <div key={index} className="progress-graph-card" style={{ '--dir': dir } as CSSProperties}>
      {shownCard.current ? currentRound : drawGraph(shownCard.graph, true, shownCard.round)}
    </div>
    <p className="progress-graph-caption" aria-live="polite">{caption}</p>
    </>}
    </div></div>
  </section>
}
