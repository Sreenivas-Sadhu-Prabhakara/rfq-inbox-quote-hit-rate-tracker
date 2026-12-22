package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sreenivas-sadhu-prabhakara/rfq-inbox-quote-hit-rate-tracker/internal/rfq"
)

func newTest(t *testing.T) (*Server, http.Handler, http.Handler) {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "x-data.json"))
	if err != nil {
		t.Fatal(err)
	}
	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		t.Fatal(err)
	}
	s := NewServer(store, ui)
	return s, s.Shop(true), s.Form()
}

func send(h http.Handler, method, target, contentType string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://127.0.0.1:8080"+target, bytes.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func enquiry(files map[string]string, change map[string]string) (string, []byte) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	fields := map[string]string{"key": "k1", "name": "Asha", "phone": "9811111111", "part": "Bush", "quantity": "100", "materialBy": rfq.Suppliers[0]}
	for k, v := range change {
		fields[k] = v
	}
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	for name, content := range files {
		f, _ := w.CreateFormFile("drawing", name)
		_, _ = f.Write([]byte(content))
	}
	_ = w.Close()
	return w.FormDataContentType(), b.Bytes()
}

func count(s *Server) (n int) {
	s.store.Read(func(b *rfq.Book) { n = len(b.Enquiries) })
	return n
}

func drawings(s *Server) int {
	entries, _ := os.ReadDir(s.store.FilesDir())
	return len(entries)
}

func TestFormDoorServesOnlyTheForm(t *testing.T) {
	s, shop, form := newTest(t)
	ct, body := enquiry(map[string]string{"bush.pdf": "drawing"}, nil)
	if w := send(form, "POST", "/api/rfq", ct, body); w.Code != 201 {
		t.Fatal(w.Code, w.Body)
	}
	for _, path := range []string{"/api/state", "/index.html", "/assets/app.js", "/api/quotes.csv", "/api/hitrate", "/api/enquiries/1/files/0", "/assets/", "/form.html", "/assets/../index.html"} {
		if w := send(form, "GET", path, "", nil); w.Code == 200 {
			t.Errorf("the form door served %s", path)
		}
		if strings.HasPrefix(path, "/api") {
			if w := send(shop, "GET", path, "", nil); w.Code != 200 {
				t.Errorf("the shop door refused %s: %d", path, w.Code)
			}
		}
	}
	for _, path := range []string{"/api/enquiries", "/api/enquiries/1/outcome", "/api/enquiries/1/quotes", "/api/merge"} {
		if w := send(form, "POST", path, "application/json", []byte("{}")); w.Code < 400 {
			t.Errorf("the form door took a POST to %s", path)
		}
	}
	for _, path := range []string{"/", "/api/form", "/assets/form.js", "/assets/style.css"} {
		if w := send(form, "GET", path, "", nil); w.Code != 200 {
			t.Errorf("the form door refused %s: %d", path, w.Code)
		}
	}
	if s.opened.Load() == 0 {
		t.Error("opening the form was not noted")
	}
}

