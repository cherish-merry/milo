import { useEffect, useMemo, useRef, useState } from 'react'
import { RUNTIME_SETTINGS_EVENT } from './runtimeStatus'
import { discoveryScope } from './useDiscoveredModels'
import { useChatDraftStore } from '../ChatDrafts'
import { ConnectedConnectors } from './ConnectorLibrary'
import { ArrowLeft, Monitor } from 'lucide-react'
import { ArchiveIcon as Archive, Automation as CalendarClock, NewTask as CirclePlus, MoonIcon as Moon, Plugin as Plug, SidebarClose as PanelLeftClose, SidebarOpen as PanelLeftOpen, SettingsIcon as Settings, SunIcon as Sun, Roles as Users } from '../ui/MiloIcons'
import { teamAPI, useTeam } from './team'
import { dispatchTeam } from './DispatchView'
import { CreateGroupDialog, GroupBoard, GroupHeader, GroupMembers, GroupSection, GroupTaskCard, RolesPage, TaskTitle, groupMentions, ownerOf, speakerOf } from './TeamViews'
import { useTheme } from '../theme'
import { RecentMenu } from '../RecentMenu'
import { TaskFolderList, type TaskFolder } from './TaskFolders'
import { SidebarEmpty, SidebarHeading } from './Sidebar'
import { useI18n } from '../i18n'
import { Avatar, useAccount } from '../Account'
import { RuntimeSettings, useTaskRuntimes } from './RuntimeSettings'
import { ModelSelector, useTaskModels } from './ModelSelector'
import { ContextMeter } from './ContextMeter'
import { WorkspacePicker, useWorkspaceDraft } from './WorkspacePicker'
import { usePermissionModeDraft } from './PermissionModePicker'
import { useTasks } from './useTasks'
import { useGroupAttention, useTaskAttention } from './attention'
import { TaskConversation } from './TaskConversation'
import { buildTopics, useInbox } from './Topics'
import { OnboardingCard, OnboardingNotice, WelcomeOrbit, useOnboarding } from './Onboarding'
import { StartupGuide } from './StartupGuide'
import { TaskProgressGraph } from './TaskProgressGraph'
import { PanelBoundary } from './PanelBoundary'
import { PluginLibrary, PluginTabs, usePluginTab } from './PluginLibrary'
import { PanelResize, savedNumber, savedOpen, savePreference } from './PanelResize'
import { AutomationPage } from './Automations'
import './tasks.css'
// 左栏的视觉在 sidebar.css，要排在 tasks.css 之后。
import './sidebar.css'
import { MiloMark } from '../ui/BrandIcons'
// 成果模式的任务：对话顶部有进度图、输入框顶边有标签页，没有右侧面板。
export function hasTaskWorkspace(task?: import('./model').Task) {
  if (!task || task.mode === 'chat') return false
  return (task.plan?.length || 0) > 0 || !!task.artifacts?.length || !!task.outputs?.length || !!task.schedules?.length
}
// phone：界面跑在手机上（手机 App 或手机网页，见 mobile/）。界面和功能与电脑上一致，只有两处不同：
// 设置页只能在电脑上用，左下角改成「这台电脑的名字 · 换一台」；首次启动引导不在手机上弹。
export function TaskWorkspace({ phone }: { phone?: { name: string; leave: () => void } } = {}) {
  const { locale, t } = useI18n(), zh = locale === 'zh-CN', session = useAccount()
  const controller = useTasks(locale)
  const workspaceDraft = useWorkspaceDraft()
  const permissionDraft = usePermissionModeDraft()
  const runtimes = useTaskRuntimes(), models = useTaskModels(), [settingsWanted, setSettings] = useState<false | 'general' | 'runtimes' | 'usage'>(false)
  const settings = phone ? false : settingsWanted
  // 对话里的「管理运行时」「去设置处理」：打开设置并停在运行时卡片（不可用的运行时只在那里出现）。
  useEffect(() => { const open = () => setSettings('runtimes'); window.addEventListener(RUNTIME_SETTINGS_EVENT, open); return () => window.removeEventListener(RUNTIME_SETTINGS_EVENT, open) }, [])
  // 首次启动引导：保证至少接上一个运行时再发第一条消息（见 Onboarding.tsx）。
  // 启动引导只给新用户弹：任务列表读到且一个任务都没有。
  const onboarding = useOnboarding({ runtimes, currentRuntime: runtimes.draft, chooseRuntime: runtimes.choose, fresh: controller.listed ? controller.tasks.length === 0 : undefined })
  // 设置页「重新显示引导」打开的是全屏引导：先关掉设置页，引导结束回到工作区。
  useEffect(() => { if (onboarding.guide) setSettings(false) }, [onboarding.guide])
  const theme = useTheme()
  // 成果模式（Beta）关闭时新任务只做对话；已有任务按创建时的模式展示。
  const [sidebar, updateSidebar] = useState(() => savedOpen('milo.task.sidebar-open', window.innerWidth > 800))
  function setSidebar(open: boolean) { updateSidebar(open); savePreference('milo.task.sidebar-open', String(open)) }
  const [sidebarWidth, setSidebarWidth] = useState(() => savedNumber('milo.task.sidebar-width', 248, 200, 360))
  const [restoreError, setRestoreError] = useState('')
  const [restoring, setRestoring] = useState('')
  const [archived, setArchived] = useState(false)
  const workspace = useRef<HTMLDivElement>(null)
  const [library, setLibrary] = useState(false)
  // 角色页和插件同级；群在左栏上段，拉群是一个弹窗。
  const team = useTeam(), [rolesPage, setRolesPage] = useState(false), [groupDialog, setGroupDialog] = useState(false)
  function openRoles() { void leaveLibrary(() => { setLibrary(false); setAutomations(false); setRolesPage(true); if (window.innerWidth <= 800) setSidebar(false) }) }
  const [automations, setAutomations] = useState(false), [automationFocus, setAutomationFocus] = useState<{ id: string }>()
  // 打开自动化页；从对话里的来源标签进入时定位到那条自动化。
  function openAutomations(id?: string) {
    void leaveLibrary(() => { setLibrary(false); setRolesPage(false); setAutomations(true); setAutomationFocus(id ? { id } : undefined); if (window.innerWidth <= 800) setSidebar(false) })
  }
  const [libraryEpoch, setLibraryEpoch] = useState(0)
  const [pluginTab, choosePluginTab] = usePluginTab()
  // 再次点击「插件」回到分区首屏，而不是停在上次打开的技能详情。
  function openPlugins() {
    void leaveLibrary(() => { if (library) setLibraryEpoch(value => value + 1); setLibrary(true); setRolesPage(false); setAutomations(false); if (window.innerWidth <= 800) setSidebar(false) })
  }
  function switchPluginTab(value: typeof pluginTab) { if (value !== pluginTab) void leaveLibrary(() => choosePluginTab(value)) }
  // 离开插件页没有要确认的未保存内容，直接切换。
  function leaveLibrary(action: () => void) { action() }
  const task = controller.snapshot?.task
  // 手机 App 里点系统通知进来：打开通知说的那个任务。
  useEffect(() => {
    if (!phone) return
    const onOpen = (event: Event) => { const id = (event as CustomEvent<string>).detail; if (typeof id === 'string' && id) { setLibrary(false); setRolesPage(false); setAutomations(false); controller.select(id) } }
    window.addEventListener('milo-open-task', onOpen)
    return () => window.removeEventListener('milo-open-task', onOpen)
  }, [!!phone, controller.select]) // eslint-disable-line react-hooks/exhaustive-deps
  function select(id: string) { void leaveLibrary(() => { setLibrary(false); setRolesPage(false); setAutomations(false); controller.select(id); if (window.innerWidth <= 800) setSidebar(false) }) }
  // 群聊是话题流：收件箱（等你做的事）由话题里 @你 的回复承载；openTopic 回到群聊并在对话里展开那个话题。
  const inbox = useInbox(controller.snapshot?.inbox, zh)
  const [topic, setTopic] = useState<{ chat: string; id: string; nonce: number }>()
  // 群页是任务板：点一件任务直接进它的任务页，不再从右侧滑出卡片（用户 12-09：整张侧方卡片都不要）。
  function openTopic(_chatId: string, id: string) { setTopic(undefined); select(id) }
  useTaskAttention(controller.tasks, library || automations || rolesPage || settings ? '' : controller.id)
  // 群里出现新的“等你”（成员提问、停了、待验收）时发系统通知，点开回到那个群聊。
  useGroupAttention(controller.tasks, team.groups, zh, library || automations || rolesPage || settings ? '' : controller.id, (chatId, id) => openTopic(chatId, id))
  const group = task?.group_id ? team.groups.find(item => item.id === task.group_id) : undefined
  // 群里“打开任务”直达活在哪里：群下任务派给了成员就落到在跑的那个子任务（没有在跑的取最新的），父任务页只是中转（用户 11-20 夜）。
  const landing = (id: string) => {
    const target = controller.tasks.find(item => item.id === id)
    if (!target || !target.group_id || target.parent || target.mode === 'chat') return id
    // 群下任务一律落到父任务页：那里是群主指挥的记录（派给谁、交回、验收），岛上每个节点点进成员页。
    // 单成员的也一样（用户 11-21：单任务后续可能变成多任务，统一成多任务的形式）。
    return id
  }
  // 从子任务页“回到任务”点的是父任务：回群聊里它的话题（父任务页只是中转，用户 11-21：这个中间页可以删了）；没有群聊才开父任务页。
  const openWork = (id: string) => {
    // 打开任务也算看过它的“做好了”@你（用户 11-21：不靠停留时间自动清）。
    for (const item of inbox.pending) if (item.kind === 'review' && item.parent_id === id) inbox.markSeen(item)
    const target = landing(id)
    if (target === controller.id && target !== id) {
      const parent = controller.tasks.find(item => item.id === id)
      const chat = parent?.group_id ? team.groups.find(item => item.id === parent.group_id)?.chat_task : undefined
      if (chat) { openTopic(chat, id); return }
      select(id); return
    }
    select(target)
  }
  const chatTopics = useMemo(() => {
    if (!group || !task || task.mode !== 'chat') return undefined
    const owner = speakerOf(group, task, team.roles, zh)
    // 用 inbox.pending 而不是快照原样：本地已答过、已看过（做好了的 @你）的项要立刻从话题里消失。
    return buildTopics(task.events, inbox.pending, controller.snapshot?.topics, { zh, owner: { name: owner.name, glyph: owner.glyph, color: owner.color, owner: !owner.color }, roles: team.roles, tasks: controller.tasks })
  }, [inbox.pending, group, task, controller.snapshot?.inbox, controller.snapshot?.topics, team.roles, controller.tasks, zh])
  // 群聊和挂在群下的任务在左栏上段；成员的子任务不进左栏，从父任务的进度图点进去。
  const groupIDs = new Set(team.groups.map(item => item.id))
  // 群还没取到之前先不把群下的任务当普通任务列出来，免得先闪一下再跳到群段里。
  const listed = controller.tasks.filter(item => !item.parent && !(item.group_id && (!team.loaded || groupIDs.has(item.group_id)) && !item.archived))
  const shown = listed.filter(item => !!item.archived === archived)
  // 目录行上的「新建」：回到新建页并把工作目录定成这个目录（未指定目录的那一组用默认工作空间）。
  function newTaskIn(folder: TaskFolder) { workspaceDraft.choose(folder.workspace); select('') }
  // 目录行上的「删除」：逐个删掉这一组里列出的任务；正在执行的删不掉，留着并告诉用户有几个。
  async function removeFolder(folder: TaskFolder) {
    let left = 0
    for (const item of folder.tasks) { try { await controller.manage(item.id, 'delete', item.name || item.goal) } catch { left++ } }
    return left
  }
  // 连接器的「去试试」：打开新任务并填好示例，由用户确认后再发送。
  const writeDraft = useChatDraftStore()
  function tryPrompt(text: string) { writeDraft('task:new', text); select('') }
  return <div className={`task-app ${sidebar ? '' : 'task-sidebar-closed'}`}>
    {settings && <RuntimeSettings controller={runtimes} onboarding={onboarding} zh={zh} focus={settings === 'general' ? undefined : settings} close={() => setSettings(false)} />}
    {onboarding.guide && !phone && <StartupGuide ob={onboarding} team={team} zh={zh} />}
    <div className="task-shell" hidden={!!settings}>
    <aside id="task-list-panel" style={{ width: sidebarWidth }} className={`task-sidebar ${sidebar ? 'is-open' : ''}`}><header><b><MiloMark size={24} />Milo</b><button className="icon-button" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(false)}><PanelLeftClose size={18} /></button></header><div className="task-sidebar-nav"><button className="task-nav-entry" title={zh ? '新建任务' : 'New task'} aria-current={!library && !automations && !rolesPage && !controller.id ? 'page' : undefined} onClick={() => select('')}><CirclePlus size={18} aria-hidden="true" />{zh ? '新建' : 'New'}</button><button className="task-nav-entry" aria-current={automations ? 'page' : undefined} onClick={() => openAutomations()}><CalendarClock size={18} aria-hidden="true" />{zh ? '自动化' : 'Automations'}</button><button className="task-nav-entry" aria-current={library ? 'page' : undefined} onClick={openPlugins}><Plug size={18} aria-hidden="true" />{zh ? '插件' : 'Plugins'}</button><button className="task-nav-entry" aria-current={rolesPage ? 'page' : undefined} onClick={openRoles}><Users size={18} aria-hidden="true" />{zh ? '角色' : 'Roles'}</button></div><div className="task-sidebar-scroll">{!archived && <GroupSection team={team} tasks={controller.tasks} zh={zh} selectedId={library || automations || rolesPage ? undefined : controller.id} open={openWork} openTopic={(chatId, id) => openTopic(chatId, id)} create={() => setGroupDialog(true)} />}<nav className="sidebar-section" aria-label={zh ? '任务列表' : 'Task list'}><SidebarHeading title={archived ? (zh ? '已归档' : 'Archived') : (zh ? '任务' : 'Tasks')} action={{ label: archived ? (zh ? '返回任务' : 'Back to tasks') : (zh ? '查看已归档' : 'View archived tasks'), icon: archived ? <ArrowLeft size={14} /> : <Archive size={14} />, onClick: () => setArchived(!archived) }} />{shown.length ? <TaskFolderList tasks={shown} zh={zh} selectedId={library || automations || rolesPage ? undefined : controller.id} open={item => select(item.id)} create={archived ? undefined : newTaskIn} remove={removeFolder} actions={item => <><RecentMenu name={item.name || item.goal} maxNameLength={200} pinned={item.pinned} indicator={false} act={(action, name) => controller.manage(item.id, action, name)} />{archived && <button className="task-list-restore" disabled={!!restoring} onClick={() => { setRestoring(item.id); setRestoreError(''); void controller.manage(item.id, 'restore').catch(e => setRestoreError((e as Error).message)).finally(() => setRestoring('')) }}>{zh ? '恢复' : 'Restore'}</button>}</>} /> : <SidebarEmpty>{archived ? (zh ? '没有已归档的任务。' : 'No archived tasks.') : (zh ? '还没有任务。发出的第一条消息就是第一个任务。' : 'No tasks yet. Your first message starts the first task.')}</SidebarEmpty>}{restoreError && <p role="alert" className="task-action-error">{restoreError}</p>}</nav></div><footer className="task-sidebar-footer">{phone ? <button type="button" className="task-settings-entry" title={zh ? '换一台电脑' : 'Switch computer'} onClick={phone.leave}><Monitor size={18} aria-hidden="true" /><span>{phone.name}</span></button> : session?.account.signed_in
      // 用 Google 登录了推理服务时左下角是账号：头像和姓名，点开是设置（账号在设置的最上面）。
      ? <button type="button" className="task-settings-entry task-account-entry" title={`${(session.account.provider === 'wechat' ? session.account.name : session.account.account) || ''} · ${zh ? '设置' : 'Settings'}`} aria-label={`${session.account.name || session.account.account || ''} · ${zh ? '设置' : 'Settings'}`} onClick={() => setSettings('general')}><Avatar account={session.account} size={24} /><span>{session.account.name || session.account.account}</span></button>
      : <button type="button" className="task-settings-entry" title={zh ? '设置' : 'Settings'} onClick={() => setSettings('general')}><Settings size={18} aria-hidden="true" /><span>{zh ? '设置' : 'Settings'}</span></button>}<button type="button" className="task-theme-toggle" title={theme.resolved === 'dark' ? (zh ? '切换到浅色' : 'Switch to light') : (zh ? '切换到深色' : 'Switch to dark')} aria-label={theme.resolved === 'dark' ? (zh ? '切换到浅色' : 'Switch to light') : (zh ? '切换到深色' : 'Switch to dark')} onClick={() => theme.setMode(theme.resolved === 'dark' ? 'light' : 'dark')}>{theme.resolved === 'dark' ? <Sun size={17} aria-hidden="true" /> : <Moon size={17} aria-hidden="true" />}</button></footer></aside>
    {sidebar && <PanelResize className="task-sidebar-divider" label={zh ? '调整任务列表宽度' : 'Resize task list'} controls="task-list-panel" value={sidebarWidth} min={200} max={360} change={value => { setSidebarWidth(value); savePreference('milo.task.sidebar-width', value) }} position={x => x - (document.querySelector('.task-app')?.getBoundingClientRect().left || 0)} />}
    {sidebar && <button className="task-backdrop mobile-only" aria-label={zh ? '关闭导航' : 'Close navigation'} onClick={() => setSidebar(false)} />}
    <main className="task-main">

      {groupDialog && <CreateGroupDialog team={team} zh={zh} openRoles={() => { setGroupDialog(false); openRoles() }} close={() => setGroupDialog(false)} created={value => { setGroupDialog(false); if (value.chat_task) select(value.chat_task) }} />}
      {rolesPage && !library && !automations && <RolesPage team={team} zh={zh} runtimes={runtimes} models={models} openTask={select} toggle={!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>} />}
      {automations && !library && <AutomationPage zh={zh} tasks={controller.tasks} focus={automationFocus} openTask={select} toggle={!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>} />}

      {library && <>
      <header className="task-header">
        {!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>}
        <div><h1>{zh ? '插件' : 'Plugins'}</h1></div>
        <PluginTabs tab={pluginTab} choose={switchPluginTab} zh={zh} />
      </header>
      <PluginLibrary epoch={libraryEpoch} tab={pluginTab} zh={zh} tryPrompt={tryPrompt} /></>}

      <div ref={workspace} className="task-workspace" style={{ display: library || automations || rolesPage ? 'none' : undefined }}><div className="task-conversation-column">      <header className="task-header">
        {!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>}
        {group && task?.mode === 'chat' ? <GroupHeader group={group} team={team} tasks={controller.tasks} zh={zh} open={select} openTopic={(chatId, id) => openTopic(chatId, id)} chat fold={id => void controller.manage(id, 'archive').catch(() => undefined)} unfold={id => void controller.manage(id, 'restore').catch(() => undefined)} remove={async (id, name) => { await controller.manage(id, 'delete', name) }} />
          : group && task ? <TaskTitle group={group} task={task} parent={task.parent ? controller.tasks.find(item => item.id === task.parent!.task_id) : undefined} siblings={task.parent ? controller.tasks.filter(item => item.parent?.task_id === task.parent!.task_id && item.id !== task.id && !item.archived).map(item => { const role = team.roles.find(r => r.id === item.parent!.role); return { id: item.id, name: item.name || item.goal, glyph: role?.avatar.glyph || [...(role?.name || '?')][0] || '?', color: role?.avatar.color, member: role?.name || item.parent!.role } }) : undefined} zh={zh} open={select} openTopic={(chatId, id) => openTopic(chatId, id)} />
          : <div><h1>{task?.name || task?.goal || (controller.id ? (zh ? '正在加载任务…' : 'Loading task…') : (zh ? '新任务' : 'New task'))}</h1></div>}
        {task && task.mode !== 'chat' && !(group && !task.parent) && (!!task.plan?.length || !!controller.snapshot?.active || task.status === 'running' || task.status === 'queued' || !!task.parent) && <><TaskProgressGraph task={task} active={!!controller.snapshot?.active} zh={zh} openTask={select} changeItem={(id, action) => void controller.changeItem(id, action)} /><span className="task-header-spacer" aria-hidden="true" /></>}
        {group && task?.mode !== 'chat' && <GroupMembers group={group} team={team} tasks={controller.tasks} zh={zh} open={select} />}
      </header>{controller.id && !task ? <section className="task-loading"><p role={controller.error ? 'alert' : 'status'}>{controller.error || (zh ? '正在加载任务…' : 'Loading task…')}</p></section> : <PanelBoundary key={`chat:${controller.id || 'new'}`} zh={zh}><TaskConversation key={controller.id || 'new'} task={task} zh={zh} runtime={task ? task.runtime || 'claude-code' : runtimes.draft} openAutomation={openAutomations} openTask={openWork} team={group && task ? { owner: speakerOf(group, task, team.roles, zh), groupOwner: ownerOf(group, team.roles, zh), card: (id, title, topicCard) => <GroupTaskCard id={id} title={title} tasks={controller.tasks} team={team} zh={zh} open={openWork} inTopic={topicCard?.inTopic} onMain={topicCard?.onMain} expanded={topicCard?.expanded} />, gone: id => controller.tasks.some(item => item.id === task.id) && !controller.tasks.some(item => item.id === id), roles: team.roles, mentions: task.mode === 'chat' ? groupMentions(group, controller.tasks, team.roles, zh) : undefined, ...(task.mode === 'chat' ? { placeholder: zh ? `有什么想做的，跟${group.name}说…` : `Tell ${group.name} what you need…`, openTask: (text: string, images: unknown[], files: unknown[]) => teamAPI.openTask(group.id, text, images, files), board: (ctl: { open: (id: string) => void; current?: string }) => <GroupBoard inline current={ctl.current} group={group} team={team} tasks={controller.tasks} zh={zh} open={select} fold={id => void controller.manage(id, 'archive').catch(() => undefined)} unfold={id => void controller.manage(id, 'restore').catch(() => undefined)} remove={async (id, name) => { await controller.manage(id, 'delete', name) }} /> } : !task.parent ? dispatchTeam({ task, tasks: controller.tasks, roles: team.roles, lead: speakerOf(group, task, team.roles, zh), group, active: !!controller.snapshot?.active, zh, openTask: select }) : {}) } : undefined} queued={controller.snapshot?.queued} inbox={inbox} topics={chatTopics} focusTopic={topic && task && topic.chat === task.id ? { id: topic.id, nonce: topic.nonce } : undefined} onboarding={task || group ? undefined : { blocked: onboarding.blocked, card: onboarding.showCard ? <OnboardingCard ob={onboarding} zh={zh} /> : undefined, hero: onboarding.showCard ? undefined : <WelcomeOrbit zh={zh} runtimes={runtimes.runtimes} />, notice: onboarding.stale ? <OnboardingNotice ob={onboarding} zh={zh} /> : undefined }} actions={{ applySnapshot: controller.applySnapshot, approve: () => void controller.approvePlan(), resume: () => void controller.resume(), setCheck: (id, status) => void controller.setCheck(id, status), startNewTask: () => void controller.startNewTask(), dismissNewTask: () => void controller.dismissNewTask() }} workspaceControl={group || task ? undefined : <WorkspacePicker value={workspaceDraft.workspace} choose={workspaceDraft.choose} locked={false} disabled={controller.busy} zh={zh} />} permissionControl={undefined}
 connectorControl={group ? undefined : <ConnectedConnectors zh={zh} />} contextControl={task?.context?.used ? <ContextMeter zh={zh} used={task.context.used} window={task.context.window || 0} /> : undefined} runtimeControl={group ? undefined : <ModelSelector primary quota zh={zh} runtimes={runtimes} models={models} permission={{ value: task?.permission_mode || permissionDraft.mode, choose: value => task ? void controller.setPermissionMode(value) : permissionDraft.choose(value) }} value={task ? { runtime: task.runtime || 'claude-code', model: task.model || '' } : { runtime: runtimes.draft, model: models.value(runtimes.draft) }} choose={choice => { if (task) { const switching = choice.runtime !== (task.runtime || 'claude-code'); void controller.setModel(choice.model, switching && choice.effort === undefined ? task.effort || '' : choice.effort, choice.runtime); return } runtimes.choose(choice.runtime); models.choose(choice.runtime, choice.model); if (choice.effort !== undefined) models.chooseEffort(choice.runtime, choice.effort) }} effort={task ? { value: task.effort || '', choose: value => void controller.setEffort(value) } : { value: models.effort(runtimes.draft), choose: value => models.chooseEffort(runtimes.draft, value) }} task={!!task} active={!!controller.snapshot?.active} disabled={controller.busy || (!!task && !!controller.snapshot?.active)} discovery={discoveryScope(task, task ? undefined : workspaceDraft.workspace)} />} active={!!controller.snapshot?.active} busy={controller.busy} error={controller.error} continueTask={controller.continueTask} send={async (text, images, files, refs) => { const isNew = !controller.id; const result = await controller.send(text, images, isNew ? runtimes.draft : undefined, isNew ? workspaceDraft.workspace?.id : undefined, isNew ? permissionDraft.mode : undefined, isNew ? models.value(runtimes.draft) : undefined, files, undefined, refs); if (result.ok && isNew) onboarding.complete(); return result }} stop={() => void controller.stop()} /></PanelBoundary>}</div></div>
    </main>
    </div>
  </div>
}
