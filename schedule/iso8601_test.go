package schedule_test

import (
	"errors"
	"testing"
	"time"

	"github.com/ajvb/kala/v2/clock"
	"github.com/ajvb/kala/v2/internal/fuzzreport"
	"github.com/ajvb/kala/v2/model"
	"github.com/ajvb/kala/v2/schedule"
)

func TestParseISO8601ValidSchedules(t *testing.T) {
	plus530 := time.FixedZone("", 5*3600+30*60)
	cases := []struct {
		name      string
		raw       string
		repeats   int64
		unlimited bool
		oneOff    bool
		maxRuns   int64
		hasMax    bool
		start     time.Time
		interval  schedule.Duration
		durStr    string
	}{
		{
			name:      "unlimited hourly UTC",
			raw:       "R/2030-01-01T00:00:00Z/PT1H",
			repeats:   -1,
			unlimited: true,
			start:     time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
			interval:  schedule.Duration{Hours: 1},
			durStr:    "PT1H",
		},
		{
			name:     "finite repeat count",
			raw:      "R2/2030-01-01T00:00:00Z/P1DT30M",
			repeats:  2,
			maxRuns:  3,
			hasMax:   true,
			start:    time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
			interval: schedule.Duration{Days: 1, Minutes: 30},
			durStr:   "P1DT30M",
		},
		{
			name:     "one-off without trailing slash",
			raw:      "R0/2030-01-01T00:00:00Z",
			repeats:  0,
			oneOff:   true,
			maxRuns:  1,
			hasMax:   true,
			start:    time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
			interval: schedule.Duration{},
			durStr:   "PT0S",
		},
		{
			name:     "one-off with trailing slash",
			raw:      "R0/2030-01-01T00:00:00Z/",
			repeats:  0,
			oneOff:   true,
			maxRuns:  1,
			hasMax:   true,
			start:    time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
			interval: schedule.Duration{},
			durStr:   "PT0S",
		},
		{
			name:      "start without timezone defaults to UTC",
			raw:       "R/2030-06-15T08:30:45/P2W",
			repeats:   -1,
			unlimited: true,
			start:     time.Date(2030, 6, 15, 8, 30, 45, 0, time.UTC),
			interval:  schedule.Duration{Weeks: 2},
			durStr:    "P2W",
		},
		{
			name:      "start with fixed offset and fractional seconds",
			raw:       "R/2030-01-31T12:00:00.25+05:30/P1Y2M3DT4H5M6S",
			repeats:   -1,
			unlimited: true,
			start:     time.Date(2030, 1, 31, 12, 0, 0, 250_000_000, plus530),
			interval:  schedule.Duration{Years: 1, Months: 2, Days: 3, Hours: 4, Minutes: 5, Seconds: 6},
			durStr:    "P1Y2M3DT4H5M6S",
		},
		{
			name:      "year 2261 is accepted",
			raw:       "R/2261-12-31T23:59:59Z/PT1S",
			repeats:   -1,
			unlimited: true,
			start:     time.Date(2261, 12, 31, 23, 59, 59, 0, time.UTC),
			interval:  schedule.Duration{Seconds: 1},
			durStr:    "PT1S",
		},
		{
			name:      "start without timezone and fractional seconds defaults to UTC",
			raw:       "R/2030-06-15T08:30:45.123456789/PT1H",
			repeats:   -1,
			unlimited: true,
			start:     time.Date(2030, 6, 15, 8, 30, 45, 123_456_789, time.UTC),
			interval:  schedule.Duration{Hours: 1},
			durStr:    "PT1H",
		},
		{
			name:     "repeat max int64 minus 1 is accepted",
			raw:      "R9223372036854775806/2030-01-01T00:00:00Z/PT1S",
			repeats:  9223372036854775806,
			maxRuns:  9223372036854775807,
			hasMax:   true,
			start:    time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
			interval: schedule.Duration{Seconds: 1},
			durStr:   "PT1S",
		},
		{
			name:      "year 1678 lower bound is accepted",
			raw:       "R/1678-01-01T00:00:00Z/P1Y",
			repeats:   -1,
			unlimited: true,
			start:     time.Date(1678, 1, 1, 0, 0, 0, 0, time.UTC),
			interval:  schedule.Duration{Years: 1},
			durStr:    "P1Y",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := schedule.ParseISO8601(tc.raw)
			if err != nil {
				t.Fatalf("ParseISO8601(%q) = %v, want nil", tc.raw, err)
			}
			if got.Raw != tc.raw {
				t.Errorf("Raw = %q, want %q", got.Raw, tc.raw)
			}
			if got.Repeats != tc.repeats {
				t.Errorf("Repeats = %d, want %d", got.Repeats, tc.repeats)
			}
			if got.Unlimited() != tc.unlimited {
				t.Errorf("Unlimited() = %v, want %v", got.Unlimited(), tc.unlimited)
			}
			if got.OneOff() != tc.oneOff {
				t.Errorf("OneOff() = %v, want %v", got.OneOff(), tc.oneOff)
			}
			maxRuns, hasMax := got.MaxRuns()
			if maxRuns != tc.maxRuns || hasMax != tc.hasMax {
				t.Errorf("MaxRuns() = (%d, %v), want (%d, %v)", maxRuns, hasMax, tc.maxRuns, tc.hasMax)
			}
			if !got.Start.Equal(tc.start) {
				t.Errorf("Start = %v, want %v", got.Start, tc.start)
			}
			_, gotOff := got.Start.Zone()
			_, wantOff := tc.start.Zone()
			if gotOff != wantOff {
				t.Errorf("Start zone offset = %d, want %d", gotOff, wantOff)
			}
			if got.Interval != tc.interval {
				t.Errorf("Interval = %+v, want %+v", got.Interval, tc.interval)
			}
			if got.Interval.String() != tc.durStr {
				t.Errorf("Interval.String() = %q, want %q", got.Interval.String(), tc.durStr)
			}
			if len(got.Warnings) != 0 {
				t.Errorf("Warnings = %v, want none", got.Warnings)
			}
		})
	}
}

