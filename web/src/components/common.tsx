import { useState, type ComponentType, type ReactNode } from 'react'
import { CheckIcon, CopyIcon, TriangleAlertIcon } from 'lucide-react'
import { toast } from 'sonner'
import { ApiError } from '@/lib/api'
import { useI18n } from '@/lib/i18n'
import { bytes } from '@/lib/format'
import { cn } from '@/lib/utils'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter,
  AlertDialogHeader, AlertDialogTitle, AlertDialogTrigger,
} from '@/components/ui/alert-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from '@/components/ui/input-group'
import { Progress } from '@/components/ui/progress'
import { Skeleton } from '@/components/ui/skeleton'

/** an API error's text, in this language */
export function useErrText() {
  const { t } = useI18n()
  return (e: unknown) => t(e instanceof ApiError ? e.key : 'err_network')
}

/** a toast for an action's outcome: its message, or the error's text */
export function useActionToast() {
  const err = useErrText()
  const { t } = useI18n()
  return async (fn: () => Promise<unknown>, ok?: string) => {
    try {
      await fn()
      toast.success(ok ?? t('ok_done'))
      return true
    } catch (e) {
      toast.error(err(e))
      return false
    }
  }
}

export function PageHeader({ title, description, children, eyebrow }: { title: ReactNode; description?: ReactNode; eyebrow?: ReactNode; children?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-end justify-between gap-4">
      <div className="flex min-w-0 flex-col gap-1">
        {eyebrow && <span className="cap text-brand">{eyebrow}</span>}
        <h1 className="text-2xl font-semibold tracking-tight text-balance break-words">{title}</h1>
        {description && <p className="text-sm text-muted-foreground">{description}</p>}
      </div>
      {children && <div className="flex flex-wrap items-center gap-2">{children}</div>}
    </div>
  )
}

export function ErrorAlert({ error }: { error: unknown }) {
  const err = useErrText()
  const { t } = useI18n()
  if (!error) return null
  return (
    <Alert variant="destructive">
      <TriangleAlertIcon />
      <AlertTitle>{t('loading_failed')}</AlertTitle>
      <AlertDescription>{err(error)}</AlertDescription>
    </Alert>
  )
}

export function StatCard({ label, value, hint, icon: Icon, loading, children }: {
  label: string; value: ReactNode; hint?: ReactNode; icon?: ComponentType<{ className?: string }>; loading?: boolean; children?: ReactNode
}) {
  return (
    <Card className="gap-3">
      <CardHeader>
        <CardDescription className="flex items-center justify-between gap-2">
          <span className="cap">{label}</span>
          {Icon && <Icon className="size-4 text-muted-foreground" />}
        </CardDescription>
        <CardTitle className="font-mono text-3xl font-semibold tabular-nums">{loading ? <Skeleton className="h-8 w-20" /> : value}</CardTitle>
      </CardHeader>
      {(hint || children) && <CardContent className="flex flex-col gap-2 text-xs text-muted-foreground">{children}{hint}</CardContent>}
    </Card>
  )
}

/** a value to copy (a link, a code): shown cut to the field, copied whole */
export function CopyField({ value, className, mono = true }: { value: string; className?: string; mono?: boolean }) {
  const { t } = useI18n()
  const [done, setDone] = useState(false)
  const copy = async () => {
    try { await navigator.clipboard.writeText(value) } catch {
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
    <InputGroup className={className}>
      <InputGroupInput readOnly value={value} className={cn(mono && 'font-mono text-xs')} onFocus={e => e.currentTarget.select()} aria-label={t('copy')} />
      <InputGroupAddon align="inline-end">
        <InputGroupButton onClick={copy} aria-label={t('copy')}>
          {done ? <CheckIcon /> : <CopyIcon />}
          {done ? t('copied') : t('copy')}
        </InputGroupButton>
      </InputGroupAddon>
    </InputGroup>
  )
}

/** a button that asks first (an alert dialog), then runs */
export function Confirm({ trigger, title, description, action, onConfirm, destructive = true, children }: {
  trigger: ReactNode; title: string; description?: string; action?: string; onConfirm: () => Promise<unknown> | void; destructive?: boolean; children?: ReactNode
}) {
  const { t } = useI18n()
  return (
    <AlertDialog>
      <AlertDialogTrigger asChild>{trigger}</AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          {description && <AlertDialogDescription>{description}</AlertDialogDescription>}
        </AlertDialogHeader>
        {children}
        <AlertDialogFooter>
          <AlertDialogCancel>{t('cancel')}</AlertDialogCancel>
          <AlertDialogAction variant={destructive ? 'destructive' : 'default'} onClick={() => onConfirm()}>{action ?? t('confirm')}</AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

export function OnlineBadge({ online }: { online: boolean }) {
  const { t } = useI18n()
  return (
    <Badge variant="outline" className="gap-1.5 font-normal">
      <span className={cn('size-1.5 rounded-full', online ? 'bg-success shadow-[0_0_0_3px_rgba(69,192,138,.18)]' : 'bg-dim')} />
      {online ? t('online') : t('offline')}
    </Badge>
  )
}

export function EmptyState({ icon: Icon, title, description, children }: { icon: ComponentType; title: string; description?: string; children?: ReactNode }) {
  return (
    <Empty className="border border-dashed">
      <EmptyHeader>
        <EmptyMedia variant="icon"><Icon /></EmptyMedia>
        <EmptyTitle>{title}</EmptyTitle>
        {description && <EmptyDescription>{description}</EmptyDescription>}
      </EmptyHeader>
      {children && <EmptyContent>{children}</EmptyContent>}
    </Empty>
  )
}

/** how much of the period's bytes are used: a bar, the numbers */
export function UsageBar({ used, quota }: { used: number; quota: number }) {
  const { t } = useI18n()
  const pct = quota > 0 ? Math.min(100, (used / quota) * 100) : 0
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-baseline justify-between gap-2 text-sm">
        <span className="font-mono tabular-nums">{bytes(used)}</span>
        <span className="text-muted-foreground">{quota > 0 ? `${t('of')} ${bytes(quota)}` : t('unlimited')}</span>
      </div>
      {quota > 0 && <Progress value={pct} className={cn(pct >= 100 ? '[&>*]:bg-destructive' : pct >= 80 ? '[&>*]:bg-warning' : '[&>*]:bg-brand')} aria-label={t('usage')} />}
    </div>
  )
}

export function Pager({ page, more, onPage }: { page: number; more: boolean; onPage: (p: number) => void }) {
  const { t } = useI18n()
  if (page <= 1 && !more) return null
  return (
    <div className="flex items-center justify-between gap-2 pt-2">
      <Button variant="outline" size="sm" disabled={page <= 1} onClick={() => onPage(page - 1)}>{t('prev')}</Button>
      <span className="font-mono text-xs text-muted-foreground">{page}</span>
      <Button variant="outline" size="sm" disabled={!more} onClick={() => onPage(page + 1)}>{t('next')}</Button>
    </div>
  )
}

export function RowsSkeleton({ rows = 5 }: { rows?: number }) {
  return (
    <div className="flex flex-col gap-2" aria-hidden="true">
      {Array.from({ length: rows }, (_, i) => <Skeleton key={i} className="h-10 w-full" />)}
    </div>
  )
}
