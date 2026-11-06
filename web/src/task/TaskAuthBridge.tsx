import { ExternalLink, KeyRound, ShieldCheck } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { request } from '../api'
import type { Task } from './model'

type AuthStart = { id: string; state: 'pending'; verification_url: string; user_code: string; expires_at: string; poll_interval: number; qrcode_url?: string }
type AuthState = { authenticated?: boolean; missing?: string[]; state?: 'pending' | 'authenticated' | 'expired' | 'scope_missing' | 'failed'; app_id?: string; console_url?: string; message?: string }
type Outcome = Pick<AuthState, 'missing' | 'app_id' | 'console_url' | 'message'>

// 常见权限的可读名称；其余权限直接显示权限名。
const larkScopeNames: Record<string, [string, string]> = { 'space:document:retrieve': ['查看云空间文件信息', 'View Drive file info'], 'space:folder:create': ['创建云空间文件夹', 'Create Drive folders'], 'space:document:move': ['移动云空间文件', 'Move Drive files'] }
// 只申请任务实际报缺的飞书权限；没写具体权限时只重新登录。
export function larkScopes(task?: Task) { return [...new Set(task?.auth_required?.provider === 'lark' ? task.auth_required.scopes || [] : [])] }

// 只认 Agent 在 task.json 写下的 auth_required，不从回复文字里猜：提到或举例飞书不会弹卡片。
export const needsLarkAuth = (task?: Task) => task?.auth_required?.provider === 'lark'

// 授权完成后代用户发出的续跑指令，以及对话里显示的系统提示。
function signedIn(zh: boolean): [string, string] {
  return [zh ? '飞书授权已完成，请继续完成刚才没做完的飞书操作。' : 'Feishu authorization is complete. Continue the unfinished Feishu work.', zh ? '飞书授权已完成，任务继续' : 'Feishu authorized; the task continues']
}

