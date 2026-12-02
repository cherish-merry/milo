import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { ArrowLeft, ChevronRight, LogOut, Monitor, Plus } from 'lucide-react'
import { configureApi, request } from '../api'
import { useI18n } from '../i18n'
import { MiloMark } from '../ui/BrandIcons'
import { useTasks } from '../task/useTasks'
import { useInbox } from '../task/Topics'
import { TaskConversation } from '../task/TaskConversation'
import { TaskProgressGraph } from '../task/TaskProgressGraph'
import { PanelBoundary } from '../task/PanelBoundary'
import { firstLine, taskStatus } from '../task/taskStatus'
import { relativeTime } from '../task/TaskListRow'
import type { ListTask } from '../task/model'

// 手机网页：登录 Milo Cloud（和电脑上同一个账号），选一台开着「允许手机访问」的电脑，之后看到的任务、发的消息、
// 回答的提问都经 Milo Cloud 转给那台电脑（接口前缀换成 /api/mobile/hosts/<电脑>/x）。任务仍在电脑上执行，
// 手机上不保存任务内容。对话、提问卡、权限卡、进度图直接用客户端的组件。

type Methods = { google?: boolean; wechat?: boolean; token?: boolean }
type Session = { signed_in: boolean; methods?: Methods; account?: { user: string; email?: string; name?: string; picture?: string }; entitled?: boolean; message?: string }
type Host = { id: string; name: string; since: string }
type Defaults = { runtime?: string; model?: string; effort?: string; permission_mode?: string; workspace_id?: string; workspaces?: { id: string; name: string; path: string }[] }

const MOBILE = '/api/mobile'
const HEADERS = { 'X-Milo-Mobile': '1' }

class CloudError extends Error { constructor(message: string, readonly status: number, readonly code = '') { super(message) } }

// cloud 调 Milo Cloud 自己的手机接口（登录状态、电脑列表），不经过任何电脑。
async function cloud<T>(path: string, init?: RequestInit): Promise<T> {
  let response: Response
  try { response = await fetch(`${MOBILE}${path}`, { ...init, headers: { Accept: 'application/json', ...(init?.body ? { 'Content-Type': 'application/json' } : {}), ...HEADERS, ...init?.headers } }) }
  catch { throw new CloudError('', 0) }
  if (response.status === 204) return undefined as T
  const text = await response.text()
  let body: { error?: string; code?: string } | undefined
  try { body = JSON.parse(text) } catch { /* 不是 JSON。 */ }
  if (!response.ok) throw new CloudError(body?.error || text || response.statusText, response.status, body?.code)
  return body as T
}

const hostFromURL = () => new URLSearchParams(location.search).get('host') || ''

