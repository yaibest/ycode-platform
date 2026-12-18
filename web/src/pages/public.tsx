import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, Navigate, useNavigate, useSearchParams } from 'react-router'
import { ArrowRightIcon, CheckIcon, LockIcon, MailCheckIcon, ServerIcon, ShieldCheckIcon, TerminalIcon } from 'lucide-react'
import { ApiError, canSignup, get, githubGo, post, setCsrf, useMe, type Plan } from '@/lib/api'
import { bytes, kbps, price } from '@/lib/format'
import { useI18n } from '@/lib/i18n'
import { solvePow } from '@/lib/pow'
import { Brand, GitHubIcon } from '@/components/brand'
import { CopyField, useErrText } from '@/components/common'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldSeparator } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Spinner } from '@/components/ui/spinner'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

export function LangSwitch() {
  const { lang, setLang } = useI18n()
  return (
    <ToggleGroup type="single" size="sm" variant="outline" value={lang} onValueChange={v => v && setLang(v as 'en' | 'zh')}>
      <ToggleGroupItem value="en" className="px-2.5 font-mono text-xs">EN</ToggleGroupItem>
      <ToggleGroupItem value="zh" className="px-2.5 text-xs">中文</ToggleGroupItem>
    </ToggleGroup>
  )
}

function TopBar() {
  const { t } = useI18n()
  const me = useMe()
  return (
    <header className="sticky top-0 z-20 border-b bg-background/80 backdrop-blur">
      <div className="mx-auto flex h-16 max-w-6xl items-center gap-4 px-4 md:px-6">
        <Link to="/" className="min-w-0"><Brand name={me.data?.platform.name} /></Link>
        <div className="ml-auto flex items-center gap-2">
          <LangSwitch />
          {me.data?.user ? <Button asChild size="sm"><Link to="/app">{t('open_app')}<ArrowRightIcon data-icon="inline-end" /></Link></Button> : (
            <>
              <Button asChild variant="ghost" size="sm"><Link to="/login">{t('login')}</Link></Button>
              {canSignup(me.data) && <Button asChild size="sm"><Link to="/signup">{t('signup')}</Link></Button>}
            </>
          )}
        </div>
      </div>
    </header>
  )
}

export function Pricing({ plans, current, action }: { plans: Plan[]; current?: number; action?: (p: Plan) => ReactNode }) {
  const { t, lang } = useI18n()
  return (
    <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
      {plans.map(p => {
        const cheapest = (p.prices ?? []).slice().sort((a, b) => a.amount / a.months - b.amount / b.months)[0]
        return (
          <Card key={p.level} className={p.level === current ? 'border-brand/60 ring-1 ring-brand/30' : undefined}>
            <CardHeader>
              <CardDescription className="flex items-center gap-2"><span className="cap">{t('level')} {p.level}</span>{p.level === current && <Badge variant="secondary">{t('current_plan')}</Badge>}</CardDescription>
              <CardTitle className="flex items-center gap-2 text-xl">{p.name}{p.custom && <Badge variant="secondary">{t('offered_to_you')}</Badge>}</CardTitle>
              <div className="pt-1">
                {p.level === 0 || !cheapest ? <span className="text-2xl font-semibold">{t('free')}</span> : (
                  <span className="text-2xl font-semibold">{price(cheapest.amount / cheapest.months, cheapest.currency, lang)}<span className="text-sm font-normal text-muted-foreground"> / {t('month')}</span></span>
                )}
              </div>
              {p.desc && <CardDescription>{p.desc}</CardDescription>}
            </CardHeader>
            <CardContent className="flex flex-col gap-2 text-sm">
              {[
                p.monthly_bytes > 0 ? t('feat_bytes', { n: bytes(p.monthly_bytes) }) : t('feat_bytes_unlimited'),
                p.relay_kbps > 0 ? t('feat_kbps', { n: kbps(p.relay_kbps) }) : t('feat_kbps_unlimited'),
                p.max_hosts > 0 ? t('feat_hosts', { n: p.max_hosts }) : t('feat_hosts_unlimited'),
                t('feat_e2e'),
              ].map(f => <div key={f} className="flex items-start gap-2"><CheckIcon className="mt-0.5 size-4 flex-none text-success" /><span>{f}</span></div>)}
              {(p.prices?.length ?? 0) > 1 && <p className="pt-1 text-xs text-muted-foreground">{p.prices!.map(x => `${x.months} ${t('months_short')}: ${price(x.amount, x.currency, lang)}`).join(' · ')}</p>}
            </CardContent>
            {action && <CardFooter className="mt-auto">{action(p)}</CardFooter>}
          </Card>
        )
      })}
    </div>
  )
}