func TestParseISO8601LegacyFormsWarnAndRunOnce(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"negative repeat -2", "R-2/2030-01-01T00:00:00Z/PT1H"},
		{"negative repeat -5", "R-5/2030-01-01T00:00:00Z/P1D"},
		{"R0 with non-empty duration", "R0/2030-01-01T00:00:00Z/PT1H"},
		{"R0 with zero duration", "R0/2030-01-01T00:00:00Z/P0Y"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := schedule.ParseISO8601(tc.raw)
			if err != nil {
				t.Fatalf("ParseISO8601(%q) = %v, want nil", tc.raw, err)
			}
			if !got.OneOff() || got.Repeats != 0 {
				t.Errorf("got Repeats=%d OneOff=%v, want one-off (0)", got.Repeats, got.OneOff())
			}
			maxRuns, hasMax := got.MaxRuns()
			if !hasMax || maxRuns != 1 {
				t.Errorf("MaxRuns() = (%d, %v), want (1, true)", maxRuns, hasMax)
			}
			if len(got.Warnings) == 0 {
				t.Errorf("Warnings is empty for legacy schedule %q", tc.raw)
			}
		})
	}
}

func TestParseISO8601RejectsInvalidSchedulesWithFieldAndPart(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		wantPart string
	}{
		{"empty string", "", "format"},
		{"single part", "R", "format"},
		{"four parts", "R/2030-01-01T00:00:00Z/PT1H/extra", "format"},
		{"reproducer X prefix", "X/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"lowercase r", "r/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"digits only repeat", "5/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"empty repeat", "/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"XR5 prefix rejected", "XR5/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"double R", "RR5/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"non-numeric repeat", "Rabc/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"plus sign in repeat", "R+5/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"bare minus in repeat", "R-/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"R-1 rejected", "R-1/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"R-01 rejected", "R-01/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"R-0 one-off rejected", "R-0/2030-01-01T00:00:00Z", "repeat"},
		{"R-00 rejected", "R-00/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"R-0 with duration rejected", "R-0/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"repeat max int64 rejected", "R9223372036854775807/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"repeat min int64 minus 1 rejected", "R-9223372036854775809/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"repeat overflows int64", "R99999999999999999999/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"leading whitespace rejected", " R/2030-01-01T00:00:00Z/PT1H", "repeat"},
		{"empty start", "R//PT1H", "start"},
		{"bad start timestamp", "R/not-a-time/PT1H", "start"},
		{"start year 2262 rejected", "R/2262-01-01T00:00:00Z/PT1H", "start"},
		{"start year 2261 offset shifting into 2262 UTC rejected", "R/2261-12-31T23:59:59-05:00/PT1H", "start"},
		{"start year 1678 offset shifting into 1677 UTC rejected", "R/1678-01-01T00:00:00+05:00/PT1H", "start"},
		{"start year 2262 april rejected", "R/2262-04-11T23:47:17Z/PT1H", "start"},
		{"start year 9999 rejected", "R/9999-01-01T00:00:00Z/PT1H", "start"},
		{"start year 1677 rejected", "R/1677-12-31T23:59:59Z/PT1H", "start"},
		{"repeating missing duration 2 parts", "R/2030-01-01T00:00:00Z", "duration"},
		{"repeating empty duration", "R/2030-01-01T00:00:00Z/", "duration"},
		{"finite repeating empty duration", "R2/2030-01-01T00:00:00Z/", "duration"},
		{"legacy negative missing duration", "R-2/2030-01-01T00:00:00Z", "duration"},
		{"legacy negative empty duration", "R-2/2030-01-01T00:00:00Z/", "duration"},
		{"legacy negative bad duration", "R-2/2030-01-01T00:00:00Z/garbage", "duration"},
		{"R0 bad duration", "R0/2030-01-01T00:00:00Z/garbage", "duration"},
		{"repeating zero years", "R/2030-01-01T00:00:00Z/P0Y", "duration"},
		{"repeating zero seconds", "R2/2030-01-01T00:00:00Z/PT0S", "duration"},
		{"repeating zero weeks", "R/2030-01-01T00:00:00Z/P0W", "duration"},
		{"repeating all zero units", "R/2030-01-01T00:00:00Z/P0Y0M0DT0H0M0S", "duration"},
		{"duration bare P", "R/2030-01-01T00:00:00Z/P", "duration"},
		{"duration bare PW", "R/2030-01-01T00:00:00Z/PW", "duration"},
		{"duration double W", "R/2030-01-01T00:00:00Z/P1WW", "duration"},
		{"duration week in time part", "R/2030-01-01T00:00:00Z/PT1W", "duration"},
		{"duration bare PT", "R/2030-01-01T00:00:00Z/PT", "duration"},
		{"duration trailing T", "R/2030-01-01T00:00:00Z/P1DT", "duration"},
		{"duration multiple T", "R/2030-01-01T00:00:00Z/P1DT1HT1M", "duration"},
		{"duration trailing digits", "R/2030-01-01T00:00:00Z/P1D4", "duration"},
		{"duration lowercase", "R/2030-01-01T00:00:00Z/pt1h", "duration"},
		{"duration trailing whitespace", "R/2030-01-01T00:00:00Z/PT1H ", "duration"},
		{"duration mixed week and day", "R/2030-01-01T00:00:00Z/P1W2D", "duration"},
		{"duration week with prefix", "R/2030-01-01T00:00:00Z/P1D1W", "duration"},
		{"duration out of order date", "R/2030-01-01T00:00:00Z/P1M1Y", "duration"},
		{"duration duplicate date unit", "R/2030-01-01T00:00:00Z/P1D2D", "duration"},
		{"duration out of order time", "R/2030-01-01T00:00:00Z/PT1S1H", "duration"},
		{"duration unknown date unit", "R/2030-01-01T00:00:00Z/P1X", "duration"},
		{"duration unknown time unit", "R/2030-01-01T00:00:00Z/PT1X", "duration"},
		{"duration negative value", "R/2030-01-01T00:00:00Z/P-1D", "duration"},
		{"duration decimal value", "R/2030-01-01T00:00:00Z/P1.5D", "duration"},
		{"duration trailing junk", "R/2030-01-01T00:00:00Z/P1Dextra", "duration"},
		{"duration max int32 plus 1", "R/2030-01-01T00:00:00Z/P2147483648D", "duration"},
		{"duration overflow unit", "R/2030-01-01T00:00:00Z/P99999999999D", "duration"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := schedule.ParseISO8601(tc.raw)
			if err == nil {
				t.Fatalf("ParseISO8601(%q) = nil, want validation error", tc.raw)
			}
			if !errors.Is(err, model.ErrValidation) {
				t.Fatalf("error %v does not wrap model.ErrValidation", err)
			}
			var ve *model.ValidationErrors
			if !errors.As(err, &ve) || len(ve.Errors) == 0 {
				t.Fatalf("error %T is not non-empty *model.ValidationErrors", err)
			}
			fe := ve.Errors[0]
			if fe.Field != "schedule" || fe.Part != tc.wantPart {
				t.Errorf("FieldError = {Field:%q Part:%q}, want {Field:\"schedule\" Part:%q}", fe.Field, fe.Part, tc.wantPart)
			}
		})
	}
}

