import { cn } from '@/lib/utils'

export function Logo({ className }: { className?: string }) {
  return (
    <svg className={cn('h-4 w-auto', className)} viewBox="126 156 264 200" aria-hidden="true">
      <defs>
        <linearGradient id="ycg" x1="0" y1="0" x2=".7" y2="1"><stop stopColor="#fff" /><stop offset="1" stopColor="#b9bdc4" /></linearGradient>
      </defs>
      <g transform="translate(50 62) scale(1.373333)" fill="url(#ycg)">
        <path d="M91 82L148 139L215 72H245L106 211H76L133 154L76 97Z" />
        <path d="M73 125L105 157L73 189L58 174L75 157L58 140Z" />
        <path d="M165 191H224V211H165Z" />
      </g>
    </svg>
  )
}

/** the logo, the YCODE word mark, the platform's name under it */
export function Brand({ name, compact }: { name?: string; compact?: boolean }) {
  return (
    <div className="flex min-w-0 items-center gap-2.5">
      <div className="flex size-8 flex-none items-center justify-center rounded-md border bg-secondary"><Logo className="h-3.5" /></div>
      {!compact && (
        <div className="grid min-w-0 leading-tight">
          <span className="font-mono text-[12.5px] font-semibold tracking-[.22em] uppercase">YCode</span>
          {name && <span className="truncate text-xs text-muted-foreground">{name}</span>}
        </div>
      )}
    </div>
  )
}
