import { useEffect, useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import {
  ActivityIcon, BanIcon, CircleDollarSignIcon, CrownIcon, GaugeIcon, HourglassIcon, MailIcon, MonitorIcon, MoreHorizontalIcon,
  PlusIcon, SearchIcon, ServerIcon, Trash2Icon, UserCheckIcon, UsersIcon, WifiIcon,
} from 'lucide-react'
import {
  get, post, type AdminAccount, type AdminDevice, type Audit, type Call, type Device, type Invite, type Page, type Plan, type PlanData,
  type Price, type RelayNode, type Session, type Settings, type Stats, type SubRec, type Terminal, type UsagePeriod,
} from '@/lib/api'
import { ago, bytes, date, day, duration, kbps } from '@/lib/format'
import { useI18n } from '@/lib/i18n'
import { Confirm, CopyField, EmptyState, ErrorAlert, OnlineBadge, PageHeader, Pager, RowsSkeleton, StatCard, UsageBar, useActionToast } from '@/components/common'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel, FieldSeparator, FieldSet, FieldLegend } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

function useList(path: string, key: string) {
  const [sp, setSp] = useSearchParams()
  const q = sp.get('q') ?? ''
  const p = Math.max(1, Number(sp.get('p') ?? 1) || 1)
  const extra = sp.get('status') ?? ''
  const set = (nq: string, np: number, st = extra) => {
    const n = new URLSearchParams()
    if (nq) n.set('q', nq)
    if (np > 1) n.set('p', String(np))
    if (st) n.set('status', st)
    setSp(n)
  }
  return { q, p, status: extra, setQ: (v: string) => set(v, 1), setP: (v: number) => set(q, v), setStatus: (v: string) => set(q, 1, v), key: [key, q, p, extra], url: `${path}?q=${encodeURIComponent(q)}&p=${p}${extra ? `&status=${extra}` : ''}` }
}

function Search({ value, onSearch, placeholder }: { value: string; onSearch: (v: string) => void; placeholder: string }) {
  const [v, setV] = useState(value)
  return (
    <form role="search" className="w-full max-w-sm" onSubmit={e => { e.preventDefault(); onSearch(v.trim()) }}>
      <InputGroup>
        <InputGroupInput value={v} onChange={e => setV(e.target.value)} placeholder={placeholder} aria-label={placeholder} />
        <InputGroupAddon><SearchIcon /></InputGroupAddon>
      </InputGroup>
    </form>
  )
}

function CallsTable({ rows }: { rows: Call[] }) {
  const { t } = useI18n()
  return (
    <Table>
      <TableHeader><TableRow><TableHead>{t('time')}</TableHead><TableHead>{t('caller')}</TableHead><TableHead>{t('callee')}</TableHead><TableHead>{t('result')}</TableHead><TableHead>{t('relay')}</TableHead><TableHead>{t('relayed')}</TableHead><TableHead>{t('duration')}</TableHead></TableRow></TableHeader>
      <TableBody>
        {rows.map(c => {
          const ok = !!c.accepted
          return (
            <TableRow key={c.call_id + c.start}>
              <TableCell>{date(c.start)}</TableCell>
              <TableCell><div className="font-mono text-xs">{c.caller}</div><div className="font-mono text-xs text-muted-foreground">{c.caller_ip}</div></TableCell>
              <TableCell><div className="font-mono text-xs">{c.callee}</div><div className="font-mono text-xs text-muted-foreground">{c.callee_ip}</div></TableCell>
              <TableCell><Badge variant={ok ? 'secondary' : 'destructive'}>{c.result || '—'}</Badge>{c.end_reason && <div className="pt-1 text-xs text-muted-foreground">{c.end_reason}</div>}</TableCell>
              <TableCell className="font-mono text-xs">{c.relays?.join(' / ') || '—'}</TableCell>
              <TableCell className="font-mono text-xs">{bytes(c.up + c.down)}</TableCell>
              <TableCell className="font-mono text-xs">{c.end && c.accepted ? duration(c.end - c.accepted) : '—'}</TableCell>
            </TableRow>
          )
        })}
      </TableBody>
    </Table>
  )
}

// ---- dashboard ----

export function Dashboard() {
  const { t } = useI18n()
  const s = useQuery({ queryKey: ['stats'], queryFn: () => get<Stats>('/admin/stats'), refetchInterval: 10_000 })
  const calls = useQuery({ queryKey: ['calls', 'recent'], queryFn: () => get<Page<Call>>('/admin/calls?limit=10'), refetchInterval: 30_000 })
  const d = s.data
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('dashboard')} description={t('dashboard_p')} />
      <ErrorAlert error={s.error} />
      {(d?.pending ?? 0) > 0 && (
        <Alert><HourglassIcon /><AlertTitle>{t('pending_n', { n: d!.pending })}</AlertTitle>
          <AlertDescription><Link className="underline underline-offset-4" to="/admin/accounts?status=pending">{t('review')}</Link></AlertDescription></Alert>
      )}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard label={t('s_hosts')} icon={MonitorIcon} loading={s.isPending} value={d?.nodes ?? 0} hint={t('s_hosts_p', { n: d?.enrolled ?? 0 })} />
        <StatCard label={t('s_devices')} icon={WifiIcon} loading={s.isPending} value={d?.clients ?? 0} hint={t('s_devices_p')} />
        <StatCard label={t('s_sessions')} icon={ActivityIcon} loading={s.isPending} value={d?.calls ?? 0} hint={t('s_sessions_p', { n: d?.allocs ?? 0 })} />
        <StatCard label={t('s_relayed')} icon={GaugeIcon} loading={s.isPending} value={bytes(d?.relayed_today ?? 0)} hint={t('s_relayed_p')} />
        <StatCard label={t('s_accounts')} icon={UsersIcon} loading={s.isPending} value={d?.accounts ?? 0} hint={t('s_accounts_p', { n: d?.pending ?? 0 })} />
        <StatCard label={t('s_paid')} icon={CircleDollarSignIcon} loading={s.isPending} value={d?.paid ?? 0} hint={t('s_paid_p')} />
        <StatCard label={t('s_exhausted')} icon={BanIcon} loading={s.isPending} value={d?.exhausted ?? 0} hint={t('s_exhausted_p')} />
        <StatCard label={t('s_nodes')} icon={ServerIcon} loading={s.isPending} value={d?.relay_nodes ?? 0} hint={t('s_nodes_p')} />
      </div>
      <Card>
        <CardHeader><CardTitle>{t('recent_calls')}</CardTitle><CardAction><Button asChild variant="outline" size="sm"><Link to="/admin/calls">{t('view_all')}</Link></Button></CardAction></CardHeader>
        <CardContent>{calls.isPending ? <RowsSkeleton /> : calls.data?.rows.length ? <CallsTable rows={calls.data.rows} /> : <EmptyState icon={ActivityIcon} title={t('no_calls')} />}</CardContent>
      </Card>
    </>
  )
}

// ---- devices ----

