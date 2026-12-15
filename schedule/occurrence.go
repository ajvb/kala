package schedule

import (
	"math"
	"time"
)

const (
	maxOccurrenceYear = 9999
	leapDiv4          = 4
	leapDiv100        = 100
	leapDiv400        = 400
	daysFebNormal     = 28
	daysFebLeap       = 29
	daysShortMonth    = 30
	daysLongMonth     = 31
	calendarBoundPad  = 2
	midpointDivisor   = 2
)

// Occurrence returns the k-th occurrence of s (0-based, anchored to s.Start)
// and true, or (time.Time{}, false) if k is negative, exceeds s.Repeats, or
// overflows representable dates.
//
// Years and months are applied from s.Start with day-of-month clamping to the
// last day of the target month; days, weeks, and clock units are applied after
// calendar units in s.Start's fixed offset.
func (s ISO8601) Occurrence(k int64) (time.Time, bool) {
	if k < 0 {
		return time.Time{}, false
	}
	if s.Repeats >= 0 && k > s.Repeats {
		return time.Time{}, false
	}
	if k == 0 {
		return s.Start, true
	}
	return addScaledDuration(s.Start, s.Interval, k)
}

// NextAfter returns the earliest occurrence of s strictly after ref, or
// (time.Time{}, false) if no such occurrence exists.
func (s ISO8601) NextAfter(ref time.Time) (time.Time, bool) {
	k, ok := s.indexAfter(ref)
	if !ok {
		return time.Time{}, false
	}
	return s.Occurrence(k)
}

// LatestAtOrBefore returns the latest occurrence of s at or before ref, or
// (time.Time{}, false) if ref is before s.Start.
func (s ISO8601) LatestAtOrBefore(ref time.Time) (time.Time, bool) {
	if ref.Before(s.Start) {
		return time.Time{}, false
	}
	if s.Repeats == 0 {
		return s.Start, true
	}
	k, _ := s.indexAfter(ref)
	if k <= 0 {
		return time.Time{}, false
	}
	return s.Occurrence(k - 1)
}

// indexAfter returns the smallest occurrence index k >= 0 such that
// Occurrence(k) is strictly after ref (or overflows, or exceeds s.Repeats),
// and reports whether k itself is a valid occurrence of s.
func (s ISO8601) indexAfter(ref time.Time) (int64, bool) {
	if s.Start.After(ref) {
		return 0, true
	}
	if s.Repeats == 0 || s.Interval.IsZero() {
		return 1, false
	}
	if !s.Interval.HasCalendarUnits() {
		return s.fixedIndexAfter(ref)
	}
	return s.calendarIndexAfter(ref)
}

func (s ISO8601) fixedIndexAfter(ref time.Time) (int64, bool) {
	stepSec, ok := fixedStepSeconds(s.Interval)
	if !ok || stepSec <= 0 {
		return 1, false
	}
	if s.Repeats >= 0 {
		if last, valid := addScaledDuration(s.Start, s.Interval, s.Repeats); valid && !last.After(ref) {
			return s.Repeats + 1, false
		}
	}
	diffSec, ok := subInt64(ref.Unix(), s.Start.Unix())
	if !ok {
		return s.findFirstOverflowFixed(stepSec), false
	}
	if diffSec < 0 {
		return 0, false
	}
	k := diffSec / stepSec
	if s.Repeats >= 0 && k > s.Repeats {
		k = s.Repeats
	}
	for {
		t, valid := addScaledDuration(s.Start, s.Interval, k)
		if !valid {
			return s.findFirstInvalid(k), false
		}
		if t.After(ref) {
			break
		}
		if k == math.MaxInt64 {
			return k, false
		}
		k++
	}
	for k > 0 {
		prev, valid := addScaledDuration(s.Start, s.Interval, k-1)
		if !valid || !prev.After(ref) {
			break
		}
		k--
	}
	if s.Repeats >= 0 && k > s.Repeats {
		return s.Repeats + 1, false
	}
	return k, true
}

// findFirstOverflowFixed returns the smallest k >= 1 where addScaledDuration
// exceeds maxOccurrenceYear for a fixed-step interval.
func (s ISO8601) findFirstOverflowFixed(stepSec int64) int64 {
	maxEnd := time.Date(maxOccurrenceYear+1, time.January, 1, 0, 0, 0, 0, time.UTC)
	diffSec, ok := subInt64(maxEnd.Unix(), s.Start.Unix())
	if !ok || diffSec <= 0 {
		return 1
	}
	hi := diffSec/stepSec + calendarBoundPad
	if s.Repeats >= 0 && hi > s.Repeats {
		hi = s.Repeats
	}
	return s.findFirstInvalid(hi)
}

