package schedule_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/dusansimic/223/backend/internal/db/sqlc"
	wv1 "github.com/dusansimic/223/backend/internal/gen/s223/v1"
	"github.com/dusansimic/223/backend/internal/recur"
	"github.com/dusansimic/223/backend/internal/schedule"
)

func rules(t *testing.T) []recur.Rule {
	loc, err := time.LoadLocation("Europe/Belgrade")
	require.NoError(t, err)
	start, end := recur.Date{Year: 2026, Month: 1, Day: 5}, recur.Date{Year: 2026, Month: 12, Day: 31}
	return []recur.Rule{
		{Kind: recur.KindOnce, Loc: loc, OnceAt: time.Date(2030, 1, 2, 3, 4, 0, 0, time.UTC)},
		{Kind: recur.KindDaily, Loc: loc, Times: []recur.LocalTime{{Hour: 8}, {Hour: 21, Minute: 30}}},
		{
			Kind: recur.KindWeekly, Loc: loc, Times: []recur.LocalTime{{Hour: 9, Minute: 15}},
			Weekdays: []time.Weekday{time.Sunday, time.Monday, time.Thursday}, StartsOn: &start, EndsOn: &end,
		},
		{Kind: recur.KindMonthly, Loc: loc, Times: []recur.LocalTime{{Hour: 12}}, MonthDays: []int{1, 15, recur.LastDay}},
	}
}

func TestProtoRoundTrip(t *testing.T) {
	for _, r := range rules(t) {
		p := schedule.ToProto(r)
		got, err := schedule.FromProto(p)
		require.NoError(t, err)
		require.Equal(t, r.Normalize(), got)
		require.True(t, proto.Equal(p, schedule.ToProto(got)))
	}
}

func TestRowRoundTrip(t *testing.T) {
	for _, r := range rules(t) {
		p := schedule.ToParams(r)
		cp := p.Create(1, 2, true, nil)
		row := sqlc.Schedule{
			Kind: cp.Kind, Timezone: cp.Timezone, OnceAt: cp.OnceAt, Times: cp.Times, Weekdays: cp.Weekdays,
			MonthDays: cp.MonthDays, StartsOn: cp.StartsOn, EndsOn: cp.EndsOn,
		}
		got, err := schedule.FromRow(row)
		require.NoError(t, err)
		want := r.Normalize()
		if !want.OnceAt.IsZero() {
			require.True(t, want.OnceAt.Equal(got.OnceAt))
			got.OnceAt = want.OnceAt
		}
		require.Equal(t, want, got)
	}
}

func TestFromProtoErrors(t *testing.T) {
	_, err := schedule.FromProto(nil)
	require.Error(t, err)
	for _, p := range []*wv1.ScheduleRule{
		{Kind: wv1.ScheduleKind_SCHEDULE_KIND_UNSPECIFIED, Timezone: "UTC"},
		{Kind: wv1.ScheduleKind_SCHEDULE_KIND_DAILY, Timezone: "Mars/Base"},
		{Kind: wv1.ScheduleKind_SCHEDULE_KIND_DAILY, Timezone: "Local"},
		{Kind: wv1.ScheduleKind_SCHEDULE_KIND_WEEKLY, Timezone: "UTC", Weekdays: []int32{8}},
		{Kind: wv1.ScheduleKind_SCHEDULE_KIND_DAILY, Timezone: "UTC", Times: []*wv1.LocalTime{{Hour: 24}}},
	} {
		_, err := schedule.FromProto(p)
		var ve *recur.ValidationError
		require.ErrorAs(t, err, &ve)
	}
}

func TestNextRun(t *testing.T) {
	r := rules(t)[1]
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	require.NotNil(t, schedule.NextRun(r, true, now))
	require.Nil(t, schedule.NextRun(r, false, now))
}
