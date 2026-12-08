package tiffin

import (
	"errors"
	"fmt"
	"time"
)

// Cutoff is the instant after which day d can no longer be changed: the
// kitchen has bought and cooked for it by then.
func (biz Business) Cutoff(d Date) time.Time {
	day := d.AddDays(-biz.CutoffDaysBefore)
	return time.Date(day.Year(), day.Month(), day.Day(), biz.CutoffHour, biz.CutoffMinute, 0, 0, biz.Market.Location())
}

// FirstOpenDay is the earliest day that can still be changed at now. A request
// that arrives exactly on the cut-off is late.
func (biz Business) FirstOpenDay(now time.Time) Date {
	d := DateOf(now.In(biz.Market.Location()))
	for !now.Before(biz.Cutoff(d)) {
		d = d.AddDays(1)
	}
	return d
}

// CutoffRule describes the cut-off in words for the owner and the customer.
func (biz Business) CutoffRule() string {
	at := fmt.Sprintf("%02d:%02d", biz.CutoffHour, biz.CutoffMinute)
	switch biz.CutoffDaysBefore {
	case 0:
		return "by " + at + " on the day itself"
	case 1:
		return "by " + at + " the day before"
	default:
		return fmt.Sprintf("by %s, %d days before", at, biz.CutoffDaysBefore)
	}
}

// PauseRequest asks to stop deliveries From..To. A zero To is open-ended.
type PauseRequest struct {
	SubID  string `json:"subId"`
	From   Date   `json:"from"`
	To     Date   `json:"to"`
	Note   string `json:"note"`
	Source string `json:"-"`
	// Override lets the owner record a pause past the cut-off (the customer
	// rang in time but it was written down late) or beyond the monthly cap.
	// It never reaches into a billed month.
	Override bool `json:"override"`
}

// PauseResult is what happened, in words the requester can act on.
type PauseResult struct {
	Pause   *Pause `json:"pause"`
	Moved   bool   `json:"moved"`
	Message string `json:"message"`
}

// AddPause applies the cut-off, the billed-month lock, the overlap check and
// the plan's monthly cap, then records the pause.
func (b *Book) AddPause(req PauseRequest, now time.Time) (PauseResult, error) {
	s, ok := b.Sub(req.SubID)
	if !ok {
		return PauseResult{}, fmt.Errorf("no subscriber %q", req.SubID)
	}
	sc, err := b.Schedule(*s)
	if err != nil {
		return PauseResult{}, err
	}
	if req.From.IsZero() {
		return PauseResult{}, errors.New("say which day the pause starts")
	}
	if !req.To.IsZero() && req.To.Before(req.From) {
		return PauseResult{}, errors.New("the pause ends before it starts")
	}
	if !req.To.IsZero() && req.From.DaysUntil(req.To) > 366 {
		return PauseResult{}, errors.New("a pause longer than a year should be an end date instead")
	}

	result := PauseResult{}
	from := req.From
	open := b.Business.FirstOpenDay(now)
	if !req.Override {
		if !req.To.IsZero() && req.To.Before(open) {
			return PauseResult{}, fmt.Errorf("too late: the cut-off is %s, so the earliest day that can still change is %s", b.Business.CutoffRule(), open)
		}
		if from.Before(open) {
			result.Moved = true
			result.Message = fmt.Sprintf("Past the cut-off (%s): deliveries before %s go ahead as planned. ", b.Business.CutoffRule(), open)
			from = open
		}
	}
	from = MaxDate(from, s.Start)
	if last, ok := b.lastInvoicedMonth(s.ID); ok && !from.After(last.Last()) {
		return PauseResult{}, fmt.Errorf("%s is already billed; a pause can start from %s at the earliest", last.Label(), last.Last().AddDays(1))
	}
	p := Pause{From: from, To: req.To, Note: req.Note, Source: req.Source, RequestedAt: now.UTC()}
	for _, other := range s.Pauses {
		if overlaps(p, other) {
			return PauseResult{}, fmt.Errorf("already paused %s; resume or change that pause instead", describe(other))
		}
	}
	if !p.To.IsZero() && !anyDelivery(sc, p) {
		return PauseResult{}, fmt.Errorf("there is no delivery between %s and %s to pause", p.From, p.To)
	}
	if limit := sc.Plan.MaxPauseDays; limit > 0 && !req.Override {
		if p.To.IsZero() {
			return PauseResult{}, fmt.Errorf("this plan allows up to %d paused days a month; give the pause an end date", limit)
		}
		for m := MonthOf(p.From); !m.First().After(p.To); m = m.Next() {
			if n := sc.PausedInMonth(m, &p); n > limit {
				return PauseResult{}, fmt.Errorf("this plan allows up to %d paused days a month and %s would have %d", limit, m.Label(), n)
			}
		}
	}

	p.ID = b.nextID("z")
	s.Pauses = append(s.Pauses, p)
	result.Pause = &s.Pauses[len(s.Pauses)-1]
	result.Message += "Paused " + describe(p) + "."
	if sc.Plan.Basis == Pack {
		if after, _ := b.Schedule(*s); !after.PackEnd.IsZero() {
			result.Message += fmt.Sprintf(" The pack now runs to %s.", after.PackEnd)
		}
	}
	return result, nil
}

