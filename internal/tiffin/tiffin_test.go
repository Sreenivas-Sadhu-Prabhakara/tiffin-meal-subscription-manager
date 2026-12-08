package tiffin

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

var ist = India.Location()

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, ist)
	if err != nil {
		panic(err)
	}
	return t
}

var monSat = [7]bool{false, true, true, true, true, true, true}

// fixture: an Indian kitchen, 8pm-the-night-before cut-off, one monthly lunch
// plan at ₹3,000 and one 26-day pack at ₹2,600.
func fixture(t *testing.T) (*Book, Plan, Plan) {
	t.Helper()
	b := New()
	if err := b.SetBusiness(Business{Name: "Annapurna Tiffins", Market: India, CutoffDaysBefore: 1, CutoffHour: 20, InvoicePrefix: "AT", UPIID: "annapurna@okbank"}); err != nil {
		t.Fatal(err)
	}
	monthly, err := b.PutPlan(Plan{Name: "Veg lunch", Slots: []string{"Lunch"}, Days: monSat, Basis: Monthly, Price: 300000})
	if err != nil {
		t.Fatal(err)
	}
	pack, err := b.PutPlan(Plan{Name: "26-day pack", Slots: []string{"lunch", "dinner"}, Days: monSat, Basis: Pack, Price: 260000, PackDays: 26})
	if err != nil {
		t.Fatal(err)
	}
	return b, monthly, pack
}

func addSub(t *testing.T, b *Book, s Subscription) *Subscription {
	t.Helper()
	if s.Qty == 0 {
		s.Qty = 1
	}
	got, err := b.PutSubscription(s)
	if err != nil {
		t.Fatal(err)
	}
	sub, _ := b.Sub(got.ID)
	return sub
}

