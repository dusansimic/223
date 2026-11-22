import type { Timestamp } from '@bufbuild/protobuf/wkt'
import { timestampDate } from '@bufbuild/protobuf/wkt'
import { tz } from '@date-fns/tz'
import { format, formatDistanceToNowStrict } from 'date-fns'

export function toDate(ts: Timestamp | undefined | null): Date | null {
  return ts ? timestampDate(ts) : null
}

export function formatDateTime(
  ts: Timestamp | undefined | null,
  timeZone?: string,
  pattern = 'yyyy-MM-dd HH:mm',
): string {
  const d = toDate(ts)
  if (!d) return '-'
  return format(d, pattern, timeZone ? { in: tz(timeZone) } : undefined)
}

export function formatRelative(ts: Timestamp | undefined | null): string {
  const d = toDate(ts)
  if (!d) return '-'
  return formatDistanceToNowStrict(d, { addSuffix: true })
}
