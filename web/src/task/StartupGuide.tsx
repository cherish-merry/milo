import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react'
import { AlertTriangle, ArrowLeft, ArrowRight, Brain, CalendarClock, Check, ChevronDown, ListChecks, LoaderCircle, RefreshCw, Repeat2, Users } from 'lucide-react'
import { isWindows } from '../platform'
import { LanguageSelect } from '../LanguageSelect'
import { MiloMark } from '../ui/BrandIcons'
import { preferServiceModel, serviceRuntime } from './InferenceService'
import { OnboardingRows, asRow, type OnboardingController, type Row } from './Onboarding'
import { runtimeName, runtimeReady, runtimeStatus, type RuntimeInfo } from './runtimeStatus'
import { teamAPI, teamError, type Role, type TeamController } from './team'
import './startup-guide.css'

// 启动引导（用户 11-23）：新用户第一次打开 Milo 时全屏出现，四步——
//   欢迎 → 接上至少一个运行时（由用户自己选，不默认哪一家；检测不到时说清是 PATH 里没有那个命令）
//   → 群聊的群主用哪个运行时（群主绑在用不了的运行时上，拉群会直接失败）→ 认识几个功能 → 开始使用。
// 运行时的行、安装、登录、连接、加入 PATH 和设置页是同一套组件（OnboardingRows）。设置里「重新显示引导」会再打开它。

type Step = 'welcome' | 'runtime' | 'group' | 'features'
const steps: Step[] = ['welcome', 'runtime', 'group', 'features']
const localNames: Array<[string, string]> = [['claude-code', 'Claude Code'], ['codex', 'Codex'], ['deepseek', 'DeepSeek'], ['grok', 'Grok']]
const serviceLabel = (zh: boolean) => 'Milo Cloud'

// 离能用还差几步：0 能用 → 1 只差登录、更新或加进 PATH → 2 能一键安装或连接 → 3 要自己装。同一级按名称排，不按厂商。
function localDistance(info: RuntimeInfo) {
  const status = runtimeStatus(info)
  if (status === 'ready') return 0
  if (status !== 'not_installed') return 1
  if (info.found_at) return 1
  return info.install === 'managed' ? 2 : 3
}

export function StartupGuide({ ob, team, zh }: { ob: OnboardingController; team: TeamController; zh: boolean }) {
  const [step, setStep] = useState<Step>('welcome')
  const [picked, setPicked] = useState('')
  const heading = useRef<HTMLHeadingElement>(null)
  const index = steps.indexOf(step)
  useEffect(() => { heading.current?.focus({ preventScroll: true }) }, [step])
  const { runtimes, serviceStatus, catalog } = ob
  const serviceReady = serviceStatus === 'ready'
  const pickedReady = picked === serviceRuntime ? serviceReady : runtimeReady(runtimes.runtimes.find(info => info.id === picked))
  function choose(id: string) {
    setPicked(id)
    if (id === serviceRuntime && catalog.defaultModel) preferServiceModel(catalog.defaultModel)
    ob.chooseRuntime(id)
  }
  const go = (next: Step) => setStep(next)
  const titles: Record<Step, string> = zh
    ? { welcome: '欢迎', runtime: '运行时', group: '群聊', features: '功能' }
    : { welcome: 'Welcome', runtime: 'Runtime', group: 'Groups', features: 'Features' }
  const footer = (back: Step | null, next: ReactNode) => <footer className="guide-footer">
    {back ? <button type="button" className="guide-btn is-ghost" onClick={() => go(back)}><ArrowLeft size={16} aria-hidden="true" />{zh ? '上一步' : 'Back'}</button> : <span />}
    {next}
  </footer>

  return <div className="startup-guide" role="dialog" aria-modal="true" aria-label={zh ? 'Milo 启动引导' : 'Milo setup'}>
    <div className="guide-aurora" aria-hidden="true"><i /><i /><i /></div>
    <div className="guide-grid" aria-hidden="true" />
    <header className="guide-top">
      <span className="guide-brand"><MiloMark size={24} />Milo</span>
      <ol className="guide-steps" aria-label={zh ? '引导进度' : 'Setup progress'}>
        {steps.map((item, i) => <li key={item} className={i < index ? 'is-done' : i === index ? 'is-current' : ''} aria-current={i === index ? 'step' : undefined}>
          <span className="guide-step-dot">{i < index ? <Check size={12} aria-hidden="true" /> : i + 1}</span><span className="guide-step-label">{titles[item]}</span>
        </li>)}
      </ol>
      <div className="guide-top-actions"><LanguageSelect /><button type="button" className="guide-btn is-ghost is-sm" onClick={ob.closeGuide}>{zh ? '先看看界面' : 'Look around first'}</button></div>
    </header>
    <main className="guide-stage">
      <section key={step} className={`guide-panel is-${step}`}>
        {step === 'welcome' && <Welcome ob={ob} zh={zh} heading={heading} start={() => go('runtime')} />}
        {step === 'runtime' && <>
          <RuntimeStep ob={ob} zh={zh} heading={heading} picked={picked} choose={choose} />
          {footer('welcome', <div className="guide-next">
            {!pickedReady && <span className="guide-next-hint">{zh ? '先选一个能用的运行时' : 'Pick a working runtime first'}</span>}
            <button type="button" className="guide-btn is-primary" disabled={!pickedReady} onClick={() => go('group')}>{zh ? '继续' : 'Continue'}<ArrowRight size={16} aria-hidden="true" /></button>
          </div>)}
        </>}
        {step === 'group' && <>
          <GroupStep ob={ob} team={team} zh={zh} heading={heading} picked={picked} />
          {footer('runtime', <div className="guide-next"><button type="button" className="guide-btn is-primary" onClick={() => go('features')}>{zh ? '继续' : 'Continue'}<ArrowRight size={16} aria-hidden="true" /></button></div>)}
        </>}
        {step === 'features' && <>
          <FeaturesStep zh={zh} heading={heading} />
          {footer('group', <div className="guide-next"><button type="button" className="guide-btn is-primary is-finish" onClick={() => void ob.finishGuide(picked)}>{zh ? '开始使用 Milo' : 'Start using Milo'}<ArrowRight size={16} aria-hidden="true" /></button></div>)}
        </>}
      </section>
    </main>
  </div>
}

