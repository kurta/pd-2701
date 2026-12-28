// Command pdab is a read-only address book for PagerDuty users.
//
//	pdab list   [--query TEXT] [--team-id ID] [--page-size N] [--format table|csv] [--stats]
//	pdab detail (--id-list ID[,ID ...] | --file PATH|-) [--format table|csv] [--stats]
//
// Data goes to STDOUT; errors and diagnostics go to STDERR. See README.md
// for exit codes and the error-handling rules.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"pdab/internal/output"
	"pdab/internal/pd"
)

// runEnv holds everything run needs from the outside world, so tests can
// drive the whole CLI in process.
type runEnv struct {
	Args           []string
	Getenv         func(string) string
	Open           func(string) (io.ReadCloser, error)
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Hooks          pd.Hooks
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code := run(ctx, runEnv{
		Args:   os.Args[1:],
		Getenv: os.Getenv,
		Open:   func(p string) (io.ReadCloser, error) { return os.Open(p) },
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	})
	stop()
	os.Exit(code)
}

func run(ctx context.Context, env runEnv) int {
	if len(env.Args) == 0 {
		return usage(env.Stderr, usagef("no command given"), topUsage)
	}
	cmd, args := env.Args[0], env.Args[1:]

	var (
		usageText string
		stats     bool
		command   func(*pd.Client) error
		err       error
	)
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(env.Stdout, topUsage)
		return 0
	case "list":
		usageText = listUsage
		var o listOptions
		o, err = parseList(args)
		stats = o.Stats
		command = func(c *pd.Client) error { return runList(ctx, o, c, env.Stdout, env.Stderr) }
	case "detail":
		usageText = detailUsage
		var o detailOptions
		o, err = parseDetail(args, env.Stdin, env.Open)
		stats = o.Stats
		command = func(c *pd.Client) error { return runDetail(ctx, o, c, env.Stdout, env.Stderr) }
	default:
		return usage(env.Stderr, usagef("unknown command %q", cmd), topUsage)
	}
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprint(env.Stdout, usageText)
		return 0
	}
	if err != nil {
		return usage(env.Stderr, err, usageText)
	}
	key, err := apiKey(env.Getenv)
	if err != nil {
		return usage(env.Stderr, err, usageText)
	}

	client := pd.New(key, env.Stderr, env.Hooks)
	err = command(client)
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(env.Stderr, "pdab: interrupted")
	}
	if s := client.Stats(); stats && s.Attempts > 0 {
		for _, line := range s.Summary() {
			fmt.Fprintln(env.Stderr, line)
		}
	}
	return exitCode(err)
}

// usage prints a usage problem, a blank line and the usage text to STDERR.
func usage(stderr io.Writer, err error, text string) int {
	fmt.Fprintf(stderr, "pdab: %v\n\n%s", err, text)
	return exitCode(err)
}

func runList(ctx context.Context, o listOptions, c *pd.Client, stdout, stderr io.Writer) error {
	if o.TeamID != "" {
		if _, err := c.GetTeam(ctx, o.TeamID); err != nil {
			if !errors.Is(err, context.Canceled) {
				fmt.Fprintf(stderr, "pdab: list: %v\n", err)
			}
			return err
		}
	}
	w := output.NewListWriter(o.Format, stdout)
	headerPrinted, printed := false, 0
	err := c.ListUsers(ctx, pd.ListFilter{Query: o.Query, TeamID: o.TeamID}, o.PageSize,
		func() error {
			if err := w.Header(); err != nil {
				return err
			}
			if err := w.Flush(); err != nil {
				return err
			}
			headerPrinted = true
			return nil
		},
		func(us []pd.User) error {
			if err := w.Rows(us); err != nil {
				return err
			}
			if err := w.Flush(); err != nil {
				return err
			}
			printed += len(us)
			return nil
		})
	switch {
	case err == nil, errors.Is(err, context.Canceled):
	case headerPrinted:
		fmt.Fprintf(stderr, "pdab: list incomplete: printed %d users before error: %v\n", printed, err)
	default:
		fmt.Fprintf(stderr, "pdab: list: %v\n", err)
	}
	return err
}

func runDetail(ctx context.Context, o detailOptions, c *pd.Client, stdout, stderr io.Writer) error {
	w := output.NewDetailWriter(o.Format, stdout)
	writeFailed := func(err error) error {
		fmt.Fprintf(stderr, "pdab: detail: %v\n", err)
		return err
	}
	if err := w.Begin(); err != nil {
		return writeFailed(err)
	}
	failed := 0
	for i, id := range o.IDs {
		u, err := c.GetUser(ctx, id)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return ctx.Err()
			}
			fmt.Fprintf(stderr, "pdab: detail %s: %v\n", id, err)
			failed++
			var why string
			switch {
			case errors.Is(err, pd.ErrNotFound), errors.Is(err, pd.ErrUnexpectedStatus), errors.Is(err, pd.ErrDecode):
				continue
			case errors.Is(err, pd.ErrRetriesExhausted), errors.Is(err, pd.ErrCircuitOpen):
				why = "gave up"
			case errors.Is(err, pd.ErrAuth), errors.Is(err, pd.ErrForbidden):
				why = "was rejected"
			default:
				return err
			}
			if left := len(o.IDs) - i - 1; left > 0 {
				fmt.Fprintf(stderr, "pdab: detail: stopped after %s %s; skipped %d remaining IDs\n", id, why, left)
			}
			if ferr := w.Flush(); ferr != nil {
				return writeFailed(ferr)
			}
			return err
		}
		rows, warnings := output.FlattenUser(u)
		for _, f := range warnings {
			fmt.Fprintf(stderr, "pdab: detail %s: %s came back as references; details may be incomplete\n", id, f)
		}
		if err := w.User(rows); err != nil {
			return writeFailed(err)
		}
	}
	if err := w.Flush(); err != nil {
		return writeFailed(err)
	}
	if failed > 0 {
		fmt.Fprintf(stderr, "pdab: detail: %d of %d IDs failed\n", failed, len(o.IDs))
		return errDetailPartial
	}
	return nil
}
