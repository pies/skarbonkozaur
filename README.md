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
- **Płatności**: every payment, with search and filters. A payment's page changes its category (also for every
  payment to that payee), the payee's real name, a note and who paid.
- **Cykliczne**: subscriptions and bills, with their monthly and yearly cost.
- **Do posortowania**: payees the app isn't sure of, one at a time. Skip one for now, or put it aside for good.
- **Banki**: Enable Banking setup, connecting banks, account names and CSV import.

Ctrl+R fetches from the banks now. While the window is open, the app also fetches at 6, 11, 16 and 21.

From the command line:

    skarbonkozaur fetch              # fetch from the banks and exit (for a timer)
    skarbonkozaur import file.csv    # import a statement and exit
