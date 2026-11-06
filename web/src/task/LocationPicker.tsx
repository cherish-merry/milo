import { useEffect, useRef, useState } from 'react'
import { Check, ChevronDown, Laptop, LockKeyhole, Monitor } from 'lucide-react'
import { request } from '../api'
import './location-picker.css'

export type DeviceStatus = { device: string; os: string; arch: string; hostname?: string; connected_at: string }
type Locations = { remote: boolean; local: boolean; devices: DeviceStatus[] }
const draftKey = 'milo.task.draft.device'
function stored() { try { return localStorage.getItem(draftKey) || '' } catch { return '' } }

// 执行位置：空字符串是运行 Milo 的这台电脑；否则是连到 Milo 的设备，推理在服务端，文件和命令在设备上。
export function useExecutionLocation() {
  const [locations, setLocations] = useState<Locations>({ remote: false, local: true, devices: [] })
  const [loaded, setLoaded] = useState(false), [draft, setDraft] = useState(stored), [tick, setTick] = useState(0)
  useEffect(() => {
    const abort = new AbortController(); let timer = 0
    async function poll() {
      try {
        const value = await request<Locations>('/api/agent/devices', { signal: abort.signal })
        if (!abort.signal.aborted && Array.isArray(value?.devices)) { setLocations({ remote: !!value.remote, local: value.local !== false, devices: value.devices }); setLoaded(true) }
      } catch { /* 没有这个接口的服务只有本机。 */ }
      if (!abort.signal.aborted) timer = window.setTimeout(poll, document.hidden ? 15000 : 5000)
    }
    void poll(); return () => { abort.abort(); window.clearTimeout(timer) }
  }, [tick])
  function choose(device: string) { setDraft(device); try { if (device) localStorage.setItem(draftKey, device); else localStorage.removeItem(draftKey) } catch { /* 无法持久化时仍保留本轮选择。 */ } }
  // 服务只允许在设备上执行时，没选过的草稿落到第一台在线设备；服务没启用远程执行时总是本机。
  const preferred = !locations.local && !draft ? locations.devices[0]?.device || '' : draft
  const value = loaded && !locations.remote ? '' : preferred
  return { ...locations, value, choose, refresh: () => setTick(n => n + 1) }
}
export type ExecutionLocation = ReturnType<typeof useExecutionLocation>

export function LocationPicker({ location, device, locked, disabled, zh, runtime }: { location: ExecutionLocation; device?: string; locked: boolean; disabled: boolean; zh: boolean; runtime: string }) {
  const [open, setOpen] = useState(false), root = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null)
  useEffect(() => { if (!open) return; function outside(event: PointerEvent) { if (!root.current?.contains(event.target as Node)) setOpen(false) }; document.addEventListener('pointerdown', outside); return () => document.removeEventListener('pointerdown', outside) }, [open])
  useEffect(() => { if (disabled || locked) setOpen(false) }, [disabled, locked])
  const current = locked ? device || '' : location.value
  // 没启用远程执行的服务保持原来的界面。
  if (!location.remote && !current) return null
  const label = current || (zh ? '本机' : 'This computer'), Icon = current ? Laptop : Monitor
  const offline = !!current && !location.devices.some(item => item.device === current)
  const explanation = current
    ? (zh ? `推理在 Milo 服务端，文件和命令在设备「${current}」上执行。执行位置在任务创建后固定。` : `Inference runs on the Milo server; files and commands run on “${current}”. The location is fixed once the task starts.`)
    : (zh ? '推理和执行都在运行 Milo 的这台电脑上。执行位置在任务创建后固定。' : 'Inference and tools run on the computer running Milo. The location is fixed once the task starts.')
  if (locked) return <div className="runtime-picker location-picker"><span className="runtime-locked" tabIndex={0} aria-label={`${label}. ${explanation}`}><LockKeyhole size={13} aria-hidden="true" /><Icon size={13} aria-hidden="true" />{label}<span className="runtime-lock-note">{explanation}</span></span></div>
  function select(value: string) { location.choose(value); setOpen(false); trigger.current?.focus() }
  const deviceNote = runtime === 'claude-code' ? (zh ? '远程推理 · 文件和命令在这台设备上' : 'Remote inference · files and commands on this device') : (zh ? '远程执行目前只支持 Claude Code' : 'Remote execution supports Claude Code only')
  return <div className="runtime-picker location-picker" ref={root} onKeyDown={event => { if (event.key === 'Escape') { event.stopPropagation(); setOpen(false); trigger.current?.focus() } }}>
    <button ref={trigger} type="button" className="runtime-trigger" disabled={disabled} aria-expanded={open} aria-label={zh ? `执行位置：${label}${offline ? '（离线）' : ''}` : `Run on: ${label}${offline ? ' (offline)' : ''}`} title={explanation} onClick={() => { if (!open) location.refresh(); setOpen(!open) }}><Icon size={14} aria-hidden="true" /><span className="location-label">{label}</span>{offline && <span className="location-offline">{zh ? '离线' : 'Offline'}</span>}<ChevronDown size={14} aria-hidden="true" /></button>
    {open && <div className="runtime-menu" aria-label={zh ? '执行位置' : 'Run on'}>
      <strong>{zh ? '执行位置' : 'Run on'}</strong>
      {location.local && <button type="button" aria-pressed={!current} onClick={() => select('')}><span><span className="location-option"><Monitor size={14} aria-hidden="true" />{zh ? '本机' : 'This computer'}</span><small>{zh ? '推理和执行都在运行 Milo 的这台电脑上' : 'Inference and tools on the computer running Milo'}</small></span>{!current && <Check size={15} aria-hidden="true" />}</button>}
      {location.devices.map(item => <button type="button" key={item.device} aria-pressed={current === item.device} title={item.hostname} onClick={() => select(item.device)}><span><span className="location-option"><Laptop size={14} aria-hidden="true" />{item.device}</span><small>{deviceNote}</small></span>{current === item.device && <Check size={15} aria-hidden="true" />}</button>)}
      {offline && <button type="button" disabled aria-pressed={true}><span><span className="location-option"><Laptop size={14} aria-hidden="true" />{current}</span><small>{zh ? '离线：在这台设备上启动 milo agentd 后可用' : 'Offline: start milo agentd on this device'}</small></span><Check size={15} aria-hidden="true" /></button>}
      <p>{location.devices.length ? (zh ? '设备运行 milo agentd 连上后会出现在这里。' : 'Devices appear here once milo agentd connects.') : (zh ? '还没有设备连接。在你的电脑上运行 milo agentd 后会出现在这里。' : 'No devices connected yet. Run milo agentd on your computer to add one.')}</p>
    </div>}
  </div>
}
