package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode"
)

// usageError is an input problem found before any request. It exits 2.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return &usageError{fmt.Sprintf(format, a...)} }

type listOptions struct {
	Query, TeamID string
	PageSize      int
	Format        string
	Stats         bool
}

type detailOptions struct {
	IDs    []string
	Format string
	Stats  bool
}

const topUsage = `pdab: a read-only address book for PagerDuty users.

Usage:
  pdab list   [--query TEXT] [--team-id ID] [--page-size N] [--format table|csv] [--stats]
  pdab detail (--id-list ID[,ID ...] | --file PATH|-) [--format table|csv] [--stats]
  pdab help

The API key is read from the PAGERDUTY_API_TOKEN environment variable.
Run "pdab list -h" or "pdab detail -h" for details.
`

const listUsage = `Usage: pdab list [flags]

Prints one row per user: id, name, login_email, phone, sms, contact_email.
Rows are printed as each page arrives. STDOUT is complete only when the
exit code is 0.

Flags:
  --query TEXT      passed to PagerDuty's query parameter unchanged
  --team-id ID      only members of this team (letters and digits only)
  --page-size N     users per request, 1-100 (default 100)
  --format F        table or csv (default table)
  --stats           print request timing to STDERR at the end
`

const detailUsage = `Usage: pdab detail (--id-list IDS | --file PATH) [flags]

Prints every field PagerDuty returns for each user, except calendar feed
URLs, as user_id, field, value rows.

Flags:
  --id-list IDS     user IDs separated by commas or spaces
  --file PATH       file with user IDs, one or more per line ("-" = STDIN);
                    blank lines and lines starting with # are skipped
  --format F        table or csv (default table)
  --stats           print request timing to STDERR at the end
`

// parseErr maps an fs.Parse error: help passes through, anything else is a
// usage error with flag's own text.
func parseErr(err error) error {
	if errors.Is(err, flag.ErrHelp) {
		return err
	}
	return usagef("%v", err)
}

func given(fs *flag.FlagSet) map[string]bool {
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return set
}

func checkFormat(f string) error {
	if f != "table" && f != "csv" {
		return usagef("--format must be table or csv, got %q", f)
	}
	return nil
}

func parseList(args []string) (listOptions, error) {
	var o listOptions
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.Query, "query", "", "")
	fs.StringVar(&o.TeamID, "team-id", "", "")
	fs.IntVar(&o.PageSize, "page-size", 100, "")
	fs.StringVar(&o.Format, "format", "table", "")
	fs.BoolVar(&o.Stats, "stats", false, "")
	if err := fs.Parse(args); err != nil {
		return o, parseErr(err)
	}
	if fs.NArg() > 0 {
		return o, usagef("unexpected argument %q", fs.Arg(0))
	}
	if err := checkFormat(o.Format); err != nil {
		return o, err
	}
	if o.PageSize < 1 || o.PageSize > 100 {
		return o, usagef("--page-size must be 1-100, got %d", o.PageSize)
	}
	if given(fs)["team-id"] {
		if o.TeamID == "" {
			return o, usagef("--team-id is empty")
		}
		if err := checkIDs("team", []string{o.TeamID}); err != nil {
			return o, err
		}
	}
	return o, nil
}

func parseDetail(args []string, stdin io.Reader, open func(string) (io.ReadCloser, error)) (detailOptions, error) {
	var o detailOptions
	var idList, file string
	fs := flag.NewFlagSet("detail", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&idList, "id-list", "", "")
	fs.StringVar(&file, "file", "", "")
	fs.StringVar(&o.Format, "format", "table", "")
	fs.BoolVar(&o.Stats, "stats", false, "")
	if err := fs.Parse(args); err != nil {
		return o, parseErr(err)
	}
	if fs.NArg() > 0 {
		return o, usagef("unexpected argument %q; IDs go in --id-list", fs.Arg(0))
	}
	if err := checkFormat(o.Format); err != nil {
		return o, err
	}
	set := given(fs)
	if set["id-list"] == set["file"] {
		return o, usagef("use exactly one of --id-list or --file")
	}
	var ids []string
	if set["id-list"] {
		ids = splitIDs(idList)
	} else {
		var err error
		if ids, err = readIDs(file, stdin, open); err != nil {
			return o, err
		}
	}
	o.IDs = dedupe(ids)
	if len(o.IDs) == 0 {
		return o, usagef("no IDs given")
	}
	return o, checkIDs("user", o.IDs)
}

// splitIDs splits on commas and whitespace, dropping empty entries.
func splitIDs(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

func readIDs(path string, stdin io.Reader, open func(string) (io.ReadCloser, error)) ([]string, error) {
	r := stdin
	if path != "-" {
		f, err := open(path)
		if err != nil {
			return nil, usagef("cannot read --file %q: %v", path, err)
		}
		defer f.Close()
		r = f
	}
	ids, err := readIDFile(r)
	if err != nil {
		return nil, usagef("cannot read --file %q: %v", path, err)
	}
	return ids, nil
}

// readIDFile reads IDs, one or more per line. Blank lines and lines starting
// with # are skipped.
func readIDFile(r io.Reader) ([]string, error) {
	var ids []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		ids = append(ids, splitIDs(line)...)
	}
	return ids, sc.Err()
}

func dedupe(ids []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

var validID = regexp.MustCompile(`^[A-Za-z0-9]+$`)

// checkIDs rejects the first ID with a character outside [A-Za-z0-9]. The ID
// is rejected, not cleaned: stripping characters could turn a typo into a
// different, real user's ID.
func checkIDs(kind string, ids []string) error {
	for _, id := range ids {
		if !validID.MatchString(id) {
			return usagef("invalid %s ID %q: IDs may contain only letters and digits", kind, id)
		}
	}
	return nil
}

// apiKey reads PAGERDUTY_API_TOKEN, trimmed (op read output can end in a
// newline).
func apiKey(getenv func(string) string) (string, error) {
	k := strings.TrimSpace(getenv("PAGERDUTY_API_TOKEN"))
	if k == "" {
		return "", usagef("no API key: set PAGERDUTY_API_TOKEN")
	}
	return k, nil
}