// 第一步：Milo 是什么。四个运行时绕着 Milo 转，检测到能用的就亮起来（检测在后台已经开始了）。
function Welcome({ ob, zh, heading, start }: { ob: OnboardingController; zh: boolean; heading: React.RefObject<HTMLHeadingElement | null>; start: () => void }) {
  const ready = (id: string) => runtimeReady(ob.runtimes.runtimes.find(info => info.id === id))
  const found = localNames.filter(([id]) => ready(id)).length + (ob.serviceStatus === 'ready' ? 1 : 0)
  return <div className="guide-welcome">
    <div className="guide-orbit" aria-hidden="true">
      <div className="guide-orbit-core"><MiloMark size={72} /></div>
      <div className="guide-orbit-ring">
        {localNames.map(([id, name], i) => <span key={id} className={`guide-orbit-chip${ready(id) ? ' is-ready' : ''}`} style={{ '--i': i } as CSSProperties}><span>{ready(id) && <i />}{name}</span></span>)}
      </div>
    </div>
    <h1 ref={heading} tabIndex={-1}>{zh ? '你好，我是 Milo' : 'Hi, I’m Milo'}</h1>
    <p className="guide-lead">{zh ? '把你电脑上的 Agent 接到一起：小事直接答，大事列成清单逐项交付，每一项都能自己验收。' : 'Milo brings the agents on your computer together: quick questions get quick answers, bigger work becomes a checklist delivered item by item, each one checkable.'}</p>
    <ol className="guide-preview">
      <li><b>1</b>{zh ? '接上一个运行时' : 'Connect a runtime'}</li>
      <li><b>2</b>{zh ? '配好群聊的群主' : 'Set up the group owner'}</li>
      <li><b>3</b>{zh ? '认识几个常用功能' : 'Meet a few features'}</li>
    </ol>
    <button type="button" className="guide-btn is-primary is-lg" onClick={start}>{zh ? '开始配置' : 'Get started'}<ArrowRight size={18} aria-hidden="true" /></button>
    <p className="guide-meta" role="status">{ob.detecting ? (zh ? '正在检测这台电脑上的运行时…' : 'Detecting runtimes on this computer…') : found ? (zh ? `在这台电脑上找到 ${found} 个能用的运行时 · 大约 1 分钟` : `${found} working runtime${found === 1 ? '' : 's'} found · about a minute`) : (zh ? '大约 1 分钟' : 'About a minute')}</p>
  </div>
}

