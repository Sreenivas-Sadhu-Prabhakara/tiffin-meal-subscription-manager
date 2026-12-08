// Package tiffin is the pure logic of a meal-subscription kitchen: plans,
// subscribers, pauses and skips with a cut-off, who gets a tiffin on which day,
// pro-rata bills and the daily per-route delivery roster. It does no I/O and
// reads no clock: every function that cares about "now" is handed it.
package tiffin

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Date is a calendar day with no time and no zone. A delivery happens on a
// day, a pause covers whole days, and a bill counts days, so nothing in the
// schedule needs a clock.
type Date struct{ t time.Time }

const dateLayout = "2006-01-02"

// D builds a Date. Out-of-range parts normalise the way time.Date does.
func D(y int, m time.Month, d int) Date { return Date{time.Date(y, m, d, 0, 0, 0, 0, time.UTC)} }

// DateOf is the calendar day an instant falls on in its own location.
func DateOf(t time.Time) Date { return D(t.Year(), t.Month(), t.Day()) }

// ParseDate reads YYYY-MM-DD. An empty string is the zero Date.
func ParseDate(s string) (Date, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Date{}, nil
	}
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return Date{}, fmt.Errorf("%q is not a date in the form YYYY-MM-DD", s)
	}
	return Date{t}, nil
}

// MustDate is ParseDate for tests and constants; it panics on a bad string.
func MustDate(s string) Date {
	d, err := ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

func (d Date) IsZero() bool          { return d.t.IsZero() }
func (d Date) AddDays(n int) Date    { return Date{d.t.AddDate(0, 0, n)} }
func (d Date) Weekday() time.Weekday { return d.t.Weekday() }
func (d Date) Before(o Date) bool    { return d.t.Before(o.t) }
func (d Date) After(o Date) bool     { return d.t.After(o.t) }
func (d Date) Equal(o Date) bool     { return d.t.Equal(o.t) }
func (d Date) Year() int             { return d.t.Year() }
func (d Date) Month() time.Month     { return d.t.Month() }
func (d Date) Day() int              { return d.t.Day() }
func (d Date) DaysUntil(o Date) int  { return int(o.t.Sub(d.t).Hours() / 24) }
func (d Date) Time(loc *time.Location) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, loc)
}

// String is YYYY-MM-DD, or "" for the zero Date.
func (d Date) String() string {
	if d.IsZero() {
		return ""
	}
	return d.t.Format(dateLayout)
}

func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

func (d *Date) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return fmt.Errorf("a date must be a string: %w", err)
	}
	parsed, err := ParseDate(s)
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// MaxDate is the later of two days, treating the zero Date as absent.
func MaxDate(a, b Date) Date {
	if a.IsZero() || b.After(a) {
		return b
	}
	return a
}

// Month is a calendar month, written YYYY-MM. Monthly plans bill by it.
type Month struct {
	Year  int
	Month time.Month
}

// ParseMonth reads YYYY-MM.
func ParseMonth(s string) (Month, error) {
	t, err := time.Parse("2006-01", strings.TrimSpace(s))
	if err != nil {
		return Month{}, fmt.Errorf("%q is not a month in the form YYYY-MM", s)
	}
	return Month{t.Year(), t.Month()}, nil
}

// MonthOf is the month a day falls in.
func MonthOf(d Date) Month { return Month{d.Year(), d.Month()} }

func (m Month) First() Date    { return D(m.Year, m.Month, 1) }
func (m Month) Last() Date     { return D(m.Year, m.Month+1, 0) }
func (m Month) String() string { return fmt.Sprintf("%04d-%02d", m.Year, int(m.Month)) }
func (m Month) Label() string  { return m.First().t.Format("January 2006") }
func (m Month) Next() Month    { return MonthOf(m.Last().AddDays(1)) }
func (m Month) Contains(d Date) bool {
	return !d.Before(m.First()) && !d.After(m.Last())
}
