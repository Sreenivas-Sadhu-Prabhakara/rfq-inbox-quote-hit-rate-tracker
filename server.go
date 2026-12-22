package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/rfq-inbox-quote-hit-rate-tracker/internal/rfq"
)

const (
	maxJSON  = 1 << 20
	maxFiles = 5
	maxTotal = 25 << 20 // all drawings of one enquiry together
)

// drawingTypes are the file endings accepted. Files are only ever handed back
// as downloads, never opened by the tool.
var drawingTypes = []string{".pdf", ".png", ".jpg", ".jpeg", ".heic", ".webp", ".dxf", ".dwg", ".step", ".stp", ".iges", ".igs", ".stl", ".sldprt", ".zip"}

// Server holds two doors onto one book. The shop door has everything. The form
// door has the enquiry form and nothing else, so the link given to customers
// cannot lead to a price, another customer or a drawing.
type Server struct {
	store    *Store
	ui       fs.FS
	now      func() time.Time
	formAddr string   // where the form door listens, "" when it is shut
	formURLs []string // addresses on the shop's own network that reach it
	started  time.Time
	opened   atomic.Int64 // when the form was last opened through its own door
}

// NewServer wires a server over the store.
func NewServer(store *Store, ui fs.FS) *Server {
	return &Server{store: store, ui: ui, now: time.Now, started: time.Now()}
}

func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// Shop is the shop's own door. onlyLocal is true when it listens on this
// computer alone; it then also refuses requests addressed to any other name,
// which is how a web page elsewhere could otherwise reach in.
func (s *Server) Shop(onlyLocal bool) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(s.ui))
	mux.HandleFunc("GET /api/state", s.handleState)
	mux.HandleFunc("GET /api/form", s.handleForm)
	mux.HandleFunc("POST /api/rfq", s.handleSubmit)
	mux.HandleFunc("POST /api/enquiries", s.handleAdd)
	mux.HandleFunc("GET /api/enquiries/{id}/files/{n}", s.handleFile)
	mux.HandleFunc("POST /api/enquiries/{id}/price", s.handlePrice)
	mux.HandleFunc("POST /api/enquiries/{id}/quotes", s.handleSaveQuote)
	mux.HandleFunc("POST /api/enquiries/{id}/sent", s.handleSent)
	mux.HandleFunc("POST /api/enquiries/{id}/outcome", s.handleOutcome)
	mux.HandleFunc("POST /api/enquiries/{id}/customer", s.handleMove)
	mux.HandleFunc("POST /api/merge", s.handleMerge)
	mux.HandleFunc("PUT /api/settings", s.handleSettings)
	mux.HandleFunc("GET /api/hitrate", s.handleHitRate)
	mux.HandleFunc("GET /api/quotes.csv", s.handleCSV)
	guarded := http.NewCrossOriginProtection().Handler(mux)
	return headers(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if onlyLocal && !rfq.Loopback(strings.Trim(host, "[]")) {
			writeError(w, http.StatusForbidden, errors.New("open the tool at the address printed when it started"))
			return
		}
		guarded.ServeHTTP(w, r)
	}))
}

// Form is the customers' door.
func (s *Server) Form() http.Handler {
	mux := http.NewServeMux()
	page := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, s.ui, name) }
	}
	mux.HandleFunc("GET /{$}", page("form.html"))
	for _, a := range []string{"form.js", "style.css", "accent.css", "app.css", "theme-init.js", "ui.js", "favicon.svg"} {
		mux.HandleFunc("GET /assets/"+a, page("assets/"+a))
	}
	mux.HandleFunc("GET /api/form", func(w http.ResponseWriter, r *http.Request) {
		s.opened.Store(s.now().UnixNano())
		s.handleForm(w, r)
	})
	mux.HandleFunc("POST /api/rfq", s.handleSubmit)
	return headers(mux)
}

// ---------- the customer's form ----------

func (s *Server) handleForm(w http.ResponseWriter, r *http.Request) {
	var shop string
	s.store.Read(func(b *rfq.Book) { shop = b.Settings.ShopName })
	writeJSON(w, http.StatusOK, map[string]any{
		"shopName": shop, "suppliers": rfq.Suppliers, "types": drawingTypes, "maxFiles": maxFiles, "maxBytes": maxTotal,
	})
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) { s.receive(w, r, true) }
func (s *Server) handleAdd(w http.ResponseWriter, r *http.Request)    { s.receive(w, r, false) }

