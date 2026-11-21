import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { X } from 'lucide-react'
import { request } from '../api'
import { GoogleSignIn, useAccount } from '../Account'
import './model-settings.css'

// 推理服务（milo-gateway）里的模型：任务保存的模型值为 value（service:<id>），Agent 和工具仍在本机，只有模型调用发往服务。
export type ServiceModel = { value: string; id: string; display_name: string; description?: string; group?: string; price?: string; context_window?: number }
// account 是用 Google 登录推理服务时的账号，填写令牌连接时为空。
type ServiceCatalog = { configured: boolean; url?: string; account?: string; models: ServiceModel[]; default_model?: string }
// default_url 是还没连接时预先填好的地址（打包时内置的默认推理服务）。
type ServiceSettings = { url: string; has_token: boolean; account?: string; default_url?: string }
// 推理服务接受的认证方式，由服务端决定；legacy 表示旧版服务不告诉方式，两种都显示。
type AuthMethods = { google: boolean; token: boolean; legacy?: boolean }

export const isServiceModel = (value: string) => value.startsWith('service:')

// 推理服务的模型在远程运行时执行：Agent 在推理服务器上运行，读写文件和执行命令回到这台电脑。
// 推理服务只认模型，不区分 Claude Code 和 Codex（与后端 runner.ServiceRuntime 一致）。
export const serviceRuntime = 'remote'

export function useServiceModels(enabled = true) {
  const [revision, setRevision] = useState(0)
  const [state, setState] = useState<{ revision: number; data?: ServiceCatalog; error?: string }>({ revision: -1 })
  useEffect(() => {
    if (!enabled) return
    const abort = new AbortController()
    request<ServiceCatalog>(`/api/inference/models${revision ? '?refresh=1' : ''}`, { signal: abort.signal })
      .then(data => { if (!abort.signal.aborted) setState({ revision, data: { ...data, models: Array.isArray(data?.models) ? data.models : [] } }) })
      .catch(e => { if (!abort.signal.aborted) setState({ revision, error: (e as Error).message }) })
    return () => abort.abort()
  }, [enabled, revision])
  const current = state.revision === revision ? state : undefined
  return {
    configured: !!current?.data?.configured,
    account: current?.data?.account || '',
    models: current?.data?.models || [],
    defaultModel: current?.data?.default_model || '',
    loading: enabled && !current,
    error: current?.error || '',
    refresh: () => setRevision(value => value + 1),
  }
}

// 新任务的运行时和模型存在本地草稿里；第一次连上推理服务、还没选过模型时，改用服务推荐的模型，打开即可对话。
// 返回是否改动了草稿，调用方据此同步内存里的运行时选择。
export function preferServiceModel(value: string) {
  try {
    const runtime = localStorage.getItem('milo.task.draft.runtime') || serviceRuntime
    if (localStorage.getItem(`milo.task.draft.model.${runtime}`)) return false
    localStorage.setItem('milo.task.draft.runtime', serviceRuntime)
    localStorage.setItem(`milo.task.draft.model.${serviceRuntime}`, value)
    return true
  } catch { return false }
}

const normalize = (value: string) => value.trim().replace(/\/+$/, '')

function validServiceURL(value: string) {
  try { const parsed = new URL(value); return ['http:', 'https:'].includes(parsed.protocol) && !parsed.username && !parsed.password }
  catch { return false }
}

