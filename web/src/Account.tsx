import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { CircleAlert, ExternalLink, LoaderCircle } from 'lucide-react'
import { request } from './api'
import { externalLink, openInBrowser } from './externalLink'
import './account.css'

// 账号就是 Milo Cloud 的 Google 或微信登录：不登录也能使用 Milo 的本机功能，只有连接推理服务时才要认证，
// 用什么方式（Google 登录 / 管理员分配的令牌）由推理服务决定。signed_in 表示用 Google 账号连着推理服务；
// desktop 表示在桌面外壳里，Google 登录要在系统浏览器里进行。
// provider 为 wechat 时是微信登录：account 是服务端的用户名，不是邮箱。
export type AccountView = { signed_in: boolean; account?: string; name?: string; picture?: string; provider?: 'wechat'; notice?: string; desktop?: boolean }
type LoginStatus = { status: 'pending' | 'done' | 'failed'; error?: string; account?: string }

const AccountContext = createContext<{ account: AccountView; refresh: () => Promise<void>; signOut: () => Promise<void> } | null>(null)

export const useAccount = () => useContext(AccountContext)

// 多久核对一次登录状态：后端每次也会按需向推理服务核对，令牌被拒绝时断开推理服务。
const checkInterval = 5 * 60_000

// AccountProvider 提供推理服务的登录状态（侧栏头像、设置里的账号），不拦应用入口。
export function AccountProvider({ children }: { children: ReactNode }) {
  const [account, setAccount] = useState<AccountView>({ signed_in: false })
  const refresh = useCallback(async () => {
    try { setAccount(await request<AccountView>('/api/account')) }
    catch { /* 读不到登录状态时保持原样，下次再核对。 */ }
  }, [])
  useEffect(() => {
    void refresh()
    const onVisible = () => { if (document.visibilityState === 'visible') void refresh() }
    document.addEventListener('visibilitychange', onVisible)
    const timer = window.setInterval(() => void refresh(), checkInterval)
    return () => { document.removeEventListener('visibilitychange', onVisible); window.clearInterval(timer) }
  }, [refresh])
  const signOut = useCallback(async () => { setAccount(await request<AccountView>('/api/account/logout', { method: 'POST' })) }, [])
  return <AccountContext.Provider value={{ account, refresh, signOut }}>{children}</AccountContext.Provider>
}

// Avatar 显示账号的 Google 或微信头像；没有头像或加载失败时显示姓名（或邮箱）的首字母。
export function Avatar({ account, size = 28 }: { account: AccountView; size?: number }) {
  const [failed, setFailed] = useState(false)
  const label = account.name || account.account || ''
  const initial = (label.trim()[0] || '?').toUpperCase()
  const style = { width: size, height: size, fontSize: Math.round(size * 0.42) }
  // Google、微信的头像地址带 Referer 时可能拒绝，不发送来源。
  if (account.picture && !failed) return <img className="account-avatar" src={account.picture} alt="" style={style} referrerPolicy="no-referrer" onError={() => setFailed(true)} />
  return <span className="account-avatar account-avatar-initial" aria-hidden="true" style={style}>{initial}</span>
}

// Google 的标识按品牌要求用原色，不跟随主题。
function GoogleMark() {
  return <svg className="account-google-mark" viewBox="0 0 18 18" aria-hidden="true"><path fill="#4285F4" d="M17.64 9.2c0-.64-.06-1.25-.16-1.84H9v3.48h4.84a4.14 4.14 0 0 1-1.8 2.72v2.26h2.92c1.7-1.57 2.68-3.88 2.68-6.62z"/><path fill="#34A853" d="M9 18c2.43 0 4.47-.8 5.96-2.18l-2.92-2.26c-.8.54-1.84.86-3.04.86-2.34 0-4.33-1.58-5.04-3.7H.96v2.33A9 9 0 0 0 9 18z"/><path fill="#FBBC05" d="M3.96 10.72a5.4 5.4 0 0 1 0-3.44V4.95H.96a9 9 0 0 0 0 8.1l3-2.33z"/><path fill="#EA4335" d="M9 3.58c1.32 0 2.5.45 3.44 1.35l2.58-2.58A9 9 0 0 0 .96 4.95l3 2.33C4.67 5.16 6.66 3.58 9 3.58z"/></svg>
}

// 微信的标识同样用品牌绿，不跟随主题：两个对话气泡。
function WeChatMark() {
  return <svg className="account-google-mark" viewBox="0 0 24 24" aria-hidden="true"><path fill="#07C160" d="M9.1 3C4.6 3 1 6 1 9.7c0 2.1 1.2 4 3 5.2l-.8 2.3 2.8-1.4c.9.3 2 .5 3.1.5h.6a5.8 5.8 0 0 1-.2-1.6c0-3.6 3.5-6.5 7.8-6.5h.6C17.2 5.3 13.5 3 9.1 3z"/><circle cx="6.3" cy="8.1" r="1.1" fill="#fff"/><circle cx="11.7" cy="8.1" r="1.1" fill="#fff"/><path fill="#07C160" d="M23 14.7c0-3.1-3.1-5.6-6.9-5.6s-6.9 2.5-6.9 5.6 3.1 5.6 6.9 5.6c.8 0 1.6-.1 2.3-.3l2.4 1.2-.6-2c1.7-1.1 2.8-2.7 2.8-4.5z"/><circle cx="13.9" cy="13.4" r=".95" fill="#fff"/><circle cx="18.4" cy="13.4" r=".95" fill="#fff"/></svg>
}

