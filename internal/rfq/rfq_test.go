package rfq

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strings"
	"testing"
	"time"
)

var day0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)

func at(days int) time.Time { return day0.AddDate(0, 0, days) }
func on(days int) string    { return string(DayOf(at(days))) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func refused(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got error %v, want one containing %q", err, want)
	}
}

func form(name, phone string) EnquiryForm {
	return EnquiryForm{Name: name, Phone: phone, Part: "Bush", Quantity: "100", MaterialBy: Suppliers[0], Notes: "as sample", Channel: "Phone", ReceivedOn: on(0)}
}

// flat costs exactly `unit` per piece of 100, with nothing added.
func flat(unit string) CostForm {
	return CostForm{Quantity: "100", Material: unit, Outside: "0", Reject: "0", Overhead: "0", Markup: "0", ValidUntil: on(15)}
}

func add(t *testing.T, b *Book, name, phone string) *Enquiry {
	t.Helper()
	e, err := b.Add(form(name, phone), false, at(0))
	must(t, err)
	return e
}

func sent(t *testing.T, b *Book, e *Enquiry, unit string) {
	t.Helper()
	q, err := b.SaveQuote(e.ID, flat(unit), at(0))
	must(t, err)
	must(t, b.MarkSent(e.ID, q.No, on(0), at(0)))
}

func result(t *testing.T, b *Book, e *Enquiry, r Result, reason string) {
	t.Helper()
	must(t, b.Record(e.ID, OutcomeForm{Result: r, Quote: e.lastSent().No, On: on(1), Reason: reason}, at(1)))
}

func report(t *testing.T, b *Book) HitRate {
	t.Helper()
	h, err := b.HitRate("", "", DayOf(at(2)))
	must(t, err)
	return h
}

// Worked by hand: 200 good pieces at 4% rejection means 208.333 made.
// Material 45.50 x 208.333 = 9,479.17. VMC 45 + 3.5 x 208.333 = 774.167 min at
// 600/h = 7,741.67. Lathe 20 + 1.25 x 208.333 = 280.417 min at 350/h = 1,635.76.
// Outside 6 x 208.333 = 1,250.00. Together 20,106.60, 12% overhead 2,412.79,
// cost 22,519.39. Plus 20% = 27,023.268, over 200 = 135.11634, up to 135.12.
func workedForm() CostForm {
	return CostForm{Quantity: "200", Material: "45.50", Outside: "6", Reject: "4", Overhead: "12", Markup: "20", ValidUntil: on(15),
		Operations: []OperationForm{{"VMC", "600", "45", "3.5"}, {"Lathe", "350", "20", "1.25"}}}
}

func TestCostingMatchesHandCalculation(t *testing.T) {
	in, err := workedForm().Parse()
	must(t, err)
	c, err := in.Compute()
	must(t, err)
	want := []int64{947917, 774167, 163576, 125000, 241279}
	sum := int64(0)
	for i, l := range c.Lines {
		if l.Amount != want[i] {
			t.Errorf("%s = %d, want %d", l.Label, l.Amount, want[i])
		}
		sum += l.Amount
	}
	if c.Total != 2251939 || sum != c.Total || c.SuggestedUnit != 13512 {
		t.Errorf("total %d (lines %d), unit %d", c.Total, sum, c.SuggestedUnit)
	}
	if got := ProfitText(13512*200, c.Total, INR); got != "Profit ₹4,504.61: 20.0% on cost, 16.7% of the price" {
		t.Error(got)
	}
	if got := ProfitText(12500, 10000, PHP); got != "Profit ₱25.00: 25.0% on cost, 20.0% of the price" {
		t.Error(got)
	}
	if got := ProfitText(9000, 10000, INR); !strings.HasPrefix(got, "Loss ₹10.00") {
		t.Error(got)
	}
}

