import { useEffect, useId, useMemo, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { createPortal } from 'react-dom'
import { Check, ChevronDown, Info, LayoutTemplate, Send, X } from 'lucide-react'
import { useConfirmation } from '../Confirmation'
import { WorkspacePicker, type TaskWorkspaceDirectory } from './WorkspacePicker'
import { PermissionModePicker, supportsFullAccess } from './PermissionModePicker'
import { ModelSelector, useTaskModels } from './ModelSelector'
import { useTaskRuntimes } from './RuntimeSettings'
import { automationAPI, automationInput, cronFromSchedule, describeSchedule, formatWhen, scheduleFromCron, weekdayName, weekdayOrder, type Automation, type AutomationInput, type Frequency, type ScheduleDraft } from './automation'
import { automationTemplates, tagText, templateGroups, type AutomationTemplate } from './automationTemplates'
import type { Task } from './model'

type Props = { zh: boolean; automation?: Automation; template?: AutomationTemplate; startWithTemplates?: boolean; tasks: Task[]; close: () => void; saved: (automation: Automation) => void }

// 新建与编辑共用一张表单。计划用「频率 + 时间」组合，高级用户可直接写 Cron，并即时预览接下来几次运行时间。
export function AutomationForm({ zh, automation, template, startWithTemplates, tasks, close, saved }: Props) {
  const dialog = useRef<HTMLDialogElement>(null), prompt = useRef<HTMLTextAreaElement>(null), id = useId()
  const initial = useMemo(() => template ? templateInput(template, zh) : automationInput(automation), [automation, template, zh])
  const [input, setInput] = useState<AutomationInput>(initial)
  const [schedule, setSchedule] = useState<ScheduleDraft>(() => scheduleFromCron(initial.cron))
  const [workspace, setWorkspace] = useState<TaskWorkspaceDirectory | undefined>(automation?.session === 'bind' ? undefined : automation?.workspace)
  const [tab, setTab] = useState<'blank' | 'templates'>(startWithTemplates && !automation ? 'templates' : 'blank')
  const [notifyOpen, setNotifyOpen] = useState({ feishu: !!initial.notify.feishu_webhook, wecom: !!initial.notify.wecom_webhook })
  const [precheck, setPrecheck] = useState(!!initial.precheck)
  const [busy, setBusy] = useState(false), [error, setError] = useState(''), [testing, setTesting] = useState(''), [touched, setTouched] = useState(false)
  const { confirm, confirmation } = useConfirmation()
  const runtimes = useTaskRuntimes(), models = useTaskModels()
  const runtime = input.runtime || 'claude-code'
  const agent = input.mode === 'agent', bind = agent && input.session === 'bind'
  const cron = input.trigger === 'schedule' ? cronFromSchedule(schedule) : input.cron
  useEffect(() => { const node = dialog.current; if (node && !node.open) node.showModal?.() }, [])
  function change(patch: Partial<AutomationInput>) { setInput(current => ({ ...current, ...patch })); setTouched(true) }
  function changeSchedule(patch: Partial<ScheduleDraft>) { setSchedule(current => ({ ...current, ...patch })); setTouched(true) }
  async function leave() { if (busy || touched && !await confirm(zh ? '放弃尚未保存的自动化？' : 'Discard this unsaved automation?')) return; close() }
  // 套用模板后聚焦正文；模板里「（改成…）」的占位直接选中，输入即替换。
  function applyTemplate(item: AutomationTemplate) {
    const next = templateInput(item, zh)
    setInput(next); setSchedule(scheduleFromCron(next.cron)); setPrecheck(false); setNotifyOpen({ feishu: false, wecom: false }); setTab('blank'); setTouched(true); setError('')
    requestAnimationFrame(() => {
      const node = prompt.current
      if (!node) return
      node.focus()
      const start = node.value.indexOf('（改成'), end = node.value.indexOf('）', start)
      node.setSelectionRange(start >= 0 && end > start ? start : 0, start >= 0 && end > start ? end + 1 : 0)
    })
  }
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
  async function testNotify() {
    setTesting('busy'); setError('')
    try { await automationAPI.testNotify(input.title, { feishu_webhook: notifyOpen.feishu ? input.notify.feishu_webhook : '', feishu_secret: notifyOpen.feishu ? input.notify.feishu_secret : '', wecom_webhook: notifyOpen.wecom ? input.notify.wecom_webhook : '' }); setTesting('ok') }
    catch (e) { setTesting(''); setError((e as Error).message) }
  }
  const openTasks = tasks.filter(task => !task.archived && (task.id === input.task_id || !task.automation)).sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at))
  const notifying = notifyOpen.feishu || notifyOpen.wecom
  return createPortal(<dialog ref={dialog} className="automation-dialog" aria-labelledby={`${id}-title`} onCancel={event => { event.preventDefault(); void leave() }} onKeyDown={event => event.stopPropagation()}>
    {confirmation}
    <form onSubmit={event => void submit(event)}>
      <header className="automation-dialog-head">
        <div><h2 id={`${id}-title`}>{automation ? (zh ? '编辑自动化' : 'Edit automation') : (zh ? '新建自动化' : 'New automation')}</h2><p>{zh ? '让 Claude Code、Codex、DeepSeek 或 Grok 按计划运行 Prompt，也可以只在本机跑脚本。' : 'Run a prompt on a schedule with Claude Code, Codex, DeepSeek or Grok, or just run a local script.'}</p></div>
        {!automation && <div className="automation-segmented" role="tablist" aria-label={zh ? '创建方式' : 'Start from'}><button type="button" role="tab" aria-selected={tab === 'blank'} onClick={() => setTab('blank')}>{zh ? '空白' : 'Blank'}</button><button type="button" role="tab" aria-selected={tab === 'templates'} onClick={() => setTab('templates')}><LayoutTemplate size={14} aria-hidden="true" />{zh ? '模板' : 'Templates'}</button></div>}
        <button type="button" className="skill-dialog-close" aria-label={zh ? '关闭' : 'Close'} disabled={busy} onClick={() => void leave()}><X size={18} /></button>
      </header>
      {tab === 'templates' ? <div className="automation-dialog-scroll"><AutomationTemplates zh={zh} pick={applyTemplate} /></div> : <>
      <div className="automation-dialog-scroll">
        <label className="automation-title-field"><span>{zh ? '标题' : 'Title'}</span><input required autoFocus={!automation} maxLength={80} value={input.title} placeholder={zh ? '给这个自动化起个名字，例如：测试夜巡' : 'Name this automation'} onChange={event => change({ title: event.target.value })} /></label>
        <div className="automation-rows">
          <Row label={zh ? '执行方式' : 'Runs as'}><Segmented value={input.mode} choose={mode => change({ mode })} options={[['agent', zh ? 'AI 任务' : 'AI task'], ['script', zh ? '仅运行脚本' : 'Script only']]} /><Hint text={input.mode === 'script' ? (zh ? '在本机用你的登录 shell 运行脚本，不调用模型。输出会记在运行记录里。' : 'Runs the script with your login shell; no model involved. Output is kept in the run history.') : (zh ? '把提示词交给运行器，结果保存在任务里，可以随时打开继续聊。' : 'Sends the prompt to a runtime. Results live in a task you can keep chatting in.')} /></Row>
          <Row label={zh ? '计划' : 'Schedule'}>
            <Segmented value={input.trigger} choose={trigger => change({ trigger })} options={[['schedule', zh ? '定时' : 'Scheduled'], ['manual', zh ? '仅手动' : 'Manual']]} />
            {input.trigger === 'schedule' && <ScheduleControls zh={zh} draft={schedule} change={changeSchedule} />}
            {input.trigger === 'schedule' && <label className="automation-check"><input type="checkbox" checked={input.once} onChange={event => change({ once: event.target.checked })} />{zh ? '只运行一次' : 'Run once'}</label>}
          </Row>
          {input.trigger === 'schedule' && <SchedulePreview zh={zh} cron={cron} />}
          {agent && <Row label={zh ? '运行任务' : 'Task'}>
            <Segmented value={input.session} choose={session => change({ session })} options={[['new', zh ? '每次新建' : 'New each run'], ['continue', zh ? '持续同一任务' : 'Same task'], ['bind', zh ? '绑定已有任务' : 'Existing task']]} />
            <Hint text={input.session === 'continue' ? (zh ? '第一次运行时新建任务，之后都在这个任务里接着跑，保留上下文。' : 'Creates a task on the first run and keeps using it with full context.') : input.session === 'bind' ? (zh ? '在你选的任务里发送提示词，沿用它的目录、运行器和模型。任务正忙时本次跳过。' : 'Posts into the task you pick, reusing its folder, runtime and model. Skipped if that task is busy.') : (zh ? '每次运行新建一个任务，互不干扰。' : 'Each run gets a fresh task.')} />
          </Row>}
          {bind && <Row label=""><select className="automation-select is-wide" required value={input.task_id} onChange={event => change({ task_id: event.target.value })}><option value="">{zh ? '选择要绑定的任务…' : 'Choose a task…'}</option>{openTasks.map(task => <option key={task.id} value={task.id}>{(task.name || task.goal).split('\n')[0].slice(0, 60)}{task.workspace ? ` · ${task.workspace.name}` : ''}</option>)}</select></Row>}
          <Row label={zh ? '选项' : 'Options'}>
            <label className="automation-check"><input type="checkbox" checked={input.quiet} onChange={event => change({ quiet: event.target.checked })} />{zh ? '没事不说话' : 'Quiet when idle'}</label><Hint text={input.mode === 'script' ? (zh ? '脚本没有输出时记为「无更新」，不发通知。' : 'No output counts as “no update” and sends no notification.') : (zh ? 'Agent 判断没有新情况时，本次记为「无更新」：不发通知，每次新建的任务会自动归档。' : 'When the agent finds nothing new, the run is marked “no update”: no notification, and a fresh task is archived.')} />
            {agent && <><label className="automation-check"><input type="checkbox" checked={precheck} onChange={event => { setPrecheck(event.target.checked); setTouched(true) }} />{zh ? '前置检查' : 'Pre-check'}</label><Hint text={zh ? '运行 AI 前先跑一条命令：有输出才运行，并把输出交给 Agent；没有输出就跳过本次，不消耗模型；退出码非 0 记为失败。' : 'Runs a command first: the AI only runs when it prints something (passed along as context). No output skips the run at no model cost; a non-zero exit fails the run.'} /></>}
          </Row>
          <Row label={zh ? '通知' : 'Notify'}>
            <button type="button" className="automation-toggle" aria-pressed={notifyOpen.feishu} onClick={() => { setNotifyOpen(current => ({ ...current, feishu: !current.feishu })); setTesting(''); setTouched(true) }}>{notifyOpen.feishu && <Check size={13} aria-hidden="true" />}{zh ? '飞书机器人' : 'Feishu bot'}</button>
            <button type="button" className="automation-toggle" aria-pressed={notifyOpen.wecom} onClick={() => { setNotifyOpen(current => ({ ...current, wecom: !current.wecom })); setTesting(''); setTouched(true) }}>{notifyOpen.wecom && <Check size={13} aria-hidden="true" />}{zh ? '企业微信群' : 'WeCom group'}</button>
            {notifying && <label className="automation-check"><input type="checkbox" checked={!!input.notify.only_issues} onChange={event => change({ notify: { ...input.notify, only_issues: event.target.checked } })} />{zh ? '只在失败或需要处理时通知' : 'Only failures and blockers'}</label>}
          </Row>
          {notifying && <div className="automation-notify">
            {notifyOpen.feishu && <div className="automation-notify-row"><input type="url" required placeholder={zh ? '飞书群机器人 Webhook 地址 https://open.feishu.cn/open-apis/bot/v2/hook/…' : 'Feishu bot webhook https://open.feishu.cn/open-apis/bot/v2/hook/…'} value={input.notify.feishu_webhook || ''} onChange={event => { change({ notify: { ...input.notify, feishu_webhook: event.target.value } }); setTesting('') }} /><input className="is-secret" placeholder={zh ? '签名密钥（可选）' : 'Signing secret (optional)'} value={input.notify.feishu_secret || ''} onChange={event => { change({ notify: { ...input.notify, feishu_secret: event.target.value } }); setTesting('') }} /></div>}
            {notifyOpen.wecom && <div className="automation-notify-row"><input type="url" required placeholder={zh ? '企业微信群机器人 Webhook 地址 https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…' : 'WeCom bot webhook https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…'} value={input.notify.wecom_webhook || ''} onChange={event => { change({ notify: { ...input.notify, wecom_webhook: event.target.value } }); setTesting('') }} /></div>}
            <div className="automation-notify-foot"><small>{zh ? '在群设置里添加「自定义机器人」即可获得 Webhook。运行成功、失败或需要你处理时发送；「无更新」不发送。' : 'Add a custom bot in the group settings to get a webhook. Sent on success, failure or when you are needed; never for “no update”.'}</small><button type="button" className="automation-ghost" disabled={testing === 'busy' || !(notifyOpen.feishu && input.notify.feishu_webhook || notifyOpen.wecom && input.notify.wecom_webhook)} onClick={() => void testNotify()}>{testing === 'ok' ? <Check size={14} aria-hidden="true" /> : <Send size={14} aria-hidden="true" />}{testing === 'busy' ? (zh ? '发送中…' : 'Sending…') : testing === 'ok' ? (zh ? '已发送' : 'Sent') : (zh ? '发送测试' : 'Send test')}</button></div>
          </div>}
        </div>
        {agent && precheck && <label className="automation-code-field"><span>{zh ? '前置检查命令' : 'Pre-check command'}</span><textarea required spellCheck={false} rows={3} value={input.precheck} placeholder={zh ? '例如：git log --since="24 hours ago" --oneline' : 'e.g. git log --since="24 hours ago" --oneline'} onChange={event => change({ precheck: event.target.value })} /></label>}
        <div className="automation-prompt">
          {agent ? <textarea ref={prompt} required value={input.prompt} aria-label={zh ? '提示词' : 'Prompt'} placeholder={zh ? '要 Agent 每次做什么？例如：汇总昨天新增的线上报错，按影响面排序并给出排查方向。' : 'What should the agent do each run? e.g. Summarize yesterday’s new production errors by impact.'} onChange={event => change({ prompt: event.target.value })} />
            : <textarea ref={prompt} required className="is-code" spellCheck={false} value={input.script} aria-label={zh ? '脚本' : 'Script'} placeholder={zh ? '# 在工作目录下运行，例如：\nnpm run lint' : '# Runs in the folder, e.g.\nnpm run lint'} onChange={event => change({ script: event.target.value })} />}
          <footer>
            {bind ? <span className="automation-prompt-note">{zh ? '沿用所绑定任务的目录、运行器和模型' : 'Uses the bound task’s folder, runtime and model'}</span> : <WorkspacePicker value={workspace} choose={value => { setWorkspace(value); setTouched(true) }} locked={false} disabled={busy} zh={zh} />}
            {agent && !bind && <>
              <ModelSelector zh={zh} runtimes={runtimes} models={models} value={{ runtime, model: input.model }} choose={choice => change({ runtime: choice.runtime, model: choice.model, permission_mode: !supportsFullAccess(choice.runtime) && input.permission_mode === 'full' ? 'auto' : input.permission_mode })} disabled={busy} />
              <PermissionModePicker value={input.permission_mode} choose={permission_mode => change({ permission_mode })} runtime={runtime} locked={false} disabled={busy} zh={zh} />
            </>}
            <button type="submit" className="skill-primary automation-submit" disabled={busy}>{busy ? (zh ? '保存中…' : 'Saving…') : automation ? (zh ? '保存' : 'Save') : (zh ? '创建' : 'Create')}</button>
          </footer>
        </div>
        {agent && input.permission_mode === 'ask' && !bind && <p className="automation-warning">{zh ? '「请求批准」模式下，无人值守的运行遇到需要批准的操作会一直等待，直到你在任务里处理。' : 'With “Ask for approval”, unattended runs wait at every approval until you respond in the task.'}</p>}
        {error && <p className="skill-dialog-error" role="alert">{error}</p>}
      </div></>}
    </form>
  </dialog>, document.body)
}

