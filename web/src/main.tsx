// 旧 WebKit 缺的 API 最先补上，之后的模块才能放心用。
import './polyfills'
import { Component, StrictMode, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
// 设计变量最先加载；polish 在全部组件样式之后加载，作为统一的组件层。
import './styles/theme.css'
import App from './App'
import './styles/polish.css'
import './styles/elevation.css'
import { I18nProvider } from './i18n'
import { applyTheme } from './theme'

declare global {
  interface Window {
    // index.html 里的内联脚本：界面没能画出来时显示原因、系统信息和日志位置，不留白屏。
    __miloFatal?: (detail: string) => void
    // 告诉内联脚本主脚本已经跑起来：之后只有顶层错误边界明确调用 __miloFatal 才显示兜底页。
    __miloStarted?: () => void
  }
}

// 顶层错误边界：渲染抛出未被局部边界接住的错误时，交给 index.html 的兜底页说明情况，而不是让 React 卸掉整棵树、留下空白窗口。
class RootBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() { return { failed: true } }
  componentDidCatch(error: Error) {
    console.error('Milo crashed', error)
    window.__miloFatal?.(`${error.name}: ${error.message}\n${error.stack || ''}`)
  }
  render() { return this.state.failed ? null : this.props.children }
}

applyTheme()

createRoot(document.getElementById('root')!).render(<StrictMode><RootBoundary><I18nProvider><App /></I18nProvider></RootBoundary></StrictMode>)
window.__miloStarted?.()
