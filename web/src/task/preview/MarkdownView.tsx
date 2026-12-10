// Markdown 预览：插件组合照 Orca 的 markdown-preview-plugins（GFM、数学公式、front matter、内嵌 HTML 先净化再展开、代码高亮、标题锚点），
// mermaid 代码块按需加载后画成图。净化规则和 mermaid 的安全设置移植自 Orca（MIT，见 ./ORCA-LICENSE.txt）：
// src/renderer/src/components/editor/markdown-preview/render-tree/markdown-preview-plugins.ts、diagrams/mermaid-config.ts、diagrams/mermaid-sanitize.ts。
import { useEffect, useMemo, useRef, useState } from 'react'
import Markdown, { type Components, type Options } from 'react-markdown'
import remarkGfm from '../../remarkGfmSafe'
import remarkCjkFriendly from 'remark-cjk-friendly'
import remarkFrontmatter from 'remark-frontmatter'
import remarkMath from 'remark-math'
import rehypeRaw from 'rehype-raw'
import rehypeSanitize, { defaultSchema } from 'rehype-sanitize'
import rehypeSlug from 'rehype-slug'
import rehypeHighlight from 'rehype-highlight'
import rehypeKatex from 'rehype-katex'
import DOMPurify, { type Config } from 'dompurify'
import type mermaidNamespace from 'mermaid'
import 'katex/dist/katex.min.css'
import { externalLink } from '../../externalLink'
import { useApiSrc } from '../../apiMedia'

const sanitizeSchema = {
  ...defaultSchema,
  clobberPrefix: 'user-content-',
  tagNames: [...(defaultSchema.tagNames ?? []), 'details', 'summary', 'kbd', 'sub', 'sup', 'ins'],
  attributes: {
    ...defaultSchema.attributes,
    '*': [...(defaultSchema.attributes?.['*'] ?? []), 'id'],
    a: [...(defaultSchema.attributes?.a ?? []), 'href', 'title'],
    code: [...(defaultSchema.attributes?.code ?? []), ['className', /^language-[\w-]+$/, 'math-inline', 'math-display']],
    div: [...(defaultSchema.attributes?.div ?? []), ['className', /^language-[\w-]+$/], 'align'],
    details: [...(defaultSchema.attributes?.details ?? []), 'open'],
    img: [...(defaultSchema.attributes?.img ?? []), 'src', 'alt', 'title', 'width', 'height'],
    input: [...(defaultSchema.attributes?.input ?? []), 'type', 'checked', 'disabled'],
    pre: [...(defaultSchema.attributes?.pre ?? []), ['className', /^language-[\w-]+$/]],
    span: [...(defaultSchema.attributes?.span ?? []), ['className', /^hljs(?:-[\w-]+)?$/]],
    td: [...(defaultSchema.attributes?.td ?? []), 'align'],
    th: [...(defaultSchema.attributes?.th ?? []), 'align'],
  },
}
// 先净化内嵌 HTML，再展开公式和代码高亮（顺序同 Orca）。
const remarkPlugins: Options['remarkPlugins'] = [remarkGfm, remarkCjkFriendly, remarkFrontmatter, remarkMath]
const rehypePlugins: Options['rehypePlugins'] = [rehypeRaw, [rehypeSanitize, sanitizeSchema], rehypeSlug, [rehypeHighlight, { detect: false, ignoreMissing: true }], rehypeKatex]

// ---------- mermaid ----------
type MermaidApi = typeof mermaidNamespace
let mermaidModule: Promise<MermaidApi> | null = null
function loadMermaid() {
  if (!mermaidModule) mermaidModule = import('mermaid').then(module => { const api = module.default; api.initialize({ startOnLoad: false, securityLevel: 'strict', suppressErrorRendering: true, theme: 'default', htmlLabels: true }); return api })
  return mermaidModule
}
// mermaid 的全局状态不能并发渲染，排队一个个来。
let queue: Promise<void> = Promise.resolve()
let sequence = 0
const svgSanitize: Config = {
  USE_PROFILES: { html: true, svg: true, mathMl: true },
  FORBID_TAGS: ['form', 'input', 'button', 'select', 'textarea', 'datalist', 'option', 'optgroup', 'fieldset', 'legend', 'label', 'output'],
  ADD_TAGS: ['foreignobject'], ADD_ATTR: ['dominant-baseline'], HTML_INTEGRATION_POINTS: { foreignobject: true },
}
function Mermaid({ source, zh }: { source: string; zh: boolean }) {
  const [state, setState] = useState<{ svg?: string; error?: string }>({})
  useEffect(() => {
    let alive = true
    const run = async () => {
      try {
        const api = await loadMermaid()
        const { svg } = await api.render(`miloMermaid${++sequence}`, source)
        if (alive) setState({ svg: DOMPurify.sanitize(svg, svgSanitize) as string })
      } catch (e) { if (alive) setState({ error: (e as Error).message || 'error' }) }
    }
    queue = queue.then(run, run)
    return () => { alive = false }
  }, [source])
  if (state.svg) return <div className="fp-mermaid" dangerouslySetInnerHTML={{ __html: state.svg }} />
  return <div className="fp-mermaid is-source">{state.error && <p role="alert">{zh ? '流程图画不出来，按原文显示：' : 'Could not draw the diagram, showing the source: '}{state.error}</p>}<pre><code>{source}</code></pre></div>
}

