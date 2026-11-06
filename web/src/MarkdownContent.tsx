import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'

/** Shared chat/document rendering: no raw HTML, remote images or unsafe URLs. */
export function MarkdownContent({ children }: { children: string }) {
  return <Markdown remarkPlugins={[remarkGfm]} skipHtml components={{ img: ({ alt }) => <span>{alt}</span>, a: ({ children, href }) => <a href={href} target="_blank" rel="noopener noreferrer">{children}</a> }}>{children}</Markdown>
}
