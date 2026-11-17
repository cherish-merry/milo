import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { Task } from './model'

// 任务要人看的提醒：一轮结束（完成、出错、需要处理）时，
// 在侧栏任务行亮一个点、在页面标题上计数；等你批准由任务行直接按待批准数显示。依据是轮询到的任务列表，
// 与上一次看到的比，所以刷新多少次都只提醒一次；打开页面后的第一份列表只作起点。
// 正开着这个任务且窗口在前台时不提醒；用户自己停下的一轮不提醒。

export type Need = 'finished' | 'error' | 'action'
// queued：已发出、在排队等执行名额（并行上限或同一工作目录有任务在跑）。
export type Marker = Need | 'running' | 'queued'

const unreadKey = 'milo.task.unread'
const baseTitle = document.title || 'Milo'

function load(): Record<string, Need> {
  try { const value: unknown = JSON.parse(localStorage.getItem(unreadKey) || '{}'); return value && typeof value === 'object' ? value as Record<string, Need> : {} } catch { return {} }
}
let unread = load()
const listeners = new Set<() => void>()
function save(next: Record<string, Need>) {
  unread = next
  try { localStorage.setItem(unreadKey, JSON.stringify(next)) } catch { /* 存不下时只在本页有效 */ }
  listeners.forEach(listener => listener())
}
function subscribe(listener: () => void) { listeners.add(listener); return () => { listeners.delete(listener) } }
// 多个标签页共用一份未读
window.addEventListener('storage', event => { if (event.key === unreadKey) { unread = load(); listeners.forEach(listener => listener()) } })

function mark(id: string, need: Need) { if (unread[id] !== need) save({ ...unread, [id]: need }) }
function clear(ids: string[]) {
  const stale = ids.filter(id => id in unread)
  if (!stale.length) return
  const next = { ...unread }
  for (const id of stale) delete next[id]
  save(next)
}

export function needText(need: Need, zh: boolean) {
  return need === 'finished' ? (zh ? '回复完成' : 'Reply ready') : need === 'error' ? (zh ? '执行出错' : 'Run failed') : (zh ? '需要你处理' : 'Needs your input')
}

export function markerText(marker: Marker, zh: boolean) {
  if (marker === 'queued') return zh ? '排队中' : 'Queued'
  return marker === 'running' ? (zh ? '运行中' : 'Running') : needText(marker, zh)
}

// 任务行上的指示灯，按要紧程度：等你批准或处理 > 出错 > 运行中 > 有新回复
export function useTaskMarker(task: Task): Marker | undefined {
  const need = useSyncExternalStore(subscribe, () => unread[task.id])
  if ((task.pending_permissions || 0) > 0 || (task.pending_questions || 0) > 0 || need === 'action') return 'action'
  if (need === 'error') return 'error'
  if (task.status === 'running') return 'running'
  if (task.status === 'queued') return 'queued'
  return need
}

function needOf(status: string): Need | undefined {
  if (status === 'running' || status === 'queued' || status === 'cancelled') return undefined
  if (status === 'failed' || status === 'interrupted') return 'error'
  if (status === 'blocked' || status === 'login_required') return 'action'
  return 'finished'
}

function isWindowActive() { return document.visibilityState === 'visible' && document.hasFocus() }

function useWindowActive() {
  const [active, setActive] = useState(isWindowActive)
  useEffect(() => {
    const update = () => setActive(isWindowActive())
    document.addEventListener('visibilitychange', update)
    window.addEventListener('focus', update)
    window.addEventListener('blur', update)
    return () => { document.removeEventListener('visibilitychange', update); window.removeEventListener('focus', update); window.removeEventListener('blur', update) }
  }, [])
  return active
}

// useTaskAttention 在任务工作区挂一次。
export function useTaskAttention(tasks: Task[], selectedId: string) {
  const seen = useRef<Map<string, string> | null>(null)
  const current = useRef(selectedId)
  current.current = selectedId
  const windowActive = useWindowActive()

  useEffect(() => {
    if (!tasks.length && !seen.current) return
    const previous = seen.current, next = new Map<string, string>()
    for (const task of tasks) {
      next.set(task.id, task.status)
      const before = previous?.get(task.id)
      // 已归档的任务（包括自动化判定无更新后自动归档的）不提醒。
      if (!before || task.archived) continue
      const watching = task.id === current.current && isWindowActive()
      const wasActive = before === 'running' || before === 'queued', isActive = task.status === 'running' || task.status === 'queued'
      const need = wasActive && !isActive ? needOf(task.status) : undefined
      if (need && !watching) mark(task.id, need)
    }
    seen.current = next
    // 已删除或已归档的任务不再占未读
    const archived = new Set(tasks.filter(task => task.archived).map(task => task.id))
    clear(Object.keys(unread).filter(id => !next.has(id) || archived.has(id)))
  }, [tasks])

  // 打开任务且窗口在前台时清掉它的未读；看着它时窗口切走又切回来也清
  useEffect(() => { if (selectedId && windowActive) clear([selectedId]) }, [selectedId, windowActive])

  const count = useSyncExternalStore(subscribe, () => Object.keys(unread).length)
  useEffect(() => { document.title = count ? `(${count}) ${baseTitle}` : baseTitle }, [count])
}
