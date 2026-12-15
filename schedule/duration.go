package schedule

import (
	"math"
	"strconv"
	"strings"

	"github.com/ajvb/kala/v2/model"
)

const (
	fieldSchedule = "schedule"
	partFormat    = "format"
	partRepeat    = "repeat"
	partStart     = "start"
	partDuration  = "duration"

	base10           = 10
	bitSize64        = 64
	monthsPerYear    = 12
	daysPerWeek      = 7
	secondsPerMinute = 60
	secondsPerHour   = 3600
	secondsPerDay    = 86400
)

// Duration is an ISO 8601 duration decomposed into its calendar and clock
// units. All fields are non-negative.
type Duration struct {
	Years   int
	Months  int
	Weeks   int
	Days    int
	Hours   int
	Minutes int
	Seconds int
}

// IsZero reports whether every unit in d is zero.
func (d Duration) IsZero() bool {
	return d.Years == 0 && d.Months == 0 && d.Weeks == 0 && d.Days == 0 &&
		d.Hours == 0 && d.Minutes == 0 && d.Seconds == 0
}

// HasCalendarUnits reports whether d contains a year or month component.
func (d Duration) HasCalendarUnits() bool {
	return d.Years > 0 || d.Months > 0
}

// String formats d as an ISO 8601 duration string.
func (d Duration) String() string {
	if d.IsZero() {
		return "PT0S"
	}
	var b strings.Builder
	b.WriteByte('P')
	writeUnit(&b, d.Years, 'Y')
	writeUnit(&b, d.Months, 'M')
	writeUnit(&b, d.Weeks, 'W')
	writeUnit(&b, d.Days, 'D')
	if d.Hours > 0 || d.Minutes > 0 || d.Seconds > 0 {
		b.WriteByte('T')
		writeUnit(&b, d.Hours, 'H')
		writeUnit(&b, d.Minutes, 'M')
		writeUnit(&b, d.Seconds, 'S')
	}
	return b.String()
}

func writeUnit(b *strings.Builder, v int, suffix byte) {
	if v > 0 {
		b.WriteString(strconv.Itoa(v))
		b.WriteByte(suffix)
	}
}

// ParseDuration parses a strict ISO 8601 duration string such as "P1Y2M3DT4H5M6S"
// or "P2W". Errors are returned as *model.ValidationErrors wrapping
// model.ErrValidation.
func ParseDuration(raw string) (Duration, error) {
	if raw == "" || raw[0] != 'P' {
		return Duration{}, fieldErr(partDuration, "must start with P followed by at least one unit")
	}
	rest := raw[1:]
	if d, ok, err := parseWeekDuration(rest); ok || err != nil {
		return d, err
	}
	return parseStandardDuration(rest)
}

func parseWeekDuration(rest string) (Duration, bool, error) {
	if !strings.ContainsRune(rest, 'W') {
		return Duration{}, false, nil
	}
	if rest[len(rest)-1] != 'W' {
		return Duration{}, true, fieldErr(partDuration, "week duration cannot be combined with other units")
	}
	val, err := parseNonNegInt(rest[:len(rest)-1])
	if err != nil {
		return Duration{}, true, err
	}
	return Duration{Weeks: val}, true, nil
}

func parseStandardDuration(rest string) (Duration, error) {
	datePart, timePart, hasT := strings.Cut(rest, "T")
	if hasT && timePart == "" {
		return Duration{}, fieldErr(partDuration, "time designator T must be followed by at least one unit")
	}
	if datePart == "" && !hasT {
		return Duration{}, fieldErr(partDuration, "must include at least one unit")
	}

	var d Duration
	if datePart != "" {
		if err := parseDatePart(datePart, &d); err != nil {
			return Duration{}, err
		}
	}
	if hasT {
		if err := parseTimePart(timePart, &d); err != nil {
			return Duration{}, err
		}
	}
	return d, nil
}

func parseDatePart(s string, d *Duration) error {
	const (
		orderYear  = 1
		orderMonth = 2
		orderDay   = 3
	)
	lastOrder := 0
	for len(s) > 0 {
		val, unit, next, err := scanDurationUnit(s)
		if err != nil {
			return err
		}
		var order int
		switch unit {
		case 'Y':
			order = orderYear
			d.Years = val
		case 'M':
			order = orderMonth
			d.Months = val
		case 'D':
			order = orderDay
			d.Days = val
		default:
			return fieldErr(partDuration, "unexpected date unit")
		}
		if order <= lastOrder {
			return fieldErr(partDuration, "date units must appear once in Y, M, D order")
		}
		lastOrder = order
		s = next
	}
	return nil
}

func parseTimePart(s string, d *Duration) error {
	const (
		orderHour   = 1
		orderMinute = 2
		orderSecond = 3
	)
	lastOrder := 0
	for len(s) > 0 {
		val, unit, next, err := scanDurationUnit(s)
		if err != nil {
			return err
		}
		var order int
		switch unit {
		case 'H':
			order = orderHour
			d.Hours = val
		case 'M':
			order = orderMinute
			d.Minutes = val
		case 'S':
			order = orderSecond
			d.Seconds = val
		default:
			return fieldErr(partDuration, "unexpected time unit")
		}
		if order <= lastOrder {
			return fieldErr(partDuration, "time units must appear once in H, M, S order")
		}
		lastOrder = order
		s = next
	}
	return nil
}

func scanDurationUnit(s string) (val int, unit byte, rest string, err error) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i >= len(s) {
		return 0, 0, "", fieldErr(partDuration, "expected non-negative integer followed by unit")
	}
	val, err = parseNonNegInt(s[:i])
	if err != nil {
		return 0, 0, "", err
	}
	return val, s[i], s[i+1:], nil
}

func parseNonNegInt(digits string) (int, error) {
	if digits == "" {
		return 0, fieldErr(partDuration, "expected digits before unit")
	}
	for i := range len(digits) {
		if digits[i] < '0' || digits[i] > '9' {
			return 0, fieldErr(partDuration, "duration values must be non-negative integers")
		}
	}
	n, err := strconv.ParseInt(digits, base10, bitSize64)
	if err != nil || n < 0 || n > math.MaxInt32 {
		return 0, fieldErr(partDuration, "duration value is out of range")
	}
	return int(n), nil
}

func fieldErr(part, message string) error {
	var errs model.ValidationErrors
	errs.Add(fieldSchedule, part, message)
	return errs.Err()
}
