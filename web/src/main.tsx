import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter, RouterProvider } from 'react-router'
import { ApiError } from './api'
import { LangProvider } from './i18n'
import { Console, NeedLogin, Shell } from './layout'
import Account from './pages/Account'
import { Login, NotFound, Signup } from './pages/Auth'
import Home from './pages/Home'
import { AccountPage, Accounts } from './pages/admin/Accounts'
import Dashboard from './pages/admin/Dashboard'
import { Device, Devices } from './pages/admin/Devices'
import { AuditPage, Calls, Invites, SettingsPage } from './pages/admin/Other'
import './styles.css'

const qc = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (n, e) => !(e instanceof ApiError && e.status >= 400 && e.status < 500) && n < 2,
      refetchOnWindowFocus: true,
    },
  },
})

const router = createBrowserRouter([
  {
    element: <Shell />,
    children: [
      { path: '/', element: <Home /> },
      { path: '/login', element: <Login /> },
      { path: '/signup', element: <Signup /> },
      { element: <NeedLogin />, children: [{ path: '/account', element: <Account /> }] },
      {
        path: '/admin',
        element: <Console />,
        children: [
          { index: true, element: <Dashboard /> },
          { path: 'devices', element: <Devices /> },
          { path: 'devices/:num', element: <Device /> },
          { path: 'accounts', element: <Accounts /> },
          { path: 'accounts/:id', element: <AccountPage /> },
          { path: 'invites', element: <Invites /> },
          { path: 'calls', element: <Calls /> },
          { path: 'settings', element: <SettingsPage /> },
          { path: 'audit', element: <AuditPage /> },
        ],
      },
      { path: '*', element: <NotFound /> },
    ],
  },
])

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={qc}>
      <LangProvider>
        <RouterProvider router={router} />
      </LangProvider>
    </QueryClientProvider>
  </StrictMode>,
)
