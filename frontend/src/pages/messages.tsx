import { useMutation, useQuery } from '@connectrpc/connect-query'
import { MoreHorizontal } from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router'
import { toast } from 'sonner'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { MessageStatusBadge } from '@/components/message-status-badge'
import { NewMessageDialog } from '@/components/messages/new-message-dialog'
import { PageHeader } from '@/components/page-header'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { MessageService, MessageStatus, type MessageSummary } from '@/gen/wasched/v1/message_pb'
import { errorMessage } from '@/lib/errors'
import { formatDateTime, formatRelative } from '@/lib/format'
import { invalidate } from '@/lib/query'
import { useAuth } from '@/stores/auth'

const FILTERS: { value: string; label: string; status?: MessageStatus }[] = [
  { value: 'all', label: 'All' },
  { value: 'active', label: 'Active', status: MessageStatus.ACTIVE },
  { value: 'draft', label: 'Draft', status: MessageStatus.DRAFT },
  { value: 'paused', label: 'Paused', status: MessageStatus.PAUSED },
  { value: 'archived', label: 'Archived', status: MessageStatus.ARCHIVED },
]

export default function MessagesPage() {
  const tz = useAuth((s) => s.user?.timezone)
  const [filter, setFilter] = useState('all')
  const [toDelete, setToDelete] = useState<MessageSummary | null>(null)
  const status = FILTERS.find((f) => f.value === filter)?.status
  const list = useQuery(MessageService.method.listMessages, status === undefined ? {} : { status })

  const refresh = () => {
    void invalidate(MessageService.method.listMessages)
    void invalidate(MessageService.method.getMessage)
  }
  const setStatus = useMutation(MessageService.method.setMessageStatus, {
    onSuccess: refresh,
    onError: (e) => toast.error('Could not change status', { description: errorMessage(e) }),
  })
  const del = useMutation(MessageService.method.deleteMessage, {
    onSuccess: () => {
      toast.success('Message deleted')
      refresh()
    },
    onError: (e) => toast.error(errorMessage(e)),
    onSettled: () => setToDelete(null),
  })

  return (
    <div>
      <div className="mb-6 flex items-start justify-between gap-4">
        <div className="[&>div]:mb-0">
          <PageHeader title="Messages" description="Texts you schedule to WhatsApp groups." />
        </div>
        <NewMessageDialog />
      </div>

      <Tabs value={filter} onValueChange={(v) => setFilter(String(v))} className="mb-4">
        <TabsList>
          {FILTERS.map((f) => (
            <TabsTrigger key={f.value} value={f.value}>
              {f.label}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>

      {list.isPending ? (
        <Skeleton className="h-40 w-full" />
      ) : list.isError ? (
        <p className="text-sm text-destructive">{errorMessage(list.error)}</p>
      ) : list.data.messages.length === 0 ? (
        <p className="text-sm text-muted-foreground">No messages here yet.</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Title</TableHead>
              <TableHead>Status</TableHead>
              <TableHead className="text-right">Targets</TableHead>
              <TableHead>Next send</TableHead>
              <TableHead />
            </TableRow>
          </TableHeader>
          <TableBody>
            {list.data.messages.map((m) => (
              <TableRow key={m.id}>
                <TableCell className="font-medium">
                  <Link to={`/messages/${m.id}`} className="hover:underline">
                    {m.title}
                  </Link>
                </TableCell>
                <TableCell>
                  <MessageStatusBadge status={m.status} />
                </TableCell>
                <TableCell className="text-right tabular-nums">{m.targetCount}</TableCell>
                <TableCell>
                  {m.nextSendAt ? (
                    <Tooltip>
                      <TooltipTrigger render={<span className="cursor-default" />}>
                        {formatRelative(m.nextSendAt)}
                      </TooltipTrigger>
                      <TooltipContent>{formatDateTime(m.nextSendAt, tz)}</TooltipContent>
                    </Tooltip>
                  ) : (
                    <span className="text-muted-foreground">-</span>
                  )}
                </TableCell>
                <TableCell className="text-right">
                  <DropdownMenu>
                    <DropdownMenuTrigger
                      render={
                        <Button variant="ghost" size="icon" aria-label={`Actions for ${m.title}`} />
                      }
                    >
                      <MoreHorizontal />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      <DropdownMenuItem render={<Link to={`/messages/${m.id}`} />}>
                        Open
                      </DropdownMenuItem>
                      {m.status === MessageStatus.ACTIVE && (
                        <DropdownMenuItem
                          onClick={() =>
                            setStatus.mutate({ id: m.id, status: MessageStatus.PAUSED })
                          }
                        >
                          Pause
                        </DropdownMenuItem>
                      )}
                      {m.status === MessageStatus.PAUSED && (
                        <DropdownMenuItem
                          onClick={() =>
                            setStatus.mutate({ id: m.id, status: MessageStatus.ACTIVE })
                          }
                        >
                          Resume
                        </DropdownMenuItem>
                      )}
                      {m.status !== MessageStatus.ARCHIVED && (
                        <DropdownMenuItem
                          onClick={() =>
                            setStatus.mutate({ id: m.id, status: MessageStatus.ARCHIVED })
                          }
                        >
                          Archive
                        </DropdownMenuItem>
                      )}
                      <DropdownMenuSeparator />
                      <DropdownMenuItem variant="destructive" onClick={() => setToDelete(m)}>
                        Delete
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(o) => !o && setToDelete(null)}
        title={`Delete "${toDelete?.title ?? ''}"?`}
        description="The message, its targets and schedules will be removed permanently."
        confirmLabel="Delete"
        destructive
        onConfirm={() => toDelete && del.mutate({ id: toDelete.id })}
      />
    </div>
  )
}
