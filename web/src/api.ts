import { fetchWithDiagnostics, friendlyTransportError, requestLocale } from './apiPresentation'
import type { FlowDetail, FlowSummary } from './model'

export const API_URL = (import.meta.env.VITE_API_URL || '').replace(/\/$/, '')

export class ApiError extends Error {
  constructor(message: string, readonly status: number, readonly diagnostics: string = message) {
    let reason = message
    try {
      const body: unknown = JSON.parse(message)
      if (body && typeof body === 'object' && 'error' in body && typeof body.error === 'string') reason = body.error
    } catch { /* Plain-text response. */ }
    super(friendlyTransportError(reason))
  }
}

// 内置了团队服务的版本在没登录或登录失效时，后端对接口一律回 401 login_required，登录门禁据此回到登录页。
export const loginRequiredEvent = 'milo:login-required'

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetchWithDiagnostics(`${API_URL}${path}`, {
    ...init,
    headers: { Accept: 'application/json', 'Accept-Language': requestLocale(), 'Content-Type': 'application/json', ...init?.headers },
  })
  if (!response.ok) {
    const body = (await response.text()) || response.statusText
    if (response.status === 401 && body.includes('"login_required":true')) window.dispatchEvent(new Event(loginRequiredEvent))
    throw new ApiError(body, response.status)
  }
  if (response.status === 204) return undefined as T
  try {
    return await response.json() as T
  } catch (error) {
    if (!(error instanceof SyntaxError)) throw error
    throw new ApiError(
      requestLocale() === 'zh-CN' ? '服务返回了非 JSON 响应，请检查前端 API 代理配置及后端服务连接。' : 'The service returned a non-JSON response. Check the frontend API proxy configuration and backend connection.',
      response.status,
      `${path}: HTTP ${response.status}; Content-Type: ${response.headers.get('content-type') || 'missing'}`,
    )
  }
}

export async function listFlows(): Promise<FlowSummary[]> {
  return (await request<{ flows: FlowSummary[] }>('/api/flows')).flows ?? []
}

export async function getFlow(id: string, revision?: number): Promise<FlowDetail> {
  const query = revision ? `?revision=${revision}` : ''
  return (await request<{ flow: FlowDetail }>(`/api/flows/${encodeURIComponent(id)}${query}`)).flow
}

export async function createFlow(input: { name: string; description?: string }): Promise<FlowDetail> {
  return (await request<{ flow: FlowDetail }>('/api/flows/new', { method: 'POST', body: JSON.stringify(input) })).flow
}
// The raw document text is forwarded untouched so the service decides what a valid Flow file is.
export async function importFlow(document: string): Promise<FlowDetail> {
  return (await request<{ flow: FlowDetail }>('/api/flows/import', { method: 'POST', body: document })).flow
}
export interface FlowDocument { kind: string; exported_at: string; flow: unknown }
export function exportFlow(id: string): Promise<FlowDocument> {
  return request(`/api/flows/${encodeURIComponent(id)}/export`)
}

export interface FlowHubSummary { namespace: string; name: string; version: string; visibility: string; digest: string; published_at: string; downloads: number; title: string; summary: string; nodes: number }
export interface FlowHubSettings { url: string }
export function getFlowHubSettings(): Promise<FlowHubSettings> { return request('/api/flowhub/settings') }
export function saveFlowHubSettings(settings: FlowHubSettings): Promise<FlowHubSettings> { return request('/api/flowhub/settings', { method: 'PUT', body: JSON.stringify(settings) }) }
export async function listFlowHub(query = ''): Promise<FlowHubSummary[]> { return (await request<{ flows: FlowHubSummary[] }>(`/api/flowhub/flows?q=${encodeURIComponent(query)}`)).flows ?? [] }
export async function getFlowHub(namespace: string, name: string, version: string): Promise<FlowDetail> { return (await request<{ flow: FlowDetail }>(`/api/flowhub/flows/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}/${encodeURIComponent(version)}`)).flow }
export async function installFlowHub(namespace: string, name: string, version: string): Promise<FlowDetail> { return (await request<{ flow: FlowDetail }>('/api/flowhub/install', { method: 'POST', body: JSON.stringify({ namespace, name, version }) })).flow }
export async function deleteInstalledFlowHub(id: string, confirmation: string): Promise<void> { await request(`/api/flowhub/installed/${encodeURIComponent(id)}`, { method: 'DELETE', body: JSON.stringify({ confirmation }) }) }
export async function publishFlowHub(input: { flow_id: string; version: string }): Promise<FlowDetail> { return (await request<{ flow: FlowDetail }>('/api/flowhub/publish', { method: 'POST', body: JSON.stringify(input) })).flow }

