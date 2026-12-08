package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/tiffin-meal-subscription-manager/internal/tiffin"
)

var errNoLink = errors.New("this link is not valid; ask the kitchen for a new one")

// maxBodyBytes caps every request body. Nothing the interface sends is large.
const maxBodyBytes = 1 << 20

// Server wires the owner's interface, the customers' pause pages and the JSON
// API over one Store. Everything is same-origin and nothing calls out.
type Server struct {
	store   *Store
	ui      fs.FS
	selfURL string
	now     func() time.Time
	owner   *http.ServeMux
	self    *http.ServeMux
}

// NewServer builds both routers. selfURL is where customers reach their pause
// links; empty means "the same address as the owner's screen".
func NewServer(store *Store, ui fs.FS, selfURL string) *Server {
	s := &Server{store: store, ui: ui, selfURL: selfURL, now: time.Now, owner: http.NewServeMux(), self: http.NewServeMux()}
	s.selfRoutes(s.self)
	s.selfRoutes(s.owner)
	s.ownerRoutes()
	return s
}

func headers(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	headers(w)
	s.owner.ServeHTTP(w, r)
}

// SelfHandler serves only the customer pause pages, their assets and their
// API: the handler for -self-addr.
func (s *Server) SelfHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers(w)
		s.self.ServeHTTP(w, r)
	})
}

func (s *Server) selfRoutes(mux *http.ServeMux) {
	mux.Handle("GET /assets/", http.FileServerFS(s.ui))
	mux.HandleFunc("GET /p/{token}", s.handleSelfPage)
	mux.HandleFunc("GET /api/self/{token}", s.handleSelfState)
	mux.HandleFunc("POST /api/self/{token}/pause", s.handleSelfPause)
	mux.HandleFunc("POST /api/self/{token}/resume", s.handleSelfResume)
}

func (s *Server) ownerRoutes() {
	m := s.owner
	m.Handle("GET /", http.FileServerFS(s.ui))
	m.HandleFunc("GET /api/state", s.handleState)
	m.HandleFunc("PUT /api/business", s.handleBusiness)
	m.HandleFunc("PUT /api/plan", s.handlePutPlan)
	m.HandleFunc("DELETE /api/plan", s.handleDeletePlan)
	m.HandleFunc("PUT /api/subscription", s.handlePutSub)
	m.HandleFunc("DELETE /api/subscription", s.handleDeleteSub)
	m.HandleFunc("POST /api/subscription/token", s.handleRotate)
	m.HandleFunc("POST /api/pause", s.handlePause)
	m.HandleFunc("POST /api/resume", s.handleResume)
	m.HandleFunc("GET /api/roster", s.handleRoster)
	m.HandleFunc("GET /api/roster.csv", s.handleRosterCSV)
	m.HandleFunc("GET /api/bills", s.handleBills)
	m.HandleFunc("POST /api/bills/run", s.handleRunBills)
	m.HandleFunc("POST /api/pack/bill", s.handlePackBill)
	m.HandleFunc("POST /api/pack/renew", s.handlePackRenew)
	m.HandleFunc("PUT /api/paid", s.handlePaid)
}

// today is the kitchen's calendar day now, in its own market's time zone.
func (s *Server) today(b *tiffin.Book) tiffin.Date {
	return tiffin.DateOf(s.now().In(b.Business.Market.Location()))
}

// ---------- owner: state ----------

type subView struct {
	tiffin.Subscription
	PlanName    string           `json:"planName"`
	Basis       tiffin.Basis     `json:"basis"`
	Today       tiffin.Reason    `json:"today"`
	PackEnd     tiffin.Date      `json:"packEnd"`
	MealsLeft   int              `json:"mealsLeft"`
	UnusedValue tiffin.Money     `json:"unusedValue"`
	Next        []tiffin.DayView `json:"next"`
	Link        string           `json:"link"`
	Unbilled    int              `json:"unbilledPacks"`
}

type invoiceView struct {
	tiffin.Invoice
	UPI string `json:"upi"`
}