type Provider = 'google' | 'wechat'

// CloudSignIn 用 Google 账号或微信登录（第一次即注册）Milo Cloud，用在「连接 Milo Cloud」里；显示哪些方式由服务端决定。
// 浏览器里在当前标签页跳到 Google 或微信扫码页，完成后回到 Milo；桌面端在系统浏览器里登录（Google 不允许在内嵌网页里登录，
// 微信扫码页也放在系统浏览器里），完成后外壳把窗口切回前台，这里轮询到结果后调用 done。
export function CloudSignIn({ zh, google = true, wechat = false, desktop, notice, disabled, done }: { zh: boolean; google?: boolean; wechat?: boolean; desktop?: boolean; notice?: string; disabled?: boolean; done: () => void }) {
  const [login, setLogin] = useState<{ id: string; url: string; provider: Provider } | null>(null)
  const [starting, setStarting] = useState<'' | Provider>(''), [error, setError] = useState('')
  const failed = zh ? '登录没有完成，请重试。' : 'Sign-in did not finish. Try again.'
  // done 每次渲染都可能是新函数，放进 ref，免得轮询被重新开始。
  const finished = useRef(done)
  useEffect(() => { finished.current = done }, [done])
  useEffect(() => {
    if (!login) return
    let stopped = false, timer = 0
    const poll = async () => {
      try {
        const status = await request<LoginStatus>(`/api/account/login/${encodeURIComponent(login.id)}`)
        if (stopped) return
        if (status.status === 'pending') { timer = window.setTimeout(poll, 1500); return }
        setLogin(null)
        if (status.status === 'failed') { setError(status.error || failed); return }
        finished.current()
      } catch (e) {
        if (stopped) return
        setLogin(null)
        setError((e as Error).message || failed)
      }
    }
    timer = window.setTimeout(poll, 1500)
    return () => { stopped = true; window.clearTimeout(timer) }
  }, [login, failed])
  // 没有单独的注册：Milo Cloud 在第一次登录时自动建账号。
  async function start(provider: Provider) {
    if (login || starting) return
    setError('')
    setStarting(provider)
    const redirect = !desktop
    try {
      const started = await request<{ id: string; login_url: string }>('/api/account/login', { method: 'POST', body: JSON.stringify({ register: false, redirect, provider }) })
      if (redirect) { window.location.assign(started.login_url); return }
      setLogin({ id: started.id, url: started.login_url, provider })
      // 桌面端把新窗口交给系统浏览器；下面始终留着登录链接，以防没有打开。
      openInBrowser(started.login_url)
      setStarting('')
    } catch (e) {
      setError((e as Error).message || (zh ? '无法开始登录，请重试。' : 'Could not start sign-in. Retry.'))
      setStarting('')
    }
  }
  const waiting = !!starting || !!login
  const button = (provider: Provider) => {
    const busy = starting === provider || login?.provider === provider
    const label = provider === 'google'
      ? (zh ? ['使用 Google 账号登录', '正在打开 Google 登录…', '等待在浏览器中完成登录…'] : ['Sign in with Google', 'Opening Google sign-in…', 'Waiting for sign-in in your browser…'])
      : (zh ? ['使用微信登录', '正在打开微信扫码页…', '等待用手机微信扫码…'] : ['Sign in with WeChat', 'Opening WeChat sign-in…', 'Waiting for you to scan with WeChat…'])
    return <button type="button" className={`account-google account-${provider}`} disabled={disabled || waiting} aria-busy={busy} onClick={() => void start(provider)}>
      {busy ? <LoaderCircle size={18} className="account-spin" aria-hidden="true" /> : provider === 'google' ? <GoogleMark /> : <WeChatMark />}
      <span>{login?.provider === provider ? label[2] : starting === provider ? label[1] : label[0]}</span>
    </button>
  }
  const opened = login?.provider === 'wechat'
    ? (zh ? '已在浏览器中打开微信扫码页面，用手机微信扫码确认后自动连接。' : 'WeChat sign-in opened in your browser. Scan the code with WeChat on your phone and Milo connects.')
    : (zh ? '已在浏览器中打开 Google 登录页面，登录完成后自动连接。' : 'Google sign-in opened in your browser. Milo connects when you finish.')
  return <div className="account-signin">
    {notice && !error && !waiting && <p className="account-message account-notice" role="status"><CircleAlert size={16} aria-hidden="true" /><span>{notice}</span></p>}
    {google && button('google')}
    {wechat && button('wechat')}
    {!login && <p className="account-register">{zh ? '第一次登录会自动创建 Milo Cloud 账号。' : 'Your Milo Cloud account is created the first time you sign in.'}</p>}
    {login && <p className="account-hint" role="status">{opened} <a href={login.url} target="_blank" rel="noreferrer" {...externalLink(login.url)}>{zh ? '没有打开？打开登录页面' : 'Not opened? Open the sign-in page'}<ExternalLink size={14} aria-hidden="true" /></a> <button type="button" className="account-link-button" onClick={() => setLogin(null)}>{zh ? '取消登录' : 'Cancel sign-in'}</button></p>}
    {error && <p className="account-message account-error" role="alert"><CircleAlert size={16} aria-hidden="true" /><span>{error}</span></p>}
  </div>
}
