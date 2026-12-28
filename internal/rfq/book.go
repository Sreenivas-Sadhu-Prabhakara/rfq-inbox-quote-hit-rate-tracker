// Package rfq holds the rules of the enquiry book: what counts as a received
// enquiry, how a quote is costed, and how the hit rate is counted. It does no
// input or output.
package rfq

import (
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
)

// The two currencies, which also decide how a local phone number is read.
const (
	INR = "INR"
	PHP = "PHP"
)

// Date is a calendar day, "2006-01-02". The text sorts in date order.
type Date string

// DayOf is the calendar day of t on this computer's clock.
func DayOf(t time.Time) Date { return Date(t.Format(time.DateOnly)) }

func parseDate(what, typed string) (Date, error) {
	t, err := time.Parse(time.DateOnly, strings.TrimSpace(typed))
	if err != nil || t.Year() < 2000 || t.Year() > 2199 {
		return "", fmt.Errorf("%s is not a date", what)
	}
	return DayOf(t), nil
}

func (d Date) time() time.Time {
	t, _ := time.Parse(time.DateOnly, string(d))
	return t
}

// Text writes the date without the day/month ambiguity: 5 Jan 2027.
func (d Date) Text() string { return d.time().Format("2 Jan 2006") }

// DaysUntil counts whole days from d to other.
func (d Date) DaysUntil(other Date) int { return int(other.time().Sub(d.time()).Hours() / 24) }

// Settings are the shop's own.
type Settings struct {
	ShopName   string    `json:"shopName"`
	Currency   string    `json:"currency"`
	PublicLink string    `json:"publicLink"`
	Machines   []Machine `json:"machines"`
	RejectBP   *int64    `json:"rejectBp"` // nil: no usual figure, the form starts blank
	OverheadBP *int64    `json:"overheadBp"`
	MarkupBP   *int64    `json:"markupBp"`
	ValidDays  int       `json:"validDays"`
	Bands      []int64   `json:"bands"` // upper limits in minor units, rising; a total equal to a limit is in the next band
}

// Customer is what the hit rate is grouped by. Contact details as typed stay
// on each enquiry.
type Customer struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// Contact is who sent the enquiry, exactly as typed.
type Contact struct {
	Name    string `json:"name"`
	Company string `json:"company"`
	Phone   string `json:"phone"`
	Email   string `json:"email"`
}

// File is one drawing. Stored is a name this tool made up, never the sender's.
type File struct {
	Name   string `json:"name"`
	Stored string `json:"stored"`
	Size   int64  `json:"size"`
}

// Quote is one saved price. It is never edited: a new price is a new quote on
// the same enquiry.
type Quote struct {
	No           int        `json:"no"`
	SavedAt      time.Time  `json:"savedAt"`
	Input        CostInput  `json:"input"`
	Cost         Cost       `json:"cost"`
	UnitPrice    int64      `json:"unitPrice"`
	Currency     string     `json:"currency"`
	Delivery     string     `json:"delivery"`
	ValidUntil   Date       `json:"validUntil"`
	SentOn       Date       `json:"sentOn,omitempty"` // the shop's own word that it was sent
	SentMarkedAt *time.Time `json:"sentMarkedAt,omitempty"`
}

// Total is the price of the lot.
func (q Quote) Total() int64 { return q.UnitPrice * q.Input.Quantity }

// Result is what became of an enquiry.
type Result string

const (
	Won      Result = "won"
	Lost     Result = "lost"
	NoAnswer Result = "noanswer"
	LeftOut  Result = "leftout"  // not quoted, or not to be counted
	Reopened Result = "reopened" // takes the previous result back
)

// Outcome is one entry in an enquiry's history. Entries are only ever added;
// the last one stands.
type Outcome struct {
	Result     Result    `json:"result"`
	Quote      int       `json:"quote,omitempty"`
	On         Date      `json:"on"`
	Reason     string    `json:"reason,omitempty"`
	Note       string    `json:"note,omitempty"`
	RecordedAt time.Time `json:"recordedAt"`
}

// ReasonPrice is the loss reason the hit-rate tables count on its own.
const ReasonPrice = "Price too high"

