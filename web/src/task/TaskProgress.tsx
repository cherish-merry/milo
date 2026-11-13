import { AlertCircle, Check, ChevronRight, Plus, Circle, CircleDashed, CircleSlash, GitCommitHorizontal, List, LoaderCircle, Network, Play, ShieldCheck, UserCheck, X } from 'lucide-react'
import { useState } from 'react'
import { FlowGraph, type GraphNode } from '../FlowGraph'
import { MarkdownContent } from '../MarkdownContent'
import { executionGraph, workflowComponents, workflowTitle } from './executionGraph'
import { LegacyArtifacts, TaskOutputList } from './TaskArtifacts'
import { DiffViewer, type DiffTarget } from './TaskDiff'
import type { GateDecision } from './api'
import { type Milestone, type Task, type TaskChanges, type TaskCheck, type TaskOutput } from './model'
import './outcomes.css'

export type NodeStatus = 'proposed' | 'pending' | 'in_progress' | 'completed' | 'blocked' | 'not_applicable' | 'failed'

// 旧文档里的状态别名统一到成果状态；未知状态按待执行处理。
export function nodeStatus(m: Milestone): NodeStatus {
  const status = (m.status || '').trim().toLowerCase()
  if (['completed', 'reported', 'done', 'succeeded'].includes(status)) return 'completed'
  if (['in_progress', 'running'].includes(status)) return 'in_progress'
  if (['not_applicable', 'skipped'].includes(status)) return 'not_applicable'
  if (status === 'proposed' || status === 'blocked' || status === 'failed') return status
  return 'pending'
}

export type NodeResult = { delivered: string; needsYou: string; limits: string; details: string }

function textField(value: unknown) {
  if (typeof value === 'string') return value.trim()
  if (Array.isArray(value)) return value.filter(item => typeof item === 'string').join('\n').trim()
  return ''
}

// 新结果是 {delivered, needs_you, limits, details}；旧结果可能是字符串或 {body, limitations}。
export function nodeResult(value: unknown): NodeResult {
  if (typeof value === 'string') return { delivered: value.trim(), needsYou: '', limits: '', details: '' }
  if (!value || typeof value !== 'object' || Array.isArray(value)) return { delivered: '', needsYou: '', limits: '', details: '' }
  const result = value as Record<string, unknown>
  const pick = (...keys: string[]) => keys.map(key => textField(result[key])).find(Boolean) || ''
  return { delivered: pick('delivered', 'body', 'conclusion', 'content', 'result'), needsYou: pick('needs_you'), limits: pick('limits', 'limitations'), details: pick('details') }
}

const statusLabel = (status: NodeStatus, zh: boolean) => (zh
  ? { proposed: '待确认', pending: '待执行', in_progress: '进行中', completed: '已完成', blocked: '需要你', not_applicable: '不适用', failed: '失败' }
  : { proposed: 'Proposed', pending: 'Pending', in_progress: 'In progress', completed: 'Done', blocked: 'Needs you', not_applicable: 'Not needed', failed: 'Failed' })[status]

// 用户负责的交付检查都确认过后，成果里写的「需要你」视为已经处理。
function userConfirmed(task: Task) {
  const checks = (task.checks || []).filter(check => check.owner === 'user')
  return checks.length > 0 && checks.every(check => check.status === 'passed' || check.status === 'skipped')
}

// 已完成但用户还要动手才能看到效果，且还没确认过。
export function awaitingUser(task: Task, m: Milestone) {
  return nodeStatus(m) === 'completed' && !!nodeResult(m.result).needsYou && !userConfirmed(task)
}

// 已完成但用户还要动手才能看到效果时，不显示成纯绿色的已完成。
// 需要授权的成果没等授权就开始或完成了：Milo 只标出来，不干预执行。
function StatusBadge({ m, status, zh, waiting }: { m: Milestone; status: NodeStatus; zh: boolean; waiting: boolean }) {
  return <>
    <i className={`task-outcome-status is-${waiting ? 'waiting' : status}`}>{statusLabel(status, zh)}{waiting && (zh ? ' · 待你操作' : ' · needs you')}</i>
    {m.unapproved && <i className="task-outcome-status is-unapproved" title={zh ? '这个环节需要你授权，但 Agent 没等授权就执行了' : 'This step needs your approval, but the agent ran it without waiting'}>{zh ? '未经授权执行' : 'Ran without approval'}</i>}
  </>
}

