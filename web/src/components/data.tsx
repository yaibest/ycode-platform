import { useState, type FormEvent, type ReactNode } from 'react'
import { ArrowDownIcon, ArrowUpIcon, ChevronLeftIcon, ChevronRightIcon, ChevronsUpDownIcon, RotateCwIcon, type LucideIcon } from 'lucide-react'
import { useI18n } from '@/lib/i18n'
import { ago, date } from '@/lib/format'
import { PAGE_SIZES, type ListParams } from '@/lib/list'
import { cn } from '@/lib/utils'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Skeleton } from '@/components/ui/skeleton'
import { Spinner } from '@/components/ui/spinner'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { EmptyState, useErrText } from '@/components/common'

// The pieces every list and form is made of (docs/web.md): the pager, the table, the drawer, and small cells.

/** a past time as "3 min ago", the exact one on hover; a time to come (an expiry) as its date */
export function TimeText({ at }: { at?: number }) {
  const { t } = useI18n()
  if (!at) return <span className="text-muted-foreground">—</span>
  if (at > Date.now() / 1000 + 60) return <span className="whitespace-nowrap">{date(at)}</span>
  return (
    <Tooltip>
      <TooltipTrigger asChild><span className="whitespace-nowrap">{ago(at, t)}</span></TooltipTrigger>
      <TooltipContent>{date(at)}</TooltipContent>
    </Tooltip>
  )
}

/** a long text cut to its column, the whole of it on hover (ids, paths, addresses: mono) */
export function Trunc({ text, mono, className }: { text?: string; mono?: boolean; className?: string }) {
  if (!text) return <span className="text-muted-foreground">—</span>
  return (
    <Tooltip>
      <TooltipTrigger asChild><span className={cn('block max-w-[18rem] truncate', mono && 'font-mono text-xs', className)}>{text}</span></TooltipTrigger>
      <TooltipContent className="max-w-md break-all">{text}</TooltipContent>
    </Tooltip>
  )
}

/** the page numbers to show: the first, the last, the current and two around it, "…" between */
function pageList(p: number, pages: number): (number | '…')[] {
  const want = new Set([1, pages, p - 2, p - 1, p, p + 1, p + 2].filter(x => x >= 1 && x <= pages))
  const out: (number | '…')[] = []
  let last = 0
  for (const x of [...want].sort((a, b) => a - b)) {
    if (x - last > 1) out.push('…')
    out.push(x)
    last = x
  }
  return out
}

/** the pager: the total, the pages, a jump, the page size (all in the address: lib/list.ts) */
export function Pager({ l, total, pages }: { l: ListParams; total: number; pages: number }) {
  const { t } = useI18n()
  const [jump, setJump] = useState('')
  const go = (e: FormEvent) => {
    e.preventDefault()
    const n = Number(jump)
    if (n >= 1 && n <= pages) l.setP(n)
    setJump('')
  }
  return (
    <nav aria-label={t('pages')} className="flex flex-wrap items-center justify-between gap-3 pt-3 text-sm">
      <span className="text-muted-foreground">{t('total_rows', { n: total })}</span>
      <div className="flex flex-wrap items-center gap-1">
        <Button variant="ghost" size="icon-sm" disabled={l.p <= 1} onClick={() => l.setP(l.p - 1)} aria-label={t('prev')}><ChevronLeftIcon /></Button>
        {pageList(Math.min(l.p, pages), pages).map((x, i) => x === '…'
          ? <span key={`e${i}`} className="px-1 text-muted-foreground">…</span>
          : <Button key={x} variant={x === l.p ? 'secondary' : 'ghost'} size="sm" className="min-w-8 tabular-nums" aria-current={x === l.p ? 'page' : undefined} onClick={() => l.setP(x)}>{x}</Button>)}
        <Button variant="ghost" size="icon-sm" disabled={l.p >= pages} onClick={() => l.setP(l.p + 1)} aria-label={t('next')}><ChevronRightIcon /></Button>
        {pages > 7 && (
          <form onSubmit={go} className="ml-2 flex items-center gap-1">
            <Input value={jump} onChange={e => setJump(e.target.value.replace(/\D/g, ''))} className="h-8 w-16" inputMode="numeric" placeholder={t('page_no')} aria-label={t('jump_to')} />
            <Button type="submit" variant="outline" size="sm">{t('jump_to')}</Button>
          </form>
        )}
        <Select value={String(l.n)} onValueChange={v => l.setN(Number(v))}>
          <SelectTrigger size="sm" className="ml-2 w-28" aria-label={t('page_size')}><SelectValue /></SelectTrigger>
          <SelectContent><SelectGroup>{PAGE_SIZES.map(s => <SelectItem key={s} value={String(s)}>{t('per_page', { n: s })}</SelectItem>)}</SelectGroup></SelectContent>
        </Select>
      </div>
    </nav>
  )
}

export type Column<T> = {
  key: string                     // also its sort key when sortable
  header: ReactNode
  cell: (row: T) => ReactNode
  align?: 'right'                 // numbers
  mono?: boolean                  // ids, numbers, addresses
  sortable?: boolean
  className?: string
}

