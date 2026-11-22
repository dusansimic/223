package recur

import (
	"errors"
	"math/rand"
	"slices"
	"testing"
	"time"
)

func loc(t testing.TB, name string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("tzdata unavailable: %v", err)
	}
	return l
}

func at(l *time.Location, y int, m time.Month, d, h, mi int) time.Time {
	return time.Date(y, m, d, h, mi, 0, 0, l)
}

func dp(y int, m time.Month, d int) *Date { return &Date{y, m, d} }

func TestNext(t *testing.T) {
	bg := loc(t, "Europe/Belgrade")
	ny := loc(t, "America/New_York")
	utc := time.UTC
	tests := []struct {
		name  string
		rule  Rule
		after time.Time
		want  time.Time
		ok    bool
	}{
		{
			"daily before first",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{0, 0}, {12, 30}, {23, 59}}},
			at(bg, 2027, 1, 10, 0, 0).Add(-time.Second), at(bg, 2027, 1, 10, 0, 0), true,
		},
		{
			"daily exact equal gives following",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{23, 59}, {0, 0}, {12, 30}}},
			at(bg, 2027, 1, 10, 0, 0), at(bg, 2027, 1, 10, 12, 30), true,
		},
		{
			"daily middle",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{0, 0}, {12, 30}, {23, 59}}},
			at(bg, 2027, 1, 10, 13, 0), at(bg, 2027, 1, 10, 23, 59), true,
		},
		{
			"daily across midnight",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{0, 0}, {12, 30}, {23, 59}}},
			at(bg, 2027, 1, 10, 23, 59), at(bg, 2027, 1, 11, 0, 0), true,
		},
		{
			"daily across year end utc",
			Rule{Kind: KindDaily, Loc: utc, Times: []LocalTime{{0, 0}, {23, 59}}},
			at(utc, 2027, 12, 31, 23, 59), at(utc, 2028, 1, 1, 0, 0), true,
		},
		{
			"daily after given in other zone",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{0, 30}}},
			at(utc, 2027, 1, 10, 22, 45), at(bg, 2027, 1, 11, 0, 30), true,
		},
		{
			"weekly mon+thu from tue",
			Rule{Kind: KindWeekly, Loc: bg, Times: []LocalTime{{9, 0}}, Weekdays: []time.Weekday{time.Thursday, time.Monday}},
			at(bg, 2027, 1, 12, 10, 0), at(bg, 2027, 1, 14, 9, 0), true,
		},
		{
			"weekly thu to next mon",
			Rule{Kind: KindWeekly, Loc: bg, Times: []LocalTime{{9, 0}}, Weekdays: []time.Weekday{time.Monday, time.Thursday}},
			at(bg, 2027, 1, 14, 9, 0), at(bg, 2027, 1, 18, 9, 0), true,
		},
		{
			"weekly sunday",
			Rule{Kind: KindWeekly, Loc: ny, Times: []LocalTime{{20, 0}}, Weekdays: []time.Weekday{time.Sunday}},
			at(ny, 2027, 1, 10, 20, 0), at(ny, 2027, 1, 17, 20, 0), true,
		},
		{
			"monthly 31 skips apr",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{31}},
			at(utc, 2027, 3, 31, 8, 0), at(utc, 2027, 5, 31, 8, 0), true,
		},
		{
			"monthly 31 skips jun",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{31}},
			at(utc, 2027, 5, 31, 8, 0), at(utc, 2027, 7, 31, 8, 0), true,
		},
		{
			"monthly 31 skips sep",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{31}},
			at(utc, 2027, 8, 31, 8, 0), at(utc, 2027, 10, 31, 8, 0), true,
		},
		{
			"monthly 31 skips nov feb",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{31}},
			at(utc, 2027, 10, 31, 8, 0), at(utc, 2027, 12, 31, 8, 0), true,
		},
		{
			"monthly 31 skips feb",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{31}},
			at(utc, 2028, 1, 31, 8, 0), at(utc, 2028, 3, 31, 8, 0), true,
		},
		{
			"monthly 30 skips feb leap",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{30}},
			at(utc, 2028, 1, 30, 8, 0), at(utc, 2028, 3, 30, 8, 0), true,
		},
		{
			"monthly 29 feb leap fires",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{29}},
			at(utc, 2028, 1, 29, 8, 0), at(utc, 2028, 2, 29, 8, 0), true,
		},
		{
			"monthly 29 feb nonleap skipped",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{29}},
			at(utc, 2027, 1, 29, 8, 0), at(utc, 2027, 3, 29, 8, 0), true,
		},
		{
			"last day feb 2027",
			Rule{Kind: KindMonthly, Loc: bg, Times: []LocalTime{{8, 0}}, MonthDays: []int{LastDay}},
			at(bg, 2027, 2, 1, 0, 0), at(bg, 2027, 2, 28, 8, 0), true,
		},
		{
			"last day feb 2028",
			Rule{Kind: KindMonthly, Loc: bg, Times: []LocalTime{{8, 0}}, MonthDays: []int{LastDay}},
			at(bg, 2028, 2, 1, 0, 0), at(bg, 2028, 2, 29, 8, 0), true,
		},
		{
			"monthly 15 and last: 15th",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{LastDay, 15}},
			at(utc, 2027, 4, 1, 0, 0), at(utc, 2027, 4, 15, 8, 0), true,
		},
		{
			"monthly 15 and last: last",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{LastDay, 15}},
			at(utc, 2027, 4, 15, 8, 0), at(utc, 2027, 4, 30, 8, 0), true,
		},
		{
			"monthly 15 and last: next month",
			Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{8, 0}}, MonthDays: []int{LastDay, 15}},
			at(utc, 2027, 4, 30, 8, 0), at(utc, 2027, 5, 15, 8, 0), true,
		},
		{
			"window before start",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{9, 0}}, StartsOn: dp(2027, 3, 1)},
			at(bg, 2027, 1, 1, 0, 0), at(bg, 2027, 3, 1, 9, 0), true,
		},
		{
			"window inside",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{9, 0}}, StartsOn: dp(2027, 3, 1), EndsOn: dp(2027, 3, 5)},
			at(bg, 2027, 3, 3, 9, 0), at(bg, 2027, 3, 4, 9, 0), true,
		},
		{
			"window last day included",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{9, 0}}, StartsOn: dp(2027, 3, 1), EndsOn: dp(2027, 3, 5)},
			at(bg, 2027, 3, 4, 9, 0), at(bg, 2027, 3, 5, 9, 0), true,
		},
		{
			"window after end",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{9, 0}}, StartsOn: dp(2027, 3, 1), EndsOn: dp(2027, 3, 5)},
			at(bg, 2027, 3, 5, 9, 0),
			time.Time{},
			false,
		},
		{
			"window far after end",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{9, 0}}, EndsOn: dp(2027, 3, 5)},
			at(bg, 2030, 1, 1, 0, 0),
			time.Time{},
			false,
		},
		{"weekly no match within window", Rule{
			Kind: KindWeekly, Loc: utc, Times: []LocalTime{{9, 0}}, Weekdays: []time.Weekday{time.Monday},
			StartsOn: dp(2027, 1, 12), EndsOn: dp(2027, 1, 15),
		}, at(utc, 2027, 1, 1, 0, 0), time.Time{}, false},
		{
			"belgrade spring gap",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{2, 30}}},
			at(bg, 2027, 3, 27, 2, 30), time.Date(2027, 3, 28, 3, 30, 0, 0, bg), true,
		},
		{
			"belgrade autumn overlap fires once",
			Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{2, 30}}},
			at(bg, 2027, 10, 30, 2, 30), time.Date(2027, 10, 31, 2, 30, 0, 0, bg), true,
		},
		{
			"new york spring gap",
			Rule{Kind: KindDaily, Loc: ny, Times: []LocalTime{{2, 30}}},
			at(ny, 2027, 3, 13, 2, 30), time.Date(2027, 3, 14, 3, 30, 0, 0, ny), true,
		},
		{
			"once future",
			Rule{Kind: KindOnce, Loc: bg, OnceAt: at(bg, 2027, 5, 1, 10, 0)},
			at(bg, 2027, 4, 1, 0, 0), at(bg, 2027, 5, 1, 10, 0), true,
		},
		{
			"once equal",
			Rule{Kind: KindOnce, Loc: bg, OnceAt: at(bg, 2027, 5, 1, 10, 0)},
			at(bg, 2027, 5, 1, 10, 0),
			time.Time{},
			false,
		},
		{"once zero", Rule{Kind: KindOnce, Loc: bg}, at(bg, 2027, 4, 1, 0, 0), time.Time{}, false},
		{"no times", Rule{Kind: KindDaily, Loc: bg}, at(bg, 2027, 4, 1, 0, 0), time.Time{}, false},
		{"nil loc", Rule{Kind: KindDaily, Times: []LocalTime{{1, 1}}}, at(bg, 2027, 4, 1, 0, 0), time.Time{}, false},
		{"unmatched kind", Rule{Kind: Kind(99), Loc: utc, Times: []LocalTime{{1, 1}}}, at(utc, 2027, 4, 1, 0, 0), time.Time{}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tc.rule.Next(tc.after)
			if ok != tc.ok || !got.Equal(tc.want) {
				t.Fatalf("Next(%v) = %v, %v; want %v, %v", tc.after, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestDSTOverlapSingleFire(t *testing.T) {
	bg := loc(t, "Europe/Belgrade")
	r := Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{2, 30}}}
	got := r.Preview(at(bg, 2027, 10, 30, 12, 0), 3)
	if len(got) != 3 {
		t.Fatalf("got %d", len(got))
	}
	count := 0
	for _, g := range got {
		if g.Day() == 31 && g.Month() == time.October {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("overlap day fired %d times: %v", count, got)
	}
}

func TestDSTGapDuplicateTimes(t *testing.T) {
	bg := loc(t, "Europe/Belgrade")
	// 02:30 normalizes to 03:30, colliding with the listed 03:30.
	r := Rule{Kind: KindDaily, Loc: bg, Times: []LocalTime{{3, 30}, {2, 30}, {4, 0}}}
	got := r.Preview(at(bg, 2027, 3, 28, 0, 0), 4)
	want := []time.Time{at(bg, 2027, 3, 28, 3, 30), at(bg, 2027, 3, 28, 4, 0), at(bg, 2027, 3, 29, 2, 30), at(bg, 2027, 3, 29, 3, 30)}
	assertTimes(t, got, want)
}

func assertTimes(t *testing.T, got, want []time.Time) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("len %d != %d: %v", len(got), len(want), got)
	}
	for i := range got {
		if !got[i].Equal(want[i]) {
			t.Fatalf("[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestPreviewGolden(t *testing.T) {
	bg := loc(t, "Europe/Belgrade")
	r := Rule{Kind: KindWeekly, Loc: bg, Times: []LocalTime{{18, 0}, {9, 0}}, Weekdays: []time.Weekday{time.Thursday, time.Monday}}
	got := r.Preview(at(bg, 2027, 3, 25, 12, 0), 5) // Thursday
	want := []time.Time{
		at(bg, 2027, 3, 25, 18, 0),
		at(bg, 2027, 3, 29, 9, 0), // Monday, after DST switch
		at(bg, 2027, 3, 29, 18, 0),
		at(bg, 2027, 4, 1, 9, 0),
		at(bg, 2027, 4, 1, 18, 0),
	}
	assertTimes(t, got, want)
	wantStr := []string{
		"2027-03-25T18:00:00+01:00", "2027-03-29T09:00:00+02:00", "2027-03-29T18:00:00+02:00",
		"2027-04-01T09:00:00+02:00", "2027-04-01T18:00:00+02:00",
	}
	for i, g := range got {
		if g.Format(time.RFC3339) != wantStr[i] {
			t.Errorf("[%d] %s != %s", i, g.Format(time.RFC3339), wantStr[i])
		}
	}
}

func TestPreviewEdges(t *testing.T) {
	utc := time.UTC
	r := Rule{Kind: KindDaily, Loc: utc, Times: []LocalTime{{9, 0}}, EndsOn: dp(2027, 1, 3)}
	if got := r.Preview(at(utc, 2027, 1, 1, 0, 0), 10); len(got) != 3 {
		t.Fatalf("expected 3, got %v", got)
	}
	if got := r.Preview(at(utc, 2027, 1, 1, 0, 0), 0); len(got) != 0 {
		t.Fatalf("expected none, got %v", got)
	}
	if got := r.Preview(at(utc, 2027, 1, 1, 0, 0), -1); len(got) != 0 {
		t.Fatalf("expected none, got %v", got)
	}
}

func TestMonthlyNeverMatches(t *testing.T) {
	utc := time.UTC
	// Feb 30 never exists; walk terminates without a result.
	r := Rule{Kind: KindMonthly, Loc: utc, Times: []LocalTime{{9, 0}}, MonthDays: []int{30}, StartsOn: dp(2027, 2, 1), EndsOn: dp(2027, 2, 28)}
	if _, ok := r.Next(at(utc, 2027, 1, 1, 0, 0)); ok {
		t.Fatal("expected none")
	}
	r.EndsOn = nil
	if got, ok := r.Next(at(utc, 2027, 1, 1, 0, 0)); !ok || got.Month() != time.March {
		t.Fatalf("got %v %v", got, ok)
	}
}

func TestValidate(t *testing.T) {
	utc := time.UTC
	now := at(utc, 2027, 1, 1, 12, 0)
	okTimes := []LocalTime{{9, 0}}
	many := make([]LocalTime, 25)
	for i := range many {
		many[i] = LocalTime{i % 24, i}
	}
	days32 := make([]int, 32)
	for i := range days32 {
		days32[i] = i%31 + 1
	}
	tests := []struct {
		name  string
		rule  Rule
		field string // empty = valid
	}{
		{"valid daily", Rule{Kind: KindDaily, Loc: utc, Times: okTimes}, ""},
		{"valid weekly", Rule{Kind: KindWeekly, Loc: utc, Times: okTimes, Weekdays: []time.Weekday{time.Monday}}, ""},
		{"valid monthly", Rule{Kind: KindMonthly, Loc: utc, Times: okTimes, MonthDays: []int{1, -1, 31}}, ""},
		{"valid once", Rule{Kind: KindOnce, Loc: utc, OnceAt: now.Add(time.Minute)}, ""},
		{"valid window", Rule{Kind: KindDaily, Loc: utc, Times: okTimes, StartsOn: dp(2027, 1, 1), EndsOn: dp(2027, 1, 1)}, ""},
		{"nil loc", Rule{Kind: KindDaily, Times: okTimes}, "loc"},
		{"unknown kind", Rule{Kind: 0, Loc: utc}, "kind"},
		{"once past", Rule{Kind: KindOnce, Loc: utc, OnceAt: now.Add(-time.Minute)}, "once_at"},
		{"once equal now", Rule{Kind: KindOnce, Loc: utc, OnceAt: now}, "once_at"},
		{"once zero", Rule{Kind: KindOnce, Loc: utc}, "once_at"},
		{"once with times", Rule{Kind: KindOnce, Loc: utc, OnceAt: now.Add(time.Hour), Times: okTimes}, "kind"},
		{"once with weekdays", Rule{Kind: KindOnce, Loc: utc, OnceAt: now.Add(time.Hour), Weekdays: []time.Weekday{1}}, "kind"},
		{"recurring with once_at", Rule{Kind: KindDaily, Loc: utc, Times: okTimes, OnceAt: now}, "once_at"},
		{"daily no times", Rule{Kind: KindDaily, Loc: utc}, "times"},
		{"too many times", Rule{Kind: KindDaily, Loc: utc, Times: many}, "times"},
		{"hour high", Rule{Kind: KindDaily, Loc: utc, Times: []LocalTime{{24, 0}}}, "times"},
		{"hour low", Rule{Kind: KindDaily, Loc: utc, Times: []LocalTime{{-1, 0}}}, "times"},
		{"minute high", Rule{Kind: KindDaily, Loc: utc, Times: []LocalTime{{1, 60}}}, "times"},
		{"minute low", Rule{Kind: KindDaily, Loc: utc, Times: []LocalTime{{1, -1}}}, "times"},
		{"daily with weekdays", Rule{Kind: KindDaily, Loc: utc, Times: okTimes, Weekdays: []time.Weekday{1}}, "kind"},
		{"daily with monthdays", Rule{Kind: KindDaily, Loc: utc, Times: okTimes, MonthDays: []int{1}}, "kind"},
		{"weekly none", Rule{Kind: KindWeekly, Loc: utc, Times: okTimes}, "weekdays"},
		{"weekly bad weekday", Rule{Kind: KindWeekly, Loc: utc, Times: okTimes, Weekdays: []time.Weekday{7}}, "weekdays"},
		{"weekly with monthdays", Rule{Kind: KindWeekly, Loc: utc, Times: okTimes, Weekdays: []time.Weekday{1}, MonthDays: []int{1}}, "month_days"},
		{"monthly none", Rule{Kind: KindMonthly, Loc: utc, Times: okTimes}, "month_days"},
		{"monthly zero", Rule{Kind: KindMonthly, Loc: utc, Times: okTimes, MonthDays: []int{0}}, "month_days"},
		{"monthly 32", Rule{Kind: KindMonthly, Loc: utc, Times: okTimes, MonthDays: []int{32}}, "month_days"},
		{"monthly -2", Rule{Kind: KindMonthly, Loc: utc, Times: okTimes, MonthDays: []int{-2}}, "month_days"},
		{"monthly too many", Rule{Kind: KindMonthly, Loc: utc, Times: okTimes, MonthDays: days32}, "month_days"},
		{"monthly with weekdays", Rule{Kind: KindMonthly, Loc: utc, Times: okTimes, MonthDays: []int{1}, Weekdays: []time.Weekday{1}}, "weekdays"},
		{"ends before starts", Rule{Kind: KindDaily, Loc: utc, Times: okTimes, StartsOn: dp(2027, 2, 1), EndsOn: dp(2027, 1, 31)}, "ends_on"},
		{"bad starts", Rule{Kind: KindDaily, Loc: utc, Times: okTimes, StartsOn: dp(2027, 2, 30)}, "starts_on"},
		{"bad ends", Rule{Kind: KindDaily, Loc: utc, Times: okTimes, EndsOn: dp(2027, 13, 1)}, "ends_on"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.rule.Validate(now)
			if tc.field == "" {
				if err != nil {
					t.Fatalf("unexpected: %v", err)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) || ve.Field != tc.field || ve.Msg == "" {
				t.Fatalf("got %v, want field %q", err, tc.field)
			}
			if ve.Error() == "" {
				t.Fatal("empty error string")
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	r := Rule{
		Times:     []LocalTime{{9, 5}, {9, 5}, {1, 0}, {9, 0}},
		Weekdays:  []time.Weekday{time.Thursday, time.Monday, time.Thursday},
		MonthDays: []int{-1, 15, 3, 15, -1},
	}
	n := r.Normalize()
	if !slices.Equal(n.Times, []LocalTime{{1, 0}, {9, 0}, {9, 5}}) {
		t.Errorf("times %v", n.Times)
	}
	if !slices.Equal(n.Weekdays, []time.Weekday{time.Monday, time.Thursday}) {
		t.Errorf("weekdays %v", n.Weekdays)
	}
	if !slices.Equal(n.MonthDays, []int{3, 15, -1}) {
		t.Errorf("monthdays %v", n.MonthDays)
	}
	if len(r.Times) != 4 || r.Times[0] != (LocalTime{9, 5}) {
		t.Errorf("input mutated: %v", r.Times)
	}
}

func TestISOWeekday(t *testing.T) {
	for i := 1; i <= 7; i++ {
		w, err := WeekdayFromISO(i)
		if err != nil || ISOWeekday(w) != i {
			t.Fatalf("round trip %d: %v %v", i, w, err)
		}
	}
	if w, _ := WeekdayFromISO(7); w != time.Sunday {
		t.Error("7 should be Sunday")
	}
	if ISOWeekday(time.Monday) != 1 || ISOWeekday(time.Sunday) != 7 {
		t.Error("iso mapping")
	}
	for _, bad := range []int{0, 8, -1} {
		if _, err := WeekdayFromISO(bad); err == nil {
			t.Errorf("expected error for %d", bad)
		}
	}
}

func TestDate(t *testing.T) {
	a, b := Date{2027, 2, 28}, Date{2027, 3, 1}
	if !a.Before(b) || a.After(b) || b.Before(a) || !b.After(a) || a.Before(a) || a.After(a) {
		t.Error("ordering")
	}
	if got := a.AddDays(1); got != b {
		t.Errorf("AddDays = %v", got)
	}
	if got := b.AddDays(-1); got != a {
		t.Errorf("AddDays neg = %v", got)
	}
	if got := (Date{2028, 2, 28}).AddDays(1); got != (Date{2028, 2, 29}) {
		t.Errorf("leap = %v", got)
	}
	if s := (Date{2027, 3, 1}).String(); s != "2027-03-01" {
		t.Errorf("String = %s", s)
	}
	bg := loc(t, "Europe/Belgrade")
	if got := a.In(bg); !got.Equal(at(bg, 2027, 2, 28, 0, 0)) {
		t.Errorf("In = %v", got)
	}
	if DateOf(at(bg, 2027, 2, 28, 23, 59)) != a {
		t.Error("DateOf")
	}
}

func TestStrings(t *testing.T) {
	for k, want := range map[Kind]string{KindOnce: "once", KindDaily: "daily", KindWeekly: "weekly", KindMonthly: "monthly", Kind(9): "kind(9)"} {
		if k.String() != want {
			t.Errorf("%d -> %s", int(k), k.String())
		}
	}
	if (LocalTime{9, 5}).String() != "09:05" {
		t.Error("LocalTime string")
	}
}

func randRule(rnd *rand.Rand, locs []*time.Location) Rule {
	r := Rule{Kind: Kind(rnd.Intn(3) + 2), Loc: locs[rnd.Intn(len(locs))]}
	for range rnd.Intn(5) + 1 {
		r.Times = append(r.Times, LocalTime{rnd.Intn(24), rnd.Intn(60)})
	}
	switch r.Kind {
	case KindWeekly:
		for range rnd.Intn(7) + 1 {
			r.Weekdays = append(r.Weekdays, time.Weekday(rnd.Intn(7)))
		}
	case KindMonthly:
		for range rnd.Intn(6) + 1 {
			d := rnd.Intn(32)
			if d == 0 {
				d = LastDay
			}
			r.MonthDays = append(r.MonthDays, d)
		}
	}
	if rnd.Intn(3) == 0 {
		s := DateOf(time.Unix(0, 0).AddDate(rnd.Intn(60), rnd.Intn(12), rnd.Intn(31)))
		r.StartsOn = &s
		if rnd.Intn(2) == 0 {
			e := s.AddDays(rnd.Intn(400))
			r.EndsOn = &e
		}
	}
	return r
}

func FuzzNext(f *testing.F) {
	f.Add(int64(1), int64(1_800_000_000))
	f.Add(int64(42), int64(1_615_690_000))
	f.Add(int64(7), int64(1_635_650_000))
	zones := []string{"UTC", "Europe/Belgrade", "America/New_York"}
	var locs []*time.Location
	for _, z := range zones {
		if l, err := time.LoadLocation(z); err == nil {
			locs = append(locs, l)
		}
	}
	if len(locs) == 0 {
		locs = []*time.Location{time.UTC}
	}
	f.Fuzz(func(t *testing.T, seed, unix int64) {
		unix = unix % 4_000_000_000
		rnd := rand.New(rand.NewSource(seed))
		r := randRule(rnd, locs)
		after := time.Unix(unix, 0)
		if err := r.Validate(after); err != nil {
			t.Fatalf("generated invalid rule: %v", err)
		}
		if next, ok := r.Next(after); ok && !next.After(after) {
			t.Fatalf("Next(%v) = %v not after", after, next)
		}
		prev := after
		for i, o := range r.Preview(after, 20) {
			if !o.After(prev) {
				t.Fatalf("[%d] %v not after %v (rule %+v)", i, o, prev, r)
			}
			prev = o
		}
	})
}
