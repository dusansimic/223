import { Badge } from '@/components/ui/badge'
import type { AccountStatus } from '@/gen/wasched/v1/whatsapp_pb'
import { statusMeta, type Tone } from '@/lib/status'
import { cn } from '@/lib/utils'

const TONE_CLASS: Record<Tone, string> = {
  green: 'border-green-500/30 bg-green-500/15 text-green-400',
  amber: 'border-amber-500/30 bg-amber-500/15 text-amber-400',
  red: 'border-red-500/30 bg-red-500/15 text-red-400',
  gray: 'border-zinc-500/30 bg-zinc-500/15 text-zinc-400',
}

export function StatusBadge({ status, className }: { status: AccountStatus; className?: string }) {
  const { label, tone } = statusMeta(status)
  return (
    <Badge variant="outline" data-tone={tone} className={cn(TONE_CLASS[tone], className)}>
      {label}
    </Badge>
  )
}