export function Devices() {
  const { t } = useI18n()
  const l = useList('/admin/devices', 'devices')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Page<AdminDevice>>(l.url) })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('devices')} description={t('devices_p')}>{r.data && <Badge variant="secondary">{r.data.total}</Badge>}</PageHeader>
      <Search value={l.q} onSearch={l.setQ} placeholder={t('devices_search')} />
      <ErrorAlert error={r.error} />
      <Card>
        <CardContent>
          {r.isPending ? <RowsSkeleton /> : !r.data?.rows.length ? <EmptyState icon={MonitorIcon} title={t('nothing_found')} /> : (
            <>
              <Table>
                <TableHeader><TableRow><TableHead>{t('number')}</TableHead><TableHead>{t('name')}</TableHead><TableHead>{t('owner')}</TableHead><TableHead>{t('status')}</TableHead><TableHead>{t('last_seen')}</TableHead><TableHead>{t('enrolled')}</TableHead></TableRow></TableHeader>
                <TableBody>
                  {r.data.rows.map(d => (
                    <TableRow key={d.number}>
                      <TableCell><Link className="font-mono text-brand hover:underline" to={`/admin/devices/${d.number}`}>{d.number}</Link></TableCell>
                      <TableCell className="max-w-[240px] truncate">{d.name || d.host || '—'}</TableCell>
                      <TableCell>{d.owner_login ? <Link className="hover:underline" to={`/admin/accounts/${d.owner}`}>{d.owner_login}</Link> : <span className="text-muted-foreground">—</span>}</TableCell>
                      <TableCell className="flex items-center gap-1.5">
                        <OnlineBadge online={d.online} />
                        {d.disabled && <Badge variant="destructive">{t('disabled')}</Badge>}
                        {d.frozen_till > Date.now() / 1000 && <Badge variant="outline">{t('frozen')}</Badge>}
                      </TableCell>
                      <TableCell>{ago(d.last_seen, t)}</TableCell>
                      <TableCell>{day(d.enrolled)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <Pager page={l.p} more={r.data.more} onPage={l.setP} />
            </>
          )}
        </CardContent>
      </Card>
    </>
  )
}

function Kv({ rows }: { rows: [string, React.ReactNode][] }) {
  return (
    <dl className="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-[minmax(120px,30%)_1fr]">
      {rows.map(([k, v]) => <div key={k} className="contents"><dt className="cap pt-0.5 text-muted-foreground">{k}</dt><dd className="min-w-0 break-words">{v}</dd></div>)}
    </dl>
  )
}

export function DeviceDetail() {
  const { t } = useI18n()
  const { num } = useParams()
  const qc = useQueryClient()
  const act = useActionToast()
  const [why, setWhy] = useState('')
  const r = useQuery({ queryKey: ['device', num], queryFn: () => get<{ device: AdminDevice; live: { ip: string; since: number; app: string } | null; shares: { locator: string; expires: number; uses: number }[]; calls: Call[] }>(`/admin/devices/${num}`), refetchInterval: 15_000 })
  const op = (o: string) => act(async () => { await post(`/admin/devices/${num}/${o}`, { why }); qc.invalidateQueries({ queryKey: ['device', num] }) })
  if (r.isPending) return <Skeleton className="h-64" />
  if (!r.data) return <ErrorAlert error={r.error} />
  const d = r.data.device
  const frozen = d.frozen_till > Date.now() / 1000
  return (
    <>
      <PageHeader eyebrow={`${t('devices')} · #${d.number}`} title={d.name || d.host || t('unnamed')} description={<OnlineBadge online={d.online} />}>
        {d.disabled ? <Button variant="outline" onClick={() => op('enable')}>{t('enable')}</Button> : (
          <Confirm title={t('disable_dev_t')} description={t('disable_dev_p')} action={t('disable')} onConfirm={() => op('disable')}
            trigger={<Button variant="destructive">{t('disable')}</Button>}>
            <Field><FieldLabel htmlFor="why">{t('reason')}</FieldLabel><Input id="why" value={why} onChange={e => setWhy(e.target.value)} maxLength={200} /></Field>
          </Confirm>
        )}
        {frozen && <Button variant="outline" onClick={() => op('unfreeze')}>{t('unfreeze')}</Button>}
        {d.owner && <Confirm title={t('clear_owner_t')} description={t('clear_owner_p')} action={t('clear_owner')} onConfirm={() => op('clear-owner')} trigger={<Button variant="outline">{t('clear_owner')}</Button>} />}
      </PageHeader>
      {d.disabled && <Alert variant="destructive"><BanIcon /><AlertTitle>{t('disabled')}</AlertTitle><AlertDescription>{d.disabled}</AlertDescription></Alert>}
      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader><CardTitle>{t('record')}</CardTitle></CardHeader>
          <CardContent>
            <Kv rows={[
              [t('number'), <span className="font-mono">{d.number}</span>], [t('model'), d.model || '—'], [t('serial'), <span className="font-mono text-xs">{d.serial || '—'}</span>],
              [t('key_gen'), d.key_gen], [t('enrolled'), date(d.enrolled)], [t('cert_until'), date(d.cert_until)], [t('host'), d.host || '—'],
              [t('owner'), d.owner_login ? <Link className="text-brand hover:underline" to={`/admin/accounts/${d.owner}`}>{d.owner_login}</Link> : '—'],
              ...(frozen ? [[t('frozen_until'), date(d.frozen_till)] as [string, string]] : []),
            ]} />
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle>{t('connection')}</CardTitle></CardHeader>
          <CardContent className="flex flex-col gap-6">
            {r.data.live ? <Kv rows={[[t('ip'), <span className="font-mono">{r.data.live.ip}</span>], [t('since'), date(r.data.live.since)], [t('program'), r.data.live.app || '—']]} />
              : <Kv rows={[[t('last_seen'), `${date(d.last_seen)} · ${ago(d.last_seen, t)}`]]} />}
            {r.data.shares.length > 0 && <Kv rows={r.data.shares.map(s => [s.locator, `${t('expires')} ${date(s.expires)} · ${t('uses_left')} ${s.uses}`] as [string, string])} />}
          </CardContent>
        </Card>
      </div>
      <Card>
        <CardHeader><CardTitle>{t('its_calls')}</CardTitle></CardHeader>
        <CardContent>{r.data.calls.length ? <CallsTable rows={r.data.calls} /> : <EmptyState icon={ActivityIcon} title={t('no_calls')} />}</CardContent>
      </Card>
    </>
  )
}

// ---- accounts ----

function NewAccount() {
  const { t } = useI18n()
  const nav = useNavigate()
  const act = useActionToast()
  const [open, setOpen] = useState(false)
  const [f, setF] = useState({ login: '', name: '', email: '', password: '', admin: false })
  const save = async (e: FormEvent) => {
    e.preventDefault()
    let id = ''
    if (await act(async () => { id = (await post<{ id: string }>('/admin/accounts', f)).id }, t('ok_created'))) { setOpen(false); nav(`/admin/accounts/${id}`) }
  }
  const set = (k: 'login' | 'name' | 'email' | 'password') => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value })
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild><Button><PlusIcon data-icon="inline-start" />{t('new_account')}</Button></DialogTrigger>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={save} className="flex flex-col gap-4">
          <DialogHeader><DialogTitle>{t('new_account')}</DialogTitle><DialogDescription>{t('new_account_p')}</DialogDescription></DialogHeader>
          <FieldGroup>
            <Field><FieldLabel htmlFor="na-login">{t('f_login')}</FieldLabel><Input id="na-login" value={f.login} onChange={set('login')} required minLength={3} maxLength={64} /></Field>
            <Field><FieldLabel htmlFor="na-name">{t('f_name')}</FieldLabel><Input id="na-name" value={f.name} onChange={set('name')} maxLength={64} /></Field>
            <Field><FieldLabel htmlFor="na-email">{t('f_email_opt')}</FieldLabel><Input id="na-email" type="email" value={f.email} onChange={set('email')} maxLength={128} /></Field>
            <Field><FieldLabel htmlFor="na-pw">{t('f_password')}</FieldLabel><Input id="na-pw" type="password" value={f.password} onChange={set('password')} required minLength={8} autoComplete="new-password" /></Field>
            <Field orientation="horizontal"><Checkbox id="na-admin" checked={f.admin} onCheckedChange={v => setF({ ...f, admin: v === true })} /><FieldLabel htmlFor="na-admin">{t('can_console')}</FieldLabel></Field>
          </FieldGroup>
          <DialogFooter><Button type="submit">{t('create')}</Button></DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function AccountStatus({ a }: { a: AdminAccount }) {
  const { t } = useI18n()
  return (
    <div className="flex flex-wrap gap-1">
      {a.admin && <Badge><CrownIcon data-icon="inline-start" />{t('admin')}</Badge>}
      {a.pending && <Badge variant="outline"><HourglassIcon data-icon="inline-start" />{t('pending')}</Badge>}
      {a.disabled && <Badge variant="destructive">{t('disabled')}</Badge>}
      {a.email && !a.verified && <Badge variant="outline">{t('unverified')}</Badge>}
    </div>
  )
}

export function Accounts() {
  const { t } = useI18n()
  const l = useList('/admin/accounts', 'accounts')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Page<AdminAccount>>(l.url) })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('accounts')} description={t('accounts_p')}><NewAccount /></PageHeader>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Tabs value={l.status || 'all'} onValueChange={v => l.setStatus(v === 'all' ? '' : v)}>
          <TabsList>
            <TabsTrigger value="all">{t('all')}</TabsTrigger>
            <TabsTrigger value="pending">{t('pending')}{(r.data?.pending ?? 0) > 0 && <Badge variant="secondary" className="ml-1">{r.data!.pending}</Badge>}</TabsTrigger>
            <TabsTrigger value="unverified">{t('unverified')}</TabsTrigger>
            <TabsTrigger value="disabled">{t('disabled')}</TabsTrigger>
            <TabsTrigger value="admin">{t('admins')}</TabsTrigger>
          </TabsList>
        </Tabs>
        <Search value={l.q} onSearch={l.setQ} placeholder={t('accounts_search')} />
      </div>
      <ErrorAlert error={r.error} />
      <Card>
        <CardContent>
          {r.isPending ? <RowsSkeleton /> : !r.data?.rows.length ? <EmptyState icon={UsersIcon} title={t('nothing_found')} /> : (
            <>
              <Table>
                <TableHeader><TableRow><TableHead>{t('account')}</TableHead><TableHead>{t('plan')}</TableHead><TableHead>{t('state')}</TableHead><TableHead>{t('computers')}</TableHead><TableHead>{t('created')}</TableHead></TableRow></TableHeader>
                <TableBody>
                  {r.data.rows.map(a => (
                    <TableRow key={a.id}>
                      <TableCell><Link className="font-medium text-brand hover:underline" to={`/admin/accounts/${a.id}`}>{a.login}</Link><div className="text-xs text-muted-foreground">{a.name}{a.email ? ` · ${a.email}` : ''}</div></TableCell>
                      <TableCell><Badge variant={a.level > 0 ? 'default' : 'secondary'}>{a.plan}</Badge>{a.level_until > 0 && <div className="pt-1 text-xs text-muted-foreground">{t('until', { d: day(a.level_until) })}</div>}</TableCell>
                      <TableCell><AccountStatus a={a} /></TableCell>
                      <TableCell className="font-mono">{a.devices}</TableCell>
                      <TableCell>{day(a.created)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              <Pager page={l.p} more={r.data.more} onPage={l.setP} />
            </>
          )}
        </CardContent>
      </Card>
    </>
  )
}

function SubscriptionDialog({ id, plan, plans, onDone }: { id: string; plan: PlanData; plans: Plan[]; onDone: () => void }) {
  const { t } = useI18n()
  const act = useActionToast()
  const [open, setOpen] = useState(false)
  const [level, setLevel] = useState(String(plan.level))
  const [months, setMonths] = useState('1')
  const [until, setUntil] = useState(plan.expires ? day(plan.expires) : '')
  const [note, setNote] = useState('')
  useEffect(() => {
    if (!open || !months) return
    const d = new Date(Math.max(Date.now(), plan.expires * 1000))
    d.setMonth(d.getMonth() + Number(months))
    setUntil(d.toISOString().slice(0, 10))
  }, [months, open, plan.expires])
  const save = async (e: FormEvent) => {
    e.preventDefault()
    const u = level === '0' || !until ? 0 : Math.floor(new Date(until + 'T23:59:59').getTime() / 1000)
    if (await act(() => post(`/admin/accounts/${id}/subscription`, { level: Number(level), until: u, note }), t('ok_saved'))) { setOpen(false); onDone() }
  }
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild><Button><CircleDollarSignIcon data-icon="inline-start" />{t('set_plan')}</Button></DialogTrigger>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={save} className="flex flex-col gap-4">
          <DialogHeader><DialogTitle>{t('set_plan')}</DialogTitle><DialogDescription>{t('set_plan_p')}</DialogDescription></DialogHeader>
          <FieldGroup>
            <Field>
              <FieldLabel>{t('plan')}</FieldLabel>
              <Select value={level} onValueChange={setLevel}>
                <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent><SelectGroup>{plans.map(p => <SelectItem key={p.level} value={String(p.level)}>{p.name} · {t('level')} {p.level}</SelectItem>)}</SelectGroup></SelectContent>
              </Select>
            </Field>
            {level !== '0' && (
              <>
                <Field>
                  <FieldLabel>{t('length')}</FieldLabel>
                  <ToggleGroup type="single" variant="outline" value={months} onValueChange={v => setMonths(v)}>
                    {['1', '3', '6', '12'].map(m => <ToggleGroupItem key={m} value={m}>{m} {t('months_short')}</ToggleGroupItem>)}
                  </ToggleGroup>
                </Field>
                <Field>
                  <FieldLabel htmlFor="sub-until">{t('until_col')}</FieldLabel>
                  <Input id="sub-until" type="date" value={until} onChange={e => { setUntil(e.target.value); setMonths('') }} />
                  <FieldDescription>{t('until_hint')}</FieldDescription>
                </Field>
              </>
            )}
            <Field><FieldLabel htmlFor="sub-note">{t('note')}</FieldLabel><Input id="sub-note" value={note} onChange={e => setNote(e.target.value)} maxLength={200} placeholder={t('note_ph')} /></Field>
          </FieldGroup>
          <DialogFooter><Button type="submit">{t('save')}</Button></DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

export function AccountDetail() {
  const { t } = useI18n()
  const { id } = useParams()
  const nav = useNavigate()
  const qc = useQueryClient()
  const act = useActionToast()
  const [why, setWhy] = useState('')
  const [tempPw, setTempPw] = useState('')
  const r = useQuery({ queryKey: ['acct', id], queryFn: () => get<{ account: AdminAccount; devices: Device[]; terminals: Terminal[]; sessions: Session[]; self: boolean; plan: PlanData; subs: SubRec[]; history: UsagePeriod[] }>(`/admin/accounts/${id}`) })
  const plans = useQuery({ queryKey: ['admin-plans'], queryFn: () => get<{ plans: Plan[] }>('/admin/plans') })
  const refresh = () => { qc.invalidateQueries({ queryKey: ['acct', id] }); qc.invalidateQueries({ queryKey: ['accounts'] }) }
  const op = (o: string) => act(async () => { const res = await post<{ password?: string }>(`/admin/accounts/${id}/${o}`, { why }); if (res.password) setTempPw(res.password); if (o === 'delete' || o === 'reject') nav('/admin/accounts'); else refresh() })
  if (r.isPending) return <Skeleton className="h-64" />
  if (!r.data) return <ErrorAlert error={r.error} />
  const { account: a, self } = r.data
  return (
    <>
      <PageHeader eyebrow={`${t('accounts')} · ${a.id}`} title={a.name} description={<span className="font-mono">{a.login}{a.email ? ` · ${a.email}` : ''}</span>}>
        {a.pending && <><Button onClick={() => op('approve')}><UserCheckIcon data-icon="inline-start" />{t('approve')}</Button>
          <Confirm title={t('reject_t')} description={t('reject_p')} action={t('reject')} onConfirm={() => op('reject')} trigger={<Button variant="destructive">{t('reject')}</Button>} /></>}
        {plans.data && <SubscriptionDialog id={a.id} plan={r.data.plan} plans={plans.data.plans} onDone={refresh} />}
        <DropdownMenu>
          <DropdownMenuTrigger asChild><Button variant="outline" size="icon" aria-label={t('more')}><MoreHorizontalIcon /></Button></DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuGroup>
              <Confirm title={t('reset_pw_t')} description={t('reset_pw_p')} action={t('reset_pw')} destructive={false} onConfirm={() => op('reset-password')}
                trigger={<DropdownMenuItem onSelect={e => e.preventDefault()}>{t('reset_pw')}</DropdownMenuItem>} />
              {a.email && !a.verified && <DropdownMenuItem onSelect={() => op('verify')}><MailIcon />{t('mark_verified')}</DropdownMenuItem>}
              {!self && (a.admin ? <DropdownMenuItem onSelect={() => op('unadmin')}>{t('unadmin')}</DropdownMenuItem> : <DropdownMenuItem onSelect={() => op('admin')}><CrownIcon />{t('make_admin')}</DropdownMenuItem>)}
              {!self && (a.disabled ? <DropdownMenuItem onSelect={() => op('enable')}>{t('enable')}</DropdownMenuItem> : (
                <Confirm title={t('disable_acc_t')} description={t('disable_acc_p')} action={t('disable')} onConfirm={() => op('disable')}
                  trigger={<DropdownMenuItem onSelect={e => e.preventDefault()}><BanIcon />{t('disable')}</DropdownMenuItem>}>
                  <Field><FieldLabel htmlFor="acc-why">{t('reason')}</FieldLabel><Input id="acc-why" value={why} onChange={e => setWhy(e.target.value)} maxLength={200} /></Field>
                </Confirm>
              ))}
            </DropdownMenuGroup>
            {!self && <><DropdownMenuSeparator />
              <Confirm title={t('delete_acc_t')} description={t('delete_acc_p')} action={t('delete')} onConfirm={() => op('delete')}
                trigger={<DropdownMenuItem variant="destructive" onSelect={e => e.preventDefault()}><Trash2Icon />{t('delete')}</DropdownMenuItem>} /></>}
          </DropdownMenuContent>
        </DropdownMenu>
      </PageHeader>
      <AccountStatus a={a} />
      {tempPw && <Alert><AlertTitle>{t('temp_pw')}</AlertTitle><AlertDescription className="w-full"><CopyField value={tempPw} className="mt-2" /></AlertDescription></Alert>}
      {a.disabled && <Alert variant="destructive"><BanIcon /><AlertTitle>{t('disabled')}</AlertTitle><AlertDescription>{a.disabled}</AlertDescription></Alert>}
      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader><CardTitle>{r.data.plan.name}</CardTitle><CardDescription>{t('level')} {r.data.plan.level}{r.data.plan.expires ? ` · ${t('until', { d: day(r.data.plan.expires) })}` : ''}</CardDescription></CardHeader>
          <CardContent className="flex flex-col gap-4">
            <UsageBar used={r.data.plan.used} quota={r.data.plan.quota} />
            <Kv rows={[[t('period'), `${day(r.data.plan.period_start)} – ${day(r.data.plan.period_end)}`], [t('speed'), r.data.plan.relay_kbps ? kbps(r.data.plan.relay_kbps) : t('unlimited')],
              [t('computers'), `${r.data.devices.length}${r.data.plan.max_hosts ? ` / ${r.data.plan.max_hosts}` : ''}`], [t('created'), date(a.created)]]} />
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle>{t('sub_history')}</CardTitle></CardHeader>
          <CardContent>
            {!r.data.subs.length ? <p className="text-sm text-muted-foreground">{t('no_subs')}</p> : (
              <Table>
                <TableHeader><TableRow><TableHead>{t('when')}</TableHead><TableHead>{t('level')}</TableHead><TableHead>{t('until_col')}</TableHead><TableHead>{t('source')}</TableHead></TableRow></TableHeader>
                <TableBody>{r.data.subs.map((s, i) => <TableRow key={i}><TableCell>{date(s.at)}</TableCell><TableCell>{s.level}</TableCell><TableCell>{s.until ? day(s.until) : '—'}</TableCell><TableCell><Badge variant="outline">{t(`src_${s.source}`)}</Badge>{s.note && <div className="pt-1 text-xs text-muted-foreground">{s.note}</div>}</TableCell></TableRow>)}</TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
      </div>
      <Card>
        <CardHeader><CardTitle>{t('computers')}</CardTitle></CardHeader>
        <CardContent>
          {!r.data.devices.length ? <p className="text-sm text-muted-foreground">{t('no_computers')}</p> : (
            <Table>
              <TableHeader><TableRow><TableHead>{t('number')}</TableHead><TableHead>{t('name')}</TableHead><TableHead>{t('status')}</TableHead><TableHead>{t('last_seen')}</TableHead></TableRow></TableHeader>
              <TableBody>{r.data.devices.map(d => <TableRow key={d.number}><TableCell><Link className="font-mono text-brand hover:underline" to={`/admin/devices/${d.number}`}>{d.number}</Link></TableCell><TableCell>{d.name || d.host || '—'}</TableCell><TableCell><OnlineBadge online={d.online} /></TableCell><TableCell>{ago(d.last_seen, t)}</TableCell></TableRow>)}</TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </>
  )
}

// ---- plans ----

function PlanDialog({ plan, onDone, trigger }: { plan?: Plan; onDone: () => void; trigger: React.ReactNode }) {
  const { t } = useI18n()
  const act = useActionToast()
  const [open, setOpen] = useState(false)
  const blank: Plan = { level: 1, name: '', desc: '', monthly_bytes: 10 << 30, relay_kbps: 0, max_hosts: 0, prices: [{ months: 1, currency: 'USD', amount: 500 }], public: true }
  const [p, setP] = useState<Plan>(plan ?? blank)
  const [gb, setGb] = useState(String((plan ?? blank).monthly_bytes / (1 << 30)))
  useEffect(() => { if (open) { const x = plan ?? blank; setP(x); setGb(String(+(x.monthly_bytes / (1 << 30)).toFixed(2))) } }, [open]) // eslint-disable-line
  const setPrice = (i: number, k: keyof Price, v: string) => setP({ ...p, prices: (p.prices ?? []).map((x, j) => j === i ? { ...x, [k]: k === 'currency' ? v.toUpperCase() : k === 'amount' ? Math.round(Number(v) * 100) : Number(v) } : x) })
  const save = async (e: FormEvent) => {
    e.preventDefault()
    const body = { ...p, monthly_bytes: Math.round(Number(gb) * (1 << 30)) }
    if (await act(() => post('/admin/plans', body), t('ok_saved'))) { setOpen(false); onDone() }
  }
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>{trigger}</DialogTrigger>
      <DialogContent className="max-h-[90svh] overflow-y-auto sm:max-w-lg">
        <form onSubmit={save} className="flex flex-col gap-4">
          <DialogHeader><DialogTitle>{plan ? t('edit_plan') : t('new_plan')}</DialogTitle><DialogDescription>{t('plan_dialog_p')}</DialogDescription></DialogHeader>
          <FieldGroup>
            <div className="grid grid-cols-[96px_1fr] gap-4">
              <Field><FieldLabel htmlFor="pl-level">{t('level')}</FieldLabel><Input id="pl-level" type="number" min={0} max={99} value={p.level} disabled={!!plan} onChange={e => setP({ ...p, level: Number(e.target.value) })} /></Field>
              <Field><FieldLabel htmlFor="pl-name">{t('name')}</FieldLabel><Input id="pl-name" value={p.name} onChange={e => setP({ ...p, name: e.target.value })} required maxLength={40} /></Field>
            </div>
            <Field><FieldLabel htmlFor="pl-desc">{t('description')}</FieldLabel><Textarea id="pl-desc" value={p.desc ?? ''} onChange={e => setP({ ...p, desc: e.target.value })} maxLength={300} rows={2} /></Field>
            <div className="grid gap-4 sm:grid-cols-3">
              <Field><FieldLabel htmlFor="pl-gb">{t('monthly_gb')}</FieldLabel><Input id="pl-gb" type="number" min={0} step="0.01" value={gb} onChange={e => setGb(e.target.value)} /><FieldDescription>{t('zero_unlimited')}</FieldDescription></Field>
              <Field><FieldLabel htmlFor="pl-kbps">{t('speed_kbps')}</FieldLabel><Input id="pl-kbps" type="number" min={0} value={p.relay_kbps} onChange={e => setP({ ...p, relay_kbps: Number(e.target.value) })} /><FieldDescription>{t('zero_unlimited')}</FieldDescription></Field>
              <Field><FieldLabel htmlFor="pl-hosts">{t('max_hosts')}</FieldLabel><Input id="pl-hosts" type="number" min={0} value={p.max_hosts} onChange={e => setP({ ...p, max_hosts: Number(e.target.value) })} /><FieldDescription>{t('zero_unlimited')}</FieldDescription></Field>
            </div>
            <Field><FieldLabel htmlFor="pl-tiers">{t('tiers')}</FieldLabel><Input id="pl-tiers" value={(p.tiers ?? []).join(', ')} onChange={e => setP({ ...p, tiers: e.target.value.split(',').map(x => x.trim()).filter(Boolean) })} placeholder="standard, premium" /><FieldDescription>{t('tiers_p')}</FieldDescription></Field>
            {p.level > 0 && (
              <FieldSet>
                <FieldLegend variant="label">{t('prices')}</FieldLegend>
                <FieldDescription>{t('prices_p')}</FieldDescription>
                <div className="flex flex-col gap-2">
                  {(p.prices ?? []).map((x, i) => (
                    <div key={i} className="grid grid-cols-[80px_80px_1fr_auto] items-center gap-2">
                      <Input aria-label={t('months')} type="number" min={1} max={120} value={x.months} onChange={e => setPrice(i, 'months', e.target.value)} />
                      <Input aria-label={t('currency')} value={x.currency} maxLength={3} onChange={e => setPrice(i, 'currency', e.target.value)} />
                      <Input aria-label={t('amount')} type="number" min={0} step="0.01" value={x.amount / 100} onChange={e => setPrice(i, 'amount', e.target.value)} />
                      <Button type="button" variant="ghost" size="icon-sm" aria-label={t('delete')} onClick={() => setP({ ...p, prices: (p.prices ?? []).filter((_, j) => j !== i) })}><Trash2Icon /></Button>
                    </div>
                  ))}
                  <Button type="button" variant="outline" size="sm" className="self-start" onClick={() => setP({ ...p, prices: [...(p.prices ?? []), { months: 12, currency: p.prices?.[0]?.currency ?? 'USD', amount: 5000 }] })}><PlusIcon data-icon="inline-start" />{t('add_price')}</Button>
                </div>
              </FieldSet>
            )}
            <FieldSeparator />
            <Field orientation="horizontal"><FieldContent><FieldLabel htmlFor="pl-public">{t('public')}</FieldLabel><FieldDescription>{t('public_p')}</FieldDescription></FieldContent><Switch id="pl-public" checked={p.public} onCheckedChange={v => setP({ ...p, public: v })} /></Field>
            {p.level > 0 && <Field orientation="horizontal"><FieldContent><FieldLabel htmlFor="pl-off">{t('off')}</FieldLabel><FieldDescription>{t('off_p')}</FieldDescription></FieldContent><Switch id="pl-off" checked={!!p.off} onCheckedChange={v => setP({ ...p, off: v })} /></Field>}
          </FieldGroup>
          <DialogFooter><Button type="submit">{t('save')}</Button></DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

export function Plans() {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const r = useQuery({ queryKey: ['admin-plans'], queryFn: () => get<{ plans: Plan[] }>('/admin/plans') })
  const refresh = () => qc.invalidateQueries({ queryKey: ['admin-plans'] })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('plans')} description={t('plans_p')}>
        <PlanDialog onDone={refresh} trigger={<Button><PlusIcon data-icon="inline-start" />{t('new_plan')}</Button>} />
      </PageHeader>
      <ErrorAlert error={r.error} />
      {r.isPending ? <Skeleton className="h-48" /> : (
        <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
          {r.data?.plans.map(p => (
            <Card key={p.level}>
              <CardHeader>
                <CardDescription className="flex items-center gap-2"><span className="cap">{t('level')} {p.level}</span>{!p.public && <Badge variant="outline">{t('hidden')}</Badge>}{p.off && <Badge variant="destructive">{t('off')}</Badge>}</CardDescription>
                <CardTitle className="text-lg">{p.name}</CardTitle>
                {p.desc && <CardDescription>{p.desc}</CardDescription>}
                <CardAction><Badge variant="secondary"><UsersIcon data-icon="inline-start" />{p.accounts ?? 0}</Badge></CardAction>
              </CardHeader>
              <CardContent>
                <Kv rows={[[t('monthly'), p.monthly_bytes ? bytes(p.monthly_bytes) : t('unlimited')], [t('speed'), p.relay_kbps ? kbps(p.relay_kbps) : t('unlimited')],
                  [t('max_hosts'), p.max_hosts || t('unlimited')], [t('tiers'), (p.tiers ?? []).length ? (p.tiers ?? []).join(', ') : t('all_tiers')], [t('prices'), (p.prices ?? []).length ? (p.prices ?? []).map(x => `${x.months}${t('months_short')} ${new Intl.NumberFormat(lang === 'zh' ? 'zh-CN' : 'en-US', { style: 'currency', currency: x.currency }).format(x.amount / 100)}`).join(' · ') : t('free')]]} />
              </CardContent>
              <CardFooter className="mt-auto gap-2">
                <PlanDialog plan={p} onDone={refresh} trigger={<Button variant="outline" size="sm">{t('edit')}</Button>} />
                {p.level > 0 && <Confirm title={t('delete_plan_t')} description={t('delete_plan_p')} action={t('delete')} onConfirm={async () => { await act(() => post(`/admin/plans/${p.level}/delete`)); refresh() }}
                  trigger={<Button variant="ghost" size="sm">{t('delete')}</Button>} />}
              </CardFooter>
            </Card>
          ))}
        </div>
      )}
    </>
  )
}

export function Subscriptions() {
  const { t } = useI18n()
  const r = useQuery({ queryKey: ['sublog'], queryFn: () => get<{ rows: SubRec[] }>('/admin/subscriptions') })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('subscriptions')} description={t('subscriptions_p')} />
      <ErrorAlert error={r.error} />
      <Card>
        <CardContent>
          {r.isPending ? <RowsSkeleton /> : !r.data?.rows.length ? <EmptyState icon={CircleDollarSignIcon} title={t('no_subs')} /> : (
            <Table>
              <TableHeader><TableRow><TableHead>{t('when')}</TableHead><TableHead>{t('account')}</TableHead><TableHead>{t('level')}</TableHead><TableHead>{t('until_col')}</TableHead><TableHead>{t('source')}</TableHead><TableHead>{t('by')}</TableHead></TableRow></TableHeader>
              <TableBody>{r.data.rows.map((s, i) => (
                <TableRow key={i}>
                  <TableCell>{date(s.at)}</TableCell>
                  <TableCell><Link className="text-brand hover:underline" to={`/admin/accounts/${s.account}`}>{s.login || s.account}</Link></TableCell>
                  <TableCell>{s.level}</TableCell><TableCell>{s.until ? day(s.until) : '—'}</TableCell>
                  <TableCell><Badge variant="outline">{t(`src_${s.source}`)}</Badge>{s.note && <div className="pt-1 text-xs text-muted-foreground">{s.note}</div>}</TableCell>
                  <TableCell>{s.by_login || '—'}</TableCell>
                </TableRow>
              ))}</TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </>
  )
}

// ---- invites ----

export function Invites() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const [f, setF] = useState({ uses: 1, days: 7, note: '' })
  const [link, setLink] = useState('')
  const r = useQuery({ queryKey: ['invites'], queryFn: () => get<{ rows: Invite[]; signup: string }>('/admin/invites') })
  const make = useMutation({ mutationFn: () => post<{ link: string }>('/admin/invites', f), onSuccess: res => { setLink(res.link); qc.invalidateQueries({ queryKey: ['invites'] }) } })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('invites')} description={t('invites_p')}>{r.data && <Badge variant="secondary">{t(`signup_${r.data.signup}`)}</Badge>}</PageHeader>
      {link && <Alert><AlertTitle>{t('invite_link')}</AlertTitle><AlertDescription className="w-full"><CopyField value={link} className="mt-2" /></AlertDescription></Alert>}
      <Card>
        <CardHeader><CardTitle>{t('new_invite')}</CardTitle></CardHeader>
        <CardContent>
          <form className="grid items-end gap-4 md:grid-cols-[120px_160px_1fr_auto]" onSubmit={e => { e.preventDefault(); make.mutate() }}>
            <Field><FieldLabel htmlFor="iv-uses">{t('uses')}</FieldLabel><Input id="iv-uses" type="number" min={1} max={1000} value={f.uses} onChange={e => setF({ ...f, uses: Number(e.target.value) })} /></Field>
            <Field><FieldLabel htmlFor="iv-days">{t('valid_days')}</FieldLabel><Input id="iv-days" type="number" min={0} max={365} value={f.days} onChange={e => setF({ ...f, days: Number(e.target.value) })} /></Field>
            <Field><FieldLabel htmlFor="iv-note">{t('note')}</FieldLabel><Input id="iv-note" value={f.note} onChange={e => setF({ ...f, note: e.target.value })} maxLength={80} /></Field>
            <Button type="submit" disabled={make.isPending}>{t('make_link')}</Button>
          </form>
        </CardContent>
      </Card>
      <Card>
        <CardContent>
          {r.isPending ? <RowsSkeleton /> : !r.data?.rows.length ? <EmptyState icon={MailIcon} title={t('no_invites')} /> : (
            <Table>
              <TableHeader><TableRow><TableHead>{t('code')}</TableHead><TableHead>{t('note')}</TableHead><TableHead>{t('left')}</TableHead><TableHead>{t('expires')}</TableHead><TableHead>{t('by')}</TableHead><TableHead /></TableRow></TableHeader>
              <TableBody>{r.data.rows.map(i => (
                <TableRow key={i.id}>
                  <TableCell className="font-mono">{i.id}</TableCell><TableCell className="max-w-[220px] truncate">{i.note || '—'}</TableCell>
                  <TableCell className="font-mono">{i.left}<span className="text-muted-foreground"> / {i.left + i.used}</span></TableCell>
                  <TableCell>{i.expired ? <Badge variant="destructive">{t('expired')}</Badge> : i.expires ? date(i.expires) : '∞'}</TableCell>
                  <TableCell>{i.by || '—'}</TableCell>
                  <TableCell className="text-right"><Button variant="ghost" size="sm" onClick={async () => { await act(() => post(`/admin/invites/${i.id}/revoke`)); qc.invalidateQueries({ queryKey: ['invites'] }) }}>{t('revoke')}</Button></TableCell>
                </TableRow>
              ))}</TableBody>
            </Table>
          )}
        </CardContent>
      </Card>
    </>
  )
}

// ---- servers ----

export function Servers() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const [open, setOpen] = useState(false)
  const [f, setF] = useState({ name: '', region: '', tier: '' })
  type Made = { token: string; command: string; linux: string; docker: string }
  const [made, setMade] = useState<Made | null>(null)
  const r = useQuery({ queryKey: ['nodes'], queryFn: () => get<{ nodes: RelayNode[]; local: { allocs: number; udp: string[] | null; ws: string; capacity: number }; control: string }>('/admin/nodes'), refetchInterval: 10_000 })
  const refresh = () => qc.invalidateQueries({ queryKey: ['nodes'] })
  const add = async (e: FormEvent) => {
    e.preventDefault()
    let res: Made | null = null
    if (await act(async () => { res = await post<Made>('/admin/nodes', f) }, t('ok_created'))) { setMade(res); refresh() }
  }
  const regen = async (id: string) => {   /* the install command again: a new token, the made dialog again */
    let res: Made | null = null
    if (await act(async () => { res = await post<Made>(`/admin/nodes/${id}/token`) }, t('ok_done'))) { setMade(res); setOpen(true); refresh() }
  }
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('servers')} description={t('servers_p')}>
        <Dialog open={open} onOpenChange={v => { setOpen(v); if (!v) { setMade(null); setF({ name: '', region: '', tier: '' }) } }}>
          <DialogTrigger asChild><Button><PlusIcon data-icon="inline-start" />{t('add_node')}</Button></DialogTrigger>
          <DialogContent className="sm:max-w-lg">
            {made ? (
              <div className="flex min-w-0 flex-col gap-4">
                <DialogHeader><DialogTitle>{t('node_made')}</DialogTitle><DialogDescription>{t('node_made_p')}</DialogDescription></DialogHeader>
                <Field><FieldLabel>{t('join_token')}</FieldLabel><CopyField value={made.token} /></Field>
                <Tabs defaultValue="linux" className="min-w-0">
                  <TabsList><TabsTrigger value="linux">{t('install_linux')}</TabsTrigger><TabsTrigger value="docker">Docker</TabsTrigger><TabsTrigger value="manual">{t('install_manual')}</TabsTrigger></TabsList>
                  <TabsContent value="linux"><Field><CopyField value={made.linux} /><FieldDescription>{t('install_linux_p')}</FieldDescription></Field></TabsContent>
                  <TabsContent value="docker"><Field><CopyField value={made.docker} /><FieldDescription>{t('install_docker_p')}</FieldDescription></Field></TabsContent>
                  <TabsContent value="manual"><Field><CopyField value={made.command} /><FieldDescription>{t('run_on_node_p')}</FieldDescription></Field></TabsContent>
                </Tabs>
              </div>
            ) : (
              <form onSubmit={add} className="flex flex-col gap-4">
                <DialogHeader><DialogTitle>{t('add_node')}</DialogTitle><DialogDescription>{t('add_node_p')}</DialogDescription></DialogHeader>
                <FieldGroup>
                  <Field><FieldLabel htmlFor="nd-name">{t('name')}</FieldLabel><Input id="nd-name" value={f.name} onChange={e => setF({ ...f, name: e.target.value })} required maxLength={60} placeholder="edge-tokyo-1" /></Field>
                  <Field><FieldLabel htmlFor="nd-region">{t('region')}</FieldLabel><Input id="nd-region" value={f.region} onChange={e => setF({ ...f, region: e.target.value })} maxLength={40} placeholder="ap-northeast" /></Field>
                  <Field><FieldLabel htmlFor="nd-tier">{t('tier')}</FieldLabel><Input id="nd-tier" value={f.tier} onChange={e => setF({ ...f, tier: e.target.value })} maxLength={20} placeholder="standard" /><FieldDescription>{t('tier_p')}</FieldDescription></Field>
                </FieldGroup>
                <DialogFooter><Button type="submit">{t('create')}</Button></DialogFooter>
              </form>
            )}
          </DialogContent>
        </Dialog>
      </PageHeader>
      <ErrorAlert error={r.error} />
      {r.data && (
        <Card>
          <CardHeader><CardTitle>{t('this_server')}</CardTitle><CardDescription>{t('this_server_p')}</CardDescription><CardAction><OnlineBadge online /></CardAction></CardHeader>
          <CardContent><Kv rows={[[t('sessions'), r.data.local.allocs], [t('udp_relay'), <span className="font-mono text-xs">{r.data.local.udp?.join(', ') || '—'}</span>],
            [t('ws_relay'), <span className="font-mono text-xs">{r.data.local.ws}</span>], [t('capacity'), r.data.local.capacity || t('nodes_only')], [t('node_endpoint'), <span className="font-mono text-xs">{r.data.control}</span>]]} /></CardContent>
        </Card>
      )}
      {r.isPending ? <Skeleton className="h-40" /> : !r.data?.nodes.length ? (
        <EmptyState icon={ServerIcon} title={t('no_nodes')} description={t('no_nodes_p')} />
      ) : (
        <div className="grid gap-4 md:grid-cols-2">
          {r.data.nodes.map(n => (
            <Card key={n.id}>
              <CardHeader>
                <CardTitle className="flex items-center gap-2"><ServerIcon className="size-4" />{n.name}</CardTitle>
                <CardDescription className="flex flex-wrap items-center gap-1.5 font-mono text-xs">{n.id}{n.region ? ` · ${n.region}` : ''}<Badge variant="outline">{n.tier || 'standard'}</Badge></CardDescription>
                <CardAction className="flex items-center gap-1.5">{n.disabled && <Badge variant="destructive">{t('disabled')}</Badge>}<OnlineBadge online={n.online} /></CardAction>
              </CardHeader>
              <CardContent className="flex flex-col gap-4">
                {n.online && n.capacity ? <Progress value={Math.min(100, (n.allocs / n.capacity) * 100)} aria-label={t('sessions')} /> : null}
                <Kv rows={[[t('sessions'), n.online ? `${n.allocs}${n.capacity ? ` / ${n.capacity}` : ''}` : '—'], [t('relayed'), bytes(n.bytes)],
                  [t('udp_relay'), <span className="font-mono text-xs">{n.udp?.join(', ') || '—'}</span>], [t('ws_relay'), <span className="font-mono text-xs break-all">{n.ws || '—'}</span>],
                  [t('last_seen'), n.online ? t('now') : ago(n.last_seen, t)]]} />
              </CardContent>
              <CardFooter className="mt-auto gap-2">
                {n.disabled ? <Button variant="outline" size="sm" onClick={async () => { await act(() => post(`/admin/nodes/${n.id}/enable`)); refresh() }}>{t('enable')}</Button>
                  : <Button variant="outline" size="sm" onClick={async () => { await act(() => post(`/admin/nodes/${n.id}/disable`)); refresh() }}>{t('disable')}</Button>}
                <NodeEdit node={n} onDone={refresh} />
                <Confirm title={t('regen_node_t')} description={n.online ? t('regen_node_online_p') : t('regen_node_p')} action={t('regen_node')} onConfirm={() => regen(n.id)}
                  trigger={<Button variant="outline" size="sm">{t('regen_node')}</Button>} />
                <Confirm title={t('delete_node_t')} description={t('delete_node_p')} action={t('delete')} onConfirm={async () => { await act(() => post(`/admin/nodes/${n.id}/delete`)); refresh() }}
                  trigger={<Button variant="ghost" size="sm">{t('delete')}</Button>} />
              </CardFooter>
            </Card>
          ))}
        </div>
      )}
    </>
  )
}

