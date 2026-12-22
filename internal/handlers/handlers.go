// Package handlers connects HTTP routes to the costing service.
package handlers

import (
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"

	"zenvosoft.com/product-costing-calculator/internal/domain"
	"zenvosoft.com/product-costing-calculator/internal/platform/auth"
	"zenvosoft.com/product-costing-calculator/internal/platform/fault"
	"zenvosoft.com/product-costing-calculator/internal/platform/web"
)

type handler struct{ svc *domain.Service }

// Register adds every route of the application.
func Register(app *web.App, svc *domain.Service) {
	h := &handler{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, h.home)
	app.Page("GET /products", auth.Viewer, h.productList)
	app.Page("GET /products.csv", auth.Viewer, h.productCSV)
	app.Page("GET /products/new", auth.Operator, h.productNew)
	app.Page("POST /products/new", auth.Operator, h.productSave)
	app.Page("GET /products/{id}", auth.Viewer, h.productShow)
	app.Page("GET /products/{id}/edit", auth.Operator, h.productEdit)
	app.Page("POST /products/{id}/edit", auth.Operator, h.productSave)
	app.Page("POST /products/{id}/offers", auth.Operator, h.offers)
	app.Page("GET /products/{id}/calculate", auth.Operator, h.sheetNew)
	app.Page("POST /products/{id}/calculate", auth.Operator, h.sheetCreate)

	app.Page("GET /sheets/{id}", auth.Viewer, h.sheetShow)
	app.Page("GET /sheets/{id}/costs.csv", auth.Viewer, h.sheetCSV)
	app.Page("GET /sheets/{id}/edit", auth.Operator, h.sheetEdit)
	app.Page("POST /sheets/{id}/edit", auth.Operator, h.sheetSave)
	app.Page("GET /sheets/{id}/what-if", auth.Viewer, h.whatIf)
	app.Page("GET /sheets/{id}/lines", auth.Operator, h.lineNew)
	app.Page("POST /sheets/{id}/lines", auth.Operator, h.lineAdd)
	app.Page("POST /sheets/{id}/standard", auth.Supervisor, h.sheetStandard)
	app.Page("POST /sheets/{id}/delete", auth.Operator, h.sheetDelete)
	app.Page("GET /lines/{id}/edit", auth.Operator, h.lineEdit)
	app.Page("POST /lines/{id}/edit", auth.Operator, h.lineSave)
	app.Page("POST /lines/{id}/delete", auth.Operator, h.lineDelete)

	app.Page("GET /drift", auth.Viewer, h.drift)
	app.Page("GET /drift.csv", auth.Viewer, h.driftCSV)

	app.Page("GET /inputs", auth.Viewer, h.inputList)
	app.Page("GET /inputs.csv", auth.Viewer, h.inputCSV)
	app.Page("GET /inputs/new", auth.Operator, h.inputNew)
	app.Page("POST /inputs/new", auth.Operator, h.inputSave)
	app.Page("GET /inputs/import", auth.Operator, h.inputImportForm)
	app.Page("POST /inputs/import", auth.Operator, h.inputImport)
	app.Page("GET /inputs/{id}", auth.Viewer, h.inputShow)
	app.Page("GET /inputs/{id}/edit", auth.Operator, h.inputEdit)
	app.Page("POST /inputs/{id}/edit", auth.Operator, h.inputSave)
	app.Page("POST /inputs/{id}/prices", auth.Operator, h.priceAdd)
	app.Page("POST /prices/{id}/delete", auth.Operator, h.priceDelete)

	app.Page("GET /centres", auth.Viewer, h.centreList)
	app.Page("GET /centres/new", auth.Supervisor, h.centreForm)
	app.Page("POST /centres/new", auth.Supervisor, h.centreSave)
	app.Page("GET /centres/{id}/edit", auth.Supervisor, h.centreForm)
	app.Page("POST /centres/{id}/edit", auth.Supervisor, h.centreSave)
	app.Page("GET /channels", auth.Viewer, h.channelList)
	app.Page("GET /channels/new", auth.Supervisor, h.channelForm)
	app.Page("POST /channels/new", auth.Supervisor, h.channelSave)
	app.Page("GET /channels/{id}/edit", auth.Supervisor, h.channelForm)
	app.Page("POST /channels/{id}/edit", auth.Supervisor, h.channelSave)
	app.Page("GET /settings", auth.Supervisor, h.settings)
	app.Page("POST /settings", auth.Supervisor, h.settingsSave)
	app.Page("POST /currencies", auth.Supervisor, h.currencySave)

	app.API("GET /api/v1/costs", auth.Viewer, h.apiCosts)
	app.API("GET /api/v1/cost", auth.Viewer, h.apiCost)
	app.API("GET /api/v1/changes", auth.Viewer, h.apiChanges)
	app.API("POST /api/v1/inputs", auth.Operator, h.apiInputs)
}

