import { useEffect, useId, useRef, useState } from 'react'
import { Check, ChevronDown } from 'lucide-react'
import { effortLabel } from './effort'
import './effort-context.css'

// 思考强度：只列出当前模型支持的档位；「默认」沿用 CLI 自己的设置（本机配置或模型默认）。
export function EffortPicker({ zh, value, efforts, defaultEffort, choose, disabled, hint }: { zh: boolean; value: string; efforts: string[]; defaultEffort?: string; choose: (effort: string) => void; disabled: boolean; hint?: string }) {
  const [open, setOpen] = useState(false)
  const root = useRef<HTMLDivElement>(null), trigger = useRef<HTMLButtonElement>(null), menuId = useId()
  useEffect(() => { if (!open) return; function outside(event: PointerEvent) { if (!root.current?.contains(event.target as Node)) setOpen(false) }; document.addEventListener('pointerdown', outside); return () => document.removeEventListener('pointerdown', outside) }, [open])
  useEffect(() => { if (disabled) setOpen(false) }, [disabled])
  const current = efforts.includes(value) ? value : ''
  const defaultName = zh ? '默认' : 'Default'
  const label = current ? effortLabel(current, zh) : defaultName
  const defaultNote = defaultEffort ? (zh ? `沿用 CLI 设置，模型默认为「${effortLabel(defaultEffort, zh)}」` : `Use the CLI setting; the model default is ${effortLabel(defaultEffort, zh)}`) : (zh ? '沿用 CLI 设置' : 'Use the CLI setting')
  function select(effort: string) { setOpen(false); trigger.current?.focus(); if (effort !== current) choose(effort) }
  return <div className="model-picker effort-picker" ref={root} title={hint} onKeyDown={event => { if (event.key === 'Escape' && open) { event.stopPropagation(); setOpen(false); trigger.current?.focus() } }}>
    <button ref={trigger} type="button" className="model-trigger effort-trigger" disabled={disabled} aria-expanded={open} aria-controls={open ? menuId : undefined} aria-label={zh ? `思考强度：${label}` : `Effort: ${label}`} onClick={() => setOpen(!open)}>
      <span>{label}</span><ChevronDown size={14} aria-hidden="true" />
    </button>
    {open && !disabled && <div id={menuId} className="model-menu effort-menu" role="group" aria-label={zh ? '思考强度' : 'Effort'}>
      {['', ...efforts].map(effort => <button key={effort || 'default'} type="button" className="effort-option" aria-pressed={effort === current} onClick={() => select(effort)}>
        <span><b>{effort ? effortLabel(effort, zh) : defaultName}</b>{!effort && <small>{defaultNote}</small>}</span>
        {effort === current && <Check size={14} aria-hidden="true" />}
      </button>)}
    </div>}
  </div>
}
