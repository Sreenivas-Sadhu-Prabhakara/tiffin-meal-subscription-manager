package tiffin

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Draft is a bill worked out but not issued.
type Draft struct {
	SubscriptionID string        `json:"subscriptionId"`
	Customer       string        `json:"customer"`
	PlanName       string        `json:"planName"`
	Month          string        `json:"month"`
	Days           Days          `json:"days"`
	Lines          []InvoiceLine `json:"lines"`
	Subtotal       Money         `json:"subtotal"`
	Tax            Money         `json:"tax"`
	Total          Money         `json:"total"`
	// Invoiced is the number already issued for this month, if any.
	Invoiced string `json:"invoiced"`
}

// lastInvoicedMonth is the latest month a monthly subscriber has been billed
// for. Those days are closed: no pause, resume or date edit may reach them.
func (b *Book) lastInvoicedMonth(subID string) (Month, bool) {
	var last Month
	found := false
	for _, inv := range b.Invoices {
		if inv.SubscriptionID != subID || inv.Month == "" {
			continue
		}
		m, err := ParseMonth(inv.Month)
		if err == nil && (!found || m.First().After(last.First())) {
			last, found = m, true
		}
	}
	return last, found
}

func (b *Book) invoiceFor(subID, month string, packNo int) (*Invoice, bool) {
	for i := range b.Invoices {
		inv := &b.Invoices[i]
		if inv.SubscriptionID == subID && inv.Month == month && inv.PackNo == packNo {
			return inv, true
		}
	}
	return nil, false
}

// MonthlyDraft works out one subscriber's bill for a month: the plan price
// times the share of the month's plan days actually delivered. A full month
// costs exactly the plan price; a pause, a kitchen holiday, a mid-month start
// or a mid-month end each take their days off it.
func (b *Book) MonthlyDraft(s Subscription, m Month) (Draft, error) {
	sc, err := b.Schedule(s)
	if err != nil {
		return Draft{}, err
	}
	if sc.Plan.Basis != Monthly {
		return Draft{}, fmt.Errorf("%s is on a pack plan, which is billed per pack", s.Customer)
	}
	days := sc.CountMonth(m)
	d := Draft{SubscriptionID: s.ID, Customer: s.Customer, PlanName: sc.Plan.Name, Month: m.String(), Days: days, Lines: []InvoiceLine{}}
	if days.Scheduled == 0 || days.Delivered == 0 {
		return d, nil
	}
	full := sc.Plan.Price * Money(s.Qty)
	amount, err := Share(full, int64(days.Delivered), int64(days.Scheduled))
	if err != nil {
		return Draft{}, err
	}
	d.Lines = append(d.Lines, InvoiceLine{
		Text:   fmt.Sprintf("%s, %s: %d of %d plan days × %s", sc.Plan.Name, m.Label(), days.Delivered, days.Scheduled, tiffins(s.Qty)),
		Amount: amount,
	})
	b.totals(&d.Subtotal, &d.Tax, &d.Total, d.Lines)
	if inv, ok := b.invoiceFor(s.ID, m.String(), 0); ok {
		d.Invoiced = inv.Number
	}
	return d, nil
}

func (b *Book) totals(sub, tax, total *Money, lines []InvoiceLine) {
	*sub = 0
	for _, l := range lines {
		*sub += l.Amount
	}
	*tax = Tax(*sub, b.Business.TaxBps)
	*total = *sub + *tax
}

func tiffins(n int) string {
	if n == 1 {
		return "1 tiffin"
	}
	return fmt.Sprintf("%d tiffins", n)
}

// PreviewMonth drafts every monthly subscriber's bill for m.
func (b *Book) PreviewMonth(m Month) ([]Draft, error) {
	out := []Draft{}
	for _, s := range b.Subscriptions {
		p, ok := b.Plan(s.PlanID)
		if !ok || p.Basis != Monthly {
			continue
		}
		d, err := b.MonthlyDraft(s, m)
		if err != nil {
			return nil, err
		}
		if d.Days.Delivered > 0 || d.Invoiced != "" {
			out = append(out, d)
		}
	}
	return out, nil
}

// RunMonth issues the bills for a finished month. It is billed in arrears so
// the bill counts what was actually delivered; a month still in progress is
// refused. Running it twice issues nothing new.
func (b *Book) RunMonth(m Month, today Date) ([]Invoice, error) {
	if !m.Last().Before(today) {
		return nil, fmt.Errorf("%s has not finished; monthly plans are billed in arrears from %s", m.Label(), m.Last().AddDays(1))
	}
	drafts, err := b.PreviewMonth(m)
	if err != nil {
		return nil, err
	}
	issued := []Invoice{}
	for _, d := range drafts {
		if d.Invoiced != "" || d.Total == 0 {
			continue
		}
		inv := b.issue(d.SubscriptionID, d.Customer, d.PlanName, today, d.Lines)
		inv.Month, inv.Days = d.Month, d.Days
		b.Invoices = append(b.Invoices, inv)
		issued = append(issued, inv)
	}
	return issued, nil
}

