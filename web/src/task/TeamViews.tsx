import { createPortal } from 'react-dom'
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { AlertTriangle, Check, ChevronDown, ChevronRight, ImageUp, ListChecks, MoreHorizontal, Pencil, Trash2, X } from 'lucide-react'
import { RuntimeIcon } from '../ui/BrandIcons'
import { PlusIcon as Plus, Group as GroupIcon, FolderIcon as Folder } from '../ui/MiloIcons'
import type { ListTask, MemberState, Task } from './model'
import type { MentionItem } from '../ChatComposer'
import { ageText } from './ComposerTabs'
import { useUnread } from './attention'
import { ModelSelector, fallbackName, type ModelController } from './ModelSelector'
import type { RuntimeController } from './RuntimeSettings'
import { openRuntimeSettings } from './runtimeStatus'
import { WorkspacePicker } from './WorkspacePicker'
import { effortLabel } from './effort'
import { insideArtifactPreview, TaskOutputList } from './TaskArtifacts'
import { MiniFlow } from './DispatchView'
import { roleColors, teamAPI, teamError, type Group, type Role, type RoleBinding, type RoleDraft, type RoleSkill, type TeamController } from './team'
import { taskStatus, type TaskStatus, type TaskTone } from './taskStatus'
import { SidebarFold, SidebarHeading } from './Sidebar'
import { TaskListRow } from './TaskListRow'
import { useConfirmation } from '../Confirmation'
import './team.css'
import './roles.css'

export function RoleAvatar({ glyph, color, image, size = 'sm', label, owner }: { glyph: string; color?: string; image?: string; size?: 'xs' | 'sm' | 'md' | 'lg' | 'xl'; label?: string; owner?: boolean }) {
  const tone = owner ? 'is-owner' : color && /^c[1-6]$/.test(color) ? color : 'is-plain'
  // 用户上传了头像图片时显示图片，字和颜色只作为没有图时的兜底。
  if (image) return <span className={`team-avatar is-${size} is-image`} role={label ? 'img' : undefined} aria-label={label} aria-hidden={label ? undefined : true}><img src={image} alt="" draggable={false} /></span>
  return <span className={`team-avatar is-${size} ${tone}`} role={label ? 'img' : undefined} aria-label={label} aria-hidden={label ? undefined : true}>{glyph}</span>
}

function AvatarStack({ roles, owner, size = 'xs', max = 4 }: { roles: Role[]; owner?: { glyph: string; color?: string; image?: string }; size?: 'xs' | 'sm'; max?: number }) {
  return <span className={`team-stack is-${size}`} aria-hidden="true">{owner && <RoleAvatar glyph={owner.glyph} color={owner.color} image={owner.image} owner={!owner.color} size={size} />}{roles.slice(0, max).map(role => <RoleAvatar key={role.id} glyph={role.avatar.glyph} color={role.avatar.color} image={role.avatar.image} size={size} />)}</span>
}

function Switch({ checked, onChange, label, disabled }: { checked: boolean; onChange: (value: boolean) => void; label: string; disabled?: boolean }) {
  return <button type="button" role="switch" aria-checked={checked} aria-label={label} disabled={disabled} className="team-switch" onClick={event => { event.stopPropagation(); onChange(!checked) }}><i /></button>
}

export function bindingText(binding: RoleBinding, zh: boolean, withEffort = true) {
  return [fallbackName(binding.runtime), binding.model, withEffort && binding.effort ? `${zh ? '推理强度' : 'effort'} ${effortLabel(binding.effort, zh)}` : ''].filter(Boolean).join(' · ')
}

const membersOf = (group: Group, roles: Role[]) => group.members.filter(id => id !== group.owner_role).map(id => roles.find(role => role.id === id)).filter((role): role is Role => !!role)
// 群主也是一个角色；旧群没有记角色时按“主助手”显示。
export function ownerOf(group: Group, roles: Role[], zh: boolean): { name: string; glyph: string; color?: string; image?: string; binding: RoleBinding } {
  // 群主干活用的是角色当前的绑定（每轮开始前 Milo 按它校正任务的运行时），所以这里显示角色的，不显示拉群时复制的那份。
  const role = group.owner_role ? roles.find(item => item.id === group.owner_role) : undefined
  return role ? { name: role.name, glyph: role.avatar.glyph, color: role.avatar.color, image: role.avatar.image, binding: role.binding } : { name: zh ? '主助手' : 'Assistant', glyph: zh ? '主' : 'A', color: 'c1', binding: group.owner }
}

// 对话里替任务说话的是谁：群下的任务是群主；成员的子任务是那个成员。
export function speakerOf(group: Group, task: Pick<Task, 'parent'>, roles: Role[], zh: boolean): { name: string; glyph: string; color?: string; image?: string; binding: RoleBinding } {
  const role = task.parent ? roles.find(item => item.id === task.parent!.role) : undefined
  return role ? { name: role.name, glyph: role.avatar.glyph, color: role.avatar.color, image: role.avatar.image, binding: role.binding } : ownerOf(group, roles, zh)
}

// 工作目录给人看的写法：家目录缩成 ~。
export function homePath(path: string) { return path.replace(/^\/(?:Users|home)\/[^/]+/, '~') }

// 群下任务和成员子任务的页头：面包屑写它在哪个群、哪个任务下；标题是任务名，名字和目标不一样时目标写在下面一行。
// 面包屑：群下任务点群名、成员的子任务点父任务名，都回到群聊里那个任务的话题（openTopic）；父任务页只是中转，不作为落点。
export type SiblingPage = { id: string; name: string; glyph: string; color?: string; member: string }
export function TaskTitle({ group, task, parent, siblings, zh, open, openTopic }: { group: Group; task: Pick<Task, 'id' | 'name' | 'goal' | 'parent'>; parent?: Pick<Task, 'id' | 'name' | 'goal'>; siblings?: SiblingPage[]; zh: boolean; open: (id: string) => void; openTopic?: (chatId: string, taskId: string) => void }) {
  const title = task.name || task.goal
  return <div className="team-header-title">
    {/* 三级：群（回群里的话题）› 父任务（父任务页）› 这一项（用户 11-21：子任务页点父任务直接跳回了群，三级跳转不顺） */}
    <h1><nav className="team-crumbs" aria-label={zh ? '所在位置' : 'Location'}>
      <button type="button" title={zh ? '回到群里的话题' : 'Back to the topic in the group'} onClick={() => { const topicId = task.parent ? task.parent.task_id : task.id; if (group.chat_task && openTopic) openTopic(group.chat_task, topicId); else if (group.chat_task) open(group.chat_task) }}>{group.name}</button>
      <ChevronRight size={14} aria-hidden="true" />
      {task.parent && <><button type="button" title={zh ? '回到任务页' : 'Back to the task'} onClick={() => open(task.parent!.task_id)}>{parent?.name || parent?.goal || (zh ? '任务' : 'Task')}</button><ChevronRight size={14} aria-hidden="true" /></>}
    </nav><span>{title}</span></h1>
    {/* 同一个任务里别的成员做的项：一键切过去看（用户 11-21：打开任务只能看到 D 的，C 的看不到）。 */}
    {siblings && siblings.length > 0
      ? <p className="team-siblings">{zh ? '同一任务里：' : 'Also in this task: '}{siblings.map(item => <button key={item.id} type="button" className="team-chip is-sibling" title={zh ? `看 ${item.member} 做的「${item.name}」` : `${item.member}: ${item.name}`} onClick={() => open(item.id)}><RoleAvatar glyph={item.glyph} color={item.color} size="xs" />{item.member} · {item.name}</button>)}</p>
      : task.goal && task.goal !== title && <p>{task.goal}</p>}
  </div>
}

// 任务此刻的状态句见 taskStatus.ts：左栏、任务板、任务卡、成员列表共用。

export function groupTasks(group: Group, tasks: ListTask[]) {
  return tasks.filter(task => task.group_id === group.id && task.mode !== 'chat' && !task.parent && !task.archived).sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at))
}
// 收起（归档）了的群下任务：任务板底部有入口，可打开、可恢复。
export function foldedGroupTasks(group: Group, tasks: ListTask[]) {
  return tasks.filter(task => task.group_id === group.id && task.mode !== 'chat' && !task.parent && task.archived).sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at))
}

// 一个群下的任务按状态分：等你（含停了）、在做（含没人在做）、做好了（没验收的）；验收过的不算。
type BoardRow = { task: ListTask; status: TaskStatus }
const toneOrder: Record<TaskTone, number> = { wait: 0, stop: 1, run: 2, queued: 2, idle: 3, new: 3, done: 4 }
// 看哪些任务由用户决定：不想再看的在任务板上“收起”（归档），收起的不进药丸、左栏、@ 候选和群主的事实
// （用户 11-21：任务越积越多，用收起代替原来的 7 天时效）。older 只剩空位，保留给以后。
function groupBoard(group: Group, tasks: ListTask[], roles: Role[], zh: boolean) {
  const owner = ownerOf(group, roles, zh)
  const all: BoardRow[] = groupTasks(group, tasks).map(task => ({ task, status: taskStatus(task, zh, owner) })).sort((a, b) => toneOrder[a.status.tone] - toneOrder[b.status.tone])
  const rows = all, older: BoardRow[] = []
  const folded: BoardRow[] = foldedGroupTasks(group, tasks).map(task => ({ task, status: taskStatus(task, zh, owner) }))
  const open = rows.filter(row => !row.task.accepted_now)
  return {
    owner,
    rows,
    older,
    folded,
    wait: open.filter(row => row.status.tone === 'wait' || row.status.tone === 'stop'),
    run: open.filter(row => row.status.tone === 'run' || row.status.tone === 'queued' || row.status.tone === 'idle'),
    done: open.filter(row => row.status.tone === 'done'),
    accepted: rows.filter(row => row.task.accepted_now),
  }
}