export function MobileApp() {
  const { locale } = useI18n(), zh = locale === 'zh-CN'
  const [session, setSession] = useState<Session>(), [failure, setFailure] = useState('')
  const [hosts, setHosts] = useState<Host[]>(), [hostId, setHostId] = useState(hostFromURL)
  // picked：用户在列表里点过，或地址里带了电脑；只有一台电脑在线且没选过时自动进入。
  const picked = useRef(!!hostFromURL())
  const offline = zh ? '连不上 Milo Cloud，请检查网络后重试。' : 'Cannot reach Milo Cloud. Check your network and retry.'

  const refresh = useCallback(async () => {
    try { setSession(await cloud<Session>('/session')); setFailure('') }
    catch (e) { setFailure((e as CloudError).message || offline) }
  }, [offline])
  useEffect(() => { void refresh() }, [refresh])
  // 登录回调失败时原因放在地址的 # 后面，显示一次就从地址里拿掉。
  const [loginError, setLoginError] = useState(() => { const value = new URLSearchParams(location.hash.slice(1)).get('error') || ''; if (value) history.replaceState(null, '', location.pathname + location.search); return value })

  const ready = !!session?.signed_in && !!session.entitled
  useEffect(() => {
    if (!ready) return
    let alive = true, timer: ReturnType<typeof setTimeout> | undefined
    // 没进电脑时勤一点（等电脑上线），进了之后只为发现电脑掉线。
    async function load() {
      try {
        const value = await cloud<{ hosts: Host[] }>('/hosts')
        if (!alive) return
        setHosts(value.hosts || [])
        if (!picked.current && value.hosts?.length === 1) { picked.current = true; setHostId(value.hosts[0].id) }
      } catch (e) {
        if (!alive) return
        // 登录失效或订阅到期：回到对应的页面。
        if (e instanceof CloudError && (e.status === 401 || e.status === 402)) { void refresh(); return }
      }
      timer = setTimeout(load, hostId ? 12000 : 4000)
    }
    void load()
    const wake = () => { if (document.visibilityState === 'visible') { clearTimeout(timer); void load() } }
    document.addEventListener('visibilitychange', wake)
    return () => { alive = false; clearTimeout(timer); document.removeEventListener('visibilitychange', wake) }
  }, [ready, hostId, refresh])

  function choose(id: string) {
    picked.current = true
    setHostId(id)
    const url = new URL(location.href)
    if (id) url.searchParams.set('host', id); else url.searchParams.delete('host')
    history.replaceState(null, '', url)
  }
  async function signOut() {
    try { await cloud('/logout', { method: 'POST' }) } catch { /* 清不掉也回到登录页，下次请求会被拒绝。 */ }
    setHosts(undefined); choose(''); picked.current = false
    await refresh()
  }

  if (!session) return <Shell><p className="m-note" role={failure ? 'alert' : 'status'}>{failure || (zh ? '正在连接 Milo Cloud…' : 'Connecting to Milo Cloud…')}</p>{failure && <button type="button" className="m-button" onClick={() => void refresh()}>{zh ? '重试' : 'Retry'}</button>}</Shell>
  if (!session.signed_in) return <SignIn zh={zh} methods={session.methods || {}} error={loginError} clearError={() => setLoginError('')} done={refresh} />
  if (!session.entitled) return <Shell>
    <h1>{zh ? '手机访问需要订阅' : 'Phone access needs a subscription'}</h1>
    <p className="m-note" role="alert">{session.message || (zh ? '手机访问是 Milo Cloud 订阅用户的功能。' : 'Phone access is available to Milo Cloud subscribers.')}</p>
    <p className="m-account">{session.account?.name || session.account?.email || session.account?.user}</p>
    <button type="button" className="m-button" onClick={() => void refresh()}>{zh ? '我已订阅，重新检查' : 'I subscribed, check again'}</button>
    <button type="button" className="m-button is-quiet" onClick={() => void signOut()}>{zh ? '退出登录' : 'Sign out'}</button>
  </Shell>
  const host = hosts?.find(item => item.id === hostId)
  if (hostId && (host || !hosts)) return <HostScreen key={hostId} id={hostId} name={host?.name || ''} zh={zh} locale={locale} leave={() => choose('')} many={(hosts?.length || 0) > 1} />
  return <Shell wide>
    <h1>{zh ? '选择电脑' : 'Choose a computer'}</h1>
    {hostId && hosts && <p className="m-note" role="alert">{zh ? '这台电脑现在不在线。请确认电脑上的 Milo 开着，并且在设置里打开了「允许手机访问」。' : 'That computer is offline. Make sure Milo is running on it with “Allow phone access” turned on in Settings.'}</p>}
    {!hosts ? <p className="m-note" role="status">{zh ? '正在查找你的电脑…' : 'Looking for your computers…'}</p>
      : hosts.length ? <ul className="m-list">{hosts.map(item => <li key={item.id}><button type="button" className="m-row" onClick={() => choose(item.id)}><Monitor size={20} aria-hidden="true" /><span className="m-row-main"><b>{item.name}</b><small>{zh ? '在线' : 'Online'}</small></span><ChevronRight size={18} aria-hidden="true" /></button></li>)}</ul>
      : <div className="m-empty"><Monitor size={28} aria-hidden="true" /><b>{zh ? '还没有电脑在线' : 'No computer online yet'}</b><p>{zh ? '在电脑上打开 Milo，进入 设置 → 手机访问，打开「允许手机访问」。打开后这里会自动出现。' : 'Open Milo on your computer, go to Settings → Phone access and turn on “Allow phone access”. It will show up here automatically.'}</p></div>}
    <footer className="m-footer"><span>{session.account?.name || session.account?.email || session.account?.user}</span><button type="button" className="m-text-button" onClick={() => void signOut()}><LogOut size={16} aria-hidden="true" />{zh ? '退出登录' : 'Sign out'}</button></footer>
  </Shell>
}

function Shell({ children, wide }: { children: React.ReactNode; wide?: boolean }) {
  return <main className={`m-shell${wide ? ' is-wide' : ''}`}><header className="m-brand"><MiloMark size={28} /><b>Milo</b></header>{children}</main>
}

