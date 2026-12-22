package domain

import "math"

// Material is an input of a run, ready to calculate.
type Material struct {
	LineID   int64
	Name     string
	Unit     string
	Qty      float64 // for Basis units
	Loss     float64 // % of what is taken that does not reach the product
	Buy      float64 // price for one unit of measure in the currency of the supplier
	Rate     float64 // company currency for one unit of the currency of the supplier
	Foreign  bool
	Duty     float64 // % of the converted price
	Freight  float64 // company currency for one unit of measure
	NoPrice  bool
	Currency string
}

// Landed is the cost of one unit of measure at your door:
//
//	buying price × exchange rate × (1 + duty ÷ 100) + freight
func (m Material) Landed() float64 { return m.Buy*m.Rate*(1+m.Duty/100) + m.Freight }

// Work is an operation of a run.
type Work struct {
	LineID  int64
	Name    string
	People  float64
	Labour  float64 // company currency per person and hour
	Machine float64 // company currency per hour
	Setup   float64 // minutes for the run, whatever its size
	PerHour float64 // units per hour, started units
}

// What another cost depends on.
const (
	PerUnit = "unit"
	PerCase = "case"
	PerRun  = "run"
	Once    = "once"
)

// Extra is any other cost, for example a filling fee, a laboratory test or a
// mould.
type Extra struct {
	LineID int64
	Name   string
	Basis  string
	Amount float64
	Spread float64 // units that share a cost with the basis Once
}

// Recipe is everything that a calculation needs.
type Recipe struct {
	Run       float64 // units started
	Reject    float64 // % of started units that cannot be sold
	Basis     float64 // the material quantities are for this many started units
	Overhead  float64 // % on labour and machine
	CaseUnits float64
	Materials []Material
	Works     []Work
	Extras    []Extra
}

// Groups of the result.
const (
	GroupMaterial = "Materials"
	GroupLabour   = "Labour"
	GroupMachine  = "Machines"
	GroupOverhead = "Overhead"
	GroupOther    = "Other costs"
	GroupOnce     = "One-time costs"
)

// Groups lists the groups in the order of the page.
var Groups = []string{GroupMaterial, GroupLabour, GroupMachine, GroupOverhead, GroupOther, GroupOnce}

// Item is one cost of a run.
type Item struct {
	Group  string  `json:"group"`
	Name   string  `json:"name"`
	LineID int64   `json:"line_id"`
	Total  float64 `json:"total"` // for the run
	Fixed  float64 `json:"fixed"` // the part that does not change with the size of the run
	Unit   float64 `json:"unit"`  // for one good unit
	Share  float64 `json:"share"` // % of the cost of a good unit
}

// Result is the outcome of a calculation.
type Result struct {
	Good     float64            `json:"good"`  // units that can be sold
	Total    float64            `json:"total"` // cost of the run with its share of one-time costs
	Unit     float64            `json:"unit"`  // full cost of one good unit
	Variable float64            `json:"variable"`
	FixedRun float64            `json:"fixed_run"` // cost of a run that does not depend on its size
	OnceAll  float64            `json:"once_all"`  // all one-time costs in full
	Items    []Item             `json:"items"`
	Groups   map[string]float64 `json:"groups"` // for one good unit
	Hours    float64            `json:"hours"`  // of all operations together
	Missing  []string           `json:"missing"`
}

// Group is the cost of a group for one good unit.
func (r Result) Group(name string) float64 { return r.Groups[name] }

// Calculate works out the cost of a run and of one good unit.
//
//	good units      = started units × (1 − rejects ÷ 100)
//	material        = quantity ÷ basis × started units ÷ (1 − loss ÷ 100) × landed price
//	operation hours = setup ÷ 60 + started units ÷ units per hour
//	labour          = hours × people × labour rate;  machine = hours × machine rate
//	overhead        = (labour + machine) × overhead ÷ 100
//	other           = amount × good units, × good units ÷ units in a case, or once for a run
//	one-time        = amount ÷ units that share it × good units
//	cost of a unit  = sum ÷ good units
func Calculate(r Recipe) Result {
	out := Result{Groups: map[string]float64{}, Good: r.Run * (1 - r.Reject/100)}
	add := func(group, name string, line int64, fixed, variable float64) {
		out.Items = append(out.Items, Item{Group: group, Name: name, LineID: line, Fixed: fixed, Total: fixed + variable})
	}
	for _, m := range r.Materials {
		if m.NoPrice {
			out.Missing = append(out.Missing, m.Name)
		}
		cost := 0.0
		if r.Basis > 0 && m.Loss < 100 {
			cost = m.Qty / r.Basis * r.Run / (1 - m.Loss/100) * m.Landed()
		}
		add(GroupMaterial, m.Name, m.LineID, 0, cost)
	}
	labourFix, labourVar, machineFix, machineVar := 0.0, 0.0, 0.0, 0.0
	for _, w := range r.Works {
		setup, run := w.Setup/60, 0.0
		if w.PerHour > 0 {
			run = r.Run / w.PerHour
		}
		out.Hours += setup + run
		labour, machine := w.People*w.Labour, w.Machine
		add(GroupLabour, w.Name, w.LineID, setup*labour, run*labour)
		add(GroupMachine, w.Name, w.LineID, setup*machine, run*machine)
		labourFix, labourVar = labourFix+setup*labour, labourVar+run*labour
		machineFix, machineVar = machineFix+setup*machine, machineVar+run*machine
	}
	if r.Overhead != 0 && len(r.Works) > 0 {
		add(GroupOverhead, "Overhead on labour and machines", 0, (labourFix+machineFix)*r.Overhead/100, (labourVar+machineVar)*r.Overhead/100)
	}
	once := 0.0
	for _, e := range r.Extras {
		switch e.Basis {
		case PerUnit:
			add(GroupOther, e.Name, e.LineID, 0, e.Amount*out.Good)
		case PerCase:
			if r.CaseUnits > 0 {
				add(GroupOther, e.Name, e.LineID, 0, e.Amount*out.Good/r.CaseUnits)
			}
		case PerRun:
			add(GroupOther, e.Name, e.LineID, e.Amount, 0)
		case Once:
			if e.Spread > 0 {
				add(GroupOnce, e.Name, e.LineID, 0, e.Amount/e.Spread*out.Good)
				once += e.Amount / e.Spread * out.Good
			}
			out.OnceAll += e.Amount
		}
	}
	for _, x := range out.Items {
		out.Total += x.Total
		out.FixedRun += x.Fixed
	}
	if out.Good <= 0 {
		return out
	}
	out.Unit = out.Total / out.Good
	out.Variable = (out.Total - out.FixedRun - once) / out.Good
	for i := range out.Items {
		x := &out.Items[i]
		x.Unit = x.Total / out.Good
		if out.Total > 0 {
			x.Share = x.Total / out.Total * 100
		}
		out.Groups[x.Group] += x.Unit
	}
	return out
}

