import { Languages } from 'lucide-react'
import { useI18n, type LocalePreference } from './i18n'

export function LanguageSelect({ compact = false }: { compact?: boolean }) {
  const { preference, setPreference, t } = useI18n()
  return <label className={`language-select ${compact ? 'compact' : ''}`} title={t('language.label')}><Languages size={15} /><select aria-label={t('language.label')} value={preference} onChange={(e) => setPreference(e.target.value as LocalePreference)}><option value="auto">{t('language.auto')}</option><option value="zh-CN">{t('language.zh')}</option><option value="en">{t('language.en')}</option></select></label>
}
