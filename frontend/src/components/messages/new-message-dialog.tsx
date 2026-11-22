import { useMutation } from '@connectrpc/connect-query'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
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
import { Textarea } from '@/components/ui/textarea'
import { MessageService } from '@/gen/wasched/v1/message_pb'
import { errorMessage } from '@/lib/errors'
import { invalidate } from '@/lib/query'

export function NewMessageDialog() {
  const [open, setOpen] = useState(false)
  const [title, setTitle] = useState('')
  const [body, setBody] = useState('')
  const navigate = useNavigate()
  const create = useMutation(MessageService.method.createMessage, {
    onSuccess: (res) => {
      void invalidate(MessageService.method.listMessages)
      setOpen(false)
      setTitle('')
      setBody('')
      if (res.message) void navigate(`/messages/${res.message.id}`)
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const valid = title.trim().length > 0 && body.trim().length > 0

  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger render={<Button />}>New message</DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>New message</DialogTitle>
          <DialogDescription>
            You can pick target groups and schedules on the next screen.
          </DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault()
            if (valid) create.mutate({ title: title.trim(), body })
          }}
        >
          <div className="flex flex-col gap-2">
            <Label htmlFor="nm-title">Title</Label>
            <Input
              id="nm-title"
              maxLength={200}
              autoComplete="off"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
            />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="nm-body">Message</Label>
            <Textarea
              id="nm-body"
              rows={6}
              value={body}
              onChange={(e) => setBody(e.target.value)}
            />
          </div>
          <DialogFooter>
            <Button type="submit" disabled={!valid || create.isPending}>
              Create
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