function webURL(href?: string) { try { const url = new URL(href || ''); return ['http:', 'https:', 'mailto:'].includes(url.protocol) ? url.href : '' } catch { return '' } }

// 文档旁边的本地图片（相对路径或本机绝对路径）：由调用方换成接口地址取回；取不到就退回替代文本。
function LocalImage({ url, alt }: { url: string; alt?: string }) {
  const [broken, setBroken] = useState(false)
  const loaded = useApiSrc(url)
  if (broken || loaded.failed) return alt ? <span className="fp-md-img-alt">{alt}</span> : null
  if (!loaded.src) return <span className="fp-md-img-alt">{alt || ''}</span>
  return <img className="fp-md-img" src={loaded.src} alt={alt || ''} loading="lazy" onError={() => setBroken(true)} />
}
// 本地图片地址：有协议（http、data 等）、协议相对（//）或页内锚点的都不算，交给替代文本处理。
export function localImagePath(src?: string) {
  const raw = (src || '').trim()
  if (!raw || raw.startsWith('#') || raw.startsWith('//') || /^[a-z][a-z\d+.-]*:/i.test(raw) && !/^[a-z]:[\\/]/i.test(raw)) return ''
  const bare = raw.split(/[?#]/)[0]
  try { return decodeURIComponent(bare) } catch { return bare }
}

export function MarkdownView({ text, zh, imageURL }: { text: string; zh: boolean; imageURL?: (path: string) => string | undefined }) {
  // 产物正文由 Agent 生成：不加载远程图片（只显示替代文本），文档旁边的本地图片经任务文件接口取回；
  // 链接只放行 http(s)/邮件并在外部打开，页内锚点照常跳。
  // 渲染器要保持同一份：任务刷新时外层会重渲染，换了渲染器图片和流程图就会整块重建、闪一下。
  const resolve = useRef(imageURL); resolve.current = imageURL
  const components = useMemo<Components>(() => ({
    img: ({ src, alt }) => {
      const path = resolve.current && localImagePath(typeof src === 'string' ? src : '')
      const url = path ? resolve.current?.(path) : undefined
      return url ? <LocalImage url={url} alt={alt} /> : alt ? <span className="fp-md-img-alt">{alt}</span> : null
    },
    a: ({ href, children }) => {
      if (href?.startsWith('#')) return <a href={href} onClick={event => { event.preventDefault(); document.getElementById(`user-content-${href.slice(1)}`)?.scrollIntoView({ block: 'start' }) || document.getElementById(href.slice(1))?.scrollIntoView({ block: 'start' }) }}>{children}</a>
      const url = webURL(href); return url ? <a href={url} target="_blank" rel="noopener noreferrer" {...externalLink(url)}>{children}</a> : <span>{children}</span>
    },
    pre: ({ node, children }) => {
      const code = node?.children?.[0] as { tagName?: string; properties?: { className?: unknown }; children?: { value?: string }[] } | undefined
      const classes = code?.tagName === 'code' ? ([] as unknown[]).concat(code.properties?.className ?? []).map(String) : []
      if (classes.includes('language-mermaid')) return <Mermaid source={(code?.children || []).map(child => child.value || '').join('')} zh={zh} />
      return <pre>{children}</pre>
    },
  }), [zh])
  if (!text.trim()) return <p className="fp-empty">{zh ? '文档是空的。' : 'This document is empty.'}</p>
  return <div className="fp-markdown"><Markdown remarkPlugins={remarkPlugins} rehypePlugins={rehypePlugins} components={components}>{text}</Markdown></div>
}
