package output

import (
	"encoding/csv"
	"io"
	"strings"
	"unicode/utf8"

	"pdab/internal/pd"
)

// listColumns is the single declaration of the list columns and their order.
var listColumns = []string{"id", "name", "login_email", "phone", "sms", "contact_email"}

// tableWidths are the fixed table widths, in runes. id is padded to 7 but
// never cut.
var tableWidths = []int{7, 24, 32, 24, 24, 32}

// ListWriter writes `list` output. Header is called once, Rows once per
// page, and Flush after each call.
type ListWriter interface {
	Header() error
	Rows([]pd.User) error
	Flush() error
}

// NewListWriter returns a writer for format "table" or "csv".
func NewListWriter(format string, w io.Writer) ListWriter {
	if format == "csv" {
		return &csvListWriter{w: csv.NewWriter(w)}
	}
	return &tableListWriter{w: w}
}

func listRow(u pd.User) []string {
	phone, sms, email := ContactCells(u)
	return []string{u.ID, clean(u.Name), clean(u.Email), phone, sms, email}
}

type tableListWriter struct{ w io.Writer }

func (t *tableListWriter) line(cells []string) error {
	parts := make([]string, len(cells))
	for i, c := range cells {
		if c == "" {
			c = "-"
		}
		if i == 0 {
			parts[i] = pad(c, tableWidths[i]) // never cut
		} else {
			parts[i] = fit(c, tableWidths[i])
		}
	}
	_, err := io.WriteString(t.w, strings.TrimRight(strings.Join(parts, "  "), " ")+"\n")
	return err
}

func (t *tableListWriter) Header() error { return t.line(listColumns) }

func (t *tableListWriter) Rows(us []pd.User) error {
	for _, u := range us {
		if err := t.line(listRow(u)); err != nil {
			return err
		}
	}
	return nil
}

func (t *tableListWriter) Flush() error { return nil }

// fit cuts s to width-1 runes plus ">" when it is too long, and pads it with
// spaces when it is short.
func fit(s string, width int) string {
	if utf8.RuneCountInString(s) > width {
		r := []rune(s)
		return string(r[:width-1]) + ">"
	}
	return pad(s, width)
}

func pad(s string, width int) string {
	if n := utf8.RuneCountInString(s); n < width {
		return s + strings.Repeat(" ", width-n)
	}
	return s
}

type csvListWriter struct{ w *csv.Writer }

func (c *csvListWriter) Header() error { return c.w.Write(listColumns) }

func (c *csvListWriter) Rows(us []pd.User) error {
	for _, u := range us {
		if err := c.w.Write(listRow(u)); err != nil {
			return err
		}
	}
	return nil
}

func (c *csvListWriter) Flush() error {
	c.w.Flush()
	return c.w.Error()
}
