import { useEffect, useMemo, useRef, useState } from 'react'
import { ArrowLeft, ChevronRight, Menu, Monitor, Moon, PenSquare, Sun, X } from 'lucide-react'
import { Automation as CalendarClock, Plugin as Plug, Roles as Users } from '../ui/MiloIcons'
import { MiloMark } from '../ui/BrandIcons'
import { useI18n } from '../i18n'
import { useTheme } from '../theme'
import { useChatDraftStore } from '../ChatDrafts'
import { RecentMenu } from '../RecentMenu'
import { useTasks } from '../task/useTasks'
import { teamAPI, useTeam } from '../task/team'
import { useTaskRuntimes } from '../task/RuntimeSettings'
import { ModelSelector, useTaskModels } from '../task/ModelSelector'
import { WorkspacePicker, useWorkspaceDraft } from '../task/WorkspacePicker'
import { usePermissionModeDraft } from '../task/PermissionModePicker'
import { discoveryScope } from '../task/useDiscoveredModels'
import { ContextMeter } from '../task/ContextMeter'
import { ConnectedConnectors } from '../task/ConnectorLibrary'
import { TaskConversation } from '../task/TaskConversation'
import { buildTopics, useInbox } from '../task/Topics'
import { OnboardingCard, OnboardingNotice, WelcomeOrbit, useOnboarding } from '../task/Onboarding'
import { dispatchTeam } from '../task/DispatchView'
import { GroupBoard, GroupTaskCard, RolesPage, groupMentions, ownerOf, speakerOf } from '../task/TeamViews'
import { AutomationPage } from '../task/Automations'
import { PluginLibrary, PluginTabs, usePluginTab } from '../task/PluginLibrary'
import { PanelBoundary } from '../task/PanelBoundary'
import { TaskProgressGraph } from '../task/TaskProgressGraph'
import type { Task } from '../task/model'
import '../task/tasks.css'
import '../task/outcomes.css'
import './phone.css'

// 手机上的工作台：电脑端那套界面的功能，换一套手机自己的布局和交互（参考豆包）。
//   顶栏：左边菜单、中间标题、右边新建；任务有清单时，标题下方是 iPhone 灵动岛式的小胶囊，点开看清单和结果。
//   侧栏：从左边滑出、主页面被推开变暗，可以跟手拖；里面是新建、自动化、插件、角色、群和最近的任务。
//   自动化、插件、角色是全屏页，左上角返回。
// 对话、输入框、模型面板、结果预览、自动化 / 插件 / 角色页直接用电脑端的组件。
type Page = 'chat' | 'automations' | 'plugins' | 'roles'

