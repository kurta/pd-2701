# Stage 6: Comprehension Test

* **Target:** `docs/designs/pagerduty_address_book.md`
  * FeatureRange: lines 1–865
  * DetailedRange: lines 866–1563
* **Date:** 2026-12-28
* **Reviewer:** `egm-comprehension`. It started with no knowledge of the
  project, received no other context files and no document standard, and
  read the document by itself.

## Paraphrase: FeatureRange (lines 1-865)

**What this proposes.** `pdab` is a small Go command-line tool, written for a
one-hour interview, that reads PagerDuty (PD) users over the REST API. It has
two commands:

- **`list`** streams one row per user: id, name, login email, and phone,
  SMS and contact-email cells. It can be filtered with `--query`,
  `--team-id` or `--team-name`.
- **`detail`** takes IDs from `--id-list` or `--file` and prints every field
  PD returns except `calendar_urls`, as `user_id, field, value` rows.

The interview grades error handling, so most of the design covers failure:

- **Requests.** All requests go through one transport layer, one at a time.
  Each attempt has a 10 s timeout and the auth and Accept headers.
- **Retries.** 429, 502, 503, 504 and network errors are retried. The wait
  comes from `ratelimit-reset` (clamped to 1–60 s), or from exponential
  back-off when that header is missing. Each request gets at most 5 attempts
  and a 2-minute deadline.
- **Exit codes.** Typed errors are mapped to exit codes in one place:
  - 0: success.
  - 1: some or all of the `detail` IDs failed.
  - 2: usage error, or a team that is unknown or ambiguous.
  - 3: fatal error. Any partial `list` output stays on STDOUT.
  - 130: interrupted.
- **Paging.** It follows `more`, removes duplicate IDs, stops cleanly at
  PD's 10,000-record cap, and stops if PD reports more results but returns
  an empty page.
- **Testing.** Tests run offline against a fake PD server, plus one live
  paging test that runs only when requested.

Alternatives A–O record the options that were rejected, including:

- splitting names into first and last;
- a web UI or JSON output;
- a cache;
- buffering `list` output;
- the official Go library;
- sending requests in parallel.

**How the existing system works, per this document.**

- PD stores a single `name`, and a login `email` that is separate from the
  email contact methods.
- PD allows 960 requests per minute per key, and may send a 429 without
  rate-limit headers.
- Offset paging returns at most 100 users per page and 10,000 records in
  total.
- The live probes found:
  - `GET /users/` with an empty ID returns 200 and the whole user list.
  - An unknown `team_ids[]` returns 200 and no users.
  - A bad or malformed user ID returns 404 (code 2100).
  - `GET /teams/{id}` for an unknown team returns 404 (code 6001).
  - Without `include[]`, the user endpoint returns `_reference` stubs
    instead of full records.
- What `query` matches is undocumented and unverified.

## Paraphrase: DetailedRange (lines 866-1563)

**What this proposes.** It lists about 30 files for a Go module that uses only
the standard library.

- **`cmd/pdab`:**
  - `main.go` is the only file that calls `os.*`. It hands everything to a
    `run(...) int` function that tests can call directly.
  - `flags.go` has a separate flag set for each subcommand. It also splits,
    de-duplicates and checks IDs, finds the API key, and defines a
    `usageError` type.
  - `exitcode.go` holds an ordered table from errors to exit codes.
  - `main_test.go` has one test for each user journey.
- **`internal/pd`:**
  - A `Config` and `Client` whose sleep, jitter, clock, logger and limits
    tests can replace.
  - `transport.go` holds the single `get` path, and decides for each
    response whether to retry.
  - An `APIError` type whose `Kind` lets `errors.Is` match it against fixed
    error values.
  - `ListUsers`, `GetUser` (which returns a `map[string]any`) and
    `ResolveTeam`.
  - A stats collector.
- **Fake PD server:** lives in the test-only `pdtest` package, and serves
  fixtures embedded with `go:embed`.
- **`internal/output`:**
  - The escaped `label:value;…` cell format, with an encoder and a decoder.
  - Fixed-width and CSV writers for `list`.
  - `FlattenUser`, which puts the rows in a fixed order, plus `detail`
    writers: one aligned per user, one CSV.
  - Golden files for tests.
- **Docs:** an outline for the README, and updates to the API notes.

**Verification requires:**

- build, `go vet` and `gofmt` to pass;
- offline `go test`, including `-race`, in under 5 s;
- at least 85% coverage of the internal packages;
- live tests that run only when requested;
- a six-step manual smoke run.

**How the existing system works, per this document.**

- There is no existing code. The repo holds only design history
  (`concepts_brief.md`, `brainstorm_progress.md`) and
  `docs/pagerduty-api-notes.md`.
- The API notes still mark some items "Unverified" that the probes have
  since confirmed.
- Go 1.27 is installed. No third-party linters are installed.

## Findings

### 1. Major: where the fixtures come from, and where the fixtures and fake server live

Lines 611–622 vs. 825–826, 1153–1180 and 1293–1300.

