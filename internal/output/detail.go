package output

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Row is one line of `detail` output.
type Row struct{ UserID, Field, Value string }

// calendarKeys are removed at any depth: anyone holding these URLs can read
// the user's on-call calendar. PD returns http_cal_url and web_cal_url as
// top-level fields; calendar_urls is a backstop.
var calendarKeys = []string{"http_cal_url", "web_cal_url", "calendar_urls"}

// referenceFields are checked for *_reference stubs.
var referenceFields = []string{"contact_methods", "teams", "notification_rules"}

// contactGroups maps a contact method type to its output group, in rank order.
var contactGroups = map[string]string{
	"email_contact_method":             "contact_email",
	"phone_contact_method":             "phone",
	"sms_contact_method":               "sms",
	"push_notification_contact_method": "push",
}

// FlattenUser turns one user record into (user_id, field, value) rows.
// warnings lists the fields that came back as *_reference stubs.
func FlattenUser(u map[string]any) (rows []Row, warnings []string) {
	removeKeys(u, calendarKeys)

	for _, f := range referenceFields {
		list, _ := u[f].([]any)
		for _, e := range list {
			if m, ok := e.(map[string]any); ok && strings.HasSuffix(fmt.Sprint(m["type"]), "_reference") {
				warnings = append(warnings, f)
				break
			}
		}
	}

	id := fmt.Sprint(u["id"])
	var kv [][2]string
	add := func(path, value string) { kv = append(kv, [2]string{path, value}) }

	if cms, ok := u["contact_methods"].([]any); ok {
		delete(u, "contact_methods")
		counts := map[string]int{}
		for _, e := range cms {
			m, _ := e.(map[string]any)
			base := strings.TrimSuffix(fmt.Sprint(m["type"]), "_reference")
			group, ok := contactGroups[base]
			if !ok {
				group = "contact_method." + base
			}
			flatten(fmt.Sprintf("%s[%d]", group, counts[group]), e, add)
			counts[group]++
		}
		if len(cms) == 0 {
			add("contact_methods", "[]")
		}
	}
	if v, ok := u["email"]; ok {
		delete(u, "email")
		u["login_email"] = v
	}
	for k, v := range u {
		flatten(k, v, add)
	}

	sort.SliceStable(kv, func(i, j int) bool { return lessPath(kv[i][0], kv[j][0]) })
	rows = make([]Row, len(kv))
	for i, p := range kv {
		rows[i] = Row{UserID: id, Field: p[0], Value: clean(p[1])}
	}
	return rows, warnings
}

func removeKeys(v any, keys []string) {
	switch t := v.(type) {
	case map[string]any:
		for _, k := range keys {
			delete(t, k)
		}
		for _, c := range t {
			removeKeys(c, keys)
		}
	case []any:
		for _, c := range t {
			removeKeys(c, keys)
		}
	}
}

func flatten(path string, v any, add func(string, string)) {
	switch t := v.(type) {
	case map[string]any:
		if len(t) == 0 {
			add(path, "{}")
		}
		for k, c := range t {
			flatten(path+"."+k, c, add)
		}
	case []any:
		if len(t) == 0 {
			add(path, "[]")
		}
		for i, c := range t {
			flatten(fmt.Sprintf("%s[%d]", path, i), c, add)
		}
	case nil:
		add(path, "")
	case bool:
		add(path, strconv.FormatBool(t))
	case json.Number:
		add(path, t.String())
	case float64:
		add(path, strconv.FormatFloat(t, 'f', -1, 64))
	case string:
		add(path, t)
	default:
		add(path, fmt.Sprint(t))
	}
}

// rank orders the top-level groups: id, name, login_email, the contact
// groups, unknown contact types, then everything else.
func rank(path string) int {
	head := path
	if i := strings.IndexAny(path, ".["); i >= 0 {
		head = path[:i]
	}
	switch head {
	case "id":
		return 0
	case "name":
		return 1
	case "login_email":
		return 2
	case "contact_email":
		return 3
	case "phone":
		return 4
	case "sms":
		return 5
	case "push":
		return 6
	case "contact_method":
		return 7
	}
	return 8
}

// lessPath compares paths by group rank, then segment by segment, with [n]
// indexes compared as numbers so teams[2] sorts before teams[10].
func lessPath(a, b string) bool {
	if ra, rb := rank(a), rank(b); ra != rb {
		return ra < rb
	}
	sa, sb := segments(a), segments(b)
	for i := 0; i < len(sa) && i < len(sb); i++ {
		x, y := sa[i], sb[i]
		xIdx, yIdx := strings.HasPrefix(x, "["), strings.HasPrefix(y, "[")
		switch {
		case xIdx && yIdx:
			xi, _ := strconv.Atoi(strings.Trim(x, "[]"))
			yi, _ := strconv.Atoi(strings.Trim(y, "[]"))
			if xi != yi {
				return xi < yi
			}
		case xIdx != yIdx:
			return xIdx // an index sorts before a name
		case x != y:
			return x < y
		}
	}
	return len(sa) < len(sb)
}

// segments splits "a.b[2].c" into "a", "b", "[2]", "c".
func segments(p string) []string {
	var out []string
	start := 0
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '.':
			if i > start {
				out = append(out, p[start:i])
			}
			start = i + 1
		case '[':
			if i > start {
				out = append(out, p[start:i])
			}
			j := strings.IndexByte(p[i:], ']')
			if j < 0 {
				return append(out, p[i:])
			}
			out = append(out, p[i:i+j+1])
			i += j
			start = i + 1
		}
	}
	if start < len(p) {
		out = append(out, p[start:])
	}
	return out
}

// DetailWriter writes `detail` output. Begin is called once before the first
// user, User once per user, and Flush at the end.
type DetailWriter interface {
	Begin() error
	User(rows []Row) error
	Flush() error
}

// NewDetailWriter returns a writer for format "table" or "csv".
func NewDetailWriter(format string, w io.Writer) DetailWriter {
	if format == "csv" {
		return &csvDetailWriter{w: csv.NewWriter(w)}
	}
	return &tableDetailWriter{w: w}
}

// tableDetailWriter aligns the field column within each user's block only.
// There is no header line; blocks are separated by a blank line.
type tableDetailWriter struct {
	w     io.Writer
	count int
}

func (t *tableDetailWriter) Begin() error { return nil }

func (t *tableDetailWriter) User(rows []Row) error {
	width := 0
	for _, r := range rows {
		width = max(width, utf8.RuneCountInString(r.Field))
	}
	var b strings.Builder
	if t.count > 0 {
		b.WriteString("\n")
	}
	t.count++
	for _, r := range rows {
		line := r.UserID + "  " + pad(r.Field, width) + "  " + r.Value
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	_, err := io.WriteString(t.w, b.String())
	return err
}

func (t *tableDetailWriter) Flush() error { return nil }

type csvDetailWriter struct{ w *csv.Writer }

func (c *csvDetailWriter) Begin() error { return c.w.Write([]string{"user_id", "field", "value"}) }

func (c *csvDetailWriter) User(rows []Row) error {
	for _, r := range rows {
		if err := c.w.Write([]string{r.UserID, r.Field, r.Value}); err != nil {
			return err
		}
	}
	return c.Flush()
}

func (c *csvDetailWriter) Flush() error {
	c.w.Flush()
	return c.w.Error()
}
