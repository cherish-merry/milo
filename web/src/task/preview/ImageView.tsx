// 图片查看：默认缩放到放得下，触控板捏合 / Ctrl+滚轮以指针为中心缩放，滚轮和拖动平移，双击在「适合窗口」和「原始大小」之间切换。
// 缩放、平移的计算来自 Orca 的 pan-zoom-view（MIT，见 ./ORCA-LICENSE.txt），交互参照它的 use-pan-zoom-wheel / PanZoomImageSurface。
import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Minus, Plus, Scan } from 'lucide-react'
import { clampPanZoom, getFittedPanZoomView, getPanZoomFitScale, getPanZoomViewOffset, panView, zoomViewAt, type PanZoomSize, type PanZoomView } from './pan-zoom-view'
import { ZOOM_STEP, isZoomWheel, pinchZoomFactor, wheelDeltaPixels } from './zoom'

export function ImageView({ src, alt, zh }: { src: string; alt: string; zh: boolean }) {
  const canvas = useRef<HTMLDivElement>(null)
  const [viewport, setViewport] = useState<PanZoomSize>({ width: 0, height: 0 })
  const [content, setContent] = useState<PanZoomSize | null>(null)
  const [manual, setManual] = useState<PanZoomView | null>(null)
  useLayoutEffect(() => {
    const element = canvas.current; if (!element) return
    const measure = () => setViewport({ width: element.clientWidth, height: element.clientHeight })
    measure(); const observer = new ResizeObserver(measure); observer.observe(element); return () => observer.disconnect()
  }, [])
  const ready = content && viewport.width > 0
  const fitScale = ready ? getPanZoomFitScale(content, viewport) : 1
  const view = manual || (content ? getFittedPanZoomView(content) : { zoom: 1, center: { x: 0, y: 0 } })
  const scale = fitScale * view.zoom
  const geometry = useRef({ content, viewport, fitScale }); geometry.current = { content, viewport, fitScale }

  useEffect(() => {
    const element = canvas.current; if (!element) return
    const onWheel = (event: WheelEvent) => {
      const { content, viewport, fitScale } = geometry.current; if (!content) return
      event.preventDefault()
      const rect = element.getBoundingClientRect()
      if (isZoomWheel(event)) {
        const anchor = { x: event.clientX - rect.left, y: event.clientY - rect.top }
        setManual(current => { const from = current || getFittedPanZoomView(content); return zoomViewAt({ view: from, nextZoom: from.zoom * pinchZoomFactor(event.deltaY, event.deltaMode), anchor, viewport, fitScale, content, contain: true }) })
        return
      }
      const sideways = event.shiftKey && event.deltaX === 0
      const dx = wheelDeltaPixels(event.deltaX, event.deltaMode), dy = wheelDeltaPixels(event.deltaY, event.deltaMode)
      setManual(current => { const from = current || getFittedPanZoomView(content); return panView(from, sideways ? { x: -dy, y: 0 } : { x: -dx, y: -dy }, fitScale * from.zoom, content, viewport) })
    }
    element.addEventListener('wheel', onWheel, { passive: false }); return () => element.removeEventListener('wheel', onWheel)
  }, [])

  // 拖动平移
  const drag = useRef<{ x: number; y: number; id: number } | null>(null)
  function onPointerDown(event: React.PointerEvent) { if (event.button !== 0 || !content) return; drag.current = { x: event.clientX, y: event.clientY, id: event.pointerId }; (event.currentTarget as HTMLElement).setPointerCapture(event.pointerId) }
  function onPointerMove(event: React.PointerEvent) {
    const start = drag.current; if (!start || start.id !== event.pointerId || !content) return
    const delta = { x: event.clientX - start.x, y: event.clientY - start.y }; drag.current = { ...start, x: event.clientX, y: event.clientY }
    setManual(current => { const from = current || getFittedPanZoomView(content); return panView(from, delta, fitScale * from.zoom, content, viewport) })
  }
  const endDrag = () => { drag.current = null }
  function zoomTo(nextZoom: number) {
    if (!content) return
    const center = { x: viewport.width / 2, y: viewport.height / 2 }
    setManual(current => zoomViewAt({ view: current || getFittedPanZoomView(content), nextZoom, anchor: center, viewport, fitScale, content, contain: true }))
  }
  const actual = 1 / fitScale
  const atFit = !manual || Math.abs(manual.zoom - 1) < 0.001
  const offset = getPanZoomViewOffset(view, viewport, scale)
  return <div className="fp-imageview">
    <div ref={canvas} className={`fp-imageview-canvas${drag.current ? ' is-dragging' : ''}`} onPointerDown={onPointerDown} onPointerMove={onPointerMove} onPointerUp={endDrag} onPointerCancel={endDrag}
      onDoubleClick={() => atFit ? zoomTo(actual === 1 ? 2 : actual) : setManual(null)}>
      <img src={src} alt={alt} draggable={false} onLoad={event => setContent({ width: event.currentTarget.naturalWidth || 1, height: event.currentTarget.naturalHeight || 1 })}
        style={ready ? { width: content.width * scale, height: content.height * scale, transform: `translate(${offset.x}px, ${offset.y}px)` } : { opacity: 0 }} />
    </div>
    {ready && <div className="fp-pdf-bar" role="toolbar" aria-label={zh ? '图片工具' : 'Image tools'}>
      <button type="button" aria-label={zh ? '缩小' : 'Zoom out'} title={zh ? '缩小' : 'Zoom out'} onClick={() => zoomTo(clampPanZoom(view.zoom / ZOOM_STEP, fitScale))}><Minus size={16} /></button>
      <span className="fp-pdf-scale">{Math.round(scale * 100)}%</span>
      <button type="button" aria-label={zh ? '放大' : 'Zoom in'} title={zh ? '放大' : 'Zoom in'} onClick={() => zoomTo(clampPanZoom(view.zoom * ZOOM_STEP, fitScale))}><Plus size={16} /></button>
      <button type="button" aria-label={zh ? '适合窗口' : 'Fit to window'} title={zh ? '适合窗口（双击切换原始大小）' : 'Fit to window (double-click for actual size)'} aria-pressed={atFit} onClick={() => setManual(null)}><Scan size={16} /></button>
    </div>}
  </div>
}