func TestParseMoney(t *testing.T) {
	good := map[string]Money{"3000": 300000, "3,000.5": 300050, "0.07": 7, "12.30": 1230, "": 0}
	for in, want := range good {
		if got, err := ParseMoney(in); err != nil || got != want {
			t.Errorf("ParseMoney(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"-5", "1.234", "abc", "1.", ".5", "1e3", "9999999999999"} {
		if _, err := ParseMoney(in); err == nil {
			t.Errorf("ParseMoney(%q) accepted", in)
		}
	}
	if s := Money(266667).Format("INR"); s != "₹2666.67" {
		t.Errorf("Format = %q", s)
	}
}

func TestShareRoundsHalfUpOnce(t *testing.T) {
	cases := []struct {
		amount   Money
		num, den int64
		want     Money
	}{
		{300000, 24, 27, 266667}, // 2666.666… → 2666.67
		{5, 1, 2, 3},             // 2.5 → 3
		{300000, 27, 27, 300000}, // full month is the exact price
		{100000, 1, 3, 33333},
		{0, 5, 7, 0},
	}
	for _, c := range cases {
		if got, err := Share(c.amount, c.num, c.den); err != nil || got != c.want {
			t.Errorf("Share(%d,%d,%d) = %d, %v; want %d", c.amount, c.num, c.den, got, err, c.want)
		}
	}
	if _, err := Share(1, 1, 0); err == nil {
		t.Error("Share with zero denominator accepted")
	}
	if got := Tax(266667, 500); got != 13333 { // 13333.35 → 13333
		t.Errorf("Tax = %d", got)
	}
}

func TestCutoff(t *testing.T) {
	biz := Business{Market: India, CutoffDaysBefore: 1, CutoffHour: 20}
	if got := biz.FirstOpenDay(at("2026-12-07 19:59")); got != MustDate("2026-12-08") {
		t.Errorf("19:59 the night before: first open day %s, want 2026-12-08", got)
	}
	if got := biz.FirstOpenDay(at("2026-12-07 20:00")); got != MustDate("2026-12-09") {
		t.Errorf("exactly on the cut-off is late: got %s", got)
	}
	same := Business{Market: India, CutoffDaysBefore: 0, CutoffHour: 7}
	if got := same.FirstOpenDay(at("2026-12-07 06:59")); got != MustDate("2026-12-07") {
		t.Errorf("same-day 07:00 cut-off at 06:59: got %s", got)
	}
	// 23:00 in Manila is 20:30 in India: the cut-off is read in the kitchen's own zone.
	ph := Business{Market: Philippines, CutoffDaysBefore: 1, CutoffHour: 21}
	if got := ph.FirstOpenDay(at("2026-12-07 18:29")); got != MustDate("2026-12-08") {
		t.Errorf("PH 20:59 local: got %s", got)
	}
	if got := ph.FirstOpenDay(at("2026-12-07 18:30")); got != MustDate("2026-12-09") {
		t.Errorf("PH 21:00 local: got %s", got)
	}
	if got := biz.CutoffRule(); got != "by 20:00 the day before" {
		t.Errorf("CutoffRule = %q", got)
	}
}

func TestPauseAfterCutoffMovesStart(t *testing.T) {
	b, monthly, _ := fixture(t)
	s := addSub(t, b, Subscription{Customer: "Asha Rao", PlanID: monthly.ID, Start: MustDate("2026-12-01")})

	res, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-08"), To: MustDate("2026-12-10")}, at("2026-12-07 21:15"))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Moved || res.Pause.From != MustDate("2026-12-09") || res.Pause.To != MustDate("2026-12-10") {
		t.Fatalf("late pause = %+v", res)
	}
	if !strings.Contains(res.Message, "go ahead") {
		t.Errorf("message does not explain the move: %q", res.Message)
	}

	if _, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-08"), To: MustDate("2026-12-08")}, at("2026-12-07 21:15")); err == nil || !strings.Contains(err.Error(), "too late") {
		t.Errorf("a skip entirely past the cut-off: err = %v", err)
	}
	if _, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-10"), To: MustDate("2026-12-12")}, at("2026-12-07 21:15")); err == nil || !strings.Contains(err.Error(), "already paused") {
		t.Errorf("overlapping pause: err = %v", err)
	}
	if _, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-13"), To: MustDate("2026-12-13")}, at("2026-12-07 21:15")); err == nil || !strings.Contains(err.Error(), "no delivery") {
		t.Errorf("skipping a Sunday: err = %v", err)
	}
	// The owner can record a call that came in on time.
	res, err = b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-08"), To: MustDate("2026-12-08"), Override: true}, at("2026-12-07 21:15"))
	if err != nil || res.Moved || res.Pause.From != MustDate("2026-12-08") {
		t.Fatalf("override: %+v, %v", res, err)
	}
}

func TestPauseCap(t *testing.T) {
	b, monthly, _ := fixture(t)
	plan, _ := b.Plan(monthly.ID)
	plan.MaxPauseDays = 4
	s := addSub(t, b, Subscription{Customer: "Ravi", PlanID: monthly.ID, Start: MustDate("2026-12-01")})
	now := at("2026-12-01 09:00")

	if _, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-14"), To: MustDate("2026-12-16")}, now); err != nil {
		t.Fatal(err)
	}
	// 3 used; two more plan days (Fri 18, Sat 19) would make 5.
	_, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-18"), To: MustDate("2026-12-20")}, now)
	if err == nil || !strings.Contains(err.Error(), "would have 5") {
		t.Errorf("over the cap: err = %v", err)
	}
	if _, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-19"), To: MustDate("2026-12-20")}, now); err != nil {
		t.Errorf("Sunday does not count against the cap: %v", err)
	}
	if _, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-28")}, now); err == nil || !strings.Contains(err.Error(), "end date") {
		t.Errorf("open-ended pause on a capped plan: err = %v", err)
	}
}

