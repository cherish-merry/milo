import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Download, ExternalLink, Lightbulb, Link2, MessageSquareText, Plus, Search, Unlink, X } from 'lucide-react'
import { useConfirmation } from '../Confirmation'
import { missingRoute } from './flowhubErrors'
import { connectConnector, connectorCatalog, disconnectConnector, installConnector, refreshConnectors, storeConnector, useConnectors, type ConnectorDefinition, type ConnectorState } from './connectors'
import './connectors.css'

export function FeishuLogo({ size = 24 }: { size?: number }) {
  return <svg className="connector-logo" width={size} height={size} viewBox="0 0 48 48" aria-hidden="true">
    <path fill="#00D6B9" d="M15.2 9.5h15.4c1.4 0 2.7.8 3.3 2.1l3.3 6.9c-4.9 1-9.4 3.6-12.8 7.3L14.3 11.1c-.5-.7 0-1.6.9-1.6z"/>
    <path fill="#3370FF" d="M6.5 19.7c0-.8.9-1.3 1.6-.8 7.7 5.6 16.5 8.5 25.4 7.7-3.2 6.1-9.6 10-16.7 10-3.6 0-7.1-1-10-2.9-.2-.2-.3-.4-.3-.7V19.7z"/>
    <path fill="#133C9A" d="M24.4 29.2c3.4-6.3 9.5-11 16.6-12.4 1.1-.2 2.2-.2 3.3 0-2.7 1.6-4.6 4-5.9 6.8-2.5 5.4-7 7.6-14 5.6z"/>
  </svg>
}


function MiloLogo({ size = 24 }: { size?: number }) {
  return <svg className="connector-logo" width={size} height={size} viewBox="0 0 48 48" aria-hidden="true">
    <rect width="48" height="48" rx="11" fill="#1f1e1b"/>
    <path d="M12 33L18.5 16L24 29L29.5 16L36 33" fill="none" stroke="#f7f7f5" strokeWidth="4" strokeLinecap="round" strokeLinejoin="round"/>
  </svg>
}

export function ConnectorLogo({ id, size }: { id: string; size?: number }) {
  return id === 'feishu' ? <FeishuLogo size={size}/> : null
}

const pick = (text: { zh: string; en: string }, zh: boolean) => zh ? text.zh : text.en

function connectorError(error: unknown, zh: boolean) {
  if (missingRoute(error)) return zh ? '本地服务没有连接器接口，请重新构建并重启后端后重试。' : 'The local service has no connector endpoint. Rebuild and restart the backend, then retry.'
  return error instanceof Error && error.message ? error.message : (zh ? '操作失败，请重试。' : 'Something went wrong. Try again.')
}

// 连接器是插件页的一个分区：卡片展示可连接的平台，点开后完成认证。
export function ConnectorLibrary({ zh, tryPrompt }: { zh: boolean; tryPrompt: (text: string) => void }) {
  const states = useConnectors()
  const [query, setQuery] = useState(''), [open, setOpen] = useState(''), [error, setError] = useState('')
  useEffect(() => {
    const abort = new AbortController()
    refreshConnectors(abort.signal).then(() => setError('')).catch(e => { if (!abort.signal.aborted) setError(connectorError(e, zh)) })
    return () => abort.abort()
  }, [zh])
  const term = query.trim().toLowerCase()
  const visible = connectorCatalog.filter(item => !term || [item.name.zh, item.name.en, item.summary.zh, item.summary.en].some(text => text.toLowerCase().includes(term)))
  const definition = connectorCatalog.find(item => item.id === open)
  return <section className="connector-library" aria-label={zh ? '连接器' : 'Connectors'}>
    <div className="task-skill-search"><Search size={16} aria-hidden="true"/><input aria-label={zh ? '搜索连接器' : 'Search connectors'} value={query} onChange={event => setQuery(event.target.value)} placeholder={zh ? '搜索连接器' : 'Search connectors'}/>{!!query && <button type="button" className="task-skill-clear" aria-label={zh ? '清除搜索' : 'Clear search'} onClick={() => setQuery('')}><X size={14}/></button>}</div>
    {error && <p className="connector-error" role="alert">{error}</p>}
    {visible.length ? <div className="connector-grid">{visible.map(item => {
      const name = pick(item.name, zh), connected = states.find(state => state.id === item.id)?.status === 'connected'
      return <article className="connector-card" key={item.id}>
        <button type="button" className="connector-card-main" aria-label={`${zh ? '查看连接器' : 'View connector'} · ${name}`} onClick={() => setOpen(item.id)}>
          <span className="connector-card-icon"><ConnectorLogo id={item.id} size={40}/></span>
          <span className="connector-card-text"><strong>{name}</strong><small>{pick(item.summary, zh)}</small></span>
        </button>
        <div className="connector-card-actions">{connected
          ? <><span className="connector-dot" role="img" aria-label={zh ? '已连接' : 'Connected'} title={zh ? '已连接' : 'Connected'}/><button type="button" aria-label={`${zh ? '去试试' : 'Try it'} · ${name}`} title={zh ? '去试试' : 'Try it'} onClick={() => tryPrompt(pick(item.examples[0], zh))}><MessageSquareText size={17}/></button></>
          : <button type="button" aria-label={`${zh ? '连接' : 'Connect'} ${name}`} title={zh ? '连接' : 'Connect'} onClick={() => setOpen(item.id)}><Plus size={17}/></button>}</div>
      </article>
    })}</div> : <p className="connector-empty">{zh ? '没有匹配的连接器。' : 'No matching connectors.'}</p>}
    {definition && <ConnectorDialog definition={definition} state={states.find(state => state.id === definition.id)} zh={zh} close={() => setOpen('')} tryPrompt={text => { setOpen(''); tryPrompt(text) }}/>}
  </section>
}

