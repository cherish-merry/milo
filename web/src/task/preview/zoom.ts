// Ported from Orca (https://github.com/stablyai/orca), MIT License, Copyright (c) 2026 Lovecast Inc.
// See ./ORCA-LICENSE.txt. Source: src/renderer/src/components/editor/viewer-viewport/image-viewer-zoom.ts
// and src/renderer/src/components/editor/pdf/pdf-scale-preference.ts (trimmed to what Milo's preview uses).

export const ZOOM_STEP = 1.25

const DOM_DELTA_LINE = 1
const DOM_DELTA_PAGE = 2
const PIXELS_PER_LINE = 16
const PIXELS_PER_PAGE = 800
const MAX_NORMALIZED_WHEEL_DELTA = 100
const WHEEL_ZOOM_SENSITIVITY = 150

// 触控板双指捏合在 Chromium / WebKit 里报成按住 Ctrl 的滚轮。
export function isZoomWheel(event: { ctrlKey: boolean; metaKey?: boolean }): boolean {
  return event.ctrlKey || !!event.metaKey
}

export function wheelDeltaPixels(delta: number, deltaMode: number): number {
  return deltaMode === DOM_DELTA_LINE ? delta * PIXELS_PER_LINE : deltaMode === DOM_DELTA_PAGE ? delta * PIXELS_PER_PAGE : delta
}

export function pinchZoomFactor(deltaY: number, deltaMode: number): number {
  if (deltaY === 0) return 1
  const bounded = Math.max(-MAX_NORMALIZED_WHEEL_DELTA, Math.min(MAX_NORMALIZED_WHEEL_DELTA, wheelDeltaPixels(deltaY, deltaMode)))
  return Math.exp(-bounded / WHEEL_ZOOM_SENSITIVITY)
}

export const clamp = (value: number, min: number, max: number) => Math.min(max, Math.max(min, value))

// 半个百分点以内就当已经是「适合宽度」。
const FIT_STOP_MARGIN = 0.005
/** 缩放跨过「适合宽度」时停在它上面，下一次再离开。 */
export function stopAtFit(previous: number, next: number, fit: number | null): number {
  if (fit === null) return next
  const before = previous / fit - 1, after = next / fit - 1
  const crosses = (before < -FIT_STOP_MARGIN && after > -FIT_STOP_MARGIN) || (before > FIT_STOP_MARGIN && after < FIT_STOP_MARGIN)
  return crosses ? fit : next
}
