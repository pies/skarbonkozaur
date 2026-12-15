package budget

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"skarbonkozaur/internal/logic"
	"skarbonkozaur/internal/registry"
)

// Businesses are also looked up in Poland's public registers: whose a bank account is (the VAT white list), and what
// a company (KRS) or a sole trader (CEIDG, with the user's free token) officially does.

// RegistersOn says if the registers are asked. On unless the user turns them off.
func (b *Budget) RegistersOn() bool { return b.setting("registers.off") == "" }

func (b *Budget) SetRegistersOn(on bool) error {
	v := ""
	if !on {
		v = "1"
	}
	return b.setSetting("registers.off", v)
}

// CEIDGToken is the user's token for CEIDG's API; "" when there is none.
func (b *Budget) CEIDGToken() string { return b.Secrets.Get("ceidg.token") }

func (b *Budget) SetCEIDGToken(t string) error {
	err := b.Secrets.Set("ceidg.token", strings.TrimSpace(t))
	b.Registers = nil
	b.changed("settings")
	return err
}

// CheckCEIDG says if the token works.
func (b *Budget) CheckCEIDG(token string) error { return registry.New(token).Check() }

func (b *Budget) registers() *registry.Registers {
	if !b.RegistersOn() {
		return nil
	}
	// Not from tests (no data dir): they give their own.
	if b.Registers == nil && b.dir != "" {
		b.Registers = registry.New(b.CEIDGToken())
	}
	return b.Registers
}

// looked is a saved answer to a query, or a new one from ask, saved. Errors are not saved, so they are tried again.
func looked[T any](b *Budget, query string, ask func() (T, error)) (T, error) {
	var v T
	var answer string
	if b.db.QueryRow("SELECT answer FROM lookup WHERE query = ?", query).Scan(&answer) == nil && json.Unmarshal([]byte(answer), &v) == nil {
		return v, nil
	}
	v, err := ask()
	if err != nil {
		return v, err
	}
	data, _ := json.Marshal(v)
	_, err = b.db.Exec("INSERT OR REPLACE INTO lookup(query, answer, at) VALUES(?, ?, ?)", query, string(data), time.Now().Unix())
	return v, err
}

// registerSearch asks the registers about businesses during one run; after the first failure it stops asking.
type registerSearch struct {
	b      *Budget
	r      *registry.Registers
	failed error
}

// find is the business paid: by the account paid to, or (with the CEIDG token) by name and town. sure: found by the
// account, or the only one of the name in the town.
func (s *registerSearch) find(p Payment, name, town string) (*registry.Firm, error) {
	if s.r == nil || s.failed != nil {
		return nil, nil
	}
	var f *registry.Firm
	var err error
	if acc := polishAccount(p.OtherAccount); acc != "" {
		f, err = looked(s.b, "account|"+acc, func() (*registry.Firm, error) { return s.r.ByAccount(acc) })
	}
	if f == nil && err == nil && s.r.Token != "" && town != "" && name != "" {
		f, err = looked(s.b, "name|"+logic.Key(name)+"|"+logic.Key(town), func() (*registry.Firm, error) { return s.r.ByName(name, town) })
	}
	if err != nil {
		s.failed = err
		if errors.Is(err, registry.ErrToken) {
			return nil, err
		}
		return nil, errors.New("rejestry firm: " + err.Error())
	}
	return f, nil
}

// describe is a business from a register, as Claude and the user are told: "STUDNIA SMAKÓW SP. Z O.O., Elbląg: restauracje (KRS)".
func describe(f *registry.Firm) string {
	s := f.Name
	if f.Town != "" {
		s += ", " + f.Town
	}
	if f.PKDName != "" {
		s += ": " + strings.ToLower(f.PKDName)
	}
	if f.Register != "" {
		s += " (" + f.Register + ")"
	}
	return s
}

// polishAccount is a Polish account number's 26 digits; "" for anything else.
func polishAccount(s string) string {
	s = strings.TrimPrefix(strings.ReplaceAll(strings.ToUpper(s), " ", ""), "PL")
	if len(s) != 26 {
		return ""
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return s
}