// ---- calls, audit ----

export function Calls() {
  const { t } = useI18n()
  const l = useList('/admin/calls', 'calls')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Page<Call>>(l.url) })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('calls')} description={t('calls_p')} />
      <Search value={l.q} onSearch={l.setQ} placeholder={t('calls_search')} />
      <ErrorAlert error={r.error} />
      <Card><CardContent>{r.isPending ? <RowsSkeleton /> : !r.data?.rows.length ? <EmptyState icon={ActivityIcon} title={t('no_calls')} /> : <><CallsTable rows={r.data.rows} /><Pager page={l.p} more={r.data.more} onPage={l.setP} /></>}</CardContent></Card>
    </>
  )
}

export function AuditPage() {
  const { t } = useI18n()
  const [p, setP] = useState(1)
  const r = useQuery({ queryKey: ['audit'], queryFn: () => get<{ rows: Audit[] }>('/admin/audit') })
  const rows = r.data?.rows ?? []
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('audit')} description={t('audit_p')} />
      <ErrorAlert error={r.error} />
      <Card>
        <CardContent>
          {r.isPending ? <RowsSkeleton /> : !rows.length ? <EmptyState icon={ActivityIcon} title={t('no_audit')} /> : (
            <>
              <Table>
                <TableHeader><TableRow><TableHead>{t('time')}</TableHead><TableHead>{t('who')}</TableHead><TableHead>{t('what')}</TableHead><TableHead>{t('target')}</TableHead><TableHead>{t('ip')}</TableHead></TableRow></TableHeader>
                <TableBody>{rows.slice((p - 1) * 50, p * 50).map((a, i) => (
                  <TableRow key={a.at + a.what + i}><TableCell>{date(a.at)}</TableCell><TableCell>{a.who_login || a.who}</TableCell><TableCell><Badge variant="outline" className="font-mono">{a.what}</Badge></TableCell><TableCell className="font-mono text-xs">{a.target || '—'}</TableCell><TableCell className="font-mono text-xs text-muted-foreground">{a.ip}</TableCell></TableRow>
                ))}</TableBody>
              </Table>
              <Pager page={p} more={rows.length > p * 50} onPage={setP} />
            </>
          )}
        </CardContent>
      </Card>
    </>
  )
}

