import { useEffect, useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient, keepPreviousData } from '@tanstack/react-query'
import { Link, useSearchParams } from 'react-router'
import { toast } from 'sonner'
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from 'recharts'
import {
  ActivityIcon, CheckCircle2Icon, ClockIcon, GlobeIcon, XCircleIcon, KeyRoundIcon, LaptopIcon, MonitorIcon, MoreHorizontalIcon, PencilIcon, PlusIcon, QrCodeIcon,
  RefreshCwIcon, ShareIcon, Trash2Icon, WifiIcon,
} from 'lucide-react'
import { get, githubGo, post, useMe, type AccountData, type AccountPlan, type Device, type NodesData, type Session, type Terminal } from '@/lib/api'
import { ago, bytes, date, day, kbps } from '@/lib/format'
import { useI18n } from '@/lib/i18n'
import { Confirm, CopyField, EmptyState, ErrorAlert, OnlineBadge, PageHeader, RowsSkeleton, StatCard, UsageBar, useActionToast } from '@/components/common'
import { Pricing } from '@/pages/public'
import { GitHubIcon } from '@/components/brand'
import { DataTable, FormDrawer, Pager, TimeText, Trunc } from '@/components/data'
import { useListParams, type Paged } from '@/lib/list'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardAction, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from '@/components/ui/chart'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from '@/components/ui/dialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { Spinner } from '@/components/ui/spinner'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

export const useAccount = () => useQuery({ queryKey: ['account'], queryFn: () => get<AccountData>('/account'), refetchInterval: 20_000 })
export const useAccountPlan = () => useQuery({ queryKey: ['account-plan'], queryFn: () => get<AccountPlan>('/account/plan') })

function deviceName(d: Device, t: (k: string) => string) { return d.name || d.host || t('unnamed') }

// ---- overview ----

export function Overview() {
  const { t } = useI18n()
  const me = useMe()
  const acct = useAccount()
  const plan = useAccountPlan()
  const devs = acct.data?.devices ?? []
  const online = acct.data?.counts?.online ?? devs.filter(d => d.online).length
  const total = acct.data?.counts?.devices ?? devs.length
  const p = acct.data?.plan
  return (
    <>
      <PageHeader eyebrow={t('nav_overview')} title={t('hello', { name: me.data?.user?.name ?? '' })} description={t('overview_p')}>
        <Button asChild><Link to="/app/add"><PlusIcon data-icon="inline-start" />{t('add_computer')}</Link></Button>
      </PageHeader>
      <ErrorAlert error={acct.error} />
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard label={t('computers')} icon={LaptopIcon} loading={acct.isPending} value={`${online}/${total}`} hint={t('online_of_total')} />
        <StatCard label={t('this_period')} icon={ActivityIcon} loading={acct.isPending} value={p ? bytes(p.used) : '—'}>
          {p && <UsageBar used={p.used} quota={p.quota} />}
        </StatCard>
        <StatCard label={t('plan')} icon={KeyRoundIcon} loading={acct.isPending} value={p?.name ?? '—'}
          hint={p ? (p.expires ? t('until', { d: day(p.expires) }) : p.level > 0 ? t('no_expiry') : t('free_level')) : undefined} />
        <StatCard label={t('logins')} icon={MonitorIcon} loading={acct.isPending} value={acct.data?.terminals.length ?? 0} hint={t('logins_hint')} />
      </div>
      <div className="grid gap-4 lg:grid-cols-[1.4fr_1fr]">
        <Card>
          <CardHeader>
            <CardTitle>{t('your_computers')}</CardTitle>
            <CardDescription>{t('your_computers_p')}</CardDescription>
            <CardAction><Button asChild variant="outline" size="sm"><Link to="/app/computers">{t('view_all')}</Link></Button></CardAction>
          </CardHeader>
          <CardContent>
            {acct.isPending ? <RowsSkeleton rows={3} /> : devs.length === 0 ? (
              <EmptyState icon={LaptopIcon} title={t('no_computers')} description={t('no_computers_p')}>
                <Button asChild size="sm"><Link to="/app/add"><PlusIcon data-icon="inline-start" />{t('add_computer')}</Link></Button>
              </EmptyState>
            ) : (
              <div className="flex flex-col divide-y">
                {devs.slice(0, 5).map(d => (
                  <div key={d.number} className="flex items-center gap-3 py-3 first:pt-0 last:pb-0">
                    <div className="flex size-9 flex-none items-center justify-center rounded-md border bg-secondary"><LaptopIcon className="size-4" /></div>
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-sm font-medium">{deviceName(d, t)}</div>
                      <div className="truncate font-mono text-xs text-muted-foreground">#{d.number}</div>
                    </div>
                    <OnlineBadge online={d.online} />
                  </div>
                ))}
              </div>
            )}
          </CardContent>
        </Card>
        <UsageChart history={plan.data?.history ?? []} current={p} loading={plan.isPending} />
      </div>
    </>
  )
}

