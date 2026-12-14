import { useSearchParams } from 'react-router'

// A list's state in the address (docs/web.md "lists"): ?p= the page, ?n= its size (20, 50, 100), ?q= the search,
// ?sort= a column key ("-" before it: descending) and any filters the page names. A refresh, back and forward and a
// shared link land on the same page; a new search, filter or size starts again at page 1.

export const PAGE_SIZES = [20, 50, 100] as const

export type Paged<T> = { rows: T[]; page: number; size: number; total: number; pages: number; more: boolean; pending?: number }

// prefix: two lists on one page keep their state apart ("tp", "tn"... for one, "sp", "sn"... for the other)
export function useListParams(path: string, key: string, filters: string[] = [], defaultSort = '', prefix = '') {
  const [sp, setSp] = useSearchParams()
  const k = (x: string) => prefix + x
  const p = Math.max(1, Number(sp.get(k('p')) ?? 1) || 1)
  const n = PAGE_SIZES.includes(Number(sp.get(k('n'))) as 20) ? Number(sp.get(k('n'))) : 20
  const q = sp.get(k('q')) ?? ''
  const sort = sp.get(k('sort')) ?? defaultSort
  const f: Record<string, string> = {}
  for (const x of filters) f[x] = sp.get(k(x)) ?? ''
  const write = (ch: Record<string, string | number>) => {
    const next = new URLSearchParams(sp)
    for (const [x, v] of Object.entries(ch)) {
      const s = String(v)
      if (!s || (x === 'p' && s === '1') || (x === 'n' && s === '20') || (x === 'sort' && s === defaultSort)) next.delete(k(x))
      else next.set(k(x), s)
    }
    setSp(next)
  }
  const qs = new URLSearchParams()
  qs.set('p', String(p))
  qs.set('n', String(n))
  if (q) qs.set('q', q)
  if (sort) qs.set('sort', sort)
  for (const x of filters) if (f[x]) qs.set(x, f[x])
  return {
    p, n, q, sort, f,
    setP: (v: number) => write({ p: v }),
    setN: (v: number) => write({ n: v, p: 1 }),
    setQ: (v: string) => write({ q: v, p: 1 }),
    setSort: (v: string) => write({ sort: v, p: 1 }),
    setF: (k: string, v: string) => write({ [k]: v, p: 1 }),
    reset: () => { const next = new URLSearchParams(sp); for (const x of ['p', 'n', 'q', 'sort', ...filters]) next.delete(k(x)); setSp(next) },
    key: [key, p, n, q, sort, ...filters.map(x => f[x])],
    url: `${path}?${qs.toString()}`,
  }
}

export type ListParams = ReturnType<typeof useListParams>