function StatusIcon({ status }: { status: NodeStatus }) {
  if (status === 'completed') return <Check size={14} aria-hidden="true" />
  if (status === 'in_progress') return <LoaderCircle size={14} className="spin" aria-hidden="true" />
  if (status === 'blocked' || status === 'failed') return <AlertCircle size={14} aria-hidden="true" />
  if (status === 'not_applicable') return <CircleSlash size={14} aria-hidden="true" />
  if (status === 'proposed') return <CircleDashed size={14} aria-hidden="true" />
  return <Circle size={14} aria-hidden="true" />
}

const graphState = (status: NodeStatus): GraphNode['state'] => ({ proposed: 'pending', pending: 'pending', in_progress: 'running', completed: 'succeeded', blocked: 'blocked', not_applicable: 'not_applicable', failed: 'failed' } as const)[status]

// 同一成果多轮执行的代码变更合并展示：文件按路径去重，提交按时间顺序。
export function mergeChanges(items: TaskChanges[]): TaskChanges | undefined {
  if (!items.length) return undefined
  const files = new Map<string, NonNullable<TaskChanges['files']>[number]>()
  const commits: NonNullable<TaskChanges['commits']> = []
  let truncated = false
  for (const item of items) {
    for (const file of item.files || []) {
      const previous = files.get(file.path)
      files.set(file.path, previous && previous.status !== 'reverted' && file.status !== 'reverted' ? { ...file, added: Math.max(previous.added || 0, file.added || 0), removed: Math.max(previous.removed || 0, file.removed || 0) } : file)
    }
    for (const commit of item.commits || []) if (!commits.some(existing => existing.sha === commit.sha)) commits.push(commit)
    truncated ||= !!item.truncated
  }
  // 每段都有快照时才能对比：从第一段之前看到最后一段之后。
  const from = items.every(item => item.from_tree && item.to_tree) ? items[0].from_tree : undefined
  return { branch: items.at(-1)?.branch, ...(from ? { from_tree: from, to_tree: items.at(-1)!.to_tree } : {}), files: [...files.values()].sort((a, b) => a.path.localeCompare(b.path)), commits, truncated }
}

export function nodeChanges(task: Task, nodeID: string) {
  return mergeChanges(task.events.filter(event => event.kind === 'changes' && event.node_id === nodeID && event.changes).map(event => event.changes!))
}

export function ChangesSummary({ taskID, changes, zh, compact }: { taskID: string; changes: TaskChanges; zh: boolean; compact?: boolean }) {
  const files = changes.files || [], commits = changes.commits || []
  const [diff, setDiff] = useState<DiffTarget>()
  const from = changes.from_tree, to = changes.to_tree
  const added = files.reduce((sum, file) => sum + (file.added || 0), 0), removed = files.reduce((sum, file) => sum + (file.removed || 0), 0)
  const label = (zh ? `${files.length} 个文件` : `${files.length} file${files.length === 1 ? '' : 's'}`) + (commits.length ? (zh ? ` · ${commits.length} 个提交` : ` · ${commits.length} commit${commits.length === 1 ? '' : 's'}`) : '')
  const status = (value: string) => (zh ? { added: '新增', deleted: '删除', renamed: '重命名', modified: '修改', committed: '已提交', reverted: '已还原' } : { added: 'added', deleted: 'deleted', renamed: 'renamed', modified: 'modified', committed: 'committed', reverted: 'reverted' } as Record<string, string>)[value as 'added'] || value
  return <details className={`task-changes ${compact ? 'is-compact' : ''}`}>
    <summary><GitCommitHorizontal size={15} aria-hidden="true" /><span>{zh ? '代码变更' : 'Code changes'}</span><b>{label}</b>{(added > 0 || removed > 0) && <span className="task-changes-lines"><i>+{added}</i> <s>−{removed}</s></span>}{changes.branch && <small>{changes.branch}</small>}</summary>
    {commits.length > 0 && <ul className="task-changes-commits">{commits.map(commit => <li key={commit.sha}><code>{commit.sha.slice(0, 7)}</code>{commit.subject}</li>)}</ul>}
    <ul className="task-changes-files">{files.map(file => <li key={file.path}><span className={`task-change-status is-${file.status}`}>{status(file.status)}</span>{from && to ? <button type="button" className="task-changes-file" title={zh ? `查看 ${file.path} 的改动` : `View changes in ${file.path}`} onClick={() => setDiff({ from, to, path: file.path })}><code>{file.path}</code></button> : <code title={file.path}>{file.path}</code>}{(file.added || file.removed) ? <span className="task-changes-lines"><i>+{file.added || 0}</i> <s>−{file.removed || 0}</s></span> : null}</li>)}</ul>
    {changes.truncated && <p className="muted">{zh ? '变更较多，只列出一部分。' : 'Only part of the changes is listed.'}</p>}
    {!(from && to) && files.length > 0 && <p className="muted">{zh ? '这段改动记录于旧版本，没有保存快照，无法查看对比。' : 'Recorded by an older version without snapshots; the diff is not available.'}</p>}
    {diff && <DiffViewer taskID={taskID} target={diff} zh={zh} close={() => setDiff(undefined)} />}
  </details>
}