/** a table of one page of rows: a header that stays, sortable columns, the states (loading, empty, error) */
export function DataTable<T>({ columns, rows, rowKey, loading, error, retry, empty, l, onRow, maxH = 'calc(100svh - 16rem)' }: {
  columns: Column<T>[]; rows?: T[]; rowKey: (r: T) => string | number
  loading?: boolean; error?: unknown; retry?: () => void
  empty?: { icon: LucideIcon; title: string; description?: string; action?: ReactNode }
  l?: ListParams; onRow?: (r: T) => void; maxH?: string
}) {
  const { t } = useI18n()
  const errText = useErrText()
  if (error) return (
    <Alert variant="destructive">
      <AlertTitle>{errText(error)}</AlertTitle>
      {retry && <AlertDescription><Button size="sm" variant="outline" onClick={retry}><RotateCwIcon data-icon="inline-start" />{t('retry')}</Button></AlertDescription>}
    </Alert>
  )
  if (loading && !rows) return <div className="flex flex-col gap-2" aria-busy="true">{Array.from({ length: 6 }, (_, i) => <Skeleton key={i} className="h-10 w-full" />)}</div>
  if (!rows?.length && empty) return <EmptyState icon={empty.icon} title={empty.title} description={empty.description}>{empty.action}</EmptyState>
  const sortKey = l?.sort.replace(/^-/, '')
  const desc = l?.sort.startsWith('-')
  return (
    <div className="overflow-auto rounded-md border" style={{ maxHeight: maxH }}>
      <Table>
        <TableHeader className="sticky top-0 z-10 bg-card">
          <TableRow>
            {columns.map(c => (
              <TableHead key={c.key} className={cn(c.align === 'right' && 'text-right', c.className)}
                aria-sort={c.sortable && sortKey === c.key ? (desc ? 'descending' : 'ascending') : undefined}>
                {c.sortable && l ? (
                  <button type="button" className={cn('inline-flex items-center gap-1 hover:text-foreground', c.align === 'right' && 'flex-row-reverse')}
                    onClick={() => l.setSort(sortKey === c.key && !desc ? '-' + c.key : c.key)}>
                    {c.header}
                    {sortKey === c.key ? (desc ? <ArrowDownIcon className="size-3.5" /> : <ArrowUpIcon className="size-3.5" />) : <ChevronsUpDownIcon className="size-3.5 opacity-40" />}
                  </button>
                ) : c.header}
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody className={cn(loading && 'opacity-60 transition-opacity')}>
          {rows?.map(r => (
            <TableRow key={rowKey(r)} className={cn(onRow && 'cursor-pointer')} onClick={onRow ? () => onRow(r) : undefined}>
              {columns.map(c => <TableCell key={c.key} className={cn(c.align === 'right' && 'text-right tabular-nums', c.mono && 'font-mono text-xs', c.className)}>{c.cell(r)}</TableCell>)}
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}

/** a form in a drawer from the right (docs/web.md: new and edit): its body scrolls, its buttons stay at the bottom;
 * the whole width on a phone. onSubmit returns true when done (the drawer closes). */
export function FormDrawer({ trigger, title, description, submit, onSubmit, open, onOpenChange, children, wide, busy }: {
  trigger?: ReactNode; title: string; description?: string; submit: string
  onSubmit: () => Promise<boolean> | boolean
  open?: boolean; onOpenChange?: (v: boolean) => void
  children: ReactNode; wide?: boolean; busy?: boolean
}) {
  const { t } = useI18n()
  const [own, setOwn] = useState(false)
  const [working, setWorking] = useState(false)
  const shown = open ?? own
  const set = onOpenChange ?? setOwn
  const go = async (e: FormEvent) => {
    e.preventDefault()
    setWorking(true)
    try { if (await onSubmit()) set(false) } finally { setWorking(false) }
  }
  return (
    <Sheet open={shown} onOpenChange={set}>
      {trigger && <SheetTrigger asChild>{trigger}</SheetTrigger>}
      <SheetContent side="right" className={cn('w-full gap-0 p-0 sm:max-w-md', wide && 'sm:max-w-xl')}>
        <form onSubmit={go} className="flex h-full min-h-0 flex-col">
          <SheetHeader className="border-b p-5">
            <SheetTitle>{title}</SheetTitle>
            {description && <SheetDescription>{description}</SheetDescription>}
          </SheetHeader>
          <div className="min-h-0 flex-1 overflow-y-auto p-5">{children}</div>
          <SheetFooter className="flex-row justify-end gap-2 border-t p-4">
            <Button type="button" variant="outline" onClick={() => set(false)}>{t('cancel')}</Button>
            <Button type="submit" disabled={working || busy}>{(working || busy) && <Spinner data-icon="inline-start" />}{submit}</Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}

/** a drawer that only shows (no form): a result, a node's install lines */
export function InfoDrawer({ open, onOpenChange, title, description, children }: { open: boolean; onOpenChange: (v: boolean) => void; title: string; description?: string; children: ReactNode }) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="w-full gap-0 p-0 sm:max-w-xl">
        <SheetHeader className="border-b p-5"><SheetTitle>{title}</SheetTitle>{description && <SheetDescription>{description}</SheetDescription>}</SheetHeader>
        <div className="min-h-0 flex-1 overflow-y-auto p-5">{children}</div>
      </SheetContent>
    </Sheet>
  )
}