// 第二步：接上至少一个运行时。所有运行时一视同仁：同一种行，按离能用还差几步排，同一级按名称；没有推荐、没有预选。
function RuntimeStep({ ob, zh, heading, picked, choose }: { ob: OnboardingController; zh: boolean; heading: React.RefObject<HTMLHeadingElement | null>; picked: string; choose: (id: string) => void }) {
  const { runtimes } = ob
  // 顺序在第一次检测完时定下来，之后安装、登录时行不跳位置。
  const order = useRef<string[] | null>(null)
  const ranked = useMemo(() => {
    const rows: Array<{ row: Row; distance: number; name: string }> = ob.local.map(info => ({ row: asRow(info), distance: localDistance(info), name: runtimeName(info) }))
    const service = ob.serviceStatus === 'ready' ? 0 : ob.serviceStatus === 'expired' || ob.serviceStatus === 'default_url' ? 1 : 2
    rows.push({ row: { id: serviceRuntime }, distance: service, name: serviceLabel(false) })
    return rows.sort((a, b) => a.distance - b.distance || a.name.localeCompare(b.name, 'en'))
  }, [ob.local, ob.serviceStatus])
  if (!order.current && !ob.detecting && ob.serviceStatus !== 'checking' && ob.local.length) order.current = ranked.map(item => item.row.id)
  const rows = order.current
    ? [...order.current.map(id => ranked.find(item => item.row.id === id)!).filter(Boolean), ...ranked.filter(item => !order.current!.includes(item.row.id))].map(item => item.row)
    : ranked.map(item => item.row)
  const ready = ob.readyLocal.length + (ob.serviceStatus === 'ready' ? 1 : 0)
  const [explain, setExplain] = useState(false)
  const dirs = runtimes.searchDirs.slice(0, 10)
  return <div className="guide-runtime">
    <div className="guide-head">
      <div className={`guide-radar${ob.detecting ? ' is-scanning' : ''}`} aria-hidden="true"><i /><span>{ob.detecting ? <LoaderCircle size={18} /> : ready}</span></div>
      <div>
        <h2 ref={heading} tabIndex={-1}>{zh ? '接上至少一个运行时' : 'Connect at least one runtime'}</h2>
        <p>{ob.detecting ? (zh ? '正在检测这台电脑上的运行时…' : 'Detecting runtimes on this computer…') : ready ? (zh ? `找到 ${ready} 个能用的。选一个开始，之后随时在输入框的模型菜单里换。` : `${ready} working. Pick one to start; switch any time from the model menu.`) : (zh ? 'Milo 自己不带模型。装好、登录或连接其中一个就能开始。' : 'Milo ships without a model. Install, sign in to, or connect one to start.')}</p>
      </div>
      <button type="button" className="guide-btn is-ghost is-sm" disabled={runtimes.loading} onClick={runtimes.refresh}><RefreshCw size={14} aria-hidden="true" />{zh ? '重新检测' : 'Detect again'}</button>
    </div>
    <div className="guide-rows"><OnboardingRows ob={ob} zh={zh} rows={rows} recommended="" pick={{ value: picked, choose }} /></div>
    <div className={`guide-explain${explain ? ' is-open' : ''}`}>
      <button type="button" aria-expanded={explain} onClick={() => setExplain(value => !value)}><span>{zh ? '检测不到？Milo 是这样找运行时的' : 'Not detected? How Milo finds runtimes'}</span><ChevronDown size={16} aria-hidden="true" /></button>
      {explain && <div className="guide-explain-body">
        <p>{zh ? <>Milo 按命令名找运行时：Claude Code 找 <code>claude</code>，Codex 找 <code>codex</code>，Grok 找 <code>grok</code>，DeepSeek 找 <code>dsh</code>。找的范围是 PATH：{isWindows ? '系统环境变量里的 PATH，再加上 %USERPROFILE%\\.local\\bin 和 %APPDATA%\\npm' : '你终端登录时的 PATH，再加上 ~/.local/bin、/opt/homebrew/bin、/usr/local/bin'}。所以 PATH 里没有这个命令，就检测不到，哪怕它其实装在别处（比如 ChatGPT 应用自带的 codex）。</> : <>Milo finds runtimes by command name: <code>claude</code> for Claude Code, <code>codex</code> for Codex, <code>grok</code> for Grok, <code>dsh</code> for DeepSeek, searched on PATH ({isWindows ? 'the system PATH plus %USERPROFILE%\\.local\\bin and %APPDATA%\\npm' : 'your login shell’s PATH plus ~/.local/bin, /opt/homebrew/bin and /usr/local/bin'}). If the command is not on PATH it is not detected, even when it is installed elsewhere (such as the codex inside the ChatGPT app).</>}</p>
        <p>{zh ? '终端里能直接运行这个命令，Milo 就能找到。Milo 在常见位置找到了的，行里会给「加入路径」：把它链接进 ~/.local/bin。也可以自己把它所在的目录加进 PATH，然后点「重新检测」。' : 'If the command runs in a terminal, Milo finds it. When Milo spots it in a usual place, the row offers “Add to PATH”, which links it into ~/.local/bin. Or add its folder to PATH yourself, then click “Detect again”.'}</p>
        {dirs.length > 0 && <><small>{zh ? 'Milo 现在查找命令的目录' : 'Folders Milo searches now'}</small><ul className="guide-dirs">{dirs.map(dir => <li key={dir}><code>{dir}</code></li>)}{runtimes.searchDirs.length > dirs.length && <li className="is-more">{zh ? `还有 ${runtimes.searchDirs.length - dirs.length} 个` : `${runtimes.searchDirs.length - dirs.length} more`}</li>}</ul></>}
      </div>}
    </div>
  </div>
}

