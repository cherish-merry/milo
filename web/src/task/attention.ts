import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import type { Task } from './model'
import { inDesktopShell } from '../api'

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

// 这个任务有没有没看的新情况（群行用：群聊没有自己的任务行）。
export function useUnread(id?: string) { return useSyncExternalStore(subscribe, () => !!id && id in unread) }

// 页面标题上的数字要在左栏找得到对应的行：成员的子任务没有自己的行（进展由父任务和群聊交代），归档的不提醒；
// 又跑起来的任务，上一轮的未读也不再算。
const isActive = (task: Task) => task.status === 'running' || task.status === 'queued'
const countable = (task: Task) => !task.parent && !task.archived && !isActive(task)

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
      // 已归档的任务（包括自动化判定无更新后自动归档的）和成员的子任务不提醒。
      if (!before || !countable(task)) continue
      const watching = task.id === current.current && isWindowActive()
      const wasActive = before === 'running' || before === 'queued'
      const need = wasActive ? needOf(task.status) : undefined
      if (need && !watching) mark(task.id, need)
    }
    seen.current = next
    // 已删除、归档、又在跑的任务和成员的子任务不占未读（以前记下的也一并清掉）
    const counted = new Set(tasks.filter(countable).map(task => task.id))
    clear(Object.keys(unread).filter(id => !counted.has(id)))
  }, [tasks])

  // 打开任务且窗口在前台时清掉它的未读；看着它时窗口切走又切回来也清
  useEffect(() => { if (selectedId && windowActive) clear([selectedId]) }, [selectedId, windowActive])

  const count = useSyncExternalStore(subscribe, () => Object.keys(unread).length)
  useEffect(() => { document.title = count ? `(${count}) ${baseTitle}` : baseTitle }, [count])
}

// ---- 群：有事等你时发系统通知 ----

// 系统通知一律用平台自己的：客户端里外壳的通知插件接管 window.Notification、走 macOS / Windows 原生通知，
// 授权由系统自己管，不用向页面要；网页版用浏览器自己的通知和授权框，不再自己画说明条。
// 浏览器只在用户操作里才肯弹授权框，所以在群里第一次点按或按键时请求一次，之后由浏览器记住结果（可在地址栏的站点设置里改）。
type NoticeState = 'granted' | 'default' | 'denied' | 'unsupported'
const askedKey = 'milo.notify.asked'

function noticeState(): NoticeState {
  if (inDesktopShell()) return 'granted'
  if (typeof Notification === 'undefined') return 'unsupported'
  return Notification.permission as NoticeState
}

function asked() { try { return localStorage.getItem(askedKey) === '1' } catch { return false } }

// 有群时挂上：网页版还没授权也没问过，就在下一次用户操作里让浏览器弹它自己的授权框。
function useBrowserNoticePermission(enabled: boolean) {
  useEffect(() => {
    if (!enabled || noticeState() !== 'default' || asked()) return
    const ask = () => {
      remove()
      try { localStorage.setItem(askedKey, '1') } catch { /* 存不下时下次打开再问 */ }
      try { void Notification.requestPermission() } catch { /* 不支持就算了 */ }
    }
    const remove = () => { window.removeEventListener('pointerdown', ask, true); window.removeEventListener('keydown', ask, true) }
    window.addEventListener('pointerdown', ask, true)
    window.addEventListener('keydown', ask, true)
    return remove
  }, [enabled])
}

// 发一条系统通知。客户端里插件的通知没有点击回调，点通知会把 Milo 切到前台。
function showNotice(title: string, body: string, tag: string, onClick: () => void) {
  if (noticeState() !== 'granted') return
  try {
    if (inDesktopShell()) { new Notification(title, { body }); return }
    const notice = new Notification(title, { body, tag })
    notice.onclick = () => { window.focus(); onClick(); notice.close() }
  } catch { /* 不支持就算了 */ }
}

type GroupLike = { id: string; name: string; chat_task?: string }
type GroupTask = Task & { waiting_members?: string[]; accepted_now?: boolean; note?: string }

// 群下任务此刻等你的事：谁在等、停了、做好了等验收。每件一个键，和上一次比，新出现的才通知。
function groupSignals(task: GroupTask, zh: boolean): Array<{ key: string; title: string; body: string }> {
  const name = task.name || task.goal
  const signals: Array<{ key: string; title: string; body: string }> = []
  for (const member of task.waiting_members || []) signals.push({ key: `${task.id}:wait:${member}`, title: zh ? `${member}在等你` : `${member} needs you`, body: task.note || name })
  if ((task.pending_questions || 0) + (task.pending_permissions || 0) > 0 || task.plan_state === 'blocked') signals.push({ key: `${task.id}:ask`, title: zh ? `「${name}」等你定` : `“${name}” needs your decision`, body: task.note || '' })
  if (task.status === 'failed' || task.status === 'interrupted') signals.push({ key: `${task.id}:stopped`, title: zh ? `「${name}」停了` : `“${name}” stopped`, body: task.note || '' })
  if (task.plan_state === 'done' && !task.accepted_now) signals.push({ key: `${task.id}:review`, title: zh ? `「${name}」做好了` : `“${name}” is done`, body: task.note || '' })
  return signals
}

// useGroupAttention 在任务工作区挂一次：群里出现新的“@你”时发系统通知（网页版用浏览器通知，客户端用系统原生通知），点开落到群聊里那个任务的话题。
// 打开页面后的第一份列表只作起点；正开着那个群聊且窗口在前台时不通知。
export function useGroupAttention(tasks: GroupTask[], groups: GroupLike[], zh: boolean, selectedId: string, open: (chatId: string, taskId: string) => void) {
  const seen = useRef<Set<string> | null>(null)
  const current = useRef(selectedId), opener = useRef(open)
  current.current = selectedId; opener.current = open
  useBrowserNoticePermission(groups.length > 0)
  useEffect(() => {
    if (!groups.length) return
    const next = new Set<string>()
    for (const group of groups) {
      for (const task of tasks) {
        if (task.group_id !== group.id || task.mode === 'chat' || task.parent || task.archived) continue
        for (const signal of groupSignals(task, zh)) {
          next.add(signal.key)
          if (!seen.current || seen.current.has(signal.key)) continue
          const watching = group.chat_task === current.current && isWindowActive()
          if (watching) continue
          showNotice(`${group.name} · ${signal.title}`, signal.body, signal.key, () => { if (group.chat_task) opener.current(group.chat_task, task.id) })
        }
      }
    }
    seen.current = next
  }, [tasks, groups, zh])
}
