import { Pin } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Task } from './model'
import { markerText, useTaskMarker } from './attention'

// 任务行：图标 + 标题 + 相对时间一行，最近一条消息作为第二行预览。
export function TaskListRow({ task, zh, selected, open, actions }: { task: Task; zh: boolean; selected: boolean; open: () => void; actions?: ReactNode }) {
  const full = task.name || task.goal, title = firstLine(full) || (zh ? '未命名任务' : 'Untitled task')
  const preview = taskPreview(task, title)
  // 只在有状态时亮灯：运行中、有新回复、出错、等你处理
  const marker = useTaskMarker(task)
  return <div className={`task-list-row ${selected ? 'is-selected' : ''}`}>
    <button className="task-list-select" title={full} aria-label={full} aria-current={selected ? 'page' : undefined} onClick={open}>
      <span className="task-list-head">{task.pinned && <Pin size={14} aria-hidden="true" />}{marker && <span className={`task-list-dot is-${marker}`} role="img" title={markerText(marker, zh)} aria-label={markerText(marker, zh)} />}<span className="task-list-title">{title}</span></span>
      {preview && <span className="task-list-preview">{preview}</span>}
    </button>
    <span className="task-list-time">{relativeTime(task.updated_at, zh)}</span>
    {actions}
  </div>
}

// 预览取最近一条完整消息；模型增量片段不是完整句子，不拿来当预览。
export function taskPreview(task: Pick<Task, 'events' | 'goal'>, title: string) {
  for (let index = (task.events?.length || 0) - 1; index >= 0; index--) {
    const event = task.events[index]
    const text = summarize(event.origin?.kind === 'system' ? event.origin.title : event.text || '')
    if (text) return text
  }
  const goal = summarize(task.goal)
  return goal === title ? '' : goal
}

export function relativeTime(value: string, zh: boolean, now = Date.now()) {
  const time = Date.parse(value || '')
  if (!Number.isFinite(time)) return ''
  const minutes = Math.floor((now - time) / 60000)
  if (minutes < 1) return zh ? '刚刚' : 'now'
  if (minutes < 60) return zh ? `${minutes} 分钟` : `${minutes}m`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return zh ? `${hours} 小时` : `${hours}h`
  const days = Math.floor(hours / 24)
  if (days < 30) return zh ? `${days} 天` : `${days}d`
  return new Date(time).toLocaleDateString(zh ? 'zh-CN' : 'en-US', { month: 'numeric', day: 'numeric' })
}

function firstLine(value: string) { return (value || '').split('\n').map(line => line.trim()).find(line => line) || '' }

function summarize(value: string) {
  return value.replace(/```[\s\S]*?```/g, ' ').replace(/[#>*_`]/g, '').replace(/\s+/g, ' ').trim().slice(0, 160)
}
