import { useEffect, useRef, useState } from 'react'
import { ArrowLeft, Bug, ChartColumn, Globe } from 'lucide-react'
import { request } from '../api'
import { Avatar, useAccount } from '../Account'
import { PromptSettings } from './PromptSettings'
import { UsageSettings } from './UsageStats'
import { DataDirSettings } from './DataDirSettings'
import { AppUpdateSettings } from './AppUpdateSettings'
import { BetaSettings } from './features'
import { MobileAccessSettings } from './MobileAccessSettings'
import { runtimeStatusText, type RuntimeInfo } from './runtimeStatus'
import { RuntimeOverviewSettings, type OnboardingController } from './Onboarding'
import { InferenceServiceDialog, preferServiceModel, serviceRuntime, useServiceModels } from './InferenceService'
import { useConfirmation } from '../Confirmation'
import { LanguageSelect } from '../LanguageSelect'
import { useTheme, type ThemeMode } from '../theme'
import './runtime-settings.css'
export type { RuntimeInfo } from './runtimeStatus'
const preferenceKey = 'milo.task.default-runtime', draftKey = 'milo.task.draft.runtime'
function stored(key: string) { try { return localStorage.getItem(key) || '' } catch { return '' } }
function save(key: string, value: string) { try { localStorage.setItem(key, value) } catch { /* Optional local preference. */ } }
// 状态文案和就绪卡、设置页共用一套（见 runtimeStatus.ts）。
export const runtimeReason = runtimeStatusText
export function useTaskRuntimes() {
  const [runtimes, setRuntimes] = useState<RuntimeInfo[]>([]), [loading, setLoading] = useState(true), [error, setError] = useState(''), [gitMissing, setGitMissing] = useState(false), [searchDirs, setSearchDirs] = useState<string[]>([])
  const [preference, setPreference] = useState(() => stored(preferenceKey) || 'claude-code')
  const [draft, setDraft] = useState(() => stored(draftKey) || stored(preferenceKey) || 'claude-code')
  // refresh 为真时带 refresh=1 让后端重新探测本地 CLI；为假只重读（安装、登录进行中的轮询，以及动作结束后取新状态——
  // 后端在动作结束时已让探测缓存失效，重读就会重新探测）。
  const [load, setLoad] = useState({ n: 0, refresh: false })
  useEffect(() => {
    const abort = new AbortController()
    const initial = load.n === 0 || load.refresh
    if (initial) { setLoading(true); setError('') }
    request<{ runtimes: RuntimeInfo[]; git_missing?: boolean; search_dirs?: string[] }>(load.refresh ? '/api/runtimes?refresh=1' : '/api/runtimes', { signal: abort.signal }).then(value => {
      if (!Array.isArray(value?.runtimes)) throw new Error('invalid discovery response')
      if (!abort.signal.aborted) { setRuntimes(value.runtimes); setGitMissing(value.git_missing === true); setSearchDirs(Array.isArray(value.search_dirs) ? value.search_dirs : []); setError('') }
    }).catch(() => { if (!abort.signal.aborted && initial) { setRuntimes([]); setError('discovery_failed') } }).finally(() => { if (!abort.signal.aborted && initial) setLoading(false) })
    return () => abort.abort()
  }, [load])
  // Milo 替用户安装或登录时每秒重读一次状态，结束后自动停。
  const acting = runtimes.some(item => item.action?.state === 'running')
  useEffect(() => {
    if (!acting) return
    const timer = window.setInterval(() => setLoad(current => ({ n: current.n + 1, refresh: false })), 1000)
    return () => window.clearInterval(timer)
  }, [acting])
  function choose(value: string) { setDraft(value); save(draftKey, value) }
  function prefer(value: string) { setPreference(value); save(preferenceKey, value) }
  // 运行时与模型一起在模型选择器里选，新任务沿用上次的选择，不再单独重置运行时。
  return { runtimes, loading, error, gitMissing, searchDirs, preference, draft, choose, prefer, refresh: () => setLoad(current => ({ n: current.n + 1, refresh: true })), poll: () => setLoad(current => ({ n: current.n + 1, refresh: false })) }
}
export type RuntimeController = ReturnType<typeof useTaskRuntimes>
type Section = 'general' | 'usage' | 'prompts'
export function RuntimeSettings({ controller, onboarding, close, zh, focus }: { controller: RuntimeController; onboarding?: OnboardingController; close: () => void; zh: boolean; focus?: 'runtimes' | 'usage' }) {
  const [section, setSection] = useState<Section>(focus === 'usage' ? 'usage' : 'general')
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
  // 从对话里的「管理运行时」进来：滚到运行时卡片（在标题获得焦点之后，免得又被滚回顶部）。
  useEffect(() => { if (focus !== 'runtimes') return; const frame = requestAnimationFrame(() => document.getElementById('settings-runtimes')?.scrollIntoView({ block: 'start' })); return () => cancelAnimationFrame(frame) }, [focus])
  return <div className="runtime-settings-page" onKeyDown={event => { if (event.key === 'Escape') { event.stopPropagation(); void leave() } }}>
    <aside className="settings-navigation" aria-label={zh ? '设置导航' : 'Settings navigation'}>
      <button className="settings-back" onClick={() => void leave()}><ArrowLeft size={16} />{zh ? '返回工作区' : 'Back to workspace'}</button>
      <h2>{zh ? '设置' : 'Settings'}</h2>
      <nav aria-label={zh ? '设置分类' : 'Settings sections'}>
        <button aria-current={section === 'general' ? 'page' : undefined} onClick={() => void leave('general')}><Globe size={16}/>{zh ? '通用' : 'General'}</button>
        <button aria-current={section === 'usage' ? 'page' : undefined} onClick={() => void leave('usage')}><ChartColumn size={16}/>{zh ? '订阅与用量' : 'Subscription'}</button>
        {debug && <button aria-current={section === 'prompts' ? 'page' : undefined} onClick={() => void leave('prompts')}><Bug size={16}/>Prompt · Debug</button>}
      </nav>
      <small className="settings-product">Milo</small>
    </aside>
    <main className="runtime-settings" aria-labelledby="runtime-settings-title">
      <div className="settings-content">
        <header><h1 ref={heading} tabIndex={-1} id="runtime-settings-title">{section === 'prompts' ? 'Prompt · Debug' : section === 'usage' ? (zh ? '订阅与用量' : 'Subscription and usage') : (zh ? '通用' : 'General')}</h1>{section === 'general' && <p>{zh ? '个性化你的 Milo 工作区。' : 'Personalize your Milo workspace.'}</p>}{section === 'usage' && <p>{zh ? '你的 Milo Cloud 订阅和用量。' : 'Your usage of Milo Cloud.'}</p>}</header>
        {section === 'prompts' ? <PromptSettings onDirty={setPromptDirty}/> : section === 'usage' ? <UsageSettings zh={zh} connect={() => setSection('general')}/> : <><AccountSettings zh={zh}/><section><h2>{zh ? '语言' : 'Language'}</h2><div className="settings-card"><div className="settings-row"><div><strong>{zh ? '语言' : 'Language'}</strong><p>{zh ? '界面与回复语言' : 'Interface and response language'}</p></div><LanguageSelect /></div></div></section><AppearanceSettings zh={zh}/>{onboarding && <RuntimeOverviewSettings zh={zh} ob={onboarding}/>}<BetaSettings zh={zh}/><InferenceSettings zh={zh} runtimes={controller}/><MobileAccessSettings zh={zh} openBilling={() => setSection('usage')}/><DataDirSettings zh={zh}/><AppUpdateSettings zh={zh}/></>}
      </div>
    </main>{confirmation}
  </div>
}

