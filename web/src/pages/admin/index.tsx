import { useEffect, useState, type FormEvent } from 'react'
import { useQuery, useQueryClient, keepPreviousData } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router'
import {
  ActivityIcon, BanIcon, ZapIcon, TimerIcon, UnplugIcon, PercentIcon, CircleDollarSignIcon, CrownIcon, GaugeIcon, HourglassIcon, MailIcon, MonitorIcon, MoreHorizontalIcon,
  PlusIcon, SearchIcon, ServerIcon, Trash2Icon, UserCheckIcon, UsersIcon, WifiIcon, GlobeIcon } from 'lucide-react'
import {
  get, post, type AdminAccount, type AdminDevice, type Audit, type Call, type Device, type Invite, type Nat, type Page, type Plan, type PlanData, type PunchStats,
  type Price, type RelayNode, type Session, type Settings, type Stats, type SubRec, type Terminal, type UsagePeriod,
} from '@/lib/api'
import { ago, bytes, date, day, duration, kbps, ms } from '@/lib/format'
import { useI18n } from '@/lib/i18n'
import { Confirm, CopyField, EmptyState, ErrorAlert, OnlineBadge, PageHeader, RowsSkeleton, StatCard, UsageBar, useActionToast } from '@/components/common'
import { AccountPicker } from '@/components/account-picker'
import { DataTable, FormDrawer, InfoDrawer, Pager, TimeText, Trunc, type Column } from '@/components/data'
import { useListParams } from '@/lib/list'
import { toast } from 'sonner'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel, FieldSeparator, FieldSet, FieldLegend } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

// (lists: lib/list.ts, components/data.tsx)
const useList = (path: string, key: string, filters: string[] = []) => useListParams(path, key, filters)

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

function callColumns(t: (k: string, v?: Record<string, string | number>) => string): Column<Call>[] {
  return [
    { key: 'start', header: t('time'), cell: c => <TimeText at={c.start} /> },
    { key: 'caller', header: t('caller'), cell: c => <><Trunc mono text={c.caller} /><Trunc mono text={c.caller_ip} className="text-muted-foreground" /></> },
    { key: 'callee', header: t('callee'), cell: c => <><Trunc mono text={c.callee} /><Trunc mono text={c.callee_ip} className="text-muted-foreground" /></> },
    { key: 'result', header: t('result'), cell: c => <><Badge variant={c.accepted ? 'secondary' : 'destructive'}>{c.result || '—'}</Badge>{c.end_reason && <div className="pt-1 text-xs text-muted-foreground">{c.end_reason}</div>}</> },
    { key: 'path', header: t('path'), cell: c => <PathCell c={c} /> },
    { key: 'relay', header: t('relay'), mono: true, cell: c => c.relays?.join(' / ') || '—' },
    { key: 'bytes', header: t('relayed'), mono: true, align: 'right', cell: c => bytes(c.up + c.down) },
    { key: 'dur', header: t('duration'), mono: true, align: 'right', cell: c => c.end && c.accepted ? duration(c.end - c.accepted) : '—' },
  ]
}

// a call's path: direct (the round that won, its time from accepted) or the relay (the last round tried, why none)
function PathCell({ c }: { c: Call }) {
  const { t } = useI18n()
  if (!c.accepted) return <span className="text-muted-foreground">—</span>
  const won = c.rounds?.find(r => r.r === 'ok')
  const last = c.rounds?.[c.rounds.length - 1]
  const note = won ? `${won.s}${c.p2p_ms ? ` · ${ms(c.p2p_ms)}` : ''}` : last ? `${last.s} ${last.r}` : c.punch || ''
  return <>
    <Badge variant={c.p2p_at ? 'default' : 'outline'}>{c.p2p_at ? t('path_p2p') : t('path_relay')}</Badge>
    {c.p2p_at && c.punch === 'path_lost' && <Badge variant="outline" className="ml-1">{t('p_lost')}</Badge>}
    {note && <div className="pt-1 font-mono text-xs text-muted-foreground">{note}</div>}
  </>
}

// a NAT profile in words: EIM · PRESERVE · ADF, the public IP
function NatText({ nat, proven }: { nat?: Nat | null; proven?: boolean }) {
  const { t } = useI18n()
  if (!nat) return <span className="text-muted-foreground">{t('nat_none')}</span>
  if (nat.udp === false) return <Badge variant="outline">{t('no_udp')}</Badge>
  const alloc = nat.alloc === 'SEQUENTIAL' && nat.delta ? `SEQUENTIAL +${nat.delta}` : nat.alloc === 'BLOCK' && nat.block?.length === 2 ? `BLOCK ${nat.block[0]}–${nat.block[1]}` : nat.alloc
  return <div className="flex flex-col gap-1">
    <span className="font-mono">{[nat.map || 'UNKNOWN', alloc || 'UNKNOWN', nat.filter || 'UNKNOWN'].join(' · ')}{nat.open ? ' · open' : ''}{nat.lead ? ' · lead' : ''}</span>
    {nat.pub_ip && <span className="font-mono text-xs text-muted-foreground">{nat.pub_ip}{proven ? ` · ${t('pub_proven')}` : ''}{nat.ip_varies ? ' · ip varies' : ''}</span>}
  </div>
}

function CallsTable({ rows }: { rows: Call[] }) {
  const { t } = useI18n()
  return <DataTable columns={callColumns(t)} rows={rows} rowKey={c => c.call_id + c.start} maxH="none" />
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
  const nav = useNavigate()
  const l = useList('/admin/devices', 'devices')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Page<AdminDevice>>(l.url), placeholderData: keepPreviousData })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('devices')} description={t('devices_p')} />
      <Search value={l.q} onSearch={l.setQ} placeholder={t('devices_search')} />
      <Card>
        <CardContent>
          <DataTable l={l} rows={r.data?.rows} loading={r.isFetching} error={r.error} retry={() => r.refetch()} rowKey={d => d.number}
            empty={{ icon: MonitorIcon, title: t('nothing_found') }} onRow={d => nav(`/admin/devices/${d.number}`)}
            columns={[
              { key: 'number', header: t('number'), mono: true, cell: d => <span className="text-brand">{d.number}</span> },
              { key: 'name', header: t('name'), cell: d => <Trunc text={d.name || d.host} /> },
              { key: 'owner', header: t('owner'), cell: d => d.owner_login ? <Link className="hover:underline" onClick={e => e.stopPropagation()} to={`/admin/accounts/${d.owner}`}>{d.owner_login}</Link> : <span className="text-muted-foreground">—</span> },
              { key: 'status', header: t('status'), cell: d => <div className="flex items-center gap-1.5"><OnlineBadge online={d.online} />{d.disabled && <Badge variant="destructive">{t('disabled')}</Badge>}{d.frozen_till > Date.now() / 1000 && <Badge variant="outline">{t('frozen')}</Badge>}</div> },
              { key: 'last_seen', header: t('last_seen'), cell: d => <TimeText at={d.last_seen} /> },
              { key: 'enrolled', header: t('enrolled'), cell: d => day(d.enrolled) },
            ]} />
          {r.data && r.data.total > 0 && <Pager l={l} total={r.data.total} pages={r.data.pages} />}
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
  const r = useQuery({ queryKey: ['device', num], queryFn: () => get<{ device: AdminDevice; live: { ip: string; since: number; app: string; nat?: Nat; pub_proven?: boolean } | null; shares: { locator: string; expires: number; uses: number }[]; calls: Call[] }>(`/admin/devices/${num}`), refetchInterval: 15_000 })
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
            {r.data.live ? <Kv rows={[[t('ip'), <span className="font-mono">{r.data.live.ip}</span>], [t('since'), date(r.data.live.since)], [t('program'), r.data.live.app || '—'], [t('nat'), <NatText nat={r.data.live.nat} proven={r.data.live.pub_proven} />]]} />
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
  const [f, setF] = useState({ login: '', name: '', email: '', password: '', admin: false })
  const [open, setOpen] = useState(false)
  const save = async () => {
    let id = ''
    const ok = await act(async () => { id = (await post<{ id: string }>('/admin/accounts', f)).id }, t('ok_created'))
    if (ok) nav(`/admin/accounts/${id}`)
    return ok
  }
  const set = (k: 'login' | 'name' | 'email' | 'password') => (e: React.ChangeEvent<HTMLInputElement>) => setF({ ...f, [k]: e.target.value })
  return (
    <FormDrawer trigger={<Button><PlusIcon data-icon="inline-start" />{t('new_account')}</Button>} open={open} onOpenChange={v => { setOpen(v); if (v) setF({ login: '', name: '', email: '', password: '', admin: false }) }}
      title={t('new_account')} description={t('new_account_p')} submit={t('create')} onSubmit={save}>
      <FieldGroup>
        <Field><FieldLabel htmlFor="na-login">{t('f_login')}</FieldLabel><Input id="na-login" value={f.login} onChange={set('login')} required minLength={3} maxLength={64} /></Field>
        <Field><FieldLabel htmlFor="na-name">{t('f_name')}</FieldLabel><Input id="na-name" value={f.name} onChange={set('name')} maxLength={64} /></Field>
        <Field><FieldLabel htmlFor="na-email">{t('f_email_opt')}</FieldLabel><Input id="na-email" type="email" value={f.email} onChange={set('email')} maxLength={128} /></Field>
        <Field><FieldLabel htmlFor="na-pw">{t('f_password')}</FieldLabel><Input id="na-pw" type="password" value={f.password} onChange={set('password')} required minLength={8} autoComplete="new-password" /></Field>
        <Field orientation="horizontal"><Checkbox id="na-admin" checked={f.admin} onCheckedChange={v => setF({ ...f, admin: v === true })} /><FieldLabel htmlFor="na-admin">{t('can_console')}</FieldLabel></Field>
      </FieldGroup>
    </FormDrawer>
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
  const l = useList('/admin/accounts', 'accounts', ['status'])
  const nav = useNavigate()
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Page<AdminAccount>>(l.url), placeholderData: keepPreviousData })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('accounts')} description={t('accounts_p')}><NewAccount /></PageHeader>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Tabs value={l.f.status || 'all'} onValueChange={v => l.setF('status', v === 'all' ? '' : v)}>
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
          <DataTable l={l} rows={r.data?.rows} loading={r.isFetching} error={r.error} retry={() => r.refetch()} rowKey={a => a.id}
            empty={{ icon: UsersIcon, title: t('nothing_found') }} onRow={a => nav(`/admin/accounts/${a.id}`)}
            columns={[
              { key: 'login', header: t('account'), cell: a => <><span className="font-medium text-brand">{a.login}</span><Trunc text={[a.name, a.email].filter(Boolean).join(' · ')} className="text-xs text-muted-foreground" /></> },
              { key: 'plan', header: t('plan'), cell: a => <><Badge variant={a.level > 0 ? 'default' : 'secondary'}>{a.plan}</Badge>{a.level_until > 0 && <div className="pt-1 text-xs text-muted-foreground">{t('until', { d: day(a.level_until) })}</div>}</> },
              { key: 'state', header: t('state'), cell: a => <AccountStatus a={a} /> },
              { key: 'devices', header: t('computers'), mono: true, align: 'right', cell: a => a.devices },
              { key: 'created', header: t('created'), cell: a => <TimeText at={a.created} /> },
            ]} />
          {r.data && r.data.total > 0 && <Pager l={l} total={r.data.total} pages={r.data.pages} />}
        </CardContent>
      </Card>
    </>
  )
}

