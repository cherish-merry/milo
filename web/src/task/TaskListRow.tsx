import { Pin } from 'lucide-react'
import type { ReactNode } from 'react'
import type { ListTask } from './model'
import { useTaskMarker } from './attention'
import { firstLine, taskStatus, type TaskStatus, type TaskTone } from './taskStatus'

// 任务行：挂在群或目录下面的一行。前面是指示点（颜色说状态），中间名字，右边是时间；
// 等你、停了这两种要你动手的，右边改写一个词。整句状态在指示点和右边那格的提示里。
// 群下任务由 GroupSection 把带群主名字的状态句传进来（status），目录下的任务自己算。
export function TaskListRow({ task, zh, selected, open, actions, status }: { task: ListTask; zh: boolean; selected: boolean; open: () => void; actions?: ReactNode; status?: TaskStatus }) {
  const full = task.name || task.goal, title = firstLine(full) || (zh ? '未命名任务' : 'Untitled task')
  const marker = useTaskMarker(task)
  const base = status || taskStatus(task, zh)
  // 没看的新回复（包括停下来要你处理的）：指示点亮成主色实心。
  const tone: TaskTone = base.tone === 'idle' && (marker === 'finished' || marker === 'action' || marker === 'error') ? 'new' : base.tone
  const tail = tone === 'wait' ? (zh ? '等你' : 'Needs you') : tone === 'stop' ? (zh ? '停了' : 'Stopped') : relativeTime(task.updated_at, zh)
  return <div className={`task-list-row is-nested${selected ? ' is-selected' : ''}`} role="listitem">
    <button type="button" className="task-list-select" title={full} aria-current={selected ? 'page' : undefined} onClick={open}>
      <i className={`task-list-dot is-${tone}`} role="img" aria-label={base.text} title={base.text} />
      <span className="task-list-title">{task.pinned && <Pin size={12} aria-label={zh ? '已置顶' : 'Pinned'} />}{title}</span>
      <span className={`task-list-tail is-${tone}`} title={base.text}>{tail}</span>
    </button>
    {actions}
  </div>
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
