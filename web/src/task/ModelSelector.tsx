import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from 'react'
import { AlertTriangle, Check, ChevronDown, ChevronLeft, ChevronRight, ChevronUp, Pencil, Plus, RefreshCw, Search, Settings2 } from 'lucide-react'
import { MiloMark, RuntimeIcon } from '../ui/BrandIcons'
import { QuotaDetail, QuotaMeter, RailQuota } from './RuntimeQuota'
import { refreshRateLimits } from './rateLimits'
import { request } from '../api'
import { isWindows } from '../platform'
import { ModelSettingsDialog, type ModelConfig, type ModelSettingsIntent, type Runtime } from './ModelSettings'
import { invalidateDiscoveredModels, modelConfigKey, temporaryScope, useDiscoveredModels, type DiscoveredModel, type DiscoveryScope } from './useDiscoveredModels'
import { isServiceModel, serviceRuntime, useServiceModels, type ServiceModel } from './InferenceService'
import { runtimeReason, type RuntimeController, type RuntimeInfo } from './RuntimeSettings'
import { MODEL_MENU_EVENT, openRuntimeSettings, runtimeReady, runtimeStatusShort } from './runtimeStatus'
import { effortLabel } from './effort'
import { permissionOptions, supportsFullAccess, type TaskPermissionMode } from './PermissionModePicker'
import { useMenuFit } from './useMenuFit'
import './model-catalog.css'
import './model-panel.css'

const draftKey = (runtime: string) => `milo.task.draft.model.${runtime}`
const effortKey = (runtime: string) => `milo.task.draft.effort.${runtime}`
function stored(key: string) { try { return localStorage.getItem(key) || '' } catch { return '' } }
function store(key: string, value: string) { try { if (value) localStorage.setItem(key, value); else localStorage.removeItem(key) } catch { /* Storage may be unavailable. */ } }
const emptyConfig = (runtime: string): ModelConfig => ({ runtime: runtime as Runtime, provider: 'native', base_url: '', model: '', has_api_key: false })

// 新任务按运行时各记一个模型草稿，并读取各运行时的自定义连接。
export function useTaskModels() {
  const [configs, setConfigs] = useState<ModelConfig[]>([]), [loaded, setLoaded] = useState(false)
  const [drafts, setDrafts] = useState<Record<string, string>>({}), [efforts, setEfforts] = useState<Record<string, string>>({})
  useEffect(() => {
    const abort = new AbortController()
    const timer = window.setTimeout(() => request<{ runtimes: ModelConfig[] }>('/api/model-settings', { signal: abort.signal }).then(value => {
      if (!abort.signal.aborted && Array.isArray(value.runtimes)) setConfigs(value.runtimes)
    }).catch(() => {}).finally(() => { if (!abort.signal.aborted) setLoaded(true) }), 0)
    return () => { window.clearTimeout(timer); abort.abort() }
  }, [])
  function value(runtime: string) { return drafts[runtime] ?? stored(draftKey(runtime)) }
  function choose(runtime: string, model: string) {
    const next = model.trim()
    setDrafts(current => ({ ...current, [runtime]: next }))
    store(draftKey(runtime), next)
  }
  // 新任务的思考强度草稿按运行时各记一个；新建任务时一并发送（见 useTasks.send）。
  function effort(runtime: string) { return efforts[runtime] ?? stored(effortKey(runtime)) }
  function chooseEffort(runtime: string, value: string) {
    setEfforts(current => ({ ...current, [runtime]: value }))
    store(effortKey(runtime), value)
  }
  // 保存了新的连接设置（包括只换了密钥）：这个运行时的模型目录作废，下次显示时重新读取。
  function save(config: ModelConfig) { setConfigs(items => [...items.filter(item => item.runtime !== config.runtime), config]); invalidateDiscoveredModels(config.runtime) }
  // loaded：连接设置已读到（或读取失败）。在此之前不识别模型，免得配置一到缓存键就变、同一目录读两遍。
  return { configs, loaded, value, choose, effort, chooseEffort, save }
}
export type ModelController = ReturnType<typeof useTaskModels>

// 选择结果同时确定运行时和模型。推理服务模型的运行时由客户端决定（serviceRuntime），用户只选模型；
// 本机模型属于各自的运行时，用的是该运行时 CLI 的登录或自定义连接。
// effort 只在需要随模型一起改时给出：新模型不支持当前思考强度时为空串。
export type ModelChoice = { runtime: string; model: string; effort?: string }
type Discovered = ReturnType<typeof useDiscoveredModels>

export const fallbackName = (id: string) => id === 'codex' ? 'Codex' : id === 'claude-code' ? 'Claude Code' : id === 'deepseek' ? 'DeepSeek' : id === 'grok' ? 'Grok' : id === 'remote' ? 'Milo Cloud' : id

function formatWindow(tokens?: number) {
  if (!tokens) return ''
  if (tokens >= 1_000_000) return `${+(tokens / 1_000_000).toFixed(1)}M`
  return `${Math.round(tokens / 1000)}K`
}

// 走 CLI 自身配置的模型在它要求的环境变量缺失时无法运行；自定义连接的模型不受影响。
function unavailable(model: DiscoveredModel, missingEnv: string) { return !!missingEnv && model.connection !== 'custom' }
const missingEnvNote = (name: string, zh: boolean) => zh ? `缺少环境变量 ${name}` : `Missing environment variable ${name}`

// 运行时默认模型（值为空）对应识别结果里的默认项；也接受 CLI 解析后的实际模型 ID。
// 本机模型直接显示解析后的完整模型名（如 ark/claude-opus-5-5），与 Codex 一致；「默认」项保留 CLI 的名称，避免和同名模型重复。
function localModelName(model: DiscoveredModel) {
  return model.value !== 'default' && model.resolved_model ? model.resolved_model : model.display_name
}