function groupLine(group: Group, tasks: ListTask[], roles: Role[], zh: boolean) {
  const board = groupBoard(group, tasks, roles, zh)
  // 左栏一行放不下太多：几件等你、几个在做；都没有就写做好了几个或空闲。
  const parts = [board.wait.length ? (zh ? `${board.wait.length} 条 @你` : `${board.wait.length} @you`) : '', board.run.length ? (zh ? `${board.run.length} 在做` : `${board.run.length} running`) : '']
  const line = parts.filter(Boolean).join(' · ')
  return { text: line || (board.done.length ? (zh ? `${board.done.length} 个做好了` : `${board.done.length} done`) : (zh ? '空闲' : 'Idle')), wait: board.wait.length > 0 }
}

// 打 @ 的候选：先等你和在做的任务，再成员；每项带此刻的状态。
export function groupMentions(group: Group, tasks: ListTask[], roles: Role[], zh: boolean): MentionItem[] {
  const board = groupBoard(group, tasks, roles, zh)
  const items: MentionItem[] = [...board.wait, ...board.run].map(row => ({ id: row.task.id, kind: 'task', name: row.task.name || row.task.goal, status: row.status.text, tone: row.status.tone }))
  for (const role of membersOf(group, roles)) {
    const work = memberWork(role, board.rows)
    const waiting = work.filter(item => item.member.state === 'waiting_user'), running = work.filter(item => item.member.state === 'running' || item.member.state === 'starting')
    items.push({ id: role.id, kind: 'member', name: role.name, icon: <RoleAvatar glyph={role.avatar.glyph} color={role.avatar.color} image={role.avatar.image} size="xs" />, tone: waiting.length ? 'wait' : running.length ? 'run' : 'idle', status: waiting.length ? (zh ? '在等你' : 'needs you') : running.length ? (zh ? `在做「${running[0].task.name || running[0].task.goal}」` : `working on “${running[0].task.name || running[0].task.goal}”`) : work.length > 1 ? (zh ? `在 ${work.length} 个任务里` : `in ${work.length} tasks`) : (zh ? '空闲' : 'idle') })
  }
  return items
}

// 一个成员此刻在这个群的哪些任务里、各自到哪了。做完了的不算在身上（不然 @ 候选和成员列表会写成“在 N 个任务里”，像派不了活）；
// 停了的只在任务还没做好时算，等用户决定重派还是群主接手。
const workOrder: Record<string, number> = { waiting_user: 0, running: 1, starting: 1, failed: 2, stopped: 2, finished: 3 }
function memberWork(role: Role, rows: BoardRow[]) {
  const current = (member: MemberState, task: ListTask) => member.state === 'running' || member.state === 'starting' || member.state === 'waiting_user' || ((member.state === 'failed' || member.state === 'stopped') && task.plan_state !== 'done')
  return rows.flatMap(row => (row.task.members || []).filter(member => member.role === role.id && current(member, row.task)).map(member => ({ task: row.task, member }))).sort((a, b) => (workOrder[a.member.state] ?? 9) - (workOrder[b.member.state] ?? 9))
}
function memberStateText(member: MemberState, zh: boolean) {
  switch (member.state) {
    case 'running': return zh ? `在做${member.steps ? ` ${member.steps.done}/${member.steps.total}` : ''}` : `working${member.steps ? ` ${member.steps.done}/${member.steps.total}` : ''}`
    case 'starting': return zh ? '在接' : 'starting'
    case 'waiting_user': return zh ? '等你' : 'needs you'
    case 'finished': return zh ? '做好了' : 'done'
    case 'failed': case 'stopped': return zh ? '停了' : 'stopped'
    default: return member.state
  }
}

// 左栏上段：所有群集中在这里，不按工作目录分。群行、目录行、任务行是同一种行（sidebar.css）：
// 群行是群名加成员头像和状态句，群下缩进挂着它的任务，和目录下一样：等你的排前面，然后在做、做好了、验收过的；
// 超过 5 个折成「展开显示」。（原先做好了的折成一行“做好了 N 个”，群行第二行已经写了几个做好了，再折一行是重复，去掉了。）
// 群下的任务行落到群聊里它的话题（openTopic）；没有话题入口时才直接开任务页。
const groupCollapsedCount = 5
// recent 是最近 7 天动过的（等你、在做的不论多久都算），older 折在「更早的 N 个」后面。
function groupRows(group: Group, tasks: ListTask[], roles: Role[], zh: boolean): { recent: BoardRow[]; older: BoardRow[] } {
  const board = groupBoard(group, tasks, roles, zh)
  return { recent: [...board.wait, ...board.run, ...board.done, ...board.accepted], older: board.older }
}
// 群聊里有没看的新回复：群名后面亮一个点，和任务行的新回复同一个颜色。
function GroupUnread({ chat, zh }: { chat?: string; zh: boolean }) {
  return useUnread(chat) ? <i className="task-list-dot is-new team-group-unread" role="img" aria-label={zh ? '有新回复' : 'New reply'} title={zh ? '有新回复' : 'New reply'} /> : null
}
export function GroupSection({ team, tasks, zh, selectedId, open, openTopic, create }: { team: TeamController; tasks: ListTask[]; zh: boolean; selectedId?: string; open: (id: string) => void; openTopic?: (chatId: string, taskId: string) => void; create: () => void }) {
  const [shut, setShut] = useState<Record<string, boolean>>({}), [expanded, setExpanded] = useState<Record<string, boolean>>({})
  // 左栏的任务行点了就打开任务（落到干活的那页），不再跳群聊话题（用户 11-20 夜）；openTopic 留给群行。
  // 等你回答的也一样打开任务（用户 11-30：点击应该是打开任务，而不是展开话题）。
  // 群行上的「删除」：和群成员面板里的「解散」是同一件事（群聊、群下任务、成员子任务连同产出一起删，不可恢复），先确认；正开着这个群里的页面就回到新建页。
  const { confirm, confirmation } = useConfirmation()
  const [removing, setRemoving] = useState(''), [removeError, setRemoveError] = useState('')
  async function removeGroup(group: Group) {
    if (removing) return
    const count = tasks.filter(task => task.group_id === group.id && task.mode !== 'chat' && !task.parent).length
    if (!await confirm(zh
      ? `删除群「${group.name}」？群聊${count ? `和群里的 ${count} 个任务` : ''}连同成员的子任务、产出会一起永久删除，无法恢复。角色和磁盘上的工作目录不受影响。`
      : `Delete group “${group.name}”? The group chat${count ? ` and its ${count} ${count === 1 ? 'task' : 'tasks'}` : ''}, member subtasks and outputs will be permanently deleted. Roles and the working folder on disk are not affected.`)) return
    setRemoving(group.id); setRemoveError('')
    const inside = !!selectedId && (selectedId === group.chat_task || tasks.find(task => task.id === selectedId)?.group_id === group.id)
    try { await teamAPI.deleteGroup(group.id); await team.refresh(); if (inside) open('') }
    catch (e) { setRemoveError(teamError(e)) } finally { setRemoving('') }
  }
  const row = (item: BoardRow, _chatId?: string) => <TaskListRow key={item.task.id} task={item.task} zh={zh} status={item.status} selected={selectedId === item.task.id} open={() => open(item.task.id)} />
  // 选中的任务换到了收起的群里、或藏在「展开显示」后面时，把那个群展开一次（不然左栏没有当前项）；之后照样能手动收起。
  const selectedTask = selectedId ? tasks.find(task => task.id === selectedId) : undefined
  const selectedGroup = selectedTask && selectedTask.mode !== 'chat' && !selectedTask.parent ? selectedTask.group_id : undefined
  const hiddenIn = selectedGroup && selectedId ? team.groups.find(group => { if (group.id !== selectedGroup) return false; const { recent, older } = groupRows(group, tasks, team.roles, zh); return [...recent.slice(groupCollapsedCount), ...older].some(item => item.task.id === selectedId) })?.id : undefined
  useEffect(() => { if (selectedGroup) setShut(current => current[selectedGroup] ? { ...current, [selectedGroup]: false } : current) }, [selectedGroup])
  useEffect(() => { if (hiddenIn) setExpanded(current => current[hiddenIn] ? current : { ...current, [hiddenIn]: true }) }, [hiddenIn])
  return <section className="sidebar-section team-groups" aria-label={zh ? '群' : 'Groups'}>
    <SidebarHeading title={zh ? '群' : 'Groups'} action={{ label: zh ? '拉一个群' : 'New group', icon: <Plus size={14} />, onClick: create }} />
    {confirmation}{removeError && <p role="alert" className="task-action-error">{removeError}</p>}
    {team.loaded && !team.groups.length && <button type="button" className="task-nav-entry is-ghost" onClick={create}><GroupIcon size={18} aria-hidden="true" />{zh ? '拉一个群' : 'New group'}</button>}
    {team.groups.map(group => {
      const { recent: rows, older } = groupRows(group, tasks, team.roles, zh), selected = selectedId === group.chat_task, closed = !!shut[group.id]
      const all = !!expanded[group.id], visible = all ? [...rows, ...older] : rows.slice(0, groupCollapsedCount)
      const foldLabel = all ? (zh ? '收起' : 'Show less') : older.length ? (zh ? `更早的 ${older.length} 个` : `${older.length} older`) : (zh ? '展开显示' : 'Show all')
      const line = groupLine(group, tasks, team.roles, zh), listId = `group-tasks-${group.id}`
      return <div className="team-group" key={group.id} aria-busy={removing === group.id}>
        <div className={`task-list-row is-group${selected ? ' is-selected' : ''}`}>
          {/* 点整行：不在这个群里时开群聊并展开；已经在群里时再点就切换收起 / 展开（和目录行一样）。右边的箭头任何时候都只管收起 / 展开。 */}
          <button type="button" className="task-list-select" aria-current={selected ? 'page' : undefined} title={group.name} onClick={() => {
            if (selected || !group.chat_task) setShut(value => ({ ...value, [group.id]: !closed }))
            else { open(group.chat_task); if (closed) setShut(value => ({ ...value, [group.id]: false })) }
          }}>
            <b className="task-list-title">{group.name}<GroupUnread chat={group.chat_task} zh={zh} /></b>
            <span className={`task-list-status ${line.wait ? 'is-wait' : 'is-idle'}`}><AvatarStack roles={membersOf(group, team.roles)} owner={ownerOf(group, team.roles, zh)} /><span className="task-list-status-text">{line.text}</span></span>
          </button>
          <span className="task-folder-actions"><button type="button" className="task-folder-action is-danger" aria-label={zh ? `删除群「${group.name}」` : `Delete group “${group.name}”`} title={zh ? `删除群「${group.name}」` : `Delete group “${group.name}”`} disabled={!!removing} onClick={() => void removeGroup(group)}><Trash2 size={14} aria-hidden="true" /></button></span>
          {(rows.length > 0 || older.length > 0) && <button type="button" className="task-list-action" aria-expanded={!closed} aria-controls={listId} aria-label={closed ? (zh ? '展开任务' : 'Show tasks') : (zh ? '收起任务' : 'Hide tasks')} title={closed ? (zh ? '展开任务' : 'Show tasks') : (zh ? '收起任务' : 'Hide tasks')} onClick={() => setShut(value => ({ ...value, [group.id]: !closed }))}><ChevronRight size={14} aria-hidden="true" /></button>}
        </div>
        {!closed && (rows.length > 0 || older.length > 0) && <div className="task-list-nested" id={listId} role="list" aria-label={zh ? `「${group.name}」下的任务` : `Tasks in ${group.name}`}>
          {visible.map(item => row(item, group.chat_task))}
          {(rows.length > groupCollapsedCount || older.length > 0) && <SidebarFold label={foldLabel} expanded={all} onClick={() => setExpanded(value => ({ ...value, [group.id]: !all }))} />}
        </div>}
      </div>
    })}
  </section>
}

