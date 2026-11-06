import { useId, useState } from 'react'
import { CalendarClock, ChevronRight, Folder } from 'lucide-react'
import type { ReactNode } from 'react'
import { TaskListRow } from './TaskListRow'
import type { Task } from './model'

const collapsedCount = 5

export type TaskFolder = { id: string; name: string; path: string; tasks: Task[]; automation?: boolean; device?: string }

// 侧栏按工作目录分组，参考 Codex：目录名作组标题，组内按置顶和最近更新排序，长列表先折叠。
export function groupTasksByFolder(tasks: Task[], zh: boolean): TaskFolder[] {
  const folders = new Map<string, TaskFolder>()
  for (const task of tasks) {
    // 自动化生成的任务按自动化归组，不和手动对话混在一起。
    if (task.automation) {
      const id = `automation:${task.automation.id}`
      const folder = folders.get(id) || { id, path: '', tasks: [], name: task.automation.title, automation: true }
      folder.tasks.push(task)
      folders.set(id, folder)
      continue
    }
    const workspace = task.workspace, device = workspace?.device || ''
    // Milo 为任务在设备上新建的目录每个任务各一个，和本机未指定目录的任务一样按设备归成一组。
    const id = workspace?.managed ? `managed:${device}` : workspace?.id || workspace?.path || ''
    const name = workspace?.managed ? '' : workspace?.name || basename(workspace?.path || '')
    const folder = folders.get(id) || { id, path: workspace?.managed ? '' : workspace?.path || '', tasks: [], name: name || (zh ? '未指定目录' : 'No folder'), device }
    folder.tasks.push(task)
    folders.set(id, folder)
  }
  for (const folder of folders.values()) folder.tasks.sort((a, b) => Number(!!b.pinned) - Number(!!a.pinned) || activity(b) - activity(a))
  return [...folders.values()].sort((a, b) => activity(b.tasks[0]) - activity(a.tasks[0]))
}

export function TaskFolderList({ tasks, zh, selectedId, open, actions }: { tasks: Task[]; zh: boolean; selectedId?: string; open: (task: Task) => void; actions: (task: Task) => ReactNode }) {
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const [collapsed, setCollapsed] = useState(savedCollapsedFolders)
  const base = useId()
  // 折叠整组是常驻选择，刷新后保持；「展开显示」只影响本次会话里的长列表截断。
  function toggleFolder(id: string) {
    setCollapsed(current => {
      const next = { ...current, [id]: !current[id] }
      try { localStorage.setItem(collapsedKey, JSON.stringify(Object.keys(next).filter(key => next[key]))) } catch { /* 无法持久化时仍保留本轮选择。 */ }
      return next
    })
  }
  return <>{groupTasksByFolder(tasks, zh).map((folder, index) => {
    const shut = !!collapsed[folder.id], all = expanded[folder.id], visible = all ? folder.tasks : folder.tasks.slice(0, collapsedCount)
    const listId = `${base}-${index}`
    return <section className="task-folder" key={folder.id} aria-label={folder.name}>
      <h3 className="task-folder-name"><button type="button" className="task-folder-toggle" title={folder.automation ? (zh ? `自动化「${folder.name}」生成的任务` : `Tasks from automation “${folder.name}”`) : [folder.device, folder.path || folder.name].filter(Boolean).join(': ')} aria-expanded={!shut} aria-controls={listId} onClick={() => toggleFolder(folder.id)}><ChevronRight className="task-folder-caret" size={13} aria-hidden="true" />{folder.automation ? <CalendarClock size={14} aria-hidden="true" /> : <Folder size={14} aria-hidden="true" />}<span>{folder.name}</span>{folder.device && <span className="task-folder-device">{folder.device}</span>}</button></h3>
      <div className="task-folder-items" id={listId} hidden={shut}>
        {visible.map(task => <TaskListRow key={task.id} task={task} zh={zh} selected={selectedId === task.id} open={() => open(task)} actions={actions(task)} />)}
        {folder.tasks.length > collapsedCount && <button type="button" className="task-folder-more" aria-expanded={!!all} onClick={() => setExpanded(current => ({ ...current, [folder.id]: !all }))}>{all ? (zh ? '收起' : 'Show less') : (zh ? '展开显示' : 'Show all')}</button>}
      </div>
    </section>
  })}</>
}

const collapsedKey = 'milo.task.folders-collapsed'

function savedCollapsedFolders(): Record<string, boolean> {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(collapsedKey) || '[]')
    return Array.isArray(value) ? Object.fromEntries(value.map(id => [String(id), true])) : {}
  } catch { return {} }
}

function activity(task?: Task) { return task ? Date.parse(task.updated_at || task.created_at || '') || 0 : 0 }
function basename(path: string) { return path.replace(/[\\/]+$/, '').split(/[\\/]/).pop() || '' }
