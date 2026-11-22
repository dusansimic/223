import { useMutation, useQuery } from '@connectrpc/connect-query'
import { timestampDate } from '@bufbuild/protobuf/wkt'
import { TZDate } from '@date-fns/tz'
import { skipToken } from '@tanstack/react-query'
import { format, parse } from 'date-fns'
import { CalendarIcon, X } from 'lucide-react'
import { useMemo, useState } from 'react'
import { toast } from 'sonner'
import { TimezoneCombobox } from '@/components/timezone-combobox'
import { Button } from '@/components/ui/button'
import { Calendar } from '@/components/ui/calendar'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { ScheduleKind } from '@/gen/wasched/v1/common_pb'
import { MessageService, type Schedule } from '@/gen/wasched/v1/message_pb'
import { useDebouncedValue } from '@/hooks/use-debounced-value'
import { errorMessage } from '@/lib/errors'
import { invalidate } from '@/lib/query'
import {
  MAX_TIMES,
  WEEKDAY_LABELS,
  addTime,
  emptyRuleForm,
  formToRule,
  monthDaySort,
  ruleToForm,
  validateRuleForm,
  type RuleForm,
} from '@/lib/rule'
import { useAuth } from '@/stores/auth'

const REF_DATE = new Date(2000, 0, 1)

const KIND_TABS: { kind: ScheduleKind; label: string }[] = [
  { kind: ScheduleKind.ONCE, label: 'Once' },
  { kind: ScheduleKind.DAILY, label: 'Daily' },
  { kind: ScheduleKind.WEEKLY, label: 'Weekly' },
  { kind: ScheduleKind.MONTHLY, label: 'Monthly' },
]

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  targetId: string
  /** When set the dialog edits this schedule, otherwise it creates one. */
  schedule?: Schedule
}

export function ScheduleDialog({ open, onOpenChange, targetId, schedule }: Props) {
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-xl">
        <ScheduleBody
          key={schedule?.id ?? 'new'}
          targetId={targetId}
          schedule={schedule}
          onDone={() => onOpenChange(false)}
        />
      </DialogContent>
    </Dialog>
  )
}

