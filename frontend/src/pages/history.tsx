import { timestampFromDate } from '@bufbuild/protobuf/wkt'
import { useInfiniteQuery, useMutation, useQuery } from '@connectrpc/connect-query'
import { addDays, format, startOfDay } from 'date-fns'
import { CalendarIcon, ListFilter } from 'lucide-react'
import { useMemo, useState } from 'react'
import type { DateRange } from 'react-day-picker'
import { Link } from 'react-router'
import { toast } from 'sonner'
import { DeliveryStatusBadge } from '@/components/delivery-status-badge'
import { GroupLabel } from '@/components/group-label'
import { PageHeader } from '@/components/page-header'
import { Button } from '@/components/ui/button'
import { Calendar } from '@/components/ui/calendar'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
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
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { DeliveryService, DeliveryStatus } from '@/gen/wasched/v1/delivery_pb'
import { MessageService } from '@/gen/wasched/v1/message_pb'
import { DELIVERY_STATUS_META, FILTERABLE_STATUSES } from '@/lib/delivery-status'
import { errorMessage } from '@/lib/errors'
import { formatDateTime } from '@/lib/format'
import { invalidate } from '@/lib/query'
import { useAuth } from '@/stores/auth'

const ALL = '__all__'
const PAGE_SIZE = 50

