import { useEffect, useMemo, useRef, useState } from 'react'
import { ChatComposer, ComposerArea, type ComposerReferences, type MentionItem, type MessageRefs } from '../ChatComposer'
import { MessageRefChips, splitRefs } from '../MessageRefs'
import { listSkills } from '../api'
import { ChatImagePreview } from '../ChatImagePreview'
import { MarkdownContent, MarkdownLinkContext, RegisteredOutputContext, registeredOutputMatcher } from '../MarkdownContent'
import { answerRecordText, answerText } from '../answerPresentation'
import type { ChatFile, ChatImage } from '../model'
import { MessageAttachments } from '../ChatAttachments'
import { TaskActivity, activitySummary, taskTranscript } from './TaskActivity'
import { TaskAuthBridge, needsLarkAuth } from './TaskAuthBridge'
import { permissionInstance, useTaskPermissions } from './TaskPermissions'
import { QuestionCard, useTaskQuestions } from './TaskQuestions'
import { TabRow, useComposerTabs, type ComposerTab } from './ComposerTabs'
import { useChatDrafts } from '../ChatDrafts'
import { ComposerAnswerProvider, useAnswerSlots } from './composerAnswer'
import type { QueuedMessage, Task, TaskEvent, TaskSnapshot } from './model'
import { ForwardRow, GateAnswer, MentionJump, MessageText, TopicSide, TopicThread, type InboxController, type RelayAnswer, type Topics } from './Topics'
import { describePermission } from './permissionText'
import { taskAPI, type PermissionDecision } from './api'
import { fallbackName } from './ModelSelector'
import { permissionConversation } from './permissionConversation'
import { ArrowRight, CalendarClock, ChevronRight, Info, ListChecks } from 'lucide-react'
import { RoleAvatar, Speaker } from './TeamViews'
import { MiloMark } from '../ui/BrandIcons'

export type ConversationActions = { approve?: () => void; resume?: () => void; setCheck?: (id: string, status: string) => void; startNewTask?: () => void; dismissNewTask?: () => void; applySnapshot?: (snapshot: TaskSnapshot) => void }

// 群里的对话多带的东西：替任务说话的是谁、任务卡怎么画、角色表、打 @ 的候选。
export type ConversationTeam = { owner: { name: string; glyph: string; color?: string; image?: string }; groupOwner?: { name: string; glyph: string; color?: string; image?: string }; gone?: (id: string) => boolean; card: (id: string, title: string, topic?: { inTopic: boolean; onMain: () => void; expanded: boolean }) => React.ReactNode; roles: import('./team').Role[]; mentions?: MentionItem[]; board?: (ctl: { open: (id: string) => void; current?: string; showChat: () => void }) => React.ReactNode; relayChat?: string; noted?: (target: string, text: string) => void; openTask?: (text: string, images: ChatImage[], files: ChatFile[]) => Promise<{ id: string }>; placeholder?: string }

// 输入框的去向：回复某个任务（话送进那个任务的群主）或 @ 某个成员（话送进它正在跑的子任务）。
type Target = { id: string; kind: 'task' | 'member'; name: string; glyph?: string; color?: string }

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

function runtimeSwitchLabel(event: TaskEvent, zh: boolean) {
  const to = fallbackName(event.runtime || ''), from = fallbackName(event.previous_runtime || '')
  const model = event.model ? (event.model.startsWith('service:') ? event.model.slice('service:'.length) : event.model) : ''
  const target = model ? `${to} · ${model}` : to
  if (zh) return `已从 ${from} 切换到 ${target}${event.resumed ? '，续接它之前的会话' : '，Milo 会把之前的对话转述给它'}`
  return `Switched from ${from} to ${target}${event.resumed ? ', resuming its earlier session' : '; Milo relays the conversation so far'}`
}

const teamOrigins = ['member', 'task', 'owner', 'review']
// 群主和成员之间的话按对话显示（用户 11-21：不要做成“看交代”的形式）：成员页里群主的说明和中途的话是群主说的，
// 群主页里成员的交代是成员说的；谁说的带头像，长的折三行“展开全文”。早期“任务做好了”的转达仍收成一行。
function TeamMessage({ event, zh, roles, groupOwner, openTask }: { event: TaskEvent; zh: boolean; openTask?: (id: string) => void; roles?: import('./team').Role[]; groupOwner?: { name: string; glyph: string; color?: string; image?: string } }) {
  const origin = event.origin!
  const role = origin.kind === 'member' ? roles?.find(item => item.id === origin.id) : undefined
  const text = (event.text || '').replace(/^群主交给你的说明：\s*/, '').replace(/^【成员交代】/, '')
  if (origin.kind === 'task') return <details className="team-report"><summary><b>{zh ? `任务「${origin.title}」做好了` : `Task “${origin.title}” is done`}</b><em>{zh ? '看交代' : 'Details'}<ChevronRight size={13} aria-hidden="true" /></em></summary><p>{event.text}</p></details>
  const who = origin.kind === 'member'
    ? { name: role?.name || origin.title, glyph: role?.avatar.glyph || [...origin.title][0] || '?', color: role?.avatar.color, image: role?.avatar.image }
    : groupOwner || { name: zh ? '群主' : 'Owner', glyph: zh ? '主' : 'O', color: undefined }
  // 成员交回的交代（Milo 拼给群主看的）：用户默认只看一行“C 交回了「哪一项」”，点开才看它自己的话；各项结果、中途的话、子任务 id 都不摊开
  // （用户 11-21：太长了，实际用户不会看；信息量太大、内部细节直接透传）。
  // 成员问群主：只露一行，点开看原话；写给群主的处理说明不给用户看。
  if (origin.kind === 'member' && text.startsWith('【成员提问】')) {
    const asked = text.split('\n').slice(1).filter(line => /^\s*- /.test(line)).join('\n')
    return <FoldRow who={who} label={zh ? '问了群主' : 'asked the owner'} item={/做「(.+?)」）问：/.exec(text)?.[1] || ''} body={asked} zh={zh} />
  }
  if (origin.kind === 'member') {
    const lines = text.split('\n')
    const head = /^(.+?)（.+?）(.+?)「(.+?)」。?$/.exec(lines[0] || '')
    const verdict = head?.[2] || (zh ? '交回了' : 'reported'), item = head?.[3] || ''
    const stop = lines.findIndex((line, index) => index > 0 && /^(各项：|交付：|你中途对它说|用户中途对它说|你决定|子任务：|原因：)/.test(line))
    const body = lines.slice(1, stop < 0 ? undefined : stop).join('\n').trim() || lines.slice(stop < 0 ? 1 : stop).filter(line => !/^(子任务：|你决定)/.test(line)).join('\n').trim()
    const child = /子任务：([0-9a-f-]{36})/.exec(text)?.[1]
    const label = verdict === '做完了' ? (zh ? '交回了' : 'handed back') : verdict
    return <FoldRow who={who} label={label} item={item} body={body} zh={zh} link={child && openTask ? { text: zh ? `看 ${who.name} 的过程` : `Open ${who.name}'s work`, go: () => openTask(child) } : undefined} />
  }
  // 群主的验收意见（origin review）：通过的只是记一笔，带“验收”标签；要改的会把成员叫起来接着做。
  const tag = origin.kind === 'review' ? (zh ? '验收' : 'Review') : undefined
  return <article className="assistant-message team-message"><div className="assistant-body"><Speaker glyph={who.glyph} color={who.color} image={who.image} owner={!who.color} name={who.name} tag={tag} /><div className="team-message-text"><MessageText text={text} zh={zh} /></div></div></article>
}

