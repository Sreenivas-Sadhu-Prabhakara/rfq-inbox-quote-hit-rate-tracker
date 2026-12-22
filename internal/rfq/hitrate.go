package rfq

import (
	"encoding/csv"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
)

// FewDecided is the number of decided quotes below which a rate is shown as
// too few to rely on. It is this tool's own choice.
const FewDecided = 10

// Tally counts enquiries, not quotes: three prices sent for one part are one
// chance to win it.
type Tally struct {
	Label       string `json:"label"`
	CustomerID  int    `json:"customerId,omitempty"`
	Quoted      int    `json:"quoted"` // enquiries with a quote marked as sent
	Won         int    `json:"won"`
	Lost        int    `json:"lost"`
	LostOnPrice int    `json:"lostOnPrice"`
	NoAnswer    int    `json:"noAnswer"`
	Waiting     int    `json:"waiting"`
	PastValid   int    `json:"pastValid"` // waiting, and the price has run out
	Rate        string `json:"rate"`      // won out of decided, "" when nothing is decided
	Low         string `json:"low"`       // if every waiting quote is lost
	High        string `json:"high"`      // if every waiting quote is won
	Few         bool   `json:"few"`
}

// Decided is won, lost or closed with no answer. Silence counts against the
// shop: leaving it out would flatter the rate.
func (t Tally) Decided() int { return t.Won + t.Lost + t.NoAnswer }

func (t *Tally) add(e *Enquiry, today Date) {
	t.Quoted++
	switch e.Status() {
	case IsWon:
		t.Won++
	case IsLost:
		t.Lost++
		if e.Outcomes[len(e.Outcomes)-1].Reason == ReasonPrice {
			t.LostOnPrice++
		}
	case IsSilent:
		t.NoAnswer++
	default:
		t.Waiting++
		if e.lastSent().ValidUntil < today {
			t.PastValid++
		}
	}
}

func (t *Tally) finish() {
	if d := t.Decided(); d > 0 {
		t.Rate = rate(t.Won, d)
		t.Few = d < FewDecided
	}
	if t.Quoted > 0 {
		t.Low, t.High = rate(t.Won, t.Quoted), rate(t.Won+t.Waiting, t.Quoted)
	}
}

// rate is a whole percentage, a half going up. 0% and 100% are kept for none
// and all: 199 out of 200 reads 99%.
func rate(part, whole int) string {
	p := (200*part + whole) / (2 * whole)
	if p == 0 && part > 0 {
		p = 1
	}
	if p == 100 && part < whole {
		p = 99
	}
	return fmt.Sprintf("%d%%", p)
}

// HitRate is the whole report.
type HitRate struct {
	All       Tally   `json:"all"`
	Customers []Tally `json:"customers"`
	Bands     []Tally `json:"bands"`
	// What the rate leaves out, so that it cannot be mistaken for the whole story.
	NeverQuoted int         `json:"neverQuoted"` // open, no quote marked as sent
	LeftOut     int         `json:"leftOut"`
	LeftOutSent int         `json:"leftOutSent"` // of those, how many had a sent quote
	Lookalikes  []Lookalike `json:"lookalikes"`
}

// Lookalike is two customers who may be one.
type Lookalike struct {
	A Customer `json:"a"`
	B Customer `json:"b"`
}

// counted is the quote that decides the price band: the one the customer
// answered, or the newest one sent while the shop waits.
func (e *Enquiry) counted() *Quote {
	if n := len(e.Outcomes); n > 0 && e.Outcomes[n-1].Quote > 0 {
		return &e.Quotes[e.Outcomes[n-1].Quote-1]
	}
	return e.lastSent()
}

func (b *Book) band(total int64) int {
	for i, limit := range b.Settings.Bands {
		if total < limit {
			return i
		}
	}
	return len(b.Settings.Bands)
}

func (b *Book) bandLabel(i int) string {
	limits, cur := b.Settings.Bands, b.Settings.Currency
	short := func(n int64) string { return strings.TrimSuffix(Format(n, cur), ".00") }
	switch {
	case len(limits) == 0:
		return "Any total"
	case i == 0:
		return "Below " + short(limits[0])
	case i == len(limits):
		return short(limits[i-1]) + " and over"
	}
	return short(limits[i-1]) + " to below " + short(limits[i])
}

