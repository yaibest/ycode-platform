import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { get, post, type AdminAccount, type Device, type Page, type Session, type Terminal } from '../../api'
import { ago, date } from '../../format'
import { useI18n } from '../../i18n'
import { Confirm, CopyField, Dot, Empty, Err, Field, Kv, Notice, PageHead, Pager, Section, Skeleton, Table, useFlash } from '../../ui'
import { SearchBox, useListParams } from './common'

function NewAccount({ onMade }: { onMade: (id: string) => void }) {
  const { t } = useI18n()
  const [f, setF] = useState({ login: '', name: '', email: '', password: '', admin: false })
  const m = useMutation({ mutationFn: () => post<{ id: string }>('/admin/accounts', f), onSuccess: r => onMade(r.id) })
  const set = (k: 'login' | 'name' | 'email' | 'password') => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value })
  return (
    <form className="border border-line p-[22px]" onSubmit={(e: FormEvent) => { e.preventDefault(); m.mutate() }}>
      <p className="cap mb-4 text-dim">{t('acc_new')}</p>
      <Err e={m.error} />
      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
        <Field label={t('f_login')}><input className="field" value={f.login} onChange={set('login')} required minLength={3} maxLength={64} /></Field>
        <Field label={t('f_name')}><input className="field" value={f.name} onChange={set('name')} maxLength={64} /></Field>
        <Field label={t('f_email')}><input className="field" type="email" value={f.email} onChange={set('email')} maxLength={128} /></Field>
        <Field label={t('f_password')}><input className="field" type="password" value={f.password} onChange={set('password')} required minLength={8} autoComplete="new-password" /></Field>
      </div>
      <div className="mt-4 flex flex-wrap items-center justify-between gap-3">
        <label className="flex items-center gap-2.5 text-soft"><input type="checkbox" className="size-4 accent-paper" checked={f.admin} onChange={e => setF({ ...f, admin: e.target.checked })} />{t('acc_admin_box')}</label>
        <button className="btn btn-go" disabled={m.isPending}>{t('acc_create')}</button>
      </div>
    </form>
  )
}

export function Accounts() {
  const { t } = useI18n()
  const nav = useNavigate()
  const { q, p, setQ, setP } = useListParams()
  const [adding, setAdding] = useState(false)
  const r = useQuery({ queryKey: ['accounts', q, p], queryFn: () => get<Page<AdminAccount>>(`/admin/accounts?q=${encodeURIComponent(q)}&p=${p}`) })
  return (
    <>
      <PageHead cap={t('nav_console')} title={t('acc_title')} lead={t('acc_lead')}>
        <button className="btn btn-go" onClick={() => setAdding(!adding)} aria-expanded={adding}>{adding ? t('cancel') : `+ ${t('acc_new')}`}</button>
      </PageHead>
      {adding && <div className="mb-8"><NewAccount onMade={id => nav(`/admin/accounts/${id}`)} /></div>}
      <SearchBox value={q} onSearch={setQ} placeholder={t('acc_search')} />
      <Err e={r.error} />
      {r.isPending ? <Skeleton rows={6} /> : !r.data?.rows.length ? <Empty>—</Empty> : (
        <>
          <Table head={[t('th_login'), t('th_name'), t('th_role'), t('th_devices'), t('th_created')]}>
            {r.data.rows.map(a => (
              <tr key={a.id}>
                <td><Link className="text-run hover:underline" to={`/admin/accounts/${a.id}`}>{a.login}</Link>{a.email && <span className="block text-[12.5px] text-dim">{a.email}</span>}</td>
                <td className="max-w-[220px] truncate">{a.name}</td>
                <td>
                  <span className={`tag ${a.admin ? 'tag-blue' : ''}`}>{a.admin ? t('role_admin') : t('role_user')}</span>
                  {a.disabled && <span className="tag tag-red ml-2">{t('acc_disabled')}</span>}
                </td>
                <td className="font-mono">{a.devices}</td>
                <td>{date(a.created)}</td>
              </tr>
            ))}
          </Table>
          <Pager page={p} more={r.data.more} onPage={setP} />
        </>
      )}
    </>
  )
}

type AccountDetail = { account: AdminAccount; devices: Device[]; terminals: Terminal[]; sessions: Session[]; self: boolean }

