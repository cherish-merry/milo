import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ArrowLeft, Bug, ChartColumn, Globe } from 'lucide-react'
import { request } from '../api'
import { Avatar, useAccount } from '../Account'
import { PromptSettings } from './PromptSettings'
import { UsageSettings } from './UsageStats'
import { DataDirSettings } from './DataDirSettings'
import { BetaSettings } from './features'
import { InferenceServiceDialog, preferServiceModel, serviceRuntime, useServiceModels } from './InferenceService'
import { useConfirmation } from '../Confirmation'
import { LanguageSelect } from '../LanguageSelect'
import { useTheme, type ThemeMode } from '../theme'
import './runtime-settings.css'
export type RuntimeInfo = { id: string; name: string; installed: boolean; available: boolean; task_capable: boolean; reason?: string }
const preferenceKey = 'milo.task.default-runtime', draftKey = 'milo.task.draft.runtime'
function stored(key: string) { try { return localStorage.getItem(key) || '' } catch { return '' } }
function save(key: string, value: string) { try { localStorage.setItem(key, value) } catch { /* Optional local preference. */ } }
export function runtimeReason(runtime: RuntimeInfo, zh: boolean) {
  if (runtime.available && runtime.task_capable) return zh ? '可用于新任务' : 'Ready for new tasks'
  if (!runtime.installed) return zh ? '未检测到本地安装' : 'Not installed locally'
  if (runtime.reason === 'tool_free_boundaries_unsupported') return zh ? '当前 CLI 未通过只读阶段能力验证，请更新后重新检测' : 'The current CLI failed read-only stage capability checks; update and refresh discovery'
  if (runtime.reason === 'incompatible') return zh ? 'CLI 版本不兼容，请更新后重新检测' : 'Incompatible CLI version; update and refresh discovery'
  if (runtime.reason === 'adapter_unavailable') return zh ? '运行时适配器不可用' : 'Runtime adapter unavailable'
  if (runtime.reason === 'probe_failed') return zh ? '本地探测失败，请重新检测' : 'Local discovery failed; refresh to retry'
  if (runtime.reason === 'missing_capabilities') return zh ? 'CLI 缺少所需能力' : 'CLI capabilities missing'
  if (!runtime.task_capable) return zh ? '尚未接入任务协议' : 'Task protocol not supported'
  return zh ? '本地探测失败' : 'Local discovery failed'
}
export function useTaskRuntimes() {
  const [runtimes, setRuntimes] = useState<RuntimeInfo[]>([]), [loading, setLoading] = useState(true), [error, setError] = useState('')
  const [preference, setPreference] = useState(() => stored(preferenceKey) || 'claude-code')
  const [draft, setDraft] = useState(() => stored(draftKey) || stored(preferenceKey) || 'claude-code')
  const [refreshIndex, setRefreshIndex] = useState(0)
  useEffect(() => {
    const abort = new AbortController(); setLoading(true); setError('')
    // 首次加载用后端缓存的探测结果；用户点刷新时带 refresh=1 让后端重新探测本地 CLI。
    request<{ runtimes: RuntimeInfo[] }>(refreshIndex > 0 ? '/api/runtimes?refresh=1' : '/api/runtimes', { signal: abort.signal }).then(value => { if (!Array.isArray(value?.runtimes)) throw new Error('invalid discovery response'); if (!abort.signal.aborted) setRuntimes(value.runtimes) }).catch(() => { if (!abort.signal.aborted) { setRuntimes([]); setError('discovery_failed') } }).finally(() => { if (!abort.signal.aborted) setLoading(false) })
    return () => abort.abort()
  }, [refreshIndex])
  function choose(value: string) { setDraft(value); save(draftKey, value) }
  function prefer(value: string) { setPreference(value); save(preferenceKey, value) }
  // 运行时与模型一起在模型选择器里选，新任务沿用上次的选择，不再单独重置运行时。
  return { runtimes, loading, error, preference, draft, choose, prefer, refresh: () => setRefreshIndex(n => n + 1) }
}
export type RuntimeController = ReturnType<typeof useTaskRuntimes>
type Section = 'general' | 'usage' | 'prompts'
export function RuntimeSettings({ controller, close, zh }: { controller: RuntimeController; close: () => void; zh: boolean }) {
  const [section, setSection] = useState<Section>('general')
  const [promptDirty, setPromptDirty] = useState(false), [debug, setDebug] = useState(false)
  const { confirm, confirmation } = useConfirmation()
  useEffect(() => {
    const debugParam = new URLSearchParams(window.location.search).get('debug')
    if (debugParam === null || !['', '1', 'true'].includes(debugParam)) return
    const abort = new AbortController()
    request<{ debug_prompts: boolean }>('/api/debug', { signal: abort.signal }).then(response => { if (!abort.signal.aborted) setDebug(response.debug_prompts === true) }).catch(() => {})
    return () => abort.abort()
  }, [])
  async function leave(next?: Section) { if (promptDirty && !await confirm(zh ? '丢弃未保存的 Prompt 修改？' : 'Discard unsaved Prompt changes?')) return; if (next) setSection(next); else close() }
  const heading = useRef<HTMLHeadingElement>(null)
  useEffect(() => { const previous = document.activeElement as HTMLElement | null; heading.current?.focus(); return () => { if (previous?.isConnected) previous.focus() } }, [])
  return <div className="runtime-settings-page" onKeyDown={event => { if (event.key === 'Escape') { event.stopPropagation(); void leave() } }}>
    <aside className="settings-navigation" aria-label={zh ? '设置导航' : 'Settings navigation'}>
      <button className="settings-back" onClick={() => void leave()}><ArrowLeft size={16} />{zh ? '返回工作区' : 'Back to workspace'}</button>
      <h2>{zh ? '设置' : 'Settings'}</h2>
      <nav aria-label={zh ? '设置分类' : 'Settings sections'}>
        <button aria-current={section === 'general' ? 'page' : undefined} onClick={() => void leave('general')}><Globe size={16}/>{zh ? '通用' : 'General'}</button>
        <button aria-current={section === 'usage' ? 'page' : undefined} onClick={() => void leave('usage')}><ChartColumn size={16}/>{zh ? '用量' : 'Usage'}</button>
        {debug && <button aria-current={section === 'prompts' ? 'page' : undefined} onClick={() => void leave('prompts')}><Bug size={16}/>Prompt · Debug</button>}
      </nav>
      <small className="settings-product">Milo</small>
    </aside>
    <main className="runtime-settings" aria-labelledby="runtime-settings-title">
      <div className="settings-content">
        <header><h1 ref={heading} tabIndex={-1} id="runtime-settings-title">{section === 'prompts' ? 'Prompt · Debug' : section === 'usage' ? (zh ? '用量' : 'Usage') : (zh ? '通用' : 'General')}</h1>{section === 'general' && <p>{zh ? '个性化你的 Milo 工作区。' : 'Personalize your Milo workspace.'}</p>}{section === 'usage' && <p>{zh ? '你在 Milo 推理服务上的用量。' : 'Your usage of the Milo inference service.'}</p>}</header>
        {section === 'prompts' ? <PromptSettings onDirty={setPromptDirty}/> : section === 'usage' ? <UsageSettings zh={zh} connect={() => setSection('general')}/> : <><AccountSettings zh={zh}/><section><h2>{zh ? '语言' : 'Language'}</h2><div className="settings-card"><div className="settings-row"><div><strong>{zh ? '语言' : 'Language'}</strong><p>{zh ? '界面与回复语言' : 'Interface and response language'}</p></div><LanguageSelect /></div></div></section><AppearanceSettings zh={zh}/><BetaSettings zh={zh}/><InferenceSettings zh={zh} runtimes={controller}/><DataDirSettings zh={zh}/><MiloHubSettings zh={zh}/></>}
      </div>
    </main>{confirmation}
  </div>
}