export default function HistoryPage() {
  const tz = useAuth((s) => s.user?.timezone)
  const [statuses, setStatuses] = useState<DeliveryStatus[]>([])
  const [range, setRange] = useState<DateRange | undefined>()
  const [messageId, setMessageId] = useState(ALL)

  const messages = useQuery(MessageService.method.listMessages, {})
  const messageItems = useMemo(
    () => [
      { value: ALL, label: 'All messages' },
      ...(messages.data?.messages ?? []).map((m) => ({ value: m.id, label: m.title })),
    ],
    [messages.data],
  )

  const input = useMemo(
    () => ({
      statuses,
      messageId: messageId === ALL ? undefined : messageId,
      from: range?.from ? timestampFromDate(startOfDay(range.from)) : undefined,
      to: range?.from
        ? timestampFromDate(addDays(startOfDay(range.to ?? range.from), 1))
        : undefined,
      pageSize: PAGE_SIZE,
      pageToken: '',
    }),
    [statuses, messageId, range],
  )

  const q = useInfiniteQuery(DeliveryService.method.listDeliveries, input, {
    pageParamKey: 'pageToken',
    getNextPageParam: (last) => last.nextPageToken || undefined,
  })
  const rows = q.data?.pages.flatMap((p) => p.deliveries) ?? []

  const refresh = () => {
    void invalidate(DeliveryService.method.listDeliveries)
    void invalidate(DeliveryService.method.getDashboard)
    void invalidate(DeliveryService.method.listUpcoming)
  }
  const retry = useMutation(DeliveryService.method.retryDelivery, {
    onSuccess: () => {
      toast.success('Delivery queued for retry')
      refresh()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })
  const cancel = useMutation(DeliveryService.method.cancelDelivery, {
    onSuccess: () => {
      toast.success('Delivery canceled')
      refresh()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  const toggleStatus = (s: DeliveryStatus, on: boolean) =>
    setStatuses((cur) => (on ? [...cur, s] : cur.filter((x) => x !== s)))

  const rangeLabel = range?.from
    ? `${format(range.from, 'd MMM')}${range.to ? ` - ${format(range.to, 'd MMM')}` : ''}`
    : 'Any date'

  return (
    <div>
      <PageHeader title="History" description="Delivery attempts and their outcomes." />
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <Popover>
          <PopoverTrigger render={<Button variant="outline" />}>
            <ListFilter />
            {statuses.length ? `${statuses.length} statuses` : 'All statuses'}
          </PopoverTrigger>
          <PopoverContent align="start" className="w-48">
            {FILTERABLE_STATUSES.map((s) => (
              <div key={s} className="flex items-center gap-2">
                <Checkbox
                  id={`st-${s}`}
                  checked={statuses.includes(s)}
                  onCheckedChange={(v) => toggleStatus(s, v === true)}
                />
                <Label htmlFor={`st-${s}`}>{DELIVERY_STATUS_META[s].label}</Label>
              </div>
            ))}
          </PopoverContent>
        </Popover>

        <Popover>
          <PopoverTrigger render={<Button variant="outline" />}>
            <CalendarIcon />
            {rangeLabel}
          </PopoverTrigger>
          <PopoverContent align="start" className="w-auto p-0">
            <Calendar mode="range" selected={range} onSelect={setRange} />
            {range && (
              <div className="p-2 pt-0">
                <Button variant="ghost" size="sm" onClick={() => setRange(undefined)}>
                  Clear
                </Button>
              </div>
            )}
          </PopoverContent>
        </Popover>

        <Select
          value={messageId}
          onValueChange={(v) => setMessageId(v ?? ALL)}
          items={messageItems}
        >
          <SelectTrigger className="w-56">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {messageItems.map((m) => (
              <SelectItem key={m.value} value={m.value}>
                {m.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {q.isPending ? (
        <Skeleton className="h-64 w-full" />
      ) : q.isError ? (
        <p className="text-sm text-destructive">{errorMessage(q.error)}</p>
      ) : rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">No deliveries match these filters.</p>
      ) : (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Scheduled for</TableHead>
                <TableHead>Sent at</TableHead>
                <TableHead>Group</TableHead>
                <TableHead>Message</TableHead>
                <TableHead>Status</TableHead>
                <TableHead className="text-right">Attempts</TableHead>
                <TableHead>Error</TableHead>
                <TableHead />
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((d) => (
                <TableRow key={d.id}>
                  <TableCell className="whitespace-nowrap">
                    {formatDateTime(d.scheduledFor, tz)}
                  </TableCell>
                  <TableCell className="whitespace-nowrap">
                    {formatDateTime(d.sentAt, tz)}
                  </TableCell>
                  <TableCell>
                    <GroupLabel group={d.groupName} community={d.communityName} />
                  </TableCell>
                  <TableCell>
                    <Link
                      to={`/messages/${d.messageId}`}
                      className="underline-offset-2 hover:underline"
                    >
                      {d.messageTitle}
                    </Link>
                  </TableCell>
                  <TableCell>
                    <DeliveryStatusBadge status={d.status} />
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{d.attempts}</TableCell>
                  <TableCell className="max-w-48">
                    {d.lastError ? (
                      <Tooltip>
                        <TooltipTrigger
                          render={<span className="block max-w-48 cursor-default truncate" />}
                        >
                          {d.lastError}
                        </TooltipTrigger>
                        <TooltipContent>{d.lastError}</TooltipContent>
                      </Tooltip>
                    ) : (
                      <span className="text-muted-foreground">-</span>
                    )}
                  </TableCell>
                  <TableCell className="text-right whitespace-nowrap">
                    {d.status === DeliveryStatus.FAILED && (
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={retry.isPending}
                        onClick={() => retry.mutate({ id: d.id })}
                      >
                        Retry
                      </Button>
                    )}
                    {(d.status === DeliveryStatus.PENDING || d.status === DeliveryStatus.RETRY) && (
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={cancel.isPending}
                        onClick={() => cancel.mutate({ id: d.id })}
                      >
                        Cancel
                      </Button>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          {q.hasNextPage && (
            <div className="mt-4 flex justify-center">
              <Button
                variant="outline"
                disabled={q.isFetchingNextPage}
                onClick={() => void q.fetchNextPage()}
              >
                {q.isFetchingNextPage ? 'Loading...' : 'Load more'}
              </Button>
            </div>
          )}
        </>
      )}
    </div>
  )
}
