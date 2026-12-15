package schedule_test

import (
	"math"
	"math/rand"
	"testing"
	"testing/quick"
	"time"

	"github.com/ajvb/kala/v2/clock"
	"github.com/ajvb/kala/v2/schedule"
)

// referenceOccurrence computes occurrence k by adding k intervals from start
// using independent calendar-clamping arithmetic.
func referenceOccurrence(s schedule.ISO8601, k int64) (time.Time, bool) {
	if k < 0 || (s.Repeats >= 0 && k > s.Repeats) {
		return time.Time{}, false
	}
	t := s.Start
	if s.Interval.Years > 0 || s.Interval.Months > 0 {
		totalMonths := int(k) * (s.Interval.Years*12 + s.Interval.Months)
		y := t.Year() + (int(t.Month())-1+totalMonths)/12
		m := time.Month((int(t.Month())-1+totalMonths)%12 + 1)
		// Last day of month m in year y via day 0 of month m+1.
		lastDay := time.Date(y, m+1, 0, 0, 0, 0, 0, time.UTC).Day()
		day := t.Day()
		if day > lastDay {
			day = lastDay
		}
		t = time.Date(y, m, day, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	}
	totalDays := int(k) * (s.Interval.Days + 7*s.Interval.Weeks)
	if totalDays > 0 {
		t = t.AddDate(0, 0, totalDays)
	}
	stepClock := time.Duration(s.Interval.Hours)*time.Hour +
		time.Duration(s.Interval.Minutes)*time.Minute +
		time.Duration(s.Interval.Seconds)*time.Second
	if stepClock > 0 {
		t = t.Add(time.Duration(k) * stepClock)
	}
	return t, true
}

// referenceNextAfter is the simple stepping reference implementation: it walks
// k = 0, 1, 2, ... one interval at a time from Start until the first
// occurrence strictly after ref, returning that time and its index k.
func referenceNextAfter(s schedule.ISO8601, ref time.Time) (time.Time, int64, bool) {
	if s.Start.After(ref) {
		return s.Start, 0, true
	}
	if s.OneOff() {
		return time.Time{}, 0, false
	}
	for k := int64(1); ; k++ {
		if s.Repeats >= 0 && k > s.Repeats {
			return time.Time{}, 0, false
		}
		t, ok := referenceOccurrence(s, k)
		if !ok {
			return time.Time{}, 0, false
		}
		if t.After(ref) {
			return t, k, true
		}
	}
}

// referenceLatestAtOrBefore walks k = 0, 1, 2, ... and returns the last
// occurrence at or before ref.
func referenceLatestAtOrBefore(s schedule.ISO8601, ref time.Time) (time.Time, bool) {
	if ref.Before(s.Start) {
		return time.Time{}, false
	}
	if s.OneOff() {
		return s.Start, true
	}
	prev := s.Start
	for k := int64(1); ; k++ {
		if s.Repeats >= 0 && k > s.Repeats {
			return prev, true
		}
		t, ok := referenceOccurrence(s, k)
		if !ok || t.After(ref) {
			return prev, true
		}
		prev = t
	}
}

func TestISO8601MonthEndAndLeapYearClamping(t *testing.T) {
	plus530 := time.FixedZone("+0530", 5*3600+30*60)
	cases := []struct {
		name string
		raw  string
		want []time.Time
	}{
		{
			name: "Jan 31 monthly in non-leap year clamps Feb 28 then Mar 31 then Apr 30",
			raw:  "R/2025-01-31T10:00:00Z/P1M",
			want: []time.Time{
				time.Date(2025, 1, 31, 10, 0, 0, 0, time.UTC),
				time.Date(2025, 2, 28, 10, 0, 0, 0, time.UTC),
				time.Date(2025, 3, 31, 10, 0, 0, 0, time.UTC),
				time.Date(2025, 4, 30, 10, 0, 0, 0, time.UTC),
				time.Date(2025, 5, 31, 10, 0, 0, 0, time.UTC),
			},
		},
		{
			name: "Jan 31 monthly in leap year clamps Feb 29 then Mar 31",
			raw:  "R/2024-01-31T10:00:00Z/P1M",
			want: []time.Time{
				time.Date(2024, 1, 31, 10, 0, 0, 0, time.UTC),
				time.Date(2024, 2, 29, 10, 0, 0, 0, time.UTC),
				time.Date(2024, 3, 31, 10, 0, 0, 0, time.UTC),
				time.Date(2024, 4, 30, 10, 0, 0, 0, time.UTC),
			},
		},
		{
			name: "Feb 29 yearly clamps Feb 28 in non-leap years and returns to Feb 29",
			raw:  "R/2024-02-29T09:15:00Z/P1Y",
			want: []time.Time{
				time.Date(2024, 2, 29, 9, 15, 0, 0, time.UTC),
				time.Date(2025, 2, 28, 9, 15, 0, 0, time.UTC),
				time.Date(2026, 2, 28, 9, 15, 0, 0, time.UTC),
				time.Date(2027, 2, 28, 9, 15, 0, 0, time.UTC),
				time.Date(2028, 2, 29, 9, 15, 0, 0, time.UTC),
			},
		},
		{
			name: "multi-unit P1M2DT3H applies months clamped then days then hours in start offset",
			raw:  "R/2025-01-31T00:00:00+05:30/P1M2DT3H",
			want: []time.Time{
				time.Date(2025, 1, 31, 0, 0, 0, 0, plus530),
				time.Date(2025, 3, 2, 3, 0, 0, 0, plus530),
				time.Date(2025, 4, 4, 6, 0, 0, 0, plus530),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := schedule.ParseISO8601(tc.raw)
			if err != nil {
				t.Fatalf("ParseISO8601(%q) = %v", tc.raw, err)
			}
			clk := clock.NewFake(tc.want[0].Add(-time.Second))
			for i, want := range tc.want {
				got, ok := s.Occurrence(int64(i))
				if !ok || !got.Equal(want) {
					t.Errorf("Occurrence(%d) = (%v, %v), want (%v, true)", i, got, ok, want)
				}
				next, ok := s.NextAfter(clk.Now())
				if !ok || !next.Equal(want) {
					t.Errorf("NextAfter(%v) = (%v, %v), want (%v, true)", clk.Now(), next, ok, want)
				}
				_, gotOff := next.Zone()
				_, wantOff := want.Zone()
				if gotOff != wantOff {
					t.Errorf("offset = %d, want %d", gotOff, wantOff)
				}
				clk.Advance(want.Sub(clk.Now()))
			}
		})
	}
}

func TestISO8601OccurrencesAreAnchoredAndDoNotDrift(t *testing.T) {
	s, err := schedule.ParseISO8601("R/2030-01-01T00:00:00Z/PT10M")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a job that finished 3 minutes late at 00:03 and 00:17.
	clk := clock.NewFake(time.Date(2030, 1, 1, 0, 3, 0, 0, time.UTC))
	got, ok := s.NextAfter(clk.Now())
	want := time.Date(2030, 1, 1, 0, 10, 0, 0, time.UTC)
	if !ok || !got.Equal(want) {
		t.Fatalf("NextAfter(00:03) = (%v, %v), want %v", got, ok, want)
	}

	clk.Advance(14 * time.Minute) // 00:17
	got, ok = s.NextAfter(clk.Now())
	want = time.Date(2030, 1, 1, 0, 20, 0, 0, time.UTC)
	if !ok || !got.Equal(want) {
		t.Fatalf("NextAfter(00:17) = (%v, %v), want %v", got, ok, want)
	}
}

func TestISO8601DirectNextRunIsBoundedForOldStart(t *testing.T) {
	t.Run("60 years at 1 second interval", func(t *testing.T) {
		s, err := schedule.ParseISO8601("R/1970-01-01T00:00:00Z/PT1S")
		if err != nil {
			t.Fatal(err)
		}
		clk := clock.NewFake(time.Date(2030, 6, 15, 12, 34, 56, 500_000_000, time.UTC))
		next, ok := s.NextAfter(clk.Now())
		wantNext := time.Date(2030, 6, 15, 12, 34, 57, 0, time.UTC)
		if !ok || !next.Equal(wantNext) {
			t.Fatalf("NextAfter() = (%v, %v), want %v", next, ok, wantNext)
		}
		latest, ok := s.LatestAtOrBefore(clk.Now())
		wantLatest := time.Date(2030, 6, 15, 12, 34, 56, 0, time.UTC)
		if !ok || !latest.Equal(wantLatest) {
			t.Fatalf("LatestAtOrBefore() = (%v, %v), want %v", latest, ok, wantLatest)
		}
	})

	t.Run("60 years monthly from Jan 31", func(t *testing.T) {
		s, err := schedule.ParseISO8601("R/1970-01-31T00:00:00Z/P1M")
		if err != nil {
			t.Fatal(err)
		}
		clk := clock.NewFake(time.Date(2030, 2, 15, 0, 0, 0, 0, time.UTC))
		next, ok := s.NextAfter(clk.Now())
		wantNext := time.Date(2030, 2, 28, 0, 0, 0, 0, time.UTC)
		if !ok || !next.Equal(wantNext) {
			t.Fatalf("NextAfter() = (%v, %v), want %v", next, ok, wantNext)
		}
		latest, ok := s.LatestAtOrBefore(clk.Now())
		wantLatest := time.Date(2030, 1, 31, 0, 0, 0, 0, time.UTC)
		if !ok || !latest.Equal(wantLatest) {
			t.Fatalf("LatestAtOrBefore() = (%v, %v), want %v", latest, ok, wantLatest)
		}
	})
}

func TestISO8601MisfireLatestAndNextOccurrences(t *testing.T) {
	t.Run("finite schedule R2 has 3 occurrences", func(t *testing.T) {
		s, err := schedule.ParseISO8601("R2/2030-01-01T00:00:00Z/PT1H")
		if err != nil {
			t.Fatal(err)
		}
		start := s.Start
		clk := clock.NewFake(start.Add(-time.Minute))

		if _, ok := s.LatestAtOrBefore(clk.Now()); ok {
			t.Error("expected no latest occurrence before start")
		}
		if next, ok := s.NextAfter(clk.Now()); !ok || !next.Equal(start) {
			t.Errorf("NextAfter before start = (%v, %v), want %v", next, ok, start)
		}

		clk.Advance(start.Sub(clk.Now())) // exact occurrence k=0
		if latest, ok := s.LatestAtOrBefore(clk.Now()); !ok || !latest.Equal(start) {
			t.Errorf("LatestAtOrBefore at start = (%v, %v), want %v", latest, ok, start)
		}
		if next, ok := s.NextAfter(clk.Now()); !ok || !next.Equal(start.Add(time.Hour)) {
			t.Errorf("NextAfter at start = (%v, %v), want +1h", next, ok)
		}

		clk.Advance(90 * time.Minute) // between k=1 and k=2
		if latest, ok := s.LatestAtOrBefore(clk.Now()); !ok || !latest.Equal(start.Add(time.Hour)) {
			t.Errorf("LatestAtOrBefore at +90m = (%v, %v), want +1h", latest, ok)
		}
		if next, ok := s.NextAfter(clk.Now()); !ok || !next.Equal(start.Add(2*time.Hour)) {
			t.Errorf("NextAfter at +90m = (%v, %v), want +2h", next, ok)
		}

		clk.Advance(210 * time.Minute) // after last occurrence k=2 (+5h)
		if latest, ok := s.LatestAtOrBefore(clk.Now()); !ok || !latest.Equal(start.Add(2*time.Hour)) {
			t.Errorf("LatestAtOrBefore after end = (%v, %v), want +2h", latest, ok)
		}
		if _, ok := s.NextAfter(clk.Now()); ok {
			t.Error("expected no NextAfter past final occurrence")
		}
	})

	t.Run("one-off schedule R0", func(t *testing.T) {
		s, err := schedule.ParseISO8601("R0/2030-01-01T00:00:00Z")
		if err != nil {
			t.Fatal(err)
		}
		clk := clock.NewFake(s.Start.Add(-time.Second))
		if next, ok := s.NextAfter(clk.Now()); !ok || !next.Equal(s.Start) {
			t.Errorf("NextAfter before start = (%v, %v), want start", next, ok)
		}
		clk.Advance(time.Second)
		if latest, ok := s.LatestAtOrBefore(clk.Now()); !ok || !latest.Equal(s.Start) {
			t.Errorf("LatestAtOrBefore at start = (%v, %v), want start", latest, ok)
		}
		if _, ok := s.NextAfter(clk.Now()); ok {
			t.Error("expected no NextAfter at or after one-off start")
		}
	})
}

func TestISO8601MatchesReferenceImplementation(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	cfg := &quick.Config{MaxCount: 400, Rand: rng}

	prop := func(seed uint64) bool {
		r := rand.New(rand.NewSource(int64(seed)))

		// Build a random start time between 2020 and 2035 with random fixed offset.
		year := 2020 + r.Intn(16)
		month := time.Month(1 + r.Intn(12))
		day := 1 + r.Intn(31)
		maxDay := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
		if day > maxDay {
			day = maxDay
		}
		offsetHours := r.Intn(25) - 12
		loc := time.FixedZone("off", offsetHours*3600)
		start := time.Date(year, month, day, r.Intn(24), r.Intn(60), r.Intn(60), r.Intn(2)*500_000_000, loc)

		// Build a random non-zero duration (fixed, calendar, or mixed).
		var d schedule.Duration
		switch r.Intn(4) {
		case 0: // pure fixed
			d.Days = r.Intn(4)
			d.Hours = r.Intn(12)
			d.Minutes = r.Intn(60)
			d.Seconds = 1 + r.Intn(59)
		case 1: // pure months/years
			d.Years = r.Intn(3)
			d.Months = 1 + r.Intn(11)
		case 2: // mixed calendar + fixed
			d.Months = 1 + r.Intn(4)
			d.Days = r.Intn(5)
			d.Hours = r.Intn(24)
		case 3: // weeks
			d.Weeks = 1 + r.Intn(4)
		}

		// Random repeats: unlimited, 0, or 1..15.
		repeats := int64(-1)
		switch r.Intn(3) {
		case 1:
			repeats = 0
		case 2:
			repeats = int64(1 + r.Intn(15))
		}

		s := schedule.ISO8601{
			Repeats:  repeats,
			Start:    start,
			Interval: d,
		}

		// Pick a fake-clock reference time anywhere from before start up to ~20 steps ahead.
		var ref time.Time
		if r.Intn(5) == 0 {
			ref = start.Add(-time.Duration(1+r.Intn(3600)) * time.Second)
		} else {
			steps := int64(r.Intn(20))
			if s.OneOff() {
				ref = start.Add(time.Duration(r.Intn(10)) * time.Hour)
			} else {
				base, _ := referenceOccurrence(schedule.ISO8601{Repeats: -1, Start: start, Interval: d}, steps)
				jitter := time.Duration(r.Intn(3)-1) * 500 * time.Millisecond
				ref = base.Add(jitter)
			}
		}
		clk := clock.NewFake(ref)
		now := clk.Now()

		gotNext, gotNextOK := s.NextAfter(now)
		wantNext, wantK, wantNextOK := referenceNextAfter(s, now)
		if gotNextOK != wantNextOK || (gotNextOK && !gotNext.Equal(wantNext)) {
			t.Errorf("NextAfter mismatch for start=%v d=%s rep=%d ref=%v: got (%v,%v) want (%v,%v)",
				start, d, repeats, now, gotNext, gotNextOK, wantNext, wantNextOK)
			return false
		}

		gotLatest, gotLatestOK := s.LatestAtOrBefore(now)
		wantLatest, wantLatestOK := referenceLatestAtOrBefore(s, now)
		if gotLatestOK != wantLatestOK || (gotLatestOK && !gotLatest.Equal(wantLatest)) {
			t.Errorf("LatestAtOrBefore mismatch for start=%v d=%s rep=%d ref=%v: got (%v,%v) want (%v,%v)",
				start, d, repeats, now, gotLatest, gotLatestOK, wantLatest, wantLatestOK)
			return false
		}

		// Property invariants:
		// 1. NextAfter is strictly after ref and is an actual occurrence of s.
		if gotNextOK {
			if !gotNext.After(now) {
				t.Errorf("NextAfter %v is not strictly after %v", gotNext, now)
				return false
			}
			occ, ok := s.Occurrence(wantK)
			if !ok || !occ.Equal(gotNext) {
				t.Errorf("NextAfter %v does not match Occurrence(%d) = (%v, %v)", gotNext, wantK, occ, ok)
				return false
			}
		}
		// 2. LatestAtOrBefore is at or before ref.
		if gotLatestOK && gotLatest.After(now) {
			t.Errorf("LatestAtOrBefore %v is after %v", gotLatest, now)
			return false
		}
		// 3. No occurrence lies between ref and NextAfter.
		if gotLatestOK && gotNextOK {
			nextFromLatest, ok := s.NextAfter(gotLatest)
			if !ok || !nextFromLatest.Equal(gotNext) {
				t.Errorf("NextAfter(LatestAtOrBefore=%v) = (%v, %v), want %v", gotLatest, nextFromLatest, ok, gotNext)
				return false
			}
		} else if !gotLatestOK && gotNextOK && !gotNext.Equal(s.Start) {
			t.Errorf("when ref is before start, NextAfter = %v, want Start = %v", gotNext, s.Start)
			return false
		}
		return true
	}

	if err := quick.Check(prop, cfg); err != nil {
		t.Fatal(err)
	}
}

func TestISO8601OccurrenceBoundariesAndOverflow(t *testing.T) {
	t.Run("negative and past-repeat indices return false", func(t *testing.T) {
		s, err := schedule.ParseISO8601("R2/2030-01-01T00:00:00Z/PT1H")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := s.Occurrence(-1); ok {
			t.Error("Occurrence(-1) = ok, want false")
		}
		if _, ok := s.Occurrence(3); ok {
			t.Error("Occurrence(3) for R2 = ok, want false")
		}
	})

	t.Run("calendar overflow past year 9999 returns latest valid occurrence", func(t *testing.T) {
		s, err := schedule.ParseISO8601("R/2030-01-01T00:00:00Z/P5000Y")
		if err != nil {
			t.Fatal(err)
		}
		clk := clock.NewFake(time.Date(9000, 1, 1, 0, 0, 0, 0, time.UTC))
		if _, ok := s.NextAfter(clk.Now()); ok {
			t.Error("NextAfter past year 9999 overflow = ok, want false")
		}
		latest, ok := s.LatestAtOrBefore(clk.Now())
		want := time.Date(7030, 1, 1, 0, 0, 0, 0, time.UTC)
		if !ok || !latest.Equal(want) {
			t.Errorf("LatestAtOrBefore = (%v, %v), want (%v, true)", latest, ok, want)
		}
	})

	t.Run("fixed interval with ref past year 9999 returns last valid year-9999 occurrence", func(t *testing.T) {
		s, err := schedule.ParseISO8601("R/2030-01-01T00:00:00Z/P1D")
		if err != nil {
			t.Fatal(err)
		}
		clk := clock.NewFake(time.Date(10000, 6, 1, 0, 0, 0, 0, time.UTC))
		if _, ok := s.NextAfter(clk.Now()); ok {
			t.Error("NextAfter in year 10000 = ok, want false")
		}
		latest, ok := s.LatestAtOrBefore(clk.Now())
		want := time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
		if !ok || !latest.Equal(want) {
			t.Errorf("LatestAtOrBefore in year 10000 = (%v, %v), want (%v, true)", latest, ok, want)
		}
	})

	t.Run("maximum representable Go time still resolves finite and unlimited schedules", func(t *testing.T) {
		finite, err := schedule.ParseISO8601("R2/1969-01-01T00:00:00Z/PT1H")
		if err != nil {
			t.Fatal(err)
		}
		// Maximum valid future time.Time in Go (math.MaxInt64 minus Unix-to-internal epoch offset).
		hugeRef := time.Unix(math.MaxInt64-62135596800, 0).UTC()
		if _, ok := finite.NextAfter(hugeRef); ok {
			t.Error("finite NextAfter(maxTime) = ok, want false")
		}
		latest, ok := finite.LatestAtOrBefore(hugeRef)
		want := time.Date(1969, 1, 1, 2, 0, 0, 0, time.UTC)
		if !ok || !latest.Equal(want) {
			t.Errorf("finite LatestAtOrBefore(maxTime) = (%v, %v), want (%v, true)", latest, ok, want)
		}

		unlimited, err := schedule.ParseISO8601("R/1969-01-01T00:00:00Z/P1D")
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := unlimited.NextAfter(hugeRef); ok {
			t.Error("unlimited NextAfter(maxTime) = ok, want false")
		}
		latestUnlim, ok := unlimited.LatestAtOrBefore(hugeRef)
		wantUnlim := time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
		if !ok || !latestUnlim.Equal(wantUnlim) {
			t.Errorf("unlimited LatestAtOrBefore(maxTime) = (%v, %v), want (%v, true)", latestUnlim, ok, wantUnlim)
		}
	})
}

func BenchmarkISO8601NextAfter(b *testing.B) {
	fixed, err := schedule.ParseISO8601("R/1970-01-01T00:00:00Z/PT1S")
	if err != nil {
		b.Fatal(err)
	}
	cal, err := schedule.ParseISO8601("R/1970-01-31T00:00:00Z/P1M")
	if err != nil {
		b.Fatal(err)
	}
	clk := clock.NewFake(time.Date(2030, 6, 15, 12, 34, 56, 0, time.UTC))
	ref := clk.Now()

	b.Run("fixed 60y 1s", func(b *testing.B) {
		for range b.N {
			_, _ = fixed.NextAfter(ref)
		}
	})
	b.Run("calendar 60y monthly", func(b *testing.B) {
		for range b.N {
			_, _ = cal.NextAfter(ref)
		}
	})
}