function localSelected(value: ModelChoice, runtime: string, model: DiscoveredModel, defaultModel: string) {
  if (isServiceModel(value.model) || value.runtime !== runtime) return false
  return value.model ? value.model === model.value || value.model === model.resolved_model : model.value === defaultModel
}


// 行默认只占一行：模型名和价格档。说明只在选中的行展开，其余行的说明放进悬停提示和朗读描述，列表更紧凑。
// detail 是始终显示的第二行（搜索结果里标出所属运行时）；recent 标出这个运行时上次用的模型。
type RowProps = { id: string; name: string; selected: boolean; onSelect: () => void; model?: ServiceModel; note?: string; detail?: string; recent?: boolean; warning?: string; zh: boolean }
function ModelRow({ id, name, selected, onSelect, model, note, detail, recent, warning, zh }: RowProps) {
  const description = model?.description || note
  // 可访问名称只用模型名，价格档、说明和窗口作为描述朗读。warning 表示这个模型现在无法运行，行不可选。
  return <button type="button" className="model-row" data-nav="" data-recent={recent || undefined} aria-pressed={selected} aria-label={name} aria-describedby={id} title={[name, warning || description].filter(Boolean).join(' · ')} disabled={!!warning} onClick={onSelect}>
    <span className="model-row-main">
      <span className="model-row-title"><b>{name}</b>{model?.price && <span className="model-row-price" aria-hidden="true">{model.price}</span>}</span>
      {warning ? <small className="model-row-warning"><AlertTriangle size={12} aria-hidden="true" />{warning}</small> : detail ? <small>{detail}</small> : selected && description ? <small>{description}</small> : null}
      <span id={id} hidden>{[warning, detail, model?.price && (zh ? `价格档 ${model.price.length}` : `Price tier ${model.price.length}`), description, model?.context_window && (zh ? `上下文 ${formatWindow(model.context_window)}` : `${formatWindow(model.context_window)} context`), recent && !selected && (zh ? '上次使用' : 'Last used')].filter(Boolean).join('，')}</span>
    </span>
    <span className="model-row-meta">{recent && !selected && <span className="model-row-recent" aria-hidden="true">{zh ? '上次使用' : 'Last used'}</span>}{model?.context_window ? <span title={zh ? '上下文窗口' : 'Context window'}>{formatWindow(model.context_window)}</span> : null}{selected && <Check size={16} aria-label={zh ? '已选择' : 'Selected'} />}</span>
  </button>
}

// 第一级的一行：一个运行时，第二行是它当前（或上次）用的模型，或者它不可用的原因。
// 点一下总是进入第二级（即使只有一个模型），在那里选模型、新增或修改自定义模型。
type RuntimeRowProps = { id: string; icon: ReactNode; title: string; label: string; detail: string; warning?: boolean; active: boolean; onOpen: () => void }
function RuntimeRow({ id, icon, title, label, detail, warning, active, onOpen }: RuntimeRowProps) {
  return <button type="button" className="model-row model-runtime-row" data-nav="" data-runtime="" aria-pressed={active} aria-label={label} aria-describedby={id} title={`${title} · ${detail}`} onClick={onOpen}>
    <span className="model-runtime-icon" aria-hidden="true">{icon}</span>
    <span className="model-row-main">
      <span className="model-row-title"><b>{title}</b></span>
      <small id={id} className={warning ? 'model-row-warning' : undefined}>{warning && <AlertTriangle size={12} aria-hidden="true" />}{detail}</small>
    </span>
    <span className="model-row-meta"><ChevronRight className="model-runtime-chevron" size={16} aria-hidden="true" /></span>
  </button>
}

// 第二级的标题：返回第一级的箭头、运行时名称，以及这个运行时的刷新、配置操作。
function LevelHeader({ title, back, actions, zh }: { title: string; back?: () => void; actions?: ReactNode; zh: boolean }) {
  return <header className="model-level-header">
    {back && <button type="button" className="model-level-back" aria-label={zh ? '返回运行时列表' : 'Back to runtimes'} title={zh ? '返回' : 'Back'} onClick={back}><ChevronLeft size={16} aria-hidden="true" /></button>}
    <h3>{title}</h3>
    {actions && <span className="model-section-actions">{actions}</span>}
  </header>
}

const modelCount = (count: number, zh: boolean) => zh ? `${count} 个模型` : `${count} ${count === 1 ? 'model' : 'models'}`
const loadingCount = (zh: boolean) => zh ? '正在读取…' : 'Loading…'
const noMatch = (zh: boolean) => <p className="model-catalog-note model-search-empty">{zh ? '没有匹配的模型' : 'No matching models'}</p>

// 一个本机运行时的模型目录：各自识别；当前运行时的识别结果（shared）与按钮共用，不重复启动 CLI。
type LocalProps = { info: RuntimeInfo; discovery: DiscoveryScope | undefined; configKey: string; locked: boolean; shared?: Discovered }
function useRuntimeModels({ info, discovery, configKey, locked, shared }: LocalProps) {
  // 没登录的 CLI 不去读模型目录：状态行直接说“已安装 · 未登录”并给登录按钮。
  const ready = runtimeReady(info)
  const own = useDiscoveredModels(info.id, discovery, configKey, !!discovery && ready && !locked && !shared)
  return { ready, list: shared || own, name: info.name || fallbackName(info.id) }
}
// remembered 是这个运行时上次选的模型（新任务的草稿）；空串表示一直用默认模型。
const rememberedModel = (model: DiscoveredModel, remembered: string, defaultModel: string) => remembered ? model.value === remembered || model.resolved_model === remembered : model.value === defaultModel