// 群聊和群下任务的页头：群名，第二行工作目录和群主；右侧一颗汇总药丸（点开是任务板），最右成员药丸。
export function GroupHeader({ group, team, tasks, zh, open, openTopic, chat, fold, unfold, remove }: { group: Group; team: TeamController; tasks: ListTask[]; zh: boolean; open: (id: string) => void; openTopic?: (chatId: string, taskId: string) => void; fold?: (taskId: string) => void; unfold?: (taskId: string) => void; remove?: (taskId: string, name: string) => Promise<void>; chat: boolean }) {
  return <>
    {chat && <div className="team-header-title is-group"><h1>{group.name}</h1></div>}
    {chat && <GroupFolders group={group} team={team} zh={zh} />}
    <GroupMembers group={group} team={team} tasks={tasks} zh={zh} open={open} />
  </>
}

// 目录药丸：群不绑定工作目录，在这里添加、移除群里要用的目录；群聊、群下任务和成员都能读写这些目录。
export function GroupFolders({ group, team, zh }: { group: Group; team: TeamController; zh: boolean }) {
  const [open, setOpen] = useState(false), [busy, setBusy] = useState(false), [error, setError] = useState('')
  const root = useRef<HTMLDivElement>(null)
  const folders = group.folders || []
  useEffect(() => {
    if (!open) { setError(''); return }
    // 添加目录的弹层也在 root 里：在里面点不算点外面。
    const onDown = (event: MouseEvent) => { if (!root.current?.contains(event.target as Node)) setOpen(false) }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') setOpen(false) }
    window.addEventListener('mousedown', onDown); window.addEventListener('keydown', onKey)
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey) }
  }, [open])
  async function save(next: string[]) {
    setBusy(true); setError('')
    try { await teamAPI.updateGroup(group.id, { folders: next }); await team.refresh() } catch (e) { setError(teamError(e)) } finally { setBusy(false) }
  }
  return <div className="team-members team-folders" ref={root}>
    <button type="button" className="team-members-pill team-folders-pill" aria-expanded={open} aria-haspopup="dialog" aria-label={zh ? `目录 ${folders.length} 个` : `${folders.length} folders`} onClick={() => setOpen(!open)}>
      <Folder size={16} aria-hidden="true" /><span>{folders.length ? folders.length : (zh ? '目录' : 'Folders')}</span><ChevronDown size={14} aria-hidden="true" />
    </button>
    {open && <div className="team-members-menu team-folders-menu" role="dialog" aria-label={zh ? '目录' : 'Folders'}>
      {group.workspace?.path && <div className="team-members-item"><i className="team-folders-icon" aria-hidden="true"><Folder size={16} /></i><span><b>{group.workspace.name || homePath(group.workspace.path)}<em>{zh ? '建群时选的' : 'Original'}</em></b><small title={group.workspace.path}>{homePath(group.workspace.path)}</small></span></div>}
      {folders.map(folder => <div key={folder.id} className="team-members-item is-member"><i className="team-folders-icon" aria-hidden="true"><Folder size={16} /></i><span><b>{folder.name}</b><small title={folder.path}>{homePath(folder.path)}</small></span>
        <button type="button" className="team-icon-button is-small team-members-remove" disabled={busy} aria-label={zh ? `移除目录 ${folder.name}` : `Remove ${folder.name}`} title={zh ? '移除' : 'Remove'} onClick={() => void save(folders.filter(item => item.id !== folder.id).map(item => item.id))}><X size={13} /></button>
      </div>)}
      {!folders.length && !group.workspace?.path && <p className="team-muted team-folders-empty">{zh ? '还没有添加目录' : 'No folders yet'}</p>}
      <div className="team-members-foot"><WorkspacePicker label={zh ? '添加目录' : 'Add folder'} choose={value => { if (value && !folders.some(item => item.id === value.id)) void save([...folders.map(item => item.id), value.id]) }} locked={false} disabled={busy} zh={zh} /></div>
      {error && <p className="team-error" role="alert">{error}</p>}
    </div>}
  </div>
}