export type PlanActions = { approve?: () => void; resume?: () => void; skipStep?: (nodeID: string) => void; addStep?: (title: string) => void; answerGate?: (nodeID: string, decision: GateDecision) => void; setCheck?: (id: string, status: string) => void; saveAsFlow?: () => void; draftFlow?: (update: boolean) => void; openFlow?: (id: string) => void; fixFlowDraft?: (error: string) => void }

// 等用户处理的环节关卡：Agent 停在这类成果前，用户授权、选择不执行或确认已完成后，Milo 把决定转达给 Agent。
export function gatedNode(task: Task) {
  return (task.plan || []).find(m => nodeStatus(m) === 'blocked' && (m.gate === 'approval' || m.gate === 'user'))
}

export function GateButtons({ m, zh, busy, answer }: { m: Milestone; zh: boolean; busy: boolean; answer?: (nodeID: string, decision: GateDecision) => void }) {
  if (!answer || nodeStatus(m) !== 'blocked') return null
  if (m.gate === 'user') return <button type="button" className="primary" disabled={busy} onClick={() => answer(m.id, 'done')}><Check size={14} aria-hidden="true" />{zh ? '我已完成' : 'I have done it'}</button>
  if (m.gate !== 'approval') return null
  return <>
    <button type="button" disabled={busy} onClick={() => answer(m.id, 'reject')}><CircleSlash size={14} aria-hidden="true" />{zh ? '不执行' : 'Skip'}</button>
    <button type="button" className="primary" disabled={busy} onClick={() => answer(m.id, 'approve')}><ShieldCheck size={14} aria-hidden="true" />{zh ? '授权并执行' : 'Approve and run'}</button>
  </>
}

// 计划确认前列出参考 Flow 里还没安排成果的环节：逐个确认跳过，或让 Agent 补上。
export function UncoveredSteps({ task, zh, busy, skip, add }: { task: Task; zh: boolean; busy: boolean; skip?: (nodeID: string) => void; add?: (title: string) => void }) {
  const steps = task.uncovered_steps || []
  if (!steps.length) return null
  return <div className="task-uncovered" role="group" aria-label={zh ? '未安排成果的环节' : 'Steps without outcomes'}>
    <b>{zh ? `参考 Flow 里有 ${steps.length} 个环节没有安排成果` : `${steps.length} reference step${steps.length === 1 ? ' has' : 's have'} no outcome`}</b>
    <ul>{steps.map(step => <li key={step.id}><span>{step.title || step.id}</span>
      {add && <button type="button" disabled={busy} onClick={() => add(step.title || step.id)}><Plus size={13} aria-hidden="true" />{zh ? '让 Agent 补上' : 'Ask agent to add'}</button>}
      {skip && <button type="button" disabled={busy} onClick={() => skip(step.id)}><CircleSlash size={13} aria-hidden="true" />{zh ? '确认跳过' : 'Skip it'}</button>}
    </li>)}</ul>
  </div>
}

export function gateTitle(m: Milestone, zh: boolean) {
  const name = m.name?.trim() || m.title?.trim() || m.id
  return m.gate === 'user' ? (zh ? `由你来做：${name}` : `Your step: ${name}`) : (zh ? `等你授权：${name}` : `Needs your approval: ${name}`)
}

// 沉淀为 Flow 的进度说明：Agent 在等用户回答、草稿没通过校验，或已存成哪个 Flow。
function flowDraftNote(task: Task, zh: boolean) {
  const draft = task.flow_draft
  if (!draft) return ''
  if (draft.status === 'saved' && draft.saved) return zh ? `已沉淀为 Flow「${draft.saved.name}」（版本 ${draft.saved.revision}）。` : `Saved as Flow “${draft.saved.name}” (version ${draft.saved.revision}).`
  if (draft.status === 'invalid') return zh ? `Flow 草稿没能保存：${draft.error || '格式不对'}` : `The Flow draft could not be saved: ${draft.error || 'invalid format'}`
  return zh ? 'Agent 还没写出 Flow 草稿：回答它在对话里的问题后会继续；没反应可以直接按计划生成。' : 'No Flow draft yet: answer the agent’s questions in chat, or generate one from the plan.'
}