// 第一级：一个可用的本机运行时一行，第二行是模型数。不可用的（没装、没登录、版本不对）不进菜单，
// 在 设置 → 通用 → 运行时 里处理（用户 11-23：不可用的运行时出现在对话里会占用注意力）。
function LocalRuntimeEntry(props: LocalProps & { value: ModelChoice; lockNote: string; open: (runtime: string) => void; zh: boolean }) {
  const { info, value, locked, lockNote, open, discovery, zh } = props
  const base = useId()
  const { ready, list, name } = useRuntimeModels(props)
  const active = !isServiceModel(value.model) && value.runtime === info.id
  // 第二行统一显示模型数；目录还没读到时显示中性的占位，不可用、读取失败时就地说明原因。
  // CLI 自身配置改了服务地址时带上主机：一眼看出这个运行时的模型实际走哪家接口（例如 Claude Code 指到 DeepSeek）。
  const reason = locked ? lockNote : !ready ? runtimeReason(info, zh) : list.failed ? (zh ? '无法读取本地模型，进入后可刷新重试' : 'Could not read local models. Open to refresh.') : ''
  const env = !reason && list.missingEnv && list.models.some(model => unavailable(model, list.missingEnv)) ? missingEnvNote(list.missingEnv, zh) : ''
  const detail = reason || (list.loading || !discovery ? loadingCount(zh) : [modelCount(list.models.length, zh), list.nativeHost, env].filter(Boolean).join(' · '))
  return <RuntimeRow id={`${base}-detail`} icon={<RuntimeIcon runtime={info.id} size={28} />} title={name} label={zh ? `${name}（本机）` : `${name} on this computer`} detail={detail} warning={(!locked && !ready) || list.failed || !!env} active={active} onOpen={() => open(info.id)} />
}

// 第二级：一个本机运行时的全部模型。
function LocalRuntimeModels(props: LocalProps & { value: ModelChoice; remembered: string; select: (choice: ModelChoice, efforts?: string[]) => void; task: boolean; lockNote: string; configure: (intent: ModelSettingsIntent, connectionId?: string) => void; back?: () => void; zh: boolean; refreshRuntimes: () => void; runtimesLoading: boolean }) {
  const { info, value, remembered, select, task, locked, lockNote, configure, back, zh, refreshRuntimes, runtimesLoading } = props
  const base = useId()
  const { ready, list, name } = useRuntimeModels(props)
  const active = !isServiceModel(value.model) && value.runtime === info.id
  const missing = active && !!value.model && !list.loading && !list.models.some(model => localSelected(value, info.id, model, list.defaultModel))
  // 每行都标出用哪条连接（本机配置或 Milo 自定义连接），各运行时一致，避免误以为同一份凭据。
  const custom = list.models.some(model => model.connection === 'custom')
  // 自定义连接标出主机：同名模型可以在不同地址上各有一条连接。本机配置改了服务地址时也标出主机，说明别名为什么解析成了别家的模型。
  const connectionLabel = (model: DiscoveredModel) => !model.connection ? undefined : model.connection === 'custom' ? [zh ? 'Milo 自定义连接' : 'Milo custom connection', model.connection_host].filter(Boolean).join(' · ') : [zh ? `本机 ${name} 配置` : `${name}'s own config`, list.nativeHost].filter(Boolean).join(' · ')
  const rowNote = (model: DiscoveredModel) => connectionLabel(model)
  const fix = isWindows ? (zh ? '在系统环境变量里设置后重新打开 Milo' : 'Set it in the system environment variables, then reopen Milo') : (zh ? '把它写进 ~/.zshrc 等 shell 配置后点刷新' : 'Export it in your shell profile, such as ~/.zshrc, then refresh')
  const actions = locked ? undefined : <>
    {/* 新增这个运行时的 Milo 自定义模型（新任务和已有任务都可以，连接设置是全局的），放在刷新左边。 */}
    {ready && <button type="button" aria-label={zh ? '新增自定义模型' : 'Add custom model'} title={zh ? '新增自定义模型' : 'Add custom model'} onClick={() => configure('add')}><Plus size={13} /></button>}
    <button type="button" aria-label={zh ? `刷新 ${name} 模型` : `Refresh ${name} models`} title={zh ? '刷新' : 'Refresh'} disabled={list.loading || runtimesLoading} onClick={() => { if (ready) list.refresh(); else refreshRuntimes() }}><RefreshCw size={13} /></button>
  </>
  // 新任务里切到别的运行时时，标出上次在那里选的模型（没选过就不标）。
  const recent = (model: DiscoveredModel) => !task && !active && !!remembered && rememberedModel(model, remembered, list.defaultModel)
  return <section aria-label={zh ? `${name}（本机）` : `${name} on this computer`}>
    <LevelHeader title={`${name} · ${zh ? '本机' : 'local'}`} back={back} actions={actions} zh={zh} />
    {locked ? <p className="model-catalog-note">{lockNote}</p>
      : !ready ? <p className="model-catalog-note model-catalog-warning"><AlertTriangle size={14} aria-hidden="true" /><span>{runtimeReason(info, zh)}</span></p>
      : list.loading ? <p className="model-catalog-note" role="status">{zh ? '正在读取本地模型…' : 'Reading local models…'}</p>
      : list.failed ? <p className="model-catalog-note" role="alert">{zh ? '无法读取本地模型，请刷新重试。当前选择未改变。' : 'Could not read local models. Refresh to retry. Your selection is unchanged.'}</p>
      : <>
        {list.missingEnv && <p className="model-catalog-note model-catalog-warning" role="status"><AlertTriangle size={14} aria-hidden="true" /><span>{zh ? `本机 ${name} 配置要求环境变量 ${list.missingEnv}，Milo 后端环境和登录 shell 里都没有，走本机配置的模型暂不可用。${fix}${custom ? '，或改用 Milo 自定义连接的模型' : ''}。` : `${name}'s own config needs the environment variable ${list.missingEnv}, which is in neither Milo's environment nor your login shell, so models on that config can't run. ${fix}${custom ? ', or use a model on the Milo custom connection' : ''}.`}</span></p>}
        {missing && <ModelRow id={`${base}-missing`} name={value.model} selected onSelect={() => select(value)} note={zh ? '当前模型 · 未在本次列表中发现' : 'Current model · not found in this list'} zh={zh} />}
        {list.models.map((model, index) => {
          const row = <ModelRow key={model.value} id={`${base}-${index}`} name={localModelName(model)} selected={localSelected(value, info.id, model, list.defaultModel)} recent={recent(model)} onSelect={() => select({ runtime: info.id, model: model.value }, model.efforts ?? [])} note={rowNote(model)} warning={unavailable(model, list.missingEnv) ? missingEnvNote(list.missingEnv, zh) : undefined} zh={zh} />
          // Milo 自定义连接的模型行旁边有修改按钮（悬停时出现，触屏上常驻），打开这条连接的设置。
          if (model.connection !== 'custom') return row
          // 同名模型可能在不同地址上各有一条连接：按钮名称带上主机，读屏时能分清改的是哪一条。
          const label = [localModelName(model), model.connection_host].filter(Boolean).join(' · ')
          return <div key={model.value} className="model-custom-entry">{row}<button type="button" className="model-row-edit" aria-label={zh ? `修改自定义模型 ${label}` : `Edit custom model ${label}`} title={zh ? '修改自定义模型' : 'Edit custom model'} onClick={() => configure('edit', model.connection_id)}><Pencil size={13} aria-hidden="true" /></button></div>
        })}
      </>}
  </section>
}

