import { create } from '@bufbuild/protobuf'
import { expect, test } from 'vitest'
import { DateSchema } from '@/gen/google/type/date_pb'
import { LocalTimeSchema, ScheduleKind, ScheduleRuleSchema } from '@/gen/wasched/v1/common_pb'
import {
  addTime,
  emptyRuleForm,
  formatRule,
  formToRule,
  parseTime,
  ruleToForm,
  validateRuleForm,
} from '@/lib/rule'

const lt = (hour: number, minute: number) => create(LocalTimeSchema, { hour, minute })
const day = (year: number, month: number, d: number) => create(DateSchema, { year, month, day: d })

test('formatRule once', () => {
  const form = { ...emptyRuleForm('Europe/Belgrade'), onceDate: '2026-12-03', onceTime: '14:00' }
  const rule = formToRule(form)!
  expect(formatRule(rule, 'Europe/Belgrade')).toBe('Once · 3 Dec 2026 14:00')
})

test('formatRule daily / weekly / monthly', () => {
  const base = { timezone: 'UTC', times: [lt(18, 30), lt(9, 0)] }
  expect(formatRule(create(ScheduleRuleSchema, { ...base, kind: ScheduleKind.DAILY }), 'UTC')).toBe(
    'Daily · 09:00, 18:30',
  )
  expect(
    formatRule(
      create(ScheduleRuleSchema, {
        kind: ScheduleKind.WEEKLY,
        timezone: 'UTC',
        times: [lt(9, 0)],
        weekdays: [4, 1],
      }),
      'UTC',
    ),
  ).toBe('Mon, Thu · 09:00')
  expect(
    formatRule(
      create(ScheduleRuleSchema, {
        kind: ScheduleKind.MONTHLY,
        timezone: 'UTC',
        times: [lt(18, 30)],
        monthDays: [-1, 15, 1],
      }),
      'UTC',
    ),
  ).toBe('Day 1, 15, last · 18:30')
})

test('formatRule window and timezone suffix', () => {
  const rule = create(ScheduleRuleSchema, {
    kind: ScheduleKind.DAILY,
    timezone: 'Asia/Tokyo',
    times: [lt(9, 0)],
    startsOn: day(2026, 12, 1),
    endsOn: day(2027, 1, 31),
  })
  const s = formatRule(rule, 'UTC', new Date('2026-06-01T00:00:00Z'))
  expect(s).toMatch(/^Daily · 09:00 · from 1 Dec until 31 Jan · /)
  expect(s).toContain('GMT+9')
})

test('parseTime and addTime', () => {
  expect(parseTime('9:05')).toMatchObject({ hour: 9, minute: 5 })
  expect(parseTime('24:00')).toBeNull()
  expect(parseTime('ab')).toBeNull()
  let t: string[] = []
  t = addTime(t, '18:30')
  t = addTime(t, '09:00')
  t = addTime(t, '9:00')
  expect(t).toEqual(['09:00', '18:30'])
  let full: string[] = []
  for (let i = 0; i < 30; i++)
    full = addTime(full, `${String(i % 24).padStart(2, '0')}:${i < 24 ? '00' : '15'}`)
  expect(full).toHaveLength(24)
})

test('validateRuleForm', () => {
  const f = emptyRuleForm('UTC')
  expect(validateRuleForm(f)).toBe('Choose a date')
  expect(validateRuleForm({ ...f, onceDate: '2026-12-03' })).toBeNull()
  const w = { ...f, kind: ScheduleKind.WEEKLY, times: ['09:00'] }
  expect(validateRuleForm(w)).toBe('Choose at least one weekday')
  expect(validateRuleForm({ ...w, weekdays: [1] })).toBeNull()
  expect(
    validateRuleForm({ ...w, weekdays: [1], startsOn: '2026-02-01', endsOn: '2026-01-01' }),
  ).toMatch(/End date/)
  expect(validateRuleForm({ ...f, kind: ScheduleKind.MONTHLY, times: [] })).toBe(
    'Add at least one time',
  )
  expect(validateRuleForm({ ...f, onceDate: '2026-12-03', timezone: '' })).toBe('Choose a timezone')
})

test('form <-> rule round trip', () => {
  const form = {
    ...emptyRuleForm('Europe/Belgrade'),
    kind: ScheduleKind.MONTHLY,
    times: ['09:00', '18:30'],
    monthDays: [1, 15, -1],
    startsOn: '2026-12-01',
  }
  const rule = formToRule(form)!
  expect(ruleToForm(rule)).toEqual(form)
  const once = { ...emptyRuleForm('Asia/Tokyo'), onceDate: '2026-12-03', onceTime: '14:00' }
  expect(ruleToForm(formToRule(once)!)).toEqual(once)
})
