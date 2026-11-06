import { distinctAskText } from '../answerPresentation'
import { useRef, useState } from 'react'
import { useI18n } from '../i18n'
import type { Intervention } from '../model'

type Props = { item: Intervention; readOnly?: boolean; submit: (value: unknown) => void | Promise<void> }
export function ActionCard(props: Props) {
  return <QuestionCard key={`${props.item.run_id}:${props.item.step_id}:${props.item.id}`} {...props} />
}
function QuestionCard({ item, readOnly = false, submit }: Props) {
  const { t, locale } = useI18n()
  const zh = locale.startsWith('zh')
  const [values, setValues] = useState<Record<string, unknown>>({})
  const [custom, setCustom] = useState<Record<string, boolean>>({})
  const [page, setPage] = useState(0)
  const [busy, setBusy] = useState(false)
  const [submitted, setSubmitted] = useState(false)
  const [error, setError] = useState('')
  const lock = useRef(false)
  const fields = item.fields || []
  const authorization = item.kind === 'authorization'
  const supported = authorization || item.kind === 'input' || item.kind === 'question'
  const answered = (name: string) => Array.isArray(values[name]) ? (values[name] as string[]).some(value => value.trim()) : values[name] !== undefined && String(values[name]).trim() !== ''
  const field = fields[page]
  const valid = authorization || (fields.length ? fields.every(field => !field.required || answered(field.name)) : answered('response'))
  const currentValid = !field?.required || answered(field.name)
  const last = page >= fields.length - 1
  function change(name: string, value: unknown) { setValues(previous => ({ ...previous, [name]: value })) }
  async function act(value: unknown) {
    if (lock.current || submitted || readOnly || !supported || (!authorization && !valid)) return
    lock.current = true; setBusy(true); setError('')
    try { await submit(item.custom_answer && custom.answer ? { ...(value as Record<string, unknown>), custom: true } : value); setSubmitted(true) } catch (exception) { setError((exception as Error).message) } finally { lock.current = false; setBusy(false) }
  }
  const description = distinctAskText(field?.description, [field?.label])
  const title = distinctAskText(item.title, [field?.label, description])
  const descriptions: string[] = []
  for (const text of [item.reason, item.question]) {
    const distinct = distinctAskText(text, [title, field?.label, description, ...descriptions])
    if (distinct) descriptions.push(distinct)
  }
  const recommendation = distinctAskText(field?.recommendation_reason, [title, field?.label, description, ...descriptions, ...(field?.options || [])])
  return <section className="intervention-card" aria-label={item.title || t('workspace.pending')}>
    {(title || descriptions.length > 0) && <div className="request-scope">{title && <h3>{title}</h3>}{descriptions.map(text => <p key={text}>{text}</p>)}</div>}
    {authorization && item.details?.trim() && <p>{item.details}</p>}
    {readOnly || !supported ? <p>{t(item.kind === 'signal' ? 'workspace.signal' : 'workspace.readOnly')}</p> : <>
      <fieldset disabled={busy || submitted} aria-label={t('inspector.requiredAction')}>
        {!authorization && field && <div className="structured-question">
          <h4>{field.label}{field.required ? ' *' : ''}</h4>{description && <p>{description}</p>}
          {!!field.options?.length || field.type === 'select' || field.type === 'multiselect' || field.type === 'confirm' ? <>
            <div role="group" aria-label={field.label}>
              {(field.type === 'confirm' ? ['true', 'false'] : field.options || []).map(option => <label key={option} className="ask-option">
                <input type={field.type === 'multiselect' ? 'checkbox' : 'radio'} name={field.name} checked={field.type === 'multiselect' ? !custom[field.name] && (values[field.name] as string[] || []).includes(option) : !custom[field.name] && String(values[field.name] ?? '') === option} onChange={event => { setCustom(previous => ({ ...previous, [field.name]: false })); change(field.name, field.type === 'multiselect' ? (event.target.checked ? [...(custom[field.name] ? [] : values[field.name] as string[] || []), option] : (values[field.name] as string[] || []).filter(value => value !== option)) : field.type === 'confirm' ? option === 'true' : option) }} />
                <span>{field.type === 'confirm' ? t(option === 'true' ? 'common.yes' : 'common.no') : option}{field.recommended?.includes(option) && <strong> · {zh ? '建议' : 'Recommended'}</strong>}</span>
              </label>)}
              {field.type !== 'confirm' && <label className="ask-option"><input type="radio" name={`${field.name}-custom`} checked={!!custom[field.name]} onChange={() => { setCustom(previous => ({ ...previous, [field.name]: true })); change(field.name, field.type === 'multiselect' ? [] : '') }} /><span>{zh ? '其他（自定义回答）' : 'Other (custom answer)'}</span></label>}
            </div>
            {!!field.recommended?.some(option => field.options?.includes(option)) && recommendation && <p className="ask-recommendation">{recommendation}</p>}
            {custom[field.name] && <textarea aria-label={zh ? '自定义回答' : 'Custom answer'} value={field.type === 'multiselect' ? (values[field.name] as string[] || []).join('\n') : String(values[field.name] ?? '')} onChange={event => change(field.name, field.type === 'multiselect' ? [event.target.value] : event.target.value)} />}
          </> : <textarea aria-label={field.label} value={String(values[field.name] ?? '')} onChange={event => change(field.name, event.target.value)} />}
        </div>}
        {!fields.length && !authorization && <textarea aria-label={t('intervention.responsePlaceholder')} value={String(values.response || '')} onChange={event => change('response', event.target.value)} />}
        <div className="intervention-actions">
          {authorization ? <button onClick={() => void act('reject')}>{t('intervention.reject')}</button> : page > 0 && <button onClick={() => setPage(page - 1)}>{zh ? '上一步' : 'Back'}</button>}
          {!authorization && !last ? <button disabled={!currentValid} onClick={() => setPage(page + 1)}>{zh ? '下一步' : 'Next'}</button> : <button disabled={!valid} onClick={() => void act(authorization ? 'approve' : fields.length ? values : values.response)}>{t(busy ? 'common.loading' : authorization ? 'intervention.approve' : 'intervention.submit')}</button>}
        </div>
      </fieldset>{submitted && <p role="status">{t('workspace.submitted')}</p>}
    </>}{error && <p role="alert" className="inline-error">{error}</p>}
  </section>
}
