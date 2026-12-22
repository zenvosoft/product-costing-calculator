package handlers

import (
	"fmt"

	"zenvosoft.com/product-costing-calculator/internal/domain"
	"zenvosoft.com/product-costing-calculator/internal/platform/store"
	"zenvosoft.com/product-costing-calculator/internal/platform/web"
)

func (h *handler) inputList(c *web.Ctx) error {
	list, err := h.svc.Inputs(c.Query("q"), c.Query("kind"), c.Query("all") == "on")
	if err != nil {
		return err
	}
	x, _, err := h.svc.Settings()
	if err != nil {
		return err
	}
	rows, pager := web.Paginate(c, list, 50)
	return c.Render("inputs", "Inputs and prices", struct {
		F        *web.Form
		Kinds    []web.Option
		Rows     []domain.InputRow
		Pager    web.Pager
		Currency string
	}{web.NewForm(map[string]string{"q": c.Query("q"), "kind": c.Query("kind"), "all": c.Query("all")}), options(domain.InputKinds), rows, pager, x.Currency})
}

func (h *handler) inputCSV(c *web.Ctx) error {
	list, err := h.svc.Inputs("", "", false)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, r := range list {
		row := []string{r.Input.Code, r.Input.Name, r.Input.Kind, r.Input.Unit, r.Input.Supplier, "", "", "", "", "", ""}
		if p := r.Price; r.Has {
			row = append(row[:5], round4(p.Amount), round4(p.Per), p.Currency, round4(p.Duty), round4(p.Freight), string(p.From))
		}
		rows = append(rows, row)
	}
	return c.CSV("inputs.csv", domain.InputColumns, rows)
}

type inputForm struct {
	F            *web.Form
	ID           int64
	Kinds, Units []web.Option
}

func newInputForm(f *web.Form, id int64) inputForm {
	return inputForm{f, id, options(domain.InputKinds), options(domain.Units)}
}

func (h *handler) inputNew(c *web.Ctx) error {
	return c.Render("input_form", "New input", newInputForm(web.NewForm(map[string]string{"active": "on"}), 0))
}

func (h *handler) inputEdit(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.InputDetail(id)
	if err != nil {
		return err
	}
	x := v.Input
	return c.Render("input_form", "Edit input", newInputForm(web.NewForm(map[string]string{"code": x.Code, "name": x.Name, "kind": x.Kind, "unit": x.Unit, "supplier": x.Supplier, "active": web.Checked(x.Active)}), id))
}

func (h *handler) inputSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	x := domain.Input{
		Meta:     store.Meta{ID: id},
		Code:     f.Text("code", "Code", 40, true),
		Name:     f.Text("name", "Name", 120, true),
		Kind:     f.Choice("kind", "Kind", options(domain.InputKinds), true),
		Unit:     f.Choice("unit", "Unit", options(domain.Units), true),
		Supplier: f.Text("supplier", "Supplier", 100, false),
		Active:   f.Bool("active"),
	}
	if f.OK() {
		saved, err := h.svc.SaveInput(c.Actor(), x)
		if err == nil {
			return c.Redirect(inputPath(saved), "ok", "Input saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("input_form", "Input", newInputForm(f, id))
}

func (h *handler) inputImportForm(c *web.Ctx) error {
	return c.Render("input_import", "Import inputs", web.NewForm(nil))
}

func (h *handler) inputImport(c *web.Ctx) error {
	f := c.Form()
	raw, err := upload(c, f)
	if err == nil {
		n := 0
		if n, err = h.svc.ImportInputs(c.Actor(), raw); err == nil {
			return c.Redirect("/inputs", "ok", fmt.Sprintf("Lines imported: %d.", n))
		}
	}
	if !f.Absorb(err) {
		return err
	}
	return c.RenderInvalid("input_import", "Import inputs", f)
}

func (h *handler) inputShow(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := h.svc.InputDetail(id)
	if err != nil {
		return err
	}
	x, list, err := h.svc.Settings()
	if err != nil {
		return err
	}
	foreign := []web.Option{}
	for _, cur := range list {
		foreign = append(foreign, web.Option{Value: cur.Code, Label: cur.Code})
	}
	f := web.NewForm(map[string]string{"from": string(domain.Today()), "per": "1"})
	if v.Has {
		f = web.NewForm(map[string]string{"from": string(domain.Today()), "per": round4(v.Price.Per), "currency": v.Price.Currency, "duty": round4(v.Price.Duty), "freight": round4(v.Price.Freight)})
	}
	return c.Render("input", v.Input.Label(), struct {
		domain.InputView
		F          *web.Form
		Currencies []web.Option
		Currency   string
	}{v, f, foreign, x.Currency})
}

func (h *handler) priceAdd(c *web.Ctx) error {
	return act(c, "Price saved.", func(id int64, f *web.Form) (string, error) {
		p := domain.Price{
			InputID:  id,
			From:     domain.DayOf(f.Date("from", "First day", true)),
			Amount:   f.Float("amount", "Price", 0, 1e9, true),
			Per:      f.Float("per", "Quantity", 0.000001, 1e9, true),
			Currency: f.Text("currency", "Currency", 3, false),
			Duty:     f.Float("duty", "Duty", 0, 1000, false),
			Freight:  f.Float("freight", "Freight", 0, 1e9, false),
			Note:     f.Text("note", "Note", 200, false),
		}
		if !f.OK() {
			return "", formFault(f)
		}
		return inputPath(id), h.svc.SetPrice(c.Actor(), p)
	})
}

func (h *handler) priceDelete(c *web.Ctx) error {
	return act(c, "Price removed.", func(id int64, f *web.Form) (string, error) {
		input, err := h.svc.DeletePrice(c.Actor(), id)
		return inputPath(input), err
	})
}

func (h *handler) centreList(c *web.Ctx) error {
	list, err := h.svc.Centres()
	if err != nil {
		return err
	}
	return c.Render("centres", "Work centres", list)
}

func (h *handler) centreForm(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"active": "on"})
	if id != 0 {
		x, err := h.svc.Centre(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"code": x.Code, "name": x.Name, "labour": round4(x.Labour), "machine": round4(x.Machine), "active": web.Checked(x.Active)})
	}
	return c.Render("centre_form", "Work centre", recordForm{f, id})
}

