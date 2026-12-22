package domain

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"zenvosoft.com/product-costing-calculator/internal/platform/audit"
	"zenvosoft.com/product-costing-calculator/internal/platform/fault"
	"zenvosoft.com/product-costing-calculator/internal/platform/store"
)

// Service holds the tables and the rules.
type Service struct {
	db         *store.DB
	log        *audit.Log
	settings   *store.Table[Settings, *Settings]
	currencies *store.Table[Currency, *Currency]
	inputs     *store.Table[Input, *Input]
	prices     *store.Table[Price, *Price]
	centres    *store.Table[Centre, *Centre]
	channels   *store.Table[Channel, *Channel]
	products   *store.Table[Product, *Product]
	offers     *store.Table[Offer, *Offer]
	sheets     *store.Table[Sheet, *Sheet]
	lines      *store.Table[Line, *Line]
}

// New registers the tables. Call it before the application runs.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, log: log,
		settings:   store.NewTable[Settings](db, "settings"),
		currencies: store.NewTable[Currency](db, "currencies"),
		inputs:     store.NewTable[Input](db, "inputs"),
		prices:     store.NewTable[Price](db, "prices"),
		centres:    store.NewTable[Centre](db, "centres"),
		channels:   store.NewTable[Channel](db, "channels"),
		products:   store.NewTable[Product](db, "products"),
		offers:     store.NewTable[Offer](db, "offers"),
		sheets:     store.NewTable[Sheet](db, "sheets"),
		lines:      store.NewTable[Line](db, "lines"),
	}
}

func (s *Service) config(tx *store.Tx) Settings {
	if x, ok := s.settings.First(tx, nil); ok {
		return x
	}
	return Settings{Currency: "EUR", Drift: 3}
}

// put adds a record without an ID and replaces one with an ID.
func put[T any, P store.Row[T]](s *Service, tx *store.Tx, table *store.Table[T, P], v *T, actor, entity, detail string) error {
	m, action := P(v).GetMeta(), "created"
	if m.ID == 0 {
		if err := table.Insert(tx, v); err != nil {
			return err
		}
	} else {
		old, err := table.Get(tx, m.ID)
		if err != nil {
			return err
		}
		*m, action = *P(&old).GetMeta(), "changed"
		if err := table.Update(tx, v); err != nil {
			return err
		}
	}
	return s.log.Add(tx, actor, action, entity, P(v).GetMeta().ID, detail)
}

func currencyCode(v string) (string, error) {
	v = strings.ToUpper(strings.TrimSpace(v))
	if len(v) != 3 || strings.Trim(v, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		return "", fault.Invalid("currency", "Use the three letters of the currency, such as EUR.")
	}
	return v, nil
}

// Settings returns the settings and the foreign currencies.
func (s *Service) Settings() (x Settings, list []Currency, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		x, list = s.config(tx), s.currencies.List(tx, nil)
		return nil
	})
	sort.Slice(list, func(i, j int) bool { return list[i].Code < list[j].Code })
	return x, list, err
}

// SaveSettings changes the settings. The company currency is fixed once there
// are amounts in it.
func (s *Service) SaveSettings(actor string, x Settings) error {
	var err error
	if x.Currency, err = currencyCode(x.Currency); err != nil {
		return err
	}
	return s.db.Update(func(tx *store.Tx) error {
		old := s.config(tx)
		if x.Currency != old.Currency {
			if s.prices.Count(tx, nil)+s.centres.Count(tx, nil)+s.offers.Count(tx, nil) > 0 {
				return fault.Invalid("currency", "There are already amounts in %s. They would keep their number and get another meaning.", old.Currency)
			}
			if _, dup := s.currencies.First(tx, func(c Currency) bool { return c.Code == x.Currency }); dup {
				return fault.Invalid("currency", "%s is in the list of foreign currencies.", x.Currency)
			}
		}
		x.Meta = old.Meta
		return put(s, tx, s.settings, &x, actor, "settings", fmt.Sprintf("%s, overhead %s%%, attention from %s%%", x.Currency, short(x.Overhead), short(x.Drift)))
	})
}