// 沉淀为 Flow：默认交给 Agent 按「沉淀为 Flow」的方法起草；任务挂了参考 Flow 时可以选更新它还是另存；
// 草稿出问题或 Agent 不可用时，可以不经 Agent 直接按计划生成。
function FlowDraftButtons({ task, actions, busy, zh }: { task: Task; actions: PlanActions; busy: boolean; zh: boolean }) {
  const draft = task.flow_draft, reference = task.flow_reference
  const fallback = actions.saveAsFlow && <button type="button" disabled={busy} onClick={actions.saveAsFlow}>{zh ? '按计划直接生成' : 'Generate from plan'}</button>
  if (draft?.status === 'saved' && draft.saved) {
    const saved = draft.saved
    return <>
      {actions.draftFlow && <button type="button" disabled={busy} onClick={() => actions.draftFlow!(!!draft.flow_id)}>{zh ? '重新沉淀' : 'Redo'}</button>}
      {actions.openFlow && <button type="button" className="primary" disabled={busy} onClick={() => actions.openFlow!(saved.id)}>{zh ? '打开 Flow' : 'Open Flow'}</button>}
    </>
  }
  if (draft?.status === 'invalid') return <>
    {fallback}
    {actions.fixFlowDraft && <button type="button" className="primary" disabled={busy} onClick={() => actions.fixFlowDraft!(draft.error || '')}>{zh ? '让 Agent 修正' : 'Ask agent to fix'}</button>}
  </>
  if (draft?.status === 'drafting') return <>{fallback}</>
  if (!actions.draftFlow) return null
  if (reference) return <>
    <button type="button" disabled={busy} onClick={() => actions.draftFlow!(false)}>{zh ? '另存为新 Flow' : 'Save as new Flow'}</button>
    <button type="button" disabled={busy} onClick={() => actions.draftFlow!(true)} title={zh ? `把这次学到的写回「${reference.name}」，旧版本可在历史里恢复` : `Write what this task learned back into “${reference.name}”; older versions stay in history`}>{zh ? `更新「${reference.name}」` : `Update “${reference.name}”`}</button>
  </>
  return <button type="button" disabled={busy} onClick={() => actions.draftFlow!(false)}>{zh ? '沉淀为 Flow' : 'Save as Flow'}</button>
}

