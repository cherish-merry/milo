import { useChatDrafts } from './ChatDrafts'
import { useEffect, useId, useLayoutEffect, useRef, useState, type ClipboardEvent, type DragEvent, type FormEvent } from 'react'
import { uploadChatFile } from './api'
import { AttachmentCard, MAX_FILE_BYTES, MAX_FILES, type DraftFile } from './ChatAttachments'
import { ChatImagePreview } from './ChatImagePreview'
export { imageSource } from './ChatImagePreview'
import { Square, Upload, X } from 'lucide-react'
import { RefChip, RefIcon } from './MessageRefs'
import { AttachIcon as Paperclip, SendIcon as Send } from './ui/MiloIcons'
import { useI18n } from './i18n'
import type { ChatFile, ChatImage, Intervention } from './model'
import { ActionCard } from './ui/ActionCard'

export type ComposerAction = { item: Intervention; readOnly?: boolean; submit: (value: unknown) => void | Promise<void> }

// A pending card replaces the ordinary input. Keep its draft mounted but hidden;
// during execution the card hides and the composer exposes draft editing and Stop.
export function ComposerArea({ action, hideAction, error, children }: { hideAction?: boolean; action?: ComposerAction; error?: string; children?: React.ReactNode }) {
  return <div className="composer-wrap">
    {error && <div className="connection-error">{error}</div>}
    {action && <div hidden={hideAction} className="composer composer-ask"><ActionCard {...action} /></div>}
    <div hidden={!!action && !hideAction}>{children}</div>
  </div>
}

export const MAX_IMAGES = 4
export const MAX_IMAGE_BYTES = 2 * 1024 * 1024
export const MAX_IMAGES_BYTES = 6 * 1024 * 1024
const types = new Set(['image/png', 'image/jpeg'])
type Draft = { text: string; images: ChatImage[]; files: DraftFile[]; refs?: ComposerRef[] }
const empty = (): Draft => ({ text: '', images: [], files: [] })
const imageBytes = (images: ChatImage[]) => images.reduce((size, image) => size + image.data.length * 3 / 4 - (image.data.endsWith('==') ? 2 : image.data.endsWith('=') ? 1 : 0), 0)
let nextFileKey = 0
function readImage(file: File): Promise<ChatImage> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onerror = () => reject(new Error('read'))
    reader.onload = () => resolve({ media_type: file.type, data: String(reader.result).split(',')[1] })
    reader.readAsDataURL(file)
  })
}

