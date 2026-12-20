package schedule

import (
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	minScheduleParts = 2
	maxScheduleParts = 3
	minStartYear     = 1678
	maxStartYear     = 2262
	rfc3339NoZone    = "2006-01-02T15:04:05.999999999"
)

// ISO8601 is a parsed ISO 8601 repeating interval schedule.
//
// Repeats is -1 for an unlimited schedule ("R"), 0 for a one-off schedule
// ("R0"), or a positive repeat count N meaning the first run plus N repeats
// (N+1 total occurrences). Warnings is non-empty when a deprecated legacy form
// was accepted.
type ISO8601 struct {
	Raw      string
	Repeats  int64
	Start    time.Time
	Interval Duration
	Warnings []string
}

// Unlimited reports whether s repeats without a repeat count limit.
func (s ISO8601) Unlimited() bool {
	return s.Repeats < 0
}

// OneOff reports whether s runs at most once.
func (s ISO8601) OneOff() bool {
	return s.Repeats == 0
}

// MaxRuns returns the total number of permitted occurrences (1 for R0, N+1 for
// RN) and true, or (0, false) for an unlimited schedule or an out-of-range
// repeat count.
func (s ISO8601) MaxRuns() (int64, bool) {
	if s.Repeats < 0 || s.Repeats == math.MaxInt64 {
		return 0, false
	}
	return s.Repeats + 1, true
}

// ParseISO8601 parses an ISO 8601 repeating schedule string of the form
// R[<n>]/<start>/<duration>, or the one-off forms R0/<start> and R0/<start>/.
// Validation errors are returned as *model.ValidationErrors wrapping
// model.ErrValidation and identify the failing part of the schedule.
func ParseISO8601(raw string) (ISO8601, error) {
	parts := strings.Split(raw, "/")
	if len(parts) < minScheduleParts || len(parts) > maxScheduleParts {
		return ISO8601{}, fieldErr(partFormat, "must have the form R[<n>]/<start>/<duration> or R0/<start>")
	}

	repeats, isLegacyNeg, err := parseRepeatPart(parts[0])
	if err != nil {
		return ISO8601{}, err
	}

	start, err := parseStartPart(parts[1])
	if err != nil {
		return ISO8601{}, err
	}

	durPart := ""
	hasDurPart := len(parts) == maxScheduleParts
	if hasDurPart {
		durPart = parts[2]
	}

	interval, warnings, err := parseScheduleDuration(repeats, isLegacyNeg, hasDurPart, durPart)
	if err != nil {
		return ISO8601{}, err
	}

	return ISO8601{
		Raw:      raw,
		Repeats:  repeats,
		Start:    start,
		Interval: interval,
		Warnings: warnings,
	}, nil
}

func parseRepeatPart(part string) (repeats int64, isLegacyNeg bool, err error) {
	if part == "" || part[0] != 'R' {
		return 0, false, fieldErr(partRepeat, "must start with uppercase R")
	}
	rest := part[1:]
	if rest == "" {
		return -1, false, nil
	}
	if !isSignedASCIIInt(rest) {
		return 0, false, fieldErr(partRepeat, "repeat count must be an integer")
	}
	n, err := strconv.ParseInt(rest, base10, bitSize64)
	if err != nil || n == math.MaxInt64 {
		return 0, false, fieldErr(partRepeat, "repeat count is out of range")
	}
	if rest[0] == '-' && n == 0 {
		return 0, false, fieldErr(partRepeat, "negative zero repeat count is not allowed")
	}
	if n == -1 {
		return 0, false, fieldErr(partRepeat, "R-1 is not allowed; use R for unlimited repeats")
	}
	if n < -1 {
		return 0, true, nil
	}
	return n, false, nil
}

func isSignedASCIIInt(s string) bool {
	if s == "" {
		return false
	}
	start := 0
	if s[0] == '-' {
		if len(s) == 1 {
			return false
		}
		start = 1
	}
	for i := start; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseStartPart(part string) (time.Time, error) {
	if part == "" {
		return time.Time{}, fieldErr(partStart, "start time is required")
	}
	t, err := time.Parse(time.RFC3339Nano, part)
	if err != nil {
		t, err = time.Parse(rfc3339NoZone, part)
		if err != nil {
			return time.Time{}, fieldErr(partStart, "must be an RFC 3339 timestamp with or without a timezone")
		}
	}
	year := t.UTC().Year()
	if year >= maxStartYear || year < minStartYear {
		return time.Time{}, fieldErr(partStart, "start time year must be between 1678 and 2261")
	}
	return t, nil
}

func parseScheduleDuration(
	repeats int64,
	isLegacyNeg, hasDurPart bool,
	durPart string,
) (Duration, []string, error) {
	if isLegacyNeg {
		if !hasDurPart || durPart == "" {
			return Duration{}, nil, fieldErr(
				partDuration, "duration is required for legacy negative repeat schedules",
			)
		}
		if _, err := parseDuration(fieldSchedule, partDuration, durPart); err != nil {
			return Duration{}, nil, err
		}
		return Duration{}, []string{"negative repeat count is deprecated and runs once; use R0/<start>"}, nil
	}

	if repeats == 0 {
		if !hasDurPart || durPart == "" {
			return Duration{}, nil, nil
		}
		if _, err := parseDuration(fieldSchedule, partDuration, durPart); err != nil {
			return Duration{}, nil, err
		}
		return Duration{}, []string{"duration on R0 schedule is deprecated and ignored; use R0/<start>"}, nil
	}

	if !hasDurPart || durPart == "" {
		return Duration{}, nil, fieldErr(partDuration, "is required for repeating schedules")
	}
	dur, err := parseDuration(fieldSchedule, partDuration, durPart)
	if err != nil {
		return Duration{}, nil, err
	}
	if dur.IsZero() {
		return Duration{}, nil, fieldErr(partDuration, "must be greater than zero for repeating schedules")
	}
	return dur, nil, nil
}
