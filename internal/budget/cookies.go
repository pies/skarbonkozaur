package budget

import (
	"database/sql"
	"os"
	"path/filepath"
	"sort"
)

// FirefoxCookie is a site's cookie from Firefox on this computer, the most recently used one: so a shop without a login
// for apps (Allegro) can be read after the user signs in there. "" when there is none. The cookie database is read from
// a copy, since Firefox keeps it locked; the copy is deleted.
func FirefoxCookie(host, name string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	var found []string
	for _, dir := range []string{".mozilla/firefox", ".config/mozilla/firefox", "snap/firefox/common/.mozilla/firefox", ".var/app/org.mozilla.firefox/.mozilla/firefox"} {
		m, _ := filepath.Glob(filepath.Join(home, dir, "*", "cookies.sqlite"))
		found = append(found, m...)
	}
	modified := func(p string) int64 {
		latest := int64(0)
		for _, f := range []string{p, p + "-wal"} {
			if s, err := os.Stat(f); err == nil && s.ModTime().Unix() > latest {
				latest = s.ModTime().Unix()
			}
		}
		return latest
	}
	sort.Slice(found, func(i, j int) bool { return modified(found[i]) > modified(found[j]) })
	for _, p := range found {
		if v := cookieIn(p, host, name); v != "" {
			return v
		}
	}
	return ""
}

func cookieIn(path, host, name string) string {
	tmp, err := os.MkdirTemp("", "skarbonkozaur-cookies")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(tmp)
	for _, suffix := range []string{"", "-wal"} {
		data, err := os.ReadFile(path + suffix)
		if err != nil {
			continue
		}
		if os.WriteFile(filepath.Join(tmp, "cookies.sqlite"+suffix), data, 0o600) != nil {
			return ""
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(tmp, "cookies.sqlite"))
	if err != nil {
		return ""
	}
	defer db.Close()
	var v string
	_ = db.QueryRow("SELECT value FROM moz_cookies WHERE (host = ? OR host = '.' || ? OR host LIKE '%.' || ?) AND name = ? ORDER BY lastAccessed DESC LIMIT 1",
		host, host, host, name).Scan(&v)
	return v
}
