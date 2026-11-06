export type RunState = 'paused' | 'reported' | 'pending' | 'ready' | 'running' | 'waiting' | 'blocked' | 'succeeded' | 'failed' | 'archived' | 'skipped' | 'not_applicable' | 'partially_completed'
export type AppView = 'chat' | 'flows' | 'runs'

export interface ToolActivity { id: string; tool: string; summary: string; detail?: string; input?: string; intent?: string; stageId?: string; status: 'running' | 'done' | 'error' }
export interface InterventionField { name: string; label: string; type?: 'text' | 'textarea' | 'select' | 'multiselect' | 'confirm'; required?: boolean; description?: string; options?: string[]; recommended?: string[]; recommendation_reason?: string }
export interface InterventionAction { id: string; label: string; style?: string }
export interface Intervention { custom_answer?: boolean; id: string; run_id: string; step_id: string; kind: string; question?: string; title?: string; reason?: string; details?: string; fields?: InterventionField[]; actions?: InterventionAction[] }
export interface Artifact { internal?: boolean; id: string; run_id?: string; step_id: string; attempt?: number; name: string; size: number; media_type: string; created_at: string; preview_url?: string; download_url?: string }
// Display labels are explicit locale metadata, never filesystem names.
export interface NodeDeliverable { id: string; paths: string[]; display_names?: Record<string, Partial<Record<'en' | 'zh-CN', string>>> }
export interface ExpectedOutput { required?: boolean; id?: string; name?: string; title?: string; description?: string; media_type?: string }
export interface StepProgress { completed?: number; total?: number; percent?: number; label?: string }
export interface ActionRequired { title?: string; reason?: string; details?: string; question?: string; instruction?: string; completed?: string; response_url?: string; kind?: string; fields?: InterventionField[]; actions?: InterventionAction[]; intervention?: Intervention; signal?: { message?: string; code?: string } }
export interface ChatImage { media_type: string; data: string }
// 对话附件：发送前用 id 引用暂存文件，入库后带相对执行目录的 path。
export interface ChatFile { id?: string; name: string; path?: string; size?: number; media_type?: string }
export interface Message { ask?: Intervention; submittedAnswer?: boolean; images?: ChatImage[]; id: string; role: 'user' | 'assistant'; content: string; created_at: string; status?: 'streaming' | 'complete' | 'error'; tools?: ToolActivity[] }
export interface RecentMetadata { pinned?: boolean; archived?: boolean; deleted?: boolean; name?: string }
export const visibleRecents = <T extends RecentMetadata>(items: T[]): T[] => items.filter(item => !item.archived && !item.deleted).sort((a,b) => Number(!!b.pinned)-Number(!!a.pinned))
export interface Conversation extends RecentMetadata { active?: boolean; error?: string; ask?: Intervention; id: string; title: string; created_at: string; updated_at: string; messages: Message[] }

export interface FlowInput { name: string; label?: string; description?: string; required?: boolean; type?: string; options?: string[] }
export interface FlowNode { requires_human_approval?: boolean; owner?: string; deliverable_description?: string; reference_materials?: string; completion_criteria?: string; template_id?: string; dependencies?: string[]; expected_outputs?: ExpectedOutput[]; id: string; name?: string; title?: string; description?: string; prompt?: string; risk?: string; x?: number; y?: number; state?: RunState; artifacts?: Artifact[]; intervention?: Intervention }
export interface FlowEdge { source: string; target: string; type?: string; label?: string }
export interface FlowSkillDependency { id: string; min_version?: string; required_by?: string[]; reason?: string }
export interface FlowCLIDependency { command: string; min_version?: string; required_by?: string[]; reason?: string }
export interface FlowDependencies { skills?: FlowSkillDependency[]; cli?: FlowCLIDependency[] }
export interface FlowSummary { objective?: string; readme?: string; dependencies?: FlowDependencies; deliverable_description?: string; id: string; name?: string; description?: string; revision: number; updated_at?: string; nodes?: FlowNode[]; edges?: FlowEdge[]; inputs?: FlowInput[]; source?: { registry: string; namespace: string; name: string; version: string; digest: string }; presentation?: { node_colors?: Record<string, string>; node_positions?: Record<string, { x: number; y: number }> } }
export interface FlowTransition { id: string; from: string; to: string; on: "success" | "failure"; max_fires: number }
export interface FlowDetail extends FlowSummary { transitions?: FlowTransition[]; intent?: string; context?: string }

