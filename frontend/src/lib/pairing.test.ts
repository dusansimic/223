import { create } from '@bufbuild/protobuf'
import { expect, test } from 'vitest'
import { PairingEventSchema } from '@/gen/s223/v1/whatsapp_pb'
import {
  formatPairingCode,
  initialPairingState,
  isValidPhone,
  normalizePhone,
  pairingReducer,
  type PairingState,
} from '@/lib/pairing'

const ev = (event: Parameters<typeof create<typeof PairingEventSchema>>[1]) =>
  create(PairingEventSchema, event).event

test('start moves to connecting, reset to idle', () => {
  expect(pairingReducer(initialPairingState, { type: 'start' })).toEqual({ phase: 'connecting' })
  expect(pairingReducer({ phase: 'error', message: 'x' }, { type: 'reset' })).toEqual({
    phase: 'idle',
  })
})

test('qr event sets qr state and replaces previous qr', () => {
  const a = pairingReducer(
    { phase: 'connecting' },
    {
      type: 'event',
      event: ev({ event: { case: 'qr', value: { code: 'A', timeoutSeconds: 60 } } }),
    },
  )
  expect(a).toEqual({ phase: 'qr', code: 'A', timeoutSeconds: 60 })
  const b = pairingReducer(a, {
    type: 'event',
    event: ev({ event: { case: 'qr', value: { code: 'B', timeoutSeconds: 20 } } }),
  })
  expect(b).toEqual({ phase: 'qr', code: 'B', timeoutSeconds: 20 })
})

test('phone code, success, timeout, error events', () => {
  const s: PairingState = { phase: 'connecting' }
  expect(
    pairingReducer(s, {
      type: 'event',
      event: ev({ event: { case: 'phoneCode', value: { code: 'ABCD1234' } } }),
    }),
  ).toEqual({ phase: 'code', code: 'ABCD1234' })
  expect(
    pairingReducer(s, { type: 'event', event: ev({ event: { case: 'success', value: {} } }) }),
  ).toEqual({ phase: 'success' })
  expect(
    pairingReducer(s, { type: 'event', event: ev({ event: { case: 'timeout', value: {} } }) }),
  ).toEqual({ phase: 'timeout' })
  expect(
    pairingReducer(s, {
      type: 'event',
      event: ev({ event: { case: 'error', value: { message: 'boom' } } }),
    }),
  ).toEqual({ phase: 'error', message: 'boom' })
})

test('second phone code replaces the previous code', () => {
  expect(
    pairingReducer(
      { phase: 'code', code: 'A' },
      { type: 'event', event: ev({ event: { case: 'phoneCode', value: { code: 'B' } } }) },
    ),
  ).toEqual({ phase: 'code', code: 'B' })
})

test('heartbeat keeps state', () => {
  const s: PairingState = { phase: 'qr', code: 'A', timeoutSeconds: 60 }
  expect(
    pairingReducer(s, { type: 'event', event: ev({ event: { case: 'heartbeat', value: {} } }) }),
  ).toBe(s)
})

test('fail sets error', () => {
  expect(pairingReducer({ phase: 'connecting' }, { type: 'fail', message: 'nope' })).toEqual({
    phase: 'error',
    message: 'nope',
  })
})

test('phone helpers', () => {
  expect(normalizePhone('+381 60-123 4567')).toBe('381601234567')
  expect(isValidPhone('381601234567')).toBe(true)
  expect(isValidPhone('123')).toBe(false)
  expect(formatPairingCode('abcd1234')).toBe('ABCD-1234')
  expect(formatPairingCode('ABCD-1234')).toBe('ABCD-1234')
})
