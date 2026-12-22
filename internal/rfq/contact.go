package rfq

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// Loopback says whether a host name or address means "this computer".
func Loopback(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	ip := net.ParseIP(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || (ip != nil && ip.IsLoopback())
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

var phoneChars = regexp.MustCompile(`^\+?[0-9 ().\-/]+$`)

func phoneShape(s string) bool {
	n := len(digits(s))
	return phoneChars.MatchString(s) && n >= 6 && n <= 15
}

// Dialable turns a typed phone number into the international digits a WhatsApp
// link needs, or "" when the country cannot be told. It never guesses beyond
// the shop's own country, because a wrong guess sends a price to a stranger.
func Dialable(typed, currency string) string {
	if !phoneShape(typed) {
		return ""
	}
	n := digits(typed)
	if strings.HasPrefix(typed, "+") || strings.HasPrefix(n, "00") {
		n = strings.TrimPrefix(n, "00")
		if strings.HasPrefix(n, "0") || len(n) < 8 {
			return ""
		}
		return n
	}
	code := "91"
	if currency == PHP {
		code = "63"
	}
	local := strings.TrimPrefix(n, "0")
	if len(n) == 12 && strings.HasPrefix(n, code) {
		local = n[2:]
	}
	// A mobile number is ten digits after the country code. In the Philippines
	// it starts with 9; for India the tool accepts 6 to 9.
	if len(local) != 10 || local[0] < '6' || (currency == PHP && local[0] != '9') {
		return ""
	}
	return code + local
}

// phoneKey is what two spellings of one number have in common.
func (b *Book) phoneKey(typed string) string {
	if d := Dialable(typed, b.Settings.Currency); d != "" {
		return d
	}
	return digits(typed)
}

// Message is a quote ready to be sent by the shop. The tool sends nothing.
type Message struct {
	Text     string `json:"text"`
	WhatsApp string `json:"whatsapp"`
	Dials    string `json:"dials"` // the number the WhatsApp link opens, "" if the shop has to pick the contact
	Email    string `json:"email"` // "" when there is no address
}

func escape(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

// Message writes out one quote for the customer. Cost and profit never appear
// in it.
func (b *Book) Message(e *Enquiry, q Quote) Message {
	shop := b.Settings.ShopName
	from := ""
	if shop != "" {
		from = " from " + shop
	}
	lines := []string{
		fmt.Sprintf("Quotation %s/%d%s", e.Ref(), q.No, from),
		"Part: " + e.Part,
		fmt.Sprintf("Quantity: %d pieces", q.Input.Quantity),
		fmt.Sprintf("Price: %s per piece", Format(q.UnitPrice, q.Currency)),
		fmt.Sprintf("Total: %s", Format(q.Total(), q.Currency)),
		"Taxes and freight are extra unless we agree otherwise.",
	}
	if q.Delivery != "" {
		lines = append(lines, "Delivery: "+q.Delivery)
	}
	lines = append(lines, "Price valid until: "+q.ValidUntil.Text())
	m := Message{Text: strings.Join(lines, "\n"), Dials: Dialable(e.Contact.Phone, q.Currency)}
	m.WhatsApp = "https://wa.me/" + m.Dials + "?text=" + escape(m.Text)
	if e.Contact.Email != "" {
		m.Email = "mailto:" + url.PathEscape(e.Contact.Email) + "?subject=" + escape("Quotation "+e.Ref()+": "+e.Part) +
			"&body=" + escape(strings.ReplaceAll(m.Text, "\n", "\r\n"))
	}
	return m
}
