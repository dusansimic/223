import { useMutation, useQuery } from '@connectrpc/connect-query'
import { useForm } from '@tanstack/react-form'
import { ArrowLeft } from 'lucide-react'
import { Link, useParams } from 'react-router'
import { toast } from 'sonner'
import { MessageStatusBadge } from '@/components/message-status-badge'
import { TargetsTable } from '@/components/messages/targets-table'
import { WaPreview } from '@/components/messages/wa-preview'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Separator } from '@/components/ui/separator'
import { Skeleton } from '@/components/ui/skeleton'
import { Textarea } from '@/components/ui/textarea'
import { MessageService, MessageStatus, type Message } from '@/gen/wasched/v1/message_pb'
import { errorMessage } from '@/lib/errors'
import { invalidate } from '@/lib/query'

function refresh() {
  void invalidate(MessageService.method.getMessage)
  void invalidate(MessageService.method.listMessages)
}

export default function MessageEditorPage() {
  const { id = '' } = useParams()
  const q = useQuery(MessageService.method.getMessage, { id })
  const detail = q.data?.detail

  return (
    <div className="flex flex-col gap-6">
      <Link
        to="/messages"
        className="inline-flex w-fit items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      >
        <ArrowLeft className="size-4" /> Messages
      </Link>
      {q.isPending ? (
        <Skeleton className="h-64 w-full" />
      ) : q.isError ? (
        <p className="text-sm text-destructive">
          {errorMessage(q.error, 'Could not load message')}
        </p>
      ) : !detail?.message ? (
        <p className="text-sm text-muted-foreground">Message not found.</p>
      ) : (
        <>
          <MessageForm key={detail.message.id} message={detail.message} />
          <Separator />
          <TargetsTable messageId={detail.message.id} targets={detail.targets} />
        </>
      )}
    </div>
  )
}

function MessageForm({ message }: { message: Message }) {
  const save = useMutation(MessageService.method.updateMessage, {
    onError: (e) => toast.error(errorMessage(e)),
  })
  const form = useForm({
    defaultValues: { title: message.title, body: message.body },
    onSubmit: async ({ value }) => {
      const res = await save.mutateAsync({
        id: message.id,
        title: value.title.trim(),
        body: value.body,
      })
      toast.success('Saved')
      form.reset({
        title: res.message?.title ?? value.title,
        body: res.message?.body ?? value.body,
      })
      refresh()
    },
  })

  return (
    <div className="grid gap-6 lg:grid-cols-2">
      <form
        className="flex flex-col gap-4"
        onSubmit={(e) => {
          e.preventDefault()
          void form.handleSubmit()
        }}
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <h1 className="text-2xl font-semibold tracking-tight">Message</h1>
            <MessageStatusBadge status={message.status} />
          </div>
          <StatusControl message={message} />
        </div>

        <form.Field
          name="title"
          validators={{
            onChange: ({ value }) => (value.trim() ? undefined : 'Title is required'),
          }}
        >
          {(f) => (
            <div className="flex flex-col gap-2">
              <Label htmlFor="me-title">Title</Label>
              <Input
                id="me-title"
                maxLength={200}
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
          name="body"
          validators={{
            onChange: ({ value }) => (value.trim() ? undefined : 'Message is required'),
          }}
        >
          {(f) => (
            <div className="flex flex-col gap-2">
              <Label htmlFor="me-body">Body</Label>
              <Textarea
                id="me-body"
                rows={10}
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

        <form.Subscribe selector={(s) => [s.canSubmit, s.isSubmitting, s.isDirty] as const}>
          {([canSubmit, submitting, dirty]) => (
            <div className="flex items-center gap-3">
              <Button type="submit" disabled={!canSubmit || submitting || !dirty}>
                Save
              </Button>
              {dirty && <span className="text-sm text-amber-400">Unsaved changes</span>}
            </div>
          )}
        </form.Subscribe>
      </form>

      <form.Subscribe selector={(s) => s.values.body}>
        {(body) => <WaPreview body={body} />}
      </form.Subscribe>
    </div>
  )
}

function StatusControl({ message }: { message: Message }) {
  const setStatus = useMutation(MessageService.method.setMessageStatus, {
    onSuccess: refresh,
    onError: (e, vars) =>
      toast.error(
        vars.status === MessageStatus.ACTIVE
          ? 'Cannot activate message'
          : 'Could not change status',
        { description: errorMessage(e) },
      ),
  })
  const set = (status: MessageStatus) => setStatus.mutate({ id: message.id, status })
  const busy = setStatus.isPending
  const s = message.status
  return (
    <div className="flex gap-2">
      {s === MessageStatus.DRAFT && (
        <Button type="button" disabled={busy} onClick={() => set(MessageStatus.ACTIVE)}>
          Activate
        </Button>
      )}
      {s === MessageStatus.ACTIVE && (
        <Button
          type="button"
          variant="outline"
          disabled={busy}
          onClick={() => set(MessageStatus.PAUSED)}
        >
          Pause
        </Button>
      )}
      {s === MessageStatus.PAUSED && (
        <Button type="button" disabled={busy} onClick={() => set(MessageStatus.ACTIVE)}>
          Resume
        </Button>
      )}
      {s === MessageStatus.ARCHIVED && (
        <Button
          type="button"
          variant="outline"
          disabled={busy}
          onClick={() => set(MessageStatus.PAUSED)}
        >
          Unarchive
        </Button>
      )}
      {s !== MessageStatus.ARCHIVED && (
        <Button
          type="button"
          variant="outline"
          disabled={busy}
          onClick={() => set(MessageStatus.ARCHIVED)}
        >
          Archive
        </Button>
      )}
    </div>
  )
}
