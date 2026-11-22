import { useMutation } from '@connectrpc/connect-query'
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
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import { MessageService, type Target } from '@/gen/wasched/v1/message_pb'
import { errorMessage } from '@/lib/errors'
import { invalidate } from '@/lib/query'

interface Props {
  from: Target | null
  targets: Target[]
  onClose: () => void
}

export function CopySchedulesDialog({ from, targets, onClose }: Props) {
  return (
    <Dialog open={from !== null} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        {from && <Body from={from} targets={targets} onClose={onClose} />}
      </DialogContent>
    </Dialog>
  )
}

function Body({
  from,
  targets,
  onClose,
}: {
  from: Target
  targets: Target[]
  onClose: () => void
}) {
  const others = targets.filter((t) => t.id !== from.id)
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const copy = useMutation(MessageService.method.copySchedules, {
    onSuccess: (res) => {
      toast.success(`Copied ${res.count} schedule${res.count === 1 ? '' : 's'}`)
      void invalidate(MessageService.method.getMessage)
      void invalidate(MessageService.method.listMessages)
      onClose()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const toggle = (id: string) =>
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })

  return (
    <>
      <DialogHeader>
        <DialogTitle>Copy schedules to…</DialogTitle>
        <DialogDescription>
          Copy the {from.schedules.length} schedule{from.schedules.length === 1 ? '' : 's'} of{' '}
          {from.group?.name} to other targets.
        </DialogDescription>
      </DialogHeader>
      {others.length === 0 ? (
        <p className="text-sm text-muted-foreground">There are no other targets.</p>
      ) : (
        <div className="flex max-h-72 flex-col gap-2 overflow-y-auto">
          {others.map((t) => (
            <div key={t.id} className="flex items-center gap-2">
              <Checkbox
                id={`copy-${t.id}`}
                checked={selected.has(t.id)}
                onCheckedChange={() => toggle(t.id)}
              />
              <Label htmlFor={`copy-${t.id}`} className="font-normal">
                {t.group?.name}
                {t.group?.communityName && (
                  <span className="text-muted-foreground">· {t.group.communityName}</span>
                )}
              </Label>
            </div>
          ))}
        </div>
      )}
      <DialogFooter>
        <Button
          disabled={selected.size === 0 || copy.isPending}
          onClick={() => copy.mutate({ fromTargetId: from.id, toTargetIds: [...selected] })}
        >
          Copy to {selected.size || ''} target{selected.size === 1 ? '' : 's'}
        </Button>
      </DialogFooter>
    </>
  )
}
