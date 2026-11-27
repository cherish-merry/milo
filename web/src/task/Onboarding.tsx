import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Bug, Check, Compass, FileText, LoaderCircle, ScanSearch, Sparkles, Table2 } from 'lucide-react'
import { MiloMark, RuntimeIcon } from '../ui/BrandIcons'
import { request } from '../api'
import { openInBrowser } from '../externalLink'
import { CloudSignIn } from '../Account'
import { isWindows } from '../platform'
import { preferServiceModel, serviceRuntime, useInferenceConnection, useServiceModels, type ServiceSettings } from './InferenceService'
import type { RuntimeController } from './RuntimeSettings'
import { baseRuntimeStatus, cancelRuntimeAction, linkRuntime, openModelMenu, openRuntimeSettings, fetchRuntimeLog, localRuntimeOrder, managedRuntimes, runtimeBinary, runtimeDot, runtimeName, runtimeReady, runtimeRowAction, runtimeStatus, runtimeStatusText, runtimeVendor, startRuntimeAction, submitRuntimeCode, type RuntimeActionKind, type RuntimeInfo, type RuntimeStatus, type StatusDot } from './runtimeStatus'
import './onboarding.css'

// 首次启动引导：新任务页欢迎语下面一张就绪卡，列出能接的运行时和各自的状态，每行一个按钮；
// 安装、登录、连接都在行里完成。任一运行时就绪，引导结束（后端记在 settings/onboarding.json），回到普通的新任务页。
// 之后的启动里当前运行时失效时，只在输入框上方出一条提示，不重新展开卡片。

export type OnboardingSettings = { completed_at?: string; runtime?: string }
// 推理服务一行的状态：not_configured 这个版本没有内置推理服务；default_url 内置了、还没登录；ready 已登录且目录读得到；expired 读目录失败。
export type ServiceStatus = 'checking' | 'not_configured' | 'default_url' | 'ready' | 'expired'

const serviceName = (zh: boolean) => 'Milo Cloud'