function UsageChart({ history, current, loading }: { history: AccountPlan['history']; current?: AccountData['plan']; loading?: boolean }) {
  const { t } = useI18n()
  const rows = [...history].reverse().map(h => ({ period: day(h.start).slice(0, 7), used: h.used }))
  if (current) rows.push({ period: day(current.period_start).slice(0, 7), used: current.used })
  const cfg = { used: { label: t('relayed'), color: 'var(--chart-1)' } } satisfies ChartConfig
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('usage_history')}</CardTitle>
        <CardDescription>{t('usage_history_p')}</CardDescription>
      </CardHeader>
      <CardContent>
        {loading ? <Skeleton className="h-48 w-full" /> : (
          <ChartContainer config={cfg} className="h-48 w-full">
            <BarChart data={rows} margin={{ left: 4, right: 4 }}>
              <CartesianGrid vertical={false} />
              <XAxis dataKey="period" tickLine={false} axisLine={false} tickMargin={8} />
              <YAxis tickLine={false} axisLine={false} width={64} tickFormatter={v => bytes(v)} />
              <ChartTooltip content={<ChartTooltipContent formatter={v => bytes(Number(v))} />} />
              <Bar dataKey="used" fill="var(--color-used)" radius={3} isAnimationActive={false} />
            </BarChart>
          </ChartContainer>
        )}
      </CardContent>
    </Card>
  )
}

// ---- computers ----

function RenameDialog({ d }: { d: Device }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const [open, setOpen] = useState(false)
  const [name, setName] = useState(d.name)
  const save = async () => {
    const ok = await act(() => post(`/account/devices/${d.number}/rename`, { name }), t('ok_saved'))
    if (ok) { qc.invalidateQueries({ queryKey: ['account'] }); qc.invalidateQueries({ queryKey: ['my-devices'] }) }
    return ok
  }
  return (
    <FormDrawer trigger={<DropdownMenuItem onSelect={e => e.preventDefault()}><PencilIcon />{t('rename')}</DropdownMenuItem>} open={open} onOpenChange={v => { setOpen(v); if (v) setName(d.name) }}
      title={t('rename_t')} description={t('rename_p')} submit={t('save')} onSubmit={save}>
      <Field>
        <FieldLabel htmlFor="rn">{t('f_name')}</FieldLabel>
        <Input id="rn" value={name} onChange={e => setName(e.target.value)} maxLength={128} placeholder={d.host} autoFocus />
      </Field>
    </FormDrawer>
  )
}

function DeviceCard({ d }: { d: Device }) {
  const { t } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  return (
    <Card className="gap-4">
      <CardHeader>
        <div className="flex items-center gap-3">
          <div className="flex size-10 flex-none items-center justify-center rounded-md border bg-secondary"><LaptopIcon /></div>
          <div className="min-w-0">
            <CardTitle className="truncate">{deviceName(d, t)}</CardTitle>
            <CardDescription className="truncate font-mono text-xs">#{d.number}{d.name && d.host ? ` · ${d.host}` : ''}</CardDescription>
          </div>
        </div>
        <CardAction>
          <DropdownMenu>
            <DropdownMenuTrigger asChild><Button variant="ghost" size="icon-sm" aria-label={t('more')}><MoreHorizontalIcon /></Button></DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuGroup><RenameDialog d={d} /></DropdownMenuGroup>
              <DropdownMenuSeparator />
              <Confirm title={t('remove_t')} description={t('confirm_remove')} action={t('remove')}
                onConfirm={async () => { await act(() => post(`/account/devices/${d.number}/remove`)); qc.invalidateQueries({ queryKey: ['account'] }); qc.invalidateQueries({ queryKey: ['my-devices'] }) }}
                trigger={<DropdownMenuItem variant="destructive" onSelect={e => e.preventDefault()}><Trash2Icon />{t('remove')}</DropdownMenuItem>} />
            </DropdownMenuContent>
          </DropdownMenu>
        </CardAction>
      </CardHeader>
      <CardContent className="grid grid-cols-2 gap-3 text-sm">
        <div className="flex flex-col gap-1"><span className="cap text-muted-foreground">{t('status')}</span><span><OnlineBadge online={d.online} /></span></div>
        <div className="flex flex-col gap-1"><span className="cap text-muted-foreground">{t('last_seen')}</span><span>{d.online ? t('now') : ago(d.last_seen, t)}</span></div>
        <div className="flex flex-col gap-1"><span className="cap text-muted-foreground">{t('share_codes')}</span><span className="font-mono">{d.shares.length}</span></div>
        <div className="flex flex-col gap-1"><span className="cap text-muted-foreground">{t('added')}</span><span>{day(d.enrolled)}</span></div>
      </CardContent>
    </Card>
  )
}