// 父任务页里群主怎么指挥成员（Milo 记的 coordination 事件）：派给谁、交代了什么；中途对它说了什么；验收通过还是要改。
// 用户关心的 B（群主指导各角色的过程）就是这几行，点“看过程”进成员自己的页面看 C。
function CoordinationRow({ event, zh, roles, groupOwner, openTask }: { event: TaskEvent; zh: boolean; roles?: import('./team').Role[]; groupOwner?: { name: string; glyph: string; color?: string; image?: string }; openTask?: (id: string) => void }) {
  const origin = event.origin!
  const role = roles?.find(item => item.id === origin.id)
  const member = { name: role?.name || origin.title, glyph: role?.avatar.glyph || [...(origin.title || '?')][0] || '?', color: role?.avatar.color, image: role?.avatar.image }
  const owner = groupOwner || { name: zh ? '群主' : 'Owner', glyph: zh ? '主' : 'O', color: undefined }
  const lines = (event.text || '').split('\n')
  const item = origin.kind === 'delegate' ? /^「(.+)」$/.exec(lines[0] || '')?.[1] : undefined
  const body = origin.kind === 'delegate' ? lines.slice(1).join('\n').trim() : (event.text || '').trim()
  const passed = origin.kind === 'review' ? /^通过/.test(body) : undefined
  const detail = passed !== undefined ? body.replace(/^(通过。|没通过，接着改：)/, '') : body
  // 一行一件事：“G 派给 C「…」”“G 对 C 说”“G 验收 C 通过”；交代原文、说的话、验收意见都折着，点开才看（用户 11-21：内部细节不要直接透传）。
  const verb = origin.kind === 'delegate' ? (zh ? '派给' : 'assigned to') : origin.kind === 'review' ? (zh ? '验收' : 'reviewed') : (zh ? '对' : 'to')
  const head = <>
    <RoleAvatar glyph={owner.glyph} color={owner.color} image={owner.image} owner={!owner.color} size="xs" /><b>{owner.name}</b><span className="team-coordination-verb">{verb}</span><RoleAvatar glyph={member.glyph} color={member.color} image={member.image} size="xs" /><b>{member.name}</b>
    {origin.kind === 'message' && <span className="team-coordination-verb">{zh ? '说' : ''}</span>}{item && <small>「{item}」</small>}
    {origin.kind === 'review' && <em className={passed ? 'is-pass' : 'is-wait'}>{passed ? (zh ? '通过' : 'passed') : (zh ? '要改' : 'revise')}</em>}
  </>
  return <FoldRow head={head} className={`team-coordination is-${origin.kind}${passed === false ? ' is-revise' : ''}`} body={detail} preview={origin.kind !== 'delegate'} zh={zh} link={origin.topic && openTask ? { text: zh ? `看 ${member.name} 的过程` : `Open ${member.name}'s work`, go: () => openTask(origin.topic!) } : undefined} />
}

// 父任务页上的一行：默认只有头部（谁对谁做了什么），点头部展开正文；preview 为真时头部后面带正文的前一句。
function FoldRow({ who, label, item, head, className, body, preview, zh, link }: { who?: { name: string; glyph: string; color?: string; image?: string }; label?: string; item?: string; head?: React.ReactNode; className?: string; body: string; preview?: boolean; zh: boolean; link?: { text: string; go: () => void } }) {
  const [open, setOpen] = useState(false)
  // 第一句：到第一个句末标点（含）或第一个换行为止。不用后行断言：macOS 12 / 13 早期的 WebKit 不认，整个脚本会解析失败。
  const first = body.match(/^[^\n。！？!?；;]*[。！？!?；;]?/)?.[0]?.trim() || ''
  const hint = preview && !open && first ? (first.length > 48 ? `${first.slice(0, 47)}…` : first) : ''
  return <article className={`assistant-message team-message team-fold${open ? ' is-open' : ''}${className ? ` ${className}` : ''}`}><div className="assistant-body">
    <p className="team-speaker team-fold-head" role={body ? 'button' : undefined} tabIndex={body ? 0 : undefined} aria-expanded={body ? open : undefined} onClick={() => body && setOpen(!open)} onKeyDown={event => { if (body && (event.key === 'Enter' || event.key === ' ')) { event.preventDefault(); setOpen(!open) } }}>
      {head ?? <><RoleAvatar glyph={who!.glyph} color={who!.color} image={who!.image} size="xs" /><b>{who!.name}</b>{label && <span className="team-coordination-verb">{label}</span>}{item && <small>「{item}」</small>}</>}
      {hint && <span className="team-fold-hint">{hint}</span>}
      {body && <ChevronRight size={13} aria-hidden="true" className="team-fold-chevron" />}
    </p>
    {open && <div className="team-message-text"><MessageText text={body} zh={zh} /></div>}
    {(open || !body) && link && <button type="button" className="team-message-link is-fold" onClick={link.go}>{link.text}<ChevronRight size={12} aria-hidden="true" /></button>}
  </div></article>
}

// 群聊里不唤醒群主的一行灰字：「X」做好了 · 结果 2 · 等你验收，「Y」停了：原因。点任务名进任务。
function GroupNote({ event, zh, openTask }: { event: TaskEvent; zh: boolean; openTask?: (id: string) => void }) {
  const origin = event.origin!
  return <div className="team-note" role="note"><i aria-hidden="true" />{openTask ? <button type="button" onClick={() => openTask(origin.id)}>「{origin.title}」</button> : <b>「{origin.title}」</b>}<span>{event.text}</span><span className="sr-only">{zh ? '任务状态' : 'Task status'}</span></div>
}

// 用户在群里对某个任务或成员说的话：照用户消息显示，气泡里先写去向。
function RelayMessage({ event, zh, openTask, roles }: { event: TaskEvent; zh: boolean; openTask?: (id: string) => void; roles?: import('./team').Role[] }) {
  const origin = event.origin!
  const role = origin.kind === 'member' ? roles?.find(item => item.id === origin.id) : undefined
  const label = origin.kind === 'member'
    ? <><RoleAvatar glyph={role?.avatar.glyph || [...origin.title][0] || '?'} color={role?.avatar.color} image={role?.avatar.image} size="xs" />@{role?.name || origin.title}</>
    : <>{zh ? `回复任务「${origin.title}」` : `To task “${origin.title}”`}</>
  return <div className="user-message is-relay"><div>{origin.kind === 'task' && openTask ? <button type="button" className="team-relay-to" onClick={() => openTask(origin.id)}>{label}</button> : <span className="team-relay-to">{label}</span>}{answerRecordText(event.text || '')}</div></div>
}

