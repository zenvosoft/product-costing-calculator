// Package domain holds inputs with their prices, cost sheets and sales
// channels, and works out the cost of a unit and its margin.
package domain

import (
	"math"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/product-costing-calculator/internal/platform/store"
)

// States of a cost sheet.
//
//	draft -> standard -> replaced (by the next standard of the product)
const (
	Draft    = "draft"
	Standard = "standard"
	Replaced = "replaced"
)

// Kinds of cost lines.
const (
	KindMaterial = "material"
	KindWork     = "operation"
	KindExtra    = "extra"
)

// InputKinds and Units are the choices for an input.
var (
	InputKinds = []string{"Raw material", "Packaging", "Finished goods", "Other"}
	Units      = []string{"kg", "L", "pc", "m", "m²"}
)

// Day is a calendar date such as 2026-03-01. Days compare as text.
type Day string

// Today is the date on the server.
func Today() Day { return DayOf(time.Now()) }

// DayOf is the local date of a moment. The zero time gives an empty day.
func DayOf(t time.Time) Day {
	if t.IsZero() {
		return ""
	}
	return Day(t.Local().Format(time.DateOnly))
}

// Text is the readable date.
func (d Day) Text() string {
	t, err := time.Parse(time.DateOnly, string(d))
	if err != nil {
		return "–"
	}
	return t.Format("2 Jan 2006")
}

// Settings of the company.
type Settings struct {
	store.Meta
	Currency string  `json:"currency"` // of all results
	Overhead float64 `json:"overhead"` // % for new cost sheets
	Drift    float64 `json:"drift"`    // % between standard and today that needs attention
}

// Currency is a foreign currency for buying.
type Currency struct {
	store.Meta
	Code string  `json:"code"`
	Rate float64 `json:"rate"` // company currency for one unit
}

// Input is something you buy for a product.
type Input struct {
	store.Meta
	Code     string `json:"code"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Unit     string `json:"unit"`
	Supplier string `json:"supplier"`
	Active   bool   `json:"active"`
}

// Label is the code and name together.
func (x Input) Label() string { return x.Code + " " + x.Name }

// Price is what an input costs from a day on.
type Price struct {
	store.Meta
	InputID  int64   `json:"input_id"`
	From     Day     `json:"from"`
	Amount   float64 `json:"amount"` // for Per units of measure
	Per      float64 `json:"per"`
	Currency string  `json:"currency"` // empty = company currency
	Duty     float64 `json:"duty"`     // %
	Freight  float64 `json:"freight"`  // company currency per unit of measure
	Note     string  `json:"note"`
}

func priceOn(prices []Price, day Day) (out Price, ok bool) {
	for _, p := range prices {
		if p.From <= day && (!ok || p.From > out.From) {
			out, ok = p, true
		}
	}
	return out, ok
}

// Centre is a work place with its hourly rates.
type Centre struct {
	store.Meta
	Code    string  `json:"code"`
	Name    string  `json:"name"`
	Labour  float64 `json:"labour"`  // per person and hour
	Machine float64 `json:"machine"` // per hour
	Active  bool    `json:"active"`
}

// Label is the code and name together.
func (x Centre) Label() string { return x.Code + " " + x.Name }

// Channel is a way to sell with its conditions.
type Channel struct {
	store.Meta
	Name string `json:"name"`
	Terms
	Active bool `json:"active"`
}

// Product is what you sell.
type Product struct {
	store.Meta
	Code      string `json:"code"`
	Name      string `json:"name"`
	Category  string `json:"category"`
	CaseUnits int64  `json:"case_units"`
	Active    bool   `json:"active"`
}

// Label is the code and name together.
func (x Product) Label() string { return x.Code + " " + x.Name }

// Offer is the price of a product in a channel, per unit.
type Offer struct {
	store.Meta
	ProductID int64   `json:"product_id"`
	ChannelID int64   `json:"channel_id"`
	Price     float64 `json:"price"`
}

// Sheet is one calculation of a product. A standard keeps its result as it was
// on the day it was set.
type Sheet struct {
	store.Meta
	ProductID int64     `json:"product_id"`
	No        int       `json:"no"`
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Run       float64   `json:"run"`
	Reject    float64   `json:"reject"`
	Basis     float64   `json:"basis"`
	Overhead  float64   `json:"overhead"`
	Note      string    `json:"note"`
	By        string    `json:"by"`
	SetBy     string    `json:"set_by"`
	SetAt     time.Time `json:"set_at"`
	PriceDay  Day       `json:"price_day"` // prices of this day are in Frozen
	Frozen    Result    `json:"frozen"`
}

// Line is one line of a cost sheet. Which fields count depends on Kind.
type Line struct {
	store.Meta
	SheetID int64   `json:"sheet_id"`
	Kind    string  `json:"kind"`
	RefID   int64   `json:"ref_id"` // input or work centre
	Name    string  `json:"name"`   // extra: what it is; operation: note
	Qty     float64 `json:"qty"`
	Loss    float64 `json:"loss"`
	People  float64 `json:"people"`
	Setup   float64 `json:"setup"`
	PerHour float64 `json:"per_hour"`
	Basis   string  `json:"basis"`
	Amount  float64 `json:"amount"`
	Spread  float64 `json:"spread"`
}

func same(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }

// short prints a number for the history.
func short(v float64) string { return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64) }
