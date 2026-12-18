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
  const K = 1024
  if (n < K) return `${n} B`
  const u = ['KB', 'MB', 'GB', 'TB']
  let v = n / K, i = 0
  while (v >= K && i < u.length - 1) { v /= K; i++ }
  return `${v >= 100 || Number.isInteger(v) ? Math.round(v) : v.toFixed(1)} ${u[i]}`
}

export function duration(sec: number) {
  if (sec < 60) return `${Math.round(sec)}s`
  if (sec < 3600) return `${Math.floor(sec / 60)}m ${Math.round(sec % 60)}s`
  return `${Math.floor(sec / 3600)}h ${Math.floor((sec % 3600) / 60)}m`
}

export function kbps(n: number) {
  if (n >= 1000) return `${(n / 1000).toFixed(n % 1000 ? 1 : 0)} Mbps`
  return `${n} kbps`
}

/** an amount in the smallest unit (cents), in its currency */
export function price(amount: number, currency: string, lang: string) {
  try {
    return new Intl.NumberFormat(lang === 'zh' ? 'zh-CN' : 'en-US', { style: 'currency', currency, maximumFractionDigits: 2 }).format(amount / 100)
  } catch {
    return `${(amount / 100).toFixed(2)} ${currency}`
  }
}

export function day(t?: number) {
  if (!t || t <= 0) return '—'
  const d = new Date(t * 1000)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`
}

// a time in milliseconds: 45 ms, 2.7 s
export function ms(n: number) {
  return n < 1000 ? `${Math.round(n)} ms` : `${(n / 1000).toFixed(n < 10000 ? 1 : 0)} s`
}
