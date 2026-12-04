import { useEffect, useRef, useState, type ReactNode } from 'react'
import { ArrowUp, ChevronRight, ChevronUp, CircleAlert, X } from 'lucide-react'
// ChevronUp 给右下角的 @你 跳转用；话题展开后没有“收起”脚注。
import type { InboxItem, ListTask, TaskArtifact, TaskEvent, TaskOutput, TopicMessage } from './model'
import type { Role } from './team'
import { QuestionCard } from './TaskQuestions'
import { useComposerAnswer } from './composerAnswer'
import { TaskOutputList } from './TaskArtifacts'
import { ageText } from './ComposerTabs'
import { RoleAvatar } from './TeamViews'
import { taskAPI, type PermissionDecision } from './api'
import { describePermission } from './permissionText'
import { answerRecordText } from '../answerPresentation'
import './topics.css'

// 群聊是话题流：一个任务一个话题，群主开任务那条消息是根、任务卡挂在根下。
// 话题是这个任务里的聊天记录，按时间排：群主说的（开工、做好了、答你的话）、你说的、成员问你和答你的。
// 结果是群主“做好了”那条消息的附件。清单各项、交付明细、工具步骤、成员接了 / 做完了都不进话题，去任务页看。
// 卡片下直接露出最近两条和 @你 没答的，带一个小输入框就地接着聊；点卡片在右侧滑出完整对话。

// ---- 收件箱：等你做的事，答案和决定直接发给那个任务，不经群主 ----

// 做过的先在本地藏起来，等快照刷新；同一件事再出现（比如重做后又做好了）时重新算。
export const inboxKey = (item: InboxItem) => `${item.kind}:${item.task_id}/${item.question?.id || item.permission?.id || ''}`
// 做好了的 @你：看过（展开那个话题）就算清掉，记在本机；第一次启用之前就做好的不算新的，免得一上来一排 @你。
const seenStore = 'milo.inbox.seen'
function loadSeen(): { baseline: string; keys: string[] } {
  try {
    const parsed = JSON.parse(localStorage.getItem(seenStore) || '')
    if (parsed && typeof parsed.baseline === 'string' && Array.isArray(parsed.keys)) return parsed
  } catch { /* 没有记录 */ }
  const fresh = { baseline: new Date().toISOString(), keys: [] as string[] }
  try { localStorage.setItem(seenStore, JSON.stringify(fresh)) } catch { /* 忽略 */ }
  return fresh
}
export function useInbox(items: InboxItem[] | undefined, zh: boolean) {
  const [done, setDone] = useState<string[]>([]), [answering, setAnswering] = useState(''), [error, setError] = useState(''), [failed, setFailed] = useState('')
  const [seen, setSeen] = useState(loadSeen)
  const locale = zh ? 'zh-CN' : 'en'
  const ids = (items || []).map(inboxKey).join('|')
  useEffect(() => { setDone(value => value.filter(id => ids.split('|').includes(id))) }, [ids])
  // 键用清单版本而不是时间：父任务再说一句话 since 就变，@你 会复活（用户 11-21）。
  const seenKey = (item: InboxItem) => `${inboxKey(item)}@${item.revision || item.since || ''}`
  const isSeen = (item: InboxItem) => item.kind === 'review' && (!item.since || item.since <= seen.baseline || seen.keys.includes(seenKey(item)))
  const pending = (items || []).filter(item => !done.includes(inboxKey(item)) && !isSeen(item))
  const markSeen = (item: InboxItem) => {
    if (item.kind !== 'review' || isSeen(item)) return
    setSeen(value => { const next = { baseline: value.baseline, keys: [...value.keys.slice(-200), seenKey(item)] }; try { localStorage.setItem(seenStore, JSON.stringify(next)) } catch { /* 忽略 */ } return next })
  }
  async function run(item: InboxItem, action: () => Promise<unknown>) {
    const key = inboxKey(item)
    setAnswering(key); setError(''); setFailed('')
    try { await action(); setDone(value => [...value, key]) }
    catch (e) { setError((e as Error).message); setFailed(key) } finally { setAnswering('') }
  }
  return {
    pending, answering, error, failed, key: inboxKey, markSeen,
    answer: (item: InboxItem, answers: Record<string, string[]>, skipped: boolean) => run(item, () => taskAPI.answerQuestion(item.task_id, item.question!.id, answers, skipped, locale)),
    decide: (item: InboxItem, decision: PermissionDecision) => run(item, () => taskAPI.answerPermission(item.task_id, item.permission!.id, decision, locale)),
  }
}
export type InboxController = ReturnType<typeof useInbox>