function PlanBanner({ task, active, zh, actions, busy }: { task: Task; active: boolean; zh: boolean; actions: PlanActions; busy: boolean }) {
  const plan = task.plan || []
  const running = plan.find(m => nodeStatus(m) === 'in_progress')
  const remaining = plan.filter(m => ['pending', 'in_progress'].includes(nodeStatus(m))).length
  const blocked = plan.filter(m => nodeStatus(m) === 'blocked' || nodeStatus(m) === 'failed')
  const userChecks = (task.checks || []).filter(check => check.owner === 'user' && check.status === 'pending')
  const name = (m: Milestone) => m.name?.trim() || m.title?.trim() || m.id
  if (active) {
    const label = running ? `${zh ? '正在做：' : 'Working on: '}${name(running)}` : task.plan_state === 'checking' ? (zh ? '正在执行交付检查' : 'Running delivery checks') : (zh ? '正在处理你的消息' : 'Handling your message')
    return <div className="task-plan-banner is-running" role="status"><LoaderCircle size={16} className="spin" aria-hidden="true" /><span>{label}</span></div>
  }
  switch (task.plan_state) {
    case 'proposed':
      return <div className="task-plan-banner is-proposed is-stacked"><div className="task-plan-banner-row"><div><b>{zh ? '计划待确认' : 'Plan awaiting confirmation'}</b><span>{zh ? `${plan.length} 个成果。确认后 Agent 按顺序做完，也可以在对话里提出修改。` : `${plan.length} outcomes. Once confirmed, the agent works through them in order. You can also ask for changes in chat.`}</span></div>{actions.approve && <button type="button" className="primary" disabled={busy} onClick={actions.approve}><Play size={14} aria-hidden="true" />{zh ? '确认并开始' : 'Confirm and start'}</button>}</div><UncoveredSteps task={task} zh={zh} busy={busy} skip={actions.skipStep} add={actions.addStep} /></div>
    case 'blocked': {
      const gate = gatedNode(task)
      if (gate) return <div className="task-plan-banner is-blocked" role="alert"><div><b>{gateTitle(gate, zh)}</b><span>{nodeResult(gate.result).needsYou}</span></div><GateButtons m={gate} zh={zh} busy={busy} answer={actions.answerGate} /></div>
      const needs = blocked.map(m => nodeResult(m.result).needsYou).find(Boolean)
      return <div className="task-plan-banner is-blocked"><div><b>{zh ? '需要你：' : 'Needs you: '}{blocked.map(name).join('、')}</b>{needs ? <span>{needs}</span> : <span>{zh ? '在对话中回复后会继续执行。' : 'Reply in chat and work continues.'}</span>}</div></div>
    }
    case 'ready':
      return <div className="task-plan-banner is-paused"><div><b>{zh ? '已暂停' : 'Paused'}</b><span>{zh ? `还有 ${remaining} 个成果未完成。` : `${remaining} outcomes remaining.`}</span></div>{actions.resume && <button type="button" className="primary" disabled={busy} onClick={actions.resume}><Play size={14} aria-hidden="true" />{zh ? '继续执行' : 'Continue'}</button>}</div>
    case 'checking': {
      const agentChecks = (task.checks || []).filter(check => check.owner !== 'user' && check.status === 'pending')
      // 需要授权的检查只能由用户在对话里明确授权，状态条直接说明在等什么。
      const approvals = agentChecks.filter(check => check.requires_approval)
      if (approvals.length) return <div className="task-plan-banner is-blocked"><div><b>{zh ? '等你授权：' : 'Waiting for approval: '}{approvals.map(check => check.title).join('、')}</b><span>{zh ? '在对话中明确授权后，Agent 会执行这些检查。' : 'Approve in chat and the agent will run these checks.'}</span></div></div>
      if (agentChecks.length) return <div className="task-plan-banner is-paused"><div><b>{zh ? '成果已完成' : 'Outcomes done'}</b><span>{zh ? `还有 ${agentChecks.length} 项交付检查。` : `${agentChecks.length} delivery checks remaining.`}</span></div>{actions.resume && <button type="button" className="primary" disabled={busy} onClick={actions.resume}><Play size={14} aria-hidden="true" />{zh ? '执行检查' : 'Run checks'}</button>}</div>
      return <div className="task-plan-banner is-blocked"><div><b>{zh ? '等你确认' : 'Waiting for you'}</b><span>{userChecks.map(check => check.title).join('、') || (zh ? '交付检查未全部通过。' : 'Some delivery checks have not passed.')}</span></div></div>
    }
    case 'done': {
      const waiting = plan.filter(m => awaitingUser(task, m))
      const note = flowDraftNote(task, zh)
      if (waiting.length) return <div className="task-plan-banner is-blocked"><div><b>{zh ? '已交付，还需要你：' : 'Delivered, needs you: '}{waiting.map(name).join('、')}</b><span>{nodeResult(waiting[0].result).needsYou}</span>{note && <span>{note}</span>}</div><FlowDraftButtons task={task} actions={actions} busy={busy} zh={zh} /></div>
      return <div className="task-plan-banner is-done"><Check size={16} aria-hidden="true" /><div><b>{zh ? '已全部交付' : 'Delivered'}</b>{note && <span>{note}</span>}</div><FlowDraftButtons task={task} actions={actions} busy={busy} zh={zh} /></div>
    }
  }
  return null
}

function OutcomeRow({ m, index, task, zh, selected, open, step, children }: { m: Milestone; index: number; task: Task; zh: boolean; selected: boolean; open: () => void; step?: string; children?: React.ReactNode }) {
  const status = nodeStatus(m), result = nodeResult(m.result)
  const outputs = (task.outputs || []).filter(output => output.node_id === m.id).length
  const changes = nodeChanges(task, m.id)
  const line = status === 'blocked' && result.needsYou ? result.needsYou : status === 'completed' || status === 'not_applicable' ? result.delivered || m.outcome : m.outcome || result.delivered || m.summary
  return <li className={`task-outcome is-${status} ${selected ? 'is-selected' : ''}`}>
    <button type="button" onClick={open} aria-expanded={selected} aria-label={`${m.name || m.title || m.id} · ${statusLabel(status, zh)}`}>
      <span className="task-outcome-mark"><StatusIcon status={status} /></span>
      <span className="task-outcome-body"><b><em>{index + 1}</em>{m.name?.trim() || m.title?.trim() || m.id}</b>{step && <small className="task-outcome-step">{zh ? `环节：${step}` : `Step: ${step}`}</small>}{line && !selected && <span>{line}</span>}</span>
      <span className="task-outcome-meta">{outputs > 0 && <small>{zh ? `${outputs} 个产出` : `${outputs} outputs`}</small>}{changes && <small>{zh ? `${changes.files?.length || 0} 处改动` : `${changes.files?.length || 0} changed`}</small>}<StatusBadge m={m} status={status} zh={zh} waiting={awaitingUser(task, m)} /><ChevronRight size={15} className="task-outcome-chevron" aria-hidden="true" /></span>
    </button>
    {children}
  </li>
}