function SubscriptionDialog({ id, plan, plans, plansFor, onDone }: { id: string; plan: PlanData; plans: Plan[]; plansFor: number[]; onDone: () => void }) {
  const { t } = useI18n()
  const act = useActionToast()
  const [open, setOpen] = useState(false)
  const [level, setLevel] = useState(String(plan.level))
  const [months, setMonths] = useState('1')
  const [until, setUntil] = useState(plan.expires ? day(plan.expires) : '')
  const [note, setNote] = useState('')
  const [force, setForce] = useState(false)
  useEffect(() => {
    if (!open || !months) return
    const d = new Date(Math.max(Date.now(), plan.expires * 1000))
    d.setMonth(d.getMonth() + Number(months))
    setUntil(d.toISOString().slice(0, 10))
  }, [months, open, plan.expires])
  const chosen = plans.find(p => String(p.level) === level)
  const notFor = chosen?.scope === 'custom' && !plansFor.includes(chosen.level)
  const save = async () => {
    const u = level === '0' || !until ? 0 : Math.floor(new Date(until + 'T23:59:59').getTime() / 1000)
    const ok = await act(() => post(`/admin/accounts/${id}/subscription`, { level: Number(level), until: u, note, force }), t('ok_saved'))
    if (ok) onDone()
    return ok
  }
  return (
    <FormDrawer trigger={<Button><CircleDollarSignIcon data-icon="inline-start" />{t('set_plan')}</Button>} open={open} onOpenChange={v => { setOpen(v); setForce(false) }}
      title={t('set_plan')} description={t('set_plan_p')} submit={t('save')} onSubmit={save} busy={notFor && !force}>
      <FieldGroup>
        <Field>
          <FieldLabel>{t('plan')}</FieldLabel>
          <Select value={level} onValueChange={v => { setLevel(v); setForce(false) }}>
            <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
            <SelectContent><SelectGroup>{plans.map(p => (
              <SelectItem key={p.level} value={String(p.level)}>
                {p.name} · {t('level')} {p.level}{p.scope === 'custom' ? ` · ${plansFor.includes(p.level) ? t('custom_for_them') : t('custom_not_for')}` : p.scope === 'internal' ? ` · ${t('scope_internal')}` : ''}
              </SelectItem>
            ))}</SelectGroup></SelectContent>
          </Select>
        </Field>
        {notFor && (
          <Alert variant="destructive">
            <AlertTitle>{t('not_for_t')}</AlertTitle>
            <AlertDescription className="flex flex-col gap-2">{t('not_for_p')}
              <Field orientation="horizontal"><Checkbox id="sub-force" checked={force} onCheckedChange={v => setForce(!!v)} /><FieldLabel htmlFor="sub-force" className="font-normal">{t('assign_anyway')}</FieldLabel></Field>
            </AlertDescription>
          </Alert>
        )}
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
    </FormDrawer>
  )
}