function AppearanceSettings({ zh }: { zh: boolean }) {
  const theme = useTheme()
  const options: { id: ThemeMode; label: string }[] = [{ id: 'system', label: zh ? '跟随系统' : 'System' }, { id: 'light', label: zh ? '浅色' : 'Light' }, { id: 'dark', label: zh ? '深色' : 'Dark' }]
  return <section><h2>{zh ? '外观' : 'Appearance'}</h2><div className="settings-card"><div className="settings-row"><div><strong>{zh ? '主题' : 'Theme'}</strong><p>{zh ? '浅色、深色，或跟随系统外观自动切换' : 'Light, dark, or follow the system appearance'}</p></div><div className="theme-switch" role="radiogroup" aria-label={zh ? '主题' : 'Theme'}>{options.map(option => <button key={option.id} type="button" role="radio" aria-checked={theme.mode === option.id} onClick={() => theme.setMode(option.id)}>{option.label}</button>)}</div></div></div></section>
}

// 用 Google 或微信登录了 Milo Cloud 时显示账号；退出登录就是断开推理服务，本机功能照常可用。
function AccountSettings({ zh }: { zh: boolean }) {
  const session = useAccount(), [leaving, setLeaving] = useState(false), [error, setError] = useState('')
  if (!session?.account.signed_in) return null
  async function signOut() {
    setLeaving(true)
    setError('')
    try { await session!.signOut() }
    catch (e) { setError((e as Error).message || (zh ? '退出登录失败，请重试。' : 'Could not sign out. Retry.')); setLeaving(false) }
  }
  return <section><h2>{zh ? '账号' : 'Account'}</h2><div className="settings-card"><div className="settings-row"><div className="account-settings-identity"><Avatar account={session.account} size={40} /><div><strong>{session.account.name || (session.account.provider === 'wechat' ? (zh ? '微信用户' : 'WeChat user') : (zh ? 'Google 账号' : 'Google account'))}</strong><p className="account-settings-email">{session.account.provider === 'wechat' ? (zh ? '微信登录' : 'Signed in with WeChat') : session.account.account}</p><p>{zh ? '已登录 Milo Cloud' : 'Signed in to Milo Cloud'}</p>{error && <p role="alert">{error}</p>}</div></div><div className="settings-discovery-heading"><button type="button" disabled={leaving} onClick={() => void signOut()}>{leaving ? (zh ? '正在退出…' : 'Signing out…') : (zh ? '退出登录' : 'Sign out')}</button></div></div></div></section>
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
  return <section><h2>{'Milo Cloud'}</h2><p>{zh ? 'Milo Cloud 是 Milo 官方的云端服务，订阅后不用在本机装运行时，直接在模型里选择 Milo Cloud 的模型开始对话，按订阅使用、不按 token 计费。Agent 在云端服务器上运行，读写文件和执行命令仍在这台电脑上。不订阅也能使用本机功能。' : 'Milo Cloud is Milo’s own cloud service. With a subscription you can pick its models directly without installing a local runtime, billed by subscription rather than per token. The agent runs on its servers; reading files and running commands stay on this computer. Local features work without it.'}</p><div className="settings-card"><div className="settings-row"><div><strong>Milo Cloud</strong><p role={service.error ? 'alert' : undefined}>{status}</p></div><div className="settings-discovery-heading"><button type="button" onClick={() => setEditing(true)}>{service.configured ? (zh ? '修改' : 'Edit') : (zh ? '连接' : 'Connect')}</button></div></div></div>
    {editing && <InferenceServiceDialog zh={zh} close={() => setEditing(false)} saved={result => { setEditing(false); service.refresh(); if (result.default_model && preferServiceModel(result.default_model)) runtimes.choose(serviceRuntime) }} />}</section>
}

// token_set/env_url/env_token 由新版后端返回；旧后端只有 url，此时不显示令牌设置。
