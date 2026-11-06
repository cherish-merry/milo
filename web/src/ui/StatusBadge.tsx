import { useI18n } from '../i18n'
const symbols: Record<string, string> = { pending: '○', ready: '▷', running: '↻', waiting: '◷', blocked: '!', succeeded: '✓', failed: '×', archived: '□', skipped: '↷', not_applicable: '−', partially_completed: '◐' }
export function StatusBadge({ state }: { state: string }) {
  const { t, locale } = useI18n()
  if (state === 'paused') return <span className="status-pill status-paused"><span aria-hidden="true">Ⅱ</span><span>{locale === 'zh-CN' ? '已暂停' : 'Paused'}</span></span>
  if (state === 'reported') return <span className="status-pill status-reported"><span aria-hidden="true">•</span><span>{locale === 'zh-CN' ? '结果已记录' : 'Results available'}</span></span>
  return <span className={`status-pill status-${state}`}><span aria-hidden="true">{symbols[state] || '?'}</span><span>{symbols[state] ? t(`status.${state}`) : `${t('status.unknown')} (${state})`}</span></span>
}
