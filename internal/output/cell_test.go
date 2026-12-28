package output

import (
	"slices"
	"testing"

	"pdab/internal/pd"
)

func TestCellRoundTrip(t *testing.T) {
	cases := [][]Entry{
		{{"Work", "a@example.com"}},
		{{`back\slash`, `semi;colon:colon`}, {"comma,label", "v"}},
		{{"", "no label"}, {"empty value", ""}},
		{{"Zoë", "Ünïcode"}},
		{{"a", "1"}, {"b", "2"}, {"c", "3"}},
	}
	for _, in := range cases {
		enc := EncodeCell(in)
		out, err := DecodeCell(enc)
		if err != nil || !slices.Equal(out, in) {
			t.Errorf("round trip %q: got %q, %v", enc, out, err)
		}
	}
}

func TestEncodeCellEscapesAndCleans(t *testing.T) {
	if got := EncodeCell([]Entry{{"Work; main: desk", "x"}}); got != `Work\; main\: desk:x` {
		t.Errorf("escape: %q", got)
	}
	if got := EncodeCell([]Entry{{"L", "a\tb\r\nc"}}); got != "L:a b  c" {
		t.Errorf("clean: %q", got)
	}
}

func TestDecodeCellMalformed(t *testing.T) {
	for _, s := range []string{`a:b\`, "nolabel", "a:b;c", "a:b:c"} {
		if _, err := DecodeCell(s); err == nil {
			t.Errorf("DecodeCell(%q) succeeded", s)
		}
	}
}

func TestContactCellsPhoneFormatting(t *testing.T) {
	u := pd.User{ContactMethods: []pd.ContactMethod{
		{Type: "phone_contact_method", Label: "Mobile", Address: "2025550101", CountryCode: 1},
		{Type: "phone_contact_method", Label: "Desk", Address: "2025550102", CountryCode: 0},
		{Type: "sms_contact_method", Label: "Mobile", Address: "2025550101"},
		{Type: "email_contact_method", Label: "Work", Address: "a@example.com"},
		{Type: "push_notification_contact_method", Label: "App", Address: "token"},
		{Type: "whatsapp_contact_method", Label: "Chat", Address: "x"},
	}}
	phone, sms, email := ContactCells(u)
	if phone != `Mobile:+1 2025550101;Desk:2025550102` || sms != "Mobile:2025550101" || email != "Work:a@example.com" {
		t.Errorf("phone %q sms %q email %q", phone, sms, email)
	}
}
