import { useEffect, useSyncExternalStore } from 'react'
import { request } from '../api'

// connection：native 走 CLI 自己的配置和登录，custom 走 Milo 设置里的自定义连接。
// efforts 是模型支持的思考强度（由低到高），default_effort 是 CLI 目录标注的默认档。
// connection_id、connection_host：自定义连接的模型走哪一条连接（修改时按 id 打开，主机用来区分同名模型）。
export type DiscoveredModel = { value: string; display_name: string; resolved_model?: string; connection?: 'native' | 'custom'; connection_id?: string; connection_host?: string; efforts?: string[]; default_effort?: string }
// missing_env：CLI 自身配置要求、但后端环境和登录 shell 里都没有的环境变量，这时走 native 连接的模型无法运行。
// native_host：CLI 自身配置经环境变量指向的服务主机（如把 Claude Code 指到 DeepSeek 的兼容接口）；没改地址时没有。
type ModelList = { models: DiscoveredModel[]; default_model: string; missing_env?: string; native_host?: string }

// Claude Code、Codex、DeepSeek（dsh）和 Grok 都从本机 CLI 读取模型目录。
export const discoversModels = (runtime: string) => runtime === 'claude-code' || runtime === 'codex' || runtime === 'deepseek' || runtime === 'grok'

// 模型目录的缓存键：后端的结果只取决于运行时、CLI 运行的目录（任务或工作空间的本机目录；没有目录或在设备上执行时
// 是临时目录）和 Milo 里这个运行时的连接配置（见 modelConfigKey），与具体是哪个任务无关。
// scope 由调用方按目录给出：同一目录下的任务和新任务草稿共用一份目录。
export type DiscoveryScope = { scope: string; taskID?: string; workspaceID?: string }
export const temporaryScope: DiscoveryScope = { scope: 'temp' }

type ScopeWorkspace = { id: string; path: string; device?: string }
// discoveryScope 对应后端选目录的规则（internal/server/model_discovery.go）：本机目录按路径；在设备上执行时用临时目录；
// 没选目录的任务用任务自己的私有目录；没选目录的新任务用临时目录。
export function discoveryScope(task?: { id: string; workspace?: ScopeWorkspace }, draft?: ScopeWorkspace): DiscoveryScope {
  if (task) {
    const scope = !task.workspace ? `task:${task.id}` : task.workspace.device ? 'temp' : `dir:${task.workspace.path}`
    return { scope, taskID: task.id }
  }
  if (!draft) return temporaryScope
  return { scope: draft.device ? 'temp' : `dir:${draft.path}`, workspaceID: draft.id }
}

// modelConfigKey 是影响目录结果的连接配置（提供方、地址、默认模型、是否有密钥）；配置变了就是另一份目录。
// 多条自定义连接（Claude Code、Codex）也算在内：新增、修改任何一条，目录都要重新读。
export const modelConfigKey = (config?: { provider?: string; base_url?: string; model?: string; has_api_key?: boolean; connections?: { id: string; base_url: string; model: string; has_api_key: boolean }[] }) => JSON.stringify([config?.provider || 'native', config?.base_url || '', config?.model || '', !!config?.has_api_key, (config?.connections ?? []).map(item => [item.id, item.base_url, item.model, item.has_api_key])])

type Entry = { data?: ModelList; failed?: boolean; loading: boolean; at: number }

// 整个页面共用一份缓存：每个运行时每个目录只读一次，打开菜单、切换任务或运行时都直接用缓存；
// 只有用户点刷新（refreshDiscoveredModels）或保存了这个运行时的连接设置（invalidateDiscoveredModels）才重新读。
// 读取失败不长期缓存：点刷新会重试，之后重新挂载的菜单在一段时间后也会重试。
const entries = new Map<string, Entry>()
const tokens = new Map<string, number>()
const listeners = new Set<() => void>()
const failureRetryMs = 30_000
let requests = 0

