// Command product-costing-calculator works out what a unit of a product costs
// and what each sales channel leaves of its price.
package main

import (
	"log"

	"zenvosoft.com/product-costing-calculator/internal/domain"
	"zenvosoft.com/product-costing-calculator/internal/handlers"
	"zenvosoft.com/product-costing-calculator/internal/platform/auth"
	"zenvosoft.com/product-costing-calculator/internal/platform/web"
	"zenvosoft.com/product-costing-calculator/ui"
)

func main() {
	app, err := web.New(web.Config{
		Name:    "Product Costing Calculator",
		Tagline: "Cost of a unit and margin in every channel",
		Accent:  "#9a3412",
		Port:    8143,
		RoleNames: map[string]string{
			auth.Viewer:     "Reader",
			auth.Operator:   "Cost editor",
			auth.Supervisor: "Controller",
		},
		Nav: []web.NavItem{
			{Label: "Overview", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Products", Path: "/products", Role: auth.Viewer},
			{Label: "Cost changes", Path: "/drift", Role: auth.Viewer},
			{Label: "Inputs and prices", Path: "/inputs", Role: auth.Viewer},
			{Label: "Work centres", Path: "/centres", Role: auth.Viewer},
			{Label: "Sales channels", Path: "/channels", Role: auth.Viewer},
			{Label: "Settings", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		log.Fatal(err)
	}
	svc := domain.New(app.DB, app.Audit)
	handlers.Register(app, svc)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