// SaveCurrency adds a currency or changes its rate. Drafts and the comparison
// with today use the new rate at once; standards keep theirs.
func (s *Service) SaveCurrency(actor, code string, rate float64) error {
	code, err := currencyCode(code)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *store.Tx) error {
		if code == s.config(tx).Currency {
			return fault.Invalid("currency", "%s is the company currency. Its rate is always 1.", code)
		}
		x, _ := s.currencies.First(tx, func(c Currency) bool { return c.Code == code })
		before := x.Rate
		x.Code, x.Rate = code, rate
		return put(s, tx, s.currencies, &x, actor, "currency", fmt.Sprintf("1 %s = %s (before: %s)", code, short(rate), short(before)))
	})
}

// SaveInput adds or changes an input.
func (s *Service) SaveInput(actor string, x Input) (int64, error) {
	x.Code = strings.ToUpper(x.Code)
	err := s.db.Update(func(tx *store.Tx) error { return s.putInput(tx, actor, &x) })
	return x.ID, err
}

func (s *Service) putInput(tx *store.Tx, actor string, x *Input) error {
	if _, dup := s.inputs.First(tx, func(o Input) bool { return o.ID != x.ID && same(o.Code, x.Code) }); dup {
		return fault.Invalid("code", "The code %s is already used.", x.Code)
	}
	if x.ID != 0 {
		old, err := s.inputs.Get(tx, x.ID)
		if err != nil {
			return err
		}
		if old.Unit != x.Unit && (s.prices.Count(tx, func(p Price) bool { return p.InputID == x.ID }) > 0 || s.lines.Count(tx, func(l Line) bool { return l.Kind == KindMaterial && l.RefID == x.ID }) > 0) {
			return fault.Invalid("unit", "Prices and cost sheets use this input in %s. Add a new input for another unit.", old.Unit)
		}
	}
	return put(s, tx, s.inputs, x, actor, "input", fmt.Sprintf("%s, %s, %s, active %t", x.Label(), x.Kind, x.Unit, x.Active))
}

func (s *Service) checkPrice(tx *store.Tx, p *Price) error {
	if p.Currency != "" {
		code, err := currencyCode(p.Currency)
		if err != nil {
			return err
		}
		p.Currency = code
		if code == s.config(tx).Currency {
			p.Currency = ""
		} else if _, ok := s.currencies.First(tx, func(c Currency) bool { return c.Code == code }); !ok {
			return fault.Invalid("currency", "Add the currency %s with its rate under Settings first.", code)
		}
	}
	if p.Amount < 0 || p.Per <= 0 || p.Duty < 0 || p.Freight < 0 {
		return fault.Invalid("amount", "Price, duty and freight cannot be negative, and the quantity must be more than zero.")
	}
	return nil
}

func (s *Service) putPrice(tx *store.Tx, actor string, p Price) error {
	if err := s.checkPrice(tx, &p); err != nil {
		return err
	}
	if old, ok := s.prices.First(tx, func(x Price) bool { return x.InputID == p.InputID && x.From == p.From }); ok {
		p.Meta = old.Meta
		if err := s.prices.Update(tx, &p); err != nil {
			return err
		}
	} else if err := s.prices.Insert(tx, &p); err != nil {
		return err
	}
	return s.log.Add(tx, actor, "price set", "input", p.InputID, fmt.Sprintf("from %s: %s %s for %s, duty %s%%, freight %s. %s", p.From, short(p.Amount), p.Currency, short(p.Per), short(p.Duty), short(p.Freight), p.Note))
}

// SetPrice stores the price of an input from a day on. A price with the same
// first day is replaced.
func (s *Service) SetPrice(actor string, p Price) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.inputs.Get(tx, p.InputID); err != nil {
			return err
		}
		return s.putPrice(tx, actor, p)
	})
}

// DeletePrice removes a price entered by mistake. Standards do not change.
func (s *Service) DeletePrice(actor string, id int64) (inputID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		p, err := s.prices.Get(tx, id)
		if err != nil {
			return err
		}
		inputID = p.InputID
		if err := s.prices.Delete(tx, id); err != nil {
			return err
		}
		return s.log.Add(tx, actor, "price removed", "input", inputID, fmt.Sprintf("from %s: %s for %s", p.From, short(p.Amount), short(p.Per)))
	})
	return inputID, err
}

