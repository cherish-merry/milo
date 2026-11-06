import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { CircleAlert } from 'lucide-react'
import { useI18n } from './i18n'
import './confirmation.css'

type Request = { message: string; resolve: (accepted: boolean) => void }
export function useConfirmation() {
  const [request, setRequest] = useState<Request | null>(null)
  const pending = useRef<Request | null>(null)
  useEffect(() => () => { pending.current?.resolve(false); pending.current = null }, [])
  function confirm(message: string): Promise<boolean> {
    pending.current?.resolve(false)
    return new Promise(resolve => { const next = { message, resolve }; pending.current = next; setRequest(next) })
  }
  function finish(accepted: boolean) { pending.current?.resolve(accepted); pending.current = null; setRequest(null) }
  return { confirm, confirmation: request ? <Confirmation message={request.message} finish={finish} /> : null }
}
function Confirmation({ message, finish }: { message: string; finish: (accepted: boolean) => void }) {
  const { locale } = useI18n(), zh = locale === 'zh-CN'
  const dialog = useRef<HTMLDialogElement>(null), cancel = useRef<HTMLButtonElement>(null), id = useId()
  const latest = useRef(finish); latest.current = finish
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null
    const element = dialog.current!
    element.showModal()
    cancel.current?.focus()
    const overflow = document.body.style.overflow; document.body.style.overflow = 'hidden'
    return () => { element.close(); document.body.style.overflow = overflow; if (previous?.isConnected) previous.focus() }
  }, [])
  return createPortal(<dialog ref={dialog} className="confirmation-dialog" aria-labelledby={`${id}-title`} aria-describedby={`${id}-body`} onCancel={event => { event.preventDefault(); latest.current(false) }} onKeyDown={event => event.stopPropagation()}>
    <div className="confirmation-symbol"><CircleAlert size={22} /></div>
    <h2 id={`${id}-title`}>{zh ? '确认此操作？' : 'Confirm this change?'}</h2>
    <p id={`${id}-body`}>{message}</p>
    <div className="confirmation-actions"><button ref={cancel} type="button" onClick={() => finish(false)}>{zh ? '取消' : 'Cancel'}</button><button type="button" className="confirmation-accept" onClick={() => finish(true)}>{zh ? '确认' : 'Confirm'}</button></div>
  </dialog>, document.body)
}
