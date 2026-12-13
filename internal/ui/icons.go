package ui

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// Icons that GNOME's icon theme doesn't have. GTK colours them as text, as they are symbolic.
var ownIcons = map[string]string{
	// a bank: a roof on columns
	"bank": `<path fill="#2e3436" d="M8 1 1 4.5V6h14V4.5zM2.5 7h2v5.5h-2zM7 7h2v5.5H7zM11.5 7h2v5.5h-2zM1 13.5h14V15H1z"/>`,
	// a price tag
	"tag": `<path fill="#2e3436" fill-rule="evenodd" d="M1.5 2.5a1 1 0 0 1 1-1H8l6.6 6.6a1 1 0 0 1 0 1.4l-5.1 5.1a1 1 0 0 1-1.4 0L1.5 8zM4.75 6.25a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3z"/>`,
	// a receipt with a torn bottom edge and lines
	"receipt": `<path fill="#2e3436" fill-rule="evenodd" d="M3 1h10v14l-1.67-1.25L9.67 15 8 13.75 6.33 15l-1.66-1.25L3 15zM5 4h6v1H5zm0 2.5h6v1H5zM5 9h4v1H5z"/>`,
	// a piggy bank
	"piggy": `<path fill="#2e3436" fill-rule="evenodd" d="M3 4.2 2.6 2l2.3 1.3A6.5 6.5 0 0 1 7.5 3h2c2.5 0 4.4 1.6 4.9 3.6h.6v3h-1.1a4.7 4.7 0 0 1-1.4 1.7V14H10v-1.4H6.5V14H4v-2.1A4.4 4.4 0 0 1 2 8.3c0-1.6.4-3 1-4.1zM6 4.6h3v1H6zM10.8 6.4a.8.8 0 1 0 0 1.6.8.8 0 0 0 0-1.6z"/>`,
}

var iconsOnce sync.Once

// icon gives the name of one of ownIcons, put where GTK finds icons. Without a cache folder,
// it is fallback.
func icon(name, fallback string) string {
	ok := false
	iconsOnce.Do(func() {
		dir, err := os.UserCacheDir()
		if err != nil {
			return
		}
		dir = filepath.Join(dir, "skarbonkozaur", "icons")
		if os.MkdirAll(dir, 0o700) != nil {
			return
		}
		for n, svg := range ownIcons {
			svg = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16">` + svg + `</svg>`
			if os.WriteFile(filepath.Join(dir, "skarbonkozaur-"+n+"-symbolic.svg"), []byte(svg), 0o600) != nil {
				return
			}
		}
		gtk.IconThemeGetForDisplay(gdk.DisplayGetDefault()).AddSearchPath(dir)
		ok = true
	})
	if !ok && !gtk.IconThemeGetForDisplay(gdk.DisplayGetDefault()).HasIcon("skarbonkozaur-"+name+"-symbolic") {
		return fallback
	}
	return "skarbonkozaur-" + name + "-symbolic"
}
