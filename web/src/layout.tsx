import { useQueryClient } from '@tanstack/react-query'
import { Link, Navigate, NavLink, Outlet, useLocation, useNavigate } from 'react-router'
import { post, setCsrf, useMe } from './api'
import { useI18n } from './i18n'
import { Logo, Skeleton } from './ui'

function LangSwitch() {
  const { lang, setLang } = useI18n()
  const b = (l: 'en' | 'zh', label: string) => (
    <button type="button" onClick={() => setLang(l)} aria-pressed={lang === l}
      className={`cursor-pointer px-2.5 py-2 ${lang === l ? 'bg-paper text-[#0b0c0e]' : 'text-muted hover:text-white'}`}>{label}</button>
  )
  return <span className="flex border border-line2 font-mono text-[11px] leading-none tracking-[.12em]">{b('en', 'EN')}{b('zh', '中文')}</span>
}

export function Shell() {
  const { t } = useI18n()
  const me = useMe()
  const qc = useQueryClient()
  const nav = useNavigate()
  const user = me.data?.user
  const logout = async () => {
    await post('/logout').catch(() => {})
    setCsrf('')
    await qc.invalidateQueries()
    nav('/')
  }
  const link = ({ isActive }: { isActive: boolean }) => `hover:text-white ${isActive ? 'text-white shadow-[inset_0_-1px_0_var(--color-run)]' : ''}`
  return (
    <div className="flex min-h-screen flex-col">
      <a href="#main" className="absolute -left-[9999px] top-0 focus:left-4 focus:top-2 focus:z-50 focus:bg-white focus:px-2.5 focus:py-1.5 focus:text-black">{t('skip')}</a>
      <nav className="sticky top-0 z-20 border-b border-line bg-[rgba(8,9,11,.86)] backdrop-blur-[14px]">
        <div className="wrap flex flex-wrap items-center gap-x-7 gap-y-3 py-3 md:h-16 md:flex-nowrap md:py-0">
          <Link to="/" className="flex flex-none items-center gap-2.5" aria-label="YCode">
            <Logo />
            <span className="font-mono text-[13px] leading-none font-semibold tracking-[.22em] uppercase">YCode</span>
            <span className="cap hidden max-w-[220px] truncate border-l border-line2 pl-2.5 text-[11px] text-dim md:inline">{me.data?.platform.name}</span>
          </Link>
          <div className="order-3 flex w-full gap-6 overflow-x-auto text-sm whitespace-nowrap text-soft md:order-none md:w-auto">
            {user && <NavLink to="/account" className={link}>{t('nav_account')}</NavLink>}
            {user?.admin && <NavLink to="/admin" className={link}>{t('nav_console')}</NavLink>}
          </div>
          <div className="ml-auto flex items-center gap-2.5">
            <LangSwitch />
            {user ? (
              <>
                <span className="hidden max-w-[180px] truncate text-[13.5px] text-muted md:inline" title={user.login}>{user.name}</span>
                <button className="btn btn-ghost btn-sm" onClick={logout}>{t('logout')}</button>
              </>
            ) : (
              me.data && <Link className="btn btn-ghost btn-sm" to="/login">{t('login')}</Link>
            )}
          </div>
        </div>
      </nav>
      <main id="main" className="flex-1"><Outlet /></main>
      <footer className="border-t border-line py-7 text-[13px] text-dim">
        <div className="wrap flex flex-wrap justify-between gap-4">
          <span>{me.data?.platform.name} · {t('footer_what')}</span>
          <span className="font-mono tracking-[.12em]">YCODE · PLATFORM</span>
        </div>
      </footer>
    </div>
  )
}

/** pages for a logged-in account: to the login (and back here) otherwise */
export function NeedLogin() {
  const me = useMe()
  const loc = useLocation()
  if (me.isPending) return <div className="wrap py-14"><Skeleton /></div>
  if (!me.data?.user) return <Navigate to={`/login?next=${encodeURIComponent(loc.pathname)}`} replace />
  return <Outlet />
}

export function Console() {
  const { t } = useI18n()
  const me = useMe()
  const loc = useLocation()
  if (me.isPending) return <div className="wrap py-14"><Skeleton /></div>
  const u = me.data?.user
  if (!u) return <Navigate to={`/login?next=${encodeURIComponent(loc.pathname)}`} replace />
  if (!u.admin) return (
    <div className="wrap py-14">
      <p className="cap mb-3 text-run">403</p>
      <h1 className="m-0 mb-2.5 text-4xl font-bold tracking-[-.035em]">{t('denied_t')}</h1>
      <p className="mb-6 text-muted">{t('denied_p')}</p>
      <Link className="btn btn-ghost" to="/account">{t('nav_account')}</Link>
    </div>
  )
  if (!u.fresh) return <Navigate to={`/login?reauth=1&next=${encodeURIComponent(loc.pathname)}`} replace />
  const item = ({ isActive }: { isActive: boolean }) =>
    `flex border-l px-2.5 py-[7px] text-[14.5px] whitespace-nowrap md:-ml-2.5 ${isActive ? 'border-run bg-run/6 text-text' : 'border-transparent text-muted hover:text-text'}`
  const groups: [string, [string, string, boolean?][]][] = [
    ['c_overview', [['/admin', 'c_dashboard', true]]],
    ['c_manage', [['/admin/devices', 'c_devices'], ['/admin/accounts', 'c_accounts'], ['/admin/invites', 'c_invites']]],
    ['c_records', [['/admin/calls', 'c_calls'], ['/admin/audit', 'c_audit']]],
    ['c_platform', [['/admin/settings', 'c_settings']]],
  ]
  return (
    <div className="wrap grid gap-5 pt-6 pb-24 md:grid-cols-[200px_minmax(0,1fr)] md:gap-12 md:pt-10">
      <aside className="flex gap-1 overflow-x-auto border-b border-line pb-2.5 md:sticky md:top-24 md:block md:self-start md:border-0 md:pb-0" aria-label={t('nav_console')}>
        {groups.map(([g, items]) => (
          <div key={g} className="flex md:mb-6 md:block">
            <p className="cap mb-2.5 hidden text-[10.5px] text-dim md:block">{t(g)}</p>
            {items.map(([to, k, end]) => <NavLink key={to} to={to} end={end} className={item}>{t(k)}</NavLink>)}
          </div>
        ))}
      </aside>
      <div className="min-w-0"><Outlet /></div>
    </div>
  )
}
