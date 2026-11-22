import { TransportProvider, useQuery } from '@connectrpc/connect-query'
import { QueryClientProvider } from '@tanstack/react-query'
import { Loader2 } from 'lucide-react'
import { useEffect } from 'react'
import { RouterProvider } from 'react-router/dom'
import { Toaster } from '@/components/ui/sonner'
import { TooltipProvider } from '@/components/ui/tooltip'
import { AuthService } from '@/gen/wasched/v1/auth_pb'
import { queryClient, transport } from '@/lib/transport'
import { router } from '@/router'
import { useAuth } from '@/stores/auth'

function Boot() {
  const ready = useAuth((s) => s.ready)
  const setUser = useAuth((s) => s.setUser)
  const me = useQuery(AuthService.method.me, {}, { retry: false })

  useEffect(() => {
    if (me.isSuccess) setUser(me.data.user ?? null)
    else if (me.isError) setUser(null)
  }, [me.isSuccess, me.isError, me.data, setUser])

  if (!ready) {
    return (
      <div
        className="flex min-h-svh items-center justify-center"
        role="status"
        aria-label="Loading"
      >
        <Loader2 className="size-8 animate-spin text-muted-foreground" />
      </div>
    )
  }
  return <RouterProvider router={router} />
}

export default function App() {
  return (
    <TransportProvider transport={transport}>
      <QueryClientProvider client={queryClient}>
        <TooltipProvider>
          <Boot />
          <Toaster richColors />
        </TooltipProvider>
      </QueryClientProvider>
    </TransportProvider>
  )
}