// 连接推理服务的状态机：先填地址，再按服务端给的认证方式用 Google 登录或填写管理员分配的令牌。
// 对话框（设置页、模型选择器）和首次启动引导的行内面板共用。
export function useInferenceConnection({ zh, saved }: { zh: boolean; saved: (catalog: { models: ServiceModel[]; default_model?: string }) => void }) {
  const session = useAccount()
  const [current, setCurrent] = useState<ServiceSettings>({ url: '', has_token: false })
  const [url, setURL] = useState(''), [token, setToken] = useState(''), [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false), [error, setError] = useState('')
  // methods 对应 checked 这个地址；地址改了要重新检查。
  const [methods, setMethods] = useState<AuthMethods | null>(null), [checked, setChecked] = useState(''), [checking, setChecking] = useState(false)
  useEffect(() => {
    const abort = new AbortController()
    request<ServiceSettings>('/api/inference', { signal: abort.signal }).then(value => {
      setCurrent(value)
      const initial = value.url || value.default_url || ''
      setURL(initial)
      if (initial) void check(initial)
    }).catch(() => {}).finally(() => { if (!abort.signal.aborted) setLoading(false) })
    return () => abort.abort()
    // check 只在打开时按已保存的地址跑一次。
  }, [])
  const invalidURL = zh ? '请填写有效的服务地址，例如 https://milo.example.com' : 'Enter a valid service URL, for example https://milo.example.com'
  async function check(value = url) {
    const target = normalize(value)
    setError('')
    if (!validServiceURL(target)) { setError(invalidURL); return }
    setChecking(true)
    try {
      setMethods(await request<AuthMethods>(`/api/inference/auth?url=${encodeURIComponent(target)}`))
      setChecked(target)
    } catch (e) {
      setMethods(null)
      setError((e as Error).message || (zh ? '连不上推理服务，请检查服务地址和网络。' : 'Could not reach the service. Check the URL and network.'))
    } finally { setChecking(false) }
  }
  const ready = !!methods && checked === normalize(url)
  // 连接成功后读一次目录：地址或令牌不对时当场告诉用户，而不是等到发消息才失败。
  async function connected() {
    const catalog = await request<ServiceCatalog>('/api/inference/models?refresh=1')
    void session?.refresh()
    saved(catalog)
  }
  async function googleDone() {
    try { await connected() }
    catch (e) { setError((e as Error).message || (zh ? '连接失败，请重试。' : 'Could not connect. Retry.')) }
  }
  async function submit(event: React.FormEvent, disconnect = false) {
    event.preventDefault()
    if (saving) return
    setError('')
    const target = disconnect ? '' : normalize(url)
    if (target) {
      if (!validServiceURL(target)) { setError(invalidURL); return }
      if (!ready) { void check(); return }
      if (!methods!.token) return
      const sameOrigin = (() => { try { return new URL(target).origin === new URL(current.url).origin } catch { return false } })()
      if (!token.trim() && !(current.has_token && sameOrigin && !current.account)) { setError(zh ? '请填写推理服务管理员分配给你的令牌。' : 'Enter the token issued by the service administrator.'); return }
    }
    setSaving(true)
    try {
      if (disconnect && current.account) await session?.signOut()
      else await request<ServiceSettings>('/api/inference', { method: 'PUT', body: JSON.stringify({ url: target, ...(token.trim() ? { token: token.trim() } : {}) }) })
      setToken('')
      if (!target) { void session?.refresh(); saved({ models: [] }); return }
      await connected()
    } catch (e) {
      setError((e as Error).message || (zh ? '保存失败，请重试。' : 'Could not save. Retry.'))
    } finally { setSaving(false) }
  }
  const none = ready && !methods!.google && !methods!.token
  // 换个地址：回到填地址那一步。
  const reset = () => { setMethods(null); setChecked(''); setError('') }
  return { session, current, url, setURL, token, setToken, loading, saving, error, methods, checked, checking, ready, none, check, submit, googleDone, reset }
}

