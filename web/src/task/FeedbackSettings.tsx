import { useEffect, useId, useRef, useState } from 'react'
import { CircleAlert, CircleCheck, ImagePlus, X } from 'lucide-react'
import { request } from '../api'
import './feedback-settings.css'

// 设置 → 问题反馈：写问题、附最多 3 张图，由本机后端交给 Milo 团队。图片先在本机缩小再发，限制和后端一致。
const MAX_TEXT = 2000, MAX_IMAGES = 3, MAX_IMAGE_BYTES = 2 * 1024 * 1024, MAX_SOURCE_BYTES = 20 * 1024 * 1024
type Shot = { key: number; name: string; url: string; data: string }

export function FeedbackSettings({ zh }: { zh: boolean }) {
  const id = useId(), picker = useRef<HTMLInputElement>(null), nextKey = useRef(0)
  const [content, setContent] = useState(''), [contact, setContact] = useState(''), [shots, setShots] = useState<Shot[]>([])
  const [adding, setAdding] = useState(false), [sending, setSending] = useState(false), [sent, setSent] = useState(false), [error, setError] = useState(''), [missing, setMissing] = useState(false)
  const done = useRef<HTMLDivElement>(null)
  useEffect(() => { if (sent) done.current?.focus() }, [sent])

  async function add(files: File[]) {
    if (!files.length || adding || sending) return
    setError('')
    const room = MAX_IMAGES - shots.length
    const problems = new Set<string>()
    if (files.length > room) problems.add(zh ? `最多附 ${MAX_IMAGES} 张图，多出来的没有添加。` : `Up to ${MAX_IMAGES} images; the rest were not added.`)
    setAdding(true)
    const added: Shot[] = []
    for (const file of files.slice(0, room)) {
      if (file.size > MAX_SOURCE_BYTES) { problems.add(zh ? `「${file.name}」超过 20 MB，没有添加。` : `“${file.name}” is over 20 MB and was not added.`); continue }
      try {
        const url = await shrink(file)
        added.push({ key: nextKey.current++, name: file.name, url, data: url.slice(url.indexOf(',') + 1) })
      } catch { problems.add(zh ? `「${file.name}」打不开，请换成 PNG 或 JPG 图片。` : `Could not open “${file.name}”. Use a PNG or JPG image.`) }
    }
    setShots(current => [...current, ...added].slice(0, MAX_IMAGES))
    setError([...problems].join(' '))
    setAdding(false)
  }

  async function submit(event: React.FormEvent) {
    event.preventDefault()
    if (sending || adding) return
    if (!content.trim()) { setMissing(true); setError(zh ? '请写一下遇到的问题。' : 'Describe the problem first.'); document.getElementById(`${id}-content`)?.focus(); return }
    setSending(true); setError('')
    try {
      await request('/api/feedback', { method: 'POST', body: JSON.stringify({ content: content.trim(), contact: contact.trim(), images: shots.map(shot => shot.data) }) })
      setContent(''); setShots([]); setSent(true)
    } catch (e) { setError((e as Error).message || (zh ? '没有提交成功，请稍后再试。' : 'Could not send. Try again later.')) }
    finally { setSending(false) }
  }

  if (sent) return <section><div className="settings-card feedback-sent" ref={done} tabIndex={-1} role="status">
    <CircleCheck size={24} aria-hidden="true" /><strong>{zh ? '收到了，谢谢你的反馈' : 'Got it. Thank you!'}</strong>
    <button type="button" className="feedback-secondary" onClick={() => setSent(false)}>{zh ? '再写一条' : 'Send another'}</button>
  </div></section>

  return <section><form className="settings-card feedback-form" noValidate onSubmit={event => void submit(event)}
    onPaste={event => { const files = [...event.clipboardData.files].filter(file => file.type.startsWith('image/')); if (files.length) { event.preventDefault(); void add(files) } }}
    onDragOver={event => { if (event.dataTransfer.types.includes('Files')) event.preventDefault() }}
    onDrop={event => { if (event.dataTransfer.files.length) { event.preventDefault(); void add([...event.dataTransfer.files]) } }}>
    <label htmlFor={`${id}-content`}>{zh ? '遇到了什么问题' : 'What went wrong?'}</label>
    <textarea id={`${id}-content`} rows={6} maxLength={MAX_TEXT} value={content} disabled={sending} aria-invalid={missing || undefined} aria-describedby={error ? `${id}-error` : undefined} onChange={event => { setContent(event.target.value); if (missing) { setMissing(false); setError('') } }} placeholder={zh ? '当时在做什么、看到了什么，截图可以直接粘贴进来' : 'What you were doing and what you saw. You can paste screenshots here.'} />
    <div className="feedback-shots">
      {shots.map((shot, index) => <span className="feedback-shot" key={shot.key}><img src={shot.url} alt={shot.name} />
        <button type="button" disabled={sending} aria-label={zh ? `移除第 ${index + 1} 张图` : `Remove image ${index + 1}`} onClick={() => setShots(current => current.filter(item => item.key !== shot.key))}><X size={14} aria-hidden="true" /></button></span>)}
      {shots.length < MAX_IMAGES && <button type="button" className="feedback-add" disabled={adding || sending} aria-busy={adding} onClick={() => picker.current?.click()}><ImagePlus size={18} aria-hidden="true" /><span>{adding ? (zh ? '处理中…' : 'Adding…') : zh ? `添加图片 ${shots.length}/${MAX_IMAGES}` : `Add image ${shots.length}/${MAX_IMAGES}`}</span></button>}
      <input ref={picker} type="file" accept="image/png,image/jpeg,image/webp" multiple hidden onChange={event => { void add([...(event.target.files || [])]); event.target.value = '' }} />
    </div>
    <label htmlFor={`${id}-contact`}>{zh ? '联系方式（选填）' : 'Contact (optional)'}</label>
    <input id={`${id}-contact`} type="text" maxLength={100} value={contact} disabled={sending} onChange={event => setContact(event.target.value)} placeholder={zh ? '微信、邮箱或小红书号，方便我们回复你' : 'Email or handle, so we can reply'} autoComplete="off" />
    {error && <p className="feedback-error" id={`${id}-error`} role="alert"><CircleAlert size={16} aria-hidden="true" /><span>{error}</span></p>}
    <footer><p>{zh ? '会附上 Milo 版本、系统类型和已登录的账号。' : 'Includes your Milo version, OS type and signed-in account.'}</p>
      <button type="submit" className="feedback-submit" disabled={sending || adding} aria-busy={sending}>{sending ? (zh ? '提交中…' : 'Sending…') : zh ? '提交' : 'Send'}</button></footer>
  </form></section>
}

// 缩到长边 1920 以内转成 JPEG；还超过上限就再降清晰度和尺寸。重新编码也顺带去掉了照片里的位置等信息。
async function shrink(file: File) {
  const bitmap = await createImageBitmap(file)
  try {
    for (const [side, quality] of [[1920, .86], [1600, .75], [1280, .6]]) {
      const scale = Math.min(1, side / Math.max(bitmap.width, bitmap.height))
      const canvas = document.createElement('canvas')
      canvas.width = Math.max(1, Math.round(bitmap.width * scale)); canvas.height = Math.max(1, Math.round(bitmap.height * scale))
      const context = canvas.getContext('2d')
      if (!context) throw new Error('canvas unavailable')
      context.fillStyle = '#fff'; context.fillRect(0, 0, canvas.width, canvas.height)
      context.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
      const url = canvas.toDataURL('image/jpeg', quality)
      if ((url.length - url.indexOf(',')) * 3 / 4 <= MAX_IMAGE_BYTES) return url
    }
    throw new Error('image too large')
  } finally { bitmap.close() }
}
