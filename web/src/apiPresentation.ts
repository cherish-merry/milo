// Resolve at request time, before React effects (including the provider's lang
// attribute update). This also respects a switch back to system language.
export function requestLocale(): 'zh-CN' | 'en' {
  let preference: string | null = null
  try { preference = localStorage.getItem('milo.locale') } catch { /* Storage may be unavailable. */ }
  if (preference === 'zh-CN' || preference === 'en') return preference
  return navigator.language.toLowerCase().startsWith('zh') ? 'zh-CN' : 'en'
}

// Only translate known transport messages. Backend/business diagnostics are not
// matched by keywords or rewritten: their detail is necessary for recovery.
export function friendlyTransportError(message: string): string {
  const zh = requestLocale() === 'zh-CN'
  switch (message) {
    case 'Failed to fetch':
    case 'Load failed':
    case 'NetworkError when attempting to fetch resource.':
      return zh ? '无法连接服务，请检查网络连接后重试。' : 'Could not connect to the service. Check your connection and try again.'
    case 'The server returned no event stream':
      return zh ? '服务未返回响应流，请重试。' : 'The server returned no response stream. Please try again.'
    default: return message
  }
}

export async function fetchWithDiagnostics(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
  try { return await fetch(input, init) }
  catch (error) {
    // Cancellation remains cancellation; callers rely on its name and signal.
    if (!(error instanceof Error) || error.name === 'AbortError') throw error
    const message = friendlyTransportError(error.message)
    if (message === error.message) throw error
    throw new Error(message, { cause: error })
  }
}
