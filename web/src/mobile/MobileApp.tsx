import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Archive, ArchiveRestore, ArrowLeft, Check, ChevronRight, LogOut, Monitor, Pencil, Plus, X } from 'lucide-react'
import { configureApi, request } from '../api'
import { useI18n } from '../i18n'
import { MiloMark } from '../ui/BrandIcons'
import { AccountProvider } from '../Account'
import { TaskWorkspace } from '../task/TaskWorkspace'
import { PairedApp, inApp } from './PairedApp'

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

// App 里（原生外壳会注入 MILO_APP）不登录 Milo Cloud，而是扫码配对后直连或经中转连电脑，见 PairedApp.tsx。
export function MobileApp() {
  return inApp() ? <PairedApp /> : <WebApp />
}

function WebApp() {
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
  if (hostId && (host || !hosts)) return <HostScreen key={hostId} name={host?.name || ''} zh={zh} locale={locale} leave={() => choose('')} many={(hosts?.length || 0) > 1} configure={() => configureApi(`${MOBILE}/hosts/${encodeURIComponent(hostId)}/x`, HEADERS)} />
  return <Shell wide>
    <h1>{zh ? '选择电脑' : 'Choose a computer'}</h1>
    {hostId && hosts && <p className="m-note" role="alert">{zh ? '这台电脑现在不在线。请确认电脑上的 Milo 开着，并且在设置里打开了「允许手机访问」。' : 'That computer is offline. Make sure Milo is running on it with “Allow phone access” turned on in Settings.'}</p>}
    {!hosts ? <p className="m-note" role="status">{zh ? '正在查找你的电脑…' : 'Looking for your computers…'}</p>
      : hosts.length ? <ul className="m-list">{hosts.map(item => <li key={item.id}><button type="button" className="m-row" onClick={() => choose(item.id)}><Monitor size={20} aria-hidden="true" /><span className="m-row-main"><b>{item.name}</b><small>{zh ? '在线' : 'Online'}</small></span><ChevronRight size={18} aria-hidden="true" /></button></li>)}</ul>
      : <div className="m-empty"><Monitor size={28} aria-hidden="true" /><b>{zh ? '还没有电脑在线' : 'No computer online yet'}</b><p>{zh ? '在电脑上打开 Milo，进入 设置 → 手机访问，打开「允许手机访问」。打开后这里会自动出现。' : 'Open Milo on your computer, go to Settings → Phone access and turn on “Allow phone access”. It will show up here automatically.'}</p></div>}
    <footer className="m-footer"><span>{session.account?.name || session.account?.email || session.account?.user}</span><button type="button" className="m-text-button" onClick={() => void signOut()}><LogOut size={16} aria-hidden="true" />{zh ? '退出登录' : 'Sign out'}</button></footer>
  </Shell>
}

export function Shell({ children, wide }: { children: React.ReactNode; wide?: boolean }) {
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

// HostScreen 是进了一台电脑之后的界面：用的就是电脑端那一整套（TaskWorkspace——任务侧栏、目录分组、群聊、自动化、
// 插件、进度图、模型面板），手机上不另做一套简化版。只在最上面多一条连接状态；不能在手机上做的操作由电脑拒绝并说明。
export function HostScreen({ name, zh, leave, configure, banner }: { name: string; zh: boolean; locale?: string; leave: () => void; many?: boolean; configure: () => void; banner?: React.ReactNode }) {
  // 在第一次渲染、任何请求发出之前把接口指到这台电脑（网页版是云端的转发前缀，App 是加密通道）。
  useState(() => { configure() })
  return <div className="m-frame">{banner}<AccountProvider><TaskWorkspace phone={{ name: name || (zh ? '我的电脑' : 'My computer'), leave }} /></AccountProvider></div>
}