const cacheKey = (runtime: string, scope: string, configuration: string) => `${runtime}\u0000${scope}\u0000${configuration}`
function emit() { for (const listener of listeners) listener() }
function subscribe(listener: () => void) { listeners.add(listener); return () => { listeners.delete(listener) } }

function valid(data: ModelList) {
  return Array.isArray(data?.models) && data.models.length > 0 && typeof data.default_model === 'string' && data.models.every(model => typeof model.value === 'string' && !!model.value && typeof model.display_name === 'string' && !!model.display_name)
}

function load(key: string, runtime: string, target: DiscoveryScope) {
  const token = (tokens.get(key) || 0) + 1
  tokens.set(key, token)
  const previous = entries.get(key)
  entries.set(key, { data: previous?.data, loading: true, at: Date.now() })
  emit()
  const query = new URLSearchParams(target.taskID ? { task_id: target.taskID } : target.workspaceID ? { workspace_id: target.workspaceID } : {})
  requests++
  request<ModelList>(`/api/model-settings/${encodeURIComponent(runtime)}/models${query.size ? `?${query}` : ''}`).then(data => {
    if (!valid(data)) throw new Error('invalid model list')
    if (tokens.get(key) === token) { entries.set(key, { data, loading: false, at: Date.now() }); emit() }
  }).catch(() => {
    if (tokens.get(key) === token) { entries.set(key, { failed: true, loading: false, at: Date.now() }); emit() }
  })
}

// ensure 只在没有缓存（或上次失败已过一段时间）时读取；正在读取的请求直接复用。
function ensure(key: string, runtime: string, target: DiscoveryScope) {
  const entry = entries.get(key)
  if (entry && (entry.loading || !entry.failed || Date.now() - entry.at < failureRetryMs)) return
  load(key, runtime, target)
}

// invalidateDiscoveredModels 丢掉一个运行时在所有目录下的缓存（例如保存了新的连接设置或密钥）；正在显示的菜单随即重新读取。
export function invalidateDiscoveredModels(runtime: string) {
  for (const key of [...entries.keys()]) {
    if (key.startsWith(`${runtime}\u0000`)) { entries.delete(key); tokens.set(key, (tokens.get(key) || 0) + 1) }
  }
  emit()
}

// 仅供测试和排查：页面加载以来实际发出的模型目录请求数。
export function discoveredModelRequests() { return requests }
if (typeof window !== 'undefined') (window as unknown as { __miloModelDiscoveryRequests?: () => number }).__miloModelDiscoveryRequests = discoveredModelRequests

// enabled 为 false 时不读取：本机模型只在需要时识别，避免打开页面就把每个 CLI 都启动一遍。
export function useDiscoveredModels(runtime: string, target: DiscoveryScope = temporaryScope, configuration = modelConfigKey(), enabled = true) {
  const key = cacheKey(runtime, target.scope, configuration)
  const active = enabled && discoversModels(runtime)
  const entry = useSyncExternalStore(subscribe, () => entries.get(key))
  const { taskID, workspaceID } = target
  // 缓存被清掉（刷新、保存设置）时 entry 变为空，这里会重新读取。
  useEffect(() => { if (active) ensure(key, runtime, { scope: target.scope, taskID, workspaceID }) }, [active, key, runtime, target.scope, taskID, workspaceID, entry])
  const current = active ? entry : undefined
  return {
    models: current?.data?.models || [], defaultModel: current?.data?.default_model || '', missingEnv: current?.data?.missing_env || '', nativeHost: current?.data?.native_host || '',
    loading: active && (!current || (current.loading && !current.data)), failed: !!current?.failed && !current.loading,
    // 刷新：这个运行时在所有目录下的缓存都作废（登录、CLI 版本变化影响所有目录），当前目录立即重新读取。
    refresh: () => { invalidateDiscoveredModels(runtime); if (active) load(key, runtime, { scope: target.scope, taskID, workspaceID }) },
  }
}
