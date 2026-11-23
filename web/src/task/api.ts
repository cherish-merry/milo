import { ApiError, request as apiRequest } from '../api'
import type { ChatFile, ChatImage } from '../model'
import type { EventOrigin, Task, TaskQuestion, TaskSnapshot } from './model'
import type { TaskPermissionMode } from './PermissionModePicker'
async function request<T>(path: string, locale: string, body?: unknown, signal?: AbortSignal, workspace = false): Promise<T> {
  return apiRequest<T>(`/api/tasks${path}`, { signal, method: body === undefined ? 'GET' : 'POST', headers: { 'Accept-Language': locale, ...(body && typeof body === 'object' && 'workspace_id' in body || workspace ? { 'X-Milo-Workspace': '1' } : {}) }, ...(body === undefined ? {} : { body: JSON.stringify(body) }) })
}
export type PermissionDecision = 'allow_once' | 'deny'
// 环节关卡：授权并执行、不执行、我已完成。
export type GateDecision = 'approve' | 'reject' | 'done'
export interface TaskPermission { id: string; tool: string; summary: string; reason: string; created_at: string }
export const taskAPI = {
  permissions: (id: string, locale: string, signal?: AbortSignal) => request<TaskPermission[]>(`/${encodeURIComponent(id)}/permissions`, locale, undefined, signal),
  answerPermission: (id: string, permissionID: string, decision: PermissionDecision, locale: string) => request<{ accepted: boolean; decision: PermissionDecision }>(`/${encodeURIComponent(id)}/permissions/${encodeURIComponent(permissionID)}/answer`, locale, { decision }),
  questions: (id: string, locale: string, signal?: AbortSignal) => request<TaskQuestion[]>(`/${encodeURIComponent(id)}/questions`, locale, undefined, signal),
  // 回答离线提问会发出一条新消息（可能开始新的一轮），返回任务快照；工作空间任务需要本机同源标记。
  answerQuestion: (id: string, questionID: string, answers: Record<string, string[]>, skipped: boolean, locale: string) => request<TaskSnapshot | { accepted: boolean; skipped: boolean }>(`/${encodeURIComponent(id)}/questions/${encodeURIComponent(questionID)}/answer`, locale, { answers, skipped }, undefined, true),
  manage: async (id: string, action: string, name: string | undefined, locale: string) => {
    try { return await request<TaskSnapshot | { deleted: boolean }>(`/${encodeURIComponent(id)}/manage`, locale, { action, name }) }
    catch (error) {
      if (!(error instanceof ApiError)) throw error
      let code = ''
      try { code = JSON.parse(error.diagnostics).code || '' } catch { /* 兼容旧服务的纯文本错误。 */ }
      const zh = locale.startsWith('zh')
      const busy = code === 'task_busy'
      const legacy = error.status === 409 && error.message.includes('Task is busy or unavailable')
      if (busy || legacy) throw new ApiError(zh
        ? (busy ? '任务正在执行或更新，暂时无法修改。请等待完成，或停止执行后重试。' : '任务正在执行或暂不可用，请等待执行结束后重试；若已结束，请刷新任务列表。')
        : (busy ? 'Task is running or being updated. Wait for it to finish, or stop execution before trying again.' : 'Task is running or unavailable. Wait for execution to finish, then refresh the task list and retry.'), error.status, error.diagnostics)
      if (code === 'task_not_found' || code === 'task_unavailable') throw new ApiError(zh
        ? (code === 'task_not_found' ? '任务已不存在，请刷新任务列表。' : '任务暂不可用，请刷新后重试。')
        : (code === 'task_not_found' ? 'Task no longer exists. Refresh the task list.' : 'Task is unavailable. Refresh and try again.'), error.status, error.diagnostics)
      throw error
    }
  },
  setFlow: (id: string, flowId: string | undefined, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'set_flow', flow_id: flowId || '' }),
  deleteWorkflow: (id: string, nodeIDs: string[], locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'delete_workflow', node_ids: nodeIDs }),
  setPermissionMode: (id: string, permissionMode: TaskPermissionMode, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'set_permission_mode', permission_mode: permissionMode }),
  // 换模型时一并带上思考强度：新模型不支持原来的档位就清空，一次请求完成，不留中间状态。
  setModel: (id: string, model: string, locale: string, effort?: string, runtime?: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'set_model', model, ...(effort !== undefined ? { effort } : {}), ...(runtime ? { runtime } : {}) }),
  setEffort: (id: string, effort: string, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'set_effort', effort }),
  // 确认计划与继续执行会启动执行，工作空间任务需要本机同源标记。
  approvePlan: (id: string, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'approve_plan' }, undefined, true),
  // 删掉交付物的一个旧版本（最新版不能删），返回任务快照。
  deleteVersion: (id: string, artifactID: string, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'delete_version', artifact_id: artifactID }),
  skipStep: (id: string, nodeID: string, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'skip_step', node_id: nodeID }),
  answerGate: (id: string, nodeID: string, decision: GateDecision, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'answer_gate', node_id: nodeID, decision }, undefined, true),
  resume: (id: string, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'resume' }, undefined, true),
  setCheck: (id: string, checkID: string, status: string, note: string, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'set_check', check_id: checkID, status, note }),
  // 群里验收通过；在群里对某个任务或成员说话（话直接送进那个任务，不经群聊的群主）。
  accept: (id: string, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'accept' }),
  relay: (chatID: string, target: string, message: string, locale: string) => request<{ delivered: boolean; target: string }>(`/${encodeURIComponent(chatID)}/relay`, locale, { target, message }, undefined, true),
  dismissNewTask: (id: string, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'dismiss_new_task' }),
  startNewTask: (id: string, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'start_new_task' }, undefined, true),
  // 沉淀为 Flow 会发起一轮执行（Agent 起草），工作空间任务需要本机同源标记。
  draftFlow: (id: string, update: boolean, locale: string) => request<TaskSnapshot>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'draft_flow', update }, undefined, true),
  saveAsFlow: (id: string, locale: string) => request<{ flow: import('../model').FlowDetail }>(`/${encodeURIComponent(id)}/manage`, locale, { action: 'save_as_flow' }),
  // 侧栏只需要摘要；旧版后端忽略该参数并返回完整列表。
  list: (locale: string, signal?: AbortSignal) => request<Task[]>('?view=summary', locale, undefined, signal),
  // sinceSeq 为已持有的记录条数，只取新增；旧版后端忽略这两个参数并返回整份任务。
  get: (id: string, locale: string, signal?: AbortSignal, sinceSeq = 0, planRevision = '') => {
    const query = sinceSeq > 0 && planRevision ? `?since_seq=${sinceSeq}&plan_revision=${encodeURIComponent(planRevision)}` : ''
    return request<TaskSnapshot>(`/${encodeURIComponent(id)}${query}`, locale, undefined, signal)
  },
  create: (goal: string, images: ChatImage[], locale: string, flowId?: string, runtime?: string, workspaceId?: string, permissionMode: TaskPermissionMode = 'auto', model?: string, files: ChatFile[] = [], device?: string, effort?: string) => request<TaskSnapshot>('', locale, { goal, images, ...(files.length ? { files } : {}), permission_mode: permissionMode, ...(workspaceId ? { workspace_id: workspaceId } : {}), ...(device ? { device } : {}), ...(runtime ? { runtime } : {}), ...(model ? { model } : {}), ...(effort ? { effort } : {}), ...(flowId ? { flow_id: flowId } : {}) }),
  // origin 标记 Milo 代用户发出的续跑指令，界面显示成系统提示。
  message: (id: string, message: string, images: ChatImage[], locale: string, workspace = false, origin?: EventOrigin, files: ChatFile[] = []) => request<{ started: boolean; queued?: boolean; steered?: boolean }>(`/${encodeURIComponent(id)}/messages`, locale, { message, images, ...(files.length ? { files } : {}), ...(origin ? { origin } : {}) }, undefined, workspace),
  // 在本机用默认应用打开产出文件，reveal 时显示所在文件夹；可执行类型只在访达/资源管理器里选中。
  openArtifact: (id: string, artifactID: string, locale: string, reveal = false) => request<{ path: string; revealed: boolean }>(`/${encodeURIComponent(id)}/artifacts/${encodeURIComponent(artifactID)}/open`, locale, { reveal }, undefined, true),
  // 某段已记录改动里一个文件的逐行对比。
  // 在本机用默认应用打开对话正文里写的一个本地路径（工作目录内的文件）。
  openPath: (id: string, path: string, locale: string, reveal = false) => request<{ path: string; revealed: boolean }>(`/${encodeURIComponent(id)}/open`, locale, { path, reveal }, undefined, true),
  stop: (id: string, locale: string) => request<unknown>(`/${encodeURIComponent(id)}/stop`, locale, {}),
}