func (b *Book) issue(subID, customer, plan string, today Date, lines []InvoiceLine) Invoice {
	inv := Invoice{
		Number:         fmt.Sprintf("%s-%04d", b.Business.InvoicePrefix, b.Business.NextInvoice),
		SubscriptionID: subID,
		Customer:       customer,
		PlanName:       plan,
		Issued:         today,
		Currency:       b.Business.Market.Currency(),
		Lines:          lines,
		TaxLabel:       b.Business.TaxLabel,
		TaxBps:         b.Business.TaxBps,
	}
	b.Business.NextInvoice++
	b.totals(&inv.Subtotal, &inv.Tax, &inv.Total, lines)
	return inv
}

// BillPacks issues a bill for every pack bought but not yet billed: the
// first pack when a subscriber is added, and each renewal after.
func (b *Book) BillPacks(subID string, today Date) ([]Invoice, error) {
	s, ok := b.Sub(subID)
	if !ok {
		return nil, fmt.Errorf("no subscriber %q", subID)
	}
	p, ok := b.Plan(s.PlanID)
	if !ok || p.Basis != Pack {
		return nil, errors.New("only a pack plan is billed per pack")
	}
	issued := []Invoice{}
	for n := 1; n <= s.Packs; n++ {
		if _, done := b.invoiceFor(s.ID, "", n); done {
			continue
		}
		line := InvoiceLine{
			Text:   fmt.Sprintf("%s, pack %d: %d meal-days × %s", p.Name, n, p.PackDays, tiffins(s.Qty)),
			Amount: p.Price * Money(s.Qty),
		}
		inv := b.issue(s.ID, s.Customer, p.Name, today, []InvoiceLine{line})
		inv.PackNo = n
		b.Invoices = append(b.Invoices, inv)
		issued = append(issued, inv)
	}
	return issued, nil
}

// RenewPack adds one more pack to a pack subscriber and bills it. The new
// meals follow straight on from the last paid one.
func (b *Book) RenewPack(subID string, today Date) ([]Invoice, error) {
	s, ok := b.Sub(subID)
	if !ok {
		return nil, fmt.Errorf("no subscriber %q", subID)
	}
	if p, ok := b.Plan(s.PlanID); !ok || p.Basis != Pack {
		return nil, errors.New("only a pack plan can be renewed")
	}
	if !s.End.IsZero() {
		return nil, errors.New("this subscription has an end date; clear it before renewing")
	}
	s.Packs++
	return b.BillPacks(subID, today)
}

// UnusedValue is what the meals still owed on a pack are worth after d, pro
// rata to the pack price: the figure a kitchen refunds or carries over when a
// pack customer stops.
func (sc Schedule) UnusedValue(d Date) Money {
	if sc.Plan.Basis != Pack || sc.Plan.PackDays == 0 {
		return 0
	}
	left := sc.MealsLeft(d)
	if left <= 0 {
		return 0
	}
	v, _ := Share(sc.Plan.Price*Money(sc.Sub.Qty), int64(left), int64(sc.Plan.PackDays))
	return v
}

// MarkPaid records a payment against an issued bill.
func (b *Book) MarkPaid(number string, pay *Payment) error {
	for i := range b.Invoices {
		if b.Invoices[i].Number != number {
			continue
		}
		if pay != nil {
			if pay.On.IsZero() {
				return errors.New("say which day it was paid")
			}
			pay.Method = strings.TrimSpace(pay.Method)
			if pay.Method == "" {
				return errors.New("say how it was paid (UPI, GCash, cash…)")
			}
		}
		b.Invoices[i].Paid = pay
		return nil
	}
	return fmt.Errorf("no bill %q", number)
}

// UPILink is a upi://pay link for an Indian bill, for the customer to tap or
// for any QR app to encode. Empty when the kitchen has no UPI ID or the bill
// is not in rupees. The tool never contacts a payment app itself.
func (b *Book) UPILink(inv Invoice) string {
	if inv.Currency != "INR" || strings.TrimSpace(b.Business.UPIID) == "" {
		return ""
	}
	q := url.Values{}
	q.Set("pa", strings.TrimSpace(b.Business.UPIID))
	q.Set("pn", b.Business.Name)
	q.Set("am", inv.Total.String())
	q.Set("cu", "INR")
	q.Set("tn", inv.Number)
	// Encode writes a space as "+", which some UPI apps show literally.
	return "upi://pay?" + strings.ReplaceAll(q.Encode(), "+", "%20")
}