// InputColumns are the columns of the import. code is needed; a new input also
// needs name and unit; a price needs price and from.
var InputColumns = []string{"code", "name", "kind", "unit", "supplier", "price", "per", "currency", "duty", "freight", "from"}

// ImportInputs adds and changes inputs and their prices: all lines or none.
func (s *Service) ImportInputs(actor string, raw []byte) (n int, err error) {
	text := strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(string(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))))
	first, _, _ := strings.Cut(text, "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.TrimLeadingSpace = true
	if strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	}
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return 0, fault.Invalid("data", "The file cannot be read: %v.", err)
	}
	if len(rows) < 2 {
		return 0, fault.Invalid("data", "The file needs a line with the column names and at least one line below it.")
	}
	at := map[string]int{}
	for i, x := range rows[0] {
		x = strings.ToLower(strings.TrimSpace(x))
		if !strings.Contains(","+strings.Join(InputColumns, ",")+",", ","+x+",") || x == "" {
			return 0, fault.Invalid("data", "The column “%s” is not known. Possible: %s.", x, strings.Join(InputColumns, ", "))
		}
		at[x] = i
	}
	if _, ok := at["code"]; !ok {
		return 0, fault.Invalid("data", "The column “code” is missing in the first line.")
	}
	err = s.db.Update(func(tx *store.Tx) error {
		n = 0
		var bad []string
		for i, row := range rows[1:] {
			get := func(name string) string {
				if k, ok := at[name]; ok && k < len(row) {
					return strings.TrimSpace(row[k])
				}
				return ""
			}
			if err := s.importRow(tx, actor, get); err != nil {
				if _, ok := fault.As(err); !ok {
					return err
				}
				bad = append(bad, fmt.Sprintf("Line %d: %v", i+2, err))
				continue
			}
			n++
		}
		if len(bad) > 8 {
			bad = append(bad[:8], fmt.Sprintf("And %d more.", len(bad)-8))
		}
		if len(bad) > 0 {
			return fault.Invalid("data", "Nothing was imported. %s", strings.Join(bad, " "))
		}
		return nil
	})
	return n, err
}

func (s *Service) importRow(tx *store.Tx, actor string, get func(string) string) error {
	code := strings.ToUpper(get("code"))
	if code == "" || len(code) > 40 {
		return fault.Invalid("", "a code with up to 40 characters is needed.")
	}
	x, known := s.inputs.First(tx, func(o Input) bool { return same(o.Code, code) })
	before := x
	if !known {
		x = Input{Code: code, Kind: InputKinds[0], Active: true}
	}
	for _, f := range []struct {
		name string
		to   *string
	}{{"name", &x.Name}, {"kind", &x.Kind}, {"unit", &x.Unit}, {"supplier", &x.Supplier}} {
		if v := get(f.name); v != "" && len(v) <= 200 {
			*f.to = v
		}
	}
	kind, unit := pick(InputKinds, x.Kind), pick(Units, x.Unit)
	if x.Name == "" || kind == "" || unit == "" {
		return fault.Invalid("", "%s needs a name, a kind (%s) and a unit (%s).", code, strings.Join(InputKinds, ", "), strings.Join(Units, ", "))
	}
	x.Kind, x.Unit = kind, unit
	if x != before {
		if err := s.putInput(tx, actor, &x); err != nil {
			return err
		}
	}
	if get("price") == "" {
		return nil
	}
	p := Price{InputID: x.ID, Per: 1, Currency: get("currency"), From: Day(get("from")), Note: "import"}
	if t, err := time.Parse(time.DateOnly, string(p.From)); err != nil || t.Year() < 2000 || t.Year() > 2100 {
		return fault.Invalid("", "%s needs the first day of the price in the column from, such as 2027-01-31.", code)
	}
	for _, f := range []struct {
		name string
		to   *float64
	}{{"price", &p.Amount}, {"per", &p.Per}, {"duty", &p.Duty}, {"freight", &p.Freight}} {
		if v := get(f.name); v != "" {
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || math.IsNaN(n) || math.Abs(n) > 1e9 {
				return fault.Invalid("", "%s: “%s” is not a number. Use a decimal point.", f.name, v)
			}
			*f.to = n
		}
	}
	return s.putPrice(tx, actor, p)
}