function templateInput(template: AutomationTemplate, zh: boolean): AutomationInput {
  return { ...automationInput(), ...template.input, title: template.title[zh ? 0 : 1] }
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return <div className="automation-row"><span className="automation-row-label">{label}</span><div className="automation-row-body">{children}</div></div>
}

function Hint({ text }: { text: string }) {
  return <span className="automation-hint" tabIndex={0} role="note" aria-label={text}><Info size={14} aria-hidden="true" /><span className="automation-hint-text">{text}</span></span>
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
  return <div className={`automation-templates ${compact ? 'is-compact' : ''}`}>{templateGroups.map(group => <section key={group.id}>
    <h3>{group.title[zh ? 0 : 1]}</h3>
    <div className="automation-template-grid">{automationTemplates.filter(item => item.group === group.id).map(item => { const Icon = item.icon; return <button type="button" key={item.id} className="automation-template" onClick={() => pick(item)}>
      <span className="automation-template-head"><span className="automation-template-icon"><Icon size={17} aria-hidden="true" /></span><b>{item.title[zh ? 0 : 1]}</b></span>
      <span className="automation-template-desc">{item.description[zh ? 0 : 1]}</span>
      <span className="automation-chips"><span className="automation-chip is-schedule">{describeSchedule({ trigger: 'schedule', cron: item.input.cron }, zh)}</span>{item.tags.map(tag => <span key={tag} className="automation-chip">{tagText(tag, zh)}</span>)}</span>
    </button> })}</div>
  </section>)}</div>
}
