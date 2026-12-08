package tiffin

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Market decides the currency, the time zone the cut-off is read in and the
// wording on a bill. Nothing else differs between India and the Philippines.
type Market string

const (
	India       Market = "IN"
	Philippines Market = "PH"
)

// Currency is INR or PHP.
func (m Market) Currency() string {
	if m == Philippines {
		return "PHP"
	}
	return "INR"
}

// Location is the market's civil time. Neither country observes daylight
// saving, so a fixed offset is exact and needs no tz database on the machine.
func (m Market) Location() *time.Location {
	if m == Philippines {
		return time.FixedZone("PHT", 8*3600)
	}
	return time.FixedZone("IST", 5*3600+30*60)
}

// Business is the kitchen's own settings.
type Business struct {
	Name    string `json:"name"`
	Market  Market `json:"market"`
	Address string `json:"address"`
	Phone   string `json:"phone"`
	// FoodLicence is the FSSAI licence or registration number (IN) or the
	// sanitary permit / LTO reference (PH), printed on every bill.
	FoodLicence string `json:"foodLicence"`
	// TaxID is the GSTIN (IN) or TIN (PH), printed on bills when set.
	TaxID string `json:"taxId"`
	// TaxLabel and TaxBps are the owner's own figures. The tool ships no rate:
	// whether a tiffin service charges GST or VAT, and at what rate, depends on
	// the seller's registration. 500 bps = 5%.
	TaxLabel string `json:"taxLabel"`
	TaxBps   int    `json:"taxBps"`
	// UPIID (IN) is printed on bills as a payee address and a upi://pay link.
	UPIID string `json:"upiId"`
	// EWallet (PH) is free text such as "GCash 0917 000 0000".
	EWallet       string `json:"eWallet"`
	InvoicePrefix string `json:"invoicePrefix"`
	NextInvoice   int    `json:"nextInvoice"`
	// The cut-off: a change to day D must arrive before CutoffHour:CutoffMinute
	// on the day CutoffDaysBefore days ahead of D. 1 day at 20:00 means "by 8pm
	// the night before"; 0 days at 07:00 means "by 7am the same morning".
	CutoffDaysBefore int `json:"cutoffDaysBefore"`
	CutoffHour       int `json:"cutoffHour"`
	CutoffMinute     int `json:"cutoffMinute"`
	// Holidays are days the kitchen does not cook. Nobody is delivered to and
	// nobody is charged for them.
	Holidays []Date `json:"holidays"`
}

// Basis is how a plan is paid for.
type Basis string

const (
	// Monthly is billed in arrears per calendar month, pro rata to the plan
	// days actually delivered.
	Monthly Basis = "monthly"
	// Pack is paid in advance for a number of meal-days; a pause pushes the
	// last delivery day out rather than giving money back.
	Pack Basis = "pack"
)

// Plan is something a customer subscribes to.
type Plan struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Slots []string `json:"slots"` // e.g. ["lunch"] or ["lunch","dinner"]
	// Days[0] is Sunday, as time.Weekday counts.
	Days  [7]bool `json:"days"`
	Basis Basis   `json:"basis"`
	// Price is per subscriber unit (one tiffin) for a full month of plan days
	// on Monthly, or for one pack on Pack.
	Price    Money `json:"price"`
	PackDays int   `json:"packDays"`
	// MaxPauseDays caps paused plan days per calendar month, 0 = no cap.
	MaxPauseDays int `json:"maxPauseDays"`
}

// Pause stops deliveries From..To inclusive. A zero To means "until I say
// resume". A one-day pause is a skip.
type Pause struct {
	ID          string    `json:"id"`
	From        Date      `json:"from"`
	To          Date      `json:"to"`
	Source      string    `json:"source"` // "owner" or "customer"
	Note        string    `json:"note"`
	RequestedAt time.Time `json:"requestedAt"`
}

// Covers reports whether d falls inside the pause.
func (p Pause) Covers(d Date) bool {
	return !d.Before(p.From) && (p.To.IsZero() || !d.After(p.To))
}