// 群聊里输入框可以带一个去向（回复某个任务、@某个成员）：target 是已选的去向，一枚芯片，点 × 或在空输入框按退格取消；
// mentions 是打 @ 时的候选：先任务再成员，由调用方按状态排好。
export type MentionItem = { id: string; kind: 'task' | 'member'; name: string; status?: string; tone?: string; icon?: React.ReactNode }
export type ComposerTarget = { id?: string; label: React.ReactNode; clear: () => void }
export type ComposerMentions = { items: MentionItem[]; choose: (item: MentionItem) => void }
// 打 / 引用技能：可以选多个，选中的显示成输入框里的芯片，随消息发出（见 internal/server/task_refs.go）。
export type ComposerRef = { kind: 'skill'; id: string; name: string; detail?: string }
export type MessageRefs = { skills: string[] }
export type ComposerReferences = { load: () => Promise<ComposerRef[]> }
const messageRefs = (refs: ComposerRef[] = []): MessageRefs | undefined => refs.length ? { skills: refs.map(item => item.id) } : undefined
// tabs 是贴在输入框顶边的标签页条，tabPanel 是展开的内容：都由调用方生成（见 task/ComposerTabs），这里只负责摆放。
export function ChatComposer({ allowEmpty = false, conversationId, send, streaming, queueWhileStreaming = false, blocked = false, stop, runtimeControl, modelControl, workspaceControl, permissionControl, connectorControl, contextControl, tabs, tabPanel, placeholder, target, mentions, references }: { allowEmpty?: boolean; placeholder?: string; target?: ComposerTarget; mentions?: ComposerMentions; references?: ComposerReferences; tabs?: React.ReactNode; tabPanel?: React.ReactNode; queueWhileStreaming?: boolean; contextControl?: React.ReactNode; workspaceControl?: React.ReactNode; permissionControl?: React.ReactNode; connectorControl?: React.ReactNode; modelControl?: React.ReactNode; runtimeControl?: React.ReactNode; conversationId?: string; send: (text: string, images: ChatImage[], files: ChatFile[], refs?: MessageRefs) => Promise<{ ok: boolean; restoreDraft?: boolean; conversationId?: string }>; streaming: boolean; blocked?: boolean; stop: () => void }) {
  const { t, locale } = useI18n()
  const zh = locale === 'zh-CN'
  const key = conversationId || ''
  const { store, draft, busy } = useChatDrafts(key)
  const [error, setError] = useState('')
  const textarea = useRef<HTMLTextAreaElement>(null)
  const menuId = useId(), [dismissed, setDismissed] = useState(false), [choice, setChoice] = useState(0)
  // 行首或空格后的 @ 打开去向候选；邮箱、路径里的 @ 不算。
  const mention = mentions ? /(?:^|\s)@([^\s@]*)$/.exec(draft.text) : null
  const mentionOpen = !!mention && !dismissed && !target
  const mentionQuery = mention?.[1].toLowerCase() || ''
  const mentionMatches = mentionOpen ? mentions!.items.filter(item => item.name.toLowerCase().includes(mentionQuery)) : []
  // 行首或空格后的 / 打开技能候选；没有匹配就不弹，路径、分数照常输入。
  const slash = references && !target ? /(?:^|\s)\/([^\s/]*)$/.exec(draft.text) : null
  const [refItems, setRefItems] = useState<ComposerRef[] | null>(null)
  const refsWanted = !!slash && !dismissed
  useEffect(() => {
    if (!refsWanted || refItems || !references) return
    let current = true
    references.load().then(items => { if (current) setRefItems(items) }).catch(() => { if (current) setRefItems([]) })
    return () => { current = false }
  }, [refsWanted, refItems, references])
  useEffect(() => { setRefItems(null) }, [references])
  const slashQuery = slash?.[1].toLowerCase() || ''
  const chosen = draft.refs || []
  // 技能可能上百个：只列前 40 个，打字筛出其余的。
  const refMatches = refsWanted && refItems ? refItems.filter(item => !chosen.some(have => have.id === item.id) && `${item.name} ${item.detail || ''}`.toLowerCase().includes(slashQuery)).slice(0, 40) : []
  const refsOpen = !mentionOpen && refMatches.length > 0
  const menuOpen = mentionOpen || refsOpen
  const menuLength = mentionOpen ? mentionMatches.length : refMatches.length
  useEffect(() => { setChoice(0) }, [mentionQuery, slashQuery])
  function pickRef(item: ComposerRef) {
    const current = store.get(key), text = current.text
    update(key, { ...current, text: text.slice(0, text.lastIndexOf('/')), refs: [...(current.refs || []), item] })
    setDismissed(true); textarea.current?.focus()
  }
  function removeRef(item: ComposerRef) {
    const current = store.get(key)
    update(key, { ...current, refs: (current.refs || []).filter(have => have !== item) })
    textarea.current?.focus({ preventScroll: true })
  }
  useEffect(() => { document.getElementById(`${menuId}-${choice}`)?.scrollIntoView?.({ block: 'nearest' }) }, [choice, menuId])
  function pickMention(item: MentionItem) {
    if (!mention || !mentions) return
    const text = store.get(key).text
    update(key, { ...store.get(key), text: text.slice(0, text.lastIndexOf('@')) })
    mentions.choose(item)
    setDismissed(true); textarea.current?.focus()
  }
  // Stable image identities avoid transferring an open preview to its next sibling.
  const imageIds = useRef(new WeakMap<ChatImage, number>())
  const nextImageId = useRef(0)
  function imageId(image: ChatImage) {
    if (!imageIds.current.has(image)) imageIds.current.set(image, ++nextImageId.current)
    return imageIds.current.get(image)!
  }
  useLayoutEffect(() => {
    const element = textarea.current
    if (!element) return
    element.style.height = 'auto'
    // Windows 上自动高度和内容差 1px 时会出现原生滚动条：没到上限就收起，
    // 避免输入框右侧多出一条无用的滚动条。
    element.style.overflowY = element.scrollHeight > 140 ? 'auto' : 'hidden'
    element.style.height = `${Math.min(element.scrollHeight, 140)}px`
  }, [draft.text, key])
  function update(id: string, next: Draft) { store.set(id, next) }
  const fileInput = useRef<HTMLInputElement>(null)
  const uploads = useRef(new Map<string, AbortController>())
  const [dragging, setDragging] = useState(false)
  useEffect(() => () => { uploads.current.forEach(upload => upload.abort()) }, [])
  // 选了去向（回复话题、@ 成员）就把光标放进输入框。
  useEffect(() => { if (target) textarea.current?.focus() }, [target?.id]) // eslint-disable-line react-hooks/exhaustive-deps
  function patchFile(target: string, fileKey: string, patch: Partial<DraftFile>) {
    const current = store.get(target)
    if (current.files.some(item => item.key === fileKey)) update(target, { ...current, files: current.files.map(item => item.key === fileKey ? { ...item, ...patch } : item) })
  }
  function upload(target: string, entry: DraftFile) {
    if (!entry.file) return
    const control = new AbortController()
    uploads.current.set(entry.key, control)
    uploadChatFile(entry.file, progress => patchFile(target, entry.key, { progress }), control.signal)
      .then(result => patchFile(target, entry.key, { status: 'ready', progress: 1, id: result.id, name: result.name || entry.name, file: undefined }))
      .catch(e => { if (!control.signal.aborted) patchFile(target, entry.key, { status: 'error', error: (e as Error).message || (zh ? '上传失败' : 'Upload failed') }) })
      .finally(() => { if (uploads.current.get(entry.key) === control) uploads.current.delete(entry.key) })
  }
  // PNG/JPEG 小图仍作为图片直接给模型看；其余文件上传成附件，由 Agent 按路径读取。
  async function addFiles(files: File[]) {
    if (!files.length || store.reading.has(key)) return
    const current = store.get(key)
    let room = MAX_IMAGES - current.images.length, bytes = imageBytes(current.images)
    const images: File[] = [], others: File[] = []
    for (const file of files) {
      if (types.has(file.type) && file.size > 0 && file.size <= MAX_IMAGE_BYTES && room > 0 && bytes + file.size <= MAX_IMAGES_BYTES) { images.push(file); room--; bytes += file.size }
      else others.push(file)
    }
    if (current.files.length + others.length > MAX_FILES) { setError(zh ? `一条消息最多 ${MAX_FILES} 个附件。` : `Up to ${MAX_FILES} attachments per message.`); return }
    if (others.some(file => file.size === 0)) { setError(zh ? '不能上传空文件。' : 'Empty files cannot be uploaded.'); return }
    if (others.some(file => file.size > MAX_FILE_BYTES)) { setError(zh ? '单个附件不能超过 100 MB。' : 'Each attachment must be 100 MB or smaller.'); return }
    setError('')
    const entries: DraftFile[] = others.map(file => ({ key: `file-${++nextFileKey}`, name: file.name || 'file', size: file.size, media_type: file.type, status: 'uploading', progress: 0, file }))
    if (entries.length) { const latest = store.get(key); update(key, { ...latest, files: [...latest.files, ...entries] }); entries.forEach(entry => upload(key, entry)) }
    if (!images.length) return
    store.reading.add(key); store.notify()
    try {
      const read = await Promise.all(images.map(readImage))
      const latest = store.get(key)
      update(key, { ...latest, images: [...latest.images, ...read] })
    } catch { setError(zh ? '读取图片失败，原草稿已保留。' : 'Could not read the image. Your draft is preserved.') }
    finally { store.reading.delete(key); store.notify() }
  }
  function removeFile(entry: DraftFile) {
    uploads.current.get(entry.key)?.abort(); uploads.current.delete(entry.key)
    const current = store.get(key)
    update(key, { ...current, files: current.files.filter(item => item.key !== entry.key) })
    textarea.current?.focus({ preventScroll: true })
  }
  function retryFile(entry: DraftFile) {
    patchFile(key, entry.key, { status: 'uploading', progress: 0, error: undefined })
    upload(key, { ...entry, status: 'uploading', progress: 0 })
  }
  async function paste(event: ClipboardEvent<HTMLTextAreaElement>) {
    const files = Array.from(event.clipboardData.items).filter(item => item.kind === 'file').map(item => item.getAsFile()).filter((file): file is File => file !== null)
    if (!files.length) return // Leave ordinary text paste to the browser.
    event.preventDefault()
    if (store.reading.has(key)) return
    const current = store.get(key)
    // Preserve accompanying plain text at the current selection, never paste HTML.
    const text = event.clipboardData.getData('text/plain')
    const start = event.currentTarget.selectionStart, end = event.currentTarget.selectionEnd
    if (text) update(key, { ...current, text: current.text.slice(0, start) + text + current.text.slice(end) })
    await addFiles(files)
  }
  const hasFiles = (event: DragEvent) => Array.from(event.dataTransfer.types).includes('Files')
  const canAttach = !busy && !blocked
  const filesPending = draft.files.some(item => item.status !== 'ready')
  // allowEmpty：在回答已选好选项的提问，不打字也能发送。
  const hasContent = !!(allowEmpty || draft.text.trim() || draft.images.length || draft.files.length)
  const sendHint = draft.files.some(item => item.status === 'uploading') ? (zh ? '附件上传完成后才能发送' : 'Wait for attachments to finish uploading') : draft.files.some(item => item.status === 'error') ? (zh ? '有附件上传失败，请重试或移除' : 'Retry or remove the failed attachment') : undefined
  async function submit(event: FormEvent) {
    event.preventDefault()
    if (menuOpen || busy || (streaming && !queueWhileStreaming) || blocked || filesPending || (!allowEmpty && !draft.text.trim() && !draft.images.length && !draft.files.length)) return
    store.sending.add(key); store.notify(); setError('')
    const snapshot = store.get(key)
    const cleared = empty()
    update(key, cleared)
    function restore(target = key) {
      // Compare against the cleared revision, not merely empty text. A newer
      // composer may have edited and intentionally erased its draft meanwhile.
      if (store.get(key) !== cleared) return
      if (target !== key && store.drafts.has(target)) return
      update(target, snapshot)
    }
    try {
      const files = snapshot.files.flatMap(item => item.id ? [{ id: item.id, name: item.name, size: item.size, media_type: item.media_type }] : [])
      const result = await send(snapshot.text.trim(), snapshot.images, files, messageRefs(snapshot.refs))
      if (!result.ok && result.restoreDraft !== false) restore(key || result.conversationId || '')
    } catch { restore(); setError(zh ? '发送失败，草稿已保留。' : 'Send failed. Your draft is preserved.') }
    finally { store.sending.delete(key); store.notify() }
  }
  return <>
    {error && <div role="alert" className="connection-error">{error}</div>}
    {tabs}
    <form className={`composer${dragging ? ' is-dragging' : ''}${tabPanel ? ' has-tab-panel' : ''}`} onSubmit={submit} onClick={event => { if (event.target === event.currentTarget) textarea.current?.focus() }}
      onDragEnter={event => { if (hasFiles(event) && canAttach) { event.preventDefault(); setDragging(true) } }}
      onDragOver={event => { if (hasFiles(event) && canAttach) { event.preventDefault(); event.dataTransfer.dropEffect = 'copy' } }}
      onDragLeave={event => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false) }}
      onDrop={event => { if (!hasFiles(event)) return; event.preventDefault(); setDragging(false); if (canAttach) void addFiles(Array.from(event.dataTransfer.files)); textarea.current?.focus({ preventScroll: true }) }}>
      {tabPanel}
      {dragging && <div className="composer-drop-hint" aria-hidden="true"><Upload size={16} />{zh ? '松开以添加附件' : 'Drop to attach'}</div>}
      {mentionOpen && <div className="flow-command-menu composer-mentions">
        <div id={menuId} role="listbox" aria-label={zh ? '选择去向' : 'Choose a recipient'}>
          {(['task', 'member'] as const).map(kind => {
            const group = mentionMatches.filter(item => item.kind === kind)
            if (!group.length) return null
            return <div key={kind}><div className="flow-command-heading">{kind === 'task' ? (zh ? '话题' : 'Topics') : (zh ? '成员' : 'Members')}</div>{group.map(item => { const index = mentionMatches.indexOf(item); return <button type="button" role="option" id={`${menuId}-${index}`} aria-selected={index === choice} key={`${item.kind}:${item.id}`} onMouseDown={event => event.preventDefault()} onClick={() => pickMention(item)}>{item.icon || <i className={`composer-mention-dot is-${item.tone || 'idle'}`} aria-hidden="true" />}<span>{item.name}</span><small className={item.tone === 'wait' ? 'is-wait' : ''}>{item.status}</small></button> })}</div>
          })}
          {!mentionMatches.length && <p role="status">{zh ? '没有匹配的任务或成员' : 'No matching task or member'}</p>}
        </div>
      </div>}
      {refsOpen && <div className="flow-command-menu composer-mentions composer-refs">
        <div id={menuId} role="listbox" aria-label={zh ? '引用技能' : 'Reference a skill'}>
          <div className="flow-command-heading">{zh ? '技能' : 'Skills'}</div>
          {refMatches.map((item, index) => <button type="button" role="option" id={`${menuId}-${index}`} aria-selected={index === choice} key={item.id} title={item.detail} onMouseDown={event => event.preventDefault()} onClick={() => pickRef(item)}><RefIcon /><span>{item.name}</span><small>{item.detail}</small></button>)}
        </div>
      </div>}
      {!!chosen.length && <div className="composer-refs-chips" role="group" aria-label={zh ? '引用的技能' : 'Referenced skills'}>{chosen.map(item => <RefChip key={item.id} name={item.name} title={item.detail} remove={busy ? undefined : () => removeRef(item)} zh={zh} />)}</div>}
      {target && <div className="composer-flow-chip is-target" aria-label={zh ? '发给' : 'Send to'}>{target.label}<button type="button" disabled={busy} aria-label={zh ? '取消去向' : 'Clear recipient'} onClick={() => { target.clear(); textarea.current?.focus() }}><X size={14} /></button></div>}
      {!!draft.images.length && <div className="chat-images composer-images" key={key} aria-label={zh ? '待发送图片' : 'Pending images'}>
        {draft.images.map((image, index) => <div className="chat-image" key={imageId(image)}>
          <ChatImagePreview image={image} label={zh ? `待发送图片 ${index + 1}` : `Pending image ${index + 1}`} />
          <button className="chat-image-remove" type="button" aria-label={zh ? `移除图片 ${index + 1}` : `Remove image ${index + 1}`} onClick={() => {
            update(key, { ...store.get(key), images: store.get(key).images.filter(item => item !== image) })
            textarea.current?.focus({ preventScroll: true })
          }}><X size={14} /></button>
        </div>)}
      </div>}
      {!!draft.files.length && <div className="composer-attachments" role="group" aria-label={zh ? '待发送附件' : 'Pending attachments'}>
        {draft.files.map((entry, index) => <AttachmentCard key={entry.key} index={index} name={entry.name} size={entry.size} type={entry.media_type} draft={entry} zh={zh} remove={() => removeFile(entry)} retry={entry.file ? () => retryFile(entry) : undefined} />)}
      </div>}
      <div className="composer-input-row">
        <input ref={fileInput} type="file" multiple hidden tabIndex={-1} onChange={event => { const files = Array.from(event.currentTarget.files || []); event.currentTarget.value = ''; void addFiles(files); textarea.current?.focus({ preventScroll: true }) }} />
        <button type="button" className="composer-attach" aria-label={zh ? '添加附件' : 'Attach files'} title={zh ? '添加附件（也可拖放或粘贴）' : 'Attach files (or drag and drop, or paste)'} disabled={!canAttach} onClick={() => fileInput.current?.click()}><Paperclip size={18} /></button>
        <textarea ref={textarea} aria-label={t('chat.placeholder')} aria-controls={menuOpen ? menuId : undefined} aria-activedescendant={menuOpen && choice < menuLength ? `${menuId}-${choice}` : undefined} value={draft.text} onChange={event => { setDismissed(false); update(key, { ...draft, text: event.target.value }) }} onPaste={paste} onKeyDown={event => {
          if (event.nativeEvent.isComposing || event.keyCode === 229) return
          if (menuOpen) {
            if (event.key === 'Escape') { event.preventDefault(); setDismissed(true); return }
            if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); setChoice(n => menuLength ? (n + (event.key === 'ArrowDown' ? 1 : -1) + menuLength) % menuLength : 0); return }
            if ((event.key === 'Enter' && !event.shiftKey) || event.key === 'Tab') { event.preventDefault(); if (mentionOpen ? mentionMatches[choice] : refMatches[choice]) { if (mentionOpen) pickMention(mentionMatches[choice]); else pickRef(refMatches[choice]) } return }
          }
          if (event.key === 'Backspace' && !target && chosen.length && !draft.text && event.currentTarget.selectionStart === 0) { event.preventDefault(); removeRef(chosen[chosen.length - 1]); return }
          if (event.key === 'Backspace' && target && !draft.text && !draft.images.length && !draft.files.length) { event.preventDefault(); target.clear(); return }
          if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); event.currentTarget.form?.requestSubmit() }
        }} placeholder={placeholder ?? t('chat.placeholder')} rows={1} />
        {contextControl}
        {/* 执行中只放一个按钮：有内容时是插话发送（换成信息色，表示发给正在执行的 Agent），清空后回到停止。 */}
        {streaming && queueWhileStreaming && hasContent ? <button className="send-button is-steer" aria-label={zh ? '插话：发给正在执行的 Agent' : 'Send to the running agent'} title={sendHint || (zh ? '插话：发给正在执行的 Agent' : 'Send to the running agent')} disabled={busy || blocked || filesPending}><Send size={18} /></button>
          : streaming ? <button type="button" className="send-button" onClick={stop} aria-label={zh ? '停止' : 'Stop'} title={zh ? '停止' : 'Stop'}><Square size={14} fill="currentColor" /></button>
          : <button className="send-button" aria-label={zh ? '发送' : 'Send'} title={sendHint} disabled={busy || blocked || filesPending || !hasContent}><Send size={18} /></button>}
      </div>
    </form>
    {(runtimeControl || modelControl || workspaceControl || permissionControl) && <div className="composer-toolbar"><div className="composer-toolbar-context">{workspaceControl}{permissionControl}{connectorControl}</div><div className="composer-toolbar-actions">{modelControl}{runtimeControl}</div></div>}
  </>
}