// receive takes an enquiry with its drawings. The reference goes back only
// after the drawings and the entry are both on disk.
func (s *Server) receive(w http.ResponseWriter, r *http.Request, fromLink bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxTotal+maxJSON)
	if err := r.ParseMultipartForm(4 << 20); err != nil {
		var big *http.MaxBytesError
		if errors.As(err, &big) {
			writeError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("the drawings are larger than %d MB together", maxTotal>>20))
			return
		}
		writeError(w, http.StatusBadRequest, errors.New("the enquiry did not arrive whole"))
		return
	}
	defer r.MultipartForm.RemoveAll()
	uploads := []*multipart.FileHeader{}
	total := int64(0)
	for _, h := range r.MultipartForm.File["drawing"] {
		if h.Filename == "" {
			continue
		}
		if h.Size == 0 {
			writeError(w, http.StatusBadRequest, fmt.Errorf("%s is empty: attach it again", h.Filename))
			return
		}
		if !slices.Contains(drawingTypes, strings.ToLower(filepath.Ext(h.Filename))) {
			writeError(w, http.StatusBadRequest, fmt.Errorf("%s is not a kind of file this form takes", h.Filename))
			return
		}
		total += h.Size
		uploads = append(uploads, h)
	}
	if len(uploads) > maxFiles || total > maxTotal {
		writeError(w, http.StatusBadRequest, fmt.Errorf("attach at most %d files, %d MB together", maxFiles, maxTotal>>20))
		return
	}
	form := rfq.EnquiryForm{
		Key: r.FormValue("key"), Name: r.FormValue("name"), Company: r.FormValue("company"), Phone: r.FormValue("phone"), Email: r.FormValue("email"),
		Part: r.FormValue("part"), Quantity: r.FormValue("quantity"), Material: r.FormValue("material"), MaterialBy: r.FormValue("materialBy"),
		NeedBy: r.FormValue("needBy"), Notes: r.FormValue("notes"), Channel: r.FormValue("channel"), ReceivedOn: r.FormValue("receivedOn"),
	}
	var id int
	var ref string
	err := s.store.Write(func(b *rfq.Book) error {
		if old := b.Sent(form.Key); old != nil {
			id, ref = old.ID, old.Ref()
			return errAlready
		}
		form.Files = make([]rfq.File, len(uploads))
		e, err := b.Add(form, fromLink, s.now())
		if err != nil {
			return err
		}
		for i, h := range uploads {
			in, err := h.Open()
			if err != nil {
				return err
			}
			stored, err := s.store.SaveFile(in, strings.ToLower(filepath.Ext(h.Filename)))
			in.Close()
			if err != nil {
				return err
			}
			e.Files[i] = rfq.File{Name: fileName(h.Filename), Stored: stored, Size: h.Size}
		}
		id, ref = e.ID, e.Ref()
		return nil
	})
	if err != nil && !errors.Is(err, errAlready) {
		for _, f := range form.Files {
			if f.Stored != "" {
				s.store.DropFile(f.Stored)
			}
		}
		if fromLink {
			var disk *saveError
			switch {
			case errors.As(err, &disk): // the customer is not told about the shop's disk
				writeError(w, http.StatusInternalServerError, errors.New("the shop's computer could not save your enquiry. Please contact the shop directly"))
				return
			case errors.Is(err, rfq.ErrBusy):
				writeError(w, http.StatusTooManyRequests, fmt.Errorf("%w. Please contact the shop directly", err))
				return
			}
		}
		writeRefusal(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "ref": ref, "files": len(uploads)})
}

var errAlready = errors.New("already received")

func fileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == '/' || r == '\\' || r == 0x7f {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(s, "_"))
	if r := []rune(s); len(r) > 120 {
		s = string(r[len(r)-120:]) // keep the ending
	}
	return s
}

// ---------- the shop's screens ----------

type quoteView struct {
	No         int          `json:"no"`
	SavedAt    time.Time    `json:"savedAt"`
	Quantity   int64        `json:"quantity"`
	Unit       string       `json:"unit"`
	Total      string       `json:"total"`
	ValidUntil rfq.Date     `json:"validUntil"`
	SentOn     rfq.Date     `json:"sentOn"`
	Delivery   string       `json:"delivery"`
	Lines      []lineView   `json:"lines"`
	CostTotal  string       `json:"costTotal"`
	Profit     string       `json:"profit"`
	Message    rfq.Message  `json:"message"`
	Form       rfq.CostForm `json:"form"`
}

