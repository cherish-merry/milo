import { createContext, useContext, useState, type ReactNode } from 'react'
import Markdown, { defaultUrlTransform } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { externalLink } from './externalLink'

// 正文里指向本地文件的链接（相对工作目录的路径、工作目录内的绝对路径、file://）交给这里打开：
// 任务页提供 open，点链接在本机用默认应用打开（用户 11-21：没登记成产出的文件点了要能打开）；没有提供时按普通链接处理。
export const MarkdownLinkContext = createContext<((path: string) => Promise<unknown>) | null>(null)

// localPath 把链接地址换算成本地路径：带协议头（http、mailto 等）或页内锚点的不是本地文件；file:// 取它的路径部分。
export function localPath(href?: string) {
  if (!href) return ''
  try {
    if (/^file:/i.test(href)) return decodeURIComponent(new URL(href).pathname)
    if (/^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith('#')) return ''
    return decodeURIComponent(href.replace(/[?#].*$/, ''))
  } catch { return '' }
}

function LocalLink({ href, path, children }: { href?: string; path: string; children: ReactNode }) {
  const open = useContext(MarkdownLinkContext)!
  const [state, setState] = useState<{ busy?: boolean; error?: string }>({})
  return <>
    <a href={href} className={`local-link${state.busy ? ' is-busy' : ''}`} title={path} onClick={event => {
      event.preventDefault()
      if (state.busy) return
      setState({ busy: true })
      open(path).then(() => setState({}), (e: Error) => setState({ error: e.message || 'Could not open the file' }))
    }}>{children}</a>
    {state.error && <small className="local-link-error" role="alert">{state.error}</small>}
  </>
}

/** Shared chat/document rendering: no raw HTML, remote images or unsafe URLs. */
export function MarkdownContent({ children }: { children: string }) {
  const open = useContext(MarkdownLinkContext)
  return <Markdown remarkPlugins={[remarkGfm]} skipHtml urlTransform={url => /^file:/i.test(url) ? url : defaultUrlTransform(url)} components={{ img: ({ alt }) => <span>{alt}</span>, a: ({ children, href }) => {
    const path = open ? localPath(href) : ''
    return path ? <LocalLink href={href} path={path}>{children}</LocalLink> : <a href={href} target="_blank" rel="noopener noreferrer" {...externalLink(href)}>{children}</a>
  } }}>{children}</Markdown>
}
