import { request } from '../api'
import type { TaskWorkspaceDirectory } from './WorkspacePicker'
import type { TaskPermissionMode } from './PermissionModePicker'

export type AutomationRunStatus = 'running' | 'succeeded' | 'quiet' | 'action' | 'failed' | 'skipped' | 'cancelled'
export type AutomationRun = { id: string; trigger: 'schedule' | 'manual' | 'missed'; status: AutomationRunStatus; started_at: string; finished_at?: string; task_id?: string; cost_usd?: number; summary?: string; output?: string; exit_code?: number; notified?: string[]; notify_error?: string }
export type AutomationNotify = { feishu_webhook?: string; feishu_secret?: string; wecom_webhook?: string; only_issues?: boolean }
export type AutomationMode = 'agent' | 'script'
export type AutomationSession = 'new' | 'continue' | 'bind'
export type Automation = { id: string; title: string; mode: AutomationMode; prompt?: string; script?: string; trigger: 'schedule' | 'manual'; cron?: string; once?: boolean; session: AutomationSession; task_id?: string; quiet?: boolean; precheck?: string; notify: AutomationNotify; workspace?: TaskWorkspaceDirectory; runtime?: string; model?: string; permission_mode?: TaskPermissionMode; flow_id?: string; enabled: boolean; next_run_at?: string; run_count: number; created_at: string; updated_at: string; runs: AutomationRun[] }
export type AutomationInput = { title: string; mode: AutomationMode; prompt: string; script: string; trigger: 'schedule' | 'manual'; cron: string; once: boolean; session: AutomationSession; task_id: string; quiet: boolean; precheck: string; notify: AutomationNotify; workspace_id: string; runtime: string; model: string; permission_mode: TaskPermissionMode; flow_id: string; enabled?: boolean }

// 带工作目录的写操作需要本机同源标记，与任务接口一致。
function call<T>(path: string, method: string, body?: unknown, signal?: AbortSignal) {
  return request<T>(`/api/automations${path}`, { method, signal, headers: { 'X-Milo-Workspace': '1' }, ...(body === undefined ? {} : { body: JSON.stringify(body) }) })
}
const id = (value: string) => `/${encodeURIComponent(value)}`
export const automationAPI = {
  list: (signal?: AbortSignal) => call<{ automations: Automation[] }>('', 'GET', undefined, signal).then(value => value.automations || []),
  create: (input: AutomationInput) => call<{ automation: Automation }>('', 'POST', input).then(value => value.automation),
  update: (automation: string, input: AutomationInput) => call<{ automation: Automation }>(id(automation), 'PUT', input).then(value => value.automation),
  remove: (automation: string) => call<{ deleted: boolean }>(id(automation), 'DELETE'),
  run: (automation: string) => call<{ automation: Automation; run: AutomationRun }>(`${id(automation)}/run`, 'POST', {}).then(value => value.automation),
  setEnabled: (automation: string, enabled: boolean) => call<{ automation: Automation }>(`${id(automation)}/enabled`, 'POST', { enabled }).then(value => value.automation),
  preview: (cron: string, signal?: AbortSignal) => call<{ next: string[] }>('/preview', 'POST', { cron }, signal).then(value => value.next),
  testNotify: (title: string, notify: AutomationNotify) => call<{ sent: string[] }>('/notify-test', 'POST', { title, notify }),
}

export function automationInput(value?: Automation): AutomationInput {
  return { title: value?.title || '', mode: value?.mode || 'agent', prompt: value?.prompt || '', script: value?.script || '', trigger: value?.trigger || 'schedule', cron: value?.cron || '0 9 * * *', once: !!value?.once, session: value?.session || 'new', task_id: value?.session === 'bind' ? value.task_id || '' : '', quiet: !!value?.quiet, precheck: value?.precheck || '', notify: { ...value?.notify }, workspace_id: value?.workspace?.id || '', runtime: value?.runtime || '', model: value?.model || '', permission_mode: value?.permission_mode || 'auto', flow_id: value?.flow_id || '' }
}

// 计划编辑器：常用频率用表单选，其余直接写 Cron。表单与 Cron 双向转换，编辑时能还原成原来的选项。
export type Frequency = 'hourly' | 'daily' | 'weekdays' | 'weekly' | 'monthly' | 'custom'
export type ScheduleDraft = { frequency: Frequency; time: string; minute: number; weekdays: number[]; day: number; cron: string }
const two = (value: number) => String(value).padStart(2, '0')
const number = (value: string, max: number) => /^\d+$/.test(value) && Number(value) <= max ? Number(value) : undefined

