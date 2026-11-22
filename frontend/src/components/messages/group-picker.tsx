import { useMutation, useQuery } from '@connectrpc/connect-query'
import { Lock } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Command,
  CommandEmpty,
  CommandInput,
  CommandItem,
  CommandList,
} from '@/components/ui/command'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { GroupService } from '@/gen/wasched/v1/group_pb'
import { MessageService } from '@/gen/wasched/v1/message_pb'
import { useDebouncedValue } from '@/hooks/use-debounced-value'
import { errorMessage } from '@/lib/errors'
import { invalidate } from '@/lib/query'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  messageId: string
  /** JIDs already targeted by the message. */
  existingJids: Set<string>
}

export function GroupPicker({ open, onOpenChange, messageId, existingJids }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="gap-3 sm:max-w-lg">
        <PickerBody
          messageId={messageId}
          existingJids={existingJids}
          onDone={() => onOpenChange(false)}
        />
      </DialogContent>
    </Dialog>
  )
}

function PickerBody({
  messageId,
  existingJids,
  onDone,
}: {
  messageId: string
  existingJids: Set<string>
  onDone: () => void
}) {
  const [query, setQuery] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const debounced = useDebouncedValue(query.trim(), 200)
  const groups = useQuery(GroupService.method.searchGroups, { query: debounced, limit: 50 })
  const add = useMutation(MessageService.method.addTargets, {
    onSuccess: (res) => {
      toast.success(`Added ${res.targets.length} group${res.targets.length === 1 ? '' : 's'}`)
      void invalidate(MessageService.method.getMessage)
      void invalidate(MessageService.method.listMessages)
      onDone()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  const toggle = (jid: string) =>
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(jid)) next.delete(jid)
      else next.add(jid)
      return next
    })

  return (
    <>
      <DialogHeader>
        <DialogTitle>Add groups</DialogTitle>
        <DialogDescription>Search your WhatsApp groups and select targets.</DialogDescription>
      </DialogHeader>
      <Command shouldFilter={false} className="border">
        <CommandInput placeholder="Search groups..." value={query} onValueChange={setQuery} />
        <CommandList className="max-h-72">
          {groups.isError && (
            <p className="p-3 text-sm text-destructive">{errorMessage(groups.error)}</p>
          )}
          {!groups.isPending && !groups.isError && <CommandEmpty>No groups found.</CommandEmpty>}
          {groups.isPending && <p className="p-3 text-sm text-muted-foreground">Loading...</p>}
          {groups.data?.groups.map((g) => {
            const already = existingJids.has(g.jid)
            const locked = !g.canSend
            const checked = already || selected.has(g.jid)
            return (
              <CommandItem
                key={g.jid}
                value={g.jid}
                disabled={already || locked}
                onSelect={() => toggle(g.jid)}
              >
                <Checkbox
                  checked={checked}
                  disabled={already || locked}
                  tabIndex={-1}
                  className="pointer-events-none"
                />
                <span className="truncate">{g.name}</span>
                {g.communityName && (
                  <span className="truncate text-muted-foreground">· {g.communityName}</span>
                )}
                <span className="ml-auto flex shrink-0 items-center gap-2 text-xs text-muted-foreground">
                  {g.participantCount}
                  {locked && (
                    <Tooltip>
                      <TooltipTrigger
                        render={<span className="pointer-events-auto" aria-label="Locked" />}
                      >
                        <Lock className="size-3.5" />
                      </TooltipTrigger>
                      <TooltipContent>Only admins can send in this group</TooltipContent>
                    </Tooltip>
                  )}
                </span>
              </CommandItem>
            )
          })}
        </CommandList>
      </Command>
      <DialogFooter>
        <Button
          disabled={selected.size === 0 || add.isPending}
          onClick={() => add.mutate({ messageId, groupJids: [...selected] })}
        >
          Add {selected.size} group{selected.size === 1 ? '' : 's'}
        </Button>
      </DialogFooter>
    </>
  )
}
