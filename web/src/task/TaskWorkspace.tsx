import { useMemo, useRef, useState } from 'react'
import { discoveryScope } from './useDiscoveredModels'
import { useChatDraftStore } from '../ChatDrafts'
import { ConnectedConnectors } from './ConnectorLibrary'
import { Archive, ArrowLeft, CalendarClock, CirclePlus, Moon, Plug, PanelLeftClose, PanelLeftOpen, Settings, Sun, Users } from 'lucide-react'
import { useTeam } from './team'
import { CreateGroupDialog, GroupHeader, GroupMembers, GroupSection, GroupTaskCard, RolesPage, TaskTitle, groupMentions, ownerOf, speakerOf } from './TeamViews'
import { useTheme } from '../theme'
import { RecentMenu } from '../RecentMenu'
import { TaskFolderList } from './TaskFolders'
import { SidebarEmpty, SidebarHeading } from './Sidebar'
import { useConfirmation } from '../Confirmation'
import { useI18n } from '../i18n'
import { Avatar, useAccount } from '../Account'
import { RuntimeSettings, useTaskRuntimes } from './RuntimeSettings'
import { ModelSelector, useTaskModels } from './ModelSelector'
import { ContextMeter } from './ContextMeter'
import { WorkspacePicker, useWorkspaceDraft } from './WorkspacePicker'
import { PermissionModePicker, usePermissionModeDraft } from './PermissionModePicker'
import { useTasks } from './useTasks'
import { useGroupAttention, useTaskAttention } from './attention'
import { TaskConversation } from './TaskConversation'
import { buildTopics, useInbox } from './Topics'
import { OnboardingCard, OnboardingNotice, WelcomeSamples, useOnboarding } from './Onboarding'
import { TaskProgressGraph } from './TaskProgressGraph'
import { PanelBoundary } from './PanelBoundary'
import { PluginLibrary, PluginTabs, usePluginTab } from './PluginLibrary'
import type { FlowSummary } from '../model'
import { PanelResize, savedNumber, savedOpen, savePreference } from './PanelResize'
import { AutomationPage } from './Automations'
import { useFeatures } from './features'
import './tasks.css'
// 左栏的视觉在 sidebar.css，要排在 tasks.css 之后。
import './sidebar.css'
// 成果模式的任务：对话顶部有进度图、输入框顶边有标签页，没有右侧面板。
export function hasTaskWorkspace(task?: import('./model').Task) {
  if (!task || task.mode === 'chat') return false
  return !!task.flow_reference || (task.plan?.length || 0) > 0 || !!task.artifacts?.length || !!task.outputs?.length || !!task.schedules?.length
}
export function TaskWorkspace() {
  const { locale, t } = useI18n(), zh = locale === 'zh-CN', session = useAccount()
  const controller = useTasks(locale)
  const workspaceDraft = useWorkspaceDraft()
  const permissionDraft = usePermissionModeDraft()
  const runtimes = useTaskRuntimes(), models = useTaskModels(), [settings, setSettings] = useState(false)
  // 首次启动引导：保证至少接上一个运行时再发第一条消息（见 Onboarding.tsx）。
  const onboarding = useOnboarding({ runtimes, currentRuntime: runtimes.draft, chooseRuntime: runtimes.choose })
  const theme = useTheme()
  // 成果模式（Beta）关闭时新任务只做对话；已有任务按创建时的模式展示。
  const outcomes = useFeatures().outcomes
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
  const [openFlow] = useState<string>()
  const [savedPluginTab, choosePluginTab] = usePluginTab()
  const pluginTab = !outcomes && savedPluginTab === 'flows' ? 'skills' : savedPluginTab
  // 再次点击「插件」回到分区首屏，而不是停在上次打开的 Flow 编辑器或技能详情。
  function openPlugins() {
    void leaveLibrary(() => { if (library) setLibraryEpoch(value => value + 1); setLibrary(true); setRolesPage(false); setAutomations(false); if (window.innerWidth <= 800) setSidebar(false) })
  }
  function switchPluginTab(value: typeof pluginTab) { if (value !== pluginTab) void leaveLibrary(() => choosePluginTab(value)) }
  const [flowDirty, setFlowDirty] = useState(false)
  const { confirm, confirmation } = useConfirmation()
  async function leaveLibrary(action: () => void) {
    if (flowDirty && !await confirm(zh ? '放弃尚未保存的流程修改？' : 'Discard unsaved flow changes?')) return
    setFlowDirty(false); action()
  }
  const [flow, setFlow] = useState<Pick<FlowSummary, 'id' | 'name'> | undefined>(() => {
    try { const value = JSON.parse(localStorage.getItem('milo.task.draft.flow') || 'null'); return value && typeof value.id === 'string' && typeof value.name === 'string' ? value : undefined } catch { return undefined }
  })
  function chooseFlow(value?: Pick<FlowSummary, 'id' | 'name'>) { setFlow(value); if (value) localStorage.setItem('milo.task.draft.flow', JSON.stringify(value)); else localStorage.removeItem('milo.task.draft.flow') }
  const task = controller.snapshot?.task
  const chatOnly = task ? task.mode === 'chat' : !outcomes
  function select(id: string) { void leaveLibrary(() => { setLibrary(false); setRolesPage(false); setAutomations(false); controller.select(id); if (window.innerWidth <= 800) setSidebar(false) }) }
  // 群聊是话题流：收件箱（等你做的事）由话题里 @你 的回复承载；openTopic 回到群聊并在对话里展开那个话题。
  const inbox = useInbox(controller.snapshot?.inbox, zh)
  const [topic, setTopic] = useState<{ chat: string; id: string; nonce: number }>()
  function openTopic(chatId: string, id: string) { if (controller.id !== chatId) select(chatId); setTopic({ chat: chatId, id, nonce: Date.now() }) }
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
  // 连接器的「去试试」：打开新任务并填好示例，由用户确认后再发送。
  const writeDraft = useChatDraftStore()
  function tryPrompt(text: string) { writeDraft('task:new', text); select('') }
  return <div className={`task-app ${sidebar ? '' : 'task-sidebar-closed'}`}>
    {confirmation}
    {settings && <RuntimeSettings controller={runtimes} onboarding={onboarding} zh={zh} close={() => setSettings(false)} />}
    <div className="task-shell" hidden={settings}>
    <aside id="task-list-panel" style={{ width: sidebarWidth }} className={`task-sidebar ${sidebar ? 'is-open' : ''}`}><header><button className="icon-button" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(false)}><PanelLeftClose size={18} /></button><b>Milo</b></header><div className="task-sidebar-nav"><button className="task-nav-entry" title={zh ? '新建任务' : 'New task'} aria-current={!library && !automations && !rolesPage && !controller.id ? 'page' : undefined} onClick={() => select('')}><CirclePlus size={18} aria-hidden="true" />{zh ? '新建' : 'New'}</button><button className="task-nav-entry" aria-current={automations ? 'page' : undefined} onClick={() => openAutomations()}><CalendarClock size={18} aria-hidden="true" />{zh ? '自动化' : 'Automations'}</button><button className="task-nav-entry" aria-current={library ? 'page' : undefined} onClick={openPlugins}><Plug size={18} aria-hidden="true" />{zh ? '插件' : 'Plugins'}</button><button className="task-nav-entry" aria-current={rolesPage ? 'page' : undefined} onClick={openRoles}><Users size={18} aria-hidden="true" />{zh ? '角色' : 'Roles'}</button></div><div className="task-sidebar-scroll">{!archived && <GroupSection team={team} tasks={controller.tasks} zh={zh} selectedId={library || automations || rolesPage ? undefined : controller.id} open={openWork} openTopic={(chatId, id) => openTopic(chatId, id)} create={() => setGroupDialog(true)} />}<nav className="sidebar-section" aria-label={zh ? '任务列表' : 'Task list'}><SidebarHeading title={archived ? (zh ? '已归档' : 'Archived') : (zh ? '任务' : 'Tasks')} action={{ label: archived ? (zh ? '返回任务' : 'Back to tasks') : (zh ? '查看已归档' : 'View archived tasks'), icon: archived ? <ArrowLeft size={14} /> : <Archive size={14} />, onClick: () => setArchived(!archived) }} />{shown.length ? <TaskFolderList tasks={shown} zh={zh} selectedId={library || automations || rolesPage ? undefined : controller.id} open={item => select(item.id)} actions={item => <><RecentMenu name={item.name || item.goal} maxNameLength={200} pinned={item.pinned} indicator={false} act={(action, name) => controller.manage(item.id, action, name)} />{archived && <button className="task-list-restore" disabled={!!restoring} onClick={() => { setRestoring(item.id); setRestoreError(''); void controller.manage(item.id, 'restore').catch(e => setRestoreError((e as Error).message)).finally(() => setRestoring('')) }}>{zh ? '恢复' : 'Restore'}</button>}</>} /> : <SidebarEmpty>{archived ? (zh ? '没有已归档的任务。' : 'No archived tasks.') : (zh ? '还没有任务。发出的第一条消息就是第一个任务。' : 'No tasks yet. Your first message starts the first task.')}</SidebarEmpty>}{restoreError && <p role="alert" className="task-action-error">{restoreError}</p>}</nav></div><footer className="task-sidebar-footer">{session?.account.signed_in
      // 用 Google 登录了推理服务时左下角是账号：头像和姓名，点开是设置（账号在设置的最上面）。
      ? <button type="button" className="task-settings-entry task-account-entry" title={`${session.account.account || ''} · ${zh ? '设置' : 'Settings'}`} aria-label={`${session.account.name || session.account.account || ''} · ${zh ? '设置' : 'Settings'}`} onClick={() => setSettings(true)}><Avatar account={session.account} size={24} /><span>{session.account.name || session.account.account}</span></button>
      : <button type="button" className="task-settings-entry" title={zh ? '设置' : 'Settings'} onClick={() => setSettings(true)}><Settings size={18} aria-hidden="true" /><span>{zh ? '设置' : 'Settings'}</span></button>}<button type="button" className="task-theme-toggle" title={theme.resolved === 'dark' ? (zh ? '切换到浅色' : 'Switch to light') : (zh ? '切换到深色' : 'Switch to dark')} aria-label={theme.resolved === 'dark' ? (zh ? '切换到浅色' : 'Switch to light') : (zh ? '切换到深色' : 'Switch to dark')} onClick={() => theme.setMode(theme.resolved === 'dark' ? 'light' : 'dark')}>{theme.resolved === 'dark' ? <Sun size={17} aria-hidden="true" /> : <Moon size={17} aria-hidden="true" />}</button></footer></aside>
    {sidebar && <PanelResize className="task-sidebar-divider" label={zh ? '调整任务列表宽度' : 'Resize task list'} controls="task-list-panel" value={sidebarWidth} min={200} max={360} change={value => { setSidebarWidth(value); savePreference('milo.task.sidebar-width', value) }} position={x => x - (document.querySelector('.task-app')?.getBoundingClientRect().left || 0)} />}
    {sidebar && <button className="task-backdrop mobile-only" aria-label={zh ? '关闭导航' : 'Close navigation'} onClick={() => setSidebar(false)} />}
    <main className="task-main">

      {groupDialog && <CreateGroupDialog team={team} zh={zh} close={() => setGroupDialog(false)} created={value => { setGroupDialog(false); if (value.chat_task) select(value.chat_task) }} />}
      {rolesPage && !library && !automations && <RolesPage team={team} zh={zh} runtimes={runtimes} models={models} openTask={select} toggle={!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>} />}
      {automations && !library && <AutomationPage zh={zh} tasks={controller.tasks} focus={automationFocus} openTask={select} toggle={!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>} />}

      {library && <>
      <header className="task-header">
        {!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>}
        <div><h1>{zh ? '插件' : 'Plugins'}</h1></div>
        <PluginTabs tab={pluginTab} choose={switchPluginTab} zh={zh} flows={outcomes} />
      </header>
      <PluginLibrary epoch={libraryEpoch} tab={pluginTab} zh={zh} onDirty={setFlowDirty} tryPrompt={tryPrompt} openFlow={openFlow} /></>}

      <div ref={workspace} className="task-workspace" style={{ display: library || automations || rolesPage ? 'none' : undefined }}><div className="task-conversation-column">      <header className="task-header">
        {!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>}
        {group && task?.mode === 'chat' ? <GroupHeader group={group} team={team} tasks={controller.tasks} zh={zh} open={select} openTopic={(chatId, id) => openTopic(chatId, id)} chat fold={id => void controller.manage(id, 'archive').catch(() => undefined)} unfold={id => void controller.manage(id, 'restore').catch(() => undefined)} />
          : group && task ? <TaskTitle group={group} task={task} parent={task.parent ? controller.tasks.find(item => item.id === task.parent!.task_id) : undefined} siblings={task.parent ? controller.tasks.filter(item => item.parent?.task_id === task.parent!.task_id && item.id !== task.id && !item.archived).map(item => { const role = team.roles.find(r => r.id === item.parent!.role); return { id: item.id, name: item.name || item.goal, glyph: role?.avatar.glyph || [...(role?.name || '?')][0] || '?', color: role?.avatar.color, member: role?.name || item.parent!.role } }) : undefined} zh={zh} open={select} openTopic={(chatId, id) => openTopic(chatId, id)} />
          : <div><h1>{task?.name || task?.goal || (controller.id ? (zh ? '正在加载任务…' : 'Loading task…') : (zh ? '新任务' : 'New task'))}</h1></div>}
        {task && task.mode !== 'chat' && (!!task.plan?.length || !!controller.snapshot?.active || task.status === 'running' || task.status === 'queued' || !!task.parent) && <><TaskProgressGraph task={task} active={!!controller.snapshot?.active} zh={zh} openTask={select} /><span className="task-header-spacer" aria-hidden="true" /></>}
        {group && task?.mode !== 'chat' && <GroupMembers group={group} team={team} tasks={controller.tasks} zh={zh} open={select} />}
      </header>{controller.id && !task ? <section className="task-loading"><p role={controller.error ? 'alert' : 'status'}>{controller.error || (zh ? '正在加载任务…' : 'Loading task…')}</p></section> : <PanelBoundary key={`chat:${controller.id || 'new'}`} zh={zh}><TaskConversation key={controller.id || 'new'} task={task} zh={zh} runtime={task ? task.runtime || 'claude-code' : runtimes.draft} flowUpdate={controller.snapshot?.flow_update} openAutomation={openAutomations} openTask={openWork} team={group && task ? { owner: speakerOf(group, task, team.roles, zh), groupOwner: ownerOf(group, team.roles, zh), card: (id, title, topicCard) => <GroupTaskCard id={id} title={title} tasks={controller.tasks} team={team} zh={zh} open={openWork} inTopic={topicCard?.inTopic} onMain={topicCard?.onMain} expanded={topicCard?.expanded} />, roles: team.roles, mentions: task.mode === 'chat' ? groupMentions(group, controller.tasks, team.roles, zh) : undefined } : undefined} queued={controller.snapshot?.queued} inbox={inbox} topics={chatTopics} focusTopic={topic && task && topic.chat === task.id ? { id: topic.id, nonce: topic.nonce } : undefined} onboarding={task || group ? undefined : { blocked: onboarding.blocked, card: onboarding.showCard ? <OnboardingCard ob={onboarding} zh={zh} /> : undefined, guide: <WelcomeSamples zh={zh} workspaceEmpty={!workspaceDraft.workspace} fill={text => writeDraft('task:new', text)} />, notice: onboarding.stale ? <OnboardingNotice ob={onboarding} zh={zh} /> : undefined }} actions={{ applySnapshot: controller.applySnapshot, approve: () => void controller.approvePlan(), resume: () => void controller.resume(), answerGate: (nodeID, decision) => void controller.answerGate(nodeID, decision), skipStep: nodeID => void controller.skipStep(nodeID), addStep: title => { if (task) void controller.continueTask(task.id, zh ? `请为参考 Flow 的环节「${title}」补上成果，补好后计划仍保持待确认，等我确认。` : `Add an outcome for the reference step “${title}”. Keep the plan proposed for my confirmation.`, zh ? `要求补上环节「${title}」` : `Asked to add step “${title}”`) }, setCheck: (id, status) => void controller.setCheck(id, status), startNewTask: () => void controller.startNewTask(), dismissNewTask: () => void controller.dismissNewTask() }} workspaceControl={group ? undefined : <WorkspacePicker value={task ? task.workspace : workspaceDraft.workspace} choose={workspaceDraft.choose} locked={!!task} disabled={controller.busy} zh={zh} />} permissionControl={group ? undefined : <PermissionModePicker value={task?.permission_mode || permissionDraft.mode} choose={value => task ? void controller.setPermissionMode(value) : permissionDraft.choose(value)} runtime={task?.runtime || runtimes.draft} locked={false} disabled={controller.busy || !!controller.snapshot?.active} zh={zh} />}
 connectorControl={group ? undefined : <ConnectedConnectors zh={zh} />} contextControl={task?.context?.used ? <ContextMeter zh={zh} used={task.context.used} window={task.context.window || 0} /> : undefined} runtimeControl={group ? undefined : <ModelSelector zh={zh} runtimes={runtimes} models={models} value={task ? { runtime: task.runtime || 'claude-code', model: task.model || '' } : { runtime: runtimes.draft, model: models.value(runtimes.draft) }} choose={choice => { if (task) { const switching = choice.runtime !== (task.runtime || 'claude-code'); void controller.setModel(choice.model, switching && choice.effort === undefined ? task.effort || '' : choice.effort, choice.runtime); return } runtimes.choose(choice.runtime); models.choose(choice.runtime, choice.model); if (choice.effort !== undefined) models.chooseEffort(choice.runtime, choice.effort) }} effort={task ? { value: task.effort || '', choose: value => void controller.setEffort(value) } : { value: models.effort(runtimes.draft), choose: value => models.chooseEffort(runtimes.draft, value) }} task={!!task} active={!!controller.snapshot?.active} disabled={controller.busy || (!!task && !!controller.snapshot?.active)} discovery={discoveryScope(task, task ? undefined : workspaceDraft.workspace)} />} flow={chatOnly ? undefined : controller.id ? { selected: task?.flow_reference ? { id: task.flow_reference.flow_id, name: task.flow_reference.name, version: task.flow_reference.version } : undefined, choose: value => void controller.setFlow(value?.id), refresh: task?.flow_reference ? () => void controller.setFlow(task.flow_reference!.flow_id) : undefined } : { selected: flow, choose: chooseFlow }} active={!!controller.snapshot?.active} busy={controller.busy} error={controller.error} continueTask={controller.continueTask} send={async (text, images, files) => { const isNew = !controller.id, selectedFlow = flow; const result = await controller.send(text, images, isNew && !chatOnly ? selectedFlow?.id : undefined, isNew ? runtimes.draft : undefined, isNew ? workspaceDraft.workspace?.id : undefined, isNew ? permissionDraft.mode : undefined, isNew ? models.value(runtimes.draft) : undefined, files); if (result.ok && isNew) { onboarding.complete(); setFlow(current => { if (current?.id === selectedFlow?.id) { localStorage.removeItem('milo.task.draft.flow'); return undefined } return current }); } return result }} stop={() => void controller.stop()} /></PanelBoundary>}</div></div>
    </main>
    </div>
  </div>
}