// ---- 话题的数据：按来源任务把群聊里的记录、任务里的消息和收件箱归组 ----

export type Who = { name: string; glyph: string; color?: string; image?: string; owner?: boolean; you?: boolean }
// kind：you 你说的、owner 群主说的、member 成员答你的（这三种是消息），ask / permission / stopped 是 @你 等你做的。
export type TopicReply = { key: string; at: number; since?: string; who: Who; kind: 'you' | 'owner' | 'member' | 'ask' | 'permission' | 'stopped' | 'done'; text?: string; to?: string; item?: InboxItem; event?: TaskEvent; taskId?: string; results?: TaskOutput[]; artifacts?: TaskArtifact[]; asker?: string }
export type Topic = { id: string; title: string; root: TaskEvent; intro?: string; replies: TopicReply[]; pending: TopicReply[] }
export type TopicContext = { zh: boolean; owner: Who; roles: Role[]; tasks: ListTask[] }
// forwards：群主把群里的话转进已有话题（owner_relay 给成员）的那几条，键是记录序号、值是话题；主干里留一行入口，结果回来时在那一行露出来。
export type Topics = { byId: Map<string, Topic>; claimed: Set<number>; forwards: Map<number, string>; ctx: TopicContext }

const at = (time?: string) => { const value = time ? Date.parse(time) : NaN; return Number.isFinite(value) ? value : 0 }