// 汇总药丸和任务板：几个在做、几个等你、几个待验收；点开三段“等你 / 在做 / 做好了”，每行是名字、此刻在做什么或等什么、谁、多久了。
// 验收通过的从板上消失。
// 任务板的行落到群聊里那个任务的话题（openTopic），没有时开任务页。
export function GroupBoard({ group, team, tasks, zh, open: openTask, openTopic, fold, unfold, remove, inline, current }: { inline?: boolean; current?: string; group: Group; team: TeamController; tasks: ListTask[]; zh: boolean; open: (id: string) => void; openTopic?: (taskId: string) => void; fold?: (taskId: string) => void; unfold?: (taskId: string) => void; remove?: (taskId: string, name: string) => Promise<void> }) {
  const [open, setOpen] = useState(false), [more, setMore] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) { setMore(false); return }
    const onDown = (event: MouseEvent) => { if (!root.current?.contains(event.target as Node)) setOpen(false) }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') setOpen(false) }
    window.addEventListener('mousedown', onDown); window.addEventListener('keydown', onKey)
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey) }
  }, [open])
  // 药丸和三段只算最近 7 天的；更早的折在底下一行“更早的 N 个”，点开才列。
  const board = groupBoard(group, tasks, team.roles, zh)
  const total = board.wait.length + board.run.length + board.done.length
  const [foldedOpen, setFoldedOpen] = useState(false)
  // 收起的任务可以彻底删掉（用户 12-08：群里的任务越积越多，直接删、不进回收区）：连同成员做的部分和结果一起删，不可恢复，所以先确认。
  const { confirm, confirmation } = useConfirmation()
  const [removing, setRemoving] = useState(false), [removeError, setRemoveError] = useState('')
  async function removeTasks(list: ListTask[]) {
    if (!remove || removing || !list.length) return
    const title = list[0].name || list[0].goal
    const live = list.length === 1 && ['running', 'queued'].includes(list[0].status)
    if (!await confirm(zh
      ? `${list.length > 1 ? `删除收起的 ${list.length} 个任务` : `删除「${title}」`}？${live ? '它还在做，会先停下它和成员，' : ''}对话、成员做的部分和结果会一起永久删除，无法恢复。项目里改过的文件不受影响。`
      : `${list.length > 1 ? `Delete ${list.length} folded tasks` : `Delete “${title}”`}? The conversation, the members’ work and the results will be permanently deleted. Files changed in your project are not affected.`)) return
    setRemoving(true); setRemoveError('')
    let left = 0
    for (const item of list) { try { await remove(item.id, item.name || item.goal) } catch { left++ } }
    if (left) setRemoveError(zh ? `有 ${left} 个没删掉，稍后再试一次。` : `${left} could not be deleted. Try again in a moment.`)
    setRemoving(false)
  }
  if (!inline && !total && !board.older.length && !board.folded.length) return confirmation
  const counts = [{ tone: 'run', n: board.run.length, label: zh ? '在做' : 'running' }, { tone: 'wait', n: board.wait.length, label: zh ? '@你' : '@you' }, { tone: 'done', n: board.done.length, label: zh ? '做好了' : 'done' }].filter(item => item.n > 0)
  // 做好了的任务由用户“收起”（归档）：收起后不再出现在药丸、左栏和群主的事实里，代替原来的 7 天时效（用户 11-21：任务越积越多）。
  const foldable = (tone: TaskTone) => !!fold && tone === 'done'
  const section = (title: string, rows: BoardRow[], tone: TaskTone) => rows.length > 0 && <div className={`team-board-section is-${tone}`}>
    <h3>{title}<small>{rows.length}</small>{foldable(tone) && rows.length > 1 && <button type="button" className="team-board-fold-all" onClick={() => { for (const row of rows) fold!(row.task.id) }}>{zh ? '全部收起' : 'Fold all'}</button>}</h3>
    {rows.map(({ task, status }) => {
      const outputs = (task.outputs || []).filter(output => output.status !== 'missing').length
      return <div key={task.id} className="team-board-item" data-topic={task.id}>
        <button type="button" className={`team-board-row is-${status.tone}${current === task.id ? ' is-current' : ''}`} aria-current={current === task.id ? 'true' : undefined} onClick={() => { setOpen(false); (openTopic || openTask)(task.id) }}>
          <i aria-hidden="true" />
          <span className="team-board-text"><b>{task.name || task.goal}</b><small>{status.text}</small></span>
          {status.tone === 'done' && outputs > 0 ? <span className="team-result-chip">{zh ? `结果 ${outputs}` : `Results ${outputs}`}</span> : status.who ? <span className="team-board-who"><RoleAvatar glyph={status.who.glyph || [...status.who.name][0] || '?'} color={status.who.color} owner={!status.who.color} size="xs" />{status.who.name}</span> : null}
          <small className="team-board-age">{ageText(task.updated_at, zh)}</small>
          <ChevronRight size={14} aria-hidden="true" />
        </button>
        {foldable(tone) && <button type="button" className="team-board-fold" title={zh ? '收起：不再出现在这里和群主的事实里，归档里还能找到' : 'Fold: hide from here and from the owner; still in the archive'} aria-label={zh ? `收起「${task.name || task.goal}」` : `Fold “${task.name || task.goal}”`} onClick={() => fold!(task.id)}>{zh ? '收起' : 'Fold'}</button>}
      </div>
    })}
  </div>
  const cards = (title: string, rows: BoardRow[], tone: TaskTone) => rows.length > 0 && <div className={`team-cards-section is-${tone}`}>
    <h3>{title}<small>{rows.length}</small>{foldable(tone) && rows.length > 1 && <button type="button" className="team-board-fold-all" onClick={() => { for (const row of rows) fold!(row.task.id) }}>{zh ? '全部收起' : 'Fold all'}</button>}</h3>
    <div className="team-cards">{rows.map(({ task, status }) => <BoardCard key={task.id} task={task} status={status} owner={board.owner} roles={team.roles} zh={zh} open={() => (openTopic || openTask)(task.id)} fold={foldable(status.tone) ? () => fold!(task.id) : undefined} remove={remove ? () => void removeTasks([task]) : undefined} />)}</div>
  </div>
  const lists = <>
      {(inline ? cards : section)(inline ? (zh ? '等你' : 'Needs you') : (zh ? '@你' : '@you'), board.wait, 'wait')}
      {(inline ? cards : section)(zh ? '在做' : 'Running', board.run, 'run')}
      {(inline ? cards : section)(zh ? '做好了' : 'Done', board.done, 'done')}
      {board.older.length > 0 && (more ? section(zh ? '更早的' : 'Older', board.older, 'idle') : <button type="button" className="team-board-more" onClick={() => setMore(true)}>{zh ? `更早的 ${board.older.length} 个 ›` : `${board.older.length} older ›`}</button>)}
      {board.folded.length > 0 && (foldedOpen
        ? <div className="team-board-section is-idle team-board-folded">
          <h3>{zh ? '收起的' : 'Folded'}<small>{board.folded.length}</small><button type="button" className="team-board-fold-all" onClick={() => setFoldedOpen(false)}>{zh ? '藏起来' : 'Hide'}</button>{remove && board.folded.length > 1 && <button type="button" className="team-board-fold-all is-delete" disabled={removing} onClick={() => void removeTasks(board.folded.map(row => row.task))}>{zh ? '全部删除' : 'Delete all'}</button>}</h3>
          {board.folded.map(({ task }) => <div key={task.id} className="team-board-item">
            <button type="button" className="team-board-row is-idle" onClick={() => { setOpen(false); openTask(task.id) }}><i aria-hidden="true" /><span className="team-board-text"><b>{task.name || task.goal}</b><small>{zh ? '已收起 · 点开看任务' : 'Folded · open the task'}</small></span><small className="team-board-age">{ageText(task.updated_at, zh)}</small><ChevronRight size={14} aria-hidden="true" /></button>
            {(unfold || remove) && <span className="team-board-acts">
              {unfold && <button type="button" className="team-board-fold is-unfold" title={zh ? '恢复：重新出现在任务板和群主的事实里' : 'Restore to the board'} aria-label={zh ? `恢复「${task.name || task.goal}」` : `Restore “${task.name || task.goal}”`} onClick={() => unfold(task.id)}>{zh ? '恢复' : 'Restore'}</button>}
              {remove && <button type="button" className="team-board-fold is-delete" disabled={removing} title={zh ? '删除：永久删掉，无法恢复' : 'Delete permanently'} aria-label={zh ? `删除「${task.name || task.goal}」` : `Delete “${task.name || task.goal}”`} onClick={() => void removeTasks([task])}>{zh ? '删除' : 'Delete'}</button>}
            </span>}
          </div>)}
        </div>
        : <button type="button" className="team-board-more" onClick={() => setFoldedOpen(true)}>{zh ? `收起的 ${board.folded.length} 个 ›` : `${board.folded.length} folded ›`}</button>)}
      {removeError && <p className="team-board-error" role="alert"><AlertTriangle size={14} aria-hidden="true" />{removeError}</p>}
  </>
  // 群页的主体就是这块任务板（用户 12-09：群页照原型改成任务板，一句话直接成任务）；点一行在右侧滑出这件任务。
  if (inline) return <div className="team-page">
    {!total && !board.folded.length && <p className="team-page-empty">{zh ? '还没有任务。在下面说一句想做的事。' : 'No tasks yet. Say what you need below.'}</p>}
    {lists}
    {confirmation}
  </div>
  return <div className="team-board" ref={root}>
    <button type="button" className={`team-board-pill ${board.wait.length ? 'is-wait' : ''}`} aria-expanded={open} aria-haspopup="dialog" aria-label={zh ? '任务板' : 'Task board'} onClick={() => setOpen(!open)}>
      {counts.map(item => <span key={item.tone} className={`is-${item.tone}`}><i aria-hidden="true" /><b>{item.n}</b>{item.label}</span>)}<ChevronDown size={14} aria-hidden="true" />
    </button>
    {open && <div className="team-board-menu" role="dialog" aria-label={zh ? '任务板' : 'Task board'}>
      {lists}
      <p className="team-board-foot">{zh ? '点一行到群聊里它的话题。' : 'Each row jumps to its topic in the group chat.'}</p>
    </div>}
    {confirmation}
  </div>
}


// 群页的一张任务卡片：和任务页的分配图同一套样式（用户 12-09：群页风格要和任务页一致）。
// 点卡片进任务页；「结果」弹出文件，点开就预览；右上角「⋯」收起、删除（在做的也能删，先停下再删）。
function BoardCard({ task, status, owner, roles, zh, open, fold, remove }: { task: ListTask; status: TaskStatus; owner: { name: string; glyph: string; color?: string; image?: string }; roles: Role[]; zh: boolean; open: () => void; fold?: () => void; remove?: () => void }) {
  const [menu, setMenu] = useState(false), [results, setResults] = useState<{ top?: number; bottom?: number; right: number }>()
  const root = useRef<HTMLDivElement>(null), pop = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!menu && !results) return
    const onDown = (event: MouseEvent) => { if (!root.current?.contains(event.target as Node) && !pop.current?.contains(event.target as Node) && !insideArtifactPreview(event.target)) { setMenu(false); setResults(undefined) } }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape' && !document.querySelector('.fp-backdrop')) { setMenu(false); setResults(undefined) } }
    window.addEventListener('mousedown', onDown); window.addEventListener('keydown', onKey)
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey) }
  }, [menu, results])
  const outputs = (task.outputs || []).filter(output => output.status !== 'missing')
  const live = ['running', 'queued'].includes(task.status)
  const tone = status.tone === 'stop' ? 'wait' : status.tone
  return <div className={`team-card is-${tone}`} ref={root}>
    <div className="team-card-main" role="link" tabIndex={0} onClick={open} onKeyDown={event => { if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); open() } }}>
      <div className="team-card-top"><i aria-hidden="true" /><b>{task.name || task.goal}</b></div>
      <p className="team-card-sub">{status.text}</p>
      <MiniFlow task={task} roles={roles} lead={owner} zh={zh} />
    </div>
    <div className="team-card-foot">
      {outputs.length > 0 && <button type="button" className="team-result-chip" aria-expanded={!!results} onClick={event => { setMenu(false); if (results) { setResults(undefined); return } const r = event.currentTarget.getBoundingClientRect(); const below = window.innerHeight - r.bottom > 240; setResults(below ? { top: r.bottom + 8, right: window.innerWidth - r.right } : { bottom: window.innerHeight - r.top + 8, right: window.innerWidth - r.right }) }}>{zh ? `结果 ${outputs.length}` : `Results ${outputs.length}`}</button>}
      <span className="team-card-age">{ageText(task.updated_at, zh)}</span>
    </div>
    {(fold || remove) && <button type="button" className="team-card-more" aria-label={zh ? `「${task.name || task.goal}」的更多操作` : `More for “${task.name || task.goal}”`} aria-haspopup="menu" aria-expanded={menu} onClick={() => { setResults(undefined); setMenu(!menu) }}><MoreHorizontal size={16} aria-hidden="true" /></button>}
    {menu && <div className="team-card-menu" role="menu">
      {fold && <button type="button" role="menuitem" onClick={() => { setMenu(false); fold() }}>{zh ? '收起' : 'Fold'}</button>}
      {remove && <button type="button" role="menuitem" className="is-delete" onClick={() => { setMenu(false); remove() }}><Trash2 size={14} aria-hidden="true" />{live ? (zh ? '停下并删除' : 'Stop and delete') : (zh ? '删除' : 'Delete')}</button>}
    </div>}
    {results && createPortal(<div ref={pop} className="team-card-results" style={results} role="dialog" aria-label={zh ? '结果' : 'Results'}><TaskOutputList task={task} outputs={outputs} zh={zh} /></div>, document.body)}
  </div>
}