// fresh：任务列表读到后是否一个任务都没有（新用户）；还没读到时为 undefined。新用户首次启动弹出全屏启动引导（StartupGuide），
// 老用户（已经有任务）不弹，沿用原来的静默完成。
export function useOnboarding({ runtimes, currentRuntime, chooseRuntime, fresh }: { runtimes: RuntimeController; currentRuntime: string; chooseRuntime: (id: string) => void; fresh?: boolean }) {
  // undefined 还没读到；null 读不到（旧后端没有这个接口），当作已完成，不打扰。
  const [settings, setSettings] = useState<OnboardingSettings | null>()
  const [service, setService] = useState<ServiceSettings>()
  const [serviceTick, setServiceTick] = useState(0)
  // 失效提示点“换一个”、设置页点“重新显示引导”：展开卡片；收起时若已有运行时就绪，引导随即完成。
  const [expanded, setExpanded] = useState(false)
  // guide：全屏启动引导开着。decided：要不要弹引导已经定了（设置和任务列表都读到之后）；定之前不自动选运行时、不自动完成，免得抢在引导前面。
  // guided：这次启动弹过引导。弹过的，用户点「先看看界面」关掉后也不再自动选运行时、不自动完成（选择权在用户），还没有任务时下次启动再弹。
  const [guide, setGuide] = useState(false), [decided, setDecided] = useState(false), [guided, setGuided] = useState(false)
  const openGuide = () => { setGuide(true); setGuided(true) }
  const catalog = useServiceModels()
  useEffect(() => {
    const abort = new AbortController()
    request<OnboardingSettings>('/api/settings/onboarding', { signal: abort.signal }).then(value => { if (!abort.signal.aborted) setSettings(value || {}) }).catch(() => { if (!abort.signal.aborted) setSettings(null) })
    return () => abort.abort()
  }, [])
  useEffect(() => {
    const abort = new AbortController()
    // 读不到（旧后端、网络错）按没配置处理，推理服务一行的状态才能定下来。
    request<ServiceSettings>('/api/inference', { signal: abort.signal }).then(value => { if (!abort.signal.aborted) setService(value) }).catch(() => { if (!abort.signal.aborted) setService(current => current || { available: false, connected: false, has_token: false }) })
    return () => abort.abort()
  }, [serviceTick])
  const refreshService = () => { setServiceTick(n => n + 1); catalog.refresh() }
  // 重读目录的那一瞬间保持上一次的状态，卡片不闪。
  const computed: ServiceStatus = !service || catalog.loading ? 'checking' : catalog.error && service.connected ? 'expired' : catalog.configured ? 'ready' : service.available ? 'default_url' : 'not_configured'
  const lastStatus = useRef<ServiceStatus>('checking')
  if (computed !== 'checking') lastStatus.current = computed
  const serviceStatus = computed === 'checking' ? lastStatus.current : computed
  const local = localRuntimeOrder.map(id => runtimes.runtimes.find(item => item.id === id)).filter((item): item is RuntimeInfo => !!item)
  const readyLocal = local.filter(runtimeReady)
  const anyReady = readyLocal.length > 0 || serviceStatus === 'ready'
  const completed = settings === null || !!settings?.completed_at
  const loaded = settings !== undefined
  useEffect(() => {
    if (decided || !loaded) return
    if (completed) { setDecided(true); return }
    if (fresh === undefined) return
    setDecided(true)
    if (fresh) openGuide()
  }, [decided, loaded, completed, fresh])
  const detecting = runtimes.loading && runtimes.runtimes.length === 0
  const currentInfo = currentRuntime === serviceRuntime ? undefined : runtimes.runtimes.find(item => item.id === currentRuntime)
  const currentReady = currentRuntime === serviceRuntime ? serviceStatus === 'ready' : runtimeReady(currentInfo)
  const firstReady = readyLocal.find(item => item.id === currentRuntime) || readyLocal[0]
  const firstReadyID = firstReady?.id, defaultModel = catalog.defaultModel
  // 要不要引导，等设置、本机运行时、推理服务三样都有结果再下结论；期间按普通页面显示，已有运行时的老用户不会看到卡片闪一下。
  const settled = loaded && !detecting && serviceStatus !== 'checking'
  // 引导中或卡片展开着：任一运行时就绪而当前选的不能用，就换到就绪的那个；推理服务同时选上它推荐的模型。
  useEffect(() => {
    // 启动引导里由用户自己选运行时（用户 11-23：选择权在用户），这里不替他换。
    if (!loaded || !decided || guided || (completed && !expanded) || !anyReady || currentReady) return
    if (firstReadyID) chooseRuntime(firstReadyID)
    else { if (defaultModel) preferServiceModel(defaultModel); chooseRuntime(serviceRuntime) }
  }, [loaded, decided, guided, completed, expanded, anyReady, currentReady, firstReadyID, defaultModel, chooseRuntime])
  // 引导只做一件事：接上一个运行时。有运行时就绪，引导就结束并记到后端，不等第一条消息；卡片是用户主动展开的就等他收起。
  const readyRuntime = firstReadyID || (serviceStatus === 'ready' ? serviceRuntime : '')
  const finishing = useRef(false)
  useEffect(() => {
    if (!settled || !decided || guided || completed || expanded || !readyRuntime || finishing.current) return
    finishing.current = true
    const done = { completed_at: new Date().toISOString(), runtime: readyRuntime }
    request<OnboardingSettings>('/api/settings/onboarding', { method: 'PUT', body: JSON.stringify({ runtime: readyRuntime }) })
      .then(value => setSettings(value?.completed_at ? value : done), () => setSettings(done))
      .finally(() => { finishing.current = false })
  }, [settled, decided, guided, completed, expanded, readyRuntime])
  const showCard = loaded && decided && !guide && (expanded || (settled && !completed && !anyReady))
  const blocked = settled && !completed && !anyReady
  // 之后的启动：当前选中的运行时失效（登录过期、CLI 被卸载、令牌失效）。
  const stale = settled && completed && !expanded && runtimes.runtimes.length > 0 && !currentReady && (currentRuntime === serviceRuntime || !!currentInfo)
  return {
    runtimes, settings, loaded, completed, detecting, local, service, serviceStatus, catalog, refreshService, anyReady, readyLocal, firstReady, currentRuntime, currentInfo, currentReady, showCard, blocked, stale, expanded, setExpanded, chooseRuntime,
    guide,
    // 「先看看界面」：关掉引导，不算完成；下次启动（还没有任务时）再弹。
    closeGuide: () => setGuide(false),
    // 引导最后一步「开始使用」：记下用户选的运行时并完成。
    finishGuide: async (runtime: string) => {
      const done = { completed_at: new Date().toISOString(), runtime }
      try { const value = await request<OnboardingSettings>('/api/settings/onboarding', { method: 'PUT', body: JSON.stringify({ runtime }) }); setSettings(value?.completed_at ? value : done) } catch { setSettings(done) }
      setGuide(false)
    },
    // 兜底：第一个任务建好时后端也会记完成，这里同步。
    complete: () => setSettings(current => current?.completed_at ? current : { completed_at: new Date().toISOString(), runtime: currentRuntime }),
    // 设置页“重新显示引导”：清掉记录，打开全屏启动引导。
    reset: async () => { await request<void>('/api/settings/onboarding', { method: 'DELETE' }); setSettings({}); openGuide() },
  }
}
export type OnboardingController = ReturnType<typeof useOnboarding>

export type Row = { id: string; info?: RuntimeInfo }
export const asRow = (info: RuntimeInfo): Row => ({ id: info.id, info })
// 启动引导里就绪的行给「用这个」，由用户自己选（用户 11-23：选择权在用户，不默认 Claude）；value 是已选的运行时。
export type RowPick = { value: string; choose: (id: string) => void }

// 推荐顺序（设计稿第 4 节）：装了没登录的本机运行时排第一；否则有服务地址时推理服务排第一；都没有时 Claude Code 第一。
// Grok、DeepSeek 收在“更多运行时”里。第一行就是推荐行，唯一的主按钮在它上面。
function orderRows(local: RuntimeInfo[], serviceStatus: ServiceStatus) {
  const managed = managedRuntimes.map(id => local.find(item => item.id === id)).filter((item): item is RuntimeInfo => !!item)
  const manual = local.filter(item => !managedRuntimes.includes(item.id))
  const loginRequired = local.find(item => baseRuntimeStatus(item) === 'login_required')
  const service: Row = { id: serviceRuntime }
  const serviceFirst = serviceStatus === 'default_url' || serviceStatus === 'expired' || serviceStatus === 'ready'
  let main: Row[]
  if (loginRequired) main = [asRow(loginRequired), ...(serviceFirst ? [service] : []), ...managed.filter(item => item.id !== loginRequired.id).map(asRow), ...(serviceFirst ? [] : [service])]
  else if (serviceFirst) main = [service, ...managed.map(asRow)]
  else main = [...managed.map(asRow), service]
  // 这个版本没有内置推理服务：没有可连的入口，不显示这一行。
  if (serviceStatus === 'not_configured') main = main.filter(item => item.id !== serviceRuntime)
  return { main, more: manual.filter(item => item.id !== loginRequired?.id).map(asRow), recommended: main[0]?.id || '' }
}

