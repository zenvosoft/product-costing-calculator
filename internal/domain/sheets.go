package domain

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"zenvosoft.com/product-costing-calculator/internal/platform/audit"
	"zenvosoft.com/product-costing-calculator/internal/platform/fault"
	"zenvosoft.com/product-costing-calculator/internal/platform/store"
)

func (s *Service) sheetLines(tx *store.Tx, id int64) []Line {
	return s.lines.List(tx, func(l Line) bool { return l.SheetID == id })
}

// recipe collects the lines of a sheet with the prices of a day and the rates
// of today.
func (s *Service) recipe(tx *store.Tx, sheet Sheet, day Day) Recipe {
	p, _ := s.products.Get(tx, sheet.ProductID)
	r := Recipe{Run: sheet.Run, Reject: sheet.Reject, Basis: sheet.Basis, Overhead: sheet.Overhead, CaseUnits: float64(p.CaseUnits)}
	for _, l := range s.sheetLines(tx, sheet.ID) {
		switch l.Kind {
		case KindMaterial:
			x, _ := s.inputs.Get(tx, l.RefID)
			m := Material{LineID: l.ID, Name: x.Label(), Unit: x.Unit, Qty: l.Qty, Loss: l.Loss, Rate: 1}
			price, ok := priceOn(s.prices.List(tx, func(p Price) bool { return p.InputID == l.RefID }), day)
			if ok && price.Per > 0 {
				m.Buy, m.Rate, m.Foreign = price.Amount/price.Per, s.rate(tx, price.Currency), price.Currency != ""
				m.Duty, m.Freight, m.Currency = price.Duty, price.Freight, price.Currency
			}
			m.NoPrice = !ok
			r.Materials = append(r.Materials, m)
		case KindWork:
			c, _ := s.centres.Get(tx, l.RefID)
			name := c.Label()
			if l.Name != "" {
				name += ", " + l.Name
			}
			r.Works = append(r.Works, Work{LineID: l.ID, Name: name, People: l.People, Labour: c.Labour, Machine: c.Machine, Setup: l.Setup, PerHour: l.PerHour})
		case KindExtra:
			r.Extras = append(r.Extras, Extra{LineID: l.ID, Name: l.Name, Basis: l.Basis, Amount: l.Amount, Spread: l.Spread})
		}
	}
	return r
}

func (s *Service) draft(tx *store.Tx, id int64) (Sheet, error) {
	x, err := s.sheets.Get(tx, id)
	if err == nil && x.Status != Draft {
		err = fault.Invalid("", "Only a draft can be changed. Copy this calculation to a new draft.")
	}
	return x, err
}

func checkSheet(x Sheet) error {
	if x.Run <= 0 || x.Basis <= 0 {
		return fault.Invalid("run", "The size of the run and the basis must be more than zero.")
	}
	if x.Reject < 0 || x.Reject >= 100 {
		return fault.Invalid("reject", "The rejects must be from 0 to less than 100 %%.")
	}
	return nil
}

// CreateSheet adds a draft to a product, empty or with the lines of another
// calculation of any product.
func (s *Service) CreateSheet(actor string, x Sheet, copyOf int64) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		p, err := s.products.Get(tx, x.ProductID)
		if err != nil {
			return err
		}
		if !p.Active {
			return fault.Invalid("", "The product is not active.")
		}
		var lines []Line
		if copyOf != 0 {
			src, err := s.sheets.Get(tx, copyOf)
			if err != nil {
				return fault.Invalid("copy_of", "The calculation to copy does not exist.")
			}
			x.Run, x.Reject, x.Basis, x.Overhead, x.Note = src.Run, src.Reject, src.Basis, src.Overhead, src.Note
			lines = s.sheetLines(tx, copyOf)
		} else {
			x.Overhead = s.config(tx).Overhead
		}
		if err := checkSheet(x); err != nil {
			return err
		}
		x.No = 1 + s.sheets.Count(tx, func(o Sheet) bool { return o.ProductID == p.ID })
		x.Status, x.By = Draft, actor
		if err := s.sheets.Insert(tx, &x); err != nil {
			return err
		}
		for _, l := range lines {
			l.SheetID = x.ID
			if err := s.lines.Insert(tx, &l); err != nil {
				return err
			}
		}
		return s.log.Add(tx, actor, "calculation created", "product", p.ID, fmt.Sprintf("no. %d “%s”", x.No, x.Name))
	})
	return x.ID, err
}