// LostReasons and LeftOutReasons are the lists the shop picks from.
var (
	LostReasons    = []string{ReasonPrice, "Delivery too slow", "Quality or approval", "Job dropped by customer", "Customer did not say", "Other"}
	LeftOutReasons = []string{"Cannot make it", "No capacity", "Duplicate enquiry", "Not a real enquiry", "Recorded by mistake", "Other"}
	Channels       = []string{"WhatsApp", "Email", "Phone", "Walk-in", "Other"}
	Suppliers      = []string{"You supply it", "I will supply it", "Not decided"}
)

// ChannelLink marks an enquiry that came in through the customer link.
const ChannelLink = "Link"

// Enquiry is one part a customer asked a price for.
type Enquiry struct {
	ID         int       `json:"id"`
	Channel    string    `json:"channel"`
	Key        string    `json:"key,omitempty"` // lets a repeated send be recognised
	RecordedAt time.Time `json:"recordedAt"`
	ReceivedOn Date      `json:"receivedOn"`
	CustomerID int       `json:"customerId"`
	Contact    Contact   `json:"contact"`
	Part       string    `json:"part"`
	Quantity   int64     `json:"quantity"`
	Material   string    `json:"material"`
	MaterialBy string    `json:"materialBy"`
	NeedBy     Date      `json:"needBy,omitempty"`
	Notes      string    `json:"notes"`
	Files      []File    `json:"files"`
	Quotes     []Quote   `json:"quotes"`
	Outcomes   []Outcome `json:"outcomes"`
}

// Ref is the number the customer is given.
func (e *Enquiry) Ref() string { return fmt.Sprintf("RFQ-%04d", e.ID) }

// Status is where an enquiry stands, worked out from its quotes and outcomes.
type Status string

const (
	ToQuote   Status = "toquote"  // nothing quoted yet
	ToSend    Status = "tosend"   // a quote is saved, none has been marked sent
	Waiting   Status = "waiting"  // sent, no answer recorded
	IsWon     Status = "won"      //
	IsLost    Status = "lost"     //
	IsSilent  Status = "noanswer" // the shop closed it: the customer never answered
	IsLeftOut Status = "leftout"  //
)

// lastSent is the newest quote the shop says it sent, or nil.
func (e *Enquiry) lastSent() *Quote {
	for i := len(e.Quotes) - 1; i >= 0; i-- {
		if e.Quotes[i].SentOn != "" {
			return &e.Quotes[i]
		}
	}
	return nil
}

// firstSentOn dates the enquiry for the hit-rate period, or "".
func (e *Enquiry) firstSentOn() Date {
	for _, q := range e.Quotes {
		if q.SentOn != "" {
			return q.SentOn
		}
	}
	return ""
}

// Status works out where the enquiry stands.
func (e *Enquiry) Status() Status {
	if n := len(e.Outcomes); n > 0 && e.Outcomes[n-1].Result != Reopened {
		return Status(e.Outcomes[n-1].Result)
	}
	switch {
	case e.lastSent() != nil:
		return Waiting
	case len(e.Quotes) > 0:
		return ToSend
	}
	return ToQuote
}

// Book is everything the shop has recorded.
type Book struct {
	Version   int        `json:"version"`
	Settings  Settings   `json:"settings"`
	Customers []Customer `json:"customers"`
	Enquiries []*Enquiry `json:"enquiries"`
}

// New starts an empty book. The band limits are only a place to start: they
// are the tool's own and the shop is told to change them.
func New() *Book {
	return &Book{Version: 1, Settings: Settings{Currency: INR, ValidDays: 15, Bands: []int64{10_000_00, 50_000_00, 200_000_00}}}
}

// Find returns the enquiry with that number.
func (b *Book) Find(id int) (*Enquiry, error) {
	for _, e := range b.Enquiries {
		if e.ID == id {
			return e, nil
		}
	}
	return nil, fmt.Errorf("there is no enquiry number %d", id)
}

// CustomerName is the name the hit rate is grouped under.
func (b *Book) CustomerName(id int) string {
	for _, c := range b.Customers {
		if c.ID == id {
			return c.Name
		}
	}
	return ""
}

// EnquiryForm is an enquiry as typed, by a customer or by the shop.
type EnquiryForm struct {
	Key, Name, Company, Phone, Email     string
	Part, Quantity, Material, MaterialBy string
	NeedBy, Notes                        string
	Channel, ReceivedOn                  string // the shop's form only
	Files                                []File
}

// LinkLimitPerHour stops a flood of junk from filling the disk.
const LinkLimitPerHour = 60