function SignIn({ zh, methods, error, clearError, done }: { zh: boolean; methods: Methods; error: string; clearError: () => void; done: () => Promise<void> }) {
  const [token, setToken] = useState(''), [busy, setBusy] = useState(false), [failure, setFailure] = useState('')
  async function google() {
    setBusy(true); setFailure(''); clearError()
    try { location.href = (await cloud<{ login_url: string }>('/login/google', { method: 'POST' })).login_url }
    catch (e) { setFailure((e as Error).message || (zh ? '没能开始登录，请重试。' : 'Could not start sign-in. Retry.')); setBusy(false) }
  }
  async function useToken(event: React.FormEvent) {
    event.preventDefault()
    if (!token.trim()) return
    setBusy(true); setFailure(''); clearError()
    try { await cloud('/login/token', { method: 'POST', body: JSON.stringify({ token: token.trim() }) }); await done() }
    catch (e) { setFailure((e as Error).message || (zh ? '登录失败，请重试。' : 'Sign-in failed. Retry.')) }
    finally { setBusy(false) }
  }
  const message = failure || error
  return <Shell>
    <h1>{zh ? '在手机上继续' : 'Continue on your phone'}</h1>
    <p className="m-note">{zh ? '登录电脑上用的 Milo Cloud 账号，查看任务进度、回答提问。任务仍在你的电脑上执行。' : 'Sign in with the Milo Cloud account used on your computer to follow tasks and answer questions. Tasks keep running on your computer.'}</p>
    {message && <p className="m-note is-error" role="alert">{message}</p>}
    {methods.google && <button type="button" className="m-button" disabled={busy} onClick={() => void google()}>{zh ? '使用 Google 登录' : 'Sign in with Google'}</button>}
    {methods.token && <form className="m-form" onSubmit={event => void useToken(event)}>
      <label htmlFor="m-token">{zh ? '访问令牌' : 'Access token'}</label>
      <input id="m-token" type="password" autoComplete="off" autoCapitalize="off" spellCheck={false} value={token} onChange={event => setToken(event.target.value)} aria-invalid={!!failure || undefined} />
      <button type="submit" className={`m-button${methods.google ? ' is-quiet' : ''}`} disabled={busy || !token.trim()}>{busy ? (zh ? '正在登录…' : 'Signing in…') : (zh ? '用令牌登录' : 'Sign in with token')}</button>
    </form>}
    {!methods.google && !methods.token && <p className="m-note is-error" role="alert">{zh ? '这个 Milo Cloud 没有开启可在手机上使用的登录方式。' : 'This Milo Cloud has no sign-in method available on phones.'}</p>}
  </Shell>
}