// 手动安装时先说清为什么不能一键装：Grok 官方安装脚本只有 macOS / Linux 版；DeepSeek 官方只发 npm 包，要 Node 24.9 以上。
function manualReason(id: string, zh: boolean) {
  if (id === 'grok' && isWindows) return zh ? 'Grok 官方的安装脚本只支持 macOS 和 Linux，Windows 上要手动装。' : 'Grok’s official installer only supports macOS and Linux, so install it by hand on Windows. '
  if (id === 'deepseek') return zh ? 'DeepSeek 官方只发布了 npm 包，需要 Node 24.9 以上；装好 Node 后点「重新检测」就能一键安装，也可以手动装。' : 'DeepSeek ships only as an npm package and needs Node 24.9 or later. Install Node, then click “Detect again” for one-click install — or install it by hand. '
  return zh ? '这个运行时没有一键安装。' : 'This runtime has no one-click install. '
}

type Panel = { id: string; kind: 'install' | 'copied' | 'installed' | 'manual' | 'connect' | 'link' }

export function OnboardingCard({ ob, zh }: { ob: OnboardingController; zh: boolean }) {
  const { main, more, recommended } = orderRows(ob.local, ob.serviceStatus)
  const [showMore, setShowMore] = useState(false)
  return <section className="onboarding-card" role="region" aria-label={zh ? '开始之前' : 'Before you start'}>
    <header className="onboarding-head">
      <div className="onboarding-head-text">
        <div className="onboarding-eyebrow">{zh ? '开始之前' : 'BEFORE YOU START'}</div>
        <h2>{zh ? '先接上一个运行时' : 'Connect a runtime first'}</h2>
        <p>{zh ? 'Milo 自己不带模型。接上一个就能开始，之后随时在输入框的模型选择器里换。' : 'Milo ships without a model. Connect one to get started; you can switch any time in the model selector.'}</p>
      </div>
      {ob.anyReady && <button type="button" className="onboarding-btn is-ghost is-sm" onClick={() => ob.setExpanded(false)}>{zh ? '收起' : 'Collapse'}</button>}
    </header>
    <OnboardingRows ob={ob} zh={zh} rows={showMore ? [...main, ...more] : main} recommended={recommended} />
    <footer className="onboarding-more">
      <span>{zh ? '运行时装在你的电脑或团队的服务器上，Milo 不内置。' : 'Runtimes live on your computer or your team’s server; Milo does not bundle one.'}</span>
      {more.length > 0 && <button type="button" className="onboarding-link" onClick={() => setShowMore(value => !value)}>{showMore ? (zh ? '收起更多运行时' : 'Fewer runtimes') : (zh ? `更多运行时：${more.map(row => runtimeName(row.info!)).join('、')} ›` : `More runtimes: ${more.map(row => runtimeName(row.info!)).join(', ')} ›`)}</button>}
    </footer>
  </section>
}

// 一组运行时行：一次只展开一行的面板；安装完成自动换成“登录”面板，就绪了自动收起。就绪卡和设置页共用。
export function OnboardingRows({ ob, zh, rows, recommended, compact, pick }: { ob: OnboardingController; zh: boolean; rows: Row[]; recommended: string; compact?: boolean; pick?: RowPick }) {
  const [panel, setPanel] = useState<Panel | null>(null)
  const [error, setError] = useState<{ id: string; text: string } | null>(null)
  const previous = useRef<Record<string, RuntimeStatus>>({})
  useEffect(() => {
    for (const info of ob.local) {
      const before = previous.current[info.id], now = runtimeStatus(info)
      if (before === 'installing' && now === 'login_required') setPanel({ id: info.id, kind: 'installed' })
      if (before && before !== now && now === 'ready') setPanel(current => current?.id === info.id ? null : current)
      previous.current[info.id] = now
    }
  }, [ob.local])
  const open = (next: Panel) => { setPanel(next); setError(null) }
  const close = () => setPanel(null)
  return <div className={`onboarding-rows${compact ? ' is-compact' : ''}`}>
    {rows.map((row, index) => row.info
      ? <LocalRow key={row.id} info={row.info} zh={zh} ob={ob} index={index} recommended={row.id === recommended} compact={compact} pick={pick} panel={panel?.id === row.id ? panel : null} open={open} close={close} error={error?.id === row.id ? error.text : ''} setError={text => setError(text ? { id: row.id, text } : null)} />
      : <ServiceRow key={row.id} zh={zh} ob={ob} index={index} recommended={row.id === recommended} compact={compact} pick={pick} isOpen={panel?.id === serviceRuntime} open={() => open({ id: serviceRuntime, kind: 'connect' })} close={close} />)}
    {ob.detecting && <p className="onboarding-detecting" role="status"><LoaderCircle size={14} className="onboarding-spin" aria-hidden="true" />{zh ? '正在检测本机运行时…' : 'Detecting local runtimes…'}</p>}
  </div>
}

function Dot({ kind }: { kind: StatusDot }) { return <span className={`onboarding-dot is-${kind}`} aria-hidden="true" /> }

function PickButton({ id, name, pick, zh }: { id: string; name: string; pick: RowPick; zh: boolean }) {
  const picked = pick.value === id
  return <button type="button" className={`onboarding-btn is-pick${picked ? ' is-picked' : ''}`} aria-pressed={picked} aria-label={zh ? `用 ${name}` : `Use ${name}`} onClick={() => pick.choose(id)}>{picked ? <><Check size={14} aria-hidden="true" />{zh ? '已选' : 'Selected'}</> : (zh ? '用这个' : 'Use this')}</button>
}