// ErrBusy is returned when the hourly limit on the link is reached.
var ErrBusy = errors.New("this form has had too many enquiries in the last hour")

// Sent looks up an enquiry already saved under the same key, so that a retry
// after a lost reply returns the first reference and does not make a second.
func (b *Book) Sent(key string) *Enquiry {
	if key == "" {
		return nil
	}
	for _, e := range b.Enquiries {
		if e.Key == key {
			return e
		}
	}
	return nil
}

func clean(s string, max int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == '\r' || (unicode.IsControl(r) && r != '\n') {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "")))
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

func line(s string, max int) string { return clean(strings.ReplaceAll(s, "\n", " "), max) }

// Add records an enquiry. An enquiry from the link must say how to reach the
// sender and what to quote on; one the shop types in may leave gaps.
func (b *Book) Add(f EnquiryForm, fromLink bool, now time.Time) (*Enquiry, error) {
	today := DayOf(now)
	e := &Enquiry{
		Key: line(f.Key, 64), RecordedAt: now, ReceivedOn: today, Channel: ChannelLink,
		Contact: Contact{Name: line(f.Name, 100), Company: line(f.Company, 120), Phone: line(f.Phone, 30), Email: line(f.Email, 200)},
		Part:    line(f.Part, 200), Material: line(f.Material, 200), MaterialBy: f.MaterialBy, Notes: clean(f.Notes, 4000), Files: f.Files,
	}
	if len([]rune(strings.TrimSpace(f.Notes))) > 4000 {
		return nil, errors.New("the notes are longer than 4,000 characters: shorten them or attach them as a file")
	}
	var err error
	if e.Contact.Name == "" && (fromLink || e.Contact.Company == "") {
		return nil, errors.New("enter a name")
	}
	if e.Contact.Phone != "" && !phoneShape(e.Contact.Phone) {
		return nil, fmt.Errorf("%q does not look like a phone number", e.Contact.Phone)
	}
	if e.Contact.Email != "" {
		if a, err := mail.ParseAddress(e.Contact.Email); err != nil || a.Address != e.Contact.Email {
			return nil, fmt.Errorf("%q does not look like an email address", e.Contact.Email)
		}
	}
	if e.Part == "" {
		return nil, errors.New("say what the part is")
	}
	if e.Quantity, err = parseDecimal("Quantity", f.Quantity, 0, maxQuantity); err != nil {
		return nil, err
	}
	if e.Quantity < 1 {
		return nil, errors.New("Quantity must be at least 1")
	}
	if !slices.Contains(Suppliers, e.MaterialBy) {
		return nil, errors.New("choose who supplies the material")
	}
	if strings.TrimSpace(f.NeedBy) != "" {
		if e.NeedBy, err = parseDate("the date you need it by", f.NeedBy); err != nil {
			return nil, err
		}
	}
	if fromLink {
		if e.Contact.Phone == "" && e.Contact.Email == "" {
			return nil, errors.New("enter a phone number or an email address, or the shop cannot reply")
		}
		if len(e.Files) == 0 && e.Notes == "" {
			return nil, errors.New("attach a drawing, or describe the part in the notes")
		}
		recent := 0
		for _, old := range b.Enquiries {
			if old.Channel == ChannelLink && now.Sub(old.RecordedAt) < time.Hour {
				recent++
			}
		}
		if recent >= LinkLimitPerHour {
			return nil, ErrBusy
		}
	} else {
		if !slices.Contains(Channels, f.Channel) {
			return nil, errors.New("choose how the enquiry came in")
		}
		e.Channel = f.Channel
		if e.ReceivedOn, err = parseDate("the date received", f.ReceivedOn); err != nil {
			return nil, err
		}
		if e.ReceivedOn > today {
			return nil, errors.New("the date received is in the future")
		}
	}
	e.ID = 1
	if n := len(b.Enquiries); n > 0 {
		e.ID = b.Enquiries[n-1].ID + 1
	}
	e.CustomerID = b.matchCustomer(e.Contact)
	if e.CustomerID == 0 {
		name := e.Contact.Company
		if name == "" {
			name = e.Contact.Name
		}
		e.CustomerID = b.newCustomer(name)
	}
	b.Enquiries = append(b.Enquiries, e)
	return e, nil
}

