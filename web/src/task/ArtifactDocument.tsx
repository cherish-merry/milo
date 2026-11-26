import Markdown, { type Components } from 'react-markdown'
import remarkGfm from '../remarkGfmSafe'
import remarkCjkFriendly from 'remark-cjk-friendly'
import { externalLink } from '../externalLink'

// 产物正文由 agent 生成：不加载远程图片（只显示替代文本），链接仅放行绝对 http(s) 地址并在新标签页打开。
function webURL(href?: string) { try { const url = new URL(href || ''); return ['http:', 'https:'].includes(url.protocol) ? url.href : '' } catch { return '' } }
const components: Components = { img: ({ alt }) => alt ? <span>{alt}</span> : null, a: ({ href, children }) => { const url = webURL(href); return url ? <a href={url} target="_blank" rel="noopener noreferrer" {...externalLink(url)}>{children}</a> : <span>{children}</span> } }

export function ArtifactDocument({ text, markdown }: { text: string; markdown: boolean }) {
  return markdown ? <div className="step-summary"><Markdown remarkPlugins={[remarkGfm, remarkCjkFriendly]} skipHtml components={components}>{text}</Markdown></div> : <pre>{text}</pre>
}

export const TEXT_LIMIT = 1024 * 1024

export async function boundedText(response: Response, limit = TEXT_LIMIT): Promise<string> {
  if (!response.ok) throw new Error(`HTTP ${response.status}`)
  if (Number(response.headers.get('content-length')) > limit) {
    await response.body?.cancel()
    throw new Error('too-large')
  }
  if (!response.body) throw new Error('unreadable')
  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let bytes = 0
  let text = ''
  try {
    while (true) {
      const { done, value } = await reader.read()
      if (done) break
      bytes += value.byteLength
      if (bytes > limit) throw new Error('too-large')
      text += decoder.decode(value, { stream: true })
    }
    return text + decoder.decode()
  } finally {
    await reader.cancel().catch(() => {})
    reader.releaseLock()
  }
}
