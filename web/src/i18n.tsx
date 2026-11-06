import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from 'react'

export type Locale = 'zh-CN' | 'en'
export type LocalePreference = 'auto' | Locale

type Params = Record<string, string | number>

type Dictionary = Record<string, string>

export const dictionaries: Record<Locale, Dictionary> = {
  'zh-CN': {
    "status.unknown": "未知状态",
    'workspace.diagnostics': '诊断信息', 'intervention.respond': '处理', 'intervention.collapse': '收起', 'intervention.requestDetails': '原始请求与详情', 'intervention.reviewApproval': '查看权限请求后，选择批准或拒绝。', 'intervention.reviewInput': '查看请求并填写答复。',
    'workspace.stop': '当前停止点', 'workspace.nodeDetails': '节点明细', 'workspace.state': '状态', 'workspace.updated': '更新', 'workspace.backGraph': '返回流程图', 'workspace.detail': '节点详情', 'workspace.resultTab': '结果', 'workspace.instructionsTab': '执行说明', 'workspace.artifactsTab': '产出物', 'inspector.noInstructions': '未提供执行说明。', 'nav.toggle': '展开或收起导航',
    "workspace.overview": "任务概览",
    "workspace.work": "工作区",
    "workspace.nodes": "节点",
    "workspace.artifacts": "成果",
    "workspace.pending": "待处理",
    "workspace.results": "节点结果",
    "workspace.noResults": "尚无节点结果。",
    "workspace.unfinished": "未完成范围与异常",
    "workspace.activity": "活动记录（技术轨迹）",
    "workspace.signal": "等待外部信号；当前界面仅供查看。",
    "workspace.readOnly": "只读信息；此处不提供提交操作。",
    "workspace.submitted": "答复已提交，等待服务端刷新。",
    "workspace.noPending": "没有待处理事项。",
    "workspace.list": "节点列表",
    "workspace.follow": "跟随执行中节点",
    "workspace.back": "返回节点 / 成果",
    "workspace.noGoal": "未提供任务目标",
    "workspace.viewPending": "查看待处理",
    "workspace.stale": "刷新失败，当前数据可能已过期。",
    "workspace.panels": "工作台面板",
    "workspace.resize": "调整概览宽度（左右方向键；Enter 重置）",
    "artifact.attempt": "第 {number} 次尝试",
    "artifact.empty": "空文件。",
    "artifact.error": "预览加载失败，请重试或下载文件。",
    "artifact.too-large": "文本超过 1 MiB 预览上限，请下载文件。",
    "artifact.unsupported": "不支持安全预览，请下载文件。",
    "artifact.retry": "重试",
    "artifact.downloadOnly": "仅下载",
    "artifact.removed": "该文件已不在当前文件集合中，已返回原列表。",

    'inspector.result': '执行结果', 'inspector.instructions': '执行说明（流程定义）', 'run.requirement': '本次实际需求', 'run.intent': '运行目标', 'run.inputRequirement': '需求输入', 'run.noRequirement': '未记录实际需求。',
    'status.skipped': '已跳过', 'status.not_applicable': '不适用', 'status.partially_completed': '部分完成', 'inspector.technical': '技术详情（原始记录）',
    'language.auto': '跟随系统', 'language.zh': '中文', 'language.en': 'English', 'language.label': '界面语言',
    'nav.chat': '对话', 'nav.flows': '流程', 'nav.runs': '运行', 'nav.newConversation': '新建对话', 'nav.conversations': '对话记录', 'nav.flowCatalog': '流程目录', 'nav.recentRuns': '最近运行',
    'workspace.local': '本地工作区', 'top.newConversation': '新对话', 'top.flowCatalog': '流程目录', 'top.runWorkspace': '运行工作台', 'top.projectConversation': '项目对话', 'top.discoverFlows': '发现并启动可复用流程', 'top.observeRuns': '观察进度并处理请求', 'top.working': 'Milo 正在处理…', 'action.refresh': '刷新',
    'common.loading': '正在加载工作区', 'common.required': '必填', 'common.optional': '可选', 'common.choose': '请选择…', 'common.yes': '是', 'common.no': '否', 'common.cancel': '取消', 'common.open': '打开', 'common.untitled': '未命名', 'common.now': '刚刚',
    'chat.image': '图片', 'chat.welcomeTitle': '今天想一起完成什么？', 'chat.welcomeBody': '自然地描述需求，或从“流程”和“运行”中启动、观察持久任务。', 'chat.placeholder': '给 Milo 发送消息…', 'chat.hint': 'Enter 发送 · Shift + Enter 换行', 'chat.generating': '正在生成', 'chat.interrupted': '响应已中断，对话记录仍已保存。', 'chat.retry': '重试', 'chat.streamEnded': '响应流在完成前结束。', 'chat.stopped': '响应已停止。', 'tool.working': '处理中', 'tool.done': '已完成', 'tool.error': '失败',
    'flow.catalogEyebrow': '流程目录', 'flow.catalogTitle': '选择成熟的工作方式', 'flow.catalogBody': '启动前先了解流程用途、输入和步骤。', 'flow.revision': '版本 {revision}', 'flow.stepsCount': '{count} 个步骤', 'flow.viewDetails': '查看详情', 'flow.createRun': '创建运行', 'flow.back': '返回流程目录', 'flow.ready': '可复用、可观察的工作流程。', 'flow.inputs': '所需输入', 'flow.steps': '流程步骤', 'flow.noInputs': '没有声明输入；创建运行时可补充上下文。', 'flow.agentExecution': '由 Agent 优先执行', 'flow.emptyTitle': '还没有可用流程', 'flow.emptyBody': '在对话中创建流程后，即可在这里启动。',
    'run.workspaceEyebrow': '运行工作台', 'run.workspaceTitle': '从开始到完成跟踪工作', 'run.workspaceBody': '需要你处理的运行会优先显示。', 'run.emptyTitle': '还没有运行', 'run.emptyBody': '打开一个流程并创建第一次运行。', 'run.created': '运行创建成功。', 'run.currentStep': '当前步骤', 'run.progress': '进度', 'run.graph': '流程图', 'run.timeline': '时间线', 'run.details': '步骤详情', 'run.context': '运行上下文', 'run.noContext': '未提供额外上下文。', 'run.startedAgo': '{time}前启动', 'run.id': '运行 {id}', 'run.start': '开始',
    'artifact.processFiles': '查看过程文件', 'artifact.noVerifiedDelivery': '未提供可核验的最终交付',
    'artifact.title': '步骤产物', 'artifact.preview': '预览', 'artifact.download': '下载', 'artifact.expected': '预期交付', 'artifact.actual': '实际产出文件', 'artifact.unnamed': '未命名交付物', 'artifact.noExpected': '该步骤未声明预期交付。', 'artifact.noneProduced': 'Agent 尚未产出文件。',
    'inspector.unassociated': '历史文件（未关联执行次数）', 'inspector.stage': '节点工作面板', 'inspector.now': '当前进展', 'inspector.noSummary': '尚无阶段性总结。', 'inspector.completed': 'Agent 已完成', 'inspector.blockedWhy': '为什么停在这里', 'inspector.agentCompleted': 'Agent 已完成', 'inspector.requiredAction': '需要你的操作', 'inspector.attempts': '执行记录', 'inspector.attempt': '第 {number} 次尝试',
    'graph.forward': '主流程', 'graph.rework': '失败 / 返工', 'graph.noSummary': '等待阶段总结', 'graph.actionNeeded': '需要你处理',
    'status.pending': '待开始', 'status.ready': '已就绪', 'status.running': '运行中', 'status.waiting': '等待你处理', 'status.blocked': '已阻塞', 'status.succeeded': '已完成', 'status.failed': '失败', 'status.archived': '已归档',
    'graph.dependency': '依赖', 'graph.success': '成功路径', 'graph.failure': '失败 / 返工', 'graph.selectHint': '选择节点查看详情', 'graph.empty': '没有可显示的流程节点',
    'intervention.eyebrow': '需要你处理', 'intervention.approvalTitle': '需要批准', 'intervention.inputTitle': '需要补充信息', 'intervention.fallback': '运行需要收到你的答复后才能继续。', 'intervention.details': '技术详情', 'intervention.responsePlaceholder': '请输入答复…', 'intervention.reject': '拒绝', 'intervention.approve': '批准并继续', 'intervention.submit': '提交并继续', 'intervention.submitted': '已提交答复，运行正在继续。',
    'create.eyebrow': '创建运行', 'create.subtitle': '版本 {revision} · 启动前确认目标和输入。', 'create.name': '任务名称 *', 'create.namePlaceholder': '输入任务名称', 'create.goal': '你想完成什么？', 'create.goalPlaceholder': '描述具体产出和验收标准', 'create.context': '上下文', 'create.contextPlaceholder': '仓库、约束、链接或背景信息', 'create.listPlaceholder': '使用逗号分隔多个值', 'create.start': '创建运行',
  },
  en: {
    "status.unknown": "Unknown status",
    'workspace.diagnostics': 'Diagnostics', 'intervention.respond': 'Respond', 'intervention.collapse': 'Collapse', 'intervention.requestDetails': 'Original request and details', 'intervention.reviewApproval': 'Review the permission request, then approve or reject.', 'intervention.reviewInput': 'Review the request and provide a response.',
    'workspace.stop': 'Current stopping points', 'workspace.nodeDetails': 'Node details', 'workspace.state': 'Status', 'workspace.updated': 'Updated', 'workspace.backGraph': 'Back to graph', 'workspace.detail': 'Node detail', 'workspace.resultTab': 'Result', 'workspace.instructionsTab': 'Instructions', 'workspace.artifactsTab': 'Artifacts', 'inspector.noInstructions': 'No execution instructions provided.', 'nav.toggle': 'Toggle navigation',
    "workspace.overview": "Task overview",
    "workspace.work": "Work panel",
    "workspace.nodes": "Nodes",
    "workspace.artifacts": "Artifacts",
    "workspace.pending": "Pending actions",
    "workspace.results": "Node results",
    "workspace.noResults": "No node results yet.",
    "workspace.unfinished": "Unfinished work and exceptions",
    "workspace.activity": "Activity (technical trace)",
    "workspace.signal": "Waiting for an external signal; read-only in this interface.",
    "workspace.readOnly": "Read-only information; submission is not available here.",
    "workspace.submitted": "Response submitted; awaiting server refresh.",
    "workspace.noPending": "No pending actions.",
    "workspace.list": "Node list",
    "workspace.follow": "Follow active node",
    "workspace.back": "Back to nodes / artifacts",
    "workspace.noGoal": "No task goal provided",
    "workspace.viewPending": "View pending actions",
    "workspace.stale": "Refresh failed. Displayed data may be stale.",
    "workspace.panels": "Workspace panels",
    "workspace.resize": "Resize overview (arrow keys; Enter to reset)",
    "artifact.attempt": "Attempt {number}",
    "artifact.empty": "Empty file.",
    "artifact.error": "Preview failed. Retry or download the file.",
    "artifact.too-large": "Text exceeds the 1 MiB preview limit. Download the file.",
    "artifact.unsupported": "Safe preview unavailable. Download the file.",
    "artifact.retry": "Retry",
    "artifact.downloadOnly": "Download only",
    "artifact.removed": "This file is no longer available. Returned to the original list.",

    'inspector.result': 'Result', 'inspector.instructions': 'Execution instructions (flow definition)', 'run.requirement': 'Actual request', 'run.intent': 'Run intent', 'run.inputRequirement': 'Requirement input', 'run.noRequirement': 'No actual request recorded.',
    'status.skipped': 'Skipped', 'status.not_applicable': 'Not applicable', 'status.partially_completed': 'Partially completed', 'inspector.technical': 'Technical details (raw record)',
    'language.auto': 'Use system language', 'language.zh': '中文', 'language.en': 'English', 'language.label': 'Interface language',
    'nav.chat': 'Chat', 'nav.flows': 'Flows', 'nav.runs': 'Runs', 'nav.newConversation': 'New conversation', 'nav.conversations': 'Conversations', 'nav.flowCatalog': 'Flow catalog', 'nav.recentRuns': 'Recent runs',
    'workspace.local': 'Local workspace', 'top.newConversation': 'New conversation', 'top.flowCatalog': 'Flow catalog', 'top.runWorkspace': 'Run workspace', 'top.projectConversation': 'Project conversation', 'top.discoverFlows': 'Discover and start reusable work', 'top.observeRuns': 'Observe progress and respond to requests', 'top.working': 'Milo is working…', 'action.refresh': 'Refresh',
    'common.loading': 'Loading workspace', 'common.required': 'Required', 'common.optional': 'Optional', 'common.choose': 'Choose…', 'common.yes': 'Yes', 'common.no': 'No', 'common.cancel': 'Cancel', 'common.open': 'Open', 'common.untitled': 'Untitled', 'common.now': 'now',
    'chat.image': 'Image', 'chat.welcomeTitle': 'What should we work on?', 'chat.welcomeBody': 'Chat naturally, or use Flows and Runs to start and observe durable work.', 'chat.placeholder': 'Message Milo…', 'chat.hint': 'Enter to send · Shift + Enter for a new line', 'chat.generating': 'Generating', 'chat.interrupted': 'Response interrupted. Your transcript remains saved.', 'chat.retry': 'Retry', 'chat.streamEnded': 'The response stream ended before completion.', 'chat.stopped': 'Response stopped.', 'tool.working': 'Working', 'tool.done': 'Done', 'tool.error': 'Error',
    'flow.catalogEyebrow': 'FLOW CATALOG', 'flow.catalogTitle': 'Choose a proven way to work', 'flow.catalogBody': 'Review the purpose, inputs, and steps before starting.', 'flow.revision': 'Revision {revision}', 'flow.stepsCount': '{count} steps', 'flow.viewDetails': 'View details', 'flow.createRun': 'Create run', 'flow.back': 'Flow catalog', 'flow.ready': 'A reusable, observable workflow.', 'flow.inputs': 'Required inputs', 'flow.steps': 'Steps', 'flow.noInputs': 'No declared inputs. Add context when creating the run.', 'flow.agentExecution': 'Agent-first execution', 'flow.emptyTitle': 'No flows available', 'flow.emptyBody': 'Create a flow in Chat, then return here to start it.',
    'run.workspaceEyebrow': 'RUN WORKSPACE', 'run.workspaceTitle': 'Track work from start to finish', 'run.workspaceBody': 'Requests needing input are shown first.', 'run.emptyTitle': 'No runs yet', 'run.emptyBody': 'Open a flow and create your first run.', 'run.created': 'Run created successfully.', 'run.currentStep': 'Current step', 'run.progress': 'Progress', 'run.graph': 'Graph', 'run.timeline': 'Timeline', 'run.details': 'Step details', 'run.context': 'Run context', 'run.noContext': 'No additional context provided.', 'run.startedAgo': 'Started {time} ago', 'run.id': 'Run {id}', 'run.start': 'Start',
    'artifact.processFiles': 'View process files', 'artifact.noVerifiedDelivery': 'No verifiable final deliverable provided.',
    'artifact.title': 'Step artifacts', 'artifact.preview': 'Preview', 'artifact.download': 'Download', 'artifact.expected': 'Expected deliverables', 'artifact.actual': 'Produced files', 'artifact.unnamed': 'Unnamed deliverable', 'artifact.noExpected': 'No expected deliverables declared for this step.', 'artifact.noneProduced': 'The agent has not produced files yet.',
    'inspector.unassociated': 'Historical files (attempt unknown)', 'inspector.stage': 'NODE WORK PANEL', 'inspector.now': 'Current progress', 'inspector.noSummary': 'No stage summary yet.', 'inspector.completed': 'Agent completed', 'inspector.blockedWhy': 'Why work stopped here', 'inspector.agentCompleted': 'Agent completed', 'inspector.requiredAction': 'Your required action', 'inspector.attempts': 'Attempt history', 'inspector.attempt': 'Attempt {number}',
    'graph.forward': 'Main flow', 'graph.rework': 'Failure / rework', 'graph.noSummary': 'Waiting for stage summary', 'graph.actionNeeded': 'Needs your action',
    'status.pending': 'Pending', 'status.ready': 'Ready', 'status.running': 'Running', 'status.waiting': 'Needs input', 'status.blocked': 'Blocked', 'status.succeeded': 'Succeeded', 'status.failed': 'Failed', 'status.archived': 'Archived',
    'graph.dependency': 'Dependency', 'graph.success': 'Success path', 'graph.failure': 'Failure / rework', 'graph.selectHint': 'Select a node to inspect it', 'graph.empty': 'No flow nodes to display',
    'intervention.eyebrow': 'NEEDS YOUR INPUT', 'intervention.approvalTitle': 'Approval required', 'intervention.inputTitle': 'Input required', 'intervention.fallback': 'This run needs a response before it can continue.', 'intervention.details': 'Technical details', 'intervention.responsePlaceholder': 'Type your response…', 'intervention.reject': 'Reject', 'intervention.approve': 'Approve & continue', 'intervention.submit': 'Submit & continue', 'intervention.submitted': 'Response submitted. The run is continuing.',
    'create.eyebrow': 'CREATE RUN', 'create.subtitle': 'Revision {revision} · Review the goal and inputs before starting.', 'create.name': 'Task name *', 'create.namePlaceholder': 'Enter a task name', 'create.goal': 'What do you want to accomplish?', 'create.goalPlaceholder': 'Describe the concrete outcome and acceptance criteria', 'create.context': 'Context', 'create.contextPlaceholder': 'Repository, constraints, links, or background', 'create.listPlaceholder': 'Comma-separated values', 'create.start': 'Create run',
  },
}