func TestBlankCostIsRefusedNotReadAsZero(t *testing.T) {
	blank := []func(*CostForm){
		func(f *CostForm) { f.Material = " " }, func(f *CostForm) { f.Outside = "" }, func(f *CostForm) { f.Reject = "" },
		func(f *CostForm) { f.Overhead = "" }, func(f *CostForm) { f.Markup = "" }, func(f *CostForm) { f.Quantity = "" },
		func(f *CostForm) { f.Operations[1].Cycle = "" }, func(f *CostForm) { f.Operations[0].Rate = "" },
	}
	for i, clear := range blank {
		f := workedForm()
		clear(&f)
		if _, err := f.Parse(); err == nil || !strings.Contains(err.Error(), "blank") {
			t.Errorf("case %d: %v", i, err)
		}
	}
	zero := workedForm()
	zero.Operations[0].Rate = "0"
	in, err := zero.Parse()
	must(t, err)
	_, err = in.Compute()
	refused(t, err, "rate of 0")
}

func TestParseDecimal(t *testing.T) {
	for typed, want := range map[string]int64{"1250.5": 125050, "1,250.50": 125050, "1,23,456": 12345600, "123,456.7": 12345670, "0": 0} {
		if n, err := parseDecimal("x", typed, 2, maxMinor); err != nil || n != want {
			t.Errorf("%q = %d, %v", typed, n, err)
		}
	}
	for _, typed := range []string{"", "12,50", "-1", "1e3", "1.234", ".5", "1.", "₹5", "12 50", "99999999999999999999"} {
		if n, err := parseDecimal("x", typed, 2, maxMinor); err == nil {
			t.Errorf("%q was read as %d", typed, n)
		}
	}
}

func TestFormat(t *testing.T) {
	for _, c := range []struct {
		n    int64
		cur  string
		want string
	}{{5, INR, "₹0.05"}, {99900, INR, "₹999.00"}, {100000, INR, "₹1,000.00"}, {12345678900, INR, "₹12,34,56,789.00"}, {12345678900, PHP, "₱123,456,789.00"}, {-150, INR, "-₹1.50"}} {
		if got := Format(c.n, c.cur); got != c.want {
			t.Errorf("%d: %s, want %s", c.n, got, c.want)
		}
	}
}

func TestPriceWarnings(t *testing.T) {
	b := New()
	e := add(t, b, "Asha", "9811111111")
	f := flat("50")
	f.Quantity, f.UnitPrice = "50", "49.99"
	p, err := b.Price(e, f)
	must(t, err)
	all := strings.Join(p.Warnings, "\n")
	for _, want := range []string{"below cost: the lot loses ₹0.50", "asked for 100 pieces and this quote is for 50", "No machine time"} {
		if !strings.Contains(all, want) {
			t.Errorf("no warning %q in %q", want, all)
		}
	}
	f.Material, f.Outside = "0", "50"
	p, err = b.Price(e, f)
	must(t, err)
	if !strings.Contains(strings.Join(p.Warnings, ""), "Material is 0") {
		t.Error("missing material not flagged")
	}
	f.UnitPrice = "0"
	_, err = b.Price(e, f)
	refused(t, err, "is 0")
	f.Quantity, f.UnitPrice = "10000000", "9999999999"
	_, err = b.Price(e, f)
	refused(t, err, "more than the tool will price")
}

// Silence, unsent quotes, revised quotes and small samples are the four ways a
// hit rate flatters the shop.
func TestHitRateIsNotFlattered(t *testing.T) {
	b := New()
	name := func(i int) (string, string) { return fmt.Sprintf("Customer %d", i), fmt.Sprintf("98000000%02d", i) }
	var es []*Enquiry
	for i := range 8 {
		n, p := name(i)
		es = append(es, add(t, b, n, p))
	}
	sent(t, b, es[0], "10")
	sent(t, b, es[0], "9") // revised: still one chance
	sent(t, b, es[0], "8")
	result(t, b, es[0], Won, "")
	sent(t, b, es[1], "10")
	result(t, b, es[1], Lost, ReasonPrice)
	sent(t, b, es[2], "10")
	result(t, b, es[2], NoAnswer, "")
	sent(t, b, es[3], "10") // waiting
	_, err := b.SaveQuote(es[4].ID, flat("10"), at(0))
	must(t, err) // saved, never sent
	must(t, b.Record(es[5].ID, OutcomeForm{Result: LeftOut, Reason: "Not a real enquiry"}, at(1)))
	sent(t, b, es[6], "10")
	must(t, b.Record(es[6].ID, OutcomeForm{Result: LeftOut, Reason: "Recorded by mistake"}, at(1)))
	// es[7] was never touched

	h := report(t, b)
	a := h.All
	if a.Quoted != 4 || a.Won != 1 || a.Lost != 1 || a.LostOnPrice != 1 || a.NoAnswer != 1 || a.Waiting != 1 {
		t.Errorf("%+v", a)
	}
	if a.Rate != "33%" || a.Low != "25%" || a.High != "50%" || !a.Few {
		t.Errorf("rate %s, from %s to %s, few %v", a.Rate, a.Low, a.High, a.Few)
	}
	if h.NeverQuoted != 2 || h.LeftOut != 2 || h.LeftOutSent != 1 {
		t.Errorf("never quoted %d, left out %d (%d sent)", h.NeverQuoted, h.LeftOut, h.LeftOutSent)
	}
	late, err := b.HitRate("", "", DayOf(at(16)))
	must(t, err)
	if late.All.PastValid != 1 || late.All.Waiting != 1 {
		t.Errorf("a price that ran out must stay waiting and be flagged: %+v", late.All)
	}
	for _, sum := range [][]Tally{h.Customers, h.Bands} {
		n := 0
		for _, x := range sum {
			n += x.Quoted
		}
		if n != a.Quoted {
			t.Errorf("a table adds up to %d, the total is %d", n, a.Quoted)
		}
	}
}