// 成果完成后只给结果、需要用户做的事和改动文件；实现过程不展示。未完成时计划本身就是要看的内容。
function OutcomeDetail({ m, task, zh, close, inline, busy = false, answerGate }: { m: Milestone; task: Task; zh: boolean; close: () => void; inline?: boolean; busy?: boolean; answerGate?: PlanActions['answerGate'] }) {
  const status = nodeStatus(m), result = nodeResult(m.result)
  const outputs = (task.outputs || []).filter(output => output.node_id === m.id)
  const changes = nodeChanges(task, m.id)
  const settled = ['completed', 'not_applicable', 'blocked', 'failed'].includes(status) && !!(result.delivered || result.needsYou)
  const plan = <>
    {m.outcome && <section><h4>{zh ? '预期成果' : 'Expected outcome'}</h4><p>{m.outcome}</p></section>}
    {!!m.acceptance?.length && <section><h4>{zh ? '验收标准' : 'Acceptance'}</h4><ul className="task-outcome-acceptance">{m.acceptance.map((item, index) => <li key={index}>{item}</li>)}</ul></section>}
  </>
  const names = new Map((task.plan || []).map(node => [node.id, node.name || node.title || node.id]))
  const depends = !!m.depends_on?.length && <p className="task-outcome-depends">{zh ? '依赖：' : 'Depends on: '}{m.depends_on.map(id => names.get(id) || id).join('、')}</p>
  // 用户确认过交付检查后，「需要你」已经处理，不再提示。
  const needsYou = nodeStatus(m) === 'completed' && !awaitingUser(task, m) ? '' : result.needsYou
  return <section className="task-node-detail task-outcome-detail" aria-label={zh ? '成果详情' : 'Outcome details'}>
    {!inline && <header><div><StatusBadge m={m} status={status} zh={zh} waiting={awaitingUser(task, m)} /><h3>{m.name?.trim() || m.title?.trim() || m.id}</h3></div><button type="button" className="task-node-detail-close" title={zh ? '关闭详情' : 'Close details'} aria-label={zh ? '关闭详情' : 'Close details'} onClick={close}><X size={16} /></button></header>}
    {settled ? <>
      {result.delivered && <div className="task-outcome-result document-prose"><MarkdownContent>{result.delivered}</MarkdownContent></div>}
      {needsYou && <section className="task-outcome-callout"><UserCheck size={16} aria-hidden="true" /><div><h4>{zh ? '需要你' : 'Needs you'}</h4><MarkdownContent>{needsYou}</MarkdownContent>{m.gate && <div className="task-gate-actions"><GateButtons m={m} zh={zh} busy={busy} answer={answerGate} /></div>}</div></section>}
      {result.limits && <div className="task-outcome-limits"><b>{zh ? '注意：' : 'Note: '}</b><MarkdownContent>{result.limits}</MarkdownContent></div>}
      {outputs.length > 0 && <TaskOutputList task={task} outputs={outputs} zh={zh} />}
      {changes && <ChangesSummary taskID={task.id} changes={changes} zh={zh} />}
    </> : <>
      {plan}
      {result.limits && <div className="task-outcome-limits"><b>{zh ? '注意：' : 'Note: '}</b><MarkdownContent>{result.limits}</MarkdownContent></div>}
      {outputs.length > 0 && <section><h4>{zh ? '产出' : 'Outputs'}</h4><TaskOutputList task={task} outputs={outputs} zh={zh} /></section>}
      {changes && <ChangesSummary taskID={task.id} changes={changes} zh={zh} />}
      {depends}
    </>}
  </section>
}

function DeliverablesSection({ task, zh, nodeIDs }: { task: Task; zh: boolean; nodeIDs: Set<string> }) {
  const outputs = (task.outputs || []).filter(output => !output.node_id || nodeIDs.has(output.node_id))
  const legacy = (task.artifacts || []).some(artifact => artifact.archived !== false && !(task.outputs || []).some(output => output.id === artifact.output_id))
  if (!outputs.length && !legacy) return null
  return <section className="task-panel-section" aria-label={zh ? '交付物' : 'Deliverables'}>
    <h4>{zh ? '交付物' : 'Deliverables'}</h4>
    <TaskOutputList task={task} outputs={outputs} zh={zh} empty={<p className="muted">{zh ? '还没有产出。' : 'No outputs yet.'}</p>} />
    <LegacyArtifacts task={task} zh={zh} />
  </section>
}

