import { render, screen } from '@testing-library/react'
import { expect, test } from 'vitest'
import { DeliveryStatusBadge } from '@/components/delivery-status-badge'
import { DeliveryStatus } from '@/gen/wasched/v1/delivery_pb'
import { deliveryStatusMeta } from '@/lib/delivery-status'

test.each([
  [DeliveryStatus.SENT, 'green'],
  [DeliveryStatus.FAILED, 'red'],
  [DeliveryStatus.PENDING, 'amber'],
  [DeliveryStatus.SENDING, 'amber'],
  [DeliveryStatus.RETRY, 'amber'],
  [DeliveryStatus.SKIPPED, 'gray'],
  [DeliveryStatus.CANCELED, 'gray'],
  [DeliveryStatus.UNSPECIFIED, 'gray'],
])('delivery status %s maps to %s', (status, tone) => {
  expect(deliveryStatusMeta(status).tone).toBe(tone)
})

test('renders label with tone', () => {
  render(<DeliveryStatusBadge status={DeliveryStatus.FAILED} />)
  expect(screen.getByText('Failed')).toHaveAttribute('data-tone', 'red')
})
