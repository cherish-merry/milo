import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { X } from 'lucide-react'
import { request } from '../api'
import { modelConfigKey, temporaryScope, useDiscoveredModels } from './useDiscoveredModels'
import './model-settings.css'

export type Runtime = 'claude-code' | 'codex' | 'deepseek' | 'grok'
export type Provider = 'native' | 'anthropic' | 'openai-responses' | 'deepseek-api-key' | 'xai-api-key'
// add：新增一条自定义连接；edit：修改指定的一条（Claude Code、Codex 按连接 id；DeepSeek、Grok 只有一条 API key 连接）。
export type ModelSettingsIntent = 'add' | 'edit'
// 一条 Milo 自定义连接：Claude Code、Codex 每个运行时可以有多条，各有自己的地址、模型和密钥（密钥不回传）。
export type ModelConnection = { id: string; base_url: string; model: string; has_api_key: boolean }
export type ModelConfig = { runtime: Runtime; provider: Provider; base_url: string; model: string; has_api_key: boolean; connections?: ModelConnection[] }
// 指定某条连接的模型值；同名模型在不同连接上靠它区分（与后端 runner.CustomModelValue 一致）。
export const customModelValue = (id: string) => `milo-custom:${id}`
// connectionValue：连接在模型目录里的值。第一条配置了某个模型的连接直接用模型名，其余用 milo-custom:<id>（与后端 connectionValues 一致）。
export function connectionValue(config: ModelConfig, id: string) {
  const alias = (connection: ModelConnection) => connection.model || (config.runtime === 'claude-code' ? 'default' : '')
  const seen = new Set<string>()
  for (const connection of config.connections ?? []) {
    const name = alias(connection), first = !!name && !seen.has(name)
    if (name) seen.add(name)
    if (connection.id === id) return first ? name : customModelValue(id)
  }
  return customModelValue(id)
}
// saved 回传保存后的设置；chosen 是新增或修改的那条连接在模型目录里的值（新任务保存后直接选上它）。
type SavedHandler = (config: ModelConfig, chosen?: string) => void
export const multiConnection = (runtime: string) => runtime === 'claude-code' || runtime === 'codex'
type DialogProps = { config: ModelConfig; intent?: ModelSettingsIntent; connectionId?: string; zh: boolean; close: () => void; saved: SavedHandler }

// ModelSettingsDialog：Claude Code、Codex 新增或修改一条自定义连接（ConnectionDialog）；DeepSeek、Grok 设置 API key 和默认模型。
export function ModelSettingsDialog(props: DialogProps) {
  return multiConnection(props.config.runtime) ? <ConnectionDialog {...props} /> : <KeyOnlySettingsDialog {...props} />
}

function useModalDialog() {
  const dialog = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null
    const element = dialog.current!
    element.showModal()
    return () => { element.close(); if (previous?.isConnected) previous.focus() }
  }, [])
  return dialog
}

