package recurrence

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("LoadLocation(%q): %v", name, err)
	}
	return loc
}

func TestParse_ValidAndInvalid(t *testing.T) {
	t.Run("weekly byday", func(t *testing.T) {
		r, err := Parse("FREQ=WEEKLY;INTERVAL=1;BYDAY=MO,WE")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if r.Freq != FreqWeekly {
			t.Errorf("Freq = %q, want %q", r.Freq, FreqWeekly)
		}
		if r.Interval != 1 {
			t.Errorf("Interval = %d, want 1", r.Interval)
		}
		if len(r.ByDay) != 2 || r.ByDay[0] != time.Monday || r.ByDay[1] != time.Wednesday {
			t.Errorf("ByDay = %v, want [Monday Wednesday]", r.ByDay)
		}
		if r.Count != 0 || r.Until != nil {
			t.Errorf("Count/Until = %d/%v, want 0/nil", r.Count, r.Until)
		}
	})

	t.Run("daily default interval", func(t *testing.T) {
		r, err := Parse("FREQ=DAILY")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if r.Freq != FreqDaily || r.Interval != 1 {
			t.Errorf("Freq/Interval = %q/%d, want DAILY/1", r.Freq, r.Interval)
		}
	})

	t.Run("monthly with count and until", func(t *testing.T) {
		r, err := Parse("FREQ=MONTHLY;INTERVAL=2;BYMONTHDAY=1,15;COUNT=5;UNTIL=2026-12-31")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if r.Freq != FreqMonthly || r.Interval != 2 || r.Count != 5 {
			t.Errorf("Freq/Interval/Count = %q/%d/%d, want MONTHLY/2/5", r.Freq, r.Interval, r.Count)
		}
		if len(r.ByMonthDay) != 2 || r.ByMonthDay[0] != 1 || r.ByMonthDay[1] != 15 {
			t.Errorf("ByMonthDay = %v, want [1 15]", r.ByMonthDay)
		}
		if r.Until == nil {
			t.Fatal("Until = nil, want 2026-12-31")
		}
		uy, um, ud := r.Until.Date()
		if uy != 2026 || um != time.December || ud != 31 {
			t.Errorf("Until date = %04d-%02d-%02d, want 2026-12-31", uy, um, ud)
		}
	})

	t.Run("yearly", func(t *testing.T) {
		r, err := Parse("FREQ=YEARLY")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if r.Freq != FreqYearly || r.Interval != 1 {
			t.Errorf("Freq/Interval = %q/%d, want YEARLY/1", r.Freq, r.Interval)
		}
	})

	t.Run("lowercase keys and values tolerated", func(t *testing.T) {
		r, err := Parse("freq=weekly;byday=mo,we")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if r.Freq != FreqWeekly || len(r.ByDay) != 2 || r.ByDay[0] != time.Monday {
			t.Errorf("got %+v, want WEEKLY with ByDay [MO WE]", r)
		}
	})

	t.Run("empty", func(t *testing.T) {
		r, err := Parse("")
		if !errors.Is(err, ErrEmpty) {
			t.Fatalf("err = %v, want ErrEmpty", err)
		}
		if !reflect.DeepEqual(r, Rule{}) {
			t.Errorf("Rule = %+v, want zero value", r)
		}
	})

	invalid := []string{
		"FREQ=HOURLY",
		"FREQ=",
		"INTERVAL=2", // missing FREQ
		"FREQ=DAILY;INTERVAL=0",
		"FREQ=DAILY;INTERVAL=-1",
		"FREQ=DAILY;INTERVAL=abc",
		"FREQ=WEEKLY;BYDAY=XX",
		"FREQ=WEEKLY;BYDAY=MO,",
		"FREQ=WEEKLY;BYDAY=",
		"FREQ=MONTHLY;BYMONTHDAY=0",
		"FREQ=MONTHLY;BYMONTHDAY=32",
		"FREQ=MONTHLY;BYMONTHDAY=1;BYMONTHDAY=x",
		"FREQ=DAILY;COUNT=-1",
		"FREQ=DAILY;COUNT=abc",
		"FREQ=DAILY;UNTIL=2026-13-01",
		"FREQ=DAILY;UNTIL=2026-01-01T00:00:00Z",
		"FREQ=DAILY;FOO=1",
		"FREQ=DAILY;NOEQUALS",
		"FREQ=DAILY;=bar",
	}
	for _, in := range invalid {
		t.Run("invalid "+in, func(t *testing.T) {
			if _, err := Parse(in); err == nil {
				t.Errorf("Parse(%q) = nil error, want error", in)
			}
		})
	}
}