export function Landing() {
  const { t } = useI18n()
  const me = useMe()
  const plans = useQuery({ queryKey: ['plans'], queryFn: () => get<{ plans: Plan[]; contact: string }>('/plans') })
  const feats = [
    [ServerIcon, 'land_f1_t', 'land_f1_p'],
    [ShieldCheckIcon, 'land_f2_t', 'land_f2_p'],
    [TerminalIcon, 'land_f3_t', 'land_f3_p'],
  ] as const
  return (
    <div className="flex min-h-svh flex-col">
      <TopBar />
      <section className="relative overflow-hidden border-b">
        <div aria-hidden className="pointer-events-none absolute inset-0 bg-[radial-gradient(60%_70%_at_75%_20%,rgba(106,165,255,.12),transparent_60%)]" />
        <div className="relative mx-auto grid max-w-6xl items-center gap-12 px-4 py-20 md:px-6 md:py-28 lg:grid-cols-[1.2fr_1fr]">
          <div className="flex flex-col gap-6">
            <span className="cap text-brand">{t('land_cap')}</span>
            <h1 className="text-4xl font-bold tracking-tight text-balance md:text-6xl">{t('land_title')}</h1>
            <p className="max-w-xl text-lg text-muted-foreground">{t('land_lead')}</p>
            <div className="flex flex-wrap gap-3">
              {me.data?.user
                ? <Button asChild size="lg"><Link to="/app">{t('open_app')}<ArrowRightIcon data-icon="inline-end" /></Link></Button>
                : <>
                    {canSignup(me.data) && <Button asChild size="lg"><Link to="/signup">{t('get_started')}<ArrowRightIcon data-icon="inline-end" /></Link></Button>}
                    <Button asChild size="lg" variant="outline"><Link to="/login">{t('login')}</Link></Button>
                  </>}
            </div>
          </div>
          <Card className="font-mono text-[13px] leading-7">
            <CardContent className="flex flex-col">
              <div className="truncate"><span className="text-dim">$</span> ycode remote platform import <span className="text-brand">ycode://platform/…</span></div>
              <div><span className="text-success">✓</span> {t('land_t1')}</div>
              <div className="truncate"><span className="text-dim">$</span> ycode remote claim <span className="text-brand">K7QM-4XWP-9HRD</span></div>
              <div><span className="text-success">✓</span> {t('land_t2')}</div>
              <div><span className="text-dim">$</span> ycode remote pair</div>
              <div className="truncate"><span className="text-success">✓</span> ycode://pair/…</div>
            </CardContent>
          </Card>
        </div>
      </section>
      <section className="mx-auto grid w-full max-w-6xl gap-4 px-4 py-16 md:grid-cols-3 md:px-6">
        {feats.map(([Icon, ti, p]) => (
          <Card key={ti}>
            <CardHeader>
              <div className="mb-2 flex size-9 items-center justify-center rounded-md border bg-secondary"><Icon /></div>
              <CardTitle>{t(ti)}</CardTitle>
              <CardDescription>{t(p)}</CardDescription>
            </CardHeader>
          </Card>
        ))}
      </section>
      {me.data?.platform.link && (
        <section className="mx-auto w-full max-w-6xl px-4 pb-16 md:px-6">
          <Card>
            <CardHeader>
              <span className="cap text-brand">{t('land_use_cap')}</span>
              <CardTitle>{t('land_use_t')}</CardTitle>
              <CardDescription>{t('land_use_p')}</CardDescription>
            </CardHeader>
            <CardContent><CopyField value={me.data.platform.link} /></CardContent>
          </Card>
        </section>
      )}
      {(plans.data?.plans.length ?? 0) > 0 && (
        <section id="pricing" className="mx-auto w-full max-w-6xl px-4 pb-20 md:px-6">
          <div className="mb-6 flex flex-col gap-1">
            <span className="cap text-brand">{t('pricing_cap')}</span>
            <h2 className="text-2xl font-semibold tracking-tight">{t('pricing_t')}</h2>
            <p className="text-sm text-muted-foreground">{t('pricing_p')}</p>
          </div>
          <Pricing plans={plans.data!.plans} />
        </section>
      )}
      <footer className="mt-auto border-t">
        <div className="mx-auto flex max-w-6xl flex-wrap justify-between gap-2 px-4 py-6 text-xs text-muted-foreground md:px-6">
          <span>{me.data?.platform.name} · {t('footer_what')}</span>
          <span className="font-mono tracking-[.12em]">YCODE · PLATFORM</span>
        </div>
      </footer>
    </div>
  )
}

