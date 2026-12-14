import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { get, post, type Audit, type Call, type Invite, type Page } from '../../api'
import { date } from '../../format'
import { useI18n } from '../../i18n'
import { Confirm, CopyField, Empty, Err, Field, Kv, Notice, PageHead, Pager, Section, Skeleton, Table, useFlash } from '../../ui'
import { CallsTable, SearchBox, useListParams } from './common'

export function Invites() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const [f, setF] = useState({ uses: 1, days: 7, note: '' })
  const [link, setLink] = useState('')
  const r = useQuery({ queryKey: ['invites'], queryFn: () => get<{ rows: Invite[]; signup: string }>('/admin/invites') })
  const make = useMutation({
    mutationFn: () => post<{ link: string }>('/admin/invites', f),
    onSuccess: res => { setLink(res.link); qc.invalidateQueries({ queryKey: ['invites'] }) },
  })
  const revoke = async (id: string) => { await post(`/admin/invites/${id}/revoke`); await qc.invalidateQueries({ queryKey: ['invites'] }) }
  return (
    <>
      <PageHead cap={t('nav_console')} title={t('inv_title')} lead={t('inv_lead')} />
      {r.data && <p className="mb-6 text-muted">{t('inv_mode_note')} <span className="tag tag-blue">{t(`signup_${r.data.signup}_l`)}</span></p>}
      {link && <Notice kind="warn"><p className="m-0 mb-2.5">{t('inv_link')}</p><CopyField value={link} /></Notice>}
      <form className="mb-10 border border-line p-[22px]" onSubmit={(e: FormEvent) => { e.preventDefault(); make.mutate() }}>
        <p className="cap mb-4 text-dim">{t('inv_new')}</p>
        <Err e={make.error} />
        <div className="grid gap-4 md:grid-cols-[120px_220px_1fr_auto] md:items-end">
          <Field label={t('inv_uses')}><input className="field" type="number" min={1} max={1000} value={f.uses} onChange={e => setF({ ...f, uses: Number(e.target.value) })} /></Field>
          <Field label={t('inv_days')}><input className="field" type="number" min={0} max={365} value={f.days} onChange={e => setF({ ...f, days: Number(e.target.value) })} /></Field>
          <Field label={t('inv_note')}><input className="field" value={f.note} onChange={e => setF({ ...f, note: e.target.value })} maxLength={80} /></Field>
          <button className="btn btn-go" disabled={make.isPending}>{t('inv_make')}</button>
        </div>
      </form>
      <Err e={r.error} />
      {r.isPending ? <Skeleton /> : !r.data?.rows.length ? <Empty>{t('inv_none')}</Empty> : (
        <Table head={[t('th_code'), t('th_note'), t('th_left'), t('th_expires'), t('th_by'), t('th_created'), '']}>
          {r.data.rows.map(i => (
            <tr key={i.id}>
              <td className="font-mono">{i.id}</td>
              <td className="max-w-[240px] truncate">{i.note || '—'}</td>
              <td className="font-mono">{i.left}<span className="text-dim"> / {i.left + i.used}</span></td>
              <td>{i.expired ? <span className="tag tag-red">{t('inv_expired')}</span> : i.expires ? date(i.expires) : '∞'}</td>
              <td>{i.by || '—'}</td>
              <td>{date(i.created)}</td>
              <td className="text-right"><Confirm className="btn btn-ghost btn-sm" label={t('inv_revoke')} question={t('inv_revoke') + '?'} onYes={() => revoke(i.id)} /></td>
            </tr>
          ))}
        </Table>
      )}
    </>
  )
}

export function Calls() {
  const { t } = useI18n()
  const { q, p, setQ, setP } = useListParams()
  const r = useQuery({ queryKey: ['calls', q, p], queryFn: () => get<Page<Call>>(`/admin/calls?q=${encodeURIComponent(q)}&p=${p}`) })
  return (
    <>
      <PageHead cap={t('nav_console')} title={t('calls_title')} lead={t('calls_lead')} />
      <SearchBox value={q} onSearch={setQ} placeholder={t('calls_search')} />
      <Err e={r.error} />
      {r.isPending ? <Skeleton rows={6} /> : !r.data?.rows.length ? <Empty>{t('calls_none')}</Empty> : (
        <><CallsTable rows={r.data.rows} /><Pager page={p} more={r.data.more} onPage={setP} /></>
      )}
    </>
  )
}

