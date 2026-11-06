import { AlertCircle, File, FileArchive, FileCode, FileImage, FileSpreadsheet, FileText, FileVideo, RotateCw, X } from 'lucide-react'
import type { ChatFile } from './model'
import './chat-attachments.css'

// 草稿里的附件：选择后立即上传到暂存区，发送时只引用 id。
export type DraftFile = { key: string; name: string; size: number; media_type: string; status: 'uploading' | 'ready' | 'error'; progress: number; id?: string; error?: string; file?: globalThis.File }

export const MAX_FILES = 10
export const MAX_FILE_BYTES = 100 * 1024 * 1024

export function formatBytes(size?: number) {
  if (!size) return ''
  if (size >= 1024 * 1024) return `${(size / 1024 / 1024).toFixed(1)} MB`
  if (size >= 1024) return `${Math.max(1, Math.round(size / 1024))} KB`
  return `${size} B`
}

function extension(name: string) {
  const dot = name.lastIndexOf('.')
  return dot > 0 ? name.slice(dot + 1).toLowerCase() : ''
}

function FileIcon({ name, type }: { name: string; type?: string }) {
  const ext = extension(name), props = { size: 16, 'aria-hidden': true }
  if (type?.startsWith('image/') || ['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'heic'].includes(ext)) return <FileImage {...props} />
  if (type?.startsWith('video/') || ['mp4', 'mov', 'webm'].includes(ext)) return <FileVideo {...props} />
  if (['zip', 'tar', 'gz', 'tgz', 'rar', '7z'].includes(ext)) return <FileArchive {...props} />
  if (['csv', 'xls', 'xlsx', 'numbers', 'tsv'].includes(ext)) return <FileSpreadsheet {...props} />
  if (['js', 'ts', 'tsx', 'jsx', 'go', 'py', 'java', 'json', 'yaml', 'yml', 'html', 'css', 'sh', 'sql', 'rs', 'c', 'cpp', 'h', 'swift', 'kt', 'proto', 'xml'].includes(ext)) return <FileCode {...props} />
  if (['pdf', 'doc', 'docx', 'md', 'txt', 'rtf', 'ppt', 'pptx', 'key', 'pages'].includes(ext)) return <FileText {...props} />
  return <File {...props} />
}

function kindLabel(name: string) {
  const ext = extension(name)
  return ext && ext.length <= 6 ? ext.toUpperCase() : ''
}

export function AttachmentCard({ name, size, type, path, draft, zh, index = 0, remove, retry }: { name: string; size?: number; type?: string; path?: string; draft?: DraftFile; zh: boolean; index?: number; remove?: () => void; retry?: () => void }) {
  const status = draft?.status || 'ready'
  const meta = [kindLabel(name), formatBytes(size)].filter(Boolean).join(' · ')
  return <span className={`attachment-card is-${status}`} style={{ '--attachment-index': Math.min(index, 4) } as React.CSSProperties} title={path || name} aria-busy={status === 'uploading' || undefined}>
    <span className="attachment-icon">{status === 'error' ? <AlertCircle size={16} aria-hidden /> : <FileIcon name={name} type={type} />}</span>
    <span className="attachment-text">
      <span className="attachment-name">{name}</span>
      {status === 'uploading' ? <span className="attachment-meta" aria-live="polite">{zh ? `上传中 ${Math.round((draft?.progress || 0) * 100)}%` : `Uploading ${Math.round((draft?.progress || 0) * 100)}%`}</span>
        : status === 'error' ? <span className="attachment-meta attachment-error" role="alert" title={draft?.error}>{draft?.error || (zh ? '上传失败' : 'Upload failed')}</span>
        : <span className="attachment-meta">{meta}</span>}
    </span>
    {(retry && status === 'error' || remove) && <span className="attachment-actions">
      {retry && status === 'error' && <button type="button" className="attachment-action" aria-label={zh ? `重新上传 ${name}` : `Retry ${name}`} title={zh ? '重新上传' : 'Retry'} onClick={retry}><RotateCw size={14} aria-hidden /></button>}
      {remove && <button type="button" className="attachment-action" aria-label={zh ? `移除附件 ${name}` : `Remove ${name}`} title={zh ? '移除' : 'Remove'} onClick={remove}><X size={14} aria-hidden /></button>}
    </span>}
    {status === 'uploading' && <span className="attachment-progress" aria-hidden><span style={{ transform: `scaleX(${Math.max(.04, draft?.progress || 0)})` }} /></span>}
  </span>
}

// 已发送消息里的附件，只读展示。
export function MessageAttachments({ files, zh }: { files?: ChatFile[]; zh: boolean }) {
  if (!files?.length) return null
  return <span className="message-attachments" role="group" aria-label={zh ? '附件' : 'Attachments'}>
    {files.map((file, index) => <AttachmentCard key={`${file.path || file.id || file.name}-${index}`} name={file.name} size={file.size} type={file.media_type} path={file.path} zh={zh} />)}
  </span>
}