func TestNothingDecidedShowsNoRate(t *testing.T) {
	b := New()
	if a := report(t, b).All; a.Rate != "" || a.Low != "" {
		t.Errorf("empty book: %+v", a)
	}
	sent(t, b, add(t, b, "Asha", ""), "10")
	if a := report(t, b).All; a.Rate != "" || a.Low != "0%" || a.High != "100%" {
		t.Errorf("all waiting: %+v", a)
	}
}

func TestRateRounding(t *testing.T) {
	for _, c := range []struct {
		part, whole int
		want        string
	}{{0, 7, "0%"}, {7, 7, "100%"}, {199, 200, "99%"}, {1, 300, "1%"}, {1, 8, "13%"}, {2, 3, "67%"}} {
		if got := rate(c.part, c.whole); got != c.want {
			t.Errorf("%d/%d = %s, want %s", c.part, c.whole, got, c.want)
		}
	}
}

func TestPriceBandEdgesAndTheQuoteThatCounts(t *testing.T) {
	b := New() // bands at 10,000 / 50,000 / 2,00,000
	for i, unit := range []string{"99.99", "100", "499.99", "500", "2000"} {
		sent(t, b, add(t, b, fmt.Sprint("C", i), fmt.Sprintf("981000000%d", i)), unit)
	}
	got := []int{}
	h := report(t, b)
	for _, x := range h.Bands {
		got = append(got, x.Quoted)
	}
	if fmt.Sprint(got) != "[1 2 1 1]" {
		t.Errorf("bands %v", got)
	}
	if h.Bands[1].Label != "₹10,000 to below ₹50,000" || h.Bands[3].Label != "₹2,00,000 and over" {
		t.Errorf("%q %q", h.Bands[1].Label, h.Bands[3].Label)
	}
	// The customer took the first price although a cheaper one had gone out.
	b = New()
	e := add(t, b, "Asha", "")
	sent(t, b, e, "600")
	sent(t, b, e, "50")
	must(t, b.Record(e.ID, OutcomeForm{Result: Won, Quote: 1, On: on(1)}, at(1)))
	if h := report(t, b); h.Bands[2].Won != 1 {
		t.Errorf("won at 60,000, counted in %+v", h.Bands)
	}
}

func TestResultsRecordedLateOrOutOfOrderCountTheSame(t *testing.T) {
	run := func(order []int) HitRate {
		b := New()
		var es []*Enquiry
		for i := range 3 {
			e := add(t, b, fmt.Sprint("C", i), fmt.Sprintf("981000000%d", i))
			sent(t, b, e, "10")
			es = append(es, e)
		}
		for _, i := range order {
			result(t, b, es[i], []Result{Won, Lost, NoAnswer}[i], []string{"", "Other", ""}[i])
		}
		return report(t, b)
	}
	if a, z := fmt.Sprint(run([]int{0, 1, 2})), fmt.Sprint(run([]int{2, 1, 0})); a != z {
		t.Errorf("%s\n%s", a, z)
	}
}

