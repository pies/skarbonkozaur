// Skarbonkozaur shows where the household's money goes: bank payments sorted into categories, recurring payments,
// months and budgets. Everything stays on this computer.
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	"github.com/diamondburned/gotk4/pkg/gio/v2"

	"skarbonkozaur/internal/budget"
	"skarbonkozaur/internal/ui"
)

func main() {
	dir, err := budget.DataDir()
	if err != nil {
		fail(err)
	}
	// "skarbonkozaur fetch": fetch from the banks, shops and mailbox and exit, for a timer while the window is closed.
	if len(os.Args) > 1 && os.Args[1] == "fetch" {
		b, err := budget.Open(dir, budget.Keyring{})
		if err != nil {
			fail(err)
		}
		defer b.Close()
		r, err := b.SyncAll(false)
		if err != nil {
			fail(err)
		}
		fmt.Printf("%d new payments\n", r.Added)
		for _, e := range r.Errors {
			fmt.Fprintln(os.Stderr, e)
		}
		return
	}
	// "skarbonkozaur recognise": recognise the businesses waiting to be sorted out (map, Claude) and exit.
	if len(os.Args) > 1 && os.Args[1] == "recognise" {
		b, err := budget.Open(dir, budget.Keyring{})
		if err != nil {
			fail(err)
		}
		defer b.Close()
		n, err := b.Recognise()
		fmt.Printf("%d businesses recognised\n", n)
		if err != nil {
			fail(err)
		}
		return
	}
	// "skarbonkozaur import file.csv": import a bank statement and exit.
	if len(os.Args) > 2 && os.Args[1] == "import" {
		b, err := budget.Open(dir, budget.Keyring{})
		if err != nil {
			fail(err)
		}
		defer b.Close()
		for _, name := range os.Args[2:] {
			data, err := os.ReadFile(name)
			if err != nil {
				fail(err)
			}
			bank, added, total, err := b.ImportCSV(data)
			if err != nil {
				fail(err)
			}
			fmt.Printf("%s: %s, %d new of %d\n", name, bank, added, total)
		}
		return
	}
	// "skarbonkozaur receipt photo.jpg": read a receipt from a photo or screenshot and exit.
	if len(os.Args) > 2 && os.Args[1] == "receipt" {
		b, err := budget.Open(dir, budget.Keyring{})
		if err != nil {
			fail(err)
		}
		defer b.Close()
		for _, name := range os.Args[2:] {
			data, err := os.ReadFile(name)
			if err != nil {
				fail(err)
			}
			id, added, err := b.ImportPhoto(name, data)
			if err != nil {
				fail(err)
			}
			r, err := b.Receipt(id)
			if err != nil {
				fail(err)
			}
			fmt.Printf("%s: %s %s, %d lines, total %d, new: %v, paid: %v\n", name, r.Shop, r.Day, len(r.Items), r.Total, added, r.Payment != "")
		}
		return
	}
	app := adw.NewApplication("local.pies.Skarbonkozaur", gio.ApplicationHandlesOpen)
	var w *ui.Window
	var b *budget.Budget
	app.ConnectActivate(func() { // only in the first instance, others wake it up
		if w == nil {
			var err error
			if b, err = budget.Open(dir, budget.Keyring{}); err != nil {
				fail(err)
			}
			w = ui.New(app, b)
		}
		w.Present()
	})
	// skarbonkozaur://callback?code=...: a bank's reply after login, handed on by the page at the redirect address. A
	// shop's login comes back to its app's address (com.lidlplus.app://callback?code=...), which opens this app too.
	app.ConnectOpen(func(files []gio.Filer, _ string) {
		app.Activate()
		for _, f := range files {
			switch uri := f.URI(); {
			case strings.HasPrefix(uri, "skarbonkozaur:"):
				w.FinishLogin(uri)
			case budget.IsShopReply(uri):
				w.FinishShopLogin(uri)
			}
		}
	})
	code := app.Run(os.Args)
	if b != nil {
		b.Close()
	}
	os.Exit(code)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "skarbonkozaur:", err)
	os.Exit(1)
}
