import { createContext, useCallback, useContext, useEffect, useId, useState, type ReactNode } from 'react'
import { CircleAlert, ExternalLink, LoaderCircle } from 'lucide-react'
import { loginRequiredEvent, request } from './api'
import { useI18n } from './i18n'
import './account.css'

// 登录状态由本机后端提供：required 表示这个版本内置了团队服务地址，必须登录才能使用；
// desktop 表示在桌面外壳里，Google 登录要在系统浏览器里进行。
export type AccountView = { required: boolean; signed_in: boolean; account?: string; name?: string; picture?: string; server?: string; notice?: string; desktop?: boolean }
type LoginStatus = { status: 'pending' | 'done' | 'failed'; error?: string; account?: string }

const AccountContext = createContext<{ account: AccountView; signOut: () => Promise<void> } | null>(null)

export const useAccount = () => useContext(AccountContext)

// 多久核对一次登录状态：后端每次也会按需向团队服务核对，账号被停用后回到登录页。
const checkInterval = 5 * 60_000

// AccountGate 在内置了团队服务的版本里把住入口：没登录只显示登录页，登录后才挂载应用；
// 使用中登录失效（接口回 401、定期核对或切回窗口时发现）也回到登录页。
export function AccountGate({ children }: { children: ReactNode }) {
  const [account, setAccount] = useState<AccountView | null>(null)
  const check = useCallback(async () => {
    try { setAccount(await request<AccountView>('/api/account')) }
    // 读不到登录状态时不拦界面：接口仍由后端把关，回 401 时会再核对一次。
    catch { setAccount(value => value ?? { required: false, signed_in: false }) }
  }, [])
  useEffect(() => {
    void check()
    const onRequired = () => void check()
    const onVisible = () => { if (document.visibilityState === 'visible') void check() }
    window.addEventListener(loginRequiredEvent, onRequired)
    document.addEventListener('visibilitychange', onVisible)
    const timer = window.setInterval(onRequired, checkInterval)
    return () => { window.removeEventListener(loginRequiredEvent, onRequired); document.removeEventListener('visibilitychange', onVisible); window.clearInterval(timer) }
  }, [check])
  const signOut = useCallback(async () => { setAccount(await request<AccountView>('/api/account/logout', { method: 'POST' })) }, [])
  if (!account) return <div className="account-splash" aria-busy="true" />
  if (account.required && !account.signed_in) return <LoginScreen account={account} signedIn={check} />
  return <AccountContext.Provider value={{ account, signOut }}>{children}</AccountContext.Provider>
}

// Avatar 显示账号的 Google 头像；没有头像或加载失败时显示姓名（或邮箱）的首字母。
export function Avatar({ account, size = 28 }: { account: AccountView; size?: number }) {
  const [failed, setFailed] = useState(false)
  const label = account.name || account.account || ''
  const initial = (label.trim()[0] || '?').toUpperCase()
  const style = { width: size, height: size, fontSize: Math.round(size * 0.42) }
  // Google 的头像地址带 Referer 时可能拒绝，不发送来源。
  if (account.picture && !failed) return <img className="account-avatar" src={account.picture} alt="" style={style} referrerPolicy="no-referrer" onError={() => setFailed(true)} />
  return <span className="account-avatar account-avatar-initial" aria-hidden="true" style={style}>{initial}</span>
}

// Google 的标识按品牌要求用原色，不跟随主题。
function GoogleMark() {
  return <svg className="account-google-mark" viewBox="0 0 18 18" aria-hidden="true"><path fill="#4285F4" d="M17.64 9.2c0-.64-.06-1.25-.16-1.84H9v3.48h4.84a4.14 4.14 0 0 1-1.8 2.72v2.26h2.92c1.7-1.57 2.68-3.88 2.68-6.62z"/><path fill="#34A853" d="M9 18c2.43 0 4.47-.8 5.96-2.18l-2.92-2.26c-.8.54-1.84.86-3.04.86-2.34 0-4.33-1.58-5.04-3.7H.96v2.33A9 9 0 0 0 9 18z"/><path fill="#FBBC05" d="M3.96 10.72a5.4 5.4 0 0 1 0-3.44V4.95H.96a9 9 0 0 0 0 8.1l3-2.33z"/><path fill="#EA4335" d="M9 3.58c1.32 0 2.5.45 3.44 1.35l2.58-2.58A9 9 0 0 0 .96 4.95l3 2.33C4.67 5.16 6.66 3.58 9 3.58z"/></svg>
}

