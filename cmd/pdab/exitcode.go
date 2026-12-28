package main

import (
	"context"
	"errors"

	"pdab/internal/pd"
)

// errDetailPartial means detail ran through every ID and at least one failed.
var errDetailPartial = errors.New("detail: some IDs failed")

// exitCode is the only place exit codes are decided. flag.ErrHelp never
// reaches it; run handles help first. Exit 141 (SIGPIPE) is set by the
// operating system when the reader of STDOUT goes away.
func exitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, context.Canceled):
		return 130
	case errors.As(err, new(*usageError)),
		errors.Is(err, pd.ErrInvalidID),
		errors.Is(err, pd.ErrTeamNotFound):
		return 2
	case errors.Is(err, errDetailPartial):
		return 1
	default:
		return 3
	}
}
