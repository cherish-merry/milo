// 成员（或任务）要授权时给用户看的一句人话：命令原文留在 detail 里按需展开（用户 11-21：D 要求授权时不友好，整段 python 堆在 @你 那行）。
export type PermissionText = { headline: string; detail: string }

const home = (path: string) => path.replace(/^\/(?:Users|home)\/[^/]+/, '~')
const shortPath = (path: string) => {
  const clean = home(path.replace(/["'`]/g, ''))
  if (clean.length <= 48) return clean
  const parts = clean.split('/')
  const base = parts.pop() || ''
  return `${parts.slice(0, 2).join('/')}/…/${base}`
}
const firstPath = (text: string) => /((?:~|\/)[^\s"'`;|&)<>]+)/.exec(text)?.[1]

export function describePermission(tool: string, summary: string, zh: boolean): PermissionText {
  const raw = (summary || '').trim()
  const oneLine = raw.replace(/\s+/g, ' ')
  const path = firstPath(raw)
  const where = path ? shortPath(path) : ''
  switch ((tool || '').toLowerCase()) {
    case 'write': return { headline: zh ? `要写文件 ${where || oneLine}` : `Write file ${where || oneLine}`, detail: raw }
    case 'edit': case 'multiedit': return { headline: zh ? `要改文件 ${where || oneLine}` : `Edit file ${where || oneLine}`, detail: raw }
    case 'read': return { headline: zh ? `要读文件 ${where || oneLine}` : `Read file ${where || oneLine}`, detail: raw }
    case 'bash': case 'shell': case 'command_execution': {
      const program = /^(?:sudo\s+)?([\w.+-]+)/.exec(oneLine)?.[1] || ''
      const simple = !/\n/.test(raw) && raw.length <= 72 && !/<<|\$\(/.test(raw)
      if (simple) return { headline: zh ? `要运行命令 ${raw}` : `Run ${raw}`, detail: '' }
      const verb = program === 'mkdir' ? (zh ? '要新建目录' : 'Create folder') : program === 'rm' ? (zh ? '要删除' : 'Delete') : program === 'cp' || program === 'mv' ? (zh ? '要复制或移动文件' : 'Copy or move files') : (zh ? `要运行一段 ${program || '命令'}` : `Run ${program || 'a command'}`)
      return { headline: where ? (zh ? `${verb}，涉及 ${where}` : `${verb}, touching ${where}`) : verb, detail: raw }
    }
    default:
      return { headline: oneLine.length <= 72 ? oneLine : `${oneLine.slice(0, 71)}…`, detail: oneLine.length > 72 ? raw : '' }
  }
}