func (b *Book) newCustomer(name string) int {
	id := 1
	if n := len(b.Customers); n > 0 {
		id = b.Customers[n-1].ID + 1
	}
	b.Customers = append(b.Customers, Customer{ID: id, Name: name})
	return id
}

// matchCustomer finds the customer who last wrote from the same phone number
// or email address. A matching name alone is not enough: that is only ever
// suggested, see Lookalikes.
func (b *Book) matchCustomer(c Contact) int {
	phone := b.phoneKey(c.Phone)
	for i := len(b.Enquiries) - 1; i >= 0; i-- {
		old := b.Enquiries[i]
		if (phone != "" && phone == b.phoneKey(old.Contact.Phone)) ||
			(c.Email != "" && strings.EqualFold(c.Email, old.Contact.Email)) {
			return old.CustomerID
		}
	}
	return 0
}

// MoveTo groups one enquiry under another customer, or under a new one when
// id is 0.
func (b *Book) MoveTo(enquiry, id int, newName string) error {
	e, err := b.Find(enquiry)
	if err != nil {
		return err
	}
	if id == 0 {
		newName = line(newName, 120)
		if newName == "" {
			return errors.New("enter the customer's name")
		}
		id = b.newCustomer(newName)
	} else if b.CustomerName(id) == "" {
		return errors.New("that customer is not in the book")
	}
	e.CustomerID = id
	return nil
}

// Merge moves every enquiry of one customer to another.
func (b *Book) Merge(from, into int) error {
	if from == into || b.CustomerName(from) == "" || b.CustomerName(into) == "" {
		return errors.New("choose two different customers")
	}
	for _, e := range b.Enquiries {
		if e.CustomerID == from {
			e.CustomerID = into
		}
	}
	return nil
}

// Priced is a costing with the price actually offered beside it.
type Priced struct {
	Input     CostInput
	Cost      Cost
	UnitPrice int64
	Warnings  []string
}

// Total is the price of the lot.
func (p Priced) Total() int64 { return p.UnitPrice * p.Input.Quantity }

// Price works a typed costing out for one enquiry without saving it.
func (b *Book) Price(e *Enquiry, f CostForm) (Priced, error) {
	in, err := f.Parse()
	if err != nil {
		return Priced{}, err
	}
	cost, err := in.Compute()
	if err != nil {
		return Priced{}, err
	}
	p := Priced{Input: in, Cost: cost, UnitPrice: cost.SuggestedUnit}
	if strings.TrimSpace(f.UnitPrice) != "" {
		if p.UnitPrice, err = parseDecimal("Price per piece", f.UnitPrice, 2, maxMinor); err != nil {
			return Priced{}, err
		}
		if p.UnitPrice == 0 {
			return Priced{}, errors.New("the price per piece is 0")
		}
	}
	if p.UnitPrice > maxLot/in.Quantity {
		return Priced{}, errors.New("this lot comes to more than the tool will price: check the figures")
	}
	cur := b.Settings.Currency
	if loss := cost.Total - p.Total(); loss > 0 {
		p.Warnings = append(p.Warnings, fmt.Sprintf("This price is below cost: the lot loses %s.", Format(loss, cur)))
	}
	if in.Quantity != e.Quantity {
		p.Warnings = append(p.Warnings, fmt.Sprintf("The customer asked for %d pieces and this quote is for %d.", e.Quantity, in.Quantity))
	}
	if in.Material == 0 && e.MaterialBy != Suppliers[1] {
		p.Warnings = append(p.Warnings, "Material is 0, but the customer has not said they will supply it.")
	}
	if in.Material > 0 && e.MaterialBy == Suppliers[1] {
		p.Warnings = append(p.Warnings, "The customer says they will supply the material, and this quote charges for it.")
	}
	if len(in.Operations) == 0 {
		p.Warnings = append(p.Warnings, "No machine time is in this costing.")
	}
	// A new price starts from the last quote's figures, which may predate a rate change.
	for _, o := range in.Operations {
		for _, m := range b.Settings.Machines {
			if strings.EqualFold(m.Name, o.Machine) && m.Rate != o.Rate {
				p.Warnings = append(p.Warnings, fmt.Sprintf("%s is costed at %s an hour, and your rate list now says %s.", o.Machine, Format(o.Rate, cur), Format(m.Rate, cur)))
			}
		}
	}
	return p, nil
}

