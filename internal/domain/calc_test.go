package domain

import (
	"math"
	"testing"
)

func near(t *testing.T, what string, got, want, tolerance float64) {
	t.Helper()
	if math.Abs(got-want) > tolerance {
		t.Errorf("%s = %.6f, want %.6f", what, got, want)
	}
}

// lotion is a run of 10,000 bottles. All expected numbers in this file were
// worked out by hand from these values.
func lotion() Recipe {
	return Recipe{
		Run: 10000, Reject: 2, Basis: 1000, Overhead: 20, CaseUnits: 12,
		Materials: []Material{
			// 80 USD for 25 kg = 3.20 per kg; × 0.90 = 2.88; + 5 % duty = 3.024; + 0.10 freight = 3.124
			{Name: "Base", Qty: 50, Loss: 5, Buy: 3.2, Rate: 0.9, Foreign: true, Duty: 5, Freight: 0.1},
			{Name: "Bottle", Qty: 1000, Buy: 0.12, Rate: 1},
		},
		Works: []Work{{Name: "Filling", People: 2, Labour: 25, Machine: 40, Setup: 60, PerHour: 2000}},
		Extras: []Extra{
			{Name: "Fee", Basis: PerUnit, Amount: 0.05},
			{Name: "Shipping case", Basis: PerCase, Amount: 0.6},
			{Name: "Laboratory", Basis: PerRun, Amount: 200},
			{Name: "Mould", Basis: Once, Amount: 5000, Spread: 50000},
		},
	}
}

func TestLanded(t *testing.T) {
	near(t, "landed price", lotion().Materials[0].Landed(), 3.124, 1e-9)
}

func TestCalculate(t *testing.T) {
	r := Calculate(lotion())
	near(t, "good units", r.Good, 9800, 1e-9)
	// Base: 50 kg × 10 = 500 kg; ÷ 0.95 = 526.3158 kg; × 3.124 = 1,644.2105
	near(t, "base", r.Items[0].Total, 1644.2105, 0.0001)
	near(t, "bottles", r.Items[1].Total, 1200, 1e-6)
	// 1 h setup + 5 h running; 2 people × 25 = 50 per hour; machine 40 per hour
	near(t, "hours", r.Hours, 6, 1e-9)
	near(t, "labour", r.Items[2].Total, 300, 1e-9)
	near(t, "machine", r.Items[3].Total, 240, 1e-9)
	near(t, "overhead", r.Items[4].Total, 108, 1e-9)
	near(t, "fee", r.Items[5].Total, 490, 1e-9)
	near(t, "cases", r.Items[6].Total, 490, 1e-9) // 9,800 ÷ 12 × 0.60
	near(t, "laboratory", r.Items[7].Total, 200, 1e-9)
	near(t, "mould", r.Items[8].Total, 980, 1e-9) // 0.10 × 9,800
	// 1,644.2105 + 1,200 + 300 + 240 + 108 + 490 + 490 + 200 + 980
	near(t, "run", r.Total, 5652.2105, 0.0001)
	near(t, "unit", r.Unit, 0.576756, 0.000001)
	// Setup 50 + 40, 20 % of it = 18, laboratory 200
	near(t, "fixed costs of the run", r.FixedRun, 308, 1e-9)
	// (5,652.2105 − 308 − 980) ÷ 9,800
	near(t, "variable", r.Variable, 0.445328, 0.000001)
	near(t, "one-time", r.OnceAll, 5000, 1e-9)
	sum, share := 0.0, 0.0
	for _, g := range Groups {
		sum += r.Group(g)
	}
	for _, x := range r.Items {
		share += x.Share
	}
	near(t, "sum of groups", sum, r.Unit, 1e-9)
	near(t, "sum of shares", share, 100, 1e-9)
}

