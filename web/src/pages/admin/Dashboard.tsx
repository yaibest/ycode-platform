import { useQuery } from '@tanstack/react-query'
import { get, type Call, type Page, type Stats } from '../../api'
import { bytes } from '../../format'
import { useI18n } from '../../i18n'
import { Empty, Err, PageHead, Section, Skeleton } from '../../ui'
import { CallsTable } from './common'

export default function Dashboard() {
  const { t } = useI18n()
  const s = useQuery({ queryKey: ['stats'], queryFn: () => get<Stats>('/admin/stats'), refetchInterval: 10_000 })
  const calls = useQuery({ queryKey: ['calls', 'recent'], queryFn: () => get<Page<Call>>('/admin/calls?limit=20'), refetchInterval: 30_000 })
  const cards: [string, string | number | undefined, string?][] = [
    ['s_nodes', s.data?.nodes, 's_nodes_sub'],
    ['s_clients', s.data?.clients],
    ['s_calls', s.data?.calls, 's_calls_sub'],
    ['s_allocs', s.data?.allocs],
    ['s_relayed', s.data && bytes(s.data.relayed_today), 's_relayed_sub'],
    ['s_enrolled', s.data?.enrolled],
    ['s_accounts', s.data?.accounts],
  ]
  return (
    <>
      <PageHead cap={t('nav_console')} title={t('d_title')} lead={t('d_lead')} />
      <Err e={s.error} />
      <div className="hairgrid grid-cols-2 lg:grid-cols-4">
        {cards.map(([k, v, sub]) => (
          <div key={k}>
            <span className="cap mb-3.5 block text-dim">{t(k)}</span>
            <b className={`block font-mono text-[34px] leading-none font-semibold tracking-[-.02em] ${v === undefined ? 'animate-pulse text-line2' : ''}`}>{v ?? '—'}</b>
            {sub && <span className="mt-2 block text-[13px] text-muted">{t(sub)}</span>}
          </div>
        ))}
        <div aria-hidden="true" className="hidden lg:block" />
      </div>
      <Section cap={t('recent_calls')}>
        <Err e={calls.error} />
        {calls.isPending ? <Skeleton /> : calls.data?.rows.length ? <CallsTable rows={calls.data.rows} /> : <Empty>{t('calls_none')}</Empty>}
      </Section>
    </>
  )
}
