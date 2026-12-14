import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent, type ReactNode } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { ApiError, get, post, setCsrf, useMe } from '../api'
import { useI18n } from '../i18n'
import { Field, Notice } from '../ui'

/** the two-column page of log in and sign up: what it is at the left, the form at the right */
function AuthPage({ side, sideText, children }: { side: string; sideText: string; children: ReactNode }) {
  const me = useMe()
  return (
    <div className="grid min-h-[calc(100vh-64px-81px)] lg:grid-cols-[1fr_440px]">
      <div className="hidden flex-col justify-between border-r border-line bg-[radial-gradient(70%_60%_at_20%_80%,rgba(106,165,255,.07),transparent_70%)] px-14 py-[72px] lg:flex">
        <div>
          <p className="cap mb-4 text-run">{me.data?.platform.name}</p>
          <h1 className="m-0 mb-4 text-[clamp(30px,3.6vw,48px)] leading-[1.08] tracking-[-.035em]">{side}</h1>
          <p className="m-0 max-w-[28em] text-muted">{sideText}</p>
        </div>
        <p className="font-mono text-[13px] tracking-[.12em] text-dim">YCODE · PLATFORM</p>
      </div>
      <div className="flex flex-col justify-center px-4 py-12 md:px-12 md:py-[72px]">{children}</div>
    </div>
  )
}

function useErr(): [string, (e: unknown) => void, () => void] {
  const { t } = useI18n()
  const [err, set] = useState('')
  return [err, (e: unknown) => set(t(e instanceof ApiError ? e.key : 'err_network')), () => set('')]
}

export function Login() {
  const { t } = useI18n()
  const me = useMe()
  const qc = useQueryClient()
  const nav = useNavigate()
  const [sp] = useSearchParams()
  const next = sp.get('next')?.startsWith('/') && !sp.get('next')?.startsWith('//') ? sp.get('next')! : '/account'
  const reauth = sp.has('reauth')
  const [login, setLogin] = useState('')
  const [pw, setPw] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, fail, clear] = useErr()
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    clear()
    try {
      const r = await post<{ csrf: string }>('/login', { login, password: pw })
      setCsrf(r.csrf)
      await qc.invalidateQueries({ queryKey: ['me'] })
      await qc.refetchQueries({ queryKey: ['me'] })
      nav(next, { replace: true })
    } catch (x) { fail(x) } finally { setBusy(false) }
  }
  return (
    <AuthPage side={t('login_side_t')} sideText={t('login_side_p')}>
      <h2 className="m-0 mb-1.5 text-2xl tracking-[-.02em]">{reauth ? t('reauth_t') : t('login')}</h2>
      <p className="m-0 mb-7 text-muted">{reauth ? t('reauth_p') : t('login_p')}</p>
      {err && <Notice kind="error">{err}</Notice>}
      <form className="flex flex-col gap-[18px]" onSubmit={submit}>
        <Field label={t('f_login')}><input className="field" value={login} onChange={e => setLogin(e.target.value)} autoComplete="username" required autoFocus maxLength={64} /></Field>
        <Field label={t('f_password')}><input className="field" type="password" value={pw} onChange={e => setPw(e.target.value)} autoComplete="current-password" required /></Field>
        <div><button className="btn btn-go" disabled={busy}>{t('login')} →</button></div>
      </form>
      {me.data && me.data.signup !== 'off' && <p className="mt-6 text-sm text-dim">{t('no_account')} <Link className="text-text underline underline-offset-3" to="/signup">{t('signup')}</Link></p>}
    </AuthPage>
  )
}

export function Signup() {
  const { t } = useI18n()
  const me = useMe()
  const qc = useQueryClient()
  const nav = useNavigate()
  const [sp] = useSearchParams()
  const invite = sp.get('invite') ?? ''
  const [f, setF] = useState({ login: '', name: '', email: '', password: '', password2: '' })
  const [busy, setBusy] = useState(false)
  const [err, fail, clear] = useErr()
  const mode = me.data?.signup
  const inv = useQuery({
    queryKey: ['invite', invite],
    queryFn: () => get<{ valid: boolean }>(`/invite?code=${encodeURIComponent(invite)}`),
    enabled: mode === 'invite' && invite !== '',
  })
  const valid: boolean | null = mode !== 'invite' ? null : !invite ? false : inv.isPending ? null : inv.data?.valid ?? false
  const set = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value })
  const submit = async (e: FormEvent) => {
    e.preventDefault()
    clear()
    if (f.password !== f.password2) { fail(new ApiError('err_pw_mismatch', 400)); return }
    setBusy(true)
    try {
      const r = await post<{ csrf: string }>('/signup', { invite, login: f.login, name: f.name, email: f.email, password: f.password })
      setCsrf(r.csrf)
      await qc.refetchQueries({ queryKey: ['me'] })
      nav('/account', { replace: true })
    } catch (x) { fail(x) } finally { setBusy(false) }
  }
  const form = mode === 'open' || (mode === 'invite' && valid)
  return (
    <AuthPage side={t('signup_side_t')} sideText={t('signup_side_p')}>
      <h2 className="m-0 mb-1.5 text-2xl tracking-[-.02em]">{t('signup')}</h2>
      <p className="m-0 mb-7 text-muted">
        {mode === 'off' ? t('signup_off') : mode === 'invite' && valid === false ? t('signup_need_invite') : mode === 'invite' ? t('signup_invited') : t('signup_open')}
      </p>
      {err && <Notice kind="error">{err}</Notice>}
      {form && (
        <form className="flex flex-col gap-[18px]" onSubmit={submit}>
          <Field label={t('f_login')}><input className="field" value={f.login} onChange={set('login')} autoComplete="username" required minLength={3} maxLength={64} autoFocus /></Field>
          <Field label={t('f_name')}><input className="field" value={f.name} onChange={set('name')} maxLength={64} autoComplete="name" /></Field>
          <Field label={t('f_email')}><input className="field" type="email" value={f.email} onChange={set('email')} maxLength={128} autoComplete="email" /></Field>
          <Field label={t('f_password')}><input className="field" type="password" value={f.password} onChange={set('password')} autoComplete="new-password" required minLength={8} /></Field>
          <Field label={t('f_password2')}><input className="field" type="password" value={f.password2} onChange={set('password2')} autoComplete="new-password" required minLength={8} /></Field>
          <p className="m-0 text-[13px] text-dim">{t('signup_hint')}</p>
          <div><button className="btn btn-go" disabled={busy}>{t('signup')} →</button></div>
        </form>
      )}
      <p className="mt-6 text-sm text-dim">{t('have_account')} <Link className="text-text underline underline-offset-3" to="/login">{t('login')}</Link></p>
    </AuthPage>
  )
}

export function NotFound() {
  const { t } = useI18n()
  return (
    <div className="wrap py-14">
      <p className="cap mb-3 text-run">404</p>
      <h1 className="m-0 mb-6 text-4xl font-bold tracking-[-.035em]">{t('notfound_t')}</h1>
      <Link className="btn btn-ghost" to="/">← {t('back')}</Link>
    </div>
  )
}
