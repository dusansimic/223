// Package schedule converts between recur.Rule, its protobuf form and its
// database columns. It is shared by the message and delivery services and the
// planner so every layer interprets a rule identically.
package schedule

import (
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/genproto/googleapis/type/date"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dusansimic/223/backend/internal/db/sqlc"
	wv1 "github.com/dusansimic/223/backend/internal/gen/s223/v1"
	"github.com/dusansimic/223/backend/internal/recur"
)

const (
	microsPerMinute = int64(60 * 1_000_000)
	minutesPerHour  = 60
)

// LoadLocation loads an IANA zone, rejecting "" and "Local".
func LoadLocation(name string) (*time.Location, error) {
	if name == "" || name == "Local" {
		return nil, &recur.ValidationError{Field: "timezone", Msg: "invalid timezone"}
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, &recur.ValidationError{Field: "timezone", Msg: "unknown timezone " + name}
	}
	return loc, nil
}

func kindFromProto(k wv1.ScheduleKind) (recur.Kind, error) {
	switch k {
	case wv1.ScheduleKind_SCHEDULE_KIND_ONCE:
		return recur.KindOnce, nil
	case wv1.ScheduleKind_SCHEDULE_KIND_DAILY:
		return recur.KindDaily, nil
	case wv1.ScheduleKind_SCHEDULE_KIND_WEEKLY:
		return recur.KindWeekly, nil
	case wv1.ScheduleKind_SCHEDULE_KIND_MONTHLY:
		return recur.KindMonthly, nil
	case wv1.ScheduleKind_SCHEDULE_KIND_UNSPECIFIED:
	}
	return 0, &recur.ValidationError{Field: "kind", Msg: "schedule kind is required"}
}

func kindToProto(k recur.Kind) wv1.ScheduleKind {
	switch k {
	case recur.KindOnce:
		return wv1.ScheduleKind_SCHEDULE_KIND_ONCE
	case recur.KindDaily:
		return wv1.ScheduleKind_SCHEDULE_KIND_DAILY
	case recur.KindWeekly:
		return wv1.ScheduleKind_SCHEDULE_KIND_WEEKLY
	case recur.KindMonthly:
		return wv1.ScheduleKind_SCHEDULE_KIND_MONTHLY
	}
	return wv1.ScheduleKind_SCHEDULE_KIND_UNSPECIFIED
}

func kindFromDB(k sqlc.ScheduleKind) (recur.Kind, error) {
	switch k {
	case sqlc.ScheduleKindOnce:
		return recur.KindOnce, nil
	case sqlc.ScheduleKindDaily:
		return recur.KindDaily, nil
	case sqlc.ScheduleKindWeekly:
		return recur.KindWeekly, nil
	case sqlc.ScheduleKindMonthly:
		return recur.KindMonthly, nil
	}
	return 0, fmt.Errorf("unknown schedule kind %q", k)
}

func kindToDB(k recur.Kind) sqlc.ScheduleKind {
	switch k {
	case recur.KindOnce:
		return sqlc.ScheduleKindOnce
	case recur.KindDaily:
		return sqlc.ScheduleKindDaily
	case recur.KindWeekly:
		return sqlc.ScheduleKindWeekly
	case recur.KindMonthly:
		return sqlc.ScheduleKindMonthly
	}
	return ""
}

func dateFromProto(d *date.Date) *recur.Date {
	if d == nil {
		return nil
	}
	return &recur.Date{Year: int(d.GetYear()), Month: time.Month(d.GetMonth()), Day: int(d.GetDay())}
}

func dateToProto(d *recur.Date) *date.Date {
	if d == nil {
		return nil
	}
	return &date.Date{Year: int32(d.Year), Month: int32(d.Month), Day: int32(d.Day)} //nolint:gosec // calendar values are small
}

// FromProto converts a protobuf rule into a normalized recur.Rule. Errors are
// *recur.ValidationError. The result still needs recur.Rule.Validate.
func FromProto(p *wv1.ScheduleRule) (recur.Rule, error) {
	if p == nil {
		return recur.Rule{}, &recur.ValidationError{Field: "rule", Msg: "rule is required"}
	}
	kind, err := kindFromProto(p.GetKind())
	if err != nil {
		return recur.Rule{}, err
	}
	loc, err := LoadLocation(p.GetTimezone())
	if err != nil {
		return recur.Rule{}, err
	}
	r := recur.Rule{
		Kind: kind, Loc: loc,
		StartsOn: dateFromProto(p.GetStartsOn()), EndsOn: dateFromProto(p.GetEndsOn()),
	}
	if p.GetOnceAt() != nil {
		r.OnceAt = p.GetOnceAt().AsTime()
	}
	for _, t := range p.GetTimes() {
		if t.GetHour() < 0 || t.GetHour() > 23 || t.GetMinute() < 0 || t.GetMinute() > 59 {
			return recur.Rule{}, &recur.ValidationError{Field: "times", Msg: "hour must be 0..23 and minute 0..59"}
		}
		r.Times = append(r.Times, recur.LocalTime{Hour: int(t.GetHour()), Minute: int(t.GetMinute())})
	}
	for _, w := range p.GetWeekdays() {
		wd, err := recur.WeekdayFromISO(int(w))
		if err != nil {
			return recur.Rule{}, &recur.ValidationError{Field: "weekdays", Msg: err.Error()}
		}
		r.Weekdays = append(r.Weekdays, wd)
	}
	for _, d := range p.GetMonthDays() {
		r.MonthDays = append(r.MonthDays, int(d))
	}
	return r.Normalize(), nil
}

