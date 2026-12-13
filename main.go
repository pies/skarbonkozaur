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
	// "skarbonkozaur fetch": fetch from the banks and exit, for a timer while the window is closed.
	if len(os.Args) > 1 && os.Args[1] == "fetch" {
		b, err := budget.Open(dir, budget.Keyring{})
		if err != nil {
			fail(err)
		}
		defer b.Close()
		r, err := b.Sync("", false)
		if err != nil {
			fail(err)
		}
		fmt.Printf("%d new payments\n", r.Added)
		for _, e := range r.Errors {
			fmt.Fprintln(os.Stderr, e)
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
	// skarbonkozaur://callback?code=...: a bank's reply after login, handed on by the page at the redirect address.
	app.ConnectOpen(func(files []gio.Filer, _ string) {
		app.Activate()
		for _, f := range files {
			if uri := f.URI(); strings.HasPrefix(uri, "skarbonkozaur:") {
				w.FinishLogin(uri)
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