type lineView struct {
	Label  string `json:"label"`
	Amount string `json:"amount"`
}

type fileView struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Missing bool   `json:"missing"`
}

type enquiryView struct {
	*rfq.Enquiry
	Ref       string      `json:"ref"`
	Status    rfq.Status  `json:"status"`
	Customer  string      `json:"customer"`
	Files     []fileView  `json:"files"`
	Quotes    []quoteView `json:"quotes"`
	WaitDays  int         `json:"waitDays"`  // since received, or since the last quote was sent
	PastValid bool        `json:"pastValid"` // waiting, and the price has run out
}

func (s *Server) view(b *rfq.Book, e *rfq.Enquiry, today rfq.Date) enquiryView {
	v := enquiryView{Enquiry: e, Ref: e.Ref(), Status: e.Status(), Customer: b.CustomerName(e.CustomerID), Files: []fileView{}, Quotes: []quoteView{}}
	since := e.ReceivedOn
	for _, f := range e.Files {
		v.Files = append(v.Files, fileView{f.Name, f.Size, s.store.Missing(f)})
	}
	for _, q := range e.Quotes {
		if q.SentOn != "" {
			since = q.SentOn
			v.PastValid = v.Status == rfq.Waiting && q.ValidUntil < today
		}
		v.Quotes = append(v.Quotes, quoteView{
			No: q.No, SavedAt: q.SavedAt, Quantity: q.Input.Quantity, Unit: rfq.Format(q.UnitPrice, q.Currency), Total: rfq.Format(q.Total(), q.Currency),
			ValidUntil: q.ValidUntil, SentOn: q.SentOn, Delivery: q.Delivery, Lines: lineViews(q.Cost, q.Currency), CostTotal: rfq.Format(q.Cost.Total, q.Currency),
			Profit: rfq.ProfitText(q.Total(), q.Cost.Total, q.Currency), Message: b.Message(e, q), Form: q.Form(),
		})
	}
	v.WaitDays = since.DaysUntil(today)
	return v
}

func lineViews(c rfq.Cost, currency string) []lineView {
	out := []lineView{}
	for _, l := range c.Lines {
		out = append(out, lineView{l.Label, rfq.Format(l.Amount, currency)})
	}
	return out
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	today := rfq.DayOf(s.now())
	enquiries := []enquiryView{}
	var lastFromLink *time.Time
	var settings rfq.SettingsForm
	customers := []rfq.Customer{}
	s.store.Read(func(b *rfq.Book) {
		settings = b.Settings.Form()
		used := map[int]bool{}
		for _, e := range b.Enquiries {
			enquiries = append(enquiries, s.view(b, e, today))
			used[e.CustomerID] = true
			if e.Channel == rfq.ChannelLink {
				lastFromLink = &e.RecordedAt
			}
		}
		for _, c := range b.Customers {
			if used[c.ID] {
				customers = append(customers, c)
			}
		}
	})
	var opened *time.Time
	if n := s.opened.Load(); n != 0 {
		t := time.Unix(0, n)
		opened = &t
	}
	host, _, _ := net.SplitHostPort(s.formAddr)
	writeJSON(w, http.StatusOK, map[string]any{
		"today": today, "dataFile": s.store.Path(), "filesDir": s.store.FilesDir(), "settings": settings, "customers": customers, "enquiries": enquiries,
		"lostReasons": rfq.LostReasons, "leftOutReasons": rfq.LeftOutReasons, "channels": rfq.Channels, "suppliers": rfq.Suppliers,
		"door": map[string]any{"open": s.formAddr != "", "addr": s.formAddr, "localOnly": rfq.Loopback(host), "urls": append([]string{}, s.formURLs...),
			"started": s.started, "lastOpened": opened, "lastReceived": lastFromLink},
	})
}

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	n, err := strconv.Atoi(r.PathValue("n"))
	var file rfq.File
	s.store.Read(func(b *rfq.Book) {
		if e, findErr := b.Find(id); findErr == nil && err == nil && n >= 0 && n < len(e.Files) {
			file = e.Files[n]
		}
	})
	if file.Stored == "" {
		writeError(w, http.StatusNotFound, errors.New("there is no such drawing"))
		return
	}
	f, err := os.Open(filepath.Join(s.store.FilesDir(), file.Stored))
	if err != nil {
		writeError(w, http.StatusNotFound, fmt.Errorf("%s is missing from the drawings folder", file.Name))
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
	_, _ = io.Copy(w, f)
}