function SystemMessage({ title, text, zh }: { title: string; text: string; zh: boolean }) {
  return <details className="task-system-message"><summary><Info size={13} aria-hidden="true" /><span>{title}</span><small>{zh ? '发给 Agent 的说明' : 'Instruction sent to the agent'}</small></summary><p>{text}</p></details>
}

const shorten = (text: string, max: number) => text.length > max ? `${text.slice(0, max - 1)}…` : text

type Timed = ComposerTab & { at: number }

// 所有要用户做的事都收在输入框顶边的标签页里：授权、提问、关卡、计划确认、继续、交付检查、飞书授权、另开任务、验收。
// 按开始等的时间排，等得最久的在前；没有时间的（计划确认这类）排在后面。一次只展开一个，点了按钮标签就消失。
function useTaskTabs({ task, active, busy, zh, actions, resumeAuth, inbox, topics, chat, openTask, reply, relay }: { relay?: RelayAnswer; task?: Task; active: boolean; busy: boolean; zh: boolean; actions: ConversationActions; resumeAuth: (message?: string, notice?: string) => Promise<void>; inbox: InboxController; topics?: Topics; chat: boolean; openTask?: (id: string) => void; reply: (target: Target) => void }) {
  const taskID = task?.id || ''
  const questions = useTaskQuestions({ taskID, active, zh, onSnapshot: actions.applySnapshot })
  const permissions = useTaskPermissions({ taskID, active, zh })
  const tabs: Timed[] = []
  const text = (cn: string, en: string) => zh ? cn : en
  const plan = task?.plan || []
  const at = (value?: string) => { const time = value ? Date.parse(value) : NaN; return Number.isFinite(time) ? time : Number.MAX_SAFE_INTEGER }
  if (task) for (const permission of permissions.pending) {
    const instance = permissionInstance(permission), waiting = permissions.answering.includes(instance)
    tabs.push({ id: `perm:${instance}`, at: at(permission.created_at), since: permission.created_at, tone: 'amber', title: text(`要允许：${describePermission(permission.tool, permission.summary, true).headline}？`, `Allow: ${describePermission(permission.tool, permission.summary, false).headline}?`), body: <TabRow text={permission.reason || text('只允许这一次，不改默认权限。', 'Allowed once; defaults stay unchanged.')} actions={[{ label: text('允许这次', 'Allow once'), primary: true, disabled: waiting, onClick: () => void permissions.answer(permission, 'allow_once') }, { label: text('拒绝', 'Deny'), disabled: waiting, onClick: () => void permissions.answer(permission, 'deny') }]}>{permissions.error && <p className="composer-tab-error" role="alert">{permissions.error}</p>}</TabRow> })
  }
  if (task) for (const question of questions.pending) {
    const first = question.questions[0]
    tabs.push({ id: `q:${question.id}`, at: at(question.created_at), since: question.created_at, tone: 'amber', title: shorten(first?.question || text('需要你回答', 'Needs your answer'), 80), body: <><QuestionCard embedded question={question} zh={zh} leaving={questions.leaving.includes(question.id)} busy={questions.answering === question.id} disabled={!!questions.answering || questions.leaving.includes(question.id)} submit={(answers, skipped) => void questions.answer(question, answers, skipped)} />{questions.error && <p className="composer-tab-error" role="alert">{questions.error}</p>}</> })
  }
  // 收件箱：标签前面写明是谁、在哪个任务里；答了直接回给那个成员或任务，别的项不受影响。
  // 群聊里有话题的放在话题里（@你 的回复带按钮），不做标签页。
  if (task) for (const item of inbox.pending) {
    if (chat && topics?.byId.has(item.parent_id)) continue
    // 成员的提问在群主手上：群主能定就定，要你定的由它来问，这里不出现成员原话（用户 12-07）。
    if (item.via === 'owner') continue
    const id = inbox.key(item), waiting = inbox.answering === id
    const where = chat ? text(`在任务「${item.parent_name}」`, `in “${item.parent_name}”`) : ''
    const error = inbox.error
    const base = { id: `in:${id}`, at: at(item.since), since: item.since }
    if (item.kind === 'question' && item.question) {
      const first = item.question.questions[0]
      tabs.push({ ...base, tone: 'amber', title: text(`${item.name}问：${shorten(first?.question || '', 60)}`, `${item.name} asks: ${shorten(first?.question || '', 60)}`), body: <><p className="composer-tab-note">{text(`答案直接回给${item.name}${where}，它接着做${item.node ? `「${item.node}」` : ''}；别的项不受影响。`, `Your answer goes straight to ${item.name} ${where}; it continues${item.node ? ` “${item.node}”` : ''}. Other items are unaffected.`)}</p><QuestionCard embedded question={{ ...item.question, offline: false }} zh={zh} leaving={false} busy={waiting} disabled={!!inbox.answering} submit={(answers, skipped) => void inbox.answer(item, answers, skipped)} />{error && <p className="composer-tab-error" role="alert">{error}</p>}</> })
    } else if (item.kind === 'permission' && item.permission) {
      tabs.push({ ...base, tone: 'neutral', title: text(`${item.name}${describePermission(item.permission.tool, item.permission.summary, true).headline}`, `${item.name}: ${describePermission(item.permission.tool, item.permission.summary, false).headline}`), body: <TabRow text={[item.permission.reason || text('只允许这一次。', 'Allowed once.'), where ? text(`${item.name}${where}做${item.node ? `「${item.node}」` : ''}。`, `${item.name} is working ${where}.`) : ''].filter(Boolean).join(' ')} actions={[{ label: text('允许这次', 'Allow once'), primary: true, disabled: waiting, onClick: () => void inbox.decide(item, 'allow_once') }, { label: text('拒绝', 'Deny'), disabled: waiting, onClick: () => void inbox.decide(item, 'deny') }]}>{error && <p className="composer-tab-error" role="alert">{error}</p>}</TabRow> })
    } else if (item.kind === 'stopped') {
      const target: Target = { id: item.task_id, kind: 'task', name: item.parent_name }
      const stoppedSuffix = item.node ? text(`停在「${item.node}」`, ` is stuck at “${item.node}”`) : text('停了', ' stopped')
      tabs.push({ ...base, tone: 'amber', title: text(`「${item.parent_name}」`, `“${item.parent_name}”`) + stoppedSuffix, label: <><em>{text(`「${item.parent_name}」`, `“${item.parent_name}”`)}</em><b>{stoppedSuffix}</b></>, body: item.node && relay
        ? <GateAnswer item={item} relay={relay}><TabRow text={`${item.reason || text(`${item.name || '群主'}在等你定。`, 'The owner needs your decision.')}${text('直接在下面的输入框回复。', ' Reply in the box below.')}`} actions={openTask ? [{ label: text('打开任务', 'Open task'), onClick: () => openTask(item.parent_id) }] : []} /></GateAnswer>
        : <TabRow text={item.reason || text('没有留下原因。', 'No reason was recorded.')} actions={[...(openTask ? [{ label: text('打开任务', 'Open task'), primary: true, onClick: () => openTask(item.parent_id) }] : []), { label: text('回复任务', 'Reply to task'), primary: !openTask, onClick: () => reply(target) }]} /> })
    }
  }
  if (task && !active) {
    const later = Number.MAX_SAFE_INTEGER
    if (task.plan_state === 'proposed' && actions.approve) tabs.push({ id: 'plan', at: later, tone: 'amber', title: text(`要开始做这 ${plan.length} 项吗？`, `Start these ${plan.length} items?`), body: <TabRow text={text('开始后按上面的图逐项做；要改直接在下面说。', 'Items run in the order shown above; ask for changes below.')} actions={[{ label: text('开始', 'Start'), primary: true, disabled: busy, onClick: actions.approve }]} /> })
    const last = [...task.events].reverse().find(event => ['user', 'proposal', 'paused', 'blocked', 'failed', 'step'].includes(event.kind))
    const remaining = plan.filter(node => ['pending', 'in_progress', 'running'].includes(node.status)).length
    // 成员还在做的时候群主这一轮结束是正常的，不问“继续吗”。
    const membersBusy = plan.some(node => ['starting', 'running', 'waiting_user'].includes(node.delegation?.state || ''))
    if (task.plan_state === 'ready' && actions.resume && last?.kind === 'paused' && !membersBusy) tabs.push({ id: 'resume', at: later, tone: 'neutral', title: text('已暂停，继续吗？', 'Paused. Continue?'), body: <TabRow text={text(`还有 ${remaining} 项没做。`, `${remaining} items left.`)} actions={[{ label: text('继续', 'Continue'), primary: true, disabled: busy, onClick: actions.resume }]} /> })
    const checks = task.checks || []
    if (task.plan_state === 'checking' && actions.resume) {
      const agentChecks = checks.filter(check => check.owner !== 'user' && check.status === 'pending')
      if (agentChecks.length) tabs.push({ id: 'checks', at: later, tone: 'neutral', title: text(`还有 ${agentChecks.length} 项检查要跑`, `${agentChecks.length} checks to run`), body: <TabRow text={agentChecks.map(check => check.title).join(text('、', ', '))} actions={[{ label: text('执行检查', 'Run checks'), primary: true, disabled: busy, onClick: actions.resume }]} /> })
    }
    const userChecks = checks.filter(check => check.owner === 'user' && check.status === 'pending')
    if ((task.plan_state === 'checking' || task.plan_state === 'done') && actions.setCheck) for (const check of userChecks) tabs.push({ id: `check:${check.id}`, at: later, tone: 'green', title: check.title, body: <TabRow text={check.criteria || check.note || text('确认没问题就点通过。', 'Confirm it looks right and pass.')} actions={[{ label: text('通过', 'Pass'), primary: true, disabled: busy, onClick: () => actions.setCheck!(check.id, 'passed') }, { label: text('跳过', 'Skip'), disabled: busy, onClick: () => actions.setCheck!(check.id, 'skipped') }]} /> })
    if (needsLarkAuth(task)) tabs.push({ id: 'auth', at: later, tone: 'amber', title: text('授权飞书后继续', 'Authorize Feishu to continue'), body: <TaskAuthBridge task={task} active={active} zh={zh} resume={resumeAuth} /> })
    if (task.new_task && actions.startNewTask) tabs.push({ id: 'newtask', at: later, tone: 'neutral', title: text('建议另开任务', 'Suggested as a new task'), body: <TabRow text={task.new_task.goal} actions={[{ label: text('新建任务', 'New task'), primary: true, disabled: busy, onClick: actions.startNewTask }, ...(actions.dismissNewTask ? [{ label: text('留在本任务', 'Keep here'), disabled: busy, onClick: actions.dismissNewTask }] : [])]} /> })
  }
  tabs.sort((a, b) => a.at - b.at)
  return useComposerTabs(tabs, zh)
}

