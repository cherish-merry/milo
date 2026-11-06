import { useEffect, useLayoutEffect, useId, useMemo, useRef, useState, type CSSProperties, type PointerEvent } from 'react'
import { RectangleHorizontal } from 'lucide-react'
import { StatusBadge } from './ui/StatusBadge'
import { useI18n } from './i18n'
import type { ExpectedOutput, FlowEdge, RunState, RunStep } from './model'
import './flow-editor.css'

export type GraphNode = Omit<Pick<RunStep, 'id' | 'title' | 'name' | 'description' | 'state' | 'progress' | 'current_summary' | 'artifacts' | 'action_required'>, 'state'> & { state?: RunState; capabilities?: string[]; expected_outputs?: Array<string | ExpectedOutput> }
type XY = { x: number; y: number }
type Point = XY & { level: number; row: number }
export const NODE_W = 160
export const NODE_H = 72
const PAD = 34

export function graphLayout(nodes: GraphNode[], edges: FlowEdge[], saved?: Record<string, XY>) {
  const ids = new Set(nodes.map(n => n.id))
  const forward = edges.filter(e => ids.has(e.source) && ids.has(e.target) && e.source !== e.target && e.type !== 'failure' && e.type !== 'rework')
  const incoming = new Map(nodes.map(n => [n.id, 0]))
  const outgoing = new Map(nodes.map(n => [n.id, [] as string[]]))
  forward.forEach(e => { incoming.set(e.target, incoming.get(e.target)! + 1); outgoing.get(e.source)!.push(e.target) })
  const queue = nodes.filter(n => !incoming.get(n.id)).map(n => n.id)
  const levels = new Map(nodes.map(n => [n.id, 0])); const visited = new Set<string>()
  while (queue.length) {
    const id = queue.shift()!; visited.add(id)
    for (const target of outgoing.get(id) || []) {
      levels.set(target, Math.max(levels.get(target)!, levels.get(id)! + 1))
      incoming.set(target, incoming.get(target)! - 1)
      if (!incoming.get(target)) queue.push(target)
    }
  }
  let fallback = Math.max(0, ...levels.values()) + 1
  nodes.forEach(n => { if (!visited.has(n.id) && incoming.get(n.id)) levels.set(n.id, fallback++) })
  const columns = new Map<number, GraphNode[]>()
  nodes.forEach(n => { const level = levels.get(n.id)!; columns.set(level, [...(columns.get(level) || []), n]) })
  const rows = Math.max(1, ...[...columns.values()].map(items => items.length))
  const positions = new Map<string, Point>()
  columns.forEach((items, level) => items.forEach((n, row) => {
    const p = saved?.[n.id]
    positions.set(n.id, { ...(p && Number.isFinite(p.x) && Number.isFinite(p.y) ? p : { x: PAD + level * (NODE_W + 88), y: PAD + ((rows - items.length) / 2 + row) * (NODE_H + 88) }), level, row })
  }))
  return { positions, width: Math.max(NODE_W, ...[...positions.values()].map(p => p.x + NODE_W)) + PAD, height: Math.max(NODE_H, ...[...positions.values()].map(p => p.y + NODE_H)) + PAD }
}