/** the log in / sign up page: a card in the middle */
function AuthLayout({ title, description, children, footer }: { title: string; description?: string; children: ReactNode; footer?: ReactNode }) {
  const me = useMe()
  return (
    <div className="relative flex min-h-svh flex-col items-center justify-center gap-6 p-4 md:p-10">
      <div aria-hidden className="pointer-events-none absolute inset-0 bg-[radial-gradient(50%_50%_at_50%_0%,rgba(106,165,255,.10),transparent_70%)]" />
      <div className="absolute top-4 right-4"><LangSwitch /></div>
      <Link to="/" className="relative"><Brand name={me.data?.platform.name} /></Link>
      <Card className="relative w-full max-w-sm">
        <CardHeader>
          <CardTitle className="text-xl">{title}</CardTitle>
          {description && <CardDescription>{description}</CardDescription>}
        </CardHeader>
        <CardContent>{children}</CardContent>
      </Card>
      {footer && <div className="relative text-center text-sm text-muted-foreground">{footer}</div>}
    </div>
  )
}

function useSubmit() {
  const err = useErrText()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const run = async (fn: () => Promise<void>) => {
    setBusy(true)
    setError('')
    try { await fn() } catch (e) { setError(err(e)) } finally { setBusy(false) }
  }
  return { busy, error, setError, run }
}

function FormError({ text }: { text: string }) {
  if (!text) return null
  return <Alert variant="destructive"><AlertDescription>{text}</AlertDescription></Alert>
}

function SubmitButton({ busy, children }: { busy: boolean; children: ReactNode }) {
  return <Button type="submit" className="w-full" disabled={busy}>{busy && <Spinner data-icon="inline-start" />}{children}</Button>
}

function safeNext(n: string | null) { return n && n.startsWith('/') && !n.startsWith('//') ? n : '/app' }

/** "Continue with GitHub": to GitHub and back (log in, or sign up by the platform's rules; an invite carried) */
function GitHubButton({ invite, next }: { invite?: string; next?: string }) {
  const { t } = useI18n()
  const f = useSubmit()
  return (
    <>
      <FormError text={f.error} />
      <Button type="button" variant="outline" className="w-full" disabled={f.busy} onClick={() => f.run(() => githubGo('login', { invite, next }))}>
        {f.busy ? <Spinner data-icon="inline-start" /> : <GitHubIcon data-icon="inline-start" />}{t('github_continue')}
      </Button>
    </>
  )
}

function OrSeparator() {
  const { t } = useI18n()
  return <FieldSeparator className="*:data-[slot=field-separator-content]:bg-card">{t('or')}</FieldSeparator>
}

/** ?error= from the way back from GitHub, translated (a key only) */
function useBackError() {
  const { t } = useI18n()
  const [sp] = useSearchParams()
  const e = sp.get('error') ?? ''
  return /^err_[a-z_]+$/.test(e) ? t(e) : ''
}