// findFirstInvalid binary-searches [1, hi] for the smallest k whose occurrence
// overflows representable dates.
func (s ISO8601) findFirstInvalid(hi int64) int64 {
	lo := int64(1)
	for lo < hi {
		mid := lo + (hi-lo)/midpointDivisor
		if _, valid := addScaledDuration(s.Start, s.Interval, mid); valid {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func (s ISO8601) calendarIndexAfter(ref time.Time) (int64, bool) {
	stepMonths, ok := calendarStepMonths(s.Interval)
	if !ok || stepMonths <= 0 {
		return 1, false
	}
	if s.Repeats >= 0 {
		if last, valid := addScaledDuration(s.Start, s.Interval, s.Repeats); valid && !last.After(ref) {
			return s.Repeats + 1, false
		}
	}
	refInLoc := ref.In(s.Start.Location())
	diffMonths := (int64(refInLoc.Year())-int64(s.Start.Year()))*monthsPerYear +
		int64(refInLoc.Month()-s.Start.Month())
	if diffMonths < 0 {
		diffMonths = 0
	}
	hi := diffMonths/stepMonths + calendarBoundPad
	if s.Repeats >= 0 && hi > s.Repeats {
		hi = s.Repeats
	}
	// Ensure hi is strictly after ref (or overflows, which is past any valid ref).
	if t, valid := addScaledDuration(s.Start, s.Interval, hi); valid && !t.After(ref) {
		if s.Repeats >= 0 {
			return s.Repeats + 1, false
		}
		hi++
	}
	lo := int64(1)
	for lo < hi {
		mid := lo + (hi-lo)/midpointDivisor
		t, valid := addScaledDuration(s.Start, s.Interval, mid)
		if !valid || t.After(ref) {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	if s.Repeats >= 0 && lo > s.Repeats {
		return s.Repeats + 1, false
	}
	if _, valid := addScaledDuration(s.Start, s.Interval, lo); !valid {
		return lo, false
	}
	return lo, true
}

func addScaledDuration(start time.Time, d Duration, k int64) (time.Time, bool) {
	t := start
	if d.HasCalendarUnits() {
		stepMonths, ok := calendarStepMonths(d)
		if !ok {
			return time.Time{}, false
		}
		totalMonths, ok := mulInt64(k, stepMonths)
		if !ok {
			return time.Time{}, false
		}
		startMonth0 := int64(start.Year())*monthsPerYear + int64(start.Month()-1)
		targetMonth0, ok := addInt64(startMonth0, totalMonths)
		if !ok || targetMonth0 < 0 {
			return time.Time{}, false
		}
		targetYear := targetMonth0 / monthsPerYear
		if targetYear > maxOccurrenceYear {
			return time.Time{}, false
		}
		targetMonth := time.Month(targetMonth0%monthsPerYear + 1)
		day := min(start.Day(), daysInMonth(int(targetYear), targetMonth))
		t = time.Date(
			int(targetYear), targetMonth, day,
			start.Hour(), start.Minute(), start.Second(), start.Nanosecond(),
			start.Location(),
		)
	}

	stepSec, ok := fixedStepSeconds(d)
	if !ok {
		return time.Time{}, false
	}
	if stepSec > 0 {
		totalSec, ok := mulInt64(k, stepSec)
		if !ok {
			return time.Time{}, false
		}
		targetUnix, ok := addInt64(t.Unix(), totalSec)
		if !ok {
			return time.Time{}, false
		}
		t = time.Unix(targetUnix, int64(t.Nanosecond())).In(start.Location())
		if t.Year() > maxOccurrenceYear {
			return time.Time{}, false
		}
	}
	return t, true
}

func calendarStepMonths(d Duration) (int64, bool) {
	if d.Years < 0 || d.Months < 0 {
		return 0, false
	}
	yearMonths, ok := mulInt64(int64(d.Years), monthsPerYear)
	if !ok {
		return 0, false
	}
	return addInt64(yearMonths, int64(d.Months))
}

func fixedStepSeconds(d Duration) (int64, bool) {
	if d.Weeks < 0 || d.Days < 0 || d.Hours < 0 || d.Minutes < 0 || d.Seconds < 0 {
		return 0, false
	}
	weekDays, ok := mulInt64(int64(d.Weeks), daysPerWeek)
	if !ok {
		return 0, false
	}
	totalDays, ok := addInt64(int64(d.Days), weekDays)
	if !ok {
		return 0, false
	}
	daySec, ok := mulInt64(totalDays, secondsPerDay)
	if !ok {
		return 0, false
	}
	hourSec, ok := mulInt64(int64(d.Hours), secondsPerHour)
	if !ok {
		return 0, false
	}
	minSec, ok := mulInt64(int64(d.Minutes), secondsPerMinute)
	if !ok {
		return 0, false
	}
	sum, ok := addInt64(daySec, hourSec)
	if !ok {
		return 0, false
	}
	sum, ok = addInt64(sum, minSec)
	if !ok {
		return 0, false
	}
	return addInt64(sum, int64(d.Seconds))
}

func daysInMonth(year int, m time.Month) int {
	switch m {
	case time.February:
		if isLeapYear(year) {
			return daysFebLeap
		}
		return daysFebNormal
	case time.April, time.June, time.September, time.November:
		return daysShortMonth
	default:
		return daysLongMonth
	}
}

func isLeapYear(year int) bool {
	return (year%leapDiv4 == 0 && year%leapDiv100 != 0) || year%leapDiv400 == 0
}

func addInt64(a, b int64) (int64, bool) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
		return 0, false
	}
	return a + b, true
}

func subInt64(a, b int64) (int64, bool) {
	if (b < 0 && a > math.MaxInt64+b) || (b > 0 && a < math.MinInt64+b) {
		return 0, false
	}
	return a - b, true
}

func mulInt64(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	if a > 0 && b > 0 && a > math.MaxInt64/b {
		return 0, false
	}
	if a < 0 || b < 0 {
		return 0, false
	}
	return a * b, true
}
