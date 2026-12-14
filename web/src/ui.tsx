import { useEffect, useRef, useState, type ReactNode } from 'react'
import { ApiError } from './api'
import { useI18n } from './i18n'

// The pieces every page uses, in the website's look.

export function Logo({ className = 'h-4 w-auto' }: { className?: string }) {
  return (
    <svg className={className} viewBox="126 156 264 200" aria-hidden="true">
      <defs>
        <linearGradient id="lg" x1="0" y1="0" x2=".7" y2="1"><stop stopColor="#fff" /><stop offset="1" stopColor="#b9bdc4" /></linearGradient>
      </defs>
      <g transform="translate(50 62) scale(1.373333)" fill="url(#lg)">
        <path d="M91 82L148 139L215 72H245L106 211H76L133 154L76 97Z" />
        <path d="M73 125L105 157L73 189L58 174L75 157L58 140Z" />
        <path d="M165 191H224V211H165Z" />
      </g>
    </svg>
  )
}

/** a page's head: a blue label, the title, a line under it, actions at the right */
export function PageHead({ cap, title, lead, children }: { cap?: string; title: ReactNode; lead?: ReactNode; children?: ReactNode }) {
  return (
    <header className="mb-10 flex flex-wrap items-end justify-between gap-6 border-b border-line pb-7">
      <div className="min-w-0">
        {cap && <p className="cap mb-3 text-run">{cap}</p>}
        <h1 className="m-0 mb-2.5 text-[clamp(28px,3.4vw,44px)] leading-[1.08] font-bold tracking-[-.035em] break-words text-balance">{title}</h1>
        {lead && <p className="m-0 max-w-[44em] text-muted">{lead}</p>}
      </div>
      {children && <div className="flex flex-wrap gap-2.5">{children}</div>}
    </header>
  )
}

/** a section: its number and label at the left, its title and line beside */
export function Section({ n, cap, title, lead, id, children }: { n?: string; cap: string; title?: string; lead?: string; id?: string; children: ReactNode }) {
  return (
    <section id={id} className="mt-14 first:mt-0">
      <div className="mb-5 grid items-baseline gap-1.5 md:grid-cols-[220px_1fr] md:gap-8">
        <p className="cap m-0 text-dim">{n && <b className="mr-2.5 font-medium text-run">{n}</b>}{cap}</p>
        {(title || lead) && (
          <div>
            {title && <h2 className="m-0 mb-1 text-[22px] tracking-[-.02em]">{title}</h2>}
            {lead && <p className="m-0 text-[14.5px] text-muted">{lead}</p>}
          </div>
        )}
      </div>
      {children}
    </section>
  )
}

export function Notice({ kind = 'ok', children }: { kind?: 'ok' | 'error' | 'warn'; children: ReactNode }) {
  const c = kind === 'ok' ? 'border-rev/40 bg-rev/7 text-[#bfe9d3]' : kind === 'warn' ? 'border-wait/45 bg-wait/6 text-[#f3d7a8]' : 'border-err/45 bg-err/8 text-[#f6c1bb]'
  const d = kind === 'ok' ? 'bg-rev' : kind === 'warn' ? 'bg-wait' : 'bg-err'
  return (
    <div role={kind === 'error' ? 'alert' : 'status'} className={`mb-6 flex items-start gap-3 border px-4 py-3 text-[14.5px] ${c}`}>
      <span className={`mt-[7px] size-2 flex-none rounded-full ${d}`} />
      <div className="min-w-0 flex-1">{children}</div>
    </div>
  )
}

/** an API error, translated */
export function Err({ e }: { e: unknown }) {
  const { t } = useI18n()
  if (!e) return null
  return <Notice kind="error">{t(e instanceof ApiError ? e.key : 'err_network')}</Notice>
}

export function Empty({ children }: { children: ReactNode }) {
  return <div className="border border-dashed border-line2 p-7 text-center text-sm text-dim">{children}</div>
}

/** a value to copy (a link): shown cut to the box, copied whole */
export function CopyField({ value, className = '' }: { value: string; className?: string }) {
  const { t } = useI18n()
  const [done, setDone] = useState(false)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value)
    } catch {
      const ta = document.createElement('textarea')
      ta.value = value
      document.body.appendChild(ta)
      ta.select()
      document.execCommand('copy')
      ta.remove()
    }
    setDone(true)
    setTimeout(() => setDone(false), 1400)
  }
  return (
    <div className={`flex min-w-0 border border-line2 bg-bg2 ${className}`}>
      <code className="min-w-0 flex-1 truncate px-3 py-[11px] font-mono text-[12.5px] text-soft" title={value}>{value}</code>
      <button type="button" onClick={copy} className={`cap cursor-pointer border-l border-line2 px-3.5 text-[11px] ${done ? 'text-rev' : 'text-muted hover:text-white'}`}>
        {done ? t('copied') : t('copy')}
      </button>
    </div>
  )
}

