import type { PairingEvent } from '@/gen/wasched/v1/whatsapp_pb'

export type PairingState =
  | { phase: 'idle' }
  | { phase: 'connecting' }
  | { phase: 'qr'; code: string; timeoutSeconds: number }
  | { phase: 'code'; code: string }
  | { phase: 'success' }
  | { phase: 'timeout' }
  | { phase: 'error'; message: string }

export type PairingAction =
  | { type: 'start' }
  | { type: 'event'; event: PairingEvent['event'] }
  | { type: 'fail'; message: string }
  | { type: 'reset' }

export const initialPairingState: PairingState = { phase: 'idle' }

export function pairingReducer(state: PairingState, action: PairingAction): PairingState {
  switch (action.type) {
    case 'start':
      return { phase: 'connecting' }
    case 'reset':
      return initialPairingState
    case 'fail':
      return { phase: 'error', message: action.message }
    case 'event': {
      const ev = action.event
      switch (ev.case) {
        case 'qr':
          return { phase: 'qr', code: ev.value.code, timeoutSeconds: ev.value.timeoutSeconds }
        case 'phoneCode':
          return { phase: 'code', code: ev.value.code }
        case 'success':
          return { phase: 'success' }
        case 'timeout':
          return { phase: 'timeout' }
        case 'error':
          return { phase: 'error', message: ev.value.message || 'Pairing failed' }
        default:
          // heartbeat and unknown events keep the current state
          return state
      }
    }
  }
}

/** Strips +, spaces, dashes and other non-digits from a phone number. */
export function normalizePhone(input: string): string {
  return input.replace(/\D/g, '')
}

export function isValidPhone(digits: string): boolean {
  return /^[0-9]{7,15}$/.test(digits)
}

/** Formats a pairing code as XXXX-XXXX. */
export function formatPairingCode(code: string): string {
  const c = code.replace(/[^A-Za-z0-9]/g, '').toUpperCase()
  return c.length === 8 ? `${c.slice(0, 4)}-${c.slice(4)}` : c
}
