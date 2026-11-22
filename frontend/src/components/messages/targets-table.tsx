import { useMutation } from '@connectrpc/connect-query'
import { Copy, Plus, Send, Trash2, X } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopySchedulesDialog } from '@/components/messages/copy-schedules-dialog'
import { GroupPicker } from '@/components/messages/group-picker'
import { ScheduleDialog } from '@/components/messages/schedule-dialog'
import { Button } from '@/components/ui/button'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { MessageService, type Schedule, type Target } from '@/gen/wasched/v1/message_pb'
import { errorMessage } from '@/lib/errors'
import { formatDateTime } from '@/lib/format'
import { invalidate } from '@/lib/query'
import { formatRule } from '@/lib/rule'
import { cn } from '@/lib/utils'
import { useAuth } from '@/stores/auth'

function refresh() {
  void invalidate(MessageService.method.getMessage)
  void invalidate(MessageService.method.listMessages)
}

interface ScheduleEditor {
  targetId: string
  schedule?: Schedule
}

export function TargetsTable({ messageId, targets }: { messageId: string; targets: Target[] }) {
  const tz = useAuth((s) => s.user?.timezone)
  const [pickerOpen, setPickerOpen] = useState(false)
  const [editor, setEditor] = useState<ScheduleEditor | null>(null)
  const [copyFrom, setCopyFrom] = useState<Target | null>(null)
  const [sendTarget, setSendTarget] = useState<Target | null>(null)
  const [removeTarget, setRemoveTarget] = useState<Target | null>(null)

  const delSchedule = useMutation(MessageService.method.deleteSchedule, {
    onSuccess: refresh,
    onError: (e) => toast.error(errorMessage(e)),
  })
  const sendNow = useMutation(MessageService.method.sendNow, {
    onSuccess: (res) => {
      toast.success(`Queued ${res.count} send${res.count === 1 ? '' : 's'}`)
      void invalidate(MessageService.method.getMessage)
    },
    onError: (e) => toast.error('Could not send', { description: errorMessage(e) }),
    onSettled: () => setSendTarget(null),
  })
  const remove = useMutation(MessageService.method.removeTarget, {
    onSuccess: refresh,
    onError: (e) => toast.error(errorMessage(e)),
    onSettled: () => setRemoveTarget(null),
  })

  const existing = new Set(targets.map((t) => t.group?.jid ?? ''))

  return (
    <section className="flex flex-col gap-3">
      <div className="flex items-center justify-between">
        <h2 className="text-lg font-semibold">Targets</h2>
        <Button onClick={() => setPickerOpen(true)}>
          <Plus /> Add groups
        </Button>
      </div>

      {targets.length === 0 ? (
        <p className="text-sm text-muted-foreground">No target groups yet.</p>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Group</TableHead>
              <TableHead>Schedules</TableHead>
              <TableHead />
            </TableRow>
          </TableHeader>
          <TableBody>
            {targets.map((t) => (
              <TableRow key={t.id}>
                <TableCell className="align-top">
                  <div className="font-medium">
                    {t.group?.name}
                    {t.group?.communityName && (
                      <span className="font-normal text-muted-foreground">
                        {' '}
                        · {t.group.communityName}
                      </span>
                    )}
                  </div>
                  <div className="text-xs text-muted-foreground">
                    {t.group?.participantCount} participants
                  </div>
                </TableCell>
                <TableCell className="whitespace-normal">
                  <div className="flex flex-wrap items-center gap-1.5">
                    {t.schedules.map((s) => (
                      <span
                        key={s.id}
                        className={cn(
                          'inline-flex items-center rounded-full border bg-secondary text-xs text-secondary-foreground',
                          !s.enabled && 'opacity-50',
                        )}
                      >
                        <Tooltip>
                          <TooltipTrigger
                            render={
                              <button
                                type="button"
                                className="rounded-l-full py-1 pr-1 pl-2.5 hover:underline"
                                onClick={() => setEditor({ targetId: t.id, schedule: s })}
                              />
                            }
                          >
                            {s.rule ? formatRule(s.rule, tz) : 'Schedule'}
                            {!s.enabled && ' (off)'}
                          </TooltipTrigger>
                          <TooltipContent>
                            {s.nextRunAt
                              ? `Next: ${formatDateTime(s.nextRunAt, tz)}`
                              : 'No upcoming run'}
                          </TooltipContent>
                        </Tooltip>
                        <button
                          type="button"
                          aria-label="Delete schedule"
                          className="rounded-r-full p-1 pr-1.5 text-muted-foreground hover:text-destructive"
                          onClick={() => delSchedule.mutate({ scheduleId: s.id })}
                        >
                          <X className="size-3" />
                        </button>
                      </span>
                    ))}
                    <Button
                      size="xs"
                      variant="outline"
                      onClick={() => setEditor({ targetId: t.id })}
                    >
                      <Plus /> schedule
                    </Button>
                  </div>
                </TableCell>
                <TableCell className="text-right whitespace-nowrap">
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={t.schedules.length === 0 || targets.length < 2}
                    onClick={() => setCopyFrom(t)}
                  >
                    <Copy /> Copy schedules to…
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => setSendTarget(t)}>
                    <Send /> Send now
                  </Button>
                  <Button
                    size="icon"
                    variant="ghost"
                    aria-label={`Remove ${t.group?.name ?? 'target'}`}
                    onClick={() => setRemoveTarget(t)}
                  >
                    <Trash2 />
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}

      <GroupPicker
        open={pickerOpen}
        onOpenChange={setPickerOpen}
        messageId={messageId}
        existingJids={existing}
      />
      <ScheduleDialog
        open={editor !== null}
        onOpenChange={(o) => !o && setEditor(null)}
        targetId={editor?.targetId ?? ''}
        schedule={editor?.schedule}
      />
      <CopySchedulesDialog from={copyFrom} targets={targets} onClose={() => setCopyFrom(null)} />
      <ConfirmDialog
        open={sendTarget !== null}
        onOpenChange={(o) => !o && setSendTarget(null)}
        title="Send now?"
        description={`The message will be sent immediately to ${sendTarget?.group?.name ?? 'this group'}.`}
        confirmLabel="Send now"
        onConfirm={() => sendTarget && sendNow.mutate({ targetIds: [sendTarget.id] })}
      />
      <ConfirmDialog
        open={removeTarget !== null}
        onOpenChange={(o) => !o && setRemoveTarget(null)}
        title="Remove target?"
        description={`${removeTarget?.group?.name ?? 'This group'} and its schedules will be removed from this message.`}
        confirmLabel="Remove"
        destructive
        onConfirm={() => removeTarget && remove.mutate({ targetId: removeTarget.id })}
      />
    </section>
  )
}
