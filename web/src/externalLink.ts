import { inDesktopShell, openExternalURL } from './api'

// 桌面壳里 target=_blank 在 Windows 上不保证能拉起系统浏览器：http(s) 链接改由本机后端打开。
// 网页版返回空属性，仍由浏览器按普通新窗口链接处理。
export function externalLink(href?: string) {
  if (!href || !inDesktopShell() || !/^https?:/i.test(href)) return {}
  return {
    onClick: (event: { preventDefault(): void }) => {
      event.preventDefault()
      void openExternalURL(href).catch(() => window.open(href, '_blank', 'noopener'))
    },
  }
}
