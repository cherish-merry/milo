import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Brain, Cloud, Laptop, X } from 'lucide-react'
import { MiloMark } from '../ui/BrandIcons'
import { request } from '../api'
import { CloudSignIn, useAccount } from '../Account'
import './model-settings.css'

// 推理服务里的模型：任务保存的模型值为 value（service:<id>），Agent 和工具仍在本机，只有模型调用发往服务。
export type ServiceModel = { value: string; id: string; display_name: string; description?: string; group?: string; price?: string; context_window?: number }
// account 是用 Google 登录推理服务时的账号，填写令牌连接时为空。推理服务的地址由打包内置，界面拿不到也不显示。
type ServiceCatalog = { configured: boolean; account?: string; models: ServiceModel[]; default_model?: string }
// available：这个版本内置了推理服务入口；connected：已经登录或填了令牌。
export type ServiceSettings = { available: boolean; connected: boolean; has_token: boolean; account?: string }
// 推理服务接受的认证方式，由服务端决定；legacy 表示旧版服务不告诉方式，两种都显示。
type AuthMethods = { google: boolean; wechat?: boolean; token: boolean; legacy?: boolean }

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

// 连接推理服务的状态机：地址是内置的，打开就向服务读认证方式，按服务端给的方式用 Google 登录或填写管理员分配的令牌。
// 对话框（设置页、模型选择器）和首次启动引导的行内面板共用。
export function useInferenceConnection({ zh, saved }: { zh: boolean; saved: (catalog: { models: ServiceModel[]; default_model?: string }) => void }) {
  const session = useAccount()
  const [current, setCurrent] = useState<ServiceSettings>({ available: true, connected: false, has_token: false })
  const [token, setToken] = useState(''), [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false), [error, setError] = useState('')
  const [methods, setMethods] = useState<AuthMethods | null>(null), [checking, setChecking] = useState(false)
  useEffect(() => {
    const abort = new AbortController()
    request<ServiceSettings>('/api/inference', { signal: abort.signal }).then(value => {
      setCurrent(value)
      if (value.available) void check()
    }).catch(() => {}).finally(() => { if (!abort.signal.aborted) setLoading(false) })
    return () => abort.abort()
    // check 只在打开时跑一次；失败后可以点「重试」。
  }, [])
  async function check() {
    setError('')
    setChecking(true)
    try { setMethods(await request<AuthMethods>('/api/inference/auth')) }
    catch (e) {
      setMethods(null)
      setError((e as Error).message || (zh ? '暂时连不上 Milo Cloud，请检查网络后重试。' : 'Could not reach Milo Cloud. Check your network and retry.'))
    } finally { setChecking(false) }
  }
  const ready = !!methods
  // 连接成功后读一次目录：令牌不对时当场告诉用户，而不是等到发消息才失败。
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
    if (!disconnect) {
      if (!ready) { void check(); return }
      if (!methods!.token) return
      if (!token.trim() && !(current.has_token && !current.account)) { setError(zh ? '请填写 Milo Cloud 访问令牌。' : 'Enter your Milo Cloud access token.'); return }
    }
    setSaving(true)
    try {
      if (disconnect && current.account) await session?.signOut()
      else setCurrent(await request<ServiceSettings>('/api/inference', { method: 'PUT', body: JSON.stringify(disconnect ? { disconnect: true } : token.trim() ? { token: token.trim() } : {}) }))
      setToken('')
      if (disconnect) { void session?.refresh(); saved({ models: [] }); return }
      await connected()
    } catch (e) {
      setError((e as Error).message || (zh ? '保存失败，请重试。' : 'Could not save. Retry.'))
    } finally { setSaving(false) }
  }
  const none = ready && !methods!.google && !methods!.wechat && !methods!.token
  // signIn：服务端开了 Google 或微信登录，显示登录按钮。
  const signIn = ready && (methods!.google || !!methods!.wechat)
  return { session, current, token, setToken, loading, saving, error, methods, checking, ready, none, signIn, check, submit, googleDone }
}

