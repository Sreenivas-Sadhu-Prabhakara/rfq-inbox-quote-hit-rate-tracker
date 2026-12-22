package rfq

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// Machine is one line of the shop's own rate list.
type Machine struct {
	Name string `json:"name"`
	Rate int64  `json:"rate"` // minor units per hour
}

// Operation is one machine step. The rate is copied in, not looked up, so a
// later change to the rate list cannot alter what an old quote was based on.
type Operation struct {
	Machine string `json:"machine"`
	Rate    int64  `json:"rate"`  // minor units per hour
	Setup   int64  `json:"setup"` // thousandths of a minute, once per lot
	Cycle   int64  `json:"cycle"` // thousandths of a minute, per piece
}

// CostInput is everything a quote was worked out from.
type CostInput struct {
	Quantity   int64       `json:"quantity"`
	Material   int64       `json:"material"` // minor units per piece
	Outside    int64       `json:"outside"`  // minor units per piece
	Operations []Operation `json:"operations"`
	RejectBP   int64       `json:"rejectBp"`   // share of pieces made that are scrapped
	OverheadBP int64       `json:"overheadBp"` // added on the lines above it
	MarkupBP   int64       `json:"markupBp"`   // profit added on cost
}

// CostLine is one printed line. The total is the sum of the rounded lines, so
// the column always adds up.
type CostLine struct {
	Label  string `json:"label"`
	Amount int64  `json:"amount"`
}

// Cost is the worked-out costing for the whole lot.
type Cost struct {
	Lines         []CostLine `json:"lines"`
	Total         int64      `json:"total"`         // cost of the lot
	SuggestedUnit int64      `json:"suggestedUnit"` // price per piece at the markup asked for
}

// CostForm is a costing as typed.
type CostForm struct {
	Quantity   string          `json:"quantity"`
	Material   string          `json:"material"`
	Outside    string          `json:"outside"`
	Operations []OperationForm `json:"operations"`
	Reject     string          `json:"reject"`
	Overhead   string          `json:"overhead"`
	Markup     string          `json:"markup"`
	UnitPrice  string          `json:"unitPrice"` // blank means the suggested price
	Delivery   string          `json:"delivery"`
	ValidUntil string          `json:"validUntil"`
}

// OperationForm is one machine step as typed.
type OperationForm struct {
	Machine string `json:"machine"`
	Rate    string `json:"rate"`
	Setup   string `json:"setup"`
	Cycle   string `json:"cycle"`
}

const (
	maxQuantity = 10_000_000
	maxMinutes  = 1_000_000_000 // a million minutes, in thousandths
	maxPercent  = 100_000       // 1000%
	maxReject   = 9_000         // 90%
)

// Parse reads the typed costing. Every figure has to be there.
func (f CostForm) Parse() (CostInput, error) {
	var in CostInput
	var errs []error
	read := func(what, typed string, places int, max int64) int64 {
		n, err := parseDecimal(what, typed, places, max)
		if err != nil {
			errs = append(errs, err)
		}
		return n
	}
	in.Quantity = read("Quantity", f.Quantity, 0, maxQuantity)
	in.Material = read("Material per piece", f.Material, 2, maxMinor)
	in.Outside = read("Outside work per piece", f.Outside, 2, maxMinor)
	for i, o := range f.Operations {
		name := strings.TrimSpace(o.Machine)
		if name == "" {
			name = fmt.Sprintf("Operation %d", i+1)
		}
		in.Operations = append(in.Operations, Operation{
			Machine: name,
			Rate:    read(name+", rate per hour", o.Rate, 2, maxMinor),
			Setup:   read(name+", setup minutes", o.Setup, 3, maxMinutes),
			Cycle:   read(name+", minutes per piece", o.Cycle, 3, maxMinutes),
		})
	}
	in.RejectBP = read("Rejection %", f.Reject, 2, maxReject)
	in.OverheadBP = read("Overhead %", f.Overhead, 2, maxPercent)
	in.MarkupBP = read("Profit %", f.Markup, 2, maxPercent)
	if len(errs) > 0 {
		return CostInput{}, errors.Join(errs...)
	}
	return in, nil
}

