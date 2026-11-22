import { useMutation } from '@connectrpc/connect-query'
import { Navigate, useLocation } from 'react-router'
import { LoginForm } from '@/components/login-form'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { AuthService } from '@/gen/wasched/v1/auth_pb'
import { errorMessage } from '@/lib/errors'
import { useAuth } from '@/stores/auth'

export default function LoginPage() {
  const user = useAuth((s) => s.user)
  const setUser = useAuth((s) => s.setUser)
  const location = useLocation()
  const login = useMutation(AuthService.method.login, {
    onSuccess: (res) => setUser(res.user ?? null),
  })

  if (user) {
    const from = (location.state as { from?: string } | null)?.from ?? '/'
    return <Navigate to={from} replace />
  }

  return (
    <main className="flex min-h-svh items-center justify-center p-4">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>wasched</CardTitle>
          <CardDescription>Sign in to schedule WhatsApp group messages</CardDescription>
        </CardHeader>
        <CardContent>
          <LoginForm
            pending={login.isPending}
            error={login.error ? errorMessage(login.error, 'Login failed') : null}
            onSubmit={(v) =>
              login.mutateAsync({ username: v.username, password: v.password }).then(
                () => undefined,
                () => undefined,
              )
            }
          />
        </CardContent>
      </Card>
    </main>
  )
}
