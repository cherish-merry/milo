import { useEffect, useRef, useState } from 'react'
import { ApiError } from '../api'
import { taskAPI, type PermissionDecision, type TaskPermission } from './api'
import { subscribeTaskStream, taskStreamConnected } from './taskStream'

const permissionInstance = (permission: TaskPermission) => `${permission.id}:${permission.created_at}`

// 审批独立于发送消息的 busy 状态，不创建新执行，也不把自然语言解释为许可。
export function TaskPermissions({ taskID, active, zh }: { taskID: string; active: boolean; zh: boolean }) {
  const [pending, setPending] = useState<TaskPermission[]>([])
  const [error, setError] = useState('')
  const [answering, setAnswering] = useState<string[]>([])
  const inFlight = useRef(new Set<string>())
  const dismissed = useRef(new Set<string>())
  const [pollError, setPollError] = useState('')
  const mounted = useRef(false)
  const locale = zh ? 'zh-CN' : 'en'
  useEffect(() => {
    mounted.current = true
    let cancelled = false
    let timer: ReturnType<typeof setTimeout> | undefined
    const abort = new AbortController()
    let inflight = false, again = false
    // 有推送连接时待审批操作一变化就取，定时轮询放慢到 5s 兜底；没有推送时与以前一样每 750ms 取一次。
    async function poll() {
      if (inflight) { again = true; return }
      inflight = true
      if (timer) clearTimeout(timer)
      try {
        const rows = await taskAPI.permissions(taskID, locale, abort.signal)
        if (!cancelled) { setPending(rows.filter(row => !dismissed.current.has(permissionInstance(row)))); setPollError('') }
      } catch (e) {
        if (!cancelled) { setPending([]); setPollError(zh ? '无法获取待授权操作，未授予任何权限。正在重试。' : 'Unable to load pending operations. No permission granted. Retrying.') }
      } finally {
        inflight = false
        if (!cancelled && active) {
          if (again) { again = false; void poll() }
          else timer = setTimeout(poll, taskStreamConnected() ? 5000 : 750)
        }
      }
    }
    const unsubscribe = active ? subscribeTaskStream(event => {
      if (event.kind === 'resync' || event.kind === 'permissions' && event.id === taskID) void poll()
    }) : undefined
    if (active) void poll()
    else setPending([])
    return () => { cancelled = true; mounted.current = false; abort.abort(); if (timer) clearTimeout(timer); unsubscribe?.() }
  }, [taskID, locale, active, zh])
  async function answer(permission: TaskPermission, decision: PermissionDecision) {
    const instance = permissionInstance(permission)
    if (inFlight.current.has(instance)) return
    inFlight.current.add(instance)
    setAnswering([...inFlight.current]); setError('')
    try {
      await taskAPI.answerPermission(taskID, permission.id, decision, locale)
      if (mounted.current) {
        dismissed.current.add(instance)
        setPending(current => current.filter(item => permissionInstance(item) !== instance))
      }
    } catch (e) {
      if (mounted.current) {
        const expired = e instanceof ApiError && [404, 409, 410].includes(e.status)
        // 只有后端确认请求已失效才收起卡片；网络或服务错误时请求仍在等待，保留卡片供重新作答。
        setError(expired ? (zh ? '此授权请求已过期或已处理，未重复执行操作。' : 'This request expired or was already answered. No operation was repeated.') : (zh ? '授权结果未送达，请求仍在等待，可以重新选择。' : 'Your answer was not delivered. The request is still pending; choose again.'))
        if (expired) {
          dismissed.current.add(instance)
          setPending(current => current.filter(item => permissionInstance(item) !== instance))
        }
      }
    } finally {
      inFlight.current.delete(instance)
      if (mounted.current) setAnswering([...inFlight.current])
    }
  }
  return <>{pending.map(permission => { const instance = permissionInstance(permission); return <article className="task-permission-request" key={instance} aria-label={zh ? '待授权操作' : 'Permission request'}>
    <header><strong>{zh ? '操作授权 · 待确认' : 'Operation approval · Pending'}</strong><span>{permission.tool}</span></header>
    <div className="task-permission-body"><p className="task-permission-summary">{permission.summary}</p>{permission.reason && <p className="task-permission-reason">{permission.reason}</p>}</div>
    <footer className="task-permission-actions"><button className="task-permission-allow" type="button" disabled={answering.includes(instance)} onClick={() => void answer(permission, 'allow_once')}>{zh ? '仅允许这次' : 'Allow once'}</button><button className="task-permission-deny" type="button" disabled={answering.includes(instance)} onClick={() => void answer(permission, 'deny')}>{zh ? '拒绝' : 'Deny'}</button></footer>
  </article> })}{(error || pollError) && active && <p role="alert">{error || pollError}</p>}</>
}
