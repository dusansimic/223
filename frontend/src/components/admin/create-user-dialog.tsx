import { useMutation } from '@connectrpc/connect-query'
import { useForm } from '@tanstack/react-form'
import { useState } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { AdminService } from '@/gen/wasched/v1/admin_pb'
import { errorMessage } from '@/lib/errors'
import { invalidate } from '@/lib/query'

export function CreateUserDialog() {
  const [open, setOpen] = useState(false)
  const create = useMutation(AdminService.method.createUser, {
    onSuccess: (res) => {
      toast.success(`User ${res.user?.username ?? ''} created`)
      void invalidate(AdminService.method.listUsers)
      setOpen(false)
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const form = useForm({
    defaultValues: { username: '', password: '', isAdmin: false },
    onSubmit: ({ value }) =>
      create.mutateAsync(value).then(
        () => form.reset(),
        () => undefined,
      ),
  })
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger render={<Button />}>Create user</DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Create user</DialogTitle>
          <DialogDescription>
            The user can change their password after signing in.
          </DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            void form.handleSubmit()
          }}
        >
          <form.Field
            name="username"
            validators={{
              onChange: ({ value }) => (value.trim() ? undefined : 'Username is required'),
            }}
          >
            {(f) => (
              <div className="flex flex-col gap-2">
                <Label htmlFor="cu-username">Username</Label>
                <Input
                  id="cu-username"
                  autoComplete="off"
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
          <form.Field
            name="password"
            validators={{
              onChange: ({ value }) => (value.length >= 10 ? undefined : 'At least 10 characters'),
            }}
          >
            {(f) => (
              <div className="flex flex-col gap-2">
                <Label htmlFor="cu-password">Password</Label>
                <Input
                  id="cu-password"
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
          <form.Field name="isAdmin">
            {(f) => (
              <div className="flex items-center gap-2">
                <Checkbox
                  id="cu-admin"
                  checked={f.state.value}
                  onCheckedChange={(c) => f.handleChange(c === true)}
                />
                <Label htmlFor="cu-admin">Administrator</Label>
              </div>
            )}
          </form.Field>
          <DialogFooter>
            <form.Subscribe selector={(s) => [s.canSubmit, s.isSubmitting] as const}>
              {([canSubmit, submitting]) => (
                <Button type="submit" disabled={!canSubmit || submitting}>
                  Create
                </Button>
              )}
            </form.Subscribe>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
