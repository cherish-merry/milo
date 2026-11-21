import { API_URL, request } from '../api'

// 运行时的状态与动作：就绪卡（首次启动引导）、设置页的运行时卡、模型选择器第一级共用同一套判定和文案。
// 状态由后端探测得出（/api/runtimes，见 internal/task/runtime_selection.go），探测只读、不登录、不调模型；
// 安装和登录由 Milo 在后台跑官方命令（internal/server/runtime_actions.go），进行中或失败时附在 action 里。

export type RuntimeActionKind = 'install' | 'login'
export type RuntimeAction = { kind: RuntimeActionKind; state: 'running' | 'failed'; url?: string; command?: string; needs_code?: boolean; exit_code?: number; last_line?: string; started_at?: string }
// install：managed 有一键安装（官方安装器），manual 只给说明让用户自己装。auth：unknown 表示没探测或探测不了，按可用处理。
export type RuntimeInfo = { id: string; name: string; installed: boolean; available: boolean; task_capable: boolean; reason?: string; version?: string; auth?: 'signed_in' | 'login_required' | 'unknown'; account?: string; install?: 'managed' | 'manual'; action?: RuntimeAction; install_command?: string; login_command?: string }

export type RuntimeBaseStatus = 'not_installed' | 'incompatible' | 'login_required' | 'ready' | 'unsupported'
export type RuntimeStatus = RuntimeBaseStatus | 'installing' | 'logging_in' | 'install_failed' | 'login_failed'

// 本机运行时的固定顺序：有一键安装和登录探测的在前；Grok、DeepSeek 没有，收在“更多运行时”里。
export const localRuntimeOrder = ['claude-code', 'codex', 'grok', 'deepseek']
export const managedRuntimes = ['claude-code', 'codex']
const names: Record<string, string> = { 'claude-code': 'Claude Code', codex: 'Codex', grok: 'Grok', deepseek: 'DeepSeek' }
export const runtimeName = (info: Pick<RuntimeInfo, 'id' | 'name'>) => info.name || names[info.id] || info.id
// 安装器和登录页是谁家的：面板里说清 Milo 调的是官方的东西。
export const runtimeVendor = (id: string) => ({ 'claude-code': 'Anthropic', codex: 'OpenAI', grok: 'xAI', deepseek: 'DeepSeek' } as Record<string, string>)[id] || ''
// CLI 的命令名：没有一键安装的运行时，告诉用户装好后要在 PATH 里能找到谁。
export const runtimeBinary = (id: string) => ({ 'claude-code': 'claude', codex: 'codex', grok: 'grok', deepseek: 'dsh' } as Record<string, string>)[id] || id

// baseRuntimeStatus 不看进行中的动作：决定一行排在哪、就绪与否。
export function baseRuntimeStatus(info: RuntimeInfo): RuntimeBaseStatus {
  if (!info.installed) return 'not_installed'
  if (info.reason === 'adapter_unavailable') return 'unsupported'
  if (!info.available || !info.task_capable) return 'incompatible'
  if (info.auth === 'login_required') return 'login_required'
  return 'ready'
}

export function runtimeStatus(info: RuntimeInfo): RuntimeStatus {
  const action = info.action
  if (action?.state === 'running') return action.kind === 'install' ? 'installing' : 'logging_in'
  if (action?.state === 'failed') return action.kind === 'install' ? 'install_failed' : 'login_failed'
  return baseRuntimeStatus(info)
}

export const runtimeReady = (info?: RuntimeInfo) => !!info && baseRuntimeStatus(info) === 'ready'

// 状态点：none 没装 / 要你填地址，warn 要你做点什么，ok 就绪，live 进行中。
export type StatusDot = 'none' | 'warn' | 'ok' | 'live'
export function runtimeDot(status: RuntimeStatus): StatusDot {
  if (status === 'ready') return 'ok'
  if (status === 'installing' || status === 'logging_in') return 'live'
  if (status === 'not_installed') return 'none'
  return 'warn'
}

