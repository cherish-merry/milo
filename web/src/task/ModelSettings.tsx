import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { X } from 'lucide-react'
import { request } from '../api'
import './model-settings.css'

export type Runtime = 'claude-code' | 'codex'
export type Provider = 'native' | 'anthropic' | 'openai-responses'
export type ModelConfig = { runtime: Runtime; provider: Provider; base_url: string; model: string; has_api_key: boolean }
const runtimeNames: Record<Runtime, string> = { 'claude-code': 'Claude Code', codex: 'Codex' }
export function ModelSettingsDialog({ config, zh, close, saved }: { config: ModelConfig; zh: boolean; close: () => void; saved: (config: ModelConfig) => void }) {
  const id = useId(), dialog = useRef<HTMLDialogElement>(null)
  const [provider, setProvider] = useState(config.provider), [baseURL, setBaseURL] = useState(config.base_url)
  const [model, setModel] = useState(config.model), [apiKey, setApiKey] = useState(''), [clearKey, setClearKey] = useState(false)
  const [saving, setSaving] = useState(false), [error, setError] = useState('')
  const native = provider === 'native'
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
    if (!native) {
      try { const url = new URL(baseURL.trim()); if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password) throw new Error() }
      catch { setError(zh ? '请填写有效的 HTTP(S) Base URL，不要在 URL 中包含凭据。' : 'Enter a valid HTTP(S) Base URL without embedded credentials.'); return }
      if (!apiKey.trim() && (!config.has_api_key || clearKey)) { setError(zh ? '自定义提供商需要 API key。要删除密钥且不替换，请切换为原生配置。' : 'A custom provider requires an API key. To remove the key without replacing it, switch to Native.'); return }
      // 已保存的密钥不会发往新的连接地址，换主机时必须重新填写。
      if (!apiKey.trim() && urlOrigin(baseURL) !== urlOrigin(config.base_url)) { setError(zh ? '连接地址已更改，请重新填写 API key。' : 'The base URL changed. Enter the API key again.'); return }
    }
    setSaving(true)
    try {
      const value = await request<ModelConfig>(`/api/model-settings/${config.runtime}`, {
        method: 'PUT', body: JSON.stringify({ provider, base_url: native ? '' : baseURL.trim(), model: model.trim(),
          ...(!native && apiKey.trim() ? { api_key: apiKey.trim() } : {}),
          ...(native || clearKey ? { clear_api_key: true } : {}),
        }),
      })
      setApiKey(''); saved(value)
    } catch {
      // 不展示可能回显凭据的服务端原始错误。
      setError(zh ? '保存失败，请检查连接配置并重试。更改尚未保存。' : 'Could not save. Check the connection settings and retry. Changes have not been saved.')
    } finally { setSaving(false) }
  }
  return createPortal(<dialog ref={dialog} className="model-settings-dialog" aria-labelledby={`${id}-title`} aria-describedby={`${id}-description`} onCancel={event => { event.preventDefault(); if (!saving) close() }} onKeyDown={event => event.stopPropagation()}>
    <form onSubmit={event => void submit(event)} noValidate>
      <header><h2 id={`${id}-title`}>{zh ? '连接模型' : 'Connect a model'} · {runtimeNames[config.runtime]}</h2><button type="button" className="model-dialog-close" aria-label={zh ? '关闭模型设置' : 'Close model settings'} disabled={saving} onClick={close}><X size={20}/></button></header>
      <p id={`${id}-description`}>{zh ? '提示词和执行数据将发送至所选提供商，并由你直接承担模型费用。' : 'Prompts and execution data are sent to this provider. You pay the provider directly for model usage.'}</p>
      <fieldset disabled={saving}>
        <label htmlFor={`${id}-provider`}>{zh ? '提供商' : 'Provider'}</label>
        <select id={`${id}-provider`} value={provider} onChange={event => { setProvider(event.target.value as Provider); setApiKey(''); setError('') }}>
          <option value="native">{zh ? '原生（默认）' : 'Native (default)'}</option>
          <option value={config.runtime === 'claude-code' ? 'anthropic' : 'openai-responses'}>{config.runtime === 'claude-code' ? 'Anthropic' : 'OpenAI Responses'}</option>
        </select>
        {native ? <p>{zh ? '使用 CLI 原生连接及登录状态。保存后将清除自定义连接和已保存的密钥；模型留空时使用 CLI 默认模型。' : 'Use the native CLI connection and sign-in. Saving clears the custom connection and stored API key; leave Model blank to use the CLI default.'}</p> : <>
          <label htmlFor={`${id}-url`}>Base URL</label><input id={`${id}-url`} type="url" value={baseURL} onChange={event => setBaseURL(event.target.value)} placeholder="https://api.example.com" autoComplete="off" spellCheck={false} />
          <label htmlFor={`${id}-key`}>API key</label><input id={`${id}-key`} type="password" value={apiKey} onChange={event => { setApiKey(event.target.value); setClearKey(false) }} placeholder={config.has_api_key ? (zh ? '已保存；留空保留' : 'Saved; leave blank to keep') : (zh ? '输入 API key' : 'Enter API key')} autoComplete="new-password" spellCheck={false} aria-describedby={`${id}-key-help`} />
          <p id={`${id}-key-help`}>{zh ? '密钥仅写入服务端，不会回显或保存在浏览器中。' : 'Keys are write-only: never returned or saved in browser storage.'}</p>
        </>}
        <label htmlFor={`${id}-model`}>{zh ? '模型（可选）' : 'Model (optional)'}</label><input id={`${id}-model`} value={model} onChange={event => setModel(event.target.value)} autoComplete="off" spellCheck={false} aria-describedby={native ? undefined : `${id}-model-help`} />
        {!native && <p id={`${id}-model-help`}>{zh ? `自定义连接只用于这里填的模型${config.runtime === 'claude-code' ? '（留空时用于默认模型）' : ''}；模型菜单里的其他模型仍走本机 ${runtimeNames[config.runtime]} 配置。` : `The custom connection is used only for this model${config.runtime === 'claude-code' ? ' (or the default model when blank)' : ''}; other models in the menu keep using ${runtimeNames[config.runtime]}'s own config.`}</p>}
        {config.has_api_key && <label className="model-clear-key"><input type="checkbox" checked={native || clearKey} disabled={native} onChange={event => { setClearKey(event.target.checked); if (event.target.checked) setApiKey('') }} />{zh ? '清除已保存的 API key' : 'Clear stored API key'}</label>}
      </fieldset>
      {error && <p role="alert" className="model-settings-error">{error}</p>}
      <footer><button type="button" disabled={saving} onClick={close}>{zh ? '取消' : 'Cancel'}</button><button type="submit" className="model-save" disabled={saving}>{saving ? (zh ? '正在保存…' : 'Saving…') : (zh ? '保存' : 'Save')}</button></footer>
    </form>
  </dialog>, document.body)
}

function urlOrigin(value: string) { try { return new URL(value.trim()).origin.toLowerCase() } catch { return value.trim() } }
