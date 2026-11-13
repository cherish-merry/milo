import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { X } from 'lucide-react'
import { taskAPI } from './api'

export type DiffTarget = { from: string; to: string; path: string }

type DiffLine = { kind: 'add' | 'del' | 'ctx' | 'hunk' | 'meta'; text: string; old?: number; new?: number }

// 把统一格式对比拆成带行号的行；文件头（diff --git / index / --- / +++）合并成元信息行。
export function parseDiff(diff: string): DiffLine[] {
  const lines: DiffLine[] = []
  let oldLine = 0, newLine = 0, inHunk = false
  for (const text of diff.split('\n')) {
    const hunk = text.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/)
    if (hunk) { oldLine = Number(hunk[1]); newLine = Number(hunk[2]); inHunk = true; lines.push({ kind: 'hunk', text }); continue }
    if (text.startsWith('diff --git ')) inHunk = false
    if (!inHunk) { if (/^(Binary files|rename |new file|deleted file|similarity )/.test(text)) lines.push({ kind: 'meta', text }); continue }
    if (text.startsWith('+')) lines.push({ kind: 'add', text: text.slice(1), new: newLine++ })
    else if (text.startsWith('-')) lines.push({ kind: 'del', text: text.slice(1), old: oldLine++ })
    else if (text.startsWith('\\')) lines.push({ kind: 'meta', text })
    // 上下文行以空格开头；空串只出现在输出末尾的换行之后。
    else if (text !== '') lines.push({ kind: 'ctx', text: text.slice(1), old: oldLine++, new: newLine++ })
  }
  return lines
}

export function DiffViewer({ taskID, target, zh, close }: { taskID: string; target: DiffTarget; zh: boolean; close: () => void }) {
  const [state, setState] = useState<{ diff?: string; truncated?: boolean; error?: string }>({}), [retry, setRetry] = useState(0)
  useEffect(() => {
    const abort = new AbortController(); setState({})
    taskAPI.diff(taskID, target, zh ? 'zh-CN' : 'en', abort.signal).then(result => { if (!abort.signal.aborted) setState(result) })
      .catch(e => { if (!abort.signal.aborted) setState({ error: (e as Error).message }) })
    return () => abort.abort()
  }, [taskID, target, zh, retry])
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') close() }
    document.addEventListener('keydown', onKey); return () => document.removeEventListener('keydown', onKey)
  }, [close])
  const lines = state.diff === undefined ? [] : parseDiff(state.diff)
  return createPortal(<div className="task-artifact-modal-backdrop" role="presentation" onMouseDown={event => { if (event.target === event.currentTarget) close() }}>
    <section className="task-artifact-modal task-diff-modal" role="dialog" aria-modal="true" aria-label={`${zh ? '代码对比' : 'Diff'} · ${target.path}`}>
      <header><strong title={target.path}>{target.path}</strong><div><button aria-label={zh ? '关闭对比' : 'Close diff'} onClick={close}><X size={18} /></button></div></header>
      <div className="task-artifact-modal-body">
        {state.error ? <div role="alert">{state.error} <button onClick={() => setRetry(n => n + 1)}>{zh ? '重试' : 'Retry'}</button></div>
          : state.diff === undefined ? <p role="status">{zh ? '正在加载对比…' : 'Loading diff…'}</p>
          : !lines.length ? <p>{zh ? '这一段改动里该文件内容没有差异。' : 'No content differences for this file.'}</p>
          : <table className="task-diff"><tbody>{lines.map((line, index) => line.kind === 'hunk' || line.kind === 'meta'
            ? <tr key={index} className={`is-${line.kind}`}><td colSpan={3}>{line.text}</td></tr>
            : <tr key={index} className={`is-${line.kind}`}><td className="task-diff-num">{line.old ?? ''}</td><td className="task-diff-num">{line.new ?? ''}</td><td><span aria-hidden="true">{line.kind === 'add' ? '+' : line.kind === 'del' ? '−' : ' '}</span>{line.text}</td></tr>)}</tbody></table>}
        {state.truncated && <p className="muted">{zh ? '对比内容过长，只显示了前一部分。' : 'The diff is too long; only the beginning is shown.'}</p>}
      </div>
    </section>
  </div>, document.body)
}