export interface RunAttempt { completed_summary?: string; current_summary?: string; progress?: Array<{ seq?: number; tool?: string; tool_use_id?: string; is_error?: boolean; stage: string; summary: string; detail?: string; time?: string }>; number?: number; attempt?: number; state: RunState; started_at?: string; completed_at?: string; duration_ms?: number; result?: unknown; error?: string | { message?: string; code?: string }; artifacts?: Artifact[] }
export interface RunStep { deliverable_description?: string; reference_materials?: string; completion_criteria?: string; id: string; name?: string; title?: string; description?: string; objective?: string; risk?: string; dependencies?: string[]; state: RunState; started_at?: string; completed_at?: string; duration_ms?: number; progress?: StepProgress; current_summary?: string; completed_summary?: string; skip_reason?: string; expected_outputs?: Array<string | ExpectedOutput>; action_required?: ActionRequired; blockage_reason?: string; attempt?: number; attempts?: RunAttempt[]; result?: unknown; output?: unknown; error?: string | { message?: string; code?: string }; errorMessage?: string; artifacts?: Artifact[]; intervention?: Intervention }
export interface RunSummary extends RecentMetadata { id: string; title?: string; flow_id: string; flow_name?: string; flow_revision?: number; intent?: string; requirement?: string; inputs?: Record<string, unknown>; state: RunState; created_at?: string; updated_at: string; active_step?: string; progress?: { completed: number; total: number } }
export interface RunDetail extends RunSummary { can_start?: boolean; context?: string; inputs?: Record<string, unknown>; steps?: RunStep[] | Record<string, RunStep>; nodes?: RunStep[]; edges?: FlowEdge[]; interventions?: Intervention[]; artifacts?: Artifact[] }
export interface RunEvent { seq: number; type: string; time?: string; step_id?: string; message?: string; detail?: unknown }

export interface BootstrapPayload { conversations: Conversation[]; runs: RunSummary[]; interventions?: Intervention[]; artifacts?: Artifact[] }
export type StreamEvent =
  | { type: 'message.delta'; delta: string }
  | { type: 'message.final'; content: string }
  | { type: 'message.completed'; content?: string; ask?: Intervention }
  | { type: 'tool.started'; id: string; tool: string; summary: string }
  | { type: 'tool.progress'; id: string; tool?: string; summary?: string; detail: string }
  | { type: 'tool.completed'; id: string; tool?: string; detail?: string; is_error?: boolean }
  | { type: 'run.updated'; run: RunSummary }
  | { type: 'intervention.requested'; intervention: Intervention }
  | { type: 'artifact.created'; artifact: Artifact }
  | { type: 'error'; message: string }

export interface AppState extends BootstrapPayload { selectedConversationId: string | null; connection: 'idle' | 'streaming' | 'error'; error?: string }
export type AppAction =
  | { type: 'hydrate' | 'refreshRuns'; payload: BootstrapPayload }
  | { type: 'selectConversation'; id: string }
  | { type: 'newConversation'; conversation: Conversation }
  | { type: 'send'; conversationId: string; user: Message; assistant: Message }
  | { type: 'stream'; conversationId: string; messageId: string; event: StreamEvent }
  | { type: 'connection'; connection: AppState['connection']; error?: string }
  | { type: 'streamFinished' }
  | { type: 'recent'; kind: 'runs' | 'conversations'; id: string; patch: RecentMetadata & { title?: string } }

export const initialState: AppState = { conversations: [], runs: [], interventions: [], artifacts: [], selectedConversationId: null, connection: 'idle' }

export function runSteps(run: RunDetail | null): RunStep[] {
  if (!run) return []
  if (Array.isArray(run.steps)) return run.steps
  if (run.steps) return Object.entries(run.steps).map(([id, step]) => ({ ...step, id: step.id || id }))
  return run.nodes ?? []
}

export function interventionTitle(item: Intervention): string {
  return item.title || (item.kind === 'authorization' ? 'Approval required' : 'Input required')
}

function updateMessage(state: AppState, conversationId: string, messageId: string, update: (message: Message) => Message): AppState {
  return { ...state, conversations: state.conversations.map((c) => c.id === conversationId ? { ...c, updated_at: new Date().toISOString(), messages: c.messages.map((m) => m.id === messageId ? update(m) : m) } : c) }
}

