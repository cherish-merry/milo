import { useCallback, useEffect, useState } from 'react'
import { ApiError, request } from '../api'

// 角色：名字、头像、职责一句、绑定（运行时 · 模型 · 推理强度），别的不配。
export type RoleBinding = { runtime: string; model?: string; effort?: string }
export type Role = { id: string; name: string; enabled: boolean; avatar: { glyph: string; color: string; image?: string }; job: string; binding: RoleBinding; skills_mode?: '' | 'some'; skills?: string[]; skills_off?: string[]; unavailable?: string; working?: { task_id: string; parent_id: string; name: string; status: string }[]; groups?: number }
export type GroupFolder = { id: string; name: string; path: string; device?: string }
// workspace 是旧版拉群时绑定的目录；新群不绑定，在群里添加 folders。
export type Group = { id: string; name: string; workspace?: { id?: string; name?: string; path?: string; device?: string }; folders?: GroupFolder[]; owner: RoleBinding; owner_role?: string; members: string[]; chat_task?: string; created_at: string; updated_at: string }
// skills_mode 为空是带全部技能，'some' 是只带 skills 里选中的；skills_off 是旧存法（取消勾选的名单），打开编辑页时换算成新的。
export type RoleDraft = Pick<Role, 'name' | 'avatar' | 'job' | 'binding' | 'skills_mode' | 'skills' | 'skills_off'> & { enabled?: boolean }
export type RoleSkill = { name: string; description: string; runtimes: string[] }

export const roleColors = ['c1', 'c2', 'c3', 'c4', 'c5', 'c6'] as const

const json = (method: string, body?: unknown): RequestInit => ({ method, ...(body === undefined ? {} : { body: JSON.stringify(body) }) })

export const teamAPI = {
  roles: () => request<{ roles: Role[] }>('/api/roles').then(value => value.roles || []),
  skills: () => request<{ skills: RoleSkill[] }>('/api/skills').then(value => value.skills || []),
  createRole: (role: RoleDraft) => request<{ role: Role }>('/api/roles', json('POST', role)).then(value => value.role),
  saveRole: (id: string, role: RoleDraft & { enabled: boolean }) => request<{ role: Role }>(`/api/roles/${encodeURIComponent(id)}`, json('PUT', role)).then(value => value.role),
  deleteRole: (id: string) => request<unknown>(`/api/roles/${encodeURIComponent(id)}`, json('DELETE')),
  groups: () => request<{ groups: Group[] }>('/api/groups').then(value => value.groups || []),
  // 选了已有目录时要带本机同源标记，和新建任务一样。
  createGroup: (input: { name: string; owner_role: string; members: string[] }) => request<{ group: Group }>('/api/groups', json('POST', input)).then(value => value.group),
  updateGroup: (id: string, input: { name?: string; members?: string[]; folders?: string[] }) => request<{ group: Group }>(`/api/groups/${encodeURIComponent(id)}`, { ...json('PATCH', input), headers: input.folders ? { 'X-Milo-Workspace': '1' } : {} }).then(value => value.group),
  // 群里说一句话直接开出一件任务，由这件任务的负责人拆分、派活（不经过群聊里的群主）。
  openTask: (id: string, goal: string, images: unknown[] = [], files: unknown[] = []) => request<{ task: { id: string } }>(`/api/groups/${encodeURIComponent(id)}/tasks`, { ...json('POST', { goal, images, files }), headers: { 'X-Milo-Workspace': '1' } }).then(value => value.task),
  deleteGroup: (id: string) => request<unknown>(`/api/groups/${encodeURIComponent(id)}`, json('DELETE')),
}

// 接口错误是 {"error": "..."}，取出给人看的那句。
export function teamError(error: unknown) {
  if (error instanceof ApiError) {
    try { return JSON.parse(error.message).error || error.message } catch { return error.message }
  }
  return (error as Error)?.message || String(error)
}

// 角色和群在左栏、角色页、任务页都要用：一处加载，变化时重取。
export function useTeam() {
  const [roles, setRoles] = useState<Role[]>([]), [groups, setGroups] = useState<Group[]>([]), [loaded, setLoaded] = useState(false)
  const refresh = useCallback(async () => {
    try {
      const [nextRoles, nextGroups] = await Promise.all([teamAPI.roles(), teamAPI.groups()])
      setRoles(nextRoles); setGroups(nextGroups)
    } catch { /* 旧版服务没有这两个接口：左栏照旧，只是没有群。 */ } finally { setLoaded(true) }
  }, [])
  useEffect(() => { void refresh() }, [refresh])
  return { roles, groups, loaded, refresh }
}
export type TeamController = ReturnType<typeof useTeam>
