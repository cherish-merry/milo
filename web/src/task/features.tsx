import { useEffect, useState, useSyncExternalStore } from 'react'
import { request } from '../api'
import './skill-sync.css'

// 功能开关（后端 /api/settings/features）。outcomes 打开时新建任务使用成果模式（Beta）：拆解成果计划、
// 展示成果与交付检查、可挂参考 Flow；关闭（默认）时只有基础对话。开关只影响之后新建的任务。
export type FeatureSettings = { outcomes: boolean }

let current: FeatureSettings = { outcomes: false }, loaded = false, loading: Promise<void> | undefined
const listeners = new Set<() => void>()
function publish(next: FeatureSettings) { current = next; loaded = true; listeners.forEach(listener => listener()) }
function load() {
  loading ??= request<FeatureSettings>('/api/settings/features').then(value => publish({ outcomes: value?.outcomes === true })).catch(() => { loading = undefined })
  return loading
}

export function useFeatures() {
  useEffect(() => { if (!loaded) void load() }, [])
  return useSyncExternalStore(listener => { listeners.add(listener); return () => { listeners.delete(listener) } }, () => current)
}

async function save(next: FeatureSettings) {
  const value = await request<FeatureSettings>('/api/settings/features', { method: 'PUT', body: JSON.stringify(next) })
  publish({ outcomes: value?.outcomes === true })
}

export function BetaSettings({ zh }: { zh: boolean }) {
  const features = useFeatures(), [saving, setSaving] = useState(false), [error, setError] = useState('')
  async function toggle() {
    setSaving(true); setError('')
    try { await save({ ...features, outcomes: !features.outcomes }) }
    catch (e) { setError((e as Error).message || (zh ? '保存失败，请重试。' : 'Could not save. Retry.')) }
    finally { setSaving(false) }
  }
  return <section><h2>{zh ? 'Beta 功能' : 'Beta features'}</h2><div className="settings-card"><div className="settings-row"><div><strong>{zh ? '成果模式' : 'Outcome mode'}</strong><p>{zh ? '新建任务时由 Agent 拆解成果计划、确认后逐项交付，并展示成果、交付检查和参考 Flow。关闭时只有基础对话。只影响之后新建的任务。' : 'New tasks get an outcome plan to confirm, step-by-step delivery, results, delivery checks and reference Flows. Off means plain chat. Applies to tasks created afterwards.'}</p>{error && <p role="alert">{error}</p>}</div><button type="button" role="switch" className="skill-sync-switch" aria-checked={features.outcomes} aria-label={zh ? '成果模式' : 'Outcome mode'} disabled={saving} onClick={() => void toggle()} /></div></div></section>
}
