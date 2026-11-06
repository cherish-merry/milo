import type { FlowEdge } from '../model'
import type { Milestone, Task } from './model'

// 连线仅来自任务文档声明的实际依赖；参考流程只能补充已绑定节点的名称。
export function executionGraph(plan: Milestone[], reference: Task['flow_reference'], zh: boolean) {
  const nodes = reference?.nodes || []
  const ids = new Set(plan.map(m => m.id))
  const edges: (FlowEdge & { origin: 'actual' })[] = []
  const reaches = (from: string, to: string, seen = new Set<string>()): boolean => {
    if (from === to) return true
    if (seen.has(from)) return false
    seen.add(from)
    return edges.some(e => e.source === from && reaches(e.target, to, seen))
  }
  const add = (from: string, to: string, origin: 'actual') => {
    if (!ids.has(from) || !ids.has(to) || from === to || reaches(to, from) || edges.some(e => e.source === from && e.target === to)) return
    edges.push({ source: from, target: to, type: 'dependency', origin })
  }
  for (const m of plan) for (const d of m.depends_on || []) add(d, m.id, 'actual')
  const name = (m: Milestone, i: number) => m.name?.trim() || m.title?.trim() || nodes.find(n => n.id === m.reference_node_id)?.title || (m.summary?.trim() && m.summary.trim().length <= 24 && !/[\r\n。；;]/.test(m.summary) ? m.summary.trim() : `${zh ? '步骤' : 'Step'} ${i + 1}`)
  return { edges, names: new Map(plan.map((m, i) => [m.id, name(m, i)])) }
}

// 流程名称只采用计划声明的 workflow，不用首个节点名、任务原文或参考模板代替。
export function workflowName(plan: Milestone[], ids: string[]) {
  const set = new Set(ids)
  for (const milestone of plan) {
    if (!set.has(milestone.id)) continue
    const declared = milestone.workflow?.split(/\r?\n/)[0].trim()
    if (declared) return declared
  }
  return ''
}

// 旧计划没有声明名称时，用这条流程交付的终点节点或任务主题，不用编号占位。
export function workflowTitle(plan: Milestone[], component: { ids: string[]; edges: { source: string; target: string }[] }, names: Map<string, string | undefined>, subject?: string) {
  const declared = workflowName(plan, component.ids)
  if (declared) return declared
  const topic = subject?.split(/\r?\n/)[0].trim()
  if (topic) return topic
  const terminal = component.ids.filter(id => !component.edges.some(edge => edge.source === id))
  const id = terminal[terminal.length - 1] || component.ids[component.ids.length - 1]
  return names.get(id) || ''
}

// 一批成果的分组：同一个 workflow 名称的成果属于同一批，依赖相连的成果也归为一批。
// 互相独立的成果只要声明了同一个交付目标就不会被拆成多个标签。
export function workflowComponents(plan: Milestone[], edges: { source: string; target: string }[]) {
  const parent = new Map(plan.map(node => [node.id, node.id]))
  const find = (id: string): string => { const up = parent.get(id) || id; if (up === id) return id; const root = find(up); parent.set(id, root); return root }
  const union = (a: string, b: string) => { if (parent.has(a) && parent.has(b)) parent.set(find(a), find(b)) }
  for (const edge of edges) union(edge.source, edge.target)
  const named = new Map<string, string>()
  for (const node of plan) {
    const name = node.workflow?.split(/\r?\n/)[0].trim()
    if (!name) continue
    const first = named.get(name)
    if (first) union(first, node.id); else named.set(name, node.id)
  }
  const groups = new Map<string, string[]>()
  for (const node of plan) {
    const root = find(node.id)
    groups.set(root, [...(groups.get(root) || []), node.id])
  }
  return [...groups.values()].map(ids => {
    const set = new Set(ids)
    return { ids, edges: edges.filter(edge => set.has(edge.source) && set.has(edge.target)) }
  })
}