// 成员药丸：头像叠放和人数，点开是成员列表（群主和它手上几个任务、每个角色的绑定和它在哪几个任务里各做到哪、你），底部添加成员。
export function GroupMembers({ group, team, tasks, zh, open: openTask }: { group: Group; team: TeamController; tasks: ListTask[]; zh: boolean; open: (id: string) => void }) {
  const [open, setOpen] = useState(false), [adding, setAdding] = useState(false), [error, setError] = useState('')
  const [dissolving, setDissolving] = useState(false), [busy, setBusy] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) { setDissolving(false); return }
    const onDown = (event: MouseEvent) => { if (!root.current?.contains(event.target as Node)) { setOpen(false); setAdding(false) } }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') { setOpen(false); setAdding(false) } }
    window.addEventListener('mousedown', onDown); window.addEventListener('keydown', onKey)
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey) }
  }, [open])
  // 解散 = 删数据：群聊、群下任务、成员子任务连同产出一起删掉，不可恢复（用户自选的工作目录不动）。两步确认，和删角色一样；删完离开这个群。
  async function dissolve() {
    setBusy(true); setError('')
    try { await teamAPI.deleteGroup(group.id); await team.refresh(); setOpen(false); openTask('') } catch (e) { setError(teamError(e)) } finally { setBusy(false) }
  }
  const members = membersOf(group, team.roles), owner = ownerOf(group, team.roles, zh)
  const others = team.roles.filter(role => role.enabled && !group.members.includes(role.id) && role.id !== group.owner_role)
  const board = groupBoard(group, tasks, team.roles, zh)
  const inHand = board.wait.length + board.run.length
  async function change(next: string[]) {
    setError('')
    try { await teamAPI.updateGroup(group.id, { members: next }); await team.refresh() } catch (e) { setError(teamError(e)) }
  }
  function doing(role: Role) {
    const work = memberWork(role, board.rows)
    const waiting = work.filter(item => item.member.state === 'waiting_user'), running = work.filter(item => item.member.state === 'running' || item.member.state === 'starting')
    const detail = work.map(item => `「${item.task.name || item.task.goal}」${memberStateText(item.member, zh)}`).join(zh ? '、' : ', ')
    // 点状态直接到这个成员自己的页面（它的子任务），不是落到父任务再挑一个（用户 11-21：只能看到 D 的，C 的看不到）。
    const page = (item: { task: ListTask; member: MemberState } | undefined) => item ? item.member.task_id || item.task.id : ''
    if (role.unavailable) return { text: zh ? '暂时派不了' : 'Unavailable', tone: 'wait', task: '', detail }
    if (waiting.length) return { text: zh ? (waiting.length > 1 ? `${waiting.length} 件等你` : '等你') : `${waiting.length} for you`, tone: 'wait', task: page(waiting[0]), detail }
    if (running.length) return { text: zh ? '在做' : 'Working', tone: 'run', task: page(running[0]), detail }
    return { text: zh ? '空闲' : 'Idle', tone: 'idle', task: page(work[0]), detail }
  }
  return <div className="team-members" ref={root}>
    <button type="button" className="team-members-pill" aria-expanded={open} aria-haspopup="dialog" aria-label={zh ? `成员 ${members.length + 2} 位` : `${members.length + 2} members`} onClick={() => setOpen(!open)}>
      <AvatarStack roles={members} owner={owner} size="sm" /><span>{members.length + 2}</span><ChevronDown size={14} aria-hidden="true" />
    </button>
    {open && <div className="team-members-menu" role="dialog" aria-label={zh ? '成员' : 'Members'}>
      <div className="team-members-item"><RoleAvatar glyph={owner.glyph} color={owner.color} owner={!owner.color} size="md" /><span><b>{owner.name}<em>{zh ? '群主' : 'Owner'}</em></b><small>{[bindingText(owner.binding, zh, false), inHand ? (zh ? `${inHand} 个任务在它手上` : `${inHand} tasks in hand`) : ''].filter(Boolean).join(' · ')}</small></span><span className="team-members-state">{zh ? '在线' : 'Online'}</span></div>
      {members.map(role => {
        const state = doing(role)
        return <div key={role.id} className="team-members-item is-member"><RoleAvatar glyph={role.avatar.glyph} color={role.avatar.color} image={role.avatar.image} size="md" /><span><b>{role.name}</b><small>{bindingText(role.binding, zh, false)}</small>{state.detail && <small className="team-members-work">{state.detail}</small>}</span>
          {state.task ? <button type="button" className={`team-members-state is-${state.tone}`} onClick={() => { setOpen(false); openTask(state.task) }}>{state.text}</button> : <span className={`team-members-state is-${state.tone}`}>{state.text}</span>}
          <button type="button" className="team-icon-button is-small team-members-remove" aria-label={zh ? `把 ${role.name} 移出群` : `Remove ${role.name}`} title={zh ? '移出群' : 'Remove'} onClick={() => void change(group.members.filter(id => id !== role.id))}><X size={13} /></button>
        </div>
      })}
      <div className="team-members-item"><RoleAvatar glyph={zh ? '你' : 'Me'} size="md" /><span><b>{zh ? '你' : 'You'}</b><small>{zh ? '这台电脑' : 'This computer'}{group.workspace?.path ? ` · ${homePath(group.workspace.path)}` : ''}</small></span></div>
      <div className="team-members-foot">
        {adding ? (others.length ? <div className="team-members-add">{others.map(role => <button type="button" key={role.id} className="team-chip" onClick={() => { setAdding(false); void change([...group.members, role.id]) }}><RoleAvatar glyph={role.avatar.glyph} color={role.avatar.color} image={role.avatar.image} size="xs" />{role.name}</button>)}</div> : <p className="team-muted">{zh ? '所有角色都在群里了。去左栏「角色」页再建一个。' : 'Every role is already here. Create another on the Roles page.'}</p>)
          : <button type="button" className="team-link" onClick={() => setAdding(true)}><Plus size={14} aria-hidden="true" />{zh ? '添加成员' : 'Add member'}<small>{zh ? '角色' : 'Roles'}</small></button>}
      </div>
      <div className="team-members-foot">
        {dissolving
          ? <button type="button" className="team-link is-danger is-confirm" disabled={busy} onClick={() => void dissolve()}>{zh ? `确认解散${inHand ? `（还有 ${inHand} 个任务在做或等你）` : ''}：群聊、任务和产出全部删除，不可恢复` : `Dissolve${inHand ? ` (${inHand} tasks still active)` : ''}: deletes the chat, its tasks and outputs for good`}</button>
          : <button type="button" className="team-link is-danger" onClick={() => setDissolving(true)}>{zh ? '解散群' : 'Dissolve group'}</button>}
      </div>
      {error && <p className="team-error" role="alert">{error}</p>}
    </div>}
  </div>
}

// 群聊里群主开任务的卡片，四种状态：在做（成员和进度）、等你（谁、等什么）、做好了（结果数）、停了（原因）。
// 操作不在卡上。做话题的根（inTopic）时点卡片在右侧滑出 / 收回这个话题的完整对话（onMain），不放结果弹层，文件在“做好了”那条回复上直接打开；
// 只有旧对话里没有话题的卡才点开任务页、用「结果 N」展开。
export function GroupTaskCard({ id, title, tasks, team, zh, open, inTopic, onMain, expanded }: { id: string; title: string; tasks: ListTask[]; team: TeamController; zh: boolean; open?: (id: string) => void; inTopic?: boolean; onMain?: () => void; expanded?: boolean }) {
  const task = tasks.find(item => item.id === id)
  const plan = task?.plan || []
  const roles = [...new Set(plan.map(node => node.delegate?.role).filter(Boolean) as string[])].map(roleID => team.roles.find(role => role.id === roleID)?.name).filter(Boolean)
  const group = task?.group_id ? team.groups.find(item => item.id === task.group_id) : undefined
  const status = task ? taskStatus(task, zh, group ? ownerOf(group, team.roles, zh) : undefined) : { text: '', tone: 'idle' as const }
  const outputs = (task?.outputs || []).filter(output => output.status !== 'missing')
  const meta = [zh ? '任务' : 'Task', plan.length ? (zh ? `${plan.length} 项` : `${plan.length} items`) : '', roles.length ? (zh ? `${roles.join('、')}参与` : `with ${roles.join(', ')}`) : ''].filter(Boolean).join(' · ')
  const [showResults, setShowResults] = useState(false)
  const root = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!showResults) return
    const onDown = (event: MouseEvent) => { if (!root.current?.contains(event.target as Node) && !insideArtifactPreview(event.target)) setShowResults(false) }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') setShowResults(false) }
    window.addEventListener('mousedown', onDown); window.addEventListener('keydown', onKey)
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey) }
  }, [showResults])
  return <div className={`team-task-card is-${status.tone}${showResults ? ' is-open' : ''}${onMain && expanded ? ' is-selected' : ''}`} ref={root}>
    <button type="button" className="team-task-card-main" aria-expanded={onMain ? !!expanded : undefined} title={onMain ? (expanded ? (zh ? '收起对话' : 'Hide conversation') : (zh ? '看全部对话' : 'See the conversation')) : undefined} onClick={() => onMain ? onMain() : open?.(id)}>
      <span className="team-task-card-icon" aria-hidden="true"><ListChecks size={16} /></span>
      <span className="team-task-card-text"><b>{task?.name || title}</b><small>{status.tone === 'idle' && !status.text.includes('/') ? meta : status.text}</small></span>
    </button>
    {!inTopic && outputs.length > 0 && task && <button type="button" className="team-result-chip" aria-expanded={showResults} onClick={() => setShowResults(!showResults)}>{zh ? `结果 ${outputs.length}` : `Results ${outputs.length}`}</button>}
    <button type="button" className="team-task-card-open" onClick={() => open?.(id)}>{zh ? '打开任务' : 'Open task'}<ChevronRight size={14} aria-hidden="true" /></button>
    {showResults && task && <div className="team-task-card-results" role="dialog" aria-label={zh ? '交付物' : 'Deliverables'}><TaskOutputList task={task} outputs={outputs} zh={zh} /></div>}
  </div>
}

