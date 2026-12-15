// Package budget keeps the household's money: payments saved in SQLite, sorted by the logic package, fetched from banks.
package budget

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// migrations are applied in order; the database's user_version says how many ran.
var migrations = []string{
	`CREATE TABLE payment (
		id TEXT PRIMARY KEY,
		account TEXT NOT NULL,
		day INTEGER NOT NULL,
		amount INTEGER NOT NULL,
		currency TEXT NOT NULL,
		counterparty TEXT NOT NULL,
		description TEXT NOT NULL,
		payee_key TEXT NOT NULL,
		payee TEXT NOT NULL,
		mcc TEXT NOT NULL DEFAULT '',
		bank_category TEXT NOT NULL DEFAULT '',
		pending INTEGER NOT NULL DEFAULT 0,
		category TEXT NOT NULL,
		category_source TEXT NOT NULL,
		origin TEXT NOT NULL,          -- "bank" or "csv"
		other_account TEXT NOT NULL DEFAULT '',
		own_party TEXT NOT NULL DEFAULT '',
		person TEXT NOT NULL DEFAULT '', -- who paid, set by hand
		note TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX payment_day ON payment(day);
	CREATE INDEX payment_payee ON payment(payee_key);
	CREATE INDEX payment_amount ON payment(amount, day);
	-- What the user said about a payee: its payments go there.
	CREATE TABLE rule (payee_key TEXT PRIMARY KEY, category TEXT NOT NULL);
	CREATE TABLE budget (category TEXT PRIMARY KEY, monthly INTEGER NOT NULL);
	CREATE TABLE bank_link (
		session_id TEXT PRIMARY KEY,
		bank TEXT NOT NULL,
		country TEXT NOT NULL,
		valid_until INTEGER NOT NULL,  -- unix seconds
		last_sync INTEGER,              -- unix seconds
		last_error TEXT NOT NULL DEFAULT '',
		first_done TEXT NOT NULL DEFAULT '' -- accounts whose first, long fetch is done, space separated
	);
	CREATE TABLE account (
		uid TEXT PRIMARY KEY,
		session_id TEXT NOT NULL DEFAULT '',
		bank TEXT NOT NULL,
		name TEXT NOT NULL,
		iban TEXT NOT NULL DEFAULT '',
		currency TEXT NOT NULL DEFAULT 'PLN',
		balance INTEGER,
		balance_at INTEGER,
		label TEXT,                     -- the user's name for it; NULL: none given, '' cleared
		product TEXT NOT NULL DEFAULT '',
		usage TEXT NOT NULL DEFAULT ''
	);
	-- Everything the user answered, to learn from.
	CREATE TABLE answer (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		at INTEGER NOT NULL,
		about TEXT NOT NULL,   -- "payee", "payment"
		subject TEXT NOT NULL, -- its key or id
		words TEXT NOT NULL,   -- what it is called
		field TEXT NOT NULL,   -- "category", "name", ...
		value TEXT,
		undone INTEGER NOT NULL DEFAULT 0
	);
	-- What is known about things: a payee's real name, that it is a person, tags.
	CREATE TABLE fact (about TEXT NOT NULL, subject TEXT NOT NULL, field TEXT NOT NULL, value TEXT NOT NULL, PRIMARY KEY (about, subject, field, value));
	CREATE TABLE own_category (path TEXT PRIMARY KEY);
	-- Everything the bank API returns, as it came.
	CREATE TABLE bank_raw (kind TEXT NOT NULL, id TEXT NOT NULL, at INTEGER NOT NULL, json TEXT NOT NULL, PRIMARY KEY (kind, id));
	CREATE TABLE setting (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	CREATE TABLE log (id INTEGER PRIMARY KEY AUTOINCREMENT, at INTEGER NOT NULL, text TEXT NOT NULL);`,
	`-- Receipts: from shops' apps, e-mails and photos. A mail has no items, only its text.
	CREATE TABLE receipt (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		shop TEXT NOT NULL,
		day INTEGER NOT NULL,
		total INTEGER NOT NULL,
		payment TEXT,                 -- the payment it was paid with, once found
		text TEXT NOT NULL,           -- what it was read from: the shop's data, the mail's rows, the photo's text
		external_id TEXT UNIQUE,      -- "lidl:123", "mail:…", "photo:…"
		photo TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX receipt_payment ON receipt(payment);
	CREATE TABLE receipt_item (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		receipt INTEGER NOT NULL REFERENCES receipt(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		amount INTEGER NOT NULL,
		section TEXT NOT NULL,
		category TEXT NOT NULL DEFAULT '' -- '': the section's
	);
	CREATE INDEX receipt_item_receipt ON receipt_item(receipt);
	-- Where the user put a product, by the key of its name.
	CREATE TABLE item_rule (key TEXT PRIMARY KEY, section TEXT NOT NULL, category TEXT NOT NULL);
	-- Shop accounts and the mailbox: how far their receipts were fetched.
	CREATE TABLE receipt_source (
		id TEXT PRIMARY KEY,          -- "LIDL", "LIDL2", "MAIL"
		complete INTEGER NOT NULL DEFAULT 0,
		last_sync INTEGER,
		last_error TEXT NOT NULL DEFAULT ''
	);`,
	`-- What Claude made of a payee ("payee") or product ("item"), by its key. options: category paths, the best first.
	CREATE TABLE idea (
		about TEXT NOT NULL,
		subject TEXT NOT NULL,
		name TEXT NOT NULL,
		what TEXT NOT NULL,
		sure INTEGER NOT NULL,
		options TEXT NOT NULL,
		at INTEGER NOT NULL,
		PRIMARY KEY (about, subject)
	);`,
	`-- Where an idea came from: "claude", or "map" (OpenStreetMap alone, without Claude). web: what a web search found.
	ALTER TABLE idea ADD COLUMN source TEXT NOT NULL DEFAULT 'claude';
	ALTER TABLE idea ADD COLUMN web TEXT NOT NULL DEFAULT '';`,
	`-- Answers from the business registers, so the same thing isn't asked twice: "account|<number>", "name|<name>|<town>".
	CREATE TABLE lookup (query TEXT PRIMARY KEY, answer TEXT NOT NULL, at INTEGER NOT NULL);`,
}

// DataDir is where Skarbonkozaur keeps its data: $XDG_DATA_HOME/skarbonkozaur.
func DataDir() (string, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(base, "skarbonkozaur")
	return dir, os.MkdirAll(dir, 0o700)
}

// OpenDB opens (and brings up to date) the database at path; ":memory:" for tests.
func OpenDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	if path == ":memory:" {
		db.SetMaxOpenConns(1)
	}
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return nil, err
	}
	for ; v < len(migrations); v++ {
		tx, err := db.Begin()
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(migrations[v]); err != nil {
			tx.Rollback()
			return nil, fmt.Errorf("migration %d: %w", v+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", v+1)); err != nil {
			tx.Rollback()
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
	}
	return db, nil
}
