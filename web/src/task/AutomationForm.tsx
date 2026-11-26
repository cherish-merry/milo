import { useEffect, useId, useMemo, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { ChevronDown, X } from 'lucide-react'
import { Automation as AutomationIcon } from '../ui/MiloIcons'
import { useConfirmation } from '../Confirmation'
import { WorkspacePicker, type TaskWorkspaceDirectory } from './WorkspacePicker'
import { supportsFullAccess } from './PermissionModePicker'
import { ModelSelector, useTaskModels } from './ModelSelector'
import { useTaskRuntimes } from './RuntimeSettings'
import { automationAPI, automationInput, cronFromSchedule, describeSchedule, formatWhen, scheduleFromCron, weekdayName, weekdayOrder, type Automation, type AutomationInput, type Frequency, type ScheduleDraft } from './automation'
import { automationTemplates, templateGroups, type AutomationTemplate } from './automationTemplates'
import type { Task } from './model'
import './automation-form.css'

type Props = { zh: boolean; automation?: Automation; template?: AutomationTemplate; startWithTemplates?: boolean; tasks: Task[]; close: () => void; saved: (automation: Automation) => void }

// 新建与编辑共用一张表单。计划用「频率 + 时间」组合，高级用户可直接写 Cron，并即时预览接下来几次运行时间。
export function AutomationForm({ zh, automation, template, close, saved }: Props) {
  const dialog = useRef<HTMLDialogElement>(null), prompt = useRef<HTMLTextAreaElement>(null), id = useId()
  const initial = useMemo(() => template ? templateInput(template, zh) : automationInput(automation), [automation, template, zh])
  const [input, setInput] = useState<AutomationInput>(initial)
  const [schedule, setSchedule] = useState<ScheduleDraft>(() => scheduleFromCron(initial.cron))
  const [workspace, setWorkspace] = useState<TaskWorkspaceDirectory | undefined>(automation?.session === 'bind' ? undefined : automation?.workspace)
  const [notifyOpen] = useState({ feishu: !!initial.notify.feishu_webhook, wecom: !!initial.notify.wecom_webhook })
  const [precheck] = useState(!!initial.precheck)
  const [busy, setBusy] = useState(false), [error, setError] = useState(''), [touched, setTouched] = useState(false)
  const { confirm, confirmation } = useConfirmation()
  const runtimes = useTaskRuntimes(), models = useTaskModels()
  const runtime = input.runtime || 'claude-code'
  const agent = input.mode === 'agent', bind = agent && input.session === 'bind'
  const cron = input.trigger === 'schedule' ? cronFromSchedule(schedule) : input.cron
  useEffect(() => { const node = dialog.current; if (node && !node.open) node.showModal?.() }, [])
  function change(patch: Partial<AutomationInput>) { setInput(current => ({ ...current, ...patch })); setTouched(true) }
  function changeSchedule(patch: Partial<ScheduleDraft>) { setSchedule(current => ({ ...current, ...patch })); setTouched(true) }
  async function leave() { if (busy || touched && !await confirm(zh ? '放弃尚未保存的自动化？' : 'Discard this unsaved automation?')) return; close() }
  async function submit(event: FormEvent) {
    event.preventDefault()
    if (busy) return
    const notify = { feishu_webhook: notifyOpen.feishu ? input.notify.feishu_webhook?.trim() : '', feishu_secret: notifyOpen.feishu ? input.notify.feishu_secret?.trim() : '', wecom_webhook: notifyOpen.wecom ? input.notify.wecom_webhook?.trim() : '', only_issues: !!input.notify.only_issues && (notifyOpen.feishu || notifyOpen.wecom) }
    const body: AutomationInput = { ...input, cron, notify, precheck: agent && precheck ? input.precheck : '', workspace_id: bind ? '' : workspace?.id || '', task_id: bind ? input.task_id : '', session: agent ? input.session : 'new', quiet: input.quiet }
    setBusy(true); setError('')
    try { saved(automation ? await automationAPI.update(automation.id, body) : await automationAPI.create(body)) }
    catch (e) { setError((e as Error).message) }
    finally { setBusy(false) }
  }
  const notifying = notifyOpen.feishu || notifyOpen.wecom
  // 表单只留 AI 自动化必需的：名字、每次做什么、什么时候跑、在哪个目录用哪个模型（权限在模型面板底部）。
  // 已有自动化里用到的其它设置（仅运行脚本、绑定任务、没事不说话、前置检查、群机器人通知）不在这里改，保存时原样保留。
  const legacy = [input.mode === 'script' && (zh ? '仅运行脚本' : 'script only'), input.session === 'continue' && (zh ? '持续同一任务' : 'same task'), bind && (zh ? '绑定已有任务' : 'bound task'), input.quiet && (zh ? '没事不说话' : 'quiet when idle'), precheck && (zh ? '前置检查' : 'pre-check'), notifying && (zh ? '群机器人通知' : 'group bot notifications')].filter(Boolean) as string[]
  return createPortal(<dialog ref={dialog} className="automation-dialog is-simple" aria-labelledby={`${id}-title`} onCancel={event => { event.preventDefault(); void leave() }} onKeyDown={event => event.stopPropagation()}>
    {confirmation}
    <form onSubmit={event => void submit(event)}>
      <header className="automation-dialog-head">
        <span className="automation-dialog-icon" aria-hidden="true"><AutomationIcon size={20} /></span>
        <div><h2 id={`${id}-title`}>{automation ? (zh ? '编辑自动化' : 'Edit automation') : (zh ? '新建自动化' : 'New automation')}</h2><p>{zh ? '让 AI 按时替你做一件事，结果留在任务里随时查看。' : 'Have the AI do something on a schedule; results stay in a task you can open anytime.'}</p></div>
        <button type="button" className="skill-dialog-close" aria-label={zh ? '关闭' : 'Close'} disabled={busy} onClick={() => void leave()}><X size={18} /></button>
      </header>
      <div className="automation-dialog-scroll">
        <section className="automation-card automation-what">
          <input className="automation-name" required autoFocus={!automation} maxLength={80} value={input.title} aria-label={zh ? '名称' : 'Name'} placeholder={zh ? '起个名字，例如：每日报错巡检' : 'Name it, e.g. Daily error sweep'} onChange={event => change({ title: event.target.value })} />
          {agent ? <textarea ref={prompt} required value={input.prompt} aria-label={zh ? '每次要做什么' : 'What to do each run'} placeholder={zh ? '每次要 AI 做什么？例如：汇总昨天新增的线上报错，按影响面排序，给出排查方向。' : 'What should the AI do each run? e.g. Summarize yesterday’s new production errors by impact and suggest where to look.'} onChange={event => change({ prompt: event.target.value })} />
            : <textarea ref={prompt} required className="is-code" spellCheck={false} value={input.script} aria-label={zh ? '脚本' : 'Script'} onChange={event => change({ script: event.target.value })} />}
        </section>
        <section className="automation-card automation-when" aria-labelledby={`${id}-when`}>
          <header><h3 id={`${id}-when`}>{zh ? '什么时候运行' : 'When it runs'}</h3><Segmented value={input.trigger} choose={trigger => change({ trigger })} options={[['schedule', zh ? '按计划' : 'On a schedule'], ['manual', zh ? '只手动运行' : 'Manually']]} /></header>
          {input.trigger === 'schedule' ? <>
            <div className="automation-when-row"><ScheduleControls zh={zh} draft={schedule} change={changeSchedule} /><label className="automation-check"><input type="checkbox" checked={input.once} onChange={event => change({ once: event.target.checked })} />{zh ? '只运行一次' : 'Run once'}</label></div>
            <SchedulePreview zh={zh} cron={cron} />
          </> : <p className="automation-when-note">{zh ? '不定时运行，需要时在自动化列表里点「运行」。' : 'Never runs on its own; press Run in the list when you need it.'}</p>}
        </section>
        {legacy.length > 0 && <p className="automation-legacy" role="note">{zh ? `这个自动化还用着 ${legacy.join('、')}，这些设置保持不变。` : `This automation also uses ${legacy.join(', ')}; those settings are kept as they are.`}</p>}
        {agent && input.permission_mode === 'ask' && !bind && <p className="automation-warning">{zh ? '「请求批准」模式下，无人值守的运行遇到需要批准的操作会一直等待，直到你在任务里处理。' : 'With “Ask for approval”, unattended runs wait at every approval until you respond in the task.'}</p>}
        {error && <p className="skill-dialog-error" role="alert">{error}</p>}
      </div>
      <footer className="automation-dialog-foot">
        <div className="automation-dialog-context">
          {bind ? <span className="automation-prompt-note">{zh ? '沿用所绑定任务的目录、运行器和模型' : 'Uses the bound task’s folder, runtime and model'}</span> : <WorkspacePicker value={workspace} choose={value => { setWorkspace(value); setTouched(true) }} locked={false} disabled={busy} zh={zh} />}
          {agent && !bind && <ModelSelector zh={zh} runtimes={runtimes} models={models} value={{ runtime, model: input.model }} choose={choice => change({ runtime: choice.runtime, model: choice.model, permission_mode: !supportsFullAccess(choice.runtime) && input.permission_mode === 'full' ? 'auto' : input.permission_mode })} permission={{ value: input.permission_mode, choose: permission_mode => change({ permission_mode }) }} disabled={busy} />}
        </div>
        <button type="button" className="skill-secondary" disabled={busy} onClick={() => void leave()}>{zh ? '取消' : 'Cancel'}</button>
        <button type="submit" className="skill-primary automation-submit" disabled={busy}>{busy ? (zh ? '保存中…' : 'Saving…') : automation ? (zh ? '保存' : 'Save') : (zh ? '创建' : 'Create')}</button>
      </footer>
    </form>
  </dialog>, document.body)
}

// 模板只带入名字、提示词和计划；表单里已经没有的高级设置不从模板带进来。
function templateInput(template: AutomationTemplate, zh: boolean): AutomationInput {
  const base = automationInput()
  return { ...base, title: template.title[zh ? 0 : 1], prompt: template.input.prompt ?? base.prompt, cron: template.input.cron ?? base.cron, trigger: 'schedule' }
}

function Segmented<T extends string>({ value, choose, options }: { value: T; choose: (value: T) => void; options: [T, string][] }) {
  return <div className="automation-segmented" role="radiogroup">{options.map(([option, label]) => <button key={option} type="button" role="radio" aria-checked={value === option} onClick={() => choose(option)}>{label}</button>)}</div>
}

function ScheduleControls({ zh, draft, change }: { zh: boolean; draft: ScheduleDraft; change: (patch: Partial<ScheduleDraft>) => void }) {
  const frequencies: [Frequency, string][] = [['hourly', zh ? '每小时' : 'Hourly'], ['daily', zh ? '每天' : 'Daily'], ['weekdays', zh ? '工作日' : 'Weekdays'], ['weekly', zh ? '每周' : 'Weekly'], ['monthly', zh ? '每月' : 'Monthly'], ['custom', zh ? '自定义 Cron' : 'Custom cron']]
  return <div className="automation-schedule">
    <span className="automation-select-wrap"><select className="automation-select" aria-label={zh ? '频率' : 'Frequency'} value={draft.frequency} onChange={event => { const frequency = event.target.value as Frequency; change({ frequency, cron: frequency === 'custom' ? cronFromSchedule(draft) : draft.cron }) }}>{frequencies.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</select><ChevronDown size={14} aria-hidden="true" /></span>
    {draft.frequency === 'weekly' && <div className="automation-weekdays" role="group" aria-label={zh ? '星期' : 'Weekdays'}>{[1, 2, 3, 4, 5, 6, 0].map(day => <button key={day} type="button" aria-pressed={draft.weekdays.includes(day)} onClick={() => { const next = draft.weekdays.includes(day) ? draft.weekdays.filter(item => item !== day) : [...draft.weekdays, day]; if (next.length) change({ weekdays: next.sort(weekdayOrder) }) }}>{weekdayName(day, zh)}</button>)}</div>}
    {draft.frequency === 'monthly' && <span className="automation-select-wrap"><select className="automation-select" aria-label={zh ? '日期' : 'Day'} value={draft.day} onChange={event => change({ day: Number(event.target.value) })}>{Array.from({ length: 31 }, (_, index) => index + 1).map(day => <option key={day} value={day}>{zh ? `${day} 日` : `Day ${day}`}</option>)}</select><ChevronDown size={14} aria-hidden="true" /></span>}
    {draft.frequency === 'hourly' && <label className="automation-inline">{zh ? '第' : 'At :'}<input type="number" min={0} max={59} value={draft.minute} onChange={event => change({ minute: Math.max(0, Math.min(59, Number(event.target.value) || 0)) })} />{zh ? '分' : ''}</label>}
    {draft.frequency !== 'hourly' && draft.frequency !== 'custom' && <input className="automation-time" type="time" required aria-label={zh ? '时间' : 'Time'} value={draft.time} onChange={event => change({ time: event.target.value })} />}
    {draft.frequency === 'custom' && <input className="automation-cron" required spellCheck={false} aria-label="Cron" placeholder={zh ? '分 时 日 月 周，例如 0 9 * * 1-5' : 'min hour day month weekday'} value={draft.cron} onChange={event => change({ cron: event.target.value })} />}
  </div>
}

// 接下来几次运行时间由后端按同一套 Cron 规则计算，表单里看到的就是实际调度时间。
function SchedulePreview({ zh, cron }: { zh: boolean; cron: string }) {
  const [next, setNext] = useState<string[]>([]), [error, setError] = useState('')
  useEffect(() => {
    const abort = new AbortController()
    const timer = window.setTimeout(() => { automationAPI.preview(cron, abort.signal).then(value => { setNext(value); setError('') }).catch(e => { if (!abort.signal.aborted) { setNext([]); setError((e as Error).message) } }) }, 250)
    return () => { abort.abort(); window.clearTimeout(timer) }
  }, [cron])
  return <div className="automation-row"><span className="automation-row-label" /><p className={`automation-preview ${error ? 'is-error' : ''}`} role="status">{error || (next.length ? `${describeSchedule({ trigger: 'schedule', cron }, zh)} · ${zh ? '接下来' : 'Next'} ${next.slice(0, 3).map(value => formatWhen(value, zh)).join('、')}` : '…')}</p></div>
}

export function AutomationTemplates({ zh, pick, compact = false }: { zh: boolean; pick: (template: AutomationTemplate) => void; compact?: boolean }) {
  return <div className={`automation-templates ${compact ? 'is-compact' : ''}`}>{templateGroups.filter(group => automationTemplates.some(item => item.group === group.id && item.input.mode !== 'script')).map(group => <section key={group.id}>
    <h3>{group.title[zh ? 0 : 1]}</h3>
    <div className="automation-template-grid">{automationTemplates.filter(item => item.group === group.id && item.input.mode !== 'script').map(item => { const Icon = item.icon; return <button type="button" key={item.id} className="automation-template" onClick={() => pick(item)}>
      <span className="automation-template-head"><span className="automation-template-icon"><Icon size={17} aria-hidden="true" /></span><b>{item.title[zh ? 0 : 1]}</b></span>
      <span className="automation-template-desc">{item.description[zh ? 0 : 1]}</span>
      <span className="automation-chips"><span className="automation-chip is-schedule">{describeSchedule({ trigger: 'schedule', cron: item.input.cron }, zh)}</span></span>
    </button> })}</div>
  </section>)}</div>
}
