import { DeliveryStatus } from '@/gen/wasched/v1/delivery_pb'
import type { Tone } from '@/lib/status'

export const DELIVERY_STATUS_META: Record<DeliveryStatus, { label: string; tone: Tone }> = {
  [DeliveryStatus.UNSPECIFIED]: { label: 'Unknown', tone: 'gray' },
  [DeliveryStatus.PENDING]: { label: 'Pending', tone: 'amber' },
  [DeliveryStatus.SENDING]: { label: 'Sending', tone: 'amber' },
  [DeliveryStatus.RETRY]: { label: 'Retry', tone: 'amber' },
  [DeliveryStatus.SENT]: { label: 'Sent', tone: 'green' },
  [DeliveryStatus.FAILED]: { label: 'Failed', tone: 'red' },
  [DeliveryStatus.SKIPPED]: { label: 'Skipped', tone: 'gray' },
  [DeliveryStatus.CANCELED]: { label: 'Canceled', tone: 'gray' },
}

export function deliveryStatusMeta(status: DeliveryStatus) {
  return DELIVERY_STATUS_META[status] ?? DELIVERY_STATUS_META[DeliveryStatus.UNSPECIFIED]
}

export const FILTERABLE_STATUSES = [
  DeliveryStatus.PENDING,
  DeliveryStatus.SENDING,
  DeliveryStatus.RETRY,
  DeliveryStatus.SENT,
  DeliveryStatus.FAILED,
  DeliveryStatus.SKIPPED,
  DeliveryStatus.CANCELED,
]