// 只列需要用户参与的检查：用户确认的、要用户授权的，以及没通过的；Agent 自己跑完的不打扰用户。
function ChecksSection({ checks: all, zh, busy, setCheck, active, ready }: { checks: TaskCheck[]; zh: boolean; busy: boolean; active: boolean; ready: boolean; setCheck?: (id: string, status: string) => void }) {
  const checks = all.filter(check => check.owner === 'user' || check.status === 'failed' || (check.requires_approval && check.status === 'pending'))
  if (!checks.length) return null
  const label = (status: string) => (zh ? { passed: '通过', failed: '未通过', skipped: '跳过', pending: '待检查' } : { passed: 'Passed', failed: 'Failed', skipped: 'Skipped', pending: 'Pending' } as Record<string, string>)[status as 'passed'] || status
  return <section className="task-panel-section" aria-label={zh ? '交付检查' : 'Delivery checks'}>
    <h4>{zh ? '交付检查' : 'Delivery checks'}</h4>
    <ul className="task-checks">{checks.map(check => <li key={check.id} className={`is-${check.status}`}>
      <span className="task-check-mark">{check.status === 'passed' ? <Check size={14} aria-hidden="true" /> : check.status === 'failed' ? <AlertCircle size={14} aria-hidden="true" /> : check.status === 'skipped' ? <CircleSlash size={14} aria-hidden="true" /> : <ShieldCheck size={14} aria-hidden="true" />}</span>
      <span className="task-check-body"><b>{check.title}{check.owner === 'user' && <em>{zh ? '你来确认' : 'You confirm'}</em>}{check.requires_approval && <em>{zh ? '需授权' : 'Needs approval'}</em>}</b><small>{check.note || check.criteria}</small></span>
      {check.owner === 'user' && check.status === 'pending' && setCheck && !active && ready ? <span className="task-check-actions"><button type="button" disabled={busy} onClick={() => setCheck(check.id, 'passed')}>{zh ? '通过' : 'Pass'}</button></span> : <i>{label(check.status)}</i>}
    </li>)}</ul>
  </section>
}