// SaveQuote adds a quote to an enquiry that is still open.
func (b *Book) SaveQuote(id int, f CostForm, now time.Time) (*Quote, error) {
	e, err := b.Find(id)
	if err != nil {
		return nil, err
	}
	if s := e.Status(); s != ToQuote && s != ToSend && s != Waiting {
		return nil, errors.New("this enquiry is closed: reopen it before quoting again")
	}
	p, err := b.Price(e, f)
	if err != nil {
		return nil, err
	}
	until, err := parseDate("the date the price is valid until", f.ValidUntil)
	if err != nil {
		return nil, err
	}
	if until < e.ReceivedOn {
		return nil, errors.New("the price runs out before the enquiry was received: check the valid until date")
	}
	e.Quotes = append(e.Quotes, Quote{
		No: len(e.Quotes) + 1, SavedAt: now, Input: p.Input, Cost: p.Cost, UnitPrice: p.UnitPrice,
		Currency: b.Settings.Currency, Delivery: line(f.Delivery, 200), ValidUntil: until,
	})
	return &e.Quotes[len(e.Quotes)-1], nil
}

// MarkSent records the shop's word that the newest quote went out on that day.
// Only sent quotes count in the hit rate.
func (b *Book) MarkSent(id, no int, on string, now time.Time) error {
	e, err := b.Find(id)
	if err != nil {
		return err
	}
	if s := e.Status(); s != ToSend && s != Waiting {
		return errors.New("this enquiry has no open quote to mark as sent")
	}
	if no != len(e.Quotes) {
		return errors.New("only the newest quote can be marked as sent")
	}
	q := &e.Quotes[no-1]
	if q.SentOn != "" {
		return errors.New("that quote is already marked as sent")
	}
	day, err := parseDate("the date sent", on)
	if err != nil {
		return err
	}
	switch last := e.lastSent(); {
	case day > DayOf(now):
		return errors.New("the date sent is in the future")
	case day < e.ReceivedOn:
		return errors.New("the date sent is before the enquiry was received")
	case last != nil && day < last.SentOn:
		return errors.New("the date sent is before the previous quote was sent")
	case day > q.ValidUntil:
		return errors.New("this price had already run out on that day: save a new quote with a later valid until date")
	}
	q.SentOn, q.SentMarkedAt = day, &now
	return nil
}

// OutcomeForm is a result as typed.
type OutcomeForm struct {
	Result Result `json:"result"`
	Quote  int    `json:"quote"`
	On     string `json:"on"`
	Reason string `json:"reason"`
	Note   string `json:"note"`
}

// Record adds a result to the enquiry's history. The earlier entries stay.
func (b *Book) Record(id int, f OutcomeForm, now time.Time) error {
	e, err := b.Find(id)
	if err != nil {
		return err
	}
	today, status := DayOf(now), e.Status()
	open := status == ToQuote || status == ToSend || status == Waiting
	o := Outcome{Result: f.Result, On: today, Note: line(f.Note, 500), RecordedAt: now}
	switch f.Result {
	case Reopened:
		if open {
			return errors.New("this enquiry is already open")
		}
	case LeftOut:
		if !open {
			return errors.New("this enquiry is already closed: reopen it first")
		}
		if !slices.Contains(LeftOutReasons, f.Reason) {
			return errors.New("choose why it is being left out")
		}
		o.Reason = f.Reason
	case Won, Lost, NoAnswer:
		if status != Waiting {
			return errors.New("a result needs a quote that is marked as sent and still open")
		}
		if f.Quote < 1 || f.Quote > len(e.Quotes) || e.Quotes[f.Quote-1].SentOn == "" {
			return errors.New("choose which quote the customer answered: it has to be one marked as sent")
		}
		if o.On, err = parseDate("the date of the result", f.On); err != nil {
			return err
		}
		if o.On > today {
			return errors.New("the date of the result is in the future")
		}
		if o.On < e.Quotes[f.Quote-1].SentOn {
			return errors.New("the date of the result is before that quote was sent")
		}
		if f.Result == Lost {
			if !slices.Contains(LostReasons, f.Reason) {
				return errors.New("choose why it was lost")
			}
			o.Reason = f.Reason
		}
		o.Quote = f.Quote
	default:
		return errors.New("choose a result")
	}
	e.Outcomes = append(e.Outcomes, o)
	return nil
}

