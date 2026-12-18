import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { lazy, StrictMode, Suspense, type ComponentType, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter, Navigate, RouterProvider, useLocation } from 'react-router'
import {
  ActivityIcon, CircleDollarSignIcon, GlobeIcon, FileClockIcon, GaugeIcon, KeyRoundIcon, LaptopIcon, LayoutDashboardIcon, MailPlusIcon,
  MonitorIcon, PlusCircleIcon, ReceiptIcon, ServerIcon, Settings2Icon, ShareIcon, ShieldCheckIcon, SlidersHorizontalIcon,
  UserCogIcon, UsersIcon, UsersRoundIcon, ZapIcon,
} from 'lucide-react'
import { ApiError, get, useMe, type Stats } from '@/lib/api'
import { LangProvider, useI18n } from '@/lib/i18n'
import { AppShell, type NavGroup } from '@/components/app-shell'
import { Toaster } from '@/components/ui/sonner'
import { TooltipProvider } from '@/components/ui/tooltip'
import { Skeleton } from '@/components/ui/skeleton'
import { useQuery } from '@tanstack/react-query'
import { Forgot, Landing, Login, NotFound, Reset, Signup, Verify } from '@/pages/public'
// the account's and the console's pages load when first opened (the charts are large)
const appPage = (name: string) => lazy(() => import('@/pages/app').then(m => ({ default: (m as unknown as Record<string, ComponentType>)[name] })))
const adminPage = (name: string) => lazy(() => import('@/pages/admin').then(m => ({ default: (m as unknown as Record<string, ComponentType>)[name] })))
const [Overview, Computers, AddComputer, Shares, PlanPage, Security, SettingsPage, LinkPage, NodesPage] =
  ['Overview', 'Computers', 'AddComputer', 'Shares', 'PlanPage', 'Security', 'SettingsPage', 'LinkPage', 'NodesPage'].map(appPage)
const [Dashboard, Devices, DeviceDetail, Accounts, AccountDetail, Plans, Subscriptions, Invites, Servers, Calls, RegistrationSettings, PlatformSettings, AuditPage, RegionsPage, GroupsPage, Punching] =
  ['Dashboard', 'Devices', 'DeviceDetail', 'Accounts', 'AccountDetail', 'Plans', 'Subscriptions', 'Invites', 'Servers', 'Calls', 'RegistrationSettings', 'PlatformSettings', 'AuditPage', 'RegionsPage', 'GroupsPage', 'Punching'].map(adminPage)
const page = (C: ComponentType) => <Suspense fallback={<Skeleton className="h-64 w-full" />}><C /></Suspense>
import './styles.css'

const qc = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (n, e) => !(e instanceof ApiError && e.status >= 400 && e.status < 500) && n < 2,
      refetchOnWindowFocus: true,
    },
  },
})

function Loading() {
  return <div className="flex min-h-svh items-center justify-center p-8"><Skeleton className="h-40 w-full max-w-md" /></div>
}

/** pages for a logged-in account (to the login, and back here, otherwise) */
function NeedUser({ children }: { children: ReactNode }) {
  const me = useMe()
  const loc = useLocation()
  if (me.isPending) return <Loading />
  if (!me.data?.user) return <Navigate to={`/login?next=${encodeURIComponent(loc.pathname + loc.search)}`} replace />
  return <>{children}</>
}

function NeedAdmin({ children }: { children: ReactNode }) {
  const me = useMe()
  const loc = useLocation()
  if (me.isPending) return <Loading />
  const u = me.data?.user
  if (!u) return <Navigate to={`/login?next=${encodeURIComponent(loc.pathname)}`} replace />
  if (!u.admin) return <Navigate to="/app" replace />
  if (!u.fresh) return <Navigate to={`/login?reauth=1&next=${encodeURIComponent(loc.pathname)}`} replace />
  return <>{children}</>
}

function UserApp() {
  const { t } = useI18n()
  const groups: NavGroup[] = [
    { items: [{ to: '/app', label: t('nav_overview'), icon: LayoutDashboardIcon, end: true }] },
    { label: t('nav_g_computers'), items: [
      { to: '/app/computers', label: t('nav_computers'), icon: LaptopIcon },
      { to: '/app/add', label: t('nav_add'), icon: PlusCircleIcon, also: ['/app/link'] },
      { to: '/app/shares', label: t('nav_shares'), icon: ShareIcon },
      { to: '/app/nodes', label: t('nav_nodes'), icon: ServerIcon },
    ] },
    { label: t('nav_g_account'), items: [
      { to: '/app/plan', label: t('nav_plan'), icon: CircleDollarSignIcon },
      { to: '/app/security', label: t('nav_security'), icon: ShieldCheckIcon },
      { to: '/app/settings', label: t('nav_settings'), icon: UserCogIcon },
    ] },
  ]
  return <NeedUser><AppShell groups={groups} /></NeedUser>
}

