import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Check, ChevronRight, Info, X } from 'lucide-react'
import { ApiError } from '../api'
import { taskAPI } from './api'
import type { TaskQuestion, TaskQuestionItem, TaskSnapshot } from './model'
import { subscribeTaskStream, taskStreamConnected } from './taskStream'
import { useComposerAnswer, useHasComposerAnswer } from './composerAnswer'
import './task-questions.css'

// 一道题的作答草稿：选中的选项、是否选了「其他」以及自定义文字。
type Draft = { picked: string[]; other: boolean; text: string }
const emptyDraft: Draft = { picked: [], other: false, text: '' }

// 收起动画的时长跟随主题的 --milo-motion-exit（减少动效时接近 0）。
function leaveMS() {
  const value = getComputedStyle(document.documentElement).getPropertyValue('--milo-motion-exit').trim()
  const ms = value.endsWith('ms') ? parseFloat(value) : value.endsWith('s') ? parseFloat(value) * 1000 : 150
  return Number.isFinite(ms) ? Math.max(0, ms) + 20 : 170
}

function values(item: TaskQuestionItem, draft: Draft = emptyDraft) {
  const custom = draft.text.trim()
  const free = !item.options?.length
  return [...draft.picked, ...((free || draft.other) && custom ? [custom] : [])]
}

// Agent 运行中提出的澄清问题（Claude 原生提问、Codex 提问、Milo 的 AskUser 工具），统一成一张问题卡。
// 一次只显示一道题，全部答完后一次提交；这一轮已结束的离线提问，回答会作为新消息发出。
export function useTaskQuestions({ taskID, active, zh, onSnapshot }: { taskID: string; active: boolean; zh: boolean; onSnapshot?: (snapshot: TaskSnapshot) => void }) {
  const [pending, setPending] = useState<TaskQuestion[]>([])
  const [error, setError] = useState('')
  const [answering, setAnswering] = useState('')
  const [leaving, setLeaving] = useState<string[]>([])
  const dismissed = useRef(new Set<string>())
  const mounted = useRef(false)
  const refresh = useRef<() => void>(() => {})
  const locale = zh ? 'zh-CN' : 'en'
  useEffect(() => {
    if (!taskID) return
    mounted.current = true
    let cancelled = false
    let timer: ReturnType<typeof setTimeout> | undefined
    const abort = new AbortController()
    let inflight = false, again = false
    // 有推送时提问一变化就取；执行中没有推送时退回轮询。离线提问在任务空闲时也要取一次。
    async function poll() {
      if (inflight) { again = true; return }
      inflight = true
      if (timer) clearTimeout(timer)
      try {
        const rows = await taskAPI.questions(taskID, locale, abort.signal)
        if (!cancelled) setPending((rows || []).filter(row => !dismissed.current.has(row.id)))
      } catch { /* 取不到时保留已显示的卡片，下次再取。 */ }
      finally {
        inflight = false
        if (!cancelled) {
          if (again) { again = false; void poll() }
          else if (active) timer = setTimeout(poll, taskStreamConnected() ? 5000 : 750)
        }
      }
    }
    refresh.current = () => void poll()
    const unsubscribe = subscribeTaskStream(event => {
      if (event.kind === 'resync' || event.kind === 'questions' && event.id === taskID) void poll()
    })
    void poll()
    return () => { cancelled = true; mounted.current = false; abort.abort(); if (timer) clearTimeout(timer); unsubscribe() }
  }, [taskID, locale, active])
  async function answer(question: TaskQuestion, answers: Record<string, string[]>, skipped: boolean) {
    if (answering) return
    setAnswering(question.id); setError('')
    // 先播放收起动画再移除；动效关闭时时长约为 0，照样很快移除。
    const drop = () => {
      dismissed.current.add(question.id)
      setLeaving(current => [...current, question.id])
      setTimeout(() => { if (!mounted.current) return; setPending(current => current.filter(item => item.id !== question.id)); setLeaving(current => current.filter(id => id !== question.id)) }, leaveMS())
    }
    try {
      const result = await taskAPI.answerQuestion(taskID, question.id, skipped ? {} : answers, skipped, locale)
      if (!mounted.current) return
      drop()
      // 离线提问的回答作为新消息发出，返回最新快照，和其他任务操作一样直接采用。
      if (result && 'task' in result) onSnapshot?.(result)
      refresh.current()
    } catch (e) {
      if (!mounted.current) return
      const expired = e instanceof ApiError && [404, 409, 410].includes(e.status)
      if (expired) drop()
      setError(expired
        ? (zh ? '这个问题已经结束或已被回答。' : 'This question is no longer waiting for an answer.')
        : e instanceof ApiError && e.status === 400 ? (zh ? `回答没有被接受：${e.message}` : `Answer rejected: ${e.message}`)
        : (zh ? '回答没有送达，问题仍在等待，可以重新提交。' : 'Your answer was not delivered. The question is still waiting; submit again.'))
    } finally { if (mounted.current) setAnswering('') }
  }
  return { pending, leaving, answering, error, answer }
}