func TestResultHistoryIsKept(t *testing.T) {
	b := New()
	e := add(t, b, "Asha", "")
	refused(t, b.Record(e.ID, OutcomeForm{Result: Won, Quote: 1, On: on(1)}, at(1)), "marked as sent")
	q, err := b.SaveQuote(e.ID, flat("10"), at(0))
	must(t, err)
	refused(t, b.Record(e.ID, OutcomeForm{Result: Won, Quote: 1, On: on(1)}, at(1)), "marked as sent")
	must(t, b.MarkSent(e.ID, q.No, on(0), at(0)))
	refused(t, b.MarkSent(e.ID, q.No, on(0), at(0)), "already")
	q2, err := b.SaveQuote(e.ID, flat("9"), at(0))
	must(t, err)
	refused(t, b.Record(e.ID, OutcomeForm{Result: Won, Quote: q2.No, On: on(1)}, at(1)), "marked as sent")
	refused(t, b.Record(e.ID, OutcomeForm{Result: Won, Quote: 1, On: on(2)}, at(1)), "future")
	refused(t, b.Record(e.ID, OutcomeForm{Result: Won, Quote: 1, On: on(-1)}, at(1)), "before that quote")
	refused(t, b.Record(e.ID, OutcomeForm{Result: Lost, Quote: 1, On: on(1)}, at(1)), "why it was lost")
	result(t, b, e, Won, "")
	refused(t, b.Record(e.ID, OutcomeForm{Result: Lost, Quote: 1, On: on(1), Reason: "Other"}, at(1)), "still open")
	_, err = b.SaveQuote(e.ID, flat("8"), at(1))
	refused(t, err, "reopen")
	refused(t, b.MarkSent(e.ID, 2, on(1), at(1)), "no open quote")
	must(t, b.Record(e.ID, OutcomeForm{Result: Reopened}, at(1)))
	if e.Status() != Waiting {
		t.Errorf("status %s", e.Status())
	}
	result(t, b, e, Lost, ReasonPrice)
	if len(e.Outcomes) != 3 || e.Outcomes[0].Result != Won || e.Status() != IsLost {
		t.Errorf("history %+v", e.Outcomes)
	}
}

func TestSentDates(t *testing.T) {
	b := New()
	e := add(t, b, "Asha", "")
	_, err := b.SaveQuote(e.ID, flat("10"), at(0))
	must(t, err)
	refused(t, b.MarkSent(e.ID, 1, on(1), at(0)), "future")
	refused(t, b.MarkSent(e.ID, 1, on(-1), at(0)), "before the enquiry")
	refused(t, b.MarkSent(e.ID, 1, on(16), at(20)), "already run out")
	_, err = b.SaveQuote(e.ID, flat("9"), at(0))
	must(t, err)
	refused(t, b.MarkSent(e.ID, 1, on(0), at(0)), "newest")
}

func TestOldQuotesDoNotMoveWhenRatesChange(t *testing.T) {
	b := New()
	f := b.Settings.Form()
	f.Machines = []MachineForm{{"VMC", "600"}}
	must(t, b.SaveSettings(f))
	e := add(t, b, "Asha", "")
	q, err := b.SaveQuote(e.ID, workedForm(), at(0))
	must(t, err)
	before := fmt.Sprintf("%+v", *q)
	f.Machines[0].Rate = "900"
	must(t, b.SaveSettings(f))
	if after := fmt.Sprintf("%+v", e.Quotes[0]); after != before {
		t.Error("a saved quote changed with the rate list")
	}
	f.Currency = PHP
	refused(t, b.SaveSettings(f), "currency cannot change")
	again, err := e.Quotes[0].Form().Parse()
	must(t, err)
	if fmt.Sprintf("%+v", again) != fmt.Sprintf("%+v", e.Quotes[0].Input) {
		t.Errorf("a quote does not survive being typed back:\n%+v\n%+v", again, e.Quotes[0].Input)
	}
}