// Group only the visual route. Every member retains its original backend-facing index.
export function graphRoutes(edges: FlowEdge[], positions: Map<string, Point>) {
  const groups = new Map<string, { edge: FlowEdge; indices: number[]; kind: string }>()
  edges.forEach((edge, index) => {
    const kind = edge.type === 'failure' || edge.type === 'rework' ? 'rework' : 'forward'
    const key = JSON.stringify([edge.source, edge.target, kind])
    const group = groups.get(key)
    if (group) group.indices.push(index); else groups.set(key, { edge, indices: [index], kind })
  })
  // Crossing minimization used to compare every sampled segment with all prior
  // routes (quadratic in edges and samples). Obstacle clearance and route length
  // are the useful constraints; crossings are not obstacles.
  const rectangles = [...positions.values()]
  const xs = [...new Set(rectangles.flatMap(r => [r.x-32,r.x+NODE_W+32]))]
  const ys = [...new Set(rectangles.flatMap(r => [r.y-32,r.y+NODE_H+32]))]
  const inside = (p: XY, r: XY, margin = 6) => p.x > r.x - margin && p.x < r.x + NODE_W + margin && p.y > r.y - margin && p.y < r.y + NODE_H + margin
  const anchors = (p: XY) => [
    { x: p.x + NODE_W, y: p.y + NODE_H / 2, vx: 1, vy: 0 },
    { x: p.x, y: p.y + NODE_H / 2, vx: -1, vy: 0 },
    { x: p.x + NODE_W / 2, y: p.y, vx: 0, vy: -1 },
    { x: p.x + NODE_W / 2, y: p.y + NODE_H, vx: 0, vy: 1 },
  ]
  return [...groups.values()].flatMap(group => {
    const from = positions.get(group.edge.source), to = positions.get(group.edge.target)
    if (!from || !to) return []
    const candidates: { d: string; points: XY[]; score: number; collisions: number }[] = []
    for (const a of anchors(from)) for (const b of anchors(to)) {
      const distance = Math.hypot(b.x-a.x,b.y-a.y)
      const reach = Math.max(32, Math.min(120, distance / 2))
      const curves = [[a, {x:a.x+a.vx*reach,y:a.y+a.vy*reach}, {x:b.x+b.vx*reach,y:b.y+b.vy*reach}, b]]
      // Local corridors on both axes, including every obstacle boundary. Evaluate
      // the actual curves, not an endpoint bounding box; source/target count too.
      const paths = [curves]
      if (a.vy && b.vy) for (const y of ys) {
        if ((y-a.y)*a.vy <= 0 || (y-b.y)*b.vy <= 0) continue
        const mid = {x:(a.x+b.x)/2,y}
        paths.push([[a,{x:a.x,y}, {x:a.x,y},mid],[mid,{x:b.x,y},{x:b.x,y},b]])
      }
      if (a.vx && b.vx) for (const x of xs) {
        if ((x-a.x)*a.vx <= 0 || (x-b.x)*b.vx <= 0) continue
        const mid = {x,y:(a.y+b.y)/2}
        paths.push([[a,{x,y:a.y},{x,y:a.y},mid],[mid,{x,y:b.y},{x,y:b.y},b]])
      }
      for (const path of paths) {
        const points: XY[] = [a]
        for (const [p,c,d,q] of path) for (let i=1;i<=48;i++) {
          const t=i/48,u=1-t
          points.push({x:u*u*u*p.x+3*u*u*t*c.x+3*u*t*t*d.x+t*t*t*q.x,y:u*u*u*p.y+3*u*u*t*c.y+3*u*t*t*d.y+t*t*t*q.y})
        }
        const collisions = points.filter((p,i) => rectangles.some(r => inside(p,r,r===from || r===to ? 0 : 8) && i>0 && i<points.length-1)).length
        let score = 0
        for (let i=1;i<points.length;i++) {
          score += Math.hypot(points[i].x-points[i-1].x,points[i].y-points[i-1].y)

        }
        candidates.push({ d: `M ${a.x} ${a.y}` + path.map(([,c,d,q]) => ` C ${c.x} ${c.y}, ${d.x} ${d.y}, ${q.x} ${q.y}`).join(''), points, score, collisions })
      }
    }
    candidates.sort((a,b)=>a.collisions-b.collisions || a.score-b.score)
    const route = candidates[0]
    // When users overlap nodes, retain the edge rather than silently hiding it.
    // Collision-free candidates always outrank every intersecting candidate.
    return [{...group,d:route.d,extent:Math.max(...route.points.map(p=>p.y))+16}]
  })
}

