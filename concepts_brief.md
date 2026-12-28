# PagerDuty address-book CLI

* **Author:** Kurt Andersen
* **Date:** 2026-12-28

## Overview

A Go command-line tool that reads the PagerDuty (PD) users API and prints an
address book to standard output. It is a one-hour interview exercise, and the
grading will focus on error handling and trade-offs. The design therefore
keeps features to a minimum and puts its effort into defined behavior when
something goes wrong.

It has two commands:

- **`list`** prints every user, one row each, with the columns `id`, `name`,
  `login_email`, `phone` and `sms`.
  - `login_email` is the account's `email` field.
  - `phone` and `sms` hold the actual contact-method values, which the list
    call returns at no extra cost, as `label:value` entries joined by `;`.
  - Rows are printed **as each page arrives**.
  - `--query` is passed unchanged to PD's `query` parameter.
  - `--page-size` lowers PD's page size so paging can be tested on the
    49-user test account.
- **`detail`** takes PD user IDs with `--id-list` (comma- or
  whitespace-separated) or `--file` (one per line, `-` reads standard input).
  It prints every field PD returns except `calendar_urls`, in long form: one
  `user_id, field, value` row per field. Email contact methods appear as
  "contact email", kept apart from the login email.

Output is aligned columns for people or CSV for machines. Errors and
diagnostics go to standard error. Requests are sent one at a time. A 429
("too many requests") response is retried after PD's `ratelimit-reset` delay.
`--stats` prints a summary of response times to standard error at the end.

> **Superseded decisions (2026-12-28, after review).** Where the sections
> below disagree with the Overview, the Overview wins.
>
> - **Streaming:** `list` streams page by page instead of buffering (§2).
> - **Selecting IDs:** `--id-list` replaces positional IDs, which removes the
>   flag-parsing trap in §7.
> - **Stats:** printed only with `--stats`.
> - **`detail` output:** long form only (§6 CSV layout, also used in aligned
>   mode).
> - **Contact cells:** used only in `list` and only for phone and SMS. The
>   email column is the login email.

## Analysis

Seven independent reviewers (design, codebase details, scope, naive reader,
implementation readiness, structure, inventive) read the hypothesis with no
access to the earlier discussion. Their findings are merged below, most
important first.

### 1. Error handling only covered 429 (all seven reviewers)

The design said what happens on a 429 and nothing else. These were missing:

- **Timeouts.** Go's default HTTP client never times out, so one stalled
  connection hangs the tool forever. Set a timeout on the client, about 10
  seconds per request.
- **Ctrl-C.** A 20-second back-off sleep must be interruptible. Use a root
  context from `signal.NotifyContext`, and wait on that context in every
  sleep.
- **A status-to-action table**, written into the code and the README:

| Condition | Action | Scope |
| :-- | :-- | :-- |
| 429; 502, 503, 504; network error; timeout | Retry with bounded back-off. All requests are GETs, so retrying is safe. | Request |
| 400, 404 | Report on STDERR and continue. | One ID in `detail` |
| 401 | Stop: "key rejected; check PAGERDUTY_API_TOKEN" | Run |
| 403 | Stop: "key lacks permission to read users" | Run |
| Any other status, or a body that won't decode | Fail. Show the status, PD's error code, and the first ~200 bytes of the body. | Run |

### 2. What a failed run prints (four reviewers)

If `list` fails on page 5 of 8, the design didn't say what reaches standard
output. The reviewers recommended buffering everything and writing only on
success.

**Author's decision: stream page by page.** Some output is better than none
when page 5 fails. Fixed column widths replace the buffering that aligned
columns would otherwise need.

- **Fixed widths, measured in characters (runes), not bytes:**

  | Column | Width |
  | :-- | :-- |
  | `name` | 24 |
  | `login_email` | 32 |
  | `phone` | 24 |
  | `sms` | 24 |

  A value that is too long is cut and ends in `>`. Wide East Asian
  characters still misalign; this is a known limitation.
- **`id` is never truncated**, because it is the value you pass to
  `detail`. Its column is sized to 7, the length seen in the test data. A
  longer ID widens its own row and is not cut.
- **CSV is never truncated.** Cutting values would lose data in the format
  meant for machines. CSV streams too.
- **The header is printed after the first page succeeds**, so an
  immediate 401 produces no orphan header.
- **Duplicates are still removed by `id`** with a set of IDs already
  seen, which works with streaming.
