import { useState } from 'react'
import { ConnectorLibrary } from './ConnectorLibrary'
import { FlowLibrary } from './FlowLibrary'
import { MemoryLibrary } from './MemoryLibrary'
import { SkillLibrary } from './SkillLibrary'
import { savePreference } from './PanelResize'

export type PluginTab = 'skills' | 'flows' | 'connectors' | 'memory'

export function usePluginTab() {
  const [tab, setTab] = useState<PluginTab>(() => { try { const value = localStorage.getItem('milo.task.plugin-tab'); return value === 'flows' || value === 'connectors' || value === 'memory' ? value : 'skills' } catch { return 'skills' } })
  return [tab, (value: PluginTab) => { setTab(value); savePreference('milo.task.plugin-tab', value) }] as const
}

// 插件页的一级分区：技能来自运行器 CLI 的安装目录，Flow 来自本地库和 MiloHub，连接器是内置的三方平台认证（首版只有飞书）。
export function PluginTabs({ tab, choose, zh, flows = true }: { tab: PluginTab; choose: (value: PluginTab) => void; zh: boolean; flows?: boolean }) {
  // Flow 只属于成果模式（Beta）：开关关闭时不显示这一页。
  const tabs: { id: PluginTab; label: string }[] = [{ id: 'skills', label: zh ? '技能' : 'Skills' }, { id: 'connectors', label: zh ? '连接器' : 'Connectors' }, { id: 'memory', label: zh ? '记忆' : 'Memory' }, ...(flows ? [{ id: 'flows' as const, label: 'Flow' }] : [])]
  return <div className="plugin-tabs" role="tablist" aria-label={zh ? '插件分区' : 'Plugin sections'}>{tabs.map((item, index) => <button key={item.id} type="button" id={`plugin-tab-${item.id}`} role="tab" aria-selected={tab === item.id} aria-controls={`plugin-panel-${item.id}`} tabIndex={tab === item.id ? 0 : -1} onClick={() => choose(item.id)} onKeyDown={event => {
    if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return
    event.preventDefault()
    const next = tabs[event.key === 'Home' ? 0 : event.key === 'End' ? tabs.length - 1 : (index + (event.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length]
    choose(next.id); document.getElementById(`plugin-tab-${next.id}`)?.focus()
  }}>{item.label}</button>)}</div>
}

export function PluginLibrary({ tab, zh, onDirty, epoch, tryPrompt, openFlow }: { tab: PluginTab; zh: boolean; onDirty: (dirty: boolean) => void; epoch: number; tryPrompt: (text: string) => void; openFlow?: string }) {
  return <div className="task-plugin-body">
    <div role="tabpanel" id="plugin-panel-skills" aria-labelledby="plugin-tab-skills" hidden={tab !== 'skills'}>{tab === 'skills' && <SkillLibrary key={epoch} zh={zh} />}</div>
    <div role="tabpanel" id="plugin-panel-flows" aria-labelledby="plugin-tab-flows" hidden={tab !== 'flows'}>{tab === 'flows' && <FlowLibrary key={epoch} zh={zh} onDirty={onDirty} initialFlow={openFlow} />}</div>
    <div role="tabpanel" id="plugin-panel-memory" aria-labelledby="plugin-tab-memory" hidden={tab !== 'memory'}>{tab === 'memory' && <MemoryLibrary key={epoch} zh={zh} />}</div>
    <div role="tabpanel" id="plugin-panel-connectors" aria-labelledby="plugin-tab-connectors" hidden={tab !== 'connectors'}>{tab === 'connectors' && <ConnectorLibrary key={epoch} zh={zh} tryPrompt={tryPrompt} />}</div>
  </div>
}