function LocalRow({ info, zh, ob, index, recommended, compact, pick, panel, open, close, error, setError }: { info: RuntimeInfo; zh: boolean; ob: OnboardingController; index: number; recommended: boolean; compact?: boolean; pick?: RowPick; panel: Panel | null; open: (panel: Panel) => void; close: () => void; error: string; setError: (text: string) => void }) {
  const { runtimes } = ob
  const status = runtimeStatus(info), action = runtimeRowAction(info, zh), name = runtimeName(info), vendor = runtimeVendor(info.id)
  const [log, setLog] = useState('')
  const command = info.install_command || ''
  const url = info.action?.url || ''
  async function run(kind: RuntimeActionKind) {
    setError('')
    try { await startRuntimeAction(info.id, kind); runtimes.poll(); if (kind === 'install') open({ id: info.id, kind: 'install' }); else close() }
    catch (e) { setError((e as Error).message || (zh ? '没能开始，请重试。' : 'Could not start. Retry.')) }
  }
  async function cancel() { try { await cancelRuntimeAction(info.id) } catch { /* 已经结束了 */ } runtimes.poll(); close() }
  const copy = async () => { try { await navigator.clipboard.writeText(command) } catch { /* 剪贴板不可用时命令仍显示在面板里 */ } }
  const showLog = async (kind: RuntimeActionKind) => setLog(await fetchRuntimeLog(info.id, kind) || (zh ? '（没有日志）' : '(no log)'))
  // 进行中和失败时行末是“取消 / 重试”，不是“收起”；面板由状态决定显示。
  const busyOrFailed = status === 'installing' || status === 'logging_in' || status === 'install_failed' || status === 'login_failed'
  const collapsible = !!panel && panel.kind !== 'installed' && !busyOrFailed
  function click() {
    if (!action) return
    if (action.kind === 'cancel') return void cancel()
    if (action.kind === 'login') return void run('login')
    if (action.kind === 'retry') return void run(info.action?.kind || 'login')
    if (action.kind === 'install') return collapsible ? close() : open({ id: info.id, kind: 'install' })
    if (action.kind === 'manual') return collapsible ? close() : open({ id: info.id, kind: 'manual' })
    if (action.kind === 'link') return collapsible ? close() : open({ id: info.id, kind: 'link' })
  }
  const binary = runtimeBinary(info.id, info)
  const [linking, setLinking] = useState(false)
  async function link() {
    setError(''); setLinking(true)
    try { await linkRuntime(info.id); close(); runtimes.refresh() } catch (e) { setError(teamLikeError(e) || (zh ? '没能加进去，请复制命令自己运行。' : 'Could not add it. Copy the command and run it yourself.')) } finally { setLinking(false) }
  }
  const copyLink = async () => { try { await navigator.clipboard.writeText(info.link_command || '') } catch { /* 命令仍显示在面板里 */ } }
  // 检测不到时说清机制：Milo 按命令名在 PATH 里找，终端里能直接运行这个命令就能检测到（四个运行时都一样）。
  const pathNote = zh ? `已经装过？Milo 是在 PATH 里找 ${binary} 命令的，终端里能直接运行 ${binary} 就能检测到。` : `Already installed? Milo looks for the ${binary} command on PATH; if ${binary} runs in a terminal, Milo finds it.`
  const installIntro = zh
    ? `Milo 会运行 ${vendor} 官方的安装脚本，${status === 'incompatible' ? `把 ${name} 更新到最新版` : `把 ${name} 装到你的用户目录${isWindows ? '' : '（~/.local/bin）'}`}，之后由它自己更新。装好后还需要登录一次。${runtimes.gitMissing ? ' 没有检测到 Git for Windows：也能用，Agent 执行命令时会走 PowerShell。' : ''}`
    : `Milo runs ${vendor}’s official installer to ${status === 'incompatible' ? `update ${name}` : `install ${name} into your user directory${isWindows ? '' : ' (~/.local/bin)'}`}; it keeps itself updated afterwards. You still sign in once.${runtimes.gitMissing ? ' Git for Windows was not found: that is fine, the agent runs commands through PowerShell.' : ''}`
  const linkDir = isWindows ? '%USERPROFILE%\\.local\\bin' : '~/.local/bin'
  const logView = log && <pre className="onboarding-log">{log}</pre>
  let body: ReactNode = null
  if (status === 'installing') body = <><p>{zh ? '正在运行官方安装脚本。装好后这一行会自动变成“已安装 · 未登录”，接着登录就行。' : 'Running the official installer. This row turns into “Installed · not signed in” when it finishes; then just sign in.'}</p><div className="onboarding-progress" role="progressbar" aria-label={zh ? '正在安装' : 'Installing'}><i /></div></>
  else if (status === 'install_failed') body = <><p className="is-warn">{zh ? `安装脚本退出了（退出码 ${info.action?.exit_code ?? '?'}）。` : `The installer exited (code ${info.action?.exit_code ?? '?'}).`}{info.action?.last_line && <>{zh ? '最后一行输出：' : ' Last line: '}<code>{info.action.last_line}</code></>}</p><div className="onboarding-btns"><button type="button" className="onboarding-btn" onClick={() => void showLog('install')}>{zh ? '看日志' : 'View log'}</button><button type="button" className="onboarding-btn" onClick={() => { void copy(); open({ id: info.id, kind: 'copied' }) }}>{zh ? '我自己装' : 'I’ll install it'}</button><span className="hint">{zh ? '网络不通时先检查代理' : 'Check your proxy if the network is blocked'}</span></div>{logView}</>
  else if (status === 'logging_in') body = <>
    {info.action?.needs_code ? <><p>{zh ? '浏览器里登录完成后会显示一段代码，把它粘贴到这里。' : 'After you sign in, the browser shows a code. Paste it here.'}</p><CodeField zh={zh} submit={async code => { await submitRuntimeCode(info.id, code); runtimes.poll() }} /></>
      : <p>{zh ? `已在浏览器里打开 ${vendor} 的登录页。登录完成后这里会自动更新，不用回来点任何东西。` : `${vendor}’s sign-in page is open in your browser. This updates by itself once you finish.`}</p>}
    <div className="onboarding-btns"><button type="button" className="onboarding-btn" disabled={!url} onClick={() => url && openInBrowser(url)}>{zh ? '重新打开登录页' : 'Reopen sign-in page'}</button><span className="hint">{url ? (zh ? '浏览器没弹出来时点这个' : 'Use this if no browser opened') : (zh ? '正在等登录链接…' : 'Waiting for the sign-in link…')}</span></div>
  </>
  else if (status === 'login_failed') body = <><p className="is-warn">{zh ? '登录命令退出了，没有拿到凭据。可能是在浏览器里取消了，或者超过 5 分钟没有完成。' : 'The sign-in command exited without credentials. It may have been cancelled in the browser, or took longer than 5 minutes.'}</p><div className="onboarding-btns"><button type="button" className="onboarding-btn" onClick={() => void showLog('login')}>{zh ? '看日志' : 'View log'}</button>{info.login_command && <span className="hint">{zh ? `也可以在终端运行 ${info.login_command}` : `You can also run ${info.login_command} in a terminal`}</span>}</div>{logView}</>
  else if (panel?.kind === 'link') body = <>
    <p>{zh ? `Milo 按命令名 ${binary} 在 PATH 里找 ${name}。${binary} 装在 ${info.found_at}，但这个目录不在 PATH 里，所以检测不到。把它链接进 ${linkDir} 就行：Milo 总会在这里找，你的终端多半也会。` : `Milo looks for ${name} by the command name ${binary} on PATH. ${binary} is installed at ${info.found_at}, which is not on PATH, so it was not detected. Link it into ${linkDir}: Milo always looks there, and so does your terminal in most setups.`}</p>
    {info.link_command && <div className="onboarding-cmd"><span>{info.link_command}</span><button type="button" onClick={() => void copyLink()}>{zh ? '复制' : 'Copy'}</button></div>}
    <div className="onboarding-btns"><button type="button" className="onboarding-btn is-primary" disabled={linking} onClick={() => void link()}>{linking ? (zh ? '正在加入…' : 'Adding…') : (zh ? '帮我加进去' : 'Add it for me')}</button><button type="button" className="onboarding-btn" disabled={runtimes.loading} onClick={runtimes.refresh}>{zh ? '我自己加好了，重新检测' : 'I added it — detect again'}</button></div>
  </>
  else if (panel?.kind === 'install') body = <><p>{installIntro}{status === 'not_installed' && <> {pathNote}</>}</p><div className="onboarding-cmd"><span>{command}</span><button type="button" onClick={() => void copy()}>{zh ? '复制' : 'Copy'}</button></div><div className="onboarding-btns"><button type="button" className="onboarding-btn is-primary" onClick={() => void run('install')}>{status === 'incompatible' ? (zh ? '开始更新' : 'Update now') : (zh ? '开始安装' : 'Install now')}</button><button type="button" className="onboarding-btn" onClick={() => { void copy(); open({ id: info.id, kind: 'copied' }) }}>{zh ? '我自己装' : 'I’ll install it'}</button><span className="hint">{zh ? '通常不到一分钟' : 'Usually under a minute'}</span></div></>
  else if (panel?.kind === 'copied') body = <><p>{zh ? '命令已复制。在终端里运行它，装好后点「重新检测」。' : 'Command copied. Run it in a terminal, then click “Detect again”.'}</p><div className="onboarding-cmd"><span>{command}</span><button type="button" onClick={() => void copy()}>{zh ? '复制' : 'Copy'}</button></div><div className="onboarding-btns"><button type="button" className="onboarding-btn" disabled={runtimes.loading} onClick={runtimes.refresh}>{zh ? '重新检测' : 'Detect again'}</button></div></>
  else if (panel?.kind === 'installed') body = <><p>{zh ? '装好了。还需要登录一次，登录会在浏览器里进行。' : 'Installed. Sign in once; it happens in your browser.'}</p><div className="onboarding-btns"><button type="button" className="onboarding-btn is-primary" onClick={() => void run('login')}>{zh ? '登录' : 'Sign in'}</button></div></>
  else if (panel?.kind === 'manual') body = <><p>{manualReason(info.id, zh)}{zh ? `按 ${vendor} 官方的说明装好它的命令行工具（命令名 ${runtimeBinary(info.id)}），让终端里能直接运行，然后点「重新检测」。是否登录由它在第一次运行任务时自己提示。` : `Follow ${vendor}’s instructions to install its command-line tool (command ${runtimeBinary(info.id)}) so it runs from a terminal, then click “Detect again”. It prompts for sign-in itself on the first task.`} {pathNote}</p><div className="onboarding-btns"><button type="button" className="onboarding-btn" disabled={runtimes.loading} onClick={runtimes.refresh}>{zh ? '重新检测' : 'Detect again'}</button></div></>
  const button = status === 'ready' ? (pick ? <PickButton id={info.id} name={name} pick={pick} zh={zh} /> : <span className="onboarding-done"><i><Check size={12} aria-hidden="true" /></i>{zh ? '已就绪' : 'Ready'}</span>)
    : collapsible ? <button type="button" className="onboarding-btn is-ghost is-sm" onClick={close}>{zh ? '收起' : 'Collapse'}</button>
    : action ? <button type="button" className={`onboarding-btn${action.tone === 'ghost' ? ' is-ghost is-sm' : recommended ? ' is-primary' : ''}${compact || status === 'install_failed' || status === 'login_failed' ? ' is-sm' : ''}`} onClick={click}>{action.label}</button> : null
  return <div className={`onboarding-row${recommended ? ' is-recommended' : ''}`} data-runtime={info.id} style={{ animationDelay: `${index * 60}ms` }}>
    <div className="onboarding-row-icon is-brand" aria-hidden="true"><RuntimeIcon runtime={info.id} size={36} /></div>
    <div className="onboarding-row-main">
      <div className="onboarding-row-name">{name}<small>{[zh ? '本机' : 'local', info.version].filter(Boolean).join(' · ')}</small>{recommended && !compact && <span className="onboarding-rec">{zh ? '推荐' : 'Recommended'}</span>}</div>
      <div className={`onboarding-row-sub${runtimeDot(status) === 'warn' ? ' is-warn' : ''}`}><Dot kind={runtimeDot(status)} />{runtimeStatusText(info, zh)}</div>
      {error && <div className="onboarding-row-sub is-warn" role="alert">{error}</div>}
    </div>
    <div className="onboarding-row-act">{button}</div>
    {body && <div className="onboarding-panel">{body}</div>}
  </div>
}

