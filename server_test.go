package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/tiffin-meal-subscription-manager/internal/tiffin"
)

// clock is 21:30 IST on Monday 7 December 2026: past the 8pm cut-off for
// Tuesday, so the first day that can still change is Wednesday the 9th.
var clock = time.Date(2026, 12, 7, 21, 30, 0, 0, tiffin.India.Location())

func newTestServer(t *testing.T) (*Server, *Store) {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "book.json"))
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	ui := fstest.MapFS{
		"index.html":       &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>owner</title>")},
		"self.html":        &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>self</title>")},
		"assets/style.css": &fstest.MapFile{Data: []byte("body{}")},
	}
	srv := NewServer(store, ui, "")
	srv.now = func() time.Time { return clock }
	return srv, store
}

func do(t *testing.T, h http.Handler, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, target, reader)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func ok[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body, err)
	}
	return out
}

type writeResp[R any] struct {
	Result R             `json:"result"`
	State  stateResponse `json:"state"`
}

var monSat = [7]bool{false, true, true, true, true, true, true}

// seed sets up a kitchen with one monthly plan and one subscriber.
func seed(t *testing.T, srv *Server) (tiffin.Plan, tiffin.Subscription) {
	t.Helper()
	ok[writeResp[any]](t, do(t, srv, "PUT", "/api/business", map[string]any{
		"name": "Annapurna Tiffins", "market": "IN", "cutoffDaysBefore": 1, "cutoffHour": 20,
		"taxLabel": "GST", "taxPercent": "5", "upiId": "annapurna@okbank", "invoicePrefix": "AT", "nextInvoice": 1,
	}))
	plan := ok[writeResp[tiffin.Plan]](t, do(t, srv, "PUT", "/api/plan", map[string]any{
		"name": "Veg lunch", "slots": []string{"lunch"}, "days": monSat, "basis": "monthly", "priceText": "3,000",
	})).Result
	sub := ok[writeResp[tiffin.Subscription]](t, do(t, srv, "PUT", "/api/subscription", map[string]any{
		"customer": "Asha Rao", "phone": "98450 00000", "address": "12 MG Road", "route": "North", "stop": 1,
		"planId": plan.ID, "qty": 1, "start": "2026-11-01",
	})).Result
	return plan, sub
}

func TestServesInterfaceWithHeaders(t *testing.T) {
	srv, _ := newTestServer(t)
	rec := do(t, srv, "GET", "/", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "owner") {
		t.Fatalf("GET / = %d %s", rec.Code, rec.Body)
	}
	for _, h := range []string{"X-Content-Type-Options", "Referrer-Policy", "Cache-Control", "X-Frame-Options"} {
		if rec.Header().Get(h) == "" {
			t.Errorf("%s missing", h)
		}
	}
}