- **Where the fixtures come from.** The Testing architecture (lines 620–622)
  says the fixtures are "recorded from the live account with names, emails
  and phone numbers replaced by placeholders". The NFRs (line 825) and file
  20 say they are "written by hand" and that "No live data is copied". These
  are different processes with different privacy risks.
- **Where the fixtures live.** Line 622 says `internal/pd/testdata/`, but
  file 20 says `internal/pd/pdtest/testdata/`.
- **Where the fake server lives.** Line 611 puts the fake server in
  `internal/pd/fakepd_test.go`. File 13 describes that file as holding
  `newFakePD`, `script` and `requests`, then says "The server itself is in
  `pdtest`".

### 2. Major: each STDERR message is written several different ways

CUJ 3 (line 232), CUJ 4 (241), CUJ 5 (254) and CUJ 6 (267) vs. lines 429,
499–500, 912, 916 and 1078. `main_test.go` is meant to check the STDERR text
for each CUJ, so these must agree.

- **Wait line.**
  - CUJ 4: `rate limited (429); waiting 20s, attempt 2/5`
  - Transport: `pdab: <status reason>; waiting 21s (attempt 2/5) GET /users`

  The prefix, punctuation and the method/path suffix all differ. The
  document also never says how a 20 s wait plus jitter is rounded when
  printed.
- **Incomplete line.** CUJ 5 has `before <error>`, while lines 500 and 912
  have `before: <error>`.
- **Per-ID line.** CUJ 3 shows `PBAD: not found (404, request id …)`.
  Composing `pdab: <id>: <err>` with `APIError.Error()` actually gives
  `pdab: PBAD: GET /users/PBAD: not found (404, PD code 2100, request id …)`.
- **Auth line.** CUJ 6 says "key rejected; check PAGERDUTY_API_TOKEN", but
  the transport only defines "key rejected". The hint also misleads when the
  key came from `--api-key`.

### 3. Major: CLI tests can't replace the sleep function

Lines 898–901, 986–1011 and 1537–1538.

`run` takes args, getenv, stdin, stdout and stderr. The only other way to
change its behavior is the package variable `baseURL`. Yet these CLI tests
need a fake sleep:

- CUJ 4: a 429 with `ratelimit-reset: 20`, which would really sleep 20 s.
- CUJ 5: a 503 retried until attempts run out.
- The Ctrl-C test, which works by "cancelling the context in the sleep
  function".

Nothing says how `cmd/pdab` tests replace `pd.Config.Sleep`, `Jitter` or
`Log`. Without that, the "under 5 seconds" target can't be met. The mutable
package variable also contradicts "`run` takes every input as an argument"
(line 899).

### 4. Major: smoke step 4 expects the wrong exit code

Line 1556: "`./pdab list --team-name <real team>` and `--team-id PNOTEAM`:
exit 2."

A real team name that matches exactly one team should exit 0 and print its
members (CUJ 7's first run). As written, a correct build fails this check.

### 5. Major: `op` is never defined

Lines 114–117, 382, 739, 1290, 1466–1467 and 1491–1493.

The recommended way to supply the key depends on `op`, which is never named
as the 1Password CLI, linked or explained.

- The security claim that `op run` "avoids both" can't be followed without
  knowing that `op run` puts the secret in the child process's environment.
- The same gap leaves a reader unsure how to run the live tests or the
  README quick start.

### 6. Nit: some `detail` errors have no stated outcome

Lines 469–477 and 914–920. `ErrDecode` and the 10 MiB body limit are not
placed in either the "report and continue" group or the "stop" group, so
one user's bad JSON body could give exit 1 or exit 3.

### 7. Nit: client function names differ

Diagram line 315 shows `GetTeam` / `FindTeams`, while file 11 defines a
single `ResolveTeam(ctx, id, name)`.

### 8. Nit: one row group is missing from the Technical Plan

Lines 574–577 leave `contact_method.<type>[i]` out of the `detail` row order.
Only lines 1418–1422 place it.

### 9. Nit: exit code 130 on SIGTERM

Lines 467 and 975 describe 130 as "128 + SIGINT", but SIGTERM also cancels
the context and gives 130, not 143. CUJ 4 says only "non-zero".

### 10. Nit: exit code 2 says "nothing was fetched"

Line 465. That doesn't hold for `ErrTeamNotFound` and `ErrTeamAmbiguous`,
which are only known after a team request has been made.

### 11. Nit: process terms are undefined

Lines 843–844, 1526 and 1563 use "EGM", "Goldfish" and
`brainstorm_progress.md` without explaining them.

### 12. Nit: "line numbers" in Non-Goals needs a pointer

Line 156: "A local cache, line numbers, or stale-data handling" only makes
sense after reading Alternative C. Add a cross-reference.

### 13. Nit: unclear test wording

Lines 1212–1213: "A 30 s wait remaining when only 10 s is left" presumably
means "a computed 30 s wait when only 10 s remain before the deadline".

### Overall

- **No Blockers.** Every section could be paraphrased.
- **Otherwise self-contained.** The document is self-contained apart from
  `op`. The main gaps are internal inconsistencies (findings 1–4), not
  undefined concepts.
