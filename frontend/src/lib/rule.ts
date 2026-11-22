import { create } from '@bufbuild/protobuf'
import { timestampDate, timestampFromDate } from '@bufbuild/protobuf/wkt'
import { TZDate } from '@date-fns/tz'
import { format } from 'date-fns'
import { DateSchema, type Date as PbDate } from '@/gen/google/type/date_pb'
import {
  LocalTimeSchema,
  ScheduleKind,
  ScheduleRuleSchema,
  type LocalTime,
  type ScheduleRule,
} from '@/gen/wasched/v1/common_pb'

export const MAX_TIMES = 24
export const WEEKDAY_LABELS = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'] as const

const DATE_RE = /^(\d{4})-(\d{2})-(\d{2})$/

/** Editable representation of a rule, shared by the schedule dialog. */
export interface RuleForm {
  kind: ScheduleKind
  timezone: string
  /** yyyy-MM-dd or '' */
  onceDate: string
  /** HH:mm */
  onceTime: string
  /** sorted, deduped HH:mm */
  times: string[]
  weekdays: number[]
  monthDays: number[]
  /** yyyy-MM-dd or '' */
  startsOn: string
  endsOn: string
}

export function parseTime(s: string): LocalTime | null {
  const m = /^(\d{1,2}):(\d{2})$/.exec(s.trim())
  if (!m) return null
  const hour = Number(m[1])
  const minute = Number(m[2])
  if (hour > 23 || minute > 59) return null
  return create(LocalTimeSchema, { hour, minute })
}

export function pad2(n: number): string {
  return String(n).padStart(2, '0')
}

export function timeString(t: { hour: number; minute: number }): string {
  return `${pad2(t.hour)}:${pad2(t.minute)}`
}

/** Returns a new sorted, deduped list with `s` added (unchanged when invalid or full). */
export function addTime(times: string[], s: string): string[] {
  const t = parseTime(s)
  if (!t) return times
  const norm = timeString(t)
  if (times.includes(norm) || times.length >= MAX_TIMES) return times
  return [...times, norm].sort()
}

export function toggleNumber(list: number[], n: number, sort: (a: number, b: number) => number) {
  return (list.includes(n) ? list.filter((x) => x !== n) : [...list, n]).sort(sort)
}

/** Month days sort 1..31 with -1 (last) at the end. */
export function monthDaySort(a: number, b: number): number {
  const ka = a === -1 ? 99 : a
  const kb = b === -1 ? 99 : b
  return ka - kb
}

export function emptyRuleForm(timezone: string): RuleForm {
  return {
    kind: ScheduleKind.ONCE,
    timezone,
    onceDate: '',
    onceTime: '09:00',
    times: [],
    weekdays: [],
    monthDays: [],
    startsOn: '',
    endsOn: '',
  }
}

function pbDateToString(d: PbDate | undefined): string {
  if (!d || !d.year) return ''
  return `${String(d.year).padStart(4, '0')}-${pad2(d.month)}-${pad2(d.day)}`
}

function stringToPbDate(s: string): PbDate | undefined {
  const m = DATE_RE.exec(s)
  if (!m) return undefined
  return create(DateSchema, { year: Number(m[1]), month: Number(m[2]), day: Number(m[3]) })
}

export function ruleToForm(rule: ScheduleRule): RuleForm {
  const base = emptyRuleForm(rule.timezone)
  base.kind = rule.kind
  base.startsOn = pbDateToString(rule.startsOn)
  base.endsOn = pbDateToString(rule.endsOn)
  if (rule.kind === ScheduleKind.ONCE && rule.onceAt) {
    const d = new TZDate(timestampDate(rule.onceAt), rule.timezone)
    base.onceDate = format(d, 'yyyy-MM-dd')
    base.onceTime = format(d, 'HH:mm')
  } else {
    base.times = rule.times.map(timeString).sort()
    base.weekdays = [...rule.weekdays].sort((a, b) => a - b)
    base.monthDays = [...rule.monthDays].sort(monthDaySort)
  }
  return base
}

