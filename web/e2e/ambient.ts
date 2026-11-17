// 工作区外围组件（账号、连接器、模型目录、模型设置、推送通道）启动时会读取这些接口。
// 隔离测试把它们当作允许的只读请求，其余未模拟的请求仍记为意外。
export const ambientPaths = ['/api/account', '/api/connectors', '/api/inference/models', '/api/model-settings', '/api/stream']
export function ambientRead(method: string, path: string) { return method === 'GET' && ambientPaths.includes(path) }
