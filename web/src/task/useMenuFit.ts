import { useLayoutEffect, type RefObject } from 'react'

// 首页的输入框在页面中间，工具条上的弹层默认向下展开：窗口矮、或输入框靠下的时候弹层会伸出纸面甚至窗口。
// 打开时量一下输入框上下到纸面边缘各剩多少：下面够就向下，不够就翻到上面，并把高度限制在剩下的空间里（内容自己滚动）。
// 别处的弹层固定向上展开，不用管。
export function useMenuFit(ref: RefObject<HTMLElement | null>, open: boolean) {
  useLayoutEffect(() => {
    const menu = ref.current
    if (!open || !menu) return
    const fit = () => {
      const paper = menu.closest('.chat.task-chat.is-home'), anchor = menu.offsetParent
      if (!paper || !anchor) return
      // 按定位祖先算，不量弹层自己：它正在做入场动画，量出来的位置不准。
      const bounds = paper.getBoundingClientRect(), from = anchor.getBoundingClientRect(), gap = 8, margin = 12
      const below = Math.min(bounds.bottom, window.innerHeight) - from.bottom - gap - margin, above = from.top - Math.max(bounds.top, 0) - gap - margin
      const up = below < 300 && above > below
      menu.style.top = up ? 'auto' : ''
      menu.style.bottom = up ? `calc(100% + ${gap}px)` : ''
      menu.style.maxHeight = `${Math.max(200, Math.floor(up ? above : below))}px`
      if (up) menu.dataset.flip = 'up'; else delete menu.dataset.flip
    }
    fit()
    window.addEventListener('resize', fit)
    return () => window.removeEventListener('resize', fit)
  }, [ref, open])
}