// HostScreen 是进了一台电脑之后的界面：任务列表、任务页、新建任务。
function HostScreen({ id, name, zh, locale, leave, many }: { id: string; name: string; zh: boolean; locale: string; leave: () => void; many: boolean }) {
  // 在第一次渲染、任何请求发出之前把接口前缀换成这台电脑的转发地址。
  useState(() => { configureApi(`${MOBILE}/hosts/${encodeURIComponent(id)}/x`, HEADERS) })
  const controller = useTasks(locale)
  const [screen, setScreen] = useState<'list' | 'task' | 'new'>('list')
  const [defaults, setDefaults] = useState<Defaults>({}), [workspace, setWorkspace] = useState('')
  const inbox = useInbox(controller.snapshot?.inbox, zh)
  // 手机上总是从任务列表开始，不沿用上次选中的任务。
  const started = useRef(false)
  useEffect(() => { if (!started.current) { started.current = true; if (controller.id) controller.select('') } })
  useEffect(() => {
    let alive = true
    request<Defaults>('/api/mobile/defaults').then(value => {
      if (!alive) return
      setDefaults(value); setWorkspace(value.workspace_id || '')
      // 新建任务的思考强度由任务钩子从本地草稿里读：把电脑上最近用的那一档放进去。
      if (value.runtime) { try { if (value.effort) localStorage.setItem(`milo.task.draft.effort.${value.runtime}`, value.effort); else localStorage.removeItem(`milo.task.draft.effort.${value.runtime}`) } catch { /* 存不了就用运行时默认的。 */ } }
    }, () => undefined)
    return () => { alive = false }
  }, [])
  const task = controller.snapshot?.task
  const shown = useMemo(() => (controller.tasks as ListTask[]).filter(item => !item.archived && !item.parent), [controller.tasks])
  function open(taskId: string) { controller.select(taskId); setScreen('task') }
  function back() { controller.select(''); setScreen('list') }
  const title = name || (zh ? '我的电脑' : 'My computer')

  if (screen === 'list') return <main className="m-host">
    <header className="m-bar">{many ? <button type="button" className="m-icon" aria-label={zh ? '换一台电脑' : 'Switch computer'} onClick={leave}><ArrowLeft size={20} /></button> : <span className="m-icon" aria-hidden="true"><MiloMark size={24} /></span>}<div className="m-bar-title"><h1>{title}</h1><small>{zh ? '任务' : 'Tasks'}</small></div><button type="button" className="m-icon is-accent" aria-label={zh ? '新建任务' : 'New task'} onClick={() => { controller.select(''); setScreen('new') }}><Plus size={22} /></button></header>
    {controller.error && !shown.length ? <p className="m-note is-error" role="alert">{controller.error}</p> : null}
    {controller.loading && !controller.listed ? <p className="m-note" role="status">{zh ? '正在读取任务…' : 'Loading tasks…'}</p>
      : shown.length ? <ul className="m-list is-tasks">{shown.map(item => <TaskRow key={item.id} task={item} zh={zh} open={() => open(item.id)} />)}</ul>
      : <div className="m-empty"><b>{zh ? '这台电脑上还没有任务' : 'No tasks on this computer yet'}</b><p>{zh ? '点右上角的加号，从手机上发起第一个任务。' : 'Tap the plus button to start one from your phone.'}</p></div>}
    {!many && <footer className="m-footer"><button type="button" className="m-text-button" onClick={leave}>{zh ? '电脑列表' : 'Computers'}</button></footer>}
  </main>

  const creating = screen === 'new' && !controller.id
  const workspaces = defaults.workspaces || []
  return <main className="m-host is-task">
    <header className="m-bar"><button type="button" className="m-icon" aria-label={zh ? '返回任务列表' : 'Back to tasks'} onClick={back}><ArrowLeft size={20} /></button><div className="m-bar-title"><h1>{creating ? (zh ? '新任务' : 'New task') : firstLine(task?.name || task?.goal || '') || (zh ? '正在加载任务…' : 'Loading task…')}</h1><small>{title}</small></div></header>
    {task && task.mode !== 'chat' && (!!task.plan?.length || !!controller.snapshot?.active) && <div className="m-progress"><TaskProgressGraph task={task} active={!!controller.snapshot?.active} zh={zh} openTask={open} /></div>}
    {!creating && !task ? <p className="m-note" role={controller.error ? 'alert' : 'status'}>{controller.error || (zh ? '正在加载任务…' : 'Loading task…')}</p>
      : <PanelBoundary key={`chat:${controller.id || 'new'}`} zh={zh}><TaskConversation key={controller.id || 'new'} task={task} zh={zh} runtime={task?.runtime || defaults.runtime || 'claude-code'} openTask={open} queued={controller.snapshot?.queued} inbox={inbox}
        actions={{ applySnapshot: controller.applySnapshot, approve: () => void controller.approvePlan(), resume: () => void controller.resume(), setCheck: (checkId, status) => void controller.setCheck(checkId, status), startNewTask: () => void controller.startNewTask(), dismissNewTask: () => void controller.dismissNewTask() }}
        workspaceControl={creating && workspaces.length ? <label className="m-workspace"><span>{zh ? '目录' : 'Folder'}</span><select value={workspace} onChange={event => setWorkspace(event.target.value)}><option value="">{zh ? '不指定' : 'None'}</option>{workspaces.map(item => <option key={item.id} value={item.id}>{item.name || item.path}</option>)}</select></label> : undefined}
        active={!!controller.snapshot?.active} busy={controller.busy} error={controller.error} continueTask={controller.continueTask}
        send={async (text, images, files) => {
          const result = await controller.send(text, images, creating ? defaults.runtime : undefined, creating ? workspace || undefined : undefined, creating ? (defaults.permission_mode as never) : undefined, creating ? defaults.model || undefined : undefined, files)
          if (result.ok && creating) setScreen('task')
          return result
        }} stop={() => void controller.stop()} /></PanelBoundary>}
  </main>
}

function TaskRow({ task, zh, open }: { task: ListTask; zh: boolean; open: () => void }) {
  const status = taskStatus(task, zh), title = firstLine(task.name || task.goal) || (zh ? '未命名任务' : 'Untitled task')
  const tail = status.tone === 'wait' ? (zh ? '等你' : 'Needs you') : status.tone === 'stop' ? (zh ? '停了' : 'Stopped') : relativeTime(task.updated_at, zh)
  return <li><button type="button" className="m-row" onClick={open}>
    <i className={`m-dot is-${status.tone}`} aria-hidden="true" />
    <span className="m-row-main"><b>{title}</b><small>{status.text}</small></span>
    <span className={`m-row-tail is-${status.tone}`}>{tail}</span>
  </button></li>
}
