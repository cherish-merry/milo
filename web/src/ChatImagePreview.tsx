import { useCallback, useLayoutEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { ImageOff, X } from 'lucide-react'
import { useI18n } from './i18n'
import type { ChatImage } from './model'

// Keep previews local and non-executing, including images restored from history.
export function imageSource(image: ChatImage) {
  return ['image/png', 'image/jpeg'].includes(image.media_type) && /^[A-Za-z0-9+/]+={0,2}$/.test(image.data)
    ? `data:${image.media_type};base64,${image.data}` : undefined
}

function ImageLightbox({ src, label, onClose, trigger }: { src: string; label: string; onClose: () => void; trigger: HTMLButtonElement | null }) {
  const { locale } = useI18n()
  const zh = locale === 'zh-CN'
  const [failed, setFailed] = useState(false)
  const backdrop = useRef<HTMLDivElement>(null)
  const close = useRef<HTMLButtonElement>(null)
  useLayoutEffect(() => {
    const overflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'
    const siblings = Array.from(document.body.children).filter((node): node is HTMLElement => node instanceof HTMLElement && node !== backdrop.current)
    const inert = siblings.map(node => node.inert)
    siblings.forEach(node => { node.inert = true })
    close.current?.focus()
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); onClose() }
      // The close button is the only interactive element in this viewer.
      if (event.key === 'Tab') { event.preventDefault(); close.current?.focus() }
    }
    const onFocus = (event: FocusEvent) => {
      if (!backdrop.current?.contains(event.target as Node)) close.current?.focus()
    }
    document.addEventListener('keydown', onKey, true)
    document.addEventListener('focusin', onFocus)
    return () => {
      document.removeEventListener('keydown', onKey, true)
      document.removeEventListener('focusin', onFocus)
      document.body.style.overflow = overflow
      siblings.forEach((node, index) => { node.inert = inert[index] })
      const target = trigger?.isConnected ? trigger : document.querySelector<HTMLTextAreaElement>('.composer textarea:not(:disabled)')
      target?.focus({ preventScroll: true })
      // Layout cleanup can run just before React removes the trigger itself.
      queueMicrotask(() => {
        if (!trigger?.isConnected && !document.querySelector('.image-lightbox')) document.querySelector<HTMLTextAreaElement>('.composer textarea:not(:disabled)')?.focus({ preventScroll: true })
      })
    }
  }, [onClose, trigger])
  return createPortal(<div ref={backdrop} className="image-lightbox" role="dialog" aria-modal="true" aria-label={zh ? '图片预览' : 'Image preview'} onClick={event => { if (event.target === event.currentTarget) onClose() }}>
    <button ref={close} type="button" className="image-lightbox-close" aria-label={zh ? '关闭图片预览' : 'Close image preview'} onClick={onClose}><X size={22} /></button>
    {failed ? <p className="image-lightbox-error" role="status"><ImageOff size={28} />{zh ? '无法显示图片，请关闭预览后重试。' : 'Could not display this image. Close the preview and try again.'}</p> : <img className="image-lightbox-image" src={src} alt={label} onError={() => setFailed(true)} />}
  </div>, document.body)
}

export function ChatImagePreview({ image, label }: { image: ChatImage; label: string }) {
  const { locale } = useI18n()
  const zh = locale === 'zh-CN'
  const [open, setOpen] = useState(false)
  const [failed, setFailed] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null)
  const close = useCallback(() => setOpen(false), [])
  const src = imageSource(image)
  return <>
    <button ref={trigger} type="button" className="chat-image-preview" aria-label={zh ? `预览${label}` : `Preview ${label.toLowerCase()}`} onClick={() => { if (src) setOpen(true) }} disabled={!src}>
      {failed || !src ? <span className="chat-image-fallback"><ImageOff size={20} /><span>{zh ? '图片无法显示' : 'Image unavailable'}</span></span> : <img src={src} alt={label} onError={() => setFailed(true)} />}
    </button>
    {open && src && <ImageLightbox src={src} label={label} onClose={close} trigger={trigger.current} />}
  </>
}