/** the groups an account is in (the custom plans for them follow) */
function AccountGroups({ id, groups, onDone }: { id: string; groups: string[]; onDone: () => void }) {
  const { t } = useI18n()
  const act = useActionToast()
  const all = useGroups()
  const [sel, setSel] = useState<string[]>(groups)
  useEffect(() => setSel(groups), [groups.join(',')]) // eslint-disable-line
  const changed = sel.slice().sort().join(',') !== groups.slice().sort().join(',')
  return (
    <Card>
      <CardHeader><CardTitle>{t('groups')}</CardTitle><CardDescription>{t('account_groups_p')}</CardDescription></CardHeader>
      <CardContent>
        {!all.data?.rows.length ? <p className="text-sm text-muted-foreground">{t('no_groups_yet')}</p> : (
          <FieldGroup data-slot="checkbox-group" className="gap-2">
            {all.data.rows.map(g => (
              <Field key={g.id} orientation="horizontal">
                <Checkbox id={`ag-${g.id}`} checked={sel.includes(g.id)} onCheckedChange={v => setSel(v ? [...sel, g.id] : sel.filter(x => x !== g.id))} />
                <FieldLabel htmlFor={`ag-${g.id}`} className="font-normal">{g.name}{g.plans.length > 0 && <span className="text-muted-foreground"> · {g.plans.join(', ')}</span>}</FieldLabel>
              </Field>
            ))}
          </FieldGroup>
        )}
      </CardContent>
      {changed && <CardFooter><Button size="sm" onClick={async () => { if (await act(() => post(`/admin/accounts/${id}/groups`, { groups: sel }), t('ok_saved'))) onDone() }}>{t('save')}</Button></CardFooter>}
    </Card>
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
  const r = useQuery({ queryKey: ['acct', id], queryFn: () => get<{ account: AdminAccount; devices: Device[]; terminals: Terminal[]; sessions: Session[]; self: boolean; plan: PlanData; subs: SubRec[]; history: UsagePeriod[]; groups: string[]; plans_for: number[] }>(`/admin/accounts/${id}`) })
  const plans = useQuery({ queryKey: ['admin-plans'], queryFn: () => get<{ plans: Plan[] }>('/admin/plans') })
  const refresh = () => { qc.invalidateQueries({ queryKey: ['acct', id] }); qc.invalidateQueries({ queryKey: ['accounts'] }) }
  const op = (o: string) => act(async () => { const res = await post<{ password?: string }>(`/admin/accounts/${id}/${o}`, { why }); if (res.password) setTempPw(res.password); if (o === 'delete' || o === 'reject') nav('/admin/accounts'); else refresh() })
  if (r.isPending) return <Skeleton className="h-64" />
  if (!r.data) return <ErrorAlert error={r.error} />
  const { account: a, self } = r.data
  return (
    <>
      <PageHeader eyebrow={`${t('accounts')} · ${a.id}`} title={a.name} description={<span className="font-mono">{a.login}{a.email ? ` · ${a.email}` : ''}{a.github ? ` · GitHub @${a.github}` : ''}</span>}>
        {a.pending && <><Button onClick={() => op('approve')}><UserCheckIcon data-icon="inline-start" />{t('approve')}</Button>
          <Confirm title={t('reject_t')} description={t('reject_p')} action={t('reject')} onConfirm={() => op('reject')} trigger={<Button variant="destructive">{t('reject')}</Button>} /></>}
        {plans.data && <SubscriptionDialog id={a.id} plan={r.data.plan} plans={plans.data.plans} plansFor={r.data.plans_for ?? []} onDone={refresh} />}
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
      <AccountGroups id={a.id} groups={r.data.groups ?? []} onDone={refresh} />
      <Card>
        <CardContent>
          <Field orientation="horizontal">
            <FieldContent><FieldLabel htmlFor="acc-brute">{t('p_brute_acct')}</FieldLabel><FieldDescription>{t('p_brute_acct_p')}</FieldDescription></FieldContent>
            <Switch id="acc-brute" checked={!a.brute_off} onCheckedChange={v => op(v ? 'brute-on' : 'brute-off')} />
          </Field>
        </CardContent>
      </Card>
    </>
  )
}

// ---- plans ----

type GroupRow = { id: string; name: string; note?: string; count: number; plans: string[]; logins?: string[] }
const useGroups = () => useQuery({ queryKey: ['groups'], queryFn: () => get<{ rows: GroupRow[] }>('/admin/groups') })

function PlanDialog({ plan, onDone, trigger }: { plan?: Plan; onDone: () => void; trigger: React.ReactNode }) {
  const { t } = useI18n()
  const act = useActionToast()
  const groups = useGroups()
  const [open, setOpen] = useState(false)
  const blank: Plan = { level: 1, name: '', desc: '', monthly_bytes: 10 * 2 ** 30, relay_kbps: 0, max_hosts: 0, prices: [{ months: 1, currency: 'USD', amount: 500 }], public: true, scope: 'public' }
  const [p, setP] = useState<Plan>(plan ?? blank)
  const [gb, setGb] = useState(String((plan ?? blank).monthly_bytes / 2 ** 30))
  const [logins, setLogins] = useState<string[]>([])
  // YRemote's own terms (a remote desktop's picture needs far more than a terminal): empty, the plan's own
  const [yrGb, setYrGb] = useState('')
  const [yrKbps, setYrKbps] = useState('')
  useEffect(() => {
    if (open) {
      const x = plan ?? blank
      setP({ ...x, scope: x.scope || (x.public ? 'public' : 'internal') }); setGb(String(+(x.monthly_bytes / 2 ** 30).toFixed(2))); setLogins(x.for_logins ?? [])
      const y = x.models?.yremote
      setYrGb(y ? String(+(y.monthly_bytes / 2 ** 30).toFixed(2)) : ''); setYrKbps(y ? String(y.relay_kbps) : '')
    }
  }, [open]) // eslint-disable-line
  const setPrice = (i: number, k: keyof Price, v: string) => setP({ ...p, prices: (p.prices ?? []).map((x, j) => j === i ? { ...x, [k]: k === 'currency' ? v.toUpperCase() : k === 'amount' ? Math.round(Number(v) * 100) : Number(v) } : x) })
  const save = async () => {
    const models = { ...p.models }
    if (yrGb === '' && yrKbps === '') delete models.yremote
    else models.yremote = { monthly_bytes: Math.round(Number(yrGb || 0) * 2 ** 30), relay_kbps: Number(yrKbps || 0) }
    const body = { ...p, monthly_bytes: Math.round(Number(gb) * 2 ** 30), models, for_logins: logins }
    let missing: string[] = []
    const ok = await act(async () => { missing = (await post<{ missing: string[] }>('/admin/plans', body)).missing ?? [] }, t('ok_saved'))
    if (ok && missing.length) toast.warning(t('not_found_logins', { logins: missing.join(', ') }))
    if (ok) onDone()
    return ok
  }
  return (
    <FormDrawer trigger={trigger} open={open} onOpenChange={setOpen} wide title={plan ? t('edit_plan') : t('new_plan')} description={t('plan_dialog_p')} submit={t('save')} onSubmit={save}>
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
        <FieldSet>
          <FieldLegend variant="label">{t('yremote_terms')}</FieldLegend>
          <FieldDescription>{t('yremote_terms_p')}</FieldDescription>
          <div className="grid gap-4 sm:grid-cols-3">
            <Field><FieldLabel htmlFor="pl-yr-gb">{t('monthly_gb')}</FieldLabel><Input id="pl-yr-gb" type="number" min={0} step="0.01" value={yrGb} placeholder={gb} onChange={e => setYrGb(e.target.value)} /></Field>
            <Field><FieldLabel htmlFor="pl-yr-kbps">{t('speed_kbps')}</FieldLabel><Input id="pl-yr-kbps" type="number" min={0} value={yrKbps} placeholder={String(p.relay_kbps)} onChange={e => setYrKbps(e.target.value)} /></Field>
          </div>
        </FieldSet>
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
        <FieldSet>
          <FieldLegend variant="label">{t('plan_scope')}</FieldLegend>
          <ToggleGroup type="single" variant="outline" value={p.scope} onValueChange={v => v && setP({ ...p, scope: v as Plan['scope'], public: v === 'public' })}>
            <ToggleGroupItem value="public">{t('scope_public')}</ToggleGroupItem>
            <ToggleGroupItem value="custom">{t('scope_custom')}</ToggleGroupItem>
            <ToggleGroupItem value="internal">{t('scope_internal')}</ToggleGroupItem>
          </ToggleGroup>
          <FieldDescription>{t(`scope_${p.scope ?? 'public'}_p`)}</FieldDescription>
        </FieldSet>
        {p.scope === 'custom' && (
          <>
            <FieldSet>
              <FieldLegend variant="label">{t('for_groups')}</FieldLegend>
              {!groups.data?.rows.length ? <FieldDescription>{t('no_groups_yet')}</FieldDescription> : (
                <FieldGroup data-slot="checkbox-group" className="gap-2">
                  {groups.data.rows.map(g => (
                    <Field key={g.id} orientation="horizontal">
                      <Checkbox id={`pg-${g.id}`} checked={(p.for_groups ?? []).includes(g.id)} onCheckedChange={v => setP({ ...p, for_groups: v ? [...(p.for_groups ?? []), g.id] : (p.for_groups ?? []).filter(x => x !== g.id) })} />
                      <FieldLabel htmlFor={`pg-${g.id}`} className="font-normal">{g.name} <span className="text-muted-foreground">· {t('members_n', { n: g.count })}</span></FieldLabel>
                    </Field>
                  ))}
                </FieldGroup>
              )}
            </FieldSet>
            <AccountPicker id="pl-for" label={t('for_accounts')} description={t('for_accounts_p')} value={logins} update={setLogins} />
          </>
        )}
        {p.level > 0 && <Field orientation="horizontal"><FieldContent><FieldLabel htmlFor="pl-off">{t('off')}</FieldLabel><FieldDescription>{t('off_p')}</FieldDescription></FieldContent><Switch id="pl-off" checked={!!p.off} onCheckedChange={v => setP({ ...p, off: v })} /></Field>}
      </FieldGroup>
    </FormDrawer>
  )
}

/** the user groups: a small list (200 at most); a group's members by login */
export function GroupsPage() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const r = useGroups()
  const refresh = () => qc.invalidateQueries({ queryKey: ['groups'] })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('groups')} description={t('groups_p')}>
        <GroupDrawer trigger={<Button><PlusIcon data-icon="inline-start" />{t('add_group')}</Button>} onDone={refresh} />
      </PageHeader>
      <Card>
        <CardContent>
          <DataTable rows={r.data?.rows} loading={r.isPending} error={r.error} retry={() => r.refetch()} rowKey={g => g.id}
            empty={{ icon: UsersIcon, title: t('no_groups'), description: t('no_groups_p') }}
            columns={[
              { key: 'name', header: t('name'), cell: g => <div className="flex min-w-0 flex-col"><span className="font-medium">{g.name}</span>{g.note && <Trunc text={g.note} className="text-xs text-muted-foreground" />}</div> },
              { key: 'count', header: t('members'), align: 'right', mono: true, cell: g => g.count },
              { key: 'plans', header: t('custom_plans'), cell: g => g.plans.length ? <Trunc text={g.plans.join(', ')} /> : <span className="text-muted-foreground">—</span> },
              { key: 'menu', header: <span className="sr-only">{t('actions')}</span>, className: 'w-10', cell: g => (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild><Button variant="ghost" size="icon-sm" aria-label={t('actions')}><MoreHorizontalIcon /></Button></DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuGroup><GroupDrawer group={g} onDone={refresh} trigger={<DropdownMenuItem onSelect={e => e.preventDefault()}>{t('edit')}</DropdownMenuItem>} /></DropdownMenuGroup>
                    <DropdownMenuSeparator />
                    <DropdownMenuGroup>
                      <Confirm title={t('delete_group_t')} description={t('delete_group_p')} action={t('delete')} onConfirm={async () => { await act(() => post(`/admin/groups/${g.id}/delete`)); refresh() }}
                        trigger={<DropdownMenuItem variant="destructive" onSelect={e => e.preventDefault()}>{t('delete')}</DropdownMenuItem>} />
                    </DropdownMenuGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              ) },
            ]} />
        </CardContent>
      </Card>
    </>
  )
}

