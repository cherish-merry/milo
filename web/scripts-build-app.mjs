// 把手机网页的构建产物（dist-mobile）合成一个自带脚本和样式的 HTML，放进 App 工程（../mobile/assets/app.html）。
// App 从本地文件加载界面，不依赖任何服务器；界面和电脑之间的请求都走加密通道。
import fs from 'node:fs'
import path from 'node:path'
const dist = path.resolve('dist-mobile'), out = path.resolve('../mobile/assets/app.html')
let html = fs.readFileSync(path.join(dist, 'mobile.html'), 'utf8')
const local = url => path.join(dist, url.replace(/^\/m\//, ''))
html = html.replace(/<link[^>]+rel="(?:icon|apple-touch-icon)"[^>]*>\s*/g, '')
html = html.replace(/<link[^>]+rel="stylesheet"[^>]+href="([^"]+)"[^>]*>/g, (_, url) => `<style>${fs.readFileSync(local(url), 'utf8')}</style>`)
html = html.replace(/<link[^>]+rel="modulepreload"[^>]*>\s*/g, '')
let scripts = 0
html = html.replace(/<script[^>]+src="([^"]+)"[^>]*><\/script>/g, (_, url) => { scripts++; return `<script type="module">${fs.readFileSync(local(url), 'utf8').replace(/<\/script/g, '<\\/script')}</script>` })
if (scripts !== 1 || /\bimport\s*(?:\(\s*)?["'`]\.\.?\//.test(html) || /from\s*["']\.\.?\//.test(html) || /(?:src|href)="\/m\//.test(html)) throw new Error('unexpected build output: the app page must be a single self-contained file')
fs.mkdirSync(path.dirname(out), { recursive: true })
fs.writeFileSync(out, html)
console.log(`app.html ${(html.length / 1024).toFixed(0)} KB`)
