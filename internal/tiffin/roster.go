package tiffin

import (
	"cmp"
	"encoding/csv"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Unassigned is the route a subscriber with no route is put on, so nobody
// silently drops off the roster.
const Unassigned = "Unassigned"

// Drop is one delivery on a route.
type Drop struct {
	SubscriptionID string   `json:"subscriptionId"`
	Stop           int      `json:"stop"`
	Customer       string   `json:"customer"`
	Phone          string   `json:"phone"`
	Address        string   `json:"address"`
	Notes          string   `json:"notes"`
	Plan           string   `json:"plan"`
	Slots          []string `json:"slots"`
	Qty            int      `json:"qty"`
}

// Route is one rider's run for the day.
type Route struct {
	Name    string `json:"name"`
	Drops   []Drop `json:"drops"`
	Tiffins int    `json:"tiffins"`
}

// SlotCount is how many to cook for a meal slot.
type SlotCount struct {
	Slot  string `json:"slot"`
	Count int    `json:"count"`
}

// Held is a subscriber who would normally be on today's roster but is not.
type Held struct {
	Customer string `json:"customer"`
	Route    string `json:"route"`
	Reason   Reason `json:"reason"`
}

// Roster is the day's who-gets-what-where.
type Roster struct {
	Date    Date        `json:"date"`
	Holiday bool        `json:"holiday"`
	Routes  []Route     `json:"routes"`
	Kitchen []SlotCount `json:"kitchen"`
	Drops   int         `json:"drops"`
	Held    []Held      `json:"held"`
}

// Roster lists every delivery on d by route, in stop order, with the kitchen's
// cook count per meal slot and the subscribers held back by a pause or a
// finished pack.
func (b *Book) Roster(d Date) (Roster, error) {
	out := Roster{Date: d, Holiday: b.IsHoliday(d), Routes: []Route{}, Kitchen: []SlotCount{}, Held: []Held{}}
	routes := map[string]*Route{}
	kitchen := map[string]int{}
	for _, s := range b.Subscriptions {
		sc, err := b.Schedule(s)
		if err != nil {
			return Roster{}, err
		}
		name := cmp.Or(s.Route, Unassigned)
		switch r := sc.Status(d); r {
		case Deliver:
		case Paused, PackUsedUp:
			out.Held = append(out.Held, Held{Customer: s.Customer, Route: name, Reason: r})
			continue
		default:
			continue
		}
		rt, ok := routes[name]
		if !ok {
			rt = &Route{Name: name, Drops: []Drop{}}
			routes[name] = rt
		}
		rt.Drops = append(rt.Drops, Drop{
			SubscriptionID: s.ID, Stop: s.Stop, Customer: s.Customer, Phone: s.Phone,
			Address: s.Address, Notes: s.Notes, Plan: sc.Plan.Name, Slots: sc.Plan.Slots, Qty: s.Qty,
		})
		rt.Tiffins += s.Qty * len(sc.Plan.Slots)
		for _, slot := range sc.Plan.Slots {
			kitchen[slot] += s.Qty
		}
		out.Drops++
	}
	for _, rt := range routes {
		slices.SortFunc(rt.Drops, func(a, b Drop) int {
			return cmp.Or(cmp.Compare(a.Stop, b.Stop), strings.Compare(a.Customer, b.Customer))
		})
		out.Routes = append(out.Routes, *rt)
	}
	slices.SortFunc(out.Routes, func(a, b Route) int {
		// Unassigned goes last so it reads as the leftovers it is.
		return cmp.Or(cmp.Compare(boolInt(a.Name == Unassigned), boolInt(b.Name == Unassigned)), strings.Compare(a.Name, b.Name))
	})
	for slot, n := range kitchen {
		out.Kitchen = append(out.Kitchen, SlotCount{Slot: slot, Count: n})
	}
	slices.SortFunc(out.Kitchen, func(a, b SlotCount) int { return cmp.Compare(slotOrder(a.Slot), slotOrder(b.Slot)) })
	slices.SortFunc(out.Held, func(a, b Held) int {
		return cmp.Or(strings.Compare(a.Route, b.Route), strings.Compare(a.Customer, b.Customer))
	})
	return out, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// slotOrder puts the usual meals in the order of the day and anything else
// after them alphabetically.
func slotOrder(s string) string {
	switch s {
	case "breakfast":
		return "0"
	case "lunch":
		return "1"
	case "snacks":
		return "2"
	case "dinner":
		return "3"
	}
	return "9" + s
}

// WriteRosterCSV writes the roster as one row per drop, for printing or
// sending to a rider.
func WriteRosterCSV(w io.Writer, r Roster) error {
	cw := csv.NewWriter(w)
	rows := [][]string{{"date", "route", "stop", "customer", "phone", "address", "plan", "slots", "qty", "notes"}}
	for _, rt := range r.Routes {
		for _, d := range rt.Drops {
			rows = append(rows, []string{
				r.Date.String(), safeCell(rt.Name), strconv.Itoa(d.Stop), safeCell(d.Customer), safeCell(d.Phone),
				safeCell(d.Address), safeCell(d.Plan), strings.Join(d.Slots, "+"), strconv.Itoa(d.Qty), safeCell(d.Notes),
			})
		}
	}
	if err := cw.WriteAll(rows); err != nil {
		return err
	}
	return cw.Error()
}

// safeCell stops a spreadsheet treating a typed-in name or note as a formula.
// A phone number such as +63 917 000 0000 is left alone.
func safeCell(s string) string {
	if s != "" && s[0] == '+' && strings.Trim(s[1:], "0123456789 -") == "" {
		return s
	}
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
