// 旧版 WebKit（macOS 12 自带的 Safari 15.0–15.3 内核）缺的几个 API。桌面壳声明支持 macOS 12，
// 这些方法在源码和依赖里都有用到，缺了会在第一次渲染时抛错、整页空白。只在缺失时补，不改已有实现。
// 语法层面的降级由 vite.config.ts 的 build.target 负责；这个文件必须最先导入。

/* eslint-disable @typescript-eslint/no-explicit-any */
const define = (target: any, name: string, value: unknown) => {
  if (typeof target[name] === 'function') return
  Object.defineProperty(target, name, { value, writable: true, configurable: true, enumerable: false })
}

// Array.prototype.at / String.prototype.at（Safari 15.4）
function at(this: ArrayLike<unknown> | string, index: number) {
  const length = this.length
  let position = Math.trunc(Number(index)) || 0
  if (position < 0) position += length
  if (position < 0 || position >= length) return undefined
  return (this as ArrayLike<unknown>)[position]
}
define(Array.prototype, 'at', at)
define(String.prototype, 'at', at)
for (const typed of [Int8Array, Uint8Array, Uint8ClampedArray, Int16Array, Uint16Array, Int32Array, Uint32Array, Float32Array, Float64Array]) define(typed.prototype, 'at', at)

// Object.hasOwn（Safari 15.4）：Markdown 渲染链路里的依赖直接调用它。
define(Object, 'hasOwn', (object: object, key: PropertyKey) => Object.prototype.hasOwnProperty.call(Object(object), key))

// Array.prototype.findLast / findLastIndex（Safari 15.4）
define(Array.prototype, 'findLastIndex', function (this: unknown[], predicate: (value: unknown, index: number, array: unknown[]) => unknown, thisArg?: unknown) {
  for (let index = this.length - 1; index >= 0; index--) if (predicate.call(thisArg, this[index], index, this)) return index
  return -1
})
define(Array.prototype, 'findLast', function (this: unknown[], predicate: (value: unknown, index: number, array: unknown[]) => unknown, thisArg?: unknown) {
  const index = (this as any).findLastIndex(predicate, thisArg)
  return index < 0 ? undefined : this[index]
})

// Promise.withResolvers（Chrome 119、Safari 17.4）：PDF 预览用的 pdf.js 直接调用它；手机 App 的旧内核（Chromium 113）和 macOS 12 都没有。
define(Promise, 'withResolvers', function <T>() {
  let resolve!: (value: T | PromiseLike<T>) => void, reject!: (reason?: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
})

// AbortSignal.any（Chrome 116、Safari 17.4）：pdf.js 的查看器用它合并取消信号。
if (typeof AbortSignal !== 'undefined') define(AbortSignal, 'any', (signals: AbortSignal[]) => {
  const controller = new AbortController()
  for (const signal of signals) {
    if (signal.aborted) { controller.abort(signal.reason); break }
    signal.addEventListener('abort', () => controller.abort(signal.reason), { once: true, signal: controller.signal })
  }
  return controller.signal
})

export {}