function systemLocale(): Locale {
  return typeof navigator !== 'undefined' && navigator.language.toLowerCase().startsWith('zh') ? 'zh-CN' : 'en'
}

interface I18nValue { locale: Locale; preference: LocalePreference; setPreference: (value: LocalePreference) => void; t: (key: string, params?: Params) => string }
const I18nContext = createContext<I18nValue | null>(null)

export function I18nProvider({ children }: { children: ReactNode }) {
  const [preference, setPreferenceState] = useState<LocalePreference>(() => {
    const saved = localStorage.getItem('milo.locale')
    return saved === 'zh-CN' || saved === 'en' || saved === 'auto' ? saved : 'zh-CN'
  })
  const [detected, setDetected] = useState(systemLocale)
  useEffect(() => {
    if (preference !== 'auto') return
    const refresh = () => setDetected(systemLocale())
    window.addEventListener('languagechange', refresh)
    return () => window.removeEventListener('languagechange', refresh)
  }, [preference])
  const locale = preference === 'auto' ? detected : preference
  useEffect(() => { document.documentElement.lang = locale }, [locale])
  const value = useMemo<I18nValue>(() => ({
    locale,
    preference,
    setPreference(value) { localStorage.setItem('milo.locale', value); setPreferenceState(value); if (value === 'auto') setDetected(systemLocale()) },
    t(key, params = {}) {
      const template = dictionaries[locale][key] ?? dictionaries.en[key] ?? key
      return template.replace(/\{(\w+)\}/g, (_, name: string) => String(params[name] ?? `{${name}}`))
    },
  }), [locale, preference])
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>
}

export function useI18n() {
  const value = useContext(I18nContext)
  if (!value) throw new Error('useI18n must be used inside I18nProvider')
  return value
}