func TestOwnerFlow(t *testing.T) {
	srv, store := newTestServer(t)
	plan, sub := seed(t, srv)
	if plan.Price != 300000 {
		t.Errorf("price %d", plan.Price)
	}

	state := ok[stateResponse](t, do(t, srv, "GET", "/api/state", nil))
	if state.Today != tiffin.MustDate("2026-12-07") || state.FirstOpen != tiffin.MustDate("2026-12-09") || state.Business.TaxBps != 500 {
		t.Errorf("state: today %s firstOpen %s bps %d", state.Today, state.FirstOpen, state.Business.TaxBps)
	}
	if len(state.Subs) != 1 || !strings.HasSuffix(state.Subs[0].Link, "/p/"+sub.Token) || state.Subs[0].Today != tiffin.Deliver {
		t.Errorf("sub view: %+v", state.Subs)
	}

	// Asked for Tuesday after the cut-off: starts Wednesday.
	pr := ok[writeResp[tiffin.PauseResult]](t, do(t, srv, "POST", "/api/pause", map[string]any{"subId": sub.ID, "from": "2026-12-08", "to": "2026-12-10"}))
	if !pr.Result.Moved || pr.Result.Pause.From != tiffin.MustDate("2026-12-09") || pr.Result.Pause.Source != "owner" {
		t.Errorf("pause: %+v", pr.Result)
	}
	if rec := do(t, srv, "POST", "/api/pause", map[string]any{"subId": sub.ID, "from": "2026-12-08", "to": "2026-12-08"}); rec.Code != 400 {
		t.Errorf("late skip: %d", rec.Code)
	}

	roster := ok[tiffin.Roster](t, do(t, srv, "GET", "/api/roster?date=2026-12-09", nil))
	if roster.Drops != 0 || len(roster.Held) != 1 {
		t.Errorf("roster on a paused day: %+v", roster)
	}
	roster = ok[tiffin.Roster](t, do(t, srv, "GET", "/api/roster?date=2026-12-08", nil))
	if roster.Drops != 1 || roster.Routes[0].Name != "North" {
		t.Errorf("roster: %+v", roster)
	}
	csv := do(t, srv, "GET", "/api/roster.csv?date=2026-12-08", nil)
	if csv.Code != 200 || !strings.Contains(csv.Body.String(), "Asha Rao") || !strings.Contains(csv.Header().Get("Content-Disposition"), "roster-2026-12-08.csv") {
		t.Errorf("csv: %d %s", csv.Code, csv.Body)
	}
	if rec := do(t, srv, "GET", "/api/roster?date=junk", nil); rec.Code != 400 {
		t.Errorf("bad date: %d", rec.Code)
	}

	// December is not over: preview yes, issue no. November is.
	type bills struct {
		Drafts []tiffin.Draft `json:"drafts"`
	}
	dec := ok[bills](t, do(t, srv, "GET", "/api/bills?month=2026-12", nil))
	if len(dec.Drafts) != 1 || dec.Drafts[0].Days.Paused != 2 || dec.Drafts[0].Subtotal != 277778 {
		t.Errorf("december preview: %+v", dec.Drafts) // 3000 × 25/27
	}
	if rec := do(t, srv, "POST", "/api/bills/run?month=2026-12", nil); rec.Code != 400 {
		t.Errorf("issued an unfinished month: %d", rec.Code)
	}
	run := ok[writeResp[[]tiffin.Invoice]](t, do(t, srv, "POST", "/api/bills/run?month=2026-11", nil))
	if len(run.Result) != 1 || run.Result[0].Number != "AT-0001" || run.Result[0].Total != 315000 {
		t.Fatalf("november run: %+v", run.Result)
	}
	if len(run.State.Invoices) != 1 || !strings.Contains(run.State.Invoices[0].UPI, "am=3150.00") {
		t.Errorf("invoice view: %+v", run.State.Invoices)
	}
	paid := ok[writeResp[any]](t, do(t, srv, "PUT", "/api/paid", map[string]any{"number": "AT-0001", "paid": map[string]string{"on": "2026-12-07", "method": "UPI", "ref": "UTR123"}}))
	if paid.State.Invoices[0].Paid == nil || paid.State.Invoices[0].Paid.Ref != "UTR123" {
		t.Errorf("paid: %+v", paid.State.Invoices[0])
	}

	// Saved to disk and readable again.
	again, err := OpenStore(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	again.Read(func(b *tiffin.Book) {
		if len(b.Invoices) != 1 || len(b.Subscriptions[0].Pauses) != 1 || b.Business.NextInvoice != 2 {
			t.Errorf("reloaded book: %+v", b)
		}
	})
	info, err := os.Stat(store.Path())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("data file mode %v, %v", info.Mode(), err)
	}
}