// ConnectionDialog 新增或按 id 修改一条连接，其他连接不受影响。修改时可以删除这条连接。
function ConnectionDialog({ config, intent = 'edit', connectionId, zh, close, saved }: DialogProps) {
  const id = useId(), dialog = useModalDialog()
  const current = intent === 'edit' ? config.connections?.find(item => item.id === connectionId) : undefined
  const adding = !current
  const [baseURL, setBaseURL] = useState(current?.base_url ?? ''), [model, setModel] = useState(current?.model ?? '')
  const [apiKey, setApiKey] = useState(''), [saving, setSaving] = useState(false), [error, setError] = useState(''), [confirmDelete, setConfirmDelete] = useState(false)
  const name = runtimeNames[config.runtime]
  async function submit(event: React.FormEvent) {
    event.preventDefault()
    if (saving) return
    setError('')
    try { const url = new URL(baseURL.trim()); if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) throw new Error() }
    catch { setError(zh ? '请填写有效的 HTTP(S) Base URL，不要在 URL 中包含凭据。' : 'Enter a valid HTTP(S) Base URL without embedded credentials.'); return }
    if (!apiKey.trim() && (adding || !current?.has_api_key)) { setError(zh ? '自定义连接需要 API key。' : 'A custom connection requires an API key.'); return }
    // 已保存的密钥不会发往新的连接地址，换主机时必须重新填写。
    if (!adding && !apiKey.trim() && urlOrigin(baseURL) !== urlOrigin(current!.base_url)) { setError(zh ? '连接地址已更改，请重新填写 API key。' : 'The base URL changed. Enter the API key again.'); return }
    setSaving(true)
    try {
      const body = JSON.stringify({ base_url: baseURL.trim(), model: model.trim(), ...(apiKey.trim() ? { api_key: apiKey.trim() } : {}) })
      const path = `/api/model-settings/${config.runtime}/connections${adding ? '' : `/${encodeURIComponent(current!.id)}`}`
      const value = await request<{ settings: ModelConfig; connection: ModelConnection }>(path, { method: adding ? 'POST' : 'PUT', body })
      setApiKey(''); saved(value.settings, connectionValue(value.settings, value.connection.id))
    } catch {
      // 不展示可能回显凭据的服务端原始错误。
      setError(zh ? '保存失败，请检查连接配置并重试。更改尚未保存。' : 'Could not save. Check the connection settings and retry. Changes have not been saved.')
    } finally { setSaving(false) }
  }
  async function remove() {
    if (!current || saving) return
    if (!confirmDelete) { setConfirmDelete(true); return }
    setSaving(true); setError('')
    try {
      const value = await request<{ settings: ModelConfig }>(`/api/model-settings/${config.runtime}/connections/${encodeURIComponent(current.id)}`, { method: 'DELETE' })
      saved(value.settings)
    } catch {
      setError(zh ? '删除失败，请重试。' : 'Could not delete. Try again.')
    } finally { setSaving(false) }
  }
  return createPortal(<dialog ref={dialog} className="model-settings-dialog" aria-labelledby={`${id}-title`} aria-describedby={`${id}-description`} onCancel={event => { event.preventDefault(); if (!saving) close() }} onKeyDown={event => event.stopPropagation()}>
    <form onSubmit={event => void submit(event)} noValidate>
      <header><h2 id={`${id}-title`}>{adding ? (zh ? '新增自定义模型' : 'Add custom model') : (zh ? '修改自定义模型' : 'Edit custom model')} · {name}</h2><button type="button" className="model-dialog-close" aria-label={zh ? '关闭模型设置' : 'Close model settings'} disabled={saving} onClick={close}><X size={20}/></button></header>
      <p id={`${id}-description`}>{zh ? `通过 ${customProviders[config.runtime][1]} 兼容的地址使用模型。提示词和执行数据将发送至这个地址，并由你直接承担模型费用。每条连接各自保存地址、模型和密钥，可以添加多条。` : `Use a model through a ${customProviders[config.runtime][1]}-compatible endpoint. Prompts and execution data are sent there and you pay the provider directly. Each connection keeps its own URL, model and key; you can add several.`}</p>
      <fieldset disabled={saving}>
        <label htmlFor={`${id}-url`}>Base URL</label><input id={`${id}-url`} type="url" value={baseURL} onChange={event => setBaseURL(event.target.value)} placeholder="https://api.example.com" autoComplete="off" spellCheck={false} />
        <label htmlFor={`${id}-key`}>API key</label><input id={`${id}-key`} type="password" value={apiKey} onChange={event => setApiKey(event.target.value)} placeholder={current?.has_api_key ? (zh ? '已保存；留空保留' : 'Saved; leave blank to keep') : (zh ? '输入 API key' : 'Enter API key')} autoComplete="new-password" spellCheck={false} aria-describedby={`${id}-key-help`} />
        <p id={`${id}-key-help`}>{zh ? '密钥仅写入服务端，不会回显或保存在浏览器中。' : 'Keys are write-only: never returned or saved in browser storage.'}</p>
        <label htmlFor={`${id}-model`}>{zh ? '模型' : 'Model'}{config.runtime === 'claude-code' ? (zh ? '（可选）' : ' (optional)') : ''}</label><input id={`${id}-model`} value={model} onChange={event => setModel(event.target.value)} autoComplete="off" spellCheck={false} aria-describedby={`${id}-model-help`} />
        <p id={`${id}-model-help`}>{zh ? `这条连接只用于这里填的模型${config.runtime === 'claude-code' ? '（留空时用于默认模型）' : ''}；模型菜单里的其他模型仍走各自的连接。` : `This connection is used only for this model${config.runtime === 'claude-code' ? ' (or the default model when blank)' : ''}; other models keep their own connections.`}</p>
      </fieldset>
      {error && <p role="alert" className="model-settings-error">{error}</p>}
      <footer>
        {!adding && <button type="button" className="model-delete" disabled={saving} onClick={() => void remove()}>{confirmDelete ? (zh ? '确认删除这条连接' : 'Confirm delete') : (zh ? '删除这条连接' : 'Delete connection')}</button>}
        <button type="button" disabled={saving} onClick={close}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className="model-save" disabled={saving}>{saving ? (zh ? '正在保存…' : 'Saving…') : (zh ? '保存' : 'Save')}</button>
      </footer>
    </form>
  </dialog>, document.body)
}
const runtimeNames: Record<Runtime, string> = { 'claude-code': 'Claude Code', codex: 'Codex', deepseek: 'DeepSeek', grok: 'Grok' }
// 每个运行时可选的自定义连接；DeepSeek 和 Grok 的地址由各自的 CLI 决定，只填 API key，默认模型从 CLI 提供的模型里选。
const customProviders: Record<Runtime, [Provider, string]> = { 'claude-code': ['anthropic', 'Anthropic'], codex: ['openai-responses', 'OpenAI Responses'], deepseek: ['deepseek-api-key', 'DeepSeek API key'], grok: ['xai-api-key', 'xAI API key'] }
// keyOnly：连接地址由 CLI 决定、Milo 只保存 API key 的运行时；cli 是界面上说的 CLI 名字。
const keyOnly: Partial<Record<Runtime, { cli: string }>> = { deepseek: { cli: 'dsh' }, grok: { cli: 'grok' } }
// KeyOnlySettingsDialog：DeepSeek、Grok 的连接地址由 CLI 决定，只有一个 API key 和默认模型。
function KeyOnlySettingsDialog({ config, intent = 'edit', zh, close, saved }: DialogProps) {
  const id = useId(), dialog = useRef<HTMLDialogElement>(null)
  const adding = intent === 'add'
  const [provider, setProvider] = useState<Provider>(adding ? customProviders[config.runtime][0] : config.provider), [baseURL, setBaseURL] = useState(config.base_url)
  const [model, setModel] = useState(config.model), [apiKey, setApiKey] = useState(''), [clearKey, setClearKey] = useState(false)
  const [saving, setSaving] = useState(false), [error, setError] = useState('')
  const native = provider === 'native', cli = keyOnly[config.runtime], keyOnlyRuntime = !!cli
  // DeepSeek、Grok 的默认模型只能是 CLI 实际提供的模型：按已保存的连接读一次目录（DeepSeek 的 API key 路由模型要先保存密钥才会出现）。
  const catalog = useDiscoveredModels(config.runtime, temporaryScope, modelConfigKey(config), keyOnlyRuntime)
  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null
    const element = dialog.current!
    element.showModal()
    return () => { element.close(); if (previous?.isConnected) previous.focus() }
  }, [])
  async function submit(event: React.FormEvent) {
    event.preventDefault()
    if (saving) return
    setError('')
    if (!native && !keyOnlyRuntime) {
      try { const url = new URL(baseURL.trim()); if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) throw new Error() }
      catch { setError(zh ? '请填写有效的 HTTP(S) Base URL，不要在 URL 中包含凭据。' : 'Enter a valid HTTP(S) Base URL without embedded credentials.'); return }
    }
    if (!native) {
      if (!apiKey.trim() && (!config.has_api_key || clearKey)) { setError(zh ? '自定义提供商需要 API key。要删除密钥且不替换，请切换为原生配置。' : 'A custom provider requires an API key. To remove the key without replacing it, switch to Native.'); return }
      // 已保存的密钥不会发往新的连接地址，换主机时必须重新填写。
      if (!keyOnlyRuntime && !apiKey.trim() && urlOrigin(baseURL) !== urlOrigin(config.base_url)) { setError(zh ? '连接地址已更改，请重新填写 API key。' : 'The base URL changed. Enter the API key again.'); return }
    }
    setSaving(true)
    try {
      const value = await request<ModelConfig>(`/api/model-settings/${config.runtime}`, {
        method: 'PUT', body: JSON.stringify({ provider, base_url: native || keyOnlyRuntime ? '' : baseURL.trim(), model: model.trim(),
          ...(!native && apiKey.trim() ? { api_key: apiKey.trim() } : {}),
          ...(native || clearKey ? { clear_api_key: true } : {}),
        }),
      })
      setApiKey(''); saved(value, value.model || undefined)
    } catch {
      // 不展示可能回显凭据的服务端原始错误。
      setError(zh ? '保存失败，请检查连接配置并重试。更改尚未保存。' : 'Could not save. Check the connection settings and retry. Changes have not been saved.')
    } finally { setSaving(false) }
  }
  return createPortal(<dialog ref={dialog} className="model-settings-dialog" aria-labelledby={`${id}-title`} aria-describedby={`${id}-description`} onCancel={event => { event.preventDefault(); if (!saving) close() }} onKeyDown={event => event.stopPropagation()}>
    <form onSubmit={event => void submit(event)} noValidate>
      <header><h2 id={`${id}-title`}>{adding ? (zh ? '新增自定义模型' : 'Add custom model') : (zh ? '修改自定义模型' : 'Edit custom model')} · {runtimeNames[config.runtime]}</h2><button type="button" className="model-dialog-close" aria-label={zh ? '关闭模型设置' : 'Close model settings'} disabled={saving} onClick={close}><X size={20}/></button></header>
      <p id={`${id}-description`}>{zh ? '提示词和执行数据将发送至所选提供商，并由你直接承担模型费用。' : 'Prompts and execution data are sent to this provider. You pay the provider directly for model usage.'}</p>
      <fieldset disabled={saving}>
        <label htmlFor={`${id}-provider`}>{zh ? '提供商' : 'Provider'}</label>
        <select id={`${id}-provider`} value={provider} onChange={event => { setProvider(event.target.value as Provider); setApiKey(''); setError('') }}>
          <option value="native">{zh ? '原生（默认）' : 'Native (default)'}</option>
          <option value={customProviders[config.runtime][0]}>{customProviders[config.runtime][1]}</option>
        </select>
        {native ? <p>{config.runtime === 'grok' ? (zh ? '使用 grok 自己的登录（在终端运行 `grok login`）。保存后将清除 Milo 里保存的 API key。' : "Use grok's own sign-in (run `grok login` in a terminal). Saving clears the API key stored in Milo.") : keyOnlyRuntime ? (zh ? '使用 dsh 自己的 DeepSeek 账号登录和已保存的凭据。保存后将清除 Milo 里保存的 API key。' : "Use dsh's own DeepSeek account sign-in and saved credentials. Saving clears the API key stored in Milo.") : (zh ? '使用 CLI 原生连接及登录状态。保存后将清除自定义连接和已保存的密钥；模型留空时使用 CLI 默认模型。' : 'Use the native CLI connection and sign-in. Saving clears the custom connection and stored API key; leave Model blank to use the CLI default.')}</p> : <>
          {config.runtime === 'grok' ? <p>{zh ? '密钥只交给这次运行的 grok 进程（XAI_API_KEY），用它代替 grok 自己的登录。' : "The key is passed only to the grok process for each run (XAI_API_KEY), instead of grok's own sign-in."}</p> : keyOnlyRuntime ? <p>{zh ? '密钥用于模型菜单里「DeepSeek」（API key）下的模型；dsh 自己保存过 API key 时以 dsh 的为准。' : 'The key is used by the models under “DeepSeek” (API key) in the model menu. A key already saved in dsh takes precedence.'}</p> : <><label htmlFor={`${id}-url`}>Base URL</label><input id={`${id}-url`} type="url" value={baseURL} onChange={event => setBaseURL(event.target.value)} placeholder="https://api.example.com" autoComplete="off" spellCheck={false} /></>}
          <label htmlFor={`${id}-key`}>API key</label><input id={`${id}-key`} type="password" value={apiKey} onChange={event => { setApiKey(event.target.value); setClearKey(false) }} placeholder={config.has_api_key ? (zh ? '已保存；留空保留' : 'Saved; leave blank to keep') : (zh ? '输入 API key' : 'Enter API key')} autoComplete="new-password" spellCheck={false} aria-describedby={`${id}-key-help`} />
          <p id={`${id}-key-help`}>{zh ? '密钥仅写入服务端，不会回显或保存在浏览器中。' : 'Keys are write-only: never returned or saved in browser storage.'}</p>
        </>}
        {keyOnlyRuntime && <><label htmlFor={`${id}-model`}>{zh ? '默认模型' : 'Default model'}</label>
          <select id={`${id}-model`} value={model} onChange={event => setModel(event.target.value)} aria-describedby={`${id}-model-help`} disabled={catalog.loading}>
            <option value="">{zh ? `跟随 ${cli?.cli} 默认` : `Follow ${cli?.cli} default`}</option>
            {model && !catalog.loading && !catalog.models.some(item => item.value === model) && <option value={model}>{zh ? `${model}（当前不可用）` : `${model} (currently unavailable)`}</option>}
            {catalog.models.map(item => <option key={item.value} value={item.value}>{item.display_name}</option>)}
          </select>
          <p id={`${id}-model-help`}>{catalog.loading ? (zh ? `正在读取 ${cli?.cli} 提供的模型…` : `Reading the models ${cli?.cli} offers…`) : catalog.failed ? (zh ? `无法读取 ${cli?.cli} 的模型列表；可以先保存连接，再回来选默认模型。` : `Could not read ${cli?.cli}'s model list; save the connection first, then come back to pick a default.`) : (zh ? `新任务没选模型时用这个模型；任务里仍可在模型菜单中切换。${config.runtime === 'deepseek' ? 'API key 路由的模型在保存密钥后出现。' : ''}` : `Used when a new task does not pick a model; you can still switch in the model menu.${config.runtime === 'deepseek' ? ' API key models appear after the key is saved.' : ''}`)}</p>
        </>}
        {!keyOnlyRuntime && <><label htmlFor={`${id}-model`}>{zh ? '模型（可选）' : 'Model (optional)'}</label><input id={`${id}-model`} value={model} onChange={event => setModel(event.target.value)} autoComplete="off" spellCheck={false} aria-describedby={native ? undefined : `${id}-model-help`} /></>}
        {!native && !keyOnlyRuntime && <p id={`${id}-model-help`}>{zh ? `自定义连接只用于这里填的模型${config.runtime === 'claude-code' ? '（留空时用于默认模型）' : ''}；模型菜单里的其他模型仍走本机 ${runtimeNames[config.runtime]} 配置。` : `The custom connection is used only for this model${config.runtime === 'claude-code' ? ' (or the default model when blank)' : ''}; other models in the menu keep using ${runtimeNames[config.runtime]}'s own config.`}</p>}
        {config.has_api_key && <label className="model-clear-key"><input type="checkbox" checked={native || clearKey} disabled={native} onChange={event => { setClearKey(event.target.checked); if (event.target.checked) setApiKey('') }} />{zh ? '清除已保存的 API key' : 'Clear stored API key'}</label>}
      </fieldset>
      {error && <p role="alert" className="model-settings-error">{error}</p>}
      <footer><button type="button" disabled={saving} onClick={close}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className="model-save" disabled={saving}>{saving ? (zh ? '正在保存…' : 'Saving…') : (zh ? '保存' : 'Save')}</button></footer>
    </form>
  </dialog>, document.body)
}

function urlOrigin(value: string) { try { return new URL(value.trim()).origin.toLowerCase() } catch { return value.trim() } }
