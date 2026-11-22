import { Code, ConnectError } from '@connectrpc/connect'
import { createConnectTransport } from '@connectrpc/connect-web'
import { MutationCache, QueryCache, QueryClient } from '@tanstack/react-query'
import { useAuth } from '@/stores/auth'

export const transport = createConnectTransport({
  baseUrl: window.location.origin,
  useBinaryFormat: true,
  fetch: (input, init) => fetch(input, { ...init, credentials: 'include' }),
})

const NO_RETRY = new Set<Code>([Code.Unauthenticated, Code.PermissionDenied, Code.InvalidArgument])

export function shouldRetry(failureCount: number, error: unknown): boolean {
  const code = ConnectError.from(error).code
  if (NO_RETRY.has(code)) return false
  return failureCount < 2
}

function onError(error: unknown) {
  if (ConnectError.from(error).code === Code.Unauthenticated) {
    // The protected layout redirects to /login as soon as the user is cleared.
    useAuth.getState().clear()
  }
}

export const queryClient = new QueryClient({
  queryCache: new QueryCache({ onError }),
  mutationCache: new MutationCache({ onError }),
  defaultOptions: {
    queries: { retry: shouldRetry, refetchOnWindowFocus: false },
    mutations: { retry: false },
  },
})