// Subscription is one customer on one plan at one address.
type Subscription struct {
	ID       string `json:"id"`
	Customer string `json:"customer"`
	Phone    string `json:"phone"`
	Address  string `json:"address"`
	Route    string `json:"route"`
	Stop     int    `json:"stop"` // order on the route
	Notes    string `json:"notes"`
	PlanID   string `json:"planId"`
	Qty      int    `json:"qty"` // tiffins per slot
	Start    Date   `json:"start"`
	End      Date   `json:"end"` // last day, zero = ongoing
	// Packs is how many packs have been bought on a Pack plan.
	Packs  int     `json:"packs"`
	Pauses []Pause `json:"pauses"`
	// Token is the secret in the customer's self-serve link.
	Token string `json:"token"`
}

// Payment records how an invoice was settled.
type Payment struct {
	On     Date   `json:"on"`
	Method string `json:"method"` // UPI, GCash, Maya, cash, bank…
	Ref    string `json:"ref"`
}

// InvoiceLine is one row on a bill.
type InvoiceLine struct {
	Text   string `json:"text"`
	Amount Money  `json:"amount"`
}

// Invoice is an issued bill. It never changes once issued except to record
// the payment against it.
type Invoice struct {
	Number         string        `json:"number"`
	SubscriptionID string        `json:"subscriptionId"`
	Customer       string        `json:"customer"`
	PlanName       string        `json:"planName"`
	Month          string        `json:"month"` // YYYY-MM on Monthly, "" on Pack
	PackNo         int           `json:"packNo"`
	Issued         Date          `json:"issued"`
	Currency       string        `json:"currency"`
	Lines          []InvoiceLine `json:"lines"`
	Days           Days          `json:"days"`
	Subtotal       Money         `json:"subtotal"`
	TaxLabel       string        `json:"taxLabel"`
	TaxBps         int           `json:"taxBps"`
	Tax            Money         `json:"tax"`
	Total          Money         `json:"total"`
	Paid           *Payment      `json:"paid"`
}

// Book is everything the kitchen keeps: the one value saved to disk.
type Book struct {
	Business      Business       `json:"business"`
	Plans         []Plan         `json:"plans"`
	Subscriptions []Subscription `json:"subscriptions"`
	Invoices      []Invoice      `json:"invoices"`
	Seq           int            `json:"seq"`
}

// New is an empty book with sensible Indian defaults: an 8pm-the-night-before
// cut-off and no tax until the owner sets their own.
func New() *Book {
	b := &Book{}
	b.Normalise()
	return b
}

// Normalise fills defaults and nil slices after a load.
func (b *Book) Normalise() {
	if b.Business.Market != Philippines {
		b.Business.Market = India
	}
	if b.Business.InvoicePrefix == "" {
		b.Business.InvoicePrefix = "TF"
	}
	if b.Business.NextInvoice < 1 {
		b.Business.NextInvoice = 1
	}
	if b.Business.CutoffHour == 0 && b.Business.CutoffMinute == 0 && b.Business.CutoffDaysBefore == 0 {
		b.Business.CutoffDaysBefore, b.Business.CutoffHour = 1, 20
	}
	if b.Business.Holidays == nil {
		b.Business.Holidays = []Date{}
	}
	if b.Plans == nil {
		b.Plans = []Plan{}
	}
	if b.Subscriptions == nil {
		b.Subscriptions = []Subscription{}
	}
	if b.Invoices == nil {
		b.Invoices = []Invoice{}
	}
	for i := range b.Subscriptions {
		if b.Subscriptions[i].Pauses == nil {
			b.Subscriptions[i].Pauses = []Pause{}
		}
	}
}

func (b *Book) nextID(prefix string) string {
	b.Seq++
	return fmt.Sprintf("%s%d", prefix, b.Seq)
}

// NewToken is 128 random bits in hex: unguessable, so the link alone is the
// customer's key to their own pause screen and nobody else's.
func NewToken() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(fmt.Sprintf("crypto/rand failed: %v", err))
	}
	return hex.EncodeToString(raw[:])
}

// ---------- business ----------

