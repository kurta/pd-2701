// Package output formats PagerDuty users for STDOUT. It does no I/O of its
// own beyond writing to the io.Writer it is given.
package output

import (
	"errors"
	"strconv"
	"strings"

	"pdab/internal/pd"
)

// Entry is one label:value pair in a contact cell.
type Entry struct{ Label, Value string }

// clean replaces each tab, CR or LF with one space, so every value stays on
// one line.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\r' || r == '\n' {
			return ' '
		}
		return r
	}, s)
}

var escaper = strings.NewReplacer(`\`, `\\`, `;`, `\;`, `:`, `\:`)

// EncodeCell writes entries using the grammar
//
//	cell  = entry *(";" entry)
//	entry = esc(label) ":" esc(value)
//
// where esc puts a backslash before every \, ; and :.
func EncodeCell(entries []Entry) string {
	parts := make([]string, len(entries))
	for i, e := range entries {
		parts[i] = escaper.Replace(clean(e.Label)) + ":" + escaper.Replace(clean(e.Value))
	}
	return strings.Join(parts, ";")
}

// DecodeCell parses a cell written by EncodeCell.
func DecodeCell(s string) ([]Entry, error) {
	if s == "" {
		return nil, nil
	}
	var out []Entry
	var cur strings.Builder
	var label string
	haveLabel := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			if i+1 == len(s) {
				return nil, errors.New("cell ends with a lone backslash")
			}
			i++
			cur.WriteByte(s[i])
		case ':':
			if haveLabel {
				return nil, errors.New("unescaped ':' in value")
			}
			label, haveLabel = cur.String(), true
			cur.Reset()
		case ';':
			if !haveLabel {
				return nil, errors.New("entry has no ':'")
			}
			out = append(out, Entry{label, cur.String()})
			cur.Reset()
			haveLabel = false
		default:
			cur.WriteByte(c)
		}
	}
	if !haveLabel {
		return nil, errors.New("entry has no ':'")
	}
	return append(out, Entry{label, cur.String()}), nil
}

// ContactCells builds the phone, sms and contact_email cells for a user,
// keeping PD's order. Push and unknown types are skipped.
func ContactCells(u pd.User) (phone, sms, email string) {
	var p, s, e []Entry
	for _, m := range u.ContactMethods {
		switch m.Type {
		case "phone_contact_method":
			p = append(p, Entry{m.Label, phoneValue(m)})
		case "sms_contact_method":
			s = append(s, Entry{m.Label, phoneValue(m)})
		case "email_contact_method":
			e = append(e, Entry{m.Label, m.Address})
		}
	}
	return EncodeCell(p), EncodeCell(s), EncodeCell(e)
}

// phoneValue is "+<country_code> <address>" when the code is positive, else
// the address alone (never "+0").
func phoneValue(m pd.ContactMethod) string {
	if m.CountryCode > 0 {
		return "+" + strconv.Itoa(m.CountryCode) + " " + m.Address
	}
	return m.Address
}