// onboarding：新任务页的首次启动引导（见 Onboarding.tsx）。card 挂在欢迎语下面；
// 没发出去的原因，和当时的去向、草稿。单独一个组件盯着草稿，打字时不用重画整个对话。
type RelayIssue = { message: string; to: string; text: string; attached: number }
function DraftErrorArea({ draftKey, issue, error, hideAction, children }: { draftKey: string; issue?: RelayIssue; error?: string; hideAction: boolean; children: React.ReactNode }) {
  const { draft } = useChatDrafts(draftKey)
  const same = issue && issue.text === draft.text.trim() && issue.attached === draft.images.length + draft.files.length + (draft.refs?.length || 0)
  return <ComposerArea error={error || (same ? issue.message : '')} hideAction={hideAction}>{children}</ComposerArea>
}

// notice 放在输入框上方；blocked 时输入框可以打草稿，发送不可用并说明原因。
// hero 是首页标题上方的品牌视觉（有就绪卡时不给，退回小标志，免得把卡片挤出屏幕）。
export type ConversationOnboarding = { hero?: React.ReactNode; card?: React.ReactNode; notice?: React.ReactNode; blocked: boolean }
export function TaskConversation({ task, active, busy, error, send, continueTask, stop, zh, runtime, runtimeControl, modelControl, workspaceControl, permissionControl, connectorControl, contextControl, actions = {}, queued, openAutomation, openTask, team, inbox, topics, focusTopic, onboarding }: { onboarding?: ConversationOnboarding; inbox: InboxController; topics?: Topics; focusTopic?: { id: string; nonce: number }; openTask?: (id: string) => void; team?: ConversationTeam; panelOpen?: boolean; contextControl?: React.ReactNode;  runtime?: string; openAutomation?: (id: string) => void; actions?: ConversationActions; queued?: QueuedMessage[]; continueTask?: (target: string, message: string, notice?: string) => Promise<boolean>; workspaceControl?: React.ReactNode; permissionControl?: React.ReactNode; connectorControl?: React.ReactNode; modelControl?: React.ReactNode; runtimeControl?: React.ReactNode; task?: Task; active: boolean; busy: boolean; error: string; send: (text: string, images: ChatImage[], files: ChatFile[], refs?: MessageRefs) => Promise<{ ok: boolean; restoreDraft?: boolean }>; stop: () => void; zh: boolean }) {
  void runtime
  const messages = useRef<HTMLDivElement>(null), stick = useRef(true), lastTop = useRef(0)
  // 跟不跟到底部看用户往哪边滚：只要往上滚了就停（哪怕只翻了一点，不然离底部不远时新内容一来又被拉回最底下）；
  // 往下滚回底部附近才重新跟。内容变短被浏览器顶回底部不算往上翻。
  function followScroll(el: HTMLDivElement) {
    const gap = el.scrollHeight - el.scrollTop - el.clientHeight, top = el.scrollTop
    if (gap <= 2) stick.current = true
    else if (top < lastTop.current - 1) stick.current = false
    else if (top > lastTop.current && gap < 120) stick.current = true
    lastTop.current = top
  }
  useEffect(() => { if (stick.current && messages.current) messages.current.scrollTop = messages.current.scrollHeight }, [task])
  // 运行中流式文字在两次轮询之间逐字长出来，内容变化时也跟到底部；用户往上翻过就不再跟。
  // 空闲时不跟，展开历史过程不会把点开的那一行顶走。
  useEffect(() => {
    const list = messages.current
    if (!list || !active) return
    let frame = 0
    const observer = new MutationObserver(() => {
      if (!stick.current || frame) return
      frame = requestAnimationFrame(() => { frame = 0; if (stick.current) list.scrollTop = list.scrollHeight })
    })
    observer.observe(list, { childList: true, subtree: true, characterData: true })
    return () => { observer.disconnect(); cancelAnimationFrame(frame) }
  }, [!!task, active])
  const rows = taskTranscript(task?.events || [], task?.status, task?.updated_at)
  const chat = task?.mode === 'chat' && !!task?.group_id
  const hideProcess = chat
  const liveActivity = Array.isArray(rows.at(-1)) && !hideProcess
  const lastStart = task?.events.reduce((last, event, index) => event.kind === 'started' ? index : last, -1) ?? -1
  const permissionEvents = task?.events.slice(lastStart + 1) || []
  // 这一轮是用户在哪个话题里说的话触发的：群主“在处理”那一行就显示在那个话题下，而不是对话底部。
  const topicBusy = active && chat && task && lastStart >= 0 ? (() => { const trigger = task.events.slice(0, lastStart).reverse().find(event => event.kind === 'user'); return trigger?.origin?.kind === 'topic' ? trigger.origin.topic || trigger.origin.id : undefined })() : undefined
  // 安全检查暂时不可用的拦截是临时故障，Agent 当场就能重试或换办法，不当成拒绝在对话里列出。
  const denials = permissionEvents.filter(event => event.progress?.Kind === 'denied' && !event.progress.DiagnosticHint?.startsWith('classifier_unavailable'))
  const permissionBlocked = !active && (task?.status === 'failed' || task?.status === 'blocked') && denials.length > 0
  const resumeAuth = async (custom?: string, notice?: string) => { const message = custom || (zh ? '授权已完成，请继续推进任务。' : 'Authorization is complete. Continue the task.'); if (continueTask && task) await continueTask(task.id, message, notice || (zh ? '授权已完成，任务继续' : 'Authorized; the task continues')); else await send(message, [], []) }
  // 群聊里输入框的去向：验收“有问题”、停了的“回复任务”、打 @ 选的任务或成员。话直接送进那个任务，不经群聊的群主。
  const [target, setTarget] = useState<Target>(), [relayIssue, setRelayIssue] = useState<RelayIssue>()
  const relay: RelayAnswer | undefined = task && (chat || team?.relayChat) ? (taskId, text) => taskAPI.relay(team?.relayChat || task.id, taskId, text, zh ? 'zh-CN' : 'en') : undefined
  // 群任务页主体是分配图；点负责人卡片切到这件任务自己的对话，顶上有回分配图的入口。
  const [chatView, setChatView] = useState(false)
  useEffect(() => setChatView(false), [task?.id])
  const boardView = !!(task && team?.board && (chat || !chatView))
  useEffect(() => { setTarget(undefined); setRelayIssue(undefined); setSide(undefined) }, [task?.id])
  const { strip, panel } = useTaskTabs({ task, active, busy, zh, actions, resumeAuth, inbox, topics, chat, openTask, reply: setTarget, relay })
  // 点任务卡在右侧滑出这个话题的完整对话（侧方卡片），同一时间只开一个；再点一次、点 ✕ 或按 Esc 收回。
  // 跳到某个话题（左栏、任务板、通知、@你 清单）就打开它的侧方卡片、滚到它的卡片并闪一下，用户自己翻过就不再跟到底部。
  const [side, setSide] = useState<string>(), [focus, setFocus] = useState<{ id: string; nonce: number }>()
  // 打开一个话题就算看过了它的“做好了”@你（用户 11-21：交付完要 @ 用户；看过即清，不要按钮）。
  const seeTopic = (id: string) => { for (const reply of topics?.byId.get(id)?.pending || []) if (reply.kind === 'done' && reply.item) inbox.markSeen(reply.item) }
  const toggleTopic = (id: string) => { if (side !== id) seeTopic(id); setSide(value => value === id ? undefined : id) }
  const sideTopic = chat && side && !team?.board ? topics?.byId.get(side) : undefined
  useEffect(() => { if (focusTopic) setFocus(focusTopic) }, [focusTopic?.nonce, focusTopic?.id]) // eslint-disable-line react-hooks/exhaustive-deps
  const focused = !!(focus && topics?.byId.has(focus.id))
  useEffect(() => {
    if (!focus || !focused || !messages.current) return
    seeTopic(focus.id)
    setSide(focus.id)
    const node = messages.current.querySelector<HTMLElement>(`[data-topic="${CSS.escape(focus.id)}"]`)
    if (!node) return
    stick.current = false
    node.scrollIntoView({ block: 'start', behavior: 'smooth' })
    node.classList.add('is-flash')
    const timer = setTimeout(() => node.classList.remove('is-flash'), 1800)
    return () => clearTimeout(timer)
  }, [focus?.nonce, focus?.id, focused]) // eslint-disable-line react-hooks/exhaustive-deps
  // 有人在等你回答（提问卡、群主停在要你定的一项）：输入框发出的就是回答。
  const answers = useAnswerSlots(), answering = task ? answers.current : undefined
  // 没发出去的原因只对当时那份草稿、那个去向有效：问题答完或关掉、去掉图片、改了字、发出去了，提示就不再挂着。
  const replyTo = answering ? `answer:${answering.id}` : target ? `${target.kind}:${target.id}` : ''
  async function submit(text: string, images: ChatImage[], files: ChatFile[], refs?: MessageRefs) {
    const setRelayError = (message: string) => setRelayIssue(message ? { message, to: replyTo, text: text.trim(), attached: images.length + files.length + (refs?.skills.length || 0) } : undefined)
    if (refs && (answering || (target && task))) { setRelayError(zh ? '回答和回复只能是文字；引用技能请直接发给任务。' : 'Answers and replies are text only; reference skills in a normal message.'); return { ok: false, restoreDraft: true } }
    if (answering) {
      if (images.length || files.length) { setRelayError(zh ? '回答只能是文字；图片和附件请回答后再发。' : 'Answers are text only; send images and files afterwards.'); return { ok: false, restoreDraft: true } }
      setRelayError('')
      try { const ok = await answering.answer(text); return ok === false ? { ok: false, restoreDraft: true } : { ok: true } }
      catch (e) { setRelayError((e as Error).message); return { ok: false, restoreDraft: true } }
    }
    // 群页里直接说一句话：开出一件任务，由它的负责人接手（不经过群聊里的群主）。
    if (!target && task && chat && team?.openTask) {
      setRelayError('')
      try { await team.openTask(text, images, files); return { ok: true } }
      catch (e) { setRelayError((e as Error).message); return { ok: false, restoreDraft: true } }
    }
    if (!target || !task) return send(text, images, files, refs)
    if (images.length || files.length) { setRelayError(zh ? '回复任务或成员时只能发文字；图片和附件请去那个任务里发。' : 'Replies to a task or member are text only; send images and files inside that task.'); return { ok: false, restoreDraft: true } }
    setRelayError('')
    try { await taskAPI.relay(team?.relayChat || task.id, target.id, text, zh ? 'zh-CN' : 'en'); team?.noted?.(target.id, text); setTarget(undefined); return { ok: true } }
    catch (e) { setRelayError((e as Error).message); return { ok: false, restoreDraft: true } }
  }
  // 打 / 引用本机装的技能。
  const references = useMemo<ComposerReferences>(() => ({
    load: async () => (await listSkills()).skills.map(skill => ({ kind: 'skill' as const, id: skill.id, name: skill.name || skill.id, detail: skill.description })),
  }), [])
  const mentions = team?.mentions?.length && (chat || team.board) ? { items: team.mentions, choose: (item: MentionItem) => setTarget({ id: item.id, kind: item.kind, name: item.name }) } : undefined
  const targetLabel = target && (target.kind === 'member'
    ? <><RoleAvatar glyph={team?.roles.find(role => role.id === target.id)?.avatar.glyph || [...target.name][0] || '?'} color={team?.roles.find(role => role.id === target.id)?.avatar.color} size="xs" />@{target.name}</>
    : <>{zh ? '接着聊' : 'Reply in'}「{target.name}」</>)
  const answerLabel = answering && <>{zh ? '回答' : 'Answer'}「{shorten(answering.label, 24)}」</>
  const placeholder = answering ? (zh ? '写你的回答，发送即提交…' : 'Type your answer and send…')
    : !team || !task ? undefined
    : target ? (target.kind === 'member' ? (zh ? `对 ${target.name} 说…` : `Message ${target.name}…`) : (zh ? `接着聊「${target.name}」…` : `Keep talking about “${target.name}”…`))
    : team.placeholder && (chat || boardView) ? team.placeholder
    : chat ? (zh ? `有什么想做的，跟 ${team.owner.name} 说…` : `Tell ${team.owner.name} what you need…`) : (zh ? `发给${team.owner.name}…` : `Message ${team.owner.name}…`)
  // 正文里指向本地文件的链接点了在本机用默认应用打开（对话、过程区、验收面板共用）。
  const openLocal = task ? (path: string) => taskAPI.openPath(task.id, path, zh ? 'zh-CN' : 'en') : null
  // 已登记的产出只在成果区给入口，对话正文里指向它的链接显示成文字。
  const registered = task ? registeredOutputMatcher(task.outputs, task.workspace?.path) : null
  return <MarkdownLinkContext.Provider value={openLocal}><RegisteredOutputContext.Provider value={registered}><ComposerAnswerProvider value={answers.registry}><section className={`chat task-chat${!task && !team ? ' is-home' : ''}${sideTopic ? ' has-side' : ''}`} aria-label={zh ? '任务对话' : 'Task conversation'} onKeyDown={sideTopic ? event => { if (event.key === 'Escape' && !event.defaultPrevented && !(event.target as Element).closest('.composer-wrap')) setSide(undefined) } : undefined}>
    {boardView && team?.board ? <div className="message-list team-page-scroll">{team.board({ open: toggleTopic, current: sideTopic?.id, showChat: () => setChatView(true) })}</div> : task ? <div className="message-list" ref={messages} onScroll={e => followScroll(e.currentTarget)}>
      {team?.board && !chat && <div className="dv-back"><button type="button" onClick={() => setChatView(false)}>{zh ? '回到分配图' : 'Back to the map'}</button></div>}
      {rows.map((event, index) => {
        if (!Array.isArray(event) && event.kind === 'failed' && permissionBlocked && permissionEvents.some(item => item.seq === event.seq) && /^(工具授权被运行时拒绝|这一步未获运行时许可)/.test(event.text || '')) return null
        if (Array.isArray(event)) {
          // 群聊只放对话：群主的执行过程不展示，正在做时只有一行“在处理”。
          if (hideProcess) return null
          const next = rows[index + 1]
          return <TaskActivity key={event[0].seq} events={event} taskID={task.id} cwd={task.workspace?.path} who={team ? <span className="activity-who"><RoleAvatar glyph={team.owner.glyph} color={team.owner.color} image={team.owner.image} owner={!team.owner.color} size="xs" />{team.owner.name}</span> : undefined} finalText={next && !Array.isArray(next) && next.kind === 'proposal' ? next.text : undefined} active={active && index === rows.length - 1 && !task.events.some(item => item.seq > event[event.length - 1].seq && ['failed', 'completed', 'stopped', 'cancelled', 'paused'].includes(item.kind))} completedAt={task.events.find(item => item.seq > event[event.length - 1].seq && ['proposal', 'failed', 'completed', 'stopped', 'cancelled', 'paused', 'user', 'started'].includes(item.kind))?.time} />
        }
        if (event.kind === 'queued') return <div className="task-step-divider task-run-queued" key={event.seq} role="note"><b>{event.text}</b></div>
        // Agent 请求的定时检查已创建：点击打开那条自动化，可以查看或停用。
        if (event.kind === 'watch_created') return <div className="task-step-divider task-run-queued" key={event.seq} role="note">{event.origin?.kind === 'automation' && openAutomation ? <button type="button" className="automation-origin" onClick={() => openAutomation(event.origin!.id)}><CalendarClock size={13} aria-hidden="true" />{event.text}</button> : <b>{event.text}</b>}</div>
        if (event.kind === 'runtime_switched') return <div className="task-step-divider task-runtime-switch" key={event.seq} role="note"><b>{runtimeSwitchLabel(event, zh)}</b></div>
        if (event.kind === 'step') return <div className="task-step-divider" key={event.seq}><b>{stepLabel(task, event.node_id, zh)}</b></div>
        // 自动化发来的消息标出来源，点击回到那条自动化。
        if (event.kind === 'scheduled') return <div className="user-message is-automation" key={event.seq}><div>{event.origin?.kind === 'automation' && <button type="button" className="automation-origin" disabled={!openAutomation} onClick={() => openAutomation?.(event.origin!.id)}><CalendarClock size={13} aria-hidden="true" />{zh ? `自动化 · ${event.origin.title}` : `Automation · ${event.origin.title}`}{event.origin.trigger === 'missed' && (zh ? ' · 补跑' : ' · catch-up')}{event.origin.trigger === 'manual' && (zh ? ' · 手动运行' : ' · manual')}</button>}{answerText(event.text || '')}</div></div>
        // 群：群主开的任务是一张卡片；任务做好了、停了是一行灰字；用户对任务或成员说的话带去向；
        // 成员交代、群主交给成员的说明是 Milo 转达的事实，收成一行，可展开看原文。
        // 任务被删掉后群聊里它的那段会一起清掉；群聊当时正忙、没清成时，至少不显示点不开的卡片。
        if (event.kind === 'group_task' && event.origin && team?.gone?.(event.origin.id)) return null
        if (event.kind === 'group_task' && event.origin) {
          // 群聊里一个任务一个话题：卡片是根，下面折着回复。
          const topic = topics?.byId.get(event.origin.id)
          if (team && topic) { const open = side === topic.id; return <TopicThread key={event.seq} topic={topic} ctx={topics!.ctx} inbox={inbox} card={team.card(event.origin.id, event.origin.title, { inTopic: true, onMain: () => toggleTopic(topic.id), expanded: open })} open={open} toggle={() => toggleTopic(topic.id)} reply={() => setTarget({ id: topic.id, kind: 'task', name: topic.title })} openTask={openTask} busy={topicBusy === topic.id && team ? <ChatBusyLine task={task} owner={team.owner.name} zh={zh} /> : undefined} relay={relay} /> }
        }
        if (event.kind === 'group_task' && event.origin) return team ? <div key={event.seq}>{team.card(event.origin.id, event.origin.title)}</div> : <button type="button" className="team-task-card" key={event.seq} onClick={() => openTask?.(event.origin!.id)}><span className="team-task-card-icon" aria-hidden="true"><ListChecks size={16} /></span><span className="team-task-card-text"><b>{event.origin.title}</b><small>{zh ? '任务' : 'Task'}</small></span><span className="team-task-card-open">{zh ? '打开' : 'Open'}<ArrowRight size={14} aria-hidden="true" /></span></button>
        if (event.kind === 'owner_relay' && topics?.forwards.has(event.seq)) { const topic = topics.byId.get(topics.forwards.get(event.seq)!)!; const latest = ![...topics.forwards].some(([seq, id]) => id === topic.id && seq > event.seq); return <ForwardRow key={event.seq} topic={topic} at={event.time} latest={latest} zh={zh} open={() => setFocus({ id: topic.id, nonce: Date.now() })} /> }
        // 挂在话题下的记录由话题显示；没有话题根的（旧对话）照旧一行。
        if (topics?.claimed.has(event.seq)) return null
        // 群主写给成员的话只在入口行（上面）露面，别的情况不在主干显示。
        if (event.kind === 'owner_relay') return null
        if (event.kind === 'group_note' && event.origin) return <GroupNote key={event.seq} event={event} zh={zh} openTask={openTask} />
        if (event.kind === 'coordination' && event.origin) return <CoordinationRow key={event.seq} event={event} zh={zh} roles={team?.roles} groupOwner={team?.groupOwner} openTask={openTask} />
        if ((event.kind === 'relay' || event.kind === 'accept') && event.origin) return <RelayMessage key={event.seq} event={event} zh={zh} openTask={openTask} roles={team?.roles} />
        // 早期版本里任务做好了会唤醒群主：那条转达由任务卡显示（变成结果入口），不再重复一行。
        if (event.kind === 'user' && event.origin?.kind === 'task' && team && task.events.some(item => item.kind === 'group_task' && item.origin?.id === event.origin!.id)) return null
        if (event.kind === 'user' && event.origin && teamOrigins.includes(event.origin.kind)) return <TeamMessage key={event.seq} event={event} zh={zh} openTask={openTask} roles={team?.roles} groupOwner={team?.groupOwner} />
        if (event.kind === 'user' && event.origin?.kind === 'system') return <SystemMessage key={event.seq} title={event.origin.title} text={event.text || ''} zh={zh} />
        // 群聊的群主后来转进来的话（forward）是它写给任务里自己的转述，不是用户原话：收成一行灰字，不占一个用户气泡。
        if (event.kind === 'user' && event.origin?.kind === 'group' && task.events.find(item => item.kind === 'user')?.seq !== event.seq) return <p className="team-relay-line" key={event.seq}><span>{zh ? `群里转来` : 'From the group'}</span>{answerText(event.text || '')}</p>
        // 群聊转来的需求就是用户在群里说的话：照用户消息显示，只在气泡下标一句来自哪个群。
        if (event.kind === 'user') { const said = splitRefs(event.text || ''); return <div className="user-message" key={event.seq}><div>{answerText(event.origin?.kind === 'group' ? said.text.split('\n\n群聊里用户说的和已确认的约束：')[0] : said.text)}<MessageRefChips refs={said.refs} zh={zh} /><div className="chat-images">{event.images?.map((image, imageIndex) => <ChatImagePreview key={imageIndex} image={image} label={`${zh ? '图片' : 'Image'} ${imageIndex + 1}`} />)}</div><MessageAttachments files={event.files} zh={zh} />{event.origin?.kind === 'group' && <small className="team-from-group">{openTask ? <button type="button" onClick={() => openTask(event.origin!.id)}>{zh ? `来自群「${event.origin.title}」` : `From group “${event.origin.title}”`}</button> : (zh ? `来自群「${event.origin.title}」` : `From group “${event.origin.title}”`)}</small>}</div></div> }
        if (!event.text) return null
        // Agent 的回复原样展示，不按关键词整条替换：讨论登录本身的回复也会命中关键词，替换后就和原话对不上。
        const text = event.kind === 'failed' && /tool evidence|tool_use IDs/.test(event.text) ? (zh ? '执行进度未能核验，已有产物已保留。请先检查结果，需要继续时在对话中说明。' : 'Execution progress could not be verified. Existing results were retained. Review them before continuing.') : activitySummary(event.text, false)
        return <article className="assistant-message" key={event.seq}><div className="assistant-body">{team && event.kind === 'proposal' && <Speaker glyph={team.owner.glyph} color={team.owner.color} image={team.owner.image} owner={!team.owner.color} name={team.owner.name} />}<MarkdownContent>{text}</MarkdownContent>{event.kind === 'failed' && /tool evidence|tool_use IDs/.test(event.text) && <details><summary>{zh ? '诊断详情' : 'Diagnostic details'}</summary><pre>{task.events.filter(e => e.kind === 'verification_diagnostic' && e.seq < event.seq).at(-1)?.text || event.text}</pre></details>}</div></article>
      })}
      {/* 成员需要你时以自己的身份说一句，标明在哪个任务里；回答在输入框上的标签页。 */}
      {inbox.pending.filter(item => item.kind === 'question' && item.question && item.via !== 'owner' && !(chat && topics?.byId.has(item.parent_id))).map(item => <article className="assistant-message team-member-ask" key={inbox.key(item)}><div className="assistant-body"><Speaker glyph={item.glyph || [...(item.name || '?')][0] || '?'} color={item.color} owner={!item.color} name={item.name || ''} note={chat ? (zh ? `在任务「${item.parent_name}」` : `in “${item.parent_name}”`) : undefined} tag={zh ? '等你' : 'Needs you'} /><p>{item.question!.questions[0]?.question}</p></div></article>)}
      {(queued || []).map((message, index) => message.origin?.kind === 'system' ? <SystemMessage key={`queued-${index}`} title={message.origin.title} text={message.text} zh={zh} /> : <div className="user-message task-queued-message" key={`queued-${index}`}><div>{message.text}<MessageAttachments files={message.files} zh={zh} /><small>{zh ? '这一轮结束后转达' : 'Sent when this turn ends'}</small></div></div>)}
      {permissionBlocked && <article className="assistant-message"><div className="assistant-body">{denials.map(event => <p key={event.seq}>{permissionConversation(event, permissionEvents, zh)}</p>)}</div></article>}
      {active && !liveActivity && !topicBusy && <div className="thinking" role="status"><span>{hideProcess && team ? <ChatBusyLine task={task} owner={team.owner.name} zh={zh} /> : (zh ? '正在开始' : 'Starting')}</span><i /><i /><i /></div>}
    </div> : <div className={`welcome-stage${task ? '' : ' is-home'}${onboarding?.card ? ' has-card' : ''}`}><div className="welcome">{!task && (onboarding?.hero ?? <div className="welcome-mark"><MiloMark size={56} /></div>)}{!task && <span className="welcome-hello">{greeting(zh)}</span>}<h1>{zh ? '你想完成什么？' : 'What would you like to accomplish?'}</h1><p>{!task ? (zh ? '你的 Agent 工作台：交代一个目标，拿回一项项能验收的成果。' : 'Your Agent workbench: hand over a goal, get back deliverables you can check.') : zh ? '说出你要的结果，Milo 会拆成一项项能看、能试的交付。' : 'Describe the result you want; Milo breaks it into deliverables you can see and try.'}</p></div>{onboarding?.card}</div>}
    {sideTopic && team && task && <TopicSide key={sideTopic.id} topic={sideTopic} ctx={topics!.ctx} inbox={inbox} close={() => setSide(undefined)} openTask={openTask} busy={topicBusy === sideTopic.id ? <ChatBusyLine task={task} owner={team.owner.name} zh={zh} /> : undefined} relay={relay} />}
    {chat && topics && !team?.board && <MentionJump topics={[...topics.byId.values()]} zh={zh} go={id => setFocus({ id, nonce: Date.now() })} />}
    <DraftErrorArea draftKey={`task:${task?.id || 'new'}`} issue={relayIssue?.to === replyTo ? relayIssue : undefined} error={error} hideAction={active || busy}>{!task && onboarding?.notice}<ChatComposer allowEmpty={!!answering?.ready} conversationId={`task:${task?.id || 'new'}`} runtimeControl={runtimeControl} modelControl={modelControl} workspaceControl={workspaceControl} permissionControl={permissionControl} connectorControl={connectorControl} contextControl={contextControl} tabs={strip} tabPanel={panel} placeholder={!task && onboarding?.blocked ? (zh ? '接上运行时后就能发消息' : 'Connect a runtime to start messaging') : placeholder} target={answering ? { id: `answer:${answering.id}`, label: answerLabel, clear: () => { answers.dismiss(answering.id) } } : target ? { id: `${target.kind}:${target.id}`, label: targetLabel, clear: () => { setTarget(undefined) } } : undefined} mentions={mentions} references={references} send={submit} streaming={(active || busy) && !target && !answering} queueWhileStreaming={active && !!task} blocked={!task && !!onboarding?.blocked} stop={stop} /></DraftErrorArea>
  </section></ComposerAnswerProvider></RegisteredOutputContext.Provider></MarkdownLinkContext.Provider>
}