func (h *handler) centreSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	x := domain.Centre{
		Meta:    store.Meta{ID: id},
		Code:    f.Text("code", "Code", 40, true),
		Name:    f.Text("name", "Name", 120, true),
		Labour:  f.Float("labour", "Labour rate", 0, 1e6, false),
		Machine: f.Float("machine", "Machine rate", 0, 1e6, false),
		Active:  f.Bool("active"),
	}
	if f.OK() {
		err := h.svc.SaveCentre(c.Actor(), x)
		if err == nil {
			return c.Redirect("/centres", "ok", "Work centre saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("centre_form", "Work centre", recordForm{f, id})
}

func (h *handler) channelList(c *web.Ctx) error {
	list, err := h.svc.Channels()
	if err != nil {
		return err
	}
	x, _, err := h.svc.Settings()
	if err != nil {
		return err
	}
	return c.Render("channels", "Sales channels", struct {
		List     []domain.Channel
		Currency string
	}{list, x.Currency})
}

func (h *handler) channelForm(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := web.NewForm(map[string]string{"target": "30", "active": "on"})
	if id != 0 {
		x, err := h.svc.Channel(id)
		if err != nil {
			return err
		}
		f = web.NewForm(map[string]string{"name": x.Name, "tax": round4(x.Tax), "discount": round4(x.Discount), "rebate": round4(x.Rebate), "selling": round4(x.Selling), "target": round4(x.Target), "active": web.Checked(x.Active)})
	}
	return c.Render("channel_form", "Sales channel", recordForm{f, id})
}

func (h *handler) channelSave(c *web.Ctx) error {
	id, err := optionalID(c)
	if err != nil {
		return err
	}
	f := c.Form()
	x := domain.Channel{Meta: store.Meta{ID: id}, Name: f.Text("name", "Name", 60, true), Active: f.Bool("active"), Terms: domain.Terms{
		Tax:      f.Float("tax", "Tax", 0, 100, false),
		Discount: f.Float("discount", "Discount", 0, 99, false),
		Rebate:   f.Float("rebate", "Rebate", 0, 99, false),
		Selling:  f.Float("selling", "Selling cost", 0, 1e6, false),
		Target:   f.Float("target", "Target margin", 0, 95, false),
	}}
	if f.OK() {
		err := h.svc.SaveChannel(c.Actor(), x)
		if err == nil {
			return c.Redirect("/channels", "ok", "Channel saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return c.RenderInvalid("channel_form", "Sales channel", recordForm{f, id})
}
