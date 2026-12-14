import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { ApiError, get, post, useMe, type AccountData, type Device } from '../api'
import { ago, date } from '../format'
import { useI18n } from '../i18n'
import { Confirm, CopyField, Dot, Empty, Err, Field, Notice, PageHead, Section, Skeleton, Table, useFlash } from '../ui'

function DeviceCard({ d, onDone }: { d: Device; onDone: (m: string) => void }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const [name, setName] = useState(d.name)
  const [err, setErr] = useState<unknown>(null)
  const refresh = () => qc.invalidateQueries({ queryKey: ['account'] })
  const run = async (fn: () => Promise<unknown>, ok: string) => {
    setErr(null)
    try { await fn(); await refresh(); onDone(ok) } catch (e) { setErr(e) }
  }
  return (
    <div className="bg-bg p-[22px]">
      <Err e={err} />
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0">
          <h3 className="m-0 mb-1.5 truncate text-lg tracking-[-.01em]">{d.name || d.host || t('unnamed')}</h3>
          <div className="flex flex-wrap gap-x-4 gap-y-1 text-[13px] text-dim">
            <Dot on={d.online}>{d.online ? t('online') : t('offline')}</Dot>
            <span className="font-mono">#{d.number}</span>
            {d.host && d.name && <span className="truncate">{d.host}</span>}
            <span>{t('last_seen')} {ago(d.online ? Date.now() / 1000 : d.last_seen, t)}</span>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <form className="flex items-center gap-2" onSubmit={e => { e.preventDefault(); run(() => post(`/account/devices/${d.number}/rename`, { name }), t('ok_saved')) }}>
            <input className="field field-sm w-44" value={name} onChange={e => setName(e.target.value)} maxLength={128} placeholder={t('f_name')} aria-label={t('f_name')} />
            <button className="btn btn-ghost btn-sm" disabled={name === d.name}>{t('rename')}</button>
          </form>
          <Confirm label={t('remove')} question={t('confirm_remove')} onYes={() => run(() => post(`/account/devices/${d.number}/remove`), t('ok_done'))} />
        </div>
      </div>
      {d.shares.length > 0 && (
        <div className="mt-4 border-t border-line pt-3">
          <span className="cap mb-2 block text-[10.5px] text-dim">{t('a_shares')}</span>
          <ul className="m-0 list-none p-0">
            {d.shares.map(s => (
              <li key={s.locator} className="flex items-center justify-between gap-3 py-1.5 text-[13.5px] text-muted">
                <span><span className="font-mono">{s.locator}-····-····</span> · {t('expires')} {date(s.expires)} · {t('uses_left')} {s.uses}</span>
                <button className="btn-link" onClick={() => run(() => post(`/account/shares/${s.locator}/delete`), t('ok_done'))}>{t('void')}</button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}

function ProfileForm() {
  const { t } = useI18n()
  const me = useMe()
  const qc = useQueryClient()
  const u = me.data!.user!
  const [name, setName] = useState(u.name)
  const [email, setEmail] = useState(u.email)
  const m = useMutation({ mutationFn: () => post('/account/profile', { name, email }), onSuccess: () => qc.invalidateQueries({ queryKey: ['me'] }) })
  return (
    <form className="flex flex-col gap-[18px] bg-bg p-[22px]" onSubmit={e => { e.preventDefault(); m.mutate() }}>
      <p className="cap m-0 text-dim">{t('a_profile')}</p>
      {m.isSuccess && <Notice>{t('ok_saved')}</Notice>}
      <Err e={m.error} />
      <Field label={t('f_name')}><input className="field" value={name} onChange={e => setName(e.target.value)} maxLength={64} /></Field>
      <Field label={t('f_email')}><input className="field" type="email" value={email} onChange={e => setEmail(e.target.value)} maxLength={128} /></Field>
      <div><button className="btn btn-ghost" disabled={m.isPending}>{t('save')}</button></div>
    </form>
  )
}

function PasswordForm() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const [f, setF] = useState({ old: '', nw: '', nw2: '' })
  const m = useMutation({
    mutationFn: async () => {
      if (f.nw !== f.nw2) throw new ApiError('err_pw_mismatch', 400)
      return post('/account/password', { old: f.old, new: f.nw })
    },
    onSuccess: () => { setF({ old: '', nw: '', nw2: '' }); qc.invalidateQueries({ queryKey: ['account'] }) },
  })
  const set = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value })
  return (
    <form className="flex flex-col gap-[18px] bg-bg p-[22px]" onSubmit={(e: FormEvent) => { e.preventDefault(); m.mutate() }}>
      <p className="cap m-0 text-dim">{t('a_password')}</p>
      {m.isSuccess && <Notice>{t('ok_saved')}</Notice>}
      <Err e={m.error} />
      <Field label={t('f_old_password')}><input className="field" type="password" value={f.old} onChange={set('old')} autoComplete="current-password" required /></Field>
      <Field label={t('f_new_password')}><input className="field" type="password" value={f.nw} onChange={set('nw')} autoComplete="new-password" required minLength={8} /></Field>
      <Field label={t('f_password2')}><input className="field" type="password" value={f.nw2} onChange={set('nw2')} autoComplete="new-password" required minLength={8} /></Field>
      <p className="m-0 text-[13px] text-dim">{t('a_password_hint')}</p>
      <div><button className="btn btn-ghost" disabled={m.isPending}>{t('change_password')}</button></div>
    </form>
  )
}

export default function Account() {
  const { t } = useI18n()
  const me = useMe()
  const qc = useQueryClient()
  const [flash, setFlash] = useFlash()
  const q = useQuery({ queryKey: ['account'], queryFn: () => get<AccountData>('/account'), refetchInterval: 30_000 })
  const u = me.data?.user
  if (!u) return null
  const act = async (fn: () => Promise<unknown>) => { await fn(); await qc.invalidateQueries({ queryKey: ['account'] }); setFlash(t('ok_done')) }
  return (
    <div className="wrap pt-14 pb-24">
      <PageHead cap={t('nav_account')} title={u.name} lead={<span className="font-mono">{u.login}{u.email && ` · ${u.email}`}</span>}>
        {u.admin && <Link className="btn btn-ghost" to="/admin">{t('nav_console')} →</Link>}
      </PageHead>
      {flash && <Notice>{flash}</Notice>}
      <Err e={q.error} />

      <Section n="01" cap={t('a_devices_cap')} title={t('a_devices_t')} lead={t('a_devices_p')} id="devices">
        {q.isPending ? <Skeleton rows={2} /> : !q.data?.devices.length ? (
          <>
            <Empty>{t('a_devices_none')}</Empty>
            {me.data?.platform.link && <CopyField value={me.data.platform.link} className="mt-4" />}
          </>
        ) : (
          <div className="flex flex-col gap-px border border-line bg-line">
            {q.data.devices.map(d => <DeviceCard key={d.number} d={d} onDone={setFlash} />)}
          </div>
        )}
      </Section>

      <Section n="02" cap={t('a_terms_cap')} title={t('a_terms_t')} lead={t('a_terms_p')} id="terminals">
        {q.isPending ? <Skeleton rows={2} /> : !q.data?.terminals.length ? <Empty>{t('a_terms_none')}</Empty> : (
          <Table head={[t('th_computer'), t('th_key'), t('th_state'), '']}>
            {q.data.terminals.map(x => (
              <tr key={x.fp}>
                <td>{x.what || (x.number ? `#${x.number}` : t('client'))}{x.number > 0 && <span className="block font-mono text-[12.5px] text-dim">#{x.number}</span>}</td>
                <td className="font-mono">…{x.fp.slice(-8)}</td>
                <td><Dot on={x.online}>{x.online ? t('online') : t('offline')}</Dot></td>
                <td className="text-right"><Confirm className="btn btn-ghost btn-sm" label={t('sign_out')} question={t('confirm_signout')} onYes={() => act(() => post(`/account/terminals/${x.fp}/signout`))} /></td>
              </tr>
            ))}
          </Table>
        )}
      </Section>

      <Section n="03" cap={t('a_sess_cap')} title={t('a_sess_t')} lead={t('a_sess_p')} id="sessions">
        {q.isPending ? <Skeleton rows={2} /> : (
          <>
            <Table head={[t('th_browser'), t('th_ip'), t('th_last'), '']}>
              {q.data?.sessions.map(s => (
                <tr key={s.id}>
                  <td className="max-w-[360px] truncate whitespace-normal" title={s.ua}>{s.ua.slice(0, 80) || '—'} {s.current && <span className="tag tag-blue ml-1">{t('this_one')}</span>}</td>
                  <td className="font-mono">{s.ip}</td>
                  <td>{ago(s.last, t)}</td>
                  <td className="text-right">{!s.current && <button className="btn btn-ghost btn-sm" onClick={() => act(() => post(`/account/sessions/${s.id}/signout`))}>{t('sign_out')}</button>}</td>
                </tr>
              ))}
            </Table>
            {(q.data?.sessions.length ?? 0) > 1 && <button className="btn btn-ghost btn-sm mt-3.5" onClick={() => act(() => post('/account/sessions/others/signout'))}>{t('sign_out_others')}</button>}
          </>
        )}
      </Section>

      <Section n="04" cap={t('a_settings_cap')} title={t('a_settings_t')}>
        <div className="grid gap-px border border-line bg-line md:grid-cols-2">
          <ProfileForm />
          <PasswordForm />
        </div>
      </Section>
    </div>
  )
}