function GroupDrawer({ group, trigger, onDone }: { group?: GroupRow; trigger: React.ReactNode; onDone: () => void }) {
  const { t } = useI18n()
  const act = useActionToast()
  const [open, setOpen] = useState(false)
  const [f, setF] = useState<{ name: string; note: string; logins: string[] }>({ name: '', note: '', logins: [] })
  useEffect(() => {
    if (!open) return
    setF({ name: group?.name ?? '', note: group?.note ?? '', logins: [] })
    if (group) get<{ rows: GroupRow[] }>(`/admin/groups?id=${group.id}`).then(r => setF(x => ({ ...x, logins: r.rows[0]?.logins ?? [] }))).catch(() => {})
  }, [open]) // eslint-disable-line
  const save = async () => {
    let missing: string[] = []
    const ok = await act(async () => { missing = (await post<{ missing: string[] }>('/admin/groups', { id: group?.id ?? '', name: f.name, note: f.note, logins: f.logins })).missing ?? [] }, t('ok_saved'))
    if (ok && missing.length) toast.warning(t('not_found_logins', { logins: missing.join(', ') }))
    if (ok) onDone()
    return ok
  }
  return (
    <FormDrawer trigger={trigger} open={open} onOpenChange={setOpen} title={group ? t('edit_group') : t('add_group')} description={t('group_drawer_p')} submit={group ? t('save') : t('create')} onSubmit={save}>
      <FieldGroup>
        <Field><FieldLabel htmlFor="gr-name">{t('name')}</FieldLabel><Input id="gr-name" value={f.name} onChange={e => setF({ ...f, name: e.target.value })} required maxLength={60} /></Field>
        <Field><FieldLabel htmlFor="gr-note">{t('note')}</FieldLabel><Input id="gr-note" value={f.note} onChange={e => setF({ ...f, note: e.target.value })} maxLength={200} /></Field>
        <AccountPicker id="gr-members" label={t('members')} description={t('members_p')} value={f.logins} update={fn => setF(x => ({ ...x, logins: fn(x.logins) }))} />
      </FieldGroup>
    </FormDrawer>
  )
}

export function Plans() {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const r = useQuery({ queryKey: ['admin-plans'], queryFn: () => get<{ plans: Plan[]; default_level?: number }>('/admin/plans') })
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
                <CardDescription className="flex items-center gap-2"><span className="cap">{t('level')} {p.level}</span>{(p.scope ?? (p.public ? 'public' : 'internal')) !== 'public' && <Badge variant="outline">{t(`scope_${p.scope ?? 'internal'}`)}</Badge>}{p.off && <Badge variant="destructive">{t('off')}</Badge>}{p.level === r.data?.default_level && <Badge variant="secondary">{t('signup_default')}</Badge>}</CardDescription>
                <CardTitle className="text-lg">{p.name}</CardTitle>
                {p.desc && <CardDescription>{p.desc}</CardDescription>}
                <CardAction><Badge variant="secondary"><UsersIcon data-icon="inline-start" />{p.accounts ?? 0}</Badge></CardAction>
              </CardHeader>
              <CardContent>
                <Kv rows={[[t('monthly'), p.monthly_bytes ? bytes(p.monthly_bytes) : t('unlimited')], [t('speed'), p.relay_kbps ? kbps(p.relay_kbps) : t('unlimited')],
                  ...(p.models?.yremote ? [[t('yremote_terms'), `${p.models.yremote.monthly_bytes ? bytes(p.models.yremote.monthly_bytes) : t('unlimited')} · ${p.models.yremote.relay_kbps ? kbps(p.models.yremote.relay_kbps) : t('unlimited')}`] as [string, string]] : []),
                  [t('max_hosts'), p.max_hosts || t('unlimited')], [t('prices'), (p.prices ?? []).length ? (p.prices ?? []).map(x => `${x.months}${t('months_short')} ${new Intl.NumberFormat(lang === 'zh' ? 'zh-CN' : 'en-US', { style: 'currency', currency: x.currency }).format(x.amount / 100)}`).join(' · ') : t('free')]]} />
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
  const l = useList('/admin/subscriptions', 'sublog')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Page<SubRec>>(l.url), placeholderData: keepPreviousData })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('subscriptions')} description={t('subscriptions_p')} />
      <Search value={l.q} onSearch={l.setQ} placeholder={t('subs_search')} />
      <Card>
        <CardContent>
          <DataTable l={l} rows={r.data?.rows} loading={r.isFetching && !r.data} error={r.error} retry={() => r.refetch()} rowKey={s => `${s.at}-${s.account}-${s.level}`}
            empty={{ icon: CircleDollarSignIcon, title: t('no_subs') }}
            columns={[
              { key: 'at', header: t('when'), cell: s => <TimeText at={s.at} /> },
              { key: 'account', header: t('account'), cell: s => <Link className="text-brand hover:underline" to={`/admin/accounts/${s.account}`}>{s.login || s.account}</Link> },
              { key: 'level', header: t('level'), align: 'right', mono: true, cell: s => s.level },
              { key: 'until', header: t('until_col'), cell: s => s.until ? day(s.until) : '—' },
              { key: 'source', header: t('source'), cell: s => <><Badge variant="outline">{t(`src_${s.source}`)}</Badge>{s.note && <Trunc text={s.note} className="pt-1 text-xs text-muted-foreground" />}</> },
              { key: 'by', header: t('by'), cell: s => s.by_login || '—' },
            ]} />
          {r.data && r.data.total > 0 && <Pager l={l} total={r.data.total} pages={r.data.pages} />}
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
  const [open, setOpen] = useState(false)
  const [link, setLink] = useState('')
  const l = useList('/admin/invites', 'invites')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Page<Invite> & { signup: string }>(l.url), placeholderData: keepPreviousData })
  const make = async () => {
    let res = ''
    const ok = await act(async () => { res = (await post<{ link: string }>('/admin/invites', f)).link }, t('ok_created'))
    if (ok) { setLink(res); qc.invalidateQueries({ queryKey: ['invites'] }) }
    return ok
  }
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('invites')} description={t('invites_p')}>
        {r.data && <Badge variant="secondary">{t(`signup_${r.data.signup}`)}</Badge>}
        <FormDrawer trigger={<Button><PlusIcon data-icon="inline-start" />{t('new_invite')}</Button>} open={open} onOpenChange={v => { setOpen(v); if (v) setF({ uses: 1, days: 7, note: '' }) }}
          title={t('new_invite')} submit={t('make_link')} onSubmit={make}>
          <FieldGroup>
            <Field><FieldLabel htmlFor="iv-uses">{t('uses')}</FieldLabel><Input id="iv-uses" type="number" min={1} max={1000} value={f.uses} onChange={e => setF({ ...f, uses: Number(e.target.value) })} /></Field>
            <Field><FieldLabel htmlFor="iv-days">{t('valid_days')}</FieldLabel><Input id="iv-days" type="number" min={0} max={365} value={f.days} onChange={e => setF({ ...f, days: Number(e.target.value) })} /></Field>
            <Field><FieldLabel htmlFor="iv-note">{t('note')}</FieldLabel><Input id="iv-note" value={f.note} onChange={e => setF({ ...f, note: e.target.value })} maxLength={80} /></Field>
          </FieldGroup>
        </FormDrawer>
      </PageHeader>
      <InfoDrawer open={!!link} onOpenChange={v => { if (!v) setLink('') }} title={t('invite_link')}><CopyField value={link} /></InfoDrawer>
      <Card>
        <CardContent>
          <DataTable l={l} rows={r.data?.rows} loading={r.isFetching && !r.data} error={r.error} retry={() => r.refetch()} rowKey={i => i.id}
            empty={{ icon: MailIcon, title: t('no_invites') }}
            columns={[
              { key: 'id', header: t('code'), mono: true, cell: i => i.id },
              { key: 'note', header: t('note'), cell: i => <Trunc text={i.note} /> },
              { key: 'left', header: t('left'), align: 'right', mono: true, cell: i => <>{i.left}<span className="text-muted-foreground"> / {i.left + i.used}</span></> },
              { key: 'expires', header: t('expires'), cell: i => i.expired ? <Badge variant="destructive">{t('expired')}</Badge> : i.expires ? <TimeText at={i.expires} /> : '∞' },
              { key: 'by', header: t('by'), cell: i => i.by || '—' },
              { key: 'revoke', header: <span className="sr-only">{t('actions')}</span>, className: 'text-right', cell: i => (
                <Confirm title={t('revoke_invite_t')} description={t('revoke_invite_p')} action={t('revoke')} onConfirm={async () => { await act(() => post(`/admin/invites/${i.id}/revoke`)); qc.invalidateQueries({ queryKey: ['invites'] }) }}
                  trigger={<Button variant="ghost" size="sm">{t('revoke')}</Button>} />
              ) },
            ]} />
          {r.data && r.data.total > 0 && <Pager l={l} total={r.data.total} pages={r.data.pages} />}
        </CardContent>
      </Card>
    </>
  )
}