export function Computers() {
  const { t } = useI18n()
  const l = useListParams('/account/list/devices', 'my-devices')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Paged<Device>>(l.url), placeholderData: keepPreviousData, refetchInterval: 20_000 })
  return (
    <>
      <PageHeader eyebrow={t('nav_computers')} title={t('your_computers')} description={t('computers_p')}>
        <Button asChild><Link to="/app/add"><PlusIcon data-icon="inline-start" />{t('add_computer')}</Link></Button>
      </PageHeader>
      <ErrorAlert error={r.error} />
      {r.isPending ? <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">{[0, 1, 2].map(i => <Skeleton key={i} className="h-44" />)}</div>
        : !r.data?.total ? (
          <EmptyState icon={LaptopIcon} title={t('no_computers')} description={t('no_computers_p')}>
            <Button asChild><Link to="/app/add"><PlusIcon data-icon="inline-start" />{t('add_computer')}</Link></Button>
          </EmptyState>
        ) : (
          <>
            <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">{r.data.rows.map(d => <DeviceCard key={d.number} d={d} />)}</div>
            <Pager l={l} total={r.data.total} pages={r.data.pages} />
          </>
        )}
    </>
  )
}

// ---- add a computer ----

function Countdown({ until }: { until: number }) {
  const [now, setNow] = useState(Date.now() / 1000)
  useEffect(() => { const id = setInterval(() => setNow(Date.now() / 1000), 1000); return () => clearInterval(id) }, [])
  const left = Math.max(0, Math.round(until - now))
  return <span className="font-mono tabular-nums">{Math.floor(left / 60)}:{String(left % 60).padStart(2, '0')}</span>
}

export function AddComputer() {
  const { t } = useI18n()
  const me = useMe()
  const qc = useQueryClient()
  const before = useAccount()
  const [code, setCode] = useState<{ code: string; expires: number } | null>(null)
  const make = useMutation({ mutationFn: () => post<{ code: string; expires: number }>('/account/claims'), onSuccess: setCode })
  const count = before.data?.counts?.devices ?? before.data?.devices.length
  const [startCount, setStartCount] = useState<number | undefined>(undefined)
  useEffect(() => { if (code && startCount === undefined) setStartCount(count) }, [code, count, startCount])
  const joined = code && startCount !== undefined && count !== undefined && count > startCount
  useEffect(() => {
    if (!code || joined) return
    const id = setInterval(() => qc.invalidateQueries({ queryKey: ['account'] }), 3000)
    return () => clearInterval(id)
  }, [code, joined, qc])
  const expired = code && code.expires < Date.now() / 1000
  return (
    <>
      <PageHeader eyebrow={t('nav_add')} title={t('add_computer')} description={t('add_p')} />
      <Alert className="mb-4"><GlobeIcon /><AlertDescription>{t('browser_way')}</AlertDescription></Alert>
      <Tabs defaultValue="code">
        <TabsList>
          <TabsTrigger value="code"><QrCodeIcon />{t('by_code')}</TabsTrigger>
          <TabsTrigger value="login"><KeyRoundIcon />{t('by_login')}</TabsTrigger>
        </TabsList>
        <TabsContent value="code" className="grid gap-4 lg:grid-cols-[1fr_1fr]">
          <Card>
            <CardHeader>
              <CardTitle>{t('claim_t')}</CardTitle>
              <CardDescription>{t('claim_p')}</CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              {make.error && <ErrorAlert error={make.error} />}
              {joined ? (
                <Alert><WifiIcon /><AlertTitle>{t('joined_t')}</AlertTitle><AlertDescription>{t('joined_p')}</AlertDescription></Alert>
              ) : code && !expired ? (
                <>
                  <div className="flex flex-col items-center gap-2 rounded-lg border border-dashed bg-secondary/40 px-4 py-6">
                    <span className="font-mono text-3xl font-semibold tracking-[.18em] select-all sm:text-4xl">{code.code}</span>
                    <span className="flex items-center gap-1.5 text-xs text-muted-foreground"><ClockIcon className="size-3.5" />{t('expires_in')} <Countdown until={code.expires} /></span>
                  </div>
                  <CopyField value={code.code} />
                  <p className="flex items-center gap-2 text-xs text-muted-foreground"><Spinner className="size-3" />{t('waiting_host')}</p>
                </>
              ) : (
                <Button onClick={() => make.mutate()} disabled={make.isPending} className="self-start">
                  {make.isPending ? <Spinner data-icon="inline-start" /> : expired ? <RefreshCwIcon data-icon="inline-start" /> : <QrCodeIcon data-icon="inline-start" />}
                  {expired ? t('new_code') : t('make_code')}
                </Button>
              )}
            </CardContent>
          </Card>
          <Card>
            <CardHeader><CardTitle>{t('on_host')}</CardTitle><CardDescription>{t('on_host_p')}</CardDescription></CardHeader>
            <CardContent>
              <ol className="flex flex-col gap-4 text-sm">
                {[1, 2, 3].map(i => (
                  <li key={i} className="flex gap-3">
                    <span className="flex size-6 flex-none items-center justify-center rounded-full border font-mono text-xs">{i}</span>
                    <div className="flex min-w-0 flex-col gap-1.5">
                      <span>{t(`claim_step${i}`)}</span>
                      {i === 1 && me.data?.platform.link && <CopyField value={me.data.platform.link} />}
                      {i === 2 && <code className="w-fit rounded bg-secondary px-2 py-1 font-mono text-xs">ycode remote claim {code?.code ?? 'XXXX-XXXX-XXXX'}</code>}
                    </div>
                  </li>
                ))}
              </ol>
            </CardContent>
          </Card>
        </TabsContent>
        <TabsContent value="login">
          <Card>
            <CardHeader><CardTitle>{t('login_way_t')}</CardTitle><CardDescription>{t('login_way_p')}</CardDescription></CardHeader>
            <CardContent className="flex flex-col gap-3 text-sm">
              {me.data?.platform.link && <CopyField value={me.data.platform.link} />}
              <code className="w-fit rounded bg-secondary px-2 py-1 font-mono text-xs">ycode remote login {me.data?.user?.login}</code>
            </CardContent>
          </Card>
        </TabsContent>
      </Tabs>
    </>
  )
}