export function scheduleFromCron(cron: string): ScheduleDraft {
  const fields = cron.trim().split(/\s+/)
  const base: ScheduleDraft = { frequency: 'custom', time: '09:00', minute: 0, weekdays: [1], day: 1, cron: cron.trim() }
  if (fields.length !== 5) return base
  const [m, h, dom, month, dow] = fields, minute = number(m, 59), hour = number(h, 23)
  if (minute === undefined || month !== '*') return base
  if (h === '*' && dom === '*' && dow === '*') return { ...base, frequency: 'hourly', minute }
  if (hour === undefined) return base
  const time = `${two(hour)}:${two(minute)}`
  if (dom === '*' && dow === '*') return { ...base, frequency: 'daily', time }
  if (dom === '*' && dow === '1-5') return { ...base, frequency: 'weekdays', time }
  if (dom === '*' && /^[0-7](,[0-7])*$/.test(dow)) return { ...base, frequency: 'weekly', time, weekdays: [...new Set(dow.split(',').map(value => Number(value) % 7))] }
  const day = number(dom, 31)
  if (dow === '*' && day && day >= 1) return { ...base, frequency: 'monthly', time, day }
  return base
}

export function cronFromSchedule(draft: ScheduleDraft): string {
  const [hour, minute] = (draft.time || '09:00').split(':').map(value => Number(value) || 0)
  switch (draft.frequency) {
    case 'hourly': return `${draft.minute} * * * *`
    case 'daily': return `${minute} ${hour} * * *`
    case 'weekdays': return `${minute} ${hour} * * 1-5`
    case 'weekly': return `${minute} ${hour} * * ${[...draft.weekdays].sort(weekdayOrder).join(',') || '1'}`
    case 'monthly': return `${minute} ${hour} ${draft.day} * *`
    default: return draft.cron.trim()
  }
}

