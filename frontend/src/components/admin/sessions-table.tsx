import { useMutation, useQuery } from '@connectrpc/connect-query'
import { useState } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { AdminService } from '@/gen/wasched/v1/admin_pb'
import { errorMessage } from '@/lib/errors'
import { formatDateTime } from '@/lib/format'
import { invalidate } from '@/lib/query'
import { useAuth } from '@/stores/auth'

const ALL = '__all__'

export function SessionsTable() {
  const tz = useAuth((s) => s.user?.timezone)
  const [userId, setUserId] = useState(ALL)
  const users = useQuery(AdminService.method.listUsers, {})
  const sessions = useQuery(AdminService.method.listSessions, userId === ALL ? {} : { userId })
  const done = () => void invalidate(AdminService.method.listSessions)
  const revoke = useMutation(AdminService.method.revokeSession, {
    onSuccess: () => {
      toast.success('Session revoked')
      done()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const revokeAll = useMutation(AdminService.method.revokeAllSessions, {
    onSuccess: (res) => {
      toast.success(`Revoked ${res.count} session(s)`)
      done()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const items = [
    { value: ALL, label: 'All users' },
    ...(users.data?.users ?? []).map((u) => ({ value: u.id, label: u.username })),
  ]

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Select items={items} value={userId} onValueChange={(v) => v && setUserId(v)}>
          <SelectTrigger className="w-56" aria-label="Filter by user">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {items.map((i) => (
              <SelectItem key={i.value} value={i.value}>
                {i.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button
          variant="destructive"
          disabled={userId === ALL || revokeAll.isPending}
          onClick={() => revokeAll.mutate({ userId })}
        >
          Revoke all for user
        </Button>
      </div>
      {sessions.isPending ? (
        <Skeleton className="h-32 w-full" />
      ) : sessions.isError ? (
        <p className="text-sm text-destructive">{errorMessage(sessions.error)}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>User</TableHead>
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
                <TableCell className="font-medium">{s.username}</TableCell>
                <TableCell>{formatDateTime(s.createdAt, tz)}</TableCell>
                <TableCell>{formatDateTime(s.lastSeenAt, tz)}</TableCell>
                <TableCell>{formatDateTime(s.expiresAt, tz)}</TableCell>
                <TableCell className="max-w-64 truncate" title={s.userAgent}>
                  {s.userAgent || '-'}
                </TableCell>
                <TableCell>{s.ip || '-'}</TableCell>
                <TableCell className="text-right">
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={revoke.isPending}
                    onClick={() => revoke.mutate({ id: s.id })}
                  >
                    Revoke
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </div>
  )
}