function AppearanceSettings({ zh }: { zh: boolean }) {
  const theme = useTheme()
  const options: { id: ThemeMode; label: string }[] = [{ id: 'system', label: zh ? '跟随系统' : 'System' }, { id: 'light', label: zh ? '浅色' : 'Light' }, { id: 'dark', label: zh ? '深色' : 'Dark' }]
  return <section><h2>{zh ? '外观' : 'Appearance'}</h2><div className="settings-card"><div className="settings-row"><div><strong>{zh ? '主题' : 'Theme'}</strong><p>{zh ? '浅色、深色，或跟随系统外观自动切换' : 'Light, dark, or follow the system appearance'}</p></div><div className="theme-switch" role="radiogroup" aria-label={zh ? '主题' : 'Theme'}>{options.map(option => <button key={option.id} type="button" role="radio" aria-checked={theme.mode === option.id} onClick={() => theme.setMode(option.id)}>{option.label}</button>)}</div></div></div></section>
}

// 用 Google 登录了推理服务时显示账号；退出登录就是断开推理服务，本机功能照常可用。
function AccountSettings({ zh }: { zh: boolean }) {
  const session = useAccount(), [leaving, setLeaving] = useState(false), [error, setError] = useState('')
  if (!session?.account.signed_in) return null
  async function signOut() {
    setLeaving(true)
    setError('')
    try { await session!.signOut() }
    catch (e) { setError((e as Error).message || (zh ? '退出登录失败，请重试。' : 'Could not sign out. Retry.')); setLeaving(false) }
  }
  return <section><h2>{zh ? '账号' : 'Account'}</h2><div className="settings-card"><div className="settings-row"><div className="account-settings-identity"><Avatar account={session.account} size={40} /><div><strong>{session.account.name || (zh ? 'Google 账号' : 'Google account')}</strong><p className="account-settings-email">{session.account.account}</p><p>{zh ? '已登录推理服务' : 'Signed in to the inference service'}{(() => { try { return ` · ${new URL(session.account.server || '').host}` } catch { return '' } })()}</p>{error && <p role="alert">{error}</p>}</div></div><div className="settings-discovery-heading"><button type="button" disabled={leaving} onClick={() => void signOut()}>{leaving ? (zh ? '正在退出…' : 'Signing out…') : (zh ? '退出登录' : 'Sign out')}</button></div></div></div></section>
}