// UpdateSheet changes the head of a draft.
func (s *Service) UpdateSheet(actor string, id int64, in Sheet) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		x.Name, x.Run, x.Reject, x.Basis, x.Overhead, x.Note = in.Name, in.Run, in.Reject, in.Basis, in.Overhead, in.Note
		if err := checkSheet(x); err != nil {
			return err
		}
		if err := s.sheets.Update(tx, &x); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "changed", "calculation", id, fmt.Sprintf("run %s, rejects %s%%, basis %s, overhead %s%%", short(x.Run), short(x.Reject), short(x.Basis), short(x.Overhead)))
	})
}

// SaveLine adds or changes a line of a draft.
func (s *Service) SaveLine(actor string, l Line) (sheetID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		if l.ID != 0 {
			old, err := s.lines.Get(tx, l.ID)
			if err != nil {
				return err
			}
			l.SheetID, l.Kind = old.SheetID, old.Kind
		}
		if _, err := s.draft(tx, l.SheetID); err != nil {
			return err
		}
		sheetID = l.SheetID
		detail := ""
		switch l.Kind {
		case KindMaterial:
			x, err := s.inputs.Get(tx, l.RefID)
			if err != nil || !x.Active {
				return fault.Invalid("ref_id", "Choose an active input.")
			}
			if l.Qty <= 0 {
				return fault.Invalid("qty", "The quantity must be more than zero.")
			}
			detail = fmt.Sprintf("%s: %s %s, loss %s%%", x.Label(), short(l.Qty), x.Unit, short(l.Loss))
		case KindWork:
			x, err := s.centres.Get(tx, l.RefID)
			if err != nil || !x.Active {
				return fault.Invalid("ref_id", "Choose an active work centre.")
			}
			if l.PerHour <= 0 && l.Setup <= 0 {
				return fault.Invalid("per_hour", "Enter the units per hour, the setup time, or both.")
			}
			detail = fmt.Sprintf("%s: %s people, setup %s min, %s units per hour", x.Label(), short(l.People), short(l.Setup), short(l.PerHour))
		case KindExtra:
			if l.Name == "" {
				return fault.Invalid("name", "Say what the cost is for.")
			}
			if l.Basis == Once && l.Spread <= 0 {
				return fault.Invalid("spread", "A one-time cost needs the number of units that share it.")
			}
			if l.Basis != Once {
				l.Spread = 0
			}
			detail = fmt.Sprintf("%s: %s for each %s", l.Name, short(l.Amount), l.Basis)
		default:
			return fault.Invalid("kind", "This kind of line does not exist.")
		}
		return s.saveLine(tx, actor, l, detail)
	})
	return sheetID, err
}

func (s *Service) saveLine(tx *store.Tx, actor string, l Line, detail string) error {
	action := "line added"
	if l.ID == 0 {
		if err := s.lines.Insert(tx, &l); err != nil {
			return err
		}
	} else {
		action = "line changed"
		old, err := s.lines.Get(tx, l.ID)
		if err != nil {
			return err
		}
		l.Meta = old.Meta
		if err := s.lines.Update(tx, &l); err != nil {
			return err
		}
	}
	return s.log.Add(tx, actor, action, "calculation", l.SheetID, detail)
}

// DeleteLine removes a line of a draft.
func (s *Service) DeleteLine(actor string, id int64) (sheetID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		l, err := s.lines.Get(tx, id)
		if err != nil {
			return err
		}
		sheetID = l.SheetID
		sheet, err := s.draft(tx, sheetID)
		if err != nil {
			return err
		}
		name := l.Name
		for _, x := range Calculate(s.recipe(tx, sheet, Today())).Items {
			if x.LineID == id {
				name = x.Name
			}
		}
		if err := s.lines.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "line removed", "calculation", sheetID, name)
	})
	return sheetID, err
}

// Line returns a line with its sheet.
func (s *Service) Line(id int64) (l Line, sheet Sheet, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if l, err = s.lines.Get(tx, id); err != nil {
			return err
		}
		sheet, err = s.draft(tx, l.SheetID)
		return err
	})
	return l, sheet, err
}