func TestEndPause(t *testing.T) {
	b, monthly, _ := fixture(t)
	s := addSub(t, b, Subscription{Customer: "Meena", PlanID: monthly.ID, Start: MustDate("2026-12-01")})
	res, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-10")}, at("2026-12-08 10:00"))
	if err != nil {
		t.Fatal(err)
	}
	id := res.Pause.ID

	// Asked to resume on the 14th at 21:00 on the 12th: the 13th is Sunday and
	// the 14th's cut-off (20:00 on the 13th) is still open.
	res, err = b.EndPause(s.ID, id, Date{}, false, at("2026-12-12 21:00"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Pause.To != MustDate("2026-12-13") {
		t.Errorf("resume: pause now ends %s, want 2026-12-13", res.Pause.To)
	}
	sc, _ := b.Schedule(*s)
	if sc.Status(MustDate("2026-12-14")) != Deliver || sc.Status(MustDate("2026-12-11")) != Paused {
		t.Error("statuses after resume are wrong")
	}

	// A pause that has not started yet can be cancelled outright.
	res2, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-21"), To: MustDate("2026-12-22")}, at("2026-12-12 21:00"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.EndPause(s.ID, res2.Pause.ID, MustDate("2026-12-21"), false, at("2026-12-12 21:00")); err != nil {
		t.Fatal(err)
	}
	if len(s.Pauses) != 1 {
		t.Errorf("cancel left %d pauses", len(s.Pauses))
	}
	if _, err := b.EndPause(s.ID, id, MustDate("2026-12-20"), false, at("2026-12-12 21:00")); err == nil {
		t.Error("resuming after the pause already ended was accepted")
	}
}

func TestMonthlyProRata(t *testing.T) {
	b, monthly, _ := fixture(t)
	dec := Month{2026, time.December}
	full := addSub(t, b, Subscription{Customer: "Full month", PlanID: monthly.ID, Start: MustDate("2026-11-01")})
	paused := addSub(t, b, Subscription{Customer: "Paused", PlanID: monthly.ID, Start: MustDate("2026-11-01"), Qty: 2})
	late := addSub(t, b, Subscription{Customer: "Joined 15th", PlanID: monthly.ID, Start: MustDate("2026-12-15")})
	if _, err := b.AddPause(PauseRequest{SubID: paused.ID, From: MustDate("2026-12-08"), To: MustDate("2026-12-10")}, at("2026-12-01 09:00")); err != nil {
		t.Fatal(err)
	}

	full, _ = b.Sub(full.ID)
	d, err := b.MonthlyDraft(*full, dec)
	if err != nil {
		t.Fatal(err)
	}
	if d.Days.Scheduled != 27 || d.Days.Delivered != 27 || d.Subtotal != 300000 {
		t.Errorf("full month: %+v", d)
	}

	paused, _ = b.Sub(paused.ID) // the slice has grown since; look it up again
	d, _ = b.MonthlyDraft(*paused, dec)
	// 2 tiffins × ₹3,000 × 24/27 = ₹5,333.33
	if d.Days.Paused != 3 || d.Days.Delivered != 24 || d.Subtotal != 533333 {
		t.Errorf("paused: %+v", d)
	}
	if !strings.Contains(d.Lines[0].Text, "24 of 27 plan days × 2 tiffins") {
		t.Errorf("line text %q", d.Lines[0].Text)
	}

	d, _ = b.MonthlyDraft(*late, dec)
	// 15th–31st has 15 Mon–Sat days: ₹3,000 × 15/27 = ₹1,666.67
	if d.Days.Outside != 12 || d.Days.Delivered != 15 || d.Subtotal != 166667 {
		t.Errorf("mid-month start: %+v", d)
	}

	// A kitchen holiday on Christmas is nobody's to pay for.
	biz := b.Business
	biz.Holidays = []Date{MustDate("2026-12-25")}
	if err := b.SetBusiness(biz); err != nil {
		t.Fatal(err)
	}
	d, _ = b.MonthlyDraft(*full, dec)
	if d.Days.Holidays != 1 || d.Subtotal != 288889 {
		t.Errorf("with a holiday: %+v", d)
	}
}

func TestTaxIsOwnersRate(t *testing.T) {
	b, monthly, _ := fixture(t)
	s := addSub(t, b, Subscription{Customer: "A", PlanID: monthly.ID, Start: MustDate("2026-11-01")})
	biz := b.Business
	biz.TaxBps = 500
	if err := b.SetBusiness(biz); err == nil {
		t.Error("a rate with no tax name was accepted")
	}
	biz.TaxLabel = "GST"
	if err := b.SetBusiness(biz); err != nil {
		t.Fatal(err)
	}
	d, _ := b.MonthlyDraft(*s, Month{2026, time.December})
	if d.Tax != 15000 || d.Total != 315000 {
		t.Errorf("5%% on ₹3,000: %+v", d)
	}
}

func TestRunMonthIssuesOnceAndLocks(t *testing.T) {
	b, monthly, pack := fixture(t)
	s := addSub(t, b, Subscription{Customer: "Asha", PlanID: monthly.ID, Start: MustDate("2026-11-01")})
	addSub(t, b, Subscription{Customer: "Not billed monthly", PlanID: pack.ID, Start: MustDate("2026-11-01")})
	addSub(t, b, Subscription{Customer: "Starts later", PlanID: monthly.ID, Start: MustDate("2027-02-01")})
	nov := Month{2026, time.November}

	if _, err := b.RunMonth(nov, MustDate("2026-11-30")); err == nil {
		t.Error("billed a month that has not finished")
	}
	got, err := b.RunMonth(nov, MustDate("2026-12-01"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Number != "AT-0001" || got[0].Month != "2026-11" || got[0].Total != 300000 {
		t.Fatalf("first run: %+v", got)
	}
	again, _ := b.RunMonth(nov, MustDate("2026-12-02"))
	if len(again) != 0 {
		t.Errorf("second run issued %d more", len(again))
	}

	if _, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-11-20"), To: MustDate("2026-11-21"), Override: true}, at("2026-11-10 09:00")); err == nil {
		t.Error("a pause inside a billed month was accepted, even with override")
	}
	edit := *s
	edit.Qty = 2
	if _, err := b.PutSubscription(edit); err == nil {
		t.Error("changed quantity on a billed subscriber")
	}
	edit = *s
	edit.End = MustDate("2026-12-31")
	if _, err := b.PutSubscription(edit); err != nil {
		t.Errorf("an end date after the billed month should be fine: %v", err)
	}
	if err := b.DeleteSubscription(s.ID); err == nil {
		t.Error("deleted a subscriber with bills")
	}
	// The counter never goes back.
	biz := b.Business
	biz.NextInvoice = 1
	_ = b.SetBusiness(biz)
	if b.Business.NextInvoice != 2 {
		t.Errorf("invoice counter moved back to %d", b.Business.NextInvoice)
	}
}

func TestPackExtendsOnPauseAndHoliday(t *testing.T) {
	b, _, pack := fixture(t)
	s := addSub(t, b, Subscription{Customer: "Pack customer", PlanID: pack.ID, Start: MustDate("2026-12-07")})
	sc, _ := b.Schedule(*s)
	if sc.PackEnd != MustDate("2027-01-05") {
		t.Fatalf("26 Mon–Sat days from Mon 7 Dec end %s, want 2027-01-05", sc.PackEnd)
	}
	res, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-08"), To: MustDate("2026-12-09")}, at("2026-12-07 09:00"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Message, "2027-01-07") {
		t.Errorf("message should give the new end: %q", res.Message)
	}
	biz := b.Business
	biz.Holidays = []Date{MustDate("2026-12-25")}
	_ = b.SetBusiness(biz)
	sc, _ = b.Schedule(*s)
	if sc.PackEnd != MustDate("2027-01-08") {
		t.Errorf("with a holiday: end %s, want 2027-01-08", sc.PackEnd)
	}
	if sc.Status(MustDate("2027-01-08")) != Deliver || sc.Status(MustDate("2027-01-09")) != PackUsedUp {
		t.Error("the day after the last meal should read pack used up")
	}
	if left := sc.MealsLeft(MustDate("2026-12-12")); left != 22 {
		t.Errorf("meals left after the first week: %d, want 22 (4 delivered)", left)
	}
	// 22 of 26 left on ₹2,600 = ₹2,200
	if v := sc.UnusedValue(MustDate("2026-12-12")); v != 220000 {
		t.Errorf("unused value %d", v)
	}

	// An open-ended pause means nobody can say when the pack ends.
	if _, err := b.AddPause(PauseRequest{SubID: s.ID, From: MustDate("2026-12-14")}, at("2026-12-07 09:00")); err != nil {
		t.Fatal(err)
	}
	sc, _ = b.Schedule(*s)
	if !sc.PackEnd.IsZero() || sc.Status(MustDate("2026-12-12")) != Deliver || sc.Status(MustDate("2027-06-01")) != Paused {
		t.Errorf("open pause: end %s", sc.PackEnd)
	}
}

func TestPackBillingAndRenewal(t *testing.T) {
	b, _, pack := fixture(t)
	s := addSub(t, b, Subscription{Customer: "Pack", PlanID: pack.ID, Start: MustDate("2026-12-07"), Qty: 2})
	first, err := b.BillPacks(s.ID, MustDate("2026-12-07"))
	if err != nil || len(first) != 1 || first[0].Total != 520000 || first[0].PackNo != 1 {
		t.Fatalf("first pack: %+v, %v", first, err)
	}
	if again, _ := b.BillPacks(s.ID, MustDate("2026-12-07")); len(again) != 0 {
		t.Error("billed pack 1 twice")
	}
	renewed, err := b.RenewPack(s.ID, MustDate("2027-01-02"))
	if err != nil || len(renewed) != 1 || renewed[0].PackNo != 2 || renewed[0].Number != "AT-0002" {
		t.Fatalf("renewal: %+v, %v", renewed, err)
	}
	sc, _ := b.Schedule(*s)
	// 52 Mon–Sat days from 7 Dec 2026.
	if sc.PackEnd != MustDate("2027-02-04") {
		t.Errorf("two packs end %s", sc.PackEnd)
	}
	if err := b.MarkPaid("AT-0001", &Payment{On: MustDate("2026-12-07"), Method: "UPI", Ref: "4321"}); err != nil {
		t.Fatal(err)
	}
	if err := b.MarkPaid("AT-0002", &Payment{Method: "UPI"}); err == nil {
		t.Error("payment with no date accepted")
	}
	link := b.UPILink(b.Invoices[0])
	for _, want := range []string{"upi://pay?", "pa=annapurna%40okbank", "am=5200.00", "cu=INR", "tn=AT-0001", "pn=Annapurna%20Tiffins"} {
		if !strings.Contains(link, want) {
			t.Errorf("UPI link %q lacks %q", link, want)
		}
	}
}

func TestRoster(t *testing.T) {
	b, monthly, pack := fixture(t)
	addSub(t, b, Subscription{Customer: "Zed", PlanID: monthly.ID, Start: MustDate("2026-12-01"), Route: "North", Stop: 2})
	addSub(t, b, Subscription{Customer: "Amy", PlanID: monthly.ID, Start: MustDate("2026-12-01"), Route: "North", Stop: 1, Qty: 3})
	addSub(t, b, Subscription{Customer: "Pat", PlanID: pack.ID, Start: MustDate("2026-12-01"), Route: "", Phone: "+91 98450 00000"})
	off := addSub(t, b, Subscription{Customer: "Away", PlanID: monthly.ID, Start: MustDate("2026-12-01"), Route: "North"})
	addSub(t, b, Subscription{Customer: "Future", PlanID: monthly.ID, Start: MustDate("2027-01-01"), Route: "North"})
	if _, err := b.AddPause(PauseRequest{SubID: off.ID, From: MustDate("2026-12-09"), To: MustDate("2026-12-09")}, at("2026-12-01 09:00")); err != nil {
		t.Fatal(err)
	}

	r, err := b.Roster(MustDate("2026-12-09"))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Routes) != 2 || r.Routes[0].Name != "North" || r.Routes[1].Name != Unassigned {
		t.Fatalf("routes: %+v", r.Routes)
	}
	if r.Routes[0].Drops[0].Customer != "Amy" || r.Routes[0].Drops[1].Customer != "Zed" {
		t.Errorf("stop order: %+v", r.Routes[0].Drops)
	}
	if r.Drops != 3 || len(r.Held) != 1 || r.Held[0].Customer != "Away" || r.Held[0].Reason != Paused {
		t.Errorf("drops %d held %+v", r.Drops, r.Held)
	}
	// lunch: Amy 3 + Zed 1 + Pat 1; dinner: Pat 1
	if len(r.Kitchen) != 2 || r.Kitchen[0] != (SlotCount{"lunch", 5}) || r.Kitchen[1] != (SlotCount{"dinner", 1}) {
		t.Errorf("kitchen: %+v", r.Kitchen)
	}

	sunday, _ := b.Roster(MustDate("2026-12-13"))
	if sunday.Drops != 0 || len(sunday.Held) != 0 {
		t.Errorf("Sunday roster: %+v", sunday)
	}

	var buf bytes.Buffer
	if err := WriteRosterCSV(&buf, r); err != nil {
		t.Fatal(err)
	}
	csv := buf.String()
	if !strings.HasPrefix(csv, "date,route,stop,customer") || !strings.Contains(csv, "+91 98450 00000") || strings.Count(csv, "\n") != 4 {
		t.Errorf("csv:\n%s", csv)
	}
	if got := safeCell("=HYPERLINK(1)"); got != "'=HYPERLINK(1)" {
		t.Errorf("safeCell = %q", got)
	}
}

