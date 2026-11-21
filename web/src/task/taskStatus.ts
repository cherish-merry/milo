import type { ListTask, MemberState } from './model'

// 任务此刻的状态，一句话：谁在等你、在做到哪、做好了、停了。左栏（群下和目录下的任务行）、群页头的任务板、
// 群聊里的任务卡、成员列表共用，所以一处改了到处一致。
// 七种色调：wait 等你（琥珀）、run 在做（主色呼吸）、queued 排队（主色空心）、done 做好了没验收（绿）、
// stop 停了（红）、idle 没事（灰）、new 有没看的新回复（主色实心；由任务行按未读标记叠上去，这里不产生）。
export type TaskTone = 'wait' | 'run' | 'queued' | 'done' | 'stop' | 'idle' | 'new'
export type TaskOwner = { name: string; glyph?: string; color?: string }
export type TaskStatus = { text: string; tone: TaskTone; who?: TaskOwner }

const memberLine = (member: MemberState, zh: boolean) => [member.name, member.steps ? `${member.steps.done}/${member.steps.total}` : '', member.step ? (zh ? `在${member.step}` : member.step) : ''].filter(Boolean).join(' ')
// 同一个成员同时做几项时按人合并成“D 2 项”，不写成“D · D”（多任务实跑 11-21）。
const memberLines = (members: MemberState[], zh: boolean) => {
  const byName = new Map<string, MemberState[]>()
  for (const member of members) byName.set(member.name, [...(byName.get(member.name) || []), member])
  return [...byName.values()].map(group => group.length > 1 ? (zh ? `${group[0].name} ${group.length} 项` : `${group[0].name} ×${group.length}`) : memberLine(group[0], zh))
}
// 补充那一句去掉“谁问：”的前缀，和前面的“谁在等你”接上。
const noteBody = (note: string | undefined) => (note || '').replace(/^[^：:]{1,12}(问|要允许)[：:]/, '')

export function taskStatus(task: ListTask, zh: boolean, owner?: TaskOwner): TaskStatus {
  const plan = task.plan || [], done = plan.filter(node => ['completed', 'reported', 'not_applicable'].includes(node.status || '')).length
  const members = task.members || []
  const running = members.filter(member => member.state === 'running' || member.state === 'starting')
  const broken = members.filter(member => member.state === 'failed' || member.state === 'stopped')
  const join = (parts: string[]) => parts.filter(Boolean).join(' · ')
  if (task.waiting_members?.length) {
    const who = members.find(member => member.state === 'waiting_user' || task.waiting_members!.includes(member.name))
    return { text: join([zh ? `${task.waiting_members.join('、')}在等你` : `${task.waiting_members.join(', ')} needs you`, noteBody(task.note)]), tone: 'wait', who: who ? { name: who.name, glyph: who.glyph, color: who.color } : undefined }
  }
  if ((task.pending_questions || 0) + (task.pending_permissions || 0) > 0) return { text: join([owner ? (zh ? `${owner.name}在等你` : `${owner.name} needs you`) : (zh ? '等你' : 'Needs you'), noteBody(task.note)]), tone: 'wait', who: owner }
  if (task.plan_state === 'blocked') return { text: join([zh ? '停了 · 等你定' : 'Stopped · your call', task.note || '']), tone: 'wait', who: owner }
  if (task.plan_state === 'proposed') return { text: zh ? '等你确认清单' : 'Confirm the list', tone: 'wait', who: owner }
  if (task.status === 'failed' || task.status === 'interrupted') return { text: join([zh ? '停了' : 'Stopped', task.note || '']), tone: 'stop', who: broken[0] ? { name: broken[0].name, glyph: broken[0].glyph, color: broken[0].color } : owner }
  if (running.length) return { text: join([zh ? '在做' : 'Working', ...memberLines(running, zh)]), tone: 'run', who: { name: running[0].name, glyph: running[0].glyph, color: running[0].color } }
  if (task.status === 'queued') return { text: zh ? '排队中' : 'Queued', tone: 'queued', who: owner }
  if (task.status === 'running') return { text: join([zh ? '在做' : 'Working', owner ? `${owner.name}${plan.length ? ` ${done}/${plan.length}` : ''}` : (plan.length ? `${done}/${plan.length}` : '')]), tone: 'run', who: owner }
  // 做好了：带结果数；验收过的（accepted_now）不需要你做任何事，退成灰的。
  if (task.plan_state === 'done') { const outputs = (task.outputs || []).filter(output => output.status !== 'missing').length; return { text: outputs ? (zh ? `做好了 · 结果 ${outputs}` : `Done · ${outputs} results`) : (zh ? '做好了' : 'Done'), tone: task.accepted_now ? 'idle' : 'done' } }
  if (task.plan_state === 'checking') return { text: zh ? '交付检查中' : 'Checking delivery', tone: 'run', who: owner }
  if (broken.length) return { text: join([zh ? `${broken[0].name}停了` : `${broken[0].name} stopped`, broken[0].reason || '']), tone: 'stop', who: { name: broken[0].name, glyph: broken[0].glyph, color: broken[0].color } }
  if (plan.length) return { text: zh ? `停在 ${done}/${plan.length} · 没人在做` : `Paused at ${done}/${plan.length}`, tone: 'idle', who: owner }
  // 没有清单的对话任务没有状态可说，退回最近一条完整消息。
  const excerpt = taskPreview(task, firstLine(task.name || task.goal))
  return { text: excerpt || (zh ? '还没开始' : 'Not started'), tone: 'idle' }
}

// 最近一条完整消息的摘录；模型增量片段不是完整句子，不拿来当摘录。
export function taskPreview(task: Pick<ListTask, 'events' | 'goal'>, title: string) {
  for (let index = (task.events?.length || 0) - 1; index >= 0; index--) {
    const event = task.events[index]
    const text = summarize(event.origin?.kind === 'system' ? event.origin.title : event.text || '')
    if (text) return text
  }
  const goal = summarize(task.goal)
  return goal === title ? '' : goal
}

export function firstLine(value: string) { return (value || '').split('\n').map(line => line.trim()).find(line => line) || '' }

function summarize(value: string) {
  return value.replace(/```[\s\S]*?```/g, ' ').replace(/[#>*_`]/g, '').replace(/\s+/g, ' ').trim().slice(0, 160)
}