export function buildTopics(events: TaskEvent[], items: InboxItem[], messages: Record<string, TopicMessage[]> | undefined, ctx: TopicContext): Topics {
  const byId = new Map<string, Topic>(), claimed = new Set<number>(), forwards = new Map<number, string>()
  const you: Who = { name: ctx.zh ? '你' : 'You', glyph: ctx.zh ? '你' : 'Me', you: true }
  const member = (origin: { id: string; title: string }): Who => {
    const role = ctx.roles.find(item => item.id === origin.id)
    return { name: role?.name || origin.title, glyph: role?.avatar.glyph || [...origin.title][0] || '?', color: role?.avatar.color, image: role?.avatar.image }
  }
  let intro = ''
  for (const event of events) {
    if (event.kind === 'proposal' && event.text?.trim()) intro = event.text.trim()
    if (event.kind === 'group_task' && event.origin && !byId.has(event.origin.id)) { byId.set(event.origin.id, { id: event.origin.id, title: event.origin.title, root: event, intro: intro.length > 240 ? `${intro.slice(0, 239)}…` : intro, replies: [], pending: [] }); intro = '' }
  }
  // 群聊里记的：你对任务或成员说的话、你的回答和授权（relay）、群主对成员说的（owner_relay）。灰字（group_note）是过程，只在任务页。
  // 你在话题里对任务说的话先到群聊的群主（用户消息带 origin topic），它的回复由 Milo 镜像成 owner_relay 进话题：主干里这两条都不再显示。
  let topicTurn = false
  for (const event of events) {
    if (event.kind === 'user') topicTurn = event.origin?.kind === 'topic'
    if (topicTurn && event.kind === 'proposal') { claimed.add(event.seq); topicTurn = false; continue }
    const origin = event.origin
    if (!origin) continue
    if (event.kind === 'user' && origin.kind === 'topic') { claimed.add(event.seq); continue }
    const topic = byId.get(origin.topic || (origin.kind === 'task' ? origin.id : ''))
    if (!topic) continue
    const base = { key: `e${event.seq}`, at: at(event.time), since: event.time, event }
    if (event.kind === 'group_note') claimed.add(event.seq)
    else if (event.kind === 'relay') { claimed.add(event.seq); topic.replies.push({ ...base, who: you, kind: 'you', text: event.text || '', to: origin.kind === 'member' ? member(origin).name : undefined }) }
    else if (event.kind === 'accept') { claimed.add(event.seq); topic.replies.push({ ...base, who: you, kind: 'you', text: ctx.zh ? '通过' : 'Approved' }) }
    // 群主对成员说的（origin member）不进话题：那是群主和成员之间的对话，在成员的任务页里看（用户 11-21：G 与 C 的对话出现在用户界面不合理）；
    // 群主对用户那句回复的镜像（origin task）才是话题里的一条。
    // 转给成员的那句不进话题；但群里说的话被转进了旧话题时，主干要有入口，不然结果回到上面的话题里用户看不到（用户 11-30）。
    else if (event.kind === 'owner_relay') { if (origin.kind === 'member') forwards.set(event.seq, topic.id); else { claimed.add(event.seq); topic.replies.push({ ...base, who: ctx.owner, kind: 'owner', text: event.text || '' }) } }
    // 早期版本任务做好了会唤醒群主：那条转达由卡片表示。
    else if (event.kind === 'user' && origin.kind === 'task') claimed.add(event.seq)
  }
  // 任务里的：群主每一轮的回复（做好了那条带附件）、你在任务页说的、成员答你的。
  for (const [taskId, list] of Object.entries(messages || {})) {
    const topic = byId.get(taskId)
    if (!topic) continue
    for (const message of list) {
      const who: Who = message.who === 'you' ? you : message.who === 'owner' ? ctx.owner : { name: message.name || '?', glyph: message.glyph || [...(message.name || '?')][0] || '?', color: message.color }
      topic.replies.push({ key: message.key, at: at(message.at), since: message.at, who, kind: message.who, text: message.text, taskId: message.task_id, results: message.results, artifacts: message.artifacts })
    }
  }
  // 等你做的：成员问你、授权、停了。做好了（review）也 @你 一下让你知道有东西可拿（用户 11-21：交付完要 @ 用户），
  // 不带按钮，展开那个话题看过就清掉；成员的问题在群主手上时不找你。
  for (const item of items) {
    const topic = byId.get(item.parent_id)
    if (!topic) continue
    if (item.kind === 'question' && item.via === 'owner') continue
    // 成员的提问由群主出面 @你（成员是子任务：task_id 不是话题的任务）。
    const relayed = item.kind === 'question' && item.task_id !== item.parent_id && !!item.name
    const who: Who = !item.name || relayed ? ctx.owner : { name: item.name, glyph: item.glyph || [...item.name][0] || '?', color: item.color, owner: !item.color }
    topic.pending.push({ key: `in:${inboxKey(item)}`, at: at(item.since), since: item.since, who, kind: item.kind === 'question' ? 'ask' : item.kind === 'review' ? 'done' : item.kind, item, asker: relayed ? item.name : undefined })
  }
  for (const topic of byId.values()) {
    topic.replies.sort((a, b) => a.at - b.at)
    topic.pending.sort((a, b) => a.at - b.at)
  }
  // 主干里只给紧跟在你在群里说话之后的转发留入口；话题里的回复触发的转发本来就在话题里。
  // 这一轮新开的任务自己就有卡片，群主派给成员的那句不算转进旧话题。
  let fromMain = false, userSeq = 0
  for (const event of events) {
    if (event.kind === 'user') { fromMain = !event.origin; userSeq = event.seq }
    const topicId = forwards.get(event.seq)
    if (topicId && (!fromMain || byId.get(topicId)!.root.seq > userSeq)) { forwards.delete(event.seq); claimed.add(event.seq) }
  }
  return { byId, claimed, forwards, ctx }
}

const clock = (time?: string) => { const value = time ? new Date(time) : undefined; return value && Number.isFinite(value.getTime()) ? value.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '' }

