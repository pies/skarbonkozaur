package receipt

import (
	"fmt"
	"io"
	"log"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
)

// MailPlace is where reading a mailbox got to: the folder's UIDVALIDITY and the last message's UID.
type MailPlace struct {
	Validity, UID uint32
}

const maxMailSize = 3_000_000

// Mailbox is a mailbox read over IMAP with an app password (Gmail: myaccount.google.com/apppasswords). Only the mails'
// headers are fetched, then the whole of those whose subject is about buying something.
type Mailbox struct {
	Address, Password, Host string
}

// NewMailbox is the mailbox at an address, on its provider's server.
func NewMailbox(address, password string) Mailbox {
	return Mailbox{address, strings.ReplaceAll(password, " ", ""), MailHost(address)}
}

// MailHost is the IMAP server for an address; Gmail's for any other domain (Google Workspace).
func MailHost(address string) string {
	_, domain, _ := strings.Cut(strings.ToLower(address), "@")
	switch domain {
	case "outlook.com", "hotmail.com", "live.com":
		return "outlook.office365.com"
	case "wp.pl":
		return "imap.wp.pl"
	case "o2.pl":
		return "poczta.o2.pl"
	case "onet.pl", "op.pl":
		return "imap.poczta.onet.pl"
	case "interia.pl":
		return "poczta.interia.pl"
	}
	return "imap.gmail.com"
}

func (m Mailbox) connect() (*client.Client, error) {
	c, err := client.DialTLS(m.Host+":993", nil)
	if err != nil {
		return nil, err
	}
	c.Timeout = 60 * time.Second
	if err := c.Login(m.Address, m.Password); err != nil {
		c.Logout()
		return nil, err
	}
	return c, nil
}

// Check logs in and out again: an error when the address or password is wrong.
func (m Mailbox) Check() error {
	c, err := m.connect()
	if err != nil {
		return err
	}
	return c.Logout()
}

// all is Gmail's "All Mail" (archived mails too), by its role whatever the language; INBOX elsewhere.
func all(c *client.Client) string {
	ch := make(chan *imap.MailboxInfo, 50)
	done := make(chan error, 1)
	go func() { done <- c.List("", "*", ch) }()
	name := "INBOX"
	for i := range ch {
		for _, a := range i.Attributes {
			if a == imap.AllAttr && name == "INBOX" {
				name = i.Name
			}
		}
	}
	<-done
	return name
}

// Purchases are those in the mails after from (or, the first time or when the mailbox was rebuilt, since since), oldest
// first, a few hundred mails at a time: chunk is given those found and where to carry on from after them, so a read that
// stops goes on from there.
func (m Mailbox) Purchases(from *MailPlace, since time.Time, chunk func([]MailReceipt, MailPlace) error) error {
	c, err := m.connect()
	if err != nil {
		return err
	}
	defer c.Logout()
	box, err := c.Select(all(c), true)
	if err != nil {
		return err
	}
	validity := box.UidValidity
	crit := imap.NewSearchCriteria()
	var last uint32
	if from != nil && from.Validity == validity {
		last = from.UID
		crit.Uid = new(imap.SeqSet)
		crit.Uid.AddRange(from.UID+1, 0)
	} else {
		crit.Since = since
	}
	uids, err := c.UidSearch(crit)
	if err != nil {
		return err
	}
	var fresh []uint32
	for _, u := range uids {
		if u > last { // "n:*" always has the last one
			fresh = append(fresh, u)
		}
	}
	for start := 0; start < len(fresh); start += 200 {
		some := fresh[start:min(start+200, len(fresh))]
		set := new(imap.SeqSet)
		set.AddNum(some...)
		heads := make(chan *imap.Message, len(some))
		if err := c.UidFetch(set, []imap.FetchItem{imap.FetchEnvelope, imap.FetchRFC822Size, imap.FetchUid}, heads); err != nil {
			return err
		}
		var wanted []uint32
		for h := range heads {
			sender := ""
			if h.Envelope != nil && len(h.Envelope.From) > 0 {
				sender = h.Envelope.From[0].Address()
			}
			if h.Envelope != nil && LooksLikePurchase(decodeWords(h.Envelope.Subject)) && !IsSkipped(sender) && h.Size <= maxMailSize {
				wanted = append(wanted, h.Uid)
			}
			last = max(last, h.Uid)
		}
		var found []MailReceipt
		if len(wanted) > 0 {
			set := new(imap.SeqSet)
			set.AddNum(wanted...)
			section := &imap.BodySectionName{Peek: true}
			bodies := make(chan *imap.Message, len(wanted))
			if err := c.UidFetch(set, []imap.FetchItem{section.FetchItem(), imap.FetchUid}, bodies); err != nil {
				return err
			}
			for b := range bodies {
				r := b.GetBody(section)
				if r == nil {
					continue
				}
				raw, err := io.ReadAll(r)
				if err != nil {
					continue
				}
				if mr, ok, err := ReadMail(raw, fmt.Sprintf("%d:%d", validity, b.Uid), time.Local); err != nil {
					log.Printf("couldn't read a mail: %v", err)
				} else if ok {
					found = append(found, mr)
				}
			}
		}
		if err := chunk(found, MailPlace{validity, last}); err != nil {
			return err
		}
	}
	return nil
}

func decodeWords(s string) string {
	if d, err := decoder.DecodeHeader(s); err == nil {
		return d
	}
	return s
}
