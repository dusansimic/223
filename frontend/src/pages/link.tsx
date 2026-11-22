import { useMutation } from '@connectrpc/connect-query'
import { Code, ConnectError } from '@connectrpc/connect'
import { toast } from 'sonner'
import { LinkDevice } from '@/components/link-device'
import { PageHeader } from '@/components/page-header'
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
  AlertDialogTrigger,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { AccountStatus, WhatsAppService } from '@/gen/wasched/v1/whatsapp_pb'
import { useAccount } from '@/hooks/use-account'
import { errorMessage } from '@/lib/errors'
import { formatDateTime, formatRelative } from '@/lib/format'
import { invalidate } from '@/lib/query'
import { useAuth } from '@/stores/auth'

const LINKED = new Set([
  AccountStatus.CONNECTED,
  AccountStatus.CONNECTING,
  AccountStatus.DISCONNECTED,
])

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5 sm:flex-row sm:gap-4">
      <dt className="w-40 shrink-0 text-sm text-muted-foreground">{label}</dt>
      <dd className="text-sm">{children}</dd>
    </div>
  )
}

export default function LinkPage() {
  const tz = useAuth((s) => s.user?.timezone)
  const { data, isPending, isError, error } = useAccount()
  const account = data?.account

  const sync = useMutation(WhatsAppService.method.syncGroups, {
    onSuccess: (res) => {
      toast.success(`Synced ${res.count} groups`)
      void invalidate(WhatsAppService.method.getAccount)
    },
    onError: (e) =>
      toast.error(
        ConnectError.from(e).code === Code.ResourceExhausted
          ? 'Groups were synced recently, wait a minute and try again'
          : errorMessage(e),
      ),
  })
  const unlink = useMutation(WhatsAppService.method.unlink, {
    onSuccess: () => {
      toast.success('Device unlinked')
      void invalidate(WhatsAppService.method.getAccount)
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  let body: React.ReactNode
  if (isPending) {
    body = <Skeleton className="h-48 w-full max-w-xl" />
  } else if (isError) {
    body = <p className="text-sm text-destructive">{errorMessage(error)}</p>
  } else if (account && LINKED.has(account.status)) {
    body = (
      <Card className="max-w-xl">
        <CardHeader>
          <CardTitle>Linked account</CardTitle>
          <CardDescription>{account.statusDetail || 'WhatsApp companion device'}</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <dl className="flex flex-col gap-2">
            <Row label="Status">
              <StatusBadge status={account.status} />
            </Row>
            <Row label="Phone">{account.phone ? `+${account.phone}` : '-'}</Row>
            <Row label="Name">{account.pushName || '-'}</Row>
            <Row label="Linked at">{formatDateTime(account.linkedAt, tz)}</Row>
            <Row label="Last connected">
              {account.lastConnectedAt
                ? `${formatDateTime(account.lastConnectedAt, tz)} (${formatRelative(account.lastConnectedAt)})`
                : '-'}
            </Row>
            <Row label="Groups synced">{formatDateTime(account.groupsSyncedAt, tz)}</Row>
          </dl>
          <div className="flex gap-2">
            <Button variant="outline" disabled={sync.isPending} onClick={() => sync.mutate({})}>
              {sync.isPending ? 'Syncing...' : 'Sync groups'}
            </Button>
            <AlertDialog>
              <AlertDialogTrigger render={<Button variant="destructive" />}>
                Unlink
              </AlertDialogTrigger>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>Unlink this device?</AlertDialogTitle>
                  <AlertDialogDescription>
                    Scheduled messages will stop being sent until you link a device again.
                  </AlertDialogDescription>
                </AlertDialogHeader>
                <AlertDialogFooter>
                  <AlertDialogCancel>Cancel</AlertDialogCancel>
                  <AlertDialogAction onClick={() => unlink.mutate({})}>Unlink</AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          </div>
        </CardContent>
      </Card>
    )
  } else {
    body = (
      <div className="max-w-xl">
        {account && account.status === AccountStatus.LOGGED_OUT && (
          <p className="mb-3 text-sm text-amber-400">
            The device was logged out from the phone. Link it again.
          </p>
        )}
        {account && account.status === AccountStatus.BANNED && (
          <p className="mb-3 text-sm text-destructive">
            WhatsApp reports this number as banned. {account.statusDetail}
          </p>
        )}
        <LinkDevice />
      </div>
    )
  }

  return (
    <div>
      <PageHeader
        title="Link device"
        description="Connect the WhatsApp account used for sending."
      />
      {body}
    </div>
  )
}