type Props = {
  nodes: GraphNode[]; edges: FlowEdge[]; selectedId?: string; onSelect?: (id: string) => void; onInspect?: (id: string) => void
  worldOrigin?: XY; navigable?: boolean; editable?: boolean; disabled?: boolean; inspectorOpen?: boolean; showKey?: boolean; nodeColors?: Record<string, string>; nodePositions?: Record<string, XY>
  // readableFit 让初始自适应保留可读字号，宽流程改为横向滚动而不是缩到看不清。
  readableFit?: boolean
  // nodeBadges 在节点上标出类别；focusMode 选中后淡化无关节点与连线，只留当前链路。
  nodeBadges?: Record<string, string>
  focusMode?: boolean
  // openOnClick 让单击直接进入详情；拖动结束的那次点击仍被抑制，不会误开。
  openOnClick?: boolean
  onMove?: (id: string, x: number, y: number, normalized?: Record<string, XY>, shift?: XY) => void; onConnect?: (from: string, to: string, kind?: string) => void
  onAdd?: (position: XY) => void; onCapability?: (id: string, capability: string) => void; onRemoveCapability?: (id: string, capability: string) => void
  selectedEdge?: number | null; onSelectEdge?: (index: number) => void; onDeleteEdge?: () => void; onDeleteNode?: () => void
}
type Gesture = { pointer: number; start: XY; origin: XY; mode: 'pan' | 'move' | 'connect'; id?: string; moved: boolean; kind?: string }
export function FlowGraph({ worldOrigin, nodes, edges, selectedId, onSelect, onInspect, navigable = false, editable = false, disabled = false, inspectorOpen, showKey = true, nodeColors, nodePositions, readableFit = false, nodeBadges, focusMode = false, openOnClick = false, onMove, onConnect, onAdd, selectedEdge, onSelectEdge, onDeleteEdge, onDeleteNode }: Props) {
  const interactive = editable || navigable
  const { t, locale } = useI18n(); const text = (cn: string, en: string) => locale === 'zh-CN' ? cn : en
  const title = (id: string) => { const n = nodes.find(n => n.id === id); return n?.title || n?.name || id }
  const relation = (e: FlowEdge) => e.type === 'failure' || e.type === 'rework' ? text('失败 / 返工', 'Failure / rework') : text('主流程', 'Main flow')
  const marker = useId().replace(/:/g, '')
  const scroll = useRef<HTMLDivElement>(null), svg = useRef<SVGSVGElement>(null)
  const [view, setView] = useState({ x: 48, y: 110, zoom: 1 })
  const viewRef = useRef(view); viewRef.current = view
  const previousOrigin = useRef(worldOrigin)
  useLayoutEffect(() => {
    const previous = previousOrigin.current || { x: 0, y: 0 }, next = worldOrigin || { x: 0, y: 0 }
    if (previous.x !== next.x || previous.y !== next.y) setView(v => ({ ...v, x: v.x - (next.x - previous.x) * v.zoom, y: v.y - (next.y - previous.y) * v.zoom }))
    previousOrigin.current = worldOrigin
  }, [worldOrigin])
  const [viewport, setViewport] = useState({ width: 0, height: 0 })
  const centred = useRef<string | undefined>(undefined)
  const gesture = useRef<Gesture | null>(null), space = useRef(false), suppressClick = useRef(false)
  const [preview, setPreview] = useState<{ id: string; point: XY } | null>(null)
  const [connection, setConnection] = useState<string | null>(null), [cursor, setCursor] = useState<XY | null>(null)
  const [anchor, setAnchor] = useState<'left' | 'right' | 'top' | 'bottom'>('right')
  const base = useMemo(() => graphLayout(nodes, edges, nodePositions), [nodes, edges, nodePositions])
  const positions = new Map(base.positions)
  if (preview && positions.has(preview.id)) positions.set(preview.id, { ...positions.get(preview.id)!, ...preview.point })
  const settledRoutes = useMemo(() => graphRoutes(edges, base.positions), [edges, base])
  // Only incident edges follow the pointer; run obstacle routing once on drop.
  const routes = preview ? settledRoutes.map(route => {
    if (route.edge.source !== preview.id && route.edge.target !== preview.id) return route
    const from = positions.get(route.edge.source)!, to = positions.get(route.edge.target)!
    const x = from.x + NODE_W, y = from.y + NODE_H / 2, tx = to.x, ty = to.y + NODE_H / 2
    return { ...route, d: `M ${x} ${y} C ${x + 40} ${y}, ${tx - 40} ${ty}, ${tx} ${ty}` }
  }) : settledRoutes
  const pendingFrame = useRef<number | null>(null)
  const pendingUpdate = useRef<(() => void) | null>(null)
  function frame(update: () => void) {
    pendingUpdate.current = update
    if (pendingFrame.current !== null) return
    pendingFrame.current = requestAnimationFrame(() => { pendingFrame.current = null; const apply = pendingUpdate.current; pendingUpdate.current = null; apply?.() })
  }
  function clearFrame() { if (pendingFrame.current !== null) cancelAnimationFrame(pendingFrame.current); pendingFrame.current = null; pendingUpdate.current = null }
  useEffect(() => () => clearFrame(), [])
  const canvasHeight = Math.max(base.height, ...routes.map(r => r.extent)) + 24
  useEffect(() => {
    const el = scroll.current; if (!interactive || !el) return
    const measure = () => setViewport({ width: el.clientWidth, height: el.clientHeight }); measure()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(measure); observer.observe(el); return () => observer.disconnect()
  }, [interactive])
  const initiallyFramed = useRef(false)
  useEffect(() => {
    if (!interactive || initiallyFramed.current || !viewport.width || !viewport.height) return
    initiallyFramed.current = true
    fit(navigable || readableFit)
  }, [interactive, navigable, viewport.width, viewport.height])
  // Opening details reserves real space. Reveal only the selected node, never reset zoom/fit.
  useEffect(() => {
    if (!inspectorOpen || !selectedId || !viewport.width || !viewport.height) return
    const p = base.positions.get(selectedId); if (!p) return
    setView(v => {
      const left = p.x * v.zoom + v.x, right = left + NODE_W * v.zoom, top = p.y * v.zoom + v.y, bottom = top + NODE_H * v.zoom
      return { ...v, x: v.x + (right > viewport.width - 30 ? viewport.width - 30 - right : left < 30 ? 30 - left : 0), y: v.y + (bottom > viewport.height - 80 ? viewport.height - 80 - bottom : top < 110 ? 110 - top : 0) }
    })
  }, [inspectorOpen, selectedId, viewport.width, viewport.height]) // Position edits must not trigger reframing.
  function cancel() { clearFrame(); gesture.current = null; setPreview(null); setConnection(null); setCursor(null); space.current = false }
  useEffect(() => { const blur = () => cancel(); window.addEventListener('blur', blur); return () => window.removeEventListener('blur', blur) }, [])
  useEffect(() => { if (disabled) cancel() }, [disabled])
  useEffect(() => { if (connection && !nodes.some(n => n.id === connection)) cancel() }, [nodes, connection])
  function zoomAt(factor: number, anchor?: XY) {
    const el = scroll.current; const a = anchor || { x: (el?.clientWidth || 600) / 2, y: (el?.clientHeight || 400) / 2 }
    setView(v => { const zoom = Math.max(.2, Math.min(2.5, v.zoom * factor)); return { zoom, x: a.x - (a.x - v.x) * zoom / v.zoom, y: a.y - (a.y - v.y) * zoom / v.zoom } })
  }
  useEffect(() => {
    const el = scroll.current; if (!interactive || !el) return
    const wheel = (e: WheelEvent) => { e.preventDefault(); const r = el.getBoundingClientRect(); if (e.ctrlKey || e.metaKey) zoomAt(Math.exp(-e.deltaY * .002), { x: e.clientX - r.left, y: e.clientY - r.top }); else setView(v => ({ ...v, x: v.x - e.deltaX, y: v.y - e.deltaY })) }
    el.addEventListener('wheel', wheel, { passive: false }); return () => el.removeEventListener('wheel', wheel)
  }, [interactive])
  // 聚焦时把选中的节点带进视野；已经看得见就不动，避免点击后画布跳动。
  useEffect(() => {
    if (!focusMode || !selectedId || centred.current === selectedId) { centred.current = selectedId; return }
    centred.current = selectedId
    const el = scroll.current, point = base.positions.get(selectedId)
    if (!el || !point) return
    const v = viewRef.current
    const left = point.x * v.zoom + v.x, top = point.y * v.zoom + v.y
    const right = left + NODE_W * v.zoom, bottom = top + NODE_H * v.zoom
    const margin = 48
    if (left >= margin && right <= el.clientWidth - margin && top >= margin && bottom <= el.clientHeight - margin) return
    setView({ ...v, x: (el.clientWidth - NODE_W * v.zoom) / 2 - point.x * v.zoom, y: (el.clientHeight - NODE_H * v.zoom) / 2 - point.y * v.zoom })
  }, [focusMode, selectedId, base.positions])

  function fit(readable = false) {
    const el = scroll.current; if (!el) return
    const points = [...base.positions.values()]
    const left = Math.min(0, ...points.map(p => p.x - PAD)), top = Math.min(0, ...points.map(p => p.y - PAD))
    const width = base.width - left, height = canvasHeight - top
    // 只读画布顶部仅在显示图例时为其留位；底部始终为缩放控件留位。
    const inset = navigable ? (showKey ? 40 : 8) : 100, reserved = inset + (navigable ? 60 : 80)
    const zoom = Math.max(readable ? .7 : .01, Math.min(1, (el.clientWidth - 48) / width, (el.clientHeight - reserved) / height))
    setView({ zoom, x: (readable ? Math.max(24, (el.clientWidth - width * zoom) / 2) : (el.clientWidth - width * zoom) / 2) - left * zoom, y: inset + Math.max(0, (el.clientHeight - reserved - height * zoom) / 2) - top * zoom }); el.scrollLeft = 0; el.scrollTop = 0
  }
  function world(client: XY) { const r = scroll.current!.getBoundingClientRect(), v = viewRef.current; return { x: (client.x - r.left - v.x) / v.zoom, y: (client.y - r.top - v.y) / v.zoom } }
  function start(e: PointerEvent, mode: Gesture['mode'], id?: string) {
    if (!interactive || disabled || (!editable && mode !== 'pan') || (e.button !== 0 && e.button !== 1)) return
    if (e.button === 1 || space.current) mode = 'pan'
    e.preventDefault(); e.stopPropagation(); suppressClick.current = false
    const p = id ? positions.get(id)! : { x: view.x, y: view.y }
    gesture.current = { pointer: e.pointerId, start: { x: e.clientX, y: e.clientY }, origin: mode === 'pan' ? { x: view.x, y: view.y } : p, mode, id, moved: false, kind: 'dependency' }
    // Keep node clicks/double-clicks targeted at the node while capturing drags.
    e.currentTarget.setPointerCapture?.(e.pointerId)
    if (mode === 'move' && id) { onSelect?.(id); scroll.current?.focus({ preventScroll: true }) }
    if (mode === 'pan') scroll.current?.focus({ preventScroll: true })
    if (mode === 'connect' && id) { setConnection(id); setCursor(world({ x: e.clientX, y: e.clientY })) }
  }
  function moveNode(id: string, x: number, y: number) {
    const dx = Math.max(0, -x), dy = Math.max(0, -y)
    if (dx || dy) {
      const normalized = Object.fromEntries([...base.positions].map(([key,p]) => [key, {x:(key===id?x:p.x)+dx,y:(key===id?y:p.y)+dy}]))
      // Keep every screen coordinate stable while shifting the persisted world into
      // the backend's nonnegative domain. Only the dragged node moves visually.
      onMove?.(id,x+dx,y+dy,normalized,{x:dx,y:dy})
    } else onMove?.(id,x,y)
  }
  function finish(e: PointerEvent, cancelled = false) {
    const g = gesture.current; if (!g || g.pointer !== e.pointerId) return
    const apply = pendingUpdate.current; clearFrame(); if (!cancelled) apply?.()
    if (!cancelled && g.mode === 'move' && g.moved && g.id) moveNode(g.id, g.origin.x + (e.clientX - g.start.x) / view.zoom, g.origin.y + (e.clientY - g.start.y) / view.zoom)
    if (!cancelled && g.mode === 'connect' && g.moved && g.id) {
      // 松手在目标节点的端口或节点本身上都算连接，不要求精确落在小端口上。
      const input = document.elementFromPoint?.(e.clientX, e.clientY)?.closest<HTMLElement>('[data-input],[data-node-id]')
      const target = input?.dataset.input || input?.dataset.nodeId
      if (target && target !== g.id) onConnect?.(g.id, target, g.kind)
      setConnection(null); setCursor(null)
    }
    suppressClick.current = g.moved; gesture.current = null; setPreview(null)
    if (cancelled) cancel()
    if (scroll.current?.hasPointerCapture?.(e.pointerId)) scroll.current.releasePointerCapture(e.pointerId)
  }
  function choose(indices: number[]) { if (disabled) return; onSelectEdge?.(indices[0]) }
  function pickPort(id: string, side: 'left' | 'right' | 'top' | 'bottom' = 'right') {
    if (connection) { onConnect?.(connection, id, 'dependency'); setConnection(null); setCursor(null) }
    else { setConnection(id); setAnchor(side); setCursor(null) }
  }
  // focus 只保留选中节点与它的直接上下游；越远的内容让位，不参与阅读。
  const focused = focusMode && selectedId ? (() => {
    const near = new Set([selectedId])
    for (const edge of edges) {
      if (edge.source === selectedId) near.add(edge.target)
      if (edge.target === selectedId) near.add(edge.source)
    }
    return near
  })() : null
  const onPath = (edge: FlowEdge) => !focused || edge.source === selectedId || edge.target === selectedId
  const source = connection ? positions.get(connection) : undefined
  const sourcePoint = source ? { x: source.x + (anchor === 'right' ? NODE_W : anchor === 'left' ? 0 : NODE_W / 2), y: source.y + (anchor === 'top' ? 0 : anchor === 'bottom' ? NODE_H : NODE_H / 2) } : undefined
  return <section className={`flow-graph ${editable ? 'editable-graph' : navigable ? 'navigable-graph' : ''}`} aria-label={t('run.graph')} onKeyDown={e => {
    if (!interactive || (e.target as Element).closest('input,textarea,select,[contenteditable=true]')) return
    if (e.key === 'Escape') { if (connection || gesture.current) { e.stopPropagation(); e.preventDefault(); cancel() } return }
    if (e.code === 'Space' && e.target === scroll.current) { e.preventDefault(); space.current = true }
    if (e.key === '+' || e.key === '=') { e.preventDefault(); zoomAt(1.25) }
    if (e.key === '-') { e.preventDefault(); zoomAt(1 / 1.25) }
    if (e.key === '1') { e.preventDefault(); fit() }
    if (editable && (e.key === 'Delete' || e.key === 'Backspace') && selectedId && !disabled && (e.target === scroll.current || (e.target as HTMLElement).dataset.nodeId === selectedId)) { e.preventDefault(); onDeleteNode?.() }
  }} onKeyUp={e => { if (e.code === 'Space') space.current = false }}>
    {editable && <div className="node-palette" role="group" aria-label={text('组件', 'Components')}>
      <button disabled={disabled} draggable={!disabled} title={text('节点 · 拖入画布或点击添加', 'Node · drag onto canvas or click to add')} aria-label={text('添加节点', 'Add node')} onDragStart={e => { cancel(); e.dataTransfer.setData('application/x-flow-node', 'node') }} onClick={() => { cancel(); onAdd?.({ x: PAD, y: base.height + 40 }) }}><RectangleHorizontal size={20} aria-hidden="true" /></button>
    </div>}
    {showKey && <div className="graph-key"><span className="key-forward">{t('graph.forward')}</span><span className="key-rework">{t('graph.rework')}</span></div>}
    {interactive && <><div className="graph-controls" role="group" aria-label={text('画布缩放', 'Canvas zoom')}><button onClick={() => zoomAt(1 / 1.25)} aria-label={text('缩小', 'Zoom out')}>−</button><output aria-live="polite">{Math.round(view.zoom * 100)}%</output><button onClick={() => zoomAt(1.25)} aria-label={text('放大', 'Zoom in')}>+</button><button onClick={() => zoomAt(1 / view.zoom)}>{text('重置', 'Reset')}</button><button onClick={() => fit()}>{text('适应画布', 'Fit canvas')}</button></div>{connection && <p className="canvas-hint" role="status">{connection ? text('选择终点 · Esc 取消', 'Choose a target · Esc cancels') : text('选择起点 · Esc 取消', 'Choose a source · Esc cancels')}</p>}</>}

    {nodes.length || editable ? <div className="graph-scroll" ref={scroll} tabIndex={interactive ? 0 : undefined} aria-label={text('流程画布，可平移', 'Pannable flow canvas')}
      onPointerDown={e => { if (!(e.target as Element).closest('button,[data-route]') || e.button === 1 || space.current) start(e, 'pan') }}
      onPointerMove={e => {
        const g = gesture.current, client = { x: e.clientX, y: e.clientY }
        if (!g) { if (connection) frame(() => setCursor(world(client))); return }
        if (g.pointer !== e.pointerId) return
        const dx = client.x - g.start.x, dy = client.y - g.start.y
        if (Math.hypot(dx, dy) > 3) g.moved = true
        if (!g.moved) return
        frame(() => {
          if (g.mode === 'pan') setView(v => ({ ...v, x: g.origin.x + dx, y: g.origin.y + dy }))
          if (g.mode === 'move' && g.id) setPreview({ id: g.id, point: { x: g.origin.x + dx / viewRef.current.zoom, y: g.origin.y + dy / viewRef.current.zoom } })
          if (g.mode === 'connect') setCursor(world(client))
        })
      }}
      onPointerUp={e => finish(e)} onPointerCancel={e => finish(e, true)} onLostPointerCapture={() => { if (gesture.current) cancel() }}
      onDragOver={e => { if (editable && !disabled) e.preventDefault() }} onDrop={e => { if (!editable || disabled) return; if (!e.dataTransfer.getData('application/x-flow-node')) return; e.preventDefault(); const p = world({ x: e.clientX, y: e.clientY }); onAdd?.({ x: p.x - NODE_W / 2, y: p.y - NODE_H / 2 }) }}>
      <svg ref={svg} viewBox={`0 0 ${base.width} ${canvasHeight}`} style={interactive ? { '--graph-label-size': `${Math.min(16, 12 / view.zoom)}px`, '--graph-status-size': `${Math.min(15, 9 / view.zoom)}px`, width: base.width, height: canvasHeight, minWidth: 0, transform: `translate(${view.x}px, ${view.y}px) scale(${view.zoom})`, transformOrigin: '0 0', overflow: 'visible' } as CSSProperties : { minWidth: base.width }} aria-label={t('run.graph')}>
        <defs>{['forward', 'rework', 'focus'].map(kind => <marker key={kind} id={`${marker}-${kind}`} markerWidth="11" markerHeight="11" refX="9.5" refY="5" orient="auto"><path d="M0.5 0.5L10 5L0.5 9.5Z" style={{ fill: kind === 'focus' ? 'var(--milo-accent)' : kind === 'forward' ? 'var(--milo-text-4)' : 'var(--milo-warning)' }} /></marker>)}</defs>
        {routes.map(({ edge, indices, kind, d }) => { const name = `${title(edge.source)} → ${title(edge.target)} · ${[...new Set(indices.map(i => relation(edges[i])))].join(' + ')}`; const active = selectedEdge != null && indices.includes(selectedEdge); return <g key={`${edge.source}-${edge.target}-${kind}`} data-route="true" className={`${active ? 'active-route' : ''} ${focused && !onPath(edge) ? 'route-dimmed' : ''} ${focused && onPath(edge) ? 'route-focused' : ''}`}>
          <path d={d} className={`graph-route route-${kind} ${active ? 'selected-route' : ''} ${nodes.find(node => node.id === edge.target)?.state === 'running' ? 'route-live' : ''}`} markerEnd={`url(#${marker}-${focused && onPath(edge) ? 'focus' : kind})`}><title>{name}</title></path>
          {editable && <path d={d} className="route-hit" role="button" tabIndex={disabled ? -1 : 0} aria-label={name} aria-pressed={active} onClick={() => choose(indices)} onKeyDown={e => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); choose(indices) } if (active && !disabled && (e.key === 'Delete' || e.key === 'Backspace')) { e.preventDefault(); onDeleteEdge?.() } }}><title>{name}</title></path>}
        </g> })}
        {sourcePoint && <path className="connection-preview" d={`M ${sourcePoint.x} ${sourcePoint.y} C ${sourcePoint.x + (anchor === 'right' ? 40 : anchor === 'left' ? -40 : 0)} ${sourcePoint.y + (anchor === 'top' ? -40 : anchor === 'bottom' ? 40 : 0)}, ${cursor?.x ?? sourcePoint.x + 70} ${cursor?.y ?? sourcePoint.y}, ${cursor?.x ?? sourcePoint.x + 70} ${cursor?.y ?? sourcePoint.y}`} />}
        {nodes.map(node => { const p = positions.get(node.id)!; const name = title(node.id); return <foreignObject key={node.id} x={p.x} y={p.y} width={NODE_W} height={NODE_H} style={{ overflow: 'visible' }}>
          <div className="graph-node-wrap"><button data-node-id={node.id} title={`${name}${node.description ? `\n${node.description}` : ''}`} style={editable ? { '--node-color': nodeColors?.[node.id] || '#737373' } as CSSProperties : undefined} className={`stage-node node-${node.state ?? 'pending'} ${selectedId === node.id ? 'selected' : ''} ${focused && !focused.has(node.id) ? 'node-dimmed' : ''}`} aria-pressed={selectedId === node.id} aria-label={`${name}${node.state ? `, ${node.state === 'reported' ? (locale === 'zh-CN' ? '结果已记录' : 'Results available') : node.state === 'paused' ? text('已暂停', 'Paused') : t(`status.${node.state}`)}` : ''}`}
            onPointerDown={e => { if (!editable) suppressClick.current = false; if (!connection) start(e, 'move', node.id); else e.stopPropagation() }} onClick={() => { if (!suppressClick.current) { if (editable && !disabled && connection) pickPort(node.id); else { onSelect?.(node.id); if (openOnClick) onInspect?.(node.id) } } suppressClick.current = false }} onDoubleClick={() => { if (!disabled) onInspect?.(node.id) }} onKeyDown={e => {
              if (!editable && !disabled && e.key === 'Enter') { e.preventDefault(); onSelect?.(node.id); onInspect?.(node.id) }
              if (!editable || disabled) return
              if (e.key === 'Enter') { e.preventDefault(); onInspect?.(node.id) }
              const delta: Record<string, XY> = { ArrowLeft: { x: -1, y: 0 }, ArrowRight: { x: 1, y: 0 }, ArrowUp: { x: 0, y: -1 }, ArrowDown: { x: 0, y: 1 } }
              if (delta[e.key]) { e.preventDefault(); const step = e.shiftKey ? 40 : 10; moveNode(node.id, p.x + delta[e.key].x * step, p.y + delta[e.key].y * step) }
            }}>{nodeBadges?.[node.id] && <em className="stage-badge">{nodeBadges[node.id]}</em>}<b>{name}</b>{node.state && <span className="stage-state"><StatusBadge state={node.state} /></span>}</button>
            {editable && <><button className="input-port port-hit" data-input={node.id} disabled={disabled} aria-label={`${text('连接到', 'Connect to')} ${name}`} onPointerDown={e => { if (!connection) { setAnchor('left'); start(e, 'connect', node.id) } else e.stopPropagation() }} onClick={e => { if (suppressClick.current) { suppressClick.current = false; return } if (e.detail === 0 || connection !== node.id) pickPort(node.id, 'left') }} />
              <button className="output-port port-hit" data-input={node.id} disabled={disabled} aria-label={`${text('从此连接', 'Connect from')} ${name}`} aria-pressed={connection === node.id} onPointerDown={e => { if (!connection) { setAnchor('right'); start(e, 'connect', node.id) } else e.stopPropagation() }} onClick={e => { if (suppressClick.current) { suppressClick.current = false; return } if (e.detail === 0 || connection !== node.id) pickPort(node.id) }} />
              {(['top', 'bottom'] as const).map(side => <button key={side} className={`port-hit ${side}-port`} data-input={node.id} disabled={disabled} aria-label={`${side === 'top' ? text('顶部连接', 'Top connection') : text('底部连接', 'Bottom connection')} ${name}`} aria-pressed={connection === node.id && anchor === side} onPointerDown={e => { if (!connection) { setAnchor(side); start(e, 'connect', node.id) } else e.stopPropagation() }} onClick={e => { if (suppressClick.current) { suppressClick.current = false; return } if (e.detail === 0 || connection !== node.id) pickPort(node.id, side) }} />)}
            </>}
          </div></foreignObject> })}
      </svg></div> : <div className="empty-state">{t('graph.empty')}</div>}
  </section>
}