- **On failure:** the rows already printed stay. Standard error gets
  `incomplete: printed N users before <error>`, and the exit code is
  non-zero. **Standard output is complete only when the exit code is 0.**
  Scripts must check the exit code, for example with `set -o pipefail`.
- **Known ambiguity:** a value that really ends in `>` (such as
  `Jane <j@x.com>`) looks truncated. This is rare and accepted.

`detail` already prints what succeeded and reports what failed, so both
commands now follow the same rule.

### 3. Exit codes as a contract (six reviewers)

The PD client returns typed errors: NotFound, Auth, RateLimitExhausted,
PagingCapExceeded, Transport and UnexpectedStatus. `main` maps them to exit
codes with `errors.As`, all in one place:

- 0: success
- 1: partial `detail` failure (some IDs failed)
- 2: usage error
- 3: fatal error (auth, network, retries exhausted, paging cap)

The README documents the table.

### 4. The 429 handling needs exact numbers and defensive parsing (six reviewers)

- **Don't trust `ratelimit-reset`.** If it is missing, not a number, zero,
  negative or huge, clamp it to 1–60 seconds or fall back to exponential
  back-off.
- **Bounds:** at most 5 attempts *and* an overall 2-minute deadline. Add 0–500
  ms of random jitter. Jitter matters little for one client sending one
  request at a time, but other tools may share the key.
- **Fallbacks:** the 429 body may be empty, so treat it as optional.
  `Retry-After` can serve as a second fallback.
- **Say when it's waiting.** Print a line before each wait, such as
  `rate limited (429); waiting 21s, attempt 2/5`. A silent 20-second wait
  looks like a hang.

### 5. Paging safeguards from the research notes were dropped (seven reviewers)

- **Remove duplicates by `id`, keeping first-seen order.** Offset paging over
  data that changes mid-run can return a user twice.
- **Respect PD's 10,000 cap.** Ask for at most `10000 - offset` records. If
  `more` is still true at the cap, fail with "truncated at 10,000 users;
  narrow with --query" rather than show PD's raw 400.
- **Stop a runaway loop.** If PD says `more=true` but returns an empty page,
  or the offset doesn't move forward, stop.
- **Help text:** offset paging can skip a user if the account changes during
  the run.

### 6. `detail` layout was undefined (six reviewers)

"Every field" fits neither a wide table nor a single CSV header row, because
users can return different fields. Decoding into a Go map also gives random
field order, which makes output change between runs and breaks golden-file
tests. **Layout:**

- **Aligned mode:** a vertical `field  value` block per user. Spec fields come
  first (id, name, email/phone/sms contact methods), then the rest sorted by
  name. Nested entries go on indented lines, one each.
- **CSV mode:** long format, `user_id,field,value`. Nested items get indexed
  names such as `teams[0].name` or `contact_methods[2].label`, so `detail`
  needs no escaping inside cells.
- **Values:** define how null, true/false and empty lists are shown.
- **`calendar_urls`:** never requested, *and* removed after decoding by an
  explicit block list, in case PD returns it anyway.
- **Push methods:** `detail` shows them. `list` doesn't.

### 7. Input handling (five reviewers)

- **IDs in the URL path.** IDs go into the request path, so an ID like
  `X?include[]=calendar_urls` would change the request. Escape IDs with
  `url.PathEscape`, and build query strings with `url.Values`.
- **What to reject locally:** only empty IDs, IDs with whitespace or control
  characters, and IDs that start with `-`. Don't apply a strict ID pattern,
  because PD doesn't document the ID format.
- **Flags after IDs.** Go's `flag` package stops parsing at the first
  non-flag, so `detail PABC123 --format csv` would send `--format` and `csv`
  to PD as IDs. This is likely to happen in a live demo. Accept flags anywhere
  on the line, or reject anything starting with `-` in the ID position with a
  hint.
- **Other edge cases:**
  - `detail` with no IDs is a usage error. It must not silently wait on
    standard input.
  - Strip `\r` and surrounding whitespace from file lines.
  - Remove duplicates from argument IDs too.
  - `--page-size` must be 1–100.
  - Zero results print the header only and exit 0.
  - A broken pipe into `head` exits quietly.
- **Piping `list` into `detail`.** `list | detail --file -` breaks on the
  header row and the extra columns. Either add `list --ids-only`, or have
  `--file` read only the first field and skip a literal `id` header line.

### 8. The API key (four reviewers)