// SetStandard freezes a draft with the prices of today as the standard cost of
// the product. The standard before it is replaced and stays readable.
func (s *Service) SetStandard(actor string, id int64, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		x, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		today := Today()
		res := Calculate(s.recipe(tx, x, today))
		if len(res.Items) == 0 {
			return fault.Invalid("", "The calculation has no costs.")
		}
		if len(res.Missing) > 0 {
			return fault.Invalid("", "There is no price today for %s.", strings.Join(res.Missing, ", "))
		}
		before := "no standard before"
		if old, ok := s.standard(tx, x.ProductID); ok {
			before = fmt.Sprintf("before: %.4f", old.Frozen.Unit)
			old.Status = Replaced
			if err := s.sheets.Update(tx, &old); err != nil {
				return err
			}
		}
		x.Status, x.SetBy, x.SetAt, x.PriceDay, x.Frozen = Standard, actor, time.Now().UTC(), today, res
		if err := s.sheets.Update(tx, &x); err != nil {
			return err
		}
		detail := fmt.Sprintf("no. %d, cost of a unit %.4f, %s. %s", x.No, res.Unit, before, reason)
		if err := s.log.Add(tx, actor, "set as standard", "calculation", id, detail); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "standard cost set", "product", x.ProductID, detail)
	})
}

func (s *Service) standard(tx *store.Tx, productID int64) (Sheet, bool) {
	return s.sheets.First(tx, func(x Sheet) bool { return x.ProductID == productID && x.Status == Standard })
}

// DeleteSheet removes a draft.
func (s *Service) DeleteSheet(actor string, id int64) (productID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		x, err := s.draft(tx, id)
		if err != nil {
			return err
		}
		if s.sheets.Count(tx, func(o Sheet) bool { return o.ProductID == x.ProductID && o.No > x.No }) > 0 {
			return fault.Invalid("", "A later calculation of this product exists. Only the latest one can be deleted, so that no number is used twice.")
		}
		productID = x.ProductID
		for _, l := range s.sheetLines(tx, id) {
			if err := s.lines.Delete(tx, l.ID); err != nil {
				return err
			}
		}
		if err := s.sheets.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "calculation deleted", "product", productID, fmt.Sprintf("no. %d “%s”", x.No, x.Name))
	})
	return productID, err
}

// ChannelMargin is the margin of a product in a channel.
type ChannelMargin struct {
	Channel Channel
	Margin  Margin
}

func (s *Service) margins(tx *store.Tx, productID int64, r Result) (out []ChannelMargin) {
	for _, ch := range s.channelList(tx, true) {
		o, _ := s.offers.First(tx, func(o Offer) bool { return o.ProductID == productID && o.ChannelID == ch.ID })
		out = append(out, ChannelMargin{Channel: ch, Margin: ch.Terms.Margin(o.Price, r)})
	}
	return out
}

// RunSize is the cost of a unit in a run of another size.
type RunSize struct {
	Run  float64
	Unit float64
	Same bool
}

// SheetView is everything on the page of a calculation.
type SheetView struct {
	Settings Settings
	Sheet    Sheet
	Product  Product
	Recipe   Recipe
	Lines    map[int64]Line
	Day      Day
	Result   Result // frozen for a standard, otherwise with the prices of Day
	Margins  []ChannelMargin
	Runs     []RunSize
	History  []audit.Entry
}

// UnitOf is the unit of measure of a material line.
func (v SheetView) UnitOf(lineID int64) string {
	for _, m := range v.Recipe.Materials {
		if m.LineID == lineID {
			return m.Unit
		}
	}
	return ""
}

// SheetDetail loads a calculation. day chooses the prices of a draft.
func (s *Service) SheetDetail(id int64, day Day) (v SheetView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if v.Sheet, err = s.sheets.Get(tx, id); err != nil {
			return err
		}
		if v.Product, err = s.products.Get(tx, v.Sheet.ProductID); err != nil {
			return err
		}
		v.Settings, v.Day, v.Lines = s.config(tx), day, map[int64]Line{}
		if v.Sheet.Status != Draft {
			v.Day = v.Sheet.PriceDay
		}
		for _, l := range s.sheetLines(tx, id) {
			v.Lines[l.ID] = l
		}
		v.Recipe = s.recipe(tx, v.Sheet, v.Day)
		v.Result = Calculate(v.Recipe)
		if v.Sheet.Status != Draft {
			v.Result = v.Sheet.Frozen
		}
		if v.Sheet.Status == Draft && len(v.Result.Items) > 0 {
			for _, k := range []float64{0.25, 0.5, 1, 2, 5, 10} {
				size := math.Max(1, math.Round(v.Sheet.Run*k))
				v.Runs = append(v.Runs, RunSize{Run: size, Unit: Calculate(Change{Run: size}.Apply(v.Recipe)).Unit, Same: k == 1})
			}
		}
		v.Margins = s.margins(tx, v.Product.ID, v.Result)
		v.History = s.log.For(tx, "calculation", id)
		return nil
	})
	return v, err
}

