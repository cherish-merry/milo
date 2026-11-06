import { useEffect, useState } from 'react'
import { request } from '../api'

export type DiscoveredModel = { value: string; display_name: string; resolved_model?: string }
type ModelList = { models: DiscoveredModel[]; default_model: string }

// Claude Code 与 Codex 都从本机 CLI 读取模型目录。
export const discoversModels = (runtime: string) => runtime === 'claude-code' || runtime === 'codex'

// enabled 为 false 时不读取：本机模型只在需要时识别，避免打开页面就把每个 CLI 都启动一遍。
export function useDiscoveredModels(runtime: string, taskID?: string, workspaceID?: string, configuration = '', enabled = true) {
  const [revision, setRevision] = useState(0)
  const query = new URLSearchParams(taskID ? { task_id: taskID } : workspaceID ? { workspace_id: workspaceID } : {})
  const url = `/api/model-settings/${encodeURIComponent(runtime)}/models${query.size ? `?${query}` : ''}`
  const key = `${url}:${configuration}:${revision}`
  const [state, setState] = useState<{ key: string; data?: ModelList; failed?: boolean }>({ key: '' })
  useEffect(() => {
    if (!enabled || !discoversModels(runtime)) return
    const abort = new AbortController()
    request<ModelList>(url, { signal: abort.signal }).then(data => {
      if (!Array.isArray(data?.models) || !data.models.length || typeof data.default_model !== 'string' || data.models.some(model => typeof model.value !== 'string' || !model.value || typeof model.display_name !== 'string' || !model.display_name)) throw new Error('invalid model list')
      if (!abort.signal.aborted) setState({ key, data })
    }).catch(() => { if (!abort.signal.aborted) setState({ key, failed: true }) })
    return () => abort.abort()
  }, [runtime, url, key, enabled])
  const current = state.key === key ? state : undefined
  return { models: current?.data?.models || [], defaultModel: current?.data?.default_model || '', loading: enabled && discoversModels(runtime) && !current, failed: !!current?.failed, refresh: () => setRevision(value => value + 1) }
}