func pick(list []string, v string) string {
	for _, x := range list {
		if same(x, v) {
			return x
		}
	}
	return ""
}

// InputRow is an input with its price today.
type InputRow struct {
	Input  Input
	Price  Price
	Has    bool
	Landed float64
	Next   Price // the next price that is already known
	Sheets int   // standards that use it
}

func (s *Service) rate(tx *store.Tx, code string) float64 {
	if code == "" {
		return 1
	}
	c, _ := s.currencies.First(tx, func(c Currency) bool { return c.Code == code })
	return c.Rate
}

func (s *Service) landed(tx *store.Tx, p Price) float64 {
	if p.Per <= 0 {
		return 0
	}
	return Material{Buy: p.Amount / p.Per, Rate: s.rate(tx, p.Currency), Duty: p.Duty, Freight: p.Freight}.Landed()
}

func (s *Service) inputRow(tx *store.Tx, x Input, day Day) InputRow {
	r := InputRow{Input: x}
	list := s.prices.List(tx, func(p Price) bool { return p.InputID == x.ID })
	if r.Price, r.Has = priceOn(list, day); r.Has {
		r.Landed = s.landed(tx, r.Price)
	}
	for _, p := range list {
		if p.From > day && (r.Next.ID == 0 || p.From < r.Next.From) {
			r.Next = p
		}
	}
	r.Sheets = s.lines.Count(tx, func(l Line) bool {
		if l.Kind != KindMaterial || l.RefID != x.ID {
			return false
		}
		sheet, err := s.sheets.Get(tx, l.SheetID)
		return err == nil && sheet.Status == Standard
	})
	return r
}

// Inputs lists inputs by code.
func (s *Service) Inputs(q, kind string, all bool) (out []InputRow, err error) {
	q = strings.ToLower(q)
	err = s.db.View(func(tx *store.Tx) error {
		for _, x := range s.inputs.List(tx, func(x Input) bool {
			return (all || x.Active) && (kind == "" || x.Kind == kind) && strings.Contains(strings.ToLower(x.Label()+" "+x.Supplier), q)
		}) {
			out = append(out, s.inputRow(tx, x, Today()))
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Input.Code < out[j].Input.Code })
	return out, err
}

// PriceView is a price with its landed cost.
type PriceView struct {
	Price
	Landed  float64
	Current bool
}

// Use is a product that needs an input.
type Use struct {
	Product Product
	Sheet   Sheet
	Unit    float64 // cost of the input in one good unit with the prices of today
	Share   float64 // % of the full cost
	Per10   float64 // change of the full cost in % when the input becomes 10 % dearer
}

// InputView is everything on the page of an input.
type InputView struct {
	InputRow
	Prices  []PriceView // newest first
	Uses    []Use
	History []audit.Entry
}

// InputDetail loads an input.
func (s *Service) InputDetail(id int64) (v InputView, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		x, err := s.inputs.Get(tx, id)
		if err != nil {
			return err
		}
		today := Today()
		v.InputRow = s.inputRow(tx, x, today)
		for _, p := range s.prices.List(tx, func(p Price) bool { return p.InputID == id }) {
			v.Prices = append(v.Prices, PriceView{Price: p, Landed: s.landed(tx, p), Current: v.Has && p.ID == v.Price.ID})
		}
		sort.Slice(v.Prices, func(i, j int) bool { return v.Prices[i].From > v.Prices[j].From })
		for _, l := range s.lines.List(tx, func(l Line) bool { return l.Kind == KindMaterial && l.RefID == id }) {
			sheet, err := s.sheets.Get(tx, l.SheetID)
			if err != nil || sheet.Status != Standard {
				continue
			}
			p, err := s.products.Get(tx, sheet.ProductID)
			if err != nil {
				return err
			}
			res := Calculate(s.recipe(tx, sheet, today))
			for _, item := range res.Items {
				if item.LineID == l.ID {
					v.Uses = append(v.Uses, Use{Product: p, Sheet: sheet, Unit: item.Unit, Share: item.Share, Per10: item.Share / 10})
				}
			}
		}
		sort.Slice(v.Uses, func(i, j int) bool { return v.Uses[i].Share > v.Uses[j].Share })
		v.History = s.log.For(tx, "input", id)
		return nil
	})
	return v, err
}

