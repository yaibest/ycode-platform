import { useQuery } from '@tanstack/react-query'

// The platform's JSON API (/api). Errors come as {"error": key}: thrown as ApiError(key), the pages translate it.
// The session is an HttpOnly cookie; POSTs carry its CSRF value (from /api/me or the login's answer) in X-CSRF.
let csrf = ''
let lang = 'en'
export const setCsrf = (v: string) => { csrf = v }
export const setApiLang = (v: string) => { lang = v }

export class ApiError extends Error {
  key: string
  status: number
  detail?: string
  constructor(key: string, status: number, detail?: string) { super(key); this.key = key; this.status = status; this.detail = detail }
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  let r: Response
  try {
    r = await fetch('/api' + path, {
      method,
      credentials: 'same-origin',
      headers: method === 'GET' ? { 'X-Lang': lang } : { 'Content-Type': 'application/json', 'X-CSRF': csrf, 'X-Lang': lang },
      body: body === undefined ? (method === 'GET' ? undefined : '{}') : JSON.stringify(body),
    })
  } catch {
    throw new ApiError('err_network', 0)
  }
  const data = await r.json().catch(() => ({}))
  if (!r.ok) throw new ApiError(data.error ?? 'err_network', r.status, data.detail)
  return data as T
}

export const get = <T,>(path: string) => call<T>('GET', path)
export const post = <T = { ok: boolean },>(path: string, body?: unknown) => call<T>('POST', path, body)

export type User = { id: string; login: string; name: string; email: string; admin: boolean; fresh: boolean; github: string; has_password: boolean }
export type Me = {
  platform: { name: string; link: string }
  signup: 'off' | 'invite' | 'open'
  user: User | null
  csrf: string
  email_wanted: boolean
  email_verify: boolean
  reset: boolean
  captcha_signup: boolean
  captcha_login: boolean
  domains: string[] | null
  contact: string
  auth: { password_login: boolean; password_signup: boolean; github: boolean }
}

/** whether anyone can sign up here now (the sign-up open or by invite, and a way to: the form or GitHub) */
export const canSignup = (me?: Me) => !!me && me.signup !== 'off' && (me.auth.password_signup || me.auth.github)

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
export type PlanData = { level: number; name: string; quota: number; used: number; period_start: number; period_end: number; relay_kbps: number; max_hosts: number; expires: number }
export type AccountData = { devices: Device[]; terminals: Terminal[]; sessions: Session[]; plan: PlanData; counts?: { devices: number; online: number; shares: number; terminals: number; sessions: number } }
export type Price = { months: number; currency: string; amount: number }
export type ModelTerms = { monthly_bytes: number; relay_kbps: number }
export type Plan = { level: number; name: string; desc?: string; monthly_bytes: number; relay_kbps: number; max_hosts: number; models?: Record<string, ModelTerms> | null; prices?: Price[] | null; public: boolean; off?: boolean; accounts?: number; scope?: 'public' | 'custom' | 'internal'; for_groups?: string[] | null; for_logins?: string[] | null; custom?: boolean }
export type UsagePeriod = { start: number; end: number; level: number; used: number }
export type SubRec = { at: number; account: string; level: number; start: number; until: number; source: string; order?: string; by?: string; note?: string; login?: string; by_login?: string }
export type AccountPlan = { plan: PlanData; plans: Plan[]; history: UsagePeriod[]; subs: SubRec[]; contact: string; pay: boolean; hosts: number }
export type Stats = { pending: number; paid: number; exhausted: number; relay_nodes: number; nodes: number; clients: number; calls: number; allocs: number; relayed_today: number; enrolled: number; accounts: number }
export type Call = { call_id: string; start: number; accepted?: number; result: string; end?: number; end_reason?: string; ended_by?: string; caller: string; caller_ip: string; caller_app?: string; callee: string; callee_ip: string; auth: string; relays?: string[]; bill_to?: string; up: number; down: number; rounds?: Round[]; p2p?: string; p2p_at?: number; p2p_ms?: number; punch?: string; path?: string }
export type Round = { n: number; s: string; r: string; ms?: number; path?: string; hard?: string; sock?: number; m?: number; sent?: number[] }
export type Nat = { udp?: boolean; map?: string; alloc?: string; delta?: number; block?: number[]; filter?: string; open?: boolean; ip_varies?: boolean; lead?: boolean; pub_ip?: string }
export type PunchStats = {
  days: number; from: number; cut: boolean; calls: number; accepted: number; punched: number; direct: number; lost: number; timed: number; p50_ms: number; p95_ms: number
  strategies: { s: string; tried: number; ok: number; p50_ms: number }[]; no_punch: Record<string, number>
  online: number; profiled: number; udp: number; proven: number; map: Record<string, number>; alloc: Record<string, number>; filter: Record<string, number>; brute_off: boolean; generated: number
}
export type AdminDevice = { number: number; name: string; host: string; model: string; serial: string; key_gen: number; enrolled: number; last_seen: number; cert_until: number; owner: string; owner_login: string; disabled: string; frozen_till: number; online: boolean }
export type AdminAccount = { id: string; login: string; name: string; email: string; created: number; admin: boolean; disabled: string; verified: boolean; pending: boolean; level: number; plan: string; level_until: number; devices: number; terminals: number; brute_off?: boolean; github?: string }
export type Invite = { id: string; created: number; expires: number; left: number; used: number; by: string; note: string; expired: boolean }
export type Page<T> = { rows: T[]; page: number; size: number; total: number; pages: number; more: boolean; pending?: number }
export type Audit = { at: number; who: string; who_login: string; what: string; target: string; ip: string }
export type RelayNode = { id: string; name: string; region?: string; plans?: number[] | null; created: number; disabled?: boolean; last_seen?: number; udp?: string[]; ws?: string; capacity?: number; version?: string; online: boolean; allocs: number; bytes: number; since?: number }
export type Settings = {
  signup: string; link: string; name: string; url: string; relay_ws: string; relay_udp: string[] | null; serial: number; server_key: string
  share_needs_owner: boolean; relay_needs_owner: boolean; brute_off?: boolean
  email_verify: boolean; approval: boolean; domains: string[] | null; default_level: number; captcha: boolean; contact: string
  smtp: { host: string; port: number; user: string; from: string; tls: string; has_pass: boolean; ready: boolean }
  github: { on: boolean; client_id: string; has_secret: boolean; ready: boolean; callback: string }
  password_login_off: boolean; password_signup_off: boolean; self_github: string
}

/** to GitHub: log in (or sign up, with an invite) or link it to the account logged in */
export async function githubGo(mode: 'login' | 'link', opts: { invite?: string; next?: string } = {}) {
  const r = await post<{ url: string }>('/auth/github/start', { mode, ...opts })
  window.location.assign(r.url)
}
export type NodeView = { id: string; name: string; region?: string; region_en?: string; region_zh?: string; in_plan: boolean; online: boolean; load: number; probe?: string }
export type ProbeResult = { id: string; rtt_ms: number; loss: number }
export type NodesData = { pref: string; pref_name?: string; pref_prev?: string; pref_by?: string; pref_at?: number; pref_state?: string; nodes: NodeView[]; computers: { number: number; name: string; at: number; results: ProbeResult[] }[] | null}