// 拉群：群名、工作目录、谁当群主（一个角色）、再拉哪些角色进来（成员是可删的小标签）。
export function CreateGroupDialog({ team, zh, close, created, openRoles }: { team: TeamController; zh: boolean; close: () => void; created: (group: Group) => void; openRoles?: () => void }) {
  const enabled = team.roles.filter(role => role.enabled)
  // 群主只默认选能用的角色（用户 11-27：一个运行时都不可用时不该默认选上绑着 Claude Code 的主助手）；都用不了时不选，提示先接运行时。
  const usable = enabled.filter(role => !role.unavailable)
  const [name, setName] = useState('')
  const [owner, setOwner] = useState(() => (usable.find(role => role.name === '主助手') || usable[0])?.id || '')
  const [members, setMembers] = useState<string[]>([]), [picking, setPicking] = useState<'' | 'owner' | 'member'>(''), [busy, setBusy] = useState(false), [error, setError] = useState('')
  const nameInput = useRef<HTMLInputElement>(null)
  useEffect(() => { nameInput.current?.focus() }, [])
  useEffect(() => { if (!owner && usable[0]) setOwner(usable[0].id) }, [owner, usable])
  useEffect(() => { const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') { if (picking) setPicking(''); else close() } }; window.addEventListener('keydown', onKey); return () => window.removeEventListener('keydown', onKey) }, [close, picking])
  async function submit() {
    if (!name.trim()) { setError(zh ? '给群起个名字' : 'Name the group'); nameInput.current?.focus(); return }
    if (!owner) { setError(enabled.length && !usable.length ? (zh ? '现在没有能用的运行时，群主干不了活。先接上一个运行时' : 'No runtime works right now, so an owner can’t do anything. Connect a runtime first') : (zh ? '先在「角色」页建一个角色当群主' : 'Create a role on the Roles page to be the owner')); return }
    setBusy(true); setError('')
    try { const group = await teamAPI.createGroup({ name: name.trim(), owner_role: owner, members: members.filter(id => id !== owner) }); await team.refresh(); created(group) }
    catch (e) { setError(teamError(e)) } finally { setBusy(false) }
  }
  const ownerRole = enabled.find(role => role.id === owner)
  const chosen = members.filter(id => id !== owner).map(id => team.roles.find(role => role.id === id)).filter((role): role is Role => !!role)
  const rest = enabled.filter(role => !members.includes(role.id) && role.id !== owner)
  // 当群主的角色用不了时不能选，原因直接写在这一行。
  const roleRow = (role: Role, pick: () => void, selected = false) => { const blocked = picking === 'owner' && !!role.unavailable; return <button type="button" role={picking === 'owner' ? 'menuitemradio' : 'menuitem'} aria-checked={picking === 'owner' ? selected : undefined} aria-disabled={blocked || undefined} key={role.id} onClick={blocked ? undefined : pick}><RoleAvatar glyph={role.avatar.glyph} color={role.avatar.color} image={role.avatar.image} size="sm" /><span><b>{role.name}</b><small>{[role.job, bindingText(role.binding, zh, false)].filter(Boolean).join(' · ')}</small>{blocked && <small className="team-warn">{role.unavailable}</small>}</span>{selected && <Check size={14} aria-hidden="true" />}</button> }
  return <div className="team-dialog-backdrop" onMouseDown={event => { if (event.target === event.currentTarget) close() }}>
    <form className="team-dialog" role="dialog" aria-modal="true" aria-labelledby="team-dialog-title" onSubmit={event => { event.preventDefault(); void submit() }}>
      <header><div><h2 id="team-dialog-title">{zh ? '拉一个群' : 'New group'}</h2><p>{zh ? '一个群主、几个成员。群主接你的话，要拆开做的事开任务、派给成员。' : 'One owner, a few members. The owner takes your requests and hands work to members.'}</p></div><button type="button" className="team-icon-button" aria-label={zh ? '关闭' : 'Close'} onClick={close}><X size={16} /></button></header>
      <div className="team-form">
        <label className="team-field"><span>{zh ? '群名' : 'Name'}</span><input className="team-input" ref={nameInput} value={name} maxLength={40} placeholder={zh ? '比如：周会小网页' : 'e.g. Meeting notes site'} aria-invalid={!!error && !name.trim()} onChange={event => setName(event.target.value)} /></label>
        <div className="team-field"><span id="team-owner-label">{zh ? '群主' : 'Owner'}</span>
          <button type="button" className="team-select-trigger" aria-labelledby="team-owner-label" aria-haspopup="menu" aria-expanded={picking === 'owner'} onClick={() => setPicking(picking === 'owner' ? '' : 'owner')}>
            {ownerRole ? <><RoleAvatar glyph={ownerRole.avatar.glyph} color={ownerRole.avatar.color} image={ownerRole.avatar.image} size="xs" /><b>{ownerRole.name}</b><small>{bindingText(ownerRole.binding, zh, false)}</small></> : <small>{enabled.length ? (zh ? '没有能用的角色' : 'No working role') : (zh ? '还没有角色' : 'No roles yet')}</small>}<ChevronDown size={14} aria-hidden="true" />
          </button>
          {team.loaded && !enabled.length && <p className="team-owner-hint" role="status"><AlertTriangle size={14} aria-hidden="true" /><span>{zh ? '还没有角色。先建一个角色当群主，再回来拉群。' : 'No roles yet. Create one to be the owner, then come back.'}</span>{openRoles && <button type="button" className="team-link" onClick={openRoles}>{zh ? '去建角色' : 'Create a role'}</button>}</p>}
          {enabled.length > 0 && !usable.length && <p className="team-owner-hint" role="status"><AlertTriangle size={14} aria-hidden="true" /><span>{zh ? '现在没有能用的运行时，群主干不了活。先接上一个，再回来拉群。' : 'No runtime works right now, so an owner can’t do anything. Connect one, then come back.'}</span><button type="button" className="team-link" onClick={() => { close(); openRuntimeSettings() }}>{zh ? '去接运行时' : 'Connect a runtime'}</button></p>}
          {picking === 'owner' && <div className="team-option-list" role="menu">{enabled.map(role => roleRow(role, () => { setOwner(role.id); setMembers(value => value.filter(id => id !== role.id)); setPicking('') }, role.id === owner))}</div>}
        </div>
        <div className="team-field"><span>{zh ? '成员' : 'Members'}</span>
          <div className="team-chips">
            {chosen.map(role => <span className="team-chip" key={role.id}><RoleAvatar glyph={role.avatar.glyph} color={role.avatar.color} image={role.avatar.image} size="xs" />{role.name}<button type="button" aria-label={zh ? `去掉 ${role.name}` : `Remove ${role.name}`} onClick={() => setMembers(value => value.filter(id => id !== role.id))}><X size={12} /></button></span>)}
            {rest.length > 0 && <button type="button" className="team-chip is-add" aria-expanded={picking === 'member'} aria-label={zh ? '添加成员' : 'Add member'} onClick={() => setPicking(picking === 'member' ? '' : 'member')}><Plus size={13} />{!chosen.length && (zh ? '添加成员' : 'Add member')}</button>}
            {enabled.length > 0 && !rest.length && !chosen.length && <span className="team-muted">{zh ? '没有别的角色了，可以先拉群，之后再加。' : 'No other roles yet; add them later.'}</span>}
          </div>
          {picking === 'member' && <div className="team-option-list" role="menu">{rest.map(role => roleRow(role, () => { setMembers(value => [...value, role.id]); setPicking('') }))}</div>}
        </div>
      </div>
      {error && <p className="team-error" role="alert">{error}</p>}
      <footer><button type="button" className="team-button" onClick={close}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className="team-button is-primary" disabled={busy || !usable.length}>{busy ? (zh ? '正在拉群…' : 'Creating…') : (zh ? '拉群' : 'Create')}</button></footer>
    </form>
  </div>
}

// 角色页：和插件同级。卡片三块：头像和名字职责、绑定一行（可用绿点 / 不可用琥珀写原因）、此刻在哪里做什么。
export function RolesPage({ team, zh, runtimes, models, toggle, openTask }: { team: TeamController; zh: boolean; runtimes: RuntimeController; models: ModelController; toggle?: ReactNode; openTask: (id: string) => void }) {
  const [editing, setEditing] = useState<Role | 'new'>(), [error, setError] = useState('')
  useEffect(() => { void team.refresh() }, [])
  if (editing) return <RoleEditor key={editing === 'new' ? 'new' : editing.id} role={editing === 'new' ? undefined : editing} team={team} zh={zh} runtimes={runtimes} models={models} toggle={toggle} close={() => setEditing(undefined)} copy={role => setEditing({ ...role, id: '' })} />
  async function setEnabled(role: Role, enabled: boolean) {
    setError('')
    try { await teamAPI.saveRole(role.id, { name: role.name, avatar: role.avatar, job: role.job, binding: role.binding, enabled }); await team.refresh() } catch (e) { setError(teamError(e)) }
  }
  return <div className="team-surface">
    <header className="task-header team-page-header">{toggle}<div className="team-header-title"><h1>{zh ? '角色' : 'Roles'}</h1><p>{zh ? '可以拉进群里一起干活的助手：一个名字、一句职责、一个运行时和模型' : 'Assistants you can bring into a group: a name, a one-line job, a runtime and model'}</p></div><button type="button" className="team-button is-primary" onClick={() => setEditing('new')}><Plus size={15} aria-hidden="true" />{zh ? '新建角色' : 'New role'}</button></header>
    <div className="team-page">
      {error && <p className="team-error" role="alert">{error}</p>}
      <div className="team-role-grid">
        {team.roles.map(role => {
          const work = role.working || [], waiting = work.find(item => item.status === 'waiting_user')
          const footTone = !role.enabled ? 'off' : role.unavailable ? 'wait' : waiting ? 'wait' : work.length ? 'run' : 'idle'
          const foot = !role.enabled ? (zh ? '已停用' : 'Turned off')
            : role.unavailable ? (zh ? `${role.unavailable}，暂时派不了` : `${role.unavailable}; unavailable`)
            : work.length ? [zh ? `在 ${work.length} 个任务里` : `In ${work.length} tasks`, waiting ? (zh ? `「${waiting.name}」等你` : `“${waiting.name}” needs you`) : (zh ? `「${work[0].name}」在做` : `“${work[0].name}” working`)].join(' · ')
            : [role.groups ? (zh ? `在 ${role.groups} 个群里` : `In ${role.groups} groups`) : '', zh ? '空闲' : 'Idle'].filter(Boolean).join(' · ')
          return <article key={role.id} className={`team-role-card ${role.enabled ? '' : 'is-off'}`}>
            <button type="button" className="team-role-card-hit" aria-label={zh ? `编辑 ${role.name}` : `Edit ${role.name}`} onClick={() => setEditing(role)} />
            <div className="team-role-head"><span className="team-role-face" title={bindingText(role.binding, zh)}><RoleAvatar glyph={role.avatar.glyph} color={role.avatar.color} image={role.avatar.image} size="lg" /><RuntimeIcon runtime={role.binding.runtime} size={22} className="team-role-runtime" /></span><span><b>{role.name}</b><small>{role.job || (zh ? '还没写职责' : 'No job yet')}</small></span><Switch checked={role.enabled} label={role.enabled ? (zh ? `停用 ${role.name}` : `Turn off ${role.name}`) : (zh ? `启用 ${role.name}` : `Turn on ${role.name}`)} onChange={value => void setEnabled(role, value)} /></div>
            <p className={`team-role-foot is-${footTone}`}><i aria-hidden="true" />{waiting || work[0] ? <button type="button" onClick={() => openTask((waiting || work[0]).parent_id)}>{foot}</button> : foot}</p>
          </article>
        })}
        <button type="button" className="team-role-card is-new" onClick={() => setEditing('new')}><Plus size={16} aria-hidden="true" />{zh ? '新建角色' : 'New role'}</button>
      </div>
    </div>
  </div>
}

const efforts = ['', 'low', 'medium', 'high']

// 编辑角色：头部大头像和配色、名字、职责一句、启用；中间绑定三个控件；右侧实时预览它在任务列表、对话、进度图里的样子。
// 角色带哪些技能：默认带全部，只占一行；切到「只带选中的」才出现选中的标签和「添加」，点开搜索勾选（用户 12-09：不要把全部技能列出来勾，而是按需选择）。
// Claude Code 和 Codex 会把没选的从开场里拿掉；别的运行时做不到，同样能选，如实写一句效果。
const skillSwitchRuntimes = new Set(['claude-code', 'codex'])
function RoleSkills({ zh, runtime, mode, picked, legacyOff, change, disabled }: { zh: boolean; runtime: string; mode: '' | 'some'; picked: string[]; legacyOff: string[]; change: (mode: '' | 'some', picked: string[]) => void; disabled?: boolean }) {
  const [skills, setSkills] = useState<RoleSkill[] | null>(null), [failed, setFailed] = useState('')
  const [open, setOpen] = useState(false), [query, setQuery] = useState('')
  const root = useRef<HTMLSpanElement>(null), search = useRef<HTMLInputElement>(null), add = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    let live = true
    teamAPI.skills().then(list => { if (live) setSkills(list) }).catch(e => { if (live) setFailed(teamError(e)) })
    return () => { live = false }
  }, [])
  const names = useMemo(() => [...new Set((skills || []).filter(skill => (skill.runtimes || []).includes(runtime)).map(skill => skill.name))].sort((a, b) => a.localeCompare(b)), [skills, runtime])
  const describe = useMemo(() => new Map((skills || []).map(skill => [skill.name, skill.description])), [skills])
  // 旧存法记的是取消勾选的名单：技能读到后换算成「只带选中的」，保存一次就是新存法。
  useEffect(() => { if (skills && mode !== 'some' && legacyOff.length) change('some', names.filter(name => !legacyOff.includes(name))) }, [skills, mode, legacyOff, names, change])
  useEffect(() => {
    if (!open) return
    // 面板在页面靠下的位置打开时会被挡住一截：先滚到看得全，再把光标放进搜索框。
    root.current?.querySelector('.team-skill-picker')?.scrollIntoView({ block: 'nearest' })
    search.current?.focus({ preventScroll: true })
    const onDown = (event: MouseEvent) => { if (!root.current?.contains(event.target as Node)) { setOpen(false); setQuery('') } }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') { setOpen(false); setQuery(''); add.current?.focus() } }
    window.addEventListener('mousedown', onDown); window.addEventListener('keydown', onKey)
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey) }
  }, [open])
  const some = mode === 'some'
  const shown = names.filter(name => !query.trim() || `${name} ${describe.get(name) || ''}`.toLowerCase().includes(query.trim().toLowerCase()))
  const toggle = (name: string) => change('some', picked.includes(name) ? picked.filter(item => item !== name) : [...picked, name])
  return <section className="team-card team-binding team-skills">
    <h2>{zh ? '技能' : 'Skills'}{skills && names.length > 0 && <small>{some ? (zh ? `${picked.length} / ${names.length} 个` : `${picked.length} of ${names.length}`) : (zh ? `${names.length} 个` : `${names.length}`)}</small>}
      {skills && names.length > 0 && <span className="team-segmented team-skills-mode" role="radiogroup" aria-label={zh ? '带哪些技能' : 'Which skills'}>
        <button type="button" role="radio" aria-checked={!some} disabled={disabled} onClick={() => { setOpen(false); change('', picked) }}>{zh ? '全部' : 'All'}</button>
        <button type="button" role="radio" aria-checked={some} disabled={disabled} onClick={() => change('some', picked)}>{zh ? '只带选中的' : 'Only picked'}</button>
      </span>}</h2>
    {failed ? <p className="team-warn" role="alert">{zh ? '技能没读出来：' : 'Could not load skills: '}{failed}</p>
      : !skills ? <p className="team-skills-note" role="status">{zh ? '正在读取技能…' : 'Loading skills…'}</p>
      : !names.length ? <p className="team-skills-note">{zh ? '这个运行时还没有装技能。' : 'No skills installed for this runtime.'}</p>
      : !some ? <p className="team-skills-all"><Check size={16} aria-hidden="true" /><span>{zh ? <>带上<b>全部 {names.length} 个</b>，以后新装的也自动带上</> : <>All <b>{names.length}</b> skills, including ones installed later</>}</span></p>
      : <>
        <div className="team-skill-chips">
          {picked.map(name => <span key={name} className="team-skill-chip" title={describe.get(name) || undefined}>{name}<button type="button" disabled={disabled} aria-label={zh ? `移除 ${name}` : `Remove ${name}`} onClick={() => toggle(name)}><X size={12} aria-hidden="true" /></button></span>)}
          <span className="team-skill-add" ref={root}>
            <button type="button" ref={add} className="team-skill-add-button" disabled={disabled} aria-haspopup="listbox" aria-expanded={open} onClick={() => { setOpen(!open); setQuery('') }}><Plus size={14} aria-hidden="true" />{picked.length ? (zh ? '添加' : 'Add') : (zh ? '添加技能' : 'Add skills')}</button>
            {open && <div className="team-skill-picker" role="dialog" aria-label={zh ? '添加技能' : 'Add skills'}>
              <input ref={search} type="text" value={query} placeholder={zh ? '搜技能名或用途' : 'Search by name or use'} aria-label={zh ? '搜索技能' : 'Search skills'} onChange={event => setQuery(event.target.value)} />
              {shown.length ? <ul role="listbox" aria-multiselectable="true">{shown.map(name => <li key={name}><button type="button" className="team-skill-option" role="option" aria-selected={picked.includes(name)} onClick={() => toggle(name)}><span><b>{name}</b><small>{describe.get(name) || ''}</small></span><Check size={16} aria-hidden="true" /></button></li>)}</ul>
                : <p className="team-skill-empty">{zh ? '没有叫这个的技能' : 'No skill matches'}</p>}
            </div>}
          </span>
        </div>
        {!skillSwitchRuntimes.has(runtime) && <p className="team-skills-note">{zh ? `${fallbackName(runtime)} 不能隐藏没选的技能：它仍会看到全部技能的名字，Milo 会要求它只用上面这几个。` : `${fallbackName(runtime)} cannot hide the others: it still sees every skill name, and Milo tells it to use only these.`}</p>}
      </>}
  </section>
}