// 周一排在最前，周日最后，符合中文习惯。
export const weekdayOrder = (a: number, b: number) => (a || 7) - (b || 7)
export function weekdayName(day: number, zh: boolean) { return zh ? ['日', '一', '二', '三', '四', '五', '六'][day % 7] : ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'][day % 7] }

// describeCron 把常见 Cron 写成一句话，例如「工作日 09:00」「每月 3 日 09:00」；认不出的原样显示。
export function describeCron(cron: string | undefined, zh: boolean): string {
  if (!cron) return zh ? '未设置' : 'Not set'
  const draft = scheduleFromCron(cron)
  switch (draft.frequency) {
    case 'hourly': return zh ? `每小时第 ${draft.minute} 分` : `Hourly at :${two(draft.minute)}`
    case 'daily': return zh ? `每天 ${draft.time}` : `Daily ${draft.time}`
    case 'weekdays': return zh ? `工作日 ${draft.time}` : `Weekdays ${draft.time}`
    case 'weekly': {
      const days = [...draft.weekdays].sort(weekdayOrder)
      if (days.join() === '6,0') return zh ? `周末 ${draft.time}` : `Weekends ${draft.time}`
      return zh ? `每周${days.map(day => weekdayName(day, true)).join('、')} ${draft.time}` : `${days.map(day => weekdayName(day, false)).join(', ')} ${draft.time}`
    }
    case 'monthly': return zh ? `每月 ${draft.day} 日 ${draft.time}` : `Monthly on day ${draft.day}, ${draft.time}`
  }
  const fields = cron.trim().split(/\s+/)
  const every = fields[0]?.match(/^\*\/(\d+)$/)
  if (fields.length === 5 && every && fields.slice(1).every(field => field === '*')) return zh ? `每 ${every[1]} 分钟` : `Every ${every[1]} min`
  const hours = fields[1]?.match(/^\*\/(\d+)$/)
  if (fields.length === 5 && hours && /^\d+$/.test(fields[0]) && fields.slice(2).every(field => field === '*')) return zh ? `每 ${hours[1]} 小时` : `Every ${hours[1]} h`
  return `Cron · ${cron.trim()}`
}

export function describeSchedule(automation: Pick<Automation, 'trigger' | 'cron' | 'once'>, zh: boolean) {
  if (automation.trigger === 'manual') return zh ? '仅手动运行' : 'Manual only'
  return describeCron(automation.cron, zh) + (automation.once ? (zh ? '（一次）' : ' (once)') : '')
}

function sameDay(a: Date, b: Date) { return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate() }

// 「今天 11:14」「明天 09:00」「11-03 09:00」；跨年时带年份。
export function formatWhen(value: string | undefined, zh: boolean, seconds = false, now = new Date()) {
  const time = value ? new Date(value) : undefined
  if (!time || Number.isNaN(time.getTime())) return ''
  const clock = `${two(time.getHours())}:${two(time.getMinutes())}${seconds ? `:${two(time.getSeconds())}` : ''}`
  const tomorrow = new Date(now); tomorrow.setDate(now.getDate() + 1)
  const yesterday = new Date(now); yesterday.setDate(now.getDate() - 1)
  if (sameDay(time, now)) return zh ? `今天 ${clock}` : `Today ${clock}`
  if (sameDay(time, tomorrow)) return zh ? `明天 ${clock}` : `Tomorrow ${clock}`
  if (sameDay(time, yesterday)) return zh ? `昨天 ${clock}` : `Yesterday ${clock}`
  const date = `${two(time.getMonth() + 1)}-${two(time.getDate())}`
  return `${time.getFullYear() === now.getFullYear() ? date : `${time.getFullYear()}-${date}`} ${clock}`
}

// 距离下一次运行还有多久：「5 分钟后」「3 小时后」「3 天后」。
export function untilText(value: string | undefined, zh: boolean, now = Date.now()) {
  const time = value ? Date.parse(value) : NaN
  if (!Number.isFinite(time)) return ''
  const minutes = Math.round((time - now) / 60000)
  if (minutes < 1) return zh ? '即将运行' : 'any moment'
  if (minutes < 60) return zh ? `${minutes} 分钟后` : `in ${minutes}m`
  const hours = Math.round(minutes / 60)
  if (hours < 24) return zh ? `${hours} 小时后` : `in ${hours}h`
  const days = Math.round(hours / 24)
  return zh ? `${days} 天后` : `in ${days}d`
}

export function formatDuration(start: string, end: string | undefined, zh: boolean) {
  const ms = Date.parse(end || '') - Date.parse(start)
  if (!Number.isFinite(ms) || ms < 0) return ''
  const seconds = ms / 1000
  if (seconds < 60) return zh ? `${seconds.toFixed(1)} 秒` : `${seconds.toFixed(1)}s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return zh ? `${minutes} 分 ${Math.round(seconds % 60)} 秒` : `${minutes}m ${Math.round(seconds % 60)}s`
  return zh ? `${Math.floor(minutes / 60)} 小时 ${minutes % 60} 分` : `${Math.floor(minutes / 60)}h ${minutes % 60}m`
}

export function runStatusText(status: AutomationRunStatus, zh: boolean) {
  const text: Record<AutomationRunStatus, [string, string]> = { running: ['运行中', 'Running'], succeeded: ['成功', 'Succeeded'], quiet: ['无更新', 'No update'], action: ['待处理', 'Needs you'], failed: ['失败', 'Failed'], skipped: ['已跳过', 'Skipped'], cancelled: ['已取消', 'Cancelled'] }
  return (text[status] || [status, status])[zh ? 0 : 1]
}

export function sessionText(session: AutomationSession, zh: boolean) {
  return session === 'continue' ? (zh ? '持续同一任务' : 'Same task') : session === 'bind' ? (zh ? '绑定已有任务' : 'Bound task') : (zh ? '每次新建任务' : 'New task each run')
}

export function runtimeText(runtime?: string) { return runtime === 'codex' ? 'Codex' : runtime === 'deepseek' ? 'DeepSeek' : runtime === 'grok' ? 'Grok' : runtime === 'claude-code' || !runtime ? 'Claude Code' : runtime }

// 列表状态：停用 > 运行中 > 最近一次失败或待处理 > 正常。
export function automationState(automation: Automation): 'disabled' | 'running' | 'failed' | 'action' | 'ok' {
  const last = automation.runs.at(-1)
  if (last?.status === 'running') return 'running'
  if (!automation.enabled) return 'disabled'
  if (last?.status === 'failed') return 'failed'
  if (last?.status === 'action') return 'action'
  return 'ok'
}
