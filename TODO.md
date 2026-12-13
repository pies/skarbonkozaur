# TODO

Running list of requested work. Requests that come in while another task is in progress are added here.

## In progress

## To do
- Not ported yet from Clever Budget: places (OSM), importing the phone app's data, renaming products on receipts.
- Try Claude with a real API key (ideas for products and payees, account names).
- Try the shop logins for real: Lidl Plus, Moja Biedronka and Kaufland (the reply comes back through their apps'
  addresses), E.Leclerc and Allegro.

## Done
- Claude: says what unknown products and payees are and picks categories (after each fetch, or on request in
  sort-out), and names bank accounts. Key and model in settings.
- Analiza: spending over any day, month or year, by category, seller or account, with saved views and drill-down.
- Receipts: photos and screenshots (OCR), shop apps (Lidl Plus, Moja Biedronka, Kaufland, E.Leclerc, Allegro) and
  purchase e-mails over IMAP. Lines go into grocery sections and categories, and split their payment. Fetching is on
  Ctrl+R, or at start when more than a day old; no periodic fetching.
- Banki: the accounts are grouped by bank, banks in alphabetical order, with each bank's total.
- Bank logins come back to the app by themselves (via ninozaur.com and skarbonkozaur://); browser choice; searchable bank list.
- First version: logic ported from Clever Budget; banks (Enable Banking, CSV); month, payments, recurring, sort-out,
  settings. GTK 4 + libadwaita UI in the style of Terminus and Fakturozaur, pink, with the piggy-bank icon.
- Sort out payees: an option to leave one unmatched and ignore it for good (small BLIK payments to an unknown number).
  They go to their own list ("Odłożone na zawsze") with "Przywróć", and never come back in the sort-out card.
