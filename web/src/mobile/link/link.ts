// 手机 App 和电脑之间的连接：配对码、端到端加密、选路（同网直连 / 经 Milo Cloud 中转）和加密通道上的请求。
// 协议和算法与电脑端的 internal/mobilelink、internal/hostlink 一一对应，改动时两边同步。
//
// 加密用纯 JS 的实现（@noble）：App 里的页面不是安全上下文，没有 crypto.subtle。
import { x25519 } from '@noble/curves/ed25519.js'
import { sha256 } from '@noble/hashes/sha2.js'
import { hkdf } from '@noble/hashes/hkdf.js'
import { gcm } from '@noble/ciphers/aes.js'

// 配对二维码的内容（电脑端 pairingOffer）。
export type Offer = { v: 1; name: string; key: string; endpoints: string[]; relay?: string; code: string; exp: number }
// 配对成功后手机记下的一台电脑。token 是设备凭据，只有这台手机有。
export type SavedHost = { key: string; name: string; endpoints: string[]; relay?: string; token: string; deviceId: string }
export type Via = 'direct' | 'relay'

export class LinkError extends Error {
  constructor(message: string, readonly code: 'unauthorized' | 'offline' | 'subscription' | 'expired' | 'failed') { super(message) }
}

const encoder = new TextEncoder(), decoder = new TextDecoder()
const b64 = (bytes: Uint8Array) => { let s = ''; for (const b of bytes) s += String.fromCharCode(b); return btoa(s) }
const unb64 = (text: string) => Uint8Array.from(atob(text), c => c.charCodeAt(0))
const concat = (...parts: Uint8Array[]) => { const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0)); let at = 0; for (const p of parts) { out.set(p, at); at += p.length } return out }
function random(size: number) { const bytes = new Uint8Array(size); crypto.getRandomValues(bytes); return bytes }

// parseOffer 认 milo://pair?code=… 链接，也认单独的那串码；过期或格式不对返回 null。
export function parseOffer(input: string, now = Date.now()): Offer | null {
  let code = input.trim()
  const marker = code.indexOf('code=')
  if (code.toLowerCase().startsWith('milo://pair')) { if (marker < 0) return null; code = code.slice(marker + 5) }
  try {
    const offer = JSON.parse(decoder.decode(unb64(code.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(code.length / 4) * 4, '='))))
    if (offer?.v !== 1 || typeof offer.key !== 'string' || unb64(offer.key).length !== 32 || typeof offer.code !== 'string' || !Array.isArray(offer.endpoints)) return null
    if (typeof offer.exp === 'number' && offer.exp < now) return null
    const endpoints = offer.endpoints.filter((item: unknown): item is string => typeof item === 'string' && /^wss?:\/\//.test(item)).slice(0, 8)
    const relay = typeof offer.relay === 'string' && /^wss?:\/\//.test(offer.relay) ? offer.relay : undefined
    if (!endpoints.length && !relay) return null
    return { v: 1, name: String(offer.name || ''), key: offer.key, endpoints, relay, code: offer.code, exp: Number(offer.exp) || 0 }
  } catch { return null }
}

// 每个方向一把 AES-256-GCM 密钥，随机数是从 0 递增的计数器。
class Cipher {
  private counter = 0
  constructor(private readonly key: Uint8Array) {}
  private nonce() { const nonce = new Uint8Array(12); new DataView(nonce.buffer).setUint32(8, this.counter++); return nonce }
  seal(plain: Uint8Array) { return gcm(this.key, this.nonce()).encrypt(plain) }
  open(box: Uint8Array) { return gcm(this.key, this.nonce()).decrypt(box) }
}

type Channel = { socket: WebSocket; via: Via; out: Cipher; in: Cipher }

// handshake 连上一个地址并完成密钥交换（还没认证）。只有拿着电脑私钥的一方能让后面的消息解得开。
function handshake(url: string, via: Via, hostKey: Uint8Array, timeout: number): Promise<Channel> {
  return new Promise((resolve, reject) => {
    let socket: WebSocket
    try { socket = new WebSocket(url) } catch { reject(new LinkError('', 'failed')); return }
    socket.binaryType = 'arraybuffer'
    const secret = x25519.utils.randomSecretKey(), mine = x25519.getPublicKey(secret), nonce = random(32)
    const timer = setTimeout(() => { fail(new LinkError('', 'failed')) }, timeout)
    function fail(error: LinkError) { clearTimeout(timer); socket.onopen = socket.onmessage = socket.onerror = socket.onclose = null; try { socket.close() } catch { /* 已经关了。 */ } reject(error) }
    socket.onopen = () => socket.send(JSON.stringify({ type: 'hello', v: 1, key: b64(mine), nonce: b64(nonce) }))
    socket.onerror = () => fail(new LinkError('', 'failed'))
    socket.onclose = event => fail(new LinkError('', event.code === 4404 ? 'offline' : event.code === 4402 ? 'subscription' : 'failed'))
    socket.onmessage = event => {
      try {
        const ready = JSON.parse(String(event.data))
        const hostNonce = unb64(ready.nonce)
        if (ready.type !== 'ready' || hostNonce.length !== 32) throw new Error('bad ready')
        const shared = x25519.getSharedSecret(secret, hostKey)
        const transcript = sha256(concat(hostKey, mine, nonce, hostNonce))
        const salt = sha256(concat(encoder.encode('milo-mobile/v1/salt\0'), nonce, hostNonce))
        const okm = hkdf(sha256, shared, salt, concat(encoder.encode('milo-mobile/v1/session\0'), transcript), 64)
        clearTimeout(timer)
        socket.onopen = socket.onmessage = socket.onerror = socket.onclose = null
        resolve({ socket, via, out: new Cipher(okm.slice(0, 32)), in: new Cipher(okm.slice(32, 64)) })
      } catch { fail(new LinkError('', 'failed')) }
    }
  })
}