// ---- share codes ----

type ShareRow = { locator: string; expires: number; uses: number; number: number; name: string }

export function Shares() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const l = useListParams('/account/list/shares', 'my-shares')
  const r = useQuery({ queryKey: l.key, queryFn: () => get<Paged<ShareRow>>(l.url), placeholderData: keepPreviousData })
  return (
    <>
      <PageHeader eyebrow={t('nav_shares')} title={t('share_codes')} description={t('shares_p')} />
      <Card>
        <CardContent>
          <DataTable rows={r.data?.rows} loading={r.isPending} error={r.error} retry={() => r.refetch()} rowKey={s => s.locator}
            empty={{ icon: ShareIcon, title: t('no_shares'), description: t('no_shares_p') }}
            columns={[
              { key: 'code', header: t('code'), mono: true, cell: s => `${s.locator}-••••-••••` },
              { key: 'computer', header: t('computer'), cell: s => <Trunc text={s.name || `#${s.number}`} /> },
              { key: 'expires', header: t('expires'), cell: s => <TimeText at={s.expires} /> },
              { key: 'uses', header: t('uses_left'), align: 'right', mono: true, cell: s => s.uses },
              { key: 'void', header: <span className="sr-only">{t('actions')}</span>, className: 'text-right', cell: s => (
                <Confirm title={t('void_t')} description={t('void_p')} action={t('void')}
                  onConfirm={async () => { await act(() => post(`/account/shares/${s.locator}/delete`)); qc.invalidateQueries({ queryKey: ['my-shares'] }); qc.invalidateQueries({ queryKey: ['account'] }) }}
                  trigger={<Button variant="ghost" size="sm">{t('void')}</Button>} />
              ) },
            ]} />
          {r.data && r.data.total > 0 && <Pager l={l} total={r.data.total} pages={r.data.pages} />}
        </CardContent>
      </Card>
    </>
  )
}

// ---- plan and usage ----

