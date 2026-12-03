import { fetchWithDiagnostics, friendlyTransportError, requestLocale } from './apiPresentation'

// 接口地址默认是当前页面的同源地址。手机网页经 Milo Cloud 转到某台电脑时，在启动时用 configureApi 换成那台电脑的转发前缀，
// 并给每个请求带上手机页面的标记头（见 mobile/）。模块用到 API_URL 时都是现取的，改了立即生效。
export let API_URL = (import.meta.env.VITE_API_URL || '').replace(/\/$/, '')
let extraHeaders: Record<string, string> = {}
// 手机 App 不走浏览器的网络请求，而是把请求放进和电脑之间的加密通道（见 mobile/link）：给了 transport 时，
// request、任务变化推送和附件上传都改走它。
export type ApiTransport = { fetch: (path: string, init?: { method?: string; headers?: Record<string, string>; body?: Uint8Array | string; signal?: AbortSignal }) => Promise<Response> }
let transport: ApiTransport | undefined
export function configureApi(base: string, headers: Record<string, string> = {}, via?: ApiTransport) { API_URL = base.replace(/\/$/, ''); extraHeaders = headers; transport = via; if (via) routeFetchThroughTransport() }

// 有些组件直接用 fetch 取接口内容（产出预览等）。App 里没有可以直接访问的后端，把以 /api/ 开头的请求也改走加密通道。
let fetchPatched = false
function routeFetchThroughTransport() {
  if (fetchPatched || typeof window === 'undefined') return
  fetchPatched = true
  const original = window.fetch.bind(window)
  window.fetch = async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input instanceof URL ? input.toString() : input.url
    if (!transport || !url.startsWith('/api/')) return original(input, init)
    const headers: Record<string, string> = {}
    new Headers(init?.headers).forEach((value, key) => { headers[key] = value })
    return transport.fetch(url, { method: init?.method, headers, body: typeof init?.body === 'string' ? init.body : undefined, signal: init?.signal || undefined })
  }
}

// onPhone：界面跑在手机上（App 里走加密通道，或手机网页经云端转发）。产出文件此时存到手机，而不是在电脑上打开。
export function onPhone() { return !!transport || API_URL.startsWith('/api/mobile/') }

// apiObjectURL 给图片这类要填进 src 的地址用：浏览器里原样返回；App 里先经加密通道取回内容，再给一个本地地址。
const objectURLs = new Map<string, Promise<string>>()
export function apiObjectURL(url: string): Promise<string> {
  if (!transport || !url) return Promise.resolve(url)
  let pending = objectURLs.get(url)
  if (!pending) {
    const via = transport
    pending = via.fetch(url).then(async response => { if (!response.ok) throw new Error(`HTTP ${response.status}`); return URL.createObjectURL(await response.blob()) })
    pending.catch(() => objectURLs.delete(url))
    objectURLs.set(url, pending)
    // 只留最近的一些，免得看过很多图片后占着内存。
    if (objectURLs.size > 60) { const oldest = objectURLs.keys().next().value; if (oldest !== undefined) { void objectURLs.get(oldest)?.then(value => URL.revokeObjectURL(value), () => undefined); objectURLs.delete(oldest) } }
  }
  return pending
}
export function apiHeaders(): Record<string, string> { return extraHeaders }
export function apiTransport(): ApiTransport | undefined { return transport }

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

// 桌面壳里 target=_blank 在 Windows 上不保证能拉起系统浏览器：任务正文和成果面板里的
// http(s) 链接改由本机后端用默认浏览器打开；网页版仍交给浏览器自己处理。
export function inDesktopShell(): boolean {
  return typeof window !== 'undefined' && '__TAURI_INTERNALS__' in window
}

export function openExternalURL(url: string): Promise<unknown> {
  return request('/api/open-url', { method: 'POST', headers: { 'X-Milo-Workspace': '1' }, body: JSON.stringify({ url }) })
}

export async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = { ...extraHeaders, Accept: 'application/json', 'Accept-Language': requestLocale(), 'Content-Type': 'application/json', ...(init?.headers as Record<string, string> | undefined) }
  const response = transport
    ? await transport.fetch(path, { method: init?.method, headers, body: typeof init?.body === 'string' ? init.body : init?.body instanceof Blob ? new Uint8Array(await init.body.arrayBuffer()) : undefined, signal: init?.signal || undefined })
    : await fetchWithDiagnostics(`${API_URL}${path}`, { ...init, headers })
  if (!response.ok) {
    const body = (await response.text()) || response.statusText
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

export interface InstalledSkill { id: string; name: string; description: string; version?: string; source: string; sources?: string[]; runtimes?: string[]; path: string; document?: string; builtin?: boolean }
// 导入位置：通用（~/.agents/skills，并链接给 Claude Code）、仅 Claude Code、仅 Codex。
export type SkillTarget = 'agents' | 'claude-code' | 'codex' | 'deepseek' | 'grok'
// 让技能所有运行时都能用：放进 ~/.agents/skills 并软链给 Claude Code。
export async function shareSkill(id: string): Promise<{ runtimes: string[] }> { return request(`/api/skills/${encodeURIComponent(id)}/share`, { method: 'POST' }) }
export async function shareAllSkills(): Promise<{ shared: string[]; failed: string[] }> { return request('/api/skills/share-all', { method: 'POST' }) }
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
export async function getSkill(id: string, source: string): Promise<InstalledSkill> { return (await request<{ skill: InstalledSkill }>(`/api/skills/${encodeURIComponent(id)}?source=${encodeURIComponent(source)}`)).skill }


// 暂存对话附件；用 XHR 才能拿到上传进度。
export function uploadChatFile(file: File, progress: (ratio: number) => void, signal: AbortSignal): Promise<import('./model').ChatFile> {
  if (transport) {
    // 加密通道里没有上传进度：整份发完再回。
    const via = transport
    return (async () => {
      const form = new FormData()
      form.append('file', file, file.name)
      const packed = new Response(form)
      const response = await via.fetch('/api/uploads', { method: 'POST', headers: { Accept: 'application/json', 'Accept-Language': requestLocale(), 'Content-Type': packed.headers.get('Content-Type') || 'multipart/form-data' }, body: new Uint8Array(await packed.arrayBuffer()), signal })
      const text = await response.text()
      if (!response.ok) throw new ApiError(text || response.statusText, response.status)
      progress(1)
      return JSON.parse(text)
    })()
  }
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest()
    xhr.open('POST', `${API_URL}/api/uploads`)
    xhr.setRequestHeader('Accept', 'application/json')
    xhr.setRequestHeader('Accept-Language', requestLocale())
    for (const [key, value] of Object.entries(extraHeaders)) xhr.setRequestHeader(key, value)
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