export function Login() {
  const { t } = useI18n()
  const me = useMe()
  const qc = useQueryClient()
  const nav = useNavigate()
  const [sp] = useSearchParams()
  const next = safeNext(sp.get('next'))
  const reauth = sp.has('reauth')
  const [login, setLogin] = useState('')
  const [pw, setPw] = useState('')
  const [unverified, setUnverified] = useState(false)
  const f = useSubmit()
  const backErr = useBackError()
  const auth = me.data?.auth
  const pwOn = !auth || auth.password_login
  if (me.data?.user && !reauth) return <Navigate to={next} replace />
  const submit = (e: FormEvent) => {
    e.preventDefault()
    setUnverified(false)
    f.run(async () => {
      try {
        const pow = me.data?.captcha_login ? await solvePow() : undefined
        const r = await post<{ csrf: string }>('/login', { login, password: pw, pow })
        setCsrf(r.csrf)
        await qc.resetQueries({ queryKey: ['me'] })
        nav(next, { replace: true })
      } catch (e) {
        if (e instanceof ApiError && e.key === 'err_unverified') setUnverified(true)
        if (e instanceof ApiError && (e.key === 'err_credentials' || e.key === 'err_captcha')) qc.invalidateQueries({ queryKey: ['me'] })
        throw e
      }
    })
  }
  return (
    <AuthLayout title={reauth ? t('reauth_t') : t('login_t')} description={reauth ? t('reauth_p') : t('login_p')}
      footer={canSignup(me.data) && <>{t('no_account')} <Link className="text-foreground underline underline-offset-4" to="/signup">{t('signup')}</Link></>}>
      <FieldGroup>
        {backErr && !f.error && <FormError text={backErr} />}
        {auth?.github && <GitHubButton next={next} />}
        {auth?.github && pwOn && <OrSeparator />}
        {!pwOn && !auth?.github && <p className="text-sm text-muted-foreground">{t('no_login_way')}</p>}
      </FieldGroup>
      {pwOn && <form onSubmit={submit} className={auth?.github ? 'mt-6' : undefined}>
        <FieldGroup>
          <FormError text={f.error} />
          {unverified && <ResendVerify login={login} />}
          <Field>
            <FieldLabel htmlFor="login">{t('f_login_or_email')}</FieldLabel>
            <Input id="login" value={login} onChange={e => setLogin(e.target.value)} autoComplete="username" required autoFocus maxLength={128} />
          </Field>
          <Field>
            <div className="flex items-center">
              <FieldLabel htmlFor="password">{t('f_password')}</FieldLabel>
              {me.data?.reset && <Link to="/forgot" className="ml-auto text-xs text-muted-foreground underline-offset-4 hover:underline">{t('forgot')}</Link>}
            </div>
            <Input id="password" type="password" value={pw} onChange={e => setPw(e.target.value)} autoComplete="current-password" required />
          </Field>
          {me.data?.captcha_login && <FieldDescription className="flex items-center gap-1.5"><LockIcon className="size-3.5" />{t('captcha_note')}</FieldDescription>}
          <SubmitButton busy={f.busy}>{t('login')}</SubmitButton>
        </FieldGroup>
      </form>}
    </AuthLayout>
  )
}

function ResendVerify({ login }: { login: string }) {
  const { t } = useI18n()
  const me = useMe()
  const [sent, setSent] = useState(false)
  const send = async () => {
    const pow = me.data?.captcha_signup ? await solvePow() : undefined
    await post('/verify/resend', { login, pow }).catch(() => {})
    setSent(true)
  }
  return (
    <Alert>
      <MailCheckIcon />
      <AlertTitle>{t('unverified_t')}</AlertTitle>
      <AlertDescription className="flex flex-col items-start gap-2">
        {t('unverified_p')}
        {sent ? <span className="text-success">{t('resent')}</span> : <Button size="sm" variant="outline" type="button" onClick={send}>{t('resend')}</Button>}
      </AlertDescription>
    </Alert>
  )
}

