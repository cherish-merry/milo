import { useEffect, useId, useState } from 'react'
import { CalendarClock, ChevronRight, Plus, Trash2 } from 'lucide-react'
import type { ReactNode } from 'react'
import { TaskListRow } from './TaskListRow'
import { SidebarFold } from './Sidebar'
import { taskStatus } from './taskStatus'
import type { ListTask } from './model'
import type { TaskWorkspaceDirectory } from './WorkspacePicker'
import { useConfirmation } from '../Confirmation'

const collapsedCount = 5

export type TaskFolder = { id: string; name: string; path: string; tasks: ListTask[]; automation?: boolean; device?: string; placeholder?: boolean; workspace?: TaskWorkspaceDirectory }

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
    const folder = folders.get(id) || { id, path: workspace?.managed ? '' : workspace?.path || '', tasks: [], name: name || (zh ? '未指定目录' : 'No folder'), device, placeholder: !name, workspace: workspace?.managed ? undefined : workspace }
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
// create：在这个目录下开新任务（远端设备上的目录和自动化分组不给）；remove：删掉这个目录下列出的全部任务，返回没删掉的个数。
export function TaskFolderList({ tasks, zh, selectedId, open, actions, create, remove }: { tasks: ListTask[]; zh: boolean; selectedId?: string; open: (task: ListTask) => void; actions: (task: ListTask) => ReactNode; create?: (folder: TaskFolder) => void; remove?: (folder: TaskFolder) => Promise<number> }) {
  const { confirm, confirmation } = useConfirmation()
  const [removing, setRemoving] = useState(''), [notice, setNotice] = useState('')
  async function removeFolder(folder: TaskFolder) {
    if (!remove || removing) return
    const count = folder.tasks.length
    if (!await confirm(zh
      ? `删除「${folder.name}」下的 ${count} 个任务？它们在 Milo 中保存的记录、消息和执行历史将永久删除，无法恢复。磁盘上的文件夹和文件不受影响。`
      : `Delete ${count} ${count === 1 ? 'task' : 'tasks'} under “${folder.name}”? Their Milo-stored records, messages and execution history will be permanently deleted. The folder and files on disk are not affected.`)) return
    setRemoving(folder.id); setNotice('')
    try {
      const left = await remove(folder)
      if (left) setNotice(zh ? `「${folder.name}」有 ${left} 个任务正在执行或暂时无法删除，已保留。` : `${left} ${left === 1 ? 'task' : 'tasks'} under “${folder.name}” ${left === 1 ? 'is' : 'are'} running or unavailable and ${left === 1 ? 'was' : 'were'} kept.`)
    } finally { setRemoving('') }
  }
  const [expanded, setExpanded] = useState<Record<string, boolean>>({})
  const [collapsed, setCollapsed] = useState(savedCollapsedFolders)
  const base = useId()
  const folders = groupTasksByFolder(tasks, zh)
  // 选中的任务换到了收起的目录里时把那个目录展开一次（不然左栏没有当前项）；之后照样能手动收起。
  const selectedFolder = selectedId ? folders.find(folder => folder.tasks.some(task => task.id === selectedId))?.id : undefined
  useEffect(() => { if (selectedFolder) setCollapsed(current => current[selectedFolder] ? persist({ ...current, [selectedFolder]: false }) : current) }, [selectedFolder])
  return <>{confirmation}{notice && <p role="alert" className="task-action-error">{notice}</p>}{folders.map((folder, index) => {
    const shut = !!collapsed[folder.id]
    const all = expanded[folder.id], visible = all ? folder.tasks : folder.tasks.slice(0, collapsedCount)
    const listId = `${base}-${index}`, line = folderLine(folder, zh)
    const hint = folder.automation ? (zh ? `自动化「${folder.name}」生成的任务` : `Tasks from automation “${folder.name}”`) : [folder.device, folder.path || folder.name].filter(Boolean).join(': ')
    const canCreate = !!create && !folder.automation && !folder.device
    const createLabel = zh ? `在「${folder.name}」下新建任务` : `New task in “${folder.name}”`, removeLabel = zh ? `删除「${folder.name}」下的全部任务` : `Delete all tasks under “${folder.name}”`
    return <section className="task-folder" key={folder.id} aria-label={folder.name} aria-busy={removing === folder.id}>
      <div className="task-list-row is-folder">
        <button type="button" className="task-list-select task-folder-toggle" title={hint} aria-expanded={!shut} aria-controls={listId} onClick={() => setCollapsed(current => persist({ ...current, [folder.id]: !shut }))}>
          <b className="task-list-title">{folder.name}</b>
          <span className={`task-list-status ${line.wait ? 'is-wait' : 'is-idle'}`}>
            <i className="task-list-mono" aria-hidden="true">{folder.automation ? <CalendarClock size={10} /> : folderGlyph(folder)}</i>
            <span className="task-list-status-text">{line.text}</span>
          </span>
          <i className="task-list-caret" aria-hidden="true"><ChevronRight size={14} /></i>
        </button>
        {(canCreate || remove) && <span className="task-folder-actions">
          {canCreate && <button type="button" className="task-folder-action" aria-label={createLabel} title={createLabel} onClick={() => create!(folder)}><Plus size={15} aria-hidden="true" /></button>}
          {remove && <button type="button" className="task-folder-action is-danger" aria-label={removeLabel} title={removeLabel} disabled={!!removing} onClick={() => void removeFolder(folder)}><Trash2 size={14} aria-hidden="true" /></button>}
        </span>}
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
