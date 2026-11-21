import { useEffect, useId, useState } from 'react'
import { CalendarClock, ChevronRight } from 'lucide-react'
import type { ReactNode } from 'react'
import { TaskListRow } from './TaskListRow'
import { SidebarFold } from './Sidebar'
import { taskStatus } from './taskStatus'
import type { ListTask } from './model'

const collapsedCount = 5

export type TaskFolder = { id: string; name: string; path: string; tasks: ListTask[]; automation?: boolean; device?: string; placeholder?: boolean }

// 侧栏按工作目录分组：目录名作行名，组内按置顶和最近更新排序，长列表先折叠。
export function groupTasksByFolder(tasks: ListTask[], zh: boolean): TaskFolder[] {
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
    const folder = folders.get(id) || { id, path: workspace?.managed ? '' : workspace?.path || '', tasks: [], name: name || (zh ? '未指定目录' : 'No folder'), device, placeholder: !name }
    folder.tasks.push(task)
    folders.set(id, folder)
  }
  for (const folder of folders.values()) folder.tasks.sort((a, b) => Number(!!b.pinned) - Number(!!a.pinned) || activity(b) - activity(a))
  return [...folders.values()].sort((a, b) => activity(b.tasks[0]) - activity(a.tasks[0]))
}

// 目录行右边那格，和群行一个规矩：有等你（含停了）或在做（含排队）的写几件（有等你的是琥珀）；否则有做好了没验收的写几个；都没有写几个任务。
// 远端设备写在最前面。
export function folderLine(folder: TaskFolder, zh: boolean): { text: string; wait: boolean } {
  const tones = folder.tasks.map(task => taskStatus(task, zh).tone)
  const wait = tones.filter(tone => tone === 'wait' || tone === 'stop').length
  const run = tones.filter(tone => tone === 'run' || tone === 'queued').length
  const done = tones.filter(tone => tone === 'done').length
  const live = [wait ? (zh ? `${wait} 件等你` : `${wait} for you`) : '', run ? (zh ? `${run} 在做` : `${run} running`) : ''].filter(Boolean)
  const count = zh ? `${folder.tasks.length} 个任务` : `${folder.tasks.length} ${folder.tasks.length === 1 ? 'task' : 'tasks'}`
  const text = live.length ? live.join(' · ') : done ? (zh ? `${done} 个做好了` : `${done} done`) : count
  return { text: [folder.device, text].filter(Boolean).join(' · '), wait: wait > 0 }
}

// 目录名首字做行前面的方块；没有目录名的用一个点。
export function folderGlyph(folder: Pick<TaskFolder, 'name' | 'placeholder'>) { return folder.placeholder ? '·' : Array.from(folder.name.trim())[0] || '·' }

const collapsedKey = 'milo.task.folders-collapsed'

function savedCollapsedFolders(): Record<string, boolean> {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(collapsedKey) || '[]')
    return Array.isArray(value) ? Object.fromEntries(value.map(id => [String(id), true])) : {}
  } catch { return {} }
}

// 收起是常驻选择，刷新后保持。
function persist(next: Record<string, boolean>) {
  try { localStorage.setItem(collapsedKey, JSON.stringify(Object.keys(next).filter(key => next[key]))) } catch { /* 无法持久化时仍保留本轮选择。 */ }
  return next
}

// 目录行和群行是同一种行：点整行展开收起，任务缩进挂在下面。
export function TaskFolderList({ tasks, zh, selectedId, open, actions }: { tasks: ListTask[]; zh: boolean; selectedId?: string; open: (task: ListTask) => void; actions: (task: ListTask) => ReactNode }) {
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const [collapsed, setCollapsed] = useState(savedCollapsedFolders)
  const base = useId()
  const folders = groupTasksByFolder(tasks, zh)
  // 选中的任务换到了收起的目录里时把那个目录展开一次（不然左栏没有当前项）；之后照样能手动收起。
  const selectedFolder = selectedId ? folders.find(folder => folder.tasks.some(task => task.id === selectedId))?.id : undefined
  useEffect(() => { if (selectedFolder) setCollapsed(current => current[selectedFolder] ? persist({ ...current, [selectedFolder]: false }) : current) }, [selectedFolder])
  return <>{folders.map((folder, index) => {
    const shut = !!collapsed[folder.id]
    const all = expanded[folder.id], visible = all ? folder.tasks : folder.tasks.slice(0, collapsedCount)
    const listId = `${base}-${index}`, line = folderLine(folder, zh)
    const hint = folder.automation ? (zh ? `自动化「${folder.name}」生成的任务` : `Tasks from automation “${folder.name}”`) : [folder.device, folder.path || folder.name].filter(Boolean).join(': ')
    return <section className="task-folder" key={folder.id} aria-label={folder.name}>
      <div className="task-list-row is-folder">
        <button type="button" className="task-list-select task-folder-toggle" title={hint} aria-expanded={!shut} aria-controls={listId} onClick={() => setCollapsed(current => persist({ ...current, [folder.id]: !shut }))}>
          <b className="task-list-title">{folder.name}</b>
          <span className={`task-list-status ${line.wait ? 'is-wait' : 'is-idle'}`}>
            <i className="task-list-mono" aria-hidden="true">{folder.automation ? <CalendarClock size={10} /> : folderGlyph(folder)}</i>
            <span className="task-list-status-text">{line.text}</span>
          </span>
          <i className="task-list-caret" aria-hidden="true"><ChevronRight size={14} /></i>
        </button>
      </div>
      {!shut && <div className="task-list-nested" id={listId} role="list">
        {visible.map(task => <TaskListRow key={task.id} task={task} zh={zh} selected={selectedId === task.id} open={() => open(task)} actions={actions(task)} />)}
        {folder.tasks.length > collapsedCount && <SidebarFold label={all ? (zh ? '收起' : 'Show less') : (zh ? '展开显示' : 'Show all')} expanded={!!all} onClick={() => setExpanded(current => ({ ...current, [folder.id]: !all }))} />}
      </div>}
    </section>
  })}</>
}

function activity(task?: ListTask) { return task ? Date.parse(task.updated_at || task.created_at || '') || 0 : 0 }
function basename(path: string) { return path.replace(/[\\/]+$/, '').split(/[\\/]/).pop() || '' }
