// 手机网页的入口：登录 Milo Cloud 后经它访问自己电脑上的 Milo（见 MobileApp.tsx）。
import '../polyfills'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import '../styles/theme.css'
import '../styles.css'
import '../chat.css'
import '../task/tasks.css'
import { MobileApp } from './MobileApp'
import '../styles/polish.css'
import '../styles/elevation.css'
import './mobile.css'
import './phone-fit.css'
import { I18nProvider } from '../i18n'
import { ChatDraftProvider } from '../ChatDrafts'
import { applyTheme } from '../theme'

applyTheme()

createRoot(document.getElementById('root')!).render(<StrictMode><I18nProvider><ChatDraftProvider><MobileApp /></ChatDraftProvider></I18nProvider></StrictMode>)
