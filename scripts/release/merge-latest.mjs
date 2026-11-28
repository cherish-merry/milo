#!/usr/bin/env node
// 把各平台打包生成的更新描述（darwin-aarch64.json、windows-x86_64.json …）合并成一个 latest.json，
// 格式是 Tauri 更新组件的静态清单：{ version, notes, pub_date, platforms: { "<os>-<arch>": { url, signature } } }。
// 客户端先读 latest.json；分平台文件仍要一起发布，给只认分平台文件的旧版本（0.2.0）用。
//
// 用法：node scripts/release/merge-latest.mjs <目录> [--expect darwin-aarch64,darwin-x86_64,windows-x86_64] [--require-files]
//   读取 <目录> 下所有 <os>-<arch>.json，写出 <目录>/latest.json。
//   --expect 列出必须齐全的平台：缺任何一个、版本号不一致或签名为空时退出码非 0，发版流程就此停下。
//   --require-files 还要求每个平台下载地址指向的文件就在 <目录> 里（它们会一起上传到 Release）。
import { existsSync, readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const args = process.argv.slice(2)
const dir = args[0]
if (!dir) {
  console.error('用法：node scripts/release/merge-latest.mjs <目录> [--expect 平台,平台]')
  process.exit(2)
}
const expectAt = args.indexOf('--expect')
const requireFiles = args.includes('--require-files')
const expected = expectAt >= 0 ? (args[expectAt + 1] || '').split(',').map(s => s.trim()).filter(Boolean) : []

const platformFile = /^(darwin|windows|linux)-(aarch64|x86_64|armv7|i686)\.json$/
const files = readdirSync(dir).filter(name => platformFile.test(name)).sort()
if (!files.length) {
  console.error(`${dir} 里没有 <os>-<arch>.json 更新描述`)
  process.exit(1)
}

const platforms = {}
let version = '', notes = '', pubDate = ''
for (const name of files) {
  const entry = JSON.parse(readFileSync(join(dir, name), 'utf8'))
  const platform = name.replace(/\.json$/, '')
  if (!entry.version || !entry.url || !entry.signature) {
    console.error(`${name} 缺少 version、url 或 signature`)
    process.exit(1)
  }
  if (version && entry.version !== version) {
    console.error(`版本号不一致：${name} 是 ${entry.version}，其他平台是 ${version}`)
    process.exit(1)
  }
  version = entry.version
  notes = notes || entry.notes || ''
  if (!pubDate || entry.pub_date > pubDate) pubDate = entry.pub_date
  platforms[platform] = { url: entry.url, signature: entry.signature }
}

const missing = expected.filter(p => !platforms[p])
if (missing.length) {
  console.error(`缺少平台：${missing.join('、')}`)
  process.exit(1)
}

if (requireFiles) {
  for (const [platform, entry] of Object.entries(platforms)) {
    const name = decodeURIComponent(new URL(entry.url).pathname.split('/').pop())
    if (!existsSync(join(dir, name))) {
      console.error(`${platform} 指向的 ${name} 不在 ${dir} 里`)
      process.exit(1)
    }
  }
}

const latest = { version, notes, pub_date: pubDate || new Date().toISOString(), platforms }
writeFileSync(join(dir, 'latest.json'), JSON.stringify(latest, null, 2) + '\n')
console.log(`latest.json：${version}，平台 ${Object.keys(platforms).join('、')}`)