// 一句话状态，三处界面共用。
export function runtimeStatusText(info: RuntimeInfo, zh: boolean): string {
  switch (runtimeStatus(info)) {
    case 'ready': return info.account ? (zh ? `已就绪 · 已登录为 ${info.account}` : `Ready · signed in as ${info.account}`) : (zh ? '已就绪' : 'Ready')
    case 'not_installed': return zh ? '未检测到安装' : 'Not installed'
    case 'login_required': return zh ? '已安装 · 未登录' : 'Installed · not signed in'
    case 'incompatible':
      if (info.reason === 'probe_failed') return zh ? '本地探测失败，请重新检测' : 'Local check failed; detect again'
      if (tooOld(info)) return zh ? '版本太旧，缺少 Milo 需要的能力' : 'Too old; missing capabilities Milo needs'
      return zh ? '尚未接入任务协议' : 'Task protocol not supported'
    case 'unsupported': return zh ? '运行时适配器不可用' : 'Runtime adapter unavailable'
    case 'installing': return zh ? '正在安装…' : 'Installing…'
    case 'logging_in': return zh ? '已安装 · 正在登录…' : 'Installed · signing in…'
    case 'install_failed': return zh ? '没装成' : 'Install did not finish'
    case 'login_failed': return zh ? '已安装 · 登录没有完成' : 'Installed · sign-in did not finish'
  }
}

// 装了但缺能力：后端探测给的原因是版本问题；没有原因、只是没接任务协议的另算。
const tooOld = (info: RuntimeInfo) => info.reason === 'missing_capabilities' || info.reason === 'incompatible' || info.reason === 'tool_free_boundaries_unsupported' || (!!info.task_capable && !info.available)

// 短版：模型选择器按钮上“Claude Code · 未登录”这种写法用。
export function runtimeStatusShort(info: RuntimeInfo, zh: boolean): string {
  switch (runtimeStatus(info)) {
    case 'login_required': return zh ? '未登录' : 'not signed in'
    case 'logging_in': return zh ? '正在登录…' : 'signing in…'
    case 'incompatible': return info.reason === 'probe_failed' ? (zh ? '探测失败' : 'check failed') : tooOld(info) ? (zh ? '版本太旧' : 'too old') : (zh ? '未接入任务协议' : 'no task protocol')
    default: return runtimeStatusText(info, zh)
  }
}

// 行末按钮：做什么、怎么显示。primary 只在推荐行上用，由调用方决定。
export type RowAction = { kind: RuntimeActionKind | 'cancel' | 'manual' | 'retry'; label: string; tone: 'default' | 'ghost' }
export function runtimeRowAction(info: RuntimeInfo, zh: boolean): RowAction | null {
  const status = runtimeStatus(info)
  // 只有后端明确说有官方安装器的才给“安装 / 更新”。
  const managed = info.install === 'managed'
  switch (status) {
    case 'ready': return null
    case 'installing': case 'logging_in': return { kind: 'cancel', label: zh ? '取消' : 'Cancel', tone: 'ghost' }
    case 'install_failed': return { kind: 'retry', label: zh ? '重试' : 'Retry', tone: 'default' }
    case 'login_failed': return { kind: 'retry', label: zh ? '重新登录' : 'Sign in again', tone: 'default' }
    case 'login_required': return { kind: 'login', label: zh ? '登录' : 'Sign in', tone: 'default' }
    case 'not_installed': return managed ? { kind: 'install', label: zh ? '安装' : 'Install', tone: 'default' } : { kind: 'manual', label: zh ? '怎么装' : 'How to install', tone: 'ghost' }
    case 'incompatible': case 'unsupported': return managed && status === 'incompatible' && tooOld(info) ? { kind: 'install', label: zh ? '更新' : 'Update', tone: 'default' } : managed || info.install === 'manual' ? { kind: 'manual', label: zh ? '怎么装' : 'How to install', tone: 'ghost' } : null
  }
}

export const startRuntimeAction = (id: string, kind: RuntimeActionKind) => request<RuntimeAction>(`/api/runtimes/${encodeURIComponent(id)}/${kind}`, { method: 'POST' })
export const cancelRuntimeAction = (id: string) => request<void>(`/api/runtimes/${encodeURIComponent(id)}/action`, { method: 'DELETE' })
export const submitRuntimeCode = (id: string, code: string) => request<RuntimeAction>(`/api/runtimes/${encodeURIComponent(id)}/action/code`, { method: 'POST', body: JSON.stringify({ code }) })
// 日志是纯文本（最后 64 KB），不走 JSON 封装。
export async function fetchRuntimeLog(id: string, kind: RuntimeActionKind) {
  const response = await fetch(`${API_URL}/api/runtimes/${encodeURIComponent(id)}/action/log?kind=${kind}`, { headers: { Accept: 'text/plain' } })
  return response.ok ? response.text() : ''
}