function teamLikeError(error: unknown) {
  const message = (error as Error)?.message || ''
  try { return JSON.parse(message).error || message } catch { return message }
}

function CodeField({ zh, submit }: { zh: boolean; submit: (code: string) => Promise<void> }) {
  const [value, setValue] = useState(''), [busy, setBusy] = useState(false), [error, setError] = useState('')
  return <form className="onboarding-field" onSubmit={async event => { event.preventDefault(); if (!value.trim() || busy) return; setBusy(true); setError(''); try { await submit(value.trim()); setValue('') } catch (e) { setError((e as Error).message) } finally { setBusy(false) } }}>
    <input value={value} onChange={event => setValue(event.target.value)} placeholder={zh ? '粘贴浏览器显示的代码' : 'Paste the code from the browser'} aria-label={zh ? '登录代码' : 'Sign-in code'} autoComplete="off" spellCheck={false} />
    <button type="submit" className="onboarding-btn is-primary" disabled={busy || !value.trim()}>{zh ? '确定' : 'Submit'}</button>
    {error && <p className="is-warn" role="alert">{error}</p>}
  </form>
}

function ServiceRow({ zh, ob, index, recommended, compact, pick, isOpen, open, close }: { zh: boolean; ob: OnboardingController; index: number; recommended: boolean; compact?: boolean; pick?: RowPick; isOpen: boolean; open: () => void; close: () => void }) {
  const { serviceStatus, catalog } = ob
  const dot: StatusDot = serviceStatus === 'ready' ? 'ok' : serviceStatus === 'expired' ? 'warn' : 'none'
  const sub = serviceStatus === 'ready' ? (catalog.account ? (zh ? `已登录 · ${catalog.account}` : `Signed in · ${catalog.account}`) : (zh ? '已登录' : 'Signed in'))
    : serviceStatus === 'expired' ? (zh ? '登录已过期' : 'Sign-in expired')
    : serviceStatus === 'default_url' ? (zh ? 'Milo 官方云端服务，订阅即用，本机不用装任何东西 · 还没登录' : 'Milo’s cloud service, ready with a subscription, nothing to install · not signed in')
    : serviceStatus === 'checking' ? (zh ? '正在检查…' : 'Checking…')
    : (zh ? '这个版本没有配置 Milo Cloud' : 'Not available in this build')
  const label = serviceStatus === 'expired' ? (zh ? '重新登录' : 'Sign in again') : (zh ? '登录' : 'Sign in')
  const button = serviceStatus === 'ready' ? (pick ? <PickButton id={serviceRuntime} name={serviceName(zh)} pick={pick} zh={zh} /> : <span className="onboarding-done"><i><Check size={12} aria-hidden="true" /></i>{zh ? '已就绪' : 'Ready'}</span>)
    : isOpen ? <button type="button" className="onboarding-btn is-ghost is-sm" onClick={close}>{zh ? '收起' : 'Collapse'}</button>
    : <button type="button" className={`onboarding-btn${recommended ? ' is-primary' : ''}${compact ? ' is-sm' : ''}`} disabled={serviceStatus === 'checking'} onClick={open}>{label}</button>
  return <div className={`onboarding-row${recommended ? ' is-recommended' : ''}`} data-runtime={serviceRuntime} style={{ animationDelay: `${index * 60}ms` }}>
    <div className="onboarding-row-icon is-brand" aria-hidden="true"><MiloMark size={36} /></div>
    <div className="onboarding-row-main">
      <div className="onboarding-row-name">{serviceName(zh)}{recommended && !compact && <span className="onboarding-rec">{zh ? '推荐' : 'Recommended'}</span>}</div>
      <div className={`onboarding-row-sub${dot === 'warn' ? ' is-warn' : ''}`}><Dot kind={dot} />{sub}</div>
    </div>
    <div className="onboarding-row-act">{button}</div>
    {isOpen && <InferencePanel zh={zh} ob={ob} />}
  </div>
}