function keepRecent<T extends RecentMetadata & { id: string; title?: string }>(incoming: T[], existing: T[]): T[] {
  return incoming.map(item => { const old = existing.find(value => value.id === item.id); if (!old) return item; const patch: RecentMetadata = {}; for (const key of ['name', 'pinned', 'archived', 'deleted'] as const) if (old[key] !== undefined) Object.assign(patch, { [key]: old[key] }); return { ...item, ...patch, ...(patch.name ? { title: patch.name } : {}) } }).concat(existing.filter(old => (old.deleted || old.archived) && !incoming.some(item => item.id === old.id)))
}
export function appReducer(state: AppState, action: AppAction): AppState {
  switch (action.type) {
    case 'recent': return { ...state, [action.kind]: state[action.kind].map(item => item.id === action.id ? { ...item, ...action.patch } : item), selectedConversationId: action.kind === 'conversations' && action.id === state.selectedConversationId && (action.patch.deleted || action.patch.archived) ? null : state.selectedConversationId }
    case 'hydrate': { const conversations = keepRecent(action.payload.conversations ?? [], state.conversations); return { ...state, ...action.payload, conversations, runs: keepRecent(action.payload.runs ?? [], state.runs), interventions: action.payload.interventions ?? [], artifacts: action.payload.artifacts ?? [], selectedConversationId: state.selectedConversationId && conversations.some((c) => c.id === state.selectedConversationId) ? state.selectedConversationId : conversations[0]?.id ?? null } }
    case 'refreshRuns': return { ...state, runs: keepRecent(action.payload.runs ?? [], state.runs), interventions: action.payload.interventions ?? [], artifacts: action.payload.artifacts ?? [] }
    case 'selectConversation': return { ...state, selectedConversationId: action.id }
    case 'newConversation': return { ...state, conversations: [action.conversation, ...state.conversations], selectedConversationId: action.conversation.id }
    case 'send': return { ...state, connection: 'streaming', error: undefined, conversations: state.conversations.map((c) => c.id === action.conversationId ? { ...c, title: c.name || (c.messages.length ? c.title : action.user.content.slice(0, 48) || 'Image / 图片'), updated_at: action.user.created_at, messages: [...c.messages, action.user, action.assistant] } : c) }
    case 'connection': return { ...state, connection: action.connection, error: action.error }
    case 'streamFinished': return { ...state, connection: state.connection === 'streaming' ? 'idle' : state.connection }
    case 'stream': {
      const e = action.event
      if (e.type === 'message.delta') return updateMessage(state, action.conversationId, action.messageId, (m) => ({ ...m, content: m.content + e.delta }))
      if (e.type === 'message.final') return updateMessage(state, action.conversationId, action.messageId, (m) => ({ ...m, content: e.content }))
      if (e.type === 'message.completed') { const next = updateMessage(state, action.conversationId, action.messageId, (m) => ({ ...m, content: e.content ?? m.content, ask: e.ask, status: 'complete' })); return { ...next, conversations: next.conversations.map(c => c.id === action.conversationId ? { ...c, ask: e.ask } : c), connection: 'idle' } }
      if (e.type === 'tool.started') return updateMessage(state, action.conversationId, action.messageId, (m) => ({ ...m, tools: [...(m.tools ?? []), { id: e.id, tool: e.tool, summary: e.summary, status: 'running' }] }))
      if (e.type === 'tool.progress' || e.type === 'tool.completed') return updateMessage(state, action.conversationId, action.messageId, (m) => ({ ...m, tools: (m.tools ?? []).map((t) => t.id === e.id ? { ...t, summary: e.type === 'tool.progress' && e.summary ? e.summary : t.summary, detail: e.detail || t.detail, status: e.type === 'tool.completed' ? (e.is_error ? 'error' : 'done') : t.status } : t) }))
      if (e.type === 'run.updated') return { ...state, runs: [...keepRecent([e.run], state.runs), ...state.runs.filter((r) => r.id !== e.run.id)] }
      if (e.type === 'intervention.requested') return { ...state, interventions: [e.intervention, ...(state.interventions ?? []).filter((i) => i.id !== e.intervention.id)] }
      if (e.type === 'artifact.created') return { ...state, artifacts: [e.artifact, ...(state.artifacts ?? []).filter((a) => a.id !== e.artifact.id)] }
      if (e.type === 'error') return { ...updateMessage(state, action.conversationId, action.messageId, (m) => ({ ...m, status: 'error' })), connection: 'error', error: e.message }
      return state
    }
  }
}