// Compute prices the lot. Material, outside work and running time are paid for
// on the rejected pieces too: to ship 95 good pieces at 5% rejection the shop
// makes 100. Setup is paid once.
func (in CostInput) Compute() (Cost, error) {
	if in.Quantity < 1 {
		return Cost{}, errors.New("Quantity must be at least 1")
	}
	made := big.NewRat(in.Quantity*10000, 10000-in.RejectBP)
	var out Cost
	total := new(big.Int)
	add := func(label string, exact *big.Rat) error {
		if exact.Cmp(new(big.Rat).SetInt64(maxLot)) > 0 {
			return errors.New("this lot comes to more than the tool will price: check the figures")
		}
		n := halfUp(exact)
		out.Lines = append(out.Lines, CostLine{label, n})
		total.Add(total, big.NewInt(n))
		if total.Cmp(big.NewInt(maxLot)) > 0 {
			return errors.New("this lot comes to more than the tool will price: check the figures")
		}
		return nil
	}
	perPiece := func(minor int64) *big.Rat { return new(big.Rat).Mul(big.NewRat(minor, 1), made) }
	madeText := strings.TrimSuffix(strings.TrimRight(made.FloatString(1), "0"), ".")
	if err := add(fmt.Sprintf("Material, for %s pieces made", madeText), perPiece(in.Material)); err != nil {
		return Cost{}, err
	}
	for _, o := range in.Operations {
		if o.Rate == 0 {
			return Cost{}, fmt.Errorf("%s has a rate of 0 an hour: enter its rate or remove the operation", o.Machine)
		}
		if o.Setup+o.Cycle == 0 {
			return Cost{}, fmt.Errorf("%s has no time against it: enter minutes or remove the operation", o.Machine)
		}
		thousandths := new(big.Rat).Add(perPiece(o.Cycle), big.NewRat(o.Setup, 1))
		hours := new(big.Rat).Quo(thousandths, big.NewRat(60_000, 1))
		label := fmt.Sprintf("%s, %s hours", o.Machine, hours.FloatString(2))
		if err := add(label, new(big.Rat).Mul(hours, big.NewRat(o.Rate, 1))); err != nil {
			return Cost{}, err
		}
	}
	if err := add("Outside work", perPiece(in.Outside)); err != nil {
		return Cost{}, err
	}
	base := new(big.Rat).SetInt(total)
	if err := add("Overhead, "+trimmed(in.OverheadBP, 2)+"% of the lines above", new(big.Rat).Mul(base, big.NewRat(in.OverheadBP, 10000))); err != nil {
		return Cost{}, err
	}
	out.Total = total.Int64()
	if out.Total == 0 {
		return Cost{}, errors.New("nothing has been costed: every line is 0")
	}
	// Round the price per piece up, so rounding never eats into the markup.
	price := new(big.Rat).Mul(big.NewRat(out.Total, 1), big.NewRat(10000+in.MarkupBP, 10000*in.Quantity))
	up := new(big.Int).Add(price.Num(), new(big.Int).Sub(price.Denom(), big.NewInt(1)))
	out.SuggestedUnit = up.Quo(up, price.Denom()).Int64()
	return out, nil
}

// percentOf writes part ÷ whole as a percentage with one decimal, half away
// from zero. whole must be positive.
func percentOf(part, whole int64) string {
	sign := ""
	if part < 0 {
		sign, part = "-", -part
	}
	return sign + plain(halfUp(new(big.Rat).Mul(big.NewRat(part, whole), big.NewRat(1000, 1))), 1) + "%"
}

// ProfitText says what a price leaves over its cost, both ways round: a 25%
// markup on cost is only 20% of the price, and the two are easily confused.
func ProfitText(price, cost int64, currency string) string {
	profit := price - cost
	word := "Profit "
	if profit < 0 {
		word, profit = "Loss ", -profit
	}
	return word + Format(profit, currency) + ": " + percentOf(profit, cost) + " on cost, " + percentOf(profit, price) + " of the price"
}

// Form writes a saved quote back as typed figures, to start the next one from.
func (q Quote) Form() CostForm {
	in := q.Input
	f := CostForm{Quantity: trimmed(in.Quantity, 0), Material: trimmed(in.Material, 2), Outside: trimmed(in.Outside, 2), Operations: []OperationForm{},
		Reject: trimmed(in.RejectBP, 2), Overhead: trimmed(in.OverheadBP, 2), Markup: trimmed(in.MarkupBP, 2), Delivery: q.Delivery, ValidUntil: string(q.ValidUntil)}
	if q.UnitPrice != q.Cost.SuggestedUnit {
		f.UnitPrice = trimmed(q.UnitPrice, 2)
	}
	for _, o := range in.Operations {
		f.Operations = append(f.Operations, OperationForm{o.Machine, trimmed(o.Rate, 2), trimmed(o.Setup, 3), trimmed(o.Cycle, 3)})
	}
	return f
}
