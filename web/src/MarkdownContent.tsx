import { createContext, useContext, useState, type ReactNode } from 'react'
import Markdown, { defaultUrlTransform } from 'react-markdown'
import remarkGfm from './remarkGfmSafe'
// 标准 Markdown 里「**标题：**正文」这种结束星号前是中文标点、后面紧跟文字的写法不算加粗，星号会原样露出；这个插件按中日韩文本放宽规则。
import remarkCjkFriendly from 'remark-cjk-friendly'
import { externalLink } from './externalLink'

// 正文里指向本地文件的链接（相对工作目录的路径、工作目录内的绝对路径、file://）交给这里打开：
// 任务页提供 open，点链接在本机用默认应用打开（用户 11-21：没登记成产出的文件点了要能打开）；没有提供时按普通链接处理。
export const MarkdownLinkContext = createContext<((path: string) => Promise<unknown>) | null>(null)

// 成果模式下已登记的产出由成果区给唯一入口（用户 11-23：对话里再给一个点击入口、再报一遍路径，像运行时不知道 Milo 有成果区）。
// 任务对话提供判断：链接或行内代码指向已登记产出时只显示它的标题文字，不再是可点的入口、也不露路径；成果区自己不提供，照常可点。
export const RegisteredOutputContext = createContext<((href: string) => string) | null>(null)

// registeredOutputMatcher 按产出的路径（相对工作目录，或只写文件名）和地址找到被指向的已登记产出，返回它的标题；不是就返回空串。
export function registeredOutputMatcher(outputs: { id: string; type: string; title?: string; path?: string; url?: string; status?: string }[] | undefined, workspace?: string) {
  const norm = (value: string) => value.trim().replace(/\\/g, '/').replace(/^\.\//, '').replace(/\/+$/, '')
  const root = workspace ? norm(workspace) + '/' : ''
  const paths = new Map<string, string>(), urls = new Map<string, string>(), names = new Map<string, string | null>()
  for (const output of outputs || []) {
    if (output.status === 'invalid') continue
    const title = output.title?.trim() || output.id
    if (output.path) {
      const path = norm(output.path), name = path.split('/').pop() || ''
      paths.set(path, title)
      // 只写文件名也算指向它；两个产出同名就不按文件名认。
      if (name.includes('.')) names.set(name, names.has(name) ? null : title)
    }
    if (output.url) urls.set(norm(output.url), title)
  }
  if (!paths.size && !urls.size) return null
  return (href: string) => {
    const url = urls.get(norm(href))
    if (url) return url
    let path = norm(localPath(href))
    if (!path) return ''
    if (root && path.startsWith(root)) path = path.slice(root.length)
    return paths.get(path) || (!path.includes('/') && names.get(path)) || ''
  }
}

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
  const open = useContext(MarkdownLinkContext), registered = useContext(RegisteredOutputContext)
  return <Markdown remarkPlugins={[remarkGfm, remarkCjkFriendly]} skipHtml urlTransform={url => /^file:/i.test(url) ? url : defaultUrlTransform(url)} components={{ img: ({ alt }) => <span>{alt}</span>, code: ({ children, className }) => {
    // 行内代码写的是已登记产出的路径或文件名：换成它的标题，入口在成果里。
    const value = typeof children === 'string' && !className && !/\s/.test(children.trim()) ? children : ''
    const title = value && registered ? registered(value) : ''
    return title ? <span className="registered-output-ref">「{title}」</span> : <code className={className}>{children}</code>
  }, a: ({ children, href }) => {
    if (href && registered?.(href)) return <span className="registered-output-ref">{children}</span>

    const path = open ? localPath(href) : ''
    return path ? <LocalLink href={href} path={path}>{children}</LocalLink> : <a href={href} target="_blank" rel="noopener noreferrer" {...externalLink(href)}>{children}</a>
  } }}>{children}</Markdown>
}
