# TODO

Running list of requested work. Requests that come in while another task is in progress are added here.

## In progress

## To do
- Income is shown double in stats: some transfers between own accounts are counted as income.
- Not ported yet from Clever Budget: places (OSM), importing the phone app's data, renaming products on receipts.
- Get the CEIDG key (Ustawienia → Rejestry firm → Jak zdobyć klucz CEIDG) and paste it in.
- Publish the first places-pl.tsv.gz: push, then run the Places action once (until then the map has no data).
- Try the shop logins for real: Lidl Plus, Moja Biedronka and Kaufland (the reply comes back through their apps'
  addresses), E.Leclerc and Allegro.

## Done
- The icon: a gold coin dropping into the piggy bank's slot.
- Claude through Claude Code (the user's subscription) when installed, an API key otherwise. Businesses looked up in
  the VAT white list, KRS and CEIDG (free key; settings explain how to get it), their PKD code giving the category.
- Businesses are recognised by themselves before sort-out: name and town from the payment, OpenStreetMap's businesses
  (downloaded monthly, searched offline), and Claude with web search, which may make a new category.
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
