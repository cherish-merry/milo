// 网页预览：把页面引用的本地样式、脚本、图片、字体取来嵌进去。
// 预览框没有同源权限（见 FilePreview 的 HtmlFrame），自己取不到旁边的文件，相对地址也会落到 Milo 界面上；
// 所以由界面取回，换成 data: 地址。网络地址原样保留；取不到的保持原样，不影响页面其余部分。

const TYPES: Record<string, string> = {
  css: 'text/css', js: 'text/javascript', mjs: 'text/javascript',
  png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp', svg: 'image/svg+xml', avif: 'image/avif', ico: 'image/x-icon',
  woff: 'font/woff', woff2: 'font/woff2', ttf: 'font/ttf', otf: 'font/otf',
}
const TOTAL_LIMIT = 48 << 20

// 本地引用换成相对页面目录的路径；网络地址、data:、锚点返回空。以 / 开头的按页面所在目录当网站根目录。
export function localPath(reference: string, from = ''): string {
  const value = reference.trim()
  if (!value || value.startsWith('#') || value.startsWith('//') || /^[a-z][a-z\d+.-]*:/i.test(value)) return ''
  let path = value.replace(/[?#].*$/, '')
  try { path = decodeURIComponent(path) } catch { /* 不是合法的转义，按原文 */ }
  if (!path) return ''
  const parts: string[] = path.startsWith('/') ? [] : from.split('/').slice(0, -1)
  for (const part of path.split('/')) {
    if (!part || part === '.') continue
    if (part === '..' && parts.length && parts[parts.length - 1] !== '..') parts.pop()
    else parts.push(part)
  }
  return parts.join('/')
}

const typeOf = (path: string) => TYPES[path.toLowerCase().match(/\.([a-z\d]+)$/)?.[1] || '']

function dataURL(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(reader.result as string)
    reader.onerror = () => reject(reader.error)
    reader.readAsDataURL(blob)
  })
}

async function replaceAsync(text: string, pattern: RegExp, replace: (match: RegExpMatchArray) => Promise<string>): Promise<string> {
  const matches = [...text.matchAll(pattern)], values = await Promise.all(matches.map(replace))
  let out = '', at = 0
  matches.forEach((match, i) => { out += text.slice(at, match.index) + values[i]; at = match.index! + match[0].length })
  return out + text.slice(at)
}

export async function inlineAssets(html: string, assetURL: (path: string) => string | undefined, signal?: AbortSignal): Promise<string> {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const files = new Map<string, Promise<Blob | undefined>>()
  let total = 0, changed = false

  function load(path: string): Promise<Blob | undefined> {
    const known = files.get(path)
    if (known) return known
    const loading = (async () => {
      const url = typeOf(path) && assetURL(path)
      if (!url) return undefined
      try {
        const response = await fetch(url, { signal })
        if (!response.ok) { void response.body?.cancel(); return undefined }
        const blob = await response.blob()
        total += blob.size
        return total > TOTAL_LIMIT ? undefined : blob
      } catch { return undefined }
    })()
    files.set(path, loading)
    return loading
  }
  // chain 是正在展开的样式文件，互相 @import 时不会绕圈。
  async function inline(reference: string, from = '', chain: string[] = []): Promise<string | undefined> {
    const path = localPath(reference, from)
    if (!path || chain.includes(path)) return undefined
    const blob = await load(path)
    if (!blob) return undefined
    const type = typeOf(path)
    const body = type === 'text/css' ? await css(await blob.text(), path, [...chain, path]) : blob
    // SVG 的 #片段 留着。
    const fragment = type === 'image/svg+xml' ? reference.match(/#.*$/)?.[0] || '' : ''
    return await dataURL(new Blob([body], { type: type.startsWith('text/') ? `${type};charset=utf-8` : type })) + fragment
  }
  async function css(text: string, from = '', chain: string[] = []): Promise<string> {
    // 先换 url(...)，再换 @import "..."：反过来会在刚嵌进去的内容里再找一遍。
    const urls = await replaceAsync(text, /url\(\s*(?:"([^"]*)"|'([^']*)'|([^"')\s]+))\s*\)/gi, async match => {
      const url = await inline(match[1] ?? match[2] ?? match[3], from, chain)
      return url ? `url("${url}")` : match[0]
    })
    return replaceAsync(urls, /(@import\s+)(["'])([^"']+)\2/gi, async match => {
      const url = await inline(match[3], from, chain)
      return url ? `${match[1]}"${url}"` : match[0]
    })
  }

  const jobs: Promise<void>[] = []
  const attribute = (selector: string, name: string) => doc.querySelectorAll(selector).forEach(element => jobs.push((async () => {
    const url = await inline(element.getAttribute(name) || '')
    if (!url) return
    element.setAttribute(name, url); element.removeAttribute('integrity'); element.removeAttribute('crossorigin'); changed = true
  })()))
  attribute('link[rel~="stylesheet" i][href]', 'href')
  attribute('script[src]', 'src')
  attribute('img[src], input[type="image" i][src]', 'src')
  attribute('video[poster]', 'poster')
  attribute('svg image[href]', 'href')
  doc.querySelectorAll('img[srcset], source[srcset]').forEach(element => jobs.push((async () => {
    const before = element.getAttribute('srcset')!
    if (/\bdata:/i.test(before)) return
    const after = (await Promise.all(before.split(',').map(async item => {
      const [reference, ...size] = item.trim().split(/\s+/)
      return [await inline(reference) || reference, ...size].join(' ')
    }))).join(', ')
    if (after.includes('data:')) { element.setAttribute('srcset', after); changed = true }
  })()))
  doc.querySelectorAll('style').forEach(element => jobs.push((async () => {
    const before = element.textContent || '', after = await css(before)
    if (after !== before) { element.textContent = after; changed = true }
  })()))
  doc.querySelectorAll('[style*="url(" i]').forEach(element => jobs.push((async () => {
    const before = element.getAttribute('style')!, after = await css(before)
    if (after !== before) { element.setAttribute('style', after); changed = true }
  })()))
  await Promise.all(jobs)
  // 没有本地引用的单文件网页原样显示，不经过重新序列化。
  if (!changed) return html
  return (doc.doctype ? new XMLSerializer().serializeToString(doc.doctype) : '') + doc.documentElement.outerHTML
}