function ConsoleApp() {
  const { t } = useI18n()
  const stats = useQuery({ queryKey: ['stats'], queryFn: () => get<Stats>('/admin/stats'), refetchInterval: 30_000, enabled: !!useMe().data?.user?.admin })
  const groups: NavGroup[] = [
    { items: [{ to: '/admin', label: t('dashboard'), icon: GaugeIcon, end: true }] },
    { label: t('nav_g_manage'), items: [
      { to: '/admin/accounts', label: t('accounts'), icon: UsersIcon, badge: stats.data?.pending || undefined },
      { to: '/admin/groups', label: t('groups'), icon: UsersRoundIcon },
      { to: '/admin/devices', label: t('devices'), icon: MonitorIcon },
      { to: '/admin/invites', label: t('invites'), icon: MailPlusIcon },
    ] },
    { label: t('nav_g_business'), items: [
      { to: '/admin/plans', label: t('plans'), icon: KeyRoundIcon },
      { to: '/admin/subscriptions', label: t('subscriptions'), icon: ReceiptIcon },
    ] },
    { label: t('nav_g_infra'), items: [
      { to: '/admin/servers', label: t('servers'), icon: ServerIcon },
      { to: '/admin/regions', label: t('regions'), icon: GlobeIcon },
      { to: '/admin/calls', label: t('calls'), icon: ActivityIcon },
      { to: '/admin/punching', label: t('punching'), icon: ZapIcon },
    ] },
    { label: t('nav_g_settings'), items: [
      { to: '/admin/registration', label: t('registration'), icon: SlidersHorizontalIcon },
      { to: '/admin/platform', label: t('platform'), icon: Settings2Icon },
      { to: '/admin/audit', label: t('audit'), icon: FileClockIcon },
    ] },
  ]
  return <NeedAdmin><AppShell groups={groups} console /></NeedAdmin>
}

const router = createBrowserRouter([
  { path: '/', element: <Landing /> },
  { path: '/login', element: <Login /> },
  { path: '/signup', element: <Signup /> },
  { path: '/forgot', element: <Forgot /> },
  { path: '/reset', element: <Reset /> },
  { path: '/verify', element: <Verify /> },
  { path: '/account', element: <Navigate to="/app" replace /> },
  {
    path: '/app',
    element: <UserApp />,
    children: [
      { index: true, element: page(Overview) },
      { path: 'computers', element: page(Computers) },
      { path: 'add', element: page(AddComputer) },
      { path: 'link', element: page(LinkPage) },
      { path: 'shares', element: page(Shares) },
      { path: 'nodes', element: page(NodesPage) },
      { path: 'plan', element: page(PlanPage) },
      { path: 'security', element: page(Security) },
      { path: 'settings', element: page(SettingsPage) },
    ],
  },
  {
    path: '/admin',
    element: <ConsoleApp />,
    children: [
      { index: true, element: page(Dashboard) },
      { path: 'devices', element: page(Devices) },
      { path: 'devices/:num', element: page(DeviceDetail) },
      { path: 'accounts', element: page(Accounts) },
      { path: 'accounts/:id', element: page(AccountDetail) },
      { path: 'plans', element: page(Plans) },
      { path: 'subscriptions', element: page(Subscriptions) },
      { path: 'invites', element: page(Invites) },
      { path: 'servers', element: page(Servers) },
      { path: 'regions', element: page(RegionsPage) },
      { path: 'groups', element: page(GroupsPage) },
      { path: 'calls', element: page(Calls) },
      { path: 'punching', element: page(Punching) },
      { path: 'registration', element: page(RegistrationSettings) },
      { path: 'platform', element: page(PlatformSettings) },
      { path: 'audit', element: page(AuditPage) },
    ],
  },
  { path: '*', element: <NotFound /> },
])

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={qc}>
      <LangProvider>
        <TooltipProvider>
          <RouterProvider router={router} />
          <Toaster position="top-center" />
        </TooltipProvider>
      </LangProvider>
    </QueryClientProvider>
  </StrictMode>,
)