// SetBusiness validates and stores the kitchen settings. The invoice counter
// is never moved backwards, so a number is never issued twice.
func (b *Book) SetBusiness(in Business) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Market != India && in.Market != Philippines {
		return fmt.Errorf("market must be IN or PH, not %q", in.Market)
	}
	if in.TaxBps < 0 || in.TaxBps > 5000 {
		return errors.New("the tax rate must be between 0 and 50 per cent")
	}
	if in.CutoffDaysBefore < 0 || in.CutoffDaysBefore > 7 {
		return errors.New("the cut-off must be between 0 and 7 days before delivery")
	}
	if in.CutoffHour < 0 || in.CutoffHour > 23 || in.CutoffMinute < 0 || in.CutoffMinute > 59 {
		return errors.New("the cut-off time must be a real time of day")
	}
	in.InvoicePrefix = strings.TrimSpace(in.InvoicePrefix)
	if in.InvoicePrefix == "" {
		in.InvoicePrefix = "TF"
	}
	if in.NextInvoice < b.Business.NextInvoice {
		in.NextInvoice = b.Business.NextInvoice
	}
	if in.TaxBps > 0 && strings.TrimSpace(in.TaxLabel) == "" {
		return errors.New("name the tax (GST, VAT…) when you set a rate")
	}
	holidays := slices.Clone(in.Holidays)
	holidays = slices.DeleteFunc(holidays, Date.IsZero)
	slices.SortFunc(holidays, func(x, y Date) int { return x.t.Compare(y.t) })
	in.Holidays = slices.CompactFunc(holidays, Date.Equal)
	b.Business = in
	b.Normalise()
	return nil
}

// IsHoliday reports whether the kitchen is closed on d.
func (b *Book) IsHoliday(d Date) bool {
	return slices.ContainsFunc(b.Business.Holidays, d.Equal)
}

// ---------- plans ----------

// Plan finds a plan by id.
func (b *Book) Plan(id string) (*Plan, bool) {
	for i := range b.Plans {
		if b.Plans[i].ID == id {
			return &b.Plans[i], true
		}
	}
	return nil, false
}

// PutPlan creates a plan (empty ID) or replaces one. Changing the price of a
// plan changes only bills issued from now on; issued bills keep their figures.
func (b *Book) PutPlan(in Plan) (Plan, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return Plan{}, errors.New("a plan needs a name")
	}
	var slots []string
	for _, s := range in.Slots {
		if s = strings.TrimSpace(strings.ToLower(s)); s != "" && !slices.Contains(slots, s) {
			slots = append(slots, s)
		}
	}
	if len(slots) == 0 {
		return Plan{}, errors.New("a plan needs at least one meal slot, such as lunch")
	}
	in.Slots = slots
	if !slices.Contains(in.Days[:], true) {
		return Plan{}, errors.New("a plan needs at least one delivery day of the week")
	}
	if in.Price <= 0 || in.Price > maxMoney {
		return Plan{}, errors.New("a plan needs a price above zero")
	}
	switch in.Basis {
	case Monthly:
		in.PackDays = 0
	case Pack:
		if in.PackDays < 1 || in.PackDays > 366 {
			return Plan{}, errors.New("a pack plan needs between 1 and 366 meal-days")
		}
	default:
		return Plan{}, fmt.Errorf("basis must be %q or %q", Monthly, Pack)
	}
	if in.MaxPauseDays < 0 || in.MaxPauseDays > 31 {
		return Plan{}, errors.New("the monthly pause cap must be 0 (none) to 31 days")
	}
	if in.ID == "" {
		in.ID = b.nextID("p")
		b.Plans = append(b.Plans, in)
		return in, nil
	}
	existing, ok := b.Plan(in.ID)
	if !ok {
		return Plan{}, fmt.Errorf("no plan %q", in.ID)
	}
	if existing.Basis != in.Basis && b.planInUse(in.ID) {
		return Plan{}, errors.New("a plan with subscribers cannot switch between monthly and pack; make a new plan")
	}
	*existing = in
	return in, nil
}

func (b *Book) planInUse(id string) bool {
	return slices.ContainsFunc(b.Subscriptions, func(s Subscription) bool { return s.PlanID == id })
}

// DeletePlan removes a plan nobody is on.
func (b *Book) DeletePlan(id string) error {
	if b.planInUse(id) {
		return errors.New("move or remove this plan's subscribers first")
	}
	n := len(b.Plans)
	b.Plans = slices.DeleteFunc(b.Plans, func(p Plan) bool { return p.ID == id })
	if len(b.Plans) == n {
		return fmt.Errorf("no plan %q", id)
	}
	return nil
}

// ---------- subscriptions ----------

// Sub finds a subscription by id.
func (b *Book) Sub(id string) (*Subscription, bool) {
	for i := range b.Subscriptions {
		if b.Subscriptions[i].ID == id {
			return &b.Subscriptions[i], true
		}
	}
	return nil, false
}