/** a button that asks first (a modal dialog), then runs; busy while it does */
export function Confirm({ label, question, onYes, className = 'btn btn-sm btn-danger', disabled, children }: {
  label: ReactNode; question: string; onYes: () => Promise<unknown> | void; className?: string; disabled?: boolean; children?: ReactNode
}) {
  const { t } = useI18n()
  const ref = useRef<HTMLDialogElement>(null)
  const [busy, setBusy] = useState(false)
  return (
    <>
      <button type="button" className={className} disabled={disabled || busy} onClick={() => ref.current?.showModal()}>{label}</button>
      <dialog ref={ref} className="m-auto w-[min(440px,calc(100vw-32px))] border border-line2 bg-bg2 p-0 text-text backdrop:bg-black/70">
        <div className="p-6">
          <p className="m-0 mb-4 text-[15px]">{question}</p>
          {children}
          <div className="mt-6 flex justify-end gap-2.5">
            <button type="button" className="btn btn-ghost btn-sm" onClick={() => ref.current?.close()}>{t('cancel')}</button>
            <button type="button" className="btn btn-go btn-sm" disabled={busy} onClick={async () => {
              setBusy(true)
              try { await onYes() } finally { setBusy(false); ref.current?.close() }
            }}>{t('confirm')}</button>
          </div>
        </div>
      </dialog>
    </>
  )
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
  return <label className="block"><span className="cap mb-2 block text-dim">{label}</span>{children}</label>
}

export function Dot({ on, warn, bad, children }: { on?: boolean; warn?: boolean; bad?: boolean; children: ReactNode }) {
  return <span className={`dot ${on ? 'dot-on' : ''} ${warn ? 'dot-warn' : ''} ${bad ? 'dot-bad' : ''}`}>{children}</span>
}

/** a table that scrolls sideways in its own box on a narrow window */
export function Table({ head, children }: { head: ReactNode[]; children: ReactNode }) {
  return (
    <div className="overflow-x-auto border border-line">
      <table className="tbl">
        <thead><tr>{head.map((h, i) => <th key={i}>{h}</th>)}</tr></thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  )
}

export function Pager({ page, more, onPage }: { page: number; more: boolean; onPage: (p: number) => void }) {
  const { t } = useI18n()
  if (page <= 1 && !more) return null
  return (
    <div className="mt-3.5 flex items-center justify-between text-[13px] text-dim">
      <button className="btn btn-ghost btn-sm" disabled={page <= 1} onClick={() => onPage(page - 1)}>← {t('prev')}</button>
      <span className="font-mono">{page}</span>
      <button className="btn btn-ghost btn-sm" disabled={!more} onClick={() => onPage(page + 1)}>{t('next')} →</button>
    </div>
  )
}

/** what shows while data comes: lines in its place, never a spinner */
export function Skeleton({ rows = 4 }: { rows?: number }) {
  return (
    <div className="animate-pulse space-y-px border border-line bg-line" aria-hidden="true">
      {Array.from({ length: rows }, (_, i) => <div key={i} className="h-12 bg-bg"><div className="mx-4 mt-[18px] h-3 w-1/3 bg-line2/60" /></div>)}
    </div>
  )
}

/** a short-lived message after an action */
export function useFlash(): [string, (s: string) => void] {
  const [msg, set] = useState('')
  useEffect(() => {
    if (!msg) return
    const id = setTimeout(() => set(''), 3500)
    return () => clearTimeout(id)
  }, [msg])
  return [msg, set]
}

export function Kv({ rows }: { rows: [string, ReactNode][] }) {
  return (
    <div className="grid border-t border-line sm:grid-cols-[minmax(110px,30%)_1fr]">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <div className="cap border-line pt-3 text-[11px] leading-[1.9] text-dim sm:border-b sm:py-3">{k}</div>
          <div className="min-w-0 border-b border-line pb-3 break-words sm:py-3">{v}</div>
        </div>
      ))}
    </div>
  )
}