type Settings = { signup: string; link: string; name: string; url: string; relay_ws: string; relay_udp: string[] | null; serial: number; server_key: string; share_needs_owner: boolean; relay_needs_owner: boolean }

export function SettingsPage() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const [flash, setFlash] = useFlash()
  const r = useQuery({ queryKey: ['settings'], queryFn: () => get<Settings>('/admin/settings') })
  const save = useMutation({
    mutationFn: (signup: string) => post('/admin/settings', { signup }),
    onSuccess: () => { setFlash(t('ok_saved')); qc.invalidateQueries({ queryKey: ['settings'] }); qc.invalidateQueries({ queryKey: ['me'] }) },
  })
  if (r.isPending) return <Skeleton rows={8} />
  if (!r.data) return <Err e={r.error} />
  const s = r.data
  return (
    <>
      <PageHead cap={t('nav_console')} title={t('set_title')} lead={t('set_lead')} />
      {flash && <Notice>{flash}</Notice>}
      <Err e={save.error} />
      <Section cap={t('set_signup')}>
        <div className="flex flex-wrap border border-line2" role="radiogroup" aria-label={t('set_signup')}>
          {(['off', 'invite', 'open'] as const).map(m => (
            <button key={m} role="radio" aria-checked={s.signup === m} onClick={() => save.mutate(m)}
              className={`flex-1 cursor-pointer px-4 py-3 text-left text-sm ${s.signup === m ? 'bg-paper text-[#0b0c0e]' : 'text-muted hover:text-white'}`}>{t(`signup_${m}_l`)}</button>
          ))}
        </div>
      </Section>
      <Section cap={t('set_link')} lead={t('set_link_p')}><CopyField value={s.link} /></Section>
      <Section cap={t('set_addresses')}>
        <Kv rows={[
          [t('th_name'), s.name],
          [t('set_signaling'), <span className="font-mono">{s.url}</span>],
          [t('set_relay_ws'), <span className="font-mono">{s.relay_ws}</span>],
          [t('set_relay_udp'), <span className="font-mono">{s.relay_udp?.join(', ') || '—'}</span>],
          [t('set_serial'), <span className="font-mono">{s.serial}</span>],
          [t('set_server_key'), <span className="font-mono text-[13px] break-all">{s.server_key}</span>],
        ]} />
      </Section>
      <Section cap={t('set_policy')}>
        <Kv rows={[[t('set_share_owner'), s.share_needs_owner ? t('yes') : t('no')], [t('set_relay_owner'), s.relay_needs_owner ? t('yes') : t('no')]]} />
      </Section>
    </>
  )
}

export function AuditPage() {
  const { t } = useI18n()
  const { p, setP } = useListParams()
  const r = useQuery({ queryKey: ['audit'], queryFn: () => get<{ rows: Audit[] }>('/admin/audit') })
  const rows = r.data?.rows ?? []
  const page = rows.slice((p - 1) * 50, p * 50)
  return (
    <>
      <PageHead cap={t('nav_console')} title={t('audit_title')} lead={t('audit_lead')} />
      <Err e={r.error} />
      {r.isPending ? <Skeleton rows={6} /> : !rows.length ? <Empty>{t('audit_none')}</Empty> : (
        <>
          <Table head={[t('th_time'), t('th_who'), t('th_what'), t('th_target'), t('th_ip')]}>
            {page.map((a, i) => (
              <tr key={a.at + a.what + i}><td>{date(a.at)}</td><td>{a.who_login || a.who}</td><td className="font-mono text-[13px]">{a.what}</td><td className="font-mono">{a.target || '—'}</td><td className="font-mono text-dim">{a.ip}</td></tr>
            ))}
          </Table>
          <Pager page={p} more={rows.length > p * 50} onPage={setP} />
        </>
      )}
    </>
  )
}