// 一条等你的回复，一句话（跳转清单用）。
export function pendingText(reply: TopicReply, zh: boolean) {
  const item = reply.item
  if (!item) return reply.text || ''
  switch (item.kind) {
    case 'question': return item.question?.questions[0]?.question || (zh ? '问你' : 'asks you')
    case 'permission': return describePermission(item.permission?.tool || '', item.permission?.summary || '', zh).headline
    case 'stopped': return item.node ? (zh ? `停在「${item.node}」${item.reason ? `：${item.reason}` : ''}` : `Stuck at “${item.node}”${item.reason ? `: ${item.reason}` : ''}`) : (zh ? `停了${item.reason ? `：${item.reason}` : ''}` : `Stopped${item.reason ? `: ${item.reason}` : ''}`)
    default: return [zh ? '做好了' : 'Done', item.summary].filter(Boolean).join(' · ')
  }
}

// 长消息折三行，点“展开全文”再看；超不超过三行由浏览器量（内容高度 > 可见高度）。
export function MessageText({ text, zh, you }: { text: string; zh: boolean; you?: boolean }) {
  const [open, setOpen] = useState(false), [long, setLong] = useState(false)
  const body = useRef<HTMLSpanElement>(null)
  useEffect(() => { const node = body.current; if (node && !open) setLong(node.scrollHeight > node.clientHeight + 2) }, [text, open])
  return <>
    <span ref={body} className={`team-reply-text${open ? '' : ' is-clamped'}`}>{you ? answerRecordText(text) : text}</span>
    {(long || open) && <button type="button" className="team-reply-more" onClick={() => setOpen(!open)}>{open ? (zh ? '收起全文' : 'Show less') : (zh ? '展开全文' : 'Show more')}</button>}
  </>
}

// 群主停在要你定的一项（或任务停了）：不用跳去任务页，下面的输入框直接回复那个任务的群主（用户 11-30）。
export type RelayAnswer = (taskId: string, text: string) => Promise<unknown>
export function GateAnswer({ item, relay, children }: { item: InboxItem; relay?: RelayAnswer; children: ReactNode }) {
  const composer = useComposerAnswer(relay ? `gate:${item.task_id}` : undefined, item.reason || item.node || item.parent_name, async (text: string) => { await relay!(item.parent_id, text); return true })
  return <div onPointerDown={composer.activate}>{children}</div>
}

