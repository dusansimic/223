import { render, screen } from '@testing-library/react'
import { expect, test } from 'vitest'
import { StatusBadge } from '@/components/status-badge'
import { statusMeta } from '@/lib/status'
import { AccountStatus } from '@/gen/wasched/v1/whatsapp_pb'

test.each([
  [AccountStatus.CONNECTED, 'green'],
  [AccountStatus.CONNECTING, 'amber'],
  [AccountStatus.DISCONNECTED, 'amber'],
  [AccountStatus.PAIRING, 'amber'],
  [AccountStatus.LOGGED_OUT, 'red'],
  [AccountStatus.BANNED, 'red'],
  [AccountStatus.UNLINKED, 'gray'],
  [AccountStatus.UNSPECIFIED, 'gray'],
])('status %s maps to %s', (status, tone) => {
  expect(statusMeta(status).tone).toBe(tone)
})

test('renders label with tone', () => {
  render(<StatusBadge status={AccountStatus.CONNECTED} />)
  const el = screen.getByText('Connected')
  expect(el).toHaveAttribute('data-tone', 'green')
})
