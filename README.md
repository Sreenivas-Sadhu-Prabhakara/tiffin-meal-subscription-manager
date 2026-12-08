# Tiffin & Meal-Subscription Manager

Plans, pauses and skips with a cut-off, pro-rata bills, and a daily per-route
delivery roster for subscription meal sellers — with a self-serve pause link
for each customer. One Go binary, standard library only, data in one local
JSON file. Part of **[Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/)**,
free tools for micro and small businesses in India and the Philippines.

Explainer: <https://sreenivas-sadhu-prabhakara.github.io/tiffin-meal-subscription-manager/>

## What it does

- **Plans** — meal slots, delivery weekdays, price; paid either **monthly in
  arrears** (pro rata to plan days delivered) or as a **prepaid pack** of
  meal-days that a pause or kitchen holiday *extends* rather than refunds.
- **Pauses and skips with cut-off logic** — you set the cut-off (e.g. 20:00 the
  day before). A late request is not refused: the days already past cut-off go
  out as planned, the pause starts on the first day that can still change, and
  the requester is told so. Open-ended pauses, resume, cancel, an optional
  monthly pause cap, and an owner-only override.
- **Self-serve pause link** — a 128-bit random link per subscriber, served on
  an optional separate listener (`-self-addr`) that carries *only* the customer
  pages. Shows first name, plan, next 14 plan days and pauses; no address or bills.
- **Pro-rata invoices** — `price × tiffins × delivered ÷ plan days in the month`,
  integer paise/centavos, rounded half up once. Sequential numbering, owner's
  own tax rate, UPI pay link (IN) or e-wallet (PH), payment recording. A billed
  month is locked against pauses and edits.
- **Daily roster** — drops by route in stop order with notes, cook count per
  meal slot, and who is held back (paused / pack used up). Print or CSV.

## Who it's for

Tiffin and dabba services, home kitchens with subscribers, meal-prep kitchens
and office-lunch caterers in India and the Philippines.

## The named rules it implements

| Rule | What the tool does with it |
|---|---|
| Food Safety and Standards Act, 2006; FSS (Licensing and Registration of Food Businesses) Regulations, 2011 | Prints your FSSAI licence/registration number on every bill (FSSAI's 2021 direction to quote it on bills — check the current direction). Does not decide your tier. |
| CGST Act, 2017; Rule 46, CGST Rules, 2017 | Applies **your** GST rate (none built in). The bill says it does not claim to carry every Rule 46 tax-invoice particular. |
| NPCI UPI deep link (`upi://pay`) | Generates `pa`, `pn`, `am`, `cu`, `tn` link per bill. No bank/app contact. |
| Code on Sanitation of the Philippines (PD 856) | Prints your sanitary permit / LTO reference on statements. |
| Ease of Paying Taxes Act (RA 11976) | Statements are labelled *not a BIR-registered invoice*; VAT/percentage tax rate is yours to enter. |
| DPDP Act 2023 (IN); Data Privacy Act 2012, RA 10173 (PH) | Customer data stays in one owner-only file; the customer page shows a first name only. |

## Install and run

```sh
go build -o tiffin-meal-subscription-manager .
./tiffin-meal-subscription-manager                      # http://127.0.0.1:8080
./tiffin-meal-subscription-manager -data ~/tiffin.json -addr 127.0.0.1:8137
# customer pause links on the shop Wi-Fi (customer pages only):
./tiffin-meal-subscription-manager -self-addr 0.0.0.0:8081 -self-url http://192.168.1.20:8081

gofmt -l . && go vet ./... && go test ./...
```

Layout: `main.go` (flags, listeners), `server.go` (stdlib `net/http` JSON API +
embedded `web/`), `store.go` (one JSON file, atomic write, mode 0600),
`internal/tiffin/` (pure logic: dates, money, schedule, pauses, billing,
roster) with tests, `docs/` (this explainer on GitHub Pages).

## Scope and accuracy

What it does **not** do:

- No tax rate, threshold or fee is built in. GST/VAT/percentage-tax treatment
  of a tiffin service depends on registration and turnover — **check current
  rules** with your accountant and enter your own rate.
- Its bills are records, not GST tax invoices certified against Rule 46 and not
  BIR-registered invoices.
- No SMS/WhatsApp reminders, no payment collection or gateway, no return
  filing, no menus/inventory, no route optimisation (stop order is yours).
- A pause covers a whole day across all of a plan's meal slots; per-slot skips
  are not modelled.
- Monthly plans are billed in arrears once the month has ended (so bills count
  what was delivered); prepaid kitchens should use pack plans.
- Kitchen holidays are not charged on monthly plans and extend packs — a
  convention you may want to tell customers about.
- The cut-off is read in IST (India) or PHT (Philippines); neither observes
  daylight saving.
- The self-serve link is only as private as the channel you send it on; rotate
  it if it leaks. The owner screen should stay on loopback.

MIT licensed. Not legal or tax advice.
