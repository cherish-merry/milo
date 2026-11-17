import { useEffect, useRef } from 'react'
import { ChatComposer, ComposerArea, type ComposerFlow } from '../ChatComposer'
import { ChatImagePreview } from '../ChatImagePreview'
import { MarkdownContent } from '../MarkdownContent'
import { answerText } from '../answerPresentation'
import type { ChatFile, ChatImage } from '../model'
import { MessageAttachments } from '../ChatAttachments'
import { TaskActivity, activitySummary, taskTranscript } from './TaskActivity'
import { TaskAuthBridge } from './TaskAuthBridge'
import { TaskPermissions } from './TaskPermissions'
import { TaskQuestions } from './TaskQuestions'
import type { FlowUpdate, QueuedMessage, Task, TaskEvent, TaskSnapshot } from './model'
import { fallbackName } from './ModelSelector'
import { permissionConversation } from './permissionConversation'
import { ChangesSummary, GateButtons, gatedNode, gateTitle, nodeResult, UncoveredSteps } from './TaskProgress'
import type { GateDecision } from './api'
import { ArrowRight, CalendarClock, Info, Play, RefreshCw } from 'lucide-react'

export type ConversationActions = { approve?: () => void; resume?: () => void; skipStep?: (nodeID: string) => void; addStep?: (title: string) => void; answerGate?: (nodeID: string, decision: GateDecision) => void; startNewTask?: () => void; dismissNewTask?: () => void; applySnapshot?: (snapshot: TaskSnapshot) => void }

// 对话里的成果分隔（早期版本由 Milo 调度成果时留下的记录）：是哪个成果、第几个。
// 没有成果计划的任务（普通问答）后端返回 plan: null，一律按空数组读。
function stepLabel(task: Task, nodeID: string | undefined, zh: boolean) {
  if (nodeID === 'checks') return zh ? '交付检查' : 'Delivery checks'
  const plan = task.plan || []
  const index = plan.findIndex(node => node.id === nodeID)
  const node = plan[index]
  const name = node?.name?.trim() || node?.title?.trim() || nodeID || ''
  return index >= 0 ? `${zh ? '成果' : 'Outcome'} ${index + 1}/${plan.length} · ${name}` : name
}

// 计划待确认、等你处理关卡、执行暂停时，任务面板顶部的状态条已有同样的说明和按钮：只在面板收起时才放进对话末尾。
// 建议另开任务只在对话里出现，始终显示。
function PlanCards({ task, active, busy, zh, actions, panelOpen }: { task: Task; active: boolean; busy: boolean; zh: boolean; actions: ConversationActions; panelOpen: boolean }) {
  if (active) return null
  const last = [...task.events].reverse().find(event => ['user', 'proposal', 'paused', 'blocked', 'failed', 'step'].includes(event.kind))
  const plan = task.plan || []
  const remaining = plan.filter(node => ['pending', 'in_progress', 'running'].includes(node.status)).length
  const gate = !panelOpen && task.plan_state === 'blocked' ? gatedNode(task) : undefined
  return <>
    {gate && actions.answerGate && <div className="task-chat-card" role="alert"><div><b>{gateTitle(gate, zh)}</b><span>{nodeResult(gate.result).needsYou}</span></div><GateButtons m={gate} zh={zh} busy={busy} answer={actions.answerGate} /></div>}
    {!panelOpen && task.plan_state === 'proposed' && actions.approve && <div className="task-chat-card"><div><b>{zh ? `计划待确认 · ${plan.length} 个成果` : `Plan awaiting confirmation · ${plan.length} outcomes`}</b><span>{zh ? '确认后 Agent 会按顺序做完，右侧可以实时看到每个成果的进度和验收标准。也可以直接回复修改意见。' : 'Once confirmed, the agent works through them in order; follow each outcome and its acceptance on the right, or reply with changes.'}</span><UncoveredSteps task={task} zh={zh} busy={busy} skip={actions.skipStep} add={actions.addStep} /></div><button type="button" className="primary" disabled={busy} onClick={actions.approve}><Play size={14} aria-hidden="true" />{zh ? '确认并开始' : 'Confirm and start'}</button></div>}
    {!panelOpen && task.plan_state === 'ready' && actions.resume && last?.kind === 'paused' && <div className="task-chat-card"><div><b>{zh ? `已暂停 · 还有 ${remaining} 个成果` : `Paused · ${remaining} outcomes remaining`}</b><span>{zh ? '可以继续执行，也可以先回复调整。' : 'Continue now, or reply with adjustments first.'}</span></div><button type="button" className="primary" disabled={busy} onClick={actions.resume}><Play size={14} aria-hidden="true" />{zh ? '继续执行' : 'Continue'}</button></div>}
    {task.new_task && actions.startNewTask && <div className="task-chat-card is-suggestion"><div><b>{zh ? '建议在新任务中进行' : 'Suggested as a new task'}</b><span>{task.new_task.goal}</span></div>{actions.dismissNewTask && <button type="button" disabled={busy} onClick={actions.dismissNewTask}>{zh ? '留在本任务' : 'Keep here'}</button>}<button type="button" className="primary" disabled={busy} onClick={actions.startNewTask}>{zh ? '新建任务' : 'New task'}<ArrowRight size={14} aria-hidden="true" /></button></div>}
  </>
}