func TestBadInput(t *testing.T) {
	srv, _ := newTestServer(t)
	cases := []struct {
		method, path string
		body         any
	}{
		{"PUT", "/api/plan", map[string]any{"name": "x", "slots": []string{"lunch"}, "days": monSat, "basis": "monthly", "priceText": "3.333"}},
		{"PUT", "/api/plan", map[string]any{"name": "x", "unknown": 1}},
		{"PUT", "/api/business", map[string]any{"market": "US"}},
		{"PUT", "/api/business", map[string]any{"market": "IN", "taxPercent": "abc"}},
		{"PUT", "/api/subscription", map[string]any{"customer": "x", "planId": "nope", "qty": 1, "start": "2026-12-01"}},
		{"GET", "/api/bills?month=december", nil},
		{"POST", "/api/pack/renew?id=nope", nil},
	}
	for _, c := range cases {
		if rec := do(t, srv, c.method, c.path, c.body); rec.Code != 400 {
			t.Errorf("%s %s = %d, want 400: %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
}

func TestSelfServe(t *testing.T) {
	srv, _ := newTestServer(t)
	_, sub := seed(t, srv)
	self := srv.SelfHandler()

	page := do(t, self, "GET", "/p/"+sub.Token, nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "self") {
		t.Fatalf("self page: %d", page.Code)
	}
	if rec := do(t, self, "GET", "/assets/style.css", nil); rec.Code != 200 {
		t.Errorf("self assets: %d", rec.Code)
	}

	view := ok[selfState](t, do(t, self, "GET", "/api/self/"+sub.Token, nil))
	if view.Name != "Asha" || view.Plan != "Veg lunch" || view.FirstOpen != tiffin.MustDate("2026-12-09") || len(view.Days) != 14 {
		t.Errorf("self view: %+v", view)
	}
	if strings.Contains(do(t, self, "GET", "/api/self/"+sub.Token, nil).Body.String(), "MG Road") {
		t.Error("the self view leaks the address")
	}

	// The customer is held to the cut-off and cannot ask to override it.
	if rec := do(t, self, "POST", "/api/self/"+sub.Token+"/pause", map[string]string{"from": "2026-12-08", "to": "2026-12-08"}); rec.Code != 400 || !strings.Contains(rec.Body.String(), "too late") {
		t.Errorf("late self skip: %d %s", rec.Code, rec.Body)
	}
	if rec := do(t, self, "POST", "/api/self/"+sub.Token+"/pause", map[string]any{"from": "2026-12-08", "override": true}); rec.Code != 400 {
		t.Errorf("self override accepted: %d", rec.Code)
	}
	type resp struct {
		Message string    `json:"message"`
		State   selfState `json:"state"`
	}
	r := ok[resp](t, do(t, self, "POST", "/api/self/"+sub.Token+"/pause", map[string]string{"from": "2026-12-08", "to": "2026-12-11"}))
	if len(r.State.Pauses) != 1 || r.State.Pauses[0].From != tiffin.MustDate("2026-12-09") || !strings.Contains(r.Message, "go ahead") {
		t.Errorf("self pause: %+v", r)
	}
	if r.State.Days[1].Reason != tiffin.Deliver || r.State.Days[2].Reason != tiffin.Paused { // the calendar starts today, the 7th
		t.Errorf("self calendar: %+v", r.State.Days[:3])
	}
	r = ok[resp](t, do(t, self, "POST", "/api/self/"+sub.Token+"/resume", map[string]string{"pauseId": r.State.Pauses[0].ID}))
	if len(r.State.Pauses) != 0 || !strings.Contains(r.Message, "cancelled") {
		t.Errorf("self cancel: %+v", r)
	}

	// Unknown and malformed links look the same; the owner API is not on this handler.
	for _, path := range []string{"/api/self/" + strings.Repeat("0", 32), "/api/self/short"} {
		if rec := do(t, self, "GET", path, nil); rec.Code != 404 {
			t.Errorf("GET %s = %d", path, rec.Code)
		}
	}
	for _, path := range []string{"/api/state", "/", "/api/roster"} {
		if rec := do(t, self, "GET", path, nil); rec.Code != 404 {
			t.Errorf("self handler serves %s: %d", path, rec.Code)
		}
	}

	// A new link retires the old one.
	ok[writeResp[any]](t, do(t, srv, "POST", "/api/subscription/token?id="+sub.ID, nil))
	if rec := do(t, self, "GET", "/api/self/"+sub.Token, nil); rec.Code != 404 {
		t.Errorf("old link still works: %d", rec.Code)
	}
}

func TestPackEndpoints(t *testing.T) {
	srv, _ := newTestServer(t)
	seed(t, srv)
	pack := ok[writeResp[tiffin.Plan]](t, do(t, srv, "PUT", "/api/plan", map[string]any{
		"name": "26-day pack", "slots": []string{"lunch", "dinner"}, "days": monSat, "basis": "pack", "priceText": "2600", "packDays": 26,
	})).Result
	sub := ok[writeResp[tiffin.Subscription]](t, do(t, srv, "PUT", "/api/subscription", map[string]any{
		"customer": "Pack Person", "planId": pack.ID, "qty": 1, "start": "2026-12-07",
	})).Result
	state := ok[stateResponse](t, do(t, srv, "GET", "/api/state", nil))
	v := state.Subs[1]
	if v.Unbilled != 1 || v.PackEnd != tiffin.MustDate("2027-01-05") || v.MealsLeft != 26 { // today's meal still counts as to come
		t.Errorf("pack view: unbilled %d end %s left %d", v.Unbilled, v.PackEnd, v.MealsLeft)
	}
	bill := ok[writeResp[[]tiffin.Invoice]](t, do(t, srv, "POST", "/api/pack/bill?id="+sub.ID, nil))
	if len(bill.Result) != 1 || bill.Result[0].Total != 273000 { // 2600 + 5% GST
		t.Errorf("pack bill: %+v", bill.Result)
	}
	renew := ok[writeResp[[]tiffin.Invoice]](t, do(t, srv, "POST", "/api/pack/renew?id="+sub.ID, nil))
	if len(renew.Result) != 1 || renew.Result[0].PackNo != 2 || renew.State.Subs[1].PackEnd != tiffin.MustDate("2027-02-04") {
		t.Errorf("renew: %+v", renew.Result)
	}
}
