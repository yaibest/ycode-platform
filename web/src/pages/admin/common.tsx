import { useState } from 'react'
import { useSearchParams } from 'react-router'
import type { Call } from '../../api'
import { bytes, date, duration } from '../../format'
import { useI18n } from '../../i18n'
import { Table } from '../../ui'

/** the list's search and page, kept in the address (back and forward keep them) */
export function useListParams() {
  const [sp, setSp] = useSearchParams()
  const q = sp.get('q') ?? ''
  const p = Math.max(1, Number(sp.get('p') ?? 1) || 1)
  const set = (nq: string, np: number) => {
    const n = new URLSearchParams()
    if (nq) n.set('q', nq)
    if (np > 1) n.set('p', String(np))
    setSp(n)
  }
  return { q, p, setQ: (v: string) => set(v, 1), setP: (v: number) => set(q, v) }
}

export function SearchBox({ value, onSearch, placeholder }: { value: string; onSearch: (v: string) => void; placeholder: string }) {
  const { t } = useI18n()
  const [v, setV] = useState(value)
  return (
    <form className="mb-4 flex flex-wrap gap-2.5" role="search" onSubmit={e => { e.preventDefault(); onSearch(v.trim()) }}>
      <input className="field max-w-[360px]" type="search" value={v} onChange={e => setV(e.target.value)} placeholder={placeholder} aria-label={placeholder} />
      <button className="btn btn-ghost">{t('search')}</button>
    </form>
  )
}

export function CallsTable({ rows }: { rows: Call[] }) {
  const { t } = useI18n()
  return (
    <Table head={[t('th_time'), t('th_caller'), t('th_callee'), t('th_result'), t('th_relay'), t('th_bytes'), t('th_duration')]}>
      {rows.map(c => {
        const ok = c.result === 'accepted' || c.result === 'ok' || !!c.accepted
        return (
          <tr key={c.call_id + c.start}>
            <td>{date(c.start)}</td>
            <td><span className="font-mono">{c.caller}</span><span className="block font-mono text-[12.5px] text-dim">{c.caller_ip}</span></td>
            <td><span className="font-mono">{c.callee}</span><span className="block font-mono text-[12.5px] text-dim">{c.callee_ip}</span></td>
            <td><span className={`tag ${ok ? 'tag-blue' : 'tag-red'}`}>{c.result || '—'}</span>{c.end_reason && <span className="block text-[12.5px] text-dim">{c.end_reason}</span>}</td>
            <td className="font-mono text-[13px]">{c.relays?.join(' / ') || '—'}</td>
            <td className="font-mono">{bytes(c.up + c.down)}</td>
            <td className="font-mono">{c.end && c.accepted ? duration(c.end - c.accepted) : '—'}</td>
          </tr>
        )
      })}
    </Table>
  )
}
