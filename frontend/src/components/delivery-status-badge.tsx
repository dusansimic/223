import { Badge } from '@/components/ui/badge'
import type { DeliveryStatus } from '@/gen/wasched/v1/delivery_pb'
import { deliveryStatusMeta } from '@/lib/delivery-status'
import type { Tone } from '@/lib/status'
import { cn } from '@/lib/utils'

const TONE_CLASS: Record<Tone, string> = {
  green: 'border-green-500/30 bg-green-500/15 text-green-400',
  amber: 'border-amber-500/30 bg-amber-500/15 text-amber-400',
  red: 'border-red-500/30 bg-red-500/15 text-red-400',
  gray: 'border-zinc-500/30 bg-zinc-500/15 text-zinc-400',
}

export function DeliveryStatusBadge({
  status,
  className,
}: {
  status: DeliveryStatus
  className?: string
}) {
  const { label, tone } = deliveryStatusMeta(status)
  return (
    <Badge variant="outline" data-tone={tone} className={cn(TONE_CLASS[tone], className)}>
      {label}
    </Badge>
  )
}
