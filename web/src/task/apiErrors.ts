// 本地后端早于前端时整条路由缺失，Go 返回纯文本的 404。
export function missingRoute(error: unknown) {
  return error instanceof Error && 'status' in error && error.status === 404 && /404 page not found/i.test(error.message)
}
