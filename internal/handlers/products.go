package handlers

import (
	"fmt"
	"strconv"
	"strings"

	"zenvosoft.com/product-costing-calculator/internal/domain"
	"zenvosoft.com/product-costing-calculator/internal/platform/fault"
	"zenvosoft.com/product-costing-calculator/internal/platform/store"
	"zenvosoft.com/product-costing-calculator/internal/platform/web"
)

func (h *handler) productList(c *web.Ctx) error {
	list, channels, cats, err := h.svc.Products(c.Query("q"), c.Query("category"), c.Query("all") == "on")
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 50)
	return c.Render("products", "Products", struct {
		F          *web.Form
		Categories []web.Option
		Channels   []domain.Channel
		Rows       []domain.ProductRow
		Pager      web.Pager
	}{web.NewForm(map[string]string{"q": c.Query("q"), "category": c.Query("category"), "all": c.Query("all")}), options(cats), channels, rows, pager})
}

func (h *handler) productCSV(c *web.Ctx) error {
	list, channels, _, err := h.svc.Products("", "", false)
	if err != nil {
		return err
	}
	head := []string{"product", "name", "category", "standard since", "unit cost", "variable cost"}
	for _, ch := range channels {
		head = append(head, ch.Name+" price", ch.Name+" net", ch.Name+" profit", ch.Name+" margin %")
	}
	var rows [][]string
	for _, r := range list {
		row := []string{r.Product.Code, r.Product.Name, r.Product.Category, "", "", ""}
		if r.Sheet.ID != 0 {
			row = []string{r.Product.Code, r.Product.Name, r.Product.Category, string(r.Sheet.PriceDay), round4(r.Sheet.Frozen.Unit), round4(r.Sheet.Frozen.Variable)}
		}
		for i := range channels {
			if i < len(r.Margins) && r.Margins[i].Margin.Price > 0 {
				m := r.Margins[i].Margin
				row = append(row, round4(m.Price), round4(m.Net), round4(m.Profit), round4(m.Percent))
			} else {
				row = append(row, "", "", "", "")
			}
		}
		rows = append(rows, row)
	}
	return c.CSV("products.csv", head, rows)
}

type recordForm struct {
	F  *web.Form
	ID int64
}

func (h *handler) productNew(c *web.Ctx) error {
	return c.Render("product_form", "New product", recordForm{F: web.NewForm(map[string]string{"case_units": "12", "active": "on"})})
}

func (h *handler) productEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.ProductDetail(id)
	if err != nil {
		return err
	}
	p := v.Product
	return c.Render("product_form", "Edit product", recordForm{web.NewForm(map[string]string{"code": p.Code, "name": p.Name, "category": p.Category, "case_units": fmt.Sprint(p.CaseUnits), "active": web.Checked(p.Active)}), id})
}