- Read the key from one environment variable, `PAGERDUTY_API_TOKEN`. Trim
  whitespace, because `op read` can leave a trailing newline.
- Fail before any network call if the key is missing.
- There is no `--api-key` flag, because it would end up in shell history.
- The tool doesn't call `op`. The README shows
  `PAGERDUTY_API_TOKEN=$(op read 'op://…') ./pdab list`.
- Never log request headers.

### 9. The contact-cell format needs a written definition (four reviewers)

The format is `cell = entry *(";" entry)` and `entry = esc(label) ":"
esc(value)`, where `esc` puts a backslash before `\`, `;` and `:`. The open
details:

- Entries appear in PD's order.
- An empty label is written as `:value`.
- Escaping applies in both modes.
- Tabs and newlines inside values are replaced with spaces.
- An empty cell is `-` in aligned mode and empty in CSV.
- If `country_code` is missing or 0, the phone shows the address alone,
  never `+0`.

Write the format in the README with one escaped example. A round-trip test
must cover `\`, `;`, `:`, a comma, an empty label, and non-ASCII text.

### 10. Testability and structure (all seven reviewers)

- **Layout:**
  - `cmd/pdab/main.go` handles flags and exit codes.
  - `internal/pd` holds the client, typed errors, paging and duplicate
    removal.
  - One retry-and-timing wrapper around requests, about 50 lines, means no
    command deals with 429s.
  - `internal/output` handles tabwriter, CSV and cell encoding, and knows
    nothing about HTTP.
- **Things tests can replace:** the base URL, the sleep function, the random
  source, and the stdout/stderr writers. Without a fake sleep, retry tests
  sleep for real.
- **A fake PD server** (an httptest server) that really implements
  offset/limit/`more` over fixture data, with scripted failure sequences:
  - 429, 429, then 200
  - a 429 with no headers and no body
  - a `ratelimit-reset` that isn't a number
  - `more=true` with an empty page
  - the 10,000 cap
  - a 401 halfway through a run
  - one 404 among good IDs
  - an HTML 5xx body
  - a timeout
- **`go test ./...` runs offline.** The live paging test sits behind
  `//go:build live` and needs the key.
- **Remove real names and numbers from recorded fixtures.**

### 11. Unverified API assumptions (two reviewers)

Some claims in the hypothesis aren't backed by the research notes.

- **`query`:** the help text says only "passed to PagerDuty unchanged".
- **Includes on the single-user endpoint:** confirm that `GET /users/{id}`
  accepts `teams` and `notification_rules`. If PD ignores an include, it
  returns stub records whose `type` ends in `_reference`. Detect these and
  warn instead of printing empty values that look like real data.
- **Unknown contact-method types:** skip them in `list`, and show them as-is
  in `detail`.
- **EU accounts:** they probably use `api.eu.pagerduty.com` (unverified). The
  replaceable base URL covers this.
- **The live probe is still blocked on 1Password app integration.** It should
  check:
  - whether `ratelimit-*` headers come back on 200 responses
  - whether there is an `X-Request-Id` header
  - the shape of `country_code` and the phone address
  - whether `GET /users/{id}` accepts the includes
  - what `query` matches
  - whether a bad ID returns 400 or 404
  - whether SCIM returns `name.givenName`

### 12. The README is the main thing the grader reads (four reviewers)

Suggested order:

1. Summary and time box.
2. Quick start.
3. **Departures from the spec:**
   - the single `name` field, with the reason;
   - no push methods in `list`;
   - no `calendar_urls`.
4. **Trade-offs table:** decision | alternative rejected | why. Rows:
   - requests one at a time
   - offset paging
   - no cache
   - no JSON
   - cell encoding
   - buffering
   - `detail` layout
   - hand-written client vs. the official `go-pagerduty` library
5. **Error-handling table:** condition | behavior | exit code.
6. **Known limitations:**
   - offset drift
   - the 10,000 cap
   - undocumented `query` behavior
   - wide Unicode characters misalign columns
   - spreadsheets treat CSV cells that start with `+` or `=` as formulas
   - `detail` costs one request per ID (5,000 IDs take at least 5 minutes at
     960 requests/minute, against about 50 requests to list everyone)
7. Testing: what runs offline, what runs live, and what isn't tested.
8. What I'd do next.

### Inventive contradiction and Ideal Final Result