function InferenceSettings({ zh, runtimes }: { zh: boolean; runtimes: RuntimeController }) {
  const service = useServiceModels(), [editing, setEditing] = useState(false)
  // 退出登录或令牌被服务端拒绝后推理服务已断开：重新读一次连接状态。
  const signedIn = !!useAccount()?.account.signed_in, seen = useRef(signedIn), { refresh } = service
  useEffect(() => { if (seen.current !== signedIn) { seen.current = signedIn; refresh() } }, [signedIn, refresh])
  const status = service.loading ? (zh ? '正在检查…' : 'Checking…')
    : service.error ? service.error
    : service.configured ? [zh ? '已连接' : 'Connected', service.account, zh ? `${service.models.length} 个模型` : `${service.models.length} models`].filter(Boolean).join(' · ')
    : (zh ? '未连接' : 'Not connected')
  return <section><h2>{zh ? '推理服务' : 'Inference service'}</h2><p>{zh ? '连接团队共用的 Milo 推理服务后，可以直接在模型里选择服务提供的模型开始对话。Agent 在推理服务器上运行，读写文件和执行命令仍在这台电脑上。不连接也能使用本机功能；连接时用 Google 登录还是填写令牌由推理服务决定。' : 'Connect the team’s shared Milo inference service to pick its models directly. The agent runs on its servers; reading files and running commands stay on this computer. Local features work without it; the service decides whether you sign in with Google or a token.'}</p><div className="settings-card"><div className="settings-row"><div><strong>Milo {zh ? '推理服务' : 'inference service'}</strong><p role={service.error ? 'alert' : undefined}>{status}</p></div><div className="settings-discovery-heading"><button type="button" onClick={() => setEditing(true)}>{service.configured ? (zh ? '修改' : 'Edit') : (zh ? '连接' : 'Connect')}</button></div></div></div>
    {editing && <InferenceServiceDialog zh={zh} close={() => setEditing(false)} saved={result => { setEditing(false); service.refresh(); if (result.default_model && preferServiceModel(result.default_model)) runtimes.choose(serviceRuntime) }} />}</section>
}