export function PlanPage() {
  const { t } = useI18n()
  const q = useAccountPlan()
  const d = q.data
  return (
    <>
      <PageHeader eyebrow={t('nav_plan')} title={t('plan_usage')} description={t('plan_usage_p')} />
      <ErrorAlert error={q.error} />
      {q.isPending ? <Skeleton className="h-48" /> : d && (
        <div className="grid gap-4 lg:grid-cols-[1fr_1.4fr]">
          <Card>
            <CardHeader>
              <CardDescription className="cap">{t('current_plan')}</CardDescription>
              <CardTitle className="text-2xl">{d.plan.name}</CardTitle>
              <CardAction><Badge variant={d.plan.level > 0 ? 'default' : 'secondary'}>{t('level')} {d.plan.level}</Badge></CardAction>
            </CardHeader>
            <CardContent className="flex flex-col gap-5">
              <div className="flex flex-col gap-2">
                <span className="cap text-muted-foreground">{t('this_period')} · {day(d.plan.period_start)} – {day(d.plan.period_end)}</span>
                <UsageBar used={d.plan.used} quota={d.plan.quota} />
              </div>
              <div className="grid grid-cols-3 gap-3 text-sm">
                <div className="flex flex-col gap-1"><span className="cap text-muted-foreground">{t('speed')}</span><span>{d.plan.relay_kbps ? kbps(d.plan.relay_kbps) : t('unlimited')}</span></div>
                <div className="flex flex-col gap-1"><span className="cap text-muted-foreground">{t('computers')}</span><span className="font-mono">{d.hosts}{d.plan.max_hosts ? ` / ${d.plan.max_hosts}` : ''}</span></div>
                <div className="flex flex-col gap-1"><span className="cap text-muted-foreground">{t('expires')}</span><span>{d.plan.expires ? day(d.plan.expires) : d.plan.level > 0 ? t('no_expiry') : '—'}</span></div>
              </div>
              {d.plan.quota > 0 && d.plan.used >= d.plan.quota && (
                <Alert variant="destructive"><AlertTitle>{t('quota_out_t')}</AlertTitle><AlertDescription>{t('quota_out_p')}</AlertDescription></Alert>
              )}
            </CardContent>
          </Card>
          <UsageChart history={d.history} current={d.plan} />
        </div>
      )}
      {d && (
        <div className="flex flex-col gap-4">
          <div className="flex flex-col gap-1">
            <h2 className="text-lg font-semibold">{t('plans_available')}</h2>
            <p className="text-sm text-muted-foreground">{d.pay ? '' : t('contact_to_buy')}</p>
          </div>
          <Pricing plans={d.plans} current={d.plan.level} action={p => p.level === d.plan.level ? <Button variant="outline" disabled className="w-full">{t('current_plan')}</Button> : (
            <Dialog>
              <DialogTrigger asChild><Button variant={p.level > d.plan.level ? 'default' : 'outline'} className="w-full">{p.level > d.plan.level ? t('upgrade') : t('switch')}</Button></DialogTrigger>
              <DialogContent className="sm:max-w-md">
                <DialogHeader><DialogTitle>{t('get_plan', { name: p.name })}</DialogTitle><DialogDescription>{t('contact_p')}</DialogDescription></DialogHeader>
                <div className="rounded-md border bg-secondary/40 p-3 text-sm whitespace-pre-wrap">{d.contact || t('no_contact')}</div>
              </DialogContent>
            </Dialog>
          )} />
          {d.subs.length > 0 && (
            <Card>
              <CardHeader><CardTitle>{t('sub_history')}</CardTitle></CardHeader>
              <CardContent>
                <Table>
                  <TableHeader><TableRow><TableHead>{t('when')}</TableHead><TableHead>{t('plan')}</TableHead><TableHead>{t('until_col')}</TableHead><TableHead>{t('source')}</TableHead></TableRow></TableHeader>
                  <TableBody>{d.subs.map((s, i) => (
                    <TableRow key={i}><TableCell>{date(s.at)}</TableCell><TableCell>{t('level')} {s.level}</TableCell><TableCell>{s.until ? day(s.until) : '—'}</TableCell><TableCell><Badge variant="outline">{t(`src_${s.source}`)}</Badge></TableCell></TableRow>
                  ))}</TableBody>
                </Table>
              </CardContent>
            </Card>
          )}
        </div>
      )}
    </>
  )
}

// ---- security ----