The conflict is that the exercise asks for thorough error handling within an
hour. The resolution is to put **all** PD interaction in one small layer that
can be replaced in tests: auth, timeout, one-at-a-time requests, bounded
back-off for 429 and temporary errors, wait messages, and timing. The
commands then become short loops that pass records to pure formatting
functions, and nearly all of the error handling is tested in one place. The
end result:

- standard output is complete and trustworthy exactly when the exit code is
  0 (with `detail`'s partial success as the one documented exception);
- every failure is one plain line on standard error plus a documented exit
  code;
- `go test ./...` runs offline in about a second against a fake PD.

## Goals vs. Non-Goals

* **In-Scope Goals:**
  - `list` with paging, removal of duplicate users, the 10,000-cap guard,
    `--query` passed through, and `--page-size` (1–100).
  - `detail` with IDs from arguments or a file / standard input, everything
    except `calendar_urls`, a defined layout, and per-ID error reporting.
  - Aligned and CSV output on standard output. Diagnostics on standard error.
    A documented exit-code table.
  - Bounded retries for 429, 5xx and network errors. Per-request timeout.
    Ctrl-C works.
  - A latency summary on standard error.
  - Offline tests against a fake PD. One optional live paging test.
  - A README with departures, trade-offs, error handling and limitations.
* **Out-of-Scope Non-Goals:**
  - an HTTP server
  - JSON output
  - a local cache, line numbers or stale-data handling
  - splitting names into first and last
  - `--include` / `--exclude` field selection
  - Go benchmark tests
  - write operations of any kind
  - more than 10,000 users per query
  - sending requests in parallel

## Alternatives Weighed

* **Splitting `name` into first and last** (on the last space, or with a
  suffix list). Rejected by author: PD stores one `name` field. SCIM offers
  only `displayName`. Any split guesses wrong on single-word names,
  family-name-first order, multi-part surnames and suffixes.
* **An HTTP server with a clickable table.** Rejected by author for
  simplicity.
* **JSON output.** Rejected by author for simplicity.
* **A local cache with numbered listings, line-number selection and a
  15-minute staleness rule.** Rejected by author: too complex. PD's `id` is a
  stable selector, so the cache isn't needed.
* **`--include` / `--exclude` field selection.** Rejected by author: `detail`
  shows everything except `calendar_urls`.
* **Re-listing everyone instead of fetching per ID when that would take fewer
  calls.** Rejected by author: at 960 requests/minute, saving calls isn't
  worth the extra code path.
* **Go benchmark tests.** Rejected: they measure the tool's own code, not
  PD's limits. Measuring the limits means hitting them, which can lock out
  the test key. Replaced by timing each real call.
* **Using the official `github.com/PagerDuty/go-pagerduty` library.** Not
  chosen: a hand-written client keeps retries and paging visible and
  testable, which is what is being graded. State this in the README.
* **Raised by reviewers, still open** (see Key Decisions):
  - one CSV row per contact method instead of an escaped cell;
  - dropping `--file`;
  - a fixed field set for `detail`;
  - a stats summary shown only on request.

## Key Decisions & Staging for Next Steps

**Settled:**

- everything in Goals above
- the status-to-action table and the exit-code mapping
- page-by-page streaming with fixed, truncated widths (§2)
- long-form `user_id, field, value` output for `detail`
- the cell format for `list`'s phone and SMS columns
- the `PAGERDUTY_API_TOKEN` variable
- the package layout

**How the reviewer objections were resolved (2026-12-28):**

1. **The escaped cell** stays for `list` only, with the §9 grammar and a
   round-trip test. `detail` uses long form, so it needs no cell encoding.
2. **Stats:** printed only with `--stats`. Lines start with `stats:`.
3. **`--file`** stays. IDs move to `--id-list`, which removes the positional
   flag-parsing trap. Giving both `--id-list` and `--file` is a usage error.
   Any leftover argument is a usage error.
4. **Nested lists in `detail`:** long form gives each entry its own indexed
   rows (`notification_rules[0].urgency`), so nothing is squeezed into one
   cell.

**Found by the live probe:** `include[]=contact_methods` returns full
contact-method records inline. No extra call per contact method is needed
in either command.

**Staging if time runs short:**

- **Tier 1:** the transport layer and failure table; `list` with paging
  safeguards; `detail ID…`; aligned output; offline tests.
- **Tier 2:** CSV, `--file`, `--query`.
- **Tier 3:** stats, `--quiet`, nested summaries.

Write the README's trade-offs section early. Anything cut goes under "What
I'd do next".

**Before coding:** run the live probe (section 11) and correct the research
notes with what it finds.