// ---- servers ----

type NodeMade = { token: string; command: string; linux: string; docker: string }
type RegionRow = { code: string; name_en?: string; name_zh?: string; sort?: number; nodes: string[] }

const useRegions = () => useQuery({ queryKey: ['regions'], queryFn: () => get<{ rows: RegionRow[] }>('/admin/regions') })
const usePlans = () => useQuery({ queryKey: ['admin-plans'], queryFn: () => get<{ plans: Plan[] }>('/admin/plans') })

/** a region's name in the page's language (else the other one, else its code) */
function regionName(r: { code?: string; name_en?: string; name_zh?: string } | undefined, code: string, lang: string) {
  if (!r) return code
  return (lang === 'zh' ? r.name_zh || r.name_en : r.name_en || r.name_zh) || r.code || code
}

/** the region: picked from the library or typed (a new one goes into it when saved: regions.go) */
function RegionField({ value, onChange, id }: { value: string; onChange: (v: string) => void; id: string }) {
  const { t, lang } = useI18n()
  const regs = useRegions()
  return (
    <Field>
      <FieldLabel htmlFor={id}>{t('region')}</FieldLabel>
      <Input id={id} list={`${id}-list`} value={value} onChange={e => onChange(e.target.value)} maxLength={40} placeholder={t('region_ph')} autoComplete="off" />
      <datalist id={`${id}-list`}>{regs.data?.rows.map(r => <option key={r.code} value={r.code}>{regionName(r, r.code, lang)}</option>)}</datalist>
      <FieldDescription>{t('region_p')}</FieldDescription>
    </Field>
  )
}

/** the plans whose calls may use the node (none ticked: every plan) */
function PlansField({ value, onChange }: { value: number[]; onChange: (v: number[]) => void }) {
  const { t } = useI18n()
  const plans = usePlans()
  return (
    <FieldSet>
      <FieldLegend variant="label">{t('node_plans')}</FieldLegend>
      <FieldDescription>{t('node_plans_p')}</FieldDescription>
      <FieldGroup data-slot="checkbox-group" className="gap-2">
        {plans.data?.plans.map(p => (
          <Field key={p.level} orientation="horizontal">
            <Checkbox id={`np-${p.level}`} checked={value.includes(p.level)} onCheckedChange={v => onChange(v ? [...value, p.level].sort((a, b) => a - b) : value.filter(x => x !== p.level))} />
            <FieldLabel htmlFor={`np-${p.level}`} className="font-normal">{p.name} <span className="text-muted-foreground">· {t('level')} {p.level}</span></FieldLabel>
          </Field>
        ))}
      </FieldGroup>
    </FieldSet>
  )
}

/** add a relay server, or edit one (its name, region and plans) */
type LocalRelayRow = { allocs: number; udp: string[] | null; ws: string; has: boolean; mode: 'on' | 'fallback' | 'off'; plans: number[]; capacity: number; region: string; default_capacity: number; set: boolean }

function LocalModeBadge({ mode }: { mode: LocalRelayRow['mode'] }) {
  const { t } = useI18n()
  return <Badge variant={mode === 'on' ? 'secondary' : mode === 'off' ? 'destructive' : 'outline'}>{t(`lr_${mode}`)}</Badge>
}

// this server's own relay: on, fallback only, off; its plans, region, capacity (localrelay.go)
function LocalRelayDrawer({ local, trigger, onDone }: { local: LocalRelayRow; trigger: React.ReactNode; onDone: () => void }) {
  const { t } = useI18n()
  const act = useActionToast()
  const blank = { mode: local.mode, plans: local.plans, region: local.region, capacity: String(local.capacity || (local.mode === 'fallback' ? 0 : local.default_capacity || 1000)) }
  const [f, setF] = useState(blank)
  const [open, setOpen] = useState(false)
  const submit = async () => {
    const ok = await act(() => post('/admin/local-relay', { mode: f.mode, plans: f.plans, region: f.region, capacity: Number(f.capacity) || 0 }), t('ok_saved'))
    if (ok) onDone()
    return ok
  }
  const reset = async () => { if (await act(() => post('/admin/local-relay', { reset: true }), t('ok_saved'))) { onDone(); setOpen(false) } }
  return (
    <FormDrawer trigger={trigger} open={open} onOpenChange={v => { setOpen(v); if (v) setF(blank) }}
      title={t('lr_edit_t')} description={t('lr_edit_p')} submit={t('save')} onSubmit={submit}>
      <FieldGroup>
        <Field>
          <FieldLabel>{t('lr_mode')}</FieldLabel>
          <ToggleGroup type="single" variant="outline" value={f.mode} onValueChange={v => v && setF({ ...f, mode: v as LocalRelayRow['mode'], capacity: v === 'on' && f.capacity === '0' ? String(local.default_capacity || 1000) : f.capacity })}>
            <ToggleGroupItem value="on">{t('lr_on')}</ToggleGroupItem><ToggleGroupItem value="fallback">{t('lr_fallback')}</ToggleGroupItem><ToggleGroupItem value="off">{t('lr_off')}</ToggleGroupItem>
          </ToggleGroup>
          <FieldDescription>{t(`lr_${f.mode}_p`)}</FieldDescription>
        </Field>
        {f.mode !== 'off' && <>
          <Field><FieldLabel htmlFor="lr-cap">{t('capacity')}</FieldLabel><Input id="lr-cap" type="number" inputMode="numeric" min={f.mode === 'on' ? 1 : 0} max={1048576} value={f.capacity} onChange={e => setF({ ...f, capacity: e.target.value })} required /><FieldDescription>{t('lr_capacity_p')}</FieldDescription></Field>
          <PlansField value={f.plans} onChange={v => setF({ ...f, plans: v })} />
        </>}
        <RegionField id="lr-region" value={f.region} onChange={v => setF({ ...f, region: v })} />
        {local.set && <Button type="button" variant="ghost" className="self-start" onClick={reset}>{t('lr_reset')} · {t('lr_default', { n: local.default_capacity })}</Button>}
      </FieldGroup>
    </FormDrawer>
  )
}

function NodeDrawer({ node, trigger, onDone, onMade }: { node?: RelayNode; trigger: React.ReactNode; onDone: () => void; onMade?: (m: NodeMade) => void }) {
  const { t } = useI18n()
  const act = useActionToast()
  const blank = { name: node?.name ?? '', region: node?.region ?? '', plans: (node?.plans ?? []) as number[] }
  const [f, setF] = useState(blank)
  const [open, setOpen] = useState(false)
  const submit = async () => {
    let res: NodeMade | null = null
    const ok = await act(async () => { res = node ? await post(`/admin/nodes/${node.id}/edit`, f) as unknown as NodeMade : await post<NodeMade>('/admin/nodes', f) }, node ? t('ok_saved') : t('ok_created'))
    if (ok) { onDone(); if (!node && res) onMade?.(res) }
    return ok
  }
  return (
    <FormDrawer trigger={trigger} open={open} onOpenChange={v => { setOpen(v); if (v) setF(blank) }}
      title={node ? t('edit_node') : t('add_node')} description={node ? t('edit_node_p') : t('add_node_p')} submit={node ? t('save') : t('create')} onSubmit={submit}>
      <FieldGroup>
        <Field><FieldLabel htmlFor="nd-name">{t('name')}</FieldLabel><Input id="nd-name" value={f.name} onChange={e => setF({ ...f, name: e.target.value })} required maxLength={60} placeholder="edge-tokyo-1" /></Field>
        <RegionField id="nd-region" value={f.region} onChange={v => setF({ ...f, region: v })} />
        <PlansField value={f.plans} onChange={v => setF({ ...f, plans: v })} />
      </FieldGroup>
    </FormDrawer>
  )
}