/** Validation message for a form, or null when it can be converted to a rule. */
export function validateRuleForm(f: RuleForm): string | null {
  if (!f.timezone) return 'Choose a timezone'
  if (f.kind === ScheduleKind.ONCE) {
    if (!DATE_RE.test(f.onceDate)) return 'Choose a date'
    if (!parseTime(f.onceTime)) return 'Enter a valid time'
    return null
  }
  if (f.times.length === 0) return 'Add at least one time'
  if (f.times.length > MAX_TIMES) return `At most ${MAX_TIMES} times`
  if (f.kind === ScheduleKind.WEEKLY && f.weekdays.length === 0)
    return 'Choose at least one weekday'
  if (f.kind === ScheduleKind.MONTHLY && f.monthDays.length === 0) return 'Choose at least one day'
  if (f.startsOn && f.endsOn && f.endsOn < f.startsOn) return 'End date is before start date'
  return null
}

export function formToRule(f: RuleForm): ScheduleRule | null {
  if (validateRuleForm(f) !== null) return null
  if (f.kind === ScheduleKind.ONCE) {
    const m = DATE_RE.exec(f.onceDate)!
    const t = parseTime(f.onceTime)!
    const at = new TZDate(
      Number(m[1]),
      Number(m[2]) - 1,
      Number(m[3]),
      t.hour,
      t.minute,
      0,
      f.timezone,
    )
    return create(ScheduleRuleSchema, {
      kind: ScheduleKind.ONCE,
      timezone: f.timezone,
      onceAt: timestampFromDate(new Date(at.getTime())),
    })
  }
  return create(ScheduleRuleSchema, {
    kind: f.kind,
    timezone: f.timezone,
    times: f.times.map((s) => parseTime(s)!),
    weekdays: f.kind === ScheduleKind.WEEKLY ? f.weekdays : [],
    monthDays: f.kind === ScheduleKind.MONTHLY ? f.monthDays : [],
    startsOn: stringToPbDate(f.startsOn),
    endsOn: stringToPbDate(f.endsOn),
  })
}

function tzAbbr(timeZone: string, at: Date): string {
  try {
    const part = new Intl.DateTimeFormat('en-GB', { timeZone, timeZoneName: 'short' })
      .formatToParts(at)
      .find((p) => p.type === 'timeZoneName')
    return part?.value ?? timeZone
  } catch {
    return timeZone
  }
}

function dayLabel(d: PbDate, pattern: string): string {
  return format(new Date(d.year, d.month - 1, d.day), pattern)
}

/**
 * Human summary of a rule. When `userTz` is given and differs from the rule's
 * timezone, a timezone abbreviation is appended.
 */
export function formatRule(rule: ScheduleRule, userTz?: string, now: Date = new Date()): string {
  const times = [...rule.times]
    .sort((a, b) => a.hour - b.hour || a.minute - b.minute)
    .map(timeString)
    .join(', ')
  let at = now
  let out: string
  switch (rule.kind) {
    case ScheduleKind.ONCE: {
      if (rule.onceAt) {
        at = timestampDate(rule.onceAt)
        out = `Once · ${format(new TZDate(at, rule.timezone), 'd MMM yyyy HH:mm')}`
      } else {
        out = 'Once'
      }
      break
    }
    case ScheduleKind.DAILY:
      out = `Daily · ${times}`
      break
    case ScheduleKind.WEEKLY: {
      const days = [...rule.weekdays]
        .sort((a, b) => a - b)
        .map((d) => WEEKDAY_LABELS[d - 1] ?? String(d))
        .join(', ')
      out = `${days} · ${times}`
      break
    }
    case ScheduleKind.MONTHLY: {
      const days = [...rule.monthDays]
        .sort(monthDaySort)
        .map((d) => (d === -1 ? 'last' : String(d)))
        .join(', ')
      out = `Day ${days} · ${times}`
      break
    }
    default:
      out = 'Unknown schedule'
  }
  if (rule.kind !== ScheduleKind.ONCE) {
    if (rule.startsOn?.year) out += ` · from ${dayLabel(rule.startsOn, 'd MMM')}`
    if (rule.endsOn?.year) out += ` until ${dayLabel(rule.endsOn, 'd MMM')}`
  }
  if (userTz && rule.timezone && rule.timezone !== userTz) out += ` · ${tzAbbr(rule.timezone, at)}`
  return out
}
