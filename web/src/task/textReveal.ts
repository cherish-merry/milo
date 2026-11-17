import { useEffect, useRef, useState } from 'react'

// 流式正文的逐字显示，改编自 Paseo（Apache-2.0）。
// 第一次看到的文字整段显示（切任务、刷新不重演打字），之后新到的部分按积压量补齐：
// 每次到达一块，显示速度随积压量变化，一块到了只是追得更快，不会整块跳出来。

// 积压量约在这段时间内追平。流式文字现在由 SSE 逐段实时推送（几十毫秒一段），
// 只需把每段在几帧内铺开即可；取得太长（原来按 500ms 轮询取 480ms）会让显示始终落后约半秒。
const HORIZON_MS = 32
const FRAME_MS = 1000 / 60
// 窗口在后台或主线程卡顿后的第一帧，不因一次巨大的间隔一步跨太多
const MAX_ELAPSED_MS = 250

const segmenter = typeof Intl !== 'undefined' && typeof Intl.Segmenter === 'function' ? new Intl.Segmenter(undefined, { granularity: 'grapheme' }) : null

function step(backlog: number, elapsed: number) {
  if (backlog <= 0) return 0
  const ms = Math.min(Math.max(elapsed, 0), MAX_ELAPSED_MS)
  if (ms >= HORIZON_MS) return backlog
  return Math.min(backlog, Math.max(1, Math.ceil(backlog * ms / HORIZON_MS)))
}

// 切点退到字形边界上，emoji、组合字符不会被劈成几块显示
function safeBoundary(text: string, index: number) {
  if (index <= 0) return 0
  if (index >= text.length) return text.length
  return segmenter?.segment(text).containing(index)?.index ?? index
}

export function useRevealedText(text: string, streaming: boolean): string {
  const state = useRef({ target: text, revealed: text.length })
  const [, render] = useState(0)
  // 变短说明这个位置换成了另一段文字，显示进度不属于它
  if (state.current.target !== text) state.current = { target: text, revealed: Math.min(state.current.revealed, text.length) }

  useEffect(() => {
    const s = state.current
    if (!segmenter || !streaming) {
      if (s.revealed < s.target.length) { s.revealed = s.target.length; render(n => n + 1) }
      return
    }
    if (s.revealed >= s.target.length) return
    let frame = 0, last: number | null = null
    const tick = (now: number) => {
      const elapsed = last === null ? FRAME_MS : now - last
      if (elapsed >= FRAME_MS) {
        last = now - (elapsed % FRAME_MS)
        const n = step(s.target.length - s.revealed, elapsed)
        if (n > 0) { s.revealed = Math.min(s.target.length, s.revealed + n); render(v => v + 1) }
      }
      if (s.revealed < s.target.length) frame = requestAnimationFrame(tick)
    }
    frame = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(frame)
  }, [text, streaming])

  const s = state.current
  return s.revealed >= s.target.length ? s.target : s.target.slice(0, safeBoundary(s.target, s.revealed))
}
