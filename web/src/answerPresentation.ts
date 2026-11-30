import type { Intervention } from './model'

// Compare presentation copies conservatively; never infer semantic equivalence.
export function distinctAskText(text: string | undefined, shown: (string | undefined)[]): string | undefined {
  const normalized = (value: string) => value.trim().replace(/\s+/g, ' ').replace(/[。.!！?？]+$/u, '')
  if (!text?.trim() || shown.some(value => value && normalized(value) === normalized(text))) return undefined
  return text.trim()
}

// Keep one concise question in the transcript as an audit trail. Only an
// explicitly tagged ASK summary can be shortened; ordinary prose is untouched.
export function askTranscriptText(content: string, ask?: Intervention): string {
  if (!ask || ask.kind === 'authorization') return content
  const summaries = [ask.title, ask.question, ask.reason, ask.details]
  if (distinctAskText(content, summaries) !== undefined) return content
  const labels = [...new Set(ask.fields?.map(field => field.label.trim()).filter(Boolean))]
  return labels.length ? labels.join('\n') : ask.question?.trim() || ask.title?.trim() || content
}

// Presentation only: never rewrite the submitted/persisted response or guess that
// arbitrary JSON entered by a user is a form answer.
export function answerText(content: string): string {
  try {
    const value: unknown = JSON.parse(content)
    if (!value || typeof value !== 'object' || Array.isArray(value)) return content
    const entries = Object.entries(value)
    if (!entries.length || entries.some(([, v]) => typeof v !== 'string' && typeof v !== 'boolean' && !(Array.isArray(v) && v.every(x => typeof x === 'string')))) return content
    return entries.map(([key, v]) => `${entries.length === 1 && key === 'answer' ? '' : `${key}: `}${Array.isArray(v) ? v.join('、') : String(v)}`).join('\n')
  } catch { return content }
}

type Event = { seq: number; type: string; role?: string; text?: string; answer_id?: string; ask?: { id: string } }
// Legacy journals record answer.accepted after model execution. Associate only
// within that user turn and with a previously persisted question's exact ID.
export function submittedAnswerSequences(events: Event[]): Set<number> {
  const result = new Set<number>(), asks = new Set<string>()
  let user: Event | undefined
  for (const event of events) {
    if (event.ask) asks.add(event.ask.id)
    if (event.type === 'message') {
      if (event.role === 'user') {
        user = event
        if (event.answer_id && asks.has(event.answer_id)) result.add(event.seq)
      } else user = undefined
    }
    if (event.type === 'answer.accepted' && event.answer_id && asks.has(event.answer_id) && user) result.add(user.seq)
    if (['complete', 'error', 'cancelled'].includes(event.type)) user = undefined
  }
  return result
}

// 群聊里记下的一次回答：新记录本来就是「问题：…」「你的回答：…」两行；
// 旧记录是「问题」答案挤在一句（「问题」跳过了这个问题），展示时也拆成两行（用户 11-30）。
export function answerRecordText(content: string): string {
  const legacy = /^「([^」\n]+)」([\s\S]+)$/.exec(content.trim())
  if (!legacy) return answerText(content)
  const reply = legacy[2].trim() === '跳过了这个问题' ? '已跳过' : legacy[2].trim()
  return `问题：${legacy[1]}\n你的回答：${reply}`
}