function RoleEditor({ role, team, zh, runtimes, models, toggle, close, copy }: { role?: Role; team: TeamController; zh: boolean; runtimes: RuntimeController; models: ModelController; toggle?: ReactNode; close: () => void; copy: (role: Role) => void }) {
  const fresh = !role?.id
  const [draft, setDraft] = useState<RoleDraft & { enabled: boolean }>(() => role ? { name: fresh ? `${role.name}${zh ? '（副本）' : ' copy'}` : role.name, avatar: role.avatar, job: role.job, binding: role.binding, skills_mode: role.skills_mode || '', skills: role.skills || [], skills_off: role.skills_off || [], enabled: fresh ? true : role.enabled } : { name: '', avatar: { glyph: '', color: roleColors[team.roles.length % roleColors.length] }, job: '', binding: { runtime: runtimes.draft, model: models.value(runtimes.draft), effort: '' }, enabled: true })
  const [busy, setBusy] = useState(false), [error, setError] = useState(''), [menu, setMenu] = useState(false), [confirming, setConfirming] = useState(false), [face, setFace] = useState(false)
  const faceRoot = useRef<HTMLDivElement>(null)
  const changeSkills = useCallback((skills_mode: '' | 'some', skills: string[]) => setDraft(value => ({ ...value, skills_mode, skills, skills_off: [] })), [])
  useEffect(() => {
    if (!face) return
    const onDown = (event: MouseEvent) => { if (!faceRoot.current?.contains(event.target as Node)) setFace(false) }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') setFace(false) }
    window.addEventListener('mousedown', onDown); window.addEventListener('keydown', onKey)
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey) }
  }, [face])
  const glyph = draft.avatar.glyph.trim() || [...draft.name.trim()][0] || '?'
  const name = draft.name.trim() || (zh ? '新角色' : 'New role')
  const menuRoot = useRef<HTMLDivElement>(null), nameInput = useRef<HTMLInputElement>(null)
  useEffect(() => { if (fresh) nameInput.current?.focus() }, [fresh])
  useEffect(() => {
    if (!menu) return
    const onDown = (event: MouseEvent) => { if (!menuRoot.current?.contains(event.target as Node)) { setMenu(false); setConfirming(false) } }
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') { setMenu(false); setConfirming(false) } }
    window.addEventListener('mousedown', onDown); window.addEventListener('keydown', onKey)
    return () => { window.removeEventListener('mousedown', onDown); window.removeEventListener('keydown', onKey) }
  }, [menu])
  async function save(next = draft, leave = true) {
    if (!next.name.trim()) { setError(zh ? '角色要有名字' : 'Give the role a name'); nameInput.current?.focus(); return }
    setBusy(true); setError('')
    try { if (role?.id) await teamAPI.saveRole(role.id, next); else await teamAPI.createRole(next); await team.refresh(); if (leave) close() }
    catch (e) { setError(teamError(e)) } finally { setBusy(false) }
  }
  async function remove() {
    if (!role?.id) return
    setBusy(true); setError('')
    try { await teamAPI.deleteRole(role.id); await team.refresh(); close() } catch (e) { setError(teamError(e)); setBusy(false) }
  }
  const working = role?.working?.length || 0
  return <div className="team-surface">
    <header className="task-header team-page-header">{toggle}
      <div className="team-header-title"><h1 className="team-crumbs"><button type="button" onClick={close}>{zh ? '角色' : 'Roles'}</button><ChevronRight size={16} aria-hidden="true" /><span>{fresh ? (zh ? '新建角色' : 'New role') : role!.name}</span></h1></div>
      <div className="team-header-actions">
        <button type="button" className="team-button" onClick={close}>{zh ? '取消' : 'Cancel'}</button>
        <button type="button" className="team-button is-primary" disabled={busy} onClick={() => void save()}>{busy ? (zh ? '正在保存…' : 'Saving…') : (zh ? '保存' : 'Save')}</button>
        {!fresh && <div className="team-more" ref={menuRoot}><button type="button" className="team-button is-square" aria-label={zh ? '更多' : 'More'} aria-haspopup="menu" aria-expanded={menu} onClick={() => { setMenu(!menu); setConfirming(false) }}><MoreHorizontal size={16} /></button>
          {menu && <div className="team-more-menu" role="menu">
            <button type="button" role="menuitem" disabled={busy} onClick={() => { setMenu(false); void save({ ...draft, enabled: !draft.enabled }) }}>{draft.enabled ? (zh ? '停用' : 'Turn off') : (zh ? '启用' : 'Turn on')}</button>
            <button type="button" role="menuitem" onClick={() => { setMenu(false); copy({ ...role!, ...draft }) }}>{zh ? '复制一份' : 'Duplicate'}</button>
            {confirming ? <button type="button" role="menuitem" className="is-danger is-confirm" disabled={busy} onClick={() => void remove()}>{zh ? '确认删除，并移出所有群' : 'Delete and remove from groups'}</button> : <button type="button" role="menuitem" className="is-danger" onClick={() => setConfirming(true)}>{zh ? '删除角色' : 'Delete role'}</button>}
          </div>}
        </div>}
      </div>
    </header>
    <form className="team-page team-role-page" onSubmit={event => { event.preventDefault(); void save() }}>
      <section className="team-card team-role-hero">
        <div className="team-role-face" ref={faceRoot}>
          <button type="button" className="team-role-avatar" aria-label={zh ? '换头像' : 'Change avatar'} aria-haspopup="dialog" aria-expanded={face} onClick={() => setFace(!face)}><RoleAvatar glyph={glyph} color={draft.avatar.color} image={draft.avatar.image} size="xl" /><Pencil size={14} aria-hidden="true" /></button>
          {face && <div className="team-role-face-menu" role="dialog" aria-label={zh ? '头像' : 'Avatar'}>
            <label className="team-role-glyph"><span>{zh ? '头像上的字' : 'Glyph'}</span><input className="team-input" value={draft.avatar.glyph} maxLength={2} placeholder={glyph} onChange={event => setDraft(value => ({ ...value, avatar: { ...value.avatar, glyph: event.target.value } }))} /></label>
            <div className="team-swatches" role="radiogroup" aria-label={zh ? '头像颜色' : 'Avatar color'}>{roleColors.map(color => <button type="button" key={color} role="radio" aria-checked={draft.avatar.color === color} aria-label={color} className={`team-swatch ${color}`} onClick={() => setDraft(value => ({ ...value, avatar: { ...value.avatar, color } }))} />)}</div>
            <AvatarUpload zh={zh} image={draft.avatar.image} disabled={busy} change={image => setDraft(value => ({ ...value, avatar: { ...value.avatar, image } }))} />
          </div>}
        </div>
        <div className="team-editor-words">
          <input ref={nameInput} className="team-name-input" value={draft.name} maxLength={40} placeholder={zh ? '角色的名字' : 'Role name'} aria-label={zh ? '名字' : 'Name'} aria-invalid={!!error && !draft.name.trim()} aria-describedby={error ? 'team-editor-error' : undefined} onChange={event => { setError(''); setDraft(value => ({ ...value, name: event.target.value })) }} />
          {error && <small className="team-error" id="team-editor-error" role="alert">{error}</small>}
          <input className="team-input" value={draft.job} maxLength={300} placeholder={zh ? '职责一句话，群主据此决定派不派' : 'One-line job; the owner dispatches by this'} aria-label={zh ? '职责' : 'Job'} onChange={event => setDraft(value => ({ ...value, job: event.target.value }))} />
        </div>
        <div className="team-role-state"><Switch checked={draft.enabled} label={zh ? '启用' : 'Enabled'} onChange={enabled => setDraft(value => ({ ...value, enabled }))} />{working > 0 && <small>{zh ? `在 ${working} 个任务里` : `in ${working} tasks`}</small>}</div>
      </section>
      <section className="team-card team-binding">
        <h2>{zh ? '模型' : 'Model'}</h2>
        <div className="team-binding-row"><span className="team-binding-label">{zh ? '运行时 · 模型' : 'Runtime · model'}</span><span className="team-control is-boxed"><ModelSelector zh={zh} runtimes={runtimes} models={models} value={{ runtime: draft.binding.runtime, model: draft.binding.model || '' }} choose={choice => setDraft(value => ({ ...value, binding: { runtime: choice.runtime, model: choice.model, effort: value.binding.effort } }))} disabled={busy} /></span></div>
        <div className="team-binding-row"><span className="team-binding-label" id="team-effort">{zh ? '推理强度' : 'Effort'}</span><span className="team-segmented" role="radiogroup" aria-labelledby="team-effort">{efforts.map(effort => <button type="button" role="radio" key={effort || 'default'} aria-checked={(draft.binding.effort || '') === effort} onClick={() => setDraft(value => ({ ...value, binding: { ...value.binding, effort } }))}>{effort ? effortLabel(effort, zh) : (zh ? '默认' : 'Default')}</button>)}</span></div>
        {role?.unavailable && <p className="team-warn" role="note">{zh ? '暂时派不了：' : 'Unavailable: '}{role.unavailable}</p>}
      </section>
      <RoleSkills zh={zh} runtime={draft.binding.runtime} mode={draft.skills_mode || ''} picked={draft.skills || []} legacyOff={draft.skills_off || []} change={changeSkills} disabled={busy} />
    </form>
  </div>
}