// 连接推理服务：和设置页的对话框同一个状态机（useInferenceConnection），只是长在行里。
function InferencePanel({ zh, ob }: { zh: boolean; ob: OnboardingController }) {
  const c = useInferenceConnection({ zh, saved: result => { if (result.default_model) preferServiceModel(result.default_model); ob.refreshService() } })
  const desktop = c.session?.account.desktop
  return <div className="onboarding-panel">
    {c.loading || c.checking ? <p>{zh ? '正在连接 Milo Cloud…' : 'Connecting to Milo Cloud…'}</p> : !c.current.available ? <p>{zh ? '这个版本的 Milo 没有配置 Milo Cloud。不连接也能用本机的运行时。' : 'This Milo build has no Milo Cloud. Local runtimes work without it.'}</p> : !c.ready ? <>
      <div className="onboarding-btns"><button type="button" className="onboarding-btn is-primary is-sm" onClick={() => void c.check()}>{zh ? '重试' : 'Retry'}</button></div>
      <p className="onboarding-or">{zh ? '不连接也能用本机的运行时。' : 'Local runtimes work without it.'}</p>
    </> : <>
      <p>{zh ? `Agent 在 Milo Cloud 的云端服务器上运行，读写文件和执行命令仍在这台电脑上。${c.signIn && desktop ? '登录会在系统浏览器里进行。' : ''}` : `The agent runs on Milo Cloud’s servers; files and commands stay on this computer.${c.signIn && desktop ? ' Sign-in happens in your system browser.' : ''}`}</p>
      {c.signIn && <CloudSignIn zh={zh} google={c.methods!.google} wechat={!!c.methods!.wechat} desktop={desktop} notice={c.session?.account.notice} disabled={c.saving} done={() => void c.googleDone()} />}
      {c.signIn && c.methods!.token && <p className="onboarding-or">{zh ? '或者填写访问令牌' : 'Or enter an access token'}</p>}
      {c.methods!.token && <form className="onboarding-field" onSubmit={event => void c.submit(event)}>
        <input type="password" value={c.token} onChange={event => c.setToken(event.target.value)} placeholder={zh ? '输入 Milo Cloud 访问令牌' : 'Enter the token you were given'} aria-label={zh ? '令牌' : 'Token'} autoComplete="new-password" spellCheck={false} />
        <button type="submit" className={`onboarding-btn${c.signIn ? '' : ' is-primary'}`} disabled={c.saving}>{c.saving ? (zh ? '正在连接…' : 'Connecting…') : (zh ? '连接' : 'Connect')}</button>
      </form>}
      {c.none && <p className="is-warn" role="alert">{zh ? 'Milo Cloud 暂时没有开放登录，请稍后再试。' : 'Milo Cloud is not accepting sign-ins right now. Try again later.'}</p>}
      <p className="onboarding-or">{zh ? '登录后在「设置 → 订阅与用量」订阅即可使用。' : 'After signing in, subscribe under Settings → Subscription to start.'}</p>
    </>}
    {c.error && <p className="is-warn" role="alert">{c.error}</p>}
  </div>
}

