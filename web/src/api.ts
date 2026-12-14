import { useQuery } from '@tanstack/react-query'

// The platform's JSON API (/api). Errors come as {"error": key}: thrown as ApiError(key), the pages translate it.
// The session is an HttpOnly cookie; POSTs carry its CSRF value (from /api/me or the login's answer) in X-CSRF.
let csrf = ''
export const setCsrf = (v: string) => { csrf = v }

export class ApiError extends Error {
  key: string
  status: number
  constructor(key: string, status: number) { super(key); this.key = key; this.status = status }
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  let r: Response
  try {
    r = await fetch('/api' + path, {
      method,
      credentials: 'same-origin',
      headers: method === 'GET' ? {} : { 'Content-Type': 'application/json', 'X-CSRF': csrf },
      body: body === undefined ? (method === 'GET' ? undefined : '{}') : JSON.stringify(body),
    })
  } catch {
    throw new ApiError('err_network', 0)
  }
  const data = await r.json().catch(() => ({}))
  if (!r.ok) throw new ApiError(data.error ?? 'err_network', r.status)
  return data as T
}

export const get = <T,>(path: string) => call<T>('GET', path)
export const post = <T = { ok: boolean },>(path: string, body?: unknown) => call<T>('POST', path, body)

export type User = { id: string; login: string; name: string; email: string; admin: boolean; fresh: boolean }
export type Me = { platform: { name: string; link: string }; signup: 'off' | 'invite' | 'open'; user: User | null; csrf: string }

export function useMe() {
  return useQuery({
    queryKey: ['me'],
    queryFn: async () => {
      const me = await get<Me>('/me')
      setCsrf(me.csrf)
      return me
    },
    staleTime: 60_000,
  })
}

// ---- shapes ----
export type Share = { locator: string; expires: number; uses: number }
export type Device = { number: number; name: string; host: string; model: string; enrolled: number; last_seen: number; online: boolean; since?: number; ip?: string; shares: Share[] }
export type Terminal = { fp: string; what: string; number: number; online: boolean }
export type Session = { id: string; current: boolean; created: number; last: number; ip: string; ua: string }
export type AccountData = { devices: Device[]; terminals: Terminal[]; sessions: Session[] }
export type Stats = { nodes: number; clients: number; calls: number; allocs: number; relayed_today: number; enrolled: number; accounts: number }
export type Call = { call_id: string; start: number; accepted?: number; result: string; end?: number; end_reason?: string; ended_by?: string; caller: string; caller_ip: string; caller_app?: string; callee: string; callee_ip: string; auth: string; relays?: string[]; up: number; down: number }
export type AdminDevice = { number: number; name: string; host: string; model: string; serial: string; key_gen: number; enrolled: number; last_seen: number; cert_until: number; owner: string; owner_login: string; disabled: string; frozen_till: number; online: boolean }
export type AdminAccount = { id: string; login: string; name: string; email: string; created: number; admin: boolean; disabled: string; devices: number; terminals: number }
export type Invite = { id: string; created: number; expires: number; left: number; used: number; by: string; note: string; expired: boolean }
export type Page<T> = { rows: T[]; page: number; more: boolean; total?: number }
export type Audit = { at: number; who: string; who_login: string; what: string; target: string; ip: string }
