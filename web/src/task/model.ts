import type { ChatFile, ChatImage } from '../model'
export type ReferenceNode = { id: string; title: string; objective: string; deliverable: string; criteria: string; reference_materials?: string; depends_on?: string[]; owner?: string; requires_approval?: boolean }
// steps 是子步骤进度；origin 标记这一项是用户要的还是 Agent 自己加的（附加项）。
// delegate 是群主写的派活请求；delegation 是 Milo 对这次派活的记录（谁在做、到第几步）。
export type Delegation = { task_id: string; role: string; name: string; glyph?: string; color?: string; runtime: string; model?: string; started_at: string; finished_at?: string; state?: 'starting' | 'running' | 'waiting_user' | 'finished' | 'failed' | 'stopped' | string; steps?: { total: number; done: number }; reason?: string }
export type Milestone = { delegate?: { role: string; brief: string; inputs?: string[] }; delegation?: Delegation; result?: unknown; title?: string; name?: string; outcome?: string; acceptance?: string[]; workflow?: string; depends_on?: string[] | null; steps?: { total: number; done: number }; origin?: 'user' | 'agent' | string; reference_node_id?: string; artifact_ids?: string[]; gate?: 'user' | 'approval' | string; unapproved?: boolean; id: string; status: string; summary: string; evidence: string[] }
export type TaskCheck = { id: string; title: string; criteria?: string; owner?: 'agent' | 'user' | string; requires_approval?: boolean; workflow?: string; status: string; note?: string }
export type FlowDeliverable = { id: string; title: string; format?: string; location?: string; structure?: string; criteria?: string }
export type FlowCheck = { id: string; title: string; criteria?: string; owner?: 'agent' | 'user' | string; requires_approval?: boolean }
// 参考 Flow 出了新版本：任务仍按 current 执行，用户选择切换后才改用 latest。
export type FlowUpdate = { flow_id: string; name: string; current: string; latest: string }
export type PlanState = 'proposed' | 'ready' | 'blocked' | 'checking' | 'done'
export type QueuedMessage = { text: string; images?: ChatImage[]; files?: ChatFile[]; origin?: EventOrigin; time: string }
// topic：群聊里这条记录属于哪个任务的话题（群下任务 id）。
export type EventOrigin = { kind: string; id: string; title: string; trigger?: string; quiet?: boolean; topic?: string }
// steered：执行中送进当前这一轮的用户消息；steer_read 事件的 ref 指向 Agent 已读到的那条消息的 seq。
// 运行时自带待办里的一条（todos 事件，见 internal/runner/todos.go）；status 是 pending / in_progress / completed。
export type TaskTodo = { id?: string; text: string; status: string }
export type TaskEvent = { runtime?: string; previous_runtime?: string; model?: string; resumed?: boolean; steered?: boolean; ref?: number; origin?: EventOrigin; cost_usd?: number; node_id?: string; todos?: TaskTodo[]; diagnostic?: string; milestone_ids?: string[]; reference_node_ids?: string[]; seq: number; time: string; kind: string; text?: string; images?: ChatImage[]; files?: ChatFile[]; progress?: { Kind: string; SessionID?: string; Tool: string; ToolUseID: string; Summary: string; Detail: string; IsError: boolean; FailureClass?: string; DiagnosticHint?: string; InputEvidence?: string; ParentToolUseID?: string }; proposal?: { text: string; milestones: Milestone[]; continue?: boolean } }
export type TaskOutputVersion = { artifact_id: string; size: number; created_at: string; linked?: boolean }
export type TaskOutput = { id: string; node_id?: string; deliverable?: string; type: string; title?: string; text?: string; url?: string; path?: string; artifact_id?: string; status?: string; reason?: string; size?: number; versions?: TaskOutputVersion[] }
export type TaskArtifact = { archived?: boolean; linked?: boolean; output_id?: string; id: string; name: string; sha256: string; size: number; evidence_id: string; created_at: string }
export type Task = { group_id?: string; parent?: { group_id?: string; task_id: string; node_id: string; role: string }; mode?: 'chat'; flow_draft?: { flow_id?: string; flow_name?: string; status: 'drafting' | 'saved' | 'invalid'; error?: string; saved?: { id: string; name: string; revision: number } }; skipped_steps?: string[]; uncovered_steps?: { id: string; title: string }[]; automation?: { id: string; title: string }; checks?: TaskCheck[]; new_task?: { goal: string }; auth_required?: { provider: 'lark'; scopes?: string[] }; plan_state?: PlanState; pending_permissions?: number; pending_questions?: number; model?: string; effort?: string; context?: { used: number; window?: number }; permission_mode?: import('./PermissionModePicker').TaskPermissionMode; schedules?: { id: string; state: string }[]; outputs?: TaskOutput[]; workspace?: import('./WorkspacePicker').TaskWorkspaceDirectory; runtime?: string; session_runtime?: string; name?: string; pinned?: boolean; archived?: boolean; flow_reference?: { deliverables?: FlowDeliverable[]; checks?: FlowCheck[]; rules?: string; summary?: string; objective?: string; deliverable_description?: string; node_positions?: Record<string, { x: number; y: number }>; nodes?: ReferenceNode[]; edges?: { from: string; to: string; on: string }[]; flow_id: string; name: string; version: string; guidance: string }; artifacts?: TaskArtifact[]; id: string; goal: string; status: string; session: string; created_at: string; updated_at: string; events: TaskEvent[]; plan: Milestone[] }
// events_from / events_total / plan_revision 是增量刷新的游标：events_from 为本次记录的起点，
// events_total 是服务端口径的记录条数（为 0 表示本次结果不能用于续取），plan_revision 变化时需整份重取。
export type TaskSnapshot = { task: Task; active: boolean; queued?: QueuedMessage[]; resolved_reference?: Task['flow_reference']; flow_update?: FlowUpdate; events_from?: number; events_total?: number; plan_revision?: string; questions?: TaskQuestion[]; inbox?: InboxItem[]; topics?: Record<string, TopicMessage[]> }
// 群聊话题里的一条消息（群聊快照的 topics，键是任务 id）：群主在任务里说的、你在任务页说的、成员答你的；做好了那条带产出当附件。
export type TopicMessage = { key: string; at: string; who: 'owner' | 'member' | 'you'; role?: string; name?: string; glyph?: string; color?: string; task_id: string; text: string; results?: TaskOutput[]; artifacts?: TaskArtifact[] }
// 收件箱：等用户做的一件事（见 internal/server/team_inbox.go）。群下任务的快照带它自己成员的提问和授权；
// 群聊的快照带群下所有任务的，还有任务停了、做好了等验收。task_id 是回答或操作要发给的任务。
// via 是 'owner' 时这个问题在群主手上（群主知道就替成员答，不知道会问用户），话题里只是灰字，不是等你。
export type InboxItem = { kind: 'question' | 'permission' | 'stopped' | 'review'; via?: 'owner'; role?: string; name?: string; glyph?: string; color?: string; task_id: string; parent_id: string; parent_name: string; node?: string; since: string; revision?: string; question?: TaskQuestion; permission?: { id: string; tool: string; summary: string; reason: string; created_at: string }; reason?: string; summary?: string; delivered?: ReviewLine[]; limits?: ReviewLine[]; decided?: ReviewLine[]; results?: TaskOutput[]; artifacts?: TaskArtifact[] }
// 验收项里交代的一句；清单不止一项时带项名。
export type ReviewLine = { node?: string; text: string }
// 群下任务里派出去的一项此刻的样子（任务列表带着）：谁、到第几步、在做哪一步。
export type MemberState = { role: string; name: string; glyph?: string; color?: string; task_id: string; node: string; state: string; steps?: { total: number; done: number }; step?: string; reason?: string }
// 任务列表（摘要）里群下任务多带的字段：谁在等你、派出去的每项、这一版已验收、补充的那一句（谁在问什么、停下的原因）。
export type ListTask = Task & { waiting_members?: string[]; members?: MemberState[]; accepted_now?: boolean; note?: string }
// Agent 提出的澄清问题（见 internal/server/questions.go）：一次提问可含多道题，全部答完一起提交。
export type TaskQuestionOption = { label: string; description?: string }
export type TaskQuestionItem = { id: string; header?: string; question: string; options?: TaskQuestionOption[]; multi?: boolean; allow_other?: boolean; secret?: boolean }
// offline 表示提问那一轮已结束，回答会作为新消息发出；stale 表示之后已有新的对话。
export type TaskQuestion = { id: string; questions: TaskQuestionItem[]; created_at: string; offline?: boolean; offline_at?: string; stale?: boolean }