type stateResponse struct {
	Today      tiffin.Date     `json:"today"`
	FirstOpen  tiffin.Date     `json:"firstOpen"`
	CutoffRule string          `json:"cutoffRule"`
	Currency   string          `json:"currency"`
	DataFile   string          `json:"dataFile"`
	Business   tiffin.Business `json:"business"`
	Plans      []tiffin.Plan   `json:"plans"`
	Subs       []subView       `json:"subscriptions"`
	Invoices   []invoiceView   `json:"invoices"`
	Routes     []string        `json:"routes"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	var out stateResponse
	var err error
	s.store.Read(func(b *tiffin.Book) { out, err = s.state(b, r) })
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) state(b *tiffin.Book, r *http.Request) (stateResponse, error) {
	today := s.today(b)
	out := stateResponse{
		Today:      today,
		FirstOpen:  b.Business.FirstOpenDay(s.now()),
		CutoffRule: b.Business.CutoffRule(),
		Currency:   b.Business.Market.Currency(),
		DataFile:   s.store.Path(),
		Business:   b.Business,
		Plans:      b.Plans,
		Subs:       []subView{},
		Invoices:   []invoiceView{},
		Routes:     []string{},
	}
	base := s.selfURL
	if base == "" {
		base = "http://" + r.Host
	}
	for _, sub := range b.Subscriptions {
		sc, err := b.Schedule(sub)
		if err != nil {
			return out, err
		}
		v := subView{
			Subscription: sub, PlanName: sc.Plan.Name, Basis: sc.Plan.Basis, Today: sc.Status(today),
			PackEnd: sc.PackEnd, Next: sc.Upcoming(today, 6), Link: base + "/p/" + sub.Token,
		}
		if sc.Plan.Basis == tiffin.Pack {
			v.MealsLeft = sc.MealsLeft(today.AddDays(-1))
			v.UnusedValue = sc.UnusedValue(today.AddDays(-1))
			for n := 1; n <= sub.Packs; n++ {
				if !slices.ContainsFunc(b.Invoices, func(inv tiffin.Invoice) bool { return inv.SubscriptionID == sub.ID && inv.PackNo == n }) {
					v.Unbilled++
				}
			}
		}
		out.Subs = append(out.Subs, v)
		if sub.Route != "" && !slices.Contains(out.Routes, sub.Route) {
			out.Routes = append(out.Routes, sub.Route)
		}
	}
	slices.Sort(out.Routes)
	for i := len(b.Invoices) - 1; i >= 0; i-- {
		out.Invoices = append(out.Invoices, invoiceView{Invoice: b.Invoices[i], UPI: b.UPILink(b.Invoices[i])})
	}
	return out, nil
}

// ---------- owner: edits ----------

type businessIn struct {
	tiffin.Business
	TaxPercent string `json:"taxPercent"`
}

func (s *Server) handleBusiness(w http.ResponseWriter, r *http.Request) {
	var in businessIn
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// The rate arrives as a percentage with up to two decimals ("5", "12",
	// "0.5") and is kept as basis points, parsed exactly like money.
	bps, err := tiffin.ParseMoney(in.TaxPercent)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("tax rate: %w", err))
		return
	}
	in.Business.TaxBps = int(bps)
	s.write(w, r, func(b *tiffin.Book) (any, error) { return nil, b.SetBusiness(in.Business) })
}

type planIn struct {
	tiffin.Plan
	PriceText string `json:"priceText"`
}

func (s *Server) handlePutPlan(w http.ResponseWriter, r *http.Request) {
	var in planIn
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	price, err := tiffin.ParseMoney(in.PriceText)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("price: %w", err))
		return
	}
	in.Plan.Price = price
	s.write(w, r, func(b *tiffin.Book) (any, error) { return b.PutPlan(in.Plan) })
}

func (s *Server) handleDeletePlan(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.write(w, r, func(b *tiffin.Book) (any, error) { return nil, b.DeletePlan(id) })
}

func (s *Server) handlePutSub(w http.ResponseWriter, r *http.Request) {
	var in tiffin.Subscription
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.write(w, r, func(b *tiffin.Book) (any, error) { return b.PutSubscription(in) })
}

func (s *Server) handleDeleteSub(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.write(w, r, func(b *tiffin.Book) (any, error) { return nil, b.DeleteSubscription(id) })
}

func (s *Server) handleRotate(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.write(w, r, func(b *tiffin.Book) (any, error) { _, err := b.RotateToken(id); return nil, err })
}

func (s *Server) handlePause(w http.ResponseWriter, r *http.Request) {
	var in tiffin.PauseRequest
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	in.Source = "owner"
	s.write(w, r, func(b *tiffin.Book) (any, error) { return b.AddPause(in, s.now()) })
}

type resumeIn struct {
	SubID    string      `json:"subId"`
	PauseID  string      `json:"pauseId"`
	ResumeOn tiffin.Date `json:"resumeOn"`
	Override bool        `json:"override"`
}

func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	var in resumeIn
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.write(w, r, func(b *tiffin.Book) (any, error) {
		return b.EndPause(in.SubID, in.PauseID, in.ResumeOn, in.Override, s.now())
	})
}

func (s *Server) handlePackBill(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.write(w, r, func(b *tiffin.Book) (any, error) { return b.BillPacks(id, s.today(b)) })
}

func (s *Server) handlePackRenew(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	s.write(w, r, func(b *tiffin.Book) (any, error) { return b.RenewPack(id, s.today(b)) })
}

type paidIn struct {
	Number string          `json:"number"`
	Paid   *tiffin.Payment `json:"paid"`
}

func (s *Server) handlePaid(w http.ResponseWriter, r *http.Request) {
	var in paidIn
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.write(w, r, func(b *tiffin.Book) (any, error) { return nil, b.MarkPaid(in.Number, in.Paid) })
}

// write runs an edit, saves, and answers with the edit's result and a fresh
// state so the screen never shows a stale book.
func (s *Server) write(w http.ResponseWriter, r *http.Request, fn func(b *tiffin.Book) (any, error)) {
	var result any
	if err := s.store.Write(func(b *tiffin.Book) error {
		var err error
		result, err = fn(b)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var state stateResponse
	var err error
	s.store.Read(func(b *tiffin.Book) { state, err = s.state(b, r) })
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": result, "state": state})
}

// ---------- owner: roster and bills ----------

func (s *Server) roster(r *http.Request) (tiffin.Roster, error) {
	var out tiffin.Roster
	var err error
	s.store.Read(func(b *tiffin.Book) {
		day := s.today(b)
		if raw := r.URL.Query().Get("date"); raw != "" {
			if day, err = tiffin.ParseDate(raw); err != nil {
				return
			}
		}
		out, err = b.Roster(day)
	})
	return out, err
}

func (s *Server) handleRoster(w http.ResponseWriter, r *http.Request) {
	out, err := s.roster(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleRosterCSV(w http.ResponseWriter, r *http.Request) {
	out, err := s.roster(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var buf bytes.Buffer
	if err := tiffin.WriteRosterCSV(&buf, out); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"roster-%s.csv\"", out.Date))
	_, _ = w.Write(buf.Bytes())
}

func monthParam(r *http.Request) (tiffin.Month, error) {
	return tiffin.ParseMonth(r.URL.Query().Get("month"))
}

func (s *Server) handleBills(w http.ResponseWriter, r *http.Request) {
	m, err := monthParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out []tiffin.Draft
	s.store.Read(func(b *tiffin.Book) { out, err = b.PreviewMonth(m) })
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"month": m.String(), "label": m.Label(), "drafts": out})
}

func (s *Server) handleRunBills(w http.ResponseWriter, r *http.Request) {
	m, err := monthParam(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.write(w, r, func(b *tiffin.Book) (any, error) { return b.RunMonth(m, s.today(b)) })
}

// ---------- customer self-serve ----------

func (s *Server) handleSelfPage(w http.ResponseWriter, r *http.Request) {
	raw, err := fs.ReadFile(s.ui, "self.html")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(raw)
}

type selfState struct {
	Kitchen      string           `json:"kitchen"`
	KitchenPhone string           `json:"kitchenPhone"`
	Name         string           `json:"name"`
	Plan         string           `json:"plan"`
	Basis        tiffin.Basis     `json:"basis"`
	CutoffRule   string           `json:"cutoffRule"`
	FirstOpen    tiffin.Date      `json:"firstOpen"`
	MaxPauseDays int              `json:"maxPauseDays"`
	PackEnd      tiffin.Date      `json:"packEnd"`
	MealsLeft    int              `json:"mealsLeft"`
	Days         []tiffin.DayView `json:"days"`
	Pauses       []tiffin.Pause   `json:"pauses"`
}

// selfView is deliberately narrow: a first name, the plan, the calendar and
// the pauses. No address, no phone, no bills: a forwarded link leaks little.
func (s *Server) selfView(b *tiffin.Book, sub tiffin.Subscription) (selfState, error) {
	sc, err := b.Schedule(sub)
	if err != nil {
		return selfState{}, err
	}
	today := s.today(b)
	out := selfState{
		Kitchen: b.Business.Name, KitchenPhone: b.Business.Phone, Name: tiffin.FirstName(sub.Customer),
		Plan: sc.Plan.Name, Basis: sc.Plan.Basis, CutoffRule: b.Business.CutoffRule(),
		FirstOpen: b.Business.FirstOpenDay(s.now()), MaxPauseDays: sc.Plan.MaxPauseDays,
		PackEnd: sc.PackEnd, Days: sc.Upcoming(today, 14), Pauses: []tiffin.Pause{},
	}
	if sc.Plan.Basis == tiffin.Pack {
		out.MealsLeft = sc.MealsLeft(today.AddDays(-1))
	}
	for _, p := range sub.Pauses {
		if p.To.IsZero() || !p.To.Before(today) {
			p.Note, p.RequestedAt = "", time.Time{}
			out.Pauses = append(out.Pauses, p)
		}
	}
	return out, nil
}

// selfLookup finds the subscriber a link belongs to. An unknown link and a
// malformed one get the same 404, so the API says nothing about either.
func (s *Server) selfLookup(b *tiffin.Book, r *http.Request) (*tiffin.Subscription, bool) {
	return b.SubByToken(r.PathValue("token"))
}

func (s *Server) handleSelfState(w http.ResponseWriter, r *http.Request) {
	var out selfState
	var err error
	found := false
	s.store.Read(func(b *tiffin.Book) {
		sub, ok := s.selfLookup(b, r)
		if !ok {
			return
		}
		found = true
		out, err = s.selfView(b, *sub)
	})
	switch {
	case !found:
		writeError(w, http.StatusNotFound, errNoLink)
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

type selfPauseIn struct {
	From tiffin.Date `json:"from"`
	To   tiffin.Date `json:"to"`
}

type selfResumeIn struct {
	PauseID string `json:"pauseId"`
}

func (s *Server) handleSelfPause(w http.ResponseWriter, r *http.Request) {
	var in selfPauseIn
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.selfWrite(w, r, func(b *tiffin.Book, sub *tiffin.Subscription) (tiffin.PauseResult, error) {
		// A customer can never override the cut-off or the plan's cap.
		return b.AddPause(tiffin.PauseRequest{SubID: sub.ID, From: in.From, To: in.To, Source: "customer"}, s.now())
	})
}

func (s *Server) handleSelfResume(w http.ResponseWriter, r *http.Request) {
	var in selfResumeIn
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.selfWrite(w, r, func(b *tiffin.Book, sub *tiffin.Subscription) (tiffin.PauseResult, error) {
		return b.EndPause(sub.ID, in.PauseID, tiffin.Date{}, false, s.now())
	})
}

func (s *Server) selfWrite(w http.ResponseWriter, r *http.Request, fn func(b *tiffin.Book, sub *tiffin.Subscription) (tiffin.PauseResult, error)) {
	var result tiffin.PauseResult
	var view selfState
	found := false
	err := s.store.Write(func(b *tiffin.Book) error {
		sub, ok := s.selfLookup(b, r)
		if !ok {
			return errNoLink // nothing changed, so nothing is saved
		}
		found = true
		var err error
		if result, err = fn(b, sub); err != nil {
			return err
		}
		result.Pause = nil // the view below carries the pauses
		view, err = s.selfView(b, *sub)
		return err
	})
	switch {
	case !found:
		writeError(w, http.StatusNotFound, errNoLink)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"message": result.Message, "state": view})
	}
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %s", strings.TrimPrefix(err.Error(), "json: "))
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