function LoginScreen({ account, signedIn }: { account: AccountView; signedIn: () => Promise<void> }) {
  const { locale } = useI18n(), zh = locale === 'zh-CN', id = useId()
  const [login, setLogin] = useState<{ id: string; url: string } | null>(null)
  const [starting, setStarting] = useState<'' | 'login' | 'register'>(''), [error, setError] = useState('')
  const failed = zh ? 'Google 登录没有完成，请重试。' : 'Google sign-in did not finish. Try again.'
  // 等浏览器里完成登录：本机后端接到回调后保存令牌，这里读到结果后重新读取登录状态进入应用。
  useEffect(() => {
    if (!login) return
    let stopped = false, timer = 0
    const poll = async () => {
      try {
        const status = await request<LoginStatus>(`/api/account/login/${encodeURIComponent(login.id)}`)
        if (stopped) return
        if (status.status === 'pending') { timer = window.setTimeout(poll, 1500); return }
        if (status.status === 'failed') { setLogin(null); setError(status.error || failed); return }
        await signedIn()
        // 进入应用后这个组件已卸载；仍在登录页（例如刚登录就被服务端拒绝）时允许重新登录。
        if (!stopped) setLogin(null)
      } catch (e) {
        if (stopped) return
        setLogin(null)
        setError((e as Error).message || failed)
      }
    }
    timer = window.setTimeout(poll, 1500)
    return () => { stopped = true; window.clearTimeout(timer) }
  }, [login, signedIn, failed])
  // 浏览器里在当前标签页跳到 Google，完成后回到 Milo；桌面端在系统浏览器里登录（Google 不允许在内嵌网页里登录），
  // 完成后外壳把窗口切回前台，这里轮询到结果后进入应用。
  async function start(intent: 'login' | 'register') {
    if (login || starting) return
    setError('')
    setStarting(intent)
    const redirect = !account.desktop
    try {
      const started = await request<{ id: string; login_url: string }>('/api/account/login', { method: 'POST', body: JSON.stringify({ register: intent === 'register', redirect }) })
      if (redirect) { window.location.assign(started.login_url); return }
      setLogin({ id: started.id, url: started.login_url })
      // 桌面端把新窗口交给系统浏览器；下面始终留着登录链接，以防没有打开。
      window.open(started.login_url, '_blank', 'noopener')
      setStarting('')
    } catch (e) {
      setError((e as Error).message || (zh ? '无法开始 Google 登录，请重试。' : 'Could not start Google sign-in. Retry.'))
      setStarting('')
    }
  }
  const host = (() => { try { return new URL(account.server || '').host } catch { return account.server || '' } })()
  const waiting = !!starting || !!login
  return <main className="account-login">
    <section aria-labelledby={`${id}-title`} aria-describedby={`${id}-description`}>
      <div className="account-logo" aria-hidden="true" />
      <h1 id={`${id}-title`}>{zh ? '登录 Milo' : 'Sign in to Milo'}</h1>
      <p id={`${id}-description`}>{zh ? '使用 Google 账号登录后开始使用。第一次使用请先注册。' : 'Sign in with your Google account to continue. Register first if this is your first time.'}</p>
      {account.notice && !error && !waiting && <p className="account-message account-notice" role="status"><CircleAlert size={16} aria-hidden="true" /><span>{account.notice}</span></p>}
      <button type="button" className="account-google" disabled={waiting} aria-busy={starting === 'login' || !!login} onClick={() => void start('login')}>
        {starting === 'login' || login ? <LoaderCircle size={18} className="account-spin" aria-hidden="true" /> : <GoogleMark />}
        <span>{login ? (zh ? '等待在浏览器中完成登录…' : 'Waiting for sign-in in your browser…') : starting === 'login' ? (zh ? '正在打开 Google 登录…' : 'Opening Google sign-in…') : (zh ? '使用 Google 账号登录' : 'Sign in with Google')}</span>
      </button>
      {!login && <p className="account-register">{zh ? '还没有账号？' : 'New to Milo?'} <button type="button" className="account-link-button" disabled={waiting} aria-busy={starting === 'register'} onClick={() => void start('register')}>{starting === 'register' ? (zh ? '正在打开 Google 注册…' : 'Opening Google sign-up…') : (zh ? '使用 Google 账号注册' : 'Register with Google')}</button></p>}
      {login && <p className="account-hint" role="status">{zh ? '已在浏览器中打开 Google 登录页面，登录完成后会自动进入 Milo。' : 'Google sign-in opened in your browser. Milo opens automatically when you finish.'} <a href={login.url} target="_blank" rel="noreferrer">{zh ? '没有打开？打开登录页面' : 'Not opened? Open the sign-in page'}<ExternalLink size={14} aria-hidden="true" /></a> <button type="button" className="account-link-button" onClick={() => setLogin(null)}>{zh ? '取消登录' : 'Cancel sign-in'}</button></p>}
      {error && <p className="account-message account-error" role="alert"><CircleAlert size={16} aria-hidden="true" /><span>{error}</span></p>}
      {host && <small className="account-server">{zh ? '团队服务' : 'Team service'} · {host}</small>}
    </section>
  </main>
}
