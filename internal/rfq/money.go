package rfq

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// Money is held in paise or centavos, percentages in hundredths of a per cent
// and minutes in thousandths of a minute, always as int64. No binary float
// touches a price anywhere in this package.

const (
	maxMinor = int64(1_000_000_000_000)     // ten billion rupees or pesos, for one typed amount
	maxLot   = int64(1_000_000_000_000_000) // the largest lot total that will be priced
)

var decimalShape = regexp.MustCompile(`^(\d+|\d{1,3}(,\d{2,3})*,\d{3})(\.\d+)?$`)

// parseDecimal reads a typed figure into an integer count of its smallest unit
// (places = 2 for money). A blank is refused, never read as zero: a cost that
// was forgotten and a cost of nothing must not look alike. A comma is accepted
// only where it groups thousands, so "12,50" is refused and not read as 1250.
func parseDecimal(what, typed string, places int, max int64) (int64, error) {
	s := strings.TrimSpace(typed)
	if s == "" {
		return 0, fmt.Errorf("%s is blank: enter 0 if there is none", what)
	}
	if !decimalShape.MatchString(s) {
		return 0, fmt.Errorf("%s: %q is not a figure this tool can read, type it like 1250.50", what, s)
	}
	whole, frac, _ := strings.Cut(strings.ReplaceAll(s, ",", ""), ".")
	if len(frac) > places {
		if places == 0 {
			return 0, fmt.Errorf("%s must be a whole number", what)
		}
		return 0, fmt.Errorf("%s can have at most %d decimal places", what, places)
	}
	n, err := strconv.ParseInt(whole+frac+strings.Repeat("0", places-len(frac)), 10, 64)
	if err != nil || n > max {
		return 0, fmt.Errorf("%s is too large", what)
	}
	return n, nil
}

// plain writes a scaled integer back as an ordinary figure, for form fields
// and spreadsheets: 125050 with two places is "1250.50".
func plain(n int64, places int) string {
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	s := fmt.Sprintf("%0*d", places+1, n)
	return sign + s[:len(s)-places] + "." + s[len(s)-places:]
}

// trimmed is plain without needless zeros: "12.5", "8".
func trimmed(n int64, places int) string {
	return strings.TrimSuffix(strings.TrimRight(plain(n, places), "0"), ".")
}

// Format writes an amount the way its country groups it: ₹1,23,456.00 in
// India, ₱123,456.00 in the Philippines.
func Format(minor int64, currency string) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	symbol, group := "₹", 2
	if currency == PHP {
		symbol, group = "₱", 3
	}
	whole := strconv.FormatInt(minor/100, 10)
	out := ""
	for size := 3; len(whole) > size; size = group {
		out = "," + whole[len(whole)-size:] + out
		whole = whole[:len(whole)-size]
	}
	return fmt.Sprintf("%s%s%s%s.%02d", sign, symbol, whole, out, minor%100)
}

// halfUp rounds an exact non-negative fraction to the nearest whole unit, a
// half going up.
func halfUp(r *big.Rat) int64 {
	n := new(big.Int).Lsh(r.Num(), 1)
	n.Add(n, r.Denom())
	return n.Quo(n, new(big.Int).Lsh(r.Denom(), 1)).Int64()
}