// WhatIf compares a calculation with a changed one, both with the prices of a day.
type WhatIf struct {
	Settings Settings
	Sheet    Sheet
	Product  Product
	Day      Day
	Now      Result
	New      Result
	Groups   []GroupChange
	Margins  []struct{ Now, New ChannelMargin }
}

// GroupChange is a cost group before and after.
type GroupChange struct {
	Name      string
	Now, New  float64
	Different bool
}

// Diff is the change of the full cost of a unit.
func (w WhatIf) Diff() float64 { return w.New.Unit - w.Now.Unit }

// Percent is the change in %.
func (w WhatIf) Percent() float64 { return percent(w.Now.Unit, w.New.Unit) }

func percent(before, after float64) float64 {
	if before == 0 {
		return 0
	}
	return (after/before - 1) * 100
}

func compareGroups(a, b Result) (out []GroupChange) {
	for _, g := range Groups {
		if x := (GroupChange{Name: g, Now: a.Group(g), New: b.Group(g)}); x.Now != 0 || x.New != 0 {
			x.Different = math.Abs(x.Now-x.New) > 1e-9
			out = append(out, x)
		}
	}
	return out
}

// WhatIf calculates a question without storing anything.
func (s *Service) WhatIf(id int64, day, later Day, c Change) (w WhatIf, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		if w.Sheet, err = s.sheets.Get(tx, id); err != nil {
			return err
		}
		if w.Product, err = s.products.Get(tx, w.Sheet.ProductID); err != nil {
			return err
		}
		w.Settings, w.Day = s.config(tx), day
		w.Now = Calculate(s.recipe(tx, w.Sheet, day))
		w.New = Calculate(c.Apply(s.recipe(tx, w.Sheet, later)))
		w.Groups = compareGroups(w.Now, w.New)
		before, after := s.margins(tx, w.Product.ID, w.Now), s.margins(tx, w.Product.ID, w.New)
		for i := range before {
			if before[i].Margin.Price > 0 {
				w.Margins = append(w.Margins, struct{ Now, New ChannelMargin }{before[i], after[i]})
			}
		}
		return nil
	})
	return w, err
}

// Drift is a standard compared with the prices and rates of a day.
type Drift struct {
	Product Product
	Sheet   Sheet
	Now     Result
	Percent float64
	Wide    bool
	Cause   string  // the line with the largest change
	By      float64 // its change per unit
	Worst   ChannelMargin
	Priced  bool
}

func (s *Service) driftOf(tx *store.Tx, p Product, day Day, limit float64) (d Drift, ok bool) {
	sheet, ok := s.standard(tx, p.ID)
	if !ok {
		return d, false
	}
	d = Drift{Product: p, Sheet: sheet, Now: Calculate(s.recipe(tx, sheet, day))}
	d.Percent = percent(sheet.Frozen.Unit, d.Now.Unit)
	d.Wide = math.Abs(d.Percent) >= limit
	type key struct {
		line  int64
		group string
	}
	before := map[key]float64{}
	for _, x := range sheet.Frozen.Items {
		before[key{x.LineID, x.Group}] = x.Unit
	}
	for _, x := range d.Now.Items {
		if diff := x.Unit - before[key{x.LineID, x.Group}]; math.Abs(diff) > math.Abs(d.By)+1e-9 {
			d.Cause, d.By = x.Name, diff
			if x.Group == GroupLabour || x.Group == GroupMachine {
				d.Cause += " (" + strings.ToLower(x.Group) + ")"
			}
		}
	}
	for _, m := range s.margins(tx, p.ID, d.Now) {
		if m.Margin.Price > 0 && (!d.Priced || m.Margin.Percent-m.Channel.Target < d.Worst.Margin.Percent-d.Worst.Channel.Target) {
			d.Worst, d.Priced = m, true
		}
	}
	return d, true
}

// Drifts compares all standards with the prices of a day, the largest change first.
func (s *Service) Drifts(day Day) (out []Drift, x Settings, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		x = s.config(tx)
		for _, p := range s.products.List(tx, func(p Product) bool { return p.Active }) {
			if d, ok := s.driftOf(tx, p, day, x.Drift); ok {
				out = append(out, d)
			}
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return math.Abs(out[i].Percent) > math.Abs(out[j].Percent) })
	return out, x, err
}

// ProductRow is a product with its standard cost.
type ProductRow struct {
	Product Product
	Sheet   Sheet // standard, or zero
	Drafts  int
	Margins []ChannelMargin
	Low     int // channels below their target
}