export function Signup() {
  const { t } = useI18n()
  const me = useMe()
  const qc = useQueryClient()
  const nav = useNavigate()
  const [sp] = useSearchParams()
  const invite = sp.get('invite') ?? ''
  const [v, setV] = useState({ login: '', name: '', email: '', password: '', password2: '' })
  const [done, setDone] = useState<'' | 'verify' | 'pending'>('')
  const f = useSubmit()
  const mode = me.data?.signup
  const inv = useQuery({ queryKey: ['invite', invite], queryFn: () => get<{ valid: boolean }>(`/invite?code=${encodeURIComponent(invite)}`), enabled: mode === 'invite' && !!invite })
  const set = (k: keyof typeof v) => (e: React.ChangeEvent<HTMLInputElement>) => setV({ ...v, [k]: e.target.value })
  const allowed = mode === 'open' || (mode === 'invite' && inv.data?.valid)
  const auth = me.data?.auth
  const open = allowed && auth?.password_signup !== false
  const gh = allowed && !!auth?.github
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (v.password !== v.password2) { f.setError(t('err_pw_mismatch')); return }
    f.run(async () => {
      const pow = me.data?.captcha_signup ? await solvePow() : undefined
      const r = await post<{ csrf?: string; verify_sent?: boolean; pending?: boolean }>('/signup', { invite, login: v.login, name: v.name, email: v.email, password: v.password, pow })
      if (r.csrf) {
        setCsrf(r.csrf)
        await qc.resetQueries({ queryKey: ['me'] })
        nav('/app', { replace: true })
        return
      }
      setDone(r.verify_sent ? 'verify' : 'pending')
    })
  }
  if (done) return (
    <AuthLayout title={done === 'verify' ? t('check_mail_t') : t('pending_t')} description={done === 'verify' ? t('check_mail_p', { email: v.email }) : t('pending_p')}>
      <Button asChild variant="outline" className="w-full"><Link to="/login">{t('back_login')}</Link></Button>
    </AuthLayout>
  )
  const desc = mode === 'off' || (allowed && !open && !gh) ? t('signup_closed') : mode === 'invite' && !inv.data?.valid ? (invite && inv.isPending ? '' : t('signup_need_invite')) : mode === 'invite' ? t('signup_invited') : !open ? t('signup_github_desc') : t('signup_open_desc')
  return (
    <AuthLayout title={t('signup_t')} description={desc}
      footer={<>{t('have_account')} <Link className="text-foreground underline underline-offset-4" to="/login">{t('login')}</Link></>}>
      {gh && <FieldGroup className={open ? 'mb-6' : undefined}>
        <GitHubButton invite={invite || undefined} />
        {open && <OrSeparator />}
      </FieldGroup>}
      {open ? (
        <form onSubmit={submit}>
          <FieldGroup>
            <FormError text={f.error} />
            <Field>
              <FieldLabel htmlFor="s-login">{t('f_login')}</FieldLabel>
              <Input id="s-login" value={v.login} onChange={set('login')} autoComplete="username" required minLength={3} maxLength={64} autoFocus />
            </Field>
            <Field>
              <FieldLabel htmlFor="s-email">{me.data?.email_wanted ? t('f_email') : t('f_email_opt')}</FieldLabel>
              <Input id="s-email" type="email" value={v.email} onChange={set('email')} autoComplete="email" required={me.data?.email_wanted} maxLength={128} />
              {(me.data?.domains?.length ?? 0) > 0 && <FieldDescription>{t('domains_only', { d: me.data!.domains!.join(', ') })}</FieldDescription>}
              {me.data?.email_verify && <FieldDescription>{t('email_verify_note')}</FieldDescription>}
            </Field>
            <Field>
              <FieldLabel htmlFor="s-name">{t('f_name')}</FieldLabel>
              <Input id="s-name" value={v.name} onChange={set('name')} autoComplete="name" maxLength={64} />
            </Field>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="s-pw">{t('f_password')}</FieldLabel>
                <Input id="s-pw" type="password" value={v.password} onChange={set('password')} autoComplete="new-password" required minLength={8} />
              </Field>
              <Field>
                <FieldLabel htmlFor="s-pw2">{t('f_password2')}</FieldLabel>
                <Input id="s-pw2" type="password" value={v.password2} onChange={set('password2')} autoComplete="new-password" required minLength={8} />
              </Field>
            </div>
            <FieldDescription>{t('pw_hint')}{me.data?.captcha_signup ? ' ' + t('captcha_note') : ''}</FieldDescription>
            <SubmitButton busy={f.busy}>{f.busy && me.data?.captcha_signup ? t('checking') : t('signup')}</SubmitButton>
          </FieldGroup>
        </form>
      ) : !gh && <Button asChild variant="outline" className="w-full"><Link to="/login">{t('back_login')}</Link></Button>}
    </AuthLayout>
  )
}

