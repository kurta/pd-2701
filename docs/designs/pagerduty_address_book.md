# PagerDuty address-book CLI

*   **Author:** Kurt Andersen
*   **Status:** Implemented (2026-12-28)
*   **Date:** 2026-12-28

--------------------------------------------------------------------------------

## Overview

`pdab` is a Go command-line tool that reads the PagerDuty (PD) REST API and
prints an address book of the account's users. It is written for a one-hour
interview exercise. Working features are taken for granted; the grading
focuses on **error handling and the trade-offs behind each decision**. The
design keeps the feature set small and spends the effort on defined,
documented behavior when something goes wrong.

The tool has two commands:

*   **`list`** prints one row per user: `id`, `name`, `login_email`, `phone`,
    `sms`, `contact_email`. It can be filtered with `--query` or
    `--team-id`. Rows are printed as each page of results arrives.
*   **`detail`** prints every field PD returns for one or more chosen users,
    except the calendar feed URLs (`http_cal_url`, `web_cal_url`), as
    `user_id, field, value` rows.

Data goes to standard output (STDOUT), as aligned columns for people or CSV
for programs. Errors and diagnostics go to standard error (STDERR).

## The Problem

The exercise asks for an address book built on the PD users API:

1.  A way to list all users.
2.  A way to show all the details for a chosen user, naming first name, last
    name, and contact methods (SMS, email, phone).
3.  Whatever testing the author thinks is needed.

Building something that works is not the hard part. The hard part is the
failures and gaps a real API brings:

*   **Rate limits.** PD allows 960 requests per minute per key (or per user,
    for user keys). Over the limit it answers HTTP 429. Its rate-limit headers
    usually say how long to wait, but PD warns that a 429 can arrive without
    them.
*   **Paging.** The list endpoint returns at most 100 users per request.
    Offset paging can skip a user or return one twice if the account changes
    during a run. It cannot go past 10,000 records at all.
*   **Partial failure.** A run can fail on page 5 of 8, or on one ID out of
    ten. The tool has to decide what the user sees in that case, and document
    the decision.
*   **The data doesn't match the spec.** PD stores a single `name` field. No
    first or last name exists in the REST API or in SCIM. It also stores a
    login `email` that is separate from the user's email contact methods.

The tool's answer:

*   Every request goes through one small transport layer. That layer sends
    requests one at a time, applies a timeout, and retries rate limits and
    temporary errors with bounded back-off.
*   Each failure maps to one documented action and exit code.
*   Where the spec and PD's data disagree, the tool shows PD's data as it is
    and says why.

## Goals

*   **List users.** `pdab list` prints one row per user, with the columns
    `id`, `name`, `login_email`, `phone`, `sms`, `contact_email`.
    *   By default it lists every user. `--query` passes text unchanged to
        PD's `query` parameter. `--team-id` limits the list to one team's
        members.
    *   `login_email` is the account's `email` field. The last three columns
        hold the user's actual contact-method values, which the list call
        returns in full at no extra cost.
*   **Filter by team.** `--team-id ID` is passed to PD's `team_ids[]`
    parameter.
    *   An unknown team ID makes PD return **200 with no users, not an
        error**. So the tool first checks that the team exists with one
        `GET /teams/{id}` call.
    *   A 404 there (PD code 6001) is a usage error, "team not found".
        Without this check, a mistyped team would look like an empty team.
    *   Looking teams up by name was dropped for simplicity; see
        Alternative J.
*   **Show user details.** `pdab detail --id-list ID[,ID…]` or `--file PATH`
    (`-` = STDIN) prints every field PD returns for each user except the
    calendar feed URLs, one `user_id, field, value` row per field.
    *   Output can be a table or CSV. In table mode, columns are
        aligned within each user's block only, so widths can change from
        one user to the next.
    *   Email contact methods are labelled as contact emails, kept apart
        from the login email.
*   **Every ID that comes from the user must match `^[A-Za-z0-9]+$`.** This
    covers user IDs from `--id-list` or `--file`, and the team ID from
    `--team-id`.
    *   An ID with any other character is a usage error that names the ID.
        No request is made for any ID, so a run never half-starts.
    *   The ID is rejected, not cleaned up. Stripping characters could turn
        a typo into a different, real user's ID.
    *   This one rule closes every path-injection case found in review:
        *   `..` and `.`, which a proxy could rewrite to `/users/`;
        *   `/` and `?`, which would change the request;
        *   control characters;
        *   a leading `-`.
    *   Every PD ID seen so far is 7 upper-case letters and digits. PD
        doesn't document the format, so the rule is the strictest one that
        still accepts every ID seen.
*   **Reject empty IDs before any request.** Verified live: `GET /users/`
    with an empty ID returns **HTTP 200 and the whole user list**.
    *   A stray comma in `--id-list` or a blank line in the file would
        otherwise send that request, and its response would be parsed as if
        it were one user.
    *   Empty entries are skipped when parsing the list or file. If no IDs
        are left, it is a usage error.
    *   As a second guard, a single-user response with no `user` object is
        treated as a bad response (`ErrDecode`), not as an empty user.
*   **API key.** The tool reads only the `PAGERDUTY_API_TOKEN` environment
    variable. There is no `--api-key` flag; see Alternative I.
    *   The README recommends `op run -- pdab …`. `op` is the 1Password
        command-line tool, and `op run` puts the secret into the environment
        of the command it starts. The key then never appears in shell
        history or in the process list.
*   **Defined failure behavior:**
    *   Every failure produces one plain line on STDERR and a documented
        non-zero exit code.
    *   **STDOUT is complete only when the exit code is 0.** If the reader
        closes the pipe early (for example `pdab list | head`), the shell
        reports exit 141. That is the standard Unix SIGPIPE result, and the
        output was cut short by the reader, not by `pdab`.
    *   `list` streams, so the rows printed before a failure stay on STDOUT.
        STDERR says how many users were printed.
    *   `detail` prints the users that succeeded and reports each failed ID.
*   **Rate-limit and retry handling:**
    *   Requests are sent one at a time, as PD asks.
    *   429 responses and temporary errors (502, 503, 504, network errors,
        timeouts) are retried. The wait is `ratelimit-reset`, clamped to
        1–60 s, or exponential back-off when that header is missing.
    *   Retries stop after 5 attempts or 2 minutes, whichever comes first.
        These limits are constants.
    *   **Circuit breaker.** Once one request runs out of retries, every
        later request in the same run fails at once without waiting. A
        blocked key therefore costs at most one request's 2-minute
        deadline, not 2 minutes per remaining ID.
    *   Each wait is announced on STDERR.
    *   Ctrl-C interrupts any wait.
*   **Paging safeguards:**
    *   Follow `more` until it is false.
    *   Remove duplicate users by `id`.
    *   Stop at PD's 10,000-record cap with "truncated at 10,000 users;
        narrow with --query or --team-id", rather than showing PD's raw
        HTTP 400.
    *   Stop if PD claims more results but returns an empty page.
*   **Testable offline:**
    *   `go test ./...` passes with no network and no API key, against a fake
        PD server. The fake implements offset paging over hand-written
        fixtures and returns scripted failures.
    *   One live paging test runs only when it is asked for and a key is set.
*   **`--stats`** prints a response-time summary to STDERR at the end: call
    count, min/median/max, number of 429s and retries, and total back-off
    time.
*   **A README that a grader can use without reading the code.** It covers
    the departures from the spec, a trade-offs table, an error-handling table
    with exit codes, and the known limitations.

## Non-Goals

*   **Splitting `name` into first and last name.** PD stores one field, and
    any split rule guesses wrong on real names. The README explains this.
*   **An HTTP server or web UI.**
*   **JSON output.**
*   **A local cache, line numbers, or stale-data handling.** PD's `id` is the
    only selector.
*   **Field selection (`--include` / `--exclude`) in `detail`.**
*   **Showing push-notification contact methods in `list`.** `detail` shows
    them.
*   **Printing calendar feed URLs.** PD returns `http_cal_url` and
    `web_cal_url` as top-level user fields when `include[]=calendar_urls` is
    sent. It also returns them unasked when the key belongs to the user being
    fetched. Anyone holding these URLs can read that user's on-call calendar.
    The tool never sends that include, and removes both fields before
    output.
*   **Listing more than 10,000 users for one query.** That is PD's own limit
    on offset paging.
*   **Sending requests in parallel.**
*   **Any write to PD.** The tool only reads.
*   **Looking teams up by name (`--team-name`)** and **an `--api-key`
    flag.** Both were dropped for simplicity; see Alternatives I and J.
*   **Go benchmark tests.** They measure the tool's own code, not PD. Timing
    real calls with `--stats` replaces them.

## Open Questions

*   **What `query` on `/users` matches.** PD's docs only say it filters on records "whose
    name matches the query". All of these are unverified:
    *   whether it also matches email;
    *   whether it matches only the start of a name or anywhere in it;
    *   whether case matters.

    The help text will say only "passed to PagerDuty unchanged".

### Resolved by live tests (2026-12-28)

*   **`detail` output format:** both forms. In table mode, columns are
    aligned within each user's block only.
*   **Includes on `GET /users/{id}`:**
    *   `include[]=contact_methods`, `notification_rules` and `teams` all
        return full records.
    *   Without them, the same fields come back as references with types
        such as `team_reference`, `assignment_notification_rule_reference`
        and `email_contact_method_reference`.
    *   The tool still checks for `_reference` types and warns if any turn
        up. Otherwise a silent change on PD's side would print stubs that
        look like real data.
*   **Bad IDs:** both an ID that doesn't exist (`PZZZZZZ`) and a malformed
    one (`bad id!`, URL-escaped) return **404**, with PD error code 2100
    "Not Found". There is no separate 400 case. An empty ID returns 200 with
    the user list; see Goals.
*   **Unknown team:** `GET /teams/{id}` returns 404 with code 6001 "Team Not
    Found". `GET /users?team_ids[]=<unknown>` returns 200 with no users.

## Critical User Journeys (CUJs)

Messages below use the exact wording from "Messages on STDERR". A
`request id …` shows where PD's real `x-request-id` appears; its value is
illustrative. The tests in file 6 give the exact lines against the fake
server.

### CUJ 1: List everyone

*   **Given**: `PAGERDUTY_API_TOKEN` holds a valid key. The account has 49
    users.
*   **When**: The user runs `pdab list`.
*   **Then**:
    *   49 rows print in aligned columns, with fixed widths. Overlong values
        are cut and end in `>`. IDs are never cut.
    *   The exit code is 0.
    *   STDERR is empty.

### CUJ 2: Look up details for users found in the list

*   **Given**: The user has copied two IDs from `pdab list` output.
*   **When**: The user runs `pdab detail --id-list PABC123,PDEF456`.
*   **Then**:
    *   Each user's fields print as `user_id, field, value` rows, with
        contact emails, phones and SMS numbers in full.
    *   No `http_cal_url` or `web_cal_url` row appears, even when one of the
        users is the owner of the API key.
    *   The exit code is 0.

### CUJ 3: One ID among several is wrong

*   **Given**: One of three IDs doesn't exist.
*   **When**: The user runs `pdab detail --id-list PA,PBAD,PC`.
*   **Then**:
    *   The rows for `PA` and `PC` print.
    *   STDERR shows, in order:
        *   `pdab: detail PBAD: not found (HTTP 404, PD code 2100, request id …)`
        *   `pdab: detail: 1 of 3 IDs failed`
    *   The exit code is 1.

### CUJ 4: Hitting the rate limit

*   **Given**: Other tools sharing the key have used up the minute's quota.
*   **When**: The user runs `pdab list` and PD answers 429 with
    `ratelimit-reset: 20`.
*   **Then**:
    *   STDERR shows
        `pdab: rate limited (HTTP 429); waiting 20s before attempt 2/5: GET /users`.
    *   The request is retried after the wait, and the listing completes.
    *   The exit code is 0.
    *   If the user presses Ctrl-C during the wait, the tool exits at once
        with code 130.

### CUJ 5: The run fails partway through a listing

*   **Given**: `pdab list --page-size 10 --format csv` is running, and PD
    returns 503 on every attempt for page 3.
*   **When**: Retries are exhausted.
*   **Then**:
    *   The 20 rows already printed stay on STDOUT.
    *   STDERR shows four wait lines (`waiting 1s`, `2s`, `4s`, `8s`), then
        `pdab: list incomplete: printed 20 users before error: gave up after
        5 attempts in 15s; last: server error (HTTP 503, request id …)`.
    *   The exit code is 3.
    *   A script using `set -o pipefail` sees the failure.

### CUJ 6: Bad or missing key

*   **Given**: `PAGERDUTY_API_TOKEN` is unset or empty, or holds a revoked
    key.
*   **When**: The user runs either command.
*   **Then**:
    *   If the key is unset, the tool makes no network call, prints
        `pdab: no API key: set PAGERDUTY_API_TOKEN`, and exits 2.
    *   If the key is revoked, the first 401 stops the run with
        `pdab: list: API key rejected (HTTP 401, request id …); check
        PAGERDUTY_API_TOKEN`. No header and no rows print, and the exit code
        is 3.

### CUJ 7: List one team's members

*   **Given**: The account has a team with ID `PTEAM01` and 13 members.
*   **When**: The user runs `pdab list --team-id PTEAM01`. Later they
    mistype it as `--team-id PTEAMO1`, and then as `--team-id PTEAM-01`.
*   **Then**:
    *   The first run prints 13 rows and exits 0.
    *   The second run prints no rows. STDERR shows
        `pdab: list: team not found: PTEAMO1 (HTTP 404, PD code 6001,
        request id …)`, and the exit code is 2. It does not print an empty
        list and exit 0.
    *   The third run makes no request. STDERR shows
        `pdab: invalid team ID "PTEAM-01": IDs may contain only letters and
        digits`, and the exit code is 2.

### CUJ 8: Stray separator in the ID list