// 话题里的一条：消息（你的话带去向、群主的话、成员答你的，附件直接可打开），或 @你 的那条（提问、授权、停了，按钮长在上面）。
function ReplyRow({ reply, zh, inbox, replyInTopic, openTask, full, expand, relay }: { reply: TopicReply; zh: boolean; inbox: InboxController; replyInTopic: () => void; openTask?: (id: string) => void; full?: boolean; expand?: () => void; relay?: RelayAnswer }) {
  const { who, item } = reply
  // “做好了”的 @你：不靠停留时间自动清（用户 11-21：还没看就被确认了），点这一行展开话题、或打开任务、或从 @你 清单跳过去才算看过。
  const waiting = item ? inbox.answering === inboxKey(item) : false
  const error = item && inbox.failed === inboxKey(item) ? inbox.error : ''
  const you = <span className="team-mention is-you">@{zh ? '你' : 'you'}</span>
  let body: ReactNode = null, extra: ReactNode = null
  switch (reply.kind) {
    case 'you': case 'owner': case 'member':
      body = <>{reply.to && <span className="team-mention">@{reply.to}</span>}<MessageText text={reply.text || ''} zh={zh} you={reply.kind === 'you'} /></>
      extra = reply.results?.length && reply.taskId ? <div className="team-reply-att"><TaskOutputList task={{ id: reply.taskId, artifacts: reply.artifacts }} outputs={reply.results} zh={zh} /></div> : null
      break
    case 'ask':
      // 成员的问题由群主 @你 转问：话题里说话的是群主，写明替谁问（用户 11-30：提问要由群主 @ 用户，在群聊里答）。
      body = <>{you}{reply.asker && <span className="team-reply-text">{zh ? `${reply.asker} 问：` : `${reply.asker} asks:`}</span>}</>
      extra = <div className="team-reply-form"><QuestionCard embedded question={{ ...item!.question!, offline: false }} zh={zh} leaving={false} busy={waiting} disabled={!!inbox.answering} submit={(answers, skipped) => void inbox.answer(item!, answers, skipped)} /></div>
      break
    case 'permission': {
      // 一句人话说清要做什么，命令原文折着（用户 11-21：D 要求授权时不友好）。
      const text = describePermission(item!.permission!.tool || '', item!.permission!.summary || '', zh)
      body = <>{you}<span className="team-reply-text">{text.headline}{item!.permission!.reason && <small>{item!.permission!.reason}</small>}{text.detail && <details className="team-reply-raw"><summary>{zh ? '看完整命令' : 'Show the command'}</summary><pre>{text.detail}</pre></details>}</span></>
      extra = <div className="team-reply-acts"><button type="button" className="primary" disabled={waiting} onClick={() => void inbox.decide(item!, 'allow_once')}>{zh ? '允许这次' : 'Allow once'}</button><button type="button" disabled={waiting} onClick={() => void inbox.decide(item!, 'deny')}>{zh ? '拒绝' : 'Deny'}</button></div>
      break
    }
    case 'done':
      body = <>{you}<span className="team-reply-text"><b>{zh ? '做好了' : 'Done'}</b>{item!.summary ? ` ${item!.summary}` : ''}{expand && <small>{zh ? '点开看结果和记录' : 'Open to see the results'}</small>}</span></>
      break
    case 'stopped':
      body = <>{you}<span className="team-reply-text"><b>{item!.node ? (zh ? `停在「${item!.node}」` : `Stuck at “${item!.node}”`) : (zh ? '停了' : 'Stopped')}</b>{item!.reason || (item!.node ? (zh ? `${item!.name || '群主'}在等你定。` : 'The owner needs your decision.') : (zh ? '没有留下原因。' : 'No reason was recorded.'))}</span></>
      extra = item!.node && relay
        ? <GateAnswer item={item!} relay={relay}><p className="team-reply-hint">{zh ? '直接在下面的输入框回复，发送即交给群主接着做' : 'Reply in the box below; the owner continues with your answer'}</p></GateAnswer>
        : <div className="team-reply-acts">{openTask && <button type="button" className="primary" onClick={() => openTask(item!.parent_id)}>{zh ? '打开任务' : 'Open task'}</button>}<button type="button" onClick={replyInTopic}>{zh ? '回复话题' : 'Reply in topic'}</button></div>
      break
  }
  const clickable = reply.kind === 'done' && !!expand
  return <div className={`team-reply is-${reply.kind}${item ? ' is-pending' : ''}${clickable ? ' is-clickable' : ''}`} data-reply={reply.key} role={clickable ? 'button' : undefined} tabIndex={clickable ? 0 : undefined} onClick={clickable ? expand : undefined} onKeyDown={clickable ? event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); expand!() } } : undefined}>
    <RoleAvatar glyph={who.glyph} color={who.color} image={who.image} owner={who.owner} size="xs" />
    <div className="team-reply-body"><b className="team-reply-who">{who.name}</b>{body}{extra}{error && <p className="composer-tab-error" role="alert">{error}</p>}</div>
    <time className="team-reply-age" dateTime={reply.since}>{full ? clock(reply.since) : ageText(reply.since, zh)}</time>
  </div>
}

