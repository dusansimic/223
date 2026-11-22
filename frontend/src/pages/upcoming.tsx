import { useQuery } from '@connectrpc/connect-query'
import { timestampFromDate } from '@bufbuild/protobuf/wkt'
import { tz as tzIn } from '@date-fns/tz'
import { addDays, format } from 'date-fns'
import { useMemo, useState } from 'react'
import { Link } from 'react-router'
import { GroupLabel } from '@/components/group-label'
import { PageHeader } from '@/components/page-header'
import { Skeleton } from '@/components/ui/skeleton'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { DeliveryService, type UpcomingSend } from '@/gen/wasched/v1/delivery_pb'
import { errorMessage } from '@/lib/errors'
import { toDate } from '@/lib/format'
import { useAuth } from '@/stores/auth'

const RANGES = [7, 14, 30]

function makeRange(days: number) {
  const now = new Date()
  now.setSeconds(0, 0)
  return { days, from: timestampFromDate(now), to: timestampFromDate(addDays(now, days)) }
}

export default function UpcomingPage() {
  const timeZone = useAuth((s) => s.user?.timezone)
  const [sel, setSel] = useState(() => makeRange(7))
  const { days, from, to } = sel
  const { data, isPending, isError, error } = useQuery(DeliveryService.method.listUpcoming, {
    from,
    to,
    limit: 500,
  })

  const groups = useMemo(() => {
    const map = new Map<string, UpcomingSend[]>()
    for (const u of data?.upcoming ?? []) {
      const d = toDate(u.at)
      if (!d) continue
      const key = format(d, 'yyyy-MM-dd', timeZone ? { in: tzIn(timeZone) } : undefined)
      const arr = map.get(key) ?? []
      arr.push(u)
      map.set(key, arr)
    }
    return [...map.entries()].map(([key, items]) => ({
      key,
      label: format(
        toDate(items[0]!.at)!,
        'EEE d MMM',
        timeZone ? { in: tzIn(timeZone) } : undefined,
      ),
      items,
    }))
  }, [data, timeZone])

  return (
    <div>
      <PageHeader title="Upcoming" description="Scheduled sends in the selected period." />
      <ToggleGroup
        className="mb-4"
        variant="outline"
        value={[String(days)]}
        onValueChange={(v) => v[0] && setSel(makeRange(Number(v[0])))}
      >
        {RANGES.map((r) => (
          <ToggleGroupItem key={r} value={String(r)}>
            {r} days
          </ToggleGroupItem>
        ))}
      </ToggleGroup>
      {isPending ? (
        <Skeleton className="h-48 w-full" />
      ) : isError ? (
        <p className="text-sm text-destructive">{errorMessage(error)}</p>
      ) : groups.length === 0 ? (
        <p className="text-sm text-muted-foreground">Nothing scheduled in the next {days} days.</p>
      ) : (
        <div className="flex flex-col gap-5">
          {groups.map((g) => (
            <section key={g.key}>
              <h2 className="mb-1 border-b pb-1 text-sm font-semibold">{g.label}</h2>
              <ul className="flex flex-col">
                {g.items.map((u, i) => (
                  <li
                    key={`${u.messageId}-${u.targetId}-${i}`}
                    className="flex flex-wrap items-baseline gap-x-2 py-1.5 text-sm"
                  >
                    <span className="w-12 font-mono tabular-nums">
                      {format(
                        toDate(u.at)!,
                        'HH:mm',
                        timeZone ? { in: tzIn(timeZone) } : undefined,
                      )}
                    </span>
                    <span className="text-muted-foreground">·</span>
                    <GroupLabel group={u.groupName} community={u.communityName} />
                    <span className="text-muted-foreground">·</span>
                    <Link
                      to={`/messages/${u.messageId}`}
                      className="underline-offset-2 hover:underline"
                    >
                      {u.messageTitle}
                    </Link>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      )}
    </div>
  )
}
