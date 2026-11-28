import { useEffect, useState } from 'react'
import { inDesktopShell, request } from '../api'
import { useConfirmation } from '../Confirmation'

// 桌面壳的更新命令（desktop/src-tauri/src/main.rs）。网页版没有外壳，不显示这一节。
interface UpdateInfo { enabled: boolean; current: string; available: boolean; version?: string | null; notes?: string | null; error?: string | null }
type Invoke = <T>(command: string, args?: Record<string, unknown>) => Promise<T>
function invoke<T>(command: string): Promise<T> {
  const internals = (window as unknown as { __TAURI_INTERNALS__?: { invoke?: Invoke } }).__TAURI_INTERNALS__
  if (!internals?.invoke) return Promise.reject(new Error('desktop shell unavailable'))
  return internals.invoke<T>(command)
}

export function AppUpdateSettings({ zh }: { zh: boolean }) {
  if (!inDesktopShell()) return null
  return <UpdateSection zh={zh} />
}

function UpdateSection({ zh }: { zh: boolean }) {
  const [info, setInfo] = useState<UpdateInfo>(), [state, setState] = useState<'checking' | 'idle' | 'installing'>('checking'), [error, setError] = useState(''), [detail, setDetail] = useState('')
  const { confirm, confirmation } = useConfirmation()
  async function check() {
    setState('checking'); setError(''); setDetail('')
    try {
      const next = await invoke<UpdateInfo>('app_update_check')
      setInfo(next)
      if (next.error) { setError(friendly(next.error, zh)); setDetail(next.error) }
    } catch (e) { setError(friendly(raw(e), zh)); setDetail(raw(e)) } finally { setState('idle') }
  }
  useEffect(() => { void check() }, [])
  async function install() {
    if (!info?.version) return
    // 更新会停掉本地服务：进行中的任务这一轮会被取消，先让用户知道。
    const running = await request<{ status?: string }[]>('/api/tasks?view=summary').then(tasks => Array.isArray(tasks) ? tasks.filter(task => task.status === 'running').length : 0).catch(() => 0)
    const message = running
      ? (zh ? `有 ${running} 个任务正在运行，更新会中断它们这一轮的执行。仍要更新到 ${info.version} 并重启吗？` : `${running} task${running === 1 ? ' is' : 's are'} running and will be interrupted. Update to ${info.version} and restart anyway?`)
      : (zh ? `下载并安装 ${info.version}，完成后 Milo 会自动重启。` : `Download and install ${info.version}? Milo restarts when it finishes.`)
    if (!await confirm(message)) return
    setState('installing'); setError(''); setDetail('')
    try { await invoke('app_update_install') } catch (e) { setError(friendly(raw(e), zh)); setDetail(raw(e)); setState('idle') }
  }
  const current = info?.current ? `${zh ? '当前版本' : 'Current version'} ${info.current}` : ''
  const status = state === 'installing' ? (zh ? '正在下载并安装，完成后自动重启…' : 'Downloading and installing; Milo restarts when done…')
    : state === 'checking' ? (zh ? '正在检查更新…' : 'Checking for updates…')
    : error ? error
    : !info ? ''
    : !info.enabled ? (zh ? '这个安装包没有开启自动更新，新版本需要手动下载安装。' : 'This build has no automatic updates; install new versions manually.')
    : info.available ? (zh ? `有新版本 ${info.version}` : `Version ${info.version} is available`)
    : (zh ? '已是最新版本' : 'You are up to date')
  return <section><h2>{zh ? '版本更新' : 'Updates'}</h2><div className="settings-card"><div className="settings-row">
    <div><strong>Milo{info?.current ? ` ${info.current}` : ''}</strong><p role={error ? 'alert' : undefined} title={error && detail ? detail : undefined}>{status || current}</p>{info?.available && info.notes && state !== 'installing' && <p>{info.notes}</p>}</div>
    <div className="settings-discovery-heading">
      {info?.available
        ? <button type="button" disabled={state !== 'idle'} onClick={() => void install()}>{zh ? '更新并重启' : 'Update and restart'}</button>
        : <button type="button" disabled={state !== 'idle' || (!!info && !info.enabled)} onClick={() => void check()}>{zh ? '检查更新' : 'Check for updates'}</button>}
    </div>
  </div></div>{confirmation}</section>
}

function raw(error: unknown) {
  return error instanceof Error ? error.message : String(error)
}

// 更新组件的原始报错是给开发者看的英文；界面上换成用户能理解、知道下一步怎么做的说明。
function friendly(text: string, zh: boolean) {
  if (/already up to date/i.test(text)) return zh ? '已是最新版本' : 'You are up to date'
  if (/signature/i.test(text)) return zh ? '下载的更新没有通过安全校验，已停止安装。请稍后再试，或到官网下载安装包。' : 'The update failed a security check and was not installed. Try again later or download it from the website.'
  if (/release json|platform .*not found|status code|404|not found/i.test(text)) return zh ? '暂时查不到新版本信息，请稍后再试。' : "Couldn't get update information right now. Please try again later."
  if (/network|dns|timed? ?out|timeout|connect|request|tls|certificate/i.test(text)) return zh ? '连不上更新服务器，请检查网络后重试。' : "Couldn't reach the update server. Check your connection and try again."
  return zh ? '更新没有成功，请稍后再试。' : 'The update did not go through. Please try again later.'
}