// Change is a what-if question. Zero fields change nothing.
type Change struct {
	Material float64 // % on buying prices
	Currency float64 // % on exchange rates of foreign currencies
	Labour   float64 // % on labour rates
	Machine  float64 // % on machine rates
	Speed    float64 // % on units per hour
	Run      float64 // other size of the run, 0 = as it is
	Reject   float64 // other reject rate
	NewRate  bool    // Reject counts
}

// Apply returns the recipe with the changes.
func (c Change) Apply(r Recipe) Recipe {
	materials := append([]Material(nil), r.Materials...)
	for i := range materials {
		materials[i].Buy *= 1 + c.Material/100
		if materials[i].Foreign {
			materials[i].Rate *= 1 + c.Currency/100
		}
	}
	works := append([]Work(nil), r.Works...)
	for i := range works {
		works[i].Labour *= 1 + c.Labour/100
		works[i].Machine *= 1 + c.Machine/100
		works[i].PerHour *= 1 + c.Speed/100
	}
	r.Materials, r.Works = materials, works
	if c.Run > 0 {
		r.Run = c.Run
	}
	if c.NewRate {
		r.Reject = c.Reject
	}
	return r
}

// Terms are the conditions of a sales channel.
type Terms struct {
	Tax      float64 `json:"tax"`      // % in the price
	Discount float64 `json:"discount"` // % off the price without tax
	Rebate   float64 `json:"rebate"`   // % off the invoiced price, paid later
	Selling  float64 `json:"selling"`  // company currency per unit: freight, commission, picking
	Target   float64 `json:"target"`   // margin in % that a product should reach
}

// Margin is what a price leaves in a channel.
type Margin struct {
	Price        float64 // list or shelf price
	Net          float64 // what you keep of the price, before costs
	Unit         float64 // full cost of a unit
	Selling      float64
	Profit       float64 // per unit
	Percent      float64 // of Net
	Markup       float64 // on the full cost
	Contribution float64 // per unit, before the costs that do not depend on the quantity
	TargetPrice  float64 // price that reaches the target margin
	BreakEven    float64 // good units in one run that pay its fixed costs, 0 = never
	PayBack      float64 // good units over all runs that also pay the one-time costs; runs of today's size
	Low          bool    // below the target
}

// Net is the money that stays from a price.
//
//	net = price ÷ (1 + tax ÷ 100) × (1 − discount ÷ 100) × (1 − rebate ÷ 100)
func (t Terms) Net(price float64) float64 {
	return price / (1 + t.Tax/100) * (1 - t.Discount/100) * (1 - t.Rebate/100)
}

// Margin calculates the margin of a price.
//
//	profit        = net − selling cost − full cost
//	margin        = profit ÷ net × 100;  markup = profit ÷ full cost × 100
//	contribution  = net − selling cost − variable cost
//	break-even    = fixed costs of a run ÷ contribution, rounded up
//	pay back      = one-time costs ÷ (contribution − fixed costs of a run ÷ good units), rounded up
//	target price  = (full cost + selling cost) ÷ (1 − target ÷ 100), without the deductions, plus tax
func (t Terms) Margin(price float64, r Result) Margin {
	m := Margin{Price: price, Net: t.Net(price), Unit: r.Unit, Selling: t.Selling}
	m.Profit = m.Net - t.Selling - r.Unit
	m.Contribution = m.Net - t.Selling - r.Variable
	if m.Net > 0 {
		m.Percent = m.Profit / m.Net * 100
	}
	if r.Unit > 0 {
		m.Markup = m.Profit / r.Unit * 100
	}
	if m.Contribution > 0 {
		m.BreakEven = roundUp(r.FixedRun / m.Contribution)
	}
	if r.Good > 0 {
		if left := m.Contribution - r.FixedRun/r.Good; left > 0 {
			m.PayBack = roundUp(r.OnceAll / left)
		}
	}
	keep := (1 - t.Discount/100) * (1 - t.Rebate/100)
	if keep > 0 && t.Target < 100 {
		m.TargetPrice = (r.Unit + t.Selling) / (1 - t.Target/100) / keep * (1 + t.Tax/100)
	}
	m.Low = price > 0 && m.Percent < t.Target
	return m
}

// roundUp gives whole units and does not add one for a rounding error of the
// computer.
func roundUp(v float64) float64 { return math.Ceil(v - 1e-9) }