func (h *handler) productSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	p := domain.Product{
		Meta:      store.Meta{ID: id},
		Code:      f.Text("code", "Code", 40, true),
		Name:      f.Text("name", "Name", 120, true),
		Category:  f.Text("category", "Category", 60, false),
		CaseUnits: f.Int("case_units", "Units in a case", 1, 1_000_000, true),
		Active:    f.Bool("active"),
	}
	if f.OK() {
		saved, err := h.svc.SaveProduct(c.Actor(), p)
		if err == nil {
			return c.Redirect(productPath(saved), "ok", "Product saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("product_form", "Product", recordForm{f, id})
}

func (h *handler) productShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.ProductDetail(id)
	if err != nil {
		return err
	}
	var points []web.Point
	for _, x := range v.Points {
		points = append(points, web.Point{Label: x.PriceDay.Text() + ", no. " + fmt.Sprint(x.No), Value: x.Frozen.Unit, Text: fmt.Sprintf("%.4f", x.Frozen.Unit)})
	}
	return c.Render("product", v.Product.Label(), struct {
		domain.ProductView
		Chart []web.Point
	}{v, points})
}

func (h *handler) offers(c *web.Ctx) error {
	return act(c, "Sales prices saved.", func(id int64, f *web.Form) (string, error) {
		prices := map[int64]float64{}
		for name := range f.Values {
			if key, ok := strings.CutPrefix(name, "c"); ok {
				if ch, err := strconv.ParseInt(key, 10, 64); err == nil {
					prices[ch] = f.Float(name, "Price", 0, 1e9, false)
				}
			}
		}
		if !f.OK() {
			return "", formFault(f)
		}
		return productPath(id), h.svc.SetOffers(c.Actor(), id, prices)
	})
}

type sheetForm struct {
	F      *web.Form
	Title  string
	Back   string
	Copies []web.Option
	New    bool
}

func (h *handler) newSheetForm(c *web.Ctx, f *web.Form, id int64) (d sheetForm, err error) {
	v, err := h.svc.ProductDetail(id)
	if err != nil {
		return d, err
	}
	d = sheetForm{F: f, Title: "New calculation for " + v.Product.Label(), Back: productPath(id), New: true}
	list, _, _, err := h.svc.Products("", "", true)
	if err != nil {
		return d, err
	}
	add := func(p domain.Product, x domain.Sheet) {
		d.Copies = append(d.Copies, web.Option{Value: web.IDString(x.ID), Label: fmt.Sprintf("%s, no. %d %s (%s)", p.Code, x.No, x.Name, x.Status)})
	}
	for _, x := range v.Sheets {
		add(v.Product, x)
	}
	for _, r := range list {
		if r.Product.ID != id && r.Sheet.ID != 0 {
			add(r.Product, r.Sheet)
		}
	}
	return d, nil
}

func (h *handler) sheetNew(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	d, err := h.newSheetForm(c, web.NewForm(map[string]string{"run": "10000", "basis": "1000", "reject": "0", "copy_of": c.Query("copy")}), id)
	if err != nil {
		return err
	}
	return c.Render("sheet_form", "New calculation", d)
}

func readSheet(f *web.Form) domain.Sheet {
	return domain.Sheet{
		Name:     f.Text("name", "Name", 100, true),
		Run:      f.Float("run", "Size of a run", 1, 1e9, true),
		Reject:   f.Float("reject", "Rejects", 0, 99.9, false),
		Basis:    f.Float("basis", "Basis", 1, 1e9, true),
		Overhead: f.Float("overhead", "Overhead", 0, 1000, false),
		Note:     f.Text("note", "Note", 2000, false),
	}
}

func (h *handler) sheetCreate(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	x := readSheet(f)
	x.ProductID = id
	copyOf := f.ID("copy_of", "Copy", false)
	if f.OK() {
		saved, err := h.svc.CreateSheet(c.Actor(), x, copyOf)
		if err == nil {
			return c.Redirect(sheetPath(saved), "ok", "Calculation created.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := h.newSheetForm(c, f, id)
	if err != nil {
		return err
	}
	return c.RenderInvalid("sheet_form", "New calculation", d)
}

func (h *handler) sheetEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.SheetDetail(id, domain.Today())
	if err != nil {
		return err
	}
	x := v.Sheet
	if x.Status != domain.Draft {
		return fault.Invalid("", "Only a draft can be changed. Copy this calculation to a new draft.")
	}
	f := web.NewForm(map[string]string{"name": x.Name, "run": round4(x.Run), "reject": round4(x.Reject), "basis": round4(x.Basis), "overhead": round4(x.Overhead), "note": x.Note})
	return c.Render("sheet_form", "Edit calculation", sheetForm{F: f, Title: fmt.Sprintf("Edit calculation %d of %s", x.No, v.Product.Label()), Back: sheetPath(id)})
}

func (h *handler) sheetSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	x := readSheet(f)
	if f.OK() {
		err := h.svc.UpdateSheet(c.Actor(), id, x)
		if err == nil {
			return c.Redirect(sheetPath(id), "ok", "Saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("sheet_form", "Edit calculation", sheetForm{F: f, Title: "Edit calculation", Back: sheetPath(id)})
}

func (h *handler) sheetShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	on, err := day(c, "day")
	if err != nil {
		return err
	}
	v, err := h.svc.SheetDetail(id, on)
	if err != nil {
		return err
	}
	var chart, runs []web.Point
	for _, g := range domain.Groups {
		if x := v.Result.Group(g); x > 0 {
			chart = append(chart, web.Point{Label: g, Value: x, Text: fmt.Sprintf("%.4f", x)})
		}
	}
	for _, r := range v.Runs {
		label := web.FormatFloat(r.Run) + " units"
		if r.Same {
			label += " (now)"
		}
		runs = append(runs, web.Point{Label: label, Value: r.Unit, Text: fmt.Sprintf("%.4f", r.Unit)})
	}
	return c.Render("sheet", v.Product.Label(), struct {
		domain.SheetView
		F           *web.Form
		Chart, Runs []web.Point
	}{v, web.NewForm(map[string]string{"day": string(on)}), chart, runs})
}

func (h *handler) sheetCSV(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	on, err := day(c, "day")
	if err != nil {
		return err
	}
	v, err := h.svc.SheetDetail(id, on)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, x := range v.Result.Items {
		rows = append(rows, []string{x.Group, x.Name, round4(x.Total), round4(x.Fixed), round4(x.Unit), round4(x.Share)})
	}
	rows = append(rows, []string{"Total", "", round4(v.Result.Total), round4(v.Result.FixedRun), round4(v.Result.Unit), "100"})
	return c.CSV(fmt.Sprintf("%s-%d.csv", v.Product.Code, v.Sheet.No), []string{"group", "cost", "for the run", "of it fixed", "per good unit", "share %"}, rows)
}

func (h *handler) sheetStandard(c *web.Ctx) error {
	return act(c, "This is now the standard cost. It does not change when prices change.", func(id int64, f *web.Form) (string, error) {
		reason := f.Text("reason", "Reason", 500, true)
		if !f.OK() {
			return "", formFault(f)
		}
		return sheetPath(id), h.svc.SetStandard(c.Actor(), id, reason)
	})
}

func (h *handler) sheetDelete(c *web.Ctx) error {
	return act(c, "Draft deleted.", func(id int64, f *web.Form) (string, error) {
		product, err := h.svc.DeleteSheet(c.Actor(), id)
		return productPath(product), err
	})
}

func (h *handler) whatIf(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	values := map[string]string{}
	for _, k := range []string{"day", "later", "material", "currency", "labour", "machine", "speed", "run", "reject"} {
		values[k] = c.Query(k)
	}
	f := web.NewForm(values)
	on, err := day(c, "day")
	if err != nil {
		return err
	}
	f.Values.Set("day", string(on))
	later, err := day(c, "later")
	if err != nil {
		return err
	}
	if f.Get("later") == "" {
		later = on
		f.Values.Set("later", string(on))
	}
	change := domain.Change{
		Material: f.Float("material", "Buying prices", -99, 1000, false),
		Currency: f.Float("currency", "Exchange rates", -99, 1000, false),
		Labour:   f.Float("labour", "Labour rates", -99, 1000, false),
		Machine:  f.Float("machine", "Machine rates", -99, 1000, false),
		Speed:    f.Float("speed", "Speed", -99, 1000, false),
		Run:      f.Float("run", "Size of a run", 1, 1e9, false),
		Reject:   f.Float("reject", "Rejects", 0, 99.9, false),
		NewRate:  f.Get("reject") != "",
	}
	if !f.OK() {
		change = domain.Change{}
	}
	w, err := h.svc.WhatIf(id, on, later, change)
	if err != nil {
		return err
	}
	d := struct {
		domain.WhatIf
		F     *web.Form
		Later domain.Day
	}{w, f, later}
	if !f.OK() {
		return c.RenderInvalid("whatif", "What if", d)
	}
	return c.Render("whatif", "What if", d)
}

type lineForm struct {
	F       *web.Form
	Kind    string
	New     bool
	SheetID int64
	Refs    []web.Option
	Bases   []web.Option
	Basis   float64
}

var bases = []web.Option{{Value: domain.PerUnit, Label: "each good unit"}, {Value: domain.PerCase, Label: "each case"}, {Value: domain.PerRun, Label: "each run"}, {Value: domain.Once, Label: "once, shared by many units"}}

func (h *handler) lineForm(f *web.Form, kind string, sheetID int64, isNew bool) (d lineForm, err error) {
	d = lineForm{F: f, Kind: kind, New: isNew, SheetID: sheetID, Bases: bases}
	v, err := h.svc.SheetDetail(sheetID, domain.Today())
	if err != nil {
		return d, err
	}
	d.Basis = v.Sheet.Basis
	switch kind {
	case domain.KindMaterial:
		list, err := h.svc.Inputs("", "", false)
		if err != nil {
			return d, err
		}
		for _, x := range list {
			d.Refs = append(d.Refs, web.Option{Value: web.IDString(x.Input.ID), Label: x.Input.Label() + ", in " + x.Input.Unit})
		}
	case domain.KindWork:
		list, err := h.svc.Centres()
		if err != nil {
			return d, err
		}
		for _, x := range list {
			if x.Active {
				d.Refs = append(d.Refs, web.Option{Value: web.IDString(x.ID), Label: x.Label()})
			}
		}
	}
	return d, nil
}

func kindOf(v string) string {
	if v == domain.KindWork || v == domain.KindExtra {
		return v
	}
	return domain.KindMaterial
}

func (h *handler) lineNew(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	kind := kindOf(c.Query("kind"))
	d, err := h.lineForm(web.NewForm(map[string]string{"kind": kind, "people": "1", "basis": domain.PerUnit}), kind, id, true)
	if err != nil {
		return err
	}
	return c.Render("line_form", "Add a cost", d)
}

func (h *handler) lineEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	l, _, err := h.svc.Line(id)
	if err != nil {
		return err
	}
	n := web.FormatFloat
	d, err := h.lineForm(web.NewForm(map[string]string{"kind": l.Kind, "ref_id": web.IDString(l.RefID), "name": l.Name, "qty": n(l.Qty), "loss": n(l.Loss), "people": n(l.People), "setup": n(l.Setup), "per_hour": n(l.PerHour), "basis": l.Basis, "amount": n(l.Amount), "spread": n(l.Spread)}), l.Kind, l.SheetID, false)
	if err != nil {
		return err
	}
	return c.Render("line_form", "Edit a cost", d)
}

func readLine(f *web.Form, kind string) domain.Line {
	l := domain.Line{Kind: kind}
	switch kind {
	case domain.KindMaterial:
		l.RefID = f.ID("ref_id", "Input", true)
		l.Qty = f.Float("qty", "Quantity", 0, 1e9, true)
		l.Loss = f.Float("loss", "Loss", 0, 99, false)
	case domain.KindWork:
		l.RefID = f.ID("ref_id", "Work centre", true)
		l.Name = f.Text("name", "Note", 80, false)
		l.People = f.Float("people", "People", 0, 1000, false)
		l.Setup = f.Float("setup", "Setup", 0, 100_000, false)
		l.PerHour = f.Float("per_hour", "Units per hour", 0, 1e9, false)
	default:
		l.Name = f.Text("name", "Cost", 80, true)
		l.Basis = f.Choice("basis", "For", bases, true)
		l.Amount = f.Float("amount", "Amount", -1e9, 1e9, true)
		l.Spread = f.Float("spread", "Units that share it", 0, 1e12, false)
	}
	return l
}

func (h *handler) lineAdd(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	kind := kindOf(f.Get("kind"))
	l := readLine(f, kind)
	l.SheetID = id
	return h.storeLine(c, f, l, true)
}

func (h *handler) lineSave(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	old, _, err := h.svc.Line(id)
	if err != nil {
		return err
	}
	f := c.Form()
	l := readLine(f, old.Kind)
	l.ID, l.SheetID = id, old.SheetID
	return h.storeLine(c, f, l, false)
}

func (h *handler) storeLine(c *web.Ctx, f *web.Form, l domain.Line, isNew bool) error {
	if f.OK() {
		sheet, err := h.svc.SaveLine(c.Actor(), l)
		if err == nil {
			return c.Redirect(sheetPath(sheet), "ok", "Saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	d, err := h.lineForm(f, l.Kind, l.SheetID, isNew)
	if err != nil {
		return err
	}
	return c.RenderInvalid("line_form", "Cost", d)
}

func (h *handler) lineDelete(c *web.Ctx) error {
	return act(c, "Removed.", func(id int64, f *web.Form) (string, error) {
		sheet, err := h.svc.DeleteLine(c.Actor(), id)
		return sheetPath(sheet), err
	})
}