// ToProto converts a rule into its protobuf form.
func ToProto(r recur.Rule) *wv1.ScheduleRule {
	p := &wv1.ScheduleRule{
		Kind: kindToProto(r.Kind), StartsOn: dateToProto(r.StartsOn), EndsOn: dateToProto(r.EndsOn),
	}
	if r.Loc != nil {
		p.Timezone = r.Loc.String()
	}
	if !r.OnceAt.IsZero() {
		p.OnceAt = timestamppb.New(r.OnceAt)
	}
	for _, t := range r.Times {
		p.Times = append(p.Times, &wv1.LocalTime{Hour: int32(t.Hour), Minute: int32(t.Minute)}) //nolint:gosec // validated 0..59
	}
	for _, w := range r.Weekdays {
		p.Weekdays = append(p.Weekdays, int32(recur.ISOWeekday(w))) //nolint:gosec // 1..7
	}
	for _, d := range r.MonthDays {
		p.MonthDays = append(p.MonthDays, int32(d)) //nolint:gosec // -1..31
	}
	return p
}

func timeToPG(t recur.LocalTime) pgtype.Time {
	return pgtype.Time{Microseconds: int64(t.Hour*minutesPerHour+t.Minute) * microsPerMinute, Valid: true}
}

func timeFromPG(t pgtype.Time) recur.LocalTime {
	mins := int(t.Microseconds / microsPerMinute)
	return recur.LocalTime{Hour: mins / minutesPerHour, Minute: mins % minutesPerHour}
}

func dateToPG(d *recur.Date) pgtype.Date {
	if d == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC), Valid: true}
}

func dateFromPG(d pgtype.Date) *recur.Date {
	if !d.Valid {
		return nil
	}
	y, m, day := d.Time.Date()
	return &recur.Date{Year: y, Month: m, Day: day}
}

// FromRow converts a stored schedule into a normalized rule.
func FromRow(s sqlc.Schedule) (recur.Rule, error) {
	kind, err := kindFromDB(s.Kind)
	if err != nil {
		return recur.Rule{}, err
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return recur.Rule{}, fmt.Errorf("schedule %d: %w", s.ID, err)
	}
	r := recur.Rule{Kind: kind, Loc: loc, StartsOn: dateFromPG(s.StartsOn), EndsOn: dateFromPG(s.EndsOn)}
	if s.OnceAt != nil {
		r.OnceAt = *s.OnceAt
	}
	for _, t := range s.Times {
		if !t.Valid {
			return recur.Rule{}, errors.New("null time in schedule times")
		}
		r.Times = append(r.Times, timeFromPG(t))
	}
	for _, w := range s.Weekdays {
		wd, err := recur.WeekdayFromISO(int(w))
		if err != nil {
			return recur.Rule{}, err
		}
		r.Weekdays = append(r.Weekdays, wd)
	}
	for _, d := range s.MonthDays {
		r.MonthDays = append(r.MonthDays, int(d))
	}
	return r.Normalize(), nil
}

// Params holds the rule-derived columns of a schedules row.
type Params struct {
	Kind      sqlc.ScheduleKind
	Timezone  string
	OnceAt    *time.Time
	Times     []pgtype.Time
	Weekdays  []int16
	MonthDays []int16
	StartsOn  pgtype.Date
	EndsOn    pgtype.Date
}

// ToParams converts a rule to its column values.
func ToParams(r recur.Rule) Params {
	r = r.Normalize()
	p := Params{
		Kind: kindToDB(r.Kind), StartsOn: dateToPG(r.StartsOn), EndsOn: dateToPG(r.EndsOn),
		Times: []pgtype.Time{}, Weekdays: []int16{}, MonthDays: []int16{},
	}
	if r.Loc != nil {
		p.Timezone = r.Loc.String()
	}
	if !r.OnceAt.IsZero() {
		t := r.OnceAt.UTC()
		p.OnceAt = &t
	}
	for _, t := range r.Times {
		p.Times = append(p.Times, timeToPG(t))
	}
	for _, w := range r.Weekdays {
		p.Weekdays = append(p.Weekdays, int16(recur.ISOWeekday(w))) //nolint:gosec // 1..7
	}
	for _, d := range r.MonthDays {
		p.MonthDays = append(p.MonthDays, int16(d)) //nolint:gosec // -1..31
	}
	return p
}

// Create builds CreateSchedule parameters.
func (p Params) Create(targetID, userID int64, enabled bool, next *time.Time) sqlc.CreateScheduleParams {
	return sqlc.CreateScheduleParams{
		Kind: p.Kind, Timezone: p.Timezone, OnceAt: p.OnceAt, Times: p.Times, Weekdays: p.Weekdays,
		MonthDays: p.MonthDays, StartsOn: p.StartsOn, EndsOn: p.EndsOn, Enabled: enabled, NextRunAt: next,
		TargetID: targetID, UserID: userID,
	}
}

// Update builds UpdateSchedule parameters.
func (p Params) Update(id, userID int64, enabled bool, next *time.Time) sqlc.UpdateScheduleParams {
	return sqlc.UpdateScheduleParams{
		Kind: p.Kind, Timezone: p.Timezone, OnceAt: p.OnceAt, Times: p.Times, Weekdays: p.Weekdays,
		MonthDays: p.MonthDays, StartsOn: p.StartsOn, EndsOn: p.EndsOn, Enabled: enabled, NextRunAt: next,
		ID: id, UserID: userID,
	}
}

// NextRun returns the next occurrence strictly after now, or nil when the
// schedule is disabled or exhausted.
func NextRun(r recur.Rule, enabled bool, now time.Time) *time.Time {
	if !enabled {
		return nil
	}
	t, ok := r.Next(now)
	if !ok {
		return nil
	}
	return &t
}