export function AccountPage() {
  const { t } = useI18n()
  const { id } = useParams()
  const nav = useNavigate()
  const qc = useQueryClient()
  const [flash, setFlash] = useFlash()
  const [tempPw, setTempPw] = useState('')
  const [why, setWhy] = useState('')
  const r = useQuery({ queryKey: ['account-admin', id], queryFn: () => get<AccountDetail>(`/admin/accounts/${id}`) })
  const op = useMutation({
    mutationFn: (o: string) => post<{ password?: string; ok?: boolean }>(`/admin/accounts/${id}/${o}`, { why }),
    onSuccess: (res, o) => {
      if (o === 'delete') { qc.invalidateQueries({ queryKey: ['accounts'] }); nav('/admin/accounts'); return }
      if (res.password) setTempPw(res.password)
      else setFlash(t('ok_done'))
      qc.invalidateQueries({ queryKey: ['account-admin', id] })
      qc.invalidateQueries({ queryKey: ['accounts'] })
    },
  })
  if (r.isPending) return <Skeleton rows={8} />
  if (!r.data) return <Err e={r.error} />
  const a = r.data.account
  const self = r.data.self
  return (
    <>
      <PageHead cap={`${t('c_accounts')} · ${a.id}`} title={a.name} lead={<span className="font-mono">{a.login}{a.email && ` · ${a.email}`}</span>}>
        <Confirm className="btn btn-ghost btn-sm" label={t('acc_reset')} question={t('acc_confirm_reset')} onYes={() => op.mutateAsync('reset-password')} />
        {!self && (a.admin
          ? <button className="btn btn-ghost btn-sm" onClick={() => op.mutate('unadmin')}>{t('acc_unadmin')}</button>
          : <button className="btn btn-ghost btn-sm" onClick={() => op.mutate('admin')}>{t('acc_make_admin')}</button>)}
        {!self && (a.disabled
          ? <button className="btn btn-ghost btn-sm" onClick={() => op.mutate('enable')}>{t('acc_enable')}</button>
          : <Confirm label={t('acc_disable')} question={t('acc_confirm_disable')} onYes={() => op.mutateAsync('disable')}>
              <Field label={t('dev_why')}><input className="field" value={why} onChange={e => setWhy(e.target.value)} maxLength={200} /></Field>
            </Confirm>)}
        {!self && <Confirm label={t('acc_delete')} question={t('acc_confirm_delete')} onYes={() => op.mutateAsync('delete')} />}
      </PageHead>
      {tempPw && <Notice kind="warn"><p className="m-0 mb-2.5">{t('acc_temp_pw')}</p><CopyField value={tempPw} /></Notice>}
      {flash && <Notice>{flash}</Notice>}
      <Err e={op.error} />
      {self && <Notice>{t('acc_self')}</Notice>}
      {a.disabled && <Notice kind="error">{t('acc_disabled')}: {a.disabled}</Notice>}
      <Kv rows={[
        ['ID', <span className="font-mono">{a.id}</span>],
        [t('th_role'), a.admin ? t('role_admin') : t('role_user')],
        [t('th_created'), date(a.created)],
      ]} />
      <Section cap={t('a_devices_cap')}>
        {!r.data.devices.length ? <Empty>—</Empty> : (
          <Table head={[t('th_number'), t('th_name'), t('th_state'), t('th_seen')]}>
            {r.data.devices.map(d => (
              <tr key={d.number}>
                <td><Link className="font-mono text-run hover:underline" to={`/admin/devices/${d.number}`}>{d.number}</Link></td>
                <td>{d.name || d.host || '—'}</td>
                <td><Dot on={d.online}>{d.online ? t('online') : t('offline')}</Dot></td>
                <td>{ago(d.last_seen, t)}</td>
              </tr>
            ))}
          </Table>
        )}
      </Section>
      <Section cap={t('a_terms_cap')}>
        {!r.data.terminals.length ? <Empty>{t('a_terms_none')}</Empty> : (
          <Table head={[t('th_computer'), t('th_key'), t('th_state')]}>
            {r.data.terminals.map(x => (
              <tr key={x.fp}><td>{x.what || (x.number ? `#${x.number}` : t('client'))}</td><td className="font-mono">…{x.fp.slice(-8)}</td><td><Dot on={x.online}>{x.online ? t('online') : t('offline')}</Dot></td></tr>
            ))}
          </Table>
        )}
      </Section>
      <Section cap={t('a_sess_cap')}>
        {!r.data.sessions.length ? <Empty>—</Empty> : (
          <Table head={[t('th_browser'), t('th_ip'), t('th_last')]}>
            {r.data.sessions.map(s => <tr key={s.id}><td className="max-w-[360px] truncate" title={s.ua}>{s.ua.slice(0, 80) || '—'}</td><td className="font-mono">{s.ip}</td><td>{ago(s.last, t)}</td></tr>)}
          </Table>
        )}
      </Section>
    </>
  )
}