func TestNextAfter_DailyInterval(t *testing.T) {
	loc := mustLoc(t, "Asia/Shanghai")
	r, err := Parse("FREQ=DAILY;INTERVAL=2")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	after := time.Date(2026, 1, 1, 9, 0, 0, 0, loc)
	got, ok := NextAfter(r, after, loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	want := time.Date(2026, 1, 3, 9, 0, 0, 0, loc)
	if !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// interval 1 advances exactly one day.
	r1, _ := Parse("FREQ=DAILY")
	got, ok = NextAfter(r1, after, loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 1, 2, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestNextAfter_WeeklyByDay(t *testing.T) {
	loc := mustLoc(t, "Asia/Shanghai")
	// 2026-01-07 is a Wednesday.
	after := time.Date(2026, 1, 7, 9, 0, 0, 0, loc)

	r, err := Parse("FREQ=WEEKLY;BYDAY=MO,WE")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got, ok := NextAfter(r, after, loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 1, 12, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want Monday 2026-01-12 09:00", got)
	}

	// Empty BYDAY: same weekday as the anchor, one week later.
	rNoDay, err := Parse("FREQ=WEEKLY")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got, ok = NextAfter(rNoDay, after, loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 1, 14, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want Wednesday 2026-01-14 09:00", got)
	}

	// Interval 2 skips the next week entirely.
	r2, err := Parse("FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got, ok = NextAfter(r2, after, loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 1, 19, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want Monday 2026-01-19 09:00", got)
	}

	// A day later in the same week that matches BYDAY is picked directly.
	got, ok = NextAfter(r, time.Date(2026, 1, 5, 9, 0, 0, 0, loc), loc) // Monday -> Wednesday same week
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 1, 7, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want Wednesday 2026-01-07 09:00", got)
	}
}

func TestNextAfter_MonthlySkipsMissingDay(t *testing.T) {
	loc := mustLoc(t, "Asia/Shanghai")
	after := time.Date(2026, 1, 31, 9, 0, 0, 0, loc)

	r, err := Parse("FREQ=MONTHLY;BYMONTHDAY=31")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got, ok := NextAfter(r, after, loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 3, 31, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want 2026-03-31 09:00", got)
	}

	// Empty BYMONTHDAY falls back to the anchor's day-of-month.
	rDefault, err := Parse("FREQ=MONTHLY")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got, ok = NextAfter(rDefault, after, loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 3, 31, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want 2026-03-31 09:00", got)
	}

	// Regular day-of-month.
	got, ok = NextAfter(rDefault, time.Date(2026, 1, 15, 9, 0, 0, 0, loc), loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 2, 15, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want 2026-02-15 09:00", got)
	}

	// YEARLY: same month and day; Feb 29 skips to the next leap year.
	rYear, err := Parse("FREQ=YEARLY")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got, ok = NextAfter(rYear, time.Date(2024, 2, 29, 9, 0, 0, 0, loc), loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2028, 2, 29, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want 2028-02-29 09:00", got)
	}

	// Multiple BYMONTHDAY values pick the earliest day after the anchor.
	rMulti, err := Parse("FREQ=MONTHLY;BYMONTHDAY=15,20")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got, ok = NextAfter(rMulti, time.Date(2026, 1, 16, 9, 0, 0, 0, loc), loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 1, 20, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want 2026-01-20 09:00", got)
	}
}

func TestNextAfter_UntilExclusive(t *testing.T) {
	loc := mustLoc(t, "Asia/Shanghai")
	r, err := Parse("FREQ=DAILY;UNTIL=2026-01-03")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// The UNTIL date itself is allowed (only dates strictly after it are rejected).
	got, ok := NextAfter(r, time.Date(2026, 1, 1, 9, 0, 0, 0, loc), loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 1, 2, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want 2026-01-02 09:00", got)
	}

	got, ok = NextAfter(r, time.Date(2026, 1, 2, 9, 0, 0, 0, loc), loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 1, 3, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want 2026-01-03 09:00", got)
	}

	// Next date would be 2026-01-04 > UNTIL -> no next occurrence.
	if got, ok := NextAfter(r, time.Date(2026, 1, 3, 9, 0, 0, 0, loc), loc); ok {
		t.Errorf("got %v, ok = true; want false (past UNTIL)", got)
	}

	// WEEKLY with UNTIL inside a week: candidates after UNTIL are dropped.
	rw, err := Parse("FREQ=WEEKLY;BYDAY=MO,WE;UNTIL=2026-01-07")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// Mon 2026-01-05 -> Wed 2026-01-07 (== UNTIL, allowed).
	got, ok = NextAfter(rw, time.Date(2026, 1, 5, 9, 0, 0, 0, loc), loc)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if want := time.Date(2026, 1, 7, 9, 0, 0, 0, loc); !got.Equal(want) {
		t.Errorf("got %v, want 2026-01-07 09:00", got)
	}
	// Next Monday 2026-01-12 > UNTIL -> none.
	if got, ok := NextAfter(rw, time.Date(2026, 1, 7, 9, 0, 0, 0, loc), loc); ok {
		t.Errorf("got %v, ok = true; want false (past UNTIL)", got)
	}
}

func TestNextAfter_Timezone(t *testing.T) {
	ny := mustLoc(t, "America/New_York")
	sh := mustLoc(t, "Asia/Shanghai")

	r, err := Parse("FREQ=DAILY;INTERVAL=2")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// 2026-03-07 09:00 in New York; DST starts 2026-03-08.
	// Result must keep wall clock 09:00 and the +2 day date, no off-by-one date drift.
	afterNY := time.Date(2026, 3, 7, 9, 0, 0, 0, ny)
	got, ok := NextAfter(r, afterNY, ny)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if got.Location() != ny {
		t.Errorf("Location = %v, want America/New_York", got.Location())
	}
	if y, m, d := got.Date(); y != 2026 || m != time.March || d != 9 {
		t.Errorf("date = %04d-%02d-%02d, want 2026-03-09", y, m, d)
	}
	if h, mi, s := got.Clock(); h != 9 || mi != 0 || s != 0 {
		t.Errorf("clock = %02d:%02d:%02d, want 09:00:00", h, mi, s)
	}

	// Shanghai: same instant expressed in UTC must resolve to the local date in Shanghai.
	// 2026-01-01 20:00 UTC == 2026-01-02 04:00 Asia/Shanghai -> next daily is 2026-01-03 04:00.
	afterUTC := time.Date(2026, 1, 1, 20, 0, 0, 0, time.UTC)
	gotSH, ok := NextAfter(r, afterUTC, sh) // +2 days
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if gotSH.Location() != sh {
		t.Errorf("Location = %v, want Asia/Shanghai", gotSH.Location())
	}
	if y, m, d := gotSH.Date(); y != 2026 || m != time.January || d != 4 {
		t.Errorf("date = %04d-%02d-%02d, want 2026-01-04", y, m, d)
	}
	if h, mi, s := gotSH.Clock(); h != 4 || mi != 0 || s != 0 {
		t.Errorf("clock = %02d:%02d:%02d, want 04:00:00", h, mi, s)
	}

	// Weekly rule constructed directly in Shanghai stays in Shanghai and keeps its weekday.
	rw, err := Parse("FREQ=WEEKLY;BYDAY=MO")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	afterSH := time.Date(2026, 1, 7, 23, 30, 0, 0, sh) // Wednesday
	gotW, ok := NextAfter(rw, afterSH, sh)
	if !ok {
		t.Fatal("ok = false, want true")
	}
	if gotW.Location() != sh {
		t.Errorf("Location = %v, want Asia/Shanghai", gotW.Location())
	}
	if gotW.Weekday() != time.Monday {
		t.Errorf("weekday = %v, want Monday", gotW.Weekday())
	}
	if y, m, d := gotW.Date(); y != 2026 || m != time.January || d != 12 {
		t.Errorf("date = %04d-%02d-%02d, want 2026-01-12", y, m, d)
	}
	if h, mi, _ := gotW.Clock(); h != 23 || mi != 30 {
		t.Errorf("clock = %02d:%02d, want 23:30", h, mi)
	}
}