// SettingsForm is the settings screen as typed.
type SettingsForm struct {
	ShopName   string        `json:"shopName"`
	Currency   string        `json:"currency"`
	PublicLink string        `json:"publicLink"`
	Machines   []MachineForm `json:"machines"`
	Reject     string        `json:"reject"`
	Overhead   string        `json:"overhead"`
	Markup     string        `json:"markup"`
	ValidDays  string        `json:"validDays"`
	Bands      []string      `json:"bands"`
}

// MachineForm is one rate as typed.
type MachineForm struct {
	Name string `json:"name"`
	Rate string `json:"rate"`
}

// Form writes the settings back as the screen shows them.
func (s Settings) Form() SettingsForm {
	usual := func(p *int64) string {
		if p == nil {
			return ""
		}
		return trimmed(*p, 2)
	}
	f := SettingsForm{ShopName: s.ShopName, Currency: s.Currency, PublicLink: s.PublicLink, Machines: []MachineForm{}, Bands: []string{},
		Reject: usual(s.RejectBP), Overhead: usual(s.OverheadBP), Markup: usual(s.MarkupBP), ValidDays: fmt.Sprint(s.ValidDays)}
	for _, m := range s.Machines {
		f.Machines = append(f.Machines, MachineForm{m.Name, plain(m.Rate, 2)})
	}
	for _, limit := range s.Bands {
		f.Bands = append(f.Bands, trimmed(limit, 2))
	}
	return f
}

// SaveSettings checks the typed settings and puts them in force.
func (b *Book) SaveSettings(f SettingsForm) error {
	s := Settings{ShopName: line(f.ShopName, 120), Currency: f.Currency}
	if s.Currency != INR && s.Currency != PHP {
		return errors.New("choose rupees or pesos")
	}
	if s.Currency != b.Settings.Currency {
		for _, e := range b.Enquiries {
			if len(e.Quotes) > 0 {
				return errors.New("the currency cannot change once a quote is saved: old prices would be read in the wrong money")
			}
		}
	}
	var err error
	if s.PublicLink, err = checkLink(f.PublicLink); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, m := range f.Machines {
		name := line(m.Name, 80)
		if name == "" && strings.TrimSpace(m.Rate) == "" {
			continue
		}
		if name == "" {
			return errors.New("a machine rate has no name")
		}
		if seen[strings.ToLower(name)] {
			return fmt.Errorf("%s is in the list twice", name)
		}
		seen[strings.ToLower(name)] = true
		rate, err := parseDecimal(name+", rate per hour", m.Rate, 2, maxMinor)
		if err != nil {
			return err
		}
		if rate == 0 {
			return fmt.Errorf("%s has a rate of 0 an hour", name)
		}
		s.Machines = append(s.Machines, Machine{name, rate})
	}
	for _, u := range []struct {
		what, typed string
		max         int64
		into        **int64
	}{{"Usual rejection %", f.Reject, maxReject, &s.RejectBP}, {"Usual overhead %", f.Overhead, maxPercent, &s.OverheadBP}, {"Usual profit %", f.Markup, maxPercent, &s.MarkupBP}} {
		if strings.TrimSpace(u.typed) == "" {
			continue
		}
		n, err := parseDecimal(u.what, u.typed, 2, u.max)
		if err != nil {
			return err
		}
		*u.into = &n
	}
	days, err := parseDecimal("Days a price stays valid", f.ValidDays, 0, 3650)
	if err != nil {
		return err
	}
	s.ValidDays = int(days)
	for _, typed := range f.Bands {
		if strings.TrimSpace(typed) == "" {
			continue
		}
		limit, err := parseDecimal("Price band limit", typed, 2, maxLot)
		if err != nil {
			return err
		}
		if n := len(s.Bands); limit == 0 || (n > 0 && limit <= s.Bands[n-1]) {
			return errors.New("each price band limit has to be higher than the one before it")
		}
		s.Bands = append(s.Bands, limit)
	}
	b.Settings = s
	return nil
}

// checkLink refuses an address that can only ever work on this computer.
func checkLink(typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return "", nil
	}
	u, err := url.Parse(typed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", errors.New("the customer link has to be a full address starting with https:// or http://")
	}
	if Loopback(u.Hostname()) || u.Hostname() == "0.0.0.0" || u.Hostname() == "::" {
		return "", fmt.Errorf("%s only works on this computer: a customer who taps it reaches nothing", typed)
	}
	return typed, nil
}