// SubByToken finds the subscription a self-serve link belongs to.
func (b *Book) SubByToken(token string) (*Subscription, bool) {
	if len(token) != 32 {
		return nil, false
	}
	for i := range b.Subscriptions {
		if b.Subscriptions[i].Token == token {
			return &b.Subscriptions[i], true
		}
	}
	return nil, false
}

// PutSubscription creates (empty ID) or edits a subscriber. The pauses, the
// token and the packs bought are the tool's own record and are kept from the
// stored row; they change only through their own operations.
func (b *Book) PutSubscription(in Subscription) (Subscription, error) {
	in.Customer = strings.TrimSpace(in.Customer)
	in.Route = strings.TrimSpace(in.Route)
	if in.Customer == "" {
		return Subscription{}, errors.New("a subscriber needs a name")
	}
	plan, ok := b.Plan(in.PlanID)
	if !ok {
		return Subscription{}, errors.New("choose a plan")
	}
	if in.Qty < 1 || in.Qty > 500 {
		return Subscription{}, errors.New("quantity must be between 1 and 500 tiffins")
	}
	if in.Start.IsZero() {
		return Subscription{}, errors.New("a subscriber needs a start date")
	}
	if !in.End.IsZero() && in.End.Before(in.Start) {
		return Subscription{}, errors.New("the end date is before the start date")
	}
	if in.Stop < 0 {
		in.Stop = 0
	}
	if in.ID == "" {
		in.ID = b.nextID("s")
		in.Token = NewToken()
		in.Pauses = []Pause{}
		in.Packs = 0
		if plan.Basis == Pack {
			in.Packs = 1
		}
		b.Subscriptions = append(b.Subscriptions, in)
		return in, nil
	}
	existing, ok := b.Sub(in.ID)
	if !ok {
		return Subscription{}, fmt.Errorf("no subscriber %q", in.ID)
	}
	oldPlan, _ := b.Plan(existing.PlanID)
	if oldPlan != nil && oldPlan.Basis != plan.Basis {
		return Subscription{}, errors.New("a subscriber cannot move between a monthly and a pack plan; end this one and add a new one")
	}
	if err := b.lockedEdit(*existing, in); err != nil {
		return Subscription{}, err
	}
	in.Token, in.Pauses, in.Packs = existing.Token, existing.Pauses, existing.Packs
	*existing = in
	return in, nil
}

// lockedEdit refuses an edit that would change what an issued monthly bill
// counted: the plan, quantity, start or end inside an invoiced month.
func (b *Book) lockedEdit(old, in Subscription) error {
	last, ok := b.lastInvoicedMonth(old.ID)
	if !ok {
		return nil
	}
	end := last.Last()
	touches := func(d Date) bool { return !d.IsZero() && !d.After(end) }
	switch {
	case old.PlanID != in.PlanID || old.Qty != in.Qty:
		return fmt.Errorf("this subscriber is billed up to %s; end the subscription and add a new one to change plan or quantity", last.Label())
	case !old.Start.Equal(in.Start) && (touches(old.Start) || touches(in.Start)):
		return fmt.Errorf("the start date is inside %s, which is already billed", last.Label())
	case !old.End.Equal(in.End) && (touches(old.End) || touches(in.End)):
		return fmt.Errorf("the end date would fall inside %s, which is already billed", last.Label())
	}
	return nil
}

// DeleteSubscription removes a subscriber who has never been billed. One who
// has should be given an end date instead, so the bills still name someone.
func (b *Book) DeleteSubscription(id string) error {
	if slices.ContainsFunc(b.Invoices, func(inv Invoice) bool { return inv.SubscriptionID == id }) {
		return errors.New("this subscriber has bills; set an end date instead of deleting")
	}
	n := len(b.Subscriptions)
	b.Subscriptions = slices.DeleteFunc(b.Subscriptions, func(s Subscription) bool { return s.ID == id })
	if len(b.Subscriptions) == n {
		return fmt.Errorf("no subscriber %q", id)
	}
	return nil
}

// RotateToken issues a new self-serve link; the old one stops working.
func (b *Book) RotateToken(id string) (string, error) {
	s, ok := b.Sub(id)
	if !ok {
		return "", fmt.Errorf("no subscriber %q", id)
	}
	s.Token = NewToken()
	return s.Token, nil
}

// FirstName is what the self-serve page greets the customer with, so a
// forwarded link shows as little as possible.
func FirstName(full string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(full), " ")
	return first
}