// 搜索结果：这个本机运行时里匹配的模型，每行标出所属运行时；没有匹配就不占位。
function LocalRuntimeSearch(props: LocalProps & { value: ModelChoice; query: string; select: (choice: ModelChoice, efforts?: string[]) => void; zh: boolean }) {
  const { info, value, query, select, locked, zh } = props
  const base = useId()
  const { ready, list, name } = useRuntimeModels(props)
  if (locked || !ready || list.failed) return null
  const label = `${name} · ${zh ? '本机' : 'local'}`
  if (list.loading) return <p className="model-catalog-note" role="status">{zh ? `正在读取 ${name} 的模型…` : `Reading ${name} models…`}</p>
  const rows = list.models.filter(model => [model.display_name, model.value, model.resolved_model].some(field => field?.toLowerCase().includes(query)))
  return <>{rows.map((model, index) => <ModelRow key={model.value} id={`${base}-${index}`} name={localModelName(model)} detail={label} selected={localSelected(value, info.id, model, list.defaultModel)} onSelect={() => select({ runtime: info.id, model: model.value }, model.efforts ?? [])} warning={unavailable(model, list.missingEnv) ? missingEnvNote(list.missingEnv, zh) : undefined} zh={zh} />)}</>
}

type Motion = 'none' | 'forward' | 'back' | 'fade'