function runtimeSwitchLabel(event: TaskEvent, zh: boolean) {
  const to = fallbackName(event.runtime || ''), from = fallbackName(event.previous_runtime || '')
  const model = event.model ? (event.model.startsWith('service:') ? event.model.slice('service:'.length) : event.model) : ''
  const target = model ? `${to} · ${model}` : to
  if (zh) return `已从 ${from} 切换到 ${target}${event.resumed ? '，续接它之前的会话' : '，Milo 会把之前的对话转述给它'}`
  return `Switched from ${from} to ${target}${event.resumed ? ', resuming its earlier session' : '; Milo relays the conversation so far'}`
}

function SystemMessage({ title, text, zh }: { title: string; text: string; zh: boolean }) {
  return <details className="task-system-message"><summary><Info size={13} aria-hidden="true" /><span>{title}</span><small>{zh ? '发给 Agent 的说明' : 'Instruction sent to the agent'}</small></summary><p>{text}</p></details>
}

export function TaskConversation({ task, active, busy, error, send, continueTask, stop, zh, flow, runtime, flowUpdate, runtimeControl, modelControl, workspaceControl, permissionControl, connectorControl, contextControl, actions = {}, queued, openAutomation, panelOpen = false }: { panelOpen?: boolean; contextControl?: React.ReactNode;  runtime?: string; flowUpdate?: FlowUpdate; openAutomation?: (id: string) => void; actions?: ConversationActions; queued?: QueuedMessage[]; continueTask?: (target: string, message: string, notice?: string) => Promise<boolean>; workspaceControl?: React.ReactNode; permissionControl?: React.ReactNode; connectorControl?: React.ReactNode; modelControl?: React.ReactNode; runtimeControl?: React.ReactNode; flow?: ComposerFlow; task?: Task; active: boolean; busy: boolean; error: string; send: (text: string, images: ChatImage[], files: ChatFile[]) => Promise<{ ok: boolean; restoreDraft?: boolean }>; stop: () => void; zh: boolean }) {
  const messages = useRef<HTMLDivElement>(null), stick = useRef(true)
  useEffect(() => { if (stick.current && messages.current) messages.current.scrollTop = messages.current.scrollHeight }, [task])
  // 运行中流式文字在两次轮询之间逐字长出来，内容变化时也跟到底部；用户往上翻过就不再跟。
  // 空闲时不跟，展开历史过程不会把点开的那一行顶走。
  useEffect(() => {
    const list = messages.current
    if (!list || !active) return
    let frame = 0
    const observer = new MutationObserver(() => {
      if (!stick.current || frame) return
      frame = requestAnimationFrame(() => { frame = 0; list.scrollTop = list.scrollHeight })
    })
    observer.observe(list, { childList: true, subtree: true, characterData: true })
    return () => { observer.disconnect(); cancelAnimationFrame(frame) }
  }, [!!task, active])
  const rows = taskTranscript(task?.events || [], task?.status, task?.updated_at)
  const liveActivity = Array.isArray(rows.at(-1))
  const lastStart = task?.events.reduce((last, event, index) => event.kind === 'started' ? index : last, -1) ?? -1
  const permissionEvents = task?.events.slice(lastStart + 1) || []
  // 安全检查暂时不可用的拦截是临时故障，Agent 当场就能重试或换办法，不当成拒绝在对话里列出。
  const denials = permissionEvents.filter(event => event.progress?.Kind === 'denied' && !event.progress.DiagnosticHint?.startsWith('classifier_unavailable'))
  const permissionBlocked = !active && (task?.status === 'failed' || task?.status === 'blocked') && denials.length > 0
  return <section className="chat task-chat" aria-label={zh ? '任务对话' : 'Task conversation'}>
    {task ? <div className="message-list" ref={messages} onScroll={e => { const el = e.currentTarget; stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 120 }}>
      {rows.map((event, index) => {
        if (!Array.isArray(event) && event.kind === 'failed' && permissionBlocked && permissionEvents.some(item => item.seq === event.seq) && /^(工具授权被运行时拒绝|这一步未获运行时许可)/.test(event.text || '')) return null
        if (Array.isArray(event)) {
          const next = rows[index + 1]
          return <TaskActivity key={event[0].seq} events={event} cwd={task.workspace?.path} finalText={next && !Array.isArray(next) && next.kind === 'proposal' ? next.text : undefined} active={active && index === rows.length - 1 && !task.events.some(item => item.seq > event[event.length - 1].seq && ['failed', 'completed', 'stopped', 'cancelled', 'paused'].includes(item.kind))} completedAt={task.events.find(item => item.seq > event[event.length - 1].seq && ['proposal', 'failed', 'completed', 'stopped', 'cancelled', 'paused', 'user', 'started'].includes(item.kind))?.time} />
        }
        if (event.kind === 'queued') return <div className="task-step-divider task-run-queued" key={event.seq} role="note"><b>{event.text}</b></div>
        if (event.kind === 'runtime_switched') return <div className="task-step-divider task-runtime-switch" key={event.seq} role="note"><b>{runtimeSwitchLabel(event, zh)}</b></div>
        if (event.kind === 'step') return <div className="task-step-divider" key={event.seq}><b>{stepLabel(task, event.node_id, zh)}</b></div>
        if (event.kind === 'changes') return event.changes ? <div className="task-chat-changes" key={event.seq}><ChangesSummary taskID={task.id} changes={event.changes} zh={zh} compact /></div> : null
        // 自动化发来的消息标出来源，点击回到那条自动化。
        if (event.kind === 'scheduled') return <div className="user-message is-automation" key={event.seq}><div>{event.origin?.kind === 'automation' && <button type="button" className="automation-origin" disabled={!openAutomation} onClick={() => openAutomation?.(event.origin!.id)}><CalendarClock size={13} aria-hidden="true" />{zh ? `自动化 · ${event.origin.title}` : `Automation · ${event.origin.title}`}{event.origin.trigger === 'missed' && (zh ? ' · 补跑' : ' · catch-up')}{event.origin.trigger === 'manual' && (zh ? ' · 手动运行' : ' · manual')}</button>}{answerText(event.text || '')}</div></div>
        // Milo 代用户发出的续跑指令显示成一行系统提示，完整指令可以展开查看。
        if (event.kind === 'user' && event.origin?.kind === 'system') return <SystemMessage key={event.seq} title={event.origin.title} text={event.text || ''} zh={zh} />
        if (event.kind === 'user') return <div className="user-message" key={event.seq}><div>{answerText(event.text || '')}<div className="chat-images">{event.images?.map((image, imageIndex) => <ChatImagePreview key={imageIndex} image={image} label={`${zh ? '图片' : 'Image'} ${imageIndex + 1}`} />)}</div><MessageAttachments files={event.files} zh={zh} /></div></div>
        if (!event.text) return null
        // Agent 的回复原样展示，不按关键词整条替换：讨论登录本身的回复也会命中关键词，替换后就和原话对不上。
        const text = event.kind === 'failed' && /tool evidence|tool_use IDs/.test(event.text) ? (zh ? '执行进度未能核验，已有产物已保留。请先检查结果，需要继续时在对话中说明。' : 'Execution progress could not be verified. Existing results were retained. Review them before continuing.') : activitySummary(event.text, false)
        return <article className="assistant-message" key={event.seq}><div className="assistant-body"><MarkdownContent>{text}</MarkdownContent>{event.kind === 'failed' && /tool evidence|tool_use IDs/.test(event.text) && <details><summary>{zh ? '诊断详情' : 'Diagnostic details'}</summary><pre>{task.events.filter(e => e.kind === 'verification_diagnostic' && e.seq < event.seq).at(-1)?.text || event.text}</pre></details>}</div></article>
      })}
      {(queued || []).map((message, index) => message.origin?.kind === 'system' ? <SystemMessage key={`queued-${index}`} title={message.origin.title} text={message.text} zh={zh} /> : <div className="user-message task-queued-message" key={`queued-${index}`}><div>{message.text}<MessageAttachments files={message.files} zh={zh} /><small>{zh ? '这一轮结束后转达' : 'Sent when this turn ends'}</small></div></div>)}
      <PlanCards task={task} active={active} busy={busy} zh={zh} actions={actions} panelOpen={panelOpen} />
      {permissionBlocked && <article className="assistant-message"><div className="assistant-body">{denials.map(event => <p key={event.seq}>{permissionConversation(event, permissionEvents, zh)}</p>)}</div></article>}
      <TaskPermissions key={task.id} taskID={task.id} active={active} zh={zh} />
      <TaskQuestions key={`questions:${task.id}`} taskID={task.id} active={active} zh={zh} onSnapshot={actions.applySnapshot} />
      <TaskAuthBridge task={task} active={active} zh={zh} resume={async (custom?: string, notice?: string) => { const message = custom || (zh ? '授权已完成，请继续推进任务。' : 'Authorization is complete. Continue the task.'); if (continueTask && task) await continueTask(task.id, message, notice || (zh ? '授权已完成，任务继续' : 'Authorized; the task continues')); else await send(message, [], []) }} />
      {active && !liveActivity && <div className="thinking" role="status"><span>{zh ? '正在处理任务' : 'Working on your task'}</span><i /><i /><i /></div>}
    </div> : <div className="welcome"><h1>{zh ? '你想完成什么？' : 'What would you like to accomplish?'}</h1><p>{zh ? '直接说目标。从一个问题到复杂任务，无需模板或流程。' : 'Start with a goal. A quick question or a larger task—no template or workflow required.'}</p></div>}
    <ComposerArea error={error} hideAction={active || busy}>{task && flowUpdate && <FlowUpdateNotice update={flowUpdate} zh={zh} disabled={active || busy} onSwitch={flow?.refresh} />}<ChatComposer conversationId={`task:${task?.id || 'new'}`} flow={flow} runtimeControl={runtimeControl} modelControl={modelControl} workspaceControl={workspaceControl} permissionControl={permissionControl} connectorControl={connectorControl} contextControl={contextControl} send={send} streaming={active || busy} queueWhileStreaming={active && !!task} blocked={false} stop={stop} /></ComposerArea>
  </section>
}

// 参考 Flow 出了新版本时提示；切换只换参考，已完成的成果不动，还没开始的成果按新版本执行。
function FlowUpdateNotice({ update, zh, disabled, onSwitch }: { update: FlowUpdate; zh: boolean; disabled: boolean; onSwitch?: () => void }) {
  return <section className="flow-update-notice" aria-label={zh ? '参考 Flow 有新版本' : 'Reference Flow updated'}>
    <RefreshCw size={14} aria-hidden="true" />
    <div><b>{zh ? `「${update.name}」有新版本（第 ${update.latest} 版）` : `“${update.name}” has a new version (v${update.latest})`}</b><span>{disabled ? (zh ? `当前按第 ${update.current} 版执行，这一轮结束后可以切换。` : `Running on v${update.current}; switch after this turn.`) : (zh ? `当前按第 ${update.current} 版执行。切换后只影响还没开始的成果，已完成的保留；不切换就照旧进行。` : `Running on v${update.current}. Switching only affects outcomes not started yet; finished ones stay. Otherwise nothing changes.`)}</span></div>
    {onSwitch && <button type="button" disabled={disabled} onClick={onSwitch}>{zh ? '切换到新版本' : 'Switch to new version'}</button>}
  </section>
}