export function Forgot() {
  const { t } = useI18n()
  const me = useMe()
  const [login, setLogin] = useState('')
  const [sent, setSent] = useState(false)
  const f = useSubmit()
  const submit = (e: FormEvent) => {
    e.preventDefault()
    f.run(async () => {
      const pow = me.data?.captcha_signup ? await solvePow() : undefined
      await post('/reset/request', { login, pow })
      setSent(true)
    })
  }
  return (
    <AuthLayout title={t('forgot_t')} description={sent ? t('forgot_sent') : t('forgot_p')}
      footer={<Link className="text-foreground underline underline-offset-4" to="/login">{t('back_login')}</Link>}>
      {!sent && (
        <form onSubmit={submit}>
          <FieldGroup>
            <FormError text={f.error} />
            <Field>
              <FieldLabel htmlFor="f-login">{t('f_login_or_email')}</FieldLabel>
              <Input id="f-login" value={login} onChange={e => setLogin(e.target.value)} required autoFocus maxLength={128} />
            </Field>
            <SubmitButton busy={f.busy}>{t('send_link')}</SubmitButton>
          </FieldGroup>
        </form>
      )}
    </AuthLayout>
  )
}

export function Reset() {
  const { t } = useI18n()
  const [sp] = useSearchParams()
  const nav = useNavigate()
  const [pw, setPw] = useState('')
  const [pw2, setPw2] = useState('')
  const f = useSubmit()
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (pw !== pw2) { f.setError(t('err_pw_mismatch')); return }
    f.run(async () => {
      await post('/reset', { token: sp.get('token') ?? '', password: pw })
      nav('/login?reset=1', { replace: true })
    })
  }
  return (
    <AuthLayout title={t('reset_t')} description={t('reset_p')}>
      <form onSubmit={submit}>
        <FieldGroup>
          <FormError text={f.error} />
          <Field>
            <FieldLabel htmlFor="r-pw">{t('f_new_password')}</FieldLabel>
            <Input id="r-pw" type="password" value={pw} onChange={e => setPw(e.target.value)} autoComplete="new-password" required minLength={8} autoFocus />
          </Field>
          <Field>
            <FieldLabel htmlFor="r-pw2">{t('f_password2')}</FieldLabel>
            <Input id="r-pw2" type="password" value={pw2} onChange={e => setPw2(e.target.value)} autoComplete="new-password" required minLength={8} />
          </Field>
          <SubmitButton busy={f.busy}>{t('reset_go')}</SubmitButton>
        </FieldGroup>
      </form>
    </AuthLayout>
  )
}

export function Verify() {
  const { t } = useI18n()
  const [sp] = useSearchParams()
  const qc = useQueryClient()
  const nav = useNavigate()
  const err = useErrText()
  const [state, setState] = useState<'busy' | 'pending' | 'error'>('busy')
  const [msg, setMsg] = useState('')
  const once = useRef(false)
  useEffect(() => {
    if (once.current) return
    once.current = true
    post<{ csrf?: string; pending?: boolean }>('/verify', { token: sp.get('token') ?? '' }).then(async r => {
      if (r.csrf) {
        setCsrf(r.csrf)
        await qc.resetQueries({ queryKey: ['me'] })
        nav('/app', { replace: true })
      } else setState('pending')
    }, e => { setMsg(err(e)); setState('error') })
  }, [sp, qc, nav, err])
  return (
    <AuthLayout title={state === 'pending' ? t('pending_t') : state === 'error' ? t('verify_failed') : t('verifying')}
      description={state === 'pending' ? t('verified_pending') : msg}>
      {state === 'busy' ? <div className="flex justify-center py-4"><Spinner /></div>
        : <Button asChild variant="outline" className="w-full"><Link to="/login">{t('back_login')}</Link></Button>}
    </AuthLayout>
  )
}

export function NotFound() {
  const { t } = useI18n()
  return (
    <AuthLayout title={t('notfound_t')} description="404">
      <Button asChild variant="outline" className="w-full"><Link to="/">{t('back_home')}</Link></Button>
    </AuthLayout>
  )
}