export function PhoneWorkspace({ name, leave }: { name: string; leave: () => void }) {
  const { locale } = useI18n(), zh = locale === 'zh-CN'
  const controller = useTasks(locale)
  const workspaceDraft = useWorkspaceDraft(), permissionDraft = usePermissionModeDraft()
  const runtimes = useTaskRuntimes(), models = useTaskModels(), team = useTeam(), theme = useTheme()
  const onboarding = useOnboarding({ runtimes, currentRuntime: runtimes.draft, chooseRuntime: runtimes.choose, fresh: controller.listed ? controller.tasks.length === 0 : undefined })
  const [page, setPage] = useState<Page>('chat')
  const [drawer, setDrawer] = useState(false)
  const [pluginTab, choosePluginTab] = usePluginTab()
  const writeDraft = useChatDraftStore()
  const task = controller.snapshot?.task
  const inbox = useInbox(controller.snapshot?.inbox, zh)
  const [topic, setTopic] = useState<{ chat: string; id: string; nonce: number }>()

  function open(id: string) { setPage('chat'); controller.select(id); setDrawer(false) }
  function go(next: Page) { setPage(next); setDrawer(false) }
  function openTopic(_chatId: string, id: string) { setTopic(undefined); open(id) }
  // 点系统通知进来：打开通知说的那个任务。
  useEffect(() => {
    const onOpen = (event: Event) => { const id = (event as CustomEvent<string>).detail; if (typeof id === 'string') open(id) }
    window.addEventListener('milo-open-task', onOpen)
    return () => window.removeEventListener('milo-open-task', onOpen)
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  const group = task?.group_id ? team.groups.find(item => item.id === task.group_id) : undefined
  const chatTopics = useMemo(() => {
    if (!group || !task || task.mode !== 'chat') return undefined
    const owner = speakerOf(group, task, team.roles, zh)
    return buildTopics(task.events, inbox.pending, controller.snapshot?.topics, { zh, owner: { name: owner.name, glyph: owner.glyph, color: owner.color, owner: !owner.color }, roles: team.roles, tasks: controller.tasks })
  }, [inbox.pending, group, task, controller.snapshot?.topics, team.roles, controller.tasks, zh])

  const menu = <button type="button" className="ph-pill-button" aria-label={zh ? '打开菜单' : 'Open menu'} aria-expanded={drawer} onClick={() => setDrawer(true)}><Menu size={22} /></button>
  const back = <button type="button" className="ph-pill-button" aria-label={zh ? '返回' : 'Back'} onClick={() => setPage('chat')}><ArrowLeft size={22} /></button>
  const title = page === 'plugins' ? (zh ? '插件' : 'Plugins')
    : group && task?.mode === 'chat' ? group.name : task?.name || task?.goal || (controller.id ? (zh ? '正在加载…' : 'Loading…') : 'Milo')
  // 任务有清单或在跑时，顶栏中间就是电脑端那套进度条（取代标题）：点开看进度图和结果，上下滑换轮次。
  const showProgress = page === 'chat' && !!task && task.mode !== 'chat' && !(task.group_id && !task.parent) && (!!task.plan?.length || !!controller.snapshot?.active || task.status === 'running' || task.status === 'queued' || !!task.parent)
  useRoundSwipe()
  useKeyboardFollow()

  return <div className={`task-app ph-app${drawer ? ' is-drawer-open' : ''}`}>
    <PhoneDrawer open={drawer} setOpen={setDrawer} zh={zh} name={name} leave={leave} theme={theme}
      page={page} current={controller.id} tasks={controller.tasks} groups={team.groups} loaded={team.loaded}
      newTask={() => open('')} openTask={open} go={go} manage={(id, action, value) => controller.manage(id, action, value)} />
    <div className="ph-main">
      {(page === 'chat' || page === 'plugins') && <header className="ph-top">
        {page === 'chat' ? menu : back}
        {showProgress && task ? <TaskProgressGraph task={task} active={!!controller.snapshot?.active} zh={zh} openTask={open} changeItem={(id, action) => void controller.changeItem(id, action)} /> : <h1 className="ph-title">{title}</h1>}
        {page === 'chat' ? <button type="button" className="ph-pill-button" aria-label={zh ? '新建任务' : 'New task'} onClick={() => open('')}><PenSquare size={20} /></button>
          : <PluginTabs tab={pluginTab} choose={choosePluginTab} zh={zh} />}
      </header>}
      <div className="ph-body">
        {page === 'automations' && <AutomationPage zh={zh} tasks={controller.tasks} openTask={open} toggle={back} />}
        {page === 'roles' && <RolesPage team={team} zh={zh} runtimes={runtimes} models={models} openTask={open} toggle={back} />}
        {page === 'plugins' && <PluginLibrary epoch={0} tab={pluginTab} zh={zh} tryPrompt={text => { writeDraft('task:new', text); open('') }} />}
        {page === 'chat' && <div className="task-workspace"><div className="task-conversation-column">
          {controller.id && !task ? <section className="task-loading"><p role={controller.error ? 'alert' : 'status'}>{controller.error || (zh ? '正在加载任务…' : 'Loading task…')}</p></section>
            : <PanelBoundary key={`chat:${controller.id || 'new'}`} zh={zh}><TaskConversation key={controller.id || 'new'} task={task} zh={zh} runtime={task ? task.runtime || 'claude-code' : runtimes.draft}
              openAutomation={() => go('automations')} openTask={open}
              team={group && task ? { owner: speakerOf(group, task, team.roles, zh), groupOwner: ownerOf(group, team.roles, zh), card: (id, cardTitle, topicCard) => <GroupTaskCard id={id} title={cardTitle} tasks={controller.tasks} team={team} zh={zh} open={open} inTopic={topicCard?.inTopic} onMain={topicCard?.onMain} expanded={topicCard?.expanded} />, gone: id => controller.tasks.some(item => item.id === task.id) && !controller.tasks.some(item => item.id === id), roles: team.roles, mentions: task.mode === 'chat' ? groupMentions(group, controller.tasks, team.roles, zh) : undefined, ...(task.mode === 'chat' ? { placeholder: zh ? `有什么想做的，跟${group.name}说…` : `Tell ${group.name} what you need…`, openTask: (text: string, images: unknown[], files: unknown[]) => teamAPI.openTask(group.id, text, images, files), board: (ctl: { open: (id: string) => void; current?: string }) => <GroupBoard inline current={ctl.current} group={group} team={team} tasks={controller.tasks} zh={zh} open={open} fold={id => void controller.manage(id, 'archive').catch(() => undefined)} unfold={id => void controller.manage(id, 'restore').catch(() => undefined)} remove={async (id, name) => { await controller.manage(id, 'delete', name) }} /> } : !task.parent ? dispatchTeam({ task, tasks: controller.tasks, roles: team.roles, lead: speakerOf(group, task, team.roles, zh), group, active: !!controller.snapshot?.active, zh, openTask: open }) : {}) } : undefined}
              queued={controller.snapshot?.queued} inbox={inbox} topics={chatTopics} focusTopic={topic && task && topic.chat === task.id ? { id: topic.id, nonce: topic.nonce } : undefined}
              onboarding={task || group ? undefined : { blocked: onboarding.blocked, card: onboarding.showCard ? <OnboardingCard ob={onboarding} zh={zh} /> : undefined, hero: onboarding.showCard ? undefined : <WelcomeOrbit zh={zh} runtimes={runtimes.runtimes} />, notice: onboarding.stale ? <OnboardingNotice ob={onboarding} zh={zh} /> : undefined }}
              actions={{ applySnapshot: controller.applySnapshot, approve: () => void controller.approvePlan(), resume: () => void controller.resume(), setCheck: (id, status) => void controller.setCheck(id, status), startNewTask: () => void controller.startNewTask(), dismissNewTask: () => void controller.dismissNewTask() }}
              workspaceControl={group || task ? undefined : <WorkspacePicker value={workspaceDraft.workspace} choose={workspaceDraft.choose} locked={false} disabled={controller.busy} zh={zh} />}
              permissionControl={undefined} connectorControl={group ? undefined : <ConnectedConnectors zh={zh} />}
              contextControl={task?.context?.used ? <ContextMeter zh={zh} used={task.context.used} window={task.context.window || 0} /> : undefined}
              runtimeControl={group ? undefined : <ModelSelector primary quota zh={zh} runtimes={runtimes} models={models}
                permission={{ value: task?.permission_mode || permissionDraft.mode, choose: value => task ? void controller.setPermissionMode(value) : permissionDraft.choose(value) }}
                value={task ? { runtime: task.runtime || 'claude-code', model: task.model || '' } : { runtime: runtimes.draft, model: models.value(runtimes.draft) }}
                choose={choice => { if (task) { const switching = choice.runtime !== (task.runtime || 'claude-code'); void controller.setModel(choice.model, switching && choice.effort === undefined ? task.effort || '' : choice.effort, choice.runtime); return } runtimes.choose(choice.runtime); models.choose(choice.runtime, choice.model); if (choice.effort !== undefined) models.chooseEffort(choice.runtime, choice.effort) }}
                effort={task ? { value: task.effort || '', choose: value => void controller.setEffort(value) } : { value: models.effort(runtimes.draft), choose: value => models.chooseEffort(runtimes.draft, value) }}
                task={!!task} active={!!controller.snapshot?.active} disabled={controller.busy || (!!task && !!controller.snapshot?.active)} discovery={discoveryScope(task, task ? undefined : workspaceDraft.workspace)} />}
              active={!!controller.snapshot?.active} busy={controller.busy} error={controller.error} continueTask={controller.continueTask}
              send={async (text, images, files) => { const isNew = !controller.id; const result = await controller.send(text, images, isNew ? runtimes.draft : undefined, isNew ? workspaceDraft.workspace?.id : undefined, isNew ? permissionDraft.mode : undefined, isNew ? models.value(runtimes.draft) : undefined, files); if (result.ok && isNew) onboarding.complete(); return result }}
              stop={() => void controller.stop()} /></PanelBoundary>}
        </div></div>}
      </div>
      <button type="button" className="ph-scrim" tabIndex={drawer ? 0 : -1} aria-hidden={!drawer} aria-label={zh ? '收起菜单' : 'Close menu'} onClick={() => setDrawer(false)} />
    </div>
  </div>
}

// ---------------------------------------------------------------------------
// 侧栏

type Theme = ReturnType<typeof useTheme>
type Manage = (id: string, action: import('../RecentMenu').RecentAction, value?: string) => Promise<unknown>

function PhoneDrawer({ open, setOpen, zh, name, leave, theme, page, current, tasks, groups, loaded, newTask, openTask, go, manage }: {
  open: boolean; setOpen: (open: boolean) => void; zh: boolean; name: string; leave: () => void; theme: Theme
  page: Page; current: string; tasks: Task[]; groups: import('../task/team').Group[]; loaded: boolean
  newTask: () => void; openTask: (id: string) => void; go: (page: Page) => void; manage: Manage
}) {
  const app = useDrawerDrag(open, setOpen)
  const groupIDs = new Set(groups.map(item => item.id))
  // 群下的任务在群里看；成员的子任务从父任务进。最近的任务按更新时间排，置顶的在前。
  const recent = tasks.filter(item => !item.parent && !item.archived && !(item.group_id && (!loaded || groupIDs.has(item.group_id))))
    .sort((a, b) => Number(!!b.pinned) - Number(!!a.pinned) || b.updated_at.localeCompare(a.updated_at))
  const chats = groups.filter(item => item.chat_task)
  const row = (active: boolean) => `ph-row${active ? ' is-current' : ''}`
  return <aside ref={app} className="ph-drawer" aria-hidden={!open} aria-label={zh ? '菜单' : 'Menu'}>
    <header className="ph-drawer-head"><MiloMark size={28} /><b>Milo</b></header>
    <nav className="ph-drawer-nav">
      <button type="button" className={row(page === 'chat' && !current)} onClick={newTask}><PenSquare size={22} aria-hidden="true" />{zh ? '新任务' : 'New task'}</button>
      <button type="button" className={row(page === 'automations')} onClick={() => go('automations')}><CalendarClock size={22} aria-hidden="true" />{zh ? '自动化' : 'Automations'}</button>
      <button type="button" className={row(page === 'plugins')} onClick={() => go('plugins')}><Plug size={22} aria-hidden="true" />{zh ? '插件' : 'Plugins'}</button>
      <button type="button" className={row(page === 'roles')} onClick={() => go('roles')}><Users size={22} aria-hidden="true" />{zh ? '角色' : 'Roles'}</button>
    </nav>
    <div className="ph-drawer-scroll">
      {chats.length > 0 && <section><h2>{zh ? '群' : 'Groups'}</h2>{chats.map(item => <button type="button" key={item.id} className={row(page === 'chat' && current === item.chat_task)} onClick={() => openTask(item.chat_task!)}><span className="ph-row-text">{item.name}</span><ChevronRight size={16} aria-hidden="true" /></button>)}</section>}
      <section><h2>{zh ? '最近' : 'Recent'}</h2>{recent.length ? recent.map(item => <div key={item.id} className="ph-task-row">
        <button type="button" className={row(page === 'chat' && current === item.id)} onClick={() => openTask(item.id)}><StatusDot task={item} /><span className="ph-row-text">{item.name || item.goal}</span></button>
        <RecentMenu name={item.name || item.goal} maxNameLength={200} pinned={item.pinned} indicator={false} act={async (action, value) => { await manage(item.id, action, value) }} />
      </div>) : <p className="ph-empty">{zh ? '还没有任务。发出第一条消息就有了。' : 'No tasks yet. Send a message to start one.'}</p>}</section>
    </div>
    <footer className="ph-drawer-foot">
      <button type="button" className="ph-row" onClick={leave} title={zh ? '换一台电脑' : 'Switch computer'}><Monitor size={20} aria-hidden="true" /><span className="ph-row-text">{name}</span></button>
      <button type="button" className="ph-pill-button" aria-label={theme.resolved === 'dark' ? (zh ? '切换到浅色' : 'Switch to light') : (zh ? '切换到深色' : 'Switch to dark')} onClick={() => theme.setMode(theme.resolved === 'dark' ? 'light' : 'dark')}>{theme.resolved === 'dark' ? <Sun size={20} /> : <Moon size={20} />}</button>
    </footer>
    <button type="button" className="ph-drawer-close" aria-label={zh ? '收起菜单' : 'Close menu'} tabIndex={open ? 0 : -1} onClick={() => setOpen(false)}><X size={20} /></button>
  </aside>
}

function StatusDot({ task }: { task: Task }) {
  const waiting = (task.pending_questions || 0) + (task.pending_permissions || 0) > 0
  const kind = waiting ? 'wait' : task.status === 'running' || task.status === 'queued' ? 'run' : task.status === 'failed' || task.status === 'stopped' ? 'stop' : task.status === 'completed' || task.status === 'done' ? 'done' : 'idle'
  return <i className={`ph-dot is-${kind}`} aria-hidden="true" />
}

// 侧栏跟手：收起时在主页面上向右拖拉出，打开时向左拖收回；松手按速度和位置决定开合。
// 拖动中把打开程度（0–1）写进最外层的 --ph-drag，样式据此摆放侧栏和主页面，松手后交给过渡走完。
function useDrawerDrag(open: boolean, setOpen: (open: boolean) => void) {
  const drawer = useRef<HTMLElement>(null)
  const state = useRef({ open })
  state.current.open = open
  useEffect(() => {
    const app = drawer.current?.closest('.ph-app') as HTMLElement | null
    if (!app) return
    let start: { x: number; y: number } | undefined, decided = false, progress = 0, lastX = 0, lastT = 0, velocity = 0
    const width = () => drawer.current?.getBoundingClientRect().width || Math.min(window.innerWidth * 0.84, 340)
    function blocked(target: Element | null) {
      for (let el = target; el && el !== app; el = el.parentElement) {
        if (el.matches('input, textarea, select, [contenteditable="true"], [role="dialog"], .model-menu, .workspace-popover, .progress-graph')) return true
        if (el.scrollWidth > el.clientWidth + 1 && /(auto|scroll)/.test(getComputedStyle(el).overflowX)) return true
      }
      return false
    }
    function down(event: TouchEvent) {
      if (event.touches.length !== 1) return
      if (!state.current.open && blocked(event.target as Element)) return
      const touch = event.touches[0]
      start = { x: touch.clientX, y: touch.clientY }; decided = false; progress = state.current.open ? 1 : 0; lastX = touch.clientX; lastT = event.timeStamp; velocity = 0
    }
    function move(event: TouchEvent) {
      if (!start) return
      const touch = event.touches[0], dx = touch.clientX - start.x, dy = touch.clientY - start.y
      if (!decided) {
        if (Math.abs(dx) < 10 && Math.abs(dy) < 10) return
        // 竖着滑是在滚动内容；收起时只认向右、打开时只认向左。
        if (Math.abs(dy) > Math.abs(dx) || (state.current.open ? dx > 0 : dx < 0)) { start = undefined; return }
        decided = true; app!.classList.add('is-dragging')
      }
      event.preventDefault()
      progress = Math.min(1, Math.max(0, (state.current.open ? 1 : 0) + dx / width()))
      app!.style.setProperty('--ph-drag', String(progress))
      const dt = event.timeStamp - lastT
      if (dt > 0) velocity = (touch.clientX - lastX) / dt
      lastX = touch.clientX; lastT = event.timeStamp
    }
    function up() {
      if (!start) return
      start = undefined
      if (!decided) return
      const next = velocity > 0.3 ? true : velocity < -0.3 ? false : progress > 0.5
      setOpen(next)
      // 等开合状态换好再撤掉拖动样式，过渡从手指停下的位置接着走。
      requestAnimationFrame(() => requestAnimationFrame(() => { app!.classList.remove('is-dragging'); app!.style.removeProperty('--ph-drag') }))
    }
    app.addEventListener('touchstart', down, { passive: true })
    app.addEventListener('touchmove', move, { passive: false })
    app.addEventListener('touchend', up)
    app.addEventListener('touchcancel', up)
    return () => { app.removeEventListener('touchstart', down); app.removeEventListener('touchmove', move); app.removeEventListener('touchend', up); app.removeEventListener('touchcancel', up) }
  }, [setOpen])
  return drawer
}

// 在进度条或展开的卡片上下滑换事件（和电脑端的上下按钮一样；手机上不摆按钮）：
// 往下滑看上一件、往上滑看下一件。卡片自己能滚动时先滚完再换。
function useRoundSwipe() {
  useEffect(() => {
    const root = document
    let start: { x: number; y: number; scroller: HTMLElement | null } | undefined
    function down(event: TouchEvent) {
      const target = event.target as Element
      const graph = target.closest?.('.progress-graph')
      if (!graph || event.touches.length !== 1) { start = undefined; return }
      const touch = event.touches[0]
      start = { x: touch.clientX, y: touch.clientY, scroller: target.closest?.('.progress-graph-card, .progress-graph-body > div') as HTMLElement | null }
    }
    function up(event: TouchEvent) {
      if (!start) return
      const touch = event.changedTouches[0], dx = touch.clientX - start.x, dy = touch.clientY - start.y, scroller = start.scroller
      start = undefined
      if (Math.abs(dy) < 40 || Math.abs(dy) < Math.abs(dx) * 1.5) return
      if (scroller && scroller.scrollHeight > scroller.clientHeight + 1) {
        const atTop = scroller.scrollTop <= 0, atBottom = scroller.scrollTop + scroller.clientHeight >= scroller.scrollHeight - 1
        if ((dy > 0 && !atTop) || (dy < 0 && !atBottom)) return
      }
      const button = root.querySelector<HTMLButtonElement>(`.progress-graph-switch button[data-step="${dy > 0 ? -1 : 1}"]`)
      if (button && !button.disabled) button.click()
    }
    root.addEventListener('touchstart', down, { passive: true })
    root.addEventListener('touchend', up)
    return () => { root.removeEventListener('touchstart', down); root.removeEventListener('touchend', up) }
  }, [])
}

// 键盘起落：App 外壳在键盘开始动的那一刻就把页面高度改好（见 mobile/App.tsx），页面里的东西会一下子跳到新位置。
// 这里把跳的那一段先用位移抵消掉，再用和系统键盘一样的时长和曲线滑到新位置——输入框（对话页是整块对话区）跟着键盘一起上下，
// 顶栏和首页的欢迎区不动。另外记下键盘没弹出时的整屏高度，首页欢迎区按它摆，不随键盘重新居中。
const DURATION = 250, CURVE = 'cubic-bezier(0.17, 0.59, 0.4, 0.77)'
function useKeyboardFollow() {
  useEffect(() => {
    let last = window.innerHeight, full = last
    const root = document.documentElement
    root.style.setProperty('--ph-full-h', `${full}px`)
    const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
    function onResize() {
      const height = window.innerHeight, delta = last - height
      last = height
      if (height > full || Math.abs(delta) < 120) { full = Math.max(full, height); root.style.setProperty('--ph-full-h', `${full}px`) }
      // 只处理键盘这种一下子变很多的情况；转屏、地址栏之类的小变化不管。
      if (Math.abs(delta) < 120 || reduce) return
      const chat = document.querySelector<HTMLElement>('.ph-body .chat')
      const composer = chat?.querySelector<HTMLElement>('.composer-wrap')
      if (!chat || !composer) return
      // 输入框：先抵消掉跳的那一段，再滑到新位置。
      composer.style.transition = 'none'
      composer.style.transform = `translateY(${delta}px)`
      void composer.offsetHeight
      composer.style.transition = `transform ${DURATION}ms ${CURVE}`
      composer.style.transform = ''
      const clear = () => { composer.style.transition = ''; composer.removeEventListener('transitionend', clear) }
      composer.addEventListener('transitionend', clear)
      // 对话页键盘弹起：消息列表变矮后会一下子跳到底，这里改成从原来的位置平滑滚上去，和输入框一起动；
      // 不整块平移，免得顶栏下面闪出空白。收起时列表变高、内容原地不动，不用处理。
      const list = chat.querySelector<HTMLElement>('.message-list')
      if (!list || delta < 0 || chat.classList.contains('is-home')) return
      requestAnimationFrame(() => {
        const end = list.scrollTop, start = Math.max(0, end - delta)
        if (end - start < 1) return
        const began = performance.now()
        list.scrollTop = start
        const step = (now: number) => {
          const t = Math.min(1, (now - began) / DURATION), eased = 1 - Math.pow(1 - t, 3)
          list.scrollTop = start + (end - start) * eased
          if (t < 1) requestAnimationFrame(step)
        }
        requestAnimationFrame(step)
      })
    }
    window.addEventListener('resize', onResize)
    return () => window.removeEventListener('resize', onResize)
  }, [])
}
