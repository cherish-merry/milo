import { X } from 'lucide-react'
import './chat-attachments.css'
import { Plugin } from './ui/MiloIcons'

// 用 / 引用的技能：输入框里和已发出的消息里都画成同一种芯片。
export function RefIcon() {
  return <Plugin size={16} aria-hidden="true" />
}

export function RefChip({ name, title, remove, zh }: { name: string; title?: string; remove?: () => void; zh: boolean }) {
  return <span className="message-ref" title={title}>
    <RefIcon /><span>{name}</span>
    {remove && <button type="button" aria-label={zh ? `移除 ${name}` : `Remove ${name}`} onClick={remove}><X size={12} /></button>}
  </span>
}

// 服务端把引用写成附在消息末尾的一段（RefsMarker，见 internal/server/task_refs.go）；显示时拆出来画成芯片。
const marker = '\n\n〔引用〕'
export type MessageRef = { name: string; detail: string }
export function splitRefs(text: string): { text: string; refs: MessageRef[] } {
  const at = text.lastIndexOf(marker)
  if (at < 0) return { text, refs: [] }
  const refs: MessageRef[] = []
  for (const line of text.slice(at + marker.length).split('\n')) {
    const skill = /^技能 (.+?)：.*`([^`]*)`/.exec(line)
    if (skill) refs.push({ name: skill[1], detail: skill[2] })
  }
  return refs.length ? { text: text.slice(0, at), refs } : { text, refs: [] }
}

export function MessageRefChips({ refs, zh }: { refs: MessageRef[]; zh: boolean }) {
  if (!refs.length) return null
  return <span className="message-refs" role="group" aria-label={zh ? '引用的技能' : 'Referenced skills'}>{refs.map((item, index) => <RefChip key={index} name={item.name} title={item.detail} zh={zh} />)}</span>
}