// race 同时试所有直连地址，中转晚一点出发：同一个网络里直连总是先到，不在同一网络时不用干等直连超时。
async function race(host: { key: string; endpoints: string[]; relay?: string }): Promise<Channel> {
  const key = unb64(host.key)
  const attempts: Promise<Channel>[] = host.endpoints.map(url => handshake(url, 'direct', key, 4000))
  if (host.relay) attempts.push(new Promise<Channel>((resolve, reject) => setTimeout(() => handshake(host.relay!, 'relay', key, 12000).then(resolve, reject), host.endpoints.length ? 700 : 0)))
  if (!attempts.length) throw new LinkError('', 'failed')
  return new Promise((resolve, reject) => {
    let left = attempts.length, won = false, reason: LinkError | undefined
    for (const attempt of attempts) attempt.then(channel => {
      if (won) { try { channel.socket.close() } catch { /* 输掉的连接直接关。 */ } return }
      won = true; resolve(channel)
    }, (error: LinkError) => {
      // 「电脑不在线」「订阅到期」比笼统的连不上更值得告诉用户。
      if (!reason || error.code !== 'failed') reason = error
      if (--left === 0 && !won) reject(reason)
    })
  })
}

const FRAME = { request: 1, data: 2, end: 3, response: 4, reset: 5, ping: 6, pong: 7 } as const
const CHUNK = 32 << 10

type Stream = { head?: (value: { status: number; header: Record<string, string[]> }) => void; push: (chunk: Uint8Array) => void; finish: (error?: Error) => void }

// HostLink 是一条已经认证的加密连接；request / fetch 在上面发请求，可以同时进行多个。
export class HostLink {
  // reply 是电脑对配对或认证的回答（配对时带 token）。
  reply: { type: string; token?: string; device_id?: string; host?: { name?: string } } = { type: '' }
  onclose?: (reason: LinkError) => void
  private streams = new Map<number, Stream>()
  private next = 0
  private pending: Uint8Array = new Uint8Array(0)
  private closed = false
  private pinger?: ReturnType<typeof setInterval>
  private lastSeen = Date.now()

  private constructor(private readonly channel: Channel) {}
  get via(): Via { return this.channel.via }

  // open 选路、握手并发出第一条消息：配对（一次性配对码）或认证（设备凭据）。
  static async open(host: { key: string; endpoints: string[]; relay?: string }, first: { type: 'pair'; code: string; device: { id: string; name: string; platform: string } } | { type: 'auth'; token: string }): Promise<HostLink> {
    const channel = await race(host)
    const link = new HostLink(channel)
    const { socket } = channel
    await new Promise<void>((resolve, reject) => {
      const timer = setTimeout(() => { socket.close(); reject(new LinkError('', 'failed')) }, 10000)
      socket.onclose = event => { clearTimeout(timer); reject(new LinkError('', event.code === 4001 ? 'unauthorized' : 'failed')) }
      socket.onerror = () => { clearTimeout(timer); reject(new LinkError('', 'failed')) }
      socket.onmessage = event => {
        clearTimeout(timer)
        try {
          link.reply = JSON.parse(decoder.decode(channel.in.open(new Uint8Array(event.data as ArrayBuffer))))
          if (link.reply.type === 'error') { socket.close(); reject(new LinkError((link.reply as { message?: string }).message || '', (link.reply as { code?: string }).code === 'unauthorized' ? 'unauthorized' : 'failed')); return }
          resolve()
        } catch { socket.close(); reject(new LinkError('', 'failed')) }
      }
      socket.send(channel.out.seal(encoder.encode(JSON.stringify(first))))
    })
    link.start()
    return link
  }

  private start() {
    const { socket } = this.channel
    socket.onmessage = event => {
      this.lastSeen = Date.now()
      try { this.feed(this.channel.in.open(new Uint8Array(event.data as ArrayBuffer))) } catch { this.shut(new LinkError('', 'failed')) }
    }
    socket.onclose = event => this.shut(new LinkError('', event.code === 4001 ? 'unauthorized' : 'failed'))
    socket.onerror = () => this.shut(new LinkError('', 'failed'))
    // 电脑那边 70 秒收不到任何帧就判断断线：定时发心跳，同样用来发现对面没了。
    this.pinger = setInterval(() => {
      if (Date.now() - this.lastSeen > 70000) { this.shut(new LinkError('', 'failed')); return }
      this.send(FRAME.ping, 0)
    }, 25000)
  }

