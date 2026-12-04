import { useCallback, useEffect, useRef, useState } from 'react'
import { ArrowLeft, ChevronRight, LoaderCircle, Monitor, QrCode, RotateCw, Trash2, WifiOff } from 'lucide-react'
import { configureApi } from '../api'
import { useI18n } from '../i18n'
import { HostLink, LinkError, parseOffer, type SavedHost } from './link/link'
import { HostScreen, Shell } from './MobileApp'

// 手机 App 的界面：扫电脑上的二维码配对，之后同一局域网里直连电脑，不在同一网络时经 Milo Cloud 中转，
// 两条路都是端到端加密（见 link/link.ts）。App 不登录 Milo Cloud；配对过的电脑和设备凭据只存在这台手机上。
//
// 原生外壳（mobile/）在页面里注入 window.MILO_APP，并负责扫码：页面发 {type:'scan'}，外壳扫到后触发
// milo-pair 事件把二维码内容交回来。浏览器里加 ?app=1 可以不带外壳调试，用粘贴配对码代替扫码。

type Native = { device?: string; platform?: string }
declare global { interface Window { MILO_APP?: Native; ReactNativeWebView?: { postMessage: (message: string) => void } } }

export function inApp() { return typeof window !== 'undefined' && ('MILO_APP' in window || new URLSearchParams(location.search).has('app')) }

const HOSTS_KEY = 'milo.app.hosts', DEVICE_KEY = 'milo.app.device'
function loadHosts(): SavedHost[] { try { const value = JSON.parse(localStorage.getItem(HOSTS_KEY) || '[]'); return Array.isArray(value) ? value : [] } catch { return [] } }
function saveHosts(hosts: SavedHost[]) { try { localStorage.setItem(HOSTS_KEY, JSON.stringify(hosts)) } catch { /* 存不了时这次还能用，下次要重新配对。 */ } }
function deviceId() {
  try {
    let id = localStorage.getItem(DEVICE_KEY)
    if (!id) { id = Array.from(crypto.getRandomValues(new Uint8Array(16)), b => b.toString(16).padStart(2, '0')).join(''); localStorage.setItem(DEVICE_KEY, id) }
    return id
  } catch { return 'device-' + Date.now().toString(36) }
}

function reason(error: unknown, zh: boolean) {
  const code = error instanceof LinkError ? error.code : 'failed'
  if (code === 'unauthorized') return zh ? '这台电脑不再认这部手机（可能已在电脑上移除），请重新扫码配对。' : 'This computer no longer accepts this phone. Scan the pairing code again.'
  if (code === 'offline') return zh ? '电脑不在线。请确认电脑上的 Milo 开着。' : 'The computer is offline. Make sure Milo is running on it.'
  if (code === 'subscription') return zh ? '不在同一网络时要经 Milo Cloud 中转，这需要电脑上的 Milo Cloud 订阅有效。回到同一个 Wi-Fi 可以直接连接。' : 'Away from the same network the connection goes through Milo Cloud, which needs an active subscription on the computer. On the same Wi-Fi you can connect directly.'
  return zh ? '连不上电脑。请确认手机和电脑在同一个网络，或电脑已开启经 Milo Cloud 中转。' : 'Cannot reach the computer. Put the phone on the same network, or turn on the Milo Cloud relay on the computer.'
}

