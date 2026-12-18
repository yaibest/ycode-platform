import { useState, type ClipboardEvent, type KeyboardEvent } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { ChevronLeftIcon, ChevronRightIcon, SearchIcon, UserPlusIcon, UsersIcon, XIcon } from 'lucide-react'
import { get, type AdminAccount, type Page } from '@/lib/api'
import { useI18n } from '@/lib/i18n'
import { cn } from '@/lib/utils'
import { EmptyState, ErrorAlert, RowsSkeleton } from '@/components/common'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field'
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group'

// Accounts by login or e-mail (a plan's "and these accounts", a group's members): the chosen ones as chips; typed or
// pasted ones (Enter, a comma, a space or a paste of many lines adds them; the server says after saving which it did
// not find); "Choose accounts" opens a dialog that searches the accounts on the server, a page at a time
// (docs/web.md "Lists"), each ticked in or out. It lives in a FormDrawer's <form>: no form of its own (React's
// events cross the portal), Enter never submits the drawer.

export const pickerMax = 1000 // (the server keeps its own caps: a plan's logins, a group's members)

const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase()

function addAll(value: string[], more: string[]) {
  const out = [...value]
  for (const x of more.map(s => s.trim()).filter(Boolean)) {
    if (!out.some(v => same(v, x)) && out.length < pickerMax) out.push(x)
  }
  return out
}

// update: given a function of the newest value (two changes in one moment both count)
export function AccountPicker({ id, label, description, value, update }: {
  id: string; label: string; description?: string; value: string[]; update: (f: (v: string[]) => string[]) => void
}) {
  const { t } = useI18n()
  const [typed, setTyped] = useState('')
  const [open, setOpen] = useState(false)
  const commit = (s: string) => { const parts = s.split(/[\s,;]+/); if (parts.some(Boolean)) update(v => addAll(v, parts)); setTyped('') }
  const key = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Enter' || e.key === ',' || e.key === ' ') { e.preventDefault(); commit(typed) }
    else if (e.key === 'Backspace' && !typed && value.length) update(v => v.slice(0, -1))
  }
  const paste = (e: ClipboardEvent<HTMLInputElement>) => {
    const s = e.clipboardData.getData('text')
    if (/[\s,;]/.test(s.trim())) { e.preventDefault(); commit(typed + s) }
  }
  return (
    <Field>
      <div className="flex items-center justify-between gap-2">
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <Button type="button" variant="outline" size="sm" onClick={() => setOpen(true)}><UserPlusIcon data-icon="inline-start" />{t('pick_accounts')}</Button>
      </div>
      <div className="flex max-h-40 min-h-10 flex-wrap items-center gap-1.5 overflow-y-auto rounded-md border bg-transparent px-2 py-1.5 focus-within:ring-2 focus-within:ring-ring/50">
        {value.map(v => (
          <Badge key={v} variant="secondary" className="max-w-full gap-1 pr-1 font-mono text-xs">
            <span className="truncate" title={v}>{v}</span>
            <button type="button" className="rounded-sm opacity-70 hover:opacity-100" aria-label={t('remove_x', { x: v })} onClick={() => update(w => w.filter(x => x !== v))}><XIcon className="size-3" /></button>
          </Badge>
        ))}
        <input id={id} value={typed} onChange={e => setTyped(e.target.value)} onKeyDown={key} onPaste={paste} onBlur={() => typed && commit(typed)}
          placeholder={value.length ? '' : t('pick_typed_ph')} className="min-w-32 flex-1 bg-transparent py-0.5 font-mono text-xs outline-none placeholder:text-muted-foreground" autoComplete="off" />
      </div>
      <FieldDescription>{description ?? t('pick_accounts_p')}{value.length > 0 && ` · ${t('pick_n', { n: value.length })}`}</FieldDescription>
      <PickerDialog open={open} onOpenChange={setOpen} value={value} update={update} />
    </Field>
  )
}