  close() { this.shut(new LinkError('', 'failed'), true) }

  private shut(reason: LinkError, quiet = false) {
    if (this.closed) return
    this.closed = true
    clearInterval(this.pinger)
    try { this.channel.socket.close() } catch { /* 已经关了。 */ }
    for (const stream of this.streams.values()) stream.finish(reason)
    this.streams.clear()
    if (!quiet) this.onclose?.(reason)
  }

  private send(kind: number, id: number, payload: Uint8Array = new Uint8Array(0)) {
    if (this.closed) return
    const frame = new Uint8Array(9 + payload.length), view = new DataView(frame.buffer)
    frame[0] = kind; view.setUint32(1, id); view.setUint32(5, payload.length); frame.set(payload, 9)
    try { this.channel.socket.send(this.channel.out.seal(frame)) } catch { this.shut(new LinkError('', 'failed')) }
  }

  // feed 把解密出来的字节按帧切开：一个帧可能跨多条消息到。
  private feed(bytes: Uint8Array) {
    this.pending = this.pending.length ? concat(this.pending, bytes) : bytes
    while (this.pending.length >= 9) {
      const view = new DataView(this.pending.buffer, this.pending.byteOffset), size = view.getUint32(5)
      if (this.pending.length < 9 + size) return
      const kind = this.pending[0], id = view.getUint32(1), payload = this.pending.slice(9, 9 + size)
      this.pending = this.pending.slice(9 + size)
      const stream = this.streams.get(id)
      if (kind === FRAME.ping) this.send(FRAME.pong, 0)
      else if (!stream) continue
      else if (kind === FRAME.response) { const head = JSON.parse(decoder.decode(payload)); stream.head?.({ status: head.status, header: head.header || {} }) }
      else if (kind === FRAME.data) stream.push(payload)
      else if (kind === FRAME.end) { this.streams.delete(id); stream.finish() }
      else if (kind === FRAME.reset) { this.streams.delete(id); stream.finish(new LinkError('', 'failed')) }
    }
  }

  // fetch 的用法和浏览器的 fetch 一样（只认路径）；回答体是流，任务变化推送这样一直不结束的回答也能读。
  fetch(path: string, init: { method?: string; headers?: Record<string, string>; body?: Uint8Array | string; signal?: AbortSignal } = {}): Promise<Response> {
    if (this.closed) return Promise.reject(new LinkError('', 'failed'))
    const id = ++this.next
    const body = typeof init.body === 'string' ? encoder.encode(init.body) : init.body
    const header: Record<string, string[]> = {}
    for (const [key, value] of Object.entries(init.headers || {})) header[key] = [value]
    // 让电脑把较大的 JSON 压缩后再发：任务列表和任务记录压完只剩一成左右，手机要解密、要收的数据都少得多。
    // 解压交给浏览器自带的 DecompressionStream；没有它的旧内核照旧收不压缩的。
    const unzip = typeof DecompressionStream === 'function' && (init.method || 'GET') === 'GET'
    if (unzip) header['Accept-Encoding'] = ['gzip']
    return new Promise<Response>((resolve, reject) => {
      let controller: ReadableStreamDefaultController<Uint8Array> | undefined, settled = false
      const cancel = () => { if (this.streams.delete(id)) this.send(FRAME.reset, id) }
      const stream: Stream = {
        push: chunk => controller?.enqueue(chunk),
        finish: error => {
          if (!settled) { settled = true; reject(error || new LinkError('', 'failed')); return }
          try { if (error) controller?.error(error); else controller?.close() } catch { /* 读的一方已经取消。 */ }
        },
      }
      stream.head = head => {
        settled = true
        const headers = new Headers()
        for (const [key, values] of Object.entries(head.header)) for (const value of values) headers.append(key, value)
        const empty = head.status === 204 || head.status === 304
        let body: ReadableStream<Uint8Array> | null = empty ? null : new ReadableStream<Uint8Array>({ start: value => { controller = value }, cancel })
        if (body && unzip && (headers.get('Content-Encoding') || '').toLowerCase() === 'gzip') {
          body = body.pipeThrough(new DecompressionStream('gzip') as unknown as TransformStream<Uint8Array, Uint8Array>)
          headers.delete('Content-Encoding'); headers.delete('Content-Length')
        }
        resolve(new Response(body, { status: head.status, headers }))
      }
      this.streams.set(id, stream)
      init.signal?.addEventListener('abort', () => { cancel(); stream.finish(new DOMException('aborted', 'AbortError')) }, { once: true })
      this.send(FRAME.request, id, encoder.encode(JSON.stringify({ method: init.method || 'GET', path, header, body: !!body })))
      if (body) {
        for (let at = 0; at < body.length; at += CHUNK) this.send(FRAME.data, id, body.subarray(at, at + CHUNK))
        this.send(FRAME.end, id)
      }
    })
  }
}
