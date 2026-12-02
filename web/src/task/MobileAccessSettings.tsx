import { useEffect, useMemo, useState } from 'react'
import qrcode from 'qrcode-generator'
import { ApiError, request } from '../api'
import './mobile-access.css'

// 手机访问（见 internal/server/mobile_access.go）：打开后这台电脑连到 Milo Cloud，登录同一个账号的手机网页可以看任务进度、
// 发消息、回答提问和处理权限请求。需要登录 Milo Cloud 且订阅有效，默认关闭。
type MobileAccess = { available: boolean; enabled: boolean; status: 'off' | 'connecting' | 'online' | 'blocked' | 'retrying'; code?: string; message?: string; name: string; url?: string; viewers: number }

// 把地址画成二维码（SVG 路径，跟随主题色）。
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

export function MobileAccessSettings({ zh, openBilling }: { zh: boolean; openBilling: () => void }) {
  const [state, setState] = useState<MobileAccess>(), [saving, setSaving] = useState(false), [error, setError] = useState<{ message: string; code?: string }>(), [copied, setCopied] = useState(false)
  useEffect(() => {
    let alive = true, timer: ReturnType<typeof setTimeout> | undefined
    // 开着时每几秒看一次连接状态和有没有手机在看；关着时不用轮询。
    async function load() {
      try { const value = await request<MobileAccess>('/api/settings/mobile'); if (alive) { setState(value); if (value.enabled) timer = setTimeout(load, 4000) } }
      catch { /* 旧版后端没有这个接口：不显示这一节。 */ }
    }
    void load()
    return () => { alive = false; clearTimeout(timer) }
  }, [state?.enabled])
  if (!state || !state.available) return null
  async function toggle() {
    if (!state) return
    setSaving(true); setError(undefined)
    try { setState(await request<MobileAccess>('/api/settings/mobile', { method: 'PUT', body: JSON.stringify({ enabled: !state.enabled }) })) }
    catch (e) {
      let code: string | undefined
      if (e instanceof ApiError) { try { code = JSON.parse(e.diagnostics).code || undefined } catch { /* 纯文本错误。 */ } }
      setError({ message: (e as Error).message || (zh ? '没能打开手机访问，请重试。' : 'Could not turn on phone access. Retry.'), code })
    }
    finally { setSaving(false) }
  }
  async function copy() {
    if (!state?.url) return
    try { await navigator.clipboard.writeText(state.url); setCopied(true); setTimeout(() => setCopied(false), 1600) } catch { /* 剪贴板不可用时用户可以手动选中地址。 */ }
  }
  const needsPlan = error?.code === 'subscription_required' || state.code === 'subscription_required'
  const status = saving && !state.enabled ? (zh ? '正在连接 Milo Cloud…' : 'Connecting to Milo Cloud…')
    : !state.enabled ? ''
    : state.status === 'online' ? (state.viewers > 0 ? (zh ? `已连接 · 手机正在查看` : 'Connected · a phone is viewing') : (zh ? '已连接，等待手机打开' : 'Connected, waiting for your phone'))
    : state.status === 'connecting' ? (zh ? '正在连接 Milo Cloud…' : 'Connecting to Milo Cloud…')
    : state.message || (zh ? '连接中断，正在重试' : 'Disconnected, retrying')
  return <section><h2>{zh ? '手机访问' : 'Phone access'}</h2>
    <p>{zh ? '打开后，用手机浏览器登录同一个 Milo Cloud 账号，就能看这台电脑上的任务进度、发消息、回答提问和处理权限请求。任务仍在这台电脑上执行；内容经 Milo Cloud 转发，不在云端保存。这是订阅用户的功能。' : 'When on, sign in to the same Milo Cloud account in your phone’s browser to follow tasks on this computer, send messages, answer questions and handle permission requests. Tasks still run on this computer; content is relayed through Milo Cloud and not stored there. Available to subscribers.'}</p>
    <div className="settings-card">
      <div className="settings-row"><div><strong>{zh ? '允许手机访问' : 'Allow phone access'}</strong><p>{zh ? `手机上看到的名字：${state.name}。手机不能改设置、密钥，也不能装技能和运行时。` : `Shown on your phone as: ${state.name}. The phone cannot change settings or keys, or install skills and runtimes.`}</p>
        {status && <p className={`mobile-access-status is-${state.status}`} role="status">{status}</p>}
        {error && <p role="alert">{error.message}</p>}
        {needsPlan && <p><button type="button" className="mobile-access-link" onClick={openBilling}>{zh ? '查看订阅' : 'View subscription'}</button></p>}
      </div><button type="button" role="switch" className="skill-sync-switch" aria-checked={state.enabled} aria-label={zh ? '允许手机访问' : 'Allow phone access'} disabled={saving} onClick={() => void toggle()} /></div>
      {state.enabled && state.url && <div className="settings-row mobile-access-open"><QRCode value={state.url} label={zh ? '手机访问地址二维码' : 'QR code for the phone address'} /><div><strong>{zh ? '用手机扫码打开' : 'Scan with your phone'}</strong><p>{zh ? '扫码后登录这台电脑上用的 Milo Cloud 账号。也可以在手机浏览器里直接打开下面的地址。' : 'Then sign in with the Milo Cloud account used on this computer. You can also open the address below in your phone’s browser.'}</p><p className="mobile-access-url"><code>{state.url}</code><button type="button" onClick={() => void copy()}>{copied ? (zh ? '已复制' : 'Copied') : (zh ? '复制' : 'Copy')}</button></p></div></div>}
    </div></section>
}
