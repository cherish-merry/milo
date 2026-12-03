import { useEffect, useState } from 'react'
import { apiObjectURL, apiTransport } from './api'

// useApiSrc 把接口地址变成能填进 <img src> 的地址：浏览器里就是原地址；手机 App 里要先经加密通道取回内容。
// 还没取到时返回空串，取失败时 failed 为真。
export function useApiSrc(url: string): { src: string; failed: boolean } {
  const direct = !apiTransport()
  const [state, setState] = useState<{ url: string; src: string; failed: boolean }>({ url, src: direct ? url : '', failed: false })
  useEffect(() => {
    if (direct || !url) { setState({ url, src: url, failed: false }); return }
    let alive = true
    setState({ url, src: '', failed: false })
    apiObjectURL(url).then(src => { if (alive) setState({ url, src, failed: false }) }, () => { if (alive) setState({ url, src: '', failed: true }) })
    return () => { alive = false }
  }, [url, direct])
  return state.url === url ? state : { src: direct ? url : '', failed: false }
}
