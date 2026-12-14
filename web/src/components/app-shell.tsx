import type { ComponentType, ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { NavLink, Outlet, useLocation, useNavigate } from 'react-router'
import { ChevronsUpDownIcon, LanguagesIcon, LayoutDashboardIcon, LogOutIcon, ShieldIcon, UserCogIcon } from 'lucide-react'
import { post, setCsrf, useMe } from '@/lib/api'
import { useI18n } from '@/lib/i18n'
import { Brand } from '@/components/brand'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuGroup, DropdownMenuItem, DropdownMenuLabel, DropdownMenuRadioGroup,
  DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger, DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Separator } from '@/components/ui/separator'
import {
  Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupContent, SidebarGroupLabel, SidebarHeader, SidebarInset,
  SidebarMenu, SidebarMenuBadge, SidebarMenuButton, SidebarMenuItem, SidebarProvider, SidebarRail, SidebarTrigger, useSidebar,
} from '@/components/ui/sidebar'

export type NavItem = { to: string; label: string; icon: ComponentType; end?: boolean; badge?: ReactNode; also?: string[] }   // also: pages under it in the top bar
export type NavGroup = { label?: string; items: NavItem[] }

export function initials(name: string) {
  const p = name.trim().split(/\s+/)
  return ((p[0]?.[0] ?? '?') + (p.length > 1 ? p[p.length - 1][0] : '')).toUpperCase()
}

function UserMenu({ console: inConsole }: { console: boolean }) {
  const { t, lang, setLang } = useI18n()
  const me = useMe()
  const qc = useQueryClient()
  const nav = useNavigate()
  const { isMobile } = useSidebar()
  const u = me.data?.user
  if (!u) return null
  const logout = async () => {
    await post('/logout').catch(() => {})
    setCsrf('')
    await qc.resetQueries()
    nav('/login')
  }
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton size="lg" className="data-[state=open]:bg-sidebar-accent">
              <Avatar className="size-8 rounded-md"><AvatarFallback className="rounded-md text-xs">{initials(u.name)}</AvatarFallback></Avatar>
              <div className="grid flex-1 text-left text-sm leading-tight">
                <span className="truncate font-medium">{u.name}</span>
                <span className="truncate text-xs text-muted-foreground">{u.email || u.login}</span>
              </div>
              <ChevronsUpDownIcon className="ml-auto" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent className="min-w-56" side={isMobile ? 'bottom' : 'right'} align="end" sideOffset={4}>
            <DropdownMenuLabel className="font-normal">
              <div className="grid text-sm leading-tight">
                <span className="truncate font-medium">{u.name}</span>
                <span className="truncate text-xs text-muted-foreground">{u.login}</span>
              </div>
            </DropdownMenuLabel>
            <DropdownMenuSeparator />
            <DropdownMenuGroup>
              <DropdownMenuItem onSelect={() => nav('/app/settings')}><UserCogIcon />{t('nav_settings')}</DropdownMenuItem>
              {u.admin && (inConsole
                ? <DropdownMenuItem onSelect={() => nav('/app')}><LayoutDashboardIcon />{t('to_app')}</DropdownMenuItem>
                : <DropdownMenuItem onSelect={() => nav('/admin')}><ShieldIcon />{t('nav_console')}</DropdownMenuItem>)}
              <DropdownMenuSub>
                <DropdownMenuSubTrigger><LanguagesIcon />{t('language')}</DropdownMenuSubTrigger>
                <DropdownMenuSubContent>
                  <DropdownMenuRadioGroup value={lang} onValueChange={v => setLang(v as 'en' | 'zh')}>
                    <DropdownMenuRadioItem value="en">English</DropdownMenuRadioItem>
                    <DropdownMenuRadioItem value="zh">中文</DropdownMenuRadioItem>
                  </DropdownMenuRadioGroup>
                </DropdownMenuSubContent>
              </DropdownMenuSub>
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={logout}><LogOutIcon />{t('logout')}</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}

function NavLinkItem({ item }: { item: NavItem }) {
  const loc = useLocation()
  const { setOpenMobile } = useSidebar()
  const active = item.end ? loc.pathname === item.to : loc.pathname === item.to || loc.pathname.startsWith(item.to + '/')
  const Icon = item.icon
  return (
    <SidebarMenuItem>
      <SidebarMenuButton asChild isActive={active} tooltip={item.label}>
        <NavLink to={item.to} end={item.end} onClick={() => setOpenMobile(false)}><Icon /><span>{item.label}</span></NavLink>
      </SidebarMenuButton>
      {item.badge !== undefined && item.badge !== null && item.badge !== 0 && <SidebarMenuBadge>{item.badge}</SidebarMenuBadge>}
    </SidebarMenuItem>
  )
}

/** the app's frame: a sidebar (the brand, the groups, the user's menu), a top bar with the page's name, the page */
export function AppShell({ groups, console: inConsole = false, aside }: { groups: NavGroup[]; console?: boolean; aside?: ReactNode }) {
  const me = useMe()
  const { t } = useI18n()
  const loc = useLocation()
  const all = groups.flatMap(g => g.items)
  const current = [...all].sort((a, b) => b.to.length - a.to.length).find(i => loc.pathname === i.to || i.also?.includes(loc.pathname) || (!i.end && loc.pathname.startsWith(i.to + '/')))
  return (
    <SidebarProvider>
      <Sidebar collapsible="icon" variant="inset">
        <SidebarHeader>
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton size="lg" asChild>
                <NavLink to={inConsole ? '/admin' : '/app'}>
                  <Brand name={me.data?.platform.name} />
                  {inConsole && <Badge variant="secondary" className="ml-auto">{t('nav_console')}</Badge>}
                </NavLink>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarHeader>
        <SidebarContent>
          {groups.map((g, i) => (
            <SidebarGroup key={i}>
              {g.label && <SidebarGroupLabel>{g.label}</SidebarGroupLabel>}
              <SidebarGroupContent>
                <SidebarMenu>{g.items.map(item => <NavLinkItem key={item.to} item={item} />)}</SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          ))}
        </SidebarContent>
        <SidebarFooter>
          {aside}
          <UserMenu console={inConsole} />
        </SidebarFooter>
        <SidebarRail />
      </Sidebar>
      <SidebarInset className="min-w-0">
        <header className="flex h-14 flex-none items-center gap-2 border-b px-4">
          <SidebarTrigger className="-ml-1" />
          <Separator orientation="vertical" className="mr-1 data-[orientation=vertical]:h-4" />
          <span className="truncate text-sm font-medium">{current?.label}</span>
        </header>
        <main className="mx-auto flex w-full max-w-6xl min-w-0 flex-1 flex-col gap-6 p-4 md:p-6">
          <Outlet />
        </main>
      </SidebarInset>
    </SidebarProvider>
  )
}