func TestRetryIsNotASecondEnquiry(t *testing.T) {
	s, _, form := newTest(t)
	ct, body := enquiry(map[string]string{"bush.pdf": "drawing"}, nil)
	first, second := send(form, "POST", "/api/rfq", ct, body), send(form, "POST", "/api/rfq", ct, body)
	if first.Body.String() != second.Body.String() || count(s) != 1 || drawings(s) != 1 {
		t.Errorf("%s %s, %d enquiries, %d drawings", first.Body, second.Body, count(s), drawings(s))
	}
	ct, body = enquiry(nil, map[string]string{"key": "k2", "notes": "changed"})
	if w := send(form, "POST", "/api/rfq", ct, body); w.Code != 201 || count(s) != 2 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestNothingIsConfirmedUnlessSaved(t *testing.T) {
	s, _, form := newTest(t)
	for name, files := range map[string]map[string]string{"empty": {"a.pdf": ""}, "kind": {"a.exe": "x"}, "too many": {"1.pdf": "x", "2.pdf": "x", "3.pdf": "x", "4.pdf": "x", "5.pdf": "x", "6.pdf": "x"}} {
		ct, body := enquiry(files, nil)
		if w := send(form, "POST", "/api/rfq", ct, body); w.Code != 400 {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	ct, body := enquiry(map[string]string{"a.pdf": strings.Repeat("x", maxTotal+2*maxJSON)}, nil)
	if w := send(form, "POST", "/api/rfq", ct, body); w.Code != 413 {
		t.Errorf("too large: %d %s", w.Code, w.Body)
	}
	ct, body = enquiry(map[string]string{"a.pdf": "drawing"}, nil)
	if w := send(form, "POST", "/api/rfq", ct, body[:len(body)/2]); w.Code != 400 {
		t.Errorf("cut short: %d %s", w.Code, w.Body)
	}
	// A folder where the data file should be: the drawing saves, the entry cannot.
	if err := os.Mkdir(s.store.Path(), 0o700); err != nil {
		t.Fatal(err)
	}
	w := send(form, "POST", "/api/rfq", ct, body)
	if w.Code != 500 || strings.Contains(w.Body.String(), s.store.Path()) || strings.Contains(w.Body.String(), "RFQ-") {
		t.Errorf("disk failure: %d %s", w.Code, w.Body)
	}
	if count(s) != 0 || drawings(s) != 0 {
		t.Errorf("%d enquiries and %d drawings left behind", count(s), drawings(s))
	}
}

func TestShopDoorRefusesOtherSites(t *testing.T) {
	s, shop, _ := newTest(t)
	ct, body := enquiry(nil, map[string]string{"channel": "Phone", "receivedOn": "2026-01-01"})
	r := httptest.NewRequest("POST", "http://127.0.0.1:8080/api/enquiries", bytes.NewReader(body))
	r.Header.Set("Content-Type", ct)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	shop.ServeHTTP(w, r)
	if w.Code != 403 || count(s) != 0 {
		t.Errorf("cross-site post: %d", w.Code)
	}
	r = httptest.NewRequest("GET", "http://evil.example/api/state", nil)
	w = httptest.NewRecorder()
	shop.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("request under another name: %d", w.Code)
	}
}

func TestDrawingComesBackWholeAndLossIsShown(t *testing.T) {
	s, shop, form := newTest(t)
	ct, body := enquiry(map[string]string{"शाफ्ट <b>.PDF": "the drawing"}, nil)
	if w := send(form, "POST", "/api/rfq", ct, body); w.Code != 201 {
		t.Fatal(w.Body)
	}
	w := send(shop, "GET", "/api/enquiries/1/files/0", "", nil)
	if w.Body.String() != "the drawing" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || w.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("%s %v", w.Body, w.Header())
	}
	missing := func() bool {
		var state struct{ Enquiries []struct{ Files []fileView } }
		if err := json.Unmarshal(send(shop, "GET", "/api/state", "", nil).Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		return state.Enquiries[0].Files[0].Missing
	}
	if missing() {
		t.Error("the drawing is there and was called missing")
	}
	s.store.Read(func(b *rfq.Book) { s.store.DropFile(b.Enquiries[0].Files[0].Stored) })
	if !missing() || send(shop, "GET", "/api/enquiries/1/files/0", "", nil).Code != 404 {
		t.Error("a lost drawing was not reported")
	}
}

func TestStoreReopensAndRefusesDamage(t *testing.T) {
	s, _, form := newTest(t)
	ct, body := enquiry(map[string]string{"a.pdf": "x"}, nil)
	send(form, "POST", "/api/rfq", ct, body)
	path := s.store.Path()
	again, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	// A second copy of the tool saves; the first must not write over it.
	if err := again.Write(func(b *rfq.Book) error { return b.MoveTo(1, 0, "Renamed") }); err != nil {
		t.Fatal(err)
	}
	if err := s.store.Write(func(b *rfq.Book) error { return b.MoveTo(1, 0, "Other") }); err == nil || !strings.Contains(err.Error(), "NOT SAVED") {
		t.Errorf("overwrote another copy's work: %v", err)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("the data file is %v", info.Mode())
	}
	for _, damaged := range []string{"", "{", `{"version":9}`} {
		if err := os.WriteFile(path, []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil {
			t.Errorf("%q opened as a good file", damaged)
		}
	}
}