function ScheduleBody({
  targetId,
  schedule,
  onDone,
}: {
  targetId: string
  schedule?: Schedule
  onDone: () => void
}) {
  const userTz = useAuth((s) => s.user?.timezone) || 'UTC'
  const [form, setForm] = useState<RuleForm>(() =>
    schedule?.rule ? ruleToForm(schedule.rule) : emptyRuleForm(userTz),
  )
  const [enabled, setEnabled] = useState(schedule?.enabled ?? true)
  const patch = (p: Partial<RuleForm>) => setForm((f) => ({ ...f, ...p }))

  const error = validateRuleForm(form)
  const debounced = useDebouncedValue(form, 300)
  const previewRule = useMemo(() => formToRule(debounced), [debounced])
  const preview = useQuery(
    MessageService.method.previewOccurrences,
    previewRule ? { rule: previewRule, count: 5 } : skipToken,
  )

  const onSuccess = () => {
    toast.success(schedule ? 'Schedule updated' : 'Schedule added')
    void invalidate(MessageService.method.getMessage)
    void invalidate(MessageService.method.listMessages)
    onDone()
  }
  const create = useMutation(MessageService.method.createSchedule, {
    onSuccess,
    onError: (e) => toast.error(errorMessage(e)),
  })
  const update = useMutation(MessageService.method.updateSchedule, {
    onSuccess,
    onError: (e) => toast.error(errorMessage(e)),
  })
  const saving = create.isPending || update.isPending

  const save = () => {
    const rule = formToRule(form)
    if (!rule) return
    if (schedule) update.mutate({ scheduleId: schedule.id, rule, enabled })
    else create.mutate({ targetId, rule })
  }

  const recurring = form.kind !== ScheduleKind.ONCE

  return (
    <>
      <DialogHeader>
        <DialogTitle>{schedule ? 'Edit schedule' : 'Add schedule'}</DialogTitle>
        <DialogDescription>Choose when this message is sent to the group.</DialogDescription>
      </DialogHeader>

      <Tabs
        value={String(form.kind)}
        onValueChange={(v) => patch({ kind: Number(v) as ScheduleKind })}
      >
        <TabsList>
          {KIND_TABS.map((t) => (
            <TabsTrigger key={t.kind} value={String(t.kind)}>
              {t.label}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>

      {!recurring ? (
        <div className="flex flex-wrap items-end gap-3">
          <div className="flex flex-col gap-2">
            <Label>Date</Label>
            <DatePicker value={form.onceDate} onChange={(v) => patch({ onceDate: v })} />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="sd-once-time">Time</Label>
            <Input
              id="sd-once-time"
              type="time"
              className="w-32"
              value={form.onceTime}
              onChange={(e) => patch({ onceTime: e.target.value })}
            />
          </div>
        </div>
      ) : (
        <div className="flex flex-col gap-4">
          <TimesInput times={form.times} onChange={(times) => patch({ times })} />

          {form.kind === ScheduleKind.WEEKLY && (
            <div className="flex flex-col gap-2">
              <Label>Weekdays</Label>
              <ToggleGroup
                multiple
                variant="outline"
                spacing={1}
                value={form.weekdays.map(String)}
                onValueChange={(v) => patch({ weekdays: v.map(Number).sort((a, b) => a - b) })}
              >
                {WEEKDAY_LABELS.map((label, i) => (
                  <ToggleGroupItem key={label} value={String(i + 1)} aria-label={label}>
                    {label}
                  </ToggleGroupItem>
                ))}
              </ToggleGroup>
            </div>
          )}

          {form.kind === ScheduleKind.MONTHLY && (
            <div className="flex flex-col gap-2">
              <Label>Days of month</Label>
              <ToggleGroup
                multiple
                variant="outline"
                spacing={1}
                className="grid w-full grid-cols-7"
                value={form.monthDays.map(String)}
                onValueChange={(v) => patch({ monthDays: v.map(Number).sort(monthDaySort) })}
              >
                {Array.from({ length: 31 }, (_, i) => i + 1).map((d) => (
                  <ToggleGroupItem key={d} value={String(d)} className="w-full min-w-0 px-0">
                    {d}
                  </ToggleGroupItem>
                ))}
                <ToggleGroupItem value="-1" className="col-span-3 w-full">
                  Last day
                </ToggleGroupItem>
              </ToggleGroup>
              <p className="text-xs text-muted-foreground">
                Days missing in a month are skipped — use Last day for month end.
              </p>
            </div>
          )}

          <div className="flex flex-wrap gap-4">
            <div className="flex flex-col gap-2">
              <Label>Starts on (optional)</Label>
              <DatePicker
                value={form.startsOn}
                onChange={(v) => patch({ startsOn: v })}
                clearable
              />
            </div>
            <div className="flex flex-col gap-2">
              <Label>Ends on (optional)</Label>
              <DatePicker value={form.endsOn} onChange={(v) => patch({ endsOn: v })} clearable />
            </div>
          </div>
        </div>
      )}

      <div className="flex flex-col gap-2">
        <Label htmlFor="sd-tz">Timezone</Label>
        <TimezoneCombobox
          id="sd-tz"
          value={form.timezone}
          onChange={(timezone) => patch({ timezone })}
        />
      </div>

      {schedule && (
        <div className="flex items-center gap-2">
          <Switch id="sd-enabled" checked={enabled} onCheckedChange={setEnabled} />
          <Label htmlFor="sd-enabled">Enabled</Label>
        </div>
      )}

      <div className="rounded-lg border p-3 text-sm">
        <p className="mb-1 font-medium">Next runs</p>
        {error ? (
          <p className="text-muted-foreground">{error}</p>
        ) : preview.isError ? (
          <p className="text-destructive">{errorMessage(preview.error)}</p>
        ) : preview.isPending || debounced !== form ? (
          <p className="text-muted-foreground">Calculating…</p>
        ) : preview.data.occurrences.length === 0 ? (
          <p className="text-muted-foreground">No upcoming runs.</p>
        ) : (
          <ul className="flex flex-col gap-0.5 tabular-nums">
            {preview.data.occurrences.map((ts, i) => (
              <li key={i}>
                {format(new TZDate(timestampDate(ts), form.timezone), 'EEE d MMM yyyy, HH:mm')}
              </li>
            ))}
          </ul>
        )}
      </div>

      <DialogFooter>
        <Button variant="outline" onClick={onDone}>
          Cancel
        </Button>
        <Button disabled={error !== null || saving} onClick={save}>
          Save
        </Button>
      </DialogFooter>
    </>
  )
}

function TimesInput({ times, onChange }: { times: string[]; onChange: (t: string[]) => void }) {
  const [draft, setDraft] = useState('09:00')
  const add = () => {
    onChange(addTime(times, draft))
  }
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor="sd-time-input">Times</Label>
      <div className="flex items-center gap-2">
        <Input
          id="sd-time-input"
          type="time"
          className="w-32"
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault()
              add()
            }
          }}
        />
        <Button type="button" variant="outline" onClick={add} disabled={times.length >= MAX_TIMES}>
          Add time
        </Button>
      </div>
      {times.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {times.map((t) => (
            <span
              key={t}
              className="inline-flex items-center gap-1 rounded-full border bg-secondary py-0.5 pr-1 pl-2.5 text-xs tabular-nums"
            >
              {t}
              <button
                type="button"
                aria-label={`Remove ${t}`}
                className="text-muted-foreground hover:text-destructive"
                onClick={() => onChange(times.filter((x) => x !== t))}
              >
                <X className="size-3" />
              </button>
            </span>
          ))}
        </div>
      )}
    </div>
  )
}

function DatePicker({
  value,
  onChange,
  clearable,
}: {
  value: string
  onChange: (v: string) => void
  clearable?: boolean
}) {
  const [open, setOpen] = useState(false)
  const date = value ? parse(value, 'yyyy-MM-dd', REF_DATE) : undefined
  return (
    <div className="flex items-center gap-1">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger
          render={<Button variant="outline" className="w-40 justify-start font-normal" />}
        >
          <CalendarIcon />
          {date ? format(date, 'd MMM yyyy') : 'Pick a date'}
        </PopoverTrigger>
        <PopoverContent className="w-auto p-0" align="start">
          <Calendar
            mode="single"
            selected={date}
            defaultMonth={date}
            onSelect={(d) => {
              onChange(d ? format(d, 'yyyy-MM-dd') : '')
              setOpen(false)
            }}
          />
        </PopoverContent>
      </Popover>
      {clearable && value && (
        <Button variant="ghost" size="icon" aria-label="Clear date" onClick={() => onChange('')}>
          <X />
        </Button>
      )}
    </div>
  )
}
