package recur

import (
	"fmt"
	"slices"
	"sort"
	"time"
)

// Kind is the recurrence kind of a Rule.
type Kind int

// Recurrence kinds.
const (
	KindOnce Kind = iota + 1
	KindDaily
	KindWeekly
	KindMonthly
)

// LastDay in Rule.MonthDays selects the last day of each month.
const LastDay = -1

// Limits enforced by Validate.
const (
	MaxTimes     = 24
	MaxMonthDays = 31
	maxWalkDays  = 1500
)

// String returns the lowercase kind name.
func (k Kind) String() string {
	switch k {
	case KindOnce:
		return "once"
	case KindDaily:
		return "daily"
	case KindWeekly:
		return "weekly"
	case KindMonthly:
		return "monthly"
	default:
		return fmt.Sprintf("kind(%d)", int(k))
	}
}

// LocalTime is a wall-clock time of day.
type LocalTime struct{ Hour, Minute int }

func (l LocalTime) minutes() int { return l.Hour*60 + l.Minute }

// String formats as HH:MM.
func (l LocalTime) String() string { return fmt.Sprintf("%02d:%02d", l.Hour, l.Minute) }

// Date is a civil (calendar) date without time zone.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// DateOf returns the civil date of t in t's own location.
func DateOf(t time.Time) Date {
	y, m, d := t.Date()
	return Date{y, m, d}
}

func (d Date) key() int { return (d.Year*12+int(d.Month))*32 + d.Day }

// Before reports whether d is earlier than o.
func (d Date) Before(o Date) bool { return d.key() < o.key() }

// After reports whether d is later than o.
func (d Date) After(o Date) bool { return d.key() > o.key() }

// In returns midnight of d in loc.
func (d Date) In(loc *time.Location) time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc)
}

// AddDays returns d shifted by n days (may be negative).
func (d Date) AddDays(n int) Date {
	return DateOf(time.Date(d.Year, d.Month, d.Day+n, 0, 0, 0, 0, time.UTC))
}

// String formats as YYYY-MM-DD.
func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, int(d.Month), d.Day) }

// valid reports whether d is a real calendar date.
func (d Date) valid() bool {
	return d.Month >= time.January && d.Month <= time.December && d.Day >= 1 &&
		d.Day <= daysIn(d.Year, d.Month)
}

