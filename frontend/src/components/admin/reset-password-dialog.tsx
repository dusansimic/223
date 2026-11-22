import { useMutation } from '@connectrpc/connect-query'
import { useForm } from '@tanstack/react-form'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { AdminService } from '@/gen/wasched/v1/admin_pb'
import { errorMessage } from '@/lib/errors'

interface Props {
  user: { id: string; username: string } | null
  onClose: () => void
}

export function ResetPasswordDialog({ user, onClose }: Props) {
  const reset = useMutation(AdminService.method.resetPassword, {
    onSuccess: () => {
      toast.success('Password reset')
      onClose()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const form = useForm({
    defaultValues: { newPassword: '' },
    onSubmit: ({ value }) =>
      reset.mutateAsync({ userId: user!.id, newPassword: value.newPassword }).then(
        () => form.reset(),
        () => undefined,
      ),
  })
  return (
    <Dialog open={user !== null} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Reset password</DialogTitle>
          <DialogDescription>Set a new password for {user?.username}.</DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          <form.Field
            name="newPassword"
            validators={{
              onChange: ({ value }) => (value.length >= 10 ? undefined : 'At least 10 characters'),
            }}
          >
            {(f) => (
              <div className="flex flex-col gap-2">
                <Label htmlFor="rp-password">New password</Label>
                <Input
                  id="rp-password"
                  type="password"
                  autoComplete="new-password"
                  value={f.state.value}
                  onBlur={f.handleBlur}
                  onChange={(e) => f.handleChange(e.target.value)}
                />
                {f.state.meta.isTouched && f.state.meta.errors.length > 0 && (
                  <p className="text-sm text-destructive">{String(f.state.meta.errors[0])}</p>
                )}
              </div>
            )}
          </form.Field>
          <DialogFooter>
            <form.Subscribe selector={(s) => [s.canSubmit, s.isSubmitting] as const}>
              {([canSubmit, submitting]) => (
                <Button type="submit" disabled={!canSubmit || submitting}>
                  Reset password
                </Button>
              )}
            </form.Subscribe>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
