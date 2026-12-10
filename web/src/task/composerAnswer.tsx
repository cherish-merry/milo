import { createContext, useContext, useEffect, useMemo, useRef, useState } from 'react'

// 有人在等你回答时（提问卡、群主 @你 停在要你定的一项），下面的输入框就是作答的地方：
// 打字发出去就是回答，不再在卡片里另放「其他」和文本框（用户 11-30）。
// 卡片挂上时登记一个作答位，卸下时撤掉；同时有几张时用最后点过的那张，没点过就用最早的那张。

// ready：不打字也能提交（已经选了选项），输入框的发送键这时可以直接按。
export type AnswerSlot = { id: string; label: string; ready: boolean; answer: (text: string) => unknown; token?: symbol }
type Registry = {
  register: (id: string, label: string, ready: boolean, answer: { current: (text: string) => unknown }) => () => void
  relabel: (id: string, label: string, ready: boolean) => void
  activate: (id: string) => void
}

const ComposerAnswerContext = createContext<Registry | null>(null)
export const ComposerAnswerProvider = ComposerAnswerContext.Provider

// 放在对话最外层：返回给 Provider 的登记表，和此刻输入框该回答的那一个（被用户点 × 撤掉的不算）。
export function useAnswerSlots() {
  const [slots, setSlots] = useState<AnswerSlot[]>([])
  const [preferred, setPreferred] = useState<string>()
  const [dismissed, setDismissed] = useState<string[]>([])
  const registry = useMemo<Registry>(() => ({
    register: (id, label, ready, answer) => {
      // 换题时 relabel 会换成新对象，收起时不能按对象身份删（会删不掉，输入框一直挂着上一张卡的「回答」）；
      // 用每次登记各自的记号删，同 id 后来重新登记的不受影响。
      const token = Symbol(id)
      const slot: AnswerSlot = { id, label, ready, answer: text => answer.current(text), token }
      setSlots(list => [...list.filter(item => item.id !== id), slot])
      return () => setSlots(list => list.filter(item => item.token !== token))
    },
    relabel: (id, label, ready) => setSlots(list => list.map(item => item.id === id && (item.label !== label || item.ready !== ready) ? { ...item, label, ready } : item)),
    activate: id => { setPreferred(id); setDismissed(list => list.filter(item => item !== id)) },
  }), [])
  const open = slots.filter(slot => !dismissed.includes(slot.id))
  const current = open.find(slot => slot.id === preferred) || open[0]
  return { registry, current, dismiss: (id: string) => setDismissed(list => [...list, id]) }
}

// 卡片里用：id 为空时不登记（敏感输入、只能选选项的题）。enabled 表示输入框能替这张卡作答。
export function useComposerAnswer(id: string | undefined, label: string, answer: (text: string) => unknown, ready = false) {
  const registry = useContext(ComposerAnswerContext)
  const latest = useRef(answer)
  latest.current = answer
  useEffect(() => {
    if (!registry || !id) return
    return registry.register(id, label, ready, latest)
  }, [registry, id]) // eslint-disable-line react-hooks/exhaustive-deps
  useEffect(() => { if (registry && id) registry.relabel(id, label, ready) }, [registry, id, label, ready])
  return { enabled: !!registry && !!id, activate: () => { if (registry && id) registry.activate(id) } }
}

// 对话里有输入框能作答时为真：提问卡据此不画自己的提交、跳过按钮。
export function useHasComposerAnswer() {
  return !!useContext(ComposerAnswerContext)
}
