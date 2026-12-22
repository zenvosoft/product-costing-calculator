# Product Costing Calculator

Works out what one unit of a product costs and what each sales channel leaves of its price. For makers of food, cosmetics, household and other consumer goods, with their own production or a contract manufacturer.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by unit tests with results worked out by hand, and by an automated run
through its pages, forms, file import and API with test data. It has not been used in production: compare it with one of your own calculations first.

## Features

- **Calculation per product**: materials with loss, operations with setup and speed, overhead, fees per unit, case or run, and one-time costs such as a mould or a design.
- **Fixed and variable cost** separated, and the cost of a unit for other sizes of a run.
- **Inputs with price history**: buying price for any quantity, foreign currency, duty and freight. Future prices can be entered as soon as they are known.
- **Standard cost**: a controller freezes a calculation with the prices of the day. Older standards stay readable.
- **Cost changes**: every standard against the prices of any day, with the largest cause and the weakest channel.
- **Margin by channel**: price, tax, discount, rebate and selling cost, with profit, margin, mark-up, break-even run and the price that reaches the target margin.
- **What if**: other buying prices, exchange rates, wages, speed, rejects or size of the run, without storing anything.
- **Where used**: which products an input is in, its share, and what a 10% rise does.
- **CSV import** of inputs and prices, CSV export of all tables, and a JSON API.

## How it works

1. A controller sets the currency, the overhead rate, foreign currencies, work centres and sales channels.
2. An editor adds or imports inputs with their prices, then the products.
3. The editor makes a calculation for a run of a certain size and adds its costs.
4. A controller sets the calculation as the standard cost.
5. When prices change, the overview shows which standards no longer fit. The editor copies the calculation to a new draft, and the controller sets the next standard.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later and nothing else.

    go run .

Open http://127.0.0.1:8143 and enter the setup code printed in the terminal.

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8143` | listen address |
| `DATA_DIR` | `data` | data folder; one running copy per folder |
| `TLS_CERT`, `TLS_KEY` | – | serve HTTPS |
| `COOKIE_SECURE` | – | set to `true` behind an HTTPS proxy |

## Import file

The first line names the columns, separated by commas or semicolons. Numbers use a decimal point.

    code,name,kind,unit,supplier,price,per,currency,duty,freight,from
    BASE,Lotion base,Raw material,kg,Overseas Ltd,80,25,USD,5,0.10,2027-01-01

This means 80 USD for 25 kg, 5% duty, and 0.10 freight per kg in the company currency, from 1 January 2027.

## Rules and formulas

| Number | Formula |
|---|---|
| Good units | started units × (1 − rejects) |
| Price at your door | price ÷ quantity × exchange rate × (1 + duty) + freight |
| Material | quantity ÷ basis × started units ÷ (1 − loss) × price at your door |
| Hours of an operation | setup minutes ÷ 60 + started units ÷ units per hour |
| Labour, machine | hours × people × labour rate, hours × machine rate |
| Overhead | (labour + machine) × overhead rate |
| Other costs | amount × good units, amount × good units ÷ units in a case, or amount once for a run |
| One-time costs | amount ÷ units that share it × good units |
| Cost of a unit | sum of the run ÷ good units |
| Net | price ÷ (1 + tax) × (1 − discount) × (1 − rebate) |
| Profit | net − selling cost − cost of a unit |
| Margin, mark-up | profit ÷ net, profit ÷ cost of a unit |
| Contribution | net − selling cost − variable cost of a unit |
| Break-even run | fixed costs of a run ÷ contribution, rounded up to whole units |
| Pay back | one-time costs ÷ (contribution − fixed costs of a run ÷ good units), rounded up |
| Price for the target | (cost + selling cost) ÷ (1 − target) ÷ (1 − discount) ÷ (1 − rebate) × (1 + tax) |

- Fixed costs of a run are the setup time with its overhead, and costs entered for each run.
- The variable cost does not contain setup, run costs or one-time costs.
- Input prices have dates. Rates of work centres, exchange rates and overhead do not: a comparison uses their values of today.
- A standard keeps its result and all its lines. Nothing changes it later.
- Results are not rounded inside. The pages show four decimals for a unit and two for a run.

### Example

10,000 bottles started, 2% rejects. 50 kg of a base for 1,000 bottles with 5% loss at 3.124 per kg, bottles at 0.12, a line with two people at 25 and a machine at 40 per hour, 60 minutes of setup and 2,000 bottles per hour, 20% overhead, a fee of 0.05 per bottle, a case for 12 bottles at 0.60, a test for 200, and a mould for 5,000 shared by 50,000 bottles: the run costs 5,652.21, a good bottle 0.5768, of which 0.4453 is variable. This example is a unit test.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Overview | `/dashboard` | Reader |
| Products | `/products` | Reader |
| Cost changes | `/drift` | Reader |
| Inputs and prices | `/inputs` | Reader |
| Work centres | `/centres` | Reader |
| Sales channels | `/channels` | Reader |
| Settings | `/settings` | Controller |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
|---|---|
| Reader | see all costs, margins and comparisons, and ask what-if questions |
| Cost editor | also products, inputs, prices, sales prices, import and draft calculations |
| Controller | also standard costs, work centres, sales channels, currencies and settings |
| Administrator | also users, API tokens, audit trail, backup |

Every user sees all costs. Give an account only to people who may see them.

## API

Create a token under API tokens. A reader token is enough for reading.

    TOKEN=...
    BASE=http://127.0.0.1:8143/api/v1

    # standard cost of all products, for example for a price list or an ERP
    curl $BASE/costs -H "Authorization: Bearer $TOKEN"

    # one product with all cost lines
    curl "$BASE/cost?product=LOT-250" -H "Authorization: Bearer $TOKEN"

    # standards against the prices of a day
    curl "$BASE/changes?date=2027-03-01" -H "Authorization: Bearer $TOKEN"

    # inputs and prices as CSV (editor token)
    curl $BASE/inputs -H "Authorization: Bearer $TOKEN" --data-binary @inputs.csv

An error has the status 422 and a sentence in `error`.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| GET | `/api/v1/costs` | Reader |
| GET | `/api/v1/cost` | Reader |
| GET | `/api/v1/changes` | Reader |
| POST | `/api/v1/inputs` | Cost editor |
<!-- /endpoints -->

## Limits

- Costing before production. There are no work orders, stock values, actual hours or bookings, and no link to an accounting system.
- One level: a semi-finished product is entered as an input with its own price, not calculated from its own recipe.
- Partly filled cases are not rounded up, and the size of a supplier's order does not change a price.
- By-products and joint products are not split. A credit can be entered as a negative other cost.
- Duty, tax and exchange rates are typed in and are not checked. Ask your customs or tax adviser for the right ones.
- The person who sets a standard may be the one who made the draft, if a controller did both. The history shows it.
- No email.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