func FuzzParseISO8601(f *testing.F) {
	seeds := []string{
		"",
		"X/2030-01-01T00:00:00Z/PT1H",
		"R/2030-01-01T00:00:00Z/PT1H",
		"R2/2030-01-01T00:00:00Z/P1M2DT3H",
		"R0/2030-01-01T00:00:00Z",
		"R0/2030-01-01T00:00:00Z/",
		"R0/2030-01-01T00:00:00Z/PT1H",
		"R-1/2030-01-01T00:00:00Z/PT1H",
		"R-5/2030-01-01T00:00:00Z/PT1H",
		"R/2262-01-01T00:00:00Z/PT1H",
		"R/2030-01-01T00:00:00Z/P0Y",
		"R/2030-01-01T00:00:00/P2W",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	clk := clock.NewFake(time.Date(2030, 6, 1, 0, 0, 0, 0, time.UTC))
	f.Fuzz(func(t *testing.T, raw string) {
		var sched schedule.ISO8601
		var err error
		fuzzreport.NoPanic(t, "ParseISO8601", func() {
			sched, err = schedule.ParseISO8601(raw)
		})
		if err != nil {
			if !errors.Is(err, model.ErrValidation) {
				t.Fatal("ParseISO8601 returned non-validation error")
			}
			var ve *model.ValidationErrors
			if !errors.As(err, &ve) || len(ve.Errors) == 0 {
				t.Fatal("ParseISO8601 returned empty ValidationErrors")
			}
			for _, fe := range ve.Errors {
				if fe.Field == "" || fe.Part == "" {
					t.Fatal("ParseISO8601 returned FieldError with empty Field or Part")
				}
			}
			return
		}
		if sched.Start.UTC().Year() >= 2262 || sched.Start.UTC().Year() < 1678 {
			t.Fatal("ParseISO8601 accepted out-of-range start year")
		}
		if !sched.OneOff() && sched.Interval.IsZero() {
			t.Fatal("ParseISO8601 accepted zero interval on repeating schedule")
		}
		fuzzreport.NoPanic(t, "ISO8601 occurrence lookup", func() {
			now := clk.Now()
			if next, ok := sched.NextAfter(now); ok && !next.After(now) {
				t.Fatal("NextAfter returned time not strictly after reference")
			}
			if latest, ok := sched.LatestAtOrBefore(now); ok && latest.After(now) {
				t.Fatal("LatestAtOrBefore returned time after reference")
			}
		})
	})
}

func TestParseDurationDirectAndBoundaries(t *testing.T) {
	d, err := schedule.ParseDuration("P2147483647D")
	if err != nil || d.Days != 2147483647 {
		t.Fatalf("ParseDuration(maxInt32 days) = (%+v, %v), want 2147483647 days", d, err)
	}
	_, err = schedule.ParseDuration("P2147483648D")
	if !errors.Is(err, model.ErrValidation) {
		t.Fatalf("ParseDuration(maxInt32+1 days) = %v, want ErrValidation", err)
	}
	var ve *model.ValidationErrors
	if !errors.As(err, &ve) || len(ve.Errors) == 0 || ve.Errors[0].Field != "duration" {
		t.Fatalf("ParseDuration error = %v, want field \"duration\"", err)
	}
}

func FuzzParseDuration(f *testing.F) {
	for _, s := range []string{"", "P", "PT", "P0Y", "P2W", "P1Y2M3DT4H5M6S", "PT1S", "P1W2D"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		var d schedule.Duration
		var err error
		fuzzreport.NoPanic(t, "ParseDuration", func() {
			d, err = schedule.ParseDuration(raw)
		})
		if err != nil {
			if !errors.Is(err, model.ErrValidation) {
				t.Fatal("ParseDuration returned non-validation error")
			}
			return
		}
		var roundTrip schedule.Duration
		fuzzreport.NoPanic(t, "ParseDuration round-trip", func() {
			roundTrip, err = schedule.ParseDuration(d.String())
		})
		if err != nil {
			t.Fatal("ParseDuration formatted duration failed round-trip")
		}
		if roundTrip != d {
			t.Fatal("ParseDuration round-trip value mismatch")
		}
	})
}
