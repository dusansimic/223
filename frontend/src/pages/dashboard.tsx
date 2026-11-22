import { useMutation, useQuery } from '@connectrpc/connect-query'
import { Link } from 'react-router'
import { toast } from 'sonner'
import { GroupLabel } from '@/components/group-label'
import { PageHeader } from '@/components/page-header'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { DeliveryService } from '@/gen/wasched/v1/delivery_pb'
import { AccountStatus } from '@/gen/wasched/v1/whatsapp_pb'
import { errorMessage } from '@/lib/errors'
import { formatDateTime, formatRelative } from '@/lib/format'
import { invalidate } from '@/lib/query'
import { useAuth } from '@/stores/auth'

function Counter({ label, value, className }: { label: string; value: number; className: string }) {
  return (
    <Card size="sm">
      <CardHeader>
        <CardDescription>{label}</CardDescription>
        <CardTitle className={`text-3xl tabular-nums ${className}`}>{value}</CardTitle>
      </CardHeader>
    </Card>
  )
}

export default function DashboardPage() {
  const tz = useAuth((s) => s.user?.timezone)
  const { data, isPending, isError, error } = useQuery(
    DeliveryService.method.getDashboard,
    {},
    { refetchInterval: 30_000 },
  )
  const retry = useMutation(DeliveryService.method.retryDelivery, {
    onSuccess: () => {
      toast.success('Delivery queued for retry')
      void invalidate(DeliveryService.method.getDashboard)
      void invalidate(DeliveryService.method.listDeliveries)
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  if (isPending) {
    return (
      <div>
        <PageHeader title="Dashboard" />
        <Skeleton className="h-64 w-full" />
      </div>
    )
  }
  if (isError) {
    return (
      <div>
        <PageHeader title="Dashboard" />
        <p className="text-sm text-destructive">{errorMessage(error)}</p>
      </div>
    )
  }

  const account = data.account
  const status = account?.status ?? AccountStatus.UNSPECIFIED

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="Dashboard" />
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            WhatsApp <StatusBadge status={status} />
          </CardTitle>
          {account?.statusDetail && <CardDescription>{account.statusDetail}</CardDescription>}
        </CardHeader>
        {status !== AccountStatus.CONNECTED && (
          <CardContent>
            <Button render={<Link to="/link" />} variant="outline">
              Go to Link device
            </Button>
          </CardContent>
        )}
      </Card>

      <div className="grid gap-4 sm:grid-cols-3">
        <Counter label="Sent (24 h)" value={data.sent24h} className="text-green-400" />
        <Counter label="Failed (24 h)" value={data.failed24h} className="text-red-400" />
        <Counter label="Skipped (24 h)" value={data.skipped24h} className="text-amber-400" />
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>Next sends</CardTitle>
          </CardHeader>
          <CardContent>
            {data.upcoming.length === 0 ? (
              <p className="text-sm text-muted-foreground">Nothing scheduled.</p>
            ) : (
              <ul className="flex flex-col divide-y">
                {data.upcoming.map((u, i) => (
                  <li
                    key={`${u.messageId}-${u.targetId}-${i}`}
                    className="flex flex-col gap-0.5 py-2"
                  >
                    <div className="text-sm">
                      <span className="font-medium">{formatRelative(u.at)}</span>
                      <span className="text-muted-foreground"> · {formatDateTime(u.at, tz)}</span>
                    </div>
                    <div className="text-sm">
                      <GroupLabel group={u.groupName} community={u.communityName} />
                    </div>
                    <Link
                      to={`/messages/${u.messageId}`}
                      className="text-sm underline-offset-2 hover:underline"
                    >
                      {u.messageTitle}
                    </Link>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Recent failures</CardTitle>
          </CardHeader>
          <CardContent>
            {data.recentFailures.length === 0 ? (
              <p className="text-sm text-muted-foreground">No recent failures.</p>
            ) : (
              <ul className="flex flex-col divide-y">
                {data.recentFailures.map((d) => (
                  <li key={d.id} className="flex items-start justify-between gap-3 py-2">
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <div className="text-sm text-muted-foreground">
                        {formatDateTime(d.scheduledFor, tz)}
                      </div>
                      <div className="text-sm">
                        <GroupLabel group={d.groupName} community={d.communityName} />
                      </div>
                      <Link
                        to={`/messages/${d.messageId}`}
                        className="text-sm underline-offset-2 hover:underline"
                      >
                        {d.messageTitle}
                      </Link>
                      {d.lastError && (
                        <Tooltip>
                          <TooltipTrigger
                            render={
                              <span className="max-w-xs cursor-default truncate text-xs text-red-400" />
                            }
                          >
                            {d.lastError}
                          </TooltipTrigger>
                          <TooltipContent>{d.lastError}</TooltipContent>
                        </Tooltip>
                      )}
                    </div>
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={retry.isPending}
                      onClick={() => retry.mutate({ id: d.id })}
                    >
                      Retry
                    </Button>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  )
}
