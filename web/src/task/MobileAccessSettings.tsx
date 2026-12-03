import { useCallback, useEffect, useMemo, useState } from 'react'
import qrcode from 'qrcode-generator'
import { ApiError, request } from '../api'
import './mobile-access.css'

// 手机访问（见 internal/server/mobile_direct.go、mobile_access.go）：
//   - 手机 App 扫这里的二维码配对。和电脑在同一局域网或同一 Tailscale 网络时直接连，不登录、不经 Milo Cloud；
//   - 不在同一网络时经 Milo Cloud 中转（要登录且订阅有效）。两条路在手机和电脑之间都是端到端加密。
// 默认都关闭。手机只能看任务、发消息、回答提问和处理权限请求。
type MobileAccess = { available: boolean; enabled: boolean; status: 'off' | 'connecting' | 'online' | 'blocked' | 'retrying'; code?: string; message?: string; name: string; url?: string; viewers: number }
type Device = { id: string; name: string; platform?: string; created_at: string; last_seen_at?: string; online?: number }
type Direct = { enabled: boolean; port?: number; addresses: string[]; message?: string; relay: boolean; devices: Device[]; name: string }
type Offer = { url: string; expires_at: string }

// 把内容画成二维码（SVG 路径）。
function QRCode({ value, label }: { value: string; label: string }) {
  const { size, path } = useMemo(() => {
    const code = qrcode(0, 'M')
    code.addData(value)
    code.make()
    const count = code.getModuleCount()
    let d = ''
    for (let row = 0; row < count; row++) for (let col = 0; col < count; col++) if (code.isDark(row, col)) d += `M${col + 2} ${row + 2}h1v1h-1z`
    return { size: count + 4, path: d }
  }, [value])
  return <svg className="mobile-access-qr" role="img" aria-label={label} viewBox={`0 0 ${size} ${size}`} shapeRendering="crispEdges"><rect width={size} height={size} fill="#fff" /><path d={path} fill="#000" /></svg>
}

function errorOf(e: unknown, fallback: string) {
  let code: string | undefined
  if (e instanceof ApiError) { try { code = JSON.parse(e.diagnostics).code || undefined } catch { /* 纯文本错误。 */ } }
  return { message: (e as Error).message || fallback, code }
}

