import { Component, type ReactNode } from 'react'

// 局部错误边界：某一块渲染出错时只在这一块显示错误和重试，不让整个页面白屏。
export class PanelBoundary extends Component<{ children: ReactNode; zh: boolean }, { error?: Error }> {
  state: { error?: Error } = {}
  static getDerivedStateFromError(error: Error) { return { error } }
  componentDidCatch(error: Error) { console.error('Milo panel crashed', error) }
  render() {
    if (!this.state.error) return this.props.children
    const { zh } = this.props
    return <section className="task-panel-error" role="alert">
      <b>{zh ? '这部分内容显示出错了' : 'This section failed to display'}</b>
      <code>{this.state.error.message}</code>
      <button type="button" onClick={() => this.setState({ error: undefined })}>{zh ? '重试' : 'Retry'}</button>
    </section>
  }
}