func (s *Service) productRow(tx *store.Tx, p Product) ProductRow {
	r := ProductRow{Product: p}
	r.Sheet, _ = s.standard(tx, p.ID)
	r.Drafts = s.sheets.Count(tx, func(x Sheet) bool { return x.ProductID == p.ID && x.Status == Draft })
	if r.Sheet.ID != 0 {
		r.Margins = s.margins(tx, p.ID, r.Sheet.Frozen)
		for _, m := range r.Margins {
			if m.Margin.Low {
				r.Low++
			}
		}
	}
	return r
}

// Products lists products by code with their margins at standard cost.
func (s *Service) Products(q, category string, all bool) (out []ProductRow, channels []Channel, categories []string, err error) {
	q = strings.ToLower(q)
	err = s.db.View(func(tx *store.Tx) error {
		channels = s.channelList(tx, true)
		seen := map[string]bool{"": true}
		for _, p := range s.products.List(tx, nil) {
			if !seen[p.Category] {
				seen[p.Category] = true
				categories = append(categories, p.Category)
			}
			if (all || p.Active) && (category == "" || p.Category == category) && strings.Contains(strings.ToLower(p.Label()), q) {
				out = append(out, s.productRow(tx, p))
			}
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Product.Code < out[j].Product.Code })
	sort.Strings(categories)
	return out, channels, categories, err
}

// ProductView is everything on the page of a product.
type ProductView struct {
	ProductRow
	Settings Settings
	Sheets   []Sheet // newest first
	Today    Drift
	Has      bool
	Points   []Sheet // standards over time, oldest first
	History  []audit.Entry
}

// ProductDetail loads a product.
func (s *Service) ProductDetail(id int64) (v ProductView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		p, err := s.products.Get(tx, id)
		if err != nil {
			return err
		}
		v.ProductRow, v.Settings = s.productRow(tx, p), s.config(tx)
		v.Margins = s.margins(tx, id, v.Sheet.Frozen)
		v.Today, v.Has = s.driftOf(tx, p, Today(), v.Settings.Drift)
		list := s.sheets.List(tx, func(x Sheet) bool { return x.ProductID == id })
		for i := len(list) - 1; i >= 0; i-- {
			x := list[i]
			if x.Status == Draft {
				x.Frozen = Calculate(s.recipe(tx, x, Today()))
			}
			v.Sheets = append(v.Sheets, x)
		}
		for _, x := range list {
			if x.Status != Draft {
				v.Points = append(v.Points, x)
			}
		}
		sort.SliceStable(v.Points, func(i, j int) bool { return v.Points[i].SetAt.Before(v.Points[j].SetAt) })
		v.History = s.log.For(tx, "product", id)
		return nil
	})
	return v, err
}

// Home is the start page.
type Home struct {
	Settings Settings
	Products int
	Without  []ProductRow // active products without a standard cost
	Wide     []Drift
	Low      []ProductRow
	Coming   []Coming
	Empty    bool // nothing is set up
}

// Coming is an input price that starts in the next 60 days.
type Coming struct {
	Input  Input
	Price  Price
	Change float64 // % against the landed cost today
	Sheets int
}

// Home loads the start page.
func (s *Service) Home() (h Home, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		h.Settings = s.config(tx)
		h.Empty = s.inputs.Count(tx, nil) == 0 && s.products.Count(tx, nil) == 0
		today := Today()
		for _, p := range s.products.List(tx, func(p Product) bool { return p.Active }) {
			h.Products++
			r := s.productRow(tx, p)
			if r.Sheet.ID == 0 {
				h.Without = append(h.Without, r)
				continue
			}
			if r.Low > 0 {
				h.Low = append(h.Low, r)
			}
			if d, ok := s.driftOf(tx, p, today, h.Settings.Drift); ok && d.Wide {
				h.Wide = append(h.Wide, d)
			}
		}
		end := DayOf(time.Now().AddDate(0, 0, 60))
		for _, x := range s.inputs.List(tx, func(x Input) bool { return x.Active }) {
			r := s.inputRow(tx, x, today)
			if r.Next.ID != 0 && r.Next.From <= end {
				h.Coming = append(h.Coming, Coming{Input: x, Price: r.Next, Change: percent(r.Landed, s.landed(tx, r.Next)), Sheets: r.Sheets})
			}
		}
		return nil
	})
	sort.SliceStable(h.Wide, func(i, j int) bool { return math.Abs(h.Wide[i].Percent) > math.Abs(h.Wide[j].Percent) })
	sort.SliceStable(h.Coming, func(i, j int) bool { return h.Coming[i].Price.From < h.Coming[j].Price.From })
	return h, err
}
