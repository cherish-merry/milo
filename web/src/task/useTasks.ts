import { useEffect, useRef, useState } from 'react'
import type { ChatFile, ChatImage } from '../model'
import { ApiError } from '../api'
import { taskAPI, type GateDecision } from './api'
import type { Task, TaskSnapshot } from './model'
import type { TaskPermissionMode } from './PermissionModePicker'
const selectedKey = 'milo.task.selected'
// mergeSnapshot 把增量结果接到已有记录后面。本地乐观插入的消息可能超出服务端口径，
// 先按服务端条数截断再拼接；本地记录不足以衔接时丢弃增量，等下一轮整份拉取。
export function mergeSnapshot(old: TaskSnapshot | undefined, next: TaskSnapshot): TaskSnapshot {
  const from = next.events_from || 0
  if (!from || !old || old.task.id !== next.task.id) return next
  const kept = old.task.events.slice(0, from)
  if (kept.length < from) return next
  return { ...next, task: { ...next.task, events: [...kept, ...next.task.events] } }
}
export function useTasks(locale: string) {
  const [tasks, setTasks] = useState<Task[]>([]), [id, setId] = useState(() => localStorage.getItem(selectedKey) || '')
  // error 是用户操作的失败，保留到下一次操作；pollError 是后台刷新的失败，下一次刷新成功即清除。
  const [snapshot, setSnapshot] = useState<TaskSnapshot>(), [error, setError] = useState(''), [pollError, setPollError] = useState(''), [busy, setBusy] = useState(false), [loading, setLoading] = useState(true)
  const generation = useRef(0), selected = useRef(id), operation = useRef(false), mounted = useRef(true), running = useRef(false)
  running.current = !!snapshot?.active
  const latest = useRef<TaskSnapshot | undefined>(undefined)
  useEffect(() => { latest.current = snapshot }, [snapshot])
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; generation.current++ } }, [])
  function select(next: string) { generation.current++; selected.current = next; setId(next); localStorage.setItem(selectedKey, next); setSnapshot(undefined); setError(''); setPollError('') }
  function accept(value: TaskSnapshot) { setSnapshot(value); setTasks(old => [value.task, ...old.filter(t => t.id !== value.task.id)]) }
  useEffect(() => {
    const abort = new AbortController(); let timer: ReturnType<typeof setTimeout>
    // 列表与当前任务分开请求：当前任务被别处删除时列表照常刷新，并回到新建页。
    // 运行中加快到 500ms，让流式文字和步骤更跟手；后台标签页只低频拉摘要列表，
    // 任务结束的通知照常及时发出，完整任务等回到前台再拉。
    async function poll() {
      const revision = generation.current, current = () => !abort.signal.aborted && revision === generation.current
      let failure = ''
      try { const list = await taskAPI.list(locale, abort.signal); if (current() && !operation.current) setTasks(list) }
      catch (e) { failure = (e as Error).message }
      if (!document.hidden) {
        if (id) {
          // 只取新增记录：计划版本变化或服务端判定不可续取时，后端会自动退回整份下发。
          const cursor = latest.current
          const since = cursor && cursor.task.id === id ? cursor.events_total || 0 : 0
          try { const value = await taskAPI.get(id, locale, abort.signal, since, since ? cursor?.plan_revision || '' : ''); if (current() && !operation.current) setSnapshot(old => mergeSnapshot(old, value)) }
          catch (e) {
            if (current() && e instanceof ApiError && e.status === 404) { select(''); return }
            failure ||= (e as Error).message
          }
        }
        if (current()) { setPollError(failure); setLoading(false) }
      }
      if (!abort.signal.aborted) timer = setTimeout(poll, document.hidden ? 3000 : running.current ? 500 : 1000)
    }
    void poll(); return () => { abort.abort(); clearTimeout(timer) }
  }, [id, locale])
  async function send(message: string, images: ChatImage[] = [], flowId?: string, runtime?: string, workspaceId?: string, permissionMode: TaskPermissionMode = 'auto', model?: string, files: ChatFile[] = [], device?: string) {
    if (!id && !message.trim() && images.length && !files.length) { setError(locale === 'zh-CN' ? '新任务需要先写一句目标描述，图片可以一起发送。' : 'Describe the goal in a sentence to start a new task; images can be sent with it.'); return { ok: false, restoreDraft: true } }
    // 执行中也可以发：服务端把消息送进正在执行的这一轮，送不进去时排队到这一轮结束。
    if (operation.current || (!id && !message.trim() && !files.length)) return { ok: false, restoreDraft: true }
    operation.current = true; const revision = ++generation.current, target = selected.current; setBusy(true); setError('')
    let accepted = false
    try {
      if (target) {
        const result = await (snapshot?.task.workspace ? taskAPI.message(target, message, images, locale, true, undefined, files) : taskAPI.message(target, message, images, locale, false, undefined, files)); accepted = true
        // 送进这一轮的插话直接出现在对话里；排队的显示在末尾，这一轮结束后转达。
        if (mounted.current && revision === generation.current) setSnapshot(old => old && (result.queued
          ? { ...old, queued: [...(old.queued || []), { text: message, images, files, time: new Date().toISOString() }] }
          : { ...old, active: true, task: { ...old.task, status: 'running', events: [...old.task.events, { seq: (old.task.events.at(-1)?.seq || 0) + 1, time: new Date().toISOString(), kind: 'user', text: message, images, files, ...(result.steered ? { steered: true } : {}) }] } }))
      } else {
        if (model === undefined && runtime) { try { model = localStorage.getItem(`milo.task.draft.model.${runtime}`) || undefined } catch { /* Storage may be unavailable. */ } }
        // 思考强度草稿由模型选择器维护：换到不支持的模型时已清空。
        let effort: string | undefined
        if (runtime) { try { effort = localStorage.getItem(`milo.task.draft.effort.${runtime}`) || undefined } catch { /* Storage may be unavailable. */ } }
        const value = model === undefined
          ? await taskAPI.create(message, images, locale, flowId, runtime, workspaceId, permissionMode, undefined, files, device, effort)
          : await taskAPI.create(message, images, locale, flowId, runtime, workspaceId, permissionMode, model, files, device, effort)
        accepted = true
        if (mounted.current && revision === generation.current) { select(value.task.id); accept(value) }
      }
      return { ok: true }
    } catch (e) { if (mounted.current && revision === generation.current) setError((e as Error).message); return { ok: accepted, restoreDraft: !accepted } }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  // 授权等异步流程完成后继续发起它的任务；目标固定，不跟随此刻选中的任务。
  async function continueTask(target: string, message: string, notice?: string) {
    if (!target || operation.current) return false
    operation.current = true; const revision = ++generation.current; setBusy(true); setError('')
    try { await taskAPI.message(target, message, [], locale, true, notice ? { kind: 'system', id: '', title: notice } : undefined); return true }
    catch (e) { if (mounted.current && revision === generation.current && selected.current === target) setError((e as Error).message); return false }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  async function stop() {
    if (!id || operation.current) return
    operation.current = true; const revision = ++generation.current; setBusy(true)
    try { await taskAPI.stop(id, locale); const value = await taskAPI.get(id, locale); if (mounted.current && revision === generation.current) { accept(value); setError('') } }
    catch (e) { if (mounted.current && revision === generation.current) setError((e as Error).message) }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  async function manage(target: string, action: string, name?: string) {
    if (operation.current) throw new Error(locale === 'zh-CN' ? '请等待当前操作完成' : 'Please wait for the current operation')
    operation.current = true; ++generation.current; setBusy(true)
    try {
      const result = await taskAPI.manage(target, action, name, locale)
      if (!mounted.current) return
      if ('deleted' in result || action === 'archive') {
        setTasks(old => action === 'archive' ? old.map(t => t.id === target ? { ...t, archived: true } : t) : old.filter(t => t.id !== target))
        if (selected.current === target) select('')
      } else {
        setTasks(old => [result.task, ...old.filter(t => t.id !== result.task.id)])
        if (action === 'duplicate') { select(result.task.id); setSnapshot(result) }
        else if (selected.current === target) setSnapshot(result)
      }
    } finally { ++generation.current; operation.current = false; if (mounted.current) setBusy(false) }
  }
  async function setFlow(flowId?: string) {
    if (!id || operation.current || snapshot?.active) return
    operation.current = true; const revision = ++generation.current; setBusy(true); setError('')
    try {
      const value = await taskAPI.setFlow(id, flowId, locale)
      if (mounted.current && revision === generation.current) accept(value)
    } catch (e) { if (mounted.current && revision === generation.current) setError((e as Error).message) }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  async function deleteWorkflow(nodeIDs: string[]) {
    if (!id || operation.current || snapshot?.active || !nodeIDs.length) return
    operation.current = true; const revision = ++generation.current; setBusy(true); setError('')
    try {
      const value = await taskAPI.deleteWorkflow(id, nodeIDs, locale)
      if (mounted.current && revision === generation.current) accept(value)
    } catch (e) { if (mounted.current && revision === generation.current) setError((e as Error).message) }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  async function setPermissionMode(permissionMode: TaskPermissionMode) {
    if (!id || operation.current || snapshot?.active) return
    operation.current = true; const revision = ++generation.current; setBusy(true); setError('')
    try { const value = await taskAPI.setPermissionMode(id, permissionMode, locale); if (mounted.current && revision === generation.current) accept(value) }
    catch (e) { if (mounted.current && revision === generation.current) setError((e as Error).message) }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  async function setModel(model: string, effort?: string) {
    if (!id || operation.current || snapshot?.active) return
    operation.current = true; const revision = ++generation.current; setBusy(true); setError('')
    try { const value = await taskAPI.setModel(id, model, locale, effort); if (mounted.current && revision === generation.current) accept(value) }
    catch (e) { if (mounted.current && revision === generation.current) setError((e as Error).message) }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  async function setEffort(effort: string) {
    if (!id || operation.current || snapshot?.active) return
    operation.current = true; const revision = ++generation.current; setBusy(true); setError('')
    try { const value = await taskAPI.setEffort(id, effort, locale); if (mounted.current && revision === generation.current) accept(value) }
    catch (e) { if (mounted.current && revision === generation.current) setError((e as Error).message) }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  // 计划确认、继续执行、检查确认等操作都返回最新快照；失败时只提示，不改动本地状态。
  async function act(run: (target: string) => Promise<TaskSnapshot>) {
    if (!id || operation.current) return
    operation.current = true; const revision = ++generation.current; setBusy(true); setError('')
    try { const value = await run(id); if (mounted.current && revision === generation.current) accept(value) }
    catch (e) { if (mounted.current && revision === generation.current) setError((e as Error).message) }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  const approvePlan = () => act(target => taskAPI.approvePlan(target, locale))
  const resume = () => act(target => taskAPI.resume(target, locale))
  const skipStep = (nodeID: string) => act(target => taskAPI.skipStep(target, nodeID, locale))
  const answerGate = (nodeID: string, decision: GateDecision) => act(target => taskAPI.answerGate(target, nodeID, decision, locale))
  const setCheck = (checkID: string, status: string, note = '') => act(target => taskAPI.setCheck(target, checkID, status, note, locale))
  const dismissNewTask = () => act(target => taskAPI.dismissNewTask(target, locale))
  const draftFlow = (update: boolean) => act(target => taskAPI.draftFlow(target, update, locale))
  async function startNewTask() {
    if (!id || operation.current) return
    operation.current = true; ++generation.current; setBusy(true); setError('')
    try { const value = await taskAPI.startNewTask(id, locale); if (mounted.current) { select(value.task.id); accept(value) } }
    catch (e) { if (mounted.current) setError((e as Error).message) }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  async function saveAsFlow() {
    if (!id || operation.current) return undefined
    operation.current = true; setBusy(true); setError('')
    try { return (await taskAPI.saveAsFlow(id, locale)).flow }
    catch (e) { if (mounted.current) setError((e as Error).message); return undefined }
    finally { operation.current = false; if (mounted.current) setBusy(false) }
  }
  return { tasks, id, snapshot, error: error || pollError, busy, loading, select, send, continueTask, stop, manage, setFlow, setPermissionMode, setModel, setEffort, deleteWorkflow, approvePlan, resume, answerGate, skipStep, setCheck, dismissNewTask, startNewTask, saveAsFlow, draftFlow }
}
