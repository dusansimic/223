import { Badge } from '@/components/ui/badge'
import { MessageStatus } from '@/gen/wasched/v1/message_pb'
import type { Tone } from '@/lib/status'
import { cn } from '@/lib/utils'

const META: Record<MessageStatus, { label: string; tone: Tone }> = {
  [MessageStatus.UNSPECIFIED]: { label: 'Unknown', tone: 'gray' },
  [MessageStatus.DRAFT]: { label: 'Draft', tone: 'gray' },
  [MessageStatus.ACTIVE]: { label: 'Active', tone: 'green' },
  [MessageStatus.PAUSED]: { label: 'Paused', tone: 'amber' },
  [MessageStatus.ARCHIVED]: { label: 'Archived', tone: 'gray' },
}

const TONE_CLASS: Record<Tone, string> = {
  green: 'border-green-500/30 bg-green-500/15 text-green-400',
  amber: 'border-amber-500/30 bg-amber-500/15 text-amber-400',
  red: 'border-red-500/30 bg-red-500/15 text-red-400',
  gray: 'border-zinc-500/30 bg-zinc-500/15 text-zinc-400',
}

export function MessageStatusBadge({
  status,
  className,
}: {
  status: MessageStatus
  className?: string
}) {
  const { label, tone } = META[status] ?? META[MessageStatus.UNSPECIFIED]
  return (
    <Badge variant="outline" data-tone={tone} className={cn(TONE_CLASS[tone], className)}>
      {label}
    </Badge>
  )
}
