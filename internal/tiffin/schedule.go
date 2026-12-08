package tiffin

import "fmt"

// Reason says why a subscriber does or does not get a tiffin on a day. The
// empty Reason means they do.
type Reason string

const (
	Deliver     Reason = ""
	NotStarted  Reason = "not started"
	Ended       Reason = "ended"
	OffDay      Reason = "not a plan day"
	Holiday     Reason = "kitchen holiday"
	Paused      Reason = "paused"
	PackUsedUp  Reason = "pack used up"
	packHorizon        = 3 * 366 // a pack that cannot finish inside three years is stuck behind an open pause
)

// Schedule is one subscriber's calendar: the plan they are on and, for a
// pack, the day their last paid meal goes out.
type Schedule struct {
	book *Book
	Sub  Subscription
	Plan Plan
	// PackEnd is the last delivery day of the meals bought so far. It is zero
	// when an open-ended pause means nobody can yet say.
	PackEnd Date
}

// Schedule builds the calendar for a subscription.
func (b *Book) Schedule(s Subscription) (Schedule, error) {
	p, ok := b.Plan(s.PlanID)
	if !ok {
		return Schedule{}, fmt.Errorf("subscriber %s is on a plan that no longer exists", s.Customer)
	}
	sc := Schedule{book: b, Sub: s, Plan: *p}
	if p.Basis == Pack {
		sc.PackEnd = sc.packEnd()
	}
	return sc, nil
}

// base is the day's status ignoring how many pack meals are left.
func (sc Schedule) base(d Date) Reason {
	switch {
	case d.Before(sc.Sub.Start):
		return NotStarted
	case !sc.Sub.End.IsZero() && d.After(sc.Sub.End):
		return Ended
	case !sc.Plan.Days[d.Weekday()]:
		return OffDay
	case sc.book.IsHoliday(d):
		return Holiday
	}
	for _, p := range sc.Sub.Pauses {
		if p.Covers(d) {
			return Paused
		}
	}
	return Deliver
}

// packEnd walks forward from the start counting delivery days until every
// meal bought has a day. A pause or a holiday simply pushes it later: that is
// the "extend" a pack customer is promised.
func (sc Schedule) packEnd() Date {
	want := sc.Plan.PackDays * sc.Sub.Packs
	if want <= 0 {
		return sc.Sub.Start.AddDays(-1)
	}
	count := 0
	for d, i := sc.Sub.Start, 0; i < packHorizon; d, i = d.AddDays(1), i+1 {
		switch sc.base(d) {
		case Deliver:
			count++
			if count == want {
				return d
			}
		case Ended:
			return Date{} // stopped before the pack ran out; see MealsLeft
		}
	}
	return Date{}
}

// Status is whether the subscriber gets a tiffin on d, and if not, why.
func (sc Schedule) Status(d Date) Reason {
	r := sc.base(d)
	if r != Deliver || sc.Plan.Basis != Pack {
		return r
	}
	if sc.PackEnd.IsZero() {
		if sc.MealsUsedThrough(d.AddDays(-1)) >= sc.Plan.PackDays*sc.Sub.Packs {
			return PackUsedUp
		}
		return Deliver
	}
	if d.After(sc.PackEnd) {
		return PackUsedUp
	}
	return Deliver
}

// MealsUsedThrough counts pack days delivered from the start up to and
// including d.
func (sc Schedule) MealsUsedThrough(d Date) int {
	n := 0
	for x := sc.Sub.Start; !x.After(d); x = x.AddDays(1) {
		if sc.base(x) == Deliver {
			n++
		}
	}
	return min(n, sc.Plan.PackDays*sc.Sub.Packs)
}

// MealsLeft is how many paid pack days are still to be delivered after d.
func (sc Schedule) MealsLeft(d Date) int {
	if sc.Plan.Basis != Pack {
		return 0
	}
	return sc.Plan.PackDays*sc.Sub.Packs - sc.MealsUsedThrough(d)
}

// DayView is one day of a subscriber's calendar.
type DayView struct {
	Date   Date   `json:"date"`
	Reason Reason `json:"reason"`
}

// Upcoming lists n days from from, plan days only, with their status.
func (sc Schedule) Upcoming(from Date, n int) []DayView {
	out := []DayView{}
	for d, i := from, 0; i < 62 && len(out) < n; d, i = d.AddDays(1), i+1 {
		if !sc.Plan.Days[d.Weekday()] {
			continue
		}
		out = append(out, DayView{Date: d, Reason: sc.Status(d)})
	}
	return out
}

// Days is how a month's plan days fell out for one subscriber.
type Days struct {
	Scheduled int `json:"scheduled"` // plan weekdays in the month
	Delivered int `json:"delivered"`
	Paused    int `json:"paused"`
	Holidays  int `json:"holidays"`
	Outside   int `json:"outside"` // before start or after end
}

// CountMonth classifies every plan day in m.
func (sc Schedule) CountMonth(m Month) Days {
	var out Days
	for d := m.First(); !d.After(m.Last()); d = d.AddDays(1) {
		if !sc.Plan.Days[d.Weekday()] {
			continue
		}
		out.Scheduled++
		switch sc.base(d) {
		case Deliver:
			out.Delivered++
		case Paused:
			out.Paused++
		case Holiday:
			out.Holidays++
		default:
			out.Outside++
		}
	}
	return out
}

// PausedInMonth counts plan days covered by the subscriber's pauses in m,
// with an extra pause counted too. Holidays and days outside the subscription
// are not counted against the customer.
func (sc Schedule) PausedInMonth(m Month, extra *Pause) int {
	if extra != nil {
		sc.Sub.Pauses = append(append([]Pause{}, sc.Sub.Pauses...), *extra)
	}
	return sc.CountMonth(m).Paused
}
