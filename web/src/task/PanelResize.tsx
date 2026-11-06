import { useRef } from 'react'

/** One painted divider, with a larger keyboard/pointer target. */
export function PanelResize({ label, controls, value, min, max, change, position, className = '' }: {
  label: string; controls: string; value: number; min: number; max: number
  change: (value: number) => void; position: (clientX: number) => number; className?: string
}) {
  const pointer = useRef<number | null>(null)
  const apply = (next: number) => change(Math.max(min, Math.min(max, next)))
  return <div className={`task-divider ${className}`} role="separator" tabIndex={0} aria-label={label} aria-orientation="vertical" aria-valuemin={min} aria-valuemax={max} aria-valuenow={Math.round(value)} aria-controls={controls}
    onPointerDown={event => { if (event.button !== 0) return; pointer.current = event.pointerId; event.currentTarget.setPointerCapture(event.pointerId); event.preventDefault() }}
    onPointerMove={event => { if (pointer.current === event.pointerId) apply(position(event.clientX)) }}
    onPointerUp={event => { pointer.current = null; if (event.currentTarget.hasPointerCapture(event.pointerId)) event.currentTarget.releasePointerCapture(event.pointerId) }}
    onPointerCancel={() => { pointer.current = null }} onLostPointerCapture={() => { pointer.current = null }}
    onKeyDown={event => { const step = (max - min) / 20; const next = event.key === 'Home' ? min : event.key === 'End' ? max : event.key === 'ArrowLeft' ? value - step : event.key === 'ArrowRight' ? value + step : null; if (next !== null) { event.preventDefault(); apply(next) } }} />
}

export function savedNumber(key: string, fallback: number, min: number, max: number) {
  try { const raw = localStorage.getItem(key); const value = raw === null ? fallback : Number(raw); return Number.isFinite(value) ? Math.max(min, Math.min(max, value)) : fallback } catch { return fallback }
}
export function savePreference(key: string, value: string | number) { try { localStorage.setItem(key, String(value)) } catch { /* Private/storage-restricted contexts still work. */ } }
export function savedOpen(key: string, fallback: boolean) { try { const value = localStorage.getItem(key); return value === null ? fallback : value !== 'false' } catch { return fallback } }