/** a node's install lines (shown once: the token is kept hashed) */
function NodeInstall({ made, onClose }: { made: NodeMade | null; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <InfoDrawer open={!!made} onOpenChange={v => { if (!v) onClose() }} title={t('node_made')} description={t('node_made_p')}>
      {made && (
        <div className="flex min-w-0 flex-col gap-4">
          <Field><FieldLabel>{t('join_token')}</FieldLabel><CopyField value={made.token} /></Field>
          <Tabs defaultValue="linux" className="min-w-0">
            <TabsList><TabsTrigger value="linux">{t('install_linux')}</TabsTrigger><TabsTrigger value="docker">Docker</TabsTrigger><TabsTrigger value="manual">{t('install_manual')}</TabsTrigger></TabsList>
            <TabsContent value="linux"><Field><CopyField value={made.linux} /><FieldDescription>{t('install_linux_p')}</FieldDescription></Field></TabsContent>
            <TabsContent value="docker"><Field><CopyField value={made.docker} /><FieldDescription>{t('install_docker_p')}</FieldDescription></Field></TabsContent>
            <TabsContent value="manual"><Field><CopyField value={made.command} /><FieldDescription>{t('run_on_node_p')}</FieldDescription></Field></TabsContent>
          </Tabs>
        </div>
      )}
    </InfoDrawer>
  )
}

export function Servers() {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const [made, setMade] = useState<NodeMade | null>(null)
  const l = useList('/admin/nodes', 'nodes')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Page<RelayNode> & { local: LocalRelayRow; control: string }>(l.url), refetchInterval: 10_000, placeholderData: keepPreviousData })
  const regs = useRegions()
  const plans = usePlans()
  const refresh = () => { qc.invalidateQueries({ queryKey: ['nodes'] }); qc.invalidateQueries({ queryKey: ['regions'] }) }
  const regen = async (id: string) => {   /* the install command again: a new token, the lines again */
    let res: NodeMade | null = null
    if (await act(async () => { res = await post<NodeMade>(`/admin/nodes/${id}/token`) }, t('ok_done'))) { setMade(res); refresh() }
  }
  const planNames = (ls?: number[] | null) => !ls?.length ? t('all_plans') : ls.map(l => plans.data?.plans.find(p => p.level === l)?.name ?? `#${l}`).join(', ')
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('servers')} description={t('servers_p')}>
        <NodeDrawer trigger={<Button><PlusIcon data-icon="inline-start" />{t('add_node')}</Button>} onDone={refresh} onMade={setMade} />
      </PageHeader>
      <NodeInstall made={made} onClose={() => setMade(null)} />
      {r.data && (
        <Card>
          <CardHeader><CardTitle>{t('this_server')}</CardTitle><CardDescription>{t('this_server_p')}</CardDescription>
            <CardAction className="flex items-center gap-2"><LocalModeBadge mode={r.data.local.mode} /><LocalRelayDrawer local={r.data.local} onDone={refresh} trigger={<Button variant="outline" size="sm">{t('lr_edit')}</Button>} /></CardAction></CardHeader>
          <CardContent className="flex flex-col gap-4">
            {r.data.local.mode === 'off' && <Alert><BanIcon /><AlertDescription>{t('lr_off_alert')}</AlertDescription></Alert>}
            <Kv rows={[[t('lr_mode'), <>{t(`lr_${r.data.local.mode}`)}<div className="text-xs text-muted-foreground">{t(`lr_${r.data.local.mode}_p`)}{!r.data.local.set && ` · ${t('lr_default', { n: r.data.local.default_capacity })}`}</div></>],
            [t('node_plans'), planNames(r.data.local.plans)], [t('region'), r.data.local.region ? regionName(regs.data?.rows.find(x => x.code === r.data.local.region), r.data.local.region, lang) : '—'],
            [t('sessions'), `${r.data.local.allocs}${r.data.local.capacity ? ` / ${r.data.local.capacity}` : ''}`], [t('udp_relay'), <span className="font-mono text-xs">{r.data.local.udp?.join(', ') || '—'}</span>],
            [t('ws_relay'), <span className="font-mono text-xs">{r.data.local.ws}</span>], [t('node_endpoint'), <span className="font-mono text-xs">{r.data.control}</span>]]} /></CardContent>
        </Card>
      )}
      <Search value={l.q} onSearch={l.setQ} placeholder={t('nodes_search')} />
      <Card>
        <CardContent>
          <DataTable l={l} rows={r.data?.rows} loading={r.isFetching && !r.data} error={r.error} retry={() => r.refetch()} rowKey={n => n.id}
            empty={{ icon: ServerIcon, title: t('no_nodes'), description: t('no_nodes_p') }}
            columns={[
              { key: 'name', header: t('name'), sortable: true, cell: n => <div className="flex min-w-0 flex-col"><span className="font-medium">{n.name}</span><Trunc mono text={n.id} className="text-muted-foreground" /></div> },
              { key: 'region', header: t('region'), sortable: true, cell: n => n.region ? regionName(regs.data?.rows.find(x => x.code === n.region), n.region, lang) : '—' },
              { key: 'plans', header: t('node_plans'), cell: n => <Trunc text={planNames(n.plans)} /> },
              { key: 'status', header: t('status'), cell: n => <div className="flex items-center gap-1.5"><OnlineBadge online={n.online} />{n.disabled && <Badge variant="destructive">{t('disabled')}</Badge>}</div> },
              { key: 'allocs', header: t('sessions'), sortable: true, align: 'right', cell: n => n.online ? `${n.allocs}${n.capacity ? ` / ${n.capacity}` : ''}` : '—' },
              { key: 'bytes', header: t('relayed'), sortable: true, align: 'right', mono: true, cell: n => bytes(n.bytes) },
              { key: 'addr', header: t('udp_relay'), cell: n => <Trunc mono text={n.udp?.join(', ')} /> },
              { key: 'seen', header: t('last_seen'), cell: n => n.online ? t('now') : <TimeText at={n.last_seen} /> },
              { key: 'menu', header: <span className="sr-only">{t('actions')}</span>, className: 'w-10', cell: n => (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild><Button variant="ghost" size="icon-sm" aria-label={t('actions')}><MoreHorizontalIcon /></Button></DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuGroup>
                      <NodeDrawer node={n} onDone={refresh} trigger={<DropdownMenuItem onSelect={e => e.preventDefault()}>{t('edit')}</DropdownMenuItem>} />
                      <Confirm title={t('regen_node_t')} description={n.online ? t('regen_node_online_p') : t('regen_node_p')} action={t('regen_node')} onConfirm={() => regen(n.id)}
                        trigger={<DropdownMenuItem onSelect={e => e.preventDefault()}>{t('regen_node')}</DropdownMenuItem>} />
                      {n.disabled ? <DropdownMenuItem onSelect={async () => { await act(() => post(`/admin/nodes/${n.id}/enable`)); refresh() }}>{t('enable')}</DropdownMenuItem>
                        : <DropdownMenuItem onSelect={async () => { await act(() => post(`/admin/nodes/${n.id}/disable`)); refresh() }}>{t('disable')}</DropdownMenuItem>}
                    </DropdownMenuGroup>
                    <DropdownMenuSeparator />
                    <DropdownMenuGroup>
                      <Confirm title={t('delete_node_t')} description={t('delete_node_p')} action={t('delete')} onConfirm={async () => { await act(() => post(`/admin/nodes/${n.id}/delete`)); refresh() }}
                        trigger={<DropdownMenuItem variant="destructive" onSelect={e => e.preventDefault()}>{t('delete')}</DropdownMenuItem>} />
                    </DropdownMenuGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              ) },
            ]} />
          {r.data && r.data.total > 0 && <Pager l={l} total={r.data.total} pages={r.data.pages} />}
        </CardContent>
      </Card>
    </>
  )
}