export function TaskAuthBridge({ task, active, zh, resume }: { task?: Task; active: boolean; zh: boolean; resume: (message?: string, notice?: string) => Promise<void> }) {
  const visible = needsLarkAuth(task)
  const scopes = visible ? larkScopes(task) : [], scopeKey = scopes.join(',')
  const [outcome, setOutcome] = useState<Outcome>({})
  const [authenticated, setAuthenticated] = useState<boolean>()
  const [session, setSession] = useState<AuthStart>()
  const [status, setStatus] = useState<'idle' | 'starting' | 'pending' | 'authenticated' | 'expired' | 'scope_missing' | 'failed'>('idle')
  const [error, setError] = useState('')
  const resumed = useRef(false)
  // 父组件每次渲染都会传入新的 resume；用 ref 读取最新值，避免轮询 effect 每秒被重建、永远等不到第一次检查。
  const resumeRef = useRef(resume)
  resumeRef.current = resume
  const statusURL = `/api/auth/lark${scopeKey ? `?scope=${encodeURIComponent(scopeKey)}` : ''}`
  useEffect(() => {
    setSession(undefined); setStatus('idle'); setError(''); setOutcome({}); resumed.current = false
    if (!visible || active) { setAuthenticated(undefined); return }
    let cancelled = false
    setAuthenticated(undefined)
    void request<AuthState>(statusURL).then(v => { if (!cancelled) setAuthenticated(v.authenticated === true) }).catch(() => { if (!cancelled) setAuthenticated(false) })
    return () => { cancelled = true }
  }, [visible, active, task?.id, task?.updated_at, statusURL])
  useEffect(() => {
    if (!visible || !session || status !== 'pending') return
    let cancelled = false
    const interval = window.setInterval(async () => {
      try {
        const value = await request<AuthState>(`/api/auth/lark/${encodeURIComponent(session.id)}/poll`, { method: 'POST', body: '{}' })
        if (cancelled || !value.state) return
        setStatus(value.state)
        // 授权结束但飞书没给全权限、或授权失败时停在卡片上说明原因，不自动继续。
        if (value.state === 'scope_missing' || value.state === 'failed') setOutcome({ missing: value.missing, app_id: value.app_id, console_url: value.console_url, message: value.message })
        if (value.state === 'authenticated' && !resumed.current) { resumed.current = true; await resumeRef.current(...signedIn(zh)) }
      } catch { if (!cancelled) setError(zh ? '暂时无法确认授权状态，请重试。' : 'Could not confirm authorization. Try again.') }
    }, Math.max(2, session.poll_interval) * 1000)
    return () => { cancelled = true; window.clearInterval(interval) }
  }, [visible, session, status, zh])
  if (!visible || active || authenticated === undefined) return null
  // Agent 说要授权，但本机其实已经授权（例如 Agent 误判了别的报错）：仍然给出卡片，让用户一键继续，避免对话里提到的卡片不存在。
  if (authenticated && !resumed.current) {
    const title = zh ? '飞书已授权' : 'Feishu authorized'
    return <article className="task-auth-card" aria-label={title}>
      <header><ShieldCheck size={19} /><strong>{title}</strong></header>
      <div className="task-auth-body"><p>{zh ? '本机授权状态有效，不需要再授权。点「继续任务」让 Agent 接着往下做。' : 'The local authorization is valid; nothing else is needed. Continue to let the agent proceed.'}</p>{error && <p role="alert">{error}</p>}</div>
      <footer><button type="button" disabled={status === 'starting'} onClick={() => void continueTask()}><KeyRound size={16} />{status === 'starting' ? (zh ? '正在继续...' : 'Continuing...') : (zh ? '继续任务' : 'Continue task')}</button></footer>
    </article>
  }
  if (authenticated) return null
  async function startAuthorization() {
    setStatus('starting'); setError('')
    try {
      const current = await request<AuthState>(statusURL)
      if (current.authenticated) { setAuthenticated(true); if (!resumed.current) { resumed.current = true; await resume(...signedIn(zh)) }; return }
      setOutcome({})
      setSession(await request<AuthStart>('/api/auth/lark/start', { method: 'POST', body: JSON.stringify({ scopes }) })); setStatus('pending')
    } catch { setStatus('idle'); setError(zh ? '无法启动授权，请先在「插件 → 连接器」里连接飞书。' : 'Could not start authorization. Connect Feishu in Plugins → Connectors first.') }
  }
  const scopeName = (scope: string) => larkScopeNames[scope]?.[zh ? 0 : 1] || scope
  // 飞书应用暂时开不了权限时，让 Agent 用现有权限换个方式交付，而不是卡在这里。
  async function continueWithoutScopes() {
    const names = (outcome.missing || []).map(scope => `${scopeName(scope)}（${scope}）`).join(zh ? '、' : ', ')
    setStatus('starting'); setError('')
    try { if (!resumed.current) { resumed.current = true; await resume(zh ? `飞书应用暂未开通${names || '所需的'}权限，这次补不上。不要再等待这些权限：改用当前已有的飞书权限完成交付，并在回复里说明结果和与原计划的差异。` : `The Feishu app has not enabled ${names || 'the required'} scopes, so they cannot be granted now. Do not wait for them: finish with the Feishu scopes already granted and explain the result and how it differs from the plan.`, zh ? '已跳过缺少的飞书权限，改用现有权限继续' : 'Skipped the missing Feishu scopes; continuing with existing ones') } }
    catch { resumed.current = false; setStatus('scope_missing'); setError(zh ? '暂时无法继续任务，请重试。' : 'Could not resume the task. Try again.') }
  }
  async function continueTask() {
    setStatus('starting'); setError('')
    try { if (!resumed.current) { resumed.current = true; await resume(...signedIn(zh)) } }
    catch { resumed.current = false; setStatus('idle'); setError(zh ? '暂时无法继续任务，请重试。' : 'Could not resume the task. Try again.') }
  }
  return <article className="task-auth-card" aria-label={zh ? '飞书授权' : 'Feishu authorization'}>
    <header><ShieldCheck size={19} /><strong>{zh ? '授权飞书' : 'Authorize Feishu'}</strong><span>{status === 'scope_missing' ? (zh ? '缺少权限' : 'Scopes missing') : (zh ? '待完成' : 'Required')}</span></header>
    <div className="task-auth-body">{status !== 'scope_missing' && <p>{scopes.length
      ? (zh ? `任务需要以下飞书权限：${scopes.map(scopeName).join('、')}。用飞书扫码确认授权后，任务会自动继续。` : `The task needs these Feishu scopes: ${scopes.map(scopeName).join(', ')}. Scan with Feishu to approve; the task resumes automatically.`)
      : (zh ? '飞书登录已失效，用飞书扫码重新授权后，任务会自动继续。' : 'The Feishu sign-in has expired. Scan with Feishu to authorize again; the task resumes automatically.')}</p>}
      {status === 'scope_missing' && <div className="task-auth-outcome"><p>{zh ? `授权已完成，但飞书应用${outcome.app_id ? `（${outcome.app_id}）` : ''}没有开通下面的权限，飞书在授权时把它们去掉了：` : `Authorization finished, but the Feishu app${outcome.app_id ? ` (${outcome.app_id})` : ''} has not enabled these scopes, so Feishu left them out:`}</p><ul>{(outcome.missing || []).map(scope => <li key={scope}>{scopeName(scope)}<code>{scope}</code></li>)}</ul><p>{zh ? '请在飞书开放平台为应用开通这些权限并发布新版本，然后点「重新授权」。也可以先跳过，让 Agent 用现有权限换个方式交付。' : 'Enable them for the app in the Feishu developer console and publish a new version, then authorize again. Or skip and let the agent deliver with the scopes it already has.'}</p></div>}
      {status === 'failed' && <p role="alert">{zh ? `授权没有完成：${outcome.message || '请重试。'}` : `Authorization did not complete: ${outcome.message || 'try again.'}`}</p>}
      {session && status === 'pending' && <div className="task-auth-code"><div>{session.user_code && <><small>{zh ? '授权码' : 'Authorization code'}</small><strong>{session.user_code}</strong></>}</div>{session.qrcode_url && <img src={session.qrcode_url} alt={zh ? '飞书授权二维码' : 'Feishu authorization QR code'} />}<a href={session.verification_url} target="_blank" rel="noreferrer">{zh ? '打开授权页面' : 'Open authorization page'}<ExternalLink size={15} /></a></div>}
      {error && <p role="alert">{error}</p>}
    </div>
    {(!session || ['expired', 'scope_missing', 'failed'].includes(status)) && <footer>{status === 'scope_missing' && outcome.console_url && <a className="task-auth-primary" href={outcome.console_url} target="_blank" rel="noreferrer">{zh ? '去开通权限' : 'Enable scopes'}<ExternalLink size={15} /></a>}<button type="button" disabled={status === 'starting'} onClick={() => void startAuthorization()}><KeyRound size={16} />{status === 'starting' ? (zh ? '正在准备...' : 'Preparing...') : status === 'scope_missing' || status === 'failed' || status === 'expired' ? (zh ? '重新授权' : 'Authorize again') : (zh ? '授权' : 'Authorize')}</button>{status === 'scope_missing' && <button type="button" className="task-auth-skip" onClick={() => void continueWithoutScopes()}>{zh ? '跳过并继续' : 'Skip and continue'}</button>}</footer>}
  </article>
}
