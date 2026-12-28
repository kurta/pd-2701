# PagerDuty address-book CLI

*   **Author:** Kurt Andersen
*   **Status:** Superseded by `docs/designs/pagerduty_address_book.md`

> This working copy predates the review round. Edit the file in
> `docs/designs/` instead.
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
    `sms`, `contact_email`. It can be filtered with `--query`, `--team-id` or `--team-name`. Rows are printed as each page of results arrives.
*   **`detail`** prints every field PD returns for one or more chosen users,
    except `calendar_urls`, as `user_id, field, value` rows.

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
        PD's `query` parameter. `--team-id` or `--team-name` limits the list
        to one team's members.
    *   `login_email` is the account's `email` field. The last three columns
        hold the user's actual contact-method values, which the list call
        returns in full at no extra cost.
*   **Filter by team.** There are two flags. Giving both is a usage error.
    Either way, the result is passed to PD's `team_ids[]` parameter.
    *   **`--team-id ID`.** An unknown team ID makes PD return **200 with no
        users, not an error**. So the tool first checks that the team exists
        with one `GET /teams/{id}` call. A 404 there (PD code 6001) is a
        usage error: "team not found". Without this check, a mistyped team
        would look like an empty team.
    *   **`--team-name NAME`.** The tool looks the name up with
        `GET /teams?query=NAME`, following `more` across pages.
        *   **Matching rule (author's decision): exactly one result.** The
            tool does no matching of its own. If PD's search returns exactly
            one team, the tool uses that team's ID.
        *   **No results:** usage error, "team not found".
        *   **Two or more results:** ambiguous. The tool prints every
            candidate to STDERR, one `id  name` line each, then exits with
            the usage-error code. The user reruns with `--team-id`. Nothing
            goes to STDOUT.
        *   **Accepted cost:** when "DevOps" exists, `--team-name ops` is
            ambiguous even though a team named "Ops" also exists. The
            remedy is `--team-id`. The README lists this as a known
            limitation.
*   **Show user details.** `pdab detail --id-list ID[,ID…]` or `--file PATH`
    (`-` = STDIN) prints every field PD returns for each user except
    `calendar_urls`, one `user_id, field, value` row per field.
    *   Output can be aligned columns or CSV. In aligned mode, columns are
        aligned within each user's block only, so widths can change from
        one user to the next.
    *   Email contact methods are labelled as contact emails, kept apart
        from the login email.
*   **Reject empty IDs before any request.** Verified live: `GET /users/`
    with an empty ID returns **HTTP 200 and the whole user list**. A stray
    comma in `--id-list` or a blank line in the file would otherwise send
    that request, and its response would be parsed as if it were one user.
    Empty entries are skipped when parsing the list or file. If no IDs are
    left, it is a usage error.
*   **API key.** The tool reads `PAGERDUTY_API_TOKEN`. An `--api-key` flag
    overrides it.
    *   The README documents the exposure risk. While the tool runs, a key
        given with `--api-key` is visible to other users on the machine in
        the process list (`ps`), and on screen during screen sharing. Typed
        literally, it is also saved in shell history.
    *   `--api-key "$(op read …)"` keeps the key out of history, but not out
        of the process list.
    *   The README recommends `op run -- pdab …` with the environment
        variable, which avoids both.
*   **Defined failure behavior:**
    *   Every failure produces one plain line on STDERR and a documented
        non-zero exit code.
    *   **STDOUT is complete only when the exit code is 0.**
    *   `list` streams, so the rows printed before a failure stay on STDOUT.
        STDERR says how many users were printed.
    *   `detail` prints the users that succeeded and reports each failed ID.
*   **Rate-limit and retry handling:**
    *   Requests are sent one at a time, as PD asks.
    *   429 responses and temporary errors (502, 503, 504, network errors,
        timeouts) are retried. The wait is `ratelimit-reset`, clamped to a
        sane range, or exponential back-off when that header is missing.
    *   Retries stop after 5 attempts or 2 minutes, whichever comes first.
    *   Each wait is announced on STDERR.
    *   Ctrl-C interrupts any wait.
*   **Paging safeguards:**
    *   Follow `more` until it is false.
    *   Remove duplicate users by `id`.
    *   Stop with a clear message at PD's 10,000-record cap, rather than
        showing PD's raw HTTP 400.
    *   Stop if PD claims more results but returns an empty page.
*   **Testable offline:**
    *   `go test ./...` passes with no network and no API key, against a fake
        PD server that pages for real and can fail on cue.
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
*   **Requesting or printing `calendar_urls`.** Anyone holding these URLs can
    read the user's on-call calendar.
*   **Listing more than 10,000 users for one query.** That is PD's own limit
    on offset paging.
*   **Sending requests in parallel.**
*   **Any write to PD.** The tool only reads.
*   **Go benchmark tests.** They measure the tool's own code, not PD. Timing
    real calls with `--stats` replaces them.

## Open Questions

*   **What `query` on `/teams` matches.** This is unverified, like `query`
    on `/users`. Under the chosen rule (see Goals), the tool's behavior
    depends on it entirely.
*   **What `query` matches.** PD's docs only say it filters on records "whose
    name matches the query". All of these are unverified:
    *   whether it also matches email;
    *   whether it matches only the start of a name or anywhere in it;
    *   whether case matters.

    The help text will say only "passed to PagerDuty unchanged".

### Resolved by live tests (2026-12-28)

*   **`detail` output format:** both forms. In aligned mode, columns are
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
    *   `calendar_urls` is absent.
    *   The exit code is 0.

### CUJ 3: One ID among several is wrong

*   **Given**: One of three IDs doesn't exist.
*   **When**: The user runs `pdab detail --id-list PA,PBAD,PC`.
*   **Then**:
    *   The rows for `PA` and `PC` print.
    *   STDERR shows `PBAD: not found (404, request id …)`.
    *   The exit code is the documented partial-failure code.

### CUJ 4: Hitting the rate limit

*   **Given**: Other tools sharing the key have used up the minute's quota.
*   **When**: The user runs `pdab list` and PD answers 429 with
    `ratelimit-reset: 20`.
*   **Then**:
    *   STDERR shows `rate limited (429); waiting 20s, attempt 2/5`.
    *   The request is retried after the wait, and the listing completes.
    *   The exit code is 0.
    *   If the user presses Ctrl-C during the wait, the tool exits at once
        with a non-zero code.

### CUJ 5: The run fails partway through a listing

*   **Given**: `pdab list --page-size 10 --format csv` is running, and PD
    returns 503 on every attempt for page 3.
*   **When**: Retries are exhausted.
*   **Then**:
    *   The 20 rows already printed stay on STDOUT.
    *   STDERR shows `incomplete: printed 20 users before <error>`.
    *   The exit code is the documented fatal code.
    *   A script using `set -o pipefail` sees the failure.

### CUJ 6: Bad or missing key

*   **Given**: Neither `PAGERDUTY_API_TOKEN` nor `--api-key` is set, or the
    key given holds a revoked value. When both are set, `--api-key` wins.
*   **When**: The user runs either command.
*   **Then**:
    *   If the key is unset, the tool exits before any network call and names
        both the variable and the flag.
    *   If the key is revoked, the first 401 stops the run with "key rejected;
        check PAGERDUTY_API_TOKEN". No header and no rows print.

### CUJ 7: List one team's members

*   **Given**: The account has a team with ID `PTEAM01` and 13 members.
*   **When**: The user runs `pdab list --team-id PTEAM01`. Later they
    mistype it as `--team-id PTEAMO1`, and then run `--team-name ops`,
    which matches two teams.
*   **Then**:
    *   The first run prints 13 rows and exits 0.
    *   The second run prints no rows. STDERR shows "team not found:
        PTEAMO1", and the tool exits with the usage-error code. It does not
        print an empty list and exit 0.
    *   The third run prints both candidates (`id  name`) to STDERR and
        exits with the usage-error code.

### CUJ 8: Stray separator in the ID list

*   **Given**: The user types `pdab detail --id-list PA,,PB,`.
*   **When**: The tool parses the list.
*   **Then**:
    *   Empty entries are skipped, and only `PA` and `PB` are fetched.
    *   `GET /users/` (the list endpoint) is never requested.
    *   `pdab detail --id-list ","` is a usage error: no IDs given.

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
             |  ListUsers(ctx, filter, pageSize, onPage)       |
             |  GetUser(ctx, id)                               |
             |  GetTeam(ctx, id) / FindTeams(ctx, name)        |
             |        |                                        |
             |  +-----v------------------------------------+   |
             |  | transport: do(req)                       |   |
             |  | auth header, Accept v2, timeout,         |   |
             |  | serial, retry/back-off, wait messages,   |   |
             |  | timing -> stats                          |   |
             |  +-----+------------------------------------+   |
             +--------|----------------------------------------+
                      | HTTPS (base URL injectable)
                      v
               api.pagerduty.com  (or httptest fake PD in tests)

             +-------------------------------------------------+
             |  internal/output  (pure formatting, no HTTP)    |
             |  ListWriter: aligned (fixed widths) | CSV       |
             |  DetailWriter: long form, aligned-per-user | CSV|
             |  cell encoding: label:value;...  with escapes   |
             +-------------------------------------------------+
```

Data flows one way:

1.  `main` parses the command line and builds a `pd.Client`.
2.  The client fetches records from PD.
3.  `main` passes each page or user record to an `output` writer.
4.  The writer prints to STDOUT.

All diagnostics go through one STDERR logger that `main` creates.

### Command-line interface


```text
pdab list   [--query TEXT] [--team-id ID | --team-name NAME]
            [--page-size N] [--format table|csv] [--stats] [--api-key KEY]
pdab detail (--id-list ID[,ID ...] | --file PATH|-)
            [--format table|csv] [--stats] [--api-key KEY]
pdab help | -h | --help
```

*   **Defaults.** `--format` defaults to `table` (aligned columns), and
    `--page-size` defaults to 100.
*   **Flag parsing.** Each subcommand has its own `flag.FlagSet`. After
    parsing, any argument left over is a usage error. This catches
    `detail PABC123` and `list extra` with the hint "IDs go in --id-list".
*   **`--id-list`.** Split on commas and whitespace, then drop empty
    entries. Duplicates are removed, keeping the first occurrence in input
    order.
*   **`--file`.** Read with `bufio.Scanner`.
    *   Each line is trimmed of whitespace (which includes a trailing `\r`).
    *   Blank lines and lines starting with `#` are skipped.
    *   `-` means read STDIN.
    *   Duplicates are removed the same way as for `--id-list`.
*   **ID checks before any request.**
    *   An ID may not contain a control character, may not start with `-`,
        and may not contain `/`.
    *   IDs are not checked against a pattern, because PD doesn't document
        its ID format.
    *   Each ID is put into the URL path with `url.PathEscape`.
    *   If no IDs are left after filtering, it is a usage error.
*   **Usage errors.** These rules apply before any network call:
    *   Both `--id-list` and `--file`, or neither, is an error.
    *   Both `--team-id` and `--team-name` is an error.
    *   `--page-size` outside 1–100 is an error.
    *   An unknown `--format` is an error.
*   **API key.** `--api-key` wins over `PAGERDUTY_API_TOKEN`.
    *   The value is trimmed, because `op read` output can end in a newline.
    *   An empty key after trimming is a usage error, and no request is
        made.
    *   The key is only ever written into the `Authorization` header. It
        never appears in any log line or error message.
*   **Help** prints to STDOUT and exits 0 when asked for with `help` or `-h`.
    After a usage error, the usage text goes to STDERR and the exit code
    is 2.

### Transport layer (`internal/pd`, about 80 lines)

Every PD request goes through `do(ctx, req)`. Commands never see a 429.

*   **Fixed headers:** `Authorization: Token token=<key>` and
    `Accept: application/vnd.pagerduty+json;version=2`.
*   **Timeout:** `http.Client{Timeout: 10s}` limits each attempt.
*   **Cancellation:**
    *   A root context comes from
        `signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)`.
    *   Each request is made with that context.
    *   Each back-off sleep waits on `select { case <-ctx.Done(): case
        <-timer.C: }`, so Ctrl-C ends a 20-second wait at once.
*   **One request at a time.** No goroutines. The commands loop and call
    `do` one request after another.
*   **Retry policy:**

| Outcome of one attempt | Action |
| :-- | :-- |
| 2xx | Return the body. Record the latency. |
| 429 | Retry. The wait is `ratelimit-reset` seconds if it is an integer from 1 to 60. Larger values are capped at 60, zero or negative values count as 1, and a missing or non-numeric value falls back to exponential back-off. If `ratelimit-reset` is missing, read `Retry-After` the same way. |
| 502, 503, 504 | Retry with exponential back-off. |
| Network error or timeout (not caused by our own context) | Retry with exponential back-off. |
| 401 | Stop. Return `ErrAuth` with the message "key rejected". |
| 403 | Stop. Return `ErrForbidden` with the message "key lacks permission". |
| 404 | Stop this request. Return `ErrNotFound`, carrying PD's error code. |
| Any other status | Stop. Return `ErrUnexpectedStatus` with the status, PD's error code and message if the body decodes, otherwise the first 200 bytes of the body. |

*   **Exponential back-off:** 1 s, 2 s, 4 s, 8 s, … with a 30 s cap. A
    random 0–500 ms is added to every wait, including `ratelimit-reset`
    waits.
*   **Retry limits:** at most **5 attempts** per request, and a **2-minute
    total deadline** per request, measured from the first attempt.
    *   A wait that would pass the deadline isn't started. The request
        fails at once with `ErrRetriesExhausted`.
    *   That error records the attempt count, the total time waited, and
        the last status.
*   **Wait message:** before each wait, one line on STDERR:
    `pdab: <status reason>; waiting 21s (attempt 2/5) GET /users`.
*   **Request ID.** The response's `x-request-id` is saved, and every error
    message includes it, for example `request id d24c73b0…`.
*   **Things tests replace:**
    *   the base URL (default `https://api.pagerduty.com`, never changed by a
        flag);
    *   the `http.Client`;
    *   the sleep function, `func(ctx, d) error`;
    *   the random source for jitter;
    *   the clock that times calls;
    *   the STDERR writer.

    Tests use a sleep that returns at once and records each requested
    wait.

### Typed errors and exit codes

The `pd` package returns these errors, each carrying HTTP status, PD error
code, request ID and attempts where they apply:

*   `ErrAuth`, `ErrForbidden`
*   `ErrNotFound`
*   `ErrRetriesExhausted`
*   `ErrUnexpectedStatus`
*   `ErrDecode` (the body isn't the JSON shape expected)
*   `ErrPagingCap`
*   `ErrPagingStalled`
*   `ErrTeamNotFound`, `ErrTeamAmbiguous` (the latter carries the
    candidates)

`main` maps them with `errors.As` / `errors.Is`, in one function:

| Exit code | Meaning | Errors that produce it |
| :-- | :-- | :-- |
| 0 | Success. STDOUT is complete. | none |
| 1 | Partial failure: `detail` printed some users, and at least one ID failed. | any per-ID error in `detail` |
| 2 | Usage error: nothing was fetched, or the input named something that doesn't exist. | flag errors, missing key, no IDs, `ErrTeamNotFound`, `ErrTeamAmbiguous` |
| 3 | Fatal error: the run stopped. STDOUT may hold a partial `list`. | `ErrAuth`, `ErrForbidden`, `ErrRetriesExhausted`, `ErrUnexpectedStatus`, `ErrDecode`, `ErrPagingCap`, `ErrPagingStalled`, and a 404 from the list endpoint |
| 130 | Interrupted with Ctrl-C (128 + SIGINT). | context cancelled |

Per-ID errors in `detail`:

*   `ErrNotFound`, and `ErrRetriesExhausted` or `ErrUnexpectedStatus` for
    a single user, are reported for that ID, and the loop moves on to the
    next ID.
*   `ErrAuth` and `ErrForbidden` stop the whole run with exit 3, because
    every later ID would fail the same way.
*   If every ID failed, the exit code is 1, with no rows printed. The rule
    for 1 is "some or all IDs failed, but the run itself completed".

### `list`: streaming pages

```text
resolve team (if --team-id / --team-name)          # 1 request
offset = 0; seen = set(); printed = 0; header = false
loop:
    limit = min(pageSize, 10000 - offset)
    if limit <= 0: fail ErrPagingCap ("truncated at 10,000 users; narrow with --query or a team filter")
    page = GET /users?include[]=contact_methods&limit=&offset=[&query=][&team_ids[]=]
    if not header: print header; header = true     # only after the first page succeeds
    for u in page.users: if u.id not in seen: seen.add(u.id); print row(u); printed++
    flush STDOUT
    if not page.more: break
    if len(page.users) == 0: fail ErrPagingStalled
    offset += len(page.users)
```

*   **Offset.** It advances by the number of users actually returned, not
    by `limit`. If PD returns fewer users than asked for, the next page
    then starts in the right place.
*   **On failure:** the rows already printed stay. STDERR gets `pdab:
    incomplete: printed <printed> users before: <error>`, and the exit code
    is 3.
*   **Zero users** (empty account, or no match): the header still prints,
    and the exit code is 0. A team that exists but has no members also
    prints just the header.
*   **Team resolution:**
    *   With `--team-id`: `GET /teams/{id}`. A 404 returns `ErrTeamNotFound`.
    *   With `--team-name`: `GET /teams?query=NAME`, following `more`.
        *   Zero teams found: `ErrTeamNotFound`.
        *   More than one: `ErrTeamAmbiguous`. `main` prints each
            candidate's `id  name` to STDERR and exits 2.
        *   Exactly one: use its ID.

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
*   **Aligned mode:**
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
*   **Broken pipe.** A write error on STDOUT with `EPIPE` (for example
    `pdab list | head`) ends the run quietly with exit 0. Any other STDOUT
    write error is fatal (exit 3).

### `detail`: long form

For each ID in input order:

1.  Request
    `GET /users/{id}?include[]=contact_methods&include[]=notification_rules&include[]=teams`.
2.  Decode the `user` object into `map[string]any`, so that every field PD
    returns is kept, including the undocumented ones (`billed`, `locale`,
    `coordinated_incidents`).
3.  **Remove `calendar_urls`** from the map, even though it was never
    requested. This also removes `http_cal_url` and `web_cal_url` at any
    depth.
4.  **Check for references.** If any object in `contact_methods`, `teams`
    or `notification_rules` has a `type` ending in `_reference`, print a
    warning on STDERR: `pdab: <id>: <field> came back as references;
    details may be incomplete`. Still print what came back.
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
    *   **Aligned:**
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

*   **Fake PD (`internal/pd/fakepd_test.go`).** An `httptest.Server` that
    serves real paging over fixture users:
    *   `/users` supports `offset`, `limit`, `more`, `query` (substring,
        ignoring case) and `team_ids[]`.
    *   `/users/{id}` returns full records or references, depending on
        `include[]`.
    *   `/teams` and `/teams/{id}` are served.
    *   A script hook makes chosen requests return a chosen status, headers
        and body.
*   **Fixtures** are recorded from the live account with names, emails and
    phone numbers replaced by placeholders, then stored under
    `internal/pd/testdata/`.
*   **Offline tests** check each transport rule in the retry table, the
    paging rules, team resolution, ID parsing, the cell round trip, and the
    detail flattening order. Tests run with a sleep that returns at once,
    so they finish in about a second.
*   **Live test** (`//go:build live`). It reads the key from
    `PAGERDUTY_API_TOKEN` and runs `ListUsers` with page size 7.
    *   It checks that the number of unique IDs equals the `total` from a
        `total=true` request.
    *   It checks that more than one page was fetched.
    *   Run it with `go test -tags live ./...`.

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
    except `calendar_urls`. Long-form output (`user_id,field,value`) can be
    filtered with `grep` or `awk`.

### Alternative E: Buffer `list` output and print only on full success

*   **Pros**: STDOUT is either complete or empty, so it can never be
    mistaken for a complete list. Aligned columns can be sized to the data
    instead of fixed widths.
*   **Cons**: A failure on page 5 throws away four pages of good data. With
    up to 10,000 users, the user waits for the whole run before seeing
    anything.
*   **Reason for Rejection**: Rejected by author: partial output is more
    useful than none. The exit code (3), plus the STDERR line
    `incomplete: printed N users`, tells scripts the output is incomplete.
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

### Alternative I: API key from the environment variable only

*   **Pros**: The key never appears in the process list or shell history.
*   **Cons**: Less convenient for a one-off run with a different key.
*   **Reason for Rejection**: Rejected by author: `--api-key` overrides
    `PAGERDUTY_API_TOKEN`. The README documents the exposure risk (process
    list, screen sharing, shell history if typed literally) and recommends
    `op run -- pdab …`.

### Alternative J: Other `--team-name` matching rules

*   **Exact match only.** Use a team only if its full name equals the input,
    ignoring case.
    *   Pros: never picks the wrong team.
    *   Cons: users must type full names.
*   **Exact match wins, else a single partial match.**
    *   Pros: easy to type.
    *   Cons: it silently accepts a lone partial match, and the result
        changes when a similarly named team is created later.
*   **Reason for Rejection**: Rejected by author in favor of "exactly one
    result from PD's search". It is the simplest code and adds no matching
    rules of the tool's own. The accepted cost: "Ops" is ambiguous whenever
    "DevOps" exists, and `--team-id` resolves it.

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
    It also adds a large dependency for three endpoints.
*   **Reason for Rejection**: Rejected by author: a hand-written client of
    about 80 lines keeps retries, timeouts and paging visible and testable.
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

--------------------------------------------------------------------------------

## Non-Functional Requirements

*   **Security & privacy:**
    *   The API key comes from `PAGERDUTY_API_TOKEN` or `--api-key`. The
        flag wins.
    *   The key is written only into the `Authorization` header. It is never
        logged or echoed, and never appears in an error message.
    *   `calendar_urls` is never requested and is removed at any depth before
        output, because those URLs work as credentials.
    *   Test fixtures are written by hand. No real names, emails or phone
        numbers from the live account are committed.
*   **Performance:**
    *   Listing N users costs `ceil(N/100)` requests, plus 1 for a team
        filter.
    *   `detail` costs one request per unique ID.
    *   At 960 requests/minute, a 49-user account uses a small fraction of
        the quota.
    *   Memory grows only with the set of user IDs seen so far, which is
        used to remove duplicates. Rows aren't held.
*   **Rollout & rollback:** none. This is a standalone read-only binary.

--------------------------------------------------------------------------------

### Additional Resources

*   [`docs/pagerduty-api-notes.md`](./docs/pagerduty-api-notes.md): rate
    limits, paging, name fields, and two rounds of live probe results.
*   [`concepts_brief.md`](./concepts_brief.md): EGM brainstorm output with
    the merged Goldfish review.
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
*   **Guard against CSV formula injection.** Prefix cells that start with
    `=`, `+`, `-` or `@` when the output is meant for spreadsheets.
*   **EU accounts.** Add a `--region eu` option for `api.eu.pagerduty.com`
    (unverified host).

--------------------------------------------------------------------------------

## Detailed Implementation Plan

The module is `pdab`, built with Go 1.27 (the installed toolchain). Only the
standard library is used. There are no third-party dependencies, so there is
no `go.sum`.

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
        1.  builds the root context with
            `signal.NotifyContext(context.Background(), os.Interrupt,
            syscall.SIGTERM)`;
        2.  calls `run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout,
            os.Stderr)`;
        3.  passes the result to `os.Exit`.
    *   `run(ctx, args []string, getenv func(string) string, stdin
        io.Reader, stdout, stderr io.Writer) int`. Because `run` takes
        every input as an argument, tests can drive the whole CLI in
        process.
    *   `run` dispatches on `args[0]`:
        *   `list` and `detail` run those commands.
        *   `help`, `-h` and `--help` print usage to STDOUT and return 0.
        *   Anything else, or nothing, prints usage to STDERR and returns 2.
    *   `runList(ctx, opts, client, stdout, stderr) error`:
        1.  Resolve the team (if a team flag was given) through
            `client.ResolveTeam`.
        2.  Create an `output.ListWriter` for the chosen format.
        3.  Call `client.ListUsers` with a page callback that writes the
            header once, then the rows, then flushes.
        4.  On error, print `pdab: incomplete: printed N users before: <err>`
            to STDERR.
    *   `runDetail(ctx, opts, client, stdout, stderr) error`:
        1.  For each ID, call `client.GetUser`.
        2.  On a per-ID error, print `pdab: <id>: <err>` to STDERR and
            continue.
        3.  On `ErrAuth` or `ErrForbidden`, stop.
        4.  On success, call `output.FlattenUser` and write the block.
        5.  Return an error that wraps "N of M IDs failed" when any failed.
    *   `--stats`: after either command, if it is set and at least one
        attempt was made, print `client.Stats().Summary()` lines to STDERR.
    *   **Broken pipe.** Every STDOUT write error is checked. If
        `errors.Is(err, syscall.EPIPE)`, the run ends with no message and
        returns 0.
    *   This file is the only place that touches `os.*`. Everything else is
        injected, so it can be tested.

#### 4. `./cmd/pdab/flags.go` (Create)

*   **Type / Scope**: Command-line parsing.
*   **Proposed Changes**:
    *   **Option structs:**
        *   `listOptions{Query, TeamID, TeamName string; PageSize int;
            Format string; Stats bool; APIKey string}`
        *   `detailOptions{IDs []string; Format string; Stats bool;
            APIKey string}`
    *   **`parseList(args) (listOptions, error)`** and **`parseDetail(args,
        stdin) (detailOptions, error)`** each use a `flag.NewFlagSet` with
        `ContinueOnError`, and the flag set's output goes to a buffer.
    *   **Defaults:** `--format=table`, `--page-size=100`.
    *   **Checks:**
        *   Leftover arguments give `usageError("unexpected argument %q; IDs
            go in --id-list")`.
        *   Both `--team-id` and `--team-name` is an error.
        *   Both `--id-list` and `--file`, or neither, is an error.
        *   `--page-size` outside 1–100 is an error.
        *   `--format` other than `table` or `csv` is an error.
    *   **`splitIDList(s) []string`:** split with `strings.FieldsFunc` on
        commas and Unicode whitespace. `FieldsFunc` drops empty entries.
    *   **`readIDFile(r io.Reader) ([]string, error)`:** uses
        `bufio.Scanner`. Each line is trimmed with `strings.TrimSpace`.
        Empty lines and lines starting with `#` are skipped. `--file -`
        reads from the injected stdin.
    *   **`dedupe(ids) []string`:** keeps the first occurrence, in order.
    *   **`validateID(id) error`:** rejects control characters (checked with
        `unicode.IsControl`), a leading `-`, and `/`. After filtering, an
        empty ID list gives `usageError("no IDs given")`.
    *   **`resolveAPIKey(flagVal string, getenv) (string, error)`:** use the
        flag value if set, otherwise `PAGERDUTY_API_TOKEN`. The value is
        trimmed. If it is empty, the error is `usageError("no API key: set
        PAGERDUTY_API_TOKEN or pass --api-key")`.
    *   **`usageError`** is a distinct type, so the exit-code mapper can
        recognise it.

#### 5. `./cmd/pdab/exitcode.go` (Create)

*   **Type / Scope**: Maps errors to exit codes.
*   **Proposed Changes**: `exitCode(err error) int`, the only place exit
    codes are decided. In order:

    | Condition | Code |
    | :-- | :-- |
    | `nil` | 0 |
    | `errors.Is(err, context.Canceled)` | 130 |
    | `usageError`, `pd.ErrTeamNotFound`, `pd.ErrTeamAmbiguous` | 2 |
    | the partial-detail error (`errDetailPartial`) | 1 |
    | anything else | 3 |

    For `ErrTeamAmbiguous`, `main` prints the candidate `id  name` lines to
    STDERR before exiting.

#### 6. `./cmd/pdab/main_test.go` (Create)

*   **Type / Scope**: CLI tests, run in process against the fake PD.
*   **Proposed Changes**: One test per CUJ, each calling `run` with
    buffers and a fake-PD base URL, and checking STDOUT, STDERR and the
    exit code:
    *   CUJ 1: 49 users at page size 100, exit 0.
    *   CUJ 2: two IDs, long form.
    *   CUJ 3: one 404 among three IDs, exit 1.
    *   CUJ 4: a 429 then a 200, with the wait message.
    *   CUJ 5: a 503 on page 3, exit 3, rows from pages 1–2 present.
    *   CUJ 6: missing key (exit 2, no request made) and a 401 (exit 3).
    *   CUJ 7: team found, team not found, and an ambiguous name (exit 2,
        candidates on STDERR).
    *   CUJ 8: stray commas, and `--id-list ","`.

    Also tested:
    *   leftover positional argument;
    *   both team flags;
    *   both ID sources;
    *   `--page-size 0` and `--page-size 101`;
    *   `--api-key` overriding the environment variable;
    *   help going to STDOUT with exit 0;
    *   a STDOUT writer that returns `EPIPE`, giving exit 0;
    *   Ctrl-C during a wait, simulated by cancelling the context in the
        sleep function, giving exit 130.

    To inject the base URL, `run` reads an unexported package variable
    `baseURL`. Tests set it, and it is never exposed as a flag.

#### 7. `./internal/pd/client.go` (Create)

*   **Type / Scope**: PD client type and configuration.
*   **Proposed Changes**:
    *   **`type Config struct`** with these fields:
        *   `BaseURL string`
        *   `APIKey string`
        *   `HTTP *http.Client`
        *   `Sleep func(context.Context, time.Duration) error`
        *   `Jitter func() time.Duration`
        *   `Now func() time.Time`
        *   `Log io.Writer`
        *   `MaxAttempts int`, `Deadline time.Duration`, `BackoffCap
            time.Duration`
    *   **`New(cfg Config) *Client`** fills in the defaults:
        *   `BaseURL` `https://api.pagerduty.com`
        *   `HTTP` `&http.Client{Timeout: 10*time.Second}`
        *   `Sleep` a timer that waits on the context
        *   `Jitter` 0–500 ms from `math/rand/v2`
        *   `Now` `time.Now`
        *   `MaxAttempts` 5, `Deadline` 2 min, `BackoffCap` 30 s
    *   **`(*Client).Stats() Stats`.** Holding all of this in `Config` lets
        tests replace each behavior without global state.

#### 8. `./internal/pd/transport.go` (Create)

*   **Type / Scope**: The single request path, with retries.
*   **Proposed Changes**: `(*Client).get(ctx, path string, q url.Values,
    out any) error`.
    1.  Build the request with `http.NewRequestWithContext`, setting the
        `Authorization` and `Accept` headers.
    2.  Loop over attempts, timing each one with `Now`.
    3.  Read the body fully, using `io.LimitReader` at 10 MiB.
    4.  Classify the attempt by the retry table in the Technical Plan:
        *   **2xx:** decode the JSON into `out`. A decode failure is
            `ErrDecode`. Record the latency.
        *   **429, 502, 503, 504, or a network error:** compute the wait.
            *   **429:** `parseReset(h)` reads `ratelimit-reset`, then
                `Retry-After`. Values are clamped to 1–60 s. A missing or
                non-integer value falls back to exponential back-off.
            *   **5xx and network errors:** exponential back-off
                (`min(2^(attempt-1) s, BackoffCap)`).
            *   **Then:** add `Jitter()`.
            *   **If the wait would pass the deadline, or this was the last
                attempt:** return `ErrRetriesExhausted`.
            *   **Otherwise:** log the wait line and call `Sleep`.
        *   **401, 403, 404, anything else:** decode PD's error envelope if
            possible and return the matching typed error.
    5.  A network error caused by our own context being cancelled is
        returned as `ctx.Err()`, not retried.
    6.  Every error records the method, the path (without the query
        string), the status, PD's code and message, `x-request-id` and the
        attempt count.
    7.  Every attempt (status, latency, whether it was retried, wait time)
        is recorded in the stats collector.

#### 9. `./internal/pd/errors.go` (Create)

*   **Type / Scope**: Typed errors.
*   **Proposed Changes**:
    *   **`type APIError struct`** with these fields: `Kind` (an enum:
        Auth, Forbidden, NotFound, RetriesExhausted, UnexpectedStatus,
        Decode), `Method`, `Path`, `Status int`, `PDCode int`, `PDMessage`,
        `RequestID`, `Attempts int`, `Waited time.Duration`, and `Snippet`
        (up to 200 bytes of the body).
    *   **`Error()`** reads, for example, `GET /users/PBAD: not found (404,
        PD code 2100, request id d24c…)`. It never includes headers or the
        key.
    *   **Sentinels:** `ErrAuth`, `ErrForbidden`, `ErrNotFound`,
        `ErrRetriesExhausted`, `ErrUnexpectedStatus` and `ErrDecode`. They
        work with `errors.Is` through an `Is(target)` method that compares
        `Kind`.
    *   **Paging and team errors:**
        *   `ErrPagingCap` and `ErrPagingStalled` are plain sentinels.
        *   `ErrTeamNotFound` is a plain sentinel.
        *   `*TeamAmbiguousError{Candidates []Team}`, which
            `ErrTeamAmbiguous` matches through `Is`.

#### 10. `./internal/pd/users.go` (Create)

*   **Type / Scope**: The users endpoints.
*   **Proposed Changes**:
    *   **Types:**
        *   `type ContactMethod struct{ID, Type, Label, Address string;
            CountryCode int}`. `json:"country_code"` is an integer in live
            data, and missing means 0.
        *   `type User struct{ID, Name, Email string; ContactMethods
            []ContactMethod}`, used for `list`.
        *   `type ListFilter struct{Query, TeamID string}`.
    *   **`ListUsers(ctx, f ListFilter, pageSize int, onPage func([]User)
        error) error`:**
        *   Implements the Technical Plan loop: the 10,000 cap check, `more`,
            the empty-page check, the offset advancing by the number of
            users returned, and duplicate removal through a `seen` map.
        *   `onPage` receives only users not seen before.
        *   An error from `onPage`, such as a STDOUT write failure, stops
            paging and is returned unchanged.
        *   The query parameters are `include[]=contact_methods`, `limit`,
            `offset`, `query` (if set) and `team_ids[]` (if set), built with
            `url.Values`.
    *   **`GetUser(ctx, id string) (map[string]any, error)`:**
        *   Calls `GET /users/{url.PathEscape(id)}` with the three
            `include[]` values.
        *   Decodes `{"user": {...}}` and returns the inner map.
        *   It returns a map, not a struct, so every field is kept.
        *   An empty `id` returns an error before any request (defense in
            depth; `flags.go` already rejects it).

#### 11. `./internal/pd/teams.go` (Create)

*   **Type / Scope**: Team lookup.
*   **Proposed Changes**:
    *   **`type Team struct{ID, Name string}`.**
    *   **`ResolveTeam(ctx, id, name string) (Team, error)`:**
        *   With an ID: `GET /teams/{id}`. A 404 is mapped to
            `ErrTeamNotFound`.
        *   With a name: `GET /teams?query=name`, collecting every page
            (with the same `more`, offset and cap rules as users).
            *   0 teams: `ErrTeamNotFound`.
            *   More than 1: `*TeamAmbiguousError`.
            *   Exactly 1: return it.
        *   This is the "exactly one result" rule, with no matching of the
            tool's own.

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
            0.1 s.
    *   There is no locking, because requests run one at a time.

#### 13. `./internal/pd/fakepd_test.go` (Create)

*   **Type / Scope**: Test helper, a fake PD server.
*   **Proposed Changes**:
    *   **`newFakePD(t, users []map[string]any, teams []map[string]any)
        *fakePD`** wraps an `httptest.Server`. It serves:
        *   `/users` with real `offset`/`limit`/`more`, `query` (a
            case-insensitive substring match on name), `team_ids[]`, and
            HTTP 400 when offset+limit is over 10,000;
        *   `/users/{id}`, returning full records when the matching
            `include[]` is present and `*_reference` stubs when it isn't;
        *   an empty ID on `/users/`, which returns the list (mirroring the
            live behavior);
        *   `/teams` and `/teams/{id}`, with the 404 code 6001 for unknown
            teams.
    *   **`(*fakePD).script(pathPrefix string, responses ...scripted)`**
        queues forced responses (status, headers, body, or a delay to
        trigger a timeout) for matching requests. Once the queue is empty,
        normal behavior resumes.
    *   **`(*fakePD).requests()`** records each request's method, path and
        query, so tests can check things like "`/users/` was never
        requested".
    *   **Fixtures** come from the `pdtest` package (file 14).
    *   This file contains only `internal/pd`-specific helpers, such as a
        `newTestClient(t, fake)` that wires the fake's URL, a sleep that
        records waits, and a fixed jitter into a `pd.Config`. The server
        itself is in `pdtest`, because Go doesn't share `_test.go` files
        across packages.

#### 14. `./internal/pd/pdtest/fakepd.go` (Create)

*   **Type / Scope**: Test-only helper package. Only test code imports it.
*   **Proposed Changes**:
    *   Holds the fake server described in file 13 (`New(t, users, teams)`,
        `Script`, `Requests`), as a normal Go file, so that both
        `internal/pd` tests and `cmd/pdab` tests can import it.
    *   It does not import `internal/pd`, because the fake speaks only
        HTTP.
    *   It embeds the fixtures with `//go:embed testdata/*.json` and
        exposes them as `Users49()`, `UserFull()`, `UserRefs()` and
        `Teams()`.
    *   Embedding means tests in any package load the same files without
        depending on relative paths.

#### 15. `./internal/pd/transport_test.go` (Create)

*   **Type / Scope**: Unit tests for the retry and error table.
*   **Proposed Changes**: Table-driven cases. Each one uses a fake sleep
    that records the waits it was asked for and returns at once.
    *   **429 cases:**
        *   429 with `ratelimit-reset: 20`, then 200: one wait of 20 s plus
            jitter.
        *   429 with no headers and no body, then 200: a 1 s back-off.
        *   `ratelimit-reset: abc`: falls back to back-off.
        *   `ratelimit-reset: 0`: a 1 s wait.
        *   `ratelimit-reset: -5`: a 1 s wait.
        *   `ratelimit-reset: 9999`: a 60 s wait.
        *   No `ratelimit-reset`, with `Retry-After: 7`: a 7 s wait.
        *   429 five times: `ErrRetriesExhausted` with `Attempts=5`.
        *   A 30 s wait remaining when only 10 s is left before the
            deadline: fails at once.
    *   **Server errors:** 502, 503 and 504 retry. 500 does not retry
        (`ErrUnexpectedStatus`).
    *   **Network errors:** a client timeout (the fake's delay against a
        short `HTTP.Timeout`) retries. A connection-refused error (a closed
        server) retries, then is exhausted.
    *   **401, 403, 404:** the matching sentinels, each with PD code and
        request ID.
    *   **Bad bodies:** an HTML 500 body gives `Snippet` set and at most 200
        bytes. Invalid JSON with a 200 gives `ErrDecode`.
    *   **Cancellation:** cancelling the context inside the sleep returns
        `context.Canceled`, not retried.
    *   **No key leaks:** the `Error()` text of every error contains neither
        the API key nor `Authorization`.
    *   **Headers:** the `Accept` and `Authorization` headers are present
        on every request.

#### 16. `./internal/pd/users_test.go` (Create)

*   **Type / Scope**: Unit tests for paging and the detail fetch.
*   **Proposed Changes**:
    *   **Paging:**
        *   49 users at page size 7: 7 pages, 49 unique users in fixture
            order, and the last request has `offset=42`.
        *   Page size 100: one request.
        *   A duplicate user across a page boundary (the fake shifts its
            data between requests): delivered once.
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
        *   Path-escapes `bad id!`.
        *   An empty ID makes no request.

#### 17. `./internal/pd/teams_test.go` (Create)

*   **Type / Scope**: Unit tests for team lookup.
*   **Proposed Changes**:
    *   **By ID:** found, and 404 mapped to `ErrTeamNotFound`.
    *   **By name:**
        *   one result;
        *   zero results;
        *   two results: `ErrTeamAmbiguous` with both candidates;
        *   results split across two pages, all collected.

#### 18. `./internal/pd/stats_test.go` (Create)

*   **Type / Scope**: Unit tests for the stats summary.
*   **Proposed Changes**:
    *   The median for odd and even counts.
    *   `n/a` when nothing succeeded.
    *   Retry counts by cause.
    *   The back-off total.
    *   The exact text of the three `stats:` lines.

#### 19. `./internal/pd/live_test.go` (Create)

*   **Type / Scope**: Live integration test. Build tag `//go:build live`.
*   **Proposed Changes**:
    *   **`TestLivePaging`:**
        *   Reads `PAGERDUTY_API_TOKEN`, and skips with a message if it is
            empty.
        *   Gets `total` with a one-user request using `total=true`.
        *   Runs `ListUsers` at page size 7.
        *   Checks that the unique count equals `total`, and that the
            number of pages is `ceil(total/7)` and greater than 1.
    *   **`TestLiveGetUserIncludes`:**
        *   Fetches the first user.
        *   Checks that `contact_methods` entries have no `_reference`
            types.
        *   Checks that `calendar_urls` is absent.
    *   Run with `PAGERDUTY_API_TOKEN=$(op read …) go test -tags live
        ./internal/pd`.

#### 20. `./internal/pd/pdtest/testdata/users_49.json`, `user_full.json`, `user_refs.json`, `teams.json` (Create)

*   **Type / Scope**: Test fixtures, written by hand.
*   **Proposed Changes**:
    *   **The data is invented.** Placeholder names (`User 01`…`User 49`),
        `user01@example.com`, and phone numbers in the 555-01xx range. No
        live data is copied, which removes the risk of committing real
        personal information.
    *   **The record shapes follow the live probes:** the field set, integer
        `country_code`, `*_reference` stubs, and the 2100 and 6001 error
        bodies.
    *   **Edge cases in the data:**
        *   a user with no contact methods;
        *   a label containing `;` and `:`;
        *   a name longer than 24 characters, and a non-ASCII name;
        *   a phone with `country_code` 0;
        *   a push contact method;
        *   an unknown contact type;
        *   a user with `calendar_urls` present, to prove it gets removed.

#### 21. `./internal/output/cell.go` (Create)

*   **Type / Scope**: The contact-cell grammar.
*   **Proposed Changes**:
    *   `EncodeCell(entries []Entry) string` and `DecodeCell(s string)
        ([]Entry, error)`, where `Entry{Label, Value string}`.
    *   `esc` puts a backslash before `\`, `;` and `:`. Before escaping,
        tabs, CR and LF are replaced with a space.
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
            to `width-1` runes plus `>`. Under the width, it pads with
            spaces.
        *   Rows are written directly, without `text/tabwriter`.
    *   **`csvListWriter`:** `encoding/csv` with header `id,name,login_email,
        phone,sms,contact_email`. No truncation. `Flush` calls
        `csv.Writer.Flush` and returns `Error()`.
    *   **Column order** is declared once, in `var listColumns = []string{…}`.
        Both writers use it for the header, and the row builder for its
        order.

#### 24. `./internal/output/list_test.go` (Create)

*   **Type / Scope**: Golden-file tests.
*   **Proposed Changes**:
    *   **Golden files.** Fixture users are formatted in both modes and
        compared with `testdata/list_table.golden` and
        `testdata/list_csv.golden`. A `-update` flag rewrites the golden
        files.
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
    *   A golden file is the clearest proof of the column widths, the `>`
        truncation, and the per-user alignment in `detail`.

#### 25. `./internal/output/detail.go` (Create)

*   **Type / Scope**: Flattening and `detail` output writers.
*   **Proposed Changes**:
    *   **`FlattenUser(u map[string]any) (rows []Row, warnings []string)`**,
        where `Row{UserID, Field, Value string}`. In order:
        1.  Remove `calendar_urls` at the top level. Also remove the keys
            `http_cal_url` and `web_cal_url` at any depth.
        2.  Collect warnings for `contact_methods`, `teams` and
            `notification_rules` entries whose `type` ends in
            `_reference`.
        3.  Pull out `contact_methods`. Group them by type into
            `contact_email`, `phone`, `sms` and `push`, with an index
            counting within each type. An unknown type becomes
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
        6.  Sort:
            1.  `id`, `name`, `login_email`
            2.  `contact_email[*]`, `phone[*]`, `sms[*]`, `push[*]`,
                `contact_method.*`, in index order
            3.  every other path, in byte order
    *   **`DetailWriter` interface:** `Begin() error; User(rows []Row) error;
        Flush() error`.
    *   **`tableDetailWriter.User`:**
        *   Computes the widths of `field` and `value` from that user's rows
            only.
        *   Writes `user_id  field  value` lines.
        *   Writes a blank line between users.
        *   Doesn't truncate.
    *   **`csvDetailWriter`:**
        *   `Begin` writes `user_id,field,value`.
        *   `User` writes the rows and flushes.
    *   **Value cleanup:** tabs, CR and LF in values become spaces in both
        modes. In CSV, `encoding/csv` would quote them, but a single line
        per row keeps `grep` usable.

#### 26. `./internal/output/detail_test.go` (Create)

*   **Type / Scope**: Unit and golden tests for `detail`.
*   **Proposed Changes**:
    *   **Field order:** `id`, `name`, `login_email` come first, then the
        contact groups, then the rest sorted.
    *   **`calendar_urls`:** removed, including a nested `web_cal_url`.
    *   **Reference warnings:** emitted for a reference-stub fixture.
    *   **Contact grouping:**
        *   An email contact method is under `contact_email[0]`, not
            `login_email`.
        *   Two phones give `phone[0]` and `phone[1]`.
        *   An unknown type gives `contact_method.whatsapp_contact_method[0]`.
    *   **Values:**
        *   `null` gives an empty value, and `[]` gives `[]`.
        *   A large integer prints exactly.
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
        *   `op run --env-file=… -- ./pdab list`, or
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
        *   no `calendar_urls`.
    5.  **Output formats:**
        *   fixed widths and `>` truncation in table mode;
        *   the cell grammar, with an escaped example;
        *   detail long form;
        *   "STDOUT is complete only when the exit code is 0", and the
            `EPIPE` exception.
    6.  **Error handling:**
        *   the retry table from the Technical Plan;
        *   the exit-code table (0, 1, 2, 3, 130);
        *   example STDERR lines.
    7.  **Trade-offs:** a table of decision, alternative rejected and
        reason, condensed from Alternatives Considered A–O.
    8.  **Security notes:**
        *   **`--api-key` exposure:** the process list, screen sharing, and
            shell history when typed literally. `$(op read …)` avoids
            history but not `ps`, so `op run` is the recommended way.
        *   **`calendar_urls`:** removed, because those URLs work as
            credentials.
    9.  **Known limitations:**
        *   offset drift during paging;
        *   the 10,000 cap;
        *   undocumented `query` matching for users and teams;
        *   "Ops" being ambiguous when "DevOps" exists;
        *   wide-character alignment;
        *   CSV formula injection;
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
*   **Proposed Changes**: Mark the items the probes confirmed, which are
    still marked "Unverified" in the earlier sections:
    *   `ratelimit-*` on 200 responses;
    *   `country_code` being an integer;
    *   the includes on the single-user endpoint.

    Add the round-2 findings to the paging section: the empty ID returns the
    list, and an unknown `team_ids[]` returns an empty 200. The README links
    to this file as the evidence behind the design's API claims, so it
    shouldn't contradict itself.

#### 29. `./concepts_brief.md`, `./brainstorm_progress.md` (No change)

*   **Type / Scope**: Design history.
*   **Proposed Changes**: None. Kept as the record of how decisions were
    reached. The finished design document replaces them as the source of
    truth.

### Verification Plan

*   **Compilation/Build**: `go build ./...` and `go build -o pdab
    ./cmd/pdab`.
*   **Unit Tests**: `go test ./...`. Must pass with no network and with
    `PAGERDUTY_API_TOKEN` unset, in under 5 seconds.
    `go test -race ./...` must also pass.
*   **Static Analysis & Linting**: `go vet ./...` and `gofmt -l .`, which
    must print nothing. No third-party linters are installed, and none are
    required.
*   **Test Coverage Requirement**: `go test -cover ./internal/...` must
    reach at least 85% statement coverage for `internal/pd` and
    `internal/output`. Every row of the retry table and every exit code
    must have at least one test.
*   **E2E/Integration**:
    *   **Live tests:** `PAGERDUTY_API_TOKEN=$(op read 'op://…') go test
        -tags live ./internal/pd`. The paging test must report more than
        one page at page size 7.
    *   **Manual smoke run against the live account:**
        1.  `./pdab list`: 49 rows, exit 0.
        2.  `./pdab list --page-size 5 --stats`: 10 list requests in the
            stats line.
        3.  `./pdab list --format csv | head -3`: exit 0, no error output.
        4.  `./pdab list --team-name <real team>` and `--team-id PNOTEAM`:
            exit 2.
        5.  `./pdab detail --id-list <id>,PZZZZZZ`: exit 1, one 404 line.
        6.  `PAGERDUTY_API_TOKEN=bad ./pdab list`: exit 3, "key rejected".

--------------------------------------------------------------------------------

*Drafted with EGM*
