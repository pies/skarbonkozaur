# Skarbonkozaur

Where the household's money goes. Skarbonkozaur fetches payments from Polish banks (through
[Enable Banking](https://enablebanking.com)) or from CSV statements (mBank, PKO BP), sorts them into categories, finds
the recurring ones and adds up every month against your budgets. Everything stays on this computer: the payments in
SQLite in `~/.local/share/skarbonkozaur`, the bank key in the GNOME keyring.

It is the desktop successor of Clever Budget, written in Go with GTK 4 and libadwaita.

## Install

    ./install.sh

The first build compiles the GTK bindings, which takes several minutes.

## Use

- **Miesiąc**: the month's spending, income, budgets left and what is still to pay, with the last 12 months.
- **Analiza**: spending over a day, month or year, by category, seller or account. Click a bar to go into that month
  or day, and a row to see its payments. Save a setup as a named view.
- **Płatności**: every payment, with search and filters. A payment's page changes its category (also for every
  payment to that payee), the payee's real name, a note and who paid.
- **Cykliczne**: subscriptions and bills, with their monthly and yearly cost.
- **Do posortowania**: payees the app isn't sure of, one at a time. Skip one for now, or put it aside for good.
- **Paragony**: receipts from shop apps (Lidl Plus, Moja Biedronka, Kaufland, E.Leclerc, Allegro), from purchase
  e-mails (IMAP), and from photos or screenshots (read with Tesseract). Each line goes in its category, and the receipt
  splits its payment across them. "Sklepy i poczta" connects the shops and the mailbox.
- **Banki**: Enable Banking setup, connecting banks, account names and CSV import.

Ctrl+R fetches everything now: banks, shops and mail. When the app starts and the last fetch was more than a day ago,
it fetches by itself.

Photos need `tesseract` with Polish (`sudo apt install tesseract-ocr-pol`). Shop logins come back to the shop apps'
own addresses (`com.lidlplus.app://`), which `install.sh` points at the app. E.Leclerc's server only lets in its own
app: put its client certificate as `leclerc.pem`, and the server's certificates as `leclerc-pins.pem`, in
`~/.local/share/skarbonkozaur`. Allegro has no login for apps: sign in on allegro.pl in Firefox, and the app reads
the session from there.

With a Claude API key (Ustawienia → Claude), Claude says what unknown products on receipts and unknown payees are,
and picks their categories, and names bank accounts. It is asked after each fetch, about new things only, or from
"Zapytaj Claude'a" on a payee in Do posortowania. Only names are sent: no amounts, dates, account numbers or transfer
titles.

From the command line:

    skarbonkozaur fetch              # fetch from the banks, shops and mail, and exit
    skarbonkozaur receipt photo.jpg  # read a receipt from a photo and exit
    skarbonkozaur import file.csv    # import a statement and exit