export function Security() {
  const { t } = useI18n()
  const qc = useQueryClient()
  const act = useActionToast()
  const acct = useAccount()
  const tl = useListParams('/account/list/terminals', 'my-terminals', [], '', 't')
  const sl = useListParams('/account/list/sessions', 'my-sessions', [], '', 's')
  const terms = useQuery({ queryKey: tl.key, queryFn: () => get<Paged<Terminal>>(tl.url), placeholderData: keepPreviousData })
  const sess = useQuery({ queryKey: sl.key, queryFn: () => get<Paged<Session>>(sl.url), placeholderData: keepPreviousData })
  const refresh = () => { qc.invalidateQueries({ queryKey: ['account'] }); qc.invalidateQueries({ queryKey: ['my-terminals'] }); qc.invalidateQueries({ queryKey: ['my-sessions'] }) }
  const me = useMe()
  const u = me.data?.user
  const auth = me.data?.auth
  const [pw, setPw] = useState({ old: '', nw: '', nw2: '' })
  const change = async (e: FormEvent) => {
    e.preventDefault()
    if (pw.nw !== pw.nw2) { await act(() => Promise.reject(new Error('mismatch'))); return }
    if (await act(() => post('/account/password', { old: pw.old, new: pw.nw }), t('ok_saved'))) { setPw({ old: '', nw: '', nw2: '' }); refresh(); qc.invalidateQueries({ queryKey: ['me'] }) }
  }
  // back from GitHub: ?github=linked or ?error=…, said once
  const [sp, setSp] = useSearchParams()
  useEffect(() => {
    const e = sp.get('error'), ok = sp.get('github')
    if (!e && !ok) return
    if (ok === 'linked') toast.success(t('github_linked_ok'))
    else if (e && /^err_[a-z_]+$/.test(e)) toast.error(t(e))
    setSp({}, { replace: true })
  }, [sp, setSp, t])
  const [linking, setLinking] = useState(false)
  const link = async () => { setLinking(true); if (!await act(() => githubGo('link'))) setLinking(false) }
  const unlink = async () => { if (await act(() => post('/account/github/unlink'), t('github_unlinked'))) qc.invalidateQueries({ queryKey: ['me'] }) }
  const canUnlink = !!u?.has_password && !!auth?.password_login
  return (
    <>
      <PageHeader eyebrow={t('nav_security')} title={t('security_t')} description={t('security_p')} />
      <ErrorAlert error={acct.error} />
      <Card>
        <CardHeader><CardTitle>{t('logins_t')}</CardTitle><CardDescription>{t('logins_p')}</CardDescription></CardHeader>
        <CardContent>
          <DataTable rows={terms.data?.rows} loading={terms.isPending} error={terms.error} retry={() => terms.refetch()} rowKey={x => x.fp} maxH="24rem"
            empty={{ icon: MonitorIcon, title: t('no_logins') }}
            columns={[
              { key: 'what', header: t('computer'), cell: x => <Trunc text={x.what || (x.number ? `#${x.number}` : t('a_device'))} /> },
              { key: 'fp', header: t('key'), mono: true, cell: x => `…${x.fp.slice(-8)}` },
              { key: 'status', header: t('status'), cell: x => <OnlineBadge online={x.online} /> },
              { key: 'out', header: <span className="sr-only">{t('actions')}</span>, className: 'text-right', cell: x => (
                <Confirm title={t('signout_t')} description={t('confirm_signout')} action={t('sign_out')}
                  onConfirm={async () => { await act(() => post(`/account/terminals/${x.fp}/signout`)); refresh() }}
                  trigger={<Button variant="ghost" size="sm">{t('sign_out')}</Button>} />
              ) },
            ]} />
          {terms.data && terms.data.total > 0 && <Pager l={tl} total={terms.data.total} pages={terms.data.pages} />}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t('sessions_t')}</CardTitle><CardDescription>{t('sessions_p')}</CardDescription>
          {(sess.data?.total ?? 0) > 1 && <CardAction><Button variant="outline" size="sm" onClick={async () => { await act(() => post('/account/sessions/others/signout')); refresh() }}>{t('sign_out_others')}</Button></CardAction>}
        </CardHeader>
        <CardContent>
          <DataTable rows={sess.data?.rows} loading={sess.isPending} error={sess.error} retry={() => sess.refetch()} rowKey={s => s.id} maxH="24rem"
            columns={[
              { key: 'ua', header: t('browser'), cell: s => <div className="flex min-w-0 items-center gap-1"><Trunc text={s.ua} />{s.current && <Badge variant="secondary">{t('this_one')}</Badge>}</div> },
              { key: 'ip', header: t('ip'), mono: true, cell: s => s.ip },
              { key: 'last', header: t('last_used'), cell: s => <TimeText at={s.last} /> },
              { key: 'out', header: <span className="sr-only">{t('actions')}</span>, className: 'text-right', cell: s => !s.current && <Button variant="ghost" size="sm" onClick={async () => { await act(() => post(`/account/sessions/${s.id}/signout`)); refresh() }}>{t('sign_out')}</Button> },
            ]} />
          {sess.data && sess.data.total > 0 && <Pager l={sl} total={sess.data.total} pages={sess.data.pages} />}
        </CardContent>
      </Card>
      {(auth?.github || u?.github) && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2"><GitHubIcon />GitHub</CardTitle>
            <CardDescription>{u?.github ? t('github_linked_as', { login: u.github }) : t('github_link_p')}</CardDescription>
            <CardAction>
              {u?.github
                ? <Confirm title={t('github_unlink_t')} description={t('github_unlink_p')} action={t('github_unlink')}
                    onConfirm={unlink} trigger={<Button variant="outline" size="sm" disabled={!canUnlink}>{t('github_unlink')}</Button>} />
                : <Button variant="outline" size="sm" disabled={linking} onClick={link}>{linking ? <Spinner data-icon="inline-start" /> : <GitHubIcon data-icon="inline-start" />}{t('github_link')}</Button>}
            </CardAction>
          </CardHeader>
          {u?.github && !canUnlink && <CardContent><p className="text-sm text-muted-foreground">{t('github_only_way')}</p></CardContent>}
        </Card>
      )}
      {auth?.password_login !== false && <Card>
        <CardHeader><CardTitle>{u?.has_password === false ? t('set_password') : t('password')}</CardTitle><CardDescription>{u?.has_password === false ? t('set_password_p') : t('password_p')}</CardDescription></CardHeader>
        <form onSubmit={change}>
          <CardContent>
            <FieldGroup className="max-w-md">
              {u?.has_password !== false && <Field><FieldLabel htmlFor="pw-old">{t('f_old_password')}</FieldLabel><Input id="pw-old" type="password" value={pw.old} onChange={e => setPw({ ...pw, old: e.target.value })} autoComplete="current-password" required /></Field>}
              <Field><FieldLabel htmlFor="pw-new">{t('f_new_password')}</FieldLabel><Input id="pw-new" type="password" value={pw.nw} onChange={e => setPw({ ...pw, nw: e.target.value })} autoComplete="new-password" required minLength={8} /></Field>
              <Field><FieldLabel htmlFor="pw-new2">{t('f_password2')}</FieldLabel><Input id="pw-new2" type="password" value={pw.nw2} onChange={e => setPw({ ...pw, nw2: e.target.value })} autoComplete="new-password" required minLength={8} />
                <FieldDescription>{t('pw_change_hint')}</FieldDescription></Field>
            </FieldGroup>
          </CardContent>
          <CardFooter className="pt-6"><Button type="submit">{u?.has_password === false ? t('set_password') : t('change_password')}</Button></CardFooter>
        </form>
      </Card>}
    </>
  )
}

