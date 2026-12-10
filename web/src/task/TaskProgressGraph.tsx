import { useEffect, useMemo, useRef, useState, type CSSProperties } from 'react'
import type { Milestone, Task, TaskEvent, TaskOutput } from './model'
import { nodeResult, nodeStatus } from './TaskProgress'
import { artifactPreviewOpen, insideArtifactPreview, TaskOutputList } from './TaskArtifacts'
import { fallbackName } from './ModelSelector'
import { ChevronDown, ChevronUp } from 'lucide-react'
import { eventGraphItems, eventOfRound, groupEvents, inOrder, itemFinished, setAside } from './progressEvents'
import './progress-graph.css'

// 任务标题那一行的进度岛：收起是一颗药丸（哪件事、现在怎样、几个结果），悬停或点一下展开成浮层里的卡片。
// 一件事一张卡片，从开始到做完都是同一张：清单每项一个节点的流程图（按 depends_on 分层连线，没有依赖的并排）。现状写在岛上，文件从「结果」进，卡片里不再重复（用户 12-08 定的）。
// 在做的节点带子进度环和分数，标签只写名字（状态看颜色），最右是「结果」。悬停节点时岛上那句现状换成节点的说明，不用浮动提示。
// 点「结果」药丸或「结果」节点，同一个浮层换成交付物清单，两者不会同时出现。
// 进度由 Milo 从事件推算，不信 Agent 口述；交付物只从「结果」进。
// Agent 用自带待办随做随勾时（todos 事件），每条开头的「[id]」说明它属于清单哪一项：只属于一项的算成那一项的子步骤，
// 那一项还没标开始就当它在做，全勾完了显示「做完，待验收」；跨项和没标的只用来写“现在在做什么”。
// 这一轮在跑却没有哪一项在做时（Agent 没报），按顺序推测第一个能开始的项在做，用灰色画，Agent 一报就换成真的。
// 卡片按事件分，不按对话轮次（怎么归见 progressEvents.ts）：接着聊同一件事还是那一张，用户要的东西换了才有新的一张。
// 岛上结果右边的上下按钮切换事件（手机上下滑，见 PhoneWorkspace），标题、现状、结果数、图和结果一起换；没有页码，也没有历史列表（用户 12-07 定的）。
// 默认是最近有进展的那件，用户发了新消息或换了一件事就回到它。
// 一份文件只算在最后改它的那件事里，不会跟着往后累加。翻篇的「等你」留在自己那件事里，可以点「不做了」关掉，关掉的和排队的节点右上角能恢复、关掉。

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