// 话题里的小输入框：卡片下和侧方卡片各一个，发出去的话都进这个话题（和下面大输入框回复话题走同一条路）。
export function TopicReplyBox({ topic, zh, relay, placeholder }: { topic: Topic; zh: boolean; relay: RelayAnswer; placeholder: string }) {
  const [text, setText] = useState(''), [sending, setSending] = useState(false), [error, setError] = useState('')
  async function submit() {
    const value = text.trim()
    if (!value || sending) return
    setSending(true); setError('')
    try { await relay(topic.id, value); setText('') }
    catch (e) { setError((e as Error).message) } finally { setSending(false) }
  }
  return <form className="team-reply-box" onSubmit={event => { event.preventDefault(); void submit() }}>
    <div className={`team-reply-box-field${error ? ' has-error' : ''}`}>
      <input type="text" value={text} onChange={event => setText(event.target.value)} placeholder={placeholder} aria-label={zh ? `接着聊「${topic.title}」` : `Reply in “${topic.title}”`} aria-invalid={error ? true : undefined} enterKeyHint="send" />
      <button type="submit" disabled={!text.trim() || sending} aria-busy={sending || undefined} aria-label={zh ? '发送' : 'Send'}>{sending ? <i className="team-reply-box-spin" aria-hidden="true" /> : <ArrowUp size={14} aria-hidden="true" />}</button>
    </div>
    {error && <p className="composer-tab-error" role="alert"><CircleAlert size={13} aria-hidden="true" />{error}</p>}
  </form>
}

// 群聊里的话题：任务卡是根。卡下直接露出最近两条对话和 @你 没答的那几条，再跟一个小输入框，就地接着聊；
// 点卡片在右侧滑出这个话题的完整对话（TopicSide），只有“打开任务 ›”才进任务页（用户 12-03：少用按钮，点卡片开侧方卡片）。
export function TopicThread({ topic, ctx, inbox, card, open, toggle, reply, openTask, busy, relay }: { topic: Topic; ctx: TopicContext; inbox: InboxController; card: ReactNode; open: boolean; toggle: () => void; reply: () => void; openTask?: (id: string) => void; busy?: ReactNode; relay?: RelayAnswer }) {
  const zh = ctx.zh
  // 等你的那几条是此刻还开着的事，排在已记录的消息后面。
  const shown = [...topic.replies.slice(-2), ...topic.pending]
  return <section className={`team-topic${open ? ' is-open' : ''}`} data-topic={topic.id} aria-label={zh ? `话题「${topic.title}」` : `Topic “${topic.title}”`}>
    {card}
    {(shown.length > 0 || busy || relay) && <div className="team-thread">
      {shown.map(row => <ReplyRow key={row.key} reply={row} zh={zh} inbox={inbox} replyInTopic={reply} openTask={openTask} expand={!open ? toggle : undefined} relay={relay} />)}
      {/* 你在这个话题里说了话、群主正在答：在这里显示它在干什么、多久了，不让人以为没人理。 */}
      {busy && <div className="thinking team-thread-busy" role="status"><span>{busy}</span><i /><i /><i /></div>}
      {relay && <TopicReplyBox topic={topic} zh={zh} relay={relay} placeholder={zh ? '接着聊这件事…' : 'Keep talking about this…'} />}
    </div>}
  </section>
}

// 侧方卡片：一个话题的完整对话，按时间排，底下一个输入框。等你答的那几条留在群聊里卡片下面，不在这里重复。
export function TopicSide({ topic, ctx, inbox, close, openTask, busy, relay }: { topic: Topic; ctx: TopicContext; inbox: InboxController; close: () => void; openTask?: (id: string) => void; busy?: ReactNode; relay?: RelayAnswer }) {
  const zh = ctx.zh
  const root = useRef<HTMLElement>(null), body = useRef<HTMLDivElement>(null)
  const count = topic.replies.length
  useEffect(() => { root.current?.focus({ preventScroll: true }) }, [topic.id])
  useEffect(() => { const node = body.current; if (node) node.scrollTop = node.scrollHeight }, [topic.id, count, !!busy])
  return <aside ref={root} className="team-side" tabIndex={-1} aria-label={zh ? `「${topic.title}」的对话` : `Conversation in “${topic.title}”`}>
    <header className="team-side-head">
      <div><b>{topic.title}</b><small>{count ? (zh ? `${count} 条对话` : `${count} messages`) : (zh ? '还没有对话' : 'No messages yet')}</small></div>
      <button type="button" className="team-side-close" aria-label={zh ? '关闭' : 'Close'} onClick={close}><X size={16} aria-hidden="true" /></button>
    </header>
    <div className="team-side-body" ref={body}>
      {!count && !busy && <p className="team-thread-none">{zh ? '在下面说第一句' : 'Say the first word below'}</p>}
      {topic.replies.map(row => <ReplyRow key={row.key} reply={row} zh={zh} inbox={inbox} replyInTopic={() => undefined} openTask={openTask} full relay={relay} />)}
      {busy && <div className="thinking team-thread-busy" role="status"><span>{busy}</span><i /><i /><i /></div>}
    </div>
    {relay && <TopicReplyBox topic={topic} zh={zh} relay={relay} placeholder={zh ? '接着聊…' : 'Keep talking…'} />}
  </aside>
}

