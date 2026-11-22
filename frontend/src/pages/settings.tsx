import { useMutation, useQuery } from '@connectrpc/connect-query'
import { useForm } from '@tanstack/react-form'
import { useState } from 'react'
import { toast } from 'sonner'
import { PageHeader } from '@/components/page-header'
import { TimezoneCombobox } from '@/components/timezone-combobox'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { AuthService } from '@/gen/wasched/v1/auth_pb'
import { errorMessage } from '@/lib/errors'
import { formatDateTime } from '@/lib/format'
import { invalidate } from '@/lib/query'
import { useAuth } from '@/stores/auth'

function TimezoneCard() {
  const user = useAuth((s) => s.user)!
  const setUser = useAuth((s) => s.setUser)
  const [tz, setTz] = useState(user.timezone)
  const save = useMutation(AuthService.method.updateSettings, {
    onSuccess: (res) => {
      if (res.user) setUser(res.user)
      toast.success('Settings saved')
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  return (
    <Card>
      <CardHeader>
        <CardTitle>Timezone</CardTitle>
        <CardDescription>
          Used as the default for new schedules and for displayed times.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3 sm:flex-row sm:items-center">
        <TimezoneCombobox value={tz} onChange={setTz} />
        <Button
          disabled={save.isPending || tz === user.timezone}
          onClick={() => save.mutate({ timezone: tz })}
        >
          Save
        </Button>
      </CardContent>
    </Card>
  )
}

interface PasswordValues {
  oldPassword: string
  newPassword: string
  confirm: string
}

const MIN_PASSWORD = 10

function validatePasswordForm(v: PasswordValues) {
  const errors: Partial<Record<keyof PasswordValues, string>> = {}
  if (!v.oldPassword) errors.oldPassword = 'Current password is required'
  if (v.newPassword.length < MIN_PASSWORD)
    errors.newPassword = `At least ${MIN_PASSWORD} characters`
  if (v.confirm !== v.newPassword) errors.confirm = 'Passwords do not match'
  return errors
}

function PasswordCard() {
  const change = useMutation(AuthService.method.changePassword, {
    onSuccess: () => {
      toast.success('Password changed')
      form.reset()
      void invalidate(AuthService.method.listMySessions)
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const form = useForm({
    defaultValues: { oldPassword: '', newPassword: '', confirm: '' } as PasswordValues,
    validators: {
      onChange: ({ value }) => {
        const errs = validatePasswordForm(value)
        return Object.keys(errs).length ? { fields: errs } : undefined
      },
    },
    onSubmit: ({ value }) =>
      change.mutateAsync({ oldPassword: value.oldPassword, newPassword: value.newPassword }).then(
        () => undefined,
        () => undefined,
      ),
  })
  const fields: { name: keyof PasswordValues; label: string; auto: string }[] = [
    { name: 'oldPassword', label: 'Current password', auto: 'current-password' },
    { name: 'newPassword', label: 'New password', auto: 'new-password' },
    { name: 'confirm', label: 'Confirm new password', auto: 'new-password' },
  ]
  return (
    <Card>
      <CardHeader>
        <CardTitle>Change password</CardTitle>
        <CardDescription>Minimum {MIN_PASSWORD} characters.</CardDescription>
      </CardHeader>
      <CardContent>
        <form
          className="flex max-w-sm flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          {fields.map((f) => (
            <form.Field key={f.name} name={f.name}>
              {(field) => (
                <div className="flex flex-col gap-2">
                  <Label htmlFor={`pw-${f.name}`}>{f.label}</Label>
                  <Input
                    id={`pw-${f.name}`}
                    type="password"
                    autoComplete={f.auto}
                    value={field.state.value}
                    onBlur={field.handleBlur}
                    onChange={(e) => field.handleChange(e.target.value)}
                  />
                  {field.state.meta.isTouched && field.state.meta.errors.length > 0 && (
                    <p className="text-sm text-destructive">{String(field.state.meta.errors[0])}</p>
                  )}
                </div>
              )}
            </form.Field>
          ))}
          <form.Subscribe selector={(s) => [s.canSubmit, s.isSubmitting] as const}>
            {([canSubmit, submitting]) => (
              <Button type="submit" className="w-fit" disabled={!canSubmit || submitting}>
                Change password
              </Button>
            )}
          </form.Subscribe>
        </form>
      </CardContent>
    </Card>
  )
}

function SessionsCard() {
  const tz = useAuth((s) => s.user?.timezone)
  const sessions = useQuery(AuthService.method.listMySessions, {})
  const revoke = useMutation(AuthService.method.revokeMySession, {
    onSuccess: () => {
      toast.success('Session revoked')
      void invalidate(AuthService.method.listMySessions)
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  return (
    <Card>
      <CardHeader>
        <CardTitle>My sessions</CardTitle>
        <CardDescription>Devices currently signed in to your account.</CardDescription>
      </CardHeader>
      <CardContent>
        {sessions.isPending ? (
          <Skeleton className="h-24 w-full" />
        ) : sessions.isError ? (
          <p className="text-sm text-destructive">{errorMessage(sessions.error)}</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Created</TableHead>
                <TableHead>Last seen</TableHead>
                <TableHead>Expires</TableHead>
                <TableHead>User agent</TableHead>
                <TableHead>IP</TableHead>
                <TableHead />
              </TableRow>
            </TableHeader>
            <TableBody>
              {sessions.data.sessions.map((s) => (
                <TableRow key={s.id}>
                  <TableCell>{formatDateTime(s.createdAt, tz)}</TableCell>
                  <TableCell>{formatDateTime(s.lastSeenAt, tz)}</TableCell>
                  <TableCell>{formatDateTime(s.expiresAt, tz)}</TableCell>
                  <TableCell className="max-w-64 truncate" title={s.userAgent}>
                    {s.userAgent || '-'}
                  </TableCell>
                  <TableCell>{s.ip || '-'}</TableCell>
                  <TableCell className="text-right">
                    {s.current ? (
                      <Badge>current</Badge>
                    ) : (
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={revoke.isPending}
                        onClick={() => revoke.mutate({ id: s.id })}
                      >
                        Revoke
                      </Button>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  )
}

export default function SettingsPage() {
  return (
    <div className="flex max-w-5xl flex-col gap-6">
      <PageHeader title="Settings" />
      <TimezoneCard />
      <PasswordCard />
      <SessionsCard />
    </div>
  )
}
