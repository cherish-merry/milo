import { createContext, useContext, useRef, useSyncExternalStore, type ReactNode } from 'react'
import type { ChatImage } from './model'
import type { DraftFile } from './ChatAttachments'
export type ChatDraft = { text: string; images: ChatImage[]; files: DraftFile[]; refs?: import('./ChatComposer').ComposerRef[] }
const blank: ChatDraft = { text: '', images: [], files: [] }
class DraftStore {
  drafts = new Map<string, ChatDraft>()
  sending = new Set<string>()
  reading = new Set<string>()
  private listeners = new Set<() => void>()
  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener) } }
  get = (key: string) => this.drafts.get(key) ?? blank
  set(key: string, draft: ChatDraft) { this.drafts.set(key, draft); this.notify() }
  notify() { this.listeners.forEach(listener => listener()) }
}
const DraftContext = createContext<DraftStore | null>(null)
// 按工作区作用域管理，并且跨重新挂载可观察。 Object identity is the revision
// token: an old async operation may not restore over a newer (even empty) edit.
export function ChatDraftProvider({ children }: { children: ReactNode }) {
  const drafts = useRef(new DraftStore())
  return <DraftContext.Provider value={drafts.current}>{children}</DraftContext.Provider>
}
// 让聊天框之外的入口（如连接器的「去试试」）写入某个会话的草稿。
export function useChatDraftStore() {
  const store = useContext(DraftContext)
  return (key: string, text: string) => store?.set(key, { text, images: [], files: [] })
}
export function useChatDrafts(key: string) {
  const local = useRef(new DraftStore())
  const store = useContext(DraftContext) ?? local.current
  const draft = useSyncExternalStore(store.subscribe, () => store.get(key))
  const busy = useSyncExternalStore(store.subscribe, () => store.sending.has(key) || store.reading.has(key))
  return { store, draft, busy }
}
