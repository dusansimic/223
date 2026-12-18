import { Code, ConnectError } from '@connectrpc/connect'

export function errorMessage(err: unknown, fallback = 'Something went wrong'): string {
  const e = ConnectError.from(err)
  switch (e.code) {
    case Code.ResourceExhausted:
      return e.rawMessage || 'Too many attempts, try again in a minute'
    case Code.Unauthenticated:
      return e.rawMessage || 'Invalid credentials'
    case Code.Unavailable:
      return 'Server unavailable'
    default:
      return e.rawMessage || fallback
  }
}