export function PairedApp() {
  const { locale } = useI18n(), zh = locale === 'zh-CN'
  const [hosts, setHosts] = useState(loadHosts)
  const [current, setCurrent] = useState<string>(() => (loadHosts().length === 1 ? loadHosts()[0].key : ''))
  const [state, setState] = useState<{ phase: 'idle' | 'connecting' | 'online' | 'retrying'; via?: 'direct' | 'relay'; message?: string }>({ phase: 'idle' })
  const [pairing, setPairing] = useState(false), [pairError, setPairError] = useState(''), [code, setCode] = useState('')
  // link 是当前这条连接；界面发的请求都交给它，重连后换成新的，界面不用重建。
  const link = useRef<HostLink | undefined>(undefined)
  // 连接还没建好（刚打开、正在重连）时发出的请求先等着，连上后再发；等太久才算失败。
  const waiters = useRef<((value: HostLink | undefined) => void)[]>([])
  const ready = useCallback(() => {
    if (link.current) return Promise.resolve(link.current)
    return new Promise<HostLink>((resolve, reject) => {
      const done = (value: HostLink | undefined) => { clearTimeout(timer); if (value) resolve(value); else reject(new Error(zh ? '连不上电脑，请稍后重试。' : 'Cannot reach the computer. Try again shortly.')) }
      const timer = setTimeout(() => { waiters.current = waiters.current.filter(item => item !== done); done(undefined) }, 15000)
      waiters.current.push(done)
    })
  }, [zh])
  const host = hosts.find(item => item.key === current)
  // 这次打开后连上过没有：没连上过就显示连接页（不先摆出一个空的工作台，看着像白屏）；连上过再断开，留着已经看到的内容，顶上提示在重连。
  const [everOnline, setEverOnline] = useState(false), [attempt, setAttempt] = useState(0)

  const update = useCallback((next: SavedHost[]) => { setHosts(next); saveHosts(next) }, [])

  // 选中一台电脑后保持连接：断了就重连（直连和中转每次都重新选），凭据失效则停下等用户重新配对。
  useEffect(() => {
    // 回到电脑列表时留着刚才的原因（比如「这台电脑不再认这部手机」）。
    setEverOnline(false)
    if (!host) { setState(old => ({ phase: 'idle', message: old.message })); return }
    let alive = true, timer: ReturnType<typeof setTimeout> | undefined
    async function connect(first: boolean) {
      if (!alive || !host) return
      if (link.current) return
      setState(old => ({ phase: first ? 'connecting' : 'retrying', message: old.message }))
      try {
        const opened = await HostLink.open(host, { type: 'auth', token: host.token })
        if (!alive) { opened.close(); return }
        link.current = opened
        for (const done of waiters.current.splice(0)) done(opened)
        opened.onclose = error => {
          link.current = undefined
          if (!alive) return
          if (error.code === 'unauthorized') { setState({ phase: 'idle', message: reason(error, zh) }); setCurrent(''); return }
          setState({ phase: 'retrying' }); timer = setTimeout(() => void connect(false), 1000)
        }
        setState({ phase: 'online', via: opened.via }); setEverOnline(true)
      } catch (error) {
        if (!alive) return
        if (error instanceof LinkError && error.code === 'unauthorized') { setState({ phase: 'idle', message: reason(error, zh) }); setCurrent(''); return }
        setState({ phase: 'retrying', message: reason(error, zh) }); timer = setTimeout(() => void connect(false), 3000)
      }
    }
    void connect(true)
    const wake = () => { if (document.visibilityState === 'visible' && !link.current) { clearTimeout(timer); void connect(false) } }
    document.addEventListener('visibilitychange', wake)
    return () => { alive = false; clearTimeout(timer); document.removeEventListener('visibilitychange', wake); link.current?.close(); link.current = undefined }
  }, [host?.key, host?.token, zh, attempt])

  const pair = useCallback(async (text: string) => {
    const offer = parseOffer(text)
    if (!offer) { setPairError(zh ? '这不是有效的 Milo 配对码，或者已经过期。请在电脑上重新生成。' : 'Not a valid Milo pairing code, or it has expired. Generate a new one on the computer.'); return }
    setPairing(true); setPairError('')
    try {
      const id = deviceId()
      const opened = await HostLink.open(offer, { type: 'pair', code: offer.code, device: { id, name: window.MILO_APP?.device || (zh ? '手机' : 'Phone'), platform: window.MILO_APP?.platform || 'web' } })
      const token = opened.reply.token || ''
      opened.close()
      if (!token) throw new LinkError('', 'failed')
      const saved: SavedHost = { key: offer.key, name: opened.reply.host?.name || offer.name || (zh ? '我的电脑' : 'My computer'), endpoints: offer.endpoints, relay: offer.relay, token, deviceId: id }
      update([saved, ...loadHosts().filter(item => item.key !== saved.key)])
      setCode(''); setCurrent(saved.key)
    } catch (error) {
      setPairError(error instanceof LinkError && error.code === 'unauthorized' ? (zh ? '配对码已用过或已过期，请在电脑上重新生成。' : 'The pairing code was already used or has expired. Generate a new one on the computer.') : reason(error, zh))
    } finally { setPairing(false) }
  }, [update, zh])

  // 系统通知：原生外壳拿到这部手机的通知地址后交过来（milo-push）；连上电脑后经加密通道登记到这台电脑名下，
  // 之后任务做完、出错或在等回复时电脑会请 Milo Cloud 给这个地址发通知。
  const [push, setPush] = useState<{ token: string; platform: string }>()
  useEffect(() => {
    const onPush = (event: Event) => { const detail = (event as CustomEvent<{ token?: string; platform?: string }>).detail; if (detail?.token) setPush({ token: detail.token, platform: detail.platform || '' }) }
    window.addEventListener('milo-push', onPush)
    return () => window.removeEventListener('milo-push', onPush)
  }, [])
  useEffect(() => {
    if (!push || state.phase !== 'online' || !link.current) return
    void link.current.fetch('/api/mobile/push', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(push) }).then(response => response.body?.cancel(), () => undefined)
  }, [push, state.phase, host?.key])

  // 原生外壳扫到二维码、或系统用 milo://pair 链接打开 App 时，把内容交到这里。
  useEffect(() => {
    const onPair = (event: Event) => { const text = (event as CustomEvent<string>).detail; if (typeof text === 'string') void pair(text) }
    window.addEventListener('milo-pair', onPair)
    return () => window.removeEventListener('milo-pair', onPair)
  }, [pair])

  if (host && state.phase !== 'idle') {
    // 连接正常时不显示任何状态条；只在断开重连时提示一行。
    if (state.phase === 'online' || everOnline) {
      const banner = state.phase === 'online' ? null : <p className="m-link is-retrying" role="status">{zh ? '连接断了，正在重连…' : 'Disconnected, reconnecting…'}</p>
      return <HostScreen key={host.key} name={host.name} zh={zh} locale={locale} many leave={() => setCurrent('')} banner={banner}
        configure={() => configureApi('', {}, { fetch: (path, init) => ready().then(current => current.fetch(path, init)) })} />
    }
    const failed = state.phase === 'retrying'
    return <Shell wide>
      <section className="m-connect" aria-live="polite">
        <span className={`m-connect-icon${failed ? ' is-failed' : ''}`} aria-hidden="true">{failed ? <WifiOff size={28} /> : <LoaderCircle size={28} className="spin" />}</span>
        <h1>{failed ? (zh ? `连不上「${host.name}」` : `Can't reach “${host.name}”`) : (zh ? `正在连接「${host.name}」…` : `Connecting to “${host.name}”…`)}</h1>
        {failed && <p className="m-note">{state.message || reason(undefined, zh)}{zh ? ' 会自动重试。' : ' Retrying automatically.'}</p>}
      </section>
      {failed && <button type="button" className="m-button" onClick={() => setAttempt(value => value + 1)}><RotateCw size={18} aria-hidden="true" />{zh ? '立即重试' : 'Retry now'}</button>}
      <button type="button" className="m-button is-quiet" onClick={() => setCurrent('')}><ArrowLeft size={18} aria-hidden="true" />{zh ? '返回电脑列表' : 'Back to computers'}</button>
    </Shell>
  }

  const scan = () => window.ReactNativeWebView?.postMessage(JSON.stringify({ type: 'scan' }))
  return <Shell wide>
    <h1>{hosts.length ? (zh ? '我的电脑' : 'My computers') : (zh ? '连接你的电脑' : 'Connect your computer')}</h1>
    {state.message && <p className="m-note is-error" role="alert">{state.message}</p>}
    {hosts.length > 0 && <ul className="m-list">{hosts.map(item => <li key={item.key} className="m-host-row"><button type="button" className="m-row" onClick={() => { setState({ phase: 'connecting' }); setCurrent(item.key) }}><Monitor size={20} aria-hidden="true" /><span className="m-row-main"><b>{item.name}</b><small>{item.relay ? (zh ? '同网直连，不在同一网络时经 Milo Cloud' : 'Direct on the same network, via Milo Cloud elsewhere') : (zh ? '仅同一网络' : 'Same network only')}</small></span><ChevronRight size={18} aria-hidden="true" /></button><button type="button" className="m-icon" aria-label={zh ? `移除 ${item.name}` : `Remove ${item.name}`} onClick={() => update(hosts.filter(other => other.key !== item.key))}><Trash2 size={18} /></button></li>)}</ul>}
    <p className="m-note">{zh ? '在电脑上打开 Milo → 设置 → 手机访问，点「配对新手机」，用这里扫二维码。' : 'On your computer open Milo → Settings → Phone access, choose “Pair a new phone”, then scan the code here.'}</p>
    {pairError && <p className="m-note is-error" role="alert">{pairError}</p>}
    {window.ReactNativeWebView && <button type="button" className="m-button" disabled={pairing} onClick={scan}><QrCode size={20} aria-hidden="true" />{pairing ? (zh ? '正在配对…' : 'Pairing…') : (zh ? '扫码配对' : 'Scan to pair')}</button>}
    <form className="m-form" onSubmit={event => { event.preventDefault(); if (code.trim()) void pair(code) }}>
      <label htmlFor="m-pair-code">{zh ? '或者粘贴配对码' : 'Or paste the pairing code'}</label>
      <input id="m-pair-code" autoComplete="off" autoCapitalize="off" spellCheck={false} value={code} onChange={event => setCode(event.target.value)} placeholder="milo://pair?code=…" aria-invalid={!!pairError || undefined} />
      <button type="submit" className={`m-button${window.ReactNativeWebView ? ' is-quiet' : ''}`} disabled={pairing || !code.trim()}>{pairing ? (zh ? '正在配对…' : 'Pairing…') : (zh ? '配对' : 'Pair')}</button>
    </form>
  </Shell>
}
