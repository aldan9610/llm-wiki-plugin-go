package wiki

import (
	"regexp"
	"strconv"
	"time"
)

var looseDateRe = regexp.MustCompile(`^(\d{4})-(\d{1,2})-(\d{1,2})$`)

// ParseDate parses the first ten characters of s as a YYYY-MM-DD date,
// mirroring wiki_lint.py's parse_date (Python strptime accepts
// non-zero-padded month and day components).
func ParseDate(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	if len(s) > 10 {
		s = s[:10]
	}
	m := looseDateRe.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, false
	}
	year, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])
	t := time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC)
	if t.Year() != year || int(t.Month()) != month || t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}

// Today returns the current local calendar date as a UTC midnight value so
// day-difference arithmetic stays whole-day exact.
func Today() time.Time {
	now := time.Now()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// DaysSince returns the number of whole days between date and today.
func DaysSince(date time.Time) int {
	return int(Today().Sub(date).Hours() / 24)
}
