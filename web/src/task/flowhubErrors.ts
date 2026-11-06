// FlowHub 连不上、没配置或版本过旧时给出能直接处理的说明；Flow 和技能共用。
export function friendlyFlowHubError(error: string, zh: boolean) {
  if (/FlowHub is not configured/i.test(error)) return zh ? '还没有配置 FlowHub。请在「设置 → 通用 → FlowHub」里填写服务地址后重试。' : 'FlowHub is not configured yet. Set its address in Settings → General → FlowHub, then retry.'
  if (/does not support skills/i.test(error)) return zh ? '当前 FlowHub 服务版本较旧，还不支持技能，请先升级 FlowHub。' : 'This FlowHub is too old to host skills. Upgrade FlowHub first.'
  if (!/FlowHub unavailable/i.test(error)) return error
  const address = /https?:\/\/[^/"\s]+/.exec(error)?.[0]
  return zh ? `无法连接 FlowHub${address ? `（${address}）` : ''}。请确认 FlowHub 服务已启动，或在「设置 → 通用 → FlowHub」里修改服务地址。` : `Can’t reach FlowHub${address ? ` at ${address}` : ''}. Make sure the FlowHub service is running, or change its address in Settings → General → FlowHub.`
}

// 本地后端早于前端时整条路由缺失，Go 返回纯文本的 404。
export function missingRoute(error: unknown) {
  return error instanceof Error && 'status' in error && error.status === 404 && /404 page not found/i.test(error.message)
}