// HitRate counts every enquiry whose first quote was sent between from and to;
// either may be "". Enquiries with nothing sent are placed by the day received.
func (b *Book) HitRate(from, to string, today Date) (HitRate, error) {
	var start, end Date
	var err error
	if from != "" {
		if start, err = parseDate("the from date", from); err != nil {
			return HitRate{}, err
		}
	}
	if to != "" {
		if end, err = parseDate("the to date", to); err != nil {
			return HitRate{}, err
		}
		if end < start {
			return HitRate{}, fmt.Errorf("the to date is before the from date")
		}
	}
	out := HitRate{All: Tally{Label: "All customers"}, Customers: []Tally{}, Lookalikes: b.Lookalikes()}
	for i := 0; i <= len(b.Settings.Bands); i++ {
		out.Bands = append(out.Bands, Tally{Label: b.bandLabel(i)})
	}
	byCustomer := map[int]*Tally{}
	for _, e := range b.Enquiries {
		sent := e.firstSentOn()
		day := sent
		if day == "" {
			day = e.ReceivedOn
		}
		if day < start || (end != "" && day > end) {
			continue
		}
		if e.Status() == IsLeftOut {
			out.LeftOut++
			if sent != "" {
				out.LeftOutSent++
			}
			continue
		}
		if sent == "" {
			out.NeverQuoted++
			continue
		}
		t := byCustomer[e.CustomerID]
		if t == nil {
			t = &Tally{Label: b.CustomerName(e.CustomerID), CustomerID: e.CustomerID}
			byCustomer[e.CustomerID] = t
		}
		t.add(e, today)
		out.All.add(e, today)
		out.Bands[b.band(e.counted().Total())].add(e, today)
	}
	out.All.finish()
	for i := range out.Bands {
		out.Bands[i].finish()
	}
	for _, t := range byCustomer {
		t.finish()
		out.Customers = append(out.Customers, *t)
	}
	slices.SortFunc(out.Customers, func(x, y Tally) int {
		if x.Quoted != y.Quoted {
			return y.Quoted - x.Quoted
		}
		if c := strings.Compare(strings.ToLower(x.Label), strings.ToLower(y.Label)); c != 0 {
			return c
		}
		return x.CustomerID - y.CustomerID
	})
	return out, nil
}

var companyWords = map[string]string{
	"pvt": "", "private": "", "ltd": "", "limited": "", "llp": "", "inc": "", "incorporated": "", "corp": "", "corporation": "",
	"co": "", "company": "", "the": "", "and": "", "ms": "", "engg": "engineering", "eng": "engineering", "engrs": "engineers", "ind": "industries", "inds": "industries",
}

// nameKey is a name without case, punctuation, company endings or spaces.
// shortcut: spelling mistakes are not caught, add an edit distance if shops
// report split customers.
func nameKey(name string) string {
	name = strings.ReplaceAll(strings.ToLower(name), "m/s", " ")
	var key strings.Builder
	for _, w := range strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) }) {
		if short, ok := companyWords[w]; ok {
			w = short
		}
		key.WriteString(w)
	}
	return key.String()
}

// Lookalikes lists customers in use whose names differ only in the ways names
// usually do. They are shown to the shop, never merged on its behalf.
func (b *Book) Lookalikes() []Lookalike {
	used := map[int]bool{}
	for _, e := range b.Enquiries {
		used[e.CustomerID] = true
	}
	first, out := map[string]Customer{}, []Lookalike{}
	for _, c := range b.Customers {
		key := nameKey(c.Name)
		if !used[c.ID] || key == "" {
			continue
		}
		if a, ok := first[key]; ok {
			out = append(out, Lookalike{a, c})
		} else {
			first[key] = c
		}
	}
	return out
}

// safeCell stops a spreadsheet from running text a stranger typed as a formula.
func safeCell(s string) string {
	if t := strings.TrimLeft(s, " \t\r\n"); t != "" && strings.ContainsRune("=+-@", rune(t[0])) {
		return "'" + s
	}
	return s
}

// WriteCSV writes one row for every quote, and one for every enquiry that was
// never quoted, so nothing is missing from the sheet. The last column says
// which rows the hit rate counts.
func (b *Book) WriteCSV(w io.Writer) error {
	out := csv.NewWriter(w)
	_ = out.Write([]string{"Enquiry", "Received", "Channel", "Customer", "Contact", "Part", "Quantity asked", "Quote no", "Quantity quoted",
		"Currency", "Price per piece", "Total", "Cost of lot", "Valid until", "Sent on", "Status", "Reason", "Result date", "Counted in hit rate"})
	for _, e := range b.Enquiries {
		status, reason, resultOn := string(e.Status()), "", ""
		if n := len(e.Outcomes); n > 0 && e.Outcomes[n-1].Result != Reopened {
			reason, resultOn = e.Outcomes[n-1].Reason, string(e.Outcomes[n-1].On)
		}
		head := []string{e.Ref(), string(e.ReceivedOn), e.Channel, safeCell(b.CustomerName(e.CustomerID)), safeCell(e.Contact.Name), safeCell(e.Part), fmt.Sprint(e.Quantity)}
		if len(e.Quotes) == 0 {
			_ = out.Write(append(head, "", "", "", "", "", "", "", "", status, reason, resultOn, "no"))
		}
		for i := range e.Quotes {
			q := &e.Quotes[i]
			counted := "no"
			if e.Status() != IsLeftOut && e.counted() == q {
				counted = "yes"
			}
			_ = out.Write(append(slices.Clone(head), fmt.Sprint(q.No), fmt.Sprint(q.Input.Quantity), q.Currency, plain(q.UnitPrice, 2), plain(q.Total(), 2),
				plain(q.Cost.Total, 2), string(q.ValidUntil), string(q.SentOn), status, reason, resultOn, counted))
		}
	}
	out.Flush()
	return out.Error()
}