func daysIn(y int, m time.Month) int {
	return time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// Rule describes when a message fires.
type Rule struct {
	Kind      Kind
	Loc       *time.Location
	OnceAt    time.Time
	Times     []LocalTime
	Weekdays  []time.Weekday
	MonthDays []int // 1..31 or LastDay
	StartsOn  *Date // inclusive, in Loc
	EndsOn    *Date // inclusive, in Loc
}

// ValidationError describes an invalid Rule field.
type ValidationError struct {
	Field string
	Msg   string
}

func (e *ValidationError) Error() string { return e.Field + ": " + e.Msg }

func verr(field, format string, a ...any) error {
	return &ValidationError{Field: field, Msg: fmt.Sprintf(format, a...)}
}

// ISOWeekday maps a time.Weekday to ISO 8601 numbering (Mon=1 .. Sun=7).
func ISOWeekday(w time.Weekday) int {
	if w == time.Sunday {
		return 7
	}
	return int(w)
}

// WeekdayFromISO maps ISO 8601 numbering (1..7) to a time.Weekday.
func WeekdayFromISO(i int) (time.Weekday, error) {
	if i < 1 || i > 7 {
		return 0, fmt.Errorf("iso weekday %d out of range 1..7", i)
	}
	return time.Weekday(i % 7), nil
}

// Normalize returns a copy with Times, Weekdays and MonthDays sorted and deduped.
// MonthDays sort ascending with LastDay placed last.
func (r Rule) Normalize() Rule {
	r.Times = slices.Clone(r.Times)
	sort.Slice(r.Times, func(i, j int) bool { return r.Times[i].minutes() < r.Times[j].minutes() })
	r.Times = slices.Compact(r.Times)

	r.Weekdays = slices.Clone(r.Weekdays)
	slices.Sort(r.Weekdays)
	r.Weekdays = slices.Compact(r.Weekdays)

	r.MonthDays = slices.Clone(r.MonthDays)
	slices.SortFunc(r.MonthDays, func(a, b int) int { return monthDayOrder(a) - monthDayOrder(b) })
	r.MonthDays = slices.Compact(r.MonthDays)
	return r
}

func monthDayOrder(d int) int {
	if d == LastDay {
		return 100
	}
	return d
}

// Validate checks the rule. now is used to reject one-off times in the past.
func (r Rule) Validate(now time.Time) error {
	if r.Loc == nil {
		return verr("loc", "time zone is required")
	}
	if r.StartsOn != nil && !r.StartsOn.valid() {
		return verr("starts_on", "invalid date %s", r.StartsOn)
	}
	if r.EndsOn != nil && !r.EndsOn.valid() {
		return verr("ends_on", "invalid date %s", r.EndsOn)
	}
	if r.StartsOn != nil && r.EndsOn != nil && r.EndsOn.Before(*r.StartsOn) {
		return verr("ends_on", "must not be before starts_on")
	}
	switch r.Kind {
	case KindOnce:
		return r.validateOnce(now)
	case KindDaily, KindWeekly, KindMonthly:
		return r.validateRecurring()
	default:
		return verr("kind", "unknown kind %d", int(r.Kind))
	}
}

func (r Rule) validateOnce(now time.Time) error {
	if r.OnceAt.IsZero() {
		return verr("once_at", "required for a one-off rule")
	}
	if !r.OnceAt.After(now) {
		return verr("once_at", "must be in the future")
	}
	if len(r.Times) > 0 || len(r.Weekdays) > 0 || len(r.MonthDays) > 0 {
		return verr("kind", "one-off rule must not have times, weekdays or month days")
	}
	return nil
}

func (r Rule) validateRecurring() error {
	if !r.OnceAt.IsZero() {
		return verr("once_at", "only allowed for a one-off rule")
	}
	if len(r.Times) == 0 {
		return verr("times", "at least one time is required")
	}
	if len(r.Times) > MaxTimes {
		return verr("times", "at most %d times allowed", MaxTimes)
	}
	for _, t := range r.Times {
		if t.Hour < 0 || t.Hour > 23 {
			return verr("times", "hour %d out of range 0..23", t.Hour)
		}
		if t.Minute < 0 || t.Minute > 59 {
			return verr("times", "minute %d out of range 0..59", t.Minute)
		}
	}
	switch r.Kind {
	case KindDaily:
		if len(r.Weekdays) > 0 || len(r.MonthDays) > 0 {
			return verr("kind", "daily rule must not have weekdays or month days")
		}
	case KindWeekly:
		if len(r.MonthDays) > 0 {
			return verr("month_days", "not allowed for a weekly rule")
		}
		if len(r.Weekdays) == 0 {
			return verr("weekdays", "at least one weekday is required")
		}
		for _, w := range r.Weekdays {
			if w < time.Sunday || w > time.Saturday {
				return verr("weekdays", "invalid weekday %d", int(w))
			}
		}
	case KindMonthly:
		if len(r.Weekdays) > 0 {
			return verr("weekdays", "not allowed for a monthly rule")
		}
		if len(r.MonthDays) == 0 {
			return verr("month_days", "at least one month day is required")
		}
		if len(r.MonthDays) > MaxMonthDays {
			return verr("month_days", "at most %d month days allowed", MaxMonthDays)
		}
		for _, d := range r.MonthDays {
			if d != LastDay && (d < 1 || d > 31) {
				return verr("month_days", "day %d must be -1 (last) or 1..31", d)
			}
		}
	}
	return nil
}

// Next returns the first occurrence strictly after the given instant.
// The rule is expected to be valid; an invalid rule yields false.
func (r Rule) Next(after time.Time) (time.Time, bool) {
	if r.Loc == nil {
		return time.Time{}, false
	}
	if r.Kind == KindOnce {
		if !r.OnceAt.IsZero() && r.OnceAt.After(after) {
			return r.OnceAt, true
		}
		return time.Time{}, false
	}
	if len(r.Times) == 0 {
		return time.Time{}, false
	}
	r = r.Normalize()
	day := DateOf(after.In(r.Loc))
	if r.StartsOn != nil && day.Before(*r.StartsOn) {
		day = *r.StartsOn
	}
	for i := 0; i < maxWalkDays; i, day = i+1, day.AddDays(1) {
		if r.EndsOn != nil && day.After(*r.EndsOn) {
			return time.Time{}, false
		}
		if !r.matches(day) {
			continue
		}
		cands := make([]time.Time, 0, len(r.Times))
		for _, lt := range r.Times {
			cands = append(cands, wallTime(day, lt, r.Loc))
		}
		// DST gap normalization can reorder or duplicate entries.
		slices.SortFunc(cands, func(a, b time.Time) int { return a.Compare(b) })
		for _, c := range cands {
			if c.After(after) {
				return c, true
			}
		}
	}
	return time.Time{}, false
}

func (r Rule) matches(d Date) bool {
	switch r.Kind {
	case KindDaily:
		return true
	case KindWeekly:
		wd := time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC).Weekday()
		return slices.Contains(r.Weekdays, wd)
	case KindMonthly:
		last := daysIn(d.Year, d.Month)
		for _, md := range r.MonthDays {
			if md == d.Day || (md == LastDay && d.Day == last) {
				return true
			}
		}
	}
	return false
}

// Preview returns up to n upcoming occurrences strictly after the given
// instant, in strictly increasing order.
func (r Rule) Preview(after time.Time, n int) []time.Time {
	out := make([]time.Time, 0, max(n, 0))
	for len(out) < n {
		t, ok := r.Next(after)
		if !ok {
			break
		}
		out = append(out, t)
		after = t
	}
	return out
}

// wallTime builds the instant for a local wall-clock time. If the time falls in
// a DST gap it is moved forward by the gap length, consistently for every zone
// (time.Date alone resolves gaps backward in zones west of UTC).
func wallTime(d Date, lt LocalTime, loc *time.Location) time.Time {
	t := time.Date(d.Year, d.Month, d.Day, lt.Hour, lt.Minute, 0, 0, loc)
	if DateOf(t) == d && t.Hour() == lt.Hour && t.Minute() == lt.Minute {
		return t
	}
	_, before := t.Add(-24 * time.Hour).Zone()
	wall := time.Date(d.Year, d.Month, d.Day, lt.Hour, lt.Minute, 0, 0, time.UTC)
	return wall.Add(-time.Duration(before) * time.Second).In(loc)
}