*   **Given**: The user types `pdab detail --id-list PA,,PB,`.
*   **When**: The tool parses the list.
*   **Then**:
    *   Empty entries are skipped, and only `PA` and `PB` are fetched.
    *   `GET /users/` (the list endpoint) is never requested.
    *   `pdab detail --id-list ","` is a usage error: `pdab: no IDs given`.
    *   `pdab detail --id-list PA,..` makes no request. It prints
        `pdab: invalid user ID "..": IDs may contain only letters and
        digits`, and exits 2.

### CUJ 9: The key is blocked partway through a long `detail` run

*   **Given**: Another tool sharing the key is using up the whole quota.
    PD answers 429 to every request from the third ID on.
*   **When**: The user runs `pdab detail --file ids.txt` with 10 IDs.
*   **Then**:
    *   The rows for the first two IDs print.
    *   The third ID (`PC`) is retried until its limit runs out (at most 5
        attempts and 2 minutes). PD sends `ratelimit-reset: 16` each time,
        so four lines `waiting 16s before attempt <n>/5: GET /users/PC` are
        printed.
    *   STDERR then shows
        `pdab: detail PC: gave up after 5 attempts in 1m4s; last: rate
        limited (HTTP 429, PD code 2020, request id …)`, followed by
        `pdab: detail: stopped after PC gave up; skipped 7 remaining IDs`.
    *   No request is made for the other 7 IDs, and the run ends at once.
        Without the circuit breaker, the run would have waited up to
        2 minutes for each of them.
    *   The exit code is 3.

## Technical Plan (Architecture)

### Shape of the program

`pdab` is one Go binary that uses only the standard library. It has three
layers. Each one knows nothing about the layer above it.

CSV in both commands is written with `encoding/csv`. A third-party
library (`github.com/gocarina/gocsv`) was considered and rejected; see
Alternatives Considered.

```text
             +-------------------------------------------------+
  argv, env  |  cmd/pdab  (main)                               |
  ---------> |  - parse subcommand + flags (flag.NewFlagSet)   |
             |  - resolve API key, build pd.Client             |
             |  - map typed errors -> exit code (one place)    |
             +---------------+---------------------------------+
                             |  calls
             +---------------v---------------------------------+
             |  internal/pd   (PagerDuty client)               |
             |  ListUsers(ctx, filter, size, onFirst, onPage)  |
             |  GetUser(ctx, id)                               |
             |  GetTeam(ctx, id)                               |
             |        |                                        |
             |  +-----v------------------------------------+   |
             |  | transport: get(ctx, path, query, out)    |   |
             |  | auth header, Accept v2, timeout,         |   |
             |  | serial, retry/back-off, circuit breaker, |   |
             |  | wait messages, timing -> stats           |   |
             |  +-----+------------------------------------+   |
             +--------|----------------------------------------+
                      | HTTPS (base URL injectable)
                      v
               api.pagerduty.com  (or httptest fake PD in tests)

             +-------------------------------------------------+
             |  internal/output  (pure formatting, no HTTP)    |
             |  ListWriter: aligned (fixed widths) or CSV      |
             |  DetailWriter: long form, per-user align or CSV |
             |  cell encoding: label:value;...  with escapes   |
             +-------------------------------------------------+
```

Data flows one way:

1.  `main` parses the command line and builds a `pd.Client`.
2.  The client fetches records from PD.
3.  `main` passes each page or user record to an `output` writer.
4.  The writer prints to STDOUT.

All diagnostics go to STDERR, using the message formats in "Messages on
STDERR" below.

### Command-line interface

```text
pdab list   [--query TEXT] [--team-id ID] [--page-size N]
            [--format table|csv] [--stats]
pdab detail (--id-list ID[,ID ...] | --file PATH|-)
            [--format table|csv] [--stats]
pdab help | -h | --help
```

The API key comes only from the `PAGERDUTY_API_TOKEN` environment variable.

*   **Defaults.** `--format` defaults to `table` (aligned columns), and
    `--page-size` defaults to 100.
*   **Flag parsing.** Each subcommand has its own `flag.FlagSet`. After
    parsing, any argument left over is a usage error. For `detail`, the
    message adds the hint "IDs go in --id-list", which catches
    `detail PABC123`.
*   **`--id-list`.** Split on commas and whitespace, then drop empty
    entries. Duplicates are removed, keeping the first occurrence in input
    order.
*   **`--file`.** Read with `bufio.Scanner`.
    *   Each line is trimmed of whitespace (which includes a trailing `\r`).
    *   Blank lines and lines starting with `#` are skipped.
    *   `-` means read STDIN.
    *   Duplicates are removed the same way as for `--id-list`.
*   **ID checks before any request.**
    *   Every user ID and the `--team-id` value must match `^[A-Za-z0-9]+$`.
    *   Any other ID is a usage error that names it:
        `invalid user ID "<id>": IDs may contain only letters and digits`,
        or the same with `team ID`.
    *   All IDs are checked before the first request.
    *   Because a valid ID contains only letters and digits, it can be put
        into the URL path without escaping.
    *   If no IDs are left after skipping empty entries, it is a usage
        error.
*   **Usage errors.** These rules apply before any network call:
    *   Both `--id-list` and `--file`, or neither, is an error.
    *   `--team-id` given with an empty value is an error, not "no filter".
        The flag set's `Visit` method tells whether the flag was given.
    *   `--page-size` outside 1–100 is an error.
    *   An unknown `--format` is an error.
*   **API key.** Read from `PAGERDUTY_API_TOKEN` only.
    *   The value is trimmed, because `op read` output can end in a newline.
    *   An empty key after trimming is a usage error, and no request is
        made.
    *   The key is only ever written into the `Authorization` header. It
        never appears in any log line or error message.
*   **Help** prints to STDOUT and exits 0 when asked for with `help`, `-h`
    or `--help`.
    After a usage error, the usage text goes to STDERR and the exit code
    is 2.

### Transport layer (`internal/pd`)

Every PD request goes through `get(ctx, path, query, out)`. Commands never
handle a 429 directly.

*   **Fixed headers:** `Authorization: Token token=<key>` and
    `Accept: application/vnd.pagerduty+json;version=2`.
*   **Timeout:** `http.Client{Timeout: 10s}` limits each attempt.
*   **Cancellation:**
    *   A root context comes from
        `signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)`.
    *   Each request is made with that context.
    *   Each back-off sleep also ends when the context is cancelled, so
        Ctrl-C ends a 20-second wait at once.
*   **One request at a time.** No goroutines. The commands loop and call
    `get` one request after another.

**Retry policy:**