// 新任务页的引导（没有就绪卡时常驻）：三条示例加一行现有功能的提示。示例点了只填进输入框，不发送；
// 工作目录为空（默认私有目录）时换成不依赖已有文件的三条。
export function WelcomeSamples({ zh, fill, workspaceEmpty, runtimes = [] }: { zh: boolean; fill: (text: string) => void; workspaceEmpty: boolean; runtimes?: RuntimeInfo[] }) {
  // 输入框下面一行：现在能用哪些运行时（就绪的本机运行时 + 已连接的 Milo Cloud），用官方图标。
  const service = useServiceModels()
  const ready = runtimes.filter(info => info.id !== serviceRuntime && runtimeReady(info))
  // 示例从用户最常交给 Milo 的事出发：没选工作空间时是日常办公，选了代码目录时是开发里的常见活。点一下填进输入框，用户改完再发。
  const samples: { title: string; text: string; icon: typeof FileText }[] = workspaceEmpty ? (zh ? [
    { title: '写本周周报', text: '把我这周在飞书里的会议、文档和消息整理成一份周报：按项目分组，写清进展、风险和下周计划。', icon: FileText },
    { title: '整理一份表格', text: '把这份 Excel 按月汇总成对比表，算出环比，把异常的数字标出来并说明可能的原因。', icon: Table2 },
    { title: '调研并做对比', text: '对比三款主流的团队协作工具：价格、核心功能、适合多大的团队，给我一张对比表和推荐。', icon: Compass },
  ] : [
    { title: 'Write my weekly report', text: 'Turn this week’s meetings, docs and messages into a weekly report grouped by project: progress, risks and next week’s plan.', icon: FileText },
    { title: 'Tidy up a spreadsheet', text: 'Summarize this Excel file by month into a comparison table, compute month-over-month change, and flag the odd numbers with likely reasons.', icon: Table2 },
    { title: 'Research and compare', text: 'Compare three popular team collaboration tools on price, core features and team size fit; give me a table and a recommendation.', icon: Compass },
  ]) : (zh ? [
    { title: '修一个 bug', text: '页面上点「保存」没反应，帮我找到原因并修好，补一条能复现它的测试，告诉我怎么验证。', icon: Bug },
    { title: '加一个小功能', text: '给列表页加上按名称搜索和按时间排序，改完跑一遍测试，截图给我看效果。', icon: Sparkles },
    { title: '审一遍改动', text: '看看我还没提交的改动，指出可能的 bug、遗漏的边界情况和可以简化的地方，按严重程度排好。', icon: ScanSearch },
  ] : [
    { title: 'Fix a bug', text: 'Clicking “Save” on the page does nothing. Find the cause, fix it, add a test that reproduces it, and tell me how to verify.', icon: Bug },
    { title: 'Add a small feature', text: 'Add search by name and sort by date to the list page, run the tests, and show me a screenshot of the result.', icon: Sparkles },
    { title: 'Review my changes', text: 'Go through my uncommitted changes and point out likely bugs, missed edge cases and things to simplify, ordered by severity.', icon: ScanSearch },
  ])
  return <div className="welcome-guide">
    {(ready.length > 0 || service.configured) && <p className="welcome-runtimes"><span>{zh ? '可用' : 'Ready'}</span>{ready.map(info => <span key={info.id}><RuntimeIcon runtime={info.id} size={18} />{info.name}</span>)}{service.configured && <span><MiloMark size={18} />Milo Cloud</span>}</p>}
    <p className="welcome-samples-title">{zh ? '大家常让 Milo 做的事' : 'What people often ask Milo for'}</p>
    <div className="welcome-samples">{samples.map((sample, index) => { const Glyph = sample.icon; return <button type="button" className="welcome-sample" key={sample.title} style={{ animationDelay: `${index * 60}ms` }} onClick={() => fill(sample.text)}><i className={`welcome-sample-icon is-${index % 3}`} aria-hidden="true"><Glyph size={16} /></i><b>{sample.title}</b>{sample.text}</button> })}</div>
    <p className="welcome-hints">{zh ? '每周都要做的事放进自动化；需要几个人分工的，在左栏拉一个群。' : 'Put recurring work in Automations; for work that needs several people, start a group in the sidebar.'}</p>
  </div>
}

