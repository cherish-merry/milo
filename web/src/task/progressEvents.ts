import type { Milestone } from './model'
import { nodeResult } from './TaskProgress'

// 进度条按事件分卡片，和哪些「等你」算翻篇。纯函数，不碰界面。

const statusOf = (m: Milestone) => (m.status || 'pending').trim().toLowerCase()
export const itemFinished = (m: Milestone) => ['completed', 'not_applicable', 'reported', 'done', 'succeeded', 'skipped'].includes(statusOf(m))
const nameOf = (m: Milestone) => m.name?.trim() || m.title?.trim() || m.id

// 翻篇的项：在等用户（或失败），最近一次进展在更早的一轮，而且最新一轮没做完的项都不依赖它；更早各轮里排在它后面、还没开始的也一起留下。
// 它们留在自己那件事里，不再让整个任务显示在等用户。后端的同一条规则在 internal/task/task_set_aside.go，两边要一致。
export function setAside(plan: Milestone[], roundOf: (id: string) => number): Set<string> {
  const latest = Math.max(0, ...plan.map(m => roundOf(m.id)))
  const needed = new Set(plan.filter(m => roundOf(m.id) === latest && !itemFinished(m)).flatMap(m => m.depends_on || []))
  const old = plan.filter(m => roundOf(m.id) < latest && !needed.has(m.id))
  const aside = new Set(old.filter(m => ['blocked', 'failed'].includes(statusOf(m))).map(m => m.id))
  for (let size = -1; size !== aside.size;) {
    size = aside.size
    for (const m of old) if (statusOf(m) === 'pending' && (m.depends_on || []).some(dep => aside.has(dep))) aside.add(m.id)
  }
  return aside
}

// 一件事：名字、现状、它的清单项（原顺序），round 是最近一次有进展的轮次。
export type ProgressEvent<T extends Milestone = Milestone> = { key: string; name: string; note: string; round: number; items: T[] }

// 按事件分组，最近有进展的排最后。Agent 写了 event 的同名归一件；旧任务没写的按加进来的那一轮归（等 Agent 归好就并起来），
// single：成员的子任务整个就是一件。
export function groupEvents<T extends Milestone>(plan: T[], addedIn: (id: string) => number, activeIn: (id: string) => number, single?: string): ProgressEvent<T>[] {
  const groups = new Map<string, T[]>()
  for (const m of plan) {
    const key = single !== undefined ? 'all' : m.event?.trim() ? `event:${m.event.trim()}` : `round:${addedIn(m.id)}`
    groups.set(key, [...groups.get(key) || [], m])
  }
  return [...groups].map(([key, items]) => ({ key, items, name: single || items[0].event?.trim() || nameOf(items[0]), note: noteOf(items), round: Math.max(...items.map(m => activeIn(m.id))) }))
    .sort((a, b) => a.round - b.round)
}

// 一件事现在怎样：Agent 写的那句；没写就取最后做完那一项的交代的第一句。
function noteOf(items: Milestone[]) {
  const written = items.map(m => m.event_note?.trim()).filter(Boolean).at(-1)
  if (written) return written
  const last = items.filter(m => statusOf(m) === 'completed').at(-1)
  return last ? nodeResult(last.result).delivered.split(/[。；;\n]|\.\s/)[0].trim() : ''
}

// 图里只画最近这一次在做的：最近一轮有进展的项，加上以前没做完的。更早做完的已经由岛上那句现状概括，不再占位置（用户 12-08 定的）。
// now：任务正在跑的那一轮。这一轮还没动过哪一项时（刚收到消息），上一次做完的也收起来，只剩没做完的。
export function eventGraphItems<T extends Milestone>(event: ProgressEvent<T>, activeIn: (id: string) => number, now = 0): T[] {
  const round = Math.max(event.round, now)
  return event.items.filter(m => !itemFinished(m) || activeIn(m.id) === round)
}

// 没写先后的项按实际时间接起来：一项开始时别的已经停下，就接在它后面；时间重叠的才并排。没有时间记录（旧任务、还没开始）的按清单顺序接。
// 派给成员的本来就是同时做，等用户的不挡后面的，都不拿来接。返回补好 depends_on 的项，按先后排。
export function inOrder<T extends Milestone>(items: T[], activeIn: (id: string) => number): T[] {
  const ids = new Set(items.map(m => m.id)), index = new Map(items.map((m, i) => [m.id, i]))
  const at = (value?: string) => { const time = Date.parse(value || ''); return Number.isFinite(time) ? time : undefined }
  const sorted = [...items].sort((a, b) => {
    const x = at(a.started_at), y = at(b.started_at)
    return (x !== undefined && y !== undefined ? x - y : 0) || activeIn(a.id) - activeIn(b.id) || index.get(a.id)! - index.get(b.id)!
  })
  const deps = new Map(sorted.map(m => [m.id, (m.depends_on || []).filter(id => ids.has(id) && id !== m.id)]))
  const reaches = (from: string, to: string, seen = new Set<string>()): boolean => from === to || !seen.has(from) && !!seen.add(from) && deps.get(from)!.some(id => reaches(id, to, seen))
  sorted.forEach((m, i) => {
    if (deps.get(m.id)!.length || m.delegation) return
    const before = sorted.slice(0, i).filter(a => {
      if (a.delegation || ['blocked', 'failed'].includes(statusOf(a)) || reaches(a.id, m.id)) return false
      const started = at(m.started_at), stopped = at(a.finished_at)
      return started === undefined || (stopped === undefined ? !a.started_at : stopped <= started)
    })
    // 只接在还没有后续的那几项后面，连线不重复。
    deps.set(m.id, before.filter(a => !before.some(b => b !== a && reaches(b.id, a.id))).map(a => a.id))
  })
  return sorted.map(m => ({ ...m, depends_on: deps.get(m.id)! }))
}

// 某一轮在做哪件事：那一轮（或之前最近一轮）有进展的那件。只是追问、没动清单的轮次算接着之前那件。
export function eventOfRound(events: ProgressEvent[], round: number, addedIn: (id: string) => number, activeIn: (id: string) => number): string {
  let best = -1, key = events[0]?.key || ''
  for (const event of events) for (const m of event.items) for (const at of [addedIn(m.id), activeIn(m.id)]) if (at <= round && at >= best) { best = at; key = event.key }
  return key
}