// ---- settings: registration, mail, the platform ----

export function RegistrationSettings() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const r = useQuery({ queryKey: ['settings'], queryFn: () => get<Settings>('/admin/settings') })
  const plans = useQuery({ queryKey: ['admin-plans'], queryFn: () => get<{ plans: Plan[] }>('/admin/plans') })
  const [s, setS] = useState({ signup: 'invite', email_verify: false, approval: false, domains: '', default_level: '0', captcha: false, contact: '' })
  const [smtp, setSmtp] = useState({ host: '', port: '', user: '', pass: '', from: '', tls: 'starttls' })
  const [testTo, setTestTo] = useState('')
  useEffect(() => {
    const d = r.data
    if (!d) return
    setS({ signup: d.signup, email_verify: d.email_verify, approval: d.approval, domains: (d.domains ?? []).join('\n'), default_level: String(d.default_level), captcha: d.captcha, contact: d.contact })
    setSmtp({ host: d.smtp.host, port: d.smtp.port ? String(d.smtp.port) : '', user: d.smtp.user, pass: '', from: d.smtp.from, tls: d.smtp.tls || 'starttls' })
  }, [r.data])
  const refresh = () => { qc.invalidateQueries({ queryKey: ['settings'] }); qc.invalidateQueries({ queryKey: ['me'] }) }
  const save = async (e: FormEvent) => {
    e.preventDefault()
    if (await act(() => post('/admin/settings/signup', { ...s, domains: s.domains.split(/[\s,]+/).filter(Boolean), default_level: Number(s.default_level) }), t('ok_saved'))) refresh()
  }
  const saveSmtp = async (e: FormEvent) => {
    e.preventDefault()
    if (await act(() => post('/admin/settings/smtp', { ...smtp, port: Number(smtp.port) || 0 }), t('ok_saved'))) refresh()
  }
  const test = () => act(() => post('/admin/settings/smtp/test', { to: testTo }), t('test_sent'))
  if (r.isPending) return <Skeleton className="h-64" />
  if (!r.data) return <ErrorAlert error={r.error} />
  const mail = r.data.smtp.ready
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('registration')} description={t('registration_p')} />
      <Card>
        <CardHeader><CardTitle>{t('signup_rules')}</CardTitle><CardDescription>{t('signup_rules_p')}</CardDescription></CardHeader>
        <form onSubmit={save}>
          <CardContent>
            <FieldGroup>
              <Field>
                <FieldLabel>{t('signup_mode')}</FieldLabel>
                <ToggleGroup type="single" variant="outline" value={s.signup} onValueChange={v => v && setS({ ...s, signup: v })}>
                  {['off', 'invite', 'open'].map(m => <ToggleGroupItem key={m} value={m}>{t(`signup_${m}`)}</ToggleGroupItem>)}
                </ToggleGroup>
              </Field>
              <FieldSeparator />
              <Field orientation="horizontal" data-disabled={!mail || undefined}>
                <FieldContent><FieldLabel htmlFor="st-verify">{t('email_verify')}</FieldLabel><FieldDescription>{mail ? t('email_verify_p') : t('needs_smtp')}</FieldDescription></FieldContent>
                <Switch id="st-verify" checked={s.email_verify} disabled={!mail} onCheckedChange={v => setS({ ...s, email_verify: v })} />
              </Field>
              <Field orientation="horizontal">
                <FieldContent><FieldLabel htmlFor="st-approval">{t('approval')}</FieldLabel><FieldDescription>{t('approval_p')}</FieldDescription></FieldContent>
                <Switch id="st-approval" checked={s.approval} onCheckedChange={v => setS({ ...s, approval: v })} />
              </Field>
              <Field orientation="horizontal">
                <FieldContent><FieldLabel htmlFor="st-captcha">{t('captcha')}</FieldLabel><FieldDescription>{t('captcha_p')}</FieldDescription></FieldContent>
                <Switch id="st-captcha" checked={s.captcha} onCheckedChange={v => setS({ ...s, captcha: v })} />
              </Field>
              <FieldSeparator />
              <Field>
                <FieldLabel htmlFor="st-domains">{t('domains')}</FieldLabel>
                <Textarea id="st-domains" value={s.domains} onChange={e => setS({ ...s, domains: e.target.value })} rows={3} placeholder={'example.com\ncompany.org'} />
                <FieldDescription>{t('domains_p')}</FieldDescription>
              </Field>
              <Field>
                <FieldLabel>{t('default_plan')}</FieldLabel>
                <Select value={s.default_level} onValueChange={v => setS({ ...s, default_level: v })}>
                  <SelectTrigger className="w-full max-w-xs"><SelectValue /></SelectTrigger>
                  <SelectContent><SelectGroup>{(plans.data?.plans ?? []).map(p => <SelectItem key={p.level} value={String(p.level)}>{p.name}</SelectItem>)}</SelectGroup></SelectContent>
                </Select>
                <FieldDescription>{t('default_plan_p')}</FieldDescription>
              </Field>
              <Field>
                <FieldLabel htmlFor="st-contact">{t('contact')}</FieldLabel>
                <Textarea id="st-contact" value={s.contact} onChange={e => setS({ ...s, contact: e.target.value })} rows={2} maxLength={300} placeholder={t('contact_ph')} />
                <FieldDescription>{t('contact_help')}</FieldDescription>
              </Field>
            </FieldGroup>
          </CardContent>
          <CardFooter className="pt-6"><Button type="submit">{t('save')}</Button></CardFooter>
        </form>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t('smtp')}</CardTitle><CardDescription>{t('smtp_p')}</CardDescription>
          <CardAction><Badge variant={mail ? 'secondary' : 'outline'}>{mail ? t('configured') : t('not_configured')}</Badge></CardAction>
        </CardHeader>
        <form onSubmit={saveSmtp}>
          <CardContent>
            <FieldGroup>
              <div className="grid gap-4 sm:grid-cols-[1fr_120px_160px]">
                <Field><FieldLabel htmlFor="sm-host">{t('smtp_host')}</FieldLabel><Input id="sm-host" value={smtp.host} onChange={e => setSmtp({ ...smtp, host: e.target.value })} placeholder="smtp.example.com" /></Field>
                <Field><FieldLabel htmlFor="sm-port">{t('port')}</FieldLabel><Input id="sm-port" type="number" value={smtp.port} onChange={e => setSmtp({ ...smtp, port: e.target.value })} placeholder="587" /></Field>
                <Field>
                  <FieldLabel>{t('security')}</FieldLabel>
                  <Select value={smtp.tls} onValueChange={v => setSmtp({ ...smtp, tls: v })}>
                    <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
                    <SelectContent><SelectGroup><SelectItem value="starttls">STARTTLS</SelectItem><SelectItem value="tls">TLS</SelectItem><SelectItem value="none">{t('none')}</SelectItem></SelectGroup></SelectContent>
                  </Select>
                </Field>
              </div>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field><FieldLabel htmlFor="sm-user">{t('smtp_user')}</FieldLabel><Input id="sm-user" value={smtp.user} onChange={e => setSmtp({ ...smtp, user: e.target.value })} autoComplete="off" /></Field>
                <Field><FieldLabel htmlFor="sm-pass">{t('smtp_pass')}</FieldLabel><Input id="sm-pass" type="password" value={smtp.pass} onChange={e => setSmtp({ ...smtp, pass: e.target.value })} autoComplete="new-password" placeholder={r.data.smtp.has_pass ? '••••••••' : ''} />
                  {r.data.smtp.has_pass && <FieldDescription>{t('keep_pass')}</FieldDescription>}</Field>
              </div>
              <Field><FieldLabel htmlFor="sm-from">{t('smtp_from')}</FieldLabel><Input id="sm-from" value={smtp.from} onChange={e => setSmtp({ ...smtp, from: e.target.value })} placeholder="Platform <noreply@example.com>" /></Field>
            </FieldGroup>
          </CardContent>
          <CardFooter className="flex flex-wrap gap-2 pt-6">
            <Button type="submit">{t('save')}</Button>
            {mail && <div className="flex flex-1 flex-wrap items-center justify-end gap-2"><Input className="max-w-60" type="email" value={testTo} onChange={e => setTestTo(e.target.value)} placeholder={t('test_to')} aria-label={t('test_to')} /><Button type="button" variant="outline" disabled={!testTo} onClick={test}>{t('send_test')}</Button></div>}
          </CardFooter>
        </form>
      </Card>
    </>
  )
}