// EndPause brings deliveries back from resumeOn (zero = the first day the
// cut-off still allows). Resuming on or before the pause's first day cancels
// the pause outright.
func (b *Book) EndPause(subID, pauseID string, resumeOn Date, override bool, now time.Time) (PauseResult, error) {
	s, ok := b.Sub(subID)
	if !ok {
		return PauseResult{}, fmt.Errorf("no subscriber %q", subID)
	}
	idx := -1
	for i := range s.Pauses {
		if s.Pauses[i].ID == pauseID {
			idx = i
		}
	}
	if idx < 0 {
		return PauseResult{}, fmt.Errorf("no pause %q on this subscriber", pauseID)
	}
	p := s.Pauses[idx]
	result := PauseResult{}
	open := b.Business.FirstOpenDay(now)
	if resumeOn.IsZero() {
		resumeOn = open
	}
	if !override && resumeOn.Before(open) {
		result.Moved = true
		result.Message = fmt.Sprintf("Past the cut-off (%s): the earliest delivery that can be added back is %s. ", b.Business.CutoffRule(), open)
		resumeOn = open
	}
	if !p.To.IsZero() && resumeOn.After(p.To) {
		return PauseResult{}, fmt.Errorf("this pause already ends on %s", p.To)
	}
	if last, ok := b.lastInvoicedMonth(s.ID); ok && !MaxDate(resumeOn, p.From).After(last.Last()) {
		return PauseResult{}, fmt.Errorf("%s is already billed, so its paused days stay paused", last.Label())
	}
	if !resumeOn.After(p.From) {
		s.Pauses = append(s.Pauses[:idx], s.Pauses[idx+1:]...)
		result.Message += "Pause " + describe(p) + " cancelled."
		return result, nil
	}
	s.Pauses[idx].To = resumeOn.AddDays(-1)
	result.Pause = &s.Pauses[idx]
	result.Message += fmt.Sprintf("Deliveries resume on %s.", resumeOn)
	return result, nil
}

func overlaps(a, b Pause) bool {
	aEndsBefore := !a.To.IsZero() && a.To.Before(b.From)
	bEndsBefore := !b.To.IsZero() && b.To.Before(a.From)
	return !aEndsBefore && !bEndsBefore
}

func anyDelivery(sc Schedule, p Pause) bool {
	for d := p.From; !d.After(p.To); d = d.AddDays(1) {
		if sc.base(d) == Deliver {
			return true
		}
	}
	return false
}

func describe(p Pause) string {
	switch {
	case p.To.IsZero():
		return "from " + p.From.String() + " until resumed"
	case p.To.Equal(p.From):
		return "on " + p.From.String()
	default:
		return p.From.String() + " to " + p.To.String()
	}
}