function ConnectorDialog({ definition, state, zh, close, tryPrompt }: { definition: ConnectorDefinition; state?: ConnectorState; zh: boolean; close: () => void; tryPrompt: (text: string) => void }) {
  const dialog = useRef<HTMLDialogElement>(null), id = useId()
  const { confirm, confirmation } = useConfirmation()
  const [busy, setBusy] = useState(false), [installing, setInstalling] = useState(false), [error, setError] = useState('')
  const name = pick(definition.name, zh), status = state?.status
  const pending = status === 'authorizing' || status === 'registering', registering = status === 'registering', notInstalled = status === 'not_installed'
  useEffect(() => { const node = dialog.current; if (node && !node.open) node.showModal?.() }, [])
  // 等待注册和扫码期间轮询状态：注册完成后自动进入授权，授权完成后自动显示已连接。
  useEffect(() => {
    if (!pending) return
    const timer = window.setInterval(() => void refreshConnectors().catch(() => {}), 2500)
    return () => window.clearInterval(timer)
  }, [pending])
  async function connect() {
    setBusy(true); setError('')
    try { storeConnector(await connectConnector(definition.id)) }
    catch (e) { setError(connectorError(e, zh)) } finally { setBusy(false) }
  }
  // 命令行工具不随 Milo 打包：先从官方发布页安装，装好后接着连接。
  async function install() {
    setBusy(true); setInstalling(true); setError('')
    try {
      const installed = await installConnector(definition.id)
      storeConnector(installed)
      setInstalling(false)
      if (installed.status === 'login_required') storeConnector(await connectConnector(definition.id))
    } catch (e) { setError(connectorError(e, zh)) } finally { setBusy(false); setInstalling(false) }
  }
  async function disconnect(ask: boolean) {
    if (ask && !await confirm(zh ? `解绑后，任务将不能再以你的身份操作${name}。确定解绑？` : `After disconnecting, tasks can no longer act in ${name} on your behalf. Disconnect?`)) return
    setBusy(true); setError('')
    try { storeConnector(await disconnectConnector(definition.id)) }
    catch (e) { setError(connectorError(e, zh)) } finally { setBusy(false) }
  }
  const connected = status === 'connected'
  return createPortal(<dialog ref={dialog} className="connector-dialog" aria-labelledby={`${id}-title`} onCancel={event => { event.preventDefault(); close() }} onKeyDown={event => event.stopPropagation()}>
    <button type="button" className="connector-dialog-close" aria-label={zh ? '关闭' : 'Close'} onClick={close}><X size={20}/></button>
    <div className="connector-dialog-logos" aria-hidden="true"><span><MiloLogo size={64}/></span><i/><i/><i/><span><ConnectorLogo id={definition.id} size={64}/></span></div>
    <h2 id={`${id}-title`}>{zh ? `连接 ${name}` : `Connect ${name}`}</h2>
    <p className="connector-dialog-description">{pick(definition.description, zh)}</p>
    {connected && <p className="connector-account"><span className="connector-dot" aria-hidden="true"/>{zh ? `已连接${state?.account ? `：${state.account}` : ''}` : `Connected${state?.account ? ` as ${state.account}` : ''}`}</p>}
    <div className="connector-dialog-actions">{connected
      ? <><button type="button" className="connector-primary" onClick={() => tryPrompt(pick(definition.examples[0], zh))}><MessageSquareText size={17}/>{zh ? '去试试' : 'Try it'}</button><button type="button" className="connector-secondary" disabled={busy} onClick={() => void disconnect(true)}><Unlink size={17}/>{zh ? '解绑' : 'Disconnect'}</button></>
      : pending ? <button type="button" className="connector-secondary" disabled={busy} onClick={() => void disconnect(false)}>{zh ? '取消连接' : 'Cancel'}</button>
      : notInstalled ? <button type="button" className="connector-primary" disabled={busy} onClick={() => void install()}><Download size={17}/>{installing ? (zh ? '正在安装…' : 'Installing…') : busy ? (zh ? '正在连接…' : 'Connecting…') : (zh ? '安装并连接' : 'Install and connect')}</button>
      : <button type="button" className="connector-primary" disabled={busy || !state} onClick={() => void connect()}><Link2 size={17}/>{busy ? (zh ? '正在连接…' : 'Connecting…') : (zh ? '连接' : 'Connect')}</button>}
    </div>
    {notInstalled && <p className="connector-hint">{zh ? `${name}连接器需要飞书官方命令行工具 lark-cli，它不随 Milo 打包。点「安装并连接」会从飞书官方发布页下载适合本机的版本并校验，只需一次。` : `This connector needs lark-cli, the official Feishu command-line tool, which is not bundled with Milo. Install and connect downloads and verifies the official build for this computer once.`}</p>}
    {state?.version && <p className="connector-hint">{zh ? `已安装 lark-cli ${state.version}` : `lark-cli ${state.version} installed`}</p>}
    {pending && state?.action_url && <div className="connector-qrcode">
      <img src={`${state.qrcode_url}?for=${encodeURIComponent(state.action_url)}`} alt={zh ? `${name}扫码二维码` : `${name} QR code`} width={152} height={152}/>
      <div>
        <strong>{registering ? (zh ? '第 1 步：创建飞书应用' : 'Step 1: Create a Feishu app') : (zh ? '用飞书扫码授权' : 'Scan with Feishu to authorize')}</strong>
        <p>{registering
          ? (zh ? '本机还没有注册过飞书应用。用飞书扫码或在浏览器打开链接，按提示创建 Milo 使用的应用，只需一次；完成后会自动进入授权。' : 'No Feishu app is registered on this machine yet. Scan with Feishu or open the link to create the app Milo will use. This is a one-time step; authorization starts automatically afterwards.')
          : (zh ? '扫码后确认授权你的飞书账号，之后任务可以以你的身份操作飞书。' : 'Scan and approve access to your Feishu account so tasks can act in Feishu on your behalf.')}</p>
        {state.user_code && <p>{zh ? '验证码' : 'Code'} <code>{state.user_code}</code></p>}
        <a href={state.action_url} target="_blank" rel="noreferrer"><ExternalLink size={14}/>{zh ? '在浏览器中打开' : 'Open in browser'}</a>
        <small role="status">{zh ? '正在等待完成…' : 'Waiting for completion…'}</small>
      </div>
    </div>}
    {status === 'error' && <p className="connector-error" role="alert">{state?.message || (zh ? `无法读取${name}连接状态。` : `Could not read the ${name} connection status.`)}</p>}
    {error && <p className="connector-error" role="alert">{error}</p>}
    <section className="connector-examples" aria-labelledby={`${id}-examples`}>
      <h3 id={`${id}-examples`}><Lightbulb size={18}/>{zh ? '试试这样用' : 'Try asking'}</h3>
      {definition.examples.map(example => { const text = pick(example, zh); return <button type="button" key={text} className="connector-example" onClick={() => tryPrompt(text)}><span>“{text}”</span><MessageSquareText size={18} aria-hidden="true"/></button> })}
    </section>
    {confirmation}
  </dialog>, document.body)
}

// 输入框里展示已连接的平台：所有任务都会自动获得这些连接。
export function ConnectedConnectors({ zh }: { zh: boolean }) {
  const states = useConnectors()
  const connected = connectorCatalog.filter(item => states.some(state => state.id === item.id && state.status === 'connected'))
  if (!connected.length) return null
  const label = (zh ? '已连接：' : 'Connected: ') + connected.map(item => pick(item.name, zh)).join(zh ? '、' : ', ') + (zh ? '。任务可以直接使用。' : '. Tasks can use them directly.')
  return <span className="composer-connectors" role="img" aria-label={label} title={label}>{connected.map(item => <ConnectorLogo key={item.id} id={item.id} size={18}/>)}</span>
}
