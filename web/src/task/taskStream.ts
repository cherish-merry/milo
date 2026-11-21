import { API_URL } from '../api'

// 任务变化推送：服务端在任务记录、事件、执行状态或待审批操作变化时经 /api/stream（Server-Sent Events）
// 告诉界面「哪个任务变了」，界面再用原有接口增量取数据。连接断开或浏览器不支持时 connected 为假，
// 各处退回原来的定时轮询；重连成功时服务端先发 ready，订阅者整体刷新一次，补上断线期间的变化。
// delta 是还没落盘的流式正文/思考（整段缓冲，不是增量）：base 是缓冲之前最后一条已落盘事件的序号，
// 落盘后它会成为序号 base+1 的事件。界面先直接显示这段文字，等正式事件到了再由它接替。
//
// 连接按页面可见性管理（Page Visibility：切到其他标签、最小化、被完全遮住、锁屏都算隐藏）：
// 浏览器对同一地址只给约 6 条 HTTP/1.1 连接，每个页面一条事件流，开到第 6 个页面起所有请求都会排队不返回。
// 所以页面隐藏超过 HIDDEN_GRACE_MS 就关掉连接，不占着名额；回到前台立刻重连，靠 ready 后的整体刷新补上这段变化。
// 刚打开就在后台的页面不建连接，等它第一次显示再建。几十秒的宽限是为了快速切换标签时不反复断连重连。
export type LiveText = { base: number; kind: string; text: string }
export type TaskStreamEvent = { kind: 'task' | 'permissions' | 'questions' | 'resync'; id: string } | { kind: 'delta'; id: string; live: LiveText }
type Listener = (event: TaskStreamEvent) => void

export const HIDDEN_GRACE_MS = 30_000

const listeners = new Set<Listener>()
let source: EventSource | undefined
let connected = false
let hiddenTimer: ReturnType<typeof setTimeout> | undefined
let watching = false

function emit(event: TaskStreamEvent) {
  for (const listener of [...listeners]) {
    try { listener(event) } catch { /* 单个订阅者出错不影响其他订阅者。 */ }
  }
}

function idOf(message: MessageEvent): string {
  try { return String(JSON.parse(message.data).id || '') } catch { return '' }
}

const hidden = () => typeof document !== 'undefined' && document.visibilityState === 'hidden'

function close() {
  if (source) { source.close(); source = undefined }
  connected = false
}

function open() {
  if (source || typeof EventSource === 'undefined' || hidden()) return
  try { source = new EventSource(`${API_URL}/api/stream`) } catch { source = undefined; return }
  source.addEventListener('ready', () => { connected = true; emit({ kind: 'resync', id: '' }) })
  source.addEventListener('resync', () => emit({ kind: 'resync', id: '' }))
  source.addEventListener('task', message => emit({ kind: 'task', id: idOf(message as MessageEvent) }))
  source.addEventListener('permissions', message => emit({ kind: 'permissions', id: idOf(message as MessageEvent) }))
  source.addEventListener('questions', message => emit({ kind: 'questions', id: idOf(message as MessageEvent) }))
  source.addEventListener('delta', message => {
    try {
      const data = JSON.parse((message as MessageEvent).data)
      emit({ kind: 'delta', id: String(data.id || ''), live: { base: Number(data.base) || 0, kind: String(data.kind || 'text_delta'), text: String(data.text || '') } })
    } catch { /* 格式不对的推送忽略，正式事件随后会到。 */ }
  })
  // EventSource 会按服务端给的 retry 间隔自动重连；断开期间退回轮询。
  source.onerror = () => { connected = false }
}

function onVisibilityChange() {
  if (hidden()) {
    if (hiddenTimer === undefined && source) {
      hiddenTimer = setTimeout(() => {
        hiddenTimer = undefined
        if (hidden()) close()
      }, HIDDEN_GRACE_MS)
    }
    return
  }
  clearTimeout(hiddenTimer); hiddenTimer = undefined
  if (listeners.size) open()
}

function watch() {
  if (watching || typeof document === 'undefined') return
  watching = true
  document.addEventListener('visibilitychange', onVisibilityChange)
}

export function subscribeTaskStream(listener: Listener): () => void {
  listeners.add(listener)
  watch()
  open()
  return () => {
    listeners.delete(listener)
    if (!listeners.size) { clearTimeout(hiddenTimer); hiddenTimer = undefined; close() }
  }
}

// taskStreamConnected 为真时推送可用，定时轮询只作兜底。
export function taskStreamConnected() { return connected }