export function PlatformSettings() {
  const { t } = useI18n()
  const r = useQuery({ queryKey: ['settings'], queryFn: () => get<Settings>('/admin/settings') })
  if (r.isPending) return <Skeleton className="h-64" />
  if (!r.data) return <ErrorAlert error={r.error} />
  const s = r.data
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('platform')} description={t('platform_p')} />
      <Card>
        <CardHeader><CardTitle>{t('platform_link')}</CardTitle><CardDescription>{t('platform_link_p')}</CardDescription></CardHeader>
        <CardContent><CopyField value={s.link} /></CardContent>
      </Card>
      <Card>
        <CardHeader><CardTitle>{t('addresses')}</CardTitle></CardHeader>
        <CardContent>
          <Kv rows={[[t('name'), s.name], [t('signaling'), <span className="font-mono text-xs">{s.url}</span>], [t('ws_relay'), <span className="font-mono text-xs">{s.relay_ws}</span>],
            [t('udp_relay'), <span className="font-mono text-xs">{s.relay_udp?.join(', ') || '—'}</span>], [t('list_serial'), <span className="font-mono">{s.serial}</span>],
            [t('server_key'), <span className="font-mono text-xs break-all">{s.server_key}</span>]]} />
        </CardContent>
      </Card>
      <Card>
        <CardHeader><CardTitle>{t('policy')}</CardTitle></CardHeader>
        <CardContent><Kv rows={[[t('share_owner'), s.share_needs_owner ? t('yes') : t('no')], [t('relay_owner'), s.relay_needs_owner ? t('yes') : t('no')]]} /></CardContent>
      </Card>
    </>
  )
}