// flowhub 是从 FlowHub 安装或发布到 FlowHub 时记录的包来源。
export interface InstalledSkill { id: string; name: string; description: string; version?: string; source: string; sources?: string[]; path: string; document?: string; builtin?: boolean; flowhub?: { registry: string; namespace: string; name: string; version: string } }
// 导入位置：通用（~/.agents/skills，并链接给 Claude Code）、仅 Claude Code、仅 Codex。
export type SkillTarget = 'agents' | 'claude-code' | 'codex'
export async function importSkill(file: File, target: SkillTarget, overwrite = false): Promise<InstalledSkill> {
  const query = new URLSearchParams({ target, name: file.name, ...(overwrite ? { overwrite: '1' } : {}) })
  return (await request<{ skill: InstalledSkill }>(`/api/skills/import?${query}`, { method: 'POST', body: file, headers: { 'Content-Type': 'application/octet-stream' } })).skill
}
export async function exportSkill(skill: Pick<InstalledSkill, 'id' | 'source'>): Promise<Blob> {
  const response = await fetchWithDiagnostics(`${API_URL}/api/skills/${encodeURIComponent(skill.id)}/export?source=${encodeURIComponent(skill.source)}`, { headers: { 'Accept-Language': requestLocale() } })
  if (!response.ok) throw new ApiError((await response.text()) || response.statusText, response.status)
  return response.blob()
}
export async function deleteSkill(id: string): Promise<{ removed: string[]; trash: string }> { return request(`/api/skills/${encodeURIComponent(id)}`, { method: 'DELETE' }) }
export async function listSkills(query = ''): Promise<{ skills: InstalledSkill[]; roots: string[] }> {
  const value = await request<{ skills: InstalledSkill[]; roots: string[] }>(`/api/skills?q=${encodeURIComponent(query)}`)
  return { skills: value.skills ?? [], roots: value.roots ?? [] }
}
// FlowHub 上的技能包；installed 表示本机已有同名技能，installed_version 是从这个包安装的版本。
export interface FlowHubSkill { namespace: string; name: string; version: string; published_at: string; title: string; summary: string; readme?: string; skill?: { id: string; version?: string }; files: { name: string; digest: string; size: number }[]; installed?: boolean; installed_version?: string }
export async function listFlowHubSkills(query = ''): Promise<FlowHubSkill[]> { return (await request<{ packages: FlowHubSkill[] }>(`/api/flowhub/skills?q=${encodeURIComponent(query)}`)).packages ?? [] }
export async function getFlowHubSkill(namespace: string, name: string, version: string): Promise<FlowHubSkill> { return (await request<{ package: FlowHubSkill }>(`/api/flowhub/skills/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}/${encodeURIComponent(version)}`)).package }
export async function installFlowHubSkill(input: { namespace: string; name: string; version: string; target: SkillTarget; overwrite?: boolean }): Promise<InstalledSkill> { return (await request<{ skill: InstalledSkill }>('/api/flowhub/skills/install', { method: 'POST', body: JSON.stringify(input) })).skill }
export async function publishFlowHubSkill(input: { id: string; source: string; version: string }): Promise<FlowHubSkill> { return (await request<{ package: FlowHubSkill }>('/api/flowhub/skills/publish', { method: 'POST', body: JSON.stringify(input) })).package }
export async function getSkill(id: string, source: string): Promise<InstalledSkill> { return (await request<{ skill: InstalledSkill }>(`/api/skills/${encodeURIComponent(id)}?source=${encodeURIComponent(source)}`)).skill }

export interface FlowRevision { revision: number; name: string; description: string }
export function listFlowRevisions(id: string): Promise<{ revisions: FlowRevision[]; latest_revision: number }> { return request(`/api/flows/${encodeURIComponent(id)}/revisions`) }
export async function getFlowRevision(id: string, revision: number): Promise<FlowDetail> { return (await request<{ flow: FlowDetail }>(`/api/flows/${encodeURIComponent(id)}/revisions/${revision}`)).flow }
export async function restoreFlowRevision(id: string, revision: number, baseRevision: number): Promise<FlowDetail> { return (await request<{ flow: FlowDetail }>(`/api/flows/${encodeURIComponent(id)}/revisions/${revision}/restore`, { method: 'POST', body: JSON.stringify({ base_revision: baseRevision }) })).flow }

export interface NodeEdit { requires_human_approval?: boolean; owner?: string; deliverable_description?: string; reference_materials?: string; completion_criteria?: string; id: string; title: string; objective: string; dependencies: string[]; template_id?: string }
export async function editFlow(id: string, edit: { objective?: string; dependencies?: import('./model').FlowDependencies; name?: string; readme?: string; deliverable_description?: string; base_revision: number; description?: string; node?: NodeEdit; nodes?: NodeEdit[]; transitions?: import('./model').FlowTransition[]; presentation?: FlowDetail['presentation'] }): Promise<FlowDetail> {
  return (await request<{ flow: FlowDetail }>(`/api/flows/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify(edit) })).flow
}

// 暂存对话附件；用 XHR 才能拿到上传进度。
export function uploadChatFile(file: File, progress: (ratio: number) => void, signal: AbortSignal): Promise<import('./model').ChatFile> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', `${API_URL}/api/uploads`)
    xhr.setRequestHeader('Accept', 'application/json')
    xhr.setRequestHeader('Accept-Language', requestLocale())
    xhr.upload.onprogress = event => { if (event.lengthComputable) progress(event.loaded / event.total) }
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) { try { resolve(JSON.parse(xhr.responseText)) } catch { reject(new ApiError(xhr.responseText || 'invalid response', xhr.status)) } }
      else reject(new ApiError(xhr.responseText || xhr.statusText, xhr.status))
    }
    xhr.onerror = () => reject(new ApiError(requestLocale() === 'zh-CN' ? '上传失败，请检查与 Milo 服务的连接。' : 'Upload failed. Check the connection to Milo.', 0))
    xhr.onabort = () => reject(new DOMException('aborted', 'AbortError'))
    signal.addEventListener('abort', () => xhr.abort(), { once: true })
    const body = new FormData()
    body.append('file', file, file.name)
    xhr.send(body)
  })
}