export function TaskProgress({ task, zh, active = false, busy = false, actions = {}, resolvedReference, removeFlow }: { task: Task; zh: boolean; active?: boolean; busy?: boolean; actions?: PlanActions; resolvedReference?: Task['flow_reference']; removeFlow?: (nodeIDs: string[], title: string) => void }) {
  const [selected, setSelected] = useState('')
  const [activeFlow, setActiveFlow] = useState('')
  const [view, setView] = useState<'list' | 'graph'>('list')
  const text = (cn: string, en: string) => zh ? cn : en
  const exactReference = resolvedReference?.flow_id === task.flow_reference?.flow_id && resolvedReference?.version === task.flow_reference?.version ? resolvedReference : undefined
  const ref = exactReference || task.flow_reference
  const plan = task.plan || []
  const graph = executionGraph(plan, ref, zh)
  const graphNodes: GraphNode[] = plan.map(m => ({ id: m.id, title: graph.names.get(m.id), description: m.outcome || m.summary, state: graphState(nodeStatus(m)) }))
  const components = workflowComponents(plan, graph.edges)
  const subject = components.length === 1 ? task.name || task.goal : undefined
  const flows = components.map(component => ({ key: component.ids[0], ids: component.ids, edges: component.edges, title: workflowTitle(plan, component, graph.names, subject), nodes: graphNodes.filter(node => component.ids.includes(node.id)) }))
  // 默认展示正在执行或待确认的流程；都停下来时展示最近开始过的一条。
  const current = flows.find(flow => flow.key === activeFlow) || flows.find(flow => flow.nodes.some(node => node.state === 'running')) || flows.find(flow => flow.ids.some(id => nodeStatus(plan.find(m => m.id === id)!) === 'proposed')) || [...flows].reverse().find(flow => flow.nodes.some(node => node.state !== 'pending')) || flows[0]
  const openFlow = (key: string) => { setActiveFlow(key); setSelected('') }
  const ids = new Set(current?.ids || [])
  const members = plan.filter(m => ids.has(m.id))
  // 只有真正的分支或汇合才需要流程图；线性计划用清单更直接。
  const branched = (current?.edges || []).some(edge => (current?.edges || []).filter(other => other.source === edge.source).length > 1 || (current?.edges || []).filter(other => other.target === edge.target).length > 1)
  const shown = branched ? view : 'list'
  const done = members.filter(m => ['completed', 'not_applicable'].includes(nodeStatus(m))).length
  const workflowChecks = (task.checks || []).filter(check => !check.workflow || !current || members.some(m => m.workflow?.trim() === check.workflow?.trim()))
  // 成果所属的参考环节：一个环节拆成几个成果、或成果名和环节名不同时标出来。
  const stepTitles = new Map((ref?.nodes || []).map(node => [node.id, node.title]))
  const stepOf = (m: Milestone) => {
    const title = m.reference_node_id ? stepTitles.get(m.reference_node_id) : undefined
    if (!title) return undefined
    const siblings = plan.filter(other => other.reference_node_id === m.reference_node_id).length
    return siblings > 1 || (m.name?.trim() || m.title?.trim()) !== title ? title : undefined
  }
  const detail = plan.find(m => m.id === selected)
  const hasOutputs = (task.outputs || []).length > 0 || (task.artifacts || []).length > 0
  return <section className="task-outcomes" aria-label={text('任务成果', 'Task outcomes')}>
    {plan.length > 0 && <PlanBanner task={task} active={active} zh={zh} actions={actions} busy={busy} />}
    {!!task.skipped_steps?.length && <p className="task-skipped-steps">{text('已确认跳过的环节：', 'Skipped steps: ')}{task.skipped_steps.map(id => ref?.nodes?.find(node => node.id === id)?.title || id).join('、')}</p>}
    {current ? <article className="task-flow-card">
      {flows.length > 1 && <div className="task-flow-tabs" role="tablist" aria-label={text('切换交付目标', 'Switch delivery goal')}>{flows.map((flow, index) => <div className="task-flow-tab" role="presentation" key={flow.key}>
        <button type="button" id={`task-flow-tab-${flow.key}`} role="tab" aria-selected={flow.key === current.key} aria-controls={`task-flow-panel-${flow.key}`} tabIndex={flow.key === current.key ? 0 : -1} title={flow.title} onClick={() => openFlow(flow.key)} onKeyDown={event => {
          if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
          event.preventDefault()
          const next = flows[event.key === 'Home' ? 0 : event.key === 'End' ? flows.length - 1 : (index + (event.key === 'ArrowRight' ? 1 : flows.length - 1)) % flows.length]
          openFlow(next.key)
          document.getElementById(`task-flow-tab-${next.key}`)?.focus()
        }}>{flow.title}</button>
        {removeFlow && <button type="button" className="task-flow-close" title={text(`删除：${flow.title}`, `Delete: ${flow.title}`)} aria-label={text(`删除：${flow.title}`, `Delete: ${flow.title}`)} onClick={() => { setSelected(''); removeFlow(flow.ids, flow.title) }}><X size={12} /></button>}
      </div>)}</div>}
      <header className="task-outcome-heading" id={`task-flow-panel-${current.key}`}>
        <div className="task-outcome-title"><h3>{flows.length === 1 ? current.title : text('成果', 'Outcomes')}</h3><small>{text(`${done}/${members.length} 已完成`, `${done}/${members.length} done`)}</small></div>
        {branched && <div className="task-view-toggle" role="group" aria-label={text('视图', 'View')}><button type="button" aria-pressed={shown === 'list'} title={text('清单', 'List')} onClick={() => setView('list')}><List size={15} /></button><button type="button" aria-pressed={shown === 'graph'} title={text('流程图', 'Graph')} onClick={() => setView('graph')}><Network size={15} /></button></div>}
        {flows.length === 1 && removeFlow && <button type="button" className="task-flow-close" title={text('删除这批成果', 'Delete these outcomes')} aria-label={text('删除这批成果', 'Delete these outcomes')} onClick={() => { setSelected(''); removeFlow(current.ids, current.title) }}><X size={13} /></button>}
      </header>
      {shown === 'list'
        ? <ol className="task-outcome-list">{members.map((m, index) => <OutcomeRow key={m.id} m={m} index={index} task={task} zh={zh} step={stepOf(m)} selected={m.id === selected} open={() => setSelected(m.id === selected ? '' : m.id)}>{m.id === selected && <OutcomeDetail inline m={m} task={task} zh={zh} busy={busy || active} answerGate={actions.answerGate} close={() => setSelected('')} />}</OutcomeRow>)}</ol>
        : <div className="task-progress-canvas" role="tabpanel"><FlowGraph navigable showKey={false} inspectorOpen={!!selected} nodes={current.nodes} edges={current.edges} selectedId={selected} onSelect={setSelected} /></div>}
    </article> : <p className="task-outcome-empty">{text('需要拆解的交付会先在这里列出成果计划，确认后按顺序执行。', 'Larger deliveries list their outcome plan here first and run after you confirm.')}</p>}
    {detail && shown === 'graph' && <OutcomeDetail m={detail} task={task} zh={zh} busy={busy || active} answerGate={actions.answerGate} close={() => setSelected('')} />}
    {hasOutputs && <DeliverablesSection task={task} zh={zh} nodeIDs={ids} />}
    {/* 用户确认的检查要等成果全部完成后再确认，避免在交付前误点通过。 */}
    <ChecksSection checks={plan.length ? workflowChecks : []} zh={zh} busy={busy} active={active} ready={task.plan_state === 'checking' || task.plan_state === 'done'} setCheck={actions.setCheck} />
  </section>
}

export type { TaskOutput }