// 之后某次启动，当前运行时失效：输入框上方一条提示，重新登录或换一个。
export function OnboardingNotice({ ob, zh }: { ob: OnboardingController; zh: boolean }) {
  const info = ob.currentInfo, isService = ob.currentRuntime === serviceRuntime
  const [error, setError] = useState('')
  if (!isService && !info) return null
  const name = isService ? serviceName(zh) : runtimeName(info!)
  const status = isService ? ob.serviceStatus : runtimeStatus(info!)
  const text = isService ? (status === 'expired' ? (zh ? '登录已过期' : 'sign-in expired') : (zh ? '还没连接' : 'not connected'))
    : status === 'login_required' ? (zh ? '登录已过期' : 'sign-in expired') : runtimeStatusText(info!, zh)
  const relogin = status === 'login_required' || status === 'expired' || status === 'login_failed'
  const hint = relogin ? (zh ? '重新登录后继续，或换一个运行时' : 'Sign in again to continue, or switch runtimes') : (zh ? '处理后继续，或换一个运行时' : 'Fix it to continue, or switch runtimes')
  const action = info ? runtimeRowAction(info, zh) : null
  async function act() {
    setError('')
    try {
      if (action?.kind === 'cancel') { await cancelRuntimeAction(info!.id); ob.runtimes.poll(); return }
      if (action?.kind === 'login' || (action?.kind === 'retry' && info?.action?.kind === 'login')) { await startRuntimeAction(info!.id, 'login'); ob.runtimes.poll(); return }
      openRuntimeSettings()
    } catch (e) { setError((e as Error).message) }
  }
  const label = isService ? (status === 'expired' ? (zh ? '重新登录' : 'Sign in again') : (zh ? '连接' : 'Connect')) : action?.kind === 'login' ? (zh ? '重新登录' : 'Sign in again') : action?.label || (zh ? '处理' : 'Fix')
  return <div className="onboarding-notice" role="status">
    <Dot kind={status === 'logging_in' || status === 'installing' ? 'live' : 'warn'} />
    <span><b>{name} {text}</b> · {error || hint}</span>
    <span className="onboarding-notice-actions">{(isService || action) && <button type="button" className={`onboarding-btn is-sm${action?.kind === 'cancel' ? ' is-ghost' : ' is-primary'}`} onClick={() => void act()}>{label}</button>}<button type="button" className="onboarding-btn is-ghost is-sm" onClick={openModelMenu}>{zh ? '换一个' : 'Switch'}</button></span>
  </div>
}

// 设置 → 通用 → 运行时：同一份探测结果，每行同样的按钮；底部重新检测、重新显示引导。
export function RuntimeOverviewSettings({ zh, ob }: { zh: boolean; ob: OnboardingController }) {
  const [busy, setBusy] = useState(false), [error, setError] = useState('')
  const rows: Row[] = [...ob.local.map(asRow), { id: serviceRuntime }]
  const date = ob.settings?.completed_at ? new Date(ob.settings.completed_at).toLocaleDateString(zh ? 'zh-CN' : 'en-US') : ''
  async function reset() {
    setBusy(true); setError('')
    try { await ob.reset() } catch (e) { setError((e as Error).message || (zh ? '没能重置，请重试。' : 'Could not reset. Retry.')) } finally { setBusy(false) }
  }
  return <section id="settings-runtimes"><h2>{zh ? '运行时' : 'Runtimes'}</h2><p>{zh ? 'Milo 自己不带模型，靠本机的 CLI 或订阅 Milo 官方的 Milo Cloud 跑 Agent。这里和首次启动的引导看到的是同一份检测结果。' : 'Milo ships without a model; agents run on a local CLI or a Milo Cloud subscription. This is the same detection the first-run guide shows.'}</p>
    <div className="settings-card onboarding-settings">
      <OnboardingRows ob={ob} zh={zh} rows={rows} recommended="" compact />
      <div className="onboarding-settings-foot"><span>{ob.completed ? (zh ? `首次引导${date ? ` · ${date}` : ''} 已完成` : `First-run guide${date ? ` · ${date}` : ''} completed`) : (zh ? '首次引导 · 还没完成' : 'First-run guide · not finished')}{error && <b role="alert"> · {error}</b>}</span><span className="onboarding-notice-actions"><button type="button" className="onboarding-btn is-ghost is-sm" disabled={ob.runtimes.loading} onClick={ob.runtimes.refresh}>{zh ? '重新检测' : 'Detect again'}</button><button type="button" className="onboarding-btn is-ghost is-sm" disabled={busy || !ob.completed} onClick={() => void reset()}>{zh ? '重新显示引导' : 'Show the guide again'}</button></span></div>
    </div></section>
}
