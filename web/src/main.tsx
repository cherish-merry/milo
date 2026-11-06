import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
// 设计变量最先加载；polish 在全部组件样式之后加载，作为统一的组件层。
import './styles/theme.css'
import App from './App'
import './styles/polish.css'
import { I18nProvider } from './i18n'
import { applyTheme } from './theme'

applyTheme()

createRoot(document.getElementById('root')!).render(<StrictMode><I18nProvider><App /></I18nProvider></StrictMode>)
