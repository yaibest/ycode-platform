import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { get, post, type AdminDevice, type Call, type Page, type Share } from '../../api'
import { ago, date } from '../../format'
import { useI18n } from '../../i18n'
import { Confirm, Dot, Empty, Err, Field, Kv, Notice, PageHead, Pager, Section, Skeleton, Table, useFlash } from '../../ui'
import { CallsTable, SearchBox, useListParams } from './common'

export function Devices() {
  const { t } = useI18n()
  const { q, p, setQ, setP } = useListParams()
  const r = useQuery({ queryKey: ['devices', q, p], queryFn: () => get<Page<AdminDevice>>(`/admin/devices?q=${encodeURIComponent(q)}&p=${p}`) })
  return (
    <>
      <PageHead cap={t('nav_console')} title={t('dev_title')} lead={t('dev_lead')}>{r.data && <span className="tag">{r.data.total}</span>}</PageHead>
      <SearchBox value={q} onSearch={setQ} placeholder={t('dev_search')} />
      <Err e={r.error} />
      {r.isPending ? <Skeleton rows={6} /> : !r.data?.rows.length ? <Empty>—</Empty> : (
        <>
          <Table head={[t('th_number'), t('th_name'), t('th_owner'), t('th_state'), t('th_seen'), t('th_enrolled')]}>
            {r.data.rows.map(d => (
              <tr key={d.number}>
                <td><Link className="font-mono text-run hover:underline" to={`/admin/devices/${d.number}`}>{d.number}</Link></td>
                <td className="max-w-[260px] truncate">{d.name || d.host || '—'}{d.name && d.host && <span className="block text-[12.5px] text-dim">{d.host}</span>}</td>
                <td>{d.owner_login ? <Link className="hover:underline" to={`/admin/accounts/${d.owner}`}>{d.owner_login}</Link> : <span className="text-dim">—</span>}</td>
                <td>
                  <Dot on={d.online}>{d.online ? t('online') : t('offline')}</Dot>
                  {d.disabled && <span className="tag tag-red ml-2">{t('dev_disabled')}</span>}
                  {d.frozen_till > Date.now() / 1000 && <span className="tag tag-amber ml-2">{t('dev_frozen')}</span>}
                </td>
                <td>{ago(d.last_seen, t)}</td>
                <td>{date(d.enrolled)}</td>
              </tr>
            ))}
          </Table>
          <Pager page={p} more={r.data.more} onPage={setP} />
        </>
      )}
    </>
  )
}

type DeviceDetail = { device: AdminDevice; live: { ip: string; since: number; app: string } | null; shares: Share[]; calls: Call[] }

export function Device() {
  const { t } = useI18n()
  const { num } = useParams()
  const qc = useQueryClient()
  const [flash, setFlash] = useFlash()
  const [why, setWhy] = useState('')
  const r = useQuery({ queryKey: ['device', num], queryFn: () => get<DeviceDetail>(`/admin/devices/${num}`), refetchInterval: 15_000 })
  const op = useMutation({
    mutationFn: (o: string) => post(`/admin/devices/${num}/${o}`, { why }),
    onSuccess: () => { setFlash(t('ok_done')); qc.invalidateQueries({ queryKey: ['device', num] }); qc.invalidateQueries({ queryKey: ['devices'] }) },
  })
  if (r.isPending) return <Skeleton rows={8} />
  if (!r.data) return <Err e={r.error} />
  const d = r.data.device
  const frozen = d.frozen_till > Date.now() / 1000
  return (
    <>
      <PageHead cap={`${t('c_devices')} · #${d.number}`} title={d.name || d.host || t('unnamed')} lead={<Dot on={d.online}>{d.online ? t('online') : t('offline')}</Dot>}>
        {d.disabled ? <button className="btn btn-ghost btn-sm" onClick={() => op.mutate('enable')}>{t('dev_enable')}</button> : (
          <Confirm label={t('dev_disable')} question={t('dev_confirm_disable')} onYes={() => op.mutateAsync('disable')}>
            <Field label={t('dev_why')}><input className="field" value={why} onChange={e => setWhy(e.target.value)} maxLength={200} /></Field>
          </Confirm>
        )}
        {frozen && <button className="btn btn-ghost btn-sm" onClick={() => op.mutate('unfreeze')}>{t('dev_unfreeze')}</button>}
        {d.owner && <Confirm label={t('dev_clear_owner')} question={t('dev_confirm_clear')} onYes={() => op.mutateAsync('clear-owner')} />}
      </PageHead>
      {flash && <Notice>{flash}</Notice>}
      <Err e={op.error} />
      {d.disabled && <Notice kind="error">{t('k_disabled')}: {d.disabled}</Notice>}
      <div className="grid gap-px border border-line bg-line lg:grid-cols-2">
        <div className="bg-bg p-[22px]">
          <p className="cap mb-3 text-dim">{t('dev_record')}</p>
          <Kv rows={[
            [t('th_number'), <span className="font-mono">{d.number}</span>],
            [t('k_model'), d.model || '—'],
            [t('k_serial'), <span className="font-mono">{d.serial || '—'}</span>],
            [t('k_keygen'), d.key_gen],
            [t('th_enrolled'), date(d.enrolled)],
            [t('k_cert'), date(d.cert_until)],
            [t('k_host'), d.host || '—'],
            [t('th_owner'), d.owner_login ? <Link className="text-run hover:underline" to={`/admin/accounts/${d.owner}`}>{d.owner_login}</Link> : '—'],
            ...(frozen ? [[t('k_frozen'), date(d.frozen_till)] as [string, string]] : []),
          ]} />
        </div>
        <div className="bg-bg p-[22px]">
          <p className="cap mb-3 text-dim">{t('dev_live')}</p>
          {r.data.live ? (
            <Kv rows={[[t('k_ip'), <span className="font-mono">{r.data.live.ip}</span>], [t('k_since'), date(r.data.live.since)], [t('k_app'), r.data.live.app || '—']]} />
          ) : <Kv rows={[[t('th_seen'), `${date(d.last_seen)} · ${ago(d.last_seen, t)}`]]} />}
          {r.data.shares.length > 0 && (
            <>
              <p className="cap mt-6 mb-3 text-dim">{t('dev_shares')}</p>
              <Kv rows={r.data.shares.map(s => [s.locator, `${t('expires')} ${date(s.expires)} · ${t('uses_left')} ${s.uses}`] as [string, string])} />
            </>
          )}
        </div>
      </div>
      <Section cap={t('dev_calls')}>
        {r.data.calls.length ? <CallsTable rows={r.data.calls} /> : <Empty>{t('calls_none')}</Empty>}
      </Section>
    </>
  )
}
