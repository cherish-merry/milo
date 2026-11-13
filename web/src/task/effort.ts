// 思考强度档位的显示名；CLI 新增的档位没有译名时直接显示原值。
const labels: Record<string, [string, string]> = {
  minimal: ['最低', 'Minimal'],
  low: ['低', 'Low'],
  medium: ['中', 'Medium'],
  high: ['高', 'High'],
  xhigh: ['超高', 'Extra high'],
  max: ['最高', 'Max'],
  ultra: ['极限', 'Ultra'],
}

export const effortLabel = (effort: string, zh: boolean) => labels[effort]?.[zh ? 0 : 1] ?? effort

// 用量写成「12.3 万」或「123K」这样的短格式。
export function formatTokens(tokens: number, zh: boolean) {
  if (zh) return tokens >= 10_000 ? `${+(tokens / 10_000).toFixed(1)} 万` : `${tokens}`
  if (tokens >= 1_000_000) return `${+(tokens / 1_000_000).toFixed(1)}M`
  return tokens >= 1_000 ? `${+(tokens / 1_000).toFixed(1)}K` : `${tokens}`
}
