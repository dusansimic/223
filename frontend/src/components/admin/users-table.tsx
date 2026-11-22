import { useMutation, useQuery } from '@connectrpc/connect-query'
import { useState } from 'react'
import { toast } from 'sonner'
import { CreateUserDialog } from '@/components/admin/create-user-dialog'
import { ResetPasswordDialog } from '@/components/admin/reset-password-dialog'
import { StatusBadge } from '@/components/status-badge'
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { AdminService, type AdminUser } from '@/gen/wasched/v1/admin_pb'
import { errorMessage } from '@/lib/errors'
import { formatDateTime } from '@/lib/format'
import { invalidate } from '@/lib/query'
import { useAuth } from '@/stores/auth'

export function UsersTable() {
  const me = useAuth((s) => s.user)
  const users = useQuery(AdminService.method.listUsers, {})
  const [toggle, setToggle] = useState<AdminUser | null>(null)
  const [resetFor, setResetFor] = useState<AdminUser | null>(null)
  const setDisabled = useMutation(AdminService.method.setUserDisabled, {
    onSuccess: () => {
      void invalidate(AdminService.method.listUsers)
      void invalidate(AdminService.method.listSessions)
    },
    onError: (e) => toast.error(errorMessage(e)),
    onSettled: () => setToggle(null),
  })

  return (
    <div className="flex flex-col gap-4">
      <div className="flex justify-end">
        <CreateUserDialog />
      </div>
      {users.isPending ? (
        <Skeleton className="h-32 w-full" />
      ) : users.isError ? (
        <p className="text-sm text-destructive">{errorMessage(users.error)}</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Username</TableHead>
              <TableHead>Role</TableHead>
              <TableHead>Disabled</TableHead>
              <TableHead>WhatsApp</TableHead>
              <TableHead>Created</TableHead>
              <TableHead />
            </TableRow>
          </TableHeader>
          <TableBody>
            {users.data.users.map((u) => (
              <TableRow key={u.id}>
                <TableCell className="font-medium">{u.username}</TableCell>
                <TableCell>{u.isAdmin && <Badge variant="secondary">admin</Badge>}</TableCell>
                <TableCell>
                  <Switch
                    aria-label={`Disable ${u.username}`}
                    checked={u.disabled}
                    disabled={u.id === me?.id}
                    onCheckedChange={() => setToggle(u)}
                  />
                </TableCell>
                <TableCell>
                  <StatusBadge status={u.waStatus} />
                </TableCell>
                <TableCell>{formatDateTime(u.createdAt, me?.timezone)}</TableCell>
                <TableCell className="text-right">
                  <Button size="sm" variant="outline" onClick={() => setResetFor(u)}>
                    Reset password
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <AlertDialog open={toggle !== null} onOpenChange={(o) => !o && setToggle(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {toggle?.disabled ? 'Enable' : 'Disable'} {toggle?.username}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              {toggle?.disabled
                ? 'The user will be able to sign in again.'
                : 'The user will be signed out everywhere and unable to sign in.'}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction
              onClick={() =>
                toggle && setDisabled.mutate({ userId: toggle.id, disabled: !toggle.disabled })
              }
            >
              Confirm
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <ResetPasswordDialog user={resetFor} onClose={() => setResetFor(null)} />
    </div>
  )
}