// 对话里的发言人：群聊和群下任务里，群主的话前面写“主助手”，成员的话前面写它的名字。
export function Speaker({ glyph, name, color, image, owner, note, tag }: { glyph: string; name: string; color?: string; image?: string; owner?: boolean; note?: string; tag?: string }) {
  return <p className="team-speaker"><RoleAvatar glyph={glyph} color={color} image={image} owner={owner} size="xs" /><b>{name}</b>{note && <small>{note}</small>}{tag && <em>{tag}</em>}</p>
}

// 上传头像：读进图片后居中裁成正方形、缩到 160×160 并压成 JPEG（一般十几 KB），存进角色里；可以随时移除回到字头像。
function AvatarUpload({ zh, image, disabled, change }: { zh: boolean; image?: string; disabled: boolean; change: (image: string | undefined) => void }) {
  const input = useRef<HTMLInputElement>(null), [error, setError] = useState('')
  async function pick(file?: File) {
    setError('')
    if (!file) return
    if (!/^image\/(png|jpeg|webp|gif)$/.test(file.type)) { setError(zh ? '请选择 PNG、JPEG、WebP 或 GIF 图片' : 'Choose a PNG, JPEG, WebP or GIF image'); return }
    try { change(await squareAvatar(file)) } catch { setError(zh ? '这张图片读不出来，换一张试试' : 'Could not read this image') }
  }
  return <div className="team-avatar-upload">
    <input ref={input} type="file" accept="image/png,image/jpeg,image/webp,image/gif" hidden onChange={event => { void pick(event.target.files?.[0]); event.target.value = '' }} />
    <button type="button" className="team-button is-small" disabled={disabled} onClick={() => input.current?.click()}><ImageUp size={14} aria-hidden="true" />{image ? (zh ? '换一张' : 'Replace') : (zh ? '上传头像' : 'Upload photo')}</button>
    {image && <button type="button" className="team-button is-small is-ghost" disabled={disabled} onClick={() => change(undefined)}>{zh ? '移除图片' : 'Remove'}</button>}
    {error && <small className="team-error" role="alert">{error}</small>}
  </div>
}

async function squareAvatar(file: File, size = 160) {
  const bitmap = await createImageBitmap(file)
  const side = Math.min(bitmap.width, bitmap.height)
  const canvas = document.createElement('canvas')
  canvas.width = size; canvas.height = size
  const context = canvas.getContext('2d')
  if (!context) throw new Error('canvas unavailable')
  context.fillStyle = '#fff'; context.fillRect(0, 0, size, size)
  context.drawImage(bitmap, (bitmap.width - side) / 2, (bitmap.height - side) / 2, side, side, 0, 0, size, size)
  bitmap.close()
  return canvas.toDataURL('image/jpeg', .86)
}