// Centres lists work centres by code.
func (s *Service) Centres() (out []Centre, err error) {
	err = s.db.View(func(tx *store.Tx) error { out = s.centres.List(tx, nil); return nil })
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, err
}

// Centre returns one work centre.
func (s *Service) Centre(id int64) (x Centre, err error) {
	err = s.db.View(func(tx *store.Tx) error { x, err = s.centres.Get(tx, id); return err })
	return x, err
}

// SaveCentre adds or changes a work centre.
func (s *Service) SaveCentre(actor string, x Centre) error {
	x.Code = strings.ToUpper(x.Code)
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.centres.First(tx, func(o Centre) bool { return o.ID != x.ID && same(o.Code, x.Code) }); dup {
			return fault.Invalid("code", "The code %s is already used.", x.Code)
		}
		return put(s, tx, s.centres, &x, actor, "work centre", fmt.Sprintf("%s, labour %s, machine %s, active %t", x.Label(), short(x.Labour), short(x.Machine), x.Active))
	})
}

// Channels lists sales channels by name.
func (s *Service) Channels() (out []Channel, err error) {
	err = s.db.View(func(tx *store.Tx) error { out = s.channelList(tx, false); return nil })
	return out, err
}

func (s *Service) channelList(tx *store.Tx, active bool) []Channel {
	out := s.channels.List(tx, func(c Channel) bool { return c.Active || !active })
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Channel returns one sales channel.
func (s *Service) Channel(id int64) (x Channel, err error) {
	err = s.db.View(func(tx *store.Tx) error { x, err = s.channels.Get(tx, id); return err })
	return x, err
}

// SaveChannel adds or changes a sales channel.
func (s *Service) SaveChannel(actor string, x Channel) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.channels.First(tx, func(o Channel) bool { return o.ID != x.ID && same(o.Name, x.Name) }); dup {
			return fault.Invalid("name", "There is already a channel with this name.")
		}
		return put(s, tx, s.channels, &x, actor, "channel", fmt.Sprintf("%s, tax %s%%, discount %s%%, rebate %s%%, selling cost %s, target %s%%, active %t", x.Name, short(x.Tax), short(x.Discount), short(x.Rebate), short(x.Selling), short(x.Target), x.Active))
	})
}

// SaveProduct adds or changes a product.
func (s *Service) SaveProduct(actor string, x Product) (int64, error) {
	x.Code = strings.ToUpper(x.Code)
	err := s.db.Update(func(tx *store.Tx) error {
		if _, dup := s.products.First(tx, func(o Product) bool { return o.ID != x.ID && same(o.Code, x.Code) }); dup {
			return fault.Invalid("code", "The code %s is already used.", x.Code)
		}
		return put(s, tx, s.products, &x, actor, "product", fmt.Sprintf("%s, %d units in a case, active %t", x.Label(), x.CaseUnits, x.Active))
	})
	return x.ID, err
}

// SetOffers stores the prices of a product by channel. Zero removes a price.
func (s *Service) SetOffers(actor string, productID int64, prices map[int64]float64) error {
	return s.db.Update(func(tx *store.Tx) error {
		if _, err := s.products.Get(tx, productID); err != nil {
			return err
		}
		var done []string
		for _, ch := range s.channelList(tx, true) {
			price, sent := prices[ch.ID]
			if !sent {
				continue
			}
			old, has := s.offers.First(tx, func(o Offer) bool { return o.ProductID == productID && o.ChannelID == ch.ID })
			var err error
			switch {
			case has && price == old.Price, !has && price == 0:
				continue
			case price == 0:
				err = s.offers.Delete(tx, old.ID)
			case has:
				old.Price = price
				err = s.offers.Update(tx, &old)
			default:
				err = s.offers.Insert(tx, &Offer{ProductID: productID, ChannelID: ch.ID, Price: price})
			}
			if err != nil {
				return err
			}
			done = append(done, ch.Name+" "+short(price))
		}
		if len(done) == 0 {
			return nil
		}
		return s.log.Add(tx, actor, "sales prices set", "product", productID, strings.Join(done, ", "))
	})
}
