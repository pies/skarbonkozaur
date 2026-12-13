package ui

import (
	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"skarbonkozaur/internal/budget"
)

var periodLabel = map[string]string{"WEEKLY": "co tydzień", "MONTHLY": "co miesiąc", "QUARTERLY": "co kwartał", "YEARLY": "co rok"}

// recurringPage is the payments that come again and again: subscriptions, bills, rent.
func (w *Window) recurringPage() gtk.Widgetter {
	all, err := w.b.Recurring()
	if err != nil {
		return empty("dialog-error-symbolic", "Nie udało się odczytać płatności", err.Error())
	}
	if len(all) == 0 {
		return empty("media-playlist-repeat-symbolic", "Nie ma jeszcze płatności cyklicznych",
			"Gdy ta sama płatność przyjdzie kilka razy w stałych odstępach, pojawi się tutaj.")
	}
	var monthly int64
	regular, sometimes := group("Regularne"), group("Tylko czasem")
	sometimes.SetDescription("Płatności, które wyglądały na cykliczne, ale tak nie jest. Nie liczą się do „jeszcze do zapłaty”.")
	nr, ns := 0, 0
	for _, r := range all {
		r := r
		under := periodLabel[r.Period] + " · ostatnio " + day(r.Last)
		if r.Regular && r.Next != "" {
			under += " · następna " + day(r.Next)
		}
		x := adw.NewActionRow()
		x.SetTitle(r.Payee)
		x.SetSubtitle(under)
		x.AddPrefix(catTag(r.Cat.Label, r.Cat.Path, true, r.Cat.Spending))
		if r.Missed {
			x.AddSuffix(tag("nie przyszła", "yellow"))
		}
		if r.PriceUp {
			x.AddSuffix(tag("drożej", "red"))
		}
		x.AddSuffix(vbox(2, number(money(-r.Usual)), number(round(-r.Monthly)+" / mies.", "dim-label", "caption")))
		toggle := "Tylko czasem"
		if !r.Regular {
			toggle = "Regularna"
		}
		b := button(toggle, func() {
			w.fail("Nie udało się zapisać", w.b.SetRegular(r.PayeeKey, r.Payee, r.Usual, !r.Regular))
		}, "flat")
		b.SetVAlign(gtk.AlignCenter)
		x.AddSuffix(b)
		x.SetActivatable(true)
		x.ConnectActivated(func() { w.paymentsOf(budget.Filter{PayeeKey: r.PayeeKey}) })
		if r.Regular {
			monthly += r.Monthly
			regular.Add(x)
			nr++
		} else {
			sometimes.Add(x)
			ns++
		}
	}
	regular.SetDescription("Razem około " + round(-monthly) + " miesięcznie.")
	box := vbox(24, stats(stat("Miesięcznie", round(-monthly), "na stałe płatności", ""),
		stat("Rocznie", round(-monthly*12), "tyle wychodzi przez rok", "")))
	if nr > 0 {
		box.Append(regular)
	}
	if ns > 0 {
		box.Append(sometimes)
	}
	return column(900, box)
}

// stats is a row of stat cards of the same width.
func stats(cards ...gtk.Widgetter) gtk.Widgetter {
	box := hbox(12, cards...)
	box.SetHomogeneous(true)
	return box
}