function PickerDialog({ open, onOpenChange, value, update }: { open: boolean; onOpenChange: (v: boolean) => void; value: string[]; update: (f: (v: string[]) => string[]) => void }) {
  const { t } = useI18n()
  const [box, setBox] = useState('')
  const [q, setQ] = useState('')
  const [page, setPage] = useState(1)
  const r = useQuery({
    queryKey: ['account-picker', q, page], enabled: open, placeholderData: keepPreviousData,
    queryFn: () => get<Page<AdminAccount>>(`/admin/accounts?n=20&p=${page}${q ? `&q=${encodeURIComponent(q)}` : ''}`),
  })
  const isOf = (a: AdminAccount) => (v: string) => same(v, a.login) || (!!a.email && same(v, a.email))
  const has = (a: AdminAccount) => value.some(isOf(a))
  const toggle = (a: AdminAccount) => update(v => v.some(isOf(a)) ? v.filter(x => !isOf(a)(x)) : addAll(v, [a.login]))
  const search = () => { setQ(box.trim()); setPage(1) }
  const d = r.data
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[min(640px,calc(100dvh-2rem))] flex-col gap-3 sm:max-w-lg">
        <DialogHeader><DialogTitle>{t('pick_accounts')}</DialogTitle><DialogDescription>{t('pick_dialog_p')}</DialogDescription></DialogHeader>
        <InputGroup>
          <InputGroupInput value={box} onChange={e => setBox(e.target.value)} placeholder={t('accounts_search')} aria-label={t('accounts_search')} autoFocus
            onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); search() } }} />
          <InputGroupAddon><SearchIcon /></InputGroupAddon>
        </InputGroup>
        <ErrorAlert error={r.error} />
        <div className={cn('min-h-0 flex-1 overflow-y-auto rounded-md border', r.isFetching && d && 'opacity-60')}>
          {!d ? <div className="p-2"><RowsSkeleton rows={6} /></div> : !d.rows.length ? <EmptyState icon={UsersIcon} title={t('nothing_found')} /> : (
            <ul className="divide-y">
              {d.rows.map(a => (
                <li key={a.id}>
                  <label className="flex cursor-pointer items-center gap-3 px-3 py-2 hover:bg-muted/50">
                    <Checkbox checked={has(a)} onCheckedChange={() => toggle(a)} />
                    <span className="flex min-w-0 flex-1 flex-col">
                      <span className="truncate font-medium">{a.name || a.login}</span>
                      <span className="truncate font-mono text-xs text-muted-foreground" title={a.email ? `${a.login} · ${a.email}` : a.login}>{a.login}{a.email ? ` · ${a.email}` : ''}</span>
                    </span>
                    {a.disabled && <Badge variant="destructive">{t('disabled')}</Badge>}
                    {a.plan && <Badge variant="outline" className="shrink-0">{a.plan}</Badge>}
                  </label>
                </li>
              ))}
            </ul>
          )}
        </div>
        <DialogFooter className="flex-row items-center justify-between gap-2 sm:justify-between">
          <span className="text-xs text-muted-foreground">{d ? t('total_rows', { n: d.total }) : ''}{value.length > 0 && ` · ${t('pick_n', { n: value.length })}`}</span>
          <div className="flex items-center gap-1">
            <Button type="button" variant="ghost" size="icon-sm" aria-label={t('prev')} disabled={!d || page <= 1} onClick={() => setPage(page - 1)}><ChevronLeftIcon /></Button>
            <span className="min-w-12 text-center font-mono text-xs tabular-nums">{d ? `${d.page} / ${d.pages}` : '—'}</span>
            <Button type="button" variant="ghost" size="icon-sm" aria-label={t('next')} disabled={!d?.more} onClick={() => setPage(page + 1)}><ChevronRightIcon /></Button>
            <Button type="button" size="sm" className="ml-2" onClick={() => onOpenChange(false)}>{t('done')}</Button>
          </div>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
