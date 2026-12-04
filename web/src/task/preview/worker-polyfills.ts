// pdf.js 后台线程里也要补旧内核（Chromium 113、macOS 12 WebKit）缺的 API；主页面的 polyfills.ts 管不到 worker。
/* eslint-disable @typescript-eslint/no-explicit-any */
const P = Promise as any
if (typeof P.withResolvers !== 'function') {
  P.withResolvers = function () {
    let resolve: unknown, reject: unknown
    const promise = new Promise((yes, no) => { resolve = yes; reject = no })
    return { promise, resolve, reject }
  }
}
export {}