// token_set/env_url/env_token 由新版后端返回；旧后端只有 url，此时不显示令牌设置。
type MiloHubSettingsView = { url: string; token_set?: boolean; env_url?: string; env_token?: boolean; default_url?: string }
function MiloHubSettings({ zh }: { zh: boolean }) {
  const [url, setURL] = useState(''), [saved, setSaved] = useState<MiloHubSettingsView>({ url: '' }), [token, setToken] = useState(''), [clearToken, setClearToken] = useState(false), [loading, setLoading] = useState(true), [saving, setSaving] = useState(false), [message, setMessage] = useState(''), [error, setError] = useState('')
  const tokenSupported = typeof saved.token_set === 'boolean', envURL = saved.env_url || '', defaultURL = saved.default_url || ''
  function apply(value: MiloHubSettingsView) { const next = { ...value, url: value.url || '' }; setSaved(next); setURL(next.url); setToken(''); setClearToken(false) }
  useEffect(() => { const abort = new AbortController(); request<MiloHubSettingsView>('/api/milohub/settings', { signal: abort.signal }).then(apply).catch(e => { if (!abort.signal.aborted) setError((e as Error).message) }).finally(() => { if (!abort.signal.aborted) setLoading(false) }); return () => abort.abort() }, [])
  async function submit(event: FormEvent) {
    event.preventDefault(); setError(''); setMessage('')
    // 令牌绑定到保存时的服务地址；地址留空时沿用环境变量或内置的地址。
    const secret = token.trim(), target = url.trim() || (secret ? envURL || defaultURL : '')
    if (secret && !target) { setError(zh ? '保存访问令牌前请先填写服务地址。' : 'Enter the service URL before saving an access token.'); return }
    setSaving(true)
    try {
      const value = await request<MiloHubSettingsView>('/api/milohub/settings', { method: 'PUT', body: JSON.stringify({ url: target, ...(secret ? { token: secret } : {}), ...(clearToken ? { clear_token: true } : {}) }) })
      const dropped = saved.token_set === true && value.token_set === false && !clearToken
      apply(value); setMessage(dropped ? (zh ? '已保存。服务地址已换到其他主机，原访问令牌已清除；如需发布请重新填写。' : 'Saved. The service moved to a different host, so the stored access token was cleared. Enter a new one to publish.') : (zh ? '已保存，可直接浏览和发布。' : 'Saved. Browsing and publishing are ready.'))
    } catch (e) { setError((e as Error).message) } finally { setSaving(false) }
  }
  const dirty = url.trim() !== saved.url || !!token.trim() || clearToken
  return <section><h2>MiloHub</h2><p>{zh ? '配置 Flow 和技能的发布和下载来源，保存后立即生效。' : 'Configure the source used to publish and download Flows and skills. Changes apply immediately.'}</p><form className="settings-card milohub-settings" onSubmit={submit}><label className="settings-row"><div><strong>{zh ? '服务地址' : 'Service URL'}</strong><p>{envURL ? (zh ? `留空则使用环境变量 MILOHUB_URL（${envURL}）` : `Leave blank to use MILOHUB_URL (${envURL})`) : defaultURL ? (zh ? `留空则使用内置地址 ${defaultURL}` : `Leave blank to use the built-in ${defaultURL}`) : (zh ? '例如 http://127.0.0.1:8770' : 'For example, http://127.0.0.1:8770')}</p></div><input aria-label={zh ? 'MiloHub 服务地址' : 'MiloHub service URL'} type="url" placeholder={envURL || defaultURL || 'http://127.0.0.1:8770'} value={url} disabled={loading || saving} onChange={event => setURL(event.target.value)}/></label>
    {tokenSupported && <label className="settings-row"><div><strong>{zh ? '访问令牌' : 'Access token'}</strong><p>{saved.token_set ? (zh ? '已保存，留空则保留；服务地址换到其他主机时自动清除。' : 'Saved. Leave blank to keep it; it is cleared when the service moves to another host.') : saved.env_token ? (zh ? '可选。留空则使用环境变量 MILOHUB_TOKEN。' : 'Optional. Leave blank to use MILOHUB_TOKEN from the environment.') : (zh ? '可选。发布到需要授权的 MiloHub 时填写。' : 'Optional. Needed to publish to a MiloHub that requires authorization.')}</p></div><input aria-label={zh ? 'MiloHub 访问令牌' : 'MiloHub access token'} type="password" autoComplete="new-password" spellCheck={false} placeholder={saved.token_set ? (zh ? '已保存；留空保留' : 'Saved; leave blank to keep') : (zh ? '输入访问令牌' : 'Enter access token')} value={token} disabled={loading || saving || clearToken} onChange={event => setToken(event.target.value)}/></label>}
    {tokenSupported && saved.token_set && <label className="settings-row"><div><strong>{zh ? '清除已保存的令牌' : 'Clear stored token'}</strong><p>{saved.env_token ? (zh ? '清除后改用环境变量 MILOHUB_TOKEN。' : 'MILOHUB_TOKEN from the environment is used afterwards.') : (zh ? '清除后发布请求不再携带令牌。' : 'Publish requests no longer send a token afterwards.')}</p></div><input aria-label={zh ? '清除已保存的 MiloHub 访问令牌' : 'Clear stored MiloHub access token'} type="checkbox" checked={clearToken} disabled={loading || saving} onChange={event => { setClearToken(event.target.checked); if (event.target.checked) setToken('') }}/></label>}
    <div className="settings-form-actions"><span>{error ? <span role="alert">{error}</span> : message}</span><button type="submit" disabled={loading || saving || !dirty}>{saving ? (zh ? '保存中…' : 'Saving…') : (zh ? '保存' : 'Save')}</button></div></form></section>
}