export function MobileAccessSettings({ zh, openBilling }: { zh: boolean; openBilling: () => void }) {
  const [relay, setRelay] = useState<MobileAccess>(), [direct, setDirect] = useState<Direct>()
  const [saving, setSaving] = useState(''), [error, setError] = useState<{ message: string; code?: string }>()
  const [offer, setOffer] = useState<Offer>(), [copied, setCopied] = useState(false), [left, setLeft] = useState(0)
  const active = !!direct?.enabled || !!relay?.enabled
  const load = useCallback(async () => {
    try { setDirect(await request<Direct>('/api/settings/mobile/direct')) } catch { /* 旧版后端没有这个接口。 */ }
    try { setRelay(await request<MobileAccess>('/api/settings/mobile')) } catch { /* 同上。 */ }
  }, [])
  // 开着时每几秒看一次连接状态和在线的手机；都关着时不用轮询。
  useEffect(() => {
    void load()
    if (!active) return
    const timer = setInterval(() => void load(), 4000)
    return () => clearInterval(timer)
  }, [active, load])
  // 配对码倒计时；过期或已经被用掉（多了一台手机）就收起二维码。
  const paired = direct?.devices.length || 0
  useEffect(() => {
    if (!offer) return
    const tick = () => { const seconds = Math.round((Date.parse(offer.expires_at) - Date.now()) / 1000); setLeft(seconds); if (seconds <= 0) setOffer(undefined) }
    tick()
    const timer = setInterval(tick, 1000)
    return () => clearInterval(timer)
  }, [offer])
  useEffect(() => { setOffer(undefined) }, [paired])
  if (!direct) return null

  async function toggleDirect() {
    setSaving('direct'); setError(undefined)
    try { setDirect(await request<Direct>('/api/settings/mobile/direct', { method: 'PUT', body: JSON.stringify({ enabled: !direct!.enabled }) })); setOffer(undefined) }
    catch (e) { setError(errorOf(e, zh ? '没能保存，请重试。' : 'Could not save. Retry.')) }
    finally { setSaving('') }
  }
  async function toggleRelay() {
    if (!relay) return
    setSaving('relay'); setError(undefined)
    try { setRelay(await request<MobileAccess>('/api/settings/mobile', { method: 'PUT', body: JSON.stringify({ enabled: !relay.enabled }) })); setOffer(undefined); void load() }
    catch (e) { setError(errorOf(e, zh ? '没能打开中转，请重试。' : 'Could not turn on the relay. Retry.')) }
    finally { setSaving('') }
  }
  async function pair() {
    setSaving('pair'); setError(undefined)
    try { setOffer(await request<Offer>('/api/settings/mobile/direct/pair', { method: 'POST' })) }
    catch (e) { setError(errorOf(e, zh ? '没能生成配对码，请重试。' : 'Could not create a pairing code. Retry.')) }
    finally { setSaving('') }
  }
  async function remove(device: Device) {
    setSaving(device.id); setError(undefined)
    try { setDirect(await request<Direct>(`/api/settings/mobile/direct/devices/${encodeURIComponent(device.id)}`, { method: 'DELETE' })) }
    catch (e) { setError(errorOf(e, zh ? '没能移除，请重试。' : 'Could not remove. Retry.')) }
    finally { setSaving('') }
  }
  async function copy() {
    if (!offer) return
    try { await navigator.clipboard.writeText(offer.url); setCopied(true); setTimeout(() => setCopied(false), 1600) } catch { /* 剪贴板不可用。 */ }
  }

  const needsPlan = error?.code === 'subscription_required' || relay?.code === 'subscription_required'
  const directStatus = !direct.enabled ? '' : direct.message ? direct.message : direct.addresses.length ? (zh ? `已开启 · ${direct.addresses.join('、')} 端口 ${direct.port}` : `On · ${direct.addresses.join(', ')} port ${direct.port}`) : (zh ? '已开启，但这台电脑现在没有连上局域网' : 'On, but this computer has no local network address right now')
  const relayStatus = !relay?.enabled ? '' : saving === 'relay' ? (zh ? '正在连接 Milo Cloud…' : 'Connecting to Milo Cloud…')
    : relay.status === 'online' ? (zh ? '已连接 Milo Cloud' : 'Connected to Milo Cloud')
    : relay.status === 'connecting' ? (zh ? '正在连接 Milo Cloud…' : 'Connecting to Milo Cloud…')
    : relay.message || (zh ? '连接中断，正在重试' : 'Disconnected, retrying')
  const minutes = Math.floor(left / 60), seconds = String(Math.max(left % 60, 0)).padStart(2, '0')
  return <section><h2>{zh ? '手机访问' : 'Phone access'}</h2>
    <p>{zh ? '用 Milo 手机 App 扫码配对后，可以在手机上看这台电脑的任务进度、发消息、回答提问和处理权限请求。任务仍在这台电脑上执行；手机和电脑之间端到端加密。手机不能改设置、密钥，也不能装技能和运行时。' : 'Pair the Milo phone app by scanning a code to follow tasks on this computer, send messages, answer questions and handle permission requests. Tasks still run on this computer; the phone and the computer talk end-to-end encrypted. The phone cannot change settings or keys, or install skills and runtimes.'}</p>
    <div className="settings-card">
      <div className="settings-row"><div><strong>{zh ? '允许手机连接这台电脑' : 'Allow phones to connect'}</strong><p>{zh ? '手机和电脑在同一个 Wi-Fi 或同一个 Tailscale 网络时直接连接，不需要登录，不经过 Milo Cloud。' : 'On the same Wi-Fi or Tailscale network the phone connects directly: no sign-in, nothing goes through Milo Cloud.'}</p>
        {directStatus && <p className={`mobile-access-status ${direct.message || !direct.addresses.length ? 'is-blocked' : 'is-online'}`} role="status">{directStatus}</p>}
      </div><button type="button" role="switch" className="skill-sync-switch" aria-checked={direct.enabled} aria-label={zh ? '允许手机连接这台电脑' : 'Allow phones to connect'} disabled={!!saving} onClick={() => void toggleDirect()} /></div>
      {relay?.available && <div className="settings-row"><div><strong>{zh ? '不在同一网络时经 Milo Cloud 中转' : 'Relay through Milo Cloud when away'}</strong><p>{zh ? '手机用流量或别的网络时也能连上。内容加密后经 Milo Cloud 转发，云端看不到也不保存。这是订阅用户的功能。' : 'Reach this computer from mobile data or another network. Content is relayed encrypted; Milo Cloud cannot read or store it. Available to subscribers.'}</p>
        {relayStatus && <p className={`mobile-access-status is-${relay.status}`} role="status">{relayStatus}</p>}
        {needsPlan && <p><button type="button" className="mobile-access-link" onClick={openBilling}>{zh ? '查看订阅' : 'View subscription'}</button></p>}
      </div><button type="button" role="switch" className="skill-sync-switch" aria-checked={relay.enabled} aria-label={zh ? '经 Milo Cloud 中转' : 'Relay through Milo Cloud'} disabled={!!saving} onClick={() => void toggleRelay()} /></div>}
      {active && <div className="settings-row mobile-access-open">{offer
        ? <><QRCode value={offer.url} label={zh ? '手机配对二维码' : 'Phone pairing QR code'} /><div><strong>{zh ? '用 Milo 手机 App 扫这个码' : 'Scan with the Milo phone app'}</strong><p>{zh ? `这个码只能用一次，${minutes}:${seconds} 后失效。它相当于一把钥匙，不要发给别人。` : `Single use, expires in ${minutes}:${seconds}. Treat it like a key and do not share it.`}</p><p className="mobile-access-url"><button type="button" onClick={() => void copy()}>{copied ? (zh ? '已复制' : 'Copied') : (zh ? '复制配对码' : 'Copy pairing code')}</button><button type="button" onClick={() => setOffer(undefined)}>{zh ? '收起' : 'Hide'}</button></p></div></>
        : <><div><strong>{zh ? '配对新手机' : 'Pair a new phone'}</strong><p>{zh ? '生成一个二维码，用手机 App 扫描。每部手机配对一次即可。' : 'Create a QR code and scan it with the phone app. Each phone pairs once.'}</p></div><button type="button" className="mobile-access-action" disabled={!!saving} onClick={() => void pair()}>{saving === 'pair' ? (zh ? '正在生成…' : 'Creating…') : (zh ? '配对新手机' : 'Pair a new phone')}</button></>}</div>}
      {error && <div className="settings-row"><p role="alert">{error.message}</p></div>}
      {direct.devices.map(device => <div className="settings-row" key={device.id}><div><strong>{device.name}</strong><p>{[device.platform === 'ios' ? 'iPhone / iPad' : device.platform === 'android' ? 'Android' : device.platform, device.online ? (zh ? '在线' : 'Online') : device.last_seen_at ? (zh ? `上次使用 ${new Date(device.last_seen_at).toLocaleString('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' })}` : `Last used ${new Date(device.last_seen_at).toLocaleString('en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })}`) : ''].filter(Boolean).join(' · ')}</p></div><button type="button" className="mobile-access-action" disabled={!!saving} onClick={() => void remove(device)}>{saving === device.id ? (zh ? '正在移除…' : 'Removing…') : (zh ? '移除' : 'Remove')}</button></div>)}
    </div></section>
}