// ---- settings ----

export function SettingsPage() {
  const { t, lang, setLang } = useI18n()
  const me = useMe()
  const qc = useQueryClient()
  const act = useActionToast()
  const u = me.data?.user
  const [name, setName] = useState(u?.name ?? '')
  const [email, setEmail] = useState(u?.email ?? '')
  useEffect(() => { if (u) { setName(u.name); setEmail(u.email) } }, [u])
  const save = async (e: FormEvent) => {
    e.preventDefault()
    if (await act(() => post('/account/profile', { name, email }), t('ok_saved'))) qc.invalidateQueries({ queryKey: ['me'] })
  }
  return (
    <>
      <PageHeader eyebrow={t('nav_settings')} title={t('settings_t')} description={t('settings_p')} />
      <Card>
        <CardHeader><CardTitle>{t('profile')}</CardTitle><CardDescription>{u?.login}</CardDescription></CardHeader>
        <form onSubmit={save}>
          <CardContent>
            <FieldGroup className="max-w-md">
              <Field><FieldLabel htmlFor="p-name">{t('f_name')}</FieldLabel><Input id="p-name" value={name} onChange={e => setName(e.target.value)} maxLength={64} /></Field>
              <Field><FieldLabel htmlFor="p-email">{t('f_email_opt')}</FieldLabel><Input id="p-email" type="email" value={email} onChange={e => setEmail(e.target.value)} maxLength={128} /></Field>
            </FieldGroup>
          </CardContent>
          <CardFooter className="pt-6"><Button type="submit">{t('save')}</Button></CardFooter>
        </form>
      </Card>
      <Card>
        <CardHeader><CardTitle>{t('language')}</CardTitle><CardDescription>{t('language_p')}</CardDescription></CardHeader>
        <CardContent className="flex gap-2">
          <Button variant={lang === 'en' ? 'default' : 'outline'} onClick={() => setLang('en')}>English</Button>
          <Button variant={lang === 'zh' ? 'default' : 'outline'} onClick={() => setLang('zh')}>中文</Button>
        </CardContent>
      </Card>
    </>
  )
}

type LinkInfo = { user_code: string; name: string; host: string; ip: string; created: number; expires: number }

/** /app/link?code=XXXX-XXXX: the page YCode opens to add its computer; the user compares the code and allows it */
export function LinkPage() {
  const { t } = useI18n()
  const code = new URLSearchParams(window.location.search).get('code') ?? ''
  const info = useQuery({ queryKey: ['link', code], queryFn: () => get<LinkInfo>(`/account/link/${encodeURIComponent(code)}`), enabled: !!code, retry: false })
  const [answer, setAnswer] = useState<'allowed' | 'denied' | null>(null)
  const act = useMutation({
    mutationFn: (approve: boolean) => post(`/account/link/${encodeURIComponent(code)}`, { approve }),
    onSuccess: (_, approve) => setAnswer(approve ? 'allowed' : 'denied'),
  })
  const x = info.data
  return (
    <>
      <PageHeader eyebrow={t('nav_add')} title={t('link_t')} description={t('link_p')} />
      <Card className="max-w-xl">
        {answer ? (
          <CardContent>
            <Alert>
              {answer === 'allowed' ? <CheckCircle2Icon /> : <XCircleIcon />}
              <AlertTitle>{t(answer === 'allowed' ? 'link_done_t' : 'link_denied_t')}</AlertTitle>
              <AlertDescription>{t(answer === 'allowed' ? 'link_done_p' : 'link_denied_p')}</AlertDescription>
            </Alert>
          </CardContent>
        ) : !code ? (
          <CardContent><EmptyState icon={GlobeIcon} title={t('link_none')} /></CardContent>
        ) : info.isPending ? (
          <CardContent><Skeleton className="h-48 w-full" /></CardContent>
        ) : info.error ? (
          <CardContent><ErrorAlert error={info.error} /></CardContent>
        ) : x && (
          <>
            <CardHeader>
              <CardDescription>{t('link_code')}</CardDescription>
              <CardTitle className="font-mono text-3xl tracking-[.18em] sm:text-4xl">{x.user_code}</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              {act.error && <ErrorAlert error={act.error} />}
              <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 text-sm">
                <dt className="text-muted-foreground">{t('link_name')}</dt>
                <dd className="flex min-w-0 items-center gap-2 truncate"><LaptopIcon className="size-4 flex-none text-muted-foreground" />{x.name || x.host || '—'}{x.name && x.host && <span className="truncate text-muted-foreground">{x.host}</span>}</dd>
                <dt className="text-muted-foreground">{t('link_from')}</dt><dd className="font-mono">{x.ip}</dd>
                <dt className="text-muted-foreground">{t('link_asked')}</dt><dd>{ago(x.created, t)} · {t('expires_in')} <Countdown until={x.expires} /></dd>
              </dl>
            </CardContent>
            <CardFooter className="gap-2">
              <Button onClick={() => act.mutate(true)} disabled={act.isPending}>{act.isPending && act.variables ? <Spinner data-icon="inline-start" /> : <CheckCircle2Icon data-icon="inline-start" />}{t('link_allow')}</Button>
              <Button variant="outline" onClick={() => act.mutate(false)} disabled={act.isPending}>{t('link_deny')}</Button>
            </CardFooter>
          </>
        )}
      </Card>
    </>
  )
}

