import { timestampFromDate } from '@bufbuild/protobuf/wkt'
import { expect, test } from 'vitest'
import { formatDateTime, formatRelative, toDate } from '@/lib/format'

const ts = timestampFromDate(new Date('2026-03-01T23:30:00Z'))

test('toDate handles undefined', () => {
  expect(toDate(undefined)).toBeNull()
  expect(toDate(ts)?.toISOString()).toBe('2026-03-01T23:30:00.000Z')
})

test('formatDateTime respects timezone', () => {
  expect(formatDateTime(ts, 'UTC')).toBe('2026-03-01 23:30')
  expect(formatDateTime(ts, 'Asia/Tokyo')).toBe('2026-03-02 08:30')
  expect(formatDateTime(undefined, 'UTC')).toBe('-')
})

test('formatRelative', () => {
  expect(formatRelative(undefined)).toBe('-')
  expect(formatRelative(ts)).toMatch(/ago$/)
})
