import { inDesktopShell, openExternalURL } from './api'

// openInBrowser 用系统浏览器打开链接：桌面壳里交给本机后端（Windows 上 window.open 拉不起浏览器），网页版开新窗口。
export function openInBrowser(url: string) {
  if (inDesktopShell()) void openExternalURL(url).catch(() => window.open(url, '_blank', 'noopener'))
  else window.open(url, '_blank', 'noopener')
}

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
