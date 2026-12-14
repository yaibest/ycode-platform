import { useSearchParams } from 'react-router'

// A list's state in the address (docs/web.md "lists"): ?p= the page, ?n= its size (20, 50, 100), ?q= the search,
// ?sort= a column key ("-" before it: descending) and any filters the page names. A refresh, back and forward and a
// shared link land on the same page; a new search, filter or size starts again at page 1.

export const PAGE_SIZES = [20, 50, 100] as const

export type Paged<T> = { rows: T[]; page: number; size: number; total: number; pages: number; more: boolean; pending?: number }

export function useListParams(path: string, key: string, filters: string[] = [], defaultSort = '') {
  const [sp, setSp] = useSearchParams()
  const p = Math.max(1, Number(sp.get('p') ?? 1) || 1)
  const n = PAGE_SIZES.includes(Number(sp.get('n')) as 20) ? Number(sp.get('n')) : 20
  const q = sp.get('q') ?? ''
  const sort = sp.get('sort') ?? defaultSort
  const f: Record<string, string> = {}
  for (const k of filters) f[k] = sp.get(k) ?? ''
  const write = (ch: Record<string, string | number>) => {
    const next = new URLSearchParams(sp)
    for (const [k, v] of Object.entries(ch)) {
      const s = String(v)
      if (!s || (k === 'p' && s === '1') || (k === 'n' && s === '20') || (k === 'sort' && s === defaultSort)) next.delete(k)
      else next.set(k, s)
    }
    setSp(next)
  }
  const qs = new URLSearchParams()
  qs.set('p', String(p))
  qs.set('n', String(n))
  if (q) qs.set('q', q)
  if (sort) qs.set('sort', sort)
  for (const k of filters) if (f[k]) qs.set(k, f[k])
  return {
    p, n, q, sort, f,
    setP: (v: number) => write({ p: v }),
    setN: (v: number) => write({ n: v, p: 1 }),
    setQ: (v: string) => write({ q: v, p: 1 }),
    setSort: (v: string) => write({ sort: v, p: 1 }),
    setF: (k: string, v: string) => write({ [k]: v, p: 1 }),
    reset: () => setSp(new URLSearchParams()),
    key: [key, p, n, q, sort, ...filters.map(k => f[k])],
    url: `${path}?${qs.toString()}`,
  }
}

export type ListParams = ReturnType<typeof useListParams>
