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

/** GitHub's mark (lucide has no brand icons) */
export function GitHubIcon({ className, ...props }: React.ComponentProps<'svg'>) {
  return (
    <svg className={cn('size-4', className)} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true" {...props}>
      <path d="M12 .297c-6.63 0-12 5.373-12 12 0 5.303 3.438 9.8 8.205 11.385.6.113.82-.258.82-.577 0-.285-.01-1.04-.015-2.04-3.338.724-4.042-1.61-4.042-1.61C4.422 18.07 3.633 17.7 3.633 17.7c-1.087-.744.084-.729.084-.729 1.205.084 1.838 1.236 1.838 1.236 1.07 1.835 2.809 1.305 3.495.998.108-.776.417-1.305.76-1.605-2.665-.3-5.466-1.332-5.466-5.93 0-1.31.465-2.38 1.235-3.22-.135-.303-.54-1.523.105-3.176 0 0 1.005-.322 3.3 1.23.96-.267 1.98-.399 3-.405 1.02.006 2.04.138 3 .405 2.28-1.552 3.285-1.23 3.285-1.23.645 1.653.24 2.873.12 3.176.765.84 1.23 1.91 1.23 3.22 0 4.61-2.805 5.625-5.475 5.92.42.36.81 1.096.81 2.22 0 1.606-.015 2.896-.015 3.286 0 .315.21.69.825.57C20.565 22.092 24 17.592 24 12.297c0-6.627-5.373-12-12-12" />
    </svg>
  )
}
