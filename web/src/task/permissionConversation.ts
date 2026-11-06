import type { TaskEvent } from './model'

// 只解释已有未授权事件，不从业务文本生成授权信号或执行动作。
export function permissionConversation(event: TaskEvent, events: TaskEvent[], zh: boolean): string {
  const p = event.progress!
  const input = p.InputEvidence || events.filter(item => item.seq < event.seq && item.progress?.ToolUseID === p.ToolUseID && item.progress?.Tool === p.Tool && ['tool_use', 'tool_progress'].includes(item.progress.Kind)).at(-1)?.progress?.Detail
  let operation = p.Tool || (zh ? '这项操作' : 'this operation')
  try {
    const value = JSON.parse(input || '{}')
    // 仅使用运行时已脱敏的操作描述，不把命令/参数块作为默认正文。
    if (typeof value.description === 'string' && value.description.trim()) operation = value.description.trim().slice(0, 180)
  } catch { /* 原始输入仍保留在执行记录中。 */ }
  const detail = p.Detail || ''
  const unavailable = p.DiagnosticHint?.startsWith('classifier_unavailable') || (/auto mode cannot determine/.test(detail) && /503|unavailable|timed out|timeout/i.test(detail))
  const shared = /\[Modify Shared Resources\]/i.test(detail)
  const policy = /explicit policy deny|denied by.*classifier|permission rule/i.test(detail)
  const reason = unavailable
    ? (zh ? '自动安全检查暂时不可用或超时，未能完成权限判断；这不是你拒绝了操作。' : 'The automatic safety check was unavailable or timed out; this is not a refusal from you.')
    : shared ? (zh ? '安全检查认为它会修改共享资源，当前未获许可。' : 'The safety check identified a change to shared resources that is not currently authorized.')
    : policy ? (zh ? '运行时安全策略未允许这项操作。' : 'The runtime safety policy did not permit this operation.')
    : (zh ? '运行时未允许这项操作，但没有提供可确认的具体原因。' : 'The runtime did not permit this operation and supplied no confirmed specific reason.')
  return zh ? `我准备进行「${operation}」，但这一步没有执行。${reason}` : `I was about to perform “${operation}”, but this step did not run. ${reason}`
}