// embedded：放在输入框的标签页里时不画自己的标题行，标签页就是标题。
export function QuestionCard({ question, zh, busy, disabled, leaving, submit, embedded = false }: { question: TaskQuestion; zh: boolean; busy: boolean; disabled: boolean; leaving: boolean; submit: (answers: Record<string, string[]>, skipped: boolean) => void; embedded?: boolean }) {
  const items = question.questions || []
  const [step, setStep] = useState(0)
  // 切题方向决定内容从哪边滑入。
  const [direction, setDirection] = useState<'forward' | 'back' | 'none'>('none')
  const [drafts, setDrafts] = useState<Record<string, Draft>>({})
  const stage = useRef<HTMLDivElement>(null), inner = useRef<HTMLDivElement>(null), otherInput = useRef<HTMLInputElement>(null)
  const [height, setHeight] = useState<number>()
  // 题目区域的高度跟着内容走：切题、展开「其他」时平滑过渡，不跳动。
  useLayoutEffect(() => {
    const node = inner.current
    if (!node || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(() => setHeight(node.offsetHeight))
    observer.observe(node)
    setHeight(node.offsetHeight)
    return () => observer.disconnect()
  }, [])
  const item = items[Math.min(step, items.length - 1)]
  const go = (next: number) => { setDirection(next > step ? 'forward' : 'back'); setStep(next) }
  const draft = (item && drafts[item.id]) || emptyDraft
  useEffect(() => { if (draft.other) otherInput.current?.focus({ preventScroll: true }) }, [draft.other])
  // 卡片里不放提交、跳过按钮（用户 11-30）：右上角关闭即跳过。作答只有一种直观的方式（用户 11-30：又能选又能输入看不懂）：
  // 单选题点一项就是回答；多选题勾好后用下面输入框的发送键提交；没有选项的题在输入框写。
  // 单选题允许自填时，输入框照样能直接写，但选项本身不再有“选中待提交”的中间态。敏感输入仍在卡片里用密码框。
  const inComposer = useHasComposerAnswer() && !!item && !item.secret
  const writable = !!item && (!item.options?.length || !!item.allow_other)
  const commit = (value: string[]) => {
    if (!item || disabled || !value.length) return false
    const next = { ...drafts, [item.id]: { picked: value, other: false, text: '' } }
    setDrafts(next)
    if (step < items.length - 1) { go(step + 1); return true }
    submit(Object.fromEntries(items.map(entry => [entry.id, entry.id === item.id ? value : values(entry, next[entry.id])])), false)
    return true
  }
  const composer = useComposerAnswer(inComposer && !disabled && (writable || !!item?.multi) ? question.id : undefined, item?.question || '', (raw: string) => {
    if (!item) return false
    const text = raw.trim()
    if (text && !writable) throw new Error(zh ? '这一题只能从上面的选项里选。' : 'Pick from the options above.')
    return commit(text ? (item.multi ? [...draft.picked.filter(label => label !== text), text] : [text]) : draft.picked)
  }, !!item?.multi && draft.picked.length > 0)
  const viaComposer = inComposer
  if (!item) return null
  const ready = values(item, draft).length > 0
  const last = step >= items.length - 1
  const name = `${question.id}-${item.id}`
  const update = (next: Partial<Draft>) => setDrafts(current => ({ ...current, [item.id]: { ...draft, ...next } }))
  const toggle = (label: string) => item.multi
    ? update({ picked: draft.picked.includes(label) ? draft.picked.filter(value => value !== label) : [...draft.picked, label] })
    : update({ picked: [label], other: false })
  const advance = () => {
    if (!ready || disabled) return
    if (!last) { go(step + 1); return }
    submit(Object.fromEntries(items.map(entry => [entry.id, values(entry, drafts[entry.id])])), false)
  }
  const free = !item.options?.length
  const inputType = item.secret ? 'password' : 'text'
  const textLabel = free ? (zh ? '你的回答' : 'Your answer') : (zh ? '自定义回答' : 'Custom answer')
  const kind = item.multi ? 'checkbox' : 'radio'
  const onEnter = (event: React.KeyboardEvent) => { if (event.key === 'Enter' && !event.nativeEvent.isComposing) { event.preventDefault(); advance() } }
  const note = question.stale ? (zh ? '之后已有新的对话，这个问题可能已不需要回答' : 'The conversation has moved on; this question may no longer matter')
    : question.offline ? (zh ? '这一轮已结束，回答后会作为新消息发送' : 'This turn has ended; your answer will be sent as a new message') : ''
  return <article className={`task-question-card${question.stale ? ' is-stale' : ''}${leaving ? ' is-leaving' : ''}`} aria-label={zh ? '待回答的问题' : 'Question for you'} aria-busy={busy || undefined} onPointerDown={composer.activate} onFocus={composer.activate}>
    {!embedded && <header className="task-question-top">
      <span className="task-question-eyebrow">{zh ? '需要你确认' : 'Needs your answer'}</span>
      {item.header && <span className="task-question-tag">{item.header}</span>}
      {items.length > 1 && <span className="task-question-progress" aria-label={zh ? `第 ${step + 1} 题，共 ${items.length} 题` : `Question ${step + 1} of ${items.length}`}>
        <span className="task-question-dots" aria-hidden="true">{items.map((entry, index) => <i key={entry.id} className={index === step ? 'is-current' : index < step ? 'is-done' : ''} />)}</span>
        <span aria-hidden="true">{step + 1}/{items.length}</span>
      </span>}
    </header>}
    {note && <p className="task-question-note"><Info size={13} aria-hidden="true" />{note}</p>}
    <div className="task-question-stage" ref={stage} style={height === undefined ? undefined : { height }}>
      <div ref={inner}>
        <fieldset key={item.id} className={`task-question-step is-${direction}`} disabled={disabled}>
          <legend>{item.question}</legend>
          {item.multi && !free && <p className="task-question-hint">{zh ? '可多选' : 'Select all that apply'}</p>}
          {!free && <div className="task-question-options">
            {viaComposer && !item.multi ? item.options!.map(option => <button type="button" className="task-question-option is-pick" key={option.label} disabled={disabled} onClick={() => commit([option.label])}>
              <span className="task-question-label"><b>{option.label}</b>{option.description && <small>{option.description}</small>}</span>
              <ChevronRight size={16} className="task-question-pick-arrow" aria-hidden="true" />
            </button>) : item.options!.map(option => <label className="task-question-option" key={option.label}>
              <input type={kind} name={name} checked={draft.picked.includes(option.label)} onChange={() => toggle(option.label)} />
              <span className="task-question-mark" aria-hidden="true">{item.multi && <Check size={12} strokeWidth={3} />}</span>
              <span className="task-question-label"><b>{option.label}</b>{option.description && <small>{option.description}</small>}</span>
            </label>)}
            {item.allow_other && !viaComposer && <label className="task-question-option">
              <input type={kind} name={name} checked={draft.other} onChange={() => update(item.multi ? { other: !draft.other } : { picked: [], other: true })} />
              <span className="task-question-mark" aria-hidden="true">{item.multi && <Check size={12} strokeWidth={3} />}</span>
              <span className="task-question-label"><b>{zh ? '其他（自定义回答）' : 'Other (write your own)'}</b></span>
            </label>}
          </div>}
          {viaComposer ? <p className="task-question-hint is-composer">{free ? (zh ? '在下面的输入框写你的回答，发送即提交' : 'Type your answer below and send it')
              : item.multi ? (writable ? (zh ? '勾好后按下面的发送提交；也可以直接在输入框写' : 'Tick, then press send below; or type your own') : (zh ? '勾好后按下面的发送提交' : 'Tick, then press send below'))
              : writable ? (zh ? '点一项就是回答；都不合适就在下面的输入框写' : 'Click an option to answer, or type your own below') : (zh ? '点一项就是回答' : 'Click an option to answer')}</p>
            : free ? <input className="task-question-text" type={inputType} aria-label={textLabel} placeholder={textLabel} autoComplete={item.secret ? 'off' : undefined} value={draft.text} onChange={event => update({ text: event.target.value })} onKeyDown={onEnter} />
            : item.allow_other && <div className={`task-question-other${draft.other ? ' is-open' : ''}`}><div>
              <input ref={otherInput} className="task-question-text" type={inputType} aria-label={textLabel} placeholder={textLabel} autoComplete={item.secret ? 'off' : undefined} tabIndex={draft.other ? 0 : -1} value={draft.text} onChange={event => update({ text: event.target.value })} onKeyDown={onEnter} />
            </div></div>}
        </fieldset>
      </div>
    </div>
    {viaComposer && <div className="task-question-corner">
      {step > 0 && <button type="button" className="task-question-back-link" disabled={disabled} onClick={() => go(step - 1)}>{zh ? '上一题' : 'Back'}</button>}
      {items.length > 1 && <span className="task-question-count" aria-label={zh ? `第 ${step + 1} 题，共 ${items.length} 题` : `Question ${step + 1} of ${items.length}`}>{step + 1}/{items.length}</span>}
      <button type="button" className="task-question-close" disabled={disabled} aria-label={question.stale ? (zh ? '忽略这个问题' : 'Dismiss this question') : (zh ? '跳过这个问题' : 'Skip this question')} title={question.stale ? (zh ? '忽略' : 'Dismiss') : (zh ? '跳过' : 'Skip')} onClick={() => submit({}, true)}><X size={16} aria-hidden="true" /></button>
    </div>}
    {!viaComposer && <footer className="task-question-actions">
      {step > 0 && <button type="button" className="task-question-back" disabled={disabled} onClick={() => go(step - 1)}>{zh ? '上一题' : 'Back'}</button>}
      {!(viaComposer && free) && <button type="button" className="task-question-submit" disabled={!ready || disabled} onClick={advance}>{busy ? (zh ? '正在提交…' : 'Submitting…') : last ? (zh ? '提交' : 'Submit') : (zh ? '下一题' : 'Next')}</button>}
      <button type="button" className="task-question-skip" disabled={disabled} onClick={() => submit({}, true)}>{question.stale ? (zh ? '忽略' : 'Dismiss') : (zh ? '跳过' : 'Skip')}</button>
    </footer>}
  </article>
}