type OwnerChoice = { id: string; name: string; model: string }

// 第三步：群聊。群主也是一个角色（默认「主助手」），它绑定的运行时用不了时拉群会直接失败——这里就把它配好。
function GroupStep({ ob, team, zh, heading, picked }: { ob: OnboardingController; team: TeamController; zh: boolean; heading: React.RefObject<HTMLHeadingElement | null>; picked: string }) {
  const owner: Role | undefined = team.roles.find(role => role.enabled && role.name === '主助手') || team.roles.find(role => role.enabled)
  const [saving, setSaving] = useState(''), [error, setError] = useState('')
  const choices: OwnerChoice[] = [
    ...ob.readyLocal.map(info => ({ id: info.id, name: runtimeName(info), model: '' })),
    ...(ob.serviceStatus === 'ready' && ob.catalog.defaultModel ? [{ id: serviceRuntime, name: serviceLabel(zh), model: ob.catalog.defaultModel }] : []),
  ]
  const bound = owner ? (owner.binding.model?.startsWith('service:') ? serviceRuntime : owner.binding.runtime) : ''
  const boundName = bound === serviceRuntime ? serviceLabel(zh) : localNames.find(([id]) => id === bound)?.[1] || bound
  const ok = !!owner && !owner.unavailable
  // 没有角色时 Milo 不自己建（用户 11-27）：用户在这里点选一个运行时，才用它建一个「主助手」当群主。
  async function bind(choice: OwnerChoice) {
    setSaving(choice.id); setError('')
    const binding = { runtime: choice.id, model: choice.model, effort: '' }
    try {
      if (owner) await teamAPI.saveRole(owner.id, { name: owner.name, avatar: owner.avatar, job: owner.job, enabled: owner.enabled, binding })
      else await teamAPI.createRole({ name: zh ? '主助手' : 'Lead', avatar: { glyph: zh ? '主' : 'L', color: 'c1' }, job: zh ? '接你的话、拆任务、派给成员、验收结果' : 'Takes your requests, splits the work, hands it out and checks results', binding })
      await team.refresh()
    } catch (e) { setError(teamError(e)) } finally { setSaving('') }
  }
  return <div className="guide-group">
    <div className="guide-head is-plain">
      <div>
        <h2 ref={heading} tabIndex={-1}>{zh ? '给群聊配一个能用的群主' : 'Give group chats a working owner'}</h2>
        <p>{zh ? '群里有一个群主和几个成员角色：群主接你的话、拆任务、派给成员、验收结果。群主用的运行时要能用，不然拉群会直接失败。' : 'A group has one owner and a few member roles: the owner takes your requests, splits the work, hands it out and checks results. The owner’s runtime must work, or creating a group fails.'}</p>
      </div>
    </div>
    <div className="guide-group-body">
      <div className="guide-team" aria-hidden="true">
        <div className="guide-team-owner"><span className="guide-avatar is-owner">{owner?.avatar.glyph || '主'}</span><b>{owner?.name || (zh ? '主助手' : 'Lead')}</b><small>{zh ? '群主' : 'Owner'}</small></div>
        <svg className="guide-team-lines" viewBox="0 0 120 120" preserveAspectRatio="none"><path d="M0 60 C 60 60, 60 20, 120 20" /><path d="M0 60 L 120 60" /><path d="M0 60 C 60 60, 60 100, 120 100" /></svg>
        <div className="guide-team-members">
          {(zh ? ['写代码', '查资料', '做设计'] : ['Code', 'Research', 'Design']).map((job, i) => <div key={job} className="guide-team-member" style={{ '--i': i } as CSSProperties}><span className="guide-avatar">{job.slice(0, 1)}</span><small>{job}</small></div>)}
        </div>
      </div>
      <div className="guide-owner">
        {!team.loaded ? <p className="guide-owner-status" role="status"><LoaderCircle size={16} className="guide-spin" aria-hidden="true" />{zh ? '正在读取群主…' : 'Loading the owner…'}</p>
          : !owner ? <p className="guide-owner-status is-warn" role="alert"><AlertTriangle size={16} aria-hidden="true" />{choices.length ? (zh ? '还没有群主。选一个能用的运行时，用它建一个「主助手」当群主：' : 'No owner yet. Pick a working runtime to create a “Lead” owner on it:') : (zh ? '还没有角色。之后在「角色」页建一个当群主。' : 'No roles yet. Create one on the Roles page to be the owner.')}</p>
          : ok ? <p className="guide-owner-status is-ok" role="status"><Check size={16} aria-hidden="true" />{zh ? `群主「${owner.name}」用 ${boundName}，拉群可以直接开始。` : `Owner “${owner.name}” runs on ${boundName}; groups are ready to go.`}</p>
          : <p className="guide-owner-status is-warn" role="alert"><AlertTriangle size={16} aria-hidden="true" />{zh ? `群主「${owner.name}」现在用不了：${owner.unavailable}。换一个能用的：` : `Owner “${owner.name}” can’t run right now: ${owner.unavailable}. Pick a working runtime:`}</p>}
        {choices.length > 0 && <div className="guide-choices" role="radiogroup" aria-label={zh ? '群主用的运行时' : 'Owner runtime'}>
          {choices.map(choice => {
            const selected = ok && bound === choice.id
            return <button type="button" key={choice.id} role="radio" aria-checked={selected} className={`guide-choice${selected ? ' is-selected' : ''}`} disabled={!!saving} onClick={() => void bind(choice)}>
              <span className="guide-choice-check">{saving === choice.id ? <LoaderCircle size={14} className="guide-spin" /> : selected && <Check size={14} />}</span>
              <b>{choice.name}</b>{choice.id === picked && <small>{zh ? '你刚选的' : 'Your pick'}</small>}
            </button>
          })}
        </div>}
        {error && <p className="guide-owner-status is-warn" role="alert">{error}</p>}
        <p className="guide-note">{zh ? '拉群在左栏「群」旁边的 +：选一个工作目录、群主和成员。群主和成员之后都能在「角色」页改。' : 'Create a group with the + next to “Groups” in the sidebar: pick a folder, an owner and members. Change roles any time on the Roles page.'}</p>
      </div>
    </div>
  </div>
}