// formFault turns the errors of a small form into one message.
func formFault(f *web.Form) error {
	msgs := make([]string, 0, len(f.Errors))
	for _, m := range f.Errors {
		msgs = append(msgs, m)
	}
	sort.Strings(msgs)
	return fault.Invalid("", "%s", strings.Join(msgs, " "))
}

func options(list []string) (out []web.Option) {
	for _, x := range list {
		out = append(out, web.Option{Value: x, Label: x})
	}
	return out
}

// round4 prints a cost for a CSV file or a form.
func round4(v float64) string { return web.FormatFloat(math.Round(v*1e4)/1e4 + 0) }

// optionalID returns the id in the path, or zero on a page for a new record.
func optionalID(c *web.Ctx) (int64, error) {
	if c.R.PathValue("id") == "" {
		return 0, nil
	}
	return c.PathID()
}

// act runs an action of a small form and goes to the page that do returns.
func act(c *web.Ctx, message string, do func(id int64, f *web.Form) (string, error)) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	to, err := do(id, c.Form())
	if err != nil {
		return err
	}
	return c.Redirect(to, "ok", message)
}

func productPath(id int64) string { return fmt.Sprintf("/products/%d", id) }
func sheetPath(id int64) string   { return fmt.Sprintf("/sheets/%d", id) }
func inputPath(id int64) string   { return fmt.Sprintf("/inputs/%d", id) }

// day reads a date from the address; an empty one means today.
func day(c *web.Ctx, name string) (domain.Day, error) {
	if c.Query(name) == "" {
		return domain.Today(), nil
	}
	f := web.NewForm(map[string]string{name: c.Query(name)})
	t := f.Date(name, "Date", true)
	if !f.OK() {
		return "", formFault(f)
	}
	return domain.DayOf(t), nil
}

func (h *handler) home(c *web.Ctx) error {
	d, err := h.svc.Home()
	if err != nil {
		return err
	}
	return c.Render("work", "Overview", d)
}

type driftPage struct {
	F        *web.Form
	Day      domain.Day
	Settings domain.Settings
	List     []domain.Drift
	Rows     []domain.Drift
	Pager    web.Pager
}

func (h *handler) loadDrift(c *web.Ctx) (d driftPage, err error) {
	if d.Day, err = day(c, "day"); err != nil {
		return d, err
	}
	d.F = web.NewForm(map[string]string{"day": string(d.Day)})
	d.List, d.Settings, err = h.svc.Drifts(d.Day)
	return d, err
}

func (h *handler) drift(c *web.Ctx) error {
	d, err := h.loadDrift(c)
	if err != nil {
		return err
	}
	d.Rows, d.Pager = web.Paginate(c, d.List, 50)
	return c.Render("drift", "Cost changes", d)
}

func (h *handler) driftCSV(c *web.Ctx) error {
	d, err := h.loadDrift(c)
	if err != nil {
		return err
	}
	var rows [][]string
	for _, x := range d.List {
		channel, margin := "", ""
		if x.Priced {
			channel, margin = x.Worst.Channel.Name, round4(x.Worst.Margin.Percent)
		}
		rows = append(rows, []string{x.Product.Code, x.Product.Name, string(x.Sheet.PriceDay), round4(x.Sheet.Frozen.Unit), string(d.Day), round4(x.Now.Unit), round4(x.Percent), x.Cause, round4(x.By), channel, margin})
	}
	return c.CSV("cost-changes.csv", []string{"product", "name", "standard set", "standard cost", "date", "cost on date", "change %", "largest cause", "by per unit", "weakest channel", "margin %"}, rows)
}

func (h *handler) settings(c *web.Ctx) error {
	x, _, err := h.svc.Settings()
	if err != nil {
		return err
	}
	return h.settingsPage(c, web.NewForm(map[string]string{"currency": x.Currency, "overhead": round4(x.Overhead), "drift": round4(x.Drift)}))
}

func (h *handler) settingsPage(c *web.Ctx, f *web.Form) error {
	x, list, err := h.svc.Settings()
	if err != nil {
		return err
	}
	d := struct {
		F, C     *web.Form
		Settings domain.Settings
		List     []domain.Currency
	}{f, web.NewForm(nil), x, list}
	if !f.OK() {
		return c.RenderInvalid("settings", "Settings", d)
	}
	return c.Render("settings", "Settings", d)
}