// 群聊里群主正在做时的那一行：过程不展示，但要让人知道它在干什么、到第几步、多久了（用户 11-20 夜：“G在处理”卡太久体验差）。
function ChatBusyLine({ task, owner, zh }: { task: Task; owner: string; zh: boolean }) {
  const [, tick] = useState(0)
  useEffect(() => { const timer = setInterval(() => tick(value => value + 1), 1000); return () => clearInterval(timer) }, [])
  const start = task.events.reduce<TaskEvent | undefined>((last, event) => event.kind === 'started' ? event : last, undefined)
  const since = start ? Math.max(0, Date.now() - Date.parse(start.time)) : 0
  const recent = start ? task.events.filter(event => event.seq > start.seq && event.kind === 'progress' && event.progress) : []
  const steps = recent.filter(event => event.progress!.Kind === 'tool_use').length
  const last = [...recent].reverse().find(event => ['tool_use', 'tool_progress', 'tool_result', 'thinking_delta', 'text_delta'].includes(event.progress!.Kind))
  const kind = last?.progress!.Kind
  const summary = (last?.progress!.Summary || '').replace(/\s+/g, ' ').trim()
  const doing = !last || kind === 'thinking_delta' ? (zh ? '在想' : 'thinking')
    : kind === 'text_delta' ? (zh ? '在写回复' : 'writing')
    : (zh ? `在用 ${last!.progress!.Tool || '工具'}` : `using ${last!.progress!.Tool || 'a tool'}`) + (kind === 'tool_progress' && summary ? ` ${summary.slice(0, 32)}${summary.length > 32 ? '…' : ''}` : '')
  const elapsed = since < 60000 ? (zh ? `${Math.max(1, Math.round(since / 1000))} 秒` : `${Math.max(1, Math.round(since / 1000))}s`) : (zh ? `${Math.round(since / 60000)} 分钟` : `${Math.round(since / 60000)} min`)
  return <>{[zh ? `${owner}在处理` : `${owner} is on it`, doing, steps ? (zh ? `第 ${steps} 步` : `step ${steps}`) : '', elapsed].filter(Boolean).join(' · ')}</>
}

// 首页标题上方的一句问候，按本机时间。

function greeting(zh: boolean) {
  const hour = new Date().getHours()
  if (zh) return hour < 5 ? '夜深了' : hour < 11 ? '早上好' : hour < 13 ? '中午好' : hour < 18 ? '下午好' : '晚上好'
  return hour < 5 ? 'Working late' : hour < 12 ? 'Good morning' : hour < 18 ? 'Good afternoon' : 'Good evening'
}