func TestValidation(t *testing.T) {
	b, monthly, _ := fixture(t)
	bad := []Plan{
		{Name: "", Slots: []string{"lunch"}, Days: monSat, Basis: Monthly, Price: 1},
		{Name: "x", Days: monSat, Basis: Monthly, Price: 1},
		{Name: "x", Slots: []string{"lunch"}, Basis: Monthly, Price: 1},
		{Name: "x", Slots: []string{"lunch"}, Days: monSat, Basis: Monthly},
		{Name: "x", Slots: []string{"lunch"}, Days: monSat, Basis: Pack, Price: 1},
		{Name: "x", Slots: []string{"lunch"}, Days: monSat, Basis: "weekly", Price: 1},
	}
	for i, p := range bad {
		if _, err := b.PutPlan(p); err == nil {
			t.Errorf("bad plan %d accepted", i)
		}
	}
	if _, err := b.PutSubscription(Subscription{Customer: "x", PlanID: monthly.ID, Qty: 1}); err == nil {
		t.Error("subscriber with no start accepted")
	}
	if _, err := b.PutSubscription(Subscription{Customer: "x", PlanID: monthly.ID, Qty: 1, Start: MustDate("2026-12-02"), End: MustDate("2026-12-01")}); err == nil {
		t.Error("end before start accepted")
	}
	s := addSub(t, b, Subscription{Customer: "Token holder", PlanID: monthly.ID, Start: MustDate("2026-12-01")})
	if len(s.Token) != 32 {
		t.Errorf("token %q", s.Token)
	}
	if got, ok := b.SubByToken(s.Token); !ok || got.ID != s.ID {
		t.Error("token lookup failed")
	}
	old := s.Token
	if _, err := b.RotateToken(s.ID); err != nil || s.Token == old {
		t.Error("rotate did not change the token")
	}
	if _, ok := b.SubByToken(old); ok {
		t.Error("the old link still works")
	}
	if err := b.DeletePlan(monthly.ID); err == nil {
		t.Error("deleted a plan in use")
	}
	if FirstName("  Asha Rao ") != "Asha" {
		t.Error("FirstName")
	}
}