function NodeEdit({ node, onDone }: { node: RelayNode; onDone: () => void }) {
  const { t } = useI18n()
  const act = useActionToast()
  const [open, setOpen] = useState(false)
  const [f, setF] = useState({ name: node.name, region: node.region ?? '', tier: node.tier ?? '' })
  const save = async (e: FormEvent) => {
    e.preventDefault()
    if (await act(() => post(`/admin/nodes/${node.id}/edit`, f), t('ok_saved'))) { setOpen(false); onDone() }
  }
  return (
    <Dialog open={open} onOpenChange={v => { setOpen(v); if (v) setF({ name: node.name, region: node.region ?? '', tier: node.tier ?? '' }) }}>
      <DialogTrigger asChild><Button variant="outline" size="sm">{t('edit')}</Button></DialogTrigger>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={save} className="flex flex-col gap-4">
          <DialogHeader><DialogTitle>{t('edit_node')}</DialogTitle><DialogDescription>{t('edit_node_p')}</DialogDescription></DialogHeader>
          <FieldGroup>
            <Field><FieldLabel htmlFor="ne-name">{t('name')}</FieldLabel><Input id="ne-name" value={f.name} onChange={e => setF({ ...f, name: e.target.value })} maxLength={60} required /></Field>
            <Field><FieldLabel htmlFor="ne-region">{t('region')}</FieldLabel><Input id="ne-region" value={f.region} onChange={e => setF({ ...f, region: e.target.value })} maxLength={40} /></Field>
            <Field><FieldLabel htmlFor="ne-tier">{t('tier')}</FieldLabel><Input id="ne-tier" value={f.tier} onChange={e => setF({ ...f, tier: e.target.value })} maxLength={20} placeholder="standard" /><FieldDescription>{t('tier_p')}</FieldDescription></Field>
          </FieldGroup>
          <DialogFooter><Button type="submit">{t('save')}</Button></DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