export function InferenceServiceDialog({ zh, close, saved }: { zh: boolean; close: () => void; saved: (catalog: { models: ServiceModel[]; default_model?: string }) => void }) {
  const id = useId(), dialog = useRef<HTMLDialogElement>(null)
  const { session, current, token, setToken, loading, saving, error, methods, checking, ready, none, signIn, check, submit, googleDone } = useInferenceConnection({ zh, saved })
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null
    const element = dialog.current!
    element.showModal()
    return () => { element.close(); if (previous?.isConnected) previous.focus() }
  }, [])
  return createPortal(<dialog ref={dialog} className="model-settings-dialog cloud-connect-dialog" aria-labelledby={`${id}-title`} aria-describedby={`${id}-description`} onCancel={event => { event.preventDefault(); if (!saving) close() }} onKeyDown={event => event.stopPropagation()}>
    <form onSubmit={event => void submit(event)} noValidate>
      <header className="cloud-connect-hero"><button type="button" className="model-dialog-close" aria-label={zh ? '关闭' : 'Close'} disabled={saving} onClick={close}><X size={20} /></button><MiloMark size={56} cloud /><h2 id={`${id}-title`}>{zh ? '连接 Milo Cloud' : 'Connect Milo Cloud'}</h2><p className="cloud-connect-lead">{zh ? 'Milo 官方云端服务，订阅后不用在本机装任何运行时就能用。' : 'Milo’s own cloud service. Subscribe to use it without installing a local runtime.'}</p></header>
      <ul id={`${id}-description`} className="cloud-connect-facts">
        <li><span aria-hidden="true"><Cloud size={16} /></span><div><b>{zh ? 'Agent 在云端运行' : 'The agent runs in the cloud'}</b><small>{zh ? '由 Milo Cloud 分配服务器和模型，按订阅使用，不按 token 计费。' : 'Milo Cloud picks the server and models for you, billed by subscription rather than per token.'}</small></div></li>
        <li><span aria-hidden="true"><Laptop size={16} /></span><div><b>{zh ? '文件和命令留在这台电脑' : 'Files and commands stay on this computer'}</b><small>{zh ? '只能访问任务的工作目录和技能目录；对话内容和 Agent 读到的文件内容会发给 Milo Cloud。' : 'Limited to the task’s folder and your skill folders. The conversation and the file contents the agent reads are sent to Milo Cloud.'}</small></div></li>
        <li><span aria-hidden="true"><Brain size={16} /></span><div><b>{zh ? '技能同步，记忆按账号隔离' : 'Skills sync; memory is per account'}</b><small>{zh ? '本机技能和远程执行过的工作区里的技能会同步过去，可在「插件 → 技能」逐个关闭；Agent 的记忆存在 Milo Cloud 上，只属于你的账号。' : 'Installed skills and those in workspaces you run remotely sync to it (turn each off under Plugins → Skills). The agent’s memory is kept on Milo Cloud, separate for your account.'}</small></div></li>
      </ul>
      <fieldset disabled={saving || loading}>
        {!current.available && <p role="alert" className="model-settings-error">{zh ? '这个版本的 Milo 没有配置 Milo Cloud，只能使用本机运行时。' : 'This Milo build has no Milo Cloud configured. Use a local runtime.'}</p>}
        {current.available && !ready && <p aria-busy={checking || loading}>{checking || loading ? (zh ? '正在连接 Milo Cloud…' : 'Connecting to Milo Cloud…') : <button type="button" onClick={() => void check()}>{zh ? '重试' : 'Retry'}</button>}</p>}
        {signIn && <CloudSignIn zh={zh} google={methods!.google} wechat={!!methods!.wechat} desktop={session?.account.desktop} notice={session?.account.notice} disabled={saving} done={() => void googleDone()} />}
        {signIn && methods!.token && <p className="inference-or">{zh ? '或者填写访问令牌' : 'Or enter an access token'}</p>}
        {ready && methods!.token && <>
          <label htmlFor={`${id}-token`}>{zh ? '令牌' : 'Token'}</label>
          <input id={`${id}-token`} type="password" value={token} onChange={event => setToken(event.target.value)} placeholder={current.has_token && !current.account ? (zh ? '已保存；留空保留' : 'Saved; leave blank to keep') : (zh ? '输入 Milo Cloud 访问令牌' : 'Enter the token you were given')} autoComplete="new-password" spellCheck={false} aria-describedby={`${id}-token-help`} />
          <p id={`${id}-token-help`}>{zh ? '令牌只保存在这台电脑的 Milo 客户端里：不会回显，不存进浏览器，也不交给 Agent，Agent 执行的命令读不到它。' : 'The token stays inside the Milo client on this computer: never shown again, never stored in the browser, and never handed to the agent, so commands it runs cannot read it.'}</p>
        </>}
        {none && <p role="alert" className="model-settings-error">{zh ? 'Milo Cloud 暂时没有开放登录，请稍后再试。' : 'Milo Cloud is not accepting sign-ins right now. Try again later.'}</p>}
      </fieldset>
      {error && <p role="alert" className="model-settings-error">{error}</p>}
      {current.available && <p className="cloud-connect-note">{zh ? '登录后在「设置 → 订阅与用量」订阅即可使用；不连接也能使用 Milo 的本机功能。' : 'Sign in, then subscribe under Settings → Subscription to start. Milo’s local features work without it.'}</p>}
      <footer>{current.connected && <button type="button" disabled={saving} onClick={event => void submit(event, true)}>{current.account ? (zh ? '退出登录并断开' : 'Sign out and disconnect') : (zh ? '断开' : 'Disconnect')}</button>}<button type="button" disabled={saving} onClick={close}>{zh ? '取消' : 'Cancel'}</button>{ready && methods!.token && <button type="submit" className="model-save" disabled={saving || loading}>{saving ? (zh ? '正在连接…' : 'Connecting…') : (zh ? '保存并连接' : 'Save and connect')}</button>}</footer>
    </form>
  </dialog>, document.body)
}