func TestCustomersAreMatchedByNumberAndNeverByNameAlone(t *testing.T) {
	b := New()
	a := add(t, b, "Sharma Engg. Pvt Ltd", "98111 11111")
	same := add(t, b, "Ravi", "+91-9811111111")
	if same.CustomerID != a.CustomerID {
		t.Error("the same phone number typed two ways made two customers")
	}
	if same.Contact.Name != "Ravi" {
		t.Error("the name as typed was lost")
	}
	other := add(t, b, "SHARMA ENGINEERING", "9822222222")
	if other.CustomerID == a.CustomerID {
		t.Error("two customers were merged on their name alone")
	}
	l := b.Lookalikes()
	if len(l) != 1 || l[0].A.ID != a.CustomerID || l[0].B.ID != other.CustomerID {
		t.Fatalf("lookalikes %+v", l)
	}
	must(t, b.Merge(other.CustomerID, a.CustomerID))
	if len(b.Lookalikes()) != 0 || other.CustomerID != a.CustomerID {
		t.Error("merge did not take")
	}
	must(t, b.MoveTo(other.ID, 0, "Sharma Engineering, Pune"))
	if other.CustomerID == a.CustomerID || same.CustomerID != a.CustomerID {
		t.Error("one enquiry could not be taken out again")
	}
	if add(t, b, "X", "").CustomerID == add(t, b, "Y", "").CustomerID {
		t.Error("two enquiries with no number were taken for one customer")
	}
}

func TestDialable(t *testing.T) {
	for _, c := range []struct{ typed, cur, want string }{
		{"98111 11111", INR, "919811111111"}, {"098111-11111", INR, "919811111111"}, {"919811111111", INR, "919811111111"},
		{"9123456789", INR, "919123456789"}, {"+91 98111 11111", PHP, "919811111111"}, {"0917 123 4567", PHP, "639171234567"},
		{"9171234567", PHP, "639171234567"}, {"0063 917 123 4567", INR, "639171234567"},
		{"022 2345 6789", INR, ""}, {"(02) 8123 4567", PHP, ""}, {"0817 123 4567", PHP, ""}, {"12345", INR, ""}, {"call me", INR, ""},
	} {
		if got := Dialable(c.typed, c.cur); got != c.want {
			t.Errorf("%s in %s = %q, want %q", c.typed, c.cur, got, c.want)
		}
	}
}

func TestMessage(t *testing.T) {
	b := New()
	f := b.Settings.Form()
	f.ShopName = "Test Shop"
	must(t, b.SaveSettings(f))
	in := form("Asha", "02 8123 4567")
	in.Email = "a?bcc=x@example.com"
	in.Part = "Shaft & key"
	e, err := b.Add(in, false, at(0))
	must(t, err)
	q, err := b.SaveQuote(e.ID, workedForm(), at(0))
	must(t, err)
	m := b.Message(e, *q)
	for _, want := range []string{"Quotation RFQ-0001/1 from Test Shop", "Quantity: 200 pieces", "₹135.12 per piece", "₹27,024.00", "16 Dec 2026"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("no %q in %q", want, m.Text)
		}
	}
	for _, secret := range []string{"22,519", "VMC", "20.0%"} {
		if strings.Contains(m.Text, secret) {
			t.Errorf("the message gives away %q", secret)
		}
	}
	if m.Dials != "" || !strings.HasPrefix(m.WhatsApp, "https://wa.me/?text=Quotation%20RFQ") || !strings.Contains(m.WhatsApp, "Shaft%20%26%20key") {
		t.Error(m.WhatsApp)
	}
	if !strings.HasPrefix(m.Email, "mailto:a%3Fbcc=x@example.com?subject=") {
		t.Error(m.Email)
	}
}

func TestLinkEnquiryNeedsAWayToReply(t *testing.T) {
	b := New()
	f := form("Asha", "")
	_, err := b.Add(f, true, at(0))
	refused(t, err, "cannot reply")
	f.Phone, f.Notes = "9811111111", ""
	_, err = b.Add(f, true, at(0))
	refused(t, err, "attach a drawing")
	f.Notes, f.Channel, f.ReceivedOn = "as sample", "Phone", "2020-01-01"
	e, err := b.Add(f, true, at(0))
	must(t, err)
	if e.Channel != ChannelLink || e.ReceivedOn != DayOf(at(0)) {
		t.Errorf("the sender set the channel or the date: %s %s", e.Channel, e.ReceivedOn)
	}
	for _, q := range []string{"", "0", "1.5", "-3", "ten"} {
		f.Quantity = q
		if _, err := b.Add(f, true, at(0)); err == nil {
			t.Errorf("quantity %q accepted", q)
		}
	}
	f.Quantity = "5"
	for range LinkLimitPerHour - 1 {
		_, err = b.Add(f, true, at(0))
		must(t, err)
	}
	_, err = b.Add(f, true, at(0))
	refused(t, err, "too many")
	_, err = b.Add(f, true, at(0).Add(61*time.Minute))
	must(t, err)
	_, err = b.Add(form("Typed in", ""), false, at(0))
	must(t, err)
}