/** the region library: a small list (500 at most), each with its names in both languages, its order and its nodes */
export function RegionsPage() {
  const { t, lang } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const r = useRegions()
  const refresh = () => qc.invalidateQueries({ queryKey: ['regions'] })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('regions')} description={t('regions_p')}>
        <RegionDrawer trigger={<Button><PlusIcon data-icon="inline-start" />{t('add_region')}</Button>} onDone={refresh} />
      </PageHeader>
      <Card>
        <CardContent>
          <DataTable rows={r.data?.rows} loading={r.isPending} error={r.error} retry={() => r.refetch()} rowKey={x => x.code}
            empty={{ icon: GlobeIcon, title: t('no_regions'), description: t('no_regions_p') }}
            columns={[
              { key: 'name', header: t('name'), cell: x => <span className="font-medium">{regionName(x, x.code, lang)}</span> },
              { key: 'code', header: t('code'), mono: true, cell: x => x.code },
              { key: 'en', header: 'English', cell: x => x.name_en || <span className="text-muted-foreground">—</span> },
              { key: 'zh', header: '中文', cell: x => x.name_zh || <span className="text-muted-foreground">—</span> },
              { key: 'sort', header: t('order'), align: 'right', mono: true, cell: x => x.sort ?? 0 },
              { key: 'nodes', header: t('servers'), cell: x => x.nodes.length ? <Trunc text={x.nodes.join(', ')} /> : <span className="text-muted-foreground">—</span> },
              { key: 'menu', header: <span className="sr-only">{t('actions')}</span>, className: 'w-10', cell: x => (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild><Button variant="ghost" size="icon-sm" aria-label={t('actions')}><MoreHorizontalIcon /></Button></DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuGroup>
                      <RegionDrawer region={x} onDone={refresh} trigger={<DropdownMenuItem onSelect={e => e.preventDefault()}>{t('edit')}</DropdownMenuItem>} />
                    </DropdownMenuGroup>
                    <DropdownMenuSeparator />
                    <DropdownMenuGroup>
                      <Confirm title={t('delete_region_t')} description={x.nodes.length ? t('delete_region_used', { nodes: x.nodes.join(', ') }) : t('delete_region_p')} action={t('delete')}
                        onConfirm={async () => { await act(() => post(`/admin/regions/${encodeURIComponent(x.code)}/delete`)); refresh() }}
                        trigger={<DropdownMenuItem variant="destructive" disabled={x.nodes.length > 0} onSelect={e => e.preventDefault()}>{t('delete')}</DropdownMenuItem>} />
                    </DropdownMenuGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              ) },
            ]} />
        </CardContent>
      </Card>
    </>
  )
}

function RegionDrawer({ region, trigger, onDone }: { region?: RegionRow; trigger: React.ReactNode; onDone: () => void }) {
  const { t } = useI18n()
  const act = useActionToast()
  const blank = { code: region?.code ?? '', name_en: region?.name_en ?? '', name_zh: region?.name_zh ?? '', sort: region?.sort ?? 0 }
  const [f, setF] = useState(blank)
  const [open, setOpen] = useState(false)
  return (
    <FormDrawer trigger={trigger} open={open} onOpenChange={v => { setOpen(v); if (v) setF(blank) }}
      title={region ? t('edit_region') : t('add_region')} description={t('region_drawer_p')} submit={region ? t('save') : t('create')}
      onSubmit={async () => { const ok = await act(() => post('/admin/regions', f), t('ok_saved')); if (ok) onDone(); return ok }}>
      <FieldGroup>
        <Field><FieldLabel htmlFor="rg-code">{t('code')}</FieldLabel><Input id="rg-code" value={f.code} onChange={e => setF({ ...f, code: e.target.value })} disabled={!!region} maxLength={40} placeholder="ap-northeast-1" className="font-mono" /><FieldDescription>{t('region_code_p')}</FieldDescription></Field>
        <Field><FieldLabel htmlFor="rg-en">English</FieldLabel><Input id="rg-en" value={f.name_en} onChange={e => setF({ ...f, name_en: e.target.value })} maxLength={40} placeholder="Tokyo" /></Field>
        <Field><FieldLabel htmlFor="rg-zh">中文</FieldLabel><Input id="rg-zh" value={f.name_zh} onChange={e => setF({ ...f, name_zh: e.target.value })} maxLength={40} placeholder="东京" /></Field>
        <Field><FieldLabel htmlFor="rg-sort">{t('order')}</FieldLabel><Input id="rg-sort" type="number" value={f.sort} onChange={e => setF({ ...f, sort: Number(e.target.value) })} /><FieldDescription>{t('order_p')}</FieldDescription></Field>
      </FieldGroup>
    </FormDrawer>
  )
}

// ---- calls, audit ----

export function Calls() {
  const { t } = useI18n()
  const l = useList('/admin/calls', 'calls')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Page<Call>>(l.url), placeholderData: keepPreviousData })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('calls')} description={t('calls_p')} />
      <Search value={l.q} onSearch={l.setQ} placeholder={t('calls_search')} />
      <ErrorAlert error={r.error} />
      <Card><CardContent>
        <DataTable l={l} rows={r.data?.rows} loading={r.isFetching} error={r.error} retry={() => r.refetch()} rowKey={c => c.call_id + c.start}
          empty={{ icon: ActivityIcon, title: t('no_calls') }} columns={callColumns(t)} />
        {r.data && r.data.total > 0 && <Pager l={l} total={r.data.total} pages={r.data.pages} />}
      </CardContent></Card>
    </>
  )
}

// ---- hole punching (platform.md PN6, PN7) ----

function CountTable({ title, rows, empty }: { title: string; rows: Record<string, number>; empty?: string }) {
  const { t } = useI18n()
  const list = Object.entries(rows).sort((a, b) => b[1] - a[1])
  return (
    <div className="min-w-0">
      <div className="cap pb-2 text-xs text-muted-foreground">{title}</div>
      {!list.length ? <p className="text-sm text-muted-foreground">—</p> : (
        <Table><TableBody>{list.map(([k, n]) => <TableRow key={k}><TableCell className="font-mono text-xs"><Trunc mono={!!k} text={k || empty || t('none')} /></TableCell><TableCell className="text-right font-mono tabular-nums">{n}</TableCell></TableRow>)}</TableBody></Table>
      )}
    </div>
  )
}

const pct = (a: number, b: number) => b ? `${Math.round((a * 100) / b)}%` : '—'

export function Punching() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const [days, setDays] = useState('1')
  const r = useQuery({ queryKey: ['punch', days], queryFn: () => get<PunchStats>(`/admin/punch?days=${days}`), refetchInterval: 30_000, placeholderData: keepPreviousData })
  const d = r.data
  const brute = (on: boolean) => act(async () => { await post('/admin/settings/punch', { brute_off: !on }); qc.invalidateQueries({ queryKey: ['punch'] }) })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('punching')} description={t('punching_p')}>
        <ToggleGroup type="single" variant="outline" value={days} onValueChange={v => v && setDays(v)}>
          <ToggleGroupItem value="1">{t('p_24h')}</ToggleGroupItem><ToggleGroupItem value="7">{t('p_7d')}</ToggleGroupItem><ToggleGroupItem value="30">{t('p_30d')}</ToggleGroupItem>
        </ToggleGroup>
      </PageHeader>
      <ErrorAlert error={r.error} />
      {d?.cut && <Alert><HourglassIcon /><AlertDescription>{t('p_cut', { d: date(d.from) })}</AlertDescription></Alert>}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard label={t('p_direct')} icon={ZapIcon} loading={r.isPending} value={pct(d?.direct ?? 0, d?.punched ?? 0)} hint={t('p_direct_p', { d: d?.direct ?? 0, n: d?.punched ?? 0 })} />
        <StatCard label={t('p_direct_all')} icon={PercentIcon} loading={r.isPending} value={pct(d?.direct ?? 0, d?.accepted ?? 0)} hint={t('p_direct_all_p', { d: d?.direct ?? 0, n: d?.accepted ?? 0 })} />
        <StatCard label={t('p_p50')} icon={TimerIcon} loading={r.isPending} value={d?.timed ? ms(d.p50_ms) : '—'} hint={<>{t('p_time_p', { n: d?.timed ?? 0 })} · P95 {d?.timed ? ms(d.p95_ms) : '—'}</>} />
        <StatCard label={t('p_lost')} icon={UnplugIcon} loading={r.isPending} value={d?.lost ?? 0} hint={t('p_lost_p')} />
      </div>
      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader><CardTitle>{t('p_strategies')}</CardTitle><CardDescription>{t('p_strategies_p')}</CardDescription></CardHeader>
          <CardContent>
            {r.isPending ? <RowsSkeleton /> : !d?.strategies.length ? <EmptyState icon={ZapIcon} title={t('p_none')} /> : (
              <Table>
                <TableHeader><TableRow><TableHead>{t('name')}</TableHead><TableHead className="text-right">{t('p_tried')}</TableHead><TableHead className="text-right">{t('p_won')}</TableHead><TableHead className="text-right">{t('p_rate')}</TableHead><TableHead className="text-right">{t('p_ms')}</TableHead></TableRow></TableHeader>
                <TableBody>{d.strategies.map(x => <TableRow key={x.s}><TableCell className="font-mono">{x.s}</TableCell><TableCell className="text-right font-mono tabular-nums">{x.tried}</TableCell><TableCell className="text-right font-mono tabular-nums">{x.ok}</TableCell><TableCell className="text-right font-mono tabular-nums">{pct(x.ok, x.tried)}</TableCell><TableCell className="text-right font-mono tabular-nums">{x.ok ? ms(x.p50_ms) : '—'}</TableCell></TableRow>)}</TableBody>
              </Table>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader><CardTitle>{t('p_nopunch')}</CardTitle><CardDescription>{t('p_nopunch_p')}</CardDescription></CardHeader>
          <CardContent>{r.isPending ? <RowsSkeleton /> : <CountTable title={t('p_reason')} rows={d?.no_punch ?? {}} empty={t('p_reason_none')} />}</CardContent>
        </Card>
      </div>
      <Card>
        <CardHeader><CardTitle>{t('p_profiles')}</CardTitle><CardDescription>{t('p_profiles_p', { n: d?.online ?? 0, p: d?.profiled ?? 0, u: d?.udp ?? 0, v: d?.proven ?? 0 })}</CardDescription></CardHeader>
        <CardContent>
          {r.isPending ? <RowsSkeleton /> : (
            <div className="grid gap-6 sm:grid-cols-3">
              <CountTable title={t('p_map')} rows={d?.map ?? {}} /><CountTable title={t('p_alloc')} rows={d?.alloc ?? {}} /><CountTable title={t('p_filter')} rows={d?.filter ?? {}} />
            </div>
          )}
        </CardContent>
      </Card>
      <Card>
        <CardContent>
          <Field orientation="horizontal">
            <FieldContent><FieldLabel htmlFor="p-brute">{t('p_brute')}</FieldLabel><FieldDescription>{t('p_brute_p')}</FieldDescription></FieldContent>
            <Switch id="p-brute" checked={!d?.brute_off} disabled={!d} onCheckedChange={brute} />
          </Field>
        </CardContent>
      </Card>
    </>
  )
}

