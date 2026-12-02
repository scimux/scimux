package findquery

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// category says how a bound's value was written. A calendar day and a clock
// time may not be mixed in one range: their meaning is ambiguous.
type category int

const (
	catOther category = iota
	catDay            // today, yesterday, YYYY-MM-DD
	catClock          // HH:MM
)

// timeValue is one resolved bound value. For a calendar day, start is the
// start of that day and end the start of the next day; for every other form
// start and end are the same instant.
type timeValue struct {
	start, end time.Time
	prec       Precision
	cat        category
}

// instant is the bound's time. A day's until is its exclusive end, so the
// named day is included; every other until is the instant itself.
func (v timeValue) instant(isUntil bool) time.Time {
	if isUntil && v.cat == catDay {
		return v.end
	}
	return v.start
}

var (
	reISODate      = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})$`)
	reClock        = regexp.MustCompile(`^(\d{2}):(\d{2})$`)
	reDateTime     = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?(Z|[+-]\d{2}:\d{2}(?::\d{2})?)?$`)
	reShortRel     = regexp.MustCompile(`^(\d+)([smhdw])$`)
	reSpelledFull  = regexp.MustCompile(`(?i)^(\d+) (second|minute|hour|day|week)s? ago$`)
	reSpelled      = regexp.MustCompile(`(?i)^(\d+) (second|minute|hour|day|week)s? ago`)
	spelledUnitKey = map[string]string{"second": "s", "minute": "m", "hour": "h", "day": "d", "week": "w"}
	unitDuration   = map[string]time.Duration{
		"s": time.Second,
		"m": time.Minute,
		"h": time.Hour,
		"d": 24 * time.Hour,
		"w": 7 * 24 * time.Hour,
	}
)

// resolveTime reads one from:/until: value against env.Now, once. It returns a
// correction code instead of a value when the text is not a usable time.
func resolveTime(text string, env Env, loc *time.Location) (timeValue, string) {
	now := env.Now.In(loc)
	y, m, d := now.Date()
	switch strings.ToLower(text) {
	case "today":
		return dayValue(y, m, d, loc), ""
	case "yesterday":
		return dayValue(y, m, d-1, loc), ""
	}
	if g := reISODate.FindStringSubmatch(text); g != nil {
		yy, mm, dd := num(g[1]), time.Month(num(g[2])), num(g[3])
		if _, ok := localInstant(yy, mm, dd, 0, 0, 0, loc); !ok {
			return timeValue{}, CodeInvalidDate
		}
		return dayValue(yy, mm, dd, loc), ""
	}
	if g := reClock.FindStringSubmatch(text); g != nil {
		t, ok := localInstant(y, m, d, num(g[1]), num(g[2]), 0, loc)
		if !ok {
			return timeValue{}, CodeInvalidDate
		}
		return timeValue{start: t, end: t, prec: PrecisionMinute, cat: catClock}, ""
	}
	if g := reDateTime.FindStringSubmatch(text); g != nil {
		return dateTimeValue(g, loc)
	}
	if g := reShortRel.FindStringSubmatch(text); g != nil {
		return relativeValue(env.Now, g[1], unitDuration[g[2]], loc)
	}
	if g := reSpelledFull.FindStringSubmatch(text); g != nil {
		return relativeValue(env.Now, g[1], unitDuration[spelledUnitKey[strings.ToLower(g[2])]], loc)
	}
	return timeValue{}, CodeUnsupportedValue
}

// dateTimeValue resolves YYYY-MM-DDTHH:MM[:SS][Z|±HH:MM]. Without a zone the
// time is local; an explicit zone is used as written. Both must name a real
// instant, so 24:00, 02:30 in a spring gap and offsets beyond 23:59 are invalid.
func dateTimeValue(g []string, loc *time.Location) (timeValue, string) {
	zone := loc
	prec := PrecisionMinute
	sec := 0
	if g[6] != "" {
		sec = num(g[6])
		prec = PrecisionSecond
	}
	if g[7] == "Z" {
		zone = time.UTC
	} else if g[7] != "" {
		off, ok := parseOffset(g[7])
		if !ok {
			return timeValue{}, CodeInvalidDate
		}
		zone = time.FixedZone("", off)
	}
	t, ok := localInstant(num(g[1]), time.Month(num(g[2])), num(g[3]), num(g[4]), num(g[5]), sec, zone)
	if !ok {
		return timeValue{}, CodeInvalidDate
	}
	return timeValue{start: t, end: t, prec: prec, cat: catOther}, ""
}

// parseOffset reads ±HH:MM, or ±HH:MM:SS for the sub-minute offsets of
// pre-1900 local mean time, and reports whether it names a zone a clock can have.
func parseOffset(s string) (int, bool) {
	hh, mm, ss := num(s[1:3]), num(s[4:6]), 0
	if len(s) > 6 {
		ss = num(s[7:9])
	}
	if hh > 23 || mm > 59 || ss > 59 {
		return 0, false
	}
	off := hh*3600 + mm*60 + ss
	if s[0] == '-' {
		off = -off
	}
	return off, true
}

// relativeValue resolves "<n> <unit>" as an exact duration before now. n must
// be 1 through maxRelative; anything else is out of range, not invalid text.
func relativeValue(now time.Time, digits string, unit time.Duration, loc *time.Location) (timeValue, string) {
	n, err := strconv.Atoi(digits)
	if err != nil || n < 1 || n > maxRelative {
		return timeValue{}, CodeOutOfRange
	}
	t := now.Add(-time.Duration(n) * unit).In(loc)
	return timeValue{start: t, end: t, prec: PrecisionSecond, cat: catOther}, ""
}

// dayValue is the local calendar day y-m-d; the month and day may be out of
// range and are normalised (yesterday is day-1).
func dayValue(y int, m time.Month, d int, loc *time.Location) timeValue {
	return timeValue{
		start: time.Date(y, m, d, 0, 0, 0, 0, loc),
		end:   time.Date(y, m, d+1, 0, 0, 0, 0, loc),
		prec:  PrecisionDay,
		cat:   catDay,
	}
}

// localInstant builds a wall-clock time in loc and reports whether every field
// survived. Go normalises 2026-02-30 and 24:00 into other dates, and a time in
// a spring-forward gap into a later one; any of those is not a real value.
func localInstant(y int, m time.Month, d, h, mi, s int, loc *time.Location) (time.Time, bool) {
	t := time.Date(y, m, d, h, mi, s, 0, loc)
	got := [6]int{t.Year(), int(t.Month()), t.Day(), t.Hour(), t.Minute(), t.Second()}
	return t, got == [6]int{y, int(m), d, h, mi, s}
}

// num converts digits already matched by a fixed-width pattern.
func num(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