const COL = 96, GAP = 40, ROW = 64, X0 = 30, R = 12, RING = 18, LABEL_MAX = 12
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
const RESULT = '\u0000result', PLACEHOLDER = '\u0000now'
type Point = { x: number; y: number }
// left、right 是这一段两头那两列名字的半宽。
type Edge = { key: string; from: Placed; points: (Point & { left: number; right: number })[] }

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
  // 每列按自己最长的名字占宽，列和列的名字之间留 GAP 给连线拐弯：线只在这段空里上下走，不压到名字。
  const half = [...layers.map(layer => widest(layer) / 2), RING]
  const xs = [Math.max(X0, half[0] + 4)]
  for (let c = 1; c <= resultColumn; c++) xs[c] = xs[c - 1] + Math.max(COL, half[c - 1] + half[c] + GAP)
  const resultX = xs[resultColumn]
  const point = (id: string): Point => id === RESULT ? { x: resultX, y: mid } : { x: xs[columnOf(id)], y: mid + (offset.get(id) || 0) * ROW }
  const slotPoint = (id: string, column: number): Point => ({ x: xs[column], y: mid + (offset.get(id) || 0) * ROW })
  const placed = new Map<string, Placed>()
  for (const m of plan) placed.set(m.id, { m, ...point(m.id), state: nodeState(m) })
  const edges: Edge[] = chains.map(({ link, chain }) => ({
    key: `${link.from}->${link.to === RESULT ? 'result' : link.to}`,
    from: placed.get(link.from)!,
    points: chain.slice(1).map((id, k) => ({ ...(k < chain.length - 2 ? slotPoint(id, columnOf(link.from) + k + 1) : point(id)), left: half[columnOf(link.from) + k], right: half[columnOf(link.from) + k + 1] })),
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

export function TaskProgressGraph({ task, active, zh, openTask, changeItem }: { task: Task; active: boolean; zh: boolean; openTask?: (id: string) => void; changeItem?: (id: string, action: 'dismiss_item' | 'restore_item') => void }) {
  // 轮次都换算成从任务第一条消息数起的序号：后端把每一轮的开始时间给过来（round_starts，老记录也有），
  // 记在清单项和文件上的 round 是从开始计数那一刻数起的，要加上之前已有的轮数；没记的清单项按它开始做的那一轮（item_rounds）。
  const roundTotal = task.round_starts?.length ?? task.rounds ?? 0
  const roundShift = task.round_starts ? Math.max(0, task.round_starts.length - (task.rounds || 0)) : 0
  const { addedIn, activeIn } = useMemo(() => {
    const added = new Map((task.plan || []).map(m => [m.id, m.round ? m.round + roundShift : task.item_rounds?.[m.id] ?? 0]))
    const active = new Map((task.plan || []).map(m => [m.id, Math.max(added.get(m.id)!, m.touched ? m.touched + roundShift : 0)]))
    return { addedIn: (id: string) => added.get(id) ?? 0, activeIn: (id: string) => active.get(id) ?? 0 }
  }, [task.plan, roundShift, task.item_rounds])
  const aside = useMemo(() => setAside(task.plan || [], activeIn), [task.plan, activeIn])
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
    const busy = items.some(m => !aside.has(m.id) && (nodeStatus(m) === 'in_progress' || nodeStatus(m) === 'blocked' || memberRunning(m) || memberWaiting(m)))
    if (active && task.plan_state !== 'proposed' && !busy) {
      const ids = new Set(items.map(m => m.id))
      const finished = new Set(items.filter(m => ['completed', 'not_applicable'].includes(nodeStatus(m))).map(m => m.id))
      const index = items.findIndex(m => nodeStatus(m) === 'pending' && !aside.has(m.id) && !m.delegation && (m.depends_on || []).every(dep => finished.has(dep) || !ids.has(dep)))
      if (index >= 0) items = items.map((m, i) => i === index ? { ...m, status: 'in_progress', inferred: 'guess' } : m)
    }
    return { plan: items, todos, movedAt }
  }, [task.plan, task.events, task.plan_state, active, aside])
  // 各件事的卡片，最近有进展的在最后，就是当前这件。
  const single = task.parent ? task.name?.trim() || '' : undefined
  // 图里只画这一次在做的（见 progressEvents.ts）。在跑但还没动到哪一项时放一个占位的节点，不拿上次做完的充数。
  const cards = useMemo(() => groupEvents(plan, addedIn, activeIn, single).map((event, i, all) => {
    const live = active && i === all.length - 1 && task.plan_state !== 'proposed'
    let items: Item[] = eventGraphItems(event, activeIn, live ? roundTotal : 0)
    if (live && event.round < roundTotal && !items.some(m => nodeState(m) === 'active')) items = [...items, { id: PLACEHOLDER, name: zh ? '处理中' : 'Working', status: 'in_progress', summary: '', evidence: [], inferred: 'todo' }]
    return { ...event, graph: layout(inOrder(items, id => id === PLACEHOLDER ? roundTotal : activeIn(id))) }
  }), [plan, addedIn, activeIn, single, active, roundTotal, task.plan_state, zh])
  const latestKey = cards.at(-1)?.key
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
  // 在看哪件事（空 = 当前这件）；dir 是刚才往哪边翻的，新卡片从那一边进来。
  const [page, setPage] = useState<string>()
  const [dir, setDir] = useState(1)
  // 用户又发了消息，或当前这件换了：回到当前这件，不停在以前那件上（否则在跑时岛上还写着以前的「做好了」）。
  useEffect(() => setPage(undefined), [roundTotal, latestKey, task.id])
  const card = useRef<HTMLElement>(null)
  const resultsButton = useRef<HTMLButtonElement>(null)
  // 鼠标移出后留 200ms 宽限再收起，经过边缘时不会闪一下。
  const leaveTimer = useRef<number | undefined>(undefined)
  // 停在切换事件的上下按钮上不展开：只换岛上的内容，要看详情再点岛或停到别处。
  const onSwitch = (target: EventTarget) => !!(target as Element).closest?.('.progress-graph-switch')
  const enter = (target: EventTarget) => { window.clearTimeout(leaveTimer.current); if (!onSwitch(target)) setHovered(true) }
  const leave = () => { window.clearTimeout(leaveTimer.current); leaveTimer.current = window.setTimeout(() => { if (artifactPreviewOpen()) return; setHovered(false); setTip(undefined) }, 200) }
  // 结果是不是点「结果」钉开的：只有这样再点「结果」才收起；悬停换成结果、或切了事件以后点它，是要看结果。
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

  const picked = page === undefined ? -1 : cards.findIndex(item => item.key === page)
  const index = picked < 0 ? cards.length - 1 : picked
  const current = cards.at(-1), shownCard = cards[index], viewingPast = index !== cards.length - 1
  const nodes = current ? [...current.graph.placed.values()] : []
  const running = nodes.filter(node => node.state === 'active')
  const waiting = nodes.filter(node => node.state === 'wait' && !aside.has(node.m.id))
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
  // 占位的「处理中」从这条消息开始跑的时候算，不从任务开头算，否则刚收到消息环就快满了。
  const begunAt = (id: string) => id === PLACEHOLDER ? timeOf([...task.events].reverse().find(event => event.kind === 'started')) : startedAt(task.events, id) ?? movedAt.get(id)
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
  else {
    // 标题是这件事的名字，后面那句说它现在怎样。
    title = current!.name
    const sentence = () => {
      if (task.plan_state === 'proposed') return text('等你在下面确认清单', 'Confirm the list in the composer below')
      if ((task.pending_questions || 0) > 0 || (task.pending_permissions || 0) > 0) return text('等你在下面回答', 'Waiting for your answer below')
      if (active || running.some(node => memberRunning(node.m))) {
        // 成员在做的写谁做到第几步；自己在做的写正在做的那条待办，没有就写在做的那一项。
        const members = running.filter(node => node.m.delegation).map(node => [node.m.delegation!.name, shorten(nodeName(node.m), 12), fraction(node.m)].filter(Boolean).join(' '))
        const own = doing ? doing.text : running.filter(node => !node.m.delegation && node.m.id !== PLACEHOLDER).map(node => nodeName(node.m)).join(text('、', ', '))
        return [...members, own || (members.length ? '' : active ? text('正在处理你说的', 'Working on your message') : '')].filter(Boolean).join(' · ')
      }
      if (waiting.length) {
        const first = waiting[0].m
        if (first.delegation) return first.delegation.state === 'waiting_user' ? text(`${first.delegation.name}在等你`, `${first.delegation.name} needs you`) : text(`${first.delegation.name}停了${first.delegation.reason ? `：${first.delegation.reason}` : ''}`, `${first.delegation.name} stopped${first.delegation.reason ? `: ${first.delegation.reason}` : ''}`)
        return nodeResult(first.result).needsYou || text(`等你：${nodeName(first)}`, `Waiting for you: ${nodeName(first)}`)
      }
      const left = current!.items.filter(m => !itemFinished(m) && !aside.has(m.id)).length
      if (left) return text(`停下了，还有 ${left} 项`, `Paused, ${left} left`)
      return current!.note
    }
    stale = active && quiet >= 60000
    meta = [sentence(), stale ? agoText(quiet, zh) : ''].filter(Boolean).join(' · ')
  }

  const busyNow = active || running.some(node => memberRunning(node.m))
  const toneOf = (card: typeof cards[number]) => card.items.some(m => nodeState(m) === 'wait') ? 'wait' : card.items.every(itemFinished) ? 'done' : 'idle'
  const tone = busyNow ? 'active' : (task.pending_questions || 0) > 0 || (task.pending_permissions || 0) > 0 || task.plan_state === 'proposed' || waiting.length ? 'wait' : current ? (toneOf(current) === 'wait' ? 'done' : toneOf(current)) : emptyDone ? 'done' : 'idle'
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
  // 连线逐段画：先水平走出自己这列的名字，在两列之间的空里拐弯，再水平走到目标。
  const edge = ({ key, from, points }: ReturnType<typeof layout>['edges'][number]) => {
    let column = from.x, y = from.y, d = `M${from.x + (from.state === 'active' ? RING + 2 : R)} ${y}`
    points.forEach((p, k) => {
      const start = column + p.left + 4, stop = p.x - p.right - 4, middle = (start + stop) / 2
      if (y !== p.y) d += ` H${start} C${middle} ${y} ${middle} ${p.y} ${stop} ${p.y}`
      d += ` H${k === points.length - 1 ? p.x - R : p.x}`
      column = p.x; y = p.y
    })
    return <path key={key} className={`edge${from.state === 'done' ? ' is-done' : ''}`} d={d} />
  }
  const circumference = 2 * Math.PI * RING
  const todoList = !nodes.length && todos.length > 0
  // 一版文件是第几轮归档的：记了就用记的；旧记录按归档时间落在哪一轮算。
  const roundStarts = task.round_starts || task.events.filter(event => (event.kind === 'user' || event.kind === 'scheduled') && event.origin?.kind !== 'system' && event.origin?.kind !== 'member').map(event => event.time)
  const roundOffset = roundTotal - roundStarts.length
  const roundAt = (time: string) => { const at = Date.parse(time); return Number.isFinite(at) ? roundStarts.reduce((found, start, i) => at >= Date.parse(start) ? Math.max(0, roundOffset + i + 1) : found, 0) : 0 }
  const artifacts = new Map((task.artifacts || []).map(artifact => [artifact.id, artifact]))
  const ownerOf = (node?: string) => cards.find(item => item.items.some(m => m.id === node))?.key
  // 一版文件属于哪件事：它挂的那一项就在那一轮有进展，跟那一项走；否则看那一轮在做哪件。
  const versionOwner = (output: TaskOutput, round: number) => output.node_id && ownerOf(output.node_id) && [addedIn(output.node_id), activeIn(output.node_id)].includes(round) ? ownerOf(output.node_id)! : eventOfRound(cards, round, addedIn, activeIn)
  // 某件事的结果：文件算在最后改它的那件事里，带上在这件事里改过的各版；链接和预览跟它的清单项走，认不出的放在当前这件。
  const outputsOf = (key?: string): TaskOutput[] => outputs.flatMap(output => {
    if (output.type !== 'file') return (ownerOf(output.node_id) ?? latestKey) === key ? [output] : []
    const own = output.artifact_id ? artifacts.get(output.artifact_id) : undefined
    const list = (output.versions?.length ? output.versions : own ? [{ artifact_id: own.id, size: own.size, created_at: own.created_at, round: own.round }] : []).filter(version => artifacts.has(version.artifact_id))
    const owners = list.map(version => versionOwner(output, version.round ? version.round + roundShift : roundAt(version.created_at)))
    if ((owners.at(-1) ?? ownerOf(output.node_id) ?? latestKey) !== key) return []
    const mine = list.filter((_, i) => owners[i] === key)
    return [{ ...output, versions: mine.length > 1 ? mine : undefined }]
  })
  const cardOutputs = outputsOf(shownCard?.key)
  // 看结果时切到哪件都还是看结果：那件没有就写明没有，不换成流程图。
  const showingResults = view === 'results' && (cardOutputs.length > 0 || cards.length > 1)
  // step -1 = 上一件（更早），1 = 下一件。在看图就还是看图，在看结果就还是看结果。
  const flip = (step: number) => {
    const next = cards[index + step]
    if (!next) return
    setDir(step); setPage(index + step === cards.length - 1 ? undefined : next.key); setTip(undefined); resultsClicked.current = false
    // 没钉开时切换不展开详情（路过岛时被悬停展开的也收起）；已经点开着的照常换内容。
    if (!pinned) setHovered(false)
  }
  const headTitle = viewingPast ? shownCard.name : title
  const headMeta = (shownCard && tip) || (viewingPast ? shownCard.note : meta)
  const headTone = viewingPast ? toneOf(shownCard) : tone
  // 还在做就不点亮：接着聊的时候「结果」先熄灭，这次做完再亮。
  const lit = !!shownCard && shownCard.items.every(itemFinished) && (viewingPast || !busyNow)
  const emptyCaption = todos.length ? text('清单还没写出来，这是 Agent 自己列的步骤', 'No list yet; these are the agent’s own steps') : text('清单还没写出来，过程在下面', 'No list yet; the work is below')
  const canShowResults = cardOutputs.length > 0 || cards.length > 1
  const openResults = () => { if (canShowResults) { setView('results'); setPinned(true) } }
  const toggle = () => { if (pinned) collapse(); else setPinned(true) }
  // 停在「结果」上换成交付物；只有停到标题那一段才换回进度图。掠过岛的空白边不切换，
  // 否则从「结果」往下移到清单时会途经岛的下边沿，清单还没够到就被换掉。
  const hoverHead = (target: EventTarget) => {
    const node = target as Element
    if (canShowResults && resultsButton.current?.contains(node)) setView('results')
    else if (view === 'results' && node.closest?.('.progress-graph-dot, .progress-graph-title, .progress-graph-meta')) setView('graph')
  }
  // 节点右上角：还没开始的可以关掉，关掉的可以恢复；在等用户的在图下面写着缺什么，从那里关。派给成员的、待确认的清单不在这里关。
  const corner = (node: Placed) => {
    if (!changeItem || node.m.delegation || task.plan_state === 'proposed') return null
    const restore = node.state === 'dropped' && !!node.m.dismissed
    if (!restore && node.state !== 'queued') return null
    const label = restore ? text(`恢复「${nodeName(node.m)}」`, `Restore “${nodeName(node.m)}”`) : text(`不做「${nodeName(node.m)}」了`, `Drop “${nodeName(node.m)}”`)
    const run = () => { setTip(undefined); changeItem(node.m.id, restore ? 'restore_item' : 'dismiss_item') }
    return <g className="corner" transform={`translate(${R + 1} ${-R + 1})`} role="button" tabIndex={0} aria-label={label} onMouseEnter={() => setTip(label)} onMouseLeave={() => setTip(describe(node))} onClick={event => { event.stopPropagation(); run() }} onKeyDown={event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); run() } }}>
      <circle className="corner-hit" r={11} />
      <circle className="corner-face" r={7} />
      <path className="corner-mark" d={restore ? 'M-2.6 -1.5 A3 3 0 1 1 -3 0.6 M-2.8 -3.6 V-1.3 H-0.5' : 'M-2.3 -2.3 L2.3 2.3 M2.3 -2.3 L-2.3 2.3'} />
    </g>
  }
  // 画一张图：lit 是它的「结果」点亮没有。
  const drawGraph = (g: ReturnType<typeof layout>) => {
    const items = [...g.placed.values()], finished = items.filter(node => node.state === 'done' || node.state === 'dropped').length
    const delivered = cardOutputs.length, showResults = delivered ? openResults : undefined
    const tipOfResult = !lit ? text('结果 · 全部做完后点亮', 'Results · lights up when everything is done') : delivered ? text(`结果 · ${delivered} 个文件`, `Results · ${delivered}`) : text('做好了 · 这件事没有文件', 'Done · no files')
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
          {corner(node)}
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
  // 图下面写明在等用户什么，不想做就关掉。派给成员的、待确认的清单不在这里关。
  const needs = shownCard ? [...shownCard.graph.placed.values()].filter(node => node.state === 'wait' && !node.m.delegation) : []
  const body = !shownCard ? (todoList ? <ol className="progress-graph-todos" aria-label={text('Agent 列的步骤', 'Agent’s steps')}>{todos.map((todo, i) => <li key={i} className={`is-${todo.status}`}>{todo.text}</li>)}</ol> : null) : drawGraph(shownCard.graph)
  return <section ref={card} className={`progress-graph is-${headTone}${open ? ' is-open' : ''}${cards.length > 1 ? ' is-many' : ''}`} aria-label={text('任务进度', 'Task progress')} onMouseEnter={event => enter(event.target)} onMouseMove={event => { if (!hovered) enter(event.target) }} onMouseLeave={leave}>
    <div className="progress-graph-head" role="button" tabIndex={0} aria-expanded={open} onMouseOver={event => hoverHead(event.target)} onClick={event => { toggle(); if (event.detail > 0) event.currentTarget.blur() }} onKeyDown={event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); toggle() } }}>
      <span className="progress-graph-dot" aria-hidden="true" />
      <span className="progress-graph-title" role="status">{headTitle}</span>
      {headMeta && <span className={`progress-graph-meta${stale && !viewingPast && !tip ? ' is-stale' : ''}`}>{headMeta}</span>}
      {(outputs.length > 0 || cards.length > 1) && <span className="progress-graph-right">
        <button ref={resultsButton} type="button" className={`progress-graph-results${lit ? ' is-done' : ''}${cardOutputs.length ? '' : ' is-empty'}`} aria-expanded={open && showingResults} aria-label={text(`「${headTitle}」的结果 · ${cardOutputs.length} 个`, `Results of “${headTitle}” · ${cardOutputs.length}`)} onClick={event => { event.stopPropagation(); if (pinned && showingResults && resultsClicked.current) collapse(); else { openResults(); resultsClicked.current = true } }} onKeyDown={event => event.stopPropagation()}>{text('结果', 'Results')}<span className="count">{cardOutputs.length}</span></button>
        {cards.length > 1 && <span className="progress-graph-switch" role="group" aria-label={text('切换事件', 'Switch events')} onClick={event => event.stopPropagation()} onKeyDown={event => { if (event.key === 'Enter' || event.key === ' ') event.stopPropagation() }}>
          <button type="button" data-step="-1" disabled={index === 0} onClick={() => flip(-1)} aria-label={text('上一件事', 'Previous')} title={text('上一件事', 'Previous')}><ChevronUp size={14} aria-hidden="true" /></button>
          <button type="button" data-step="1" disabled={!viewingPast} onClick={() => flip(1)} aria-label={text('下一件事', 'Next')} title={text('下一件事', 'Next')}><ChevronDown size={14} aria-hidden="true" /></button>
        </span>}
      </span>}
    </div>
    <div className="progress-graph-body"><div className={showingResults ? 'is-results' : undefined}>
    {showingResults ? <TaskOutputList key={index} task={task} outputs={cardOutputs} zh={zh} empty={<p className="progress-graph-empty">{text('这件事没有文件', 'No files')}</p>} /> : <>
    <div key={index} className="progress-graph-card" style={{ '--dir': dir } as CSSProperties}>{body}</div>
    {!shownCard && <p className="progress-graph-caption">{emptyCaption}</p>}
    {needs.map(node => <div key={node.m.id} className="progress-graph-need"><span><b>{nodeName(node.m)}</b>{nodeResult(node.m.result).needsYou || nodeResult(node.m.result).limits || text('等你', 'Waiting for you')}</span>{changeItem && task.plan_state !== 'proposed' && <button type="button" onClick={() => changeItem(node.m.id, 'dismiss_item')}>{text('不做了', 'Drop it')}</button>}</div>)}
    </>}
    </div></div>
  </section>
}