export function AuditPage() {
  const { t } = useI18n()
  const l = useList('/admin/audit', 'audit')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Page<Audit>>(l.url), placeholderData: keepPreviousData })
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('audit')} description={t('audit_p')} />
      <Search value={l.q} onSearch={l.setQ} placeholder={t('audit_search')} />
      <Card>
        <CardContent>
          <DataTable l={l} rows={r.data?.rows} loading={r.isFetching} error={r.error} retry={() => r.refetch()} rowKey={a => a.at + a.what + a.target + a.who}
            empty={{ icon: ActivityIcon, title: t('no_audit') }}
            columns={[
              { key: 'at', header: t('time'), cell: a => <TimeText at={a.at} /> },
              { key: 'who', header: t('who'), cell: a => a.who_login || a.who },
              { key: 'what', header: t('what'), cell: a => <Badge variant="outline" className="font-mono">{a.what}</Badge> },
              { key: 'target', header: t('target'), cell: a => <Trunc mono text={a.target} /> },
              { key: 'ip', header: t('ip'), mono: true, cell: a => <span className="text-muted-foreground">{a.ip}</span> },
            ]} />
          {r.data && r.data.total > 0 && <Pager l={l} total={r.data.total} pages={r.data.pages} />}
        </CardContent>
      </Card>
    </>
  )
}

export function RegistrationSettings() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const r = useQuery({ queryKey: ['settings'], queryFn: () => get<Settings>('/admin/settings') })
  const plans = useQuery({ queryKey: ['admin-plans'], queryFn: () => get<{ plans: Plan[] }>('/admin/plans') })
  const [s, setS] = useState({ signup: 'invite', email_verify: false, approval: false, domains: '', default_level: '0', captcha: false, contact: '' })
  const [smtp, setSmtp] = useState({ host: '', port: '', user: '', pass: '', from: '', tls: 'starttls' })
  const [testTo, setTestTo] = useState('')
  const [au, setAu] = useState({ github_on: false, client_id: '', secret: '', password_login_off: false, password_signup_off: false })
  useEffect(() => {
    const d = r.data
    if (!d) return
    setAu({ github_on: d.github.on, client_id: d.github.client_id, secret: '', password_login_off: d.password_login_off, password_signup_off: d.password_signup_off })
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
  const saveAuth = async (e: FormEvent) => {
    e.preventDefault()
    if (await act(() => post('/admin/settings/auth', au), t('ok_saved'))) refresh()
  }
  if (r.isPending) return <Skeleton className="h-64" />
  if (!r.data) return <ErrorAlert error={r.error} />
  const mail = r.data.smtp.ready
  const gh = r.data.github
  const ghWillBeReady = au.github_on && !!au.client_id && (gh.has_secret || !!au.secret)
  return (
    <>
      <PageHeader eyebrow={t('nav_console')} title={t('registration')} description={t('registration_p')} />
      <Card>
        <CardHeader>
          <CardTitle>{t('login_methods')}</CardTitle><CardDescription>{t('login_methods_p')}</CardDescription>
          <CardAction><Badge variant={gh.ready ? 'secondary' : 'outline'}>GitHub · {gh.ready ? t('configured') : t('not_configured')}</Badge></CardAction>
        </CardHeader>
        <form onSubmit={saveAuth}>
          <CardContent>
            <FieldGroup>
              <Field orientation="horizontal">
                <FieldContent><FieldLabel htmlFor="au-gh">{t('github_login')}</FieldLabel><FieldDescription>{t('github_login_p')}</FieldDescription></FieldContent>
                <Switch id="au-gh" checked={au.github_on} onCheckedChange={v => setAu({ ...au, github_on: v })} />
              </Field>
              <Field>
                <FieldLabel>{t('github_callback')}</FieldLabel>
                <CopyField value={gh.callback} />
                <FieldDescription>{t('github_callback_p')}</FieldDescription>
              </Field>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field><FieldLabel htmlFor="au-cid">Client ID</FieldLabel><Input id="au-cid" value={au.client_id} onChange={e => setAu({ ...au, client_id: e.target.value })} autoComplete="off" className="font-mono" /></Field>
                <Field><FieldLabel htmlFor="au-sec">Client secret</FieldLabel><Input id="au-sec" type="password" value={au.secret} onChange={e => setAu({ ...au, secret: e.target.value })} autoComplete="new-password" placeholder={gh.has_secret ? '••••••••' : ''} />
                  {gh.has_secret && <FieldDescription>{t('keep_pass')}</FieldDescription>}</Field>
              </div>
              <FieldSeparator />
              <Field orientation="horizontal">
                <FieldContent><FieldLabel htmlFor="au-pws">{t('password_signup')}</FieldLabel><FieldDescription>{t('password_signup_p')}</FieldDescription></FieldContent>
                <Switch id="au-pws" checked={!au.password_signup_off} onCheckedChange={v => setAu({ ...au, password_signup_off: !v })} />
              </Field>
              <Field orientation="horizontal" data-disabled={(!ghWillBeReady || !r.data.self_github) && !au.password_login_off || undefined}>
                <FieldContent>
                  <FieldLabel htmlFor="au-pwl">{t('password_login')}</FieldLabel>
                  <FieldDescription>{!ghWillBeReady ? t('password_login_needs_gh') : !r.data.self_github ? t('password_login_link_first') : t('password_login_p')}</FieldDescription>
                </FieldContent>
                <Switch id="au-pwl" checked={!au.password_login_off} disabled={(!ghWillBeReady || !r.data.self_github) && !au.password_login_off}
                  onCheckedChange={v => setAu({ ...au, password_login_off: !v })} />
              </Field>
              {au.password_login_off && au.password_signup_off && <Alert><AlertTitle>{t('github_only_t')}</AlertTitle><AlertDescription>{t('github_only_p')}</AlertDescription></Alert>}
            </FieldGroup>
          </CardContent>
          <CardFooter className="pt-6"><Button type="submit">{t('save')}</Button></CardFooter>
        </form>
      </Card>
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
                  <SelectContent><SelectGroup>{(plans.data?.plans ?? []).filter(p => !p.off).map(p => <SelectItem key={p.level} value={String(p.level)}>{p.name}</SelectItem>)}</SelectGroup></SelectContent>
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