func TestCustomerLinkMustWorkElsewhere(t *testing.T) {
	b := New()
	for _, link := range []string{"http://localhost:8081", "http://127.0.0.1:8081/", "http://[::1]:8081", "http://0.0.0.0:8081", "rfq.example.com", "javascript:alert(1)"} {
		f := b.Settings.Form()
		f.PublicLink = link
		if b.SaveSettings(f) == nil {
			t.Errorf("%s accepted", link)
		}
	}
	f := b.Settings.Form()
	f.PublicLink = "https://rfq.example.com/"
	must(t, b.SaveSettings(f))
	f.Bands = []string{"50000", "", "10000"}
	refused(t, b.SaveSettings(f), "higher than")
}

func TestCSVHasEverythingAndNoFormulas(t *testing.T) {
	b := New()
	bad := form("=HYPERLINK(1)", "")
	bad.Part = " @SUM(A1)"
	e, err := b.Add(bad, false, at(0))
	must(t, err)
	sent(t, b, e, "10")
	sent(t, b, e, "9")
	result(t, b, e, Lost, ReasonPrice)
	add(t, b, "Never quoted", "")
	var out bytes.Buffer
	must(t, b.WriteCSV(&out))
	rows, err := csv.NewReader(&out).ReadAll()
	must(t, err)
	if len(rows) != 4 {
		t.Fatalf("%d rows", len(rows))
	}
	last := len(rows[0]) - 1
	if rows[1][3] != "'=HYPERLINK(1)" || rows[1][5] != "'@SUM(A1)" {
		t.Errorf("%q", rows[1])
	}
	if rows[1][last] != "no" || rows[2][last] != "yes" || rows[3][last] != "no" || rows[2][11] != "900.00" {
		t.Errorf("%q", rows)
	}
}

func TestHitRatePeriod(t *testing.T) {
	b := New()
	sent(t, b, add(t, b, "Asha", ""), "10")
	for _, c := range []struct {
		from, to string
		want     int
	}{{on(0), on(0), 1}, {on(1), "", 0}, {"", on(-1), 0}} {
		h, err := b.HitRate(c.from, c.to, DayOf(at(2)))
		must(t, err)
		if h.All.Quoted != c.want {
			t.Errorf("%s to %s: %d", c.from, c.to, h.All.Quoted)
		}
	}
	_, err := b.HitRate(on(1), on(0), DayOf(at(2)))
	refused(t, err, "before")
}

// A new price starts from the last quote, rates and all. If the rate list has
// moved since, the shop must be told before the old rate goes out again.
func TestRequoteAtAnOldRateIsPointedOut(t *testing.T) {
	b := New()
	e := add(t, b, "Asha", "9811111111")
	must(t, b.SaveSettings(SettingsForm{Currency: INR, ValidDays: "15", Machines: []MachineForm{{"VMC", "650"}}}))
	f := flat("10")
	f.Operations = []OperationForm{{"vmc ", "600", "10", "1"}, {"Grinder", "400", "5", "1"}}
	p, err := b.Price(e, f)
	must(t, err)
	all := strings.Join(p.Warnings, "\n")
	if !strings.Contains(all, "vmc is costed at ₹600.00 an hour, and your rate list now says ₹650.00") {
		t.Errorf("old rate not pointed out: %q", all)
	}
	if strings.Contains(all, "Grinder") {
		t.Errorf("a machine not on the list was flagged: %q", all)
	}
	f.Operations[0].Rate = "650"
	p, err = b.Price(e, f)
	must(t, err)
	if strings.Contains(strings.Join(p.Warnings, ""), "rate list now says") {
		t.Errorf("flagged at the current rate: %q", p.Warnings)
	}
}