func (h *handler) settingsSave(c *web.Ctx) error {
	f := c.Form()
	x := domain.Settings{Currency: f.Text("currency", "Currency", 3, true), Overhead: f.Float("overhead", "Overhead", 0, 1000, false), Drift: f.Float("drift", "Attention", 0, 100, true)}
	if f.OK() {
		err := h.svc.SaveSettings(c.Actor(), x)
		if err == nil {
			return c.Redirect("/settings", "ok", "Settings saved.")
		}
		if !f.Absorb(err) {
			return err
		}
	}
	return h.settingsPage(c, f)
}

func (h *handler) currencySave(c *web.Ctx) error {
	f := c.Form()
	code, rate := f.Text("code", "Currency", 3, true), f.Float("rate", "Rate", 0.000001, 1_000_000, true)
	if !f.OK() {
		return formFault(f)
	}
	if err := h.svc.SaveCurrency(c.Actor(), code, rate); err != nil {
		return err
	}
	return c.Redirect("/settings", "ok", "Rate saved. See under Cost changes what it does to your products.")
}

// upload returns the CSV from the file field, or from the text field when no
// file was chosen.
func upload(c *web.Ctx, f *web.Form) ([]byte, error) {
	if text := f.Get("data"); text != "" {
		return []byte(text), nil
	}
	raw, err := c.Upload("file")
	if err != nil {
		return nil, fault.Invalid("data", "Choose a file or paste the lines.")
	}
	return raw, nil
}

type apiCostRow struct {
	Product  string             `json:"product"`
	Name     string             `json:"name"`
	SetAt    string             `json:"standard_since"`
	PriceDay string             `json:"prices_of"`
	Currency string             `json:"currency"`
	Unit     float64            `json:"unit_cost"`
	Variable float64            `json:"variable_cost"`
	Run      float64            `json:"run"`
	Groups   map[string]float64 `json:"groups"`
	Items    []domain.Item      `json:"items,omitempty"`
}

func costRow(p domain.Product, x domain.Sheet, currency string, items bool) apiCostRow {
	out := apiCostRow{Product: p.Code, Name: p.Name, SetAt: string(domain.DayOf(x.SetAt)), PriceDay: string(x.PriceDay), Currency: currency, Unit: x.Frozen.Unit, Variable: x.Frozen.Variable, Run: x.Run, Groups: x.Frozen.Groups}
	if items {
		out.Items = x.Frozen.Items
	}
	return out
}

func (h *handler) apiCosts(c *web.Ctx) error {
	list, _, _, err := h.svc.Products("", c.Query("category"), false)
	if err != nil {
		return err
	}
	x, _, err := h.svc.Settings()
	if err != nil {
		return err
	}
	out := []apiCostRow{}
	for _, r := range list {
		if r.Sheet.ID != 0 {
			out = append(out, costRow(r.Product, r.Sheet, x.Currency, false))
		}
	}
	return c.JSON(http.StatusOK, out)
}

func (h *handler) apiCost(c *web.Ctx) error {
	list, _, _, err := h.svc.Products("", "", true)
	if err != nil {
		return err
	}
	x, _, err := h.svc.Settings()
	if err != nil {
		return err
	}
	for _, r := range list {
		if strings.EqualFold(r.Product.Code, c.Query("product")) {
			if r.Sheet.ID == 0 {
				return fault.Invalid("product", "%s has no standard cost.", r.Product.Code)
			}
			return c.JSON(http.StatusOK, costRow(r.Product, r.Sheet, x.Currency, true))
		}
	}
	return fault.Invalid("product", "There is no product “%s”.", c.Query("product"))
}

func (h *handler) apiChanges(c *web.Ctx) error {
	on, err := day(c, "date")
	if err != nil {
		return err
	}
	list, _, err := h.svc.Drifts(on)
	if err != nil {
		return err
	}
	type row struct {
		Product  string  `json:"product"`
		Standard float64 `json:"standard_cost"`
		Now      float64 `json:"cost_on_date"`
		Percent  float64 `json:"change_percent"`
		Cause    string  `json:"largest_cause,omitempty"`
		By       float64 `json:"largest_cause_per_unit"`
	}
	out := []row{}
	for _, d := range list {
		out = append(out, row{d.Product.Code, d.Sheet.Frozen.Unit, d.Now.Unit, d.Percent, d.Cause, d.By})
	}
	return c.JSON(http.StatusOK, out)
}

// apiInputs takes the same CSV as the import page.
func (h *handler) apiInputs(c *web.Ctx) error {
	raw, err := io.ReadAll(c.R.Body)
	if err != nil {
		return err
	}
	n, err := h.svc.ImportInputs(c.Actor(), raw)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, map[string]int{"lines": n})
}