// 群里的话被转进已有话题：主干里一行入口；结果回到话题后，最新一条转发的那一行直接露出结论，点了跳到话题。
export function ForwardRow({ topic, at: since, latest, zh, open }: { topic: Topic; at?: string; latest: boolean; zh: boolean; open: () => void }) {
  const after = at(since)
  const news = latest ? [...topic.replies.filter(reply => reply.kind === 'owner' || reply.kind === 'member'), ...topic.pending.filter(reply => reply.kind === 'done' || reply.kind === 'ask' || reply.kind === 'stopped')].filter(reply => reply.at > after).sort((a, b) => a.at - b.at).at(-1) : undefined
  const text = news ? (news.kind === 'owner' || news.kind === 'member' ? news.text || '' : pendingText(news, zh)) : ''
  return <div className={`team-forward${news ? ' has-news' : ''}`}>
    <button type="button" className="team-forward-link" onClick={open}><i aria-hidden="true" />{news ? (zh ? `话题「${topic.title}」有新回复` : `New reply in “${topic.title}”`) : (zh ? `已转进话题「${topic.title}」，结果会回到那里` : `Moved into “${topic.title}”; the result lands there`)}<ChevronRight size={13} aria-hidden="true" /></button>
    {news && <button type="button" className="team-forward-news" onClick={open}><RoleAvatar glyph={news.who.glyph} color={news.who.color} image={news.who.image} owner={news.who.owner} size="xs" /><span>{text}</span></button>}
  </div>
}

// 右下角的跳转：@你 的清单，从旧到新；点一条滚到那个话题并展开它。
export function MentionJump({ topics, zh, go }: { topics: Topic[]; zh: boolean; go: (topicId: string) => void }) {
  const items = topics.flatMap(topic => topic.pending.map(reply => ({ topic, reply }))).sort((a, b) => a.reply.at - b.reply.at)
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) return
    const onDown = (event: MouseEvent) => { if (!root.current?.contains(event.target as Node)) setOpen(false) }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') setOpen(false) }
    window.addEventListener('mousedown', onDown); window.addEventListener('keydown', onKey)
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey) }
  }, [open])
  if (!items.length) return null
  return <div className="team-jump" ref={root}>
    <button type="button" className="team-jump-pill" aria-expanded={open} aria-haspopup="dialog" onClick={() => setOpen(!open)}><span className="team-mention is-you">@{zh ? '你' : 'you'}</span>{zh ? `${items.length} 条` : `${items.length}`}<ChevronUp size={14} aria-hidden="true" /></button>
    {open && <div className="team-jump-menu" role="dialog" aria-label={zh ? '@你 的清单' : 'Mentions'}>
      <h3>{zh ? `@你 · ${items.length} 条` : `@you · ${items.length}`}</h3>
      {items.map(({ topic, reply }) => <button type="button" key={reply.key} className="team-jump-row" onClick={() => { setOpen(false); go(topic.id) }}><RoleAvatar glyph={reply.who.glyph} color={reply.who.color} image={reply.who.image} owner={reply.who.owner} size="xs" /><span className="team-jump-text"><span>{pendingText(reply, zh)}</span><small>{zh ? `话题「${topic.title}」` : `Topic “${topic.title}”`}</small></span><small className="team-jump-age">{ageText(reply.since, zh)}</small></button>)}
      <p className="team-muted">{zh ? '答过的自动从清单里消失；按时间从旧到新。' : 'Answered items leave the list; oldest first.'}</p>
    </div>}
  </div>
}