// 两级选择：第一级列可用的运行时，第二级列这个运行时的模型；打开时直接停在当前运行时的模型列表。搜索跨所有可用的运行时。
// 不可用的运行时不在菜单里出现，底部「管理运行时」带去设置处理。primary 是任务输入框上的那一个：失效提示条的「换一个」打开它。
export function ModelSelector({ zh, runtimes, models, value, choose, effort, permission, task = false, active = false, disabled, discovery = temporaryScope, primary = false, quota = false }: { quota?: boolean; zh: boolean; runtimes: RuntimeController; models: ModelController; value: ModelChoice; choose: (choice: ModelChoice) => void; effort?: { value: string; choose: (effort: string) => void }; permission?: { value: TaskPermissionMode; choose: (value: TaskPermissionMode) => void; locked?: boolean }; task?: boolean; active?: boolean; disabled: boolean; discovery?: DiscoveryScope; primary?: boolean }) {
  const [open, setOpen] = useState(false), [editing, setEditing] = useState(''), [intent, setIntent] = useState<ModelSettingsIntent>('edit'), [connectionId, setConnectionId] = useState<string>()
  const [query, setQuery] = useState(''), [view, setView] = useState(''), [motion, setMotion] = useState<Motion>('none'), [height, setHeight] = useState<number>()
  const root = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null), input = useRef<HTMLInputElement>(null), list = useRef<HTMLDivElement>(null), level = useRef<HTMLDivElement>(null), focusRows = useRef(false), keyboard = useRef(false), base = useId()
  const service = useServiceModels()
  const usingService = isServiceModel(value.model)
  const configKey = (id: string) => modelConfigKey(models.configs.find(item => item.runtime === id))
  // 连接设置读到之前不识别模型（见 useTaskModels 的 loaded）。
  const scope = models.loaded ? discovery : undefined
  // 当前本机运行时的模型识别同时供按钮名称和菜单使用，不重复启动 CLI。
  const currentInfo = runtimes.runtimes.find(item => item.id === value.runtime)
  const current = useDiscoveredModels(value.runtime, scope, configKey(value.runtime), !!scope && !usingService && runtimeReady(currentInfo))
  const serviceSelection = usingService ? service.models.find(model => model.value === value.model) : undefined
  const localSelection = usingService ? undefined : current.models.find(model => localSelected(value, value.runtime, model, current.defaultModel))
  const label = usingService ? serviceSelection?.display_name || value.model.slice('service:'.length) : (localSelection && localModelName(localSelection)) || value.model || (zh ? '默认模型' : 'Default model')
  // 当前选中的模型现在无法运行时，发送前就在按钮上标出来。
  const warning = localSelection && unavailable(localSelection, current.missingEnv) ? missingEnvNote(current.missingEnv, zh) : ''
  useEffect(() => { if (!open) return; function outside(event: PointerEvent) { if (!root.current?.contains(event.target as Node)) setOpen(false) }; document.addEventListener('pointerdown', outside); return () => document.removeEventListener('pointerdown', outside) }, [open])
  useEffect(() => { if (disabled) { setOpen(false); setEditing('') } }, [disabled])
  // 打开时直接进入当前运行时的模型列表：大多数时候只是换模型，一步完成。当前运行时不可用时停在第一级，只列能换过去的。
  const menu = useRef<HTMLDivElement>(null)
  useMenuFit(menu, open && !disabled)
  function toggle() { if (!open) { setQuery(''); setMotion('none'); setView(usingService && serviceShown ? serviceRuntime : availableLocal.some(info => info.id === value.runtime) ? value.runtime : availableLocal[0]?.id || (serviceShown ? serviceRuntime : '')); focusRows.current = false } setOpen(!open) }
  // 失效提示条的「换一个」：打开输入框上的这个菜单。
  const openFromNotice = useRef(() => {})
  openFromNotice.current = () => { if (!open && !disabled) { toggle(); trigger.current?.focus() } }
  useEffect(() => { if (!primary) return; const listener = () => openFromNotice.current(); window.addEventListener(MODEL_MENU_EVENT, listener); return () => window.removeEventListener(MODEL_MENU_EVENT, listener) }, [primary])
  // efforts 是所选模型支持的思考强度：不支持当前档位时随模型一起清空；未知（undefined）时保持不变。
  function select(choice: ModelChoice, efforts?: string[]) {
    if (disabled) return
    const keep = !effort?.value || efforts === undefined || efforts.includes(effort.value)
    choose(effort && !keep ? { ...choice, effort: '' } : choice)
  }
  // 用键盘在列表里切换层级时，新层级接着聚焦到行上；用鼠标点时焦点回到搜索框，可以直接输入搜索。
  function go(next: string) { focusRows.current = keyboard.current && !!list.current?.contains(document.activeElement); setMotion(next ? 'forward' : 'back'); setView(next) }
  // 没选模型时用的是 CLI 的默认模型：Claude Code 的目录里它叫 default。
  const effortModel = usingService ? undefined : localSelection ?? (!value.model ? current.models.find(model => model.value === 'default') : undefined)
  const efforts = effortModel?.efforts ?? []
  // 模型目录更新后当前档位不再受支持（例如换了 CLI 版本）：回到默认，避免把 CLI 不认的档位传下去。
  useEffect(() => { if (effort?.value && effortModel && !efforts.includes(effort.value) && !disabled) effort.choose('') }, [effort, effortModel, efforts, disabled])
  // 已有任务也可以换运行时：Milo 暂存原来的会话，新运行时下一轮从 Milo 转述的对话接着做（见后端 SwitchTaskRuntime）。
  const lockedTo = (_id: string) => false
  const runtimeLabel = currentInfo?.name || fallbackName(value.runtime)
  const lockNote = (what: string) => zh ? `这个任务由 ${runtimeLabel} 执行，${what}需要新建任务使用` : `This task runs on ${runtimeLabel}. Start a new task to use ${what}.`
  const needle = query.trim().toLowerCase()
  const serviceRows = service.models.filter(model => !needle || [model.display_name, model.id, model.description, model.group].some(field => field?.toLowerCase().includes(needle)))
  const hint = active ? (zh ? '正在执行，请先停止或等待本轮结束后切换模型。' : 'Wait for this turn to finish or stop execution before changing models.') : (zh ? '切换仅影响当前任务的下一轮执行，保留已有成果。换模型后的第一次调用要把整段对话重新读一遍（不走缓存），对话越长越贵。换到其他运行时（如 Claude Code、Codex、DeepSeek、Grok）时，Milo 会把之前的对话转述给它接着做；切回原来的运行时会续接它原来的会话。' : 'Changes apply to the next turn of this task, preserving existing results. The first call after a model change re-reads the whole conversation without the cache, so it costs more on long conversations. When you switch to another runtime (Claude Code, Codex, DeepSeek, Grok), Milo relays the conversation so far; switching back resumes that runtime’s earlier session.')
  const serviceTitle = 'Milo Cloud'
  const localRuntimes = runtimes.runtimes.filter(info => info.id !== serviceRuntime)
  // 菜单只列可用的：就绪的本机运行时；已连接且目录读得到的推理服务。
  const availableLocal = localRuntimes.filter(info => runtimeReady(info))
  const serviceAvailable = service.configured && !service.error
  // 当前用的就是 Milo Cloud、或本机没有能用的运行时时，目录还在读或读失败也保留 Milo Cloud 入口，在它那一层显示进度、报错和刷新；
  // 否则菜单会空成「还没有可用的运行时」，按钮却还显示上次存的模型，什么都选不了（Windows 只连了 Milo Cloud 时实机遇到）。
  const serviceShown = serviceAvailable || ((service.loading || !!service.error) && (usingService || availableLocal.length === 0))
  const viewInfo = availableLocal.find(info => info.id === view)
  const searching = !!needle
  const levelKey = searching ? 'search' : view === serviceRuntime && serviceShown ? `models:${serviceRuntime}` : viewInfo ? `models:${viewInfo.id}` : 'runtimes'
  const localProps = (info: RuntimeInfo): LocalProps => ({ info, discovery: scope, configKey: configKey(info.id), locked: lockedTo(info.id), shared: info.id === value.runtime && !usingService ? current : undefined })
  const localLockNote = (info: RuntimeInfo) => lockNote(zh ? `${info.name || fallbackName(info.id)} 的模型` : `${info.name || fallbackName(info.id)} models`)
  const manage = () => { setOpen(false); openRuntimeSettings() }
  const noneAvailable = !runtimes.loading && !runtimes.error && !service.loading && !serviceAvailable && availableLocal.length === 0
  // 工具条上的按钮和就绪卡同步：当前运行时没就绪时用琥珀标出原因；本机什么都没接上时说“还没有可用的运行时”。
  const anyReady = runtimes.runtimes.some(info => info.id !== serviceRuntime && runtimeReady(info)) || service.configured
  const runtimeWarning = usingService ? (service.error ? `Milo Cloud · ${zh ? '暂时不可用' : 'Unavailable'}` : '') : !currentInfo || runtimeReady(currentInfo) ? '' : currentInfo.installed ? `${runtimeLabel} · ${runtimeStatusShort(currentInfo, zh)}` : anyReady ? `${runtimeLabel} · ${runtimeStatusShort(currentInfo, zh)}` : (zh ? '还没有可用的运行时' : 'No runtime available yet')

  // 弹层高度跟着当前层级的内容平滑变化；第一次量出高度前保持自然高度，打开时不做动画。
  useLayoutEffect(() => {
    if (!open) { setHeight(undefined); return }
    const element = level.current
    if (!element) return
    const measure = () => setHeight(element.offsetHeight)
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(element)
    return () => observer.disconnect()
  }, [open, levelKey])
  // 换了层级：滚回顶部并露出选中的行；键盘操作时把焦点交给新层级的行，避免焦点落到页面上。
  useLayoutEffect(() => {
    if (!open || !list.current) return
    list.current.scrollTop = 0
    const rows = [...list.current.querySelectorAll<HTMLButtonElement>('[data-nav]:not(:disabled)')]
    const target = rows.find(row => row.getAttribute('aria-pressed') === 'true') || rows.find(row => row.hasAttribute('data-recent'))
    target?.scrollIntoView({ block: 'nearest' })
    if (focusRows.current) { (target || rows[0] || input.current)?.focus({ preventScroll: true }); focusRows.current = false }
    else if (!root.current?.contains(document.activeElement)) input.current?.focus({ preventScroll: true })
  }, [open, levelKey])

  // 键盘：上下在搜索框和各行之间移动，Enter 选中（搜索时在输入框里直接选第一个结果），右箭头进入运行时，左箭头返回。
  function navigate(event: ReactKeyboardEvent<HTMLDivElement>) {
    if (event.nativeEvent.isComposing || !list.current) return
    const rows = [...list.current.querySelectorAll<HTMLButtonElement>('[data-nav]:not(:disabled)')]
    const focused = document.activeElement
    const inInput = focused === input.current
    const index = rows.findIndex(row => row === focused)
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault()
      if (!rows.length) return
      const down = event.key === 'ArrowDown'
      if (index < 0) { (down ? rows[0] : rows[rows.length - 1]).focus(); return }
      const next = index + (down ? 1 : -1)
      if (next < 0) input.current?.focus(); else rows[Math.min(next, rows.length - 1)].focus()
    } else if (event.key === 'Enter' && inInput && searching) {
      event.preventDefault(); rows[0]?.click()
    } else if (event.key === 'ArrowRight' && index >= 0 && rows[index].hasAttribute('data-runtime')) {
      event.preventDefault(); rows[index].click()
    } else if (event.key === 'ArrowLeft' && !searching && levelKey !== 'runtimes' && !(inInput && query)) {
      event.preventDefault(); go('')
    }
  }

  // 第一级里推理服务这一行统一显示模型数；servicePick 只用来在第二级标出上次用的模型。
  const servicePick = usingService ? value.model : task ? '' : models.value(serviceRuntime)
  // 推理服务一行只在可用时出现（见 serviceAvailable），没连接、连不上、登录过期都在设置里处理。
  const serviceDetail = lockedTo(serviceRuntime) ? lockNote(zh ? 'Milo Cloud 的模型' : 'Milo Cloud models')
    : service.loading ? loadingCount(zh)
    : service.error ? (zh ? '暂时不可用' : 'Unavailable')
    : modelCount(service.models.length, zh)
  const serviceRecent = !task && !usingService && isServiceModel(servicePick) ? servicePick : ''
  const serviceActions = (service.configured || !!service.error) && !lockedTo(serviceRuntime) ? <button type="button" aria-label={zh ? '刷新 Milo Cloud 模型' : 'Refresh service models'} title={zh ? '刷新' : 'Refresh'} disabled={service.loading} onClick={service.refresh}><RefreshCw size={13} /></button> : undefined

  const content = searching ? <div className="model-search-results" role="group" aria-label={zh ? '搜索结果' : 'Search results'}>
      {serviceAvailable && !lockedTo(serviceRuntime) && serviceRows.map((model, index) => <ModelRow key={model.value} id={`${base}-search-${index}`} name={model.display_name} detail={serviceTitle} selected={value.model === model.value} onSelect={() => select({ runtime: serviceRuntime, model: model.value }, [])} model={model} zh={zh} />)}
      {availableLocal.map(info => <LocalRuntimeSearch key={info.id} {...localProps(info)} value={value} query={needle} select={select} zh={zh} />)}
      {noMatch(zh)}
    </div>
    : levelKey === `models:${serviceRuntime}` ? <section aria-label={serviceTitle}>
      <LevelHeader title={serviceTitle} actions={serviceActions} zh={zh} />
      {lockedTo(serviceRuntime) ? <p className="model-catalog-note">{lockNote(zh ? 'Milo Cloud 的模型' : 'Milo Cloud models')}</p>
        : service.loading ? <p className="model-catalog-note" role="status">{zh ? '正在读取 Milo Cloud 的模型…' : 'Loading Milo Cloud models…'}</p>
        : service.error ? <p className="model-catalog-note" role="alert">{service.error}</p>
        : serviceRows.map((model, index) => <ModelRow key={model.value} id={`${base}-service-${index}`} name={model.display_name} selected={value.model === model.value} recent={model.value === serviceRecent} onSelect={() => select({ runtime: serviceRuntime, model: model.value }, [])} model={model} zh={zh} />)}
    </section>
    : viewInfo ? <LocalRuntimeModels {...localProps(viewInfo)} value={value} remembered={models.value(viewInfo.id)} select={select} task={task} lockNote={localLockNote(viewInfo)} configure={(intent, connectionId) => { setOpen(false); setEditing(viewInfo.id); setIntent(intent); setConnectionId(connectionId) }} zh={zh} refreshRuntimes={runtimes.refresh} runtimesLoading={runtimes.loading} />
    : runtimes.loading ? <p className="model-catalog-note" role="status">{zh ? '正在检测本机运行时…' : 'Detecting local runtimes…'}</p>
    : runtimes.error ? <p className="model-catalog-note" role="alert">{zh ? '无法检测本机运行时，请刷新重试。' : 'Could not detect local runtimes. Refresh to retry.'}</p>
    : <p className="model-catalog-note">{zh ? '还没有可用的运行时。在设置里安装、登录或连接一个。' : 'No runtime is available yet. Install, sign in to, or connect one in Settings.'}</p>

  // 左边一列运行时：本机的用官方标志，Milo Cloud 用 Milo 标志放在最下面；点一下中间换成它的模型。
  const rail = <nav className="model-rail" aria-label={zh ? '运行时' : 'Runtimes'}>
    {availableLocal.map(info => { const name = info.name || fallbackName(info.id); return <button key={info.id} type="button" className="model-rail-button" data-nav="" data-runtime="" aria-pressed={!searching && view === info.id} aria-label={zh ? `${name}（本机）` : `${name} on this computer`} title={name} data-current={!usingService && value.runtime === info.id || undefined} onClick={() => { setQuery(''); go(info.id) }}><RuntimeIcon runtime={info.id} size={32} />{quota && <RailQuota runtime={info.id} model={value.runtime === info.id ? value.model : ''} />}</button> })}
    {serviceShown && <>{availableLocal.length > 0 && <hr />}<button type="button" className="model-rail-button" data-nav="" data-runtime="" aria-pressed={!searching && view === serviceRuntime} aria-label={serviceTitle} title={`${serviceTitle} · ${serviceDetail}`} data-current={usingService || undefined} onClick={() => { setQuery(''); go(serviceRuntime) }}><MiloMark size={32} />{quota && <RailQuota runtime={serviceRuntime} model={usingService ? value.model : ''} />}</button></>}
  </nav>

  // 右边一列思考强度：跟着当前选中的模型走，只列它支持的档位；「默认」沿用 CLI 自己的设置。
  const currentEffort = effort && efforts.includes(effort.value) ? effort.value : ''
  const effortColumn = effort ? <section className="model-effort" aria-label={zh ? '思考强度' : 'Effort'}>
    <header><b>{zh ? '思考强度' : 'Effort'}</b><small title={label}>{label}</small></header>
    {efforts.length > 0 ? ['', ...efforts].map(item => <button key={item || 'default'} type="button" className="model-effort-option" aria-pressed={item === currentEffort} disabled={disabled} onClick={() => { if (item !== currentEffort) effort.choose(item) }}>
      <span><b>{item ? effortLabel(item, zh) : (zh ? '默认' : 'Default')}</b>{!item && <small>{effortModel?.default_effort ? (zh ? `模型默认「${effortLabel(effortModel.default_effort, zh)}」` : `Model default: ${effortLabel(effortModel.default_effort, zh)}`) : (zh ? '沿用 CLI 设置' : 'Use the CLI setting')}</small>}</span>
      {item === currentEffort && <Check size={16} aria-hidden="true" />}
    </button>)
      : <p className="model-catalog-note">{usingService ? (zh ? 'Milo Cloud 的模型按默认强度运行。' : 'Milo Cloud models run at their default effort.') : (zh ? '这个模型不能调思考强度。' : 'This model has no effort setting.')}</p>}
  </section> : null
  const effortName = currentEffort ? effortLabel(currentEffort, zh) : ''
  const permissionChoice = permission ? permissionOptions(zh).find(option => option.value === permission.value) : undefined
  const PermissionIcon = permissionChoice?.icon

  return <>{quota && <QuotaMeter runtime={usingService ? serviceRuntime : value.runtime} model={value.model} zh={zh} open={() => { if (!open && !disabled) toggle() }} />}<div className={`model-picker model-selector${effort || permission ? ' is-combined' : ''}`} ref={root} title={task ? hint : undefined} onKeyDown={event => { if (event.key === 'Escape') { event.stopPropagation(); setOpen(false); trigger.current?.focus() } }}>
    <button ref={trigger} type="button" className={`model-trigger${runtimeWarning ? ' is-runtime-warning' : ''}`} disabled={disabled} aria-expanded={open} aria-label={warning ? (zh ? `选择模型（当前模型不可用：${warning}）` : `Choose model (current model unavailable: ${warning})`) : (zh ? '选择模型' : 'Choose model')} title={runtimeWarning || warning || [runtimeLabel, label, effortName, permissionChoice?.title].filter(Boolean).join(' · ')} onClick={toggle}>
      {runtimeWarning ? <><AlertTriangle className="model-trigger-warning" size={14} aria-hidden="true" /><span>{runtimeWarning}</span></>
        : <>{usingService ? <MiloMark size={18} /> : <RuntimeIcon runtime={value.runtime} size={18} />}{warning && <AlertTriangle className="model-trigger-warning" size={14} aria-hidden="true" />}<span>{label}</span>{!usingService && <small className="model-trigger-runtime is-visually-hidden">{runtimeLabel}</small>}{effortName && <small className="model-trigger-effort">{effortName}</small>}</>}
      {PermissionIcon && <PermissionIcon className={`model-trigger-permission${permissionChoice?.warning ? ' is-warning' : ''}`} size={14} aria-hidden="true" />}
      <ChevronDown size={14} aria-hidden="true" />
    </button>
    {open && !disabled && <div ref={menu} className={`model-menu model-catalog model-panel${effortColumn ? ' has-effort' : ''}`} aria-label={zh ? '模型' : 'Models'} onKeyDown={event => { keyboard.current = true; navigate(event) }} onPointerDown={() => { keyboard.current = false }}>
      <div className="model-panel-body">
        {rail}
        <div className="model-panel-main">
          <label className="model-catalog-search"><Search size={16} aria-hidden="true" /><input ref={input} autoFocus value={query} onChange={event => { const next = event.target.value; if (!!next.trim() !== searching) setMotion('fade'); setQuery(next) }} placeholder={zh ? '搜索全部模型…' : 'Search all models…'} aria-label={zh ? '搜索模型' : 'Search models'} /></label>
          <div ref={list} className="model-catalog-list">
            <div ref={level} key={levelKey} className={`model-level${motion === 'none' ? '' : ` is-${motion}`}`}>{content}</div>
          </div>
        </div>
        {effortColumn}
      </div>
      {/* 额度单独一行横跨整个面板，不占模型列表的高度。 */}
      {quota && !searching && view && <QuotaDetail runtime={view} model={(view === serviceRuntime ? usingService : !usingService && value.runtime === view) ? value.model : ''} zh={zh} setupKey={view === 'deepseek' ? () => { setOpen(false); setEditing('deepseek'); setIntent('add'); setConnectionId(undefined) } : undefined} />}
      {/* 安装、登录、连接 Milo Cloud、重新检测都在设置里；这里只留一个入口，不在对话里铺开不可用的运行时。 */}
      <footer className="model-catalog-footer"><button type="button" onClick={manage}><Settings2 size={16} aria-hidden="true" />{zh ? '管理运行时' : 'Manage runtimes'}</button>
        {permission && <PermissionMenu zh={zh} value={permission.value} choose={permission.choose} locked={!!permission.locked} disabled={disabled} fullAccess={supportsFullAccess(usingService ? serviceRuntime : value.runtime)} />}
      </footer>
    </div>}
    {editing && <ModelSettingsDialog config={models.configs.find(config => config.runtime === editing) || emptyConfig(editing)} intent={intent} connectionId={connectionId} zh={zh} close={() => setEditing('')} saved={(next, chosen) => {
      // 连接设置是全局的：新任务保存后直接选上新增或修改的那条连接的模型；已有任务里只更新设置，不替任务换模型（在菜单里选了才换）。
      models.save(next); if (editing === 'deepseek') void refreshRateLimits(true); if (chosen && !task) choose({ runtime: editing, model: chosen }); setEditing('')
    }} />}
  </div>
  </>
}

