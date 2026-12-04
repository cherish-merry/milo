// 先补 API 再加载 pdf.js 的 worker（import 按顺序执行）。
import './worker-polyfills'
import 'pdfjs-dist/legacy/build/pdf.worker.mjs'
