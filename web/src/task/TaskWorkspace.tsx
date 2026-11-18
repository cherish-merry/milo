import { useRef, useState } from 'react'
import { discoveryScope } from './useDiscoveredModels'
import { useChatDraftStore } from '../ChatDrafts'
import { ConnectedConnectors } from './ConnectorLibrary'
import { Archive, ArrowLeft, CalendarClock, CirclePlus, Moon, Plug, PanelLeftClose, PanelLeftOpen, PanelRightClose, PanelRightOpen, Settings, Sun } from 'lucide-react'
import { useTheme } from '../theme'
import { RecentMenu } from '../RecentMenu'
import { TaskFolderList } from './TaskFolders'
import { useConfirmation } from '../Confirmation'
import { useI18n } from '../i18n'
import { Avatar, useAccount } from '../Account'
import { RuntimeSettings, useTaskRuntimes } from './RuntimeSettings'
import { ModelSelector, useTaskModels } from './ModelSelector'
import { ContextMeter } from './ContextMeter'
import { WorkspacePicker, useWorkspaceDraft } from './WorkspacePicker'
import { PermissionModePicker, usePermissionModeDraft } from './PermissionModePicker'
import { useTasks } from './useTasks'
import { useTaskAttention } from './attention'
import { TaskConversation } from './TaskConversation'
import { TaskProgress } from './TaskProgress'
import { PanelBoundary } from './PanelBoundary'
import { PluginLibrary, PluginTabs, usePluginTab } from './PluginLibrary'
import type { FlowSummary } from '../model'
import { PanelResize, savedNumber, savedOpen, savePreference } from './PanelResize'
import { AutomationPage } from './Automations'
import { useFeatures } from './features'
import './tasks.css'
// 有成果计划、产出、交付检查或参考 Flow 时才打开右侧工作区；普通问答和对话模式的任务只保留对话。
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
  const theme = useTheme()
  // 成果模式（Beta）关闭时新任务只做对话；已有任务按创建时的模式展示。
  const outcomes = useFeatures().outcomes
  const [sidebar, updateSidebar] = useState(() => savedOpen('milo.task.sidebar-open', window.innerWidth > 800))
  function setSidebar(open: boolean) { updateSidebar(open); savePreference('milo.task.sidebar-open', String(open)) }
  const [results, updateResults] = useState(() => savedOpen('milo.task.results-open', true))
  function setResults(open: boolean) { updateResults(open); savePreference('milo.task.results-open', String(open)) }
  const [sidebarWidth, setSidebarWidth] = useState(() => savedNumber('milo.task.sidebar-width', 248, 200, 360))
  const [restoreError, setRestoreError] = useState('')
  const [restoring, setRestoring] = useState('')
  const [archived, setArchived] = useState(false)
  const workspace = useRef<HTMLDivElement>(null)
  const [chatWidth, setChatWidth] = useState(() => {
    try { const n = Number(localStorage.getItem('milo.task.chat-width')); return n >= 30 && n <= 70 ? n : 60 } catch { return 60 }
  })
  function resize(value: number) {
    const next = Math.max(30, Math.min(70, value))
    setChatWidth(next)
    try { localStorage.setItem('milo.task.chat-width', String(next)) } catch { /* Storage may be unavailable. */ }
  }
  function position(clientX: number) {
    const box = workspace.current?.getBoundingClientRect()
    return box?.width ? (clientX - box.left) / box.width * 100 : chatWidth
  }
  const [library, setLibrary] = useState(false)
  const [automations, setAutomations] = useState(false), [automationFocus, setAutomationFocus] = useState<{ id: string }>()
  // 打开自动化页；从对话里的来源标签进入时定位到那条自动化。
  function openAutomations(id?: string) {
    void leaveLibrary(() => { setLibrary(false); setAutomations(true); setAutomationFocus(id ? { id } : undefined); if (window.innerWidth <= 800) setSidebar(false) })
  }
  const [libraryEpoch, setLibraryEpoch] = useState(0)
  const [openFlow, setOpenFlow] = useState<string>()
  const [savedPluginTab, choosePluginTab] = usePluginTab()
  const pluginTab = !outcomes && savedPluginTab === 'flows' ? 'skills' : savedPluginTab
  // 再次点击「插件」回到分区首屏，而不是停在上次打开的 Flow 编辑器或技能详情。
  function openPlugins() {
    void leaveLibrary(() => { if (library) setLibraryEpoch(value => value + 1); setLibrary(true); setAutomations(false); if (window.innerWidth <= 800) setSidebar(false) })
  }
  function switchPluginTab(value: typeof pluginTab) { if (value !== pluginTab) void leaveLibrary(() => choosePluginTab(value)) }
  // 从任务沉淀的 Flow 直接在编辑器里打开，继续调整环节和连线。
  function showFlow(id: string) {
    setOpenFlow(id); choosePluginTab('flows'); setLibraryEpoch(value => value + 1); setLibrary(true); setAutomations(false)
  }
  async function saveAsFlow() {
    const saved = await controller.saveAsFlow()
    if (saved) showFlow(saved.id)
  }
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
  const taskWorkspace = hasTaskWorkspace(task)
  const chatOnly = task ? task.mode === 'chat' : !outcomes
  function select(id: string) { void leaveLibrary(() => { setLibrary(false); setAutomations(false); controller.select(id); if (window.innerWidth <= 800) setSidebar(false) }) }
  useTaskAttention(controller.tasks, library || automations || settings ? '' : controller.id)
  // 连接器的「去试试」：打开新任务并填好示例，由用户确认后再发送。
  const writeDraft = useChatDraftStore()
  function tryPrompt(text: string) { writeDraft('task:new', text); select('') }
  // 关闭流程直接删除它的节点和产出，不保留存档，因此先确认。
  async function removeFlow(nodeIDs: string[], title: string) {
    if (!await confirm(zh ? `关闭流程「${title}」会直接删除它的 ${nodeIDs.length} 个节点和相关产出，无法恢复。继续？` : `Closing “${title}” permanently deletes its ${nodeIDs.length} node(s) and related deliverables. Continue?`)) return
    await controller.deleteWorkflow(nodeIDs)
  }
  return <div className={`task-app ${sidebar ? '' : 'task-sidebar-closed'}`}>
    {confirmation}
    {settings && <RuntimeSettings controller={runtimes} zh={zh} close={() => setSettings(false)} />}
    <div className="task-shell" hidden={settings}>
    <aside id="task-list-panel" style={{ width: sidebarWidth }} className={`task-sidebar ${sidebar ? 'is-open' : ''}`}><header><button className="icon-button" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(false)}><PanelLeftClose size={18} /></button><b>Milo</b></header><div className="task-sidebar-nav"><button className="task-nav-entry" title={zh ? '新建任务' : 'New task'} aria-current={!library && !automations && !controller.id ? 'page' : undefined} onClick={() => select('')}><CirclePlus size={18} aria-hidden="true" />{zh ? '新建' : 'New'}</button><button className="task-nav-entry" aria-current={automations ? 'page' : undefined} onClick={() => openAutomations()}><CalendarClock size={18} aria-hidden="true" />{zh ? '自动化' : 'Automations'}</button><button className="task-nav-entry" aria-current={library ? 'page' : undefined} onClick={openPlugins}><Plug size={18} aria-hidden="true" />{zh ? '插件' : 'Plugins'}</button></div><div className="task-list-heading"><h2>{archived ? (zh ? '已归档' : 'Archived') : (zh ? '全部任务' : 'All tasks')}</h2><button type="button" title={archived ? (zh ? '返回任务' : 'Back to tasks') : (zh ? '查看已归档' : 'View archived tasks')} aria-label={archived ? (zh ? '返回任务' : 'Back to tasks') : (zh ? '查看已归档' : 'View archived tasks')} onClick={() => setArchived(!archived)}>{archived ? <ArrowLeft size={17} /> : <Archive size={17} />}</button></div><nav aria-label={zh ? '任务列表' : 'Task list'}><TaskFolderList tasks={controller.tasks.filter(item => !!item.archived === archived)} zh={zh} selectedId={library || automations ? undefined : controller.id} open={item => select(item.id)} actions={item => <><RecentMenu name={item.name || item.goal} maxNameLength={200} pinned={item.pinned} indicator={false} act={(action, name) => controller.manage(item.id, action, name)} />{archived && <button className="task-list-restore" disabled={!!restoring} onClick={() => { setRestoring(item.id); setRestoreError(''); void controller.manage(item.id, 'restore').catch(e => setRestoreError((e as Error).message)).finally(() => setRestoring('')) }}>{zh ? '恢复' : 'Restore'}</button>}</>} /></nav>{restoreError && <p role="alert" className="task-action-error">{restoreError}</p>}<footer className="task-sidebar-footer">{session?.account.signed_in
      // 用 Google 登录了推理服务时左下角是账号：头像和姓名，点开是设置（账号在设置的最上面）。
      ? <button type="button" className="task-settings-entry task-account-entry" title={`${session.account.account || ''} · ${zh ? '设置' : 'Settings'}`} aria-label={`${session.account.name || session.account.account || ''} · ${zh ? '设置' : 'Settings'}`} onClick={() => setSettings(true)}><Avatar account={session.account} size={24} /><span>{session.account.name || session.account.account}</span></button>
      : <button type="button" className="task-settings-entry" title={zh ? '设置' : 'Settings'} onClick={() => setSettings(true)}><Settings size={18} aria-hidden="true" /><span>{zh ? '设置' : 'Settings'}</span></button>}<button type="button" className="task-theme-toggle" title={theme.resolved === 'dark' ? (zh ? '切换到浅色' : 'Switch to light') : (zh ? '切换到深色' : 'Switch to dark')} aria-label={theme.resolved === 'dark' ? (zh ? '切换到浅色' : 'Switch to light') : (zh ? '切换到深色' : 'Switch to dark')} onClick={() => theme.setMode(theme.resolved === 'dark' ? 'light' : 'dark')}>{theme.resolved === 'dark' ? <Sun size={17} aria-hidden="true" /> : <Moon size={17} aria-hidden="true" />}</button></footer></aside>
    {sidebar && <PanelResize className="task-sidebar-divider" label={zh ? '调整任务列表宽度' : 'Resize task list'} controls="task-list-panel" value={sidebarWidth} min={200} max={360} change={value => { setSidebarWidth(value); savePreference('milo.task.sidebar-width', value) }} position={x => x - (document.querySelector('.task-app')?.getBoundingClientRect().left || 0)} />}
    {sidebar && <button className="task-backdrop mobile-only" aria-label={zh ? '关闭导航' : 'Close navigation'} onClick={() => setSidebar(false)} />}
    <main className="task-main">

      {automations && !library && <AutomationPage zh={zh} tasks={controller.tasks} focus={automationFocus} openTask={select} toggle={!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>} />}

      {library && <>
      <header className="task-header">
        {!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>}
        <div><h1>{zh ? '插件' : 'Plugins'}</h1></div>
        <PluginTabs tab={pluginTab} choose={switchPluginTab} zh={zh} flows={outcomes} />
      </header>
      <PluginLibrary epoch={libraryEpoch} tab={pluginTab} zh={zh} onDirty={setFlowDirty} tryPrompt={tryPrompt} openFlow={openFlow} /></>}

      <div ref={workspace} className={`task-workspace ${taskWorkspace && results ? 'results-open' : ''}`} style={{ display: library || automations ? 'none' : undefined, gridTemplateColumns: taskWorkspace && results ? `${chatWidth}fr 8px ${100 - chatWidth}fr` : undefined }}><div className="task-conversation-column">      <header className="task-header">
        {!sidebar && <button className="task-panels-toggle" aria-controls="task-list-panel" aria-label={t('nav.toggle')} aria-expanded={sidebar} onClick={() => setSidebar(!sidebar)}><PanelLeftOpen size={18} /></button>}
        <div><h1>{task?.name || task?.goal || (controller.id ? (zh ? '正在加载任务…' : 'Loading task…') : (zh ? '新任务' : 'New task'))}</h1></div>
        {taskWorkspace && !library && !results && <button className="task-results-toggle" aria-label={zh ? '显示任务工作区' : 'Show task workspace'} aria-controls="task-results-panel" aria-expanded={false} onClick={() => setResults(true)}><PanelRightOpen size={18} /></button>}
      </header>{controller.id && !task ? <section className="task-loading"><p role={controller.error ? 'alert' : 'status'}>{controller.error || (zh ? '正在加载任务…' : 'Loading task…')}</p></section> : <PanelBoundary key={`chat:${controller.id || 'new'}`} zh={zh}><TaskConversation key={controller.id || 'new'} task={task} zh={zh} panelOpen={taskWorkspace && results} runtime={task ? task.runtime || 'claude-code' : runtimes.draft} flowUpdate={controller.snapshot?.flow_update} openAutomation={openAutomations} queued={controller.snapshot?.queued} actions={{ applySnapshot: controller.applySnapshot, approve: () => void controller.approvePlan(), resume: () => void controller.resume(), answerGate: (nodeID, decision) => void controller.answerGate(nodeID, decision), skipStep: nodeID => void controller.skipStep(nodeID), addStep: title => { if (task) void controller.continueTask(task.id, zh ? `请为参考 Flow 的环节「${title}」补上成果，补好后计划仍保持待确认，等我确认。` : `Add an outcome for the reference step “${title}”. Keep the plan proposed for my confirmation.`, zh ? `要求补上环节「${title}」` : `Asked to add step “${title}”`) }, startNewTask: () => void controller.startNewTask(), dismissNewTask: () => void controller.dismissNewTask() }} workspaceControl={<WorkspacePicker value={task ? task.workspace : workspaceDraft.workspace} choose={workspaceDraft.choose} locked={!!task} disabled={controller.busy} zh={zh} />} permissionControl={<PermissionModePicker value={task?.permission_mode || permissionDraft.mode} choose={value => task ? void controller.setPermissionMode(value) : permissionDraft.choose(value)} runtime={task?.runtime || runtimes.draft} locked={false} disabled={controller.busy || !!controller.snapshot?.active} zh={zh} />}
 connectorControl={<ConnectedConnectors zh={zh} />} contextControl={task?.context?.used ? <ContextMeter zh={zh} used={task.context.used} window={task.context.window || 0} /> : undefined} runtimeControl={<ModelSelector zh={zh} runtimes={runtimes} models={models} value={task ? { runtime: task.runtime || 'claude-code', model: task.model || '' } : { runtime: runtimes.draft, model: models.value(runtimes.draft) }} choose={choice => { if (task) { const switching = choice.runtime !== (task.runtime || 'claude-code'); void controller.setModel(choice.model, switching && choice.effort === undefined ? task.effort || '' : choice.effort, choice.runtime); return } runtimes.choose(choice.runtime); models.choose(choice.runtime, choice.model); if (choice.effort !== undefined) models.chooseEffort(choice.runtime, choice.effort) }} effort={task ? { value: task.effort || '', choose: value => void controller.setEffort(value) } : { value: models.effort(runtimes.draft), choose: value => models.chooseEffort(runtimes.draft, value) }} task={!!task} active={!!controller.snapshot?.active} disabled={controller.busy || (!!task && !!controller.snapshot?.active)} discovery={discoveryScope(task, task ? undefined : workspaceDraft.workspace)} />} flow={chatOnly ? undefined : controller.id ? { selected: task?.flow_reference ? { id: task.flow_reference.flow_id, name: task.flow_reference.name, version: task.flow_reference.version } : undefined, choose: value => void controller.setFlow(value?.id), refresh: task?.flow_reference ? () => void controller.setFlow(task.flow_reference!.flow_id) : undefined } : { selected: flow, choose: chooseFlow }} active={!!controller.snapshot?.active} busy={controller.busy} error={controller.error} continueTask={controller.continueTask} send={async (text, images, files) => { const isNew = !controller.id, selectedFlow = flow; const result = await controller.send(text, images, isNew && !chatOnly ? selectedFlow?.id : undefined, isNew ? runtimes.draft : undefined, isNew ? workspaceDraft.workspace?.id : undefined, isNew ? permissionDraft.mode : undefined, isNew ? models.value(runtimes.draft) : undefined, files); if (result.ok && isNew) { setFlow(current => { if (current?.id === selectedFlow?.id) { localStorage.removeItem('milo.task.draft.flow'); return undefined } return current }); } return result }} stop={() => void controller.stop()} /></PanelBoundary>}</div>{taskWorkspace && results && <PanelResize label={zh ? '调整对话与结果宽度' : 'Resize chat and results'} controls="task-results-panel" value={chatWidth} min={30} max={70} change={resize} position={position} />}{taskWorkspace && task && <aside id="task-results-panel" hidden={!results} className="task-results-panel" aria-label={zh ? '任务工作区' : 'Task workspace'}><header className="task-results-heading"><h2>{zh ? '成果与交付' : 'Outcomes & delivery'}</h2><button className="task-results-close" aria-label={zh ? '收起任务工作区' : 'Collapse task workspace'} aria-controls="task-results-panel" aria-expanded={true} onClick={() => setResults(false)}><PanelRightClose size={18} /></button></header><div className="task-results-body"><PanelBoundary key={`panel:${task.id}`} zh={zh}><TaskProgress key={task.id} task={task} active={!!controller.snapshot?.active} busy={controller.busy} actions={{ approve: () => void controller.approvePlan(), resume: () => void controller.resume(), answerGate: (nodeID, decision) => void controller.answerGate(nodeID, decision), skipStep: nodeID => void controller.skipStep(nodeID), addStep: title => { if (task) void controller.continueTask(task.id, zh ? `请为参考 Flow 的环节「${title}」补上成果，补好后计划仍保持待确认，等我确认。` : `Add an outcome for the reference step “${title}”. Keep the plan proposed for my confirmation.`, zh ? `要求补上环节「${title}」` : `Asked to add step “${title}”`) }, setCheck: (id, status) => void controller.setCheck(id, status), saveAsFlow: () => void saveAsFlow(), draftFlow: update => void controller.draftFlow(update), openFlow: id => void leaveLibrary(() => showFlow(id)), fixFlowDraft: problem => { if (task) void controller.continueTask(task.id, zh ? `Flow 草稿没能保存：${problem}\n请按「沉淀为 Flow」的要求修正草稿文件，其他内容不用改。` : `The Flow draft could not be saved: ${problem}\nFix the draft file following the Save as Flow instructions; leave everything else as is.`, zh ? '要求修正 Flow 草稿' : 'Asked to fix the Flow draft') } }} resolvedReference={controller.snapshot?.resolved_reference} zh={zh} removeFlow={controller.snapshot?.active ? undefined : (nodeIDs, title) => void removeFlow(nodeIDs, title)} /></PanelBoundary></div></aside>}</div>
    </main>
    </div>
  </div>
}