// 面板底部的权限：当前模式一个按钮，点开向上弹出三种模式和说明。运行时不支持「完全访问」时那一项不可选。
function PermissionMenu({ zh, value, choose, locked, disabled, fullAccess }: { zh: boolean; value: TaskPermissionMode; choose: (value: TaskPermissionMode) => void; locked: boolean; disabled: boolean; fullAccess: boolean }) {
  const [open, setOpen] = useState(false), id = useId()
  const options = permissionOptions(zh), selected = options.find(option => option.value === value) || options[1], Icon = selected.icon
  useEffect(() => { if (!locked && !fullAccess && value === 'full') choose('auto') }, [locked, fullAccess, value, choose])
  return <div className="model-permission" onKeyDown={event => { if (event.key === 'Escape' && open) { event.stopPropagation(); setOpen(false) } }}>
    <button type="button" className={`model-permission-trigger${selected.warning ? ' is-warning' : ''}`} disabled={disabled || locked} aria-expanded={open} aria-controls={open ? id : undefined} aria-label={zh ? `权限：${selected.title}` : `Permission: ${selected.title}`} onClick={() => setOpen(!open)}><Icon size={16} aria-hidden="true" /><span>{selected.title}</span>{!locked && <ChevronUp size={14} aria-hidden="true" />}</button>
    {open && <div id={id} className="model-permission-menu" role="menu" aria-label={zh ? '权限模式' : 'Permission mode'}>{options.map(option => { const OptionIcon = option.icon, unavailable = option.value === 'full' && !fullAccess; return <button key={option.value} type="button" role="menuitemradio" aria-checked={option.value === value} disabled={unavailable} className={option.warning ? 'is-warning' : undefined} onClick={() => { choose(option.value); setOpen(false) }}><OptionIcon size={16} aria-hidden="true" /><span><b>{option.title}</b><small>{unavailable ? (zh ? '当前运行时不支持此模式' : 'Not supported by this runtime') : option.description}</small></span>{option.value === value && <Check size={16} aria-hidden="true" />}</button> })}</div>}
  </div>
}