| Outcome of one attempt | Action |
| :-- | :-- |
| 2xx | Return the body. Record the latency. |
| 429 | Retry. The wait is chosen in this order: (1) `ratelimit-reset`, if it is an integer; (2) otherwise `Retry-After`, if it is an integer (a generic HTTP header that PD doesn't document); (3) otherwise exponential back-off. A value from (1) or (2) is clamped to 1–60 s. |
| 502, 503, 504 | Retry with exponential back-off. |
| Network error or timeout (not caused by the caller's context) | Retry with exponential back-off. |
| 401 | Stop. Return `ErrAuth`. |
| 403 | Stop. Return `ErrForbidden`. |
| 404 | Stop this request. Return `ErrNotFound`, carrying PD's error code. |
| Any other status | Stop. Return `ErrUnexpectedStatus` with the status, PD's error code and message if the body decodes, otherwise the first 200 bytes of the body. HTTP 500 is not retried: unlike 502–504 it usually means the request itself failed on PD's side, so repeating it is unlikely to help. |

*   **Retry and timing constants.** These are package constants in
    `internal/pd`, not settings:

    | Constant | Value | Meaning |
    | :-- | :-- | :-- |
    | `maxAttempts` | 5 | Attempts per request, including the first. |
    | `requestDeadline` | 2 min | Longest time one request may spend, counted from its first attempt and including waits. |
    | `attemptTimeout` | 10 s | Timeout for one attempt (`http.Client.Timeout`). |
    | `backoffBase` | 1 s | First exponential wait. It doubles each time, so the waits are 1, 2, 4 and 8 s. With 5 attempts no cap is needed. |
    | `resetMin`, `resetMax` | 1 s, 60 s | Clamp applied to `ratelimit-reset` and `Retry-After`. |
    | `maxJitter` | 500 ms | Random extra wait, drawn with `rand.N(maxJitter)`, so it falls in [0, 500 ms). |

    Tests change none of these. They replace only the sleep, jitter and
    clock functions (see "Things tests replace").
*   **Every wait** is the chosen base wait plus jitter, including
    `ratelimit-reset` waits.
*   **Retry limits.** A wait that would pass `requestDeadline`, or that
    would follow the last attempt, isn't started. The request fails at once
    with `ErrRetriesExhausted`, which records the attempt count, the total
    time waited, and the last outcome.
*   **Wait message:** before each wait, one line on STDERR in the "wait"
    format from "Messages on STDERR".

**Circuit breaker.** This keeps a blocked key from costing a long wait for
every remaining request.

*   **State:** the client holds one flag, `tripped`, and the error that
    tripped it. Requests run one at a time, so no locking is needed.
*   **Trips when:** any request ends in `ErrRetriesExhausted`, which means
    429s, 502–504s or network errors outlasted 5 attempts or 2 minutes. A
    404, 401, 403, other status or decode error does not trip it, because
    those describe one request, not the connection to PD.
*   **While tripped:** every later `get` returns `ErrCircuitOpen` at once.
    No request is sent and no wait happens. The error wraps the tripping
    error, so messages can name the cause.
*   **Never resets within a run.** A run takes minutes at most. If PD
    recovers, running the command again is the way to retry. A "half-open"
    probe would add a timer and a state machine to save the user one
    re-run.
*   **Worst case:** a blocked key now costs one request's
    `requestDeadline` (2 minutes) per run, however many IDs are left.
    Before, it could cost 2 minutes per remaining ID.
*   **Effect on the commands:**
    *   `list` already stops on `ErrRetriesExhausted`, so the breaker adds
        nothing there.
    *   `detail` stops as soon as the breaker trips. It reports the
        tripping ID and the number of IDs skipped, and exits 3. It does not
        print one failure line per skipped ID.
*   **Request ID.** The response's `x-request-id` is saved, and every error
    message includes it, for example `request id d24c73b0…`.
*   **Things tests replace:**
    *   the base URL (default `https://api.pagerduty.com`, never changed by a
        flag);
    *   the `http.Client`;
    *   the sleep function, `func(ctx, d) error`;
    *   the jitter function;
    *   the clock that times calls and checks the deadline;
    *   the STDERR writer.

    Tests use `pdtest.Clock`, a fake clock with a matching sleep. The sleep
    records each requested wait, moves the clock forward by that amount, and
    returns at once. Without that link, the deadline rule couldn't be
    tested.

### Typed errors and exit codes

The `pd` package returns these errors, each carrying HTTP status, PD error
code, request ID and attempts where they apply:

*   `ErrAuth`, `ErrForbidden`
*   `ErrNotFound`
*   `ErrRetriesExhausted`
*   `ErrCircuitOpen` (a request was refused because an earlier one ran out
    of retries; it wraps that earlier error)
*   `ErrUnexpectedStatus`
*   `ErrDecode` (the body isn't the JSON shape expected, including a
    single-user response with no `user` object)
*   `ErrPagingCap`
*   `ErrPagingStalled`
*   `ErrTeamNotFound`

`main` maps them with `errors.As` / `errors.Is`, in one function:

| Exit code | Meaning | Errors that produce it |
| :-- | :-- | :-- |
| 0 | Success. STDOUT is complete. | none |
| 1 | Partial failure: `detail` ran through every ID, and at least one failed. | `ErrNotFound`, `ErrUnexpectedStatus` or `ErrDecode` for one ID in `detail` |
| 2 | Usage error: nothing was fetched, or the input named something that doesn't exist. | flag errors, an ID with a character outside `[A-Za-z0-9]` (`usageError` or `ErrInvalidID`), missing key, no IDs, an unreadable `--file`, `ErrTeamNotFound` |
| 3 | Fatal error: the run stopped. STDOUT may hold a partial `list` or some `detail` blocks. | `ErrAuth`, `ErrForbidden`, `ErrRetriesExhausted`, `ErrCircuitOpen`, `ErrPagingCap`, `ErrPagingStalled`, a STDOUT write error, and in `list` also `ErrUnexpectedStatus`, `ErrDecode` and `ErrNotFound` |
| 130 | Interrupted with Ctrl-C (128 + SIGINT). SIGTERM also exits 130, so there is one code for "interrupted". | context cancelled |
| 141 | The reader closed the pipe (128 + SIGPIPE). Set by the operating system, not by `pdab`. | none: Go's runtime ends the process when a write to a closed STDOUT pipe fails |

**Exit 141.** Go ends a program with SIGPIPE when a write to STDOUT or
STDERR fails because the pipe's reader has gone, as in
`pdab list | head -3`. The design accepts this standard Unix behavior
instead of catching the signal. Shells don't report it unless asked: with
`set -o pipefail` the pipeline's status is 141, and `${PIPESTATUS[0]}` shows
it in bash. The README says that 141 means the reader stopped early, not
that `pdab` failed.

Per-ID errors in `detail`:

*   `ErrNotFound`, `ErrUnexpectedStatus` and `ErrDecode` describe one user.
    They are reported for that ID, and the loop moves on to the next ID.
*   `ErrAuth` and `ErrForbidden` stop the whole run with exit 3, because
    every later ID would fail the same way.
*   `ErrRetriesExhausted` trips the circuit breaker. The loop reports that
    ID, then stops. The remaining IDs are counted as skipped in one line,
    and the exit code is 3.
*   A cancelled context (Ctrl-C) stops the loop at once with exit 130. It is
    never reported as a per-ID failure.
*   If every ID failed with a per-ID error, the exit code is 1, with no
    rows printed. The rule for 1 is "some or all IDs failed, but the run
    itself completed".

### Messages on STDERR

Every message starts with `pdab: `. This table is the single source for
their wording. The CUJs quote it, and the tests compare against it. Values
in `<>` are filled in. `<cause>` is the error's own text, as described after
the table.

| Name | Exact text | Printed by | When |
| :-- | :-- | :-- | :-- |
| wait | `pdab: <reason>; waiting <N>s before attempt <next>/5: GET <path>` | transport | Before each back-off wait. `<N>` is the base wait in whole seconds, before jitter is added: the clamped `ratelimit-reset` or `Retry-After` value, or the back-off step (1, 2, 4, 8). `<next>` is the attempt about to be made. `<path>` has no query string. |
| list incomplete | `pdab: list incomplete: printed <n> users before error: <cause>` | `runList` | `list` fails after printing the header, including a stalled first page (`printed 0 users`). |
| list failed | `pdab: list: <cause>` | `runList` | `list` fails before the header is printed, including a team check failure. |
| detail ID failed | `pdab: detail <id>: <cause>` | `runDetail` | One ID failed. Printed for the tripping ID too. |
| detail summary | `pdab: detail: <k> of <m> IDs failed` | `runDetail` | At the end, when at least one ID failed and the run completed. |
| detail write failed | `pdab: detail: <err>` | `runDetail` | Writing to STDOUT failed with an error other than a closed pipe. |
| detail stopped | `pdab: detail: stopped after <id> <why>; skipped <k> remaining IDs` | `runDetail` | The run stopped early. `<why>` is `gave up` for `ErrRetriesExhausted` or `ErrCircuitOpen`, and `was rejected` for `ErrAuth` or `ErrForbidden`. The line is left out when no IDs remain. |
| usage | `pdab: <problem>`, then a blank line and the usage text | `run` | Any usage error. `<problem>` is one of the texts listed below. |
| reference warning | `pdab: detail <id>: <field> came back as references; details may be incomplete` | `runDetail` | `FlattenUser` reports reference stubs. `<field>` is `contact_methods`, `teams` or `notification_rules`. |
| interrupted | `pdab: interrupted` | `run` | Ctrl-C or SIGTERM. Nothing else is printed for the error itself. |

**Usage problems** (`<problem>` in the usage row). Each is a `usageError`
and exits 2:

*   `no API key: set PAGERDUTY_API_TOKEN`
*   `no IDs given`
*   `use exactly one of --id-list or --file`
*   `--team-id is empty`
*   `--page-size must be 1-100, got <n>`
*   `--format must be table or csv, got "<f>"`
*   `invalid user ID "<id>": IDs may contain only letters and digits`
    (and the same with `team ID`)
*   `unexpected argument "<arg>"`, with `; IDs go in --id-list` added for
    `detail`
*   `cannot read --file "<path>": <err>`
*   `unknown command "<cmd>"`, or `no command given`
*   any error text from Go's `flag` package, unchanged (for example
    `flag provided but not defined: -x`)

The usage text that follows is free-form and is not compared by tests.

**Order of STDERR lines.** On any failure, the error's own line comes first,
then the `stats:` lines if `--stats` was given.

`<cause>` comes from the typed error's `Error()` method:

| Error | Text |
| :-- | :-- |
| `ErrNotFound` (user) | `not found (HTTP 404, PD code 2100, request id <rid>)` |
| `ErrTeamNotFound` | `team not found: <id> (HTTP 404, PD code 6001, request id <rid>)` |
| `ErrAuth` | `API key rejected (HTTP 401, request id <rid>); check PAGERDUTY_API_TOKEN` |
| `ErrForbidden` | `API key lacks permission (HTTP 403, PD code <c>, request id <rid>)` |
| `ErrRetriesExhausted` | `gave up after <a> attempts in <t>; last: <last>`. `<last>` is `rate limited (HTTP 429<meta>)`, `server error (HTTP <s><meta>)` or `network error: <err>`. |
| `ErrCircuitOpen` | `not sent: an earlier request gave up (<text of the tripping error>)` |
| `ErrUnexpectedStatus` | `unexpected response (HTTP <s><meta>)`, followed by `: <text>` when there is text. `<text>` is PD's error message if the body is PD's JSON, otherwise the first 200 bytes of the body. |
| `ErrDecode` | `bad response from PagerDuty (HTTP <s><meta>): <detail>`. `<detail>` is `no "user" object`, `no "team" object`, `body over 10 MiB`, or the `encoding/json` error text. |
| `ErrInvalidID` | `invalid ID "<id>"` (only reachable when a caller skips the command-line check) |
| `ErrPagingCap` | `truncated at 10,000 users; narrow with --query or --team-id` |
| `ErrPagingStalled` | `PagerDuty reported more users but sent an empty page at offset <o>` |

Rules for the table:

*   `<meta>` is `, PD code <c>` if the body has a PD error code, followed
    by `, request id <rid>` if the response had an `x-request-id`. Either
    part, or both, can be absent.
*   Examples:
    *   `unexpected response (HTTP 500, PD code 2001, request id ab12):
        Internal Server Error`
    *   `unexpected response (HTTP 500): <html><body>oops</body></html>`
*   `<t>` is the total time actually slept (`Waited`, jitter included),
    rounded to the second and printed in Go's `time.Duration` format, such
    as `15s` or `1m4s`.
*   `<reason>` in the wait line is `rate limited (HTTP 429)`, `server error
    (HTTP <s>)` or `network error`.
*   `<err>` for a network error is the inner error of Go's `*url.Error`
    (for example `context deadline exceeded (Client.Timeout exceeded while
    awaiting headers)`), so the URL and its query string are never printed.
*   In `<text>` and `<detail>`, every control character becomes a space.
*   No message ever contains the API key or the `Authorization` header.

### `list`: streaming pages

```text
check team exists (if --team-id)                  # 1 request
offset = 0; seen = set(); printed = 0; header = false
loop:
    limit = min(pageSize, 10000 - offset)
    if limit <= 0: fail ErrPagingCap
    page = GET /users?include[]=contact_methods&limit=&offset=[&query=][&team_ids[]=]
    if not header: onFirstPage(); header = true    # prints the header; runs even for an empty page
    new = [u for u in page.users if u.id not in seen]; add their ids to seen
    if new: onPage(new)                            # prints rows, flushes STDOUT; printed += len(new)
    if not page.more: break
    if len(page.users) == 0: fail ErrPagingStalled
    offset += len(page.users)
```

*   **Offset.** It advances by the number of users actually returned, not
    by `limit`. If PD returns fewer users than asked for, the next page
    then starts in the right place.
*   **On failure:** the rows already printed stay. STDERR gets the "list
    incomplete" message (or "list failed" if no header was printed), and
    the exit code is 3.
*   **Two callbacks.** `ListUsers` calls `onFirstPage` exactly once, after
    the first successful response and before any `onPage` call, even when
    that page is empty. `runList` prints the header there. `onPage` is
    called only with a non-empty page, after duplicates are removed, so a
    page made entirely of duplicates prints nothing.
*   **An empty first page with `more=true`** prints the header, then fails
    with `ErrPagingStalled`, so STDERR shows "list incomplete: printed 0
    users …".
*   **Zero users** (empty account, or no match): the header still prints,
    and the exit code is 0. A team that exists but has no members also
    prints just the header.
*   **Team check:** with `--team-id`, `GET /teams/{id}` runs first. A 404
    returns `ErrTeamNotFound`. Any other error stops the run the same way
    a list error does.

### List row format

*   **Columns, in order:** `id`, `name`, `login_email`, `phone`, `sms`,
    `contact_email`.
*   **Contact cells.** Built from `contact_methods`, keeping PD's order:
    *   Types `phone_contact_method`, `sms_contact_method` and
        `email_contact_method` map to the last three columns.
    *   Push methods and unknown types are skipped.
*   **Cell grammar:**
    *   `cell = entry *(";" entry)` and `entry = esc(label) ":" esc(value)`.
    *   `esc` puts `\` before every `\`, `;` and `:`.
    *   Tabs, CR and LF in a value become a single space.
    *   An empty label gives `:value`.
*   **Phone and SMS values:**
    *   `+<country_code> <address>` when `country_code` is a positive
        integer.
    *   Otherwise the address alone, never `+0`.
*   **Table mode:**
    *   Fixed widths, counted in runes: `name` 24, `login_email` 32,
        `phone` 24, `sms` 24, `contact_email` 32.
    *   A longer value is cut to width−1 runes followed by `>`.
    *   `id` is printed at its full length, padded to 7, and never cut.
    *   Columns are separated by two spaces. An empty cell prints `-`.
    *   Each row is written directly to STDOUT, without `text/tabwriter`,
        because tabwriter holds all output until it is flushed.
*   **CSV mode:**
    *   `encoding/csv` with the same columns and a header row.
    *   No truncation. Empty cells are empty strings.
    *   The writer is flushed after every page.
*   **Broken pipe.** When the reader closes the pipe (for example
    `pdab list | head`), Go's runtime ends the process with SIGPIPE, and
    the shell sees exit 141. `pdab` does not catch it. Any other STDOUT
    write error, such as a full disk, is fatal (exit 3).

### `detail`: long form

For each ID in input order:

1.  Request
    `GET /users/{id}?include[]=contact_methods&include[]=notification_rules&include[]=teams`.
2.  Decode the `user` object into `map[string]any`, so that every field PD
    returns is kept, including the undocumented ones (`billed`, `locale`,
    `coordinated_incidents`).
3.  **Remove the calendar feed URLs.** PD returns them as two top-level
    fields, `http_cal_url` and `web_cal_url`. It does so when
    `include[]=calendar_urls` is sent, and also unasked when the key belongs
    to the user being fetched. The tool never sends that include.
    *   It deletes the keys `http_cal_url` and `web_cal_url` wherever they
        appear, at any depth.
    *   As a backstop, it also deletes any key named `calendar_urls`, in
        case PD ever nests them under that name.
4.  **Check for references.** If any object in `contact_methods`, `teams`
    or `notification_rules` has a `type` ending in `_reference`, print the
    "reference warning" message on STDERR. Still print what came back.
5.  **Flatten into rows** of `(user_id, field, value)`:
    *   Scalars become one row each. `null` becomes an empty value,
        booleans `true` / `false`, and numbers as JSON prints them.
    *   Objects become dotted paths: `teams[0].name`.
    *   An empty list prints one row with the value `[]`, so the reader can
        tell it apart from a field that is missing.
    *   **Contact methods are regrouped by type, so contact emails are kept
        apart from the login email.**
        *   The login email is `login_email`.
        *   Contact methods appear as `contact_email[i].*`, `phone[i].*`,
            `sms[i].*` and `push[i].*`, where `i` counts within that type.
        *   An unknown type becomes `contact_method.<type>[i].*`.
6.  **Row order:**
    1.  `id`, `name`, `login_email`
    2.  `contact_email[*]`, `phone[*]`, `sms[*]`, `push[*]`
    3.  every other field, sorted by path
7.  **Output:**
    *   **CSV:** one header row `user_id,field,value`, then all users'
        rows.
    *   **Table:**
        *   Each user is one block.
        *   Column widths are computed from that block's rows only, so
            widths can differ between users.
        *   Blocks are separated by a blank line.
        *   Values aren't truncated.
        *   Each block is written as soon as that user arrives.

### `--stats`

The transport records each attempt's duration, measured from sending the
request until the full body has been read.

At the end of the run, the summary is printed to STDERR, with every line
starting `stats:`. This also happens after a failure or Ctrl-C, as long as
at least one attempt was made.

```text
stats: requests=6 attempts=7 ok=6 retried=1 (429=1, 5xx=0, network=0)
stats: ok latency min=212ms median=240ms max=611ms
stats: backoff total=21.3s
```

*   **Latency** covers successful (2xx) attempts only, as decided.
*   **The median** of an even count is the mean of the two middle values.
*   **When there were no successful attempts,** the latency line says
    `n/a`.

### Testing architecture

*   **Fake PD (package `internal/pd/pdtest`).** An `httptest.Server` that
    implements offset paging over fixture users. Both the `internal/pd`
    tests and the `cmd/pdab` tests use it:
    *   `/users` supports `offset`, `limit`, `more`, `query` (substring,
        ignoring case) and `team_ids[]`.
    *   `/users/{id}` returns full records or references, depending on
        `include[]`.
    *   `/teams/{id}` is served, with the 404 code 6001 for unknown teams.
    *   A script hook makes chosen requests return a chosen status, headers,
        body or delay.
*   **Fixtures** are written by hand, with invented names, emails and
    phone numbers, and stored under `internal/pd/pdtest/testdata/`. Their
    shapes copy what the live probes returned. Nothing is copied from the
    live account.
*   **Offline tests** check each transport rule in the retry table, the
    circuit breaker, the paging rules, the team check, ID parsing and
    validation, the cell round trip, and the detail flattening order. Tests
    run with a fake clock and a sleep that returns at once, so they finish
    in about a second.
*   **Live test** (`//go:build live`). It reads the key from
    `PAGERDUTY_API_TOKEN` and runs `ListUsers` with page size 7.
    *   It checks that the number of unique IDs equals the `total` from a
        `total=true` request.
    *   It checks that more than one page was fetched.
    *   Run it with `go test -tags live ./internal/pd`.

## Alternatives Considered

### Alternative A: Split `name` into first and last name

*   **Pros**: Matches the spec's wording ("First name, Last name") directly.
    Allows sorting by surname.
*   **Cons**: PD stores one `name` field; the REST API has nothing else, and
    SCIM supports only `displayName`. Any rule guesses. Splitting on the last
    space gets these wrong:
    *   suffixes ("King Jr.")
    *   single-word names and bot accounts
    *   multi-part surnames ("van der Berg")
    *   family-name-first order
    *   labels inside the name ("Jane Smith (Ops)")
*   **Reason for Rejection**: Rejected by author: showing a guessed split as
    PD data would be wrong for some real users. The tool shows `name` as
    stored, and the README explains the departure from the spec.

### Alternative B: HTTP server with a clickable table, and JSON output

*   **Pros**: Easier to demo by clicking. JSON is easy for other programs to
    read.
*   **Cons**: A server needs its own error paths (handler failures, ports,
    timeouts) that have nothing to do with the PD client. JSON is a third
    output format to test.
*   **Reason for Rejection**: Rejected by author: simplicity. The time goes
    into the error handling being graded, not into more ways to show the
    same data.

### Alternative C: Local cache, numbered listings and line-number selection

*   **Pros**: Users pick people by short line numbers instead of copying
    IDs. `detail` could read cached data with no API call.
*   **Cons**:
    *   The cache needs a staleness rule (15 minutes was proposed) and a
        forced-refresh option.
    *   Listings need a counter, plus file locking if two runs overlap.
    *   PD doesn't promise a stable order, so a line number is only valid
        against a saved listing.
*   **Reason for Rejection**: Rejected by author: too complex for what it
    gives. PD's `id` is already a stable identifier, so it is the only
    selector.

### Alternative D: `--include` / `--exclude` field selection in `detail`

*   **Pros**: Users can narrow long output.
*   **Cons**:
    *   It needs a fixed field vocabulary, and PD returns undocumented
        fields (`billed`, `locale`, `coordinated_incidents`).
    *   It needs rules for unknown field names, and for a field that is
        both included and excluded.
*   **Reason for Rejection**: Rejected by author: `detail` prints every field
    except the calendar feed URLs. Long-form output (`user_id,field,value`) can be
    filtered with `grep` or `awk`.

### Alternative E: Buffer `list` output and print only on full success

*   **Pros**: STDOUT is either complete or empty, so it can never be
    mistaken for a complete list. Aligned columns can be sized to the data
    instead of fixed widths.
*   **Cons**: A failure on page 5 throws away four pages of good data. With
    up to 10,000 users, the user waits for the whole run before seeing
    anything.
*   **Reason for Rejection**: Rejected by author: partial output is more
    useful than none. The exit code (3), plus the "list incomplete" line on
    STDERR, tells scripts the output is incomplete.
    Fixed widths with `>` truncation replace sizing columns to the data.

### Alternative F: Contact-method counts in `list`, resolved only in `detail`

*   **Pros**: A narrow table. This was first proposed on the belief that each
    contact method needed its own API call.
*   **Cons**: The live probe showed that `include[]=contact_methods` returns
    full contact-method records inside the list response, at no extra cost.
    Counts would throw away data the tool already has.
*   **Reason for Rejection**: Rejected by author after the live probe: `list`
    shows the actual values.

### Alternative G: One CSV row per contact method (`list --long`)

*   **Pros**: Plain CSV with no grammar inside a cell. Each value can be read
    with any CSV parser.
*   **Cons**: One user takes several rows, so "one row per user" no longer
    holds. Counting or sorting users needs grouping first.
*   **Reason for Rejection**: Rejected by author for `list`: one row per user,
    with `label:value;…` cells under a documented grammar and round-trip
    test. `detail` uses long form, so it needs no inner cell encoding.

### Alternative H: Positional IDs for `detail` (`pdab detail PA PB`)

*   **Pros**: The shortest command to type.
*   **Cons**: Go's `flag` package stops parsing at the first non-flag
    argument. `detail PA --format csv` would send `--format` and `csv` to PD
    as IDs and produce two confusing 404s.
*   **Reason for Rejection**: Rejected by author: IDs go in `--id-list`
    (comma- or whitespace-separated) or `--file`. A leftover positional
    argument is a usage error.

### Alternative I: An `--api-key` flag that overrides the environment variable

*   **Pros**: Convenient for a one-off run with a different key.
*   **Cons**:
    *   While the tool runs, the key is visible to other users on the
        machine in the process list (`ps`), and on screen during screen
        sharing.
    *   Typed literally, it is also saved in shell history.
    *   It adds a precedence rule, and tests for it.
*   **Reason for Rejection**: Rejected by author for simplicity. An earlier
    draft kept this flag. The tool reads only `PAGERDUTY_API_TOKEN`, and the
    README recommends `op run -- pdab …`. A one-off key can be given as
    `PAGERDUTY_API_TOKEN=… pdab list`.

### Alternative J: Looking teams up by name (`--team-name`)

*   **Pros**: Users can type a team's name instead of copying its ID.
*   **Cons**:
    *   It needs a matching rule. PD's `query` on `/teams` is undocumented,
        so "exactly one result" makes `ops` ambiguous whenever "DevOps"
        exists.
    *   It needs an ambiguity error that lists candidates, a paged team
        search, a second exit-code path, and tests for each.
*   **Reason for Rejection**: Rejected by author for simplicity. An earlier
    draft had this flag. `--team-id` is the only team filter. A user can
    find a team's ID in the PD web UI.

### Alternative K: `github.com/gocarina/gocsv` for CSV output

*   **Pros**: Column names and order are declared once in struct tags.
*   **Cons**:
    *   Quoting and escaping come from `encoding/csv` underneath, so gocsv
        adds nothing there.
    *   It doesn't handle the tool's own `label:value` cell grammar.
    *   `Marshal` writes a whole slice, which works against per-page
        streaming.
    *   It doesn't fit `detail`'s three fixed columns.
    *   It adds a third-party dependency to an interview submission.
*   **Reason for Rejection**: Rejected by author: `encoding/csv` in both
    commands.

### Alternative L: The official `github.com/PagerDuty/go-pagerduty` library

*   **Pros**: Ready-made client with typed models, paging helpers and
    broader API coverage.
*   **Cons**: Its retry, back-off and paging behavior are the library's own
    and hidden from the reader. The grading is about exactly that behavior.
    It also adds a large dependency for the three endpoints the tool uses
    (`/users`, `/users/{id}`, `/teams/{id}`).
*   **Reason for Rejection**: Rejected by author: a hand-written client
    keeps retries, timeouts and paging visible and testable.
    The README names the library and says why it wasn't used.

### Alternative M: Go benchmark tests to measure PD's rate limits

*   **Pros**: Uses Go's built-in benchmark tooling.
*   **Cons**:
    *   Go benchmarks measure the tool's own code, not PD.
    *   Measuring PD's limit means deliberately hitting it, which can lock
        out the test key during the interview.
    *   PD already documents the limit (960 requests/minute) and returns it
        in `ratelimit-limit`.
*   **Reason for Rejection**: Rejected by author: replaced by timing real
    calls, reported with `--stats`.

### Alternative N: Re-list everyone instead of fetching users by ID, when that would take fewer calls

*   **Pros**: For large selections, `ceil(total/100)` list calls can cost
    less than one call per ID. For example, 5,000 IDs take 5,000 calls one
    way and about 50 the other.
*   **Cons**: A second code path with its own tests, for a cost that matters
    only at sizes this tool won't see.
*   **Reason for Rejection**: Rejected by author: at 960 requests/minute,
    the extra code isn't worth it. The README lists the per-ID cost as a
    known limitation.

### Alternative O: Sending requests in parallel

*   **Pros**: A faster `detail` for many IDs.
*   **Cons**:
    *   PD asks for requests to be sent one at a time per token.
    *   Parallel requests reach the rate limit sooner.
    *   429 handling becomes shared state between goroutines.
*   **Reason for Rejection**: Rejected by author: requests are sent one at a
    time, following PD's guidance.

### Alternative P: No circuit breaker (each `detail` ID retries on its own)

*   **Pros**: Simpler. A short PD outage that clears up during the run
    costs only the IDs fetched during the outage.
*   **Cons**: When the key is blocked, every remaining ID spends up to the
    full 2-minute deadline. Ten IDs could take 20 minutes before the run
    gives up.
*   **Reason for Rejection**: Rejected by author: a run should give up once,
    not once per ID. The earlier review had argued against a breaker; the
    author overrode that. A half-open breaker (one probe request after a
    cool-down) was also considered and rejected, because re-running the
    command does the same job with no extra state.

### Alternative Q: Strip bad characters from user-supplied IDs

*   **Pros**: A pasted ID with stray punctuation still works.
*   **Cons**: Stripping can turn a typo into a different, real ID. For
    example `PA-BC12` becomes `PABC12`, which may be someone else.
*   **Reason for Rejection**: Rejected by author: an ID with a character
    outside `[A-Za-z0-9]` is a usage error that names it.

--------------------------------------------------------------------------------

## Non-Functional Requirements

*   **Security & privacy:**
    *   The API key comes only from `PAGERDUTY_API_TOKEN`.
    *   The key is written only into the `Authorization` header. It is never
        logged or echoed, and never appears in an error message.
    *   The calendar feed URLs (`http_cal_url`, `web_cal_url`) are never
        requested, and are removed at any depth before output, because they
        work as credentials.
    *   Every user-supplied ID must match `^[A-Za-z0-9]+$`, so no input can
        change the request path or query.
    *   Test fixtures are written by hand. No real names, emails or phone
        numbers from the live account are committed.
*   **Performance:**
    *   Listing N users costs `ceil(N/100)` requests, plus 1 for a team
        filter.
    *   `detail` costs one request per unique ID.
    *   **Worst case when PD is failing:** one request's 2-minute deadline
        per run, because the circuit breaker stops every later request.
    *   At 960 requests/minute, a 49-user account uses a small fraction of
        the quota.
    *   Memory grows only with the set of user IDs seen so far, which is
        used to remove duplicates. Rows aren't held.
*   **Rollout & rollback:** none. This is a standalone read-only binary.

--------------------------------------------------------------------------------

### Additional Resources

*   [`docs/pagerduty-api-notes.md`](../pagerduty-api-notes.md): rate
    limits, paging, name fields, and two rounds of live probe results.
*   [`concepts_brief.md`](../../concepts_brief.md): EGM brainstorm output with
    the merged Goldfish review.
*   [`docs/reviews/`](../reviews/README.md): the EGM review reports (Stages
    5–9, three rounds of Stage 9) and the fixes applied after each.
*   PD docs:
    [rate limits](https://docs.pagerduty.com/developer/rest-api-rate-limits),
    [pagination](https://docs.pagerduty.com/developer/pagination),
    [list users](https://docs.pagerduty.com/developer/api/reference/rest/users/list-users),
    [get user](https://docs.pagerduty.com/developer/api/reference/rest/users/get-user).

### Future Improvements

*   **Read `ratelimit-remaining` ahead of time.** Slow down before PD sends a
    429, instead of reacting after one.
*   **Go past the 10,000-user cap.** Split the request with filters (for
    example by team), or use cursor paging if PD adds it to `/users`.
*   **Display width for wide characters.** Count East Asian wide characters
    as two columns when aligning, using a library such as `go-runewidth`.
*   **Guard against CSV formula injection (`--csv-safe`).** An opt-in flag
    that puts a `'` before any CSV cell starting with `=`, `+`, `-`, `@`,
    tab or carriage return, so a spreadsheet shows the text instead of
    running it as a formula. It is opt-in because it changes the data: every
    `+1 555…` phone value would gain a `'`, which breaks scripts that read
    the CSV.
*   **EU accounts.** Add a `--region eu` option for `api.eu.pagerduty.com`
    (unverified host).

--------------------------------------------------------------------------------

## Detailed Implementation Plan

The module is `pdab`, built with Go 1.27 (the installed toolchain). Only the
standard library is used. There are no third-party dependencies, so there is
no `go.sum`.

### Staging: what to cut if time runs short

The exercise is timed at about an hour, and this plan is larger than that.
The work is split into tiers so the parts the grader weighs most are
built first.

*   **Tier 1 (must ship).** The transport with every row of the retry
    table, the constants and the circuit breaker; list paging with the
    paging safeguards; `detail` by `--id-list` with ID validation; table
    output for `list`; CSV output for both commands; `detail` in table
    mode, unaligned (rows of `user_id  field  value` with two-space
    separators); the exit-code mapper; the offline transport, paging and
    CLI tests; and the README apart from the sections named in Tier 2.
*   **Tier 2 (should ship).** The calendar-field removal tests, the
    reference-stub warning, `detail` in table mode aligned per user, the
    README's error-handling and trade-offs tables, and both live tests
    (files 19 and 19a).
*   **Tier 3 (cut first, in this order).** Each cut removes the flag, its
    checks, its messages and its tests. Internal plumbing that carries the
    value through (struct fields, query parameters, the fake's handling)
    may stay. What goes with each cut:
    1.  `--team-id`:
        *   the flag, `listOptions.TeamID`, the empty check and the
            `team` kind of `checkIDs`, with its usage text;
        *   file 11, file 17, `ErrTeamNotFound` and its exit-code row;
        *   the tests for CUJ 7, `--team-id ""` and the team-check
            failure;
        *   smoke step 4.

        `ListFilter.TeamID`, `team_ids[]`, the fake's team handling and the
        `PTEAM01` fixture members may stay.
    2.  `--stats`:
        *   the flag, the `Stats bool` fields, `run` step 7;
        *   file 12's `Summary` and file 18's text checks (the counters
            stay, because the transport records into them);
        *   the "`--stats` after a failure" test and smoke step 2.
    3.  `--file`:
        *   the flag, `readIDFile`, the `stdin` and `open` parameters of
            `parseDetail`, `runEnv.Open`;
        *   the "cannot read --file" and "use exactly one of" messages;
        *   the "both sources", "neither" and missing-path tests (CUJ 9
            then uses `--id-list`);
        *   the README pipe example.

        `--id-list` becomes required. When it is missing, the error is
        `no IDs given`.
    4.  `DecodeCell` and its round-trip test. The grammar stays documented.
    5.  The golden files. They are replaced by exact-string checks of three
        lines: the `list` table header, one `list` row with a truncated
        name, and one `detail` CSV row.
    6.  The 85% coverage gate.

A cut item is listed in the README under "Known limitations" as not built.

### Phases

Each phase ends with `go build ./... && go test ./...` passing before the
next one starts. The file numbers refer to the list below.

1.  **Transport, stats and fake PD:** files 1, 2, 7, 8, 9, 12, 13, 14,
    15, 18, and the fixtures in file 20. Stats is here because the
    transport records into it.
2.  **Endpoints:** files 10, 11, 16, 17.
3.  **Output:** files 21–26, including 24a.
4.  **Command line:** files 3, 4, 5, 6.
5.  **Docs and live check:** files 19 and 19a, 27, 28, then the manual
    smoke run in the Verification Plan.

### Target Files to Create/Modify

#### 1. `./go.mod` (Create)

*   **Type / Scope**: Build configuration.
*   **Proposed Changes**: `module pdab` and `go 1.27`, with no `require`
    lines. It defines the module so `internal/` packages resolve and
    `go test ./...` works.

#### 2. `./.gitignore` (Create)

*   **Type / Scope**: Repository configuration.
*   **Proposed Changes**: Ignore the built binary (`/pdab`) and
    `coverage.out`, so build outputs aren't committed.

#### 3. `./cmd/pdab/main.go` (Create)

*   **Type / Scope**: Go binary entry point.
*   **Proposed Changes**:
    *   `main()` does three things:
        1.  builds the root context with `ctx, stop :=
            signal.NotifyContext(context.Background(), os.Interrupt,
            syscall.SIGTERM)` and `defer stop()`;
        2.  calls `run(ctx, env)` with an `env` holding `os.Args[1:]`,
            `os.Getenv`, `os.Open` (wrapped to return `io.ReadCloser`),
            `os.Stdin`, `os.Stdout`, `os.Stderr`, and a zero `pd.Hooks`;
        3.  calls `stop()`, then passes `run`'s return value to `os.Exit`.
    *   **`type runEnv struct{ Args []string; Getenv func(string) string;
        Open func(string) (io.ReadCloser, error); Stdin io.Reader; Stdout,
        Stderr io.Writer; Hooks pd.Hooks }`.** `Hooks` (file 7) carries the
        test replacements for the base URL, HTTP client, sleep, jitter and
        clock. `main` passes a zero value, so production uses the defaults.
        There is no package-level `baseURL` variable.
    *   **`var errDetailPartial = errors.New("detail: some IDs failed")`**
        is declared in this file.
    *   **`run(ctx, env runEnv) int`:**
        1.  Dispatch on `Args[0]`:
            *   `list` and `detail` parse their flags and run.
            *   `help`, `-h` and `--help` print the top-level usage to
                STDOUT and return 0.
            *   An unrecognised first argument gives the usage problem
                `unknown command "<cmd>"`, and no arguments give `no command
                given`.
        2.  If parsing returns `flag.ErrHelp` (from `pdab list -h`), print
            that subcommand's usage to STDOUT and return 0. Each command
            has a hand-written usage string (`listUsage`, `detailUsage`,
            `topUsage`); the flag set's output stays `io.Discard`.
        3.  If parsing returns a `usageError`, print `pdab: <problem>`, a
            blank line and the usage to STDERR, and return 2.
        4.  Read the API key (`apiKey`, file 4). A missing key is a usage
            error, handled as in step 3.
        5.  Build the client with `pd.New(key, env.Stderr, env.Hooks)` and
            run the command.
        6.  If `errors.Is(err, context.Canceled)`, print `pdab:
            interrupted`.
        7.  If `--stats` is set and at least one attempt was made, print
            `client.Stats().Summary()` lines to STDERR. This comes after
            any error line.
        8.  Return `exitCode(err)`.
    *   **`runList(ctx, opts, client, stdout, stderr) error`:**
        1.  If `--team-id` was given, call `client.GetTeam`. On error,
            print "list failed" (unless cancelled) and return it.
        2.  Create an `output.ListWriter` for the chosen format.
        3.  Call `client.ListUsers` with two callbacks:
            *   `onFirstPage` writes the header and sets `headerPrinted`;
            *   `onPage` writes the rows, adds them to `printed`, and
                flushes.
        4.  On error: if `errors.Is(err, context.Canceled)`, print nothing
            and return it. Otherwise print "list incomplete" if
            `headerPrinted`, or "list failed" if not, and return it. This
            includes a STDOUT write error from either callback: its text is
            the `<cause>`, and `printed` counts only rows from earlier
            pages.
    *   **`runDetail(ctx, opts, client, stdout, stderr) error`:**
        1.  Create an `output.DetailWriter` and call `Begin()`, so the CSV
            header prints even when every ID fails.
        2.  For each ID, in order, call `client.GetUser`:
            *   **Context cancelled:** stop at once and return `ctx.Err()`.
                No per-ID line is printed.
            *   **`ErrNotFound`, `ErrUnexpectedStatus` or `ErrDecode`:**
                print "detail ID failed" and go on to the next ID.
            *   **`ErrRetriesExhausted`, `ErrCircuitOpen`, `ErrAuth` or
                `ErrForbidden`:** print "detail ID failed". If any IDs
                remain, also print "detail stopped" with the matching
                `<why>` and the number left. Then call `Flush()` and return
                the error (exit 3).
            *   **Any other error** (for example `ErrInvalidID`): print
                "detail ID failed" and return it.
            *   **Success:** call `output.FlattenUser`, print one
                "reference warning" per field it names, and write the
                block.
        3.  Call `Flush()`.
        4.  **A STDOUT write error** from `Begin`, `User` or `Flush` ends
            the loop at once. Print "detail write failed" and return the
            error (exit 3). No per-ID or stopped line is printed for it.
        5.  If any ID failed, print "detail summary" and return
            `errDetailPartial` (exit 1).
    *   **STDOUT write errors** are returned and are fatal (exit 3). A
        closed pipe never gets this far: the Go runtime ends the process
        with SIGPIPE (exit 141). See "Exit 141" in the Technical Plan.
    *   Every message uses the exact text in "Messages on STDERR".
    *   This file is the only place that touches `os.*`. Everything else is
        injected, so it can be tested.

#### 4. `./cmd/pdab/flags.go` (Create)

*   **Type / Scope**: Command-line parsing.
*   **Proposed Changes**:
    *   **Option structs:**
        *   `listOptions{Query, TeamID string; PageSize int; Format string;
            Stats bool}`
        *   `detailOptions{IDs []string; Format string; Stats bool}`
    *   **`parseList(args) (listOptions, error)`** and **`parseDetail(args,
        stdin io.Reader, open func(string) (io.ReadCloser, error))
        (detailOptions, error)`** each use a `flag.NewFlagSet` with
        `ContinueOnError`. The flag set's own output goes to `io.Discard`.
    *   **Errors from `fs.Parse`:** `flag.ErrHelp` is returned unchanged.
        Any other error is wrapped as `usagef("%v", err)`.
    *   **Defaults:** `--format=table`, `--page-size=100`.
    *   **Order of checks.** The first failure wins:
        1.  `fs.Parse`.
        2.  Leftover arguments: `usagef("unexpected argument %q", arg)`.
            `parseDetail` adds `; IDs go in --id-list`.
        3.  Flag values: `--format`, then `--page-size`, then `--team-id`
            given but empty (checked with `Visit`), then exactly one of
            `--id-list` and `--file`. Each uses its text from "Usage
            problems".
        4.  `parseDetail`: read and split the IDs, remove duplicates, then
            validate them with `checkIDs("user", …)`. `parseList`: if
            `--team-id` was given, validate it with `checkIDs("team", …)`.
        5.  The API key is checked later, in `run`.

        Whether `--id-list`, `--file` or `--team-id` was given is decided
        with `Visit`, so `--id-list ""` counts as given and fails with `no
        IDs given`.
    *   **`splitIDs(s) []string`:** split with `strings.FieldsFunc` on
        commas and Unicode whitespace. `FieldsFunc` drops empty entries.
    *   **`readIDFile(r io.Reader) ([]string, error)`:** uses
        `bufio.Scanner`.
        *   Each line is trimmed with `strings.TrimSpace`.
        *   Empty lines and lines starting with `#` are skipped.
        *   Each remaining line goes through `splitIDs`, so `PA,PB` on one
            line works.
        *   `--file -` reads the injected stdin. Any other path is opened
            with the injected `open` and closed afterwards.
        *   An open error or `scanner.Err()` (including a line over
            64 KiB) gives `usagef("cannot read --file %q: %v", path, err)`.
    *   **`dedupe(ids) []string`:** keeps the first occurrence, in order.
    *   **`validID = regexp.MustCompile("^[A-Za-z0-9]+$")`.** **`checkIDs(kind
        string, ids []string) error`** returns `usagef("invalid %s ID %q: IDs
        may contain only letters and digits", kind, id)` for the first ID
        that doesn't match. `kind` is `user` or `team`.
        *   It runs on every ID before any request.
        *   `%q` makes a control character show as an escape instead of
            reaching the terminal.
        *   If no IDs are left after empty entries are dropped and
            duplicates are removed, the error is `usagef("no IDs given")`.
    *   **`apiKey(getenv) (string, error)`:** reads `PAGERDUTY_API_TOKEN`
        and trims it. If it is empty, the error is `usagef("no API key: set
        PAGERDUTY_API_TOKEN")`.
    *   **`type usageError struct{ msg string }`** with a pointer-receiver
        `Error()` method, and the constructor `func usagef(format string, a
        ...any) error`, which returns `&usageError{…}`. `exitCode`
        recognises it with `errors.As(err, new(*usageError))`.

#### 5. `./cmd/pdab/exitcode.go` (Create)

*   **Type / Scope**: Maps errors to exit codes.
*   **Proposed Changes**: `exitCode(err error) int`, the only place exit
    codes are decided. `flag.ErrHelp` never reaches it, because `run`
    handles that first. In order:

    | Condition | Code |
    | :-- | :-- |
    | `nil` | 0 |
    | `errors.Is(err, context.Canceled)` | 130 |
    | `*usageError`, `pd.ErrInvalidID`, `pd.ErrTeamNotFound` | 2 |
    | `errDetailPartial` | 1 |
    | anything else, including `pd.ErrCircuitOpen` | 3 |

    Exit 141 is not in this table, because the operating system sets it.

#### 6. `./cmd/pdab/main_test.go` (Create)

*   **Type / Scope**: CLI tests, run in process against the fake PD.
*   **Proposed Changes**: One test per CUJ.
    *   **Setup.** Each test calls `run` with buffers and a `runEnv` whose
        `Hooks` point at a `pdtest.Server`. It uses `pdtest.NewClock()` for
        `Sleep` and `Now`, and a fixed jitter of 100 ms.
    *   **Checks.** Each test compares STDOUT, the exact STDERR lines from
        "Messages on STDERR" (excluding the free-form usage text), and the
        exit code.
    *   **Request IDs.** The fake numbers its normal responses
        `fake-1`, `fake-2`, … in request order. Scripted responses carry no
        request ID unless the script sets one.

    The `Script` calls below are real Go. `R429(n)` is a test helper that
    returns `pdtest.Response{Status: 429, Header: {"Ratelimit-Reset":
    {"<n>"}}, Body: <PD 2020 body>}`.

    The CUJ tests:
    *   **CUJ 1:** 49 users at page size 100, exit 0, empty STDERR.
    *   **CUJ 2:** two IDs, long form, no calendar rows (one of the two is
        the `_owner` fixture).
    *   **CUJ 3:** IDs `PA,PBAD,PC`, where `PBAD` is not a fixture.
        *   STDERR is exactly these two lines:

            ```text
            pdab: detail PBAD: not found (HTTP 404, PD code 2100, request id fake-2)
            pdab: detail: 1 of 3 IDs failed
            ```

        *   Exit 1.
    *   **CUJ 4:** `srv.Script("/users", R429(20))`, then normal behavior.
        *   STDERR is exactly:

            ```text
            pdab: rate limited (HTTP 429); waiting 20s before attempt 2/5: GET /users
            ```

        *   The clock records one 20.1 s wait.
        *   Exit 0.
    *   **CUJ 5:** page size 10, `srv.Script("/users", pdtest.Pass,
        pdtest.Pass, pdtest.Repeat(pdtest.Response{Status: 503}))`.
        *   Rows from pages 1–2 are present.
        *   Four wait lines: `waiting 1s`, `2s`, `4s` and `8s`.
        *   Then exactly (15.4 s rounds to 15s):

            ```text
            pdab: list incomplete: printed 20 users before error: gave up after 5 attempts in 15s; last: server error (HTTP 503)
            ```

        *   Exit 3.
    *   **CUJ 6:** a missing key (exit 2, no request made) and a 401
        (exit 3).
    *   **CUJ 7:**
        *   team found;
        *   team not found (exit 2);
        *   `PTEAM-01` (exit 2, no request made).
    *   **CUJ 8:** stray commas, `--id-list ","`, and `--id-list PA,..`
        (no request made).
    *   **CUJ 9:**
        *   **Setup:** 10 IDs given through `--file`, where `PC` is the
            third. The script is `srv.Script("/users/PC",
            pdtest.Repeat(R429(16)))`.
        *   **STDOUT:** two blocks.
        *   **STDERR:** four `waiting 16s` lines, then exactly:

            ```text
            pdab: detail PC: gave up after 5 attempts in 1m4s; last: rate limited (HTTP 429, PD code 2020)
            pdab: detail: stopped after PC gave up; skipped 7 remaining IDs
            ```

        *   **Request log:** no request for the other 7 IDs.
        *   **Exit:** 3.

    Also tested:
    *   zero users: the header only, exit 0;
    *   an empty first page with `more=true`: the header, then "list
        incomplete: printed 0 users …", exit 3;
    *   a leftover positional argument, and an unknown flag (exit 2);
    *   both ID sources, and neither;
    *   `--team-id ""`;
    *   `--page-size 0` and `--page-size 101`;
    *   `--file` with a missing path (exit 2);
    *   help, `-h` and `detail -h` going to STDOUT with exit 0;
    *   a STDOUT writer that fails on the second page with `disk full`:
        STDERR is exactly `pdab: list incomplete: printed 10 users before
        error: disk full` (page size 10), exit 3. The same writer in
        `detail` gives `pdab: detail: disk full`, exit 3;
    *   the reference warning: `srv.Script("/users/PB", <200 body whose
        contact_methods are stubs>)` gives exactly `pdab: detail PB:
        contact_methods came back as references; details may be
        incomplete`;
    *   a 401 on the second of three IDs: a "detail ID failed" line, then
        `pdab: detail: stopped after PB was rejected; skipped 1 remaining
        IDs`, exit 3;
    *   a team check that runs out of retries (503 forever on `/teams/`):
        `pdab: list: gave up after 5 attempts in 15s; last: server error
        (HTTP 503)`, exit 3;
    *   every `detail` ID returning 404 in CSV mode: STDOUT is only the
        `user_id,field,value` header, the summary says `3 of 3 IDs
        failed`, exit 1;
    *   Ctrl-C during a wait, simulated by cancelling the context in the
        sleep function: STDERR ends with `pdab: interrupted`, there is no
        "list incomplete" or per-ID line, and the exit code is 130;
    *   Ctrl-C during `detail` stopping the loop, so the later IDs are never
        requested;
    *   `--stats` after a failure: the stats lines follow the error line.

#### 7. `./internal/pd/client.go` (Create)

*   **Type / Scope**: PD client type, constants, and test hooks.
*   **Proposed Changes**:
    *   **Constants**, exactly as in the Technical Plan's table:
        `maxAttempts = 5`, `requestDeadline = 2 * time.Minute`,
        `attemptTimeout = 10 * time.Second`, `backoffBase = time.Second`,
        `resetMin = time.Second`, `resetMax = 60 * time.Second`,
        `maxJitter = 500 * time.Millisecond`. They are not fields and can't
        be changed at run time.
    *   **`type Hooks struct`** with these fields, all optional:
        *   `BaseURL string`
        *   `HTTP *http.Client`
        *   `Sleep func(context.Context, time.Duration) error`
        *   `Jitter func() time.Duration`
        *   `Now func() time.Time`
    *   **`New(apiKey string, log io.Writer, h Hooks) *Client`** fills in
        any zero hook:
        *   `BaseURL`: `https://api.pagerduty.com`
        *   `HTTP`: `&http.Client{Timeout: attemptTimeout}`
        *   `Sleep`: a timer that also returns when the context is done
        *   `Jitter`: `rand.N(maxJitter)` from `math/rand/v2`
        *   `Now`: `time.Now`
    *   **Breaker state:** unexported fields `tripped bool` and `tripErr
        error`. No locking, because requests run one at a time.
    *   **`(*Client).Stats() Stats`.**

#### 8. `./internal/pd/transport.go` (Create)

*   **Type / Scope**: The single request path, with retries and the
    circuit breaker.
*   **Proposed Changes**: `(*Client).get(ctx, path string, q url.Values,
    out any) error`.
    1.  **Breaker check.** If `tripped`, return `&APIError{Kind:
        CircuitOpen, Method: "GET", Path: path, Cause: tripErr}`. No
        request is sent.
    2.  **Build the URL** with `url.Parse(BaseURL + path)`, then set
        `RawQuery = q.Encode()`. `path` is built only from constants and
        validated IDs. Build the request with `http.NewRequestWithContext`,
        setting the `Authorization` and `Accept` headers.
    3.  **Loop over attempts** 1 to `maxAttempts`. Record `start := Now()`
        and a local `waited := 0` before the first one, and time each
        attempt with `Now`.
    4.  **Send** with `HTTP.Do(req)`.
    5.  **Read the body fully,** using `io.LimitReader` at 10 MiB plus one
        byte, and close `resp.Body` before the next attempt.
        *   A body over 10 MiB is `ErrDecode` (`body over 10 MiB`),
            whatever the status. It is not retried.
        *   An error while reading the body (a timeout or a reset) is a
            network error. `NetErr` is that error and `Status` is the
            response's status. It is retried like any network error.
    6.  **Our own cancellation comes first.** There are two cases:
        *   if `Do` or the body read returns an error and `ctx.Err() !=
            nil`, return `ctx.Err()`;
        *   if `Sleep` returns an error, return `ctx.Err()`.

        Either way the error is not classified, not retried, and doesn't
        trip the breaker.
    7.  **Classify the attempt** by the retry table in the Technical Plan:
        *   **2xx:** decode the JSON into `out` with a `json.Decoder` that
            calls `UseNumber`, so large integers keep every digit. If `out`
            has a `validate() error` method, call it. A decode or validate
            failure is `ErrDecode`, carrying the response's status and
            request ID. Record the latency.
        *   **429, 502, 503, 504, or a network error:** compute `base`,
            the wait before jitter.
            *   **429:** `parseReset(h)` uses `ratelimit-reset` if it
                parses as an integer; otherwise `Retry-After` if it parses
                as an integer; otherwise exponential back-off. A header
                value is clamped to `[resetMin, resetMax]`.
            *   **5xx and network errors:** exponential back-off,
                `backoffBase << (attempt-1)`, giving 1, 2, 4 and 8 s.
            *   **Then:** `wait = base + Jitter()`.
            *   **If this was attempt `maxAttempts`, or `Now() + wait`
                would pass `start + requestDeadline`:** build
                `ErrRetriesExhausted`, set `tripped` and `tripErr`, and
                return it.
            *   **Otherwise:** print the wait line, which shows `base` in
                whole seconds, not `wait`. Call `Sleep(ctx, wait)`. Add
                `wait` to the local `waited` (copied into
                `APIError.Waited` if the request later fails) and to
                `Stats.Backoff`. Then go round again.
        *   **401, 403, 404, anything else:** decode PD's error envelope if
            possible and return the matching typed error. These don't trip
            the breaker.
    8.  **Every error** records the method, the path (without the query
        string), the status, PD's code and message, `x-request-id` and the
        attempt count.
    9.  **Every attempt** (status, latency, whether a wait followed it,
        wait time) is recorded in the stats collector.

#### 9. `./internal/pd/errors.go` (Create)

*   **Type / Scope**: Typed errors.
*   **Proposed Changes**:
    *   **`type APIError struct`** with these fields: `Kind` (an enum:
        Auth, Forbidden, NotFound, RetriesExhausted, CircuitOpen,
        UnexpectedStatus, Decode), `Method`, `Path`, `Status int`, `PDCode
        int`, `PDMessage`, `RequestID`, `Attempts int`, `Waited
        time.Duration`, `Snippet` (up to 200 bytes of the body), `NetErr
        error` (the inner error of `*url.Error`), `Detail string` (for
        Decode), and `Cause error` (set for CircuitOpen).
    *   **`Error()`** returns exactly the `<cause>` text from the table in
        "Messages on STDERR". It never includes headers or the key.
    *   **`Unwrap()`** returns `Cause`, so `errors.Is(err,
        ErrRetriesExhausted)` is also true for an open-circuit error.
    *   **Sentinels:** `ErrAuth`, `ErrForbidden`, `ErrNotFound`,
        `ErrRetriesExhausted`, `ErrCircuitOpen`, `ErrUnexpectedStatus` and
        `ErrDecode`. Each is an `*APIError` with only `Kind` set, for
        example `var ErrAuth = &APIError{Kind: Auth}`. `(*APIError).Is(target)`
        returns true when the target is an `*APIError` with the same `Kind`.
    *   **`ErrInvalidID`** is a plain sentinel (`errors.New`), wrapped with
        the ID by `GetUser` and `GetTeam`.
    *   **Paging and team errors:**
        *   `ErrPagingCap` is a plain sentinel.
        *   `*PagingStalledError{Offset int}`, which `ErrPagingStalled`
            matches through `Is`.
        *   `*TeamNotFoundError{ID string; API *APIError}`, which
            `ErrTeamNotFound` matches through `Is`. Its `Unwrap` returns
            `API`, so `errors.Is(err, ErrNotFound)` is also true.

#### 10. `./internal/pd/users.go` (Create)

*   **Type / Scope**: The users endpoints.
*   **Proposed Changes**:
    *   **Types:**
        *   `type ContactMethod struct`, with these fields and tags:
            *   `ID string` (`json:"id"`)
            *   `Type string` (`json:"type"`)
            *   `Label string` (`json:"label"`)
            *   `Address string` (`json:"address"`)
            *   `CountryCode int` (`json:"country_code"`). It is an integer
                in live data, and a missing value decodes as 0.
        *   `type User struct`, used for `list`, with these fields and tags:
            *   `ID string` (`json:"id"`)
            *   `Name string` (`json:"name"`)
            *   `Email string` (`json:"email"`)
            *   `ContactMethods []ContactMethod` (`json:"contact_methods"`).
                The tag is required: `encoding/json` ignores case when
                matching names, but not underscores.
        *   `type ListFilter struct{Query, TeamID string}`.
        *   `type usersPage struct{ Users []User; More bool }`, with tags
            `json:"users"` and `json:"more"`.
    *   **`ListUsers(ctx, f ListFilter, pageSize int, onFirstPage func()
        error, onPage func([]User) error) error`:**
        *   Implements the Technical Plan loop: the 10,000 cap check, `more`,
            the empty-page check, the offset advancing by the number of
            users returned, and duplicate removal through a `seen` map.
        *   `onFirstPage` is called exactly once, after the first
            successful response and before any `onPage`, even when the page
            is empty.
        *   `onPage` receives only users not seen before, and is not called
            when that leaves none.
        *   An error from either callback, such as a STDOUT write failure,
            stops paging and is returned unchanged.
        *   The query parameters are `include[]=contact_methods`, `limit`,
            `offset`, `query` (if set) and `team_ids[]` (if set), built with
            `url.Values`.
    *   **`GetUser(ctx, id string) (map[string]any, error)`:**
        *   If `id` doesn't match `^[A-Za-z0-9]+$`, return `ErrInvalidID`
            wrapped with the ID, before any request. `flags.go` already
            rejects such IDs; this is a second guard for any other caller.
        *   Calls `GET /users/<id>` with `include[]=contact_methods`,
            `include[]=notification_rules` and `include[]=teams`. A valid
            ID needs no escaping.
        *   Decodes into `userEnvelope`, a struct whose one field, `User
            map[string]any`, has the tag `json:"user"`. Its `validate()`
            method returns `no "user" object` when `User` is nil, so `get`
            reports `ErrDecode` with the request ID. A list response can
            therefore never be read as one user.
        *   It returns a map, not a struct, so every field is kept.

#### 11. `./internal/pd/teams.go` (Create)

*   **Type / Scope**: Team check.
*   **Proposed Changes**:
    *   **`type Team struct{ID, Name string}`.**
    *   **`GetTeam(ctx, id string) (Team, error)`:**
        *   Rejects an ID that doesn't match `^[A-Za-z0-9]+$` with
            `ErrInvalidID`, as in `GetUser`.
        *   Calls `GET /teams/<id>` and decodes `{"team": {...}}`, with a
            `validate()` that returns `no "team" object` when it is
            missing.
        *   A 404 is wrapped as `*TeamNotFoundError`. Any other error is
            returned unchanged.

#### 12. `./internal/pd/stats.go` (Create)

*   **Type / Scope**: Call timing.
*   **Proposed Changes**:
    *   **`type Stats struct`** with these fields: `Requests`, `Attempts`,
        `OK`, `Retried429`, `Retried5xx`, `RetriedNet int`, `OKLatencies
        []time.Duration`, `Backoff time.Duration`.
    *   **`Summary() []string`** returns the three `stats:` lines shown in
        the Technical Plan.
        *   The median uses `slices.Sort` on a copy. For an even count it is
            the mean of the two middle values.
        *   With no successful attempts, the latency line says `n/a`.
        *   Durations are rounded to milliseconds, and the back-off total to
            0.1 s, printed with `%.1fs` (so zero is `0.0s`).
        *   `Requests` counts `get` calls that sent at least one attempt.
            `Attempts` counts HTTP requests sent.
        *   An attempt counts as retried, in `Retried429`, `Retried5xx` or
            `RetriedNet`, only when a wait follows it. The final attempt of
            an exhausted request is not counted. `retried=` is the sum of
            the three.
        *   `Backoff` is the sum of the actual waits, jitter included.
        *   Worked example: one request that gets five 503s, with 100 ms of
            jitter, prints `stats: requests=1 attempts=5 ok=0 retried=4
            (429=0, 5xx=4, network=0)`, then `stats: ok latency n/a`, then
            `stats: backoff total=15.4s`.
    *   There is no locking, because requests run one at a time.

#### 13. `./internal/pd/helpers_test.go` (Create)

*   **Type / Scope**: Test helpers for `internal/pd` only.
*   **Proposed Changes**:
    *   **Package.** This file and files 15–18 are `package pd` (internal
        tests), so they can call the unexported `get` and see the constants
        and breaker state. `pdtest` doesn't import `pd`, so there is no
        import cycle.
    *   **`newTestClient(t *testing.T, srv *pdtest.Server) (*Client,
        *pdtest.Clock, *bytes.Buffer)`** builds a client with `srv.URL()`,
        a fixed jitter of 100 ms, and a new `pdtest.Clock`. The log writer
        is the returned buffer, so tests can compare the wait lines.

#### 14. `./internal/pd/pdtest/fakepd.go` and `clock.go` (Create)

*   **Type / Scope**: Test-only helper package with a fake PD server and a
    fake clock. Only test code imports it. It doesn't import `internal/pd`,
    because it speaks only HTTP.
*   **Proposed Changes**:
    *   **`New(t testing.TB, users, teams []map[string]any) *Server`**
        starts an `httptest.Server` and registers `t.Cleanup` to close it.
        Paths are parsed by hand in one handler, not with `ServeMux`
        patterns, so `/users/` with an empty ID is handled explicitly. It
        serves:
        *   **`/users`:**
            *   real `offset`, `limit`, `more` and `total`;
            *   `query`, a case-insensitive substring match on name;
            *   `team_ids[]`, matched against each fixture's `teams`;
            *   HTTP 400 when offset+limit is over 10,000.
        *   **`/users/<id>`:** for each of `contact_methods`, `teams` and
            `notification_rules`, the full entries if `include[]=<that
            name>` was sent. Otherwise, `*_reference` stubs built from the
            full entries: `id`, `type` + `_reference`, `summary` and
            `self`.
        *   **Calendar fields.** `http_cal_url` and `web_cal_url` are
            removed from every record, unless `include[]=calendar_urls` is
            sent, or the fixture has `"_owner": true`. The `_owner` key
            itself is always removed before serving.
        *   **`/users/` with an empty ID** returns the list, mirroring the
            live behavior.
        *   **`/teams/<id>`**, with the 404 code 6001 for unknown teams.
        *   **An unknown `/users/<id>`** returns 404 with the body
            `{"error":{"message":"Not Found","code":2100}}`.
        *   **Request IDs.** Every normal response sets `x-request-id:
            fake-<n>`, where `<n>` counts all requests from 1. Scripted
            responses carry only the headers in their `Response.Header`.
    *   **`(*Server).URL() string`** and **`(*Server).Close()`**.
        `Close()` is safe to call twice, and is used by the
        connection-refused test.
    *   **`(*Server).Script(pathPrefix string, rs ...Response)`** queues
        forced responses for requests whose path starts with `pathPrefix`.
        *   `type Response struct{ Status int; Header http.Header; Body
            string; Delay time.Duration; kind respKind }`. The unexported
            `kind` is `normal` (the zero value), `pass` or `repeat`.
        *   `var Pass = Response{kind: pass}` uses one slot with normal
            behavior.
        *   `func Repeat(r Response) Response` returns a copy of `r` with
            `kind: repeat`. Once it is reached, it answers every later
            matching request.
        *   The server checks `kind`, never `==`, because `Response` holds
            a map and isn't comparable.
        *   A `Delay` longer than the client's timeout causes a network
            timeout. The handler waits with `select` on the delay and the
            request's context, so `Close` doesn't wait out the full delay.
        *   Once the queue is empty, normal behavior resumes.
    *   **`(*Server).SetUsers(users)`** replaces the user set between
        requests, to test offset drift.
    *   **`(*Server).Requests() []Request`**:
        *   `Request{Method, Path string; Query url.Values; Header
            http.Header}`, with the header cloned;
        *   tests use it to check things like "`/users/` was never
            requested" and that every request carries the right headers;
        *   the log is guarded by a mutex, because the server handles
            requests on its own goroutines.
    *   **Fixtures** are embedded with `//go:embed testdata/*.json`.
        *   They are decoded with `json.NewDecoder` and `UseNumber`, so
            large integers keep every digit. The server re-encodes them with
            `json.Marshal`, which writes `json.Number` back unchanged.
        *   Accessors: `Users49() []map[string]any`, `UserFull()
            map[string]any`, `UserOwner() map[string]any` and `Teams()
            []map[string]any`. Each call returns a fresh copy with the
            `_owner` key removed. `New` takes records that still carry the
            flag, from the matching `ServerUsers49()`, `ServerUserFull()` and
            `ServerUserOwner()` accessors. (This replaces the earlier plan of
            an unexported server copy, because `New` accepts any records.)
        *   **`ToUsers(ms []map[string]any, out any) error`** converts
            fixture maps to typed values by JSON marshal, then unmarshal.
            The output tests use it to get `[]pd.User`.
    *   **`clock.go`:**
        *   `NewClock() *Clock`, starting at a fixed time.
        *   `(*Clock).Now() time.Time`.
        *   `(*Clock).Sleep(ctx, d) error` records `d`, moves the clock
            forward by `d`, and returns `ctx.Err()` (normally nil) at once.
        *   `(*Clock).Waits() []time.Duration`.
        *   `(*Clock).OnSleep(func())` runs a function inside the next
            sleep, which is how tests simulate Ctrl-C during a wait.
        *   The clock is guarded by a mutex.

#### 15. `./internal/pd/transport_test.go` (Create)

*   **Type / Scope**: Unit tests for the retry table, constants and circuit
    breaker.
*   **Proposed Changes**: Table-driven cases, using `newTestClient` and
    calling `get` directly. With the fixed 100 ms jitter, every expected
    wait is exact.
    *   **429 cases:**
        *   429 with `ratelimit-reset: 20`, then 200: one wait of 20.1 s,
            and the wait line says `waiting 20s`.
        *   429 with no headers and no body, then 200: a 1.1 s wait.
        *   `ratelimit-reset: abc` with no `Retry-After`: falls back to
            back-off (1.1 s).
        *   `ratelimit-reset: abc` with `Retry-After: 7`: a 7.1 s wait.
        *   `ratelimit-reset: 0` and `-5`: a 1.1 s wait.
        *   `ratelimit-reset: 9999`: a 60.1 s wait, shown as `waiting 60s`.
        *   No `ratelimit-reset`, with `Retry-After: 7`: a 7.1 s wait.
        *   429 five times with no headers: waits of 1.1, 2.1, 4.1 and
            8.1 s, then `ErrRetriesExhausted` with `Attempts=5`.
        *   **Deadline:**
            *   `ratelimit-reset: 50` every time: waits of 50.1 s and
                50.1 s. The third would end at 150.3 s, past the 2-minute
                deadline, so the request fails after attempt 3 with two
                waits.
            *   `ratelimit-reset: 60` every time: one 60.1 s wait, then it
                fails after attempt 2 (60.1 + 60.1 > 120).
    *   **Server errors:** 502, 503 and 504 retry. 500 does not retry
        (`ErrUnexpectedStatus`).
    *   **Network errors:**
        *   A client timeout (the fake's `Delay` against a short
            `HTTP.Timeout`) retries.
        *   A connection-refused error (after `srv.Close()`) retries, then
            is exhausted.
        *   The error text contains no URL.
    *   **401, 403, 404:** the matching sentinels, each with PD code and
        request ID, and none of them trips the breaker.
    *   **Circuit breaker:**
        *   After `ErrRetriesExhausted`, the next `get` returns
            `ErrCircuitOpen` with no request in the log and no wait.
        *   `errors.Is(err, ErrRetriesExhausted)` is true for that error.
        *   A 404 followed by a 200 still succeeds.
        *   Cancellation doesn't trip it.
    *   **Bad bodies:**
        *   An HTML 500 body gives `Snippet` set, at most 200 bytes, with
            control characters replaced.
        *   Invalid JSON with a 200 gives `ErrDecode`.
        *   A body over 10 MiB gives `ErrDecode`.
    *   **Cancellation:** cancelling the context inside the sleep
        (`Clock.OnSleep`) returns `context.Canceled`, not retried.
    *   **Messages:** the wait line and each error's `Error()` text match
        the templates in "Messages on STDERR" exactly, including the
        `<meta>` variants with and without a PD code and request ID.
    *   **No key leaks:** the `Error()` text of every error contains neither
        the API key nor `Authorization`.
    *   **Headers:** `Requests()` shows the `Accept` and `Authorization`
        headers on every request.

#### 16. `./internal/pd/users_test.go` (Create)

*   **Type / Scope**: Unit tests for paging and the detail fetch.
*   **Proposed Changes**:
    *   **Paging:**
        *   49 users at page size 7: 7 pages, 49 unique users in fixture
            order, and the last request has `offset=42`.
        *   Page size 100: one request.
        *   A duplicate user across a page boundary (`SetUsers` shifts the
            data between requests): delivered once.
        *   A page made only of duplicates: `onPage` isn't called for it.
        *   An empty first page with `more=false`: `onFirstPage` is called
            once, and `onPage` never is.
        *   `more=true` with an empty page: `ErrPagingStalled`.
        *   A fake reporting 10,050 users at page size 100: stops with
            `ErrPagingCap` after offset 9,900. The last request has
            `limit=100` and `offset=9900`, and no request goes over 10,000.
        *   `onPage` returning an error: paging stops, the error comes back
            unchanged, and no further requests are made.
    *   **Filters:** `query` and `team_ids[]` are passed through exactly
        (checked through the request log).
    *   **`GetUser`:**
        *   Returns undocumented fields (`billed`, `locale`).
        *   `bad id!`, `..`, `.` and the empty string give `ErrInvalidID`
            and make no request.
        *   A 200 body with no `user` key gives `ErrDecode` with the text
            `no "user" object` and the request ID.
        *   An 18-digit integer field keeps every digit.

#### 17. `./internal/pd/teams_test.go` (Create)

*   **Type / Scope**: Unit tests for the team check.
*   **Proposed Changes**:
    *   A known team returns its ID and name.
    *   A 404 gives `ErrTeamNotFound`, and its message names the ID.
    *   A 503 that outlasts its retries gives `ErrRetriesExhausted`, not
        `ErrTeamNotFound`.
    *   An invalid ID makes no request.

#### 18. `./internal/pd/stats_test.go` (Create)

*   **Type / Scope**: Unit tests for the stats summary.
*   **Proposed Changes**:
    *   The median for odd and even counts.
    *   `n/a` when nothing succeeded.
    *   Retry counts by cause.
    *   The back-off total.
    *   The exact text of the three `stats:` lines.

#### 19. `./internal/pd/live_internal_test.go` (Create)

*   **Type / Scope**: Live paging test. Build tag `//go:build live`, in
    `package pd`, so it can call `get`.
*   **Proposed Changes**: **`TestLivePaging`:**
    *   Reads `PAGERDUTY_API_TOKEN`, and skips with a message if it is
        empty.
    *   Gets `total` on a second client, `t2`, with `t2.get(ctx, "/users",
        url.Values{"limit": {"1"}, "total": {"true"}}, &tot)`, where `tot`
        is a `struct{ Total int }` with the tag `json:"total"`.
    *   Runs `ListUsers` at page size 7 on the first client, counting the
        users `onPage` receives.
    *   Checks that the unique count equals `total`. Checks that the first
        client's `Stats().Requests` equals `ceil(total/7)` and is greater
        than 1.
    *   With 49 users the last page ends exactly at `total`. The test
        expects PD to send `more=false` there. If PD sends `more=true` and
        then an empty page with `more=false`, paging ends normally but the
        request count is one higher, so the test fails on that count.

#### 19a. `./internal/pd/live_test.go` (Create)

*   **Type / Scope**: Live detail test. Build tag `//go:build live`, in
    `package pd_test`, so it can import `internal/output`.
*   **Proposed Changes**:
    *   **`TestLiveGetUserIncludes`:**
        *   Gets the first user with `ListUsers` at page size 1. Its
            `onPage` records the ID and returns a sentinel error, which
            the test treats as success (`errors.Is(err, errStop)`). Then
            it calls `GetUser` with that ID.
        *   Checks that `contact_methods` entries have no `_reference`
            types.
        *   Passes the user to `output.FlattenUser`, and checks that no row
            field contains `cal_url`. It checks the flattened rows, not the
            raw map, because PD may return the calendar fields unasked when
            the key belongs to that user.

Files 19 and 19a both run with `PAGERDUTY_API_TOKEN=$(op read …) go test
-tags live ./internal/pd`.

#### 20. Test fixtures in `./internal/pd/pdtest/testdata/` (Create)

*   **Type / Scope**: Test fixtures, written by hand: `users_49.json`,
    `user_full.json`, `user_owner.json` and `teams.json`. There is no
    references fixture, because the fake builds reference stubs from the
    full records.
*   **Proposed Changes**:
    *   **The data is invented.** Placeholder names (`User 01`…`User 49`),
        `user01@example.com`, and phone numbers in the 555-01xx range. No
        live data is copied, which removes the risk of committing real
        personal information.
    *   **The record shapes follow the live probes:** the field set, integer
        `country_code`, and the 2100 and 6001 error bodies.
    *   **`users_49.json`** holds list-shaped users with `contact_methods`
        and `teams`. 13 of them are on team `PTEAM01`, for CUJ 7. It
        carries the list edge cases: no contact methods, a label with `;`
        and `:`, a long name, a non-ASCII name, `country_code` 0, a push
        method and an unknown type.
    *   **`user_full.json`** and **`user_owner.json`** are single-user
        records with every include. They carry the detail edge cases: two
        phones, an email contact method, undocumented fields (`billed`,
        `locale`), and the 18-digit integer. `user_owner.json` also has
        `"_owner": true` and top-level calendar fields.
    *   **Edge cases in the data:**
        *   a user with no contact methods;
        *   a label containing `;` and `:`;
        *   a name longer than 24 characters, and a non-ASCII name;
        *   a phone with `country_code` 0;
        *   a push contact method;
        *   an unknown contact type;
        *   a user (`user_owner.json`) with top-level `http_cal_url` and
            `web_cal_url`, as PD returns them for the key's owner, to prove
            they get removed;
        *   an 18-digit integer field, to prove numbers aren't rounded.

#### 21. `./internal/output/cell.go` (Create)

*   **Type / Scope**: The contact-cell grammar.
*   **Proposed Changes**:
    *   `EncodeCell(entries []Entry) string` and `DecodeCell(s string)
        ([]Entry, error)`, where `Entry{Label, Value string}`.
    *   `esc` puts a backslash before `\`, `;` and `:`. Before escaping,
        each tab, CR or LF in a label or value is replaced with one space.
    *   `DecodeCell` exists for the round-trip test and for anyone parsing
        the output. It returns an error on a trailing lone `\` or an entry
        with no `:`.
    *   **`ContactCells(u pd.User) (phone, sms, email string)`:**
        *   Walks `ContactMethods` in PD order and maps types to columns.
        *   Skips push and unknown types.
        *   Formats phone and SMS values as `+<cc> <address>` when `cc > 0`,
            and as the address alone otherwise.

#### 22. `./internal/output/cell_test.go` (Create)

*   **Type / Scope**: Unit tests for the cell grammar.
*   **Proposed Changes**:
    *   **Round trip** (`DecodeCell(EncodeCell(x)) == x`) for:
        *   `\`, `;`, `:` and a comma;
        *   an empty label and an empty value;
        *   non-ASCII text;
        *   several entries.
    *   **Newlines:** a value with tabs or newlines is encoded with spaces
        (and isn't expected to round-trip exactly).
    *   **Malformed input:** `DecodeCell` errors on bad input.
    *   **Phone formatting:** `cc=1`, `cc=0`, and `cc` missing.

#### 23. `./internal/output/list.go` (Create)

*   **Type / Scope**: `list` output writers.
*   **Proposed Changes**:
    *   **Interface:** `type ListWriter interface{ Header() error; Rows([]pd.User)
        error; Flush() error }`.
    *   **`NewListWriter(format string, w io.Writer) ListWriter`.**
    *   **`tableListWriter`:**
        *   Fixed widths: `id` 7 (padded, never cut), `name` 24,
            `login_email` 32, `phone` 24, `sms` 24, `contact_email` 32.
        *   Columns are separated by two spaces, and an empty cell prints
            `-`.
        *   `fit(s string, width int)` counts runes. Over the width, it cuts
            to `width-1` runes plus `>`. At the width, it is unchanged.
            Under the width, it pads with spaces.
        *   `Header` writes one line of the column names, padded with the
            same widths as the rows. There is no separator line.
        *   Trailing spaces are trimmed from every line.
        *   Rows are written directly, without `text/tabwriter`.
    *   **`csvListWriter`:** `encoding/csv`, with this header row:
        `id,name,login_email,phone,sms,contact_email`. No truncation. `Flush`
        calls `csv.Writer.Flush` and returns `Error()`.
    *   **Column order** is declared once, in `var listColumns = []string{…}`.
        Both writers take the header from it, and the row builder uses its
        order.

#### 24. `./internal/output/list_test.go` (Create)

*   **Type / Scope**: Golden-file tests.
*   **Proposed Changes**:
    *   **Golden files.** Fixture users are formatted in both modes and
        compared with `testdata/list_table.golden` and
        `testdata/list_csv.golden`. A `-update` flag rewrites the golden
        files. It is declared once, in this file, and `detail_test.go` uses
        the same variable. Run it as `go test ./internal/output -update`,
        because other packages don't define the flag.
    *   **Input:** all of `pdtest.Users49()`, converted with
        `pdtest.ToUsers`.
    *   **Specific checks:**
        *   a 30-character name gives 23 runes plus `>`;
        *   a 9-character ID isn't cut;
        *   `é` counts as one rune;
        *   a missing contact type gives `-` in table mode and an empty
            field in CSV;
        *   CSV keeps commas and quotes in labels intact through
            `encoding/csv`.

#### 24a. `./internal/output/testdata/list_table.golden`, `list_csv.golden`, `detail_table.golden`, `detail_csv.golden` (Create)

*   **Type / Scope**: Golden output files for tests.
*   **Proposed Changes**:
    *   The expected STDOUT bytes for the fixture users in each mode.
    *   They are produced by running the tests with `-update`, then reviewed
        by hand before committing.
    *   The golden files pin the column widths, the `>` truncation, and
        the per-user alignment in `detail`.

#### 25. `./internal/output/detail.go` (Create)

*   **Type / Scope**: Flattening and `detail` output writers.
*   **Proposed Changes**:
    *   **`FlattenUser(u map[string]any) (rows []Row, warnings []string)`**,
        where `Row{UserID, Field, Value string}`. In order:
        1.  Delete the keys `http_cal_url` and `web_cal_url` at any depth.
            They are normally top-level fields. Also delete any key named
            `calendar_urls`, as a backstop.
        2.  `warnings` lists the field names (`contact_methods`, `teams`,
            `notification_rules`) that have at least one entry whose
            `type` ends in `_reference`. `runDetail` turns each into the
            "reference warning" message.
        3.  Pull out `contact_methods`. Group them by type into
            `contact_email`, `phone`, `sms` and `push`, with an index
            counting within each type. A `*_reference` type is grouped as
            its base type (`email_contact_method_reference` goes to
            `contact_email`). An unknown type becomes
            `contact_method.<type>`. Each method's own fields are
            flattened under that prefix, for example
            `phone[0].address` and `phone[0].country_code`.
        4.  Rename `email` to `login_email`.
        5.  Flatten everything else into dotted and indexed paths.
            *   `null` becomes an empty value. Booleans print as
                `true`/`false`.
            *   Numbers print as JSON shows them, using `json.Number` (the
                decoder calls `UseNumber`, so integers don't become `1e+06`).
            *   An empty list prints `[]`, and an empty object prints `{}`.
        6.  Sort by these keys, in order:
            1.  **Group rank, in this order:** `id`; `name`;
                `login_email`; `contact_email`; `phone`; `sms`; `push`; the
                `contact_method.<type>` groups (with types in byte order);
                then every other path.
            2.  **Path:** paths are compared segment by segment. A
                `[n]` index is compared as a number, so `teams[2]` comes
                before `teams[10]`. Other segments are compared in byte
                order.
    *   **`NewDetailWriter(format string, w io.Writer) DetailWriter`.**
    *   **`DetailWriter` interface:** `Begin() error; User(rows []Row) error;
        Flush() error`. `runDetail` calls `Begin` once before the first
        user, so the CSV header is printed even when every ID fails.
    *   **`tableDetailWriter.User`:**
        *   Computes the widths of `field` and `value` from that user's rows
            only.
        *   Each row is `<user_id>  <field, padded>  <value>`. Table mode
            prints no header line, and trailing spaces are trimmed.
        *   Writes a blank line between users.
        *   Doesn't truncate.
    *   **`csvDetailWriter`:**
        *   `Begin` writes `user_id,field,value`.
        *   `User` writes the rows and flushes.
    *   **Value cleanup:** each tab, CR or LF in a value becomes one space
        in both modes. In CSV, `encoding/csv` would quote them, but a single line
        per row keeps `grep` usable.

#### 26. `./internal/output/detail_test.go` (Create)

*   **Type / Scope**: Unit and golden tests for `detail`.
*   **Proposed Changes**:
    *   **Field order:** `id`, `name`, `login_email` come first, then the
        contact groups, then the rest sorted.
    *   **Calendar fields:** top-level `http_cal_url` and `web_cal_url`
        (from `user_owner.json`) produce no rows. A nested `web_cal_url` and
        a `calendar_urls` key are removed too.
    *   **Reference warnings:** a user whose contact methods are stubs
        gives the warning `contact_methods`, and its email stub is grouped
        under `contact_email[0]`.
    *   **Numeric index order:** `teams[2]` comes before `teams[10]`.
    *   **Contact grouping:**
        *   An email contact method is under `contact_email[0]`, not
            `login_email`.
        *   Two phones give `phone[0]` and `phone[1]`.
        *   An unknown type gives `contact_method.whatsapp_contact_method[0]`.
    *   **Values:**
        *   `null` gives an empty value, and `[]` gives `[]`.
        *   An 18-digit integer prints exactly.
    *   **Determinism:** the same input flattened 100 times gives the same
        order every time, which guards against Go's random map order.
    *   **Golden files:** two users in table mode, showing widths changing
        between blocks, and in CSV mode.

#### 27. `./README.md` (Create)

*   **Type / Scope**: The main document the grader reads.
*   **Proposed Changes**: Sections, in order:
    1.  **Summary and time box.**
    2.  **Quick start:**
        *   `go build ./cmd/pdab`
        *   `op run --env-file=… -- ./pdab list` (recommended), or
            `PAGERDUTY_API_TOKEN=$(op read 'op://…') ./pdab list`
        *   `./pdab detail --id-list PA,PB`
        *   `go test ./...`
    3.  **Usage:** both commands, with every flag and its default, plus an
        example of piping `list` into `detail` (`./pdab list --format csv
        | cut -d, -f1 | tail -n +2 | ./pdab detail --file -`).
    4.  **Departures from the spec:**
        *   a single `name` field, and why;
        *   `login_email` versus contact emails;
        *   no push methods in `list`;
        *   no calendar feed URLs (`http_cal_url`, `web_cal_url`).
    5.  **Output formats:**
        *   fixed widths and `>` truncation in table mode;
        *   the cell grammar, with an escaped example;
        *   detail long form;
        *   "STDOUT is complete only when the exit code is 0", and what
            exit 141 means when the reader closes the pipe early.
    6.  **Error handling:**
        *   the retry table and the constants from the Technical Plan;
        *   the circuit breaker, and why it never resets within a run;
        *   the exit-code table (0, 1, 2, 3, 130, 141);
        *   the message table from "Messages on STDERR".
    7.  **Trade-offs:** a table of decision, alternative rejected and
        reason, condensed from Alternatives Considered A–Q.
    8.  **Security notes:**
        *   **API key:** only from `PAGERDUTY_API_TOKEN`; `op run` is the
            recommended way to set it.
        *   **Calendar feed URLs:** removed, because they work as
            credentials.
        *   **IDs:** only letters and digits are accepted.
    9.  **Known limitations:**
        *   offset drift during paging;
        *   the 10,000 cap;
        *   undocumented `query` matching;
        *   wide-character alignment;
        *   CSV formula injection (`--csv-safe` not built);
        *   any Tier 3 item that was cut;
        *   the per-ID request cost of `detail`;
        *   a value really ending in `>` looking truncated.
    10. **Testing:**
        *   what runs offline (`go test ./...`);
        *   the live tests (`-tags live`);
        *   that the fixtures are invented;
        *   what isn't tested (the real 429 path against PD, EU region).
    11. **What I'd do next:** taken from Future Improvements.

#### 28. `./docs/pagerduty-api-notes.md` (Modify)

*   **Type / Scope**: Research notes.
*   **Proposed Changes**: Replace each "**Unverified:**" marker that the
    probes resolved with "**Confirmed (live probe, 2026-12-28):**":
    *   `ratelimit-*` on 200 responses;
    *   `country_code` being an integer.

    Also add a note that the single-user includes return full records.

    Add the round-2 findings to the paging section: the empty ID returns the
    list, and an unknown `team_ids[]` returns an empty 200. The README links to this file as the
    evidence behind the design's API claims, so it shouldn't contradict
    itself.

#### 29. `./concepts_brief.md`, `./brainstorm_progress.md` (No change)

*   **Type / Scope**: Design history.
*   **Proposed Changes**: None. Kept as the record of how decisions were
    reached. The finished design document replaces them as the source of
    truth.

### Verification Plan

*   **Compilation/Build**: `go build ./...` and `go build -o pdab
    ./cmd/pdab`.
*   **Unit Tests**: `go test ./...`. Must pass with no network and with
    `PAGERDUTY_API_TOKEN` unset. The tests themselves must run in under
    5 seconds, not counting build time (each package takes about 1 s; a
    cold `go test ./...` takes about 8 s, mostly compiling).
    `go test -race ./...` must also pass.
*   **Static Analysis & Linting**: `go vet ./...` and `gofmt -l .`, which
    must print nothing. No third-party linters are installed, and none are
    required.
*   **Test Coverage Requirement**: every row of the retry table, the
    circuit breaker, every exit code set by `pdab`, and every message in
    "Messages on STDERR" must have at least one test. Unless cut (Tier 3,
    item 6), `go test -cover ./internal/...` must also reach at least 85%
    statement coverage for `internal/pd` and `internal/output`.
*   **E2E/Integration**:
    *   **Live tests:** `PAGERDUTY_API_TOKEN=$(op read 'op://…') go test
        -tags live ./internal/pd`. The paging test must report more than
        one page at page size 7.
    *   **Manual smoke run against the live account:**
        1.  `./pdab list`: 49 rows, exit 0.
        2.  `./pdab list --page-size 5 --stats`: `requests=10` in the
            first stats line.
        3.  `./pdab list --page-size 5 --format csv | head -3; echo
            "${PIPESTATUS[@]}"` in bash: three lines of output, no error
            output, and statuses `141 0`, meaning `pdab` was stopped by
            SIGPIPE when `head` exited. The small page size keeps `pdab`
            writing after that. `0 0` is also a pass: it means `pdab`
            finished writing before `head` exited.
        4.  `./pdab list --team-id <real team id>`: that team's members,
            exit 0. `./pdab list --team-id PNOTEAM`: "team not found",
            exit 2. `./pdab list --team-id P-1`: "invalid team ID", exit 2.
        5.  `./pdab detail --id-list <id>,PZZZZZZ`: exit 1, one 404 line and
            the summary line.
        6.  `PAGERDUTY_API_TOKEN=bad ./pdab list`: exit 3, "API key
            rejected".

### Implementation notes (2026-12-28)

The code follows this plan. Where it differs, or where building it settled
an open point, the difference is recorded here.

*   **Error kind names.** The `Kind` constants are `KindAuth`,
    `KindForbidden`, `KindNotFound`, `KindRetriesExhausted`,
    `KindCircuitOpen`, `KindUnexpectedStatus` and `KindDecode`. The prefix
    keeps them from clashing with other names in package `pd`. The
    sentinels (`ErrAuth` and the rest) are as planned.
*   **Fixture accessors.** `pdtest` has two sets of accessors, described in
    file 14. The `Server…` ones keep the `_owner` flag and are passed to
    `New`; the others strip it and are used by the output tests.
*   **Test IDs.** The CLI tests use the fixture IDs (`PU00001`…`PU00049`,
    `PFULL01`, `POWNER1`) where the CUJs use short examples such as `PA`
    and `PC`. In CUJ 9, the blocked third ID is `PU00003`.
*   **401 from the live API.** PD's 401 body carried no PD error code, so
    the live line reads `API key rejected (HTTP 401, request id …); check
    PAGERDUTY_API_TOKEN`. That follows the `<meta>` rule, which leaves out
    missing parts.
*   **Live paging boundary.** The live test confirmed that PD sends
    `more=false` on the last page when it ends exactly at `total`. With 49
    users at page size 7, that took 7 requests.
*   **README pipe example.** It runs `tail -n +2` before `cut -d, -f1`. That
    is equivalent to the order in file 27, and was checked against the live
    account.
*   **Nothing was cut.** All of Tier 3 was built.

**Verification results.**

*   **Offline:** `go test ./...` and `go test -race ./...` pass, and
    `go vet ./...` and `gofmt -l .` are clean.
*   **Coverage:** `internal/pd` about 91%, `internal/output` about 94%.
*   **Live:** both live tests pass, and all six manual smoke steps gave the
    expected exit codes and STDERR lines. In step 3, `PIPESTATUS` started
    with `141`.

--------------------------------------------------------------------------------

*Drafted with EGM*