export function InferenceServiceDialog({ zh, close, saved }: { zh: boolean; close: () => void; saved: (catalog: { models: ServiceModel[]; default_model?: string }) => void }) {
  const id = useId(), dialog = useRef<HTMLDialogElement>(null)
  const { session, current, url, setURL, token, setToken, loading, saving, error, methods, checked, checking, ready, none, check, submit, googleDone } = useInferenceConnection({ zh, saved })
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null
    const element = dialog.current!
    element.showModal()
    return () => { element.close(); if (previous?.isConnected) previous.focus() }
  }, [])
  return createPortal(<dialog ref={dialog} className="model-settings-dialog" aria-labelledby={`${id}-title`} aria-describedby={`${id}-description`} onCancel={event => { event.preventDefault(); if (!saving) close() }} onKeyDown={event => event.stopPropagation()}>
    <form onSubmit={event => void submit(event)} noValidate>
      <header><h2 id={`${id}-title`}>{zh ? '连接 Milo 推理服务' : 'Connect the Milo inference service'}</h2><button type="button" className="model-dialog-close" aria-label={zh ? '关闭' : 'Close'} disabled={saving} onClick={close}><X size={20} /></button></header>
      <p id={`${id}-description`}>{zh ? '推理服务由团队共用：Agent 在服务端的推理服务器上运行，由哪台机器处理由服务端分配。读写文件和执行命令回到这台电脑，只能访问任务的工作目录和技能目录。对话内容、Agent 读取的文件内容会发送给推理服务；本机已安装的技能（Claude Code、Codex 和通用目录）和远程执行过的工作区里的技能会同步过去（可在「插件 → 技能」里逐个关闭）。Agent 的记忆保存在推理服务上，按你的账号隔离。不连接也能使用 Milo 的本机功能；怎么认证由推理服务决定。' : 'The shared inference service runs the agent on its servers and picks the machine for each turn. Reading files and running commands happen on this computer, limited to the task’s folder and your skill folders. The conversation and the file contents the agent reads are sent to the service; installed skills (Claude Code, Codex and shared folders) and those in workspaces you run remotely are synced to it (turn each off under Plugins → Skills). The agent’s memory is kept on the service, separate for your account. Milo’s local features work without it; the service decides how you sign in.'}</p>
      <fieldset disabled={saving || loading}>
        <label htmlFor={`${id}-url`}>{zh ? '服务地址' : 'Service URL'}</label>
        <div className="inference-url-row">
          <input id={`${id}-url`} type="url" value={url} onChange={event => setURL(event.target.value)} onBlur={() => { if (normalize(url) && normalize(url) !== checked && validServiceURL(normalize(url))) void check() }} onKeyDown={event => { if (event.key === 'Enter' && !ready) { event.preventDefault(); void check() } }} placeholder="https://milo.example.com" autoComplete="off" spellCheck={false} />
          {!ready && <button type="button" disabled={checking || !url.trim()} aria-busy={checking} onClick={() => void check()}>{checking ? (zh ? '正在检查…' : 'Checking…') : (zh ? '下一步' : 'Next')}</button>}
        </div>
        {ready && methods!.google && <GoogleSignIn zh={zh} url={checked} desktop={session?.account.desktop} notice={session?.account.notice} disabled={saving} done={() => void googleDone()} />}
        {ready && methods!.google && methods!.token && <p className="inference-or">{zh ? '或者填写管理员分配的令牌' : 'Or enter a token from your administrator'}</p>}
        {ready && methods!.token && <>
          <label htmlFor={`${id}-token`}>{zh ? '令牌' : 'Token'}</label>
          <input id={`${id}-token`} type="password" value={token} onChange={event => setToken(event.target.value)} placeholder={current.has_token && !current.account ? (zh ? '已保存；留空保留' : 'Saved; leave blank to keep') : (zh ? '输入管理员分配给你的令牌' : 'Enter the token you were given')} autoComplete="new-password" spellCheck={false} aria-describedby={`${id}-token-help`} />
          <p id={`${id}-token-help`}>{zh ? '令牌只保存在这台电脑的 Milo 客户端里：不会回显，不存进浏览器，也不交给 Agent，Agent 执行的命令读不到它。内网地址可以用 http，其他地址需要 https。' : 'The token stays inside the Milo client on this computer: never shown again, never stored in the browser, and never handed to the agent, so commands it runs cannot read it. Private network addresses may use http; others need https.'}</p>
        </>}
        {none && <p role="alert" className="model-settings-error">{zh ? '这个推理服务现在没有开放任何认证方式，请联系管理员。' : 'This service does not accept any sign-in method right now. Contact your administrator.'}</p>}
      </fieldset>
      {error && <p role="alert" className="model-settings-error">{error}</p>}
      <footer>{current.url && <button type="button" disabled={saving} onClick={event => void submit(event, true)}>{current.account ? (zh ? '退出登录并断开' : 'Sign out and disconnect') : (zh ? '断开' : 'Disconnect')}</button>}<button type="button" disabled={saving} onClick={close}>{zh ? '取消' : 'Cancel'}</button>{ready && methods!.token && <button type="submit" className="model-save" disabled={saving || loading}>{saving ? (zh ? '正在连接…' : 'Connecting…') : (zh ? '保存并连接' : 'Save and connect')}</button>}</footer>
    </form>
  </dialog>, document.body)
}
