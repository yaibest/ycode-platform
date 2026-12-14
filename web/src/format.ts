// dates, ages and byte counts as the pages show them
export function date(t?: number) {
  if (!t || t <= 0) return '—'
  const d = new Date(t * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`
}

export function ago(t: number | undefined, tr: (k: string, v?: Record<string, number>) => string) {
  if (!t || t <= 0) return '—'
  const s = Date.now() / 1000 - t
  if (s < 60) return tr('ago_now')
  if (s < 3600) return tr('ago_min', { n: Math.floor(s / 60) })
  if (s < 48 * 3600) return tr('ago_hour', { n: Math.floor(s / 3600) })
  return tr('ago_day', { n: Math.floor(s / 86400) })
}

export function bytes(n: number) {
  if (n < 1e3) return `${n} B`
  if (n < 1e6) return `${(n / 1e3).toFixed(1)}K`
  if (n < 1e9) return `${(n / 1e6).toFixed(1)}M`
  return `${(n / 1e9).toFixed(2)}G`
}

export function duration(sec: number) {
  if (sec < 60) return `${Math.round(sec)}s`
  if (sec < 3600) return `${Math.floor(sec / 60)}m ${Math.round(sec % 60)}s`
  return `${Math.floor(sec / 3600)}h ${Math.floor((sec % 3600) / 60)}m`
}