func TestMargin(t *testing.T) {
	r := Calculate(lotion())
	// 1.19 with 19 % tax = 1.00; − 10 % = 0.90; − 5 % = 0.855
	terms := Terms{Tax: 19, Discount: 10, Rebate: 5, Selling: 0.03, Target: 35}
	m := terms.Margin(1.19, r)
	near(t, "net", m.Net, 0.855, 1e-9)
	near(t, "profit", m.Profit, 0.248244, 0.000001) // 0.855 − 0.03 − 0.576756
	near(t, "margin", m.Percent, 29.0344, 0.0001)
	near(t, "markup", m.Markup, 43.0414, 0.0002)
	near(t, "contribution", m.Contribution, 0.379672, 0.000001)
	near(t, "break-even", m.BreakEven, 812, 0) // 308 ÷ 0.379672 = 811.2
	// 308 ÷ 9,800 = 0.031429 per unit; 5,000 ÷ (0.379672 − 0.031429) = 14,357.8
	near(t, "pay back", m.PayBack, 14358, 0)
	if !m.Low {
		t.Error("29 % is below the target of 35 %")
	}
	// (0.576756 + 0.03) ÷ 0.65 = 0.933471; ÷ 0.855 = 1.091779; × 1.19 = 1.299217
	near(t, "target price", m.TargetPrice, 1.299217, 0.000002)
	near(t, "margin at the target price", terms.Margin(m.TargetPrice, r).Percent, 35, 1e-9)
	if x := terms.Margin(0.10, r); x.BreakEven != 0 || x.Contribution >= 0 {
		t.Errorf("a price below variable cost can never break even: %+v", x)
	}
}

func TestChange(t *testing.T) {
	r := lotion()
	// Base: 3.20 + 10 % = 3.52; × 0.99 = 3.4848; + 5 % = 3.65904; + 0.10 = 3.75904. Bottle: 0.132.
	r2 := Change{Material: 10, Currency: 10}.Apply(r)
	near(t, "landed", r2.Materials[0].Landed(), 3.75904, 1e-9)
	near(t, "bottle", r2.Materials[1].Landed(), 0.132, 1e-9)
	near(t, "the first recipe is unchanged", r.Materials[0].Buy, 3.2, 0)
	// Half the run and no rejects: labour 1 h + 2.5 h = 3.5 h × 50 = 175 for 5,000 units.
	r3 := Calculate(Change{Run: 5000, Reject: 0, NewRate: true}.Apply(r))
	near(t, "good units", r3.Good, 5000, 1e-9)
	near(t, "labour for one unit", r3.Group(GroupLabour), 0.035, 1e-9)
	// Twice as fast: 1 h + 2.5 h.
	near(t, "hours", Calculate(Change{Speed: 100}.Apply(r)).Hours, 3.5, 1e-9)
}

func TestEmpty(t *testing.T) {
	for _, r := range []Recipe{{}, {Run: 100, Reject: 100, Basis: 1}, {Run: 100, Materials: []Material{{Qty: 1, Buy: 1, Rate: 1}}, Works: []Work{{People: 1}}}} {
		x := Calculate(r)
		if math.IsNaN(x.Unit) || math.IsInf(x.Unit, 0) || math.IsNaN(x.Variable) {
			t.Errorf("%+v", x)
		}
		m := Terms{Discount: 100}.Margin(0, x)
		if math.IsNaN(m.Percent) || math.IsInf(m.TargetPrice, 0) || math.IsNaN(m.BreakEven) {
			t.Errorf("%+v", m)
		}
	}
}

func TestPriceOn(t *testing.T) {
	prices := []Price{{From: "2026-01-01", Amount: 10}, {From: "2026-07-01", Amount: 12}, {From: "2026-03-01", Amount: 11}}
	for day, want := range map[Day]float64{"2025-12-31": 0, "2026-01-01": 10, "2026-06-30": 11, "2026-07-01": 12, "2030-01-01": 12} {
		got, ok := priceOn(prices, day)
		if ok != (want > 0) || got.Amount != want {
			t.Errorf("%s: %v", day, got.Amount)
		}
	}
}