/** /app/nodes: the relay servers, which the plan includes, and how far each is from the user's computers */
export function NodesPage() {
  const { t, lang } = useI18n()
  const r = useQuery({ queryKey: ['user-nodes'], queryFn: () => get<NodesData>('/nodes'), refetchInterval: 30_000 })
  const comps = r.data?.computers ?? []
  const [pick, setPick] = useState(0)
  const comp = comps[Math.min(pick, Math.max(comps.length - 1, 0))]
  const measure = (id: string) => comp?.results.find(x => x.id === id)
  const d = r.data
  const byWho = d?.pref_by ? d.pref_by.replace('computer ', t('pref_by_computer') + ' ') : ''
  return (
    <>
      <PageHeader eyebrow={t('nav_g_computers')} title={t('nav_nodes')} description={t('nodes_p')} />
      <ErrorAlert error={r.error} />
      {d?.pref_state === 'fallback' && (
        <Alert className="mb-4"><ActivityIcon /><AlertTitle>{t('pref_fallback_t', { name: d.pref_name || d.pref })}</AlertTitle><AlertDescription>{t('pref_fallback_p')}</AlertDescription></Alert>
      )}
      {d?.pref_at ? (
        <Alert className="mb-4">
          <ClockIcon />
          <AlertTitle>{t('pref_changed', { who: byWho, when: ago(d.pref_at, t), name: d.pref ? (d.pref_name || d.pref) : t('pref_auto') })}</AlertTitle>
          <AlertDescription>{t('pref_changed_p')}</AlertDescription>
        </Alert>
      ) : null}
      {r.isPending ? <RowsSkeleton rows={4} /> : !r.data?.nodes.length ? <EmptyState icon={ActivityIcon} title={t('no_nodes_user')} /> : (
        <Card>
          <CardHeader>
            <CardDescription>{comp ? t('measured_by', { name: comp.name || String(comp.number) }) + ' · ' + ago(comp.at, t) : t('no_measure')}</CardDescription>
            {comps.length > 1 && (
              <CardAction className="flex flex-wrap gap-1">{comps.map((c, i) => <Button key={c.number} size="sm" variant={i === pick ? 'secondary' : 'ghost'} onClick={() => setPick(i)}>{c.name || c.number}</Button>)}</CardAction>
            )}
          </CardHeader>
          <CardContent className="overflow-x-auto">
            <Table>
              <TableHeader><TableRow><TableHead className="w-24">{t('pref_use')}</TableHead><TableHead>{t('name')}</TableHead><TableHead>{t('plan')}</TableHead><TableHead>{t('status')}</TableHead><TableHead className="text-right">{t('load')}</TableHead><TableHead className="text-right">RTT</TableHead></TableRow></TableHeader>
              <TableBody>
                <TableRow>
                  <TableCell>{!d?.pref && <Badge>{t('pref_chosen')}</Badge>}</TableCell>
                  <TableCell colSpan={5}><div className="flex flex-col"><span className="font-medium">{t('pref_auto')}</span><span className="text-xs text-muted-foreground">{t('pref_auto_p')}</span></div></TableCell>
                </TableRow>
                {r.data.nodes.map(n => {
                  const m = measure(n.id)
                  return (
                    <TableRow key={n.id} className={n.in_plan ? '' : 'text-muted-foreground'}>
                      <TableCell>{d?.pref === n.id && <Badge>{t('pref_chosen')}</Badge>}</TableCell>
                      <TableCell><div className="flex min-w-0 flex-col"><span className="truncate font-medium">{n.name}</span>{n.region && <span className="text-xs text-muted-foreground">{(lang === 'zh' ? n.region_zh || n.region_en : n.region_en || n.region_zh) || n.region}</span>}</div></TableCell>
                      <TableCell>{n.in_plan ? <Badge variant="secondary">{t('in_plan')}</Badge> : <Badge variant="outline">{t('not_in_plan')}</Badge>}</TableCell>
                      <TableCell><OnlineBadge online={n.online} /></TableCell>
                      <TableCell className="text-right tabular-nums">{n.online ? `${n.load}%` : '—'}</TableCell>
                      <TableCell className="text-right tabular-nums">{!m ? '—' : m.rtt_ms < 0 ? t('no_answer') : `${m.rtt_ms} ms${m.loss ? ` · ${t('loss')} ${m.loss}%` : ''}`}</TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      )}
    </>
  )
}