// 第四步：认识几个常用功能。每张卡一句话，不展开操作细节。
function FeaturesStep({ zh, heading }: { zh: boolean; heading: React.RefObject<HTMLHeadingElement | null> }) {
  const features: Array<[ReactNode, string, string]> = zh ? [
    [<ListChecks size={20} />, '成果模式', '大事列成清单，逐项交付，每一项都能自己验收。默认打开，设置里可以关。'],
    [<Users size={20} />, '群与角色', '建几个角色拉进一个群，群主拆任务、派给成员、收结果。'],
    [<CalendarClock size={20} />, '自动化', '让一件事按时自己跑，比如每天早上汇总昨天的进展。'],
    [<Brain size={20} />, '记忆', 'Milo 记住你的偏好和约定，四个运行时共用一份。'],
    [<Repeat2 size={20} />, '随时换模型', '输入框右下角换运行时和模型，任务做到一半也能换。'],
  ] : [
    [<ListChecks size={20} />, 'Outcome mode', 'Big work becomes a checklist delivered item by item, each one checkable. On by default.'],
    [<Users size={20} />, 'Groups & roles', 'Put a few roles in a group; the owner splits the work, hands it out and collects results.'],
    [<CalendarClock size={20} />, 'Automations', 'Run something on a schedule, like a morning summary of yesterday’s progress.'],
    [<Brain size={20} />, 'Memory', 'Milo remembers your preferences, shared across all four runtimes.'],
    [<Repeat2 size={20} />, 'Switch models', 'Change the runtime and model from the composer, even mid-task.'],
  ]
  return <div className="guide-features">
    <div className="guide-head is-plain"><div>
      <h2 ref={heading} tabIndex={-1}>{zh ? '准备好了，认识一下这几样' : 'All set. A few things worth knowing'}</h2>
      <p>{zh ? '都在左栏和输入框里，用到时再点开就行。' : 'They live in the sidebar and the composer; open them when you need them.'}</p>
    </div></div>
    <ul className="guide-cards">{features.map(([icon, title, text], i) => <li key={title} style={{ '--i': i } as CSSProperties}><span className="guide-card-icon" aria-hidden="true">{icon}</span><b>{title}</b><p>{text}</p></li>)}</ul>
  </div>
}
