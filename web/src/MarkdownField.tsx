import { useEffect, useId, useRef, useState, type TextareaHTMLAttributes } from 'react'
import { EditorContent, useEditor } from '@tiptap/react'
import { EditorState } from '@tiptap/pm/state'
import { StarterKit } from '@tiptap/starter-kit'
import { Markdown } from '@tiptap/markdown'
import { TableKit } from '@tiptap/extension-table'
import { TaskList } from '@tiptap/extension-task-list'
import { TaskItem } from '@tiptap/extension-task-item'
import { Placeholder } from '@tiptap/extension-placeholder'
import { Bold, Italic, Heading2, List, ListOrdered, ListChecks, Code, SquareCode, Link, Table, Undo2, Redo2 } from 'lucide-react'
import { MarkdownContent } from './MarkdownContent'
import { useI18n } from './i18n'
import './markdown-field.css'

export function MarkdownPreview({ children }: { children: string }) {
  return <div className="assistant-body document-prose"><MarkdownContent>{children}</MarkdownContent></div>
}

// These constructs cannot be losslessly represented by this editor's schema. Keep
// their original bytes untouched, rather than silently discarding content.
// In particular no user HTML is passed to a DOM parser and no images are loaded.
export function requiresMarkdownSource(value: string) {
  return /<\/?[a-z!][^>]*>|!\[|\[\^|^---\s*\n|\$\$|^\s*\[[^\]]+\]:/im.test(value)
}
export function safeMarkdownLink(value: string) {
  return /^(https?:\/\/|mailto:)/i.test(value) && !/[\x00-\x20\x7f]/.test(value)
}

// Exported to exercise the actual schema/commands/roundtrip in tests, not mocks.
export function markdownExtensions(placeholder = '') {
  return [
    StarterKit.configure({ underline: false, link: {
      openOnClick: false, autolink: false, linkOnPaste: false,
      isAllowedUri: url => safeMarkdownLink(url),
    } }),
    Markdown, TableKit.configure({ table: { resizable: false } }),
    TaskList, TaskItem.configure({ nested: true }), Placeholder.configure({ placeholder }),
  ]
}

type Props = Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, 'value' | 'onChange'> & {
  label: string; value: string; onChange: (value: string) => void; 'data-save-field'?: string
}

export function MarkdownField({ label, value, onChange, ...props }: Props) {
  const { locale } = useI18n(), zh = locale === 'zh-CN'
  const id = useId(), host = useRef<HTMLElement>(null)
  const callback = useRef(onChange); callback.current = onChange
  const current = useRef(value); current.current = value
  const lastDocument = useRef(value)
  // Unsupported Markdown stays lossless in a plain source editor. Supported
  // documents use the richer structured editor.
  const sourceOnly = requiresMarkdownSource(value), source = sourceOnly
  const [inheritedDisabled, setInheritedDisabled] = useState(false)
  const disabled = !!props.disabled || inheritedDisabled, locked = disabled || !!props.readOnly
  const [linkOpen, setLinkOpen] = useState(false), [linkURL, setLinkURL] = useState('')
  const [linkError, setLinkError] = useState(false)
  const [, refresh] = useState(0)
  const editor = useEditor({
    extensions: markdownExtensions(props.placeholder || (zh ? '写下你的想法…' : 'Start writing…')),
    content: sourceOnly ? '' : value, contentType: 'markdown',
    editable: !locked,
    editorProps: {
      attributes: {
        role: 'textbox', id: `${id}-control`, 'aria-multiline': 'true', 'aria-labelledby': id,
        'aria-required': String(!!props.required), 'aria-invalid': String(props['aria-invalid'] || false),
        'aria-readonly': String(!!props.readOnly), 'aria-disabled': String(disabled),
        ...(props['aria-describedby'] ? { 'aria-describedby': props['aria-describedby'] } : {}),
        ...(props['data-save-field'] ? { 'data-save-field': props['data-save-field'] } : {}),
      },
      // Paste plain text only: never parse clipboard HTML or fetch pasted images.
      handlePaste: (_view, event) => {
        const text = event.clipboardData?.getData('text/plain')
        if (text === undefined) return true
        event.preventDefault()
        editor?.commands.insertContent(text.split(/\r?\n/).map(line => ({ type: 'paragraph', content: line ? [{ type: 'text', text: line }] : [] })))
        return true
      },
      handleDrop: () => true,
      handleClick: (_view, _pos, event) => {
        if ((event.target as Element).closest('a')) { event.preventDefault(); return true }
        return false
      },
    },
    onUpdate: ({ editor: instance }) => {
      const markdown = instance.getMarkdown()
      lastDocument.current = markdown
      callback.current(markdown)
    },
    onTransaction: () => refresh(n => n + 1),
  })

  useEffect(() => {
    const fieldsets: Element[] = []
    for (let el = host.current?.parentElement; el; el = el.parentElement) if (el.tagName === 'FIELDSET') fieldsets.push(el)
    const update = () => setInheritedDisabled(!!host.current?.closest('fieldset:disabled'))
    update()
    const observer = new MutationObserver(update)
    fieldsets.forEach(el => observer.observe(el, { attributes: true, attributeFilter: ['disabled'] }))
    return () => observer.disconnect()
  }, [])

  useEffect(() => {
    if (!editor) return
    editor.setEditable(!locked && !source, false)
    editor.setOptions({ editorProps: { attributes: {
      role: 'textbox', 'aria-multiline': 'true', 'aria-labelledby': id,
      'aria-required': String(!!props.required), 'aria-invalid': String(props['aria-invalid'] || false),
      'aria-readonly': String(!!props.readOnly), 'aria-disabled': String(disabled),
      ...(props['aria-describedby'] ? { 'aria-describedby': props['aria-describedby'] } : {}),
      ...(props['data-save-field'] ? { 'data-save-field': props['data-save-field'] } : {}),
      'data-placeholder': props.placeholder || (zh ? '写下你的想法…' : 'Start writing…'),
    } } })
    if (!source && lastDocument.current !== value) {
      // External document replacement clears history so undo cannot leak another
      // field's old document. Echoes from our onChange never reset the selection.
      editor.commands.setContent(value, { contentType: 'markdown', emitUpdate: false })
      const fresh = EditorState.create({ schema: editor.schema, doc: editor.state.doc, plugins: editor.state.plugins })
      editor.view.updateState(fresh)
      lastDocument.current = value
    }
  }, [editor, value, source, locked, disabled, id, props.required, props.readOnly, props['aria-invalid'], props['aria-describedby'], props['data-save-field'], props.placeholder, zh])

  function applyLink() {
    if (!editor || locked) return
    const url = linkURL.trim()
    if (url && !safeMarkdownLink(url)) { setLinkError(true); return }
    if (!url) editor.chain().focus().extendMarkRange('link').unsetLink().run()
    else if (editor.state.selection.empty && !editor.isActive('link')) editor.chain().focus().insertContent({ type: 'text', text: url, marks: [{ type: 'link', attrs: { href: url } }] }).run()
    else editor.chain().focus().extendMarkRange('link').setLink({ href: url }).run()
    setLinkOpen(false); setLinkError(false)
  }
  const tools = [
    { title: zh ? '加粗' : 'Bold', shortcut: 'Mod+B', Icon: Bold, active: editor?.isActive('bold'), action: () => editor?.chain().focus().toggleBold().run() },
    { title: zh ? '斜体' : 'Italic', shortcut: 'Mod+I', Icon: Italic, active: editor?.isActive('italic'), action: () => editor?.chain().focus().toggleItalic().run() },
    { title: zh ? '标题' : 'Heading', shortcut: 'Mod+Alt+2', Icon: Heading2, active: editor?.isActive('heading', { level: 2 }), action: () => editor?.chain().focus().toggleHeading({ level: 2 }).run() },
    { title: zh ? '列表' : 'List', shortcut: 'Mod+Shift+7', Icon: List, active: editor?.isActive('bulletList'), action: () => editor?.chain().focus().toggleBulletList().run() },
    { title: zh ? '有序列表' : 'Ordered list', shortcut: 'Mod+Shift+8', Icon: ListOrdered, active: editor?.isActive('orderedList'), action: () => editor?.chain().focus().toggleOrderedList().run() },
    { title: zh ? '任务列表' : 'Task list', shortcut: 'Mod+Shift+9', Icon: ListChecks, active: editor?.isActive('taskList'), action: () => editor?.chain().focus().toggleTaskList().run() },
    { title: zh ? '行内代码' : 'Inline code', shortcut: 'Mod+E', Icon: Code, active: editor?.isActive('code'), action: () => editor?.chain().focus().toggleCode().run() },
    { title: zh ? '代码块' : 'Code block', shortcut: 'Mod+Alt+C', Icon: SquareCode, active: editor?.isActive('codeBlock'), action: () => editor?.chain().focus().toggleCodeBlock().run() },
    { title: zh ? '链接' : 'Link', Icon: Link, active: editor?.isActive('link'), action: () => { setLinkURL(editor?.getAttributes('link').href || ''); setLinkError(false); setLinkOpen(open => !open) } },
    { title: zh ? '插入表格' : 'Insert table', Icon: Table, action: () => editor?.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run() },
    { title: zh ? '撤销' : 'Undo', shortcut: 'Mod+Z', Icon: Undo2, unavailable: !editor?.can().undo(), action: () => editor?.chain().focus().undo().run() },
    { title: zh ? '重做' : 'Redo', shortcut: 'Mod+Shift+Z', Icon: Redo2, unavailable: !editor?.can().redo(), action: () => editor?.chain().focus().redo().run() },
  ]
  return <section ref={host} className="markdown-field live-markdown">
    <label id={id} htmlFor={`${id}-control`} onClick={() => editor?.commands.focus()}>{label}</label>
    <div className="markdown-surface">
      {sourceOnly && <p className="markdown-note" role="status">{zh ? '含富文本编辑器暂不支持的格式，已切换为 Markdown 源码编辑。' : 'Some formatting is not supported by the rich editor. Editing Markdown source instead.'}</p>}
      {!source && <>
        <div className="markdown-formatting" role="group" aria-label={zh ? '文本格式' : 'Text formatting'}>{tools.map(({ title, shortcut, Icon, action, active, unavailable }) => <button type="button" key={title} title={shortcut ? `${title} (${shortcut})` : title} aria-label={title} aria-pressed={active} disabled={locked || unavailable} onMouseDown={event => event.preventDefault()} onClick={() => { if (!locked) action() }}><Icon size={15} /></button>)}</div>
        {editor?.isActive('table') && <div className="markdown-table-tools" role="group" aria-label={zh ? '表格操作' : 'Table actions'}>{[
          [zh ? '添加行' : 'Add row', () => editor.chain().focus().addRowAfter().run()], [zh ? '添加列' : 'Add column', () => editor.chain().focus().addColumnAfter().run()], [zh ? '删除行' : 'Delete row', () => editor.chain().focus().deleteRow().run()], [zh ? '删除列' : 'Delete column', () => editor.chain().focus().deleteColumn().run()], [zh ? '删除表格' : 'Delete table', () => editor.chain().focus().deleteTable().run()],
        ].map(([title, action]) => <button type="button" key={String(title)} disabled={locked} onMouseDown={e => e.preventDefault()} onClick={() => { if (!locked) (action as () => void)() }}>{String(title)}</button>)}</div>}
        {linkOpen && <div className="markdown-link-editor"><label>{zh ? '链接地址' : 'Link URL'}<input autoFocus value={linkURL} placeholder="https://example.com" disabled={locked} aria-invalid={linkError} onChange={event => setLinkURL(event.target.value)} onKeyDown={event => { if (event.key === 'Enter') { event.preventDefault(); applyLink() } if (event.key === 'Escape') { event.preventDefault(); setLinkOpen(false); editor?.commands.focus() } }} /></label><button type="button" disabled={locked} onClick={applyLink}>{zh ? '应用' : 'Apply'}</button><button type="button" onClick={() => { setLinkOpen(false); editor?.commands.focus() }}>{zh ? '取消' : 'Cancel'}</button>{linkError && <p role="alert">{zh ? '仅支持 https、http 或 mailto 地址。' : 'Use an https, http or mailto URL.'}</p>}</div>}
      </>}
      {source ? <textarea id={`${id}-control`} className="markdown-source-input" aria-labelledby={id} aria-readonly={!!props.readOnly} aria-disabled={disabled} disabled={disabled} readOnly={!!props.readOnly} required={props.required} value={value} placeholder={props.placeholder} onChange={event => onChange(event.target.value)} /> : <EditorContent className="markdown-document" editor={editor} />}
    </div>
  </section>
}