func (s *Server) handlePrice(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	var in rfq.CostForm
	if !readJSON(w, r, &in) {
		return
	}
	var p rfq.Priced
	var cur string
	var err error
	s.store.Read(func(b *rfq.Book) {
		var e *rfq.Enquiry
		if e, err = b.Find(id); err == nil {
			cur = b.Settings.Currency
			p, err = b.Price(e, in)
		}
	})
	if err != nil {
		writeRefusal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"lines": lineViews(p.Cost, cur), "costTotal": rfq.Format(p.Cost.Total, cur), "suggested": rfq.Format(p.Cost.SuggestedUnit, cur),
		"unit": rfq.Format(p.UnitPrice, cur), "total": rfq.Format(p.Total(), cur), "quantity": p.Input.Quantity,
		"profit": rfq.ProfitText(p.Total(), p.Cost.Total, cur), "warnings": append([]string{}, p.Warnings...),
	})
}

func (s *Server) handleSaveQuote(w http.ResponseWriter, r *http.Request) {
	var in rfq.CostForm
	s.change(w, r, &in, func(b *rfq.Book, id int) error { _, err := b.SaveQuote(id, in, s.now()); return err })
}

func (s *Server) handleSent(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Quote int    `json:"quote"`
		On    string `json:"on"`
	}
	s.change(w, r, &in, func(b *rfq.Book, id int) error { return b.MarkSent(id, in.Quote, in.On, s.now()) })
}

func (s *Server) handleOutcome(w http.ResponseWriter, r *http.Request) {
	var in rfq.OutcomeForm
	s.change(w, r, &in, func(b *rfq.Book, id int) error { return b.Record(id, in, s.now()) })
}

func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Customer int    `json:"customer"`
		NewName  string `json:"newName"`
	}
	s.change(w, r, &in, func(b *rfq.Book, id int) error { return b.MoveTo(id, in.Customer, in.NewName) })
}

func (s *Server) handleMerge(w http.ResponseWriter, r *http.Request) {
	var in struct {
		From int `json:"from"`
		Into int `json:"into"`
	}
	s.change(w, r, &in, func(b *rfq.Book, _ int) error { return b.Merge(in.From, in.Into) })
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in rfq.SettingsForm
	s.change(w, r, &in, func(b *rfq.Book, _ int) error { return b.SaveSettings(in) })
}

// change reads a request, applies it and answers with the new state.
func (s *Server) change(w http.ResponseWriter, r *http.Request, in any, fn func(b *rfq.Book, id int) error) {
	if !readJSON(w, r, in) {
		return
	}
	id, _ := strconv.Atoi(r.PathValue("id"))
	if err := s.store.Write(func(b *rfq.Book) error { return fn(b, id) }); err != nil {
		writeRefusal(w, err)
		return
	}
	s.handleState(w, r)
}

func (s *Server) handleHitRate(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var out rfq.HitRate
	var err error
	s.store.Read(func(b *rfq.Book) { out, err = b.HitRate(q.Get("from"), q.Get("to"), rfq.DayOf(s.now())) })
	if err != nil {
		writeRefusal(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCSV(w http.ResponseWriter, r *http.Request) {
	out := bytes.NewBufferString("\ufeff") // so that Excel reads names in any script
	var err error
	s.store.Read(func(b *rfq.Book) { err = b.WriteCSV(out) })
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="quotes.csv"`)
	_, _ = w.Write(out.Bytes())
}

// ---------- plumbing ----------

func readJSON(w http.ResponseWriter, r *http.Request, into any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSON))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("could not read the request: %w", err))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

// writeRefusal tells a full disk (500) from an entry that was refused (400).
func writeRefusal(w http.ResponseWriter, err error) {
	var disk *saveError
	if errors.As(err, &disk) {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeError(w, http.StatusBadRequest, err)
}
